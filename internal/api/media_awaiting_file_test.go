package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/cacack/my-family/internal/api"
)

// awaitingFile is one entry of GET /media/awaiting-file.
type awaitingFile struct{ title, ownerType, ownerID, ownerName string }

// listAwaitingFile requests the list with query and returns its entries and
// total.
func listAwaitingFile(t *testing.T, server *api.Server, query string) ([]awaitingFile, float64) {
	t.Helper()
	rec := do(t, server, http.MethodGet, "/api/v1/media/awaiting-file"+query, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET awaiting-file%s: %d %s", query, rec.Code, rec.Body)
	}
	body := decodeJSON(t, rec)
	var entries []awaitingFile
	for _, item := range body["items"].([]any) {
		entry := item.(map[string]any)
		media := entry["media"].(map[string]any)
		if media["has_content"] != false {
			t.Errorf("%v is listed with content", media["title"])
		}
		entries = append(entries, awaitingFile{media["title"].(string), media["entity_type"].(string), media["entity_id"].(string), entry["owner_name"].(string)})
	}
	return entries, body["total"].(float64)
}

func titlesOf(entries []awaitingFile) []string {
	titles := []string{}
	for _, e := range entries {
		titles = append(titles, e.title)
	}
	slices.Sort(titles)
	return titles
}

// TestListMediaAwaitingFile lists an import's references on a person, a family
// and a source, but not an uploaded file, in pages and on a branch.
func TestListMediaAwaitingFile(t *testing.T) {
	server := setupBranchTestServer()
	send := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}
	req, err := createMultipartRequest("/api/v1/gedcom/import", "file", "waiting.ged", []byte(`0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @M1@ OBJE
1 FILE portrait.jpg
2 FORM jpg
2 TITL Portrait
0 @M2@ OBJE
1 FILE wedding.jpg
2 FORM jpg
2 TITL Wedding
0 @M3@ OBJE
1 FILE page.jpg
2 FORM jpg
2 TITL Page
0 @S1@ SOUR
1 TITL Parish register
1 OBJE @M3@
0 @I1@ INDI
1 NAME Ada /Waiting/
1 DEAT Y
1 FAMS @F1@
1 OBJE @M1@
0 @I2@ INDI
1 NAME Ben /Waiting/
1 DEAT Y
1 FAMS @F1@
0 @F1@ FAM
1 HUSB @I2@
1 WIFE @I1@
1 OBJE @M2@
0 TRLR
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec := send(req); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}

	entries, total := listAwaitingFile(t, server, "")
	if total != 3 || !slices.Equal(titlesOf(entries), []string{"Page", "Portrait", "Wedding"}) {
		t.Fatalf("awaiting a file = %+v of %v, want the 3 references", entries, total)
	}
	owners := map[string][2]string{"Page": {"source", "Parish register"}, "Portrait": {"person", "Ada Waiting"}, "Wedding": {"family", "Ben Waiting & Ada Waiting"}}
	paths := map[string]string{"person": "persons", "family": "families", "source": "sources"}
	var ada string
	for _, e := range entries {
		if got := [2]string{e.ownerType, e.ownerName}; got != owners[e.title] {
			t.Errorf("%s is of %v, want %v", e.title, got, owners[e.title])
		}
		if rec := do(t, server, http.MethodGet, "/api/v1/"+paths[e.ownerType]+"/"+e.ownerID, ""); rec.Code != http.StatusOK {
			t.Errorf("%s: owner %s %s = %d, want it found", e.title, e.ownerType, e.ownerID, rec.Code)
		}
		if e.ownerType == "person" {
			ada = e.ownerID
		}
	}

	// An uploaded file is not listed.
	req, err = createMultipartRequest("/api/v1/persons/"+ada+"/media", "file", "photo.jpg", createTestJPEGImage(), map[string]string{"title": "Uploaded"})
	if err != nil {
		t.Fatal(err)
	}
	if rec := send(req); rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	if entries, total = listAwaitingFile(t, server, ""); total != 3 || len(entries) != 3 {
		t.Errorf("after an upload = %+v of %v, want the 3 references", entries, total)
	}

	// Pages hold each item once, and every page the whole count.
	var paged []awaitingFile
	for offset := range 3 {
		page, total := listAwaitingFile(t, server, fmt.Sprintf("?limit=1&offset=%d", offset))
		if total != 3 || len(page) != 1 {
			t.Errorf("page %d = %+v of %v, want 1 of 3", offset, page, total)
		}
		paged = append(paged, page...)
	}
	if !slices.Equal(paged, entries) {
		t.Errorf("pages = %+v, want %+v", paged, entries)
	}

	// Paging values outside the spec's bounds are held to them.
	for query, want := range map[string]int{"?limit=0": 1, "?limit=-1": 1, "?offset=-1": 3, "?limit=9223372036854775807&offset=1": 2, "?offset=9223372036854775807": 0} {
		if page, total := listAwaitingFile(t, server, query); total != 3 || len(page) != want {
			t.Errorf("%s = %d of %v, want %d of 3", query, len(page), total, want)
		}
	}

	// A branch lists its own view, and the mainline stays as it was.
	branch := createBranch(t, server, "Without the portrait")
	media := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/persons/"+ada+"/media", ""))["items"].([]any)
	for _, item := range media {
		if m := item.(map[string]any); m["title"] == "Portrait" {
			path := fmt.Sprintf("/api/v1/media/%s?version=%v&branch=%s", m["id"], m["version"], branch)
			if rec := do(t, server, http.MethodDelete, path, ""); rec.Code != http.StatusNoContent {
				t.Fatalf("delete on the branch: %d %s", rec.Code, rec.Body)
			}
		}
	}
	if entries, total := listAwaitingFile(t, server, "?branch="+branch); total != 2 || !slices.Equal(titlesOf(entries), []string{"Page", "Wedding"}) {
		t.Errorf("on the branch = %+v of %v, want Page and Wedding", entries, total)
	}
	if _, total := listAwaitingFile(t, server, ""); total != 3 {
		t.Errorf("on the mainline = %v, want 3", total)
	}
}

// TestListMediaAwaitingFile_Library: an item whose file is in the media library
// shows it, so it is neither listed nor counted, on any page.
func TestListMediaAwaitingFile_Library(t *testing.T) {
	dir := t.TempDir()
	writeLibraryFile(t, dir, "found.jpg", createTestJPEGImage())
	f := newLibraryFixture(t, dir, "a.jpg", "found.jpg", "b.jpg")
	entries, total := listAwaitingFile(t, f.server, "")
	if total != 2 || !slices.Equal(titlesOf(entries), []string{"a.jpg", "b.jpg"}) {
		t.Errorf("awaiting a file = %+v of %v, want a.jpg and b.jpg", entries, total)
	}
	last, total := listAwaitingFile(t, f.server, "?limit=1&offset=1")
	if total != 2 || !slices.Equal(last, entries[1:]) {
		t.Errorf("second page = %+v of %v, want %+v of 2", last, total, entries[1:])
	}
	writeLibraryFile(t, dir, "a.jpg", createTestJPEGImage())
	if entries, total := listAwaitingFile(t, f.server, ""); total != 1 || !slices.Equal(titlesOf(entries), []string{"b.jpg"}) {
		t.Errorf("once a.jpg is there = %+v of %v, want b.jpg", entries, total)
	}
}
