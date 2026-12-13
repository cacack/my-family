package api_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
)

// uploadPortrait uploads a JPEG titled Portrait to person personID and
// returns the new item.
func uploadPortrait(t *testing.T, server *api.Server, personID string, file []byte) map[string]any {
	t.Helper()
	req, err := createMultipartRequest("/api/v1/persons/"+personID+"/media", "file", "doe_city-directory_1923.jpg", file,
		map[string]string{"title": "City directory", "description": "1923 page", "media_type": "document"})
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d: %s", rec.Code, rec.Body.String())
	}
	return decodeJSON(t, rec)
}

// linkTo links media id to the owner entityType/entityID.
func linkTo(t *testing.T, server *api.Server, id, entityType, entityID string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, server, http.MethodPost, "/api/v1/media/"+id+"/links", fmt.Sprintf(`{"entity_type":%q,"entity_id":%q}`, entityType, entityID))
}

// TestLinkMedia links one uploaded file to a second person, a family and a
// source (#1868): each owner's gallery shows it with its file and thumbnail,
// the links list names every owner, and an edit of any item reaches them all.
func TestLinkMedia(t *testing.T) {
	server := setupTestServer()
	john := createPerson(t, server, "John", "Doe")
	jane := createPerson(t, server, "Jane", "Roe")
	family := createFamily(t, server, john, jane)
	source := createSource(t, server, "City directory 1923")
	file := createTestJPEGImage()
	item := uploadPortrait(t, server, john, file)
	id := item["id"].(string)

	rec := linkTo(t, server, id, "person", jane)
	if rec.Code != http.StatusCreated {
		t.Fatalf("link status = %d: %s", rec.Code, rec.Body.String())
	}
	linked := decodeJSON(t, rec)
	linkedID := linked["id"].(string)
	if linkedID == id || linked["entity_id"] != jane || linked["title"] != "City directory" || linked["description"] != "1923 page" ||
		linked["has_content"] != true || linked["has_thumbnail"] != true || linked["filename"] != "doe_city-directory_1923.jpg" {
		t.Errorf("linked item = %v; want a new item of Jane's sharing the title, description and file", linked)
	}
	for _, owner := range [][2]string{{"family", family}, {"source", source}} {
		if rec := linkTo(t, server, id, owner[0], owner[1]); rec.Code != http.StatusCreated {
			t.Fatalf("link to %s status = %d: %s", owner[0], rec.Code, rec.Body.String())
		}
	}

	// Each gallery shows the file.
	for _, path := range []string{"/persons/" + jane, "/families/" + family, "/sources/" + source} {
		items := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1"+path+"/media", ""))["items"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["has_content"] != true {
			t.Errorf("%s media = %v, want the linked item with content", path, items)
		}
	}
	content := do(t, server, http.MethodGet, "/api/v1/media/"+linkedID+"/content", "")
	if content.Code != http.StatusOK || !bytes.Equal(content.Body.Bytes(), file) {
		t.Errorf("linked content = %d with %d bytes, want 200 with the uploaded %d", content.Code, content.Body.Len(), len(file))
	}
	if thumb := do(t, server, http.MethodGet, "/api/v1/media/"+linkedID+"/thumbnail", ""); thumb.Code != http.StatusOK || thumb.Body.Len() == 0 {
		t.Errorf("linked thumbnail = %d with %d bytes, want 200 with one", thumb.Code, thumb.Body.Len())
	}

	// The links name every owner, the item's own first.
	links := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/media/"+linkedID+"/links", ""))["items"].([]any)
	var names []string
	for _, l := range links {
		names = append(names, l.(map[string]any)["name"].(string))
	}
	if got, want := strings.Join(names, "; "), "Jane Roe; John Doe; John Doe & Jane Roe; City directory 1923"; got != want {
		t.Errorf("links = %q, want %q", got, want)
	}

	// Editing the linked item's title changes it for every owner.
	edited := do(t, server, http.MethodPut, "/api/v1/media/"+linkedID, fmt.Sprintf(`{"title":"Directory page","version":%v}`, linked["version"]))
	if edited.Code != http.StatusOK || decodeJSON(t, edited)["has_content"] != true {
		t.Fatalf("edit = %d %s, want 200 with content", edited.Code, edited.Body.String())
	}
	if got := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/media/"+id, ""))["title"]; got != "Directory page" {
		t.Errorf("John's item title = %v, want the edit", got)
	}

	// The export writes one OBJE record linked from every owner.
	export := do(t, server, http.MethodGet, "/api/v1/gedcom/export", "").Body.String()
	if n := strings.Count(export, " OBJE\n"); n != 1 {
		t.Errorf("export has %d OBJE records, want 1:\n%s", n, export)
	}
}

