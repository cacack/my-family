package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/google/uuid"
)

func setupBrowseTestServer() *api.Server {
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

func createBrowseTestPerson(t *testing.T, server *api.Server, givenName, surname, birthPlace, deathPlace string) string {
	body := `{"given_name":"` + givenName + `","surname":"` + surname + `"`
	if birthPlace != "" {
		body += `,"birth_place":"` + birthPlace + `"`
	}
	if deathPlace != "" {
		body += `,"death_place":"` + deathPlace + `"`
	}
	body += `}`

	req := httptest.NewRequest(http.MethodPost, "/api/v1/persons", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("CreatePerson failed: %d - %s", rec.Code, rec.Body.String())
	}

	var resp map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &resp)
	return resp["id"].(string)
}

func TestBrowseSurnames(t *testing.T) {
	server := setupBrowseTestServer()

	// Create test persons
	createBrowseTestPerson(t, server, "John", "Smith", "", "")
	createBrowseTestPerson(t, server, "Jane", "Smith", "", "")
	createBrowseTestPerson(t, server, "Bob", "Anderson", "", "")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/surnames", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Items []struct {
			Surname string
			Count   int
		} `json:"items"`
		Total        int `json:"total"`
		LetterCounts []struct {
			Letter string
			Count  int
		} `json:"letter_counts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	if resp.Total != 2 { // Smith, Anderson
		t.Errorf("Total = %d, want 2", resp.Total)
	}
	if len(resp.LetterCounts) == 0 {
		t.Error("Expected letter_counts")
	}
}

func TestBrowseSurnames_WithLetter(t *testing.T) {
	server := setupBrowseTestServer()

	createBrowseTestPerson(t, server, "John", "Smith", "", "")
	createBrowseTestPerson(t, server, "Jane", "Simpson", "", "")
	createBrowseTestPerson(t, server, "Bob", "Anderson", "", "")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/surnames?letter=S", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct {
		Items []struct {
			Surname string
			Count   int
		} `json:"items"`
		Total int `json:"total"`
	}
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 2 { // Smith, Simpson
		t.Errorf("Total = %d, want 2", resp.Total)
	}

	for _, item := range resp.Items {
		if !strings.HasPrefix(item.Surname, "S") {
			t.Errorf("Surname %s should start with S", item.Surname)
		}
	}
}

func TestGetPersonsBySurname(t *testing.T) {
	server := setupBrowseTestServer()

	createBrowseTestPerson(t, server, "John", "Smith", "", "")
	createBrowseTestPerson(t, server, "Jane", "Smith", "", "")
	createBrowseTestPerson(t, server, "Bob", "Jones", "", "")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/surnames/Smith/persons", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Items []struct {
			GivenName string `json:"given_name"`
			Surname   string
		} `json:"items"`
		Total int `json:"total"`
	}
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 2 {
		t.Errorf("Total = %d, want 2", resp.Total)
	}

	for _, item := range resp.Items {
		if item.Surname != "Smith" {
			t.Errorf("Surname = %s, want Smith", item.Surname)
		}
	}
}

func TestGetPersonsBySurname_URLEncoded(t *testing.T) {
	server := setupBrowseTestServer()

	createBrowseTestPerson(t, server, "John", "O'Brien", "", "")

	// URL encode the surname
	encoded := url.PathEscape("O'Brien")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/surnames/"+encoded+"/persons", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct{ Total int }
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 1 {
		t.Errorf("Total = %d, want 1", resp.Total)
	}
}

func TestGetPersonsBySurname_Pagination(t *testing.T) {
	server := setupBrowseTestServer()

	for i := 0; i < 5; i++ {
		createBrowseTestPerson(t, server, "Person", "Smith", "", "")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/surnames/Smith/persons?limit=2&offset=0", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	var resp struct {
		Items  []struct{} `json:"items"`
		Total  int        `json:"total"`
		Limit  int        `json:"limit"`
		Offset int        `json:"offset"`
	}
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 5 {
		t.Errorf("Total = %d, want 5", resp.Total)
	}
	if len(resp.Items) != 2 {
		t.Errorf("Items = %d, want 2", len(resp.Items))
	}
	if resp.Limit != 2 {
		t.Errorf("Limit = %d, want 2", resp.Limit)
	}
}

func TestBrowsePlaces(t *testing.T) {
	server := setupBrowseTestServer()

	createBrowseTestPerson(t, server, "John", "Doe", "New York, USA", "")
	createBrowseTestPerson(t, server, "Jane", "Doe", "Boston, USA", "")
	createBrowseTestPerson(t, server, "Bob", "Smith", "London, UK", "")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/places", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct {
		Items []struct {
			Name        string `json:"name"`
			FullName    string `json:"full_name"`
			Count       int    `json:"count"`
			HasChildren bool   `json:"has_children"`
		} `json:"items"`
		Total int `json:"total"`
	}
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total == 0 {
		t.Error("Expected some places")
	}
}

func TestBrowsePlaces_WithParent(t *testing.T) {
	server := setupBrowseTestServer()

	createBrowseTestPerson(t, server, "John", "Doe", "New York, USA", "")

	usa := repository.PlaceID("usa")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/places?parent="+usa.String(), http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d", rec.Code, http.StatusOK)
	}
	var resp api.PlaceIndexResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	newYork := repository.PlaceID("new york,usa")
	if len(resp.Items) != 1 || resp.Items[0].Id != newYork || resp.Items[0].Name != "New York" {
		t.Errorf("Items = %+v, want New York", resp.Items)
	}
	if resp.Breadcrumb == nil || len(*resp.Breadcrumb) != 1 || (*resp.Breadcrumb)[0].Id != usa {
		t.Errorf("Breadcrumb = %+v, want USA", resp.Breadcrumb)
	}
}

// TestBrowsePlaces_Labels checks the jurisdiction label of each level
// (#1740, ADR-009 §4): set from the one form that labels it, the header's or
// the PLAC's own; absent where no form labels it, where the form's count does
// not match the parts', and where two layouts' forms label it differently.
func TestBrowsePlaces_Labels(t *testing.T) {
	server := setupBrowseTestServer()
	const ged = `0 HEAD
