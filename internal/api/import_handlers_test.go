package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository/memory"
)

func setupImportTestServer(t *testing.T) *api.Server {
	t.Helper()
	cfg := &config.Config{
		AuthMode:  config.AuthModeOpen,
		Port:      8080,
		LogFormat: "text",
	}
	eventStore := memory.NewEventStore()
	snapshotStore := memory.NewSnapshotStore(eventStore)
	readStore := memory.NewReadModelStore()
	return api.NewServer(cfg, eventStore, readStore, snapshotStore, nil)
}

const testGedcom = `0 HEAD
1 SOUR Test
1 GEDC
2 VERS 5.5
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @I1@ INDI
1 NAME John /Doe/
1 SEX M
1 BIRT
2 DATE 15 JAN 1850
2 PLAC Springfield, IL
1 DEAT
2 DATE 20 MAR 1920
2 PLAC Chicago, IL
0 @I2@ INDI
1 NAME Jane /Smith/
1 SEX F
1 BIRT
2 DATE ABT 1855
2 PLAC Boston, MA
0 @I3@ INDI
1 NAME Junior /Doe/
1 SEX M
1 BIRT
2 DATE 1880
0 @F1@ FAM
1 HUSB @I1@
1 WIFE @I2@
1 CHIL @I3@
1 MARR
2 DATE 10 JUN 1875
2 PLAC Springfield, IL
0 TRLR
`

func TestImportGedcom_Success(t *testing.T) {
	server := setupImportTestServer(t)

	// Create multipart form with GEDCOM file
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "test.ged")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(part, testGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var result map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	// Verify counts
	personsImported := int(result["persons_imported"].(float64))
	if personsImported != 3 {
		t.Errorf("Expected 3 persons imported, got %d", personsImported)
	}

	familiesImported := int(result["families_imported"].(float64))
	if familiesImported != 1 {
		t.Errorf("Expected 1 family imported, got %d", familiesImported)
	}

	// Verify success flag
	if result["success"] != true {
		t.Error("Response should include success: true")
	}
}

// twoOwnerMediaGedcom has one OBJE record linked from two owners, which the
// import turns into two media items.
const twoOwnerMediaGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @M1@ OBJE
1 FILE photos/wedding.jpg
2 FORM image/jpeg
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
0 @I2@ INDI
1 NAME Jane /Smith/
1 OBJE @M1@
0 TRLR
`

func TestImportGedcom_ReportsMediaImported(t *testing.T) {
	server := setupImportTestServer(t)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "media.ged")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(part, twoOwnerMediaGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var result struct {
		MediaImported *int `json:"media_imported"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}
	if result.MediaImported == nil {
		t.Fatalf("response lacks media_imported: %s", rec.Body.String())
	}
	if *result.MediaImported != 2 {
		t.Errorf("media_imported = %d, want 2 (one per owner of @M1@)", *result.MediaImported)
	}
}

func TestImportGedcom_NoFile(t *testing.T) {
	server := setupImportTestServer(t)

	// Create empty multipart form
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestImportGedcom_InvalidExtension(t *testing.T) {
	server := setupImportTestServer(t)

	// Create multipart form with wrong file extension but valid GEDCOM content.
	// The server validates content, not file extension, so this should succeed.
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "test.txt")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(part, testGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	// Server accepts valid GEDCOM content regardless of file extension
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var result map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	if result["success"] != true {
		t.Error("Import should succeed with valid GEDCOM content")
	}
}

func TestImportGedcom_VerifyPersonsCreated(t *testing.T) {
	server := setupImportTestServer(t)

	// Import GEDCOM
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, testGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Import failed: %d: %s", rec.Code, rec.Body.String())
	}

	// Verify persons are accessible via search
	req = httptest.NewRequest(http.MethodGet, "/api/v1/search?q=Doe", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Search failed: %d: %s", rec.Code, rec.Body.String())
	}

	var searchResult map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &searchResult)

	total := int(searchResult["total"].(float64))
	if total < 2 {
		t.Errorf("Expected at least 2 persons with surname 'Doe', got %d", total)
	}
}

func TestImportGedcom_VerifyFamiliesCreated(t *testing.T) {
	server := setupImportTestServer(t)

	// Import GEDCOM
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, testGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Import failed: %d: %s", rec.Code, rec.Body.String())
	}

	// Verify families are accessible
	req = httptest.NewRequest(http.MethodGet, "/api/v1/families", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("List families failed: %d: %s", rec.Code, rec.Body.String())
	}

	var listResult map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &listResult)

	families := listResult["items"].([]interface{})
	if len(families) != 1 {
		t.Errorf("Expected 1 family, got %d", len(families))
	}
}

