package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestImportGedcom_SeparateNotes_API checks that the API returns the several
// NOTEs of a person, a name, a family, its marriage and a source as separate
// items in file order, beside the one text that joins them with a blank line,
// and that saving a person with that text unchanged keeps them apart (#1859).
func TestImportGedcom_SeparateNotes_API(t *testing.T) {
	server := setupImportTestServer(t)
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "notes.ged")
	_, _ = io.WriteString(part, "0 HEAD\n1 GEDC\n2 VERS 7.0\n"+
		"0 @I1@ INDI\n1 NAME John /Example/\n2 NOTE First name note.\n2 NOTE Second name note.\n"+
		"1 NOTE First note on the person.\n1 NOTE Second note on the person.\n"+
		"1 NOTE A note with a blank line.\n2 CONT\n2 CONT After the blank line.\n1 FAMS @F1@\n"+
		"0 @F1@ FAM\n1 HUSB @I1@\n1 MARR\n2 NOTE First marriage note.\n2 NOTE Second marriage note.\n"+
		"1 NOTE First family note.\n1 NOTE Second family note.\n"+
		"0 @S1@ SOUR\n1 TITL An example source\n1 NOTE First source note.\n1 NOTE Second source note.\n"+
		"0 TRLR\n")
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if rec := serve(req); rec.Code != http.StatusOK {
		t.Fatalf("import: %d: %s", rec.Code, rec.Body.String())
	}

	type noted struct {
		ID                string   `json:"id"`
		Version           int64    `json:"version"`
		Partner1ID        string   `json:"partner1_id"`
		Notes             string   `json:"notes"`
		NoteItems         []string `json:"note_items"`
		MarriageNotes     string   `json:"marriage_notes"`
		MarriageNoteItems []string `json:"marriage_note_items"`
	}
	get := func(path string, v any) {
		t.Helper()
		rec := serve(httptest.NewRequest(http.MethodGet, path, http.NoBody))
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), v) != nil {
			t.Fatalf("GET %s: %d: %s", path, rec.Code, rec.Body.String())
		}
	}
	check := func(what, text string, items []string, want ...string) {
		t.Helper()
		if !slices.Equal(items, want) {
			t.Errorf("%s note items = %q, want %q", what, items, want)
		}
		if wantText := strings.Join(want, "\n\n"); text != wantText {
			t.Errorf("%s notes = %q, want %q", what, text, wantText)
		}
	}

	var families struct{ Items []noted }
	get("/api/v1/families", &families)
	if len(families.Items) != 1 {
		t.Fatalf("families = %+v, want 1", families)
	}
	var family noted
	get("/api/v1/families/"+families.Items[0].ID, &family)
	check("family", family.Notes, family.NoteItems, "First family note.", "Second family note.")
	check("marriage", family.MarriageNotes, family.MarriageNoteItems, "First marriage note.", "Second marriage note.")

	personNotes := []string{"First note on the person.", "Second note on the person.",
		"A note with a blank line.\n\nAfter the blank line."}
	var person noted
	get("/api/v1/persons/"+family.Partner1ID, &person)
	check("person", person.Notes, person.NoteItems, personNotes...)

	var names struct{ Items []noted }
	get("/api/v1/persons/"+person.ID+"/names", &names)
	if len(names.Items) != 1 {
		t.Fatalf("names = %+v, want 1", names)
	}
	check("name", names.Items[0].Notes, names.Items[0].NoteItems, "First name note.", "Second name note.")

	var sources struct{ Sources []noted }
	get("/api/v1/sources", &sources)
	if len(sources.Sources) != 1 {
		t.Fatalf("sources = %+v, want 1", sources)
	}
	check("source list", sources.Sources[0].Notes, sources.Sources[0].NoteItems, "First source note.", "Second source note.")
	var source noted
	get("/api/v1/sources/"+sources.Sources[0].ID, &source)
	check("source", source.Notes, source.NoteItems, "First source note.", "Second source note.")

	// An edit form sends the notes back as the one text it was given.
	put := func(notes string, version int64) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"given_name": "John", "surname": "Example", "notes": notes, "version": version})
		req := httptest.NewRequest(http.MethodPut, "/api/v1/persons/"+person.ID, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if rec := serve(req); rec.Code != http.StatusOK {
			t.Fatalf("PUT person: %d: %s", rec.Code, rec.Body.String())
		}
	}
	put(person.Notes, person.Version)
	var saved noted
	get("/api/v1/persons/"+person.ID, &saved)
	check("person saved unchanged", saved.Notes, saved.NoteItems, personNotes...)

	// A changed text is the person's one note.
	edited := person.Notes + "\n\nAdded by hand."
	put(edited, saved.Version)
	get("/api/v1/persons/"+person.ID, &saved)
	check("person edited", saved.Notes, saved.NoteItems, edited)
}
