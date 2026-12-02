package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// TestImportGedcom_RecordIdentifiers_API checks that the API returns the REFNs,
// with their TYPE, and the UIDs a person and a family were imported with, and
// leaves both out for a record that has none (#1856).
func TestImportGedcom_RecordIdentifiers_API(t *testing.T) {
	server := setupImportTestServer(t)
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "ids.ged")
	_, _ = io.WriteString(part, "0 HEAD\n1 GEDC\n2 VERS 7.0\n"+
		"0 @I1@ INDI\n1 NAME John /Example/\n1 REFN 12345\n2 TYPE Record number\n1 REFN A-7\n"+
		"1 UID bbcc0025-34cb-4542-8cfb-45ba201c9c2c\n1 FAMS @F1@\n"+
		"0 @I2@ INDI\n1 NAME Mary /Example/\n1 FAMS @F1@\n"+
		"0 @F1@ FAM\n1 HUSB @I1@\n1 WIFE @I2@\n1 REFN 77\n0 TRLR\n")
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if rec := serve(req); rec.Code != http.StatusOK {
		t.Fatalf("import: %d: %s", rec.Code, rec.Body.String())
	}

	type refn struct {
		Value string  `json:"value"`
		Type  *string `json:"type"`
	}
	type identified struct {
		ReferenceNumbers []refn    `json:"reference_numbers"`
		UIDs             *[]string `json:"uids"`
	}
	get := func(path string, v any) {
		t.Helper()
		rec := serve(httptest.NewRequest(http.MethodGet, path, http.NoBody))
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), v) != nil {
			t.Fatalf("GET %s: %d: %s", path, rec.Code, rec.Body.String())
		}
	}

	var families struct {
		Items []struct {
			ID         string `json:"id"`
			Partner1ID string `json:"partner1_id"`
			Partner2ID string `json:"partner2_id"`
		} `json:"items"`
	}
	get("/api/v1/families", &families)
	if len(families.Items) != 1 {
		t.Fatalf("families = %+v, want 1", families)
	}
	f := families.Items[0]

	recordNumber := "Record number"
	var john identified
	get("/api/v1/persons/"+f.Partner1ID, &john)
	if want := []refn{{"12345", &recordNumber}, {"A-7", nil}}; !reflect.DeepEqual(john.ReferenceNumbers, want) {
		t.Errorf("person reference_numbers = %+v, want %+v", john.ReferenceNumbers, want)
	}
	if john.UIDs == nil || !reflect.DeepEqual(*john.UIDs, []string{"bbcc0025-34cb-4542-8cfb-45ba201c9c2c"}) {
		t.Errorf("person uids = %v", john.UIDs)
	}

	var mary identified
	get("/api/v1/persons/"+f.Partner2ID, &mary)
	if mary.ReferenceNumbers != nil || mary.UIDs != nil {
		t.Errorf("person without REFN or UID = %+v, want both omitted", mary)
	}

	var family identified
	get("/api/v1/families/"+f.ID, &family)
	if want := []refn{{"77", nil}}; !reflect.DeepEqual(family.ReferenceNumbers, want) || family.UIDs != nil {
		t.Errorf("family = %+v, want reference_numbers %+v and no uids", family, want)
	}
}
