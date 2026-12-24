package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/repository/memory"
)

func revertPath(branchID string) string { return "/api/v1/branches/" + branchID + "/merge/revert" }

// callJSON issues a request that must answer want, and returns its body.
func callJSON(t *testing.T, server *api.Server, method, path, body string, want int) map[string]any {
	t.Helper()
	rec := do(t, server, method, path, body)
	if rec.Code != want {
		t.Fatalf("%s %s = %d, want %d. Body: %s", method, path, rec.Code, want, rec.Body.String())
	}
	if want == http.StatusNoContent {
		return nil
	}
	return decodeJSON(t, rec)
}

// editPerson sets fields of a person, on a branch unless branchID is "".
func editPerson(t *testing.T, server *api.Server, branchID, personID string, fields map[string]any) {
	t.Helper()
	path := "/api/v1/persons/" + personID
	if branchID != "" {
		path += "?branch=" + branchID
	}
	fields["version"] = callJSON(t, server, http.MethodGet, path, "", http.StatusOK)["version"]
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	callJSON(t, server, http.MethodPut, path, string(body), http.StatusOK)
}

func mergeBranch(t *testing.T, server *api.Server, branchID string) {
	t.Helper()
	callJSON(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`, http.StatusOK)
}

func logLength(t *testing.T, store *memory.EventStore) int {
	t.Helper()
	events, err := store.ReadAll(context.Background(), 0, 100000)
	if err != nil {
		t.Fatal(err)
	}
	return len(events)
}

// objects returns resp's array of objects at key.
func objects(t *testing.T, resp map[string]any, key string) []map[string]any {
	t.Helper()
	raw, ok := resp[key].([]any)
	if !ok {
		t.Fatalf("no %s in %v", key, resp)
	}
	out := make([]map[string]any, len(raw))
	for i := range raw {
		out[i], _ = raw[i].(map[string]any)
	}
	return out
}

func recordFor(t *testing.T, resp map[string]any, id string) map[string]any {
	t.Helper()
	for _, r := range objects(t, resp, "records") {
		if r["stream_id"] == id {
			return r
		}
	}
	t.Fatalf("no record %s in %v", id, resp)
	return nil
}

// TestRevertBranchMerge (#842): the precheck lists what the revert then does,
// and writes nothing; the branch and its merge record say the merge was
// reverted; and a second revert and a resume are refused.
func TestRevertBranchMerge(t *testing.T) {
	server, store := setupBranchTestServerWithEventStore()
	personID, branchID, _ := forkAndEditPerson(t, server, "Byron")
	gone := createPerson(t, server, "Clara", "Sample")
	other := createBranch(t, server, "unmerged")
	branch := createBranch(t, server, "whole")
	editPerson(t, server, branch, personID, map[string]any{"surname": "Byron", "birth_place": "London"})
	added := callJSON(t, server, http.MethodPost, "/api/v1/persons?branch="+branch, `{"given_name":"Allegra","surname":"Byron"}`, http.StatusCreated)["id"].(string)
	removed := createPerson(t, server, "Dora", "Sample")
	_ = branchID
	callJSON(t, server, http.MethodDelete, "/api/v1/persons/"+gone+"?branch="+branch+"&version=1", "", http.StatusNoContent)
	mergeBranch(t, server, branch)
	callJSON(t, server, http.MethodDelete, "/api/v1/persons/"+removed+"?version=1", "", http.StatusNoContent)

	before := logLength(t, store)
	plan := callJSON(t, server, http.MethodPost, revertPath(branch)+"/precheck", "", http.StatusOK)
	if got := logLength(t, store); got != before {
		t.Errorf("the precheck wrote %d events", got-before)
	}
	for id, want := range map[string][2]string{personID: {"changed", "Ada Byron"}, added: {"deleted", "Allegra Byron"}, gone: {"restored", "Clara Sample"}} {
		if r := recordFor(t, plan, id); r["outcome"] != want[0] || r["entity_name"] != want[1] || r["entity_type"] != "person" {
			t.Errorf("record = %v, want %v", r, want)
		}
	}
	if counts, _ := plan["counts_by_type"].(map[string]any); plan["record_count"] != 3.0 || counts["person"] != 3.0 {
		t.Errorf("counts = %v, %v", plan["record_count"], plan["counts_by_type"])
	}
	if _, refused := plan["refusal"]; refused || len(objects(t, plan, "conflicts"))+len(objects(t, plan, "blockers")) != 0 {
		t.Errorf("plan = %v", plan)
	}

	result := callJSON(t, server, http.MethodPost, revertPath(branch), `{"reason":"Another Ada"}`, http.StatusOK)
	if !reflect.DeepEqual(result["records"], plan["records"]) || result["record_count"] != 3.0 {
		t.Errorf("the revert lists %v, the precheck %v", result["records"], plan["records"])
	}
	if got := mainSurname(t, server, personID); got != "Lovelace" {
		t.Errorf("surname = %q", got)
	}
	if rec := do(t, server, http.MethodGet, "/api/v1/persons/"+added, ""); rec.Code != http.StatusNotFound {
		t.Errorf("the created person = %d, want 404", rec.Code)
	}
	callJSON(t, server, http.MethodGet, "/api/v1/persons/"+gone, "", http.StatusOK)

	inResult, _ := result["branch"].(map[string]any)
	got := callJSON(t, server, http.MethodGet, "/api/v1/branches/"+branch, "", http.StatusOK)
	if got["reverted_at"] == nil || got["reverted_at"] != result["reverted_at"] || inResult["reverted_at"] != result["reverted_at"] ||
		got["status"] != "merged" || got["merge_state"] != "complete" {
		t.Errorf("branch = %v", got)
	}
	record, _ := callJSON(t, server, http.MethodGet, "/api/v1/branches/"+branch+"/compare", "", http.StatusOK)["merge_record"].(map[string]any)
	if record["reverted_at"] == nil || record["revert_reason"] != "Another Ada" {
		t.Errorf("merge record = %v", record)
	}

	for path, want := range map[string]string{revertPath(branch): "merge_already_reverted", "/api/v1/branches/" + branch + "/merge/resume": "merge_already_reverted", revertPath(other): "branch_not_merged"} {
		if resp := callJSON(t, server, http.MethodPost, path, "", http.StatusConflict); resp["code"] != want || resp["message"] == "" {
			t.Errorf("%s: %v, want %s", path, resp, want)
		}
	}
	again := callJSON(t, server, http.MethodPost, revertPath(branch)+"/precheck", "", http.StatusOK)
	if refusal, _ := again["refusal"].(map[string]any); refusal["code"] != "merge_already_reverted" {
		t.Errorf("refusal = %v", again["refusal"])
	}
}

// TestRevertBranchMerge_Conflicts: a later edit of a field the merge set is a
// 409 that lists the record with its three values, and a decision settles it.
func TestRevertBranchMerge_Conflicts(t *testing.T) {
	for resolution, want := range map[string]string{"revert": "Lovelace", "keep": "Noel"} {
		t.Run(resolution, func(t *testing.T) {
			server, store := setupBranchTestServerWithEventStore()
			personID, branchID, _ := forkAndEditPerson(t, server, "Byron")
			added := callJSON(t, server, http.MethodPost, "/api/v1/persons?branch="+branchID, `{"given_name":"Allegra","surname":"Byron"}`, http.StatusCreated)["id"].(string)
			mergeBranch(t, server, branchID)
			editPerson(t, server, "", personID, map[string]any{"surname": "Noel"})
			before := logLength(t, store)

			refusal := callJSON(t, server, http.MethodPost, revertPath(branchID), "", http.StatusConflict)
			conflicts := objects(t, refusal, "conflicts")
			if refusal["code"] != "merge_revert_conflicts" || len(conflicts) != 1 {
				t.Fatalf("refusal = %v", refusal)
			}
			c := conflicts[0]
			if c["stream_id"] != personID || c["entity_name"] != "Ada Noel" || c["reason"] != "changed" ||
				!reflect.DeepEqual(c["supported_resolutions"], []any{"revert", "keep"}) {
				t.Errorf("conflict = %v", c)
			}
			field := objects(t, c, "fields")[0]
			if field["before_value"] != "Ada Lovelace" || field["after_value"] != "Ada Byron" || field["now_value"] != "Ada Noel" || field["label"] != "Name" {
				t.Errorf("field = %v", field)
			}
			if logLength(t, store) != before {
				t.Error("a refused revert wrote to the log")
			}
			plan := callJSON(t, server, http.MethodPost, revertPath(branchID)+"/precheck", "", http.StatusOK)
			if !reflect.DeepEqual(plan["conflicts"], refusal["conflicts"]) {
				t.Errorf("the precheck lists %v", plan["conflicts"])
			}

			body := fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":%q,"rationale":"Checked"}]}`, personID, resolution)
			result := callJSON(t, server, http.MethodPost, revertPath(branchID), body, http.StatusOK)
			if got := mainSurname(t, server, personID); got != want {
				t.Errorf("surname = %q, want %q", got, want)
			}
			if r := recordFor(t, result, added); r["outcome"] != "deleted" {
				t.Errorf("record = %v", r)
			}
		})
	}
}

