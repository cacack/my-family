package api_test

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository"
)

// recordFixture is an imported tree of one dead person whose one media record
// names several files (#2250), on an accounts-mode server with a 1 MB upload
// limit.
type recordFixture struct {
	*authFixture
	owner, viewer *http.Cookie
	list, item    string // the paths of the person's media list and of the item
}

// newRecordFixture serves the record of files with the library at dir, or with
// none when dir is "".
func newRecordFixture(t *testing.T, dir string, files ...string) recordFixture {
	t.Helper()
	var opts []api.ServerOption
	if dir != "" {
		opts = append(opts, api.WithMediaLibrary(libraryAt(t, dir)))
	}
	cfg := &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeAccounts, MediaMaxFileSizeMB: "1"}
	f := recordFixture{authFixture: newAuthFixtureWith(t, cfg, opts...)}
	f.createOwner(t)
	f.owner, f.viewer = f.signIn(t), f.addMember(t, repository.RoleViewer)

	var record strings.Builder
	for i, file := range files {
		fmt.Fprintf(&record, "1 FILE %s\n2 FORM jpg\n2 TITL Page %d\n", file, i+1)
	}
	ged := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @M1@ OBJE\n" + record.String() +
		"0 @I1@ INDI\n1 NAME Ada /Library/\n1 DEAT Y\n1 OBJE @M1@\n0 TRLR\n"
	req, err := createMultipartRequest("/api/v1/gedcom/import", "file", "record.ged", []byte(ged), nil)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	if _, err := body.ReadFrom(req.Body); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/gedcom/import", body: body.String(), cookie: f.owner,
		header: map[string]string{"Content-Type": req.Header.Get("Content-Type")}}); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	person := decodeJSON(t, f.get(t, f.owner, "/api/v1/persons"))["items"].([]any)[0].(map[string]any)["id"].(string)
	f.list = "/api/v1/persons/" + person + "/media"
	items := decodeJSON(t, f.get(t, f.owner, f.list))["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("the record is %d items, want one", len(items))
	}
	f.item = "/api/v1/media/" + items[0].(map[string]any)["id"].(string)
	return f
}

func (f recordFixture) get(t *testing.T, cookie *http.Cookie, path string) *httptest.ResponseRecorder {
	t.Helper()
	return f.do(t, request{method: http.MethodGet, path: path, cookie: cookie})
}

// files returns the item's files as GET /media/{id} gives them to cookie.
func (f recordFixture) files(t *testing.T, cookie *http.Cookie) []map[string]any {
	t.Helper()
	rec := f.get(t, cookie, f.item)
	if rec.Code != http.StatusOK {
		t.Fatalf("item = %d %s", rec.Code, rec.Body)
	}
	var files []map[string]any
	for _, file := range decodeJSON(t, rec)["files"].([]any) {
		files = append(files, file.(map[string]any))
	}
	return files
}

// wantFile checks that query, such as "?file=2", gets data, a JPEG, and a
// thumbnail of it, neither to be cached.
func (f recordFixture) wantFile(t *testing.T, cookie *http.Cookie, query string, data []byte) {
	t.Helper()
	rec := f.get(t, cookie, f.item+"/content"+query)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), data) || rec.Header().Get("Content-Type") != "image/jpeg" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("content%s = %d %v with %d bytes, want the file's %d", query, rec.Code, rec.Header(), rec.Body.Len(), len(data))
	}
	rec = f.get(t, cookie, f.item+"/thumbnail"+query)
	if _, err := jpeg.Decode(rec.Body); rec.Code != http.StatusOK || err != nil || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("thumbnail%s = %d %v, %v; want a JPEG", query, rec.Code, rec.Header(), err)
	}
}