1 GEDC
2 VERS 5.5.1
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
1 PLAC
2 FORM City, County, State, Country
0 @I1@ INDI
1 NAME Ann /Label/
1 BIRT
2 PLAC Darmstadt, , Hessen, Germany
0 @I2@ INDI
1 NAME Ben /Label/
1 BIRT
2 PLAC Kassel, Hessen, Germany
3 FORM Town, State, Country
0 @I3@ INDI
1 NAME Cid /Label/
1 BIRT
2 PLAC Germany
0 @I4@ INDI
1 NAME Dee /Label/
1 BIRT
2 PLAC Salem, MA, USA
3 FORM City, State, Country
0 @I5@ INDI
1 NAME Eli /Label/
1 BIRT
2 PLAC Salem, , MA, USA
3 FORM Town, County, State, Country
0 TRLR
`
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "labels.ged")
	_, _ = io.WriteString(part, ged)
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: status %d: %s", rec.Code, rec.Body.String())
	}

	got := make(map[string]string)
	var walk func(parent string)
	walk = func(query string) {
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/browse/places"+query, http.NoBody))
		if rec.Code != http.StatusOK {
			t.Fatalf("browse %q: status %d: %s", query, rec.Code, rec.Body.String())
		}
		var resp api.PlaceIndexResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		for _, e := range resp.Items {
			got[e.FullName] = "-"
			if e.Label != nil {
				got[e.FullName] = *e.Label
			}
			if e.HasChildren {
				walk("?parent=" + e.Id.String())
			}
		}
	}
	walk("")

	want := map[string]string{
		"Germany":                    "-", // the header form has four labels for one part
		"Hessen, Germany":            "-", // no form recorded for Hessen itself
		"Darmstadt, Hessen, Germany": "City",
		"Kassel, Hessen, Germany":    "Town",
		"USA":                        "-",
		"MA, USA":                    "-",
		"Salem, MA, USA":             "-", // City in one layout, Town in the other
	}
	if len(got) != len(want) {
		t.Errorf("places = %v, want %v", got, want)
	}
	for name, label := range want {
		if got[name] != label {
			t.Errorf("label of %q = %q, want %q (- for none)", name, got[name], label)
		}
	}
}

func TestBrowsePlaces_InvalidParent(t *testing.T) {
	server := setupBrowseTestServer()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/places?parent=USA", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("Status = %d, want %d: a parent is a place ID", rec.Code, http.StatusBadRequest)
	}
}

func TestGetPersonsByPlace(t *testing.T) {
	server := setupBrowseTestServer()

	createBrowseTestPerson(t, server, "John", "Doe", "New York, USA", "")
	createBrowseTestPerson(t, server, "Jane", "Doe", "Boston, USA", "")
	createBrowseTestPerson(t, server, "Bob", "Smith", "London, UK", "")

	encoded := repository.PlaceID("usa").String()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/places/"+encoded+"/persons", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Items []struct{} `json:"items"`
		Total int        `json:"total"`
	}
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 2 { // John and Jane are from USA
		t.Errorf("Total = %d, want 2", resp.Total)
	}
}

func TestGetPersonsByPlace_DeathPlace(t *testing.T) {
	server := setupBrowseTestServer()

	createBrowseTestPerson(t, server, "John", "Doe", "", "Paris, France")

	encoded := repository.PlaceID("france").String()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/places/"+encoded+"/persons", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	var resp struct{ Total int }
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 1 {
		t.Errorf("Total = %d, want 1", resp.Total)
	}
}

func TestGetPersonsByPlace_Pagination(t *testing.T) {
	server := setupBrowseTestServer()

	for i := 0; i < 5; i++ {
		createBrowseTestPerson(t, server, "Person", "Test", "New York, USA", "")
	}

	encoded := repository.PlaceID("usa").String()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/places/"+encoded+"/persons?limit=2&offset=0", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	var resp struct {
		Items  []struct{} `json:"items"`
		Total  int        `json:"total"`
		Limit  int        `json:"limit"`
		Offset int        `json:"offset"`
	}
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 5 {
		t.Errorf("Total = %d, want 5", resp.Total)
	}
	if len(resp.Items) != 2 {
		t.Errorf("Items = %d, want 2", len(resp.Items))
	}
}

func TestBrowseSurnames_EmptyDatabase(t *testing.T) {
	server := setupBrowseTestServer()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/surnames", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct{ Total int }
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 0 {
		t.Errorf("Total = %d, want 0", resp.Total)
	}
}

func TestBrowsePlaces_EmptyDatabase(t *testing.T) {
	server := setupBrowseTestServer()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/places", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct{ Total int }
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 0 {
		t.Errorf("Total = %d, want 0", resp.Total)
	}
}

// setupBrowseTestServerWithStore returns both the server and the read model store
// so tests can directly insert life events for cemetery testing.
func setupBrowseTestServerWithStore() (*api.Server, *memory.ReadModelStore) {
	cfg := &config.Config{
		AuthMode:  config.AuthModeOpen,
		Port:      8080,
		LogFormat: "text",
	}
	eventStore := memory.NewEventStore()
	snapshotStore := memory.NewSnapshotStore(eventStore)
	readStore := memory.NewReadModelStore()
	return api.NewServer(cfg, eventStore, readStore, snapshotStore, nil), readStore
}

// createCemeteryTestData creates persons with burial/cremation events for cemetery tests.
func createCemeteryTestData(t *testing.T, readStore *memory.ReadModelStore) {
	t.Helper()
	ctx := context.Background()

	persons := []struct {
		id        uuid.UUID
		givenName string
		surname   string
	}{
		{uuid.New(), "John", "Smith"},
		{uuid.New(), "Jane", "Doe"},
		{uuid.New(), "Bob", "Jones"},
	}

	for _, p := range persons {
		err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
			ID:        p.id,
			GivenName: p.givenName,
			Surname:   p.surname,
			FullName:  p.givenName + " " + p.surname,
			Version:   1,
			UpdatedAt: time.Now(),
		})
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	events := []*repository.EventReadModel{
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   persons[0].id,
			FactType:  domain.FactPersonBurial,
			Place:     "Oakwood Cemetery, Springfield, IL",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   persons[1].id,
			FactType:  domain.FactPersonBurial,
			Place:     "Oakwood Cemetery, Springfield, IL",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   persons[2].id,
			FactType:  domain.FactPersonCremation,
			Place:     "Rose Hills Memorial Park",
			Version:   1,
			CreatedAt: time.Now(),
		},
	}

	for _, e := range events {
		if err := readStore.SaveEvent(ctx, domain.MainBranchID, e); err != nil {
			t.Fatalf("SaveEvent() failed: %v", err)
		}
	}
}

func TestBrowseCemeteries(t *testing.T) {
	server, readStore := setupBrowseTestServerWithStore()
	createCemeteryTestData(t, readStore)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/cemeteries", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Items []struct {
			Place string `json:"place"`
			Count int    `json:"count"`
		} `json:"items"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	if resp.Total != 2 {
		t.Errorf("Total = %d, want 2", resp.Total)
	}

	// Verify items are present
	found := map[string]int{}
	for _, item := range resp.Items {
		found[item.Place] = item.Count
	}
	if found["Oakwood Cemetery, Springfield, IL"] != 2 {
		t.Errorf("Oakwood count = %d, want 2", found["Oakwood Cemetery, Springfield, IL"])
	}
	if found["Rose Hills Memorial Park"] != 1 {
		t.Errorf("Rose Hills count = %d, want 1", found["Rose Hills Memorial Park"])
	}
}

