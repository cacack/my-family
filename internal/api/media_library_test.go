package api_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/medialibrary"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// libraryAt returns the media library at path.
func libraryAt(t *testing.T, path string) *medialibrary.Library {
	t.Helper()
	library, err := medialibrary.New(path, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return library
}

// writeLibraryFile writes a file at the slash-separated name in dir.
func writeLibraryFile(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// libraryGedcom returns a tree of one dead person with an OBJE record for each
// of files, titled by its FILE.
func libraryGedcom(files ...string) string {
	var records, links strings.Builder
	for i, file := range files {
		fmt.Fprintf(&records, "0 @M%d@ OBJE\n1 FILE %s\n2 FORM jpg\n2 TITL %s\n", i, file, file)
		fmt.Fprintf(&links, "1 OBJE @M%d@\n", i)
	}
	return "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n" + records.String() +
		"0 @I1@ INDI\n1 NAME Ada /Library/\n1 DEAT Y\n" + links.String() + "0 TRLR\n"
}

// libraryFixture is a tree of imported media on a server in open mode that has
// a 1 MB upload limit.
type libraryFixture struct {
	server *api.Server
	list   string            // the person's media list
	ids    map[string]string // the ID of the item of each FILE
}

// newLibraryFixture imports files on a server without a library, then serves
// the same stores with the library at dir, so that every test also covers
// items imported before MEDIA_LIBRARY_DIR was set.
func newLibraryFixture(t *testing.T, dir string, files ...string) libraryFixture {
	t.Helper()
	return newLibraryFixtureOf(t, dir, libraryGedcom(files...), files...)
}

// newLibraryFixtureOf is newLibraryFixture for the tree gedcom, made by
// libraryGedcom of files and then changed.
func newLibraryFixtureOf(t *testing.T, dir, gedcom string, files ...string) libraryFixture {
	t.Helper()
	cfg := &config.Config{AuthMode: config.AuthModeOpen, Port: 8080, LogFormat: "text", MediaMaxFileSizeMB: "1"}
	events, read, branches := memory.NewEventStore(), memory.NewReadModelStore(), memory.NewBranchStore()
	serve := func(opts ...api.ServerOption) *api.Server {
		return api.NewServer(cfg, events, read, memory.NewSnapshotStore(events), nil, append(opts, api.WithBranchStore(branches))...)
	}
	before := serve()
	req, err := createMultipartRequest("/api/v1/gedcom/import", "file", "library.ged", []byte(gedcom), nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	before.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	person := decodeJSON(t, do(t, before, http.MethodGet, "/api/v1/persons", ""))["items"].([]any)[0].(map[string]any)["id"].(string)
	f := libraryFixture{server: before, list: "/api/v1/persons/" + person + "/media?limit=100", ids: map[string]string{}}
	for _, item := range f.items(t) {
		f.ids[item["title"].(string)] = item["id"].(string)
		if item["has_content"] != false || item["has_thumbnail"] != false {
			t.Errorf("without a library: %v, want no content", item)
		}
	}
	if len(f.ids) != len(files) {
		t.Fatalf("imported items %v, want one for each of %q", f.ids, files)
	}
	f.wantNotStored(t, files...)
	f.server = serve(api.WithMediaLibrary(libraryAt(t, dir)))
	return f
}

func (f libraryFixture) items(t *testing.T) []map[string]any {
	t.Helper()
	rec := do(t, f.server, http.MethodGet, f.list, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	var items []map[string]any
	for _, item := range decodeJSON(t, rec)["items"].([]any) {
		items = append(items, item.(map[string]any))
	}
	return items
}

// get requests part ("", "/content" or "/thumbnail") of the item of file.
func (f libraryFixture) get(t *testing.T, file, part string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, f.server, http.MethodGet, "/api/v1/media/"+f.ids[file]+part, "")
}

// shown returns the item of file as the list and as GET /media/{id} give it.
func (f libraryFixture) shown(t *testing.T, file string) []map[string]any {
	t.Helper()
	shown := []map[string]any{decodeJSON(t, f.get(t, file, ""))}
	for _, item := range f.items(t) {
		if item["id"] == f.ids[file] {
			shown = append(shown, item)
		}
	}
	if len(shown) != 2 {
		t.Fatalf("%q is not in the list", file)
	}
	return shown
}

// wantNotStored checks that the item of each of files is listed without
// content and answers 404, with no_content for its content.
func (f libraryFixture) wantNotStored(t *testing.T, files ...string) {
	t.Helper()
	for _, file := range files {
		for _, item := range f.shown(t, file) {
			if item["has_content"] != false || item["has_thumbnail"] != false {
				t.Errorf("%q: item = %v, want no content and no thumbnail", file, item)
			}
		}
		if rec := f.get(t, file, "/content"); rec.Code != http.StatusNotFound || errorCodeOf(rec) != "no_content" {
			t.Errorf("%q: content = %d %s, want 404 no_content", file, rec.Code, rec.Body)
		}
		if rec := f.get(t, file, "/thumbnail"); rec.Code != http.StatusNotFound {
			t.Errorf("%q: thumbnail = %d, want 404", file, rec.Code)
		}
	}
}

// wantServed checks that the item of file shows data, a JPEG named name.
func (f libraryFixture) wantServed(t *testing.T, file, name string, data []byte) {
	t.Helper()
	for _, item := range f.shown(t, file) {
		if item["has_content"] != true || item["has_thumbnail"] != true || item["mime_type"] != "image/jpeg" ||
			item["filename"] != name || item["file_size"] != float64(len(data)) || item["from_library"] != true {
			t.Errorf("%q: item = %v, want %s, an image of %d bytes with a thumbnail", file, item, name, len(data))
		}
	}
	rec := f.get(t, file, "/content")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), data) || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("%q: content = %d %q with %d bytes, want the file's %d", file, rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len(), len(data))
	}
	rec = f.get(t, file, "/thumbnail")
	if _, err := jpeg.Decode(rec.Body); rec.Code != http.StatusOK || err != nil {
		t.Errorf("%q: thumbnail = %d, %v; want a JPEG", file, rec.Code, err)
	}
}

