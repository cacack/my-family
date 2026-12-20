package api_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/exporter"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func setupExportTestServer(t *testing.T) *api.Server {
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

const exportTestGedcom = `0 HEAD
1 GEDC
2 VERS 5.5
1 CHAR UTF-8
0 @I1@ INDI
1 NAME John /Doe/
1 SEX M
1 BIRT
2 DATE 15 JAN 1850
2 PLAC Springfield, IL
0 @I2@ INDI
1 NAME Jane /Smith/
1 SEX F
1 BIRT
2 DATE ABT 1855
0 @F1@ FAM
1 HUSB @I1@
1 WIFE @I2@
1 MARR
2 DATE 10 JUN 1875
0 TRLR
`

func TestExportGedcom_Empty(t *testing.T) {
	server := setupExportTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Check content type
	contentType := rec.Header().Get("Content-Type")
	if contentType != "application/x-gedcom" {
		t.Errorf("Content-Type = %s, want application/x-gedcom", contentType)
	}

	// Check content disposition
	contentDisposition := rec.Header().Get("Content-Disposition")
	if !strings.Contains(contentDisposition, "attachment") {
		t.Errorf("Content-Disposition should contain 'attachment'")
	}

	// Even empty should have valid GEDCOM structure
	body := rec.Body.String()
	if !strings.HasPrefix(body, "0 HEAD\n") {
		t.Error("Export should start with GEDCOM header")
	}
	if !strings.HasSuffix(body, "0 TRLR\n") {
		t.Error("Export should end with TRLR")
	}
}

func TestExportGedcom_WithData(t *testing.T) {
	server := setupExportTestServer(t)

	// Import some data first
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, exportTestGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Import failed: %d: %s", rec.Code, rec.Body.String())
	}

	// Now export
	req = httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Export failed: %d: %s", rec.Code, rec.Body.String())
	}

	output := rec.Body.String()

	// Should have header
	if !strings.HasPrefix(output, "0 HEAD\n") {
		t.Error("Export should start with header")
	}

	// Should have GEDC version
	if !strings.Contains(output, "2 VERS 5.5\n") {
		t.Error("Export should contain GEDCOM version")
	}

	// Should have individuals
	if !strings.Contains(output, "INDI\n") {
		t.Error("Export should contain individuals")
	}
	if !strings.Contains(output, "1 NAME John /Doe/\n") {
		t.Error("Export should contain John Doe")
	}
	if !strings.Contains(output, "1 NAME Jane /Smith/\n") {
		t.Error("Export should contain Jane Smith")
	}

	// Should have family
	if !strings.Contains(output, "FAM\n") {
		t.Error("Export should contain family")
	}
	if !strings.Contains(output, "1 HUSB @I") {
		t.Error("Export should contain HUSB reference")
	}
	if !strings.Contains(output, "1 WIFE @I") {
		t.Error("Export should contain WIFE reference")
	}

	// Should have marriage
	if !strings.Contains(output, "1 MARR\n") {
		t.Error("Export should contain marriage event")
	}
	if !strings.Contains(output, "2 DATE 10 JUN 1875\n") {
		t.Error("Export should contain marriage date")
	}

	// Should have trailer
	if !strings.HasSuffix(output, "0 TRLR\n") {
		t.Error("Export should end with trailer")
	}
}

func TestExportGedcom_RoundTrip(t *testing.T) {
	server := setupExportTestServer(t)

	// Import data
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, exportTestGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	// Export data
	req = httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	output := rec.Body.String()

	// Key data should survive round-trip
	keyData := []string{
		"John /Doe/",
		"Jane /Smith/",
		"1 SEX M",
		"1 SEX F",
		"15 JAN 1850",
		"ABT 1855",
		"Springfield, IL",
		"10 JUN 1875",
	}

	for _, data := range keyData {
		if !strings.Contains(output, data) {
			t.Errorf("Round-trip should preserve: %s", data)
		}
	}
}