// wantNoFile checks that query gets neither content, with code, nor a
// thumbnail.
func (f recordFixture) wantNoFile(t *testing.T, cookie *http.Cookie, query, code string) {
	t.Helper()
	if rec := f.get(t, cookie, f.item+"/content"+query); rec.Code != http.StatusNotFound || errorCodeOf(rec) != code {
		t.Errorf("content%s = %d %s, want 404 %s", query, rec.Code, rec.Body, code)
	}
	if rec := f.get(t, cookie, f.item+"/thumbnail"+query); rec.Code != http.StatusNotFound || errorCodeOf(rec) != "not_found" {
		t.Errorf("thumbnail%s = %d %s, want 404 not_found", query, rec.Code, rec.Body)
	}
}

// page returns a JPEG that differs from that of another n.
func page(n byte) []byte { return append(createTestJPEGImage(), n) }

func TestMediaRecordFiles_ByPosition(t *testing.T) {
	dir := t.TempDir()
	for n, name := range []string{"z.jpg", "a b.jpg", "m.jpg"} {
		writeLibraryFile(t, dir, "letter/"+name, page(byte(n+1)))
	}
	f := newRecordFixture(t, dir, "letter/z.jpg", `letter\a%20b.jpg`, "letter/m.jpg")
	f.wantFile(t, f.owner, "", page(1))
	for n := 1; n <= 3; n++ {
		f.wantFile(t, f.owner, fmt.Sprintf("?file=%d", n), page(byte(n)))
	}
	for _, query := range []string{"?file=0", "?file=-1", "?file=4"} {
		f.wantNoFile(t, f.owner, query, "not_found")
	}
	if rec := f.get(t, f.owner, f.item+"/content?file=two"); rec.Code != http.StatusBadRequest {
		t.Errorf("content of a position that is no number = %d, want 400", rec.Code)
	}

	for i, file := range f.files(t, f.owner) {
		if file["title"] != fmt.Sprintf("Page %d", i+1) || file["has_content"] != true || file["has_thumbnail"] != true ||
			file["mime_type"] != "image/jpeg" || file["file_size"] != float64(len(page(1))) || file["filename"] != []string{"z.jpg", "a b.jpg", "m.jpg"}[i] {
			t.Errorf("file %d = %v, want page %[1]d with its content", i+1, file)
		}
	}
	// A list names the files without looking the later ones up.
	listed := decodeJSON(t, f.get(t, f.owner, f.list))["items"].([]any)[0].(map[string]any)["files"].([]any)
	if len(listed) != 3 {
		t.Fatalf("listed files = %v, want three", listed)
	}
	for _, file := range listed {
		if _, given := file.(map[string]any)["has_content"]; given {
			t.Errorf("listed file = %v, want no word of its content", file)
		}
	}
}

// TestMediaRecordFiles_Missing: a file that is not there leaves the others.
func TestMediaRecordFiles_Missing(t *testing.T) {
	for missing := 1; missing <= 3; missing++ {
		t.Run(fmt.Sprintf("file %d", missing), func(t *testing.T) {
			dir := t.TempDir()
			for n := 1; n <= 3; n++ {
				if n != missing {
					writeLibraryFile(t, dir, fmt.Sprintf("%d.jpg", n), page(byte(n)))
				}
			}
			f := newRecordFixture(t, dir, "1.jpg", "2.jpg", "3.jpg")
			files := f.files(t, f.owner)
			for n := 1; n <= 3; n++ {
				query := fmt.Sprintf("?file=%d", n)
				if files[n-1]["has_content"] != (n != missing) {
					t.Errorf("file %d = %v, want has_content %v", n, files[n-1], n != missing)
				}
				if n != missing {
					f.wantFile(t, f.owner, query, page(byte(n)))
					continue
				}
				f.wantNoFile(t, f.owner, query, "no_content")
				for _, fact := range []string{"has_thumbnail", "mime_type", "filename", "file_size"} {
					if value, given := files[n-1][fact]; given {
						t.Errorf("missing file %d has %s %v", n, fact, value)
					}
				}
			}
		})
	}
	t.Run("no library", func(t *testing.T) {
		f := newRecordFixture(t, "", "1.jpg", "2.jpg")
		f.wantNoFile(t, f.owner, "", "no_content")
		f.wantNoFile(t, f.owner, "?file=2", "no_content")
		for _, file := range f.files(t, f.owner) {
			if file["has_content"] != false {
				t.Errorf("file = %v, want has_content false", file)
			}
		}
	})
}

