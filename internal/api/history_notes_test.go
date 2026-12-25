package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/domain"
)

// severalNotesGedcom holds two NOTEs in each notes field a rollback restores.
const severalNotesGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME Patrick /Walsh/
1 BIRT
2 DATE 1838
2 NOTE Birth one.
2 NOTE Birth two.
2 SOUR @S1@
3 PAGE 12
3 NOTE Analysis one.
3 NOTE Analysis two.
1 DEAT
2 DATE 1890
2 NOTE Death one.
2 NOTE Death two.
1 NOTE Person one.
1 NOTE Person two.
0 @S1@ SOUR
1 TITL Parish register
1 NOTE Source one.
1 NOTE Source two.
0 TRLR
`

// wantNoSeparator fails when a response holds a note separator, which JSON
// writes as \u001e.
func wantNoSeparator(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: status = %d: %s", what, rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `\u001e`) || strings.Contains(rec.Body.String(), domain.NoteSeparator) {
		t.Errorf("%s holds a note separator: %s", what, rec.Body.String())
	}
}

// wantOneNoteEach fails unless the export writes "<topic> one." and
// "<topic> two." as a NOTE each.
func wantOneNoteEach(t *testing.T, server *api.Server, topics ...string) {
	t.Helper()
	export := exportGedcomText(t, server)
	for _, topic := range topics {
		for _, n := range []string{"one", "two"} {
			if want := fmt.Sprintf("NOTE %s %s.\n", topic, n); strings.Count(strings.ReplaceAll(export, "\r\n", "\n"), want) != 1 {
				t.Errorf("export does not hold %q once:\n%s", want, export)
			}
		}
	}
}

// TestHistoryAndRollback_SeveralNotes: the history and a rollback's response
// show several stored notes separated by a blank line, and the rollback
// restores them as separate notes (#1941).
func TestHistoryAndRollback_SeveralNotes(t *testing.T) {
	server := setupBranchTestServer()
	personPath := onlyPersonPath(t, server, severalNotesGedcom)
	source := readRecord(t, server, "/api/v1/sources")["sources"].([]any)[0].(map[string]any)["id"].(string)
	sourcePath := "/api/v1/sources/" + source
	citation := readRecord(t, server, sourcePath+"/citations")["citations"].([]any)[0].(map[string]any)["id"].(string)

	tests := []struct {
		path    string
		history string // the change log that shows the record's changes
		topics  map[string]string
	}{
		{personPath, personPath + "/history", map[string]string{"notes": "Person", "birth_notes": "Birth", "death_notes": "Death"}},
		{sourcePath, sourcePath + "/history", map[string]string{"notes": "Source"}},
		{"/api/v1/citations/" + citation, "/api/v1/history?entity_type=citation", map[string]string{"analysis": "Analysis"}},
	}
	for _, tt := range tests {
		imported := readRecord(t, server, tt.path)["version"]
		edit := map[string]any{"version": imported}
		var topics []string
		for field, topic := range tt.topics {
			edit[field] = "Edited."
			topics = append(topics, topic)
		}
		body, _ := json.Marshal(edit)
		if rec := do(t, server, http.MethodPut, tt.path, string(body)); rec.Code != http.StatusOK {
			t.Fatalf("PUT %s: status = %d: %s", tt.path, rec.Code, rec.Body.String())
		}

		rec := do(t, server, http.MethodPost, tt.path+"/rollback", fmt.Sprintf(`{"target_version":%v}`, imported))
		wantNoSeparator(t, "rollback of "+tt.path, rec)
		restored := decodeJSON(t, rec)["changes"].(map[string]any)

		history := do(t, server, http.MethodGet, tt.history, "")
		wantNoSeparator(t, tt.history, history)
		for field, topic := range tt.topics {
			want := topic + " one.\n\n" + topic + " two."
			if restored[field] != want {
				t.Errorf("rollback of %s: %s = %q, want %q", tt.path, field, restored[field], want)
			}
			// The edit replaced the notes and the rollback brought them back.
			var replaced, broughtBack bool
			for _, item := range decodeJSON(t, history)["items"].([]any) {
				changes, _ := item.(map[string]any)["changes"].(map[string]any)
				change, _ := changes[field].(map[string]any)
				replaced = replaced || change["old_value"] == want
				broughtBack = broughtBack || change["new_value"] == want
			}
			if !replaced || !broughtBack {
				t.Errorf("%s: %s %q as an old value: %v, as a new value: %v, want both", tt.history, field, want, replaced, broughtBack)
			}
		}
		wantOneNoteEach(t, server, topics...)
	}
}

// TestRollback_KeepsAMergesNotesSeparate: a rollback to a person merge
// restores the notes it joined as a NOTE each (#1941).
func TestRollback_KeepsAMergesNotesSeparate(t *testing.T) {
	server := setupBranchTestServer()
	create := func(notes string) (id string, version any) {
		t.Helper()
		rec := do(t, server, http.MethodPost, "/api/v1/persons", fmt.Sprintf(`{"given_name":"Pat","surname":"Walsh","birth_date":"1838","birth_notes":%q}`, notes))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create: status = %d: %s", rec.Code, rec.Body.String())
		}
		person := decodeJSON(t, rec)
		return person["id"].(string), person["version"]
	}
	survivor, survivorVersion := create("Birth one.")
	merged, mergedVersion := create("Birth two.")
	rec := do(t, server, http.MethodPost, "/api/v1/persons/merge", fmt.Sprintf(
		`{"survivor_id":%q,"merged_id":%q,"survivor_version":%v,"merged_version":%v}`, survivor, merged, survivorVersion, mergedVersion))
	if rec.Code != http.StatusOK {
		t.Fatalf("merge: status = %d: %s", rec.Code, rec.Body.String())
	}
	path := "/api/v1/persons/" + survivor
	target := readRecord(t, server, path)["version"]
	if code, resp := putRecord(t, server, path, `"birth_notes":"Edited.",`); code != http.StatusOK {
		t.Fatalf("PUT: status = %d: %v", code, resp)
	}

	wantNoSeparator(t, "rollback", do(t, server, http.MethodPost, path+"/rollback", fmt.Sprintf(`{"target_version":%v}`, target)))
	wantNoSeparator(t, "history", do(t, server, http.MethodGet, path+"/history", ""))
	wantOneNoteEach(t, server, "Birth")
}
