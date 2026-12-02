package integration_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// Life events created, updated and deleted through the API (issue #1360).
//
// The update changes type_detail, the coordinates and notes, the change keys
// the projector learned for this issue, so the replay proves they are carried
// by the log: the rebuilt list and the GEDCOM export show the surviving event
// with its new values and not the deleted one.
func TestAPI_LifeEventWrites_SurviveReplay(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			server := newServer(t, st)
			john := createPerson(t, server, "John", "Writer")
			family := createFamily(t, server, john, createPerson(t, server, "Mary", "Writer"))
			personPath := "/api/v1/persons/" + john + "/life-events"
			familyPath := "/api/v1/families/" + family + "/life-events"

			kept := mustDo(t, server, http.MethodPost, personPath, `{"fact_type":"person_generic_event","type_detail":"Journey",
				"date":"about 1849","place":"Boston","place_latitude":"N42.36","place_longitude":"W71.06","notes":"First note"}`, http.StatusCreated)
			gone := mustDo(t, server, http.MethodPost, personPath, `{"fact_type":"person_burial","place":"Old Churchyard"}`, http.StatusCreated)
			engaged := mustDo(t, server, http.MethodPost, familyPath, `{"fact_type":"family_engagement","date":"1880","place":"Salem"}`, http.StatusCreated)

			mustDo(t, server, http.MethodPut, "/api/v1/life-events/"+mustString(t, kept, "id"), fmt.Sprintf(
				`{"version":%v,"type_detail":"Migration","place_latitude":"N39.74","place_longitude":"W104.99","notes":"Second note"}`,
				kept["version"]), http.StatusOK)
			mustDo(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/life-events/%s?version=%v", mustString(t, gone, "id"), gone["version"]), "", http.StatusNoContent)

			rebuilt := backend.setup(t)
			replayLog(t, ctx, st.events, rebuilt.read)
			server = newServer(t, rebuilt)

			events := lifeEvents(t, server, personPath)
			assertFactTypes(t, events, "person_generic_event")
			e := events[0]
			if e["type_detail"] != "Migration" || e["notes"] != "Second note" || e["place"] != "Boston" ||
				e["place_latitude"] != "N39.74" || e["place_longitude"] != "W104.99" {
				t.Errorf("rebuilt event = %v", e)
			}
			if date, _ := e["date"].(map[string]any); date["raw"] != "ABT 1849" {
				t.Errorf("rebuilt date = %v, want ABT 1849", e["date"])
			}
			familyEvents := lifeEvents(t, server, familyPath)
			assertFactTypes(t, familyEvents, "family_engagement")
			if familyEvents[0]["id"] != engaged["id"] {
				t.Errorf("family event id = %v, want %v", familyEvents[0]["id"], engaged["id"])
			}

			rec := do(t, server, http.MethodGet, "/api/v1/gedcom/export", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("export: %d %s", rec.Code, rec.Body)
			}
			ged := rec.Body.String()
			for _, want := range []string{"1 EVEN\n", "2 TYPE Migration\n", "2 DATE ABT 1849\n", "4 LATI N39.74\n", "4 LONG W104.99\n", "Second note", "1 ENGA\n"} {
				if !strings.Contains(ged, want) {
					t.Errorf("export lacks %q:\n%s", want, ged)
				}
			}
			for _, unwanted := range []string{"1 BURI", "Old Churchyard", "Journey", "N42.36", "First note"} {
				if strings.Contains(ged, unwanted) {
					t.Errorf("export still has %q:\n%s", unwanted, ged)
				}
			}
		})
	}
}

// A life event created with ?branch= is listed on the branch and not on the
// mainline (issue #1360).
func TestAPI_LifeEventWrites_OnBranch(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			st := backend.setup(t)
			server := newServer(t, st)
			john := createPerson(t, server, "John", "Brancher")
			path := "/api/v1/persons/" + john + "/life-events"
			mustDo(t, server, http.MethodPost, path, `{"fact_type":"person_census","date":"1900"}`, http.StatusCreated)
			branch := createBranch(t, server, "emigration")

			created := mustDo(t, server, http.MethodPost, scoped(path, branch), `{"fact_type":"person_emigration","date":"1850"}`, http.StatusCreated)
			assertFactTypes(t, lifeEvents(t, server, scoped(path, branch)), "person_emigration", "person_census")
			assertFactTypes(t, lifeEvents(t, server, path), "person_census")

			id := mustString(t, created, "id")
			mustDo(t, server, http.MethodPut, "/api/v1/life-events/"+id, `{"version":1,"place":"Liverpool"}`, http.StatusNotFound)
			updated := mustDo(t, server, http.MethodPut, scoped("/api/v1/life-events/"+id, branch), `{"version":1,"place":"Liverpool"}`, http.StatusOK)
			if updated["place"] != "Liverpool" {
				t.Errorf("branch update = %v", updated)
			}
			mustDo(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/life-events/%s?version=%v&branch=%s", id, updated["version"], branch), "", http.StatusNoContent)
			assertFactTypes(t, lifeEvents(t, server, scoped(path, branch)), "person_census")
		})
	}
}