func TestBrowseCemeteries_EmptyDatabase(t *testing.T) {
	server, _ := setupBrowseTestServerWithStore()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/cemeteries", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct{ Total int }
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 0 {
		t.Errorf("Total = %d, want 0", resp.Total)
	}
}

func TestGetPersonsByCemetery(t *testing.T) {
	server, readStore := setupBrowseTestServerWithStore()
	createCemeteryTestData(t, readStore)

	encoded := url.PathEscape("Oakwood Cemetery, Springfield, IL")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/cemeteries/"+encoded+"/persons", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Items []struct {
			GivenName string `json:"given_name"`
			Surname   string `json:"surname"`
		} `json:"items"`
		Total int `json:"total"`
	}
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 2 {
		t.Errorf("Total = %d, want 2", resp.Total)
	}
}

func TestGetPersonsByCemetery_URLEncoded(t *testing.T) {
	server, readStore := setupBrowseTestServerWithStore()
	createCemeteryTestData(t, readStore)

	encoded := url.PathEscape("Rose Hills Memorial Park")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/cemeteries/"+encoded+"/persons", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct{ Total int }
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 1 {
		t.Errorf("Total = %d, want 1", resp.Total)
	}
}

func TestGetPersonsByCemetery_Pagination(t *testing.T) {
	server, readStore := setupBrowseTestServerWithStore()
	ctx := context.Background()

	// Create 5 persons with burial at the same place
	for i := 0; i < 5; i++ {
		personID := uuid.New()
		err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
			ID:        personID,
			GivenName: "Person",
			Surname:   "Test",
			FullName:  "Person Test",
			Version:   1,
			UpdatedAt: time.Now(),
		})
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
		err = readStore.SaveEvent(ctx, domain.MainBranchID, &repository.EventReadModel{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  domain.FactPersonBurial,
			Place:     "Test Cemetery",
			Version:   1,
			CreatedAt: time.Now(),
		})
		if err != nil {
			t.Fatalf("SaveEvent() failed: %v", err)
		}
	}

	encoded := url.PathEscape("Test Cemetery")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse/cemeteries/"+encoded+"/persons?limit=2&offset=0", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)

	var resp struct {
		Items  []struct{} `json:"items"`
		Total  int        `json:"total"`
		Limit  int        `json:"limit"`
		Offset int        `json:"offset"`
	}
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Total != 5 {
		t.Errorf("Total = %d, want 5", resp.Total)
	}
	if len(resp.Items) != 2 {
		t.Errorf("Items = %d, want 2", len(resp.Items))
	}
	if resp.Limit != 2 {
		t.Errorf("Limit = %d, want 2", resp.Limit)
	}
}