// TestRevertBranchMerge_ChangedSinceDecided (#2254): a decision sent with the
// state it was made against does not overwrite a newer value: the revert is a
// 409 that shows it, and the decision made on that goes through.
func TestRevertBranchMerge_ChangedSinceDecided(t *testing.T) {
	server, store := setupBranchTestServerWithEventStore()
	personID := createPerson(t, server, "Ada", "Lovelace")
	editPerson(t, server, "", personID, map[string]any{"birth_place": "A"})
	branchID := createBranch(t, server, "birth place")
	editPerson(t, server, branchID, personID, map[string]any{"birth_place": "B"})
	mergeBranch(t, server, branchID)
	conflictIn := func(resp map[string]any, now string) map[string]any {
		t.Helper()
		conflicts := objects(t, resp, "conflicts")
		if len(conflicts) != 1 || conflicts[0]["stream_id"] != personID || conflicts[0]["state"] == "" {
			t.Fatalf("conflicts = %v", conflicts)
		}
		if fields := objects(t, conflicts[0], "fields"); len(fields) != 1 || fields[0]["before_value"] != "A" || fields[0]["now_value"] != now {
			t.Errorf("fields = %v, want %s now", fields, now)
		}
		return conflicts[0]
	}
	decided := func(state any) string {
		return fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"revert","state":%q}]}`, personID, state)
	}

	editPerson(t, server, "", personID, map[string]any{"birth_place": "C"})
	shown := conflictIn(callJSON(t, server, http.MethodPost, revertPath(branchID)+"/precheck", "", http.StatusOK), "C")
	editPerson(t, server, "", personID, map[string]any{"birth_place": "D"})

	before := logLength(t, store)
	var refusal map[string]any
	for _, state := range []any{shown["state"], ""} {
		refusal = callJSON(t, server, http.MethodPost, revertPath(branchID), decided(state), http.StatusConflict)
		if refusal["code"] != "merge_revert_conflicts" {
			t.Errorf("refusal = %v", refusal)
		}
		conflictIn(refusal, "D")
	}
	if got := callJSON(t, server, http.MethodGet, "/api/v1/persons/"+personID, "", http.StatusOK)["birth_place"]; got != "D" || logLength(t, store) != before {
		t.Errorf("the refused revert stored something: birth place = %v", got)
	}
	plan := callJSON(t, server, http.MethodPost, revertPath(branchID)+"/precheck", decided(shown["state"]), http.StatusOK)
	if !reflect.DeepEqual(plan["conflicts"], refusal["conflicts"]) {
		t.Errorf("the precheck lists %v", plan["conflicts"])
	}

	callJSON(t, server, http.MethodPost, revertPath(branchID), decided(conflictIn(refusal, "D")["state"]), http.StatusOK)
	if got := callJSON(t, server, http.MethodGet, "/api/v1/persons/"+personID, "", http.StatusOK)["birth_place"]; got != "A" {
		t.Errorf("birth place = %v, want A", got)
	}
}

// TestRevertBranchMerge_Unsupported: a merge that combined two people is
// refused, naming the record and why, by the revert and its precheck.
func TestRevertBranchMerge_Unsupported(t *testing.T) {
	server := setupBranchTestServer()
	survivorID, sv := createMergeTestPerson(t, server, "Morgan", "Duplicate")
	mergedID, mv := createMergeTestPerson(t, server, "Morgan", "Duplicat")
	branchID := createBranch(t, server, "same person")
	branchPersonMerge(t, server, branchID, survivorID, mergedID, sv, mv)
	mergeBranch(t, server, branchID)

	refusal := callJSON(t, server, http.MethodPost, revertPath(branchID), "", http.StatusConflict)
	unsupported := objects(t, refusal, "unsupported")
	if refusal["code"] != "merge_revert_unsupported" || len(unsupported) != 1 || unsupported[0]["stream_id"] != survivorID ||
		unsupported[0]["entity_name"] != "Morgan Duplicate" || !strings.Contains(unsupported[0]["reason"].(string), "Morgan Duplicat into Morgan Duplicate") {
		t.Errorf("refusal = %v", refusal)
	}
	if plan := callJSON(t, server, http.MethodPost, revertPath(branchID)+"/precheck", "", http.StatusOK); !reflect.DeepEqual(plan["refusal"], refusal) {
		t.Errorf("the precheck's refusal = %v, want %v", plan["refusal"], refusal)
	}
}

// TestRevertBranchMerge_Incomplete: an interrupted merge must be finished
// before it can be reverted.
func TestRevertBranchMerge_Incomplete(t *testing.T) {
	server, store := setupSwitchableReplayServer()
	personID, branchID, _ := forkAndEditPerson(t, server, "Byron")
	store.failing = true
	callJSON(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`, http.StatusInternalServerError)
	store.failing = false

	refusal := callJSON(t, server, http.MethodPost, revertPath(branchID), "", http.StatusConflict)
	if refusal["code"] != "merge_incomplete" || !strings.Contains(refusal["message"].(string), "Finish the merge first") {
		t.Errorf("refusal = %v", refusal)
	}
	callJSON(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge/resume", "", http.StatusOK)
	callJSON(t, server, http.MethodPost, revertPath(branchID), "", http.StatusOK)
	if got := mainSurname(t, server, personID); got != "Lovelace" {
		t.Errorf("surname = %q", got)
	}
}

