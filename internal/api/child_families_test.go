package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// childFamiliesGedcom has a child of a birth family, an adoptive family and a
// foster family that holds only the child (#1848).
const childFamiliesGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @X_I1@ INDI
1 NAME Child /Example/
1 SEX M
1 FAMC @X_F1@
1 FAMC @X_F2@
2 PEDI ADOPTED
1 FAMC @X_F3@
2 PEDI FOSTER
0 @X_I2@ INDI
1 NAME Birth /Father/
1 SEX M
1 FAMS @X_F1@
0 @X_I3@ INDI
1 NAME Adoptive /Mother/
1 SEX F
1 FAMS @X_F2@
0 @X_F1@ FAM
1 HUSB @X_I2@
1 CHIL @X_I1@
0 @X_F2@ FAM
1 WIFE @X_I3@
1 CHIL @X_I1@
0 @X_F3@ FAM
1 CHIL @X_I1@
0 TRLR
`

// TestImportGedcom_ChildOfSeveralFamilies_API checks that the API returns an
// imported child as a child of each of its three families, with the
// relationship its PEDI gave (#1848).
func TestImportGedcom_ChildOfSeveralFamilies_API(t *testing.T) {
	server := setupDescendancyTestServer(t)
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "children.ged")
	_, _ = io.WriteString(part, childFamiliesGedcom)
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if rec := serve(req); rec.Code != http.StatusOK {
		t.Fatalf("import: %d: %s", rec.Code, rec.Body.String())
	}

	rec := serve(httptest.NewRequest(http.MethodGet, "/api/v1/families", http.NoBody))
	var list struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 3 {
		t.Fatalf("families = %s (%v), want 3", rec.Body.String(), err)
	}

	var relations []string
	childIDs := map[string]bool{}
	for _, f := range list.Items {
		rec := serve(httptest.NewRequest(http.MethodGet, "/api/v1/families/"+f.ID, http.NoBody))
		var detail struct {
			Children []struct {
				PersonID         string `json:"person_id"`
				RelationshipType string `json:"relationship_type"`
				Person           struct {
					GivenName string `json:"given_name"`
				} `json:"person"`
			} `json:"children"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
			t.Fatalf("family %s: %v: %s", f.ID, err, rec.Body.String())
		}
		if len(detail.Children) != 1 || detail.Children[0].Person.GivenName != "Child" {
			t.Errorf("family %s children = %+v, want the child only", f.ID, detail.Children)
			continue
		}
		childIDs[detail.Children[0].PersonID] = true
		relations = append(relations, detail.Children[0].RelationshipType)
	}
	slices.Sort(relations)
	if len(childIDs) != 1 || !slices.Equal(relations, []string{"adopted", "biological", "foster"}) {
		t.Errorf("child IDs %v, relations %q; want one child, adopted, biological and foster", childIDs, relations)
	}
}
