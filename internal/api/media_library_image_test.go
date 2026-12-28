package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// tag draws a box naming the tree's person on the item of file.
func (f libraryFixture) tag(t *testing.T, file string) *httptest.ResponseRecorder {
	t.Helper()
	body := fmt.Sprintf(`{"person_id":%q,"left":1,"top":2,"width":3,"height":4}`, f.person())
	return do(t, f.server, http.MethodPost, "/api/v1/media/"+f.ids[file]+"/tags", body)
}

// person returns the ID of the tree's person.
func (f libraryFixture) person() string {
	return strings.Split(f.list, "/")[4]
}

// setProfilePhoto sets or clears the profile photo mark of the item of file.
func (f libraryFixture) setProfilePhoto(t *testing.T, file string, on bool) *httptest.ResponseRecorder {
	t.Helper()
	version := decodeJSON(t, f.get(t, file, ""))["version"].(float64)
	return do(t, f.server, http.MethodPut, "/api/v1/media/"+f.ids[file], fmt.Sprintf(`{"profile_photo":%t,"version":%d}`, on, int(version)))
}

// profilePhoto returns the profile photo ID the person is shown with, or nil.
func (f libraryFixture) profilePhoto(t *testing.T) any {
	t.Helper()
	return decodeJSON(t, do(t, f.server, http.MethodGet, "/api/v1/persons/"+f.person(), ""))["profile_photo_id"]
}

// withForm returns gedcom with the FORM of file replaced, or left out when
// form is "".
func withForm(t *testing.T, gedcom, file, form string) string {
	t.Helper()
	line := ""
	if form != "" {
		line = "2 FORM " + form + "\n"
	}
	changed := strings.Replace(gedcom, "1 FILE "+file+"\n2 FORM jpg\n", "1 FILE "+file+"\n"+line, 1)
	if changed == gedcom {
		t.Fatalf("%q has no FORM jpg", file)
	}
	return changed
}

// TestMediaLibrary_ImageByContent: an item the library serves can be tagged
// and made a profile photo when its file is an image, and not when it is not,
// whatever its FORM and path say (#2261).
func TestMediaLibrary_ImageByContent(t *testing.T) {
	jpeg, pdf, text := createTestJPEGImage(), []byte("%PDF-1.4\n"), []byte("plain text")
	tests := []struct {
		name, file, form string
		data             []byte // nil: the library has no such file
		want             bool
	}{
		{"FORM photo", "photo.jpg", "photo", jpeg, true},
		{"jfif path without FORM", "a.jfif", "", jpeg, true},
		{"FORM jfif", "b.jfif", "jfif", jpeg, true},
		{"FORM pdf", "c.pdf", "pdf", jpeg, true},
		{"FORM jpg", "d.jpg", "jpg", jpeg, true},
		{"BMP, not served as an image", "e.bmp", "bmp", []byte("BM123456"), true},
		{"unknown content, FORM jpg", "f.jpg", "jpg", []byte{0, 1, 2, 3}, true},
		{"unknown content, FORM photo", "g.jpg", "photo", []byte{0, 1, 2, 3}, false},
		{"PDF", "h.pdf", "pdf", pdf, false},
		{"PDF, FORM jpg", "i.jpg", "jpg", pdf, false},
		{"text, FORM jpg", "j.jpg", "jpg", text, false},
		{"text, jpg path without FORM", "k.jpg", "", text, false},
		{"no file, FORM jpg", "l.jpg", "jpg", nil, true},
		{"no file, FORM photo", "m.jpg", "photo", nil, false},
	}
	dir := t.TempDir()
	var files []string
	for _, tt := range tests {
		files = append(files, tt.file)
		if tt.data != nil {
			writeLibraryFile(t, dir, tt.file, tt.data)
		}
	}
	gedcom := libraryGedcom(files...)
	for _, tt := range tests {
		if tt.form != "jpg" { // as libraryGedcom writes it
			gedcom = withForm(t, gedcom, tt.file, tt.form)
		}
	}
	f := newLibraryFixtureOf(t, dir, gedcom, files...)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tagged, marked := f.tag(t, tt.file), f.setProfilePhoto(t, tt.file, true)
			if !tt.want {
				if tagged.Code != http.StatusBadRequest || !strings.Contains(tagged.Body.String(), "is not an image") {
					t.Errorf("tag = %d %s, want 400 not an image", tagged.Code, tagged.Body)
				}
				if marked.Code != http.StatusBadRequest || !strings.Contains(marked.Body.String(), "only an image") {
					t.Errorf("mark = %d %s, want 400 only an image", marked.Code, marked.Body)
				}
				return
			}
			if tagged.Code != http.StatusCreated {
				t.Fatalf("tag = %d %s, want 201", tagged.Code, tagged.Body)
			}
			tag := decodeJSON(t, tagged)
			moved := do(t, f.server, http.MethodPut, fmt.Sprintf("/api/v1/media/%s/tags/%s", f.ids[tt.file], tag["id"]), fmt.Sprintf(`{"left":2,"version":%v}`, tag["version"]))
			if moved.Code != http.StatusOK {
				t.Errorf("move the tag = %d %s, want 200", moved.Code, moved.Body)
			}
			if marked.Code != http.StatusOK {
				t.Fatalf("mark = %d %s, want 200", marked.Code, marked.Body)
			}
			if got := f.profilePhoto(t); got != f.ids[tt.file] {
				t.Errorf("the person's profile photo = %v, want the item %s", got, f.ids[tt.file])
			}
			if rec := f.setProfilePhoto(t, tt.file, false); rec.Code != http.StatusOK {
				t.Errorf("clear = %d %s, want 200", rec.Code, rec.Body)
			}
			if got := f.profilePhoto(t); got != nil {
				t.Errorf("after clearing, the profile photo = %v, want none", got)
			}
		})
	}
}

