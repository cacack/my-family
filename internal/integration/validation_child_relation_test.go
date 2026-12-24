package integration_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
)

// TestParentAgeFollowsChildRelation imports one mother with children linked by
// each PEDI, all born when she was 7. Only the birth child draws the parent age
// warning, from the validation endpoint, the quality report and the health of a
// branch that adds the same links (#2233).
func TestParentAgeFollowsChildRelation(t *testing.T) {
	forEachBackend(t, runParentAgeFollowsChildRelation)
}

func runParentAgeFollowsChildRelation(t *testing.T, server *api.Server) {
	t.Helper()
	const code = "UNREASONABLE_PARENT_AGE"

	var ged strings.Builder
	ged.WriteString("0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @I1@ INDI\n1 NAME Alma /Example/\n1 SEX F\n1 BIRT\n2 DATE 1 JAN 1950\n1 FAMS @F1@\n")
	children := []struct{ given, pedigree string }{
		{"Step", "2 PEDI OTHER\n3 PHRASE Step-mother\n"},
		{"Adopted", "2 PEDI ADOPTED\n"},
		{"Foster", "2 PEDI FOSTER\n"},
		{"Birth", "2 PEDI BIRTH\n"},
	}
	members := ""
	for i, c := range children {
		fmt.Fprintf(&ged, "0 @C%d@ INDI\n1 NAME %s /Child%d/\n1 BIRT\n2 DATE 1 JAN 1957\n1 FAMC @F1@\n%s", i, c.given, i, c.pedigree)
		members += fmt.Sprintf("1 CHIL @C%d@\n", i)
	}
	ged.WriteString("0 @F1@ FAM\n1 WIFE @I1@\n" + members + "0 TRLR\n")
	importGedcom(t, server, ged.String())

	// warned lists the children the parent age warnings name.
	warned := func(issues []any) []string {
		names := []string{}
		for _, raw := range issues {
			issue, _ := raw.(map[string]any)
			if issue["code"] == code {
				names = append(names, fmt.Sprint(issue["related_record_name"]))
			}
		}
		return names
	}

	validation := mustDo(t, server, http.MethodGet, "/api/v1/quality/validation?limit=100", "", http.StatusOK)
	if got := warned(jsonArray(t, validation, "issues")); !slices.Equal(got, []string{"Birth Child3"}) {
		t.Errorf("validation warns of %v, want only the birth child", got)
	}
	report := mustDo(t, server, http.MethodGet, "/api/v1/quality/report", "", http.StatusOK)
	reported := 0.0
	for _, raw := range jsonArray(t, report, "top_issues") {
		if issue, _ := raw.(map[string]any); issue["code"] == code {
			reported, _ = issue["count"].(float64)
		}
	}
	if reported != 1 {
		t.Errorf("quality report counts %v parent age warnings, want 1", reported)
	}

	// A branch that links four more people born that year is charged with the
	// birth child only.
	var mother string
	for _, raw := range jsonArray(t, validation, "issues") {
		if issue, _ := raw.(map[string]any); issue["code"] == code {
			mother, _ = issue["record_id"].(string)
		}
	}
	person := func(given string) string {
		return mustString(t, mustDo(t, server, http.MethodPost, "/api/v1/persons",
			fmt.Sprintf(`{"given_name":%q,"surname":"Branch","birth_date":"1 JAN 1957"}`, given), http.StatusCreated), "id")
	}
	links := map[string]string{"biological": person("Nora"), "adopted": person("Otto"), "foster": person("Pia"), "other": person("Quin")}
	family := createFamily(t, server, mother, createPerson(t, server, "Rolf", "Undated"))
	branchID := createBranch(t, server, "child-relations")
	for rel, id := range links {
		mustDo(t, server, http.MethodPost, scoped("/api/v1/families/"+family+"/children", branchID),
			fmt.Sprintf(`{"person_id":%q,"relationship_type":%q}`, id, rel), http.StatusCreated)
	}
	health := mustDo(t, server, http.MethodGet, healthPath(branchID), "", http.StatusOK)
	if got := warned(jsonArray(t, health, "validation_issues")); !slices.Equal(got, []string{"Nora Branch"}) {
		t.Errorf("branch health warns of %v, want only the birth child", got)
	}
}
