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

// TestListPersonMedia_Tagged lists a person's own items with the photos they
// are tagged in (#1846): each once, with their box, paged as one list.
func TestListPersonMedia_Tagged(t *testing.T) {
	server := setupBranchTestServer()
	ada := createPerson(t, server, "Ada", "Lovelace")
	bob := createPerson(t, server, "Bob", "Byron")
	own := uploadTestPhoto(t, server, ada)
	group := uploadTestPhoto(t, server, bob)
	untagged := uploadTestPhoto(t, server, bob)
	tag := func(photo, person, query string, left int) {
		t.Helper()
		rec := do(t, server, http.MethodPost, "/api/v1/media/"+photo+"/tags"+query,
			fmt.Sprintf(`{"person_id":%q,"left":%d,"top":5,"width":10,"height":10}`, person, left))
		if rec.Code != http.StatusCreated {
			t.Fatalf("tag: %d %s", rec.Code, rec.Body)
		}
	}
	tag(group, ada, "", 20)
	tag(group, ada, "", 40) // A second box: the photo is still listed once, with the first.
	tag(own, ada, "", 30)   // Owned and tagged: listed once.
	tag(group, bob, "", 60)

	list := func(path string) ([]map[string]any, float64) {
		t.Helper()
		rec := do(t, server, http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
		}
		body := decodeJSON(t, rec)
		var items []map[string]any
		for _, item := range body["items"].([]any) {
			items = append(items, item.(map[string]any))
		}
		return items, body["total"].(float64)
	}
	byID := func(items []map[string]any) map[string]map[string]any {
		out := make(map[string]map[string]any, len(items))
		for _, item := range items {
			out[item["id"].(string)] = item
		}
		return out
	}

	items, total := list("/api/v1/persons/" + ada + "/media")
	got := byID(items)
	if total != 2 || len(items) != 2 || got[own] == nil || got[group] == nil {
		t.Fatalf("Ada's media = %v (total %v), want her photo and the group photo once each", items, total)
	}
	for photo, left := range map[string]float64{own: 30, group: 20} {
		box, _ := got[photo]["tag"].(map[string]any)
		if box == nil || box["left"] != left || box["person_id"] != ada || box["person_name"] != "Ada Lovelace" {
			t.Errorf("tag on %s = %v, want Ada's first box at left %v", photo, got[photo]["tag"], left)
		}
	}

	// Two pages of one make the same list, in the same order.
	first, _ := list("/api/v1/persons/" + ada + "/media?limit=1")
	second, total := list("/api/v1/persons/" + ada + "/media?limit=1&offset=1")
	if len(first) != 1 || len(second) != 1 || total != 2 ||
		first[0]["id"] != items[0]["id"] || second[0]["id"] != items[1]["id"] {
		t.Errorf("pages = %v, %v (total %v), want %v split in two", first, second, total, items)
	}
	// Out-of-range paging is held to the spec's bounds rather than panicking.
	for _, query := range []string{"?offset=-1", "?limit=-5", "?limit=0", "?offset=9223372036854775807", "?limit=1000"} {
		if got, total := list("/api/v1/persons/" + ada + "/media" + query); total != 2 || len(got) > 2 {
			t.Errorf("%s = %v (total %v), want a bounded page of 2", query, got, total)
		}
	}
	if past, total := list("/api/v1/persons/" + ada + "/media?offset=5"); len(past) != 0 || total != 2 {
		t.Errorf("past the end = %v (total %v), want none of 2", past, total)
	}

	// Bob owns both his photos and is tagged in one; only that one has a box.
	items, total = list("/api/v1/persons/" + bob + "/media")
	got = byID(items)
	if total != 2 || got[group]["tag"] == nil || got[untagged]["tag"] != nil {
		t.Errorf("Bob's media = %v (total %v), want both photos, a box on the group photo only", items, total)
	}

	// A tag made on a branch lists the photo on that branch only.
	branch := createBranch(t, server, "faces")
	tag(untagged, ada, "?branch="+branch, 0)
	if items, total := list("/api/v1/persons/" + ada + "/media?branch=" + branch); total != 3 || byID(items)[untagged] == nil {
		t.Errorf("Ada's branch media = %v (total %v), want the branch-tagged photo too", items, total)
	}
	if _, total := list("/api/v1/persons/" + ada + "/media"); total != 2 {
		t.Errorf("Ada's main media total = %v, want 2", total)
	}
}