// TestMediaLibrary_ImageOnBranchRollbackAndExport: a photo known as one only
// by its library file takes a tag and the mark on a branch, gets the mark back
// from a rollback, and is exported with both (#2261).
func TestMediaLibrary_ImageOnBranchRollbackAndExport(t *testing.T) {
	const file = "wedding.jfif"
	dir := t.TempDir()
	writeLibraryFile(t, dir, file, createTestJPEGImage())
	f := newLibraryFixtureOf(t, dir, withForm(t, libraryGedcom(file), file, "photo"), file)
	item := "/api/v1/media/" + f.ids[file]

	branch := "?branch=" + createBranch(t, f.server, "Portraits")
	if rec := do(t, f.server, http.MethodPost, item+"/tags"+branch, `{"left":1,"top":2}`); rec.Code != http.StatusCreated {
		t.Errorf("tag on a branch = %d %s, want 201", rec.Code, rec.Body)
	}
	version := decodeJSON(t, f.get(t, file, branch))["version"]
	if rec := do(t, f.server, http.MethodPut, item+branch, fmt.Sprintf(`{"profile_photo":true,"version":%v}`, version)); rec.Code != http.StatusOK {
		t.Errorf("mark on a branch = %d %s, want 200", rec.Code, rec.Body)
	}

	if rec := f.tag(t, file); rec.Code != http.StatusCreated {
		t.Fatalf("tag = %d %s, want 201", rec.Code, rec.Body)
	}
	if rec := f.setProfilePhoto(t, file, true); rec.Code != http.StatusOK {
		t.Fatalf("mark = %d %s, want 200", rec.Code, rec.Body)
	}
	marked := decodeJSON(t, f.get(t, file, ""))["version"]
	if rec := f.setProfilePhoto(t, file, false); rec.Code != http.StatusOK {
		t.Fatalf("clear = %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := do(t, f.server, http.MethodPost, item+"/rollback", fmt.Sprintf(`{"target_version":%v}`, marked)); rec.Code != http.StatusOK {
		t.Fatalf("rollback = %d %s, want 200", rec.Code, rec.Body)
	}
	if got := f.profilePhoto(t); got != f.ids[file] {
		t.Errorf("after the rollback, the profile photo = %v, want the item", got)
	}

	export := do(t, f.server, http.MethodGet, "/api/v1/gedcom/export", "").Body.String()
	for _, want := range []string{"2 _PRIM Y\n", "CROP\n"} {
		if !strings.Contains(export, want) {
			t.Errorf("export lacks %q:\n%s", want, export)
		}
	}
}

// TestMediaLibrary_StoredFileDecides: a stored file, the item's own or its
// group's, is what the item shows, so the library's does not count (#2261).
func TestMediaLibrary_StoredFileDecides(t *testing.T) {
	const file = "will.jpg"
	dir := t.TempDir()
	writeLibraryFile(t, dir, file, createTestJPEGImage())
	f := newLibraryFixtureOf(t, dir, withForm(t, libraryGedcom(file), file, "photo"), file)

	// A copy for another person, made while nothing is stored.
	other := decodeJSON(t, do(t, f.server, http.MethodPost, "/api/v1/persons", `{"given_name":"Bea","surname":"Library"}`))["id"]
	linked := do(t, f.server, http.MethodPost, "/api/v1/media/"+f.ids[file]+"/links", fmt.Sprintf(`{"entity_type":"person","entity_id":%q}`, other))
	if linked.Code != http.StatusCreated {
		t.Fatalf("link = %d %s, want 201", linked.Code, linked.Body)
	}
	copied := decodeJSON(t, linked)["id"].(string)
	tagCopy := func() *httptest.ResponseRecorder {
		return do(t, f.server, http.MethodPost, "/api/v1/media/"+copied+"/tags", `{"left":1,"top":2}`)
	}
	if rec := tagCopy(); rec.Code != http.StatusCreated {
		t.Errorf("tag the copy = %d %s, want 201", rec.Code, rec.Body)
	}

	req, err := createMultipartRequest("/api/v1/media/"+f.ids[file]+"/content", "file", "will.pdf", []byte("%PDF-1.4\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Method = http.MethodPut
	rec := httptest.NewRecorder()
	f.server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("attach = %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := f.tag(t, file); rec.Code != http.StatusBadRequest {
		t.Errorf("tag an item that stores a PDF = %d %s, want 400", rec.Code, rec.Body)
	}
	if rec := f.setProfilePhoto(t, file, true); rec.Code != http.StatusBadRequest {
		t.Errorf("mark an item that stores a PDF = %d %s, want 400", rec.Code, rec.Body)
	}
	if rec := tagCopy(); rec.Code != http.StatusBadRequest {
		t.Errorf("tag a copy whose group stores a PDF = %d %s, want 400", rec.Code, rec.Body)
	}
}
