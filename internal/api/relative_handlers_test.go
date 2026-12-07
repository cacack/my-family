package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

func TestAddPersonRelative_SuccessAndPreconditions(t *testing.T) {
	server := setupDescendancyTestServer(t)
	davidID := importTreeTestData(t, server)

	doJSON := func(method, path string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var body *bytes.Reader
		if payload != nil {
			b, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			body = bytes.NewReader(b)
		} else {
			body = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, body)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}

	// Capture David's existing parent family ID before adding relatives.
	davidDetailRec := doJSON(http.MethodGet, "/api/v1/persons/"+davidID, nil)
	if davidDetailRec.Code != http.StatusOK {
		t.Fatalf("GET /persons/%s status = %d, want 200: %s", davidID, davidDetailRec.Code, davidDetailRec.Body.String())
	}
	var davidDetail struct {
		FamilyAsChild *struct {
			ID string `json:"id"`
		} `json:"family_as_child"`
	}
	if err := json.Unmarshal(davidDetailRec.Body.Bytes(), &davidDetail); err != nil {
		t.Fatalf("decode David detail: %v", err)
	}
	if davidDetail.FamilyAsChild == nil || davidDetail.FamilyAsChild.ID == "" {
		t.Fatalf("expected David to have an existing family_as_child: %+v", davidDetail)
	}
	expectedParentFamID := davidDetail.FamilyAsChild.ID

	// David already has both parents (@I1@ Francis and @I2@ Elizabeth) in @F1@:
	// attempting to add a third parent must return 409 and NOT create the person.
	rec := doJSON(http.MethodPost, "/api/v1/persons/"+davidID+"/relatives", map[string]any{
		"relation": "parent",
		"person": map[string]any{
			"given_name": "GhostParent",
			"surname":    "Hooey",
			"gender":     "male",
		},
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("add 3rd parent status = %d, want 409: %s", rec.Code, rec.Body.String())
	}

	searchRec := doJSON(http.MethodGet, "/api/v1/search?q=GhostParent", nil)
	if searchRec.Code != http.StatusOK {
		t.Fatalf("GET /search status = %d, want 200: %s", searchRec.Code, searchRec.Body.String())
	}
	var searchRes struct {
		Total *int `json:"total"`
	}
	if err := json.Unmarshal(searchRec.Body.Bytes(), &searchRes); err != nil {
		t.Fatalf("decode search response: %v", err)
	}
	if searchRes.Total == nil {
		t.Fatalf("search response missing total field: %s", searchRec.Body.String())
	}
	if *searchRes.Total != 0 {
		t.Fatalf("failed add-parent left stray person in store: total=%d", *searchRes.Total)
	}

	// Adding a sibling with shared_parent when David already has a parent family returns 409 without creating stray people.
	conflictSibRec := doJSON(http.MethodPost, "/api/v1/persons/"+davidID+"/relatives", map[string]any{
		"relation":                       "sibling",
		"child_relationship_type":        "biological",
		"target_child_relationship_type": "biological",
		"person": map[string]any{
			"given_name": "ConflictSib",
			"surname":    "Hooey",
		},
		"shared_parent": map[string]any{
			"given_name": "ConflictSharedParent",
			"surname":    "Hooey",
		},
	})
	if conflictSibRec.Code != http.StatusConflict {
		t.Fatalf("sibling with shared_parent on existing family status = %d, want 409: %s", conflictSibRec.Code, conflictSibRec.Body.String())
	}

	// Add a new sibling to David (must reuse David's existing parent family @F1@).
	rec = doJSON(http.MethodPost, "/api/v1/persons/"+davidID+"/relatives", map[string]any{
		"relation":                "sibling",
		"child_relationship_type": "biological",
		"person": map[string]any{
			"given_name": "NewSibling",
			"surname":    "Hooey",
			"gender":     "female",
			"birth_date": "1980",
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("add sibling status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var sibResp struct {
		Person struct {
			ID        string `json:"id"`
			GivenName string `json:"given_name"`
		} `json:"person"`
		FamilyID string `json:"family_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sibResp); err != nil {
		t.Fatalf("decode sibling response: %v", err)
	}
	if sibResp.Person.ID == "" || sibResp.Person.GivenName != "NewSibling" {
		t.Fatalf("unexpected sibling person in response: %+v", sibResp)
	}
	if sibResp.FamilyID != expectedParentFamID {
		t.Fatalf("sibling family_id = %q, want David's parent family %q", sibResp.FamilyID, expectedParentFamID)
	}

	// Verify the returned sibling person ID is now a child of David's parent family.
	famRec := doJSON(http.MethodGet, "/api/v1/families/"+expectedParentFamID, nil)
	if famRec.Code != http.StatusOK {
		t.Fatalf("GET /families/%s status = %d, want 200: %s", expectedParentFamID, famRec.Code, famRec.Body.String())
	}
	var famDetail struct {
		Children []struct {
			PersonID string `json:"person_id"`
		} `json:"children"`
	}
	if err := json.Unmarshal(famRec.Body.Bytes(), &famDetail); err != nil {
		t.Fatalf("decode family detail: %v", err)
	}
	foundChild := false
	for _, ch := range famDetail.Children {
		if ch.PersonID == sibResp.Person.ID {
			foundChild = true
			break
		}
	}
	if !foundChild {
		t.Fatalf("expected family %s children to include new sibling %s: %+v", expectedParentFamID, sibResp.Person.ID, famDetail.Children)
	}

	// Create an unlinked person, add a sibling via shared_parent + target_child_relationship_type,
	// and link an existing partner with relationship_type + marriage_date.
	soloCreateRec := doJSON(http.MethodPost, "/api/v1/persons", map[string]any{
		"given_name": "Alex",
		"surname":    "Rivera",
		"gender":     "male",
	})
	if soloCreateRec.Code != http.StatusCreated {
		t.Fatalf("POST /persons status = %d, want 201: %s", soloCreateRec.Code, soloCreateRec.Body.String())
	}
	var soloPerson struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(soloCreateRec.Body.Bytes(), &soloPerson); err != nil {
		t.Fatalf("decode soloPerson: %v", err)
	}

	sharedSibRec := doJSON(http.MethodPost, "/api/v1/persons/"+soloPerson.ID+"/relatives", map[string]any{
		"relation":                       "sibling",
		"child_relationship_type":        "foster",
		"target_child_relationship_type": "adopted",
		"person": map[string]any{
			"given_name": "Casey",
			"surname":    "Rivera",
		},
		"shared_parent": map[string]any{
			"given_name": "Pat",
			"surname":    "Rivera",
		},
	})
	if sharedSibRec.Code != http.StatusCreated {
		t.Fatalf("add shared-parent sibling status = %d, want 201: %s", sharedSibRec.Code, sharedSibRec.Body.String())
	}
	var sharedSibResp struct {
		Person struct {
			ID string `json:"id"`
		} `json:"person"`
		FamilyID       string  `json:"family_id"`
		SharedParentID *string `json:"shared_parent_id"`
	}
	if err := json.Unmarshal(sharedSibRec.Body.Bytes(), &sharedSibResp); err != nil {
		t.Fatalf("decode sharedSibResp: %v", err)
	}
	if sharedSibResp.Person.ID == "" || sharedSibResp.FamilyID == "" || sharedSibResp.SharedParentID == nil || *sharedSibResp.SharedParentID == "" {
		t.Fatalf("expected person, family_id, and shared_parent_id: %+v", sharedSibResp)
	}

	partnerRec := doJSON(http.MethodPost, "/api/v1/persons/"+soloPerson.ID+"/relatives", map[string]any{
		"relation":           "partner",
		"existing_person_id": sibResp.Person.ID,
		"relationship_type":  "marriage",
		"marriage_date":      "15 JUN 2005",
	})
	if partnerRec.Code != http.StatusCreated {
		t.Fatalf("add existing partner status = %d, want 201: %s", partnerRec.Code, partnerRec.Body.String())
	}

	// Verify GET /tree/{id} exposes the spouse's parent-slot flags and structured name fields.
	treeRec := doJSON(http.MethodGet, "/api/v1/tree/"+soloPerson.ID, nil)
	if treeRec.Code != http.StatusOK {
		t.Fatalf("GET /tree/%s status = %d, want 200: %s", soloPerson.ID, treeRec.Code, treeRec.Body.String())
	}
	var treeResp struct {
		Root struct {
			Spouses []struct {
				ID            string `json:"id"`
				GivenName     string `json:"given_name"`
				Surname       string `json:"surname"`
				Gender        string `json:"gender"`
				ChildFamilyID string `json:"child_family_id"`
				HasFather     bool   `json:"has_father"`
				HasMother     bool   `json:"has_mother"`
			} `json:"spouses"`
		} `json:"root"`
	}
	if err := json.Unmarshal(treeRec.Body.Bytes(), &treeResp); err != nil {
		t.Fatalf("decode tree response: %v", err)
	}
	if len(treeResp.Root.Spouses) != 1 {
		t.Fatalf("tree spouses len = %d, want 1", len(treeResp.Root.Spouses))
	}
	gotSpouse := treeResp.Root.Spouses[0]
	if gotSpouse.ID != sibResp.Person.ID || gotSpouse.GivenName != "NewSibling" || gotSpouse.Surname != "Hooey" || gotSpouse.Gender != "female" {
		t.Errorf("unexpected spouse fields: %+v", gotSpouse)
	}
	if gotSpouse.ChildFamilyID != expectedParentFamID || !gotSpouse.HasFather || !gotSpouse.HasMother {
		t.Errorf("spouse parent flags = (fam=%q, father=%v, mother=%v), want (%q, true, true)",
			gotSpouse.ChildFamilyID, gotSpouse.HasFather, gotSpouse.HasMother, expectedParentFamID)
	}

	// Reject marriage_date on non-partner relation with 400.
	badDateRelRec := doJSON(http.MethodPost, "/api/v1/persons/"+soloPerson.ID+"/relatives", map[string]any{
		"relation":                "child",
		"child_relationship_type": "biological",
		"marriage_date":           "2010",
		"person": map[string]any{
			"given_name": "Kid",
			"surname":    "Rivera",
		},
	})
	if badDateRelRec.Code != http.StatusBadRequest {
		t.Fatalf("marriage_date on child status = %d, want 400: %s", badDateRelRec.Code, badDateRelRec.Body.String())
	}

	// Missing family_id returns 404.
	missingFamRec := doJSON(http.MethodPost, "/api/v1/persons/"+soloPerson.ID+"/relatives", map[string]any{
		"relation":                "child",
		"family_id":               uuid.New().String(),
		"child_relationship_type": "biological",
		"person": map[string]any{
			"given_name": "Kid",
			"surname":    "Rivera",
		},
	})
	if missingFamRec.Code != http.StatusNotFound {
		t.Fatalf("missing family_id status = %d, want 404: %s", missingFamRec.Code, missingFamRec.Body.String())
	}

	// Missing target person returns 404.
	rec = doJSON(http.MethodPost, "/api/v1/persons/"+uuid.New().String()+"/relatives", map[string]any{
		"relation": "partner",
		"person": map[string]any{
			"given_name": "Someone",
			"surname":    "Else",
		},
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing target status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}