// TestExportGedcom_Royal92EveryIndividualOnce exports a tree larger than one
// export page with same-named people: each individual must appear exactly once
// (#1176, where one "Paul von_Hugel" was exported twice and the other dropped).
func TestExportGedcom_Royal92EveryIndividualOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping large file test in short mode")
	}
	data, err := os.ReadFile("../../testdata/gedcom-5.5/royal92.ged")
	if err != nil {
		t.Fatalf("read royal92.ged: %v", err)
	}
	server := setupExportTestServer(t)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "royal92.ged")
	part.Write(data)
	writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import status %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	// A person's xref comes from its id, so a person exported twice repeats one.
	indi, xrefs := 0, map[string]bool{}
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if strings.HasPrefix(line, "0 @") && strings.HasSuffix(line, "@ INDI") {
			indi++
			xrefs[line] = true
		}
	}
	if indi != 3010 || len(xrefs) != 3010 {
		t.Errorf("export has %d INDI records with %d distinct xrefs, want 3010 of each", indi, len(xrefs))
	}
}

// JSON/CSV Export API Tests

func TestExportTree_Empty(t *testing.T) {
	server := setupExportTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/export/tree", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Check Content-Type
	contentType := rec.Header().Get("Content-Type")
	if !strings.HasPrefix(contentType, "application/json") {
		t.Errorf("Content-Type = %s, want application/json", contentType)
	}

	// Verify valid JSON structure
	var data map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatalf("Invalid JSON: %v", err)
	}

	// Empty export should have empty arrays
	persons, ok := data["persons"].([]interface{})
	if !ok {
		t.Fatal("Expected 'persons' array in response")
	}
	if len(persons) != 0 {
		t.Errorf("Expected empty persons array, got %d items", len(persons))
	}

	families, ok := data["families"].([]interface{})
	if !ok {
		t.Fatal("Expected 'families' array in response")
	}
	if len(families) != 0 {
		t.Errorf("Expected empty families array, got %d items", len(families))
	}
}

func TestExportTree_WithData(t *testing.T) {
	server := setupExportTestServer(t)

	// Import data first
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, exportTestGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Import failed: %d: %s", rec.Code, rec.Body.String())
	}

	// Export tree as JSON
	req = httptest.NewRequest(http.MethodGet, "/api/v1/export/tree", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify JSON structure with data
	var data map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatalf("Invalid JSON: %v", err)
	}

	persons := data["persons"].([]interface{})
	if len(persons) != 2 {
		t.Errorf("Expected 2 persons, got %d", len(persons))
	}

	families := data["families"].([]interface{})
	if len(families) != 1 {
		t.Errorf("Expected 1 family, got %d", len(families))
	}
}

func TestExportPersons_JSON(t *testing.T) {
	server := setupExportTestServer(t)

	// Import data first
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, exportTestGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	// Export persons as JSON (default format)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/export/persons", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Check Content-Type
	contentType := rec.Header().Get("Content-Type")
	if !strings.HasPrefix(contentType, "application/json") {
		t.Errorf("Content-Type = %s, want application/json", contentType)
	}

	// Verify valid JSON object with persons array and total
	var result struct {
		Persons []map[string]interface{} `json:"persons"`
		Total   int                      `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Invalid JSON: %v", err)
	}

	if len(result.Persons) != 2 {
		t.Errorf("Expected 2 persons, got %d", len(result.Persons))
	}
	if result.Total != 2 {
		t.Errorf("Expected total 2, got %d", result.Total)
	}
}

func TestExportPersons_WithAllFields(t *testing.T) {
	server := setupExportTestServer(t)

	// Import data
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, exportTestGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	// Export persons
	req = httptest.NewRequest(http.MethodGet, "/api/v1/export/persons", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", rec.Code)
	}

	// Verify JSON contains all expected fields
	var result struct {
		Persons []map[string]interface{} `json:"persons"`
		Total   int                      `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Invalid JSON: %v", err)
	}

	if len(result.Persons) > 0 {
		person := result.Persons[0]
		if _, ok := person["id"]; !ok {
			t.Error("Person should have id field")
		}
		if _, ok := person["given_name"]; !ok {
			t.Error("Person should have given_name field")
		}
		if _, ok := person["surname"]; !ok {
			t.Error("Person should have surname field")
		}
	}
}

