package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
)

// droppedMedia uploads an item to John, links it to Jane and merges Jane into
// John, which drops Jane's copy. It returns John, his item and the dropped one.
func droppedMedia(t *testing.T, server *api.Server) (john, kept, dropped string) {
	t.Helper()
	john = createPerson(t, server, "John", "Doe")
	jane := createPerson(t, server, "Jane", "Doe")
	kept = uploadPortrait(t, server, john, createTestJPEGImage())["id"].(string)
	linked := linkTo(t, server, kept, "person", jane)
	if linked.Code != http.StatusCreated {
		t.Fatalf("link status = %d: %s", linked.Code, linked.Body)
	}
	dropped = decodeJSON(t, linked)["id"].(string)
	call(t, server, http.MethodPost, "/persons/merge", fmt.Sprintf(`{"survivor_id":%q,"merged_id":%q,"survivor_version":%d,"merged_version":%d}`,
		john, jane, versionOf(call(t, server, http.MethodGet, "/persons/"+john, "", http.StatusOK)),
		versionOf(call(t, server, http.MethodGet, "/persons/"+jane, "", http.StatusOK))), http.StatusOK)
	callError(t, server, http.MethodGet, "/media/"+dropped, "", http.StatusNotFound)
	return john, kept, dropped
}

// mediaRestorable returns the versions of the item's restore points marked
// restorable, newest first.
func mediaRestorable(t *testing.T, server *api.Server, id string) []int64 {
	t.Helper()
	var versions []int64
	items := call(t, server, http.MethodGet, "/media/"+id+"/restore-points", "", http.StatusOK)["items"].([]any)
	if len(items) == 0 {
		t.Fatal("the item has no restore points")
	}
	for _, item := range items {
		if point := item.(map[string]any); point["is_restorable"] == true {
			versions = append(versions, versionOf(point))
		}
	}
	return versions
}

// TestRollbackMedia_RestoresDroppedItem (#2081): the restore points of an item
// a person merge dropped are listed, and a rollback to one brings it back,
// showing its file.
func TestRollbackMedia_RestoresDroppedItem(t *testing.T) {
	server := setupTestServer()
	john, kept, dropped := droppedMedia(t, server)

	points := mediaRestorable(t, server, dropped)
	if len(points) != 1 || points[0] != 1 {
		t.Fatalf("restorable versions = %v, want the one before the drop", points)
	}
	result := call(t, server, http.MethodPost, "/media/"+dropped+"/rollback", rollbackBody(points[0]), http.StatusOK)
	if result["entity_type"] != "Media" || result["entity_id"] != dropped {
		t.Errorf("result = %v, want the Media item %s", result, dropped)
	}
	got := call(t, server, http.MethodGet, "/media/"+dropped, "", http.StatusOK)
	if got["entity_id"] != john || got["title"] != "City directory" || got["has_content"] != true || got["version"] != result["new_version"] {
		t.Errorf("GET after the rollback = %v, want John's item with its title and file at version %v", got, result["new_version"])
	}
	if rec := do(t, server, http.MethodGet, "/api/v1/media/"+dropped+"/content", ""); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Errorf("GET content = %d, %d bytes; want the group's file", rec.Code, rec.Body.Len())
	}

	// An item that was not deleted rolls back like any other record.
	before := versionOf(call(t, server, http.MethodGet, "/media/"+kept, "", http.StatusOK))
	call(t, server, http.MethodPut, "/media/"+kept, fmt.Sprintf(`{"title":"Renamed","version":%d}`, before), http.StatusOK)
	call(t, server, http.MethodPost, "/media/"+kept+"/rollback", rollbackBody(before), http.StatusOK)
	if got := call(t, server, http.MethodGet, "/media/"+kept, "", http.StatusOK)["title"]; got != "City directory" {
		t.Errorf("title after the rollback = %v, want City directory", got)
	}
}