// TestMediaRecordFiles_NothingOutside: no later FILE reaches a file outside
// the folder.
func TestMediaRecordFiles_NothingOutside(t *testing.T) {
	outside := t.TempDir()
	writeLibraryFile(t, outside, "secret.jpg", page(1))
	dir := filepath.Join(outside, "library")
	writeLibraryFile(t, dir, "a.jpg", page(2))
	files := []string{"a.jpg", "../secret.jpg", `..\secret.jpg`, "%2E%2E/secret.jpg", filepath.Join(outside, "secret.jpg"), "https://example.com/a.jpg"}
	if runtime.GOOS != "windows" { // creating a symlink needs a privilege there
		if err := os.Symlink(filepath.Join(outside, "secret.jpg"), filepath.Join(dir, "link.jpg")); err != nil {
			t.Fatal(err)
		}
		files = append(files, "link.jpg")
	}
	f := newRecordFixture(t, dir, files...)
	f.wantFile(t, f.owner, "", page(2))
	shown := f.files(t, f.owner)
	for i := 1; i < len(files); i++ {
		f.wantNoFile(t, f.owner, fmt.Sprintf("?file=%d", i+1), "no_content")
		if shown[i]["has_content"] != false {
			t.Errorf("%s: file = %v, want no content", files[i], shown[i])
		}
	}
}

// TestMediaRecordFiles_SizeAndType: the upload limit, 1 MB here, does not
// apply to a later file, and one of a type an upload refuses is a download.
func TestMediaRecordFiles_SizeAndType(t *testing.T) {
	dir := t.TempDir()
	large := append(createTestJPEGImage(), make([]byte, 3<<20)...)
	const html = "<!DOCTYPE html><script>alert(1)</script>"
	writeLibraryFile(t, dir, "a.jpg", page(1))
	writeLibraryFile(t, dir, "large.jpg", large)
	writeLibraryFile(t, dir, "page.jpg", []byte(html))
	f := newRecordFixture(t, dir, "a.jpg", "large.jpg", "page.jpg")
	f.wantFile(t, f.owner, "?file=2", large)

	rec := f.get(t, f.owner, f.item+"/content?file=3")
	if rec.Code != http.StatusOK || rec.Body.String() != html || rec.Header().Get("Content-Type") != "application/octet-stream" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Disposition") != "attachment; filename=page.jpg" {
		t.Errorf("content = %d %v, want an application/octet-stream attachment with nosniff", rec.Code, rec.Header())
	}
	if rec := f.get(t, f.owner, f.item+"/thumbnail?file=3"); rec.Code != http.StatusNotFound {
		t.Errorf("thumbnail = %d, want 404", rec.Code)
	}
	if file := f.files(t, f.owner)[2]; file["mime_type"] != "application/octet-stream" || file["has_thumbnail"] != false {
		t.Errorf("file = %v, want application/octet-stream without a thumbnail", file)
	}
}

// TestMediaRecordFiles_Privacy: a viewer gets every file of an item they may
// see, by paths they are not shown, and none of a private one.
func TestMediaRecordFiles_Privacy(t *testing.T) {
	dir := t.TempDir()
	writeLibraryFile(t, dir, "secret folder/1.jpg", page(1))
	writeLibraryFile(t, dir, "secret folder/2.jpg", page(2))
	f := newRecordFixture(t, dir, "secret folder/1.jpg", "secret folder/2.jpg", "secret folder/3.jpg")

	for n := 1; n <= 2; n++ {
		f.wantFile(t, f.viewer, fmt.Sprintf("?file=%d", n), page(byte(n)))
	}
	f.wantNoFile(t, f.viewer, "?file=3", "no_content")
	for i, file := range f.files(t, f.viewer) {
		if file["path"] != fmt.Sprintf("%d.jpg", i+1) || file["has_content"] != (i < 2) {
			t.Errorf("viewer's file %d = %v, want its base name", i+1, file)
		}
	}
	for _, path := range []string{f.list, f.item, f.item + "/content?file=3"} {
		if rec := f.get(t, f.viewer, path); strings.Contains(rec.Body.String(), "secret folder") {
			t.Errorf("%s shows the viewer the path: %s", path, rec.Body)
		}
	}

	if rec := f.do(t, request{method: http.MethodPut, path: f.item, cookie: f.owner, body: `{"private":true,"version":1}`}); rec.Code != http.StatusOK {
		t.Fatalf("mark private: %d %s", rec.Code, rec.Body)
	}
	for n := 1; n <= 4; n++ {
		f.wantNoFile(t, f.viewer, fmt.Sprintf("?file=%d", n), "not_found")
	}
	f.wantFile(t, f.owner, "?file=2", page(2))
}

