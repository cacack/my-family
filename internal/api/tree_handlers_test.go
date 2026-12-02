package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
)

const treeTestGedcom = `0 HEAD
1 GEDC
2 VERS 5.5
1 CHAR UTF-8
0 @I1@ INDI
1 NAME Francis /Hooey/
1 SEX M
1 BIRT
2 DATE 7 MAY 1941
1 DEAT
2 DATE 25 DEC 2020
0 @I2@ INDI
1 NAME Elizabeth /Cobb/
1 SEX F
1 BIRT
2 DATE 12 SEP 1947
0 @I3@ INDI
1 NAME David /Hooey/
1 SEX M
1 BIRT
2 DATE 12 DEC 1974
0 @I4@ INDI
1 NAME Stacie /Brownlee/
1 SEX F
1 BIRT
2 DATE 14 MAR 1979
0 @I5@ INDI
1 NAME Clark /Hooey/
1 SEX M
1 BIRT
2 DATE 29 JUL 1976
0 @I6@ INDI
1 NAME Carter /Hooey/
1 SEX M
1 BIRT
2 DATE 18 JUN 2003
0 @I7@ INDI
1 NAME Teagan /Hooey/
1 SEX F
1 BIRT
2 DATE 24 APR 2007
0 @F1@ FAM
1 HUSB @I1@
1 WIFE @I2@
1 MARR
2 DATE 15 JUN 1970
1 CHIL @I3@
1 CHIL @I5@
0 @F2@ FAM
1 HUSB @I3@
1 WIFE @I4@
1 MARR
2 DATE 15 JUN 2000
1 CHIL @I6@
1 CHIL @I7@
0 TRLR
`

func importTreeTestData(t *testing.T, server *api.Server) string {
	t.Helper()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "test.ged")
	_, _ = io.WriteString(part, treeTestGedcom)
	_ = writer.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Import failed: %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/search?q=David", http.NoBody)
	rec = httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	var searchResult struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &searchResult)
	if len(searchResult.Items) == 0 {
		t.Fatal("Could not find David in search results")
	}
	return searchResult.Items[0].ID
}

func TestGetTree_Success(t *testing.T) {
	server := setupDescendancyTestServer(t)
	davidID := importTreeTestData(t, server)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tree/"+davidID+"?generations=3", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tree/%s = %d, want 200. Body: %s", davidID, rec.Code, rec.Body.String())
	}

	var result api.FamilyTree
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("Failed to decode response: %v", err)
	}

	if result.Root.Id.String() != davidID {
		t.Errorf("Root.Id = %s, want %s", result.Root.Id, davidID)
	}
	if result.Root.Father == nil || result.Root.Father.GivenName == nil || *result.Root.Father.GivenName != "Francis" {
		t.Errorf("Expected father Francis, got %+v", result.Root.Father)
	}
	if result.Root.Mother == nil || result.Root.Mother.GivenName == nil || *result.Root.Mother.GivenName != "Elizabeth" {
		t.Errorf("Expected mother Elizabeth, got %+v", result.Root.Mother)
	}
	if result.Siblings == nil || len(*result.Siblings) != 1 || (*result.Siblings)[0].GivenName == nil || *(*result.Siblings)[0].GivenName != "Clark" {
		t.Errorf("Expected 1 sibling Clark, got %+v", result.Siblings)
	}
	if result.Root.Spouses == nil || len(*result.Root.Spouses) != 1 || (*result.Root.Spouses)[0].Name != "Stacie Brownlee" {
		t.Errorf("Expected spouse Stacie Brownlee, got %+v", result.Root.Spouses)
	}
	if result.Root.Children == nil || len(*result.Root.Children) != 2 {
		t.Errorf("Expected 2 children, got %+v", result.Root.Children)
	}
}

func TestGetTree_NotFound(t *testing.T) {
	server := setupDescendancyTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tree/"+uuid.New().String(), http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/v1/tree/unknown = %d, want 404", rec.Code)
	}
}

func TestGetTree_InvalidID(t *testing.T) {
	server := setupDescendancyTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tree/not-a-uuid", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("GET /api/v1/tree/not-a-uuid = %d, want 400", rec.Code)
	}
}
