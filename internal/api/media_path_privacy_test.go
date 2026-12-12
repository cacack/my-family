package api_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/repository"
)

// localPathGedcom links two OBJE records from a dead person and a family: one
// whose FILE is a path on the importer's computer, with a translation beside
// it, and one whose FILE is a web URL.
const localPathGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE /home/jane.doe/Genealogy/Smith family/reunion.jpg
2 FORM image/jpeg
2 TITL Reunion
2 TRAN C:\Users\Jane Doe\Genealogy\reunion.txt
3 FORM text/plain
0 @M2@ OBJE
1 FILE https://example.com/photos/census.jpg
2 FORM image/jpeg
2 TITL Census
0 @I1@ INDI
1 NAME Ada /Smith/
1 DEAT Y
1 OBJE @M1@
1 OBJE @M2@
1 FAMS @F1@
0 @F1@ FAM
1 HUSB @I1@
1 OBJE @M1@
0 TRLR
`

const (
	localFilePath  = "/home/jane.doe/Genealogy/Smith family/reunion.jpg"
	localTranPath  = `C:\Users\Jane Doe\Genealogy\reunion.txt`
	webFileURL     = "https://example.com/photos/census.jpg"
	localFileBase  = "reunion.jpg"
	localTranBase  = "reunion.txt"
	localPathMarks = "Genealogy"
)

// TestMediaPaths_ReadersBelowEditorSeeBaseNames imports media whose FILE is a
// local path and checks ADR-008 §4 (#1678): a visitor and a viewer get only
// the file's base name from GET /media/{id} and the media lists, a web URL
// whole, while an editor and the owner get the path as imported, and the
// owner's GEDCOM export writes it back unchanged.
func TestMediaPaths_ReadersBelowEditorSeeBaseNames(t *testing.T) {
	f, cookies := rolesFixture(t)
	owner := cookies[repository.RoleOwner]
	settings := repository.DefaultTreeSettings()
	settings.AnonymousAccess = repository.AnonymousAccessViewer
	if err := f.accounts.SaveTreeSettings(context.Background(), repository.DefaultTreeID, settings); err != nil {
		t.Fatalf("SaveTreeSettings: %v", err)
	}

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, _ := w.CreateFormFile("file", "local.ged")
	_, _ = part.Write([]byte(localPathGedcom))
	_ = w.Close()
	if rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/gedcom/import", body: body.String(), cookie: owner,
		header: map[string]string{"Content-Type": w.FormDataContentType()}}); rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	persons := decode[map[string]any](t, f.do(t, request{method: http.MethodGet, path: "/api/v1/persons", cookie: owner}))["items"].([]any)
	families := decode[map[string]any](t, f.do(t, request{method: http.MethodGet, path: "/api/v1/families", cookie: owner}))["items"].([]any)
	if len(persons) != 1 || len(families) != 1 {
		t.Fatalf("persons = %v, families = %v, want one of each", persons, families)
	}
	lists := []string{
		"/api/v1/persons/" + persons[0].(map[string]any)["id"].(string) + "/media",
		"/api/v1/families/" + families[0].(map[string]any)["id"].(string) + "/media",
	}

	principals := []struct {
		name     string
		cookie   *http.Cookie
		seesPath bool
	}{
		{"owner", owner, true},
		{"editor", cookies[repository.RoleEditor], true},
		{"viewer", cookies[repository.RoleViewer], false},
		{"anonymous", nil, false},
	}
	for _, p := range principals {
		wantFile, wantTran := localFileBase, localTranBase
		if p.seesPath {
			wantFile, wantTran = localFilePath, localTranPath
		}
		get := func(path string) *httpBody {
			t.Helper()
			rec := f.do(t, request{method: http.MethodGet, path: path, cookie: p.cookie})
			if rec.Code != http.StatusOK {
				t.Fatalf("%s GET %s: %d %s", p.name, path, rec.Code, rec.Body)
			}
			return &httpBody{rec.Body.String(), decode[map[string]any](t, rec)}
		}
		var items []any
		for _, list := range lists {
			got := get(list)
			if !p.seesPath && strings.Contains(got.raw, localPathMarks) {
				t.Errorf("%s GET %s shows a local path: %s", p.name, list, got.raw)
			}
			items = append(items, got.json["items"].([]any)...)
		}
		if len(items) != 3 {
			t.Fatalf("%s: media items = %v, want 3", p.name, items)
		}
		for _, item := range items {
			id := item.(map[string]any)["id"].(string)
			got := get("/api/v1/media/" + id)
			if !p.seesPath && strings.Contains(got.raw, localPathMarks) {
				t.Errorf("%s GET /media/%s shows a local path: %s", p.name, id, got.raw)
			}
			for _, files := range []any{item.(map[string]any)["files"], got.json["files"]} {
				file := files.([]any)[0].(map[string]any)
				switch file["path"] {
				case webFileURL:
				case wantFile:
					tran := file["translations"].([]any)[0].(map[string]any)
					if tran["path"] != wantTran {
						t.Errorf("%s: media %s translation path = %v, want %q", p.name, id, tran["path"], wantTran)
					}
				default:
					t.Errorf("%s: media %s path = %v, want %q or %q", p.name, id, file["path"], wantFile, webFileURL)
				}
			}
		}
	}

	rec := f.do(t, request{method: http.MethodGet, path: "/api/v1/gedcom/export", cookie: owner})
	if rec.Code != http.StatusOK {
		t.Fatalf("export: %d %s", rec.Code, rec.Body)
	}
	for _, want := range []string{"FILE " + localFilePath, "TRAN " + localTranPath, "FILE " + webFileURL} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("owner's GEDCOM export lacks %q:\n%s", want, rec.Body)
		}
	}
}

// httpBody is a response body as text and decoded.
type httpBody struct {
	raw  string
	json map[string]any
}