func TestExportFamilies_JSON(t *testing.T) {
	server := setupExportTestServer(t)

	// Import data
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, exportTestGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	// Export families as JSON
	req = httptest.NewRequest(http.MethodGet, "/api/v1/export/families", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Check Content-Type
	contentType := rec.Header().Get("Content-Type")
	if !strings.HasPrefix(contentType, "application/json") {
		t.Errorf("Content-Type = %s, want application/json", contentType)
	}

	// Verify valid JSON object with families array and total
	var result struct {
		Families []map[string]interface{} `json:"families"`
		Total    int                      `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Invalid JSON: %v", err)
	}

	if len(result.Families) != 1 {
		t.Errorf("Expected 1 family, got %d", len(result.Families))
	}
	if result.Total != 1 {
		t.Errorf("Expected total 1, got %d", result.Total)
	}
}

func TestExportPersons_Empty(t *testing.T) {
	server := setupExportTestServer(t)

	// Export persons without importing data (empty database)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/export/persons", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", rec.Code)
	}

	// Verify JSON object with empty persons array
	var result struct {
		Persons []map[string]interface{} `json:"persons"`
		Total   int                      `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Invalid JSON: %v", err)
	}

	if len(result.Persons) != 0 {
		t.Errorf("Expected empty array, got %d items", len(result.Persons))
	}
	if result.Total != 0 {
		t.Errorf("Expected total 0, got %d", result.Total)
	}
}

func TestExportFamilies_Empty(t *testing.T) {
	server := setupExportTestServer(t)

	// Export families without importing data
	req := httptest.NewRequest(http.MethodGet, "/api/v1/export/families", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", rec.Code)
	}

	// Verify JSON object with empty families array
	var result struct {
		Families []map[string]interface{} `json:"families"`
		Total    int                      `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Invalid JSON: %v", err)
	}

	if len(result.Families) != 0 {
		t.Errorf("Expected empty array, got %d items", len(result.Families))
	}
	if result.Total != 0 {
		t.Errorf("Expected total 0, got %d", result.Total)
	}
}

// Export estimate endpoint tests

func TestGetExportEstimate_Empty(t *testing.T) {
	server := setupExportTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/export/estimate", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Check Content-Type
	contentType := rec.Header().Get("Content-Type")
	if !strings.HasPrefix(contentType, "application/json") {
		t.Errorf("Content-Type = %s, want application/json", contentType)
	}

	// Verify valid JSON structure
	var result struct {
		PersonCount    int   `json:"person_count"`
		FamilyCount    int   `json:"family_count"`
		SourceCount    int   `json:"source_count"`
		CitationCount  int   `json:"citation_count"`
		EventCount     int   `json:"event_count"`
		NoteCount      int   `json:"note_count"`
		TotalRecords   int   `json:"total_records"`
		EstimatedBytes int64 `json:"estimated_bytes"`
		IsLargeExport  bool  `json:"is_large_export"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Invalid JSON: %v", err)
	}

	// Empty export should have zero counts
	if result.PersonCount != 0 {
		t.Errorf("PersonCount = %d, want 0", result.PersonCount)
	}
	if result.FamilyCount != 0 {
		t.Errorf("FamilyCount = %d, want 0", result.FamilyCount)
	}
	if result.TotalRecords != 0 {
		t.Errorf("TotalRecords = %d, want 0", result.TotalRecords)
	}
	if result.IsLargeExport {
		t.Error("IsLargeExport = true, want false for empty database")
	}
}

func TestGetExportEstimate_WithData(t *testing.T) {
	server := setupExportTestServer(t)

	// Import data first
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, exportTestGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Import failed: %d: %s", rec.Code, rec.Body.String())
	}

	// Now get estimate
	req = httptest.NewRequest(http.MethodGet, "/api/v1/export/estimate", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var result struct {
		PersonCount    int   `json:"person_count"`
		FamilyCount    int   `json:"family_count"`
		SourceCount    int   `json:"source_count"`
		TotalRecords   int   `json:"total_records"`
		EstimatedBytes int64 `json:"estimated_bytes"`
		IsLargeExport  bool  `json:"is_large_export"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Invalid JSON: %v", err)
	}

	// Should have persons and families from imported data
	if result.PersonCount != 2 {
		t.Errorf("PersonCount = %d, want 2", result.PersonCount)
	}
	if result.FamilyCount != 1 {
		t.Errorf("FamilyCount = %d, want 1", result.FamilyCount)
	}
	if result.TotalRecords < 3 {
		t.Errorf("TotalRecords = %d, want >= 3", result.TotalRecords)
	}
	if result.EstimatedBytes <= 0 {
		t.Errorf("EstimatedBytes = %d, want > 0", result.EstimatedBytes)
	}
	// Small test data should not be large export
	if result.IsLargeExport {
		t.Error("IsLargeExport = true, want false for small data")
	}
}

func TestExportGedcom_VersionParam(t *testing.T) {
	server := setupExportTestServer(t)

	// Import some data first.
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, exportTestGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Import failed: %d: %s", rec.Code, rec.Body.String())
	}

	tests := []struct {
		name    string
		query   string
		wantTag string
	}{
		{name: "explicit 5.5.1", query: "?version=5.5.1", wantTag: "2 VERS 5.5.1\n"},
		{name: "explicit 7.0", query: "?version=7.0", wantTag: "2 VERS 7.0\n"},
		{name: "default", query: "", wantTag: "2 VERS 5.5\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export"+tt.query, http.NoBody)
			rec := httptest.NewRecorder()
			server.Echo().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("Export failed: %d: %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tt.wantTag) {
				t.Errorf("output should contain %q; got:\n%s", tt.wantTag, rec.Body.String())
			}
		})
	}
}

// Uses a non-FamilySearch EXID so a 5.5.x downgrade is genuinely lossy: a
// FamilySearch ARK would be mapped to _FSFTID and report no loss (issue #599).
const exportPreviewGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
1 CHAR UTF-8
0 @I1@ INDI
1 NAME Test /Person/
1 EXID 12345678
2 TYPE https://www.findagrave.com
0 TRLR
`

func TestPreviewGedcomExport(t *testing.T) {
	server := setupExportTestServer(t)

	// Import data carrying a 7.0-only feature (EXID).
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, exportPreviewGedcom)
	writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Import failed: %d: %s", rec.Code, rec.Body.String())
	}

	// Downgrade preview to 5.5.1 reports EXID data loss without producing a file.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export/preview?version=5.5.1", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Preview failed: %d: %s", rec.Code, rec.Body.String())
	}
	var preview api.ExportPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatalf("decode: %v; body=%s", err, rec.Body.String())
	}
	if preview.SourceVersion != "7.0" || preview.TargetVersion != "5.5.1" {
		t.Errorf("source=%q target=%q, want 7.0/5.5.1", preview.SourceVersion, preview.TargetVersion)
	}
	if !preview.HasDataLoss || len(preview.DataLoss) == 0 {
		t.Fatalf("expected data loss downgrading EXID; got %+v", preview)
	}
	foundEXID := false
	for _, d := range preview.DataLoss {
		if strings.Contains(d.Feature, "EXID") {
			foundEXID = true
			// affectedRecords must carry the XREF of the affected individual.
			if d.AffectedRecords == nil || len(*d.AffectedRecords) == 0 {
				t.Errorf("EXID data loss should list affectedRecords; got %+v", d)
			} else if (*d.AffectedRecords)[0] != "@I1@" {
				t.Errorf("affectedRecords[0] = %q, want @I1@", (*d.AffectedRecords)[0])
			}
		}
	}
	if !foundEXID {
		t.Errorf("data loss should mention EXID; got %+v", preview.DataLoss)
	}

	// Omitting the version defaults to 5.5 but auto-upgrades to 7.0 because the
	// data requires it, so there is no downgrade and no data loss.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export/preview", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Preview default failed: %d: %s", rec.Code, rec.Body.String())
	}
	var previewDefault api.ExportPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &previewDefault); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if previewDefault.TargetVersion != "7.0" || previewDefault.HasDataLoss {
		t.Errorf("default preview: target=%q hasDataLoss=%v, want 7.0 / false", previewDefault.TargetVersion, previewDefault.HasDataLoss)
	}

	// Preview at 7.0 keeps everything; no loss.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export/preview?version=7.0", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Preview 7.0 failed: %d: %s", rec.Code, rec.Body.String())
	}
	var preview70 api.ExportPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &preview70); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if preview70.HasDataLoss {
		t.Errorf("7.0 preview should have no data loss; got %+v", preview70.DataLoss)
	}
}

