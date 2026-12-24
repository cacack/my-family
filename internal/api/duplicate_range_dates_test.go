package api_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

const boundedDeathGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I3@ INDI
1 NAME Carl /Placeholder/
1 SEX M
1 BIRT
2 DATE ABT 1808
1 DEAT
2 DATE BEF 1850
0 @I4@ INDI
1 NAME Carl /Placeholder/
1 SEX M
1 BIRT
2 DATE 10 AUG 1809
1 DEAT
2 DATE 17 OCT 1880
0 TRLR
`

// A death "before 1850" is not a death in 1850, so it does not contradict one
// in 1880 and the pair is still a possible duplicate (#2235).
func TestDuplicates_BoundedDeathDoesNotContradict_API(t *testing.T) {
	server := setupImportTestServer(t)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "bounded.ged")
	_, _ = io.WriteString(part, boundedDeathGedcom)
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: %d: %s", rec.Code, rec.Body.String())
	}

	if n := duplicateCount(t, server, ""); n != 1 {
		t.Errorf("duplicates = %d, want 1", n)
	}
}