// ============================================================================
// Branch scope on the browse/map reads (sub-issue A of #676, issue #756)
// ============================================================================

// browseBranchScopePaths are the seven browse/map operations that accept ?branch=
// (six from #756, plus the cemetery index from #757). The three main-only ones
// (/browse/brick-walls and the two brick-wall writes) are deliberately absent:
// brick walls are event-sourced (#802) but not branch-scoped yet.
func browseBranchScopePaths(branchID string) []struct {
	name string
	path string
} {
	return []struct {
		name string
		path string
	}{
		{"browseSurnames", "/api/v1/browse/surnames?branch=" + branchID},
		{"getPersonsBySurname", "/api/v1/browse/surnames/Hopper/persons?branch=" + branchID},
		{"browsePlaces", "/api/v1/browse/places?branch=" + branchID},
		{"getPersonsByPlace", "/api/v1/browse/places/" + repository.PlaceID("ohio").String() + "/persons?branch=" + branchID},
		{"browseCemeteries", "/api/v1/browse/cemeteries?branch=" + branchID},
		{"getPersonsByCemetery", "/api/v1/browse/cemeteries/Oak%20Grove/persons?branch=" + branchID},
		{"getMapLocations", "/api/v1/map/locations?branch=" + branchID},
	}
}

// TestBrowseSurnames_BranchScope is the end-to-end check that ?branch= reaches
// the read model: a person created on a branch shows up in the branch's surname
// index and person list, and in neither mainline view.
func TestBrowseSurnames_BranchScope(t *testing.T) {
	server := setupBranchTestServer()
	createPerson(t, server, "Ada", "Lovelace")

	branchID := createBranch(t, server, "Hopper theory")
	rec := do(t, server, http.MethodPost, "/api/v1/persons?branch="+branchID,
		`{"given_name":"Grace","surname":"Hopper"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Create person on branch: status = %d, want 201. Body: %s", rec.Code, rec.Body.String())
	}

	surnameTotal := func(path string) int {
		t.Helper()
		rec := do(t, server, http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, want 200. Body: %s", path, rec.Code, rec.Body.String())
		}
		total, _ := decodeJSON(t, rec)["total"].(float64)
		return int(total)
	}

	if got := surnameTotal("/api/v1/browse/surnames"); got != 1 {
		t.Errorf("Mainline surname index total = %d, want 1 (Lovelace only)", got)
	}
	if got := surnameTotal("/api/v1/browse/surnames?branch=" + branchID); got != 2 {
		t.Errorf("Branch surname index total = %d, want 2 (Lovelace + Hopper)", got)
	}

	if got := surnameTotal("/api/v1/browse/surnames/Hopper/persons"); got != 0 {
		t.Errorf("Mainline persons-by-surname total = %d, want 0", got)
	}
	if got := surnameTotal("/api/v1/browse/surnames/Hopper/persons?branch=" + branchID); got != 1 {
		t.Errorf("Branch persons-by-surname total = %d, want 1", got)
	}
}

// TestBrowseBranchScope_UnknownBranch pins the shared 404 for a branch id that
// was never created, on every one of the seven.
func TestBrowseBranchScope_UnknownBranch(t *testing.T) {
	server := setupBranchTestServer()
	createPerson(t, server, "Ada", "Lovelace")

	for _, tt := range browseBranchScopePaths(unknownUUID) {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, server, http.MethodGet, tt.path, "")
			if rec.Code != http.StatusNotFound {
				t.Errorf("Status = %d, want 404. Body: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestBrowseBranchScope_ArchivedBranch pins the 404 for a terminal branch: its
// overlay rows are purged on archive, so there is no isolated view to browse.
func TestBrowseBranchScope_ArchivedBranch(t *testing.T) {
	server := setupBranchTestServer()
	createPerson(t, server, "Ada", "Lovelace")

	branchID := createBranch(t, server, "Abandoned")
	if rec := do(t, server, http.MethodDelete, "/api/v1/branches/"+branchID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("Delete branch: status = %d, want 204", rec.Code)
	}

	for _, tt := range browseBranchScopePaths(branchID) {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, server, http.MethodGet, tt.path, "")
			if rec.Code != http.StatusNotFound {
				t.Errorf("Status = %d, want 404. Body: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestBrowseBranchScope_MalformedUUID confirms the malformed-id 400 comes from
// parameter binding, before the handler runs, exactly as elsewhere.
func TestBrowseBranchScope_MalformedUUID(t *testing.T) {
	server := setupBranchTestServer()
	rec := do(t, server, http.MethodGet, "/api/v1/browse/surnames?branch=not-a-uuid", "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("Status = %d, want 400. Body: %s", rec.Code, rec.Body.String())
	}
}

// TestBrowseMainOnlyOperations_IgnoreBranch documents the current carve-out:
// the brick-wall reads take no ?branch= at all, so the parameter is simply an
// unknown query string and the mainline answers.
func TestBrowseMainOnlyOperations_IgnoreBranch(t *testing.T) {
	server := setupBranchTestServer()
	branchID := createBranch(t, server, "Ignored")

	for _, path := range []string{
		"/api/v1/browse/brick-walls?branch=" + branchID,
	} {
		rec := do(t, server, http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: status = %d, want 200. Body: %s", path, rec.Code, rec.Body.String())
		}
	}
}

// TestGetMapLocations_NamesPersons checks each pin carries its persons' names, so
// the map's detail panel can list them without a lookup per person (#909).
func TestGetMapLocations_NamesPersons(t *testing.T) {
	cfg := &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	server := api.NewServer(cfg, eventStore, readStore, memory.NewSnapshotStore(eventStore), nil)

	lat, lon := "N42.3601", "W71.0589"
	id := uuid.New()
	if err := readStore.SavePerson(context.Background(), domain.MainBranchID, &repository.PersonReadModel{
		ID: id, GivenName: "John", Surname: "Smith", FullName: "John Smith",
		BirthPlace: "Boston, MA", BirthPlaceLat: &lat, BirthPlaceLong: &lon,
		Version: 1, UpdatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("SavePerson: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/map/locations", http.NoBody)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp api.MapLocationsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("len(items) = %d, want 1", len(resp.Items))
	}
	item := resp.Items[0]
	if len(item.PersonIds) != 1 || item.PersonIds[0] != id {
		t.Errorf("person_ids = %v, want [%v]", item.PersonIds, id)
	}
	if len(item.Persons) != 1 || item.Persons[0].Id != id ||
		item.Persons[0].GivenName != "John" || item.Persons[0].Surname != "Smith" {
		t.Errorf("persons = %+v, want John Smith (%v)", item.Persons, id)
	}
}

// TestGetMapLocations_EveryLocationHasPlaceID checks place_id is always set
// (#1863): each location carries the ID of the place it groups, and a pair whose
// place text is empty yields no location rather than one with a zero ID.
func TestGetMapLocations_EveryLocationHasPlaceID(t *testing.T) {
	cfg := &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	server := api.NewServer(cfg, eventStore, readStore, memory.NewSnapshotStore(eventStore), nil)

	lat, lon := "N42.3601", "W71.0589"
	for _, p := range []struct{ birth, death string }{
		{"Boston, MA", "Salem, MA"},
		{"", "Boston, MA"},
		{"Salem, MA", ""},
	} {
		if err := readStore.SavePerson(context.Background(), domain.MainBranchID, &repository.PersonReadModel{
			ID: uuid.New(), GivenName: "Ann", Surname: "Hale", FullName: "Ann Hale",
			BirthPlace: p.birth, BirthPlaceLat: &lat, BirthPlaceLong: &lon,
			DeathPlace: p.death, DeathPlaceLat: &lat, DeathPlaceLong: &lon,
			Version: 1, UpdatedAt: time.Now(),
		}); err != nil {
			t.Fatalf("SavePerson: %v", err)
		}
	}

	rec := do(t, server, http.MethodGet, "/api/v1/map/locations", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp api.MapLocationsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := map[string]uuid.UUID{
		"Boston, MA": repository.PlaceID(repository.PlaceKey("Boston, MA")),
		"Salem, MA":  repository.PlaceID(repository.PlaceKey("Salem, MA")),
	}
	if len(resp.Items) != 4 {
		t.Fatalf("len(items) = %d, want 4 (two places x birth/death): %+v", len(resp.Items), resp.Items)
	}
	for _, item := range resp.Items {
		if item.PlaceId == uuid.Nil {
			t.Errorf("%s %s: place_id is the zero UUID", item.Place, item.EventType)
		}
		if item.PlaceId != want[item.Place] {
			t.Errorf("%s %s: place_id = %v, want %v", item.Place, item.EventType, item.PlaceId, want[item.Place])
		}
	}
}

// TestBrickWallEndpoints_AreLogged drives the brick-wall writes end to end: a
// mark and its resolution are logged on the person's stream (#802) and the
// listing reports them; an unknown person is a 404.
func TestBrickWallEndpoints_AreLogged(t *testing.T) {
	server, eventStore := setupBranchTestServerWithEventStore()
	id := createPerson(t, server, "Heinrich", "Mueller")

	if rec := do(t, server, http.MethodPut, "/api/v1/persons/"+id+"/brick-wall", `{"note":"no baptism found"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT brick-wall: status = %d, want 204. Body: %s", rec.Code, rec.Body.String())
	}
	rec := do(t, server, http.MethodGet, "/api/v1/browse/brick-walls", "")
	var walls api.BrickWallsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &walls); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if walls.ActiveCount != 1 || len(walls.Items) != 1 || walls.Items[0].Note != "no baptism found" {
		t.Fatalf("brick walls = %+v, want the one just set", walls)
	}

	if rec := do(t, server, http.MethodDelete, "/api/v1/persons/"+id+"/brick-wall", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE brick-wall: status = %d, want 204. Body: %s", rec.Code, rec.Body.String())
	}
	rec = do(t, server, http.MethodGet, "/api/v1/browse/brick-walls?include_resolved=true", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &walls); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if walls.ActiveCount != 0 || walls.ResolvedCount != 1 {
		t.Errorf("brick walls after resolve = %+v, want one resolved", walls)
	}

	stream, err := eventStore.ReadStream(context.Background(), uuid.MustParse(id))
	if err != nil {
		t.Fatalf("ReadStream: %v", err)
	}
	var types []string
	for i := range stream {
		types = append(types, stream[i].EventType)
	}
	if n := len(types); n < 2 || types[n-2] != "BrickWallSet" || types[n-1] != "BrickWallResolved" {
		t.Errorf("person stream = %v, want it to end BrickWallSet, BrickWallResolved", types)
	}

	unknown := uuid.New().String()
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		body := ""
		if method == http.MethodPut {
			body = `{"note":"x"}`
		}
		if rec := do(t, server, method, "/api/v1/persons/"+unknown+"/brick-wall", body); rec.Code != http.StatusNotFound {
			t.Errorf("%s brick-wall of an unknown person: status = %d, want 404", method, rec.Code)
		}
	}
}