func TestGedcomExport_SurfacesAmbiguousPointerWarning(t *testing.T) {
	// Two notes stored as @N1@ (data imported before #1228) make a person's
	// NOTE @N1@ ambiguous: both the export and its preview must say so.
	ctx := context.Background()
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	for _, text := range []string{"First", "Second"} {
		if err := readStore.SaveNote(ctx, domain.MainBranchID, &repository.NoteReadModel{ID: uuid.New(), Text: text, GedcomXref: "@N1@"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{ID: uuid.New(), GivenName: "Ann", Surname: "Doe", Notes: "@N1@"}); err != nil {
		t.Fatal(err)
	}
	server := api.NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}, eventStore, readStore, memory.NewSnapshotStore(eventStore), nil)

	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export", http.NoBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("Export failed: %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Export-Warnings"); !strings.Contains(got, "@N1@") {
		t.Errorf("X-Export-Warnings = %q, want a warning naming @N1@", got)
	}

	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export/preview", http.NoBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("Preview failed: %d: %s", rec.Code, rec.Body.String())
	}
	var preview api.ExportPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatalf("decode: %v; body=%s", err, rec.Body.String())
	}
	if preview.Warnings == nil || len(*preview.Warnings) != 1 || !strings.Contains((*preview.Warnings)[0], "@N1@") {
		t.Errorf("preview warnings = %v, want one naming @N1@", preview.Warnings)
	}
}