// TestLinkMedia_Refusals: an owner that already shows the item, an unknown
// item or owner, an unknown or missing owner type, a missing body and a
// ?branch= scope are refused.
func TestLinkMedia_Refusals(t *testing.T) {
	server := setupBranchTestServer()
	john := createPerson(t, server, "John", "Doe")
	jane := createPerson(t, server, "Jane", "Roe")
	id := uploadPortrait(t, server, john, createTestJPEGImage())["id"].(string)
	branchID := createBranch(t, server, "Research")
	unknown := "00000000-0000-0000-0000-000000000001"

	tests := []struct {
		name, path, body string
		wantStatus       int
		wantCode         string
	}{
		{"own owner", "/api/v1/media/" + id + "/links", `{"entity_type":"person","entity_id":"` + john + `"}`, http.StatusConflict, "already_linked"},
		{"unknown item", "/api/v1/media/" + unknown + "/links", `{"entity_type":"person","entity_id":"` + jane + `"}`, http.StatusNotFound, "not_found"},
		{"unknown owner", "/api/v1/media/" + id + "/links", `{"entity_type":"family","entity_id":"` + unknown + `"}`, http.StatusNotFound, "not_found"},
		{"unknown owner type", "/api/v1/media/" + id + "/links", `{"entity_type":"place","entity_id":"` + jane + `"}`, http.StatusBadRequest, "bad_request"},
		{"missing owner type", "/api/v1/media/" + id + "/links", `{"entity_id":"` + jane + `"}`, http.StatusBadRequest, "bad_request"},
		{"branch", "/api/v1/media/" + id + "/links?branch=" + branchID, `{"entity_type":"person","entity_id":"` + jane + `"}`, http.StatusConflict, "link_mainline_only"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, server, http.MethodPost, tt.path, tt.body)
			if rec.Code != tt.wantStatus || decodeJSON(t, rec)["code"] != tt.wantCode {
				t.Errorf("status = %d %s, want %d %s", rec.Code, rec.Body.String(), tt.wantStatus, tt.wantCode)
			}
		})
	}
	if items := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/persons/"+jane+"/media", ""))["items"].([]any); len(items) != 0 {
		t.Errorf("Jane's media = %v, want none after the refusals", items)
	}
	if rec := do(t, server, http.MethodGet, "/api/v1/media/"+unknown+"/links", ""); rec.Code != http.StatusNotFound {
		t.Errorf("links of an unknown item = %d, want 404", rec.Code)
	}
}

// TestDeleteMedia_LinkedItem: deleting a linked item unlinks it from its own
// owner only, and the others keep the file, even when it is the item the file
// was uploaded to; everywhere=true deletes it from every owner (#1868).
func TestDeleteMedia_LinkedItem(t *testing.T) {
	server := setupTestServer()
	john := createPerson(t, server, "John", "Doe")
	jane := createPerson(t, server, "Jane", "Roe")
	jim := createPerson(t, server, "Jim", "Doe")
	file := createTestJPEGImage()
	item := uploadPortrait(t, server, john, file)
	id := item["id"].(string)
	janeItem := decodeJSON(t, linkTo(t, server, id, "person", jane))
	jimItem := decodeJSON(t, linkTo(t, server, id, "person", jim))

	// Unlink John, who holds the uploaded file.
	john0 := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/media/"+id, ""))
	if rec := do(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/media/%s?version=%v", id, john0["version"]), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("unlink status = %d: %s", rec.Code, rec.Body.String())
	}
	for _, other := range []map[string]any{janeItem, jimItem} {
		content := do(t, server, http.MethodGet, "/api/v1/media/"+other["id"].(string)+"/content", "")
		if content.Code != http.StatusOK || !bytes.Equal(content.Body.Bytes(), file) {
			t.Errorf("content of %v after the unlink = %d, want the file", other["entity_id"], content.Code)
		}
	}
	links := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/media/"+janeItem["id"].(string)+"/links", ""))["items"].([]any)
	if len(links) != 2 {
		t.Errorf("links after the unlink = %v, want Jane's and Jim's", links)
	}

	// Delete everywhere.
	jane0 := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/media/"+janeItem["id"].(string), ""))
	rec := do(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/media/%s?version=%v&everywhere=true", jane0["id"], jane0["version"]), "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete everywhere status = %d: %s", rec.Code, rec.Body.String())
	}
	for _, person := range []string{john, jane, jim} {
		if items := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/persons/"+person+"/media", ""))["items"].([]any); len(items) != 0 {
			t.Errorf("media of %s = %v, want none", person, items)
		}
	}
}
