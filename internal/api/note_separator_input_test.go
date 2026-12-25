package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/domain"
)

// exportGedcomText returns server's tree as GEDCOM.
func exportGedcomText(t *testing.T, server *api.Server) string {
	t.Helper()
	rec := do(t, server, http.MethodGet, "/api/v1/gedcom/export", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("export status = %d: %s", rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

// TestNoteInput_SeparatorIsBlankLine: a note separator (U+001E) in any notes or
// analysis field of a create or an update is stored as a blank line, so the
// submitted text stays one note and is exported as one NOTE (#1940).
func TestNoteInput_SeparatorIsBlankLine(t *testing.T) {
	tests := []struct {
		name    string
		path    string // of the create; %s is a person's ID
		members string // the create's other members. %[1]s is a person's ID, %[2]s a source's, %[3]s an associate's
		field   string
		noNote  bool // the record is not in a GEDCOM export
	}{
		{"person notes", "/persons", `"given_name":"Ann"`, "notes", false},
		{"person birth notes", "/persons", `"given_name":"Ann"`, "birth_notes", false},
		{"person death notes", "/persons", `"given_name":"Ann"`, "death_notes", false},
		{"source notes", "/sources", `"source_type":"census","title":"1880 Census"`, "notes", false},
		{"repository notes", "/repositories", `"name":"Archive"`, "notes", false},
		{"name notes", "/persons/%s/names", `"given_name":"Annie","surname":"Lee","name_type":"aka"`, "notes", false},
		{"life event notes", "/persons/%s/life-events", `"fact_type":"person_census"`, "notes", false},
		{"citation analysis", "/citations", `"source_id":"%[2]s","fact_type":"person_birth","fact_owner_id":"%[1]s"`, "analysis", false},
		{"association notes", "/associations", `"person_id":"%[1]s","associate_id":"%[3]s","role":"witness"`, "notes", false},
		{"evidence analysis notes", "/evidence-analyses", `"fact_type":"person_birth","subject_id":"%[1]s","conclusion":"1850"`, "notes", true},
		{"research log notes", "/research-logs", `"subject_id":"%[1]s","subject_type":"person","repository":"Archive","search_description":"Census","outcome":"found","search_date":"2026-01-02T00:00:00Z"`, "notes", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, events := setupBranchTestServerWithEventStore()
			create := func(path, members string) map[string]any {
				t.Helper()
				rec := do(t, server, http.MethodPost, "/api/v1"+path, "{"+members+"}")
				if rec.Code != http.StatusCreated {
					t.Fatalf("POST %s: status = %d: %s", path, rec.Code, rec.Body.String())
				}
				return decodeJSON(t, rec)
			}
			person := create("/persons", `"given_name":"Pat","birth_date":"1850"`)["id"].(string)
			associate := create("/persons", `"given_name":"Sam"`)["id"].(string)
			source := create("/sources", `"source_type":"book","title":"A book"`)["id"].(string)
			fill := strings.NewReplacer("%[1]s", person, "%[2]s", source, "%[3]s", associate, "%s", person).Replace

			// check looks at the stored events, which a response's notes text
			// (domain.NotesText) would hide a separator of, and at the export.
			check := func(first, second string) {
				t.Helper()
				stored, err := events.ReadAll(t.Context(), 0, 1000)
				if err != nil {
					t.Fatalf("ReadAll: %v", err)
				}
				want, _ := json.Marshal(first + "\n\n" + second)
				found := false
				for _, e := range stored {
					if strings.Contains(string(e.Data), `\u001e`) {
						t.Errorf("%s stored a note separator: %s", e.EventType, e.Data)
					}
					found = found || strings.Contains(string(e.Data), string(want))
				}
				if !found {
					t.Errorf("no stored event holds %s", want)
				}
				if tt.noNote {
					return
				}
				export := exportGedcomText(t, server)
				if strings.Count(export, "NOTE "+first) != 1 || strings.Contains(export, "NOTE "+second) ||
					!strings.Contains(export, "CONT "+second) || strings.Contains(export, domain.NoteSeparator) {
					t.Errorf("export does not hold the submitted text as one NOTE:\n%s", export)
				}
			}

			path := fill(tt.path)
			created := create(path, fill(tt.members)+fmt.Sprintf(`,%q:"First.\u001eSecond."`, tt.field))
			check("First.", "Second.")

			if strings.HasSuffix(path, "/life-events") {
				path = "/life-events"
			}
			body := fmt.Sprintf(`{%q:"Third.\u001eFourth."`, tt.field)
			if v, ok := created["version"]; ok {
				body += fmt.Sprintf(`,"version":%v`, v)
			}
			rec := do(t, server, http.MethodPut, "/api/v1"+path+"/"+created["id"].(string), body+"}")
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT: status = %d: %s", rec.Code, rec.Body.String())
			}
			check("Third.", "Fourth.")
		})
	}
}

// TestNoteInput_ImportedNotesSentBack: birth, death and life event notes a
// GEDCOM import read as several NOTEs stay several when an edit form sends the
// value it was given back unchanged.
func TestNoteInput_ImportedNotesSentBack(t *testing.T) {
	server := setupBranchTestServer()
	personPath := onlyPersonPath(t, server, `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME Patrick /Walsh/
1 BIRT
2 DATE 1838
2 NOTE Birth one.
2 NOTE Birth two.
1 DEAT
2 DATE 1890
2 NOTE Death one.
2 NOTE Death two.
1 CENS
2 DATE 1880
2 NOTE Census one.
2 NOTE Census two.
0 TRLR
`)
	sendBack := func(path string, record map[string]any, fields ...string) {
		t.Helper()
		body := map[string]any{"version": record["version"]}
		for _, f := range fields {
			if text, _ := record[f].(string); !strings.Contains(text, "one.\n\n") || strings.Contains(text, domain.NoteSeparator) {
				t.Fatalf("%s %s = %q, want the imported notes separated by a blank line", path, f, text)
			}
			body[f] = record[f]
		}
		b, _ := json.Marshal(body)
		rec := do(t, server, http.MethodPut, path, string(b))
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s: status = %d: %s", path, rec.Code, rec.Body.String())
		}
		if got := decodeJSON(t, rec)["version"]; got != record["version"] {
			t.Errorf("PUT %s: version = %v, want it unchanged at %v", path, got, record["version"])
		}
	}

	// The person list converts its own read model.
	listed := readRecord(t, server, "/api/v1/persons")["items"].([]any)[0].(map[string]any)
	for field, want := range map[string]string{"birth_notes": "Birth one.\n\nBirth two.", "death_notes": "Death one.\n\nDeath two."} {
		if listed[field] != want {
			t.Errorf("listed %s = %q, want %q", field, listed[field], want)
		}
	}

	sendBack(personPath, readRecord(t, server, personPath), "birth_notes", "death_notes")
	event := readRecord(t, server, personPath+"/life-events")["items"].([]any)[0].(map[string]any)
	sendBack("/api/v1/life-events/"+event["id"].(string), event, "notes")

	export := exportGedcomText(t, server)
	for _, note := range []string{"Birth", "Death", "Census"} {
		for _, n := range []string{"one", "two"} {
			if want := fmt.Sprintf("2 NOTE %s %s.", note, n); strings.Count(export, want) != 1 {
				t.Errorf("export lacks %q as a NOTE of its own:\n%s", want, export)
			}
		}
	}
}