func TestGedcomExport_ReportsHistoricalEventsNotExported(t *testing.T) {
	// GEDCOM has no place for the tree's historical events (ADR-012), so the
	// preview counts them at every version, as does the export estimate, and
	// both say nothing when there are none (#2105).
	tests := []struct {
		name        string
		userEntered int
		hidden      []string
		want        *api.HistoricalEventsNotExported
	}{
		{name: "none", want: nil},
		{name: "user-entered only", userEntered: 2, want: &api.HistoricalEventsNotExported{UserEntered: 2}},
		{name: "hidden only", hidden: []string{"wikidata:Q8676"}, want: &api.HistoricalEventsNotExported{HiddenBundled: 1}},
		{name: "both", userEntered: 1, hidden: []string{"wikidata:Q8676", "wikidata:Q1"}, want: &api.HistoricalEventsNotExported{UserEntered: 1, HiddenBundled: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			eventStore := memory.NewEventStore()
			readStore := memory.NewReadModelStore()
			for i := range tt.userEntered {
				event := &repository.HistoricalEventReadModel{ID: uuid.New(), Name: fmt.Sprintf("Flood %d", i), StartYear: 1900 + i, Category: domain.HistoricalEventWar}
				if err := readStore.SaveHistoricalEvent(ctx, event); err != nil {
					t.Fatal(err)
				}
			}
			for _, id := range tt.hidden {
				if err := readStore.SetHistoricalEventHidden(ctx, id, true); err != nil {
					t.Fatal(err)
				}
			}
			server := api.NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}, eventStore, readStore, memory.NewSnapshotStore(eventStore), nil)

			for _, path := range []string{"/api/v1/gedcom/export/preview", "/api/v1/gedcom/export/preview?version=5.5.1"} {
				rec := httptest.NewRecorder()
				server.Echo().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
				if rec.Code != http.StatusOK {
					t.Fatalf("%s: %d: %s", path, rec.Code, rec.Body.String())
				}
				if tt.want == nil && strings.Contains(rec.Body.String(), "historicalEventsNotExported") {
					t.Errorf("%s: body = %s, want no historicalEventsNotExported", path, rec.Body.String())
				}
				var preview api.ExportPreview
				if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
					t.Fatalf("decode: %v; body=%s", err, rec.Body.String())
				}
				got := preview.HistoricalEventsNotExported
				if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
					t.Errorf("%s: historicalEventsNotExported = %+v, want %+v", path, got, tt.want)
				}
				if preview.HasDataLoss {
					t.Errorf("%s: hasDataLoss = true, want false: historical events are not a version downgrade", path)
				}
			}

			// The estimate carries the same counts cheaply, for the export page's notice.
			rec := httptest.NewRecorder()
			server.Echo().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/export/estimate", http.NoBody))
			if rec.Code != http.StatusOK {
				t.Fatalf("estimate: %d: %s", rec.Code, rec.Body.String())
			}
			if tt.want == nil && strings.Contains(rec.Body.String(), "historicalEventsNotExported") {
				t.Errorf("estimate: body = %s, want no historicalEventsNotExported", rec.Body.String())
			}
			var estimate api.ExportEstimate
			if err := json.Unmarshal(rec.Body.Bytes(), &estimate); err != nil {
				t.Fatalf("decode estimate: %v; body=%s", err, rec.Body.String())
			}
			if got := estimate.HistoricalEventsNotExported; (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Errorf("estimate: historicalEventsNotExported = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestGedcomExport_BoundsWarningsHeader(t *testing.T) {
	// A tree that holds two copies of a 1000-note file (imported before
	// #1228) yields one warning per shared xref. The header must stay small
	// enough for reverse proxies; the preview keeps the full list.
	ctx := context.Background()
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	const shared = 1000
	for i := 1; i <= shared; i++ {
		xref := fmt.Sprintf("@N%d@", i)
		for _, text := range []string{"First", "Second"} {
			if err := readStore.SaveNote(ctx, domain.MainBranchID, &repository.NoteReadModel{ID: uuid.New(), Text: text, GedcomXref: xref}); err != nil {
				t.Fatal(err)
			}
		}
		if err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{ID: uuid.New(), GivenName: "Ann", Surname: "Doe", Notes: xref}); err != nil {
			t.Fatal(err)
		}
	}
	server := api.NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}, eventStore, readStore, memory.NewSnapshotStore(eventStore), nil)

	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export", http.NoBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("Export failed: %d: %s", rec.Code, rec.Body.String())
	}
	got := rec.Header().Get("X-Export-Warnings")
	if len(got) > 1024 {
		t.Errorf("X-Export-Warnings is %d bytes, want at most 1024", len(got))
	}
	if !strings.Contains(got, fmt.Sprintf("of %d", shared)) || !strings.Contains(got, "/api/v1/gedcom/export/preview") {
		t.Errorf("X-Export-Warnings = %q, want the total count and a pointer to the preview", got)
	}

	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export/preview", http.NoBody))
	var preview api.ExportPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatalf("decode: %v; body=%s", err, rec.Body.String())
	}
	if preview.Warnings == nil || len(*preview.Warnings) != shared {
		t.Errorf("preview has %v warnings, want %d", preview.Warnings, shared)
	}
}