// TestMediaRecordFiles_AttachedFile: a file attached to the item takes the
// first position only, on the copies linked from it too, and a branch shows the
// same files.
func TestMediaRecordFiles_AttachedFile(t *testing.T) {
	dir := t.TempDir()
	writeLibraryFile(t, dir, "2.jpg", page(2))
	f := newRecordFixture(t, dir, "1.jpg", "2.jpg")
	other, _ := f.addPerson(t, f.owner, "Bea", "Library")
	rec := f.do(t, request{method: http.MethodPost, path: f.item + "/links", cookie: f.owner, body: fmt.Sprintf(`{"entity_type":"person","entity_id":%q}`, other)})
	if rec.Code != http.StatusCreated {
		t.Fatalf("link: %d %s", rec.Code, rec.Body)
	}
	copied := decodeJSON(t, rec)["id"].(string)

	req, err := createMultipartRequest(f.item+"/content", "file", "mine.jpg", page(9), nil)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	if _, err := body.ReadFrom(req.Body); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(t, request{method: http.MethodPut, path: f.item + "/content", body: body.String(), cookie: f.owner,
		header: map[string]string{"Content-Type": req.Header.Get("Content-Type")}}); rec.Code != http.StatusOK {
		t.Fatalf("attach: %d %s", rec.Code, rec.Body)
	}
	branch := decodeJSON(t, f.do(t, request{method: http.MethodPost, path: "/api/v1/branches", cookie: f.owner, body: `{"name":"Reading"}`}))["id"].(string)
	for _, item := range []string{f.item, "/api/v1/media/" + copied} {
		for _, scope := range []string{"", "&branch=" + branch} {
			for query, want := range map[string][]byte{"?file=1": page(9), "?file=2": page(2)} {
				if rec := f.get(t, f.owner, item+"/content"+query+scope); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), want) {
					t.Errorf("%s%s%s = %d with %d bytes, want the file", item, query, scope, rec.Code, rec.Body.Len())
				}
			}
		}
	}
	files := f.files(t, f.owner)
	if files[0]["filename"] != "mine.jpg" || files[0]["path"] != "1.jpg" || files[1]["filename"] != "2.jpg" {
		t.Errorf("files = %v, want the attached one first", files)
	}
}

// TestMediaRecordFiles_TimedOut: a later file the library did not answer for in
// time is not said to be missing. A request that has ended stands for the wait.
func TestMediaRecordFiles_TimedOut(t *testing.T) {
	dir := t.TempDir()
	writeLibraryFile(t, dir, "p1.jpg", page(1))
	writeLibraryFile(t, dir, "p2.jpg", page(2))
	f := newRecordFixture(t, dir, "p1.jpg", "p2.jpg")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, f.item, http.NoBody).WithContext(ctx)
	req.AddCookie(f.owner)
	rec := httptest.NewRecorder()
	f.server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("item = %d %s", rec.Code, rec.Body)
	}
	later := decodeJSON(t, rec)["files"].([]any)[1].(map[string]any)
	if has, given := later["has_content"]; given {
		t.Errorf("has_content = %v for a file not answered for, want it omitted", has)
	}
	if has := f.files(t, f.owner)[1]["has_content"]; has != true {
		t.Errorf("has_content = %v on the next read, want true", has)
	}
}
