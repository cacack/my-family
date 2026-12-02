package integration_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// The person and family life event lists (issue #1620).
//
// John's events are imported in an order that is neither date nor fact type
// order, one of them undated, so the response order proves the date sort. The
// family's engagement and banns belong to the family alone.

const lifeEventsListGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @I1@ INDI
1 NAME John /Lister/
1 SEX M
1 CENS
2 PLAC Boston
1 BURI
2 DATE 1910
2 PLAC Mount Auburn Cemetery
1 RESI
2 DATE 1900
2 PLAC Cambridge
3 MAP
4 LATI N42.3736
4 LONG W71.1097
1 EVEN Moved west
2 TYPE Migration
2 DATE ABT 1849
1 FAMS @F1@
0 @I2@ INDI
1 NAME Mary /Lister/
1 SEX F
1 FAMS @F1@
0 @F1@ FAM
1 HUSB @I1@
1 WIFE @I2@
1 MARB
2 DATE 1881
1 ENGA
2 DATE 1880
0 TRLR
`

func TestAPI_LifeEventsList(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(lifeEventsListGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			server := newServer(t, st)
			john := personIDByGivenName(t, server, "John")
			mary := personIDByGivenName(t, server, "Mary")
			family := mustString(t, jsonArray(t, mustDo(t, server, http.MethodGet, "/api/v1/families", "", http.StatusOK), "items")[0].(map[string]any), "id")

			t.Run("person events in date order with every field", func(t *testing.T) {
				events := lifeEvents(t, server, "/api/v1/persons/"+john+"/life-events")
				assertFactTypes(t, events, "person_generic_event", "person_residence", "person_burial", "person_census")

				even := events[0]
				if even["type_detail"] != "Migration" || even["description"] != "Moved west" {
					t.Errorf("EVEN type_detail/description = %v/%v, want Migration/Moved west", even["type_detail"], even["description"])
				}
				date, _ := even["date"].(map[string]any)
				if date["year"] != float64(1849) || date["qualifier"] != "abt" || date["raw"] != "ABT 1849" {
					t.Errorf("EVEN date = %v, want year 1849, qualifier abt, raw ABT 1849", even["date"])
				}

				resi := events[1]
				if resi["place"] != "Cambridge" || resi["place_latitude"] != "N42.3736" || resi["place_longitude"] != "W71.1097" {
					t.Errorf("RESI place/coordinates = %v %v %v", resi["place"], resi["place_latitude"], resi["place_longitude"])
				}
				for _, e := range events[1:] {
					if resolved, _ := e["place_resolved"].(map[string]any); resolved["id"] == nil {
						t.Errorf("%v at %v has no place_resolved: %v", e["fact_type"], e["place"], e)
					}
				}
				if _, ok := even["place_resolved"]; ok {
					t.Errorf("placeless EVEN has place_resolved: %v", even)
				}
				if _, ok := events[2]["place_latitude"]; ok {
					t.Errorf("BURI without MAP has place_latitude: %v", events[2])
				}
				if _, ok := events[3]["date"]; ok {
					t.Errorf("undated CENS has a date: %v", events[3])
				}

				for _, e := range events {
					for _, field := range []string{"id", "fact_type", "is_negated", "version"} {
						if _, ok := e[field]; !ok {
							t.Errorf("%v has no %s", e["fact_type"], field)
						}
					}
					if e["is_negated"] != false || e["owner_type"] != "person" || e["owner_id"] != john {
						t.Errorf("%v: is_negated/owner = %v/%v/%v", e["fact_type"], e["is_negated"], e["owner_type"], e["owner_id"])
					}
				}
			})

			t.Run("family events belong to the family only", func(t *testing.T) {
				events := lifeEvents(t, server, "/api/v1/families/"+family+"/life-events")
				assertFactTypes(t, events, "family_engagement", "family_marriage_bann")
				for _, partner := range []string{john, mary} {
					for _, e := range lifeEvents(t, server, "/api/v1/persons/"+partner+"/life-events") {
						if strings.HasPrefix(e["fact_type"].(string), "family_") {
							t.Errorf("partner %s lists family event %v", partner, e["fact_type"])
						}
					}
				}
			})

			t.Run("branch-only event", func(t *testing.T) {
				branch := createBranch(t, server, "emigration")
				event := domain.NewLifeEvent(uuid.MustParse(john), domain.FactPersonEmigration)
				date := domain.ParseGenDate("1850")
				event.Date = &date
				projector := repository.NewProjector(st.read, nil)
				if err := projector.Project(ctx, domain.NewLifeEventCreatedFromModel(event), 1, domain.BranchID(uuid.MustParse(branch))); err != nil {
					t.Fatalf("project branch event: %v", err)
				}

				onBranch := lifeEvents(t, server, scoped("/api/v1/persons/"+john+"/life-events", branch))
				assertFactTypes(t, onBranch, "person_generic_event", "person_emigration", "person_residence", "person_burial", "person_census")
				assertFactTypes(t, lifeEvents(t, server, "/api/v1/persons/"+john+"/life-events"),
					"person_generic_event", "person_residence", "person_burial", "person_census")
			})

			t.Run("unknown ids are not found", func(t *testing.T) {
				unknown := uuid.NewString()
				mustDo(t, server, http.MethodGet, "/api/v1/persons/"+unknown+"/life-events", "", http.StatusNotFound)
				mustDo(t, server, http.MethodGet, "/api/v1/families/"+unknown+"/life-events", "", http.StatusNotFound)
			})
		})
	}
}

// personIDByGivenName returns the id of the one person with the given name.
func personIDByGivenName(t *testing.T, server *api.Server, given string) string {
	t.Helper()
	for _, item := range jsonArray(t, mustDo(t, server, http.MethodGet, "/api/v1/persons", "", http.StatusOK), "items") {
		p := item.(map[string]any)
		if p["given_name"] == given {
			return mustString(t, p, "id")
		}
	}
	t.Fatalf("no person named %s", given)
	return ""
}

// lifeEvents GETs a life event list, asserting 200 and that total counts the
// items.
func lifeEvents(t *testing.T, server *api.Server, path string) []map[string]any {
	t.Helper()
	resp := mustDo(t, server, http.MethodGet, path, "", http.StatusOK)
	items := jsonArray(t, resp, "items")
	if resp["total"] != float64(len(items)) {
		t.Errorf("GET %s: total = %v, want %d", path, resp["total"], len(items))
	}
	events := make([]map[string]any, len(items))
	for i, item := range items {
		events[i] = item.(map[string]any)
	}
	return events
}

// assertFactTypes asserts the events' fact types, in order.
func assertFactTypes(t *testing.T, events []map[string]any, want ...string) {
	t.Helper()
	got := make([]string, len(events))
	for i, e := range events {
		got[i], _ = e["fact_type"].(string)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("fact types = %v, want %v", got, want)
	}
}