func TestPreviewGedcomExport_InvalidVersion(t *testing.T) {
	server := setupExportTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export/preview?version=9.9", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400; got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestExportGedcom_InvalidVersion(t *testing.T) {
	server := setupExportTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/gedcom/export?version=9.9", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Expected status 400, got %d: %s", rec.Code, rec.Body.String())
	}

	var errResp struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("Failed to decode error response: %v", err)
	}
	if errResp.Code != "invalid_version" {
		t.Errorf("Code = %q, want invalid_version", errResp.Code)
	}
}

// importExportTestGedcom seeds the server with exportTestGedcom.
func importExportTestGedcom(t *testing.T, server *api.Server) {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	io.WriteString(part, exportTestGedcom)
	writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: status %d: %s", rec.Code, rec.Body.String())
	}
}

func TestExportEntities_CSV(t *testing.T) {
	server := setupExportTestServer(t)
	importExportTestGedcom(t, server)

	tests := []struct {
		entity     string
		wantHeader []string
		wantRows   int
	}{
		{"persons", exporter.DefaultPersonFields, 2},
		{"families", exporter.DefaultFamilyFields, 1},
		{"sources", exporter.DefaultSourceFields, 0},
		{"citations", exporter.DefaultCitationFields, 0},
		{"events", exporter.DefaultEventFields, -1},
		{"attributes", exporter.DefaultAttributeFields, -1},
	}
	for _, tt := range tests {
		t.Run(tt.entity, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/export/"+tt.entity+"?format=csv", http.NoBody)
			rec := httptest.NewRecorder()
			server.Echo().ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
				t.Errorf("Content-Type = %q, want text/csv", ct)
			}

			records, err := csv.NewReader(rec.Body).ReadAll()
			if err != nil {
				t.Fatalf("invalid CSV: %v", err)
			}
			if len(records) == 0 {
				t.Fatal("CSV has no header row")
			}
			if got := strings.Join(records[0], ","); got != strings.Join(tt.wantHeader, ",") {
				t.Errorf("header = %q, want %q", got, strings.Join(tt.wantHeader, ","))
			}
			if tt.wantRows >= 0 && len(records)-1 != tt.wantRows {
				t.Errorf("rows = %d, want %d", len(records)-1, tt.wantRows)
			}
		})
	}
}

