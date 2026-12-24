package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// call makes a request that must answer with status and returns its body.
func call(t *testing.T, server *api.Server, method, path, body string, status int) map[string]any {
	t.Helper()
	rec := do(t, server, method, "/api/v1"+path, body)
	if rec.Code != status {
		t.Fatalf("%s %s = %d, want %d. Body: %s", method, path, rec.Code, status, rec.Body)
	}
	if rec.Body.Len() == 0 {
		return nil
	}
	return decodeJSON(t, rec)
}

// callError is call for a request that must be refused; it returns the error.
func callError(t *testing.T, server *api.Server, method, path, body string, status int) api.Error {
	t.Helper()
	rec := do(t, server, method, "/api/v1"+path, body)
	if rec.Code != status {
		t.Fatalf("%s %s = %d, want %d. Body: %s", method, path, rec.Code, status, rec.Body)
	}
	var out api.Error
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func versionOf(record map[string]any) int64 { return int64(record["version"].(float64)) }

// fieldValues is a record as GET returns it, less its version and times.
func fieldValues(record map[string]any) map[string]any {
	out := map[string]any{}
	for field, value := range record {
		if field != "version" && field != "created_at" && field != "updated_at" {
			out[field] = value
		}
	}
	return out
}

func deleteRecord(t *testing.T, server *api.Server, path string) {
	t.Helper()
	version := versionOf(call(t, server, http.MethodGet, path, "", http.StatusOK))
	call(t, server, http.MethodDelete, fmt.Sprintf("%s?version=%d", path, version), "", http.StatusNoContent)
}

func rollbackBody(version int64) string { return fmt.Sprintf(`{"target_version":%d}`, version) }

// TestRollback_RestoresDeletedRecord (#1613): a rollback of a deleted person,
// family, source or citation brings back the version asked for, by appending
// to its stream, and shows in its history and restore points.
func TestRollback_RestoresDeletedRecord(t *testing.T) {
	for _, tt := range []struct {
		name, collection string
		// create is the body that creates the record, given a person and a
		// source; update changes some of its fields, sets one it did not have
		// and clears another.
		create func(person, source string) string
		update string
	}{
		{"person", "/persons",
			func(string, string) string {
				return `{"given_name":"Ada","surname":"Byron","gender":"female","birth_date":"10 DEC 1815","birth_place":"London"}`
			},
			`{"given_name":"Augusta","birth_place":"","notes":"Countess","research_status":"certain"`},
		{"family", "/families",
			func(person, _ string) string {
				return fmt.Sprintf(`{"partner1_id":%q,"relationship_type":"marriage","marriage_date":"8 JUL 1835","marriage_place":"Ockham"}`, person)
			},
			`{"marriage_place":"","relationship_type":"partnership","notes":"Quiet"`},
		{"source", "/sources",
			func(string, string) string {
				return `{"source_type":"book","title":"Register","author":"The rector","publish_date":"1850"}`
			},
			`{"title":"Parish register","author":"","notes":"Fragile"`},
		{"citation", "/citations",
			func(person, source string) string {
				return fmt.Sprintf(`{"source_id":%q,"fact_type":"person_birth","fact_owner_id":%q,"page":"12","quoted_text":"born"}`, source, person)
			},
			`{"page":"13","quoted_text":"","volume":"2"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server, _, events := setupMergeTestServer()
			person := call(t, server, http.MethodPost, "/persons", `{"given_name":"Owner","surname":"Sample"}`, http.StatusCreated)["id"].(string)
			source := call(t, server, http.MethodPost, "/sources", `{"source_type":"book","title":"Bible"}`, http.StatusCreated)["id"].(string)
			id := call(t, server, http.MethodPost, tt.collection, tt.create(person, source), http.StatusCreated)["id"].(string)
			path := tt.collection + "/" + id
			first := call(t, server, http.MethodGet, path, "", http.StatusOK)
			call(t, server, http.MethodPut, path, fmt.Sprintf(`%s,"version":%d}`, tt.update, versionOf(first)), http.StatusOK)
			second := call(t, server, http.MethodGet, path, "", http.StatusOK)
			if reflect.DeepEqual(fieldValues(first), fieldValues(second)) {
				t.Fatal("the update changed nothing")
			}

			for _, want := range []map[string]any{first, second} {
				deleteRecord(t, server, path)
				callError(t, server, http.MethodGet, path, "", http.StatusNotFound)
				before, err := events.ReadStream(context.Background(), uuid.MustParse(id))
				if err != nil {
					t.Fatal(err)
				}
				deleted := before[len(before)-1].Version

				// Its restore points stay readable and offer the versions
				// before the delete.
				offered := false
				for _, item := range call(t, server, http.MethodGet, path+"/restore-points", "", http.StatusOK)["items"].([]any) {
					point := item.(map[string]any)
					if int64(point["version"].(float64)) == versionOf(want) {
						offered = point["is_restorable"] == true
					}
					if point["action"] == "deleted" && point["is_restorable"] == true {
						t.Errorf("a delete is offered: %v", point)
					}
				}
				if !offered {
					t.Errorf("version %d is not offered", versionOf(want))
				}
				callError(t, server, http.MethodPost, path+"/rollback", rollbackBody(deleted), http.StatusBadRequest)

				result := call(t, server, http.MethodPost, path+"/rollback", rollbackBody(versionOf(want)), http.StatusOK)
				got := call(t, server, http.MethodGet, path, "", http.StatusOK)
				if !reflect.DeepEqual(fieldValues(got), fieldValues(want)) {
					t.Errorf("GET after the rollback:\n got %v\nwant %v", fieldValues(got), fieldValues(want))
				}
				if result["new_version"] != got["version"] || versionOf(got) <= deleted {
					t.Errorf("new_version = %v, GET version = %v, want both past the delete's %d", result["new_version"], got["version"], deleted)
				}
				if left, ok := result["not_restored"]; ok {
					t.Errorf("not_restored = %v, want it absent", left)
				}

				// The stream only gained events.
				after, err := events.ReadStream(context.Background(), uuid.MustParse(id))
				if err != nil {
					t.Fatal(err)
				}
				if len(after) <= len(before) || !reflect.DeepEqual(after[:len(before)], before) {
					t.Errorf("the restore changed the stream's earlier events")
				}
			}

			var restored int
			history := path + "/history"
			if tt.name == "citation" { // it has no history of its own to read
				history = "/history?entity_type=citation"
			}
			for _, item := range call(t, server, http.MethodGet, history, "", http.StatusOK)["items"].([]any) {
				if entry := item.(map[string]any); entry["action"] == "restored" && entry["entity_id"] == id {
					restored++
				}
			}
			if restored != 2 {
				t.Errorf("the history shows %d restores, want 2", restored)
			}
		})
	}
}

// TestRollback_RestoreRefusals (#1613): a restore that would leave a citation
// of a deleted source, or that brings back a person who was merged into
// another, is a 409 that names the record and stores nothing.
func TestRollback_RestoreRefusals(t *testing.T) {
	server, _, events := setupMergeTestServer()
	person := call(t, server, http.MethodPost, "/persons", `{"given_name":"Ada","surname":"Byron"}`, http.StatusCreated)["id"].(string)
	source := call(t, server, http.MethodPost, "/sources", `{"source_type":"book","title":"Register"}`, http.StatusCreated)["id"].(string)
	citation := call(t, server, http.MethodPost, "/citations", fmt.Sprintf(`{"source_id":%q,"fact_type":"person_birth","fact_owner_id":%q}`, source, person), http.StatusCreated)["id"].(string)
	deleteRecord(t, server, "/citations/"+citation)
	deleteRecord(t, server, "/sources/"+source)
	refused := func(path string, version int64, want ...string) {
		t.Helper()
		head, err := events.ReadAll(context.Background(), 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		refusal := callError(t, server, http.MethodPost, path+"/rollback", rollbackBody(version), http.StatusConflict)
		if refusal.Code != api.CodeConflict {
			t.Errorf("code = %q, want %q", refusal.Code, api.CodeConflict)
		}
		for _, text := range want {
			if !strings.Contains(refusal.Message, text) {
				t.Errorf("message = %q, want it to name %q", refusal.Message, text)
			}
		}
		after, err := events.ReadAll(context.Background(), 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		if len(after) != len(head) {
			t.Errorf("the refused restore stored %d events", len(after)-len(head))
		}
	}
	refused("/citations/"+citation, 1, "Cannot restore the citation", `source "Register"`, source)

	call(t, server, http.MethodPost, "/sources/"+source+"/rollback", rollbackBody(1), http.StatusOK)
	call(t, server, http.MethodPost, "/citations/"+citation+"/rollback", rollbackBody(1), http.StatusOK)

	survivor, survivorVersion := createMergeTestPerson(t, server, "Augusta", "King")
	personVersion := versionOf(call(t, server, http.MethodGet, "/persons/"+person, "", http.StatusOK))
	call(t, server, http.MethodPost, "/persons/merge", fmt.Sprintf(`{"survivor_id":%q,"merged_id":%q,"survivor_version":%d,"merged_version":%d}`,
		survivor, person, survivorVersion, personVersion), http.StatusOK)
	refused("/persons/"+person, 1, "Augusta King", survivor)
}

// movingEventStore writes one more event to main just before a multi-stream
// append, as another user's write would.
type movingEventStore struct {
	*memory.EventStore
	move bool
}

func (s *movingEventStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	if s.move {
		s.move = false
		other := domain.NewPersonCreated(domain.NewPerson("Someone", "Else"))
		if err := s.Append(ctx, other.PersonID, "Person", []domain.Event{other}, -1, repository.MainScope); err != nil {
			return err
		}
	}
	return s.EventStore.AppendStreams(ctx, appends, opts...)
}

// TestRollback_RestoreConflictsWhenMainMoved (#1613): a restore planned on a
// main that has moved since is a 409 to retry, and stores nothing.
func TestRollback_RestoreConflictsWhenMainMoved(t *testing.T) {
	events := &movingEventStore{EventStore: memory.NewEventStore()}
	server := api.NewServer(&config.Config{AuthMode: config.AuthModeOpen, Port: 8080, LogFormat: "text"},
		events, memory.NewReadModelStore(), memory.NewSnapshotStore(events.EventStore), nil)
	person := call(t, server, http.MethodPost, "/persons", `{"given_name":"Ada","surname":"Byron"}`, http.StatusCreated)["id"].(string)
	deleteRecord(t, server, "/persons/"+person)
	before, err := events.ReadStream(context.Background(), uuid.MustParse(person))
	if err != nil {
		t.Fatal(err)
	}

	events.move = true
	refusal := callError(t, server, http.MethodPost, "/persons/"+person+"/rollback", rollbackBody(1), http.StatusConflict)
	if refusal.Code != api.CodeVersionConflict {
		t.Errorf("code = %q, want %q", refusal.Code, api.CodeVersionConflict)
	}
	after, err := events.ReadStream(context.Background(), uuid.MustParse(person))
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Errorf("the refused restore stored %d events", len(after)-len(before))
	}
	callError(t, server, http.MethodGet, "/persons/"+person, "", http.StatusNotFound)

	call(t, server, http.MethodPost, "/persons/"+person+"/rollback", rollbackBody(1), http.StatusOK)
}
