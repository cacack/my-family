package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestListHistory_RestrictedReaderPaging drives ADR-008 §5's paging of the
// change log through the API (#2016): a viewer who may not see living people
// gets full pages, no total and a refused offset, and pages with after; a
// cursor naming an entry they may not see is refused exactly as an unknown
// one. The owner's response keeps its total and offset paging.
func TestListHistory_RestrictedReaderPaging(t *testing.T) {
	f, tr, principals := redactionFixture(t, false)
	owner, viewer := principals[0], principals[2]

	ownerLog := owner.getJSON(t, f, "/api/v1/history?limit=100")
	if _, ok := ownerLog["total"]; !ok {
		t.Fatalf("owner's change log has no total: %v", ownerLog)
	}
	if ownerLog["has_more"] != false {
		t.Fatalf("the fixture's log outgrew one owner page: %v", ownerLog["total"])
	}
	var livingEntry string
	for _, item := range ownerLog["items"].([]any) {
		if entry := item.(map[string]any); entry["entity_id"] == tr.living {
			livingEntry = entry["id"].(string)
		}
	}
	if livingEntry == "" {
		t.Fatal("no owner entry is about the living person")
	}
	if page := owner.getJSON(t, f, "/api/v1/history?limit=2&offset=2"); page["total"] != ownerLog["total"] || page["offset"] != float64(2) {
		t.Errorf("owner's page by offset: total=%v offset=%v, want %v and 2", page["total"], page["offset"], ownerLog["total"])
	}

	// The viewer pages to the end by after: every page but the last is full,
	// none carries a total, and none mentions the living person.
	shown := 0
	after := ""
	for {
		path := "/api/v1/history?limit=3"
		if after != "" {
			path += "&after=" + after
		}
		page := viewer.getJSON(t, f, path)
		if _, ok := page["total"]; ok {
			t.Fatalf("viewer's page has a total: %v", page["total"])
		}
		items := page["items"].([]any)
		for _, item := range items {
			if item.(map[string]any)["entity_id"] == tr.living {
				t.Fatalf("viewer's page shows the living person: %v", item)
			}
		}
		shown += len(items)
		if page["has_more"] != true {
			break
		}
		if len(items) != 3 {
			t.Fatalf("viewer's page holds %d entries while more follow, want 3", len(items))
		}
		after = items[len(items)-1].(map[string]any)["id"].(string)
	}
	if shown == 0 || shown >= len(ownerLog["items"].([]any)) {
		t.Errorf("viewer was shown %d entries of the owner's %d", shown, len(ownerLog["items"].([]any)))
	}

	unknown := viewer.get(t, f, "/api/v1/history?after="+uuid.NewString())
	hidden := viewer.get(t, f, "/api/v1/history?after="+livingEntry)
	if unknown.Code != http.StatusBadRequest || hidden.Code != unknown.Code || hidden.Body.String() != unknown.Body.String() {
		t.Errorf("a hidden cursor answers %d %s, an unknown one %d %s; want the same 400", hidden.Code, hidden.Body, unknown.Code, unknown.Body)
	}
	if !strings.Contains(unknown.Body.String(), `"code":"unknown_cursor"`) {
		t.Errorf("an unknown cursor answers %s, want the code unknown_cursor", unknown.Body)
	}
	if nilCursor := owner.get(t, f, "/api/v1/history?after="+uuid.Nil.String()); nilCursor.Code != unknown.Code || nilCursor.Body.String() != unknown.Body.String() {
		t.Errorf("the nil UUID as a cursor answers %d %s; want the unknown cursor's %d %s", nilCursor.Code, nilCursor.Body, unknown.Code, unknown.Body)
	}
	for name, status := range map[string]int{
		"viewer with an offset":       viewer.get(t, f, "/api/v1/history?offset=3").Code,
		"owner with offset and after": owner.get(t, f, "/api/v1/history?offset=3&after="+livingEntry).Code,
	} {
		if status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, status)
		}
	}
	// A zero offset is no offset, so it may come with a cursor.
	if rec := owner.get(t, f, "/api/v1/history?offset=0&after="+livingEntry); rec.Code != http.StatusOK {
		t.Errorf("owner's cursor with a zero offset: status %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := owner.get(t, f, "/api/v1/history?after="+livingEntry); rec.Code != http.StatusOK {
		t.Errorf("owner's cursor on an entry they may see: status %d %s, want 200", rec.Code, rec.Body)
	}
}
