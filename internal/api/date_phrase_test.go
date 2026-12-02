package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

// datePhraseGedcom dates a birth and a marriage with a value and a PHRASE, and
// a death with an empty DATE and a PHRASE (#1851).
const datePhraseGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @X_I1@ INDI
1 NAME John /Example/
1 BIRT
2 DATE 1900
3 PHRASE 02/11/1900
1 DEAT
2 DATE
3 PHRASE after the war
1 FAMS @X_F1@
0 @X_F1@ FAM
1 HUSB @X_I1@
1 MARR
2 DATE 1925
3 PHRASE about harvest time
0 TRLR
`

type phraseDate struct {
	Raw             string `json:"raw"`
	Qualifier       string `json:"qualifier"`
	Year            *int   `json:"year"`
	InterpretedFrom string `json:"interpreted_from"`
}

// TestImportGedcom_DatePhrase_API checks that the API returns a date imported
// with a GEDCOM 7.0 PHRASE with that phrase: beside a year as an interpreted
// date, and dating an empty DATE as a date phrase (#1851).
func TestImportGedcom_DatePhrase_API(t *testing.T) {
	server := setupDescendancyTestServer(t)
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "phrases.ged")
	_, _ = io.WriteString(part, datePhraseGedcom)
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if rec := serve(req); rec.Code != http.StatusOK {
		t.Fatalf("import: %d: %s", rec.Code, rec.Body.String())
	}

	var families struct {
		Items []struct {
			ID           string     `json:"id"`
			Partner1ID   string     `json:"partner1_id"`
			MarriageDate phraseDate `json:"marriage_date"`
		} `json:"items"`
	}
	rec := serve(httptest.NewRequest(http.MethodGet, "/api/v1/families", http.NoBody))
	if err := json.Unmarshal(rec.Body.Bytes(), &families); err != nil || len(families.Items) != 1 {
		t.Fatalf("families = %s (%v), want 1", rec.Body.String(), err)
	}
	family := families.Items[0]
	if d := family.MarriageDate; d.Qualifier != "int" || d.Year == nil || *d.Year != 1925 || d.InterpretedFrom != "about harvest time" {
		t.Errorf("marriage_date = %+v, want 1925 interpreted from \"about harvest time\"", d)
	}

	var person struct {
		BirthDate phraseDate `json:"birth_date"`
		DeathDate phraseDate `json:"death_date"`
	}
	rec = serve(httptest.NewRequest(http.MethodGet, "/api/v1/persons/"+family.Partner1ID, http.NoBody))
	if err := json.Unmarshal(rec.Body.Bytes(), &person); err != nil {
		t.Fatalf("person: %v: %s", err, rec.Body.String())
	}
	if d := person.BirthDate; d.Qualifier != "int" || d.Year == nil || *d.Year != 1900 || d.InterpretedFrom != "02/11/1900" {
		t.Errorf("birth_date = %+v, want 1900 interpreted from \"02/11/1900\"", d)
	}
	if d := person.DeathDate; d.Raw != "(after the war)" || d.Year != nil {
		t.Errorf("death_date = %+v, want the date phrase \"(after the war)\" with no year", d)
	}
}
