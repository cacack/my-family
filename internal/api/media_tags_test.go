package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
)

// uploadTestPhoto uploads the 100x100 test JPEG to a person and returns its
// ID.
func uploadTestPhoto(t *testing.T, server *api.Server, personID string) string {
	t.Helper()
	req, err := createMultipartRequest("/api/v1/persons/"+personID+"/media", "file", "group.jpg", createTestJPEGImage(),
		map[string]string{"title": "Group", "media_type": "photo"})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	return decodeJSON(t, rec)["id"].(string)
}

// TestMediaTagHandlers covers each tag endpoint's answers (ADR-015).
func TestMediaTagHandlers(t *testing.T) {
	server := setupBranchTestServer()
	ada := createPerson(t, server, "Ada", "Lovelace")
	photo := uploadTestPhoto(t, server, ada)
	other := uploadTestPhoto(t, server, ada)
	tags := "/api/v1/media/" + photo + "/tags"
	expect := func(method, path, body string, want int) map[string]any {
		t.Helper()
		rec := do(t, server, method, path, body)
		if rec.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body, want)
		}
		if rec.Body.Len() == 0 {
			return nil
		}
		return decodeJSON(t, rec)
	}

	created := expect(http.MethodPost, tags, fmt.Sprintf(`{"person_id":%q,"left":10,"top":10,"width":20}`, ada), http.StatusCreated)
	tag := created["id"].(string)
	if created["person_name"] != "Ada Lovelace" || created["width"] != float64(20) {
		t.Errorf("created = %v", created)
	}
	expect(http.MethodPost, tags, `{"left":100,"top":0}`, http.StatusBadRequest)
	expect(http.MethodPost, "/api/v1/media/"+uuid.NewString()+"/tags", `{"left":0,"top":0}`, http.StatusNotFound)

	list := expect(http.MethodGet, tags, "", http.StatusOK)
	if list["total"] != float64(1) {
		t.Errorf("list = %v, want one tag", list)
	}
	expect(http.MethodGet, "/api/v1/media/"+uuid.NewString()+"/tags", "", http.StatusNotFound)

	updated := expect(http.MethodPut, tags+"/"+tag, `{"person_id":null,"width":null,"version":1}`, http.StatusOK)
	if _, named := updated["person_id"]; named || updated["width"] != nil || updated["version"] != float64(2) {
		t.Errorf("updated = %v, want an unknown face to the right edge at version 2", updated)
	}
	expect(http.MethodPut, tags+"/"+tag, `{"left":1,"version":1}`, http.StatusConflict)
	expect(http.MethodPut, tags+"/"+tag, `{"left":100,"version":2}`, http.StatusBadRequest)
	expect(http.MethodPut, tags+"/"+uuid.NewString(), `{"left":1,"version":2}`, http.StatusNotFound)
	expect(http.MethodPut, "/api/v1/media/"+other+"/tags/"+tag, `{"left":1,"version":2}`, http.StatusNotFound)

	// A branch's tag is its own until the merge.
	branch := createBranch(t, server, "faces")
	expect(http.MethodPost, tags+"?branch="+branch, `{"left":0,"top":0}`, http.StatusCreated)
	if got := expect(http.MethodGet, tags+"?branch="+branch, "", http.StatusOK); got["total"] != float64(2) {
		t.Errorf("branch list = %v, want two tags", got)
	}
	if got := expect(http.MethodGet, tags, "", http.StatusOK); got["total"] != float64(1) {
		t.Errorf("main list = %v, want one tag", got)
	}

	expect(http.MethodDelete, "/api/v1/media/"+other+"/tags/"+tag+"?version=2", "", http.StatusNotFound)
	expect(http.MethodDelete, tags+"/"+tag+"?version=1", "", http.StatusConflict)
	expect(http.MethodDelete, tags+"/"+tag+"?version=2", "", http.StatusNoContent)
	expect(http.MethodDelete, tags+"/"+tag+"?version=2", "", http.StatusNotFound)
}
