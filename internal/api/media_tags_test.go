package api_test

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/testutil/exiftest"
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

// sidewaysPortraitJPEG is a phone portrait as a camera stores it (#2024): a
// 300x200 landscape JPEG whose EXIF Orientation 6 turns it a quarter clockwise
// to display as 200x300.
func sidewaysPortraitJPEG() []byte {
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 300, 200)), nil)
	stored := buf.Bytes()
	// APP1 "Exif": a big-endian TIFF header and IFD0 with one SHORT entry,
	// Orientation (0x0112) = 6.
	exif := []byte{
		0xFF, 0xE1, 0x00, 0x22, 'E', 'x', 'i', 'f', 0, 0,
		'M', 'M', 0x00, 0x2A, 0x00, 0x00, 0x00, 0x08,
		0x00, 0x01, 0x01, 0x12, 0x00, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, 0x06, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00,
	}
	out := append([]byte{}, stored[:2]...)
	out = append(out, exif...)
	return append(out, stored[2:]...)
}

// TestMediaTag_EXIFRotatedPhoto saves a box on the lower part of a sideways-
// stored portrait, in the displayed frame the browser measures (ADR-015 §1),
// and reads the same box back.
func TestMediaTag_EXIFRotatedPhoto(t *testing.T) {
	t.Run("JPEG", func(t *testing.T) { testRotatedPhotoTag(t, "portrait.jpg", sidewaysPortraitJPEG()) })
	t.Run("PNG", func(t *testing.T) { testRotatedPhotoTag(t, "portrait.png", exiftest.PNG(t, 300, 200, 6)) })
}

func testRotatedPhotoTag(t *testing.T, filename string, file []byte) {
	t.Helper()
	server := setupBranchTestServer()
	ada := createPerson(t, server, "Ada", "Lovelace")
	req, err := createMultipartRequest("/api/v1/persons/"+ada+"/media", "file", filename, file,
		map[string]string{"title": "Portrait", "media_type": "photo"})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	tags := "/api/v1/media/" + decodeJSON(t, rec)["id"].(string) + "/tags"

	// Below the stored image's 200-pixel height, inside the displayed 300.
	rec = do(t, server, http.MethodPost, tags, fmt.Sprintf(`{"person_id":%q,"left":50,"top":200,"width":100,"height":100}`, ada))
	if rec.Code != http.StatusCreated {
		t.Fatalf("tag in the lower part: %d %s, want 201", rec.Code, rec.Body)
	}
	// Past the displayed 200-pixel width, though inside the stored 300.
	if rec := do(t, server, http.MethodPost, tags, `{"left":250,"top":0}`); rec.Code != http.StatusBadRequest {
		t.Errorf("tag past the displayed width: %d, want 400", rec.Code)
	}

	rec = do(t, server, http.MethodGet, tags, "")
	items := decodeJSON(t, rec)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("tags = %v, want one", items)
	}
	got := items[0].(map[string]any)
	for field, want := range map[string]float64{"left": 50, "top": 200, "width": 100, "height": 100} {
		if got[field] != want {
			t.Errorf("%s = %v, want %v", field, got[field], want)
		}
	}
}
