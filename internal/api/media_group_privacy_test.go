package api_test

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/repository"
)

// sharedMediaGedcom links one OBJE record from two dead people, so the import
// makes one media item for each (#1435).
const sharedMediaGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @M1@ OBJE
1 FILE photos/reunion.jpg
2 FORM jpg
2 TITL Reunion
0 @I1@ INDI
1 NAME Ada /Shared/
1 DEAT Y
1 OBJE @M1@
0 @I2@ INDI
1 NAME Bea /Shared/
1 DEAT Y
1 OBJE @M1@
0 TRLR
`

// TestMediaGroup_PrivateMarkHidesEveryCopyFromViewers marks the item of one
// person private and checks that a viewer sees the photo on neither person,
// while the owner still sees both copies, now private (#1478).
func TestMediaGroup_PrivateMarkHidesEveryCopyFromViewers(t *testing.T) {
	f, cookies := rolesFixture(t)
	owner, viewer := cookies[repository.RoleOwner], cookies[repository.RoleViewer]

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, _ := w.CreateFormFile("file", "shared.ged")
	_, _ = part.Write([]byte(sharedMediaGedcom))
	_ = w.Close()
	if rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/gedcom/import", body: body.String(), cookie: owner,
		header: map[string]string{"Content-Type": w.FormDataContentType()}}); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}

	persons := decode[map[string]any](t, f.do(t, request{method: http.MethodGet, path: "/api/v1/persons", cookie: owner}))
	var paths []string
	for _, p := range persons["items"].([]any) {
		paths = append(paths, "/api/v1/persons/"+p.(map[string]any)["id"].(string)+"/media")
	}
	if len(paths) != 2 {
		t.Fatalf("persons = %v, want 2", persons)
	}
	media := func(cookie *http.Cookie, path string) []any {
		t.Helper()
		rec := f.do(t, request{method: http.MethodGet, path: path, cookie: cookie})
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
		}
		return decode[map[string]any](t, rec)["items"].([]any)
	}
	for _, path := range paths {
		if got := media(viewer, path); len(got) != 1 {
			t.Fatalf("before: viewer %s = %v, want the photo", path, got)
		}
	}

	item := media(owner, paths[0])[0].(map[string]any)
	mark := fmt.Sprintf(`{"private":true,"version":%v}`, item["version"])
	if rec := f.do(t, request{method: http.MethodPut, path: "/api/v1/media/" + item["id"].(string), body: mark, cookie: owner}); rec.Code != http.StatusOK {
		t.Fatalf("mark private: %d %s", rec.Code, rec.Body)
	}

	for _, path := range paths {
		if got := media(viewer, path); len(got) != 0 {
			t.Errorf("viewer %s = %v, want no copy of the private photo", path, got)
		}
		got := media(owner, path)
		if len(got) != 1 || got[0].(map[string]any)["private"] != true {
			t.Errorf("owner %s = %v, want the photo marked private", path, got)
		}
	}
}

// TestMediaGroup_HiddenHolderFailsClosed pins the rule for a linked copy whose
// file is stored on an item whose owner a viewer may not see (#2045,
// ADR-008): the viewer sees the copy on the owner they may see as reference-only,
// with no content or thumbnail, and nothing names the hidden owner. The owner
// gets the file through the same copy.
func TestMediaGroup_HiddenHolderFailsClosed(t *testing.T) {
	tests := []struct {
		name, holderOwner string
	}{
		{"living", `{"given_name":"Lena","surname":"Hidden","birth_date":"1990"}`},
		{"private", `{"given_name":"Lena","surname":"Hidden","birth_date":"1850","death_date":"1920","private":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, cookies := rolesFixture(t)
			owner, viewer := cookies[repository.RoleOwner], cookies[repository.RoleViewer]
			settings := repository.DefaultTreeSettings()
			settings.ViewersSeeLiving = false
			if err := f.accounts.SaveTreeSettings(context.Background(), repository.DefaultTreeID, settings); err != nil {
				t.Fatalf("SaveTreeSettings: %v", err)
			}
			create := func(body string) string {
				t.Helper()
				rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/persons", body: body, cookie: owner})
				if rec.Code != http.StatusCreated {
					t.Fatalf("create person: %d %s", rec.Code, rec.Body)
				}
				return decode[map[string]any](t, rec)["id"].(string)
			}
			holderOwner := create(tt.holderOwner)
			shown := create(`{"given_name":"Dora","surname":"Shown","birth_date":"1850","death_date":"1920"}`)

			req, err := createMultipartRequest("/api/v1/persons/"+holderOwner+"/media", "file", "photo.jpg", createTestJPEGImage(),
				map[string]string{"title": "Reunion", "media_type": "photo"})
			if err != nil {
				t.Fatal(err)
			}
			req.AddCookie(owner)
			rec := httptest.NewRecorder()
			f.server.Echo().ServeHTTP(rec, req)
			if rec.Code != http.StatusCreated {
				t.Fatalf("upload: %d %s", rec.Code, rec.Body)
			}
			holder := decode[map[string]any](t, rec)["id"].(string)
			rec = f.do(t, request{method: http.MethodPost, path: "/api/v1/media/" + holder + "/links", cookie: owner,
				body: fmt.Sprintf(`{"entity_type":"person","entity_id":%q}`, shown)})
			if rec.Code != http.StatusCreated {
				t.Fatalf("link: %d %s", rec.Code, rec.Body)
			}
			copyID := decode[map[string]any](t, rec)["id"].(string)

			get := func(cookie *http.Cookie, path string) *httptest.ResponseRecorder {
				t.Helper()
				return f.do(t, request{method: http.MethodGet, path: path, cookie: cookie})
			}

			// The owner gets the file through the copy.
			if rec := get(owner, "/api/v1/media/"+copyID+"/content"); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
				t.Errorf("owner content = %d, want the file", rec.Code)
			}

			if rec := get(viewer, "/api/v1/media/"+holder); rec.Code != http.StatusNotFound {
				t.Fatalf("viewer GET holder = %d, want 404: its owner is hidden", rec.Code)
			}

			// The viewer sees the copy as reference-only.
			for _, path := range []string{"/api/v1/media/" + copyID, "/api/v1/persons/" + shown + "/media", "/api/v1/media/" + copyID + "/links"} {
				rec := get(viewer, path)
				if rec.Code != http.StatusOK {
					t.Fatalf("viewer GET %s: %d %s", path, rec.Code, rec.Body)
				}
				if body := rec.Body.String(); strings.Contains(body, holderOwner) || strings.Contains(body, holder) || strings.Contains(body, "Hidden") {
					t.Errorf("viewer GET %s names the hidden holder or its owner: %s", path, body)
				}
			}
			item := decode[map[string]any](t, get(viewer, "/api/v1/media/"+copyID))
			if item["has_content"] != false || item["has_thumbnail"] != false {
				t.Errorf("viewer copy = %v, want no content and no thumbnail", item)
			}
			// It keeps its own title, and no size it copied from the hidden holder.
			if item["title"] != "Reunion" || item["file_size"] != float64(0) {
				t.Errorf("viewer copy = %v, want title Reunion and no file size", item)
			}
			listed := decode[map[string]any](t, get(viewer, "/api/v1/persons/"+shown+"/media"))["items"].([]any)
			if len(listed) != 1 || listed[0].(map[string]any)["has_content"] != false ||
				listed[0].(map[string]any)["file_size"] != float64(0) {
				t.Errorf("viewer gallery = %v, want the copy without content", listed)
			}
			// So the copy is on the viewer's list of media without a file, and no
			// item is on the owner's.
			rec = get(viewer, "/api/v1/media/awaiting-file")
			awaiting := decode[map[string]any](t, rec)
			if awaiting["total"] != float64(1) || len(awaiting["items"].([]any)) != 1 {
				t.Fatalf("viewer awaiting a file = %v, want the copy", awaiting)
			}
			entry := awaiting["items"].([]any)[0].(map[string]any)
			if m := entry["media"].(map[string]any); m["id"] != copyID || m["file_size"] != float64(0) || entry["owner_name"] != "Dora Shown" {
				t.Errorf("viewer awaiting a file = %v, want the copy, of Dora Shown, with no file size", entry)
			}
			if body := rec.Body.String(); strings.Contains(body, holderOwner) || strings.Contains(body, holder) || strings.Contains(body, "Hidden") {
				t.Errorf("viewer list names the hidden holder or its owner: %s", body)
			}
			if got := decode[map[string]any](t, get(owner, "/api/v1/media/awaiting-file")); got["total"] != float64(0) {
				t.Errorf("owner awaiting a file = %v, want none", got)
			}
			if rec := get(viewer, "/api/v1/media/"+copyID+"/content"); rec.Code != http.StatusNotFound || errorCodeOf(rec) != "no_content" {
				t.Errorf("viewer content = %d %s, want 404 no_content", rec.Code, rec.Body)
			}
			if rec := get(viewer, "/api/v1/media/"+copyID+"/thumbnail"); rec.Code != http.StatusNotFound {
				t.Errorf("viewer thumbnail = %d, want 404", rec.Code)
			}
		})
	}
}