func TestMediaLibrary_ServesTheFileAPathNames(t *testing.T) {
	dir := t.TempDir()
	data := createTestJPEGImage()
	writeLibraryFile(t, dir, "photos/Smith, John.jpg", data)
	writeLibraryFile(t, dir, "photos/not named by any item.jpg", data)
	files := []string{"photos/Smith, John.jpg", `photos\Smith, John.jpg`, "photos/Smith%2C%20John.jpg"}
	f := newLibraryFixture(t, dir, append(files, "photos/missing.jpg")...)
	for _, file := range files {
		f.wantServed(t, file, "Smith, John.jpg", data)
	}
	f.wantNotStored(t, "photos/missing.jpg")

	// A branch shows the same file.
	branch := createBranch(t, f.server, "Reading")
	if rec := f.get(t, files[0], "/content?branch="+branch); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), data) {
		t.Errorf("content on a branch = %d with %d bytes, want the file", rec.Code, rec.Body.Len())
	}
	// The export keeps the path as imported.
	if export := do(t, f.server, http.MethodGet, "/api/v1/gedcom/export", "").Body.String(); !strings.Contains(export, "1 FILE "+files[2]+"\n") {
		t.Errorf("export lacks %q:\n%s", files[2], export)
	}
}

// TestMediaLibrary_NothingOutside: no FILE reaches a file outside the folder.
func TestMediaLibrary_NothingOutside(t *testing.T) {
	outside := t.TempDir()
	writeLibraryFile(t, outside, "secret.jpg", createTestJPEGImage())
	dir := filepath.Join(outside, "library")
	writeLibraryFile(t, dir, "a.jpg", createTestJPEGImage())
	files := []string{"../secret.jpg", `..\secret.jpg`, "%2E%2E/secret.jpg", filepath.Join(outside, "secret.jpg"), "https://example.com/a.jpg"}
	if runtime.GOOS != "windows" { // creating a symlink needs a privilege there
		if err := os.Symlink(filepath.Join(outside, "secret.jpg"), filepath.Join(dir, "link.jpg")); err != nil {
			t.Fatal(err)
		}
		files = append(files, "link.jpg")
	}
	newLibraryFixture(t, dir, files...).wantNotStored(t, files...)
}

// TestMediaLibrary_FolderComesAndGoes: a folder that is not mounted, and a
// file that is not in it, are found once they are there, on the same server.
func TestMediaLibrary_FolderComesAndGoes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mount")
	data := createTestJPEGImage()
	f := newLibraryFixture(t, dir, "a.jpg", "b.jpg")
	f.wantNotStored(t, "a.jpg", "b.jpg")
	writeLibraryFile(t, dir, "a.jpg", data)
	f.wantServed(t, "a.jpg", "a.jpg", data)
	f.wantNotStored(t, "b.jpg")
	writeLibraryFile(t, dir, "b.jpg", data)
	f.wantServed(t, "b.jpg", "b.jpg", data)
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		if err := os.Chmod(filepath.Join(dir, "b.jpg"), 0); err != nil {
			t.Fatal(err)
		}
		f.wantNotStored(t, "b.jpg")
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	f.wantNotStored(t, "a.jpg", "b.jpg")
}