func TestImportGedcom_EmptyFile(t *testing.T) {
	server := setupImportTestServer(t)

	// Create multipart form with empty GEDCOM (just header and trailer)
	emptyGedcom := `0 HEAD
1 GEDC
2 VERS 5.5
1 CHAR UTF-8
0 TRLR
`

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "empty.ged")
	io.WriteString(part, emptyGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	// Empty GEDCOM should fail validation
	if rec.Code != http.StatusBadRequest && rec.Code != http.StatusInternalServerError {
		t.Fatalf("Expected status 400 or 500 for empty GEDCOM, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestImportGedcom_MissingNames(t *testing.T) {
	server := setupImportTestServer(t)

	// GEDCOM with individual missing name
	gedcom := `0 HEAD
1 GEDC
2 VERS 5.5
1 CHAR UTF-8
0 @I1@ INDI
1 SEX M
0 TRLR
`

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, gedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Import should succeed with warnings, got %d: %s", rec.Code, rec.Body.String())
	}

	var result map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &result)

	// Should have warnings about missing name
	warnings := result["warnings"].([]interface{})
	if len(warnings) == 0 {
		t.Error("Expected warnings for missing name")
	}

	// Person should still be imported (with Unknown names)
	personsImported := int(result["persons_imported"].(float64))
	if personsImported != 1 {
		t.Errorf("Expected 1 person imported, got %d", personsImported)
	}
}

func TestImportGedcom_GedExtension(t *testing.T) {
	server := setupImportTestServer(t)

	// Create multipart form with .GED extension (uppercase)
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "TEST.GED")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(part, testGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200 for .GED extension, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestImportGedcom_NoContentType(t *testing.T) {
	server := setupImportTestServer(t)

	// Request without content-type header
	// Note: The generated strict server returns 500 when multipart parsing fails
	// due to missing Content-Type. Ideally this would be 400, but the generated
	// code doesn't handle this case gracefully.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", bytes.NewReader([]byte{}))
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	// Server returns 500 when content-type is missing (multipart parsing failure)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("Expected status 500, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestImportGedcom_MalformedWithWarnings(t *testing.T) {
	server := setupImportTestServer(t)

	// GEDCOM with syntax errors that should still partially import
	malformedGedcom := `0 HEAD
1 SOUR Test
1 GEDC
2 VERS 5.5
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @I1@ INDI
1 NAME John /Doe/
1 SEX M
THIS IS NOT A VALID GEDCOM LINE
0 @I2@ INDI
1 NAME Jane /Smith/
1 SEX F
0 TRLR
`

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "malformed.ged")
	if err != nil {
		t.Fatal(err)
	}
	io.WriteString(part, malformedGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200 for malformed GEDCOM (lenient mode), got %d: %s", rec.Code, rec.Body.String())
	}

	var result map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	// Should have imported persons despite syntax errors
	personsImported := int(result["persons_imported"].(float64))
	if personsImported != 2 {
		t.Errorf("Expected 2 persons imported, got %d", personsImported)
	}

	// Should have success flag
	if result["success"] != true {
		t.Error("Response should include success: true")
	}

	// Should have diagnostics (warnings or errors) about the bad line
	hasWarnings := false
	hasErrors := false
	if w, ok := result["warnings"]; ok && w != nil {
		warnings := w.([]interface{})
		if len(warnings) > 0 {
			hasWarnings = true
		}
	}
	if e, ok := result["errors"]; ok && e != nil {
		errs := e.([]interface{})
		if len(errs) > 0 {
			hasErrors = true
		}
	}
	if !hasWarnings && !hasErrors {
		t.Error("Expected warnings or errors about malformed GEDCOM lines")
	}
}

// A family's own NOTEs, its marriage NOTEs and its marriage TYPE come back
// from both the family list and the family detail, and are omitted when the
// family has none. A NOTE pointer is returned verbatim, as Person.notes
// returns one (#1350).
func TestImportGedcom_FamilyNotesReturned(t *testing.T) {
	server := setupImportTestServer(t)

	const gedcom = `0 HEAD
1 SOUR Test
1 GEDC
2 VERS 5.5
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @I1@ INDI
1 NAME John /Doe/
0 @I2@ INDI
1 NAME Will /Roe/
0 @I3@ INDI
1 NAME Sam /Poe/
0 @N1@ NOTE Shared family note
0 @F1@ FAM
1 HUSB @I1@
1 MARR
2 TYPE Civil
2 NOTE Married at the town hall
1 NOTE Lived on the farm
0 @F2@ FAM
1 HUSB @I2@
1 NOTE @N1@
0 @F3@ FAM
1 HUSB @I3@
0 TRLR
`
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, gedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Import failed: %d: %s", rec.Code, rec.Body.String())
	}

	want := map[string]map[string]string{
		"John": {"notes": "Lived on the farm", "marriage_notes": "Married at the town hall", "marriage_type_detail": "Civil"},
		"Will": {"notes": "@N1@"},
		"Sam":  {},
	}
	keys := []string{"notes", "marriage_notes", "marriage_type_detail"}
	check := func(label string, family map[string]interface{}, expected map[string]string) {
		t.Helper()
		for _, key := range keys {
			value, present := family[key]
			wantValue, wantPresent := expected[key]
			switch {
			case wantPresent && value != wantValue:
				t.Errorf("%s: %s = %v, want %q", label, key, value, wantValue)
			case !wantPresent && present:
				t.Errorf("%s: %s = %v, want it omitted", label, key, value)
			}
		}
	}
	partnerName := func(family map[string]interface{}) string {
		partner, _ := family["partner1"].(map[string]interface{})
		name, _ := partner["given_name"].(string)
		return name
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/families", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("List families failed: %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Items []map[string]interface{} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(list.Items) != len(want) {
		t.Fatalf("got %d families, want %d", len(list.Items), len(want))
	}
	for _, item := range list.Items {
		name := partnerName(item)
		expected, ok := want[name]
		if !ok {
			t.Fatalf("unexpected family with partner %q", name)
		}
		check("list "+name, item, expected)

		req = httptest.NewRequest(http.MethodGet, "/api/v1/families/"+item["id"].(string), http.NoBody)
		rec = httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("Get family failed: %d: %s", rec.Code, rec.Body.String())
		}
		var detail map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
			t.Fatalf("unmarshal detail: %v", err)
		}
		check("detail "+name, detail, expected)
	}
}