// TestRevertBranchMerge_Blocked: a revert that would delete a person one of
// main's families links is refused, naming both.
func TestRevertBranchMerge_Blocked(t *testing.T) {
	server := setupBranchTestServer()
	ada := createPerson(t, server, "Ada", "Lovelace")
	branchID := createBranch(t, server, "a child")
	added := callJSON(t, server, http.MethodPost, "/api/v1/persons?branch="+branchID, `{"given_name":"Allegra","surname":"Byron"}`, http.StatusCreated)["id"].(string)
	mergeBranch(t, server, branchID)
	family := callJSON(t, server, http.MethodPost, "/api/v1/families", fmt.Sprintf(`{"partner1_id":%q}`, ada), http.StatusCreated)["id"].(string)
	callJSON(t, server, http.MethodPost, "/api/v1/families/"+family+"/children", fmt.Sprintf(`{"person_id":%q}`, added), http.StatusCreated)

	refusal := callJSON(t, server, http.MethodPost, revertPath(branchID), "", http.StatusConflict)
	blockers := objects(t, refusal, "blockers")
	if refusal["code"] != "merge_revert_blocked" || len(blockers) != 1 {
		t.Fatalf("refusal = %v", refusal)
	}
	b := blockers[0]
	if message, _ := b["message"].(string); b["stream_id"] != added || b["referenced_id"] != family || b["kind"] != "still_referenced" ||
		!strings.Contains(message, "Allegra Byron") || !strings.Contains(message, "Ada Lovelace") {
		t.Errorf("blocker = %v", b)
	}
	if plan := callJSON(t, server, http.MethodPost, revertPath(branchID)+"/precheck", "", http.StatusOK); !reflect.DeepEqual(plan["blockers"], refusal["blockers"]) {
		t.Errorf("the precheck lists %v", plan["blockers"])
	}
}

