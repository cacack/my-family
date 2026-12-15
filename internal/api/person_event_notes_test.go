package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
)

// eventNotesGedcom has a person with NOTEs under a BIRT and a dated DEAT.
const eventNotesGedcom = `0 HEAD
1 GEDC
2 VERS 5.5
1 CHAR UTF-8
0 @I1@ INDI
1 NAME Patrick /Walsh/
1 BIRT
2 DATE ABT 1838
2 NOTE No baptism found.
1 DEAT
2 DATE 1890
2 NOTE Drowned
0 TRLR
`

// onlyPersonPath imports content into server and returns the path of its one
// person.
func onlyPersonPath(t *testing.T, server *api.Server, content string) string {
	t.Helper()
	importGEDCOMText(t, server, content)
	items := readRecord(t, server, "/api/v1/persons")["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("imported %d persons, want 1", len(items))
	}
	return "/api/v1/persons/" + items[0].(map[string]any)["id"].(string)
}

// TestGetPerson_EventNotesFromGedcom: the NOTEs under BIRT and DEAT are
// returned as birth_notes and death_notes (#1718).
func TestGetPerson_EventNotesFromGedcom(t *testing.T) {
	server := setupBranchTestServer()
	person := readRecord(t, server, onlyPersonPath(t, server, eventNotesGedcom))

	if notes, _ := person["death_notes"].(string); !strings.Contains(notes, "Drowned") {
		t.Errorf("death_notes = %q, want it to contain %q", notes, "Drowned")
	}
	if notes, _ := person["birth_notes"].(string); notes != "No baptism found." {
		t.Errorf("birth_notes = %q, want %q", notes, "No baptism found.")
	}
}

// TestGetPerson_NoEventNotesOmitted: a person without them has neither key.
func TestGetPerson_NoEventNotesOmitted(t *testing.T) {
	server := setupBranchTestServer()
	person := readRecord(t, server, onlyPersonPath(t, server,
		"0 HEAD\n1 GEDC\n2 VERS 5.5\n0 @I1@ INDI\n1 NAME Ann /Lee/\n1 BIRT\n2 DATE 1900\n0 TRLR\n"))

	for _, key := range []string{"birth_notes", "death_notes"} {
		if v, ok := person[key]; ok {
			t.Errorf("%s = %v, want it omitted", key, v)
		}
	}
}

// TestUpdatePerson_EventNotes: an editor sets and clears the notes through the
// person update, and the update's response carries them.
func TestUpdatePerson_EventNotes(t *testing.T) {
	tests := []struct {
		name       string
		members    string
		wantBirth  any // nil: omitted
		wantDeath  any
		wantStatus int
	}{
		{"set both", `"birth_notes":"Born at sea","death_notes":"Drowned off Cork",`, "Born at sea", "Drowned off Cork", http.StatusOK},
		{"omitted keeps them", `"notes":"x",`, "No baptism found.", "Drowned", http.StatusOK},
		{"null clears", `"birth_notes":null,`, nil, "Drowned", http.StatusOK},
		{"empty clears", `"death_notes":"",`, "No baptism found.", nil, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := setupBranchTestServer()
			path := onlyPersonPath(t, server, eventNotesGedcom)

			status, resp := putRecord(t, server, path, tt.members)
			if status != tt.wantStatus {
				t.Fatalf("PUT status = %d, want %d: %v", status, tt.wantStatus, resp)
			}
			for _, got := range []map[string]any{resp, readRecord(t, server, path)} {
				if got["birth_notes"] != tt.wantBirth || got["death_notes"] != tt.wantDeath {
					t.Errorf("birth_notes, death_notes = %v, %v; want %v, %v",
						got["birth_notes"], got["death_notes"], tt.wantBirth, tt.wantDeath)
				}
			}
		})
	}
}

// TestUpdatePerson_EventNotesSurviveGedcomRoundTrip: notes an editor changed
// are exported as the BIRT and DEAT NOTEs and read back on re-import.
func TestUpdatePerson_EventNotesSurviveGedcomRoundTrip(t *testing.T) {
	server := setupBranchTestServer()
	path := onlyPersonPath(t, server, eventNotesGedcom)
	if status, resp := putRecord(t, server, path,
		`"birth_notes":"Born at sea\nper family Bible","death_notes":"Drowned off Cork",`); status != http.StatusOK {
		t.Fatalf("PUT status = %d: %v", status, resp)
	}

	rec := do(t, server, http.MethodGet, "/api/v1/gedcom/export", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("export status = %d: %s", rec.Code, rec.Body.String())
	}

	reimported := setupBranchTestServer()
	person := readRecord(t, reimported, onlyPersonPath(t, reimported, rec.Body.String()))
	if person["birth_notes"] != "Born at sea\nper family Bible" || person["death_notes"] != "Drowned off Cork" {
		t.Errorf("after round trip birth_notes, death_notes = %q, %q; want the edited notes\nexport:\n%s",
			person["birth_notes"], person["death_notes"], rec.Body.String())
	}
}

// TestCreatePerson_EventNotes: a create carries the birth and death notes,
// returned by the create and by a later read (#1947).
func TestCreatePerson_EventNotes(t *testing.T) {
	tests := []struct {
		name      string
		members   string
		wantBirth any // nil: omitted
		wantDeath any
	}{
		{"both", `"birth_notes":"Born at sea","death_notes":"Drowned off Cork",`, "Born at sea", "Drowned off Cork"},
		{"birth only", `"birth_notes":"No baptism found.",`, "No baptism found.", nil},
		{"empty is none", `"birth_notes":"","death_notes":"",`, nil, nil},
		{"omitted", ``, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := setupBranchTestServer()
			rec := do(t, server, http.MethodPost, "/api/v1/persons", `{`+tt.members+`"given_name":"Patrick"}`)
			if rec.Code != http.StatusCreated {
				t.Fatalf("POST status = %d: %s", rec.Code, rec.Body.String())
			}
			created := decodeJSON(t, rec)
			for _, got := range []map[string]any{created, readRecord(t, server, "/api/v1/persons/"+created["id"].(string))} {
				if got["birth_notes"] != tt.wantBirth || got["death_notes"] != tt.wantDeath {
					t.Errorf("birth_notes, death_notes = %v, %v; want %v, %v",
						got["birth_notes"], got["death_notes"], tt.wantBirth, tt.wantDeath)
				}
			}
		})
	}
}

// TestCreatePerson_EventNotesSurviveGedcomRoundTrip: notes given at create,
// even with no birth or death date or place, are exported as the BIRT and DEAT
// NOTEs and read back on re-import (#1947).
func TestCreatePerson_EventNotesSurviveGedcomRoundTrip(t *testing.T) {
	server := setupBranchTestServer()
	rec := do(t, server, http.MethodPost, "/api/v1/persons",
		`{"given_name":"Patrick","birth_notes":"Born at sea\nper family Bible","death_notes":"Drowned off Cork"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST status = %d: %s", rec.Code, rec.Body.String())
	}

	export := do(t, server, http.MethodGet, "/api/v1/gedcom/export", "")
	if export.Code != http.StatusOK {
		t.Fatalf("export status = %d: %s", export.Code, export.Body.String())
	}

	reimported := setupBranchTestServer()
	person := readRecord(t, reimported, onlyPersonPath(t, reimported, export.Body.String()))
	if person["birth_notes"] != "Born at sea\nper family Bible" || person["death_notes"] != "Drowned off Cork" {
		t.Errorf("after round trip birth_notes, death_notes = %q, %q; want the created notes\nexport:\n%s",
			person["birth_notes"], person["death_notes"], export.Body.String())
	}
}