// notKeptGedcom has a repository extension the import does not keep.
const notKeptGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @R1@ REPO
1 NAME Archive
1 _SHELF B4
0 @I1@ INDI
1 NAME John /Doe/
0 TRLR
`

// Both import endpoints list the structures an import did not keep, and an
// empty list, not null or nothing, when it kept every line (#1861). For a file
// too large to count them, they omit not_kept and warn (#1942).
func TestImportGedcom_ReportsNotKept(t *testing.T) {
	type notKept struct {
		Path  string `json:"path"`
		Count int    `json:"count"`
	}
	type message struct {
		Message string `json:"message"`
	}
	var large strings.Builder
	large.WriteString("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n0 @I1@ INDI\n1 NAME John /Doe/\n")
	for i := 1; i <= command.NotKeptMaxRecords; i++ {
		fmt.Fprintf(&large, "0 @N%d@ NOTE Note %d\n", i, i)
	}
	large.WriteString("0 TRLR\n")
	tests := []struct {
		name string
		file string
		want []notKept // nil: not_kept is absent
	}{
		{"every line kept", testGedcom, []notKept{}},
		{"an extension not kept", notKeptGedcom, []notKept{{Path: "REPO._SHELF", Count: 1}}},
		{"too many records to count", large.String(), nil},
	}
	for endpoint, stream := range map[string]bool{"/api/v1/gedcom/import": false, "/api/v1/gedcom/import/stream": true} {
		for _, tt := range tests {
			t.Run(endpoint+"/"+tt.name, func(t *testing.T) {
				server := setupImportTestServer(t)
				body := &bytes.Buffer{}
				writer := multipart.NewWriter(body)
				part, err := writer.CreateFormFile("file", "test.ged")
				if err != nil {
					t.Fatal(err)
				}
				io.WriteString(part, tt.file)
				writer.Close()

				req := httptest.NewRequest(http.MethodPost, endpoint, body)
				req.Header.Set("Content-Type", writer.FormDataContentType())
				rec := httptest.NewRecorder()
				server.Echo().ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("Expected status 200, got %d: %s", rec.Code, rec.Body.String())
				}

				payload := rec.Body.Bytes()
				if stream {
					events := parseSSE(rec.Body.String())
					payload = []byte(events[len(events)-1].data)
				}
				var result struct {
					NotKept  *[]notKept `json:"not_kept"`
					Warnings []message  `json:"warnings"`
				}
				if err := json.Unmarshal(payload, &result); err != nil {
					t.Fatalf("Failed to parse response: %v", err)
				}
				if tt.want == nil {
					var raw map[string]json.RawMessage
					if err := json.Unmarshal(payload, &raw); err != nil {
						t.Fatalf("Failed to parse response: %v", err)
					}
					if _, ok := raw["not_kept"]; ok {
						t.Errorf("response has a not_kept key, want it omitted: %s", payload)
					}
					if result.NotKept != nil {
						t.Errorf("not_kept = %v, want it absent", *result.NotKept)
					}
					if !slices.ContainsFunc(result.Warnings, func(w message) bool {
						return strings.Contains(w.Message, "did not keep were not counted")
					}) {
						t.Errorf("no warning that not_kept was not counted: %v", result.Warnings)
					}
					return
				}
				if result.NotKept == nil {
					t.Fatalf("response lacks not_kept: %s", payload)
				}
				if !slices.Equal(*result.NotKept, tt.want) {
					t.Errorf("not_kept = %v, want %v", *result.NotKept, tt.want)
				}
			})
		}
	}
}