// TestRevertBranchMerge_AddedTo (#2269): the plan says which person a life
// event was added to, only where there is one, and keeping both keeps both.
func TestRevertBranchMerge_AddedTo(t *testing.T) {
	server := setupBranchTestServer()
	branchID := createBranch(t, server, "a census")
	person := func(name string) string {
		return callJSON(t, server, http.MethodPost, "/api/v1/persons?branch="+branchID, fmt.Sprintf(`{"given_name":%q,"surname":"Byron"}`, name), http.StatusCreated)["id"].(string)
	}
	kept, undone := person("Allegra"), person("Clara")
	event := callJSON(t, server, http.MethodPost, "/api/v1/persons/"+kept+"/life-events?branch="+branchID,
		`{"fact_type":"person_census","date":"1881","place":"Norwich"}`, http.StatusCreated)["id"].(string)
	mergeBranch(t, server, branchID)

	plan := callJSON(t, server, http.MethodPost, revertPath(branchID)+"/precheck", "", http.StatusOK)
	if got := recordFor(t, plan, event)["added_to"]; !reflect.DeepEqual(got, []any{kept}) {
		t.Errorf("added_to = %v, want %s", got, kept)
	}
	if got, there := recordFor(t, plan, kept)["added_to"]; there {
		t.Errorf("the person has added_to = %v", got)
	}

	callJSON(t, server, http.MethodPost, revertPath(branchID),
		fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"keep"},{"stream_id":%q,"resolution":"keep"}]}`, kept, event), http.StatusOK)
	if rec := do(t, server, http.MethodGet, "/api/v1/persons/"+kept+"/life-events", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), event) {
		t.Errorf("life events = %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, server, http.MethodGet, "/api/v1/persons/"+undone, ""); rec.Code != http.StatusNotFound {
		t.Errorf("the other person = %d, want 404", rec.Code)
	}
}

// TestRevertBranchMerge_BadRequest covers the refusals of the request itself,
// by both endpoints.
func TestRevertBranchMerge_BadRequest(t *testing.T) {
	server := setupBranchTestServer()
	personID, branchID, _ := forkAndEditPerson(t, server, "Byron")
	mergeBranch(t, server, branchID)
	entry := func(id, resolution string) string {
		return fmt.Sprintf(`{"stream_id":%q,"resolution":%q}`, id, resolution)
	}
	long := strings.Repeat("x", 1001)
	for name, tc := range map[string]struct{ body, code string }{
		"twice the same record": {`{"resolutions":[` + entry(personID, "keep") + "," + entry(personID, "revert") + `]}`, "invalid_resolution"},
		"an unknown record":     {`{"resolutions":[` + entry(unknownUUID, "keep") + `]}`, "invalid_resolution"},
		"an unknown decision":   {`{"resolutions":[` + entry(personID, "main") + `]}`, "invalid_resolution"},
		"a long rationale":      {fmt.Sprintf(`{"resolutions":[{"stream_id":%q,"resolution":"keep","rationale":%q}]}`, personID, long), "validation_error"},
	} {
		for _, path := range []string{revertPath(branchID), revertPath(branchID) + "/precheck"} {
			if resp := callJSON(t, server, http.MethodPost, path, tc.body, http.StatusBadRequest); resp["code"] != tc.code {
				t.Errorf("%s: %s: %v, want %s", path, name, resp, tc.code)
			}
		}
	}
	callJSON(t, server, http.MethodPost, revertPath(branchID), fmt.Sprintf(`{"reason":%q}`, long), http.StatusBadRequest)
	for _, path := range []string{revertPath(unknownUUID), revertPath(unknownUUID) + "/precheck"} {
		callJSON(t, server, http.MethodPost, path, "", http.StatusNotFound)
	}
}

// TestHistory_MergeReverted: main's history shows a reverted value as changed
// back, and the branch's the revert itself.
func TestHistory_MergeReverted(t *testing.T) {
	server := setupBranchTestServer()
	_, branchID, _ := forkAndEditPerson(t, server, "Byron")
	mergeBranch(t, server, branchID)
	callJSON(t, server, http.MethodPost, revertPath(branchID), `{"reason":"Another Ada"}`, http.StatusOK)

	history := callJSON(t, server, http.MethodGet, "/api/v1/history?limit=50", "", http.StatusOK)
	found := false
	for _, entry := range objects(t, history, "items") {
		if entry["action"] == "reverted" {
			found = true
			if entry["entity_type"] != "branch" || entry["entity_name"] != "Byron theory" || !strings.Contains(fmt.Sprint(entry["changes"]), "Another Ada") {
				t.Errorf("entry = %v", entry)
			}
		}
	}
	if !found {
		t.Errorf("no reverted entry in %v", history)
	}
}