// TestRollbackMedia_NotRestorable (#2081): a dropped item whose owner or whole
// group is gone, or an item deleted by hand, has restore points but none marked
// restorable, and a rollback of it is a 409 that names the cause.
func TestRollbackMedia_NotRestorable(t *testing.T) {
	for _, tt := range []struct {
		name string
		// setup returns the deleted item and a version of it to ask for.
		setup func(t *testing.T, server *api.Server) (string, int64)
		cause string
	}{
		{"owner gone", func(t *testing.T, server *api.Server) (string, int64) {
			john, kept, dropped := droppedMedia(t, server)
			// Another owner keeps the group's file.
			if rec := linkTo(t, server, kept, "person", createPerson(t, server, "Ann", "Roe")); rec.Code != http.StatusCreated {
				t.Fatalf("link status = %d: %s", rec.Code, rec.Body)
			}
			deleteRecord(t, server, "/persons/"+john)
			return dropped, 1
		}, "the person it belongs to no longer exists"},
		{"group gone", func(t *testing.T, server *api.Server) (string, int64) {
			_, kept, dropped := droppedMedia(t, server)
			deleteRecord(t, server, "/media/"+kept)
			return dropped, 1
		}, "no copy of it is left"},
		{"deleted by hand", func(t *testing.T, server *api.Server) (string, int64) {
			_, kept, _ := droppedMedia(t, server)
			deleteRecord(t, server, "/media/"+kept)
			return kept, 1
		}, "only one removed by merging two people"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := setupTestServer()
			id, version := tt.setup(t, server)
			if points := mediaRestorable(t, server, id); len(points) != 0 {
				t.Errorf("restorable versions = %v, want none", points)
			}
			refusal := callError(t, server, http.MethodPost, "/media/"+id+"/rollback", rollbackBody(version), http.StatusConflict)
			if refusal.Code != api.CodeConflict || !strings.Contains(refusal.Message, tt.cause) {
				t.Errorf("refusal = %+v, want %s naming %q", refusal, api.CodeConflict, tt.cause)
			}
			callError(t, server, http.MethodGet, "/media/"+id, "", http.StatusNotFound)
		})
	}
}

// TestRollbackMedia_GoneWithOwner: the refusal to roll back an item that its
// owner's delete took points to the owner.
func TestRollbackMedia_GoneWithOwner(t *testing.T) {
	server := setupTestServer()
	ann := createPerson(t, server, "Ann", "Roe")
	id := uploadPortrait(t, server, ann, createTestJPEGImage())["id"].(string)
	deleteRecord(t, server, "/persons/"+ann)
	refusal := callError(t, server, http.MethodPost, "/media/"+id+"/rollback", rollbackBody(1), http.StatusConflict)
	if refusal.Code != api.CodeConflict || !strings.Contains(refusal.Message, "This record went with another one") {
		t.Errorf("refusal = %+v, want %s naming the other record", refusal, api.CodeConflict)
	}
}

// TestMediaRollback_RequestErrors: an id that is no media item's is a 404 on
// both routes, another record's included, and a bad version is a 400.
func TestMediaRollback_RequestErrors(t *testing.T) {
	server := setupTestServer()
	_, kept, dropped := droppedMedia(t, server)
	gone := createPerson(t, server, "Gone", "Person")
	deleteRecord(t, server, "/persons/"+gone)
	for _, id := range []string{"00000000-0000-0000-0000-000000000001", gone} {
		callError(t, server, http.MethodGet, "/media/"+id+"/restore-points", "", http.StatusNotFound)
		callError(t, server, http.MethodPost, "/media/"+id+"/rollback", rollbackBody(1), http.StatusNotFound)
	}
	for _, id := range []string{kept, dropped} {
		callError(t, server, http.MethodPost, "/media/"+id+"/rollback", rollbackBody(0), http.StatusBadRequest)
		callError(t, server, http.MethodPost, "/media/"+id+"/rollback", rollbackBody(99), http.StatusBadRequest)
	}
	page := call(t, server, http.MethodGet, "/media/"+dropped+"/restore-points?limit=1&offset=1", "", http.StatusOK)
	if items := page["items"].([]any); len(items) != 1 || page["has_more"] != false || page["total"] != float64(2) {
		t.Errorf("second page = %v, want the first of the item's two versions", page)
	}
}
