package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// setupBranchTestServer builds a server with a branch registry wired up, which
// is what a real deployment does (see cmd/myfamily/main.go).
func setupBranchTestServer() *api.Server {
	server, _ := setupBranchTestServerWithEventStore()
	return server
}

// setupBranchTestServerWithEventStore is setupBranchTestServer plus a handle on
// the event store, for the two merge refusals that can only be provoked by
// writing to the log behind the API's back (see their tests).
func setupBranchTestServerWithEventStore() (*api.Server, *memory.EventStore) {
	cfg := &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	snapshotStore := memory.NewSnapshotStore(eventStore)
	branchStore := memory.NewBranchStore()
	server := api.NewServer(cfg, eventStore, readStore, snapshotStore, nil,
		api.WithBranchStore(branchStore))
	return server, eventStore
}

// do issues a request against the server and returns the recorder.
func do(t *testing.T, server *api.Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, http.NoBody)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	return rec
}

// decodeJSON parses a recorder body into a map, failing the test on error.
func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("Failed to parse response %q: %v", rec.Body.String(), err)
	}
	return out
}

// createBranch creates a branch over HTTP and returns its id.
func createBranch(t *testing.T, server *api.Server, name string) string {
	t.Helper()
	rec := do(t, server, http.MethodPost, "/api/v1/branches",
		fmt.Sprintf(`{"name":%q}`, name))
	if rec.Code != http.StatusCreated {
		t.Fatalf("CreateBranch status = %d, want 201. Body: %s", rec.Code, rec.Body.String())
	}
	id, _ := decodeJSON(t, rec)["id"].(string)
	if id == "" {
		t.Fatal("CreateBranch returned no id")
	}
	return id
}

// ============================================================================
// /branches resource
// ============================================================================

func TestCreateBranch(t *testing.T) {
	server := setupBranchTestServer()
	rec := do(t, server, http.MethodPost, "/api/v1/branches",
		`{"name":"Maternal Smith line","description":"Testing the Mary Smith theory"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("Status = %d, want %d. Body: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}

	resp := decodeJSON(t, rec)
	if resp["name"] != "Maternal Smith line" {
		t.Errorf("name = %v, want Maternal Smith line", resp["name"])
	}
	if resp["description"] != "Testing the Mary Smith theory" {
		t.Errorf("description = %v", resp["description"])
	}
	if resp["status"] != "active" {
		t.Errorf("status = %v, want active", resp["status"])
	}
	if resp["id"] == nil || resp["id"] == "" {
		t.Error("Expected non-empty id")
	}
	if resp["base_position"] == nil {
		t.Error("Expected base_position field")
	}
	if resp["created_at"] == nil {
		t.Error("Expected created_at field")
	}
}

func TestCreateBranch_BasePositionTracksHead(t *testing.T) {
	server := setupBranchTestServer()
	createPerson(t, server, "Ada", "Lovelace")

	rec := do(t, server, http.MethodPost, "/api/v1/branches", `{"name":"After Ada"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Status = %d, want 201. Body: %s", rec.Code, rec.Body.String())
	}

	// Creating a person writes PersonCreated + NameAdded, so the head is past 0.
	// A base_position of 0 would mean the position source was never wired.
	basePosition, ok := decodeJSON(t, rec)["base_position"].(float64)
	if !ok {
		t.Fatal("base_position missing or not a number")
	}
	if basePosition <= 0 {
		t.Errorf("base_position = %v, want > 0 (branch must fork from the event log head)", basePosition)
	}
}

func TestCreateBranch_ValidationError(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"empty name", `{"name":""}`},
		{"name too long", fmt.Sprintf(`{"name":%q}`, strings.Repeat("x", 101))},
		{"description too long", fmt.Sprintf(`{"name":"ok","description":%q}`, strings.Repeat("x", 501))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := setupBranchTestServer()
			rec := do(t, server, http.MethodPost, "/api/v1/branches", tt.body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("Status = %d, want %d. Body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
		})
	}
}