func TestExportPersons_CSVFields(t *testing.T) {
	server := setupExportTestServer(t)
	importExportTestGedcom(t, server)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/export/persons?format=csv&fields=id,given_name", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatalf("invalid CSV: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("records = %d, want header + 2 rows", len(records))
	}
	for i, r := range records {
		if len(r) != 2 {
			t.Errorf("record %d has %d columns, want 2: %v", i, len(r), r)
		}
	}
	if got := strings.Join(records[0], ","); got != "id,given_name" {
		t.Errorf("header = %q, want id,given_name", got)
	}
}

func TestExportEntities_BadRequest(t *testing.T) {
	server := setupExportTestServer(t)

	tests := []struct {
		name     string
		url      string
		wantCode string
	}{
		{"unknown field", "/api/v1/export/persons?format=csv&fields=id,nope", "invalid_fields"},
		{"field from another entity", "/api/v1/export/attributes?format=csv&fields=surname", "invalid_fields"},
		{"unknown format", "/api/v1/export/families?format=xml", "invalid_format"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.url, http.NoBody)
			rec := httptest.NewRecorder()
			server.Echo().ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want 400: %s", rec.Code, rec.Body.String())
			}
			var errResp struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if errResp.Code != tt.wantCode {
				t.Errorf("code = %q, want %q", errResp.Code, tt.wantCode)
			}
		})
	}
}

func TestExportPersons_ExplicitJSONIgnoresFields(t *testing.T) {
	server := setupExportTestServer(t)
	importExportTestGedcom(t, server)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/export/persons?format=json&fields=id", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var result struct {
		Persons []map[string]interface{} `json:"persons"`
		Total   int                      `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if result.Total != 2 || len(result.Persons) != 2 {
		t.Fatalf("total = %d, persons = %d, want 2", result.Total, len(result.Persons))
	}
	if _, ok := result.Persons[0]["surname"]; !ok {
		t.Error("JSON export should keep every field")
	}
}

// The cause and age under a dated DEAT, or under a bare DEAT next to it, are
// returned by the events export (#1455, #1456).
func TestExportEvents_RecordDeathCauseAndAge(t *testing.T) {
	tests := []struct {
		name string
		deat string
	}{
		{name: "under the dated DEAT", deat: "1 DEAT\n2 DATE 1890\n2 CAUS Fever\n2 AGE 70y\n"},
		{name: "under a bare DEAT", deat: "1 DEAT\n2 DATE 1890\n1 DEAT Y\n2 CAUS Fever\n2 AGE 70y\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := setupExportTestServer(t)
			body := &bytes.Buffer{}
			writer := multipart.NewWriter(body)
			part, _ := writer.CreateFormFile("file", "test.ged")
			io.WriteString(part, "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME A /B/\n"+tt.deat+"0 TRLR\n")
			writer.Close()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			rec := httptest.NewRecorder()
			server.Echo().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("import: status %d: %s", rec.Code, rec.Body.String())
			}

			req = httptest.NewRequest(http.MethodGet, "/api/v1/export/events?format=json", http.NoBody)
			rec = httptest.NewRecorder()
			server.Echo().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("export events: status %d: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Events []struct {
					FactType string  `json:"fact_type"`
					Cause    *string `json:"cause"`
					Age      *string `json:"age"`
				} `json:"events"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if len(resp.Events) != 1 || resp.Events[0].FactType != string(domain.FactPersonDeath) ||
				resp.Events[0].Cause == nil || *resp.Events[0].Cause != "Fever" || resp.Events[0].Age == nil || *resp.Events[0].Age != "70y" {
				t.Errorf("events = %s, want one death with cause Fever and age 70y", rec.Body.String())
			}
		})
	}
}
