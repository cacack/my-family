package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
)

// conflictNotesGedcom holds two NOTEs on each of three people, and on an
// individual's and a couple's LDS ordinance.
const conflictNotesGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME Patrick /Walsh/
1 NOTE Base one.
1 NOTE Base two.
1 BAPL
2 DATE 1900
2 NOTE Ord one.
2 NOTE Ord two.
1 FAMS @F1@
0 @I2@ INDI
1 NAME Paddy /Walsh/
1 NOTE Branch one.
1 NOTE Branch two.
0 @I3@ INDI
1 NAME Pat /Walsh/
1 NOTE Main one.
1 NOTE Main two.
0 @F1@ FAM
1 HUSB @I1@
1 SLGS
2 DATE 1901
2 NOTE Seal one.
2 NOTE Seal two.
0 TRLR
`

// importConflictNotes imports conflictNotesGedcom and returns the people's IDs
// by given name.
func importConflictNotes(t *testing.T, server *api.Server) map[string]string {
	t.Helper()
	importGEDCOMText(t, server, conflictNotesGedcom)
	ids := map[string]string{}
	for _, p := range objects(t, readRecord(t, server, "/api/v1/persons"), "items") {
		ids[p["given_name"].(string)] = p["id"].(string)
	}
	return ids
}

// takeNotesOf merges merged into survivor with merged's notes, on a branch
// unless branchID is "". An edit stores one note, so this is how a side of a
// conflict comes to hold several.
func takeNotesOf(t *testing.T, server *api.Server, branchID, survivor, merged string) {
	t.Helper()
	scope := ""
	if branchID != "" {
		scope = "?branch=" + branchID
	}
	version := func(id string) any { return readRecord(t, server, "/api/v1/persons/"+id+scope)["version"] }
	callJSON(t, server, http.MethodPost, "/api/v1/persons/merge"+scope, fmt.Sprintf(
		`{"survivor_id":%q,"merged_id":%q,"survivor_version":%v,"merged_version":%v,"field_resolution":{"notes":"merged"}}`,
		survivor, merged, version(survivor), version(merged)), http.StatusOK)
}

// wantNotesValues fails unless one of a conflict's fields is notes, with want's
// values.
func wantNotesValues(t *testing.T, fields []map[string]any, want map[string]string) {
	t.Helper()
	for _, f := range fields {
		if f["field"] != "notes" {
			continue
		}
		for key, value := range want {
			if f[key] != value {
				t.Errorf("notes %s = %q, want %q", key, f[key], value)
			}
		}
		return
	}
	t.Errorf("no notes among the fields %v", fields)
}

// TestCompareBranch_SeveralNotes: a merge conflict shows each side's several
// notes separated by a blank line (#2284).
func TestCompareBranch_SeveralNotes(t *testing.T) {
	tests := []struct {
		name       string
		change     func(t *testing.T, server *api.Server, branchID string, ids map[string]string)
		wantBranch string
		wantMain   string
	}{
		{"at the fork", func(t *testing.T, server *api.Server, branchID string, ids map[string]string) {
			editPerson(t, server, branchID, ids["Patrick"], map[string]any{"notes": "Branch note."})
			editPerson(t, server, "", ids["Patrick"], map[string]any{"notes": "Main note."})
		}, "Branch note.", "Main note."},
		{"on every side", func(t *testing.T, server *api.Server, branchID string, ids map[string]string) {
			takeNotesOf(t, server, branchID, ids["Patrick"], ids["Paddy"])
			takeNotesOf(t, server, "", ids["Patrick"], ids["Pat"])
		}, "Branch one.\n\nBranch two.", "Main one.\n\nMain two."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := setupBranchTestServer()
			ids := importConflictNotes(t, server)
			branchID := createBranch(t, server, "Walsh theory")
			tt.change(t, server, branchID, ids)

			rec := do(t, server, http.MethodGet, "/api/v1/branches/"+branchID+"/compare", "")
			wantNoSeparator(t, "compare", rec)
			for _, c := range objects(t, decodeJSON(t, rec), "conflicts") {
				if c["stream_id"] == ids["Patrick"] {
					wantNotesValues(t, objects(t, c, "field_values"), map[string]string{
						"base_value": "Base one.\n\nBase two.", "branch_value": tt.wantBranch, "main_value": tt.wantMain,
					})
					return
				}
			}
			t.Errorf("no conflict on the person: %s", rec.Body.String())
		})
	}
}

// TestRevertBranchMerge_SeveralNotes: a conflict of a merge revert shows
// several notes separated by a blank line, in the precheck and the refusal
// (#2284).
func TestRevertBranchMerge_SeveralNotes(t *testing.T) {
	server := setupBranchTestServer()
	ids := importConflictNotes(t, server)
	branchID := createBranch(t, server, "Walsh theory")
	editPerson(t, server, branchID, ids["Patrick"], map[string]any{"notes": "Branch note."})
	mergeBranch(t, server, branchID)
	takeNotesOf(t, server, "", ids["Patrick"], ids["Pat"])

	precheck := do(t, server, http.MethodPost, revertPath(branchID)+"/precheck", "")
	wantNoSeparator(t, "precheck", precheck)
	refusal := do(t, server, http.MethodPost, revertPath(branchID), "")
	if refusal.Code != http.StatusConflict {
		t.Fatalf("revert: status = %d: %s", refusal.Code, refusal.Body.String())
	}
	for what, body := range map[string]map[string]any{"precheck": decodeJSON(t, precheck), "refusal": decodeJSON(t, refusal)} {
		conflicts := objects(t, body, "conflicts")
		if len(conflicts) != 1 {
			t.Fatalf("%s conflicts = %v, want one", what, conflicts)
		}
		wantNotesValues(t, objects(t, conflicts[0], "fields"), map[string]string{
			"before_value": "Base one.\n\nBase two.", "after_value": "Branch note.", "now_value": "Main one.\n\nMain two.",
		})
	}
}

// TestLDSOrdinances_SeveralNotes: every LDS ordinance response gives several
// notes separated by a blank line (#2284).
func TestLDSOrdinances_SeveralNotes(t *testing.T) {
	server := setupBranchTestServer()
	person := importConflictNotes(t, server)["Patrick"]
	family := objects(t, readRecord(t, server, "/api/v1/families"), "items")[0]["id"].(string)

	var ordinance string
	for path, want := range map[string]string{
		"/api/v1/persons/" + person + "/lds-ordinances":  "Ord one.\n\nOrd two.",
		"/api/v1/families/" + family + "/lds-ordinances": "Seal one.\n\nSeal two.",
	} {
		rec := do(t, server, http.MethodGet, path, "")
		wantNoSeparator(t, path, rec)
		var listed []map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		if len(listed) != 1 || listed[0]["notes"] != want {
			t.Fatalf("GET %s = %v, want one ordinance with notes %q", path, listed, want)
		}
		if strings.HasPrefix(path, "/api/v1/persons/") {
			ordinance = "/api/v1/lds-ordinances/" + listed[0]["id"].(string)
		}
	}

	wantNoSeparator(t, "the list", do(t, server, http.MethodGet, "/api/v1/lds-ordinances", ""))
	if got := readRecord(t, server, ordinance)["notes"]; got != "Ord one.\n\nOrd two." {
		t.Errorf("GET notes = %q", got)
	}
	code, updated := putRecord(t, server, ordinance, `"place":"Salt Lake City",`)
	if code != http.StatusOK || updated["notes"] != "Ord one.\n\nOrd two." {
		t.Errorf("PUT = %d, notes %q", code, updated["notes"])
	}
	// The stored notes stay apart.
	wantOneNoteEach(t, server, "Ord", "Seal")
}