func TestListBranches(t *testing.T) {
	server := setupBranchTestServer()

	rec := do(t, server, http.MethodGet, "/api/v1/branches", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if total := decodeJSON(t, rec)["total"]; total != float64(0) {
		t.Errorf("total = %v, want 0", total)
	}

	createBranch(t, server, "one")
	createBranch(t, server, "two")

	rec = do(t, server, http.MethodGet, "/api/v1/branches", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	resp := decodeJSON(t, rec)
	if resp["total"] != float64(2) {
		t.Errorf("total = %v, want 2", resp["total"])
	}
	items, _ := resp["items"].([]any)
	if len(items) != 2 {
		t.Errorf("len(items) = %d, want 2", len(items))
	}
}

func TestGetBranch(t *testing.T) {
	server := setupBranchTestServer()
	id := createBranch(t, server, "Maternal line")

	rec := do(t, server, http.MethodGet, "/api/v1/branches/"+id, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	resp := decodeJSON(t, rec)
	if resp["id"] != id {
		t.Errorf("id = %v, want %s", resp["id"], id)
	}
	if resp["name"] != "Maternal line" {
		t.Errorf("name = %v, want Maternal line", resp["name"])
	}
}

func TestGetBranch_NotFound(t *testing.T) {
	server := setupBranchTestServer()
	rec := do(t, server, http.MethodGet, "/api/v1/branches/"+unknownUUID, "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("Status = %d, want 404. Body: %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteBranch_Archives(t *testing.T) {
	server := setupBranchTestServer()
	id := createBranch(t, server, "Dead end")

	rec := do(t, server, http.MethodDelete, "/api/v1/branches/"+id, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("Status = %d, want 204. Body: %s", rec.Code, rec.Body.String())
	}

	// The record is retained with status archived - delete is not erasure (ES-002).
	rec = do(t, server, http.MethodGet, "/api/v1/branches/"+id, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GetBranch after delete: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if status := decodeJSON(t, rec)["status"]; status != "archived" {
		t.Errorf("status = %v, want archived", status)
	}
}

// TestDeleteBranch_KeepsRecordedVerdict: the legacy DELETE records no outcome
// of its own, so a verdict set through PATCH survives it; an open branch reads
// as abandoned.
func TestDeleteBranch_KeepsRecordedVerdict(t *testing.T) {
	server := setupBranchTestServer()
	judged := createBranch(t, server, "Judged")
	rec := do(t, server, http.MethodPatch, "/api/v1/branches/"+judged, `{"outcome":"disproved"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	open := createBranch(t, server, "Undecided")

	for id, want := range map[string]string{judged: "disproved", open: "abandoned"} {
		rec = do(t, server, http.MethodDelete, "/api/v1/branches/"+id, "")
		if rec.Code != http.StatusNoContent {
			t.Fatalf("DELETE: status = %d. Body: %s", rec.Code, rec.Body.String())
		}
		rec = do(t, server, http.MethodGet, "/api/v1/branches/"+id, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET: status = %d. Body: %s", rec.Code, rec.Body.String())
		}
		if got := decodeJSON(t, rec)["outcome"]; got != want {
			t.Errorf("outcome after DELETE = %v, want %s", got, want)
		}
	}
}

func TestDeleteBranch_NotFound(t *testing.T) {
	server := setupBranchTestServer()
	rec := do(t, server, http.MethodDelete, "/api/v1/branches/"+unknownUUID, "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("Status = %d, want 404. Body: %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteBranch_AlreadyArchived(t *testing.T) {
	server := setupBranchTestServer()
	id := createBranch(t, server, "Dead end")

	if rec := do(t, server, http.MethodDelete, "/api/v1/branches/"+id, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("First delete: status = %d, want 204", rec.Code)
	}

	rec := do(t, server, http.MethodDelete, "/api/v1/branches/"+id, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("Second delete: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}
	if code := decodeJSON(t, rec)["code"]; code != "CONFLICT" {
		t.Errorf("Second delete: code = %v, want CONFLICT", code)
	}
}

// ============================================================================
// Branch isolation over HTTP - the acceptance criterion of #670
// ============================================================================

func TestBranchIsolation_PersonEdit(t *testing.T) {
	server := setupBranchTestServer()
	personID := createPerson(t, server, "Ada", "Lovelace")
	branchID := createBranch(t, server, "Byron theory")

	// Read the mainline version so we can thread it into the update.
	rec := do(t, server, http.MethodGet, "/api/v1/persons/"+personID, "")
	version, ok := decodeJSON(t, rec)["version"].(float64)
	if !ok {
		t.Fatalf("version missing from person payload: %s", rec.Body.String())
	}

	// Edit on the branch only.
	rec = do(t, server, http.MethodPut,
		fmt.Sprintf("/api/v1/persons/%s?branch=%s", personID, branchID),
		fmt.Sprintf(`{"surname":"Byron","version":%d}`, int64(version)))
	if rec.Code != http.StatusOK {
		t.Fatalf("Branch update: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if surname := decodeJSON(t, rec)["surname"]; surname != "Byron" {
		t.Errorf("Branch update returned surname = %v, want Byron", surname)
	}

	// The branch view shows the edit.
	rec = do(t, server, http.MethodGet,
		fmt.Sprintf("/api/v1/persons/%s?branch=%s", personID, branchID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Branch read: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if surname := decodeJSON(t, rec)["surname"]; surname != "Byron" {
		t.Errorf("Branch read surname = %v, want Byron", surname)
	}

	// Main is untouched.
	rec = do(t, server, http.MethodGet, "/api/v1/persons/"+personID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Main read: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if surname := decodeJSON(t, rec)["surname"]; surname != "Lovelace" {
		t.Errorf("Main read surname = %v, want Lovelace - the branch edit leaked", surname)
	}
}

func TestBranchIsolation_PersonCreate(t *testing.T) {
	server := setupBranchTestServer()
	branchID := createBranch(t, server, "Speculative")

	rec := do(t, server, http.MethodPost, "/api/v1/persons?branch="+branchID,
		`{"given_name":"Hypothetical","surname":"Ancestor"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Branch create: status = %d, want 201. Body: %s", rec.Code, rec.Body.String())
	}
	newID, _ := decodeJSON(t, rec)["id"].(string)

	// Visible on the branch...
	rec = do(t, server, http.MethodGet,
		fmt.Sprintf("/api/v1/persons/%s?branch=%s", newID, branchID), "")
	if rec.Code != http.StatusOK {
		t.Errorf("Branch read: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}

	// ...and absent from main.
	rec = do(t, server, http.MethodGet, "/api/v1/persons/"+newID, "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("Main read: status = %d, want 404 - the branch-only person leaked to main. Body: %s",
			rec.Code, rec.Body.String())
	}

	// The mainline list does not include it either.
	rec = do(t, server, http.MethodGet, "/api/v1/persons", "")
	if total := decodeJSON(t, rec)["total"]; total != float64(0) {
		t.Errorf("Mainline list total = %v, want 0", total)
	}
}

func TestBranchIsolation_Family(t *testing.T) {
	server := setupBranchTestServer()
	p1 := createPerson(t, server, "John", "Smith")
	p2 := createPerson(t, server, "Mary", "Jones")
	branchID := createBranch(t, server, "Marriage theory")

	rec := do(t, server, http.MethodPost, "/api/v1/families?branch="+branchID,
		fmt.Sprintf(`{"partner1_id":%q,"partner2_id":%q}`, p1, p2))
	if rec.Code != http.StatusCreated {
		t.Fatalf("Branch family create: status = %d, want 201. Body: %s", rec.Code, rec.Body.String())
	}
	familyID, _ := decodeJSON(t, rec)["id"].(string)

	rec = do(t, server, http.MethodGet,
		fmt.Sprintf("/api/v1/families/%s?branch=%s", familyID, branchID), "")
	if rec.Code != http.StatusOK {
		t.Errorf("Branch family read: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, server, http.MethodGet, "/api/v1/families/"+familyID, "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("Main family read: status = %d, want 404 - the branch family leaked. Body: %s",
			rec.Code, rec.Body.String())
	}
}

func TestBranchScope_UnaffectedWhenOmitted(t *testing.T) {
	// Regression guard: with no ?branch= the API behaves exactly as before.
	server := setupBranchTestServer()
	personID := createPerson(t, server, "Ada", "Lovelace")

	for _, path := range []string{
		"/api/v1/persons",
		"/api/v1/persons/" + personID,
		"/api/v1/persons/" + personID + "/names",
		"/api/v1/pedigree/" + personID,
	} {
		rec := do(t, server, http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: status = %d, want 200. Body: %s", path, rec.Code, rec.Body.String())
		}
	}
}

// TestBranchChildLinks_FullLifecycle covers AddChildToFamily /
// RemoveChildFromFamily under a branch scope. This test previously pinned four
// documented limitations (second link 409, branch-only unlink 400, and the
// createFamily / deleteFamily cases below); all of them were symptoms of the
// command layer reading the mainline read model and are fixed now that command
// reads carry the handler's branch scope.
func TestBranchChildLinks_FullLifecycle(t *testing.T) {
	server := setupBranchTestServer()
	p1 := createPerson(t, server, "John", "Smith")
	p2 := createPerson(t, server, "Mary", "Jones")
	child1 := createPerson(t, server, "Kid", "One")
	child2 := createPerson(t, server, "Kid", "Two")
	familyID := createFamily(t, server, p1, p2)
	branchID := createBranch(t, server, "children theory")

	childrenPath := fmt.Sprintf("/api/v1/families/%s/children?branch=%s", familyID, branchID)

	// Two sequential links on the same family within one branch both succeed:
	// the expected family version now comes from the branch's own row.
	for _, child := range []string{child1, child2} {
		rec := do(t, server, http.MethodPost, childrenPath, fmt.Sprintf(`{"person_id":%q}`, child))
		if rec.Code != http.StatusCreated {
			t.Fatalf("Branch link of %s: status = %d, want 201. Body: %s", child, rec.Code, rec.Body.String())
		}
	}

	// A branch-only link can be undone on the branch: the unlink command resolves
	// the child's family through the branch overlay.
	rec := do(t, server, http.MethodDelete,
		fmt.Sprintf("/api/v1/families/%s/children/%s?branch=%s", familyID, child1, branchID), "")
	if rec.Code != http.StatusNoContent {
		t.Errorf("Branch unlink of a branch-only link: status = %d, want 204. Body: %s",
			rec.Code, rec.Body.String())
	}

	// The branch sees exactly the surviving link.
	rec = do(t, server, http.MethodGet, fmt.Sprintf("/api/v1/families/%s?branch=%s", familyID, branchID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Branch family read: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if children, _ := decodeJSON(t, rec)["children"].([]any); len(children) != 1 {
		t.Errorf("Branch family children = %d, want 1", len(children))
	}

	// Main never saw any of it.
	rec = do(t, server, http.MethodGet, "/api/v1/families/"+familyID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Main family read: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if children, _ := decodeJSON(t, rec)["children"].([]any); len(children) != 0 {
		t.Errorf("Main family children = %d, want 0 - the branch link leaked", len(children))
	}
}

// TestBranchFamily_BranchOnlyPartnerAndDelete covers the two remaining
// limitations that the mainline-read gap used to impose on the family endpoints:
// a branch-only person could not be a partner, and a family whose children were
// unlinked only on the branch could not be deleted there.
func TestBranchFamily_BranchOnlyPartnerAndDelete(t *testing.T) {
	server := setupBranchTestServer()
	branchID := createBranch(t, server, "new lineage")

	// A person created on the branch can be a partner in a branch family.
	rec := do(t, server, http.MethodPost, "/api/v1/persons?branch="+branchID,
		`{"given_name":"Branch","surname":"Only","gender":"unknown"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Branch CreatePerson: status = %d, want 201. Body: %s", rec.Code, rec.Body.String())
	}
	branchPerson, _ := decodeJSON(t, rec)["id"].(string)

	rec = do(t, server, http.MethodPost, "/api/v1/families?branch="+branchID,
		fmt.Sprintf(`{"partner1_id":%q,"relationship_type":"marriage"}`, branchPerson))
	if rec.Code != http.StatusCreated {
		t.Fatalf("Branch CreateFamily with a branch-only partner: status = %d, want 201. Body: %s",
			rec.Code, rec.Body.String())
	}

	// A family whose only child is unlinked on the branch deletes on the branch.
	p1 := createPerson(t, server, "John", "Smith")
	p2 := createPerson(t, server, "Mary", "Jones")
	child := createPerson(t, server, "Kid", "One")
	familyID := createFamily(t, server, p1, p2)
	if rec := do(t, server, http.MethodPost, "/api/v1/families/"+familyID+"/children",
		fmt.Sprintf(`{"person_id":%q}`, child)); rec.Code != http.StatusCreated {
		t.Fatalf("Main link: status = %d, want 201. Body: %s", rec.Code, rec.Body.String())
	}

	branch2 := createBranch(t, server, "prune the family")
	if rec := do(t, server, http.MethodDelete,
		fmt.Sprintf("/api/v1/families/%s/children/%s?branch=%s", familyID, child, branch2), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("Branch unlink: status = %d, want 204. Body: %s", rec.Code, rec.Body.String())
	}
	rec = do(t, server, http.MethodDelete,
		fmt.Sprintf("/api/v1/families/%s?branch=%s", familyID, branch2), "")
	if rec.Code != http.StatusNoContent {
		t.Errorf("Branch DeleteFamily after a branch-only unlink: status = %d, want 204. Body: %s",
			rec.Code, rec.Body.String())
	}

	// Main keeps both the family and the child link.
	rec = do(t, server, http.MethodGet, "/api/v1/families/"+familyID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Main family read: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if children, _ := decodeJSON(t, rec)["children"].([]any); len(children) != 1 {
		t.Errorf("Main family children = %d, want 1 - the branch delete leaked", len(children))
	}
}

// ============================================================================
// Scope resolution errors
// ============================================================================

// unknownUUID is a well-formed UUID that no fixture ever creates.
const unknownUUID = "00000000-0000-4000-8000-0000000000ff"

func TestBranchScope_UnknownBranch(t *testing.T) {
	server := setupBranchTestServer()
	personID := createPerson(t, server, "Ada", "Lovelace")

	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"read person", http.MethodGet, "/api/v1/persons/" + personID + "?branch=" + unknownUUID, ""},
		{"list persons", http.MethodGet, "/api/v1/persons?branch=" + unknownUUID, ""},
		{"read names", http.MethodGet, "/api/v1/persons/" + personID + "/names?branch=" + unknownUUID, ""},
		{"read pedigree", http.MethodGet, "/api/v1/pedigree/" + personID + "?branch=" + unknownUUID, ""},
		{"create person", http.MethodPost, "/api/v1/persons?branch=" + unknownUUID, `{"given_name":"X"}`},
		{"delete person", http.MethodDelete, "/api/v1/persons/" + personID + "?branch=" + unknownUUID, ""},
		{"create family", http.MethodPost, "/api/v1/families?branch=" + unknownUUID, `{}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, server, tt.method, tt.path, tt.body)
			if rec.Code != http.StatusNotFound {
				t.Errorf("Status = %d, want 404. Body: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestBranchScope_ArchivedBranch(t *testing.T) {
	server := setupBranchTestServer()
	personID := createPerson(t, server, "Ada", "Lovelace")
	branchID := createBranch(t, server, "Abandoned")

	if rec := do(t, server, http.MethodDelete, "/api/v1/branches/"+branchID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("Delete branch: status = %d, want 204", rec.Code)
	}

	// A read of a terminal branch is 404: archiving purged its overlay rows, so
	// there is no isolated view left to return.
	rec := do(t, server, http.MethodGet,
		fmt.Sprintf("/api/v1/persons/%s?branch=%s", personID, branchID), "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("Archived read: status = %d, want 404. Body: %s", rec.Code, rec.Body.String())
	}

	// A write to a terminal branch is 409: it is read-only per ADR-005.
	rec = do(t, server, http.MethodPut,
		fmt.Sprintf("/api/v1/persons/%s?branch=%s", personID, branchID),
		`{"surname":"Byron","version":1}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("Archived write: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, server, http.MethodPost, "/api/v1/persons?branch="+branchID, `{"given_name":"X"}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("Archived create: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}
}

func TestBranchScope_MalformedUUID(t *testing.T) {
	server := setupBranchTestServer()
	rec := do(t, server, http.MethodGet, "/api/v1/persons?branch=not-a-uuid", "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("Status = %d, want 400. Body: %s", rec.Code, rec.Body.String())
	}
}

// ============================================================================
// Compare
// ============================================================================

func TestCompareBranch(t *testing.T) {
	server := setupBranchTestServer()
	personID := createPerson(t, server, "Ada", "Lovelace")
	branchID := createBranch(t, server, "Byron theory")

	rec := do(t, server, http.MethodGet, "/api/v1/persons/"+personID, "")
	version, _ := decodeJSON(t, rec)["version"].(float64)

	rec = do(t, server, http.MethodPut,
		fmt.Sprintf("/api/v1/persons/%s?branch=%s", personID, branchID),
		fmt.Sprintf(`{"surname":"Byron","version":%d}`, int64(version)))
	if rec.Code != http.StatusOK {
		t.Fatalf("Branch update: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, server, http.MethodGet, "/api/v1/branches/"+branchID+"/compare", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Compare: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}

	resp := decodeJSON(t, rec)
	branch, _ := resp["branch"].(map[string]any)
	if branch["id"] != branchID {
		t.Errorf("branch.id = %v, want %s", branch["id"], branchID)
	}
	if resp["base_position"] == nil {
		t.Error("Expected base_position")
	}

	branchChanges, _ := resp["branch_changes"].([]any)
	if len(branchChanges) != 1 {
		t.Fatalf("len(branch_changes) = %d, want 1. Body: %s", len(branchChanges), rec.Body.String())
	}
	entry, _ := branchChanges[0].(map[string]any)
	if entry["entity_id"] != personID {
		t.Errorf("branch_changes[0].entity_id = %v, want %s", entry["entity_id"], personID)
	}
	if entry["action"] != "updated" {
		t.Errorf("branch_changes[0].action = %v, want updated", entry["action"])
	}
	if resp["branch_change_count"] != float64(1) {
		t.Errorf("branch_change_count = %v, want 1", resp["branch_change_count"])
	}

	// Main saw no work after the fork, so its side is empty and nothing overlaps.
	if mainChanges, _ := resp["main_changes"].([]any); len(mainChanges) != 0 {
		t.Errorf("len(main_changes) = %d, want 0", len(mainChanges))
	}
	overlap, ok := resp["overlapping_stream_ids"].([]any)
	if !ok {
		t.Fatalf("overlapping_stream_ids missing or null: %s", rec.Body.String())
	}
	if len(overlap) != 0 {
		t.Errorf("len(overlapping_stream_ids) = %d, want 0", len(overlap))
	}
	if resp["has_more"] != false {
		t.Errorf("has_more = %v, want false", resp["has_more"])
	}

	// A clean branch still carries the verdict, as [] rather than null.
	conflicts, ok := resp["conflicts"].([]any)
	if !ok {
		t.Fatalf("conflicts missing or null: %s", rec.Body.String())
	}
	if len(conflicts) != 0 {
		t.Errorf("len(conflicts) = %d, want 0", len(conflicts))
	}
}

func TestCompareBranch_ContestedStreamShowsOnBothSides(t *testing.T) {
	server := setupBranchTestServer()
	personID := createPerson(t, server, "Ada", "Lovelace")
	branchID := createBranch(t, server, "Byron theory")

	rec := do(t, server, http.MethodGet, "/api/v1/persons/"+personID, "")
	version, _ := decodeJSON(t, rec)["version"].(float64)

	// Same person edited on both sides.
	rec = do(t, server, http.MethodPut,
		fmt.Sprintf("/api/v1/persons/%s?branch=%s", personID, branchID),
		fmt.Sprintf(`{"surname":"Byron","version":%d}`, int64(version)))
	if rec.Code != http.StatusOK {
		t.Fatalf("Branch update: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	rec = do(t, server, http.MethodPut, "/api/v1/persons/"+personID,
		fmt.Sprintf(`{"surname":"King","version":%d}`, int64(version)))
	if rec.Code != http.StatusOK {
		t.Fatalf("Main update: status = %d. Body: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, server, http.MethodGet, "/api/v1/branches/"+branchID+"/compare", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Compare: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}

	resp := decodeJSON(t, rec)
	if mainChanges, _ := resp["main_changes"].([]any); len(mainChanges) != 1 {
		t.Errorf("len(main_changes) = %d, want 1. Body: %s", len(mainChanges), rec.Body.String())
	}
	overlap, _ := resp["overlapping_stream_ids"].([]any)
	if len(overlap) != 1 || overlap[0] != personID {
		t.Errorf("overlapping_stream_ids = %v, want [%s]", overlap, personID)
	}

	// Overlap is the hint; conflicts is the verdict. Both sides set surname to a
	// different value, so this overlap really is a conflict.
	conflicts, _ := resp["conflicts"].([]any)
	if len(conflicts) != 1 {
		t.Fatalf("len(conflicts) = %d, want 1. Body: %s", len(conflicts), rec.Body.String())
	}
	conflict, _ := conflicts[0].(map[string]any)
	if conflict["stream_id"] != personID {
		t.Errorf("conflicts[0].stream_id = %v, want %s", conflict["stream_id"], personID)
	}
	if conflict["kind"] != "edit_edit" {
		t.Errorf("conflicts[0].kind = %v, want edit_edit", conflict["kind"])
	}
	// Lower-case, the same vocabulary ChangeEntry.entity_type uses — this response
	// carries both, so they must agree.
	if conflict["entity_type"] != "person" {
		t.Errorf("conflicts[0].entity_type = %v, want person", conflict["entity_type"])
	}
	// And because the type is lower-case, name resolution actually fires: handed
	// the capitalized stream type it fell through to a default and every conflict
	// came back unnamed, which would have left the review UI showing only UUIDs.
	// nil as well as "": conflict is a map[string]any, so an absent or null
	// field decodes to nil and `nil == ""` is false — the assertion would pass
	// on exactly the regression it exists to catch.
	if conflict["entity_name"] == nil || conflict["entity_name"] == "" {
		t.Errorf("conflicts[0].entity_name is empty; want the person's resolved name. Body: %s", rec.Body.String())
	}
	fields, _ := conflict["fields"].([]any)
	if len(fields) != 1 || fields[0] != "surname" {
		t.Errorf("conflicts[0].fields = %v, want [surname]", conflict["fields"])
	}
	if conflict["detail"] == nil || conflict["detail"] == "" {
		t.Error("Expected a human-readable detail on the conflict")
	}
}

func TestCompareBranch_NotFound(t *testing.T) {
	server := setupBranchTestServer()
	rec := do(t, server, http.MethodGet, "/api/v1/branches/"+unknownUUID+"/compare", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("Status = %d, want 404. Body: %s", rec.Code, rec.Body.String())
	}
}

// ============================================================================
// Drift ("main moved underneath")
// ============================================================================

// TestBranchDrift covers the cheap "main moved" indicator on both of its
// routes: the per-branch endpoint the banner reads, and include_drift on the
// list the branch cards read.
func TestBranchDrift(t *testing.T) {
	server := setupBranchTestServer()
	touchedID := createPerson(t, server, "Ada", "Lovelace")
	otherID := createPerson(t, server, "Charles", "Babbage")
	branchID := createBranch(t, server, "Byron theory")

	version := func(personID string) int64 {
		rec := do(t, server, http.MethodGet, "/api/v1/persons/"+personID, "")
		v, _ := decodeJSON(t, rec)["version"].(float64)
		return int64(v)
	}
	put := func(path, body string) {
		t.Helper()
		if rec := do(t, server, http.MethodPut, path, body); rec.Code != http.StatusOK {
			t.Fatalf("PUT %s: status = %d. Body: %s", path, rec.Code, rec.Body.String())
		}
	}

	// The branch touches Ada; main then edits Ada once and Charles once.
	put(fmt.Sprintf("/api/v1/persons/%s?branch=%s", touchedID, branchID),
		fmt.Sprintf(`{"surname":"Byron","version":%d}`, version(touchedID)))
	put("/api/v1/persons/"+touchedID, fmt.Sprintf(`{"given_name":"Augusta","version":%d}`, version(touchedID)))
	put("/api/v1/persons/"+otherID, fmt.Sprintf(`{"given_name":"Chas","version":%d}`, version(otherID)))

	// A second branch forked now, and an archived one, for the list.
	freshID := createBranch(t, server, "Fresh")
	archivedID := createBranch(t, server, "Abandoned")
	if rec := do(t, server, http.MethodDelete, "/api/v1/branches/"+archivedID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("Delete: status = %d. Body: %s", rec.Code, rec.Body.String())
	}

	t.Run("endpoint", func(t *testing.T) {
		rec := do(t, server, http.MethodGet, "/api/v1/branches/"+branchID+"/drift", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("Drift: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
		}
		resp := decodeJSON(t, rec)
		if resp["branch_id"] != branchID {
			t.Errorf("branch_id = %v, want %s", resp["branch_id"], branchID)
		}
		// Branch creation is research metadata, not a main change, so the two
		// later forks do not count.
		if resp["main_change_count"] != float64(2) {
			t.Errorf("main_change_count = %v, want 2", resp["main_change_count"])
		}
		if resp["main_change_count_on_branch_entities"] != float64(1) {
			t.Errorf("main_change_count_on_branch_entities = %v, want 1", resp["main_change_count_on_branch_entities"])
		}
		if resp["has_more"] != false {
			t.Errorf("has_more = %v, want false", resp["has_more"])
		}
	})

	t.Run("endpoint not found", func(t *testing.T) {
		rec := do(t, server, http.MethodGet, "/api/v1/branches/"+unknownUUID+"/drift", "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("Status = %d, want 404. Body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("list omits drift unless asked", func(t *testing.T) {
		rec := do(t, server, http.MethodGet, "/api/v1/branches", "")
		items, _ := decodeJSON(t, rec)["items"].([]any)
		for _, raw := range items {
			if item, _ := raw.(map[string]any); item["drift"] != nil {
				t.Errorf("branch %v carries drift without include_drift", item["id"])
			}
		}
	})

	t.Run("list with include_drift", func(t *testing.T) {
		rec := do(t, server, http.MethodGet, "/api/v1/branches?include_drift=true", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("List: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
		}
		items, _ := decodeJSON(t, rec)["items"].([]any)
		if len(items) != 3 {
			t.Fatalf("len(items) = %d, want 3", len(items))
		}
		drifts := map[any]map[string]any{}
		for _, raw := range items {
			item, _ := raw.(map[string]any)
			drift, _ := item["drift"].(map[string]any)
			drifts[item["id"]] = drift
		}
		if d := drifts[branchID]; d == nil || d["main_change_count"] != float64(2) || d["main_change_count_on_branch_entities"] != float64(1) {
			t.Errorf("drift for %s = %v, want 2 / 1", branchID, d)
		}
		if d := drifts[freshID]; d == nil || d["main_change_count"] != float64(0) {
			t.Errorf("drift for fresh branch = %v, want 0 changes", d)
		}
		if d := drifts[archivedID]; d != nil {
			t.Errorf("archived branch carries drift %v, want none", d)
		}
	})
}

// driftFailingEventStore fails the drift count and nothing else.
type driftFailingEventStore struct {
	repository.EventStore
}

func (s *driftFailingEventStore) CountMainDrift(context.Context, []repository.DriftScope, []string, int) (map[domain.BranchID]repository.DriftCount, error) {
	return nil, errors.New("drift unavailable")
}

func TestBranchDrift_StoreError(t *testing.T) {
	cfg := &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}
	base := memory.NewEventStore()
	server := api.NewServer(cfg, &driftFailingEventStore{base}, memory.NewReadModelStore(),
		memory.NewSnapshotStore(base), nil, api.WithBranchStore(memory.NewBranchStore()))
	branchID := createBranch(t, server, "Byron theory")

	for _, path := range []string{"/api/v1/branches/" + branchID + "/drift", "/api/v1/branches?include_drift=true"} {
		if rec := do(t, server, http.MethodGet, path, ""); rec.Code != http.StatusInternalServerError {
			t.Errorf("GET %s: status = %d, want 500. Body: %s", path, rec.Code, rec.Body.String())
		}
	}
}

// ============================================================================
// Merge
// ============================================================================

// forkAndEditPerson creates a person on main, forks a branch, and renames the
// person on the branch. It returns the person id, the branch id and the
// person's pre-branch version — the setup nearly every merge test needs.
func forkAndEditPerson(t *testing.T, server *api.Server, branchSurname string) (personID, branchID string, version int64) {
	t.Helper()
	personID = createPerson(t, server, "Ada", "Lovelace")
	branchID = createBranch(t, server, "Byron theory")

	rec := do(t, server, http.MethodGet, "/api/v1/persons/"+personID, "")
	raw, _ := decodeJSON(t, rec)["version"].(float64)
	version = int64(raw)

	rec = do(t, server, http.MethodPut,
		fmt.Sprintf("/api/v1/persons/%s?branch=%s", personID, branchID),
		fmt.Sprintf(`{"surname":%q,"version":%d}`, branchSurname, version))
	if rec.Code != http.StatusOK {
		t.Fatalf("Branch update: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	return personID, branchID, version
}

// mainSurname reads a person from the mainline view.
func mainSurname(t *testing.T, server *api.Server, personID string) string {
	t.Helper()
	rec := do(t, server, http.MethodGet, "/api/v1/persons/"+personID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GetPerson: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	surname, _ := decodeJSON(t, rec)["surname"].(string)
	return surname
}

// TestBranchUpdate_EntityMainEditedAfterFork is the #844 reproduction over
// HTTP: a person main edited after the fork, untouched on the branch, is shown
// on the branch at main's current version, and a branch PUT carrying that
// version succeeds. The as-of-fork version is refused, and the merge still
// reports the edit/edit conflict on the field both sides changed.
func TestBranchUpdate_EntityMainEditedAfterFork(t *testing.T) {
	server := setupBranchTestServer()
	personID := createPerson(t, server, "Ada", "Lovelace")

	putPerson := func(query, body string) *httptest.ResponseRecorder {
		return do(t, server, http.MethodPut, "/api/v1/persons/"+personID+query, body)
	}
	versionOf := func(rec *httptest.ResponseRecorder) int64 {
		raw, _ := decodeJSON(t, rec)["version"].(float64)
		return int64(raw)
	}

	// Steps 1-2: an edit on main, then fork. Versions are relative to the
	// created person's, which creation may have advanced past 1.
	created := versionOf(do(t, server, http.MethodGet, "/api/v1/persons/"+personID, ""))
	if rec := putPerson("", fmt.Sprintf(`{"birth_place":"London","version":%d}`, created)); rec.Code != http.StatusOK {
		t.Fatalf("Main update 1: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	branchID := createBranch(t, server, "Post-fork correction")

	// Step 3: main edits again after the fork.
	if rec := putPerson("", fmt.Sprintf(`{"surname":"King","version":%d}`, created+1)); rec.Code != http.StatusOK {
		t.Fatalf("Main update 2: status = %d. Body: %s", rec.Code, rec.Body.String())
	}

	// Step 4: the branch shows main's current row, not the as-of-fork one.
	rec := do(t, server, http.MethodGet, "/api/v1/persons/"+personID+"?branch="+branchID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Branch read: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	current := created + 2
	if got := versionOf(rec); got != current {
		t.Fatalf("Branch read version = %d, want %d (main's current)", got, current)
	}

	// The as-of-fork version was never displayed on the branch: 409.
	if rec := putPerson("?branch="+branchID, fmt.Sprintf(`{"surname":"Byron","version":%d}`, current-1)); rec.Code != http.StatusConflict {
		t.Fatalf("Branch update at the as-of-fork version: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}

	// Step 5: the displayed version is accepted.
	rec = putPerson("?branch="+branchID, fmt.Sprintf(`{"surname":"Byron","version":%d}`, current))
	if rec.Code != http.StatusOK {
		t.Fatalf("Branch update at the displayed version: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if got := versionOf(rec); got != current+1 {
		t.Errorf("Branch update version = %d, want %d", got, current+1)
	}
	if got := mainSurname(t, server, personID); got != "King" {
		t.Errorf("Main surname after the branch edit = %q, want King (isolated)", got)
	}

	// Main's post-fork edit still counts as a main change at merge time.
	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("Merge: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}
	conflicts, _ := decodeJSON(t, rec)["conflicts"].([]any)
	if len(conflicts) != 1 {
		t.Fatalf("conflicts = %v, want one. Body: %s", conflicts, rec.Body.String())
	}
	conflict, _ := conflicts[0].(map[string]any)
	fields, _ := conflict["fields"].([]any)
	if conflict["stream_id"] != personID || conflict["kind"] != "edit_edit" || len(fields) != 1 || fields[0] != "surname" {
		t.Errorf("conflict = %v, want edit_edit on the person's surname", conflict)
	}
}

func TestMergeBranch(t *testing.T) {
	server := setupBranchTestServer()
	personID, branchID, _ := forkAndEditPerson(t, server, "Byron")

	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge",
		`{"note":"Confirmed by the 1881 census"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("Merge: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}

	resp := decodeJSON(t, rec)
	branch, _ := resp["branch"].(map[string]any)
	if branch["status"] != "merged" {
		t.Errorf("branch.status = %v, want merged", branch["status"])
	}
	if branch["merged_at"] == nil {
		t.Error("Expected branch.merged_at on a merged branch")
	}
	if branch["merge_note"] != "Confirmed by the 1881 census" {
		t.Errorf("branch.merge_note = %v", branch["merge_note"])
	}
	if resp["merged_at_position"] == nil {
		t.Error("Expected merged_at_position")
	}
	if resp["replayed_event_count"] != float64(1) {
		t.Errorf("replayed_event_count = %v, want 1", resp["replayed_event_count"])
	}
	// Required by the schema, so [] and never null even though nothing was skipped.
	skipped, ok := resp["skipped_stream_ids"].([]any)
	if !ok {
		t.Fatalf("skipped_stream_ids missing or null: %s", rec.Body.String())
	}
	if len(skipped) != 0 {
		t.Errorf("len(skipped_stream_ids) = %d, want 0", len(skipped))
	}

	// The point of the whole exercise: the branch's research is now on main.
	if got := mainSurname(t, server, personID); got != "Byron" {
		t.Errorf("Main surname after merge = %q, want Byron", got)
	}
}

func TestMergeBranch_GetBranchExposesMergeRecord(t *testing.T) {
	server := setupBranchTestServer()
	_, branchID, _ := forkAndEditPerson(t, server, "Byron")

	if rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge",
		`{"note":"Promoted after review"}`); rec.Code != http.StatusOK {
		t.Fatalf("Merge: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}

	rec := do(t, server, http.MethodGet, "/api/v1/branches/"+branchID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GetBranch: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	resp := decodeJSON(t, rec)
	if resp["status"] != "merged" {
		t.Errorf("status = %v, want merged", resp["status"])
	}
	if resp["merged_at"] == nil {
		t.Error("Expected merged_at")
	}
	if resp["merge_note"] != "Promoted after review" {
		t.Errorf("merge_note = %v, want Promoted after review", resp["merge_note"])
	}
}

func TestMergeBranch_EmptyBodyIsAllowed(t *testing.T) {
	server := setupBranchTestServer()
	_, branchID, _ := forkAndEditPerson(t, server, "Byron")

	// Note and resolutions are both optional, so a bare POST must work.
	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Merge: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	branch, _ := decodeJSON(t, rec)["branch"].(map[string]any)
	if branch["merge_note"] != nil {
		t.Errorf("merge_note = %v, want absent", branch["merge_note"])
	}
}

func TestMergeBranch_ResolutionToMainSkipsTheStream(t *testing.T) {
	server := setupBranchTestServer()
	personID, branchID, _ := forkAndEditPerson(t, server, "Byron")

	// Resolving a non-conflicting stream to main is the only supported way to
	// leave an entity behind (ADR-005: no cherry-pick).
	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge",
		fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"main"}]}`, personID))
	if rec.Code != http.StatusOK {
		t.Fatalf("Merge: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}

	resp := decodeJSON(t, rec)
	if resp["replayed_event_count"] != float64(0) {
		t.Errorf("replayed_event_count = %v, want 0", resp["replayed_event_count"])
	}
	skipped, _ := resp["skipped_stream_ids"].([]any)
	if len(skipped) != 1 || skipped[0] != personID {
		t.Errorf("skipped_stream_ids = %v, want [%s]", resp["skipped_stream_ids"], personID)
	}
	if got := mainSurname(t, server, personID); got != "Lovelace" {
		t.Errorf("Main surname = %q, want Lovelace (the branch change was dropped)", got)
	}
}

func TestMergeBranch_UnresolvedConflicts(t *testing.T) {
	server := setupBranchTestServer()
	personID, branchID, version := forkAndEditPerson(t, server, "Byron")

	// Main renames the same person differently, which is an edit_edit conflict.
	rec := do(t, server, http.MethodPut, "/api/v1/persons/"+personID,
		fmt.Sprintf(`{"surname":"King","version":%d}`, version))
	if rec.Code != http.StatusOK {
		t.Fatalf("Main update: status = %d. Body: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("Merge: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}

	resp := decodeJSON(t, rec)
	if resp["code"] != "merge_conflicts" {
		t.Errorf("code = %v, want merge_conflicts", resp["code"])
	}
	conflicts, ok := resp["conflicts"].([]any)
	if !ok || len(conflicts) != 1 {
		t.Fatalf("conflicts = %v, want one entry. Body: %s", resp["conflicts"], rec.Body.String())
	}
	conflict, _ := conflicts[0].(map[string]any)
	if conflict["stream_id"] != personID {
		t.Errorf("conflicts[0].stream_id = %v, want %s", conflict["stream_id"], personID)
	}
	if conflict["kind"] != "edit_edit" {
		t.Errorf("conflicts[0].kind = %v, want edit_edit", conflict["kind"])
	}
	// An edit_edit accepts either side, and the array is required by the schema.
	supported, ok := conflict["supported_resolutions"].([]any)
	if !ok || len(supported) != 2 {
		t.Errorf("conflicts[0].supported_resolutions = %v, want [branch main]", conflict["supported_resolutions"])
	}

	// Refused means nothing was written: main is untouched and the branch lives.
	if got := mainSurname(t, server, personID); got != "King" {
		t.Errorf("Main surname = %q, want King (merge must not have run)", got)
	}
	rec = do(t, server, http.MethodGet, "/api/v1/branches/"+branchID, "")
	if status := decodeJSON(t, rec)["status"]; status != "active" {
		t.Errorf("branch status = %v, want active", status)
	}
}

func TestMergeBranch_ResolvedConflictMerges(t *testing.T) {
	server := setupBranchTestServer()
	personID, branchID, version := forkAndEditPerson(t, server, "Byron")

	rec := do(t, server, http.MethodPut, "/api/v1/persons/"+personID,
		fmt.Sprintf(`{"surname":"King","version":%d}`, version))
	if rec.Code != http.StatusOK {
		t.Fatalf("Main update: status = %d. Body: %s", rec.Code, rec.Body.String())
	}

	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge",
		fmt.Sprintf(`{"note":"Branch wins","resolutions":[{"stream_id":%q,"resolution":"branch"}]}`, personID))
	if rec.Code != http.StatusOK {
		t.Fatalf("Merge: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if got := mainSurname(t, server, personID); got != "Byron" {
		t.Errorf("Main surname = %q, want Byron (branch side won)", got)
	}
}

func TestMergeBranch_BranchNotActive(t *testing.T) {
	t.Run("archived", func(t *testing.T) {
		server := setupBranchTestServer()
		_, branchID, _ := forkAndEditPerson(t, server, "Byron")
		if rec := do(t, server, http.MethodDelete, "/api/v1/branches/"+branchID, ""); rec.Code != http.StatusNoContent {
			t.Fatalf("Delete: status = %d, want 204", rec.Code)
		}

		rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`)
		if rec.Code != http.StatusConflict {
			t.Fatalf("Merge: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
		}
		if code := decodeJSON(t, rec)["code"]; code != "branch_not_active" {
			t.Errorf("code = %v, want branch_not_active", code)
		}
	})

	t.Run("already merged", func(t *testing.T) {
		server := setupBranchTestServer()
		_, branchID, _ := forkAndEditPerson(t, server, "Byron")
		if rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`); rec.Code != http.StatusOK {
			t.Fatalf("First merge: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
		}

		rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`)
		if rec.Code != http.StatusConflict {
			t.Fatalf("Second merge: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
		}
		if code := decodeJSON(t, rec)["code"]; code != "branch_not_active" {
			t.Errorf("code = %v, want branch_not_active", code)
		}
	})
}

// lostClaimEventStore makes the active->merged compare-and-set fail the way a
// concurrent merge makes it fail. The CAS reads the branch stream's version and
// then appends at it, so losing the race cannot be staged by seeding events
// beforehand - the loser would simply read the newer version. Failing the
// BranchMerged append instead reproduces the one thing that matters here: the
// command sees repository.ErrConcurrencyConflict on the claim, with the rival's
// BranchMerged on the stream (the rival's claim is written, not projected, so
// the registry still reads active). Without that rival claim the command would
// read the conflict as a concurrent edit instead (merge_plan_stale). The genuine
// race is covered at the command layer by TestMergeBranch_ConcurrentClaimLoses.
type lostClaimEventStore struct {
	repository.EventStore
}

func (s *lostClaimEventStore) Append(ctx context.Context, streamID uuid.UUID, streamType string,
	events []domain.Event, expectedVersion int64, scope repository.AppendScope,
) error {
	for _, event := range events {
		if event.EventType() == "BranchMerged" {
			if err := s.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope); err != nil {
				return err
			}
			return repository.ErrConcurrencyConflict
		}
	}
	return s.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

func TestMergeBranch_AlreadyClaimed(t *testing.T) {
	cfg := &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}
	base := memory.NewEventStore()
	server := api.NewServer(cfg, &lostClaimEventStore{base}, memory.NewReadModelStore(),
		memory.NewSnapshotStore(base), nil, api.WithBranchStore(memory.NewBranchStore()))

	_, branchID, _ := forkAndEditPerson(t, server, "Byron")

	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("Merge: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}
	if code := decodeJSON(t, rec)["code"]; code != "merge_already_claimed" {
		t.Errorf("code = %v, want merge_already_claimed", code)
	}

	// The loser writes nothing to main.
	rec = do(t, server, http.MethodGet, "/api/v1/branches/"+branchID, "")
	if status := decodeJSON(t, rec)["status"]; status != "active" {
		t.Errorf("branch status = %v, want active", status)
	}
}

func TestMergeBranch_TooLarge(t *testing.T) {
	server, eventStore := setupBranchTestServerWithEventStore()
	_, branchID, _ := forkAndEditPerson(t, server, "Byron")

	// Push the branch past the 1000-event comparison cap so its conflict scan
	// comes back truncated. Written straight to the log on a stream of its own:
	// 1000 HTTP round trips would buy nothing and cost seconds.
	bulkID := uuid.New()
	edits := make([]domain.Event, 1000)
	for i := range edits {
		edits[i] = domain.NewPersonUpdated(bulkID, map[string]any{"note": i})
	}
	err := eventStore.Append(context.Background(), bulkID, "person", edits, -1,
		repository.AppendScope{BranchID: domain.BranchID(uuid.MustParse(branchID))})
	if err != nil {
		t.Fatalf("Seeding an oversized branch: %v", err)
	}

	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("Merge: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}
	if code := decodeJSON(t, rec)["code"]; code != "branch_too_large" {
		t.Errorf("code = %v, want branch_too_large", code)
	}
}

func TestMergeBranch_BadRequest(t *testing.T) {
	tests := []struct {
		name string
		// body is a template: %s is replaced with the branch's person id.
		body string
	}{
		{"malformed json", `{"note":`},
		{"note too long", fmt.Sprintf(`{"note":%q}`, strings.Repeat("x", 1001))},
		{"unknown resolution value", `{"resolutions":[{"stream_id":"%s","resolution":"sideways"}]}`},
		{"resolution for an untouched stream",
			`{"resolutions":[{"stream_id":"` + unknownUUID + `","resolution":"branch"}]}`},
		{"duplicate stream id",
			`{"resolutions":[{"stream_id":"%s","resolution":"branch"},{"stream_id":"%s","resolution":"main"}]}`},
		{"rationale too long",
			`{"resolutions":[{"stream_id":"%s","resolution":"branch","rationale":"` + strings.Repeat("x", 1001) + `"}]}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := setupBranchTestServer()
			personID, branchID, _ := forkAndEditPerson(t, server, "Byron")

			body := tt.body
			if strings.Contains(body, "%s") {
				body = strings.ReplaceAll(body, "%s", personID)
			}

			rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("Status = %d, want 400. Body: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestMergeBranch_NotFound(t *testing.T) {
	server := setupBranchTestServer()
	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+unknownUUID+"/merge", `{}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("Status = %d, want 404. Body: %s", rec.Code, rec.Body.String())
	}
}

// ============================================================================
// Degraded mode: no branch registry configured
// ============================================================================

func TestBranches_NoBranchStore(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		body   string
		want   int
	}{
		{"list", http.MethodGet, "/api/v1/branches", "", http.StatusServiceUnavailable},
		{"create", http.MethodPost, "/api/v1/branches", `{"name":"x"}`, http.StatusServiceUnavailable},
		{"get", http.MethodGet, "/api/v1/branches/" + unknownUUID, "", http.StatusServiceUnavailable},
		{"delete", http.MethodDelete, "/api/v1/branches/" + unknownUUID, "", http.StatusServiceUnavailable},
		{"compare", http.MethodGet, "/api/v1/branches/" + unknownUUID + "/compare", "", http.StatusServiceUnavailable},
		{"drift", http.MethodGet, "/api/v1/branches/" + unknownUUID + "/drift", "", http.StatusServiceUnavailable},
		{"merge", http.MethodPost, "/api/v1/branches/" + unknownUUID + "/merge", `{}`, http.StatusServiceUnavailable},
		{"resume merge", http.MethodPost, "/api/v1/branches/" + unknownUUID + "/merge/resume", `{}`, http.StatusServiceUnavailable},
		{"precheck merge", http.MethodPost, "/api/v1/branches/" + unknownUUID + "/merge/precheck", `{}`, http.StatusServiceUnavailable},
		{"revert merge", http.MethodPost, "/api/v1/branches/" + unknownUUID + "/merge/revert", `{}`, http.StatusServiceUnavailable},
		{"precheck revert", http.MethodPost, "/api/v1/branches/" + unknownUUID + "/merge/revert/precheck", `{}`, http.StatusServiceUnavailable},
		{"close", http.MethodPost, "/api/v1/branches/" + unknownUUID + "/close", `{"outcome":"abandoned"}`, http.StatusServiceUnavailable},
		{"research", http.MethodGet, "/api/v1/branches/" + unknownUUID + "/research", "", http.StatusServiceUnavailable},
		{"promote", http.MethodPost, "/api/v1/branches/" + unknownUUID + "/research-logs/promote", `{}`, http.StatusServiceUnavailable},
		// A branch scope cannot resolve when no branch can exist.
		{"scoped read", http.MethodGet, "/api/v1/persons?branch=" + unknownUUID, "", http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := setupTestServer() // no WithBranchStore
			rec := do(t, server, tt.method, tt.path, tt.body)
			if rec.Code != tt.want {
				t.Errorf("Status = %d, want %d. Body: %s", rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}

// TestMergeBranch_MainDeletedRejectsBranchResolution is the HTTP face of the
// merge's one genuinely unhonorable resolution.
//
// Main deletes the person, the branch keeps editing it, and the caller asks for
// "branch" — keep my version. The replay cannot honor that (the *Updated
// projections skip an absent row), so the API refuses with 400 rather than
// returning 200 for a merge that left main deleted.
func TestMergeBranch_MainDeletedRejectsBranchResolution(t *testing.T) {
	server := setupBranchTestServer()
	personID, branchID, version := forkAndEditPerson(t, server, "Byron")

	rec := do(t, server, http.MethodDelete,
		fmt.Sprintf("/api/v1/persons/%s?version=%d", personID, version), "")
	if rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("Main delete: status = %d. Body: %s", rec.Code, rec.Body.String())
	}

	// The conflict advertises only the resolution that would work.
	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("Unresolved merge: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}
	conflicts, _ := decodeJSON(t, rec)["conflicts"].([]any)
	if len(conflicts) != 1 {
		t.Fatalf("want 1 conflict, got %v", conflicts)
	}
	conflict, _ := conflicts[0].(map[string]any)
	if conflict["kind"] != "delete_edit" {
		t.Errorf("kind = %v, want delete_edit", conflict["kind"])
	}
	supported, _ := conflict["supported_resolutions"].([]any)
	if len(supported) != 1 || supported[0] != "main" {
		t.Errorf("supported_resolutions = %v, want [main]", conflict["supported_resolutions"])
	}

	// Asking for the unsupported side is a 400, not a hollow 200.
	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge",
		fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"branch"}]}`, personID))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Merge: status = %d, want 400. Body: %s", rec.Code, rec.Body.String())
	}
	if code := decodeJSON(t, rec)["code"]; code != "invalid_resolution" {
		t.Errorf("code = %v, want invalid_resolution", code)
	}

	// Nothing was written: the branch is still mergeable the supported way.
	rec = do(t, server, http.MethodGet, "/api/v1/branches/"+branchID, "")
	if status := decodeJSON(t, rec)["status"]; status != "active" {
		t.Errorf("branch status = %v, want active", status)
	}
	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge",
		fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"main"}]}`, personID))
	if rec.Code != http.StatusOK {
		t.Fatalf("Merge resolved to main: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
}

// failingReplayEventStore lets the claim land and then fails the replay onto
// main, which is the one merge outcome that is NOT "nothing happened": the
// branch is already merged and main is partially updated. Distinguished from
// the claim by scope — the claim writes the branch's own scope, the replay
// writes MainScope.
type failingReplayEventStore struct {
	repository.EventStore
}

func (s *failingReplayEventStore) Append(ctx context.Context, streamID uuid.UUID, streamType string,
	events []domain.Event, expectedVersion int64, scope repository.AppendScope,
) error {
	if scope.BranchID == domain.MainBranchID && len(events) > 0 && events[0].EventType() != "PersonCreated" {
		return errors.New("simulated storage failure during replay")
	}
	return s.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

// TestMergeBranch_PartiallyApplied pins the status/code for the one response a
// client must never retry. It is deliberately NOT in the 409 family: every 409
// means nothing was written, and folding this one in would tell a client it is
// safe to retry when the branch is already terminal and main is half-updated.
func TestMergeBranch_PartiallyApplied(t *testing.T) {
	cfg := &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}
	base := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	branchStore := memory.NewBranchStore()
	server := api.NewServer(cfg, &failingReplayEventStore{base}, readStore,
		memory.NewSnapshotStore(base), nil, api.WithBranchStore(branchStore))

	_, branchID, _ := forkAndEditPerson(t, server, "Byron")

	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("Merge: status = %d, want 500. Body: %s", rec.Code, rec.Body.String())
	}
	if code := decodeJSON(t, rec)["code"]; code != "merge_partially_applied" {
		t.Errorf("code = %v, want merge_partially_applied", code)
	}

	// The claim did land, so the branch really is terminal — which is why a
	// retry would be misleading rather than harmless.
	rec = do(t, server, http.MethodGet, "/api/v1/branches/"+branchID, "")
	if status := decodeJSON(t, rec)["status"]; status != "merged" {
		t.Errorf("branch status = %v, want merged", status)
	}
}

// stalePlanEventStore lands a real mainline write in the window between
// PlanMerge capturing main's stream versions and MergeBranch re-checking them
// (#698).
//
// It counts main-scoped GetStreamVersion calls, which is what makes the timing
// precise: the plan's capture is the first, and the pre-claim staleness check is
// the second. Appending on the way into that second call means the check reads a
// version the plan never saw — a genuine race, not a simulated one.
type stalePlanEventStore struct {
	repository.EventStore
	mainVersionReads int
}

func (s *stalePlanEventStore) GetStreamVersion(ctx context.Context, streamID uuid.UUID, branchID domain.BranchID) (int64, error) {
	if branchID.IsMain() {
		s.mainVersionReads++
		if s.mainVersionReads == 2 {
			// Straight through to the embedded store — this wrapper overrides
			// only GetStreamVersion, so there is nothing of its own to skip.
			rival := domain.NewPersonUpdated(streamID, map[string]any{"given_name": "Augusta"})
			if err := s.Append(ctx, streamID, "person", []domain.Event{rival}, -1, repository.MainScope); err != nil {
				return 0, err
			}
		}
	}
	return s.EventStore.GetStreamVersion(ctx, streamID, branchID)
}

// TestMergeBranch_PlanStale pins the sentinel→status mapping for a stale plan.
//
// It is deliberately a 409 and not the 500 its neighbour above returns: the
// refusal happens before the claim, so nothing was written and the branch is
// still active — the client SHOULD re-compare and retry. Getting the two
// backwards would tell a client with a half-merged mainline that a retry is
// safe, which is why the handler's switch checks merge_partially_applied first.
func TestMergeBranch_PlanStale(t *testing.T) {
	cfg := &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}
	base := memory.NewEventStore()
	server := api.NewServer(cfg, &stalePlanEventStore{EventStore: base}, memory.NewReadModelStore(),
		memory.NewSnapshotStore(base), nil, api.WithBranchStore(memory.NewBranchStore()))

	_, branchID, _ := forkAndEditPerson(t, server, "Byron")

	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("Merge: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}
	if code := decodeJSON(t, rec)["code"]; code != "merge_plan_stale" {
		t.Errorf("code = %v, want merge_plan_stale", code)
	}

	// Nothing was written, so the branch is still mergeable against a fresh plan.
	rec = do(t, server, http.MethodGet, "/api/v1/branches/"+branchID, "")
	if status := decodeJSON(t, rec)["status"]; status != "active" {
		t.Errorf("branch status = %v, want active", status)
	}
}

// switchableReplayEventStore fails every mainline replay append while failing
// is set, like failingReplayEventStore, but can be switched off so the same
// server can then resume the merge (#685).
//
// raceResumeRecord makes the next resume decision record lose its version
// check, as if another write to the branch (an outcome edit; no rival
// resume record is written) had landed first.
type switchableReplayEventStore struct {
	repository.EventStore
	failing          bool
	raceResumeRecord bool
}

func (s *switchableReplayEventStore) Append(ctx context.Context, streamID uuid.UUID, streamType string,
	events []domain.Event, expectedVersion int64, scope repository.AppendScope,
) error {
	if s.raceResumeRecord && len(events) == 1 && events[0].EventType() == "BranchMergeResumed" {
		s.raceResumeRecord = false
		return repository.ErrConcurrencyConflict
	}
	if s.failing && scope.BranchID == domain.MainBranchID && len(events) > 0 && events[0].EventType() != "PersonCreated" {
		return errors.New("simulated storage failure during replay")
	}
	return s.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

// setupSwitchableReplayServer builds a server whose replay onto main can be
// made to fail.
func setupSwitchableReplayServer() (*api.Server, *switchableReplayEventStore) {
	cfg := &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}
	base := memory.NewEventStore()
	store := &switchableReplayEventStore{EventStore: base}
	server := api.NewServer(cfg, store, memory.NewReadModelStore(),
		memory.NewSnapshotStore(base), nil, api.WithBranchStore(memory.NewBranchStore()))
	return server, store
}

// TestResumeBranchMerge finishes a merge interrupted by a replay failure, then
// shows a second resume is a no-op.
func TestResumeBranchMerge(t *testing.T) {
	server, store := setupSwitchableReplayServer()
	personID, branchID, _ := forkAndEditPerson(t, server, "Byron")

	store.failing = true
	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("Merge: status = %d, want 500. Body: %s", rec.Code, rec.Body.String())
	}

	// A resume that fails again is the same 500, and is itself retryable.
	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge/resume", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("failing Resume: status = %d, want 500. Body: %s", rec.Code, rec.Body.String())
	}
	if code := decodeJSON(t, rec)["code"]; code != "merge_partially_applied" {
		t.Errorf("code = %v, want merge_partially_applied", code)
	}
	store.failing = false

	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge/resume", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Resume: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	resp := decodeJSON(t, rec)
	if resp["replayed_event_count"] != float64(1) {
		t.Errorf("replayed_event_count = %v, want 1", resp["replayed_event_count"])
	}
	for _, field := range []string{"already_replayed_stream_ids", "skipped_stream_ids", "reprojected_stream_ids"} {
		if values, ok := resp[field].([]any); !ok || len(values) != 0 {
			t.Errorf("%s = %v, want []", field, resp[field])
		}
	}
	if branch, _ := resp["branch"].(map[string]any); branch["status"] != "merged" {
		t.Errorf("branch.status = %v, want merged", branch["status"])
	}
	if got := mainSurname(t, server, personID); got != "Byron" {
		t.Errorf("Main surname after resume = %q, want Byron", got)
	}

	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge/resume", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("second Resume: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	resp = decodeJSON(t, rec)
	if resp["replayed_event_count"] != float64(0) {
		t.Errorf("second resume replayed_event_count = %v, want 0", resp["replayed_event_count"])
	}
	if already, _ := resp["already_replayed_stream_ids"].([]any); len(already) != 1 || already[0] != personID {
		t.Errorf("already_replayed_stream_ids = %v, want [%s]", resp["already_replayed_stream_ids"], personID)
	}
}

// TestResumeBranchMerge_NeedsResolution: main moved on the unreplayed entity
// after the claim, so the resume refuses with the pending list until the
// caller decides. The decision is final: a later bare resume is a no-op, and
// the entity can no longer be resolved either way.
func TestResumeBranchMerge_NeedsResolution(t *testing.T) {
	for _, tc := range []struct {
		resolution  string
		wantSurname string
	}{
		{"branch", "Byron"},
		{"main", "Lovelace"},
	} {
		t.Run(tc.resolution, func(t *testing.T) {
			server, store := setupSwitchableReplayServer()
			personID, branchID := interruptThenMoveMain(t, server, store)
			resumePath := "/api/v1/branches/" + branchID + "/merge/resume"

			rec := do(t, server, http.MethodPost, resumePath, "")
			if rec.Code != http.StatusConflict {
				t.Fatalf("Resume: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
			}
			resp := decodeJSON(t, rec)
			if resp["code"] != "merge_resume_needs_resolution" {
				t.Errorf("code = %v, want merge_resume_needs_resolution", resp["code"])
			}
			if pending, _ := resp["pending_stream_ids"].([]any); len(pending) != 1 || pending[0] != personID {
				t.Errorf("pending_stream_ids = %v, want [%s]", resp["pending_stream_ids"], personID)
			}

			rec = do(t, server, http.MethodPost, resumePath,
				fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":%q}]}`, personID, tc.resolution))
			if rec.Code != http.StatusOK {
				t.Fatalf("resolved Resume: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
			}
			if got := mainSurname(t, server, personID); got != tc.wantSurname {
				t.Errorf("Main surname after resume = %q, want %s", got, tc.wantSurname)
			}

			rec = do(t, server, http.MethodPost, resumePath, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("bare Resume after the resolved one: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
			}
			if got := decodeJSON(t, rec)["replayed_event_count"]; got != float64(0) {
				t.Errorf("replayed_event_count = %v, want 0", got)
			}

			for _, side := range []string{"branch", "main"} {
				rec = do(t, server, http.MethodPost, resumePath,
					fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":%q}]}`, personID, side))
				if rec.Code != http.StatusBadRequest {
					t.Errorf("re-deciding as %s: status = %d, want 400. Body: %s", side, rec.Code, rec.Body.String())
				}
			}
			if got := mainSurname(t, server, personID); got != tc.wantSurname {
				t.Errorf("Main surname after refused re-decisions = %q, want %s", got, tc.wantSurname)
			}
		})
	}
}

// TestResumeBranchMerge_Concurrent: a resume whose decision record loses to a
// rival write on the branch stream is a 409 merge_resume_concurrent, having
// replayed nothing. The injected conflict leaves no rival resume record, so
// this is the command's ErrMergeResumeBranchChanged; a rival resume
// (ErrMergeResumeConcurrent, covered in the command tests) maps the same way.
func TestResumeBranchMerge_Concurrent(t *testing.T) {
	server, store := setupSwitchableReplayServer()
	personID, branchID := interruptThenMoveMain(t, server, store)

	store.raceResumeRecord = true
	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge/resume",
		fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"branch"}]}`, personID))
	if rec.Code != http.StatusConflict {
		t.Fatalf("Resume: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}
	if code := decodeJSON(t, rec)["code"]; code != "merge_resume_concurrent" {
		t.Errorf("code = %v, want merge_resume_concurrent", code)
	}
	if got := mainSurname(t, server, personID); got != "Lovelace" {
		t.Errorf("Main surname = %q, want nothing replayed", got)
	}
}

// TestResumeBranchMerge_DanglingRollForward: the branch links main's person P
// into main's family F, the merge is interrupted, and main then deletes P. F
// was never touched on main, so its recorded plan would replay it — onto a
// person main no longer has. The resume must report F pending rather than
// refuse forever, and a "main" resolution must finish the merge.
func TestResumeBranchMerge_DanglingRollForward(t *testing.T) {
	server, store := setupSwitchableReplayServer()
	partner := createPerson(t, server, "Ada", "Lovelace")
	child := createPerson(t, server, "Byron", "King")
	other := createPerson(t, server, "Annabella", "Milbanke")
	familyID := createFamily(t, server, partner, other)
	branchID := createBranch(t, server, "link the child")
	if rec := do(t, server, http.MethodPost,
		fmt.Sprintf("/api/v1/families/%s/children?branch=%s", familyID, branchID),
		fmt.Sprintf(`{"person_id":%q}`, child)); rec.Code != http.StatusCreated {
		t.Fatalf("Branch link: status = %d, want 201. Body: %s", rec.Code, rec.Body.String())
	}

	store.failing = true
	if rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("Merge: status = %d, want 500. Body: %s", rec.Code, rec.Body.String())
	}
	store.failing = false

	rec := do(t, server, http.MethodGet, "/api/v1/persons/"+child, "")
	version, _ := decodeJSON(t, rec)["version"].(float64)
	if rec := do(t, server, http.MethodDelete,
		fmt.Sprintf("/api/v1/persons/%s?version=%d", child, int64(version)), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("main DeletePerson: status = %d, want 204. Body: %s", rec.Code, rec.Body.String())
	}

	resumePath := "/api/v1/branches/" + branchID + "/merge/resume"
	rec = do(t, server, http.MethodPost, resumePath, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("Resume: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}
	resp := decodeJSON(t, rec)
	if resp["code"] != "merge_resume_needs_resolution" {
		t.Errorf("code = %v, want merge_resume_needs_resolution", resp["code"])
	}
	if pending, _ := resp["pending_stream_ids"].([]any); len(pending) != 1 || pending[0] != familyID {
		t.Fatalf("pending_stream_ids = %v, want [%s]", resp["pending_stream_ids"], familyID)
	}

	rec = do(t, server, http.MethodPost, resumePath,
		fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"branch"}]}`, familyID))
	if rec.Code != http.StatusConflict || decodeJSON(t, rec)["code"] != "merge_dangling_reference" {
		t.Fatalf("branch-resolved Resume: status = %d, want 409 merge_dangling_reference. Body: %s", rec.Code, rec.Body.String())
	}
	// The refusal names the person it would dangle on (#831).
	blockers, _ := decodeJSON(t, rec)["blockers"].([]any)
	if len(blockers) != 1 {
		t.Fatalf("blockers = %v, want one", blockers)
	}
	if b, _ := blockers[0].(map[string]any); b["stream_id"] != familyID || b["referenced_id"] != child ||
		b["referenced_name"] != "Byron King" || b["kind"] != "missing_person" || b["suggested_resolution"] != "leave_out" {
		t.Errorf("blocker = %v, want the family's missing_person blocker naming Byron King", b)
	}

	rec = do(t, server, http.MethodPost, resumePath,
		fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"main"}]}`, familyID))
	if rec.Code != http.StatusOK {
		t.Fatalf("main-resolved Resume: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	if skipped, _ := decodeJSON(t, rec)["skipped_stream_ids"].([]any); len(skipped) != 1 || skipped[0] != familyID {
		t.Errorf("skipped_stream_ids = %v, want [%s]", skipped, familyID)
	}

	rec = do(t, server, http.MethodGet, "/api/v1/families/"+familyID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GetFamily: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	if children, _ := decodeJSON(t, rec)["children"].([]any); len(children) != 0 {
		t.Errorf("main family children = %v, want no phantom child", children)
	}
}

// interruptThenMoveMain interrupts a merge before its only replay and then
// lands a mainline write on that entity, so a resume needs a resolution.
func interruptThenMoveMain(t *testing.T, server *api.Server, store *switchableReplayEventStore) (personID, branchID string) {
	t.Helper()
	personID, branchID, _ = forkAndEditPerson(t, server, "Byron")

	store.failing = true
	if rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("Merge: status = %d, want 500. Body: %s", rec.Code, rec.Body.String())
	}
	store.failing = false

	rec := do(t, server, http.MethodGet, "/api/v1/persons/"+personID, "")
	version, _ := decodeJSON(t, rec)["version"].(float64)
	rec = do(t, server, http.MethodPut, "/api/v1/persons/"+personID,
		fmt.Sprintf(`{"given_name":"Augusta","version":%d}`, int64(version)))
	if rec.Code != http.StatusOK {
		t.Fatalf("mainline update: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	return personID, branchID
}

// TestResumeBranchMerge_Refusals pins the status/code of each refusal.
func TestResumeBranchMerge_Refusals(t *testing.T) {
	server := setupBranchTestServer()
	_, branchID, _ := forkAndEditPerson(t, server, "Byron")
	resumePath := "/api/v1/branches/" + branchID + "/merge/resume"

	tests := []struct {
		name     string
		path     string
		body     string
		wantCode int
		wantErr  string
	}{
		{"never claimed", resumePath, "", http.StatusConflict, "merge_not_claimed"},
		{"not found", "/api/v1/branches/" + unknownUUID + "/merge/resume", "", http.StatusNotFound, "not_found"},
		{"duplicate resolution", resumePath, fmt.Sprintf(
			`{"resolutions":[{"stream_id":%q,"resolution":"main"},{"stream_id":%q,"resolution":"main"}]}`,
			unknownUUID, unknownUUID), http.StatusBadRequest, "invalid_resolution"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, server, http.MethodPost, tt.path, tt.body)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d. Body: %s", rec.Code, tt.wantCode, rec.Body.String())
			}
			if code := decodeJSON(t, rec)["code"]; code != tt.wantErr {
				t.Errorf("code = %v, want %s", code, tt.wantErr)
			}
		})
	}

	// A resolution for an entity the claim already decided is a 400.
	if rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("Merge: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	rec := do(t, server, http.MethodPost, resumePath,
		fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"main"}]}`, unknownUUID))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400. Body: %s", rec.Code, rec.Body.String())
	}
}

// A snapshot comparison reports the mainline's history between two milestones.
// Snapshots mark positions in the shared log, which also carries every branch's
// deltas, so a branch-only create between the two positions must not appear.
func TestCompareSnapshots_ExcludesBranchEvents(t *testing.T) {
	server := setupBranchTestServer()
	branchID := createBranch(t, server, "Speculative")

	snapshotID := func(name string) string {
		t.Helper()
		rec := do(t, server, http.MethodPost, "/api/v1/snapshots", fmt.Sprintf(`{"name":%q}`, name))
		if rec.Code != http.StatusCreated {
			t.Fatalf("CreateSnapshot status = %d, want 201. Body: %s", rec.Code, rec.Body.String())
		}
		id, _ := decodeJSON(t, rec)["id"].(string)
		return id
	}

	before := snapshotID("Before")
	rec := do(t, server, http.MethodPost, "/api/v1/persons?branch="+branchID,
		`{"given_name":"Hypothetical","surname":"Ancestor"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Branch create: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	branchPersonID, _ := decodeJSON(t, rec)["id"].(string)
	rec = do(t, server, http.MethodPost, "/api/v1/persons", `{"given_name":"Mainline","surname":"Ancestor"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Main create: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	mainID, _ := decodeJSON(t, rec)["id"].(string)
	after := snapshotID("After")

	rec = do(t, server, http.MethodGet, "/api/v1/snapshots/"+before+"/compare/"+after, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Compare status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	changes, _ := decodeJSON(t, rec)["changes"].([]any)
	sawMain := false
	for _, c := range changes {
		entry, _ := c.(map[string]any)
		switch entry["entity_id"] {
		case branchPersonID:
			t.Errorf("branch-only person %s leaked into the snapshot comparison: %v", branchPersonID, entry)
		case mainID:
			sawMain = true
		}
	}
	if !sawMain {
		t.Errorf("changes = %v, want the mainline person %s", changes, mainID)
	}
}

// A branch with no changes is refused with 409 merge_empty (#828) rather than
// recorded as a merge that promoted nothing.
func TestMergeBranch_EmptyBranch(t *testing.T) {
	server := setupBranchTestServer()
	branchID := createBranch(t, server, "Nothing yet")

	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{"note":"premature"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("Merge: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}
	if code := decodeJSON(t, rec)["code"]; code != "merge_empty" {
		t.Errorf("code = %v, want merge_empty", code)
	}
	rec = do(t, server, http.MethodGet, "/api/v1/branches/"+branchID, "")
	if status := decodeJSON(t, rec)["status"]; status != "active" {
		t.Errorf("branch status = %v, want active", status)
	}
}

// An edit/edit conflict reports what each side says (#828): the fork value,
// the branch's and the mainline's, with a readable label.
func TestCompareBranch_ConflictFieldValues(t *testing.T) {
	server := setupBranchTestServer()
	personID, branchID, version := forkAndEditPerson(t, server, "Byron")
	if rec := do(t, server, http.MethodPut, "/api/v1/persons/"+personID,
		fmt.Sprintf(`{"surname":"King","version":%d}`, version)); rec.Code != http.StatusOK {
		t.Fatalf("Main update: status = %d. Body: %s", rec.Code, rec.Body.String())
	}

	rec := do(t, server, http.MethodGet, "/api/v1/branches/"+branchID+"/compare", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("Compare: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	conflicts, _ := decodeJSON(t, rec)["conflicts"].([]any)
	if len(conflicts) != 1 {
		t.Fatalf("conflicts = %v, want one", conflicts)
	}
	conflict, _ := conflicts[0].(map[string]any)
	if _, present := conflict["deleted_by"]; present {
		t.Errorf("deleted_by = %v on an edit_edit, want absent", conflict["deleted_by"])
	}
	values, _ := conflict["field_values"].([]any)
	if len(values) != 1 {
		t.Fatalf("field_values = %v, want one entry", conflict["field_values"])
	}
	got, _ := values[0].(map[string]any)
	want := map[string]any{
		"field": "surname", "label": "Surname",
		"base_value": "Lovelace", "branch_value": "Byron", "main_value": "King",
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("field_values[0].%s = %v, want %v", key, got[key], value)
		}
	}
	if unknown, present := got["base_unknown"]; present {
		t.Errorf("base_unknown = %v on a readable fork, want absent", unknown)
	}
}

// A delete/edit conflict names the deleting side and values the editor's
// fields, with the deleter's value null.
func TestCompareBranch_DeleteEditFieldValues(t *testing.T) {
	server := setupBranchTestServer()
	personID, branchID, _ := forkAndEditPerson(t, server, "Byron")
	if rec := do(t, server, http.MethodDelete, "/api/v1/persons/"+personID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("Main delete: status = %d. Body: %s", rec.Code, rec.Body.String())
	}

	rec := do(t, server, http.MethodGet, "/api/v1/branches/"+branchID+"/compare", "")
	conflicts, _ := decodeJSON(t, rec)["conflicts"].([]any)
	if len(conflicts) != 1 {
		t.Fatalf("conflicts = %v, want one", conflicts)
	}
	conflict, _ := conflicts[0].(map[string]any)
	if conflict["deleted_by"] != "main" {
		t.Errorf("deleted_by = %v, want main", conflict["deleted_by"])
	}
	values, _ := conflict["field_values"].([]any)
	if len(values) != 1 {
		t.Fatalf("field_values = %v, want the branch's one edited field", conflict["field_values"])
	}
	got, _ := values[0].(map[string]any)
	if got["field"] != "surname" || got["branch_value"] != "Byron" || got["base_value"] != "Lovelace" {
		t.Errorf("field_values[0] = %v, want surname Lovelace -> Byron", got)
	}
	if value, present := got["main_value"]; !present || value != nil {
		t.Errorf("main_value = %v (present %v), want an explicit null for the deleting side", value, present)
	}
}

// A rationale travels from the wire to the BranchMerged record.
func TestMergeBranch_WithRationale(t *testing.T) {
	server, eventStore := setupBranchTestServerWithEventStore()
	personID, branchID, _ := forkAndEditPerson(t, server, "Byron")

	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge",
		fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"branch","rationale":"parish register"}]}`, personID))
	if rec.Code != http.StatusOK {
		t.Fatalf("Merge: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}

	events, err := eventStore.ReadStream(context.Background(), uuid.MustParse(branchID))
	if err != nil {
		t.Fatalf("ReadStream failed: %v", err)
	}
	for _, evt := range events {
		if evt.EventType != "BranchMerged" {
			continue
		}
		decoded, err := evt.DecodeEvent()
		if err != nil {
			t.Fatalf("DecodeEvent failed: %v", err)
		}
		if got := decoded.(domain.BranchMerged).ResolutionRationales[uuid.MustParse(personID)]; got != "parish register" {
			t.Errorf("recorded rationale = %q, want parish register", got)
		}
		return
	}
	t.Fatal("no BranchMerged event recorded")
}

// TestPrecheckBranchMerge covers the precheck's answers (#831): the blockers a
// merge with the same resolutions is refused with, and the merge's own
// refusals when there is nothing to check.
func TestPrecheckBranchMerge(t *testing.T) {
	server := setupBranchTestServer()
	branchID := createBranch(t, server, "newcomer")
	rec := do(t, server, http.MethodPost, "/api/v1/persons?branch="+branchID, `{"given_name":"Pat","surname":"Newcomer"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("branch CreatePerson: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	personID, _ := decodeJSON(t, rec)["id"].(string)
	rec = do(t, server, http.MethodPost, "/api/v1/families?branch="+branchID, fmt.Sprintf(`{"partner1_id":%q}`, personID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("branch CreateFamily: status = %d. Body: %s", rec.Code, rec.Body.String())
	}
	familyID, _ := decodeJSON(t, rec)["id"].(string)
	precheck := "/api/v1/branches/" + branchID + "/merge/precheck"
	exclude := fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"main"}]}`, personID)

	rec = do(t, server, http.MethodPost, precheck, exclude)
	if rec.Code != http.StatusOK {
		t.Fatalf("precheck: status = %d, want 200. Body: %s", rec.Code, rec.Body.String())
	}
	pre := decodeJSON(t, rec)["blockers"]
	list, _ := pre.([]any)
	if len(list) != 1 {
		t.Fatalf("blockers = %v, want one", pre)
	}
	if b, _ := list[0].(map[string]any); b["stream_id"] != familyID || b["entity_type"] != "family" ||
		b["referenced_name"] != "Pat Newcomer" || b["suggested_resolution"] != "include_referenced" {
		t.Errorf("blocker = %v, want the family's blocker suggesting to include Pat Newcomer", b)
	}

	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", exclude)
	if rec.Code != http.StatusConflict {
		t.Fatalf("merge: status = %d, want 409. Body: %s", rec.Code, rec.Body.String())
	}
	merged := decodeJSON(t, rec)
	if merged["code"] != "merge_dangling_reference" || fmt.Sprint(merged["blockers"]) != fmt.Sprint(pre) {
		t.Errorf("merge refusal = %v, want merge_dangling_reference with the precheck's blockers %v", merged, pre)
	}

	if rec := do(t, server, http.MethodPost, precheck, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"blockers":[]`) {
		t.Errorf("clean precheck: status = %d body %s, want 200 with []", rec.Code, rec.Body.String())
	}
	for name, body := range map[string]string{
		"malformed":      `{"resolutions":`,
		"unknown stream": `{"resolutions":[{"stream_id":"` + unknownUUID + `","resolution":"main"}]}`,
		"duplicate": fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"main"},{"stream_id":%q,"resolution":"branch"}]}`,
			personID, personID),
	} {
		if rec := do(t, server, http.MethodPost, precheck, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400. Body: %s", name, rec.Code, rec.Body.String())
		}
	}
	if rec := do(t, server, http.MethodPost, "/api/v1/branches/"+unknownUUID+"/merge/precheck", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown branch: status = %d, want 404", rec.Code)
	}

	empty := createBranch(t, server, "empty")
	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+empty+"/merge/precheck", "")
	if rec.Code != http.StatusConflict || decodeJSON(t, rec)["code"] != "merge_empty" {
		t.Errorf("empty branch: status = %d body %s, want 409 merge_empty", rec.Code, rec.Body.String())
	}
	if rec := do(t, server, http.MethodDelete, "/api/v1/branches/"+empty, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete branch: status = %d", rec.Code)
	}
	rec = do(t, server, http.MethodPost, "/api/v1/branches/"+empty+"/merge/precheck", "")
	if rec.Code != http.StatusConflict || decodeJSON(t, rec)["code"] != "branch_not_active" {
		t.Errorf("archived branch: status = %d body %s, want 409 branch_not_active", rec.Code, rec.Body.String())
	}
}

// TestPrecheckBranchMerge_TooLarge: a branch past the scan cap cannot be
// checked any more than merged.
func TestPrecheckBranchMerge_TooLarge(t *testing.T) {
	server, eventStore := setupBranchTestServerWithEventStore()
	_, branchID, _ := forkAndEditPerson(t, server, "Byron")
	bulkID := uuid.New()
	edits := make([]domain.Event, 1000)
	for i := range edits {
		edits[i] = domain.NewPersonUpdated(bulkID, map[string]any{"note": i})
	}
	if err := eventStore.Append(context.Background(), bulkID, "person", edits, -1,
		repository.AppendScope{BranchID: domain.BranchID(uuid.MustParse(branchID))}); err != nil {
		t.Fatalf("Seeding an oversized branch: %v", err)
	}
	rec := do(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge/precheck", `{}`)
	if rec.Code != http.StatusConflict || decodeJSON(t, rec)["code"] != "branch_too_large" {
		t.Errorf("status = %d body %s, want 409 branch_too_large", rec.Code, rec.Body.String())
	}
}