// TestMediaLibrary_LargeFile: the upload limit, 1 MB here, does not apply, and
// an image over the thumbnail limit is served without one (#2251: which is higher
// for a JPEG than for a PNG).
func TestMediaLibrary_LargeFile(t *testing.T) {
	dir := t.TempDir()
	large := append(createTestJPEGImage(), make([]byte, 3<<20)...)
	writeLibraryFile(t, dir, "large.jpg", large)
	picture := image.NewGray(image.Rect(0, 0, 10_000, 5_001))
	var scan, wide bytes.Buffer
	if err := errors.Join(jpeg.Encode(&scan, picture, nil), png.Encode(&wide, picture)); err != nil {
		t.Fatal(err)
	}
	writeLibraryFile(t, dir, "scan.jpg", scan.Bytes())
	writeLibraryFile(t, dir, "wide.png", wide.Bytes())
	f := newLibraryFixture(t, dir, "large.jpg", "scan.jpg", "wide.png")
	f.wantServed(t, "large.jpg", "large.jpg", large)

	for _, item := range f.shown(t, "wide.png") {
		if item["has_content"] != true || item["has_thumbnail"] != false {
			t.Errorf("item = %v, want content without a thumbnail", item)
		}
	}
	if rec := f.get(t, "wide.png", "/content"); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), wide.Bytes()) {
		t.Errorf("content = %d with %d bytes, want the file", rec.Code, rec.Body.Len())
	}
	if rec := f.get(t, "wide.png", "/thumbnail"); rec.Code != http.StatusNotFound {
		t.Errorf("thumbnail = %d, want 404", rec.Code)
	}
	for _, item := range f.shown(t, "scan.jpg") {
		if item["has_thumbnail"] != true {
			t.Errorf("item = %v, want a thumbnail", item)
		}
	}
	if rec := f.get(t, "scan.jpg", "/thumbnail"); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Errorf("thumbnail of the JPEG = %d with %d bytes, want one", rec.Code, rec.Body.Len())
	}
}

// TestMediaLibrary_OtherTypesAreDownloads: a file an upload would refuse is
// never sent as a type a browser runs, whatever its name says.
func TestMediaLibrary_OtherTypesAreDownloads(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"page.html":    "<html><script>alert(1)</script></html>",
		"photo.jpg":    "<!DOCTYPE html><script>alert(1)</script>",
		"drawing.svg":  `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`,
		`notes "é.txt`: "plain text",
	}
	var names []string
	for name, content := range files {
		if runtime.GOOS == "windows" && strings.Contains(name, `"`) {
			continue
		}
		names = append(names, name)
		writeLibraryFile(t, dir, name, []byte(content))
	}
	f := newLibraryFixture(t, dir, names...)
	for _, name := range names {
		rec := f.get(t, name, "/content")
		disposition, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
		if rec.Code != http.StatusOK || rec.Body.String() != files[name] ||
			rec.Header().Get("Content-Type") != "application/octet-stream" || rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
			err != nil || disposition != "attachment" || params["filename"] != name {
			t.Errorf("%s: content = %d %v, want an application/octet-stream attachment with nosniff", name, rec.Code, rec.Header())
		}
		for _, item := range f.shown(t, name) {
			if item["mime_type"] != "application/octet-stream" || item["has_content"] != true || item["has_thumbnail"] != false {
				t.Errorf("%s: item = %v, want application/octet-stream without a thumbnail", name, item)
			}
		}
	}
}

// TestMediaLibrary_AttachedFileWins: an item the library serves takes a file,
// which it shows from then on, on the copies linked from it too, even without a
// thumbnail of its own.
func TestMediaLibrary_AttachedFileWins(t *testing.T) {
	dir := t.TempDir()
	data := createTestJPEGImage()
	writeLibraryFile(t, dir, "a.jpg", data)
	f := newLibraryFixture(t, dir, "a.jpg")

	rec := do(t, f.server, http.MethodPost, "/api/v1/persons", `{"given_name":"Bea","surname":"Library"}`)
	other := decodeJSON(t, rec)["id"].(string)
	rec = do(t, f.server, http.MethodPost, "/api/v1/media/"+f.ids["a.jpg"]+"/links", fmt.Sprintf(`{"entity_type":"person","entity_id":%q}`, other))
	if rec.Code != http.StatusCreated {
		t.Fatalf("link: %d %s", rec.Code, rec.Body)
	}
	copied := decodeJSON(t, rec)
	if copied["has_content"] != true || copied["file_size"] != float64(len(data)) {
		t.Errorf("linked copy = %v, want the library's file", copied)
	}

	pdf := []byte("%PDF-1.4\n%%EOF\n")
	if rec := attachFile(t, f.server, f.ids["a.jpg"], "better.pdf", pdf); rec.Code != http.StatusOK {
		t.Fatalf("attach: %d %s", rec.Code, rec.Body)
	}
	for _, id := range []string{f.ids["a.jpg"], copied["id"].(string)} {
		path := "/api/v1/media/" + id
		item := decodeJSON(t, do(t, f.server, http.MethodGet, path, ""))
		if item["mime_type"] != "application/pdf" || item["filename"] != "better.pdf" || item["has_thumbnail"] != false || item["from_library"] != nil {
			t.Errorf("item = %v, want the attached file", item)
		}
		if rec := do(t, f.server, http.MethodGet, path+"/content", ""); !bytes.Equal(rec.Body.Bytes(), pdf) {
			t.Errorf("content = %d with %d bytes, want the attached file", rec.Code, rec.Body.Len())
		}
		if rec := do(t, f.server, http.MethodGet, path+"/thumbnail", ""); rec.Code != http.StatusNotFound {
			t.Errorf("thumbnail = %d, want 404: the library's is not the attached file's", rec.Code)
		}
	}
	if rec := attachFile(t, f.server, f.ids["a.jpg"], "again.pdf", pdf); rec.Code != http.StatusConflict {
		t.Errorf("second attach = %d, want 409", rec.Code)
	}
}

