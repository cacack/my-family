package api_test

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository/memory"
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

// TestMediaLibrary_ImageRoundTrip: the tag, its box and the profile photo mark
// a photo was given for its library file come back from a GEDCOM 7.0 export
// imported on a server without the library, whatever its FORM and path say,
// unless the FORM names another format (#2300), and whatever type the host's
// MIME table gives the path's extension (#2317).
func TestMediaLibrary_ImageRoundTrip(t *testing.T) {
	if err := mime.AddExtensionType(".unknownphoto", "text/troff"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, file, form string
		want             bool
	}{
		{"FORM photo", "wedding.jpg", "photo", true},
		{"jfif path without FORM", "wedding.jfif", "", true},
		{"me path without FORM", "wedding.me", "", true},
		{"path the host maps to another type, without FORM", "wedding.unknownphoto", "", true},
		{"FORM pdf", "wedding.jpg", "pdf", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeLibraryFile(t, dir, tt.file, createTestJPEGImage())
			f := newLibraryFixtureOf(t, dir, withForm(t, libraryGedcom(tt.file), tt.file, tt.form), tt.file)
			bea := decodeJSON(t, do(t, f.server, http.MethodPost, "/api/v1/persons", `{"given_name":"Bea","surname":"Library"}`))["id"]
			box := fmt.Sprintf(`{"person_id":%q,"left":1,"top":2,"width":3,"height":4}`, bea)
			if rec := do(t, f.server, http.MethodPost, "/api/v1/media/"+f.ids[tt.file]+"/tags", box); rec.Code != http.StatusCreated {
				t.Fatalf("tag = %d %s, want 201", rec.Code, rec.Body)
			}
			if rec := f.setProfilePhoto(t, tt.file, true); rec.Code != http.StatusOK {
				t.Fatalf("mark = %d %s, want 200", rec.Code, rec.Body)
			}
			export := do(t, f.server, http.MethodGet, "/api/v1/gedcom/export?version=7.0", "").Body.String()

			ctx := context.Background()
			read := memory.NewReadModelStore()
			if _, err := command.NewHandler(memory.NewEventStore(), read).ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(export)}); err != nil {
				t.Fatalf("re-import: %v", err)
			}
			name := func(id uuid.UUID) string {
				p, err := read.GetPerson(ctx, domain.MainBranchID, id)
				if err != nil || p == nil {
					t.Fatalf("GetPerson(%s) = %v, %v", id, p, err)
				}
				return p.GivenName
			}
			media, err := read.ListAllMedia(ctx, domain.MainBranchID)
			if err != nil {
				t.Fatal(err)
			}
			if !tt.want {
				if len(media) != 2 {
					t.Errorf("media = %+v, want an item of each person", media)
				}
				owners := make(map[string]bool)
				for _, m := range media {
					owners[name(m.EntityID)] = true
					tags, err := read.ListMediaTagsForMedia(ctx, domain.MainBranchID, m.ID)
					if err != nil || len(tags) != 0 || m.ProfilePhoto {
						t.Errorf("%s's item: tags %+v, %v, profile photo %t; want neither", name(m.EntityID), tags, err, m.ProfilePhoto)
					}
				}
				if !owners["Ada"] || !owners["Bea"] {
					t.Errorf("owners = %v, want Ada and Bea", owners)
				}
				return
			}
			if len(media) != 1 || name(media[0].EntityID) != "Ada" || !media[0].ProfilePhoto || media[0].CropLeft != nil {
				t.Fatalf("media = %+v, want Ada's one profile photo, uncropped, from\n%s", media, export)
			}
			tags, err := read.ListMediaTagsForMedia(ctx, domain.MainBranchID, media[0].ID)
			if err != nil || len(tags) != 1 || tags[0].PersonID == nil || tags[0].Width == nil || tags[0].Height == nil {
				t.Fatalf("tags = %+v, %v; want one, of a person, with a full box", tags, err)
			}
			if tag := tags[0]; name(*tag.PersonID) != "Bea" || tag.Left != 1 || tag.Top != 2 || *tag.Width != 3 || *tag.Height != 4 {
				t.Errorf("tag = %+v, want Bea's 3x4 box at (1,2)", tag)
			}
		})
	}
}

// linkToAnother copies the item of file to a new person, and returns the
// person's and the copy's IDs.
func (f libraryFixture) linkToAnother(t *testing.T, file string) (person, copied string) {
	t.Helper()
	person = decodeJSON(t, do(t, f.server, http.MethodPost, "/api/v1/persons", `{"given_name":"Bea","surname":"Library"}`))["id"].(string)
	linked := do(t, f.server, http.MethodPost, "/api/v1/media/"+f.ids[file]+"/links", fmt.Sprintf(`{"entity_type":"person","entity_id":%q}`, person))
	if linked.Code != http.StatusCreated {
		t.Fatalf("link = %d %s, want 201", linked.Code, linked.Body)
	}
	return person, decodeJSON(t, linked)["id"].(string)
}

// attach stores data, a file named name, in the item of file.
func (f libraryFixture) attach(t *testing.T, file, name string, data []byte) {
	t.Helper()
	req, err := createMultipartRequest("/api/v1/media/"+f.ids[file]+"/content", "file", name, data, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Method = http.MethodPut
	rec := httptest.NewRecorder()
	f.server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("attach = %d %s, want 200", rec.Code, rec.Body)
	}
}

