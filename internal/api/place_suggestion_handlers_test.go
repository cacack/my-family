package api_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/repository"
)

// TestPlaces_Suggestions drives listPlaceSuggestions, aliasPlace and
// dismissPlaceSuggestion end to end on every store (#1741): pairs of places
// whose keys differ only in accents or inner spaces are listed with their
// reasons, most records first, and `Boston, MA` is never paired with
// `Boston, ME`. Accepting a pair is one PlaceAliased through aliasPlace, and
// the pair is gone; a dismissed pair is gone for good, and dismissing it again
// changes nothing.
func TestPlaces_Suggestions(t *testing.T) {
	forEachAPIBackend(t, func(t *testing.T, server *api.Server) {
		for i, place := range []string{"Köln, Germany", "Koln, Germany", "New  York, NY", "New York, NY", "New York, NY", "Boston, MA", "Boston, ME"} {
			body := fmt.Sprintf(`{"given_name":"P%d","surname":"Lee","birth_place":%q}`, i, place)
			if rec := do(t, server, http.MethodPost, "/api/v1/persons", body); rec.Code != http.StatusCreated {
				t.Fatalf("createPerson %s: %d %s", place, rec.Code, rec.Body)
			}
		}
		suggestions := func() []map[string]any {
			t.Helper()
			rec := do(t, server, http.MethodGet, "/api/v1/places/suggestions", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("listPlaceSuggestions: %d %s", rec.Code, rec.Body)
			}
			body := decodeJSON(t, rec)
			var items []map[string]any
			for _, item := range body["items"].([]any) {
				items = append(items, item.(map[string]any))
			}
			if body["total"] != float64(len(items)) {
				t.Errorf("total = %v, want %d", body["total"], len(items))
			}
			return items
		}
		describe := func(items []map[string]any) []string {
			var out []string
			for _, s := range items {
				var reasons []string
				for _, r := range s["reasons"].([]any) {
					reasons = append(reasons, r.(string))
				}
				out = append(out, fmt.Sprintf("%v -> %v (%v, %s)", s["place"].(map[string]any)["name"],
					s["target"].(map[string]any)["name"], s["count"], strings.Join(reasons, "+")))
			}
			return out
		}

		items := suggestions()
		want := []string{
			"New  York, NY -> New York, NY (3, spaces)",
			"Köln, Germany -> Koln, Germany (2, accents)",
		}
		if got := describe(items); !slices.Equal(got, want) {
			t.Fatalf("suggestions = %q, want %q", got, want)
		}

		// Accept the first: one PlaceAliased through aliasPlace, with the
		// version the suggestion gives.
		place, target := items[0]["place"].(map[string]any), items[0]["target"].(map[string]any)
		if rec := do(t, server, http.MethodPut, "/api/v1/places/"+place["id"].(string)+"/alias",
			fmt.Sprintf(`{"version":%v,"target_id":%q}`, place["version"], target["id"])); rec.Code != http.StatusOK {
			t.Fatalf("aliasPlace: %d %s", rec.Code, rec.Body)
		}
		var entries []string
		for _, item := range decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/history?entity_type=place&limit=100", ""))["items"].([]any) {
			e := item.(map[string]any)
			for field := range e["changes"].(map[string]any) {
				entries = append(entries, fmt.Sprintf("%v %v", e["entity_name"], field))
			}
		}
		if want := []string{"New  York, NY alias_of"}; !slices.Equal(entries, want) {
			t.Errorf("place history after the accept = %q, want %q", entries, want)
		}
		if got := describe(suggestions()); !slices.Equal(got, want[1:]) {
			t.Errorf("suggestions after the accept = %q, want %q", got, want[1:])
		}

		// Dismiss the second, then again in the other order: it is gone.
		koln, kolnAccent := repository.PlaceID("koln,germany").String(), repository.PlaceID("köln,germany").String()
		for _, ids := range [][2]string{{kolnAccent, koln}, {koln, kolnAccent}} {
			if rec := do(t, server, http.MethodPost, "/api/v1/places/"+ids[0]+"/dismissals", `{"other_id":"`+ids[1]+`"}`); rec.Code != http.StatusNoContent {
				t.Fatalf("dismissPlaceSuggestion: %d %s", rec.Code, rec.Body)
			}
		}
		if got := suggestions(); len(got) != 0 {
			t.Errorf("suggestions after the dismissal = %v, want none", describe(got))
		}
		place = decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/places/"+kolnAccent, ""))
		if place["version"] != float64(1) {
			t.Errorf("Köln's version after one dismissal = %v, want 1", place["version"])
		}
		var dismissed []string
		for _, item := range decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/history?entity_type=place&limit=100", ""))["items"].([]any) {
			if c, ok := item.(map[string]any)["changes"].(map[string]any)["not_same_as"].(map[string]any); ok {
				dismissed = append(dismissed, fmt.Sprintf("%v not %v", item.(map[string]any)["entity_name"], c["new_value"]))
			}
		}
		if want := []string{"Köln, Germany not Koln, Germany"}; !slices.Equal(dismissed, want) {
			t.Errorf("dismissal history = %q, want %q", dismissed, want)
		}

		for name, tc := range map[string]struct {
			path, body string
			want       int
		}{
			"the place itself": {"/api/v1/places/" + koln + "/dismissals", `{"other_id":"` + koln + `"}`, http.StatusBadRequest},
			"unknown other":    {"/api/v1/places/" + koln + "/dismissals", `{"other_id":"` + repository.PlaceID("nowhere").String() + `"}`, http.StatusBadRequest},
			"unknown place":    {"/api/v1/places/" + repository.PlaceID("nowhere").String() + "/dismissals", `{"other_id":"` + koln + `"}`, http.StatusNotFound},
		} {
			if rec := do(t, server, http.MethodPost, tc.path, tc.body); rec.Code != tc.want {
				t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body, tc.want)
			}
		}
	})
}