// TestMediaLibrary_Privacy: a viewer gets the file of an item they may see,
// by the path they are not shown, and nothing of a private one.
func TestMediaLibrary_Privacy(t *testing.T) {
	dir := t.TempDir()
	data := createTestJPEGImage()
	writeLibraryFile(t, dir, "secret folder/shown.jpg", data)
	writeLibraryFile(t, dir, "secret folder/private.jpg", data)
	f := newAuthFixtureWith(t, &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeAccounts}, api.WithMediaLibrary(libraryAt(t, dir)))
	f.createOwner(t)
	owner, viewer := f.signIn(t), f.addMember(t, repository.RoleViewer)

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, _ := w.CreateFormFile("file", "privacy.ged")
	_, _ = part.Write([]byte(`0 HEAD
1 GEDC
2 VERS 5.5.1
0 @M1@ OBJE
1 FILE secret folder/shown.jpg
2 TITL shown
0 @M2@ OBJE
1 FILE secret folder/private.jpg
2 TITL private
0 @I1@ INDI
1 NAME Ada /Library/
1 DEAT Y
1 OBJE @M1@
1 OBJE @M2@
0 TRLR
`))
	_ = w.Close()
	if rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/gedcom/import", body: body.String(), cookie: owner,
		header: map[string]string{"Content-Type": w.FormDataContentType()}}); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	get := func(cookie *http.Cookie, path string) *httptest.ResponseRecorder {
		t.Helper()
		return f.do(t, request{method: http.MethodGet, path: path, cookie: cookie})
	}
	person := decode[map[string]any](t, get(owner, "/api/v1/persons"))["items"].([]any)[0].(map[string]any)["id"].(string)
	list := "/api/v1/persons/" + person + "/media"
	ids := map[string]string{}
	for _, item := range decode[map[string]any](t, get(owner, list))["items"].([]any) {
		item := item.(map[string]any)
		ids[item["title"].(string)] = "/api/v1/media/" + item["id"].(string)
		if item["title"] == "private" {
			if rec := f.do(t, request{method: http.MethodPut, path: ids["private"], cookie: owner,
				body: fmt.Sprintf(`{"private":true,"version":%v}`, item["version"])}); rec.Code != http.StatusOK {
				t.Fatalf("mark private: %d %s", rec.Code, rec.Body)
			}
		}
	}

	listed := get(viewer, list)
	items := decode[map[string]any](t, listed)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("viewer's list = %s, want the shown item only", listed.Body)
	}
	for _, rec := range []*httptest.ResponseRecorder{listed, get(viewer, ids["shown"])} {
		if strings.Contains(rec.Body.String(), "secret folder") {
			t.Errorf("viewer is shown the path: %s", rec.Body)
		}
	}
	item := items[0].(map[string]any)
	if item["has_content"] != true || item["has_thumbnail"] != true || item["filename"] != "shown.jpg" ||
		item["files"].([]any)[0].(map[string]any)["path"] != "shown.jpg" {
		t.Errorf("viewer's item = %v, want the file under its base name", item)
	}
	if rec := get(viewer, ids["shown"]+"/content"); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), data) {
		t.Errorf("viewer's content = %d with %d bytes, want the file", rec.Code, rec.Body.Len())
	}
	if rec := get(viewer, ids["shown"]+"/thumbnail"); rec.Code != http.StatusOK {
		t.Errorf("viewer's thumbnail = %d, want 200", rec.Code)
	}
	for _, part := range []string{"", "/content", "/thumbnail"} {
		if rec := get(viewer, ids["private"]+part); rec.Code != http.StatusNotFound || errorCodeOf(rec) != "not_found" {
			t.Errorf("viewer's private item%s = %d %s, want 404 not_found", part, rec.Code, rec.Body)
		}
		if rec := get(owner, ids["private"]+part); rec.Code != http.StatusOK {
			t.Errorf("owner's private item%s = %d, want 200", part, rec.Code)
		}
	}
}
