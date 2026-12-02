package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// citationDetailsGedcom puts a NOTE and a DATA.DATE under a birth citation
// (#1853).
const citationDetailsGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @X_I100@ INDI
1 NAME John /Example/
1 BIRT
2 DATE 1900
2 SOUR @X_S1@
3 PAGE birth page
3 DATA
4 DATE 3 MAR 1901
4 TEXT Transcribed text of the entry.
3 NOTE A note on the birth citation.
0 @X_S1@ SOUR
1 TITL An example source
0 TRLR
`

// TestImportGedcom_CitationNoteAndEntryDate_API checks that the API returns
// an imported citation's NOTE as its analysis and its DATA.DATE as its entry
// date (#1853).
func TestImportGedcom_CitationNoteAndEntryDate_API(t *testing.T) {
	server := setupDescendancyTestServer(t)
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "citation.ged")
	_, _ = io.WriteString(part, citationDetailsGedcom)
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if rec := serve(req); rec.Code != http.StatusOK {
		t.Fatalf("import: %d: %s", rec.Code, rec.Body.String())
	}

	rec := serve(httptest.NewRequest(http.MethodGet, "/api/v1/persons", http.NoBody))
	var persons struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &persons); err != nil || len(persons.Items) != 1 {
		t.Fatalf("persons = %s (%v), want 1", rec.Body.String(), err)
	}

	rec = serve(httptest.NewRequest(http.MethodGet, "/api/v1/persons/"+persons.Items[0].ID+"/citations", http.NoBody))
	var list struct {
		Citations []struct {
			ID         string `json:"id"`
			Analysis   string `json:"analysis"`
			EntryDate  string `json:"entry_date"`
			QuotedText string `json:"quoted_text"`
		} `json:"citations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Citations) != 1 {
		t.Fatalf("citations = %s (%v), want 1", rec.Body.String(), err)
	}
	got := list.Citations[0]
	if got.Analysis != "A note on the birth citation." || got.EntryDate != "3 MAR 1901" || got.QuotedText != "Transcribed text of the entry." {
		t.Errorf("citation = %+v, want the note as analysis, entry date 3 MAR 1901 and the text", got)
	}

	rec = serve(httptest.NewRequest(http.MethodGet, "/api/v1/citations/"+got.ID, http.NoBody))
	var one map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil || one["entry_date"] != "3 MAR 1901" || one["analysis"] != "A note on the birth citation." {
		t.Errorf("GET citation = %s (%v), want its entry date and analysis", rec.Body.String(), err)
	}
}

// TestCitation_EntryDateCreateAndUpdate checks that a citation's entry date
// is set on create, returned, and cleared by an update sending null (#1853).
func TestCitation_EntryDateCreateAndUpdate(t *testing.T) {
	server := setupTestServer()
	post := func(path, body string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		var resp map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || rec.Code != http.StatusCreated {
			t.Fatalf("POST %s: %d %s (%v)", path, rec.Code, rec.Body.String(), err)
		}
		return resp
	}
	source := post("/api/v1/sources", `{"source_type":"book","title":"Register"}`)
	person := post("/api/v1/persons", `{"given_name":"John","surname":"Doe"}`)
	created := post("/api/v1/citations", fmt.Sprintf(
		`{"source_id":%q,"fact_type":"person_birth","fact_owner_id":%q,"entry_date":"3 MAR 1901"}`, source["id"], person["id"]))
	if created["entry_date"] != "3 MAR 1901" {
		t.Errorf("created entry_date = %v, want 3 MAR 1901", created["entry_date"])
	}

	body := fmt.Sprintf(`{"entry_date":null,"version":%d}`, int64(created["version"].(float64)))
	req := httptest.NewRequest(http.MethodPut, "/api/v1/citations/"+created["id"].(string), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	var updated map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("PUT citation: %d %s (%v)", rec.Code, rec.Body.String(), err)
	}
	if _, ok := updated["entry_date"]; ok {
		t.Errorf("updated entry_date = %v, want it cleared", updated["entry_date"])
	}
}
