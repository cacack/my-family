package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// marriageWitnessGedcom is the #1981 repro: a witness under a family's MARR.
const marriageWitnessGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 FAMS @F1@
0 @I4@ INDI
1 NAME Paul /Witness/
0 @F1@ FAM
1 HUSB @I1@
1 MARR
2 DATE 1 JUN 1920
2 ASSO @I4@
3 PHRASE The officiant
3 ROLE WITN
0 TRLR
`

// familyRecordAssociationGedcom has an ASSO on the FAM record itself (#2330).
const familyRecordAssociationGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 FAMS @F1@
0 @I4@ INDI
1 NAME Paul /Witness/
0 @F1@ FAM
1 HUSB @I1@
1 ASSO @I4@
2 PHRASE A friend
2 ROLE WITN
0 TRLR
`

// voidAssociateGedcom has a marriage whose officiant has no record (#2121).
const voidAssociateGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 FAMS @F1@
0 @F1@ FAM
1 HUSB @I1@
1 MARR
2 DATE 1 JUN 1920
2 ASSO @VOID@
3 PHRASE Jane Example
3 ROLE OFFICIATOR
0 TRLR
`

// TestListAssociationsForFamily_API checks that an association under a
// family's MARR is listed for the family, naming the marriage, and for its
// associate (#1981), and that an unknown family is not found.
func TestListAssociationsForFamily_API(t *testing.T) {
	server := setupDescendancyTestServer(t)
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "witness.ged")
	_, _ = io.WriteString(part, marriageWitnessGedcom)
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
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 1 {
		t.Fatalf("families = %s (%v), want 1", rec.Body.String(), err)
	}
	familyID := list.Items[0].ID

	type association struct {
		ID            string  `json:"id"`
		PersonID      *string `json:"person_id"`
		FamilyID      *string `json:"family_id"`
		FactType      string  `json:"fact_type"`
		FactID        *string `json:"fact_id"`
		AssociateID   string  `json:"associate_id"`
		AssociateName string  `json:"associate_name"`
		Role          string  `json:"role"`
		Phrase        string  `json:"phrase"`
	}
	rec = serve(httptest.NewRequest(http.MethodGet, "/api/v1/families/"+familyID+"/associations", http.NoBody))
	var forFamily []association
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &forFamily) != nil || len(forFamily) != 1 {
		t.Fatalf("family associations = %d %s, want one", rec.Code, rec.Body.String())
	}
	a := forFamily[0]
	if a.PersonID != nil || a.FamilyID == nil || *a.FamilyID != familyID || a.FactType != "family_marriage" ||
		a.FactID == nil || *a.FactID != familyID || a.Role != "witness" || a.Phrase != "The officiant" ||
		a.AssociateName != "Paul Witness" {
		t.Errorf("family association = %+v, want Paul Witness, a witness at the family's own marriage", a)
	}

	rec = serve(httptest.NewRequest(http.MethodGet, "/api/v1/persons/"+a.AssociateID+"/associations", http.NoBody))
	var forAssociate []association
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &forAssociate) != nil ||
		len(forAssociate) != 1 || forAssociate[0].ID != a.ID {
		t.Errorf("associate's associations = %d %s, want the family's one", rec.Code, rec.Body.String())
	}

	rec = serve(httptest.NewRequest(http.MethodGet, "/api/v1/families/"+uuid.NewString()+"/associations", http.NoBody))
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown family: status %d, want 404", rec.Code)
	}
}

// TestFamilyRecordAssociation_API checks that an association on a family's
// record is returned for the family with no fact_type or fact_id (#2330).
func TestFamilyRecordAssociation_API(t *testing.T) {
	server := setupDescendancyTestServer(t)
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "friend.ged")
	_, _ = io.WriteString(part, familyRecordAssociationGedcom)
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := serve(req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "FAM.ASSO") {
		t.Fatalf("import: %d: %s; want 200 with no FAM.ASSO in not_kept", rec.Code, rec.Body.String())
	}

	rec = serve(httptest.NewRequest(http.MethodGet, "/api/v1/families", http.NoBody))
	var families struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &families); err != nil || len(families.Items) != 1 {
		t.Fatalf("families = %s (%v), want 1", rec.Body.String(), err)
	}
	familyID := families.Items[0].ID
	rec = serve(httptest.NewRequest(http.MethodGet, "/api/v1/families/"+familyID+"/associations", http.NoBody))
	var associations []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &associations); err != nil || len(associations) != 1 {
		t.Fatalf("family associations = %d %s (%v), want one", rec.Code, rec.Body.String(), err)
	}
	a := associations[0]
	_, hasFactType := a["fact_type"]
	_, hasFactID := a["fact_id"]
	if hasFactType || hasFactID || a["family_id"] != familyID || a["role"] != "witness" ||
		a["phrase"] != "A friend" || a["associate_name"] != "Paul Witness" {
		t.Errorf("association = %v, want Paul Witness, a witness, with no fact_type or fact_id", a)
	}
}

// TestVoidAssociate_API checks that an association whose associate has no
// record is returned with its phrase and no associate_id, and that the API
// still refuses to create one (#2121).
func TestVoidAssociate_API(t *testing.T) {
	server := setupDescendancyTestServer(t)
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "officiant.ged")
	_, _ = io.WriteString(part, voidAssociateGedcom)
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if rec := serve(req); rec.Code != http.StatusOK {
		t.Fatalf("import: %d: %s", rec.Code, rec.Body.String())
	}

	rec := serve(httptest.NewRequest(http.MethodGet, "/api/v1/associations", http.NoBody))
	var list struct {
		Associations []map[string]any `json:"associations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Associations) != 1 {
		t.Fatalf("associations = %s (%v), want 1", rec.Body.String(), err)
	}
	a := list.Associations[0]
	_, hasID := a["associate_id"]
	_, hasName := a["associate_name"]
	if hasID || hasName || a["phrase"] != "Jane Example" || a["role"] != "officiator" {
		t.Errorf("association = %v, want Jane Example as officiator with no associate_id or associate_name", a)
	}

	rec = serve(httptest.NewRequest(http.MethodGet, "/api/v1/persons", http.NoBody))
	var persons struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &persons); err != nil || len(persons.Items) != 1 {
		t.Fatalf("persons = %s (%v), want 1", rec.Body.String(), err)
	}
	// A real owner and the message pin the refusal to the nil associate: an
	// unknown person is a 400 too.
	create, _ := json.Marshal(map[string]any{
		"person_id": persons.Items[0].ID, "associate_id": uuid.Nil.String(), "role": "witness", "phrase": "Jane Example",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/associations", bytes.NewReader(create))
	req.Header.Set("Content-Type", "application/json")
	if rec := serve(req); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "associate_id: cannot be empty") {
		t.Errorf("create with the nil associate: %d %s, want 400 naming associate_id", rec.Code, rec.Body.String())
	}
}
