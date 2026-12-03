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

	postJSON := func(path string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}

	// David already has both parents (@I1@ Francis and @I2@ Elizabeth) in @F1@:
	// attempting to add a third parent must return 409 and NOT create the person.
	rec := postJSON("/api/v1/persons/"+davidID+"/relatives", map[string]any{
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

	searchReq := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=GhostParent", http.NoBody)
	searchRec := httptest.NewRecorder()
	server.Echo().ServeHTTP(searchRec, searchReq)
	var searchRes struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(searchRec.Body.Bytes(), &searchRes)
	if searchRes.Total != 0 {
		t.Fatalf("failed add-parent left stray person in store: total=%d", searchRes.Total)
	}

	// Add a new sibling to David (reuses @F1@).
	rec = postJSON("/api/v1/persons/"+davidID+"/relatives", map[string]any{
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
		t.Fatalf("decode response: %v", err)
	}
	if sibResp.Person.GivenName != "NewSibling" || sibResp.FamilyID == "" {
		t.Errorf("unexpected sibling response: %+v", sibResp)
	}

	// Missing target person returns 404.
	rec = postJSON("/api/v1/persons/"+uuid.New().String()+"/relatives", map[string]any{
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
