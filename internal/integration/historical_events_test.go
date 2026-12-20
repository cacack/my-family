package integration_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"
)

// flu1889 is a worldwide bundled event (1889–1892) the scenario hides.
const flu1889 = "wikidata:Q10658304"

// User-entered historical events through the API, on every backend (#1893):
// entered, edited and deleted; listed beside the bundled set in its shape;
// matched to a person by time and country; a bundled event hidden; each
// change in the history, rolled back, exported, and carried by the log.
func TestAPI_HistoricalEvents(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			server := newServer(t, st)
			person := mustString(t, mustDo(t, server, http.MethodPost, "/api/v1/persons",
				`{"given_name":"Jean","surname":"Baxter","birth_date":"1850","birth_place":"Dundee, Angus, Scotland","death_date":"1900"}`,
				http.StatusCreated), "id")

			fire := mustDo(t, server, http.MethodPost, "/api/v1/historical-events",
				`{"name":"Mill fire","start_year":1889,"category":"disaster","countries":["Scotland"],"citations":["Dundee Courier, 3 Mar 1889"]}`,
				http.StatusCreated)
			fireID := mustString(t, fire, "id")
			if _, err := uuid.Parse(fireID); err != nil || fire["origin"] != "user" || fire["version"] != float64(1) {
				t.Fatalf("created = %v, want origin user, a UUID id and version 1", fire)
			}
			england := mustString(t, mustDo(t, server, http.MethodPost, "/api/v1/historical-events",
				`{"name":"Leeds flood","start_year":1866,"category":"disaster","countries":["England"]}`, http.StatusCreated), "id")
			mustDo(t, server, http.MethodPost, "/api/v1/historical-events", `{"name":"x","start_year":1889,"category":"flood"}`, http.StatusBadRequest)

			updated := mustDo(t, server, http.MethodPut, "/api/v1/historical-events/"+fireID,
				`{"version":1,"name":"Baxter's mill fire","end_year":1890}`, http.StatusOK)
			if updated["name"] != "Baxter's mill fire" || updated["end_year"] != float64(1890) || updated["version"] != float64(2) {
				t.Fatalf("updated = %v", updated)
			}
			mustDo(t, server, http.MethodPut, "/api/v1/historical-events/"+fireID, `{"version":1,"name":"stale"}`, http.StatusConflict)

			// Listed beside the bundled set, in its shape.
			listed := mustDo(t, server, http.MethodGet, "/api/v1/historical-events?from=1889&to=1889", "", http.StatusOK)
			if ids := itemIDs(t, listed); !slices.Contains(ids, fireID) || !slices.Contains(ids, flu1889) || slices.Contains(ids, england) {
				t.Errorf("listed 1889 = %v, want the mill fire and the 1889 flu, not the Leeds flood", ids)
			}

			// Matched by time and country.
			personEvents := func() []string {
				t.Helper()
				return itemIDs(t, mustDo(t, server, http.MethodGet, "/api/v1/persons/"+person+"/historical-events", "", http.StatusOK))
			}
			if ids := personEvents(); !slices.Contains(ids, fireID) || !slices.Contains(ids, flu1889) || slices.Contains(ids, england) {
				t.Errorf("person's events = %v, want the mill fire and the 1889 flu, not the Leeds flood", ids)
			}

			// A bundled event hidden is left off the timeline, listed as hidden.
			mustDo(t, server, http.MethodPut, "/api/v1/historical-events/bundled/"+flu1889+"/hidden", "", http.StatusNoContent)
			mustDo(t, server, http.MethodPut, "/api/v1/historical-events/bundled/wikidata:Q1/hidden", "", http.StatusNotFound)
			if ids := personEvents(); slices.Contains(ids, flu1889) {
				t.Errorf("person's events = %v, want the hidden flu left off", ids)
			}
			list := responseItems(t, mustDo(t, server, http.MethodGet, "/api/v1/historical-events?from=1889&to=1889", "", http.StatusOK))
			if i := slices.IndexFunc(list, func(e map[string]any) bool { return e["id"] == flu1889 }); i < 0 || list[i]["hidden"] != true {
				t.Errorf("listed 1889 = %v, want the flu marked hidden", list)
			}

			// Every change is in the history, each entity named as it is now.
			history := responseItems(t, mustDo(t, server, http.MethodGet, "/api/v1/history?entity_type=historical_event", "", http.StatusOK))
			var seen []string
			for _, e := range history {
				seen = append(seen, fmt.Sprintf("%s %s", e["action"], e["entity_name"]))
			}
			for _, want := range []string{"created Baxter's mill fire", "updated Baxter's mill fire", "created Leeds flood", "updated 1889–1892 flu pandemic"} {
				if !slices.Contains(seen, want) {
					t.Errorf("history = %v, want %q", seen, want)
				}
			}

			// Rolled back to the event as entered.
			points := mustDo(t, server, http.MethodGet, "/api/v1/historical-events/"+fireID+"/restore-points", "", http.StatusOK)
			if points["total"] != float64(2) {
				t.Errorf("restore points = %v, want 2", points)
			}
			mustDo(t, server, http.MethodPost, "/api/v1/historical-events/"+fireID+"/rollback", `{"target_version":1}`, http.StatusOK)

			// Exported with the tree.
			export := mustDo(t, server, http.MethodGet, "/api/v1/export/tree", "", http.StatusOK)
			exported, _ := export["historical_events"].([]any)
			hidden, _ := export["hidden_historical_events"].([]any)
			if len(exported) != 2 || !slices.Contains(hidden, any(flu1889)) {
				t.Errorf("export = %v events, hidden %v; want 2 and the flu", exported, hidden)
			}

			mustDo(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/historical-events/%s?version=1", england), "", http.StatusNoContent)

			// The log carries all of it.
			rebuilt := backend.setup(t)
			replayLog(t, ctx, st.events, rebuilt.read)
			server = newServer(t, rebuilt)
			list = responseItems(t, mustDo(t, server, http.MethodGet, "/api/v1/historical-events", "", http.StatusOK))
			var users []map[string]any
			for _, e := range list {
				if e["origin"] == "user" {
					users = append(users, e)
				}
			}
			if len(users) != 1 || users[0]["id"] != fireID || users[0]["name"] != "Mill fire" || users[0]["end_year"] != nil ||
				fmt.Sprint(users[0]["citations"]) != "[Dundee Courier, 3 Mar 1889]" {
				t.Errorf("rebuilt user events = %v, want the mill fire as entered", users)
			}
			if ids := personEvents(); slices.Contains(ids, flu1889) || !slices.Contains(ids, fireID) {
				t.Errorf("rebuilt person's events = %v, want the mill fire and not the hidden flu", ids)
			}
		})
	}
}

// responseItems returns a list response's items.
func responseItems(t *testing.T, resp map[string]any) []map[string]any {
	t.Helper()
	raw, ok := resp["items"].([]any)
	if !ok {
		t.Fatalf("response has no items: %v", resp)
	}
	out := make([]map[string]any, len(raw))
	for i, item := range raw {
		out[i], _ = item.(map[string]any)
	}
	return out
}