// TestMediaLibrary_StoredFileDecides: a stored file, the item's own or its
// group's, is what the item shows, so neither the library's file nor the
// GEDCOM type counts (#2261). One that is not an image takes the marks and the
// exported tags of the whole group with it.
func TestMediaLibrary_StoredFileDecides(t *testing.T) {
	for _, tt := range []struct {
		name, form, attached string
		data                 []byte
		want                 int
	}{
		{"PDF, FORM photo", "photo", "will.pdf", []byte("%PDF-1.4\n"), http.StatusBadRequest},
		{"PDF, FORM jpg", "jpg", "will.pdf", []byte("%PDF-1.4\n"), http.StatusBadRequest},
		{"JPEG, FORM photo", "photo", "will.jpg", createTestJPEGImage(), http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const file = "will.jpg"
			dir := t.TempDir()
			writeLibraryFile(t, dir, file, createTestJPEGImage())
			gedcom := libraryGedcom(file)
			if tt.form != "jpg" {
				gedcom = withForm(t, gedcom, file, tt.form)
			}
			f := newLibraryFixtureOf(t, dir, gedcom, file)
			// A copy for another person, made while nothing is stored.
			other, copied := f.linkToAnother(t, file)
			f.ids["copy"] = copied
			otherPhoto := func() any {
				return decodeJSON(t, do(t, f.server, http.MethodGet, "/api/v1/persons/"+other, ""))["profile_photo_id"]
			}
			check := func(when string, want int) {
				t.Helper()
				for _, item := range []string{file, "copy"} {
					wantTag := want
					if want == http.StatusOK {
						wantTag = http.StatusCreated
					}
					if rec := f.tag(t, item); rec.Code != wantTag {
						t.Errorf("%s, tag %s = %d %s, want %d", when, item, rec.Code, rec.Body, wantTag)
					}
					if rec := f.setProfilePhoto(t, item, true); rec.Code != want {
						t.Errorf("%s, mark %s = %d %s, want %d", when, item, rec.Code, rec.Body, want)
					}
				}
			}
			check("before the attach", http.StatusOK)
			f.attach(t, file, tt.attached, tt.data)

			wantPhoto, wantOther := any(f.ids[file]), any(copied)
			if tt.want != http.StatusOK {
				wantPhoto, wantOther = nil, nil
			}
			if got := f.profilePhoto(t); got != wantPhoto {
				t.Errorf("profile photo = %v, want %v", got, wantPhoto)
			}
			if got := otherPhoto(); got != wantOther {
				t.Errorf("the copy's owner's profile photo = %v, want %v", got, wantOther)
			}
			export := do(t, f.server, http.MethodGet, "/api/v1/gedcom/export?version=7.0", "").Body.String()
			for _, line := range []string{"_PRIM Y\n", "CROP\n"} {
				if got := strings.Contains(export, line); got != (tt.want == http.StatusOK) {
					t.Errorf("export has %q = %v:\n%s", line, got, export)
				}
			}
			check("after the attach", tt.want)
		})
	}
}

// TestMediaLibrary_ImageTestTimedOut: when the library does not answer in time,
// an item that its own type does not call an image is not refused as none, and
// a rollback does not drop its mark, but both answer 503 (#2261). A request
// that has ended stands for the wait.
func TestMediaLibrary_ImageTestTimedOut(t *testing.T) {
	dir := t.TempDir()
	files := []string{"a.jfif", "b.jpg"}
	for _, file := range files {
		writeLibraryFile(t, dir, file, createTestJPEGImage())
	}
	f := newLibraryFixtureOf(t, dir, withForm(t, libraryGedcom(files...), "a.jfif", "photo"), files...)
	for _, on := range []bool{true, false} {
		if rec := f.setProfilePhoto(t, "a.jfif", on); rec.Code != http.StatusOK {
			t.Fatalf("mark %v = %d %s, want 200", on, rec.Code, rec.Body)
		}
	}
	version := int(decodeJSON(t, f.get(t, "a.jfif", ""))["version"].(float64))
	stalled := func(method, path, body string) *httptest.ResponseRecorder {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(method, "/api/v1/media/"+path, strings.NewReader(body)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		f.server.Echo().ServeHTTP(rec, req)
		return rec
	}
	item := f.ids["a.jfif"]
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"tag":      stalled(http.MethodPost, item+"/tags", `{"left":1,"top":2}`),
		"mark":     stalled(http.MethodPut, item, fmt.Sprintf(`{"profile_photo":true,"version":%d}`, version)),
		"rollback": stalled(http.MethodPost, item+"/rollback", fmt.Sprintf(`{"target_version":%d}`, version-1)),
	} {
		if rec.Code != http.StatusServiceUnavailable || errorCodeOf(rec) != "MEDIA_LIBRARY_TIMEOUT" {
			t.Errorf("%s = %d %s, want 503 MEDIA_LIBRARY_TIMEOUT", name, rec.Code, rec.Body)
		}
	}
	if got := int(decodeJSON(t, f.get(t, "a.jfif", ""))["version"].(float64)); got != version {
		t.Errorf("version = %d, want %d: nothing was changed", got, version)
	}
	if rec := stalled(http.MethodPost, f.ids["b.jpg"]+"/tags", `{"left":1,"top":2}`); rec.Code != http.StatusCreated {
		t.Errorf("tag a FORM jpg item = %d %s, want 201", rec.Code, rec.Body)
	}
}
