package api_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/exporter"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// Social Security numbers in citation text are masked to ***-**-NNNN for
// every principal below editor, on every surface that shows citation text,
// and kept as written for editors, owners and their GEDCOM export (#1827).

const (
	ssnPage       = "Number: 123-45-6789; Issue State: Ohio; Issue Date: Before 1951"
	ssnPageMasked = "Number: ***-**-6789; Issue State: Ohio; Issue Date: Before 1951"
	// ssnLookalike holds identifiers that resemble the pattern but are not
	// Social Security numbers, so no one sees them altered.
	ssnLookalike = "Cert. 1123-45-67890; Tel. 555-123-4567; No. 123-45-6789-01"
)

// ssnGedcom is a dead person whose death cites the Social Security Death
// Index with the number in PAGE and DATA.TEXT, and whose birth cites a
// register with look-alike numbers.
const ssnGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @I1@ INDI
1 NAME Dora /Smith/
1 SEX F
1 BIRT
2 DATE 1850
2 SOUR @S2@
3 PAGE ` + ssnLookalike + `
1 DEAT
2 DATE 1920
2 SOUR @S1@
3 PAGE ` + ssnPage + `
3 DATA
4 TEXT SSN 123-45-6789 issued in Ohio
0 @S1@ SOUR
1 TITL Social Security Death Index
0 @S2@ SOUR
1 TITL Town Register
0 TRLR
`

// ssnFixture imports ssnGedcom as the owner and lets visitors in.
func ssnFixture(t *testing.T) (*authFixture, []privacyPrincipal) {
	t.Helper()
	f, cookies := rolesFixture(t)
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "ssdi.ged")
	_, _ = io.WriteString(part, ssnGedcom)
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.AddCookie(cookies[repository.RoleOwner])
	rec := httptest.NewRecorder()
	f.server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	settings := repository.DefaultTreeSettings()
	settings.AnonymousAccess = repository.AnonymousAccessViewer
	if err := f.accounts.SaveTreeSettings(context.Background(), repository.DefaultTreeID, settings); err != nil {
		t.Fatalf("SaveTreeSettings: %v", err)
	}
	return f, []privacyPrincipal{
		{"owner", cookies[repository.RoleOwner], true, true},
		{"editor", cookies[repository.RoleEditor], true, true},
		{"viewer", cookies[repository.RoleViewer], true, false},
		{"anonymous", nil, false, false},
	}
}

// ssnIDs are the imported person, sources and death citation, and a
// citation the owner added from a template.
type ssnIDs struct {
	person, ssdi, register, deathCitation, templated string
}

func lookupSSNIDs(t *testing.T, f *authFixture, owner privacyPrincipal) ssnIDs {
	t.Helper()
	var ids ssnIDs
	persons := owner.getJSON(t, f, "/api/v1/persons?limit=10")
	for _, item := range persons["items"].([]any) {
		if p := item.(map[string]any); p["given_name"] == "Dora" {
			ids.person = p["id"].(string)
		}
	}
	for _, item := range owner.getJSON(t, f, "/api/v1/sources")["sources"].([]any) {
		s := item.(map[string]any)
		if s["title"] == "Social Security Death Index" {
			ids.ssdi = s["id"].(string)
		} else {
			ids.register = s["id"].(string)
		}
	}
	citations := owner.getJSON(t, f, "/api/v1/sources/"+ids.ssdi+"/citations")
	ids.deathCitation = citations["citations"].([]any)[0].(map[string]any)["id"].(string)
	if ids.person == "" || ids.register == "" {
		t.Fatalf("imported IDs = %+v", ids)
	}

	// A templated citation with the number in a field, whose page is then
	// edited to hold it, so the history records it as a changed value.
	rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/citations", cookie: owner.cookie, body: fmt.Sprintf(
		`{"source_id":%q,"fact_type":"person_death","fact_owner_id":%q,"page":"draft","template_id":"vital.death",`+
			`"fields":{"jurisdiction":"Ohio","decedent":"Dora Smith","certificate_num":"123-45-6789"}}`, ids.ssdi, ids.person)})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create citation: %d %s", rec.Code, rec.Body)
	}
	created := decode[map[string]any](t, rec)
	ids.templated = created["id"].(string)
	rec = f.do(t, request{method: http.MethodPut, path: "/api/v1/citations/" + ids.templated, cookie: owner.cookie,
		body: fmt.Sprintf(`{"page":%q,"version":%v}`, ssnPage, created["version"])})
	if rec.Code != http.StatusOK {
		t.Fatalf("update citation: %d %s", rec.Code, rec.Body)
	}
	return ids
}

func TestPrivacySSN_CitationSurfaces(t *testing.T) {
	f, principals := ssnFixture(t)
	ids := lookupSSNIDs(t, f, principals[0])

	surfaces := []struct {
		name, path string
		// lookalike reports whether the surface also shows the register
		// citation with the look-alike numbers.
		lookalike bool
		// signedIn surfaces refuse anonymous visitors (ADR-008 §4).
		signedIn bool
	}{
		{"person page citations", "/api/v1/persons/" + ids.person + "/citations", true, false},
		{"source page citations", "/api/v1/sources/" + ids.ssdi + "/citations", false, false},
		{"source detail", "/api/v1/sources/" + ids.ssdi, false, false},
		{"citation", "/api/v1/citations/" + ids.deathCitation, false, false},
		{"templated citation", "/api/v1/citations/" + ids.templated, false, false},
		{"formatted citation", "/api/v1/citations/" + ids.templated + "/format", false, false},
		{"history", "/api/v1/history?entity_type=citation", false, true},
	}
	for _, p := range principals {
		t.Run(p.name, func(t *testing.T) {
			full := p.seesPrivate // owners and editors
			for _, s := range surfaces {
				if s.signedIn && p.cookie == nil {
					continue
				}
				rec := p.get(t, f, s.path)
				if rec.Code != http.StatusOK {
					t.Fatalf("%s: GET %s: %d %s", s.name, s.path, rec.Code, rec.Body)
				}
				body := strings.ReplaceAll(rec.Body.String(), ssnLookalike, "")
				if strings.Contains(body, "123-45-6789") != full {
					t.Errorf("%s: full number shown %v, want %v: %s", s.name, !full, full, rec.Body)
				}
				if strings.Contains(body, "***-**-6789") == full {
					t.Errorf("%s: masked number shown %v, want %v: %s", s.name, full, !full, rec.Body)
				}
				if s.lookalike && !strings.Contains(rec.Body.String(), ssnLookalike) {
					t.Errorf("%s: look-alike numbers altered: %s", s.name, rec.Body)
				}
			}

			citation := p.getJSON(t, f, "/api/v1/citations/"+ids.deathCitation)
			wantPage, wantText := ssnPageMasked, "SSN ***-**-6789 issued in Ohio"
			if full {
				wantPage, wantText = ssnPage, "SSN 123-45-6789 issued in Ohio"
			}
			if citation["page"] != wantPage || citation["quoted_text"] != wantText {
				t.Errorf("citation page %q, text %q; want %q, %q", citation["page"], citation["quoted_text"], wantPage, wantText)
			}
		})
	}

	// Search returns people and sources, never citation text: the number is
	// not searchable into view. The random IDs of the results are left out, as
	// their digits can contain the number's.
	withoutIDs := strings.NewReplacer(ids.person, "", ids.ssdi, "")
	for _, p := range principals {
		for _, path := range []string{"/api/v1/search?q=Smith", "/api/v1/sources/search?q=Social"} {
			if rec := p.get(t, f, path); rec.Code != http.StatusOK || strings.Contains(withoutIDs.Replace(rec.Body.String()), "6789") {
				t.Errorf("%s: GET %s: %d %s", p.name, path, rec.Code, rec.Body)
			}
		}
	}
}

// An owner's or editor's GEDCOM export writes PAGE exactly as imported: the
// stored value is unchanged.
func TestPrivacySSN_OwnerExportRoundTrips(t *testing.T) {
	f, principals := ssnFixture(t)
	for _, p := range principals[:2] {
		rec := p.get(t, f, "/api/v1/gedcom/export")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s export: %d %s", p.name, rec.Code, rec.Body)
		}
		for _, line := range []string{"3 PAGE " + ssnPage, "3 PAGE " + ssnLookalike, "4 TEXT SSN 123-45-6789 issued in Ohio"} {
			if !strings.Contains(rec.Body.String(), line) {
				t.Errorf("%s export lacks %q:\n%s", p.name, line, rec.Body)
			}
		}
		if strings.Contains(rec.Body.String(), "***") {
			t.Errorf("%s export carries a mask:\n%s", p.name, rec.Body)
		}
	}
}

// An export made for a reader below editor carries the masked text. The
// export routes refuse readers (ADR-007), so the exporters run here over the
// privacy decorator with a reader on the context, as the handlers wire them.
func TestPrivacySSN_ReaderExportMasks(t *testing.T) {
	f, _ := ssnFixture(t)
	store := query.NewPrivacyStore(f.read)
	for _, principal := range []repository.Principal{{Role: repository.RoleViewer}, {Role: repository.RoleViewer, Anonymous: true}} {
		ctx := repository.ContextWithPrincipal(context.Background(), principal)
		var ged bytes.Buffer
		if _, err := gedcom.NewExporter(store).Export(ctx, &ged); err != nil {
			t.Fatal(err)
		}
		var csv bytes.Buffer
		if _, err := exporter.NewDataExporter(store).Export(ctx, &csv, exporter.ExportOptions{
			Format: exporter.FormatCSV, EntityType: exporter.EntityTypeCitations}); err != nil {
			t.Fatal(err)
		}
		for name, out := range map[string]string{"GEDCOM": ged.String(), "CSV": csv.String()} {
			stripped := strings.ReplaceAll(out, ssnLookalike, "")
			if strings.Contains(stripped, "123-45-6789") || !strings.Contains(out, ssnPageMasked) || !strings.Contains(out, ssnLookalike) {
				t.Errorf("anonymous %v: %s export not masked, or look-alikes altered:\n%s", principal.Anonymous, name, out)
			}
		}
		if !strings.Contains(ged.String(), "4 TEXT SSN ***-**-6789 issued in Ohio") {
			t.Errorf("anonymous %v: GEDCOM TEXT not masked:\n%s", principal.Anonymous, ged.String())
		}
	}
}
