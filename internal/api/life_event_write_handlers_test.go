package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
)

// decodeLifeEvent decodes a response in the LifeEvent schema (#1620).
func decodeLifeEvent(t *testing.T, rec *httptest.ResponseRecorder) api.LifeEvent {
	t.Helper()
	var e api.LifeEvent
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return e
}

// sendStatus sends a request and fails the test unless it answers want.
func sendStatus(t *testing.T, server *api.Server, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	rec := send(server, method, path, body)
	if rec.Code != want {
		t.Fatalf("%s %s = %d %s, want %d", method, path, rec.Code, rec.Body, want)
	}
	return rec
}

// The life event write endpoints (#1360).
func TestLifeEventWrites(t *testing.T) {
	server := setupTestServer()
	personID := createPerson(t, server, "John", "Doe")
	familyID := createFamily(t, server, personID, createPerson(t, server, "Jane", "Doe"))
	personPath := "/api/v1/persons/" + personID + "/life-events"
	familyPath := "/api/v1/families/" + familyID + "/life-events"

	t.Run("create returns 201 with the event", func(t *testing.T) {
		rec := sendStatus(t, server, http.MethodPost, personPath, `{"fact_type":"person_generic_event","type_detail":"Migration",
			"date":"about 1850","place":"Boston","place_latitude":"N42.3601","place_longitude":"W71.0589",
			"description":"Moved west","cause":"Gold","age":"30y","notes":"From a letter"}`, http.StatusCreated)
		e := decodeLifeEvent(t, rec)
		if e.OwnerType != "person" || e.OwnerId.String() != personID || e.FactType != api.FactTypePersonGenericEvent || e.Version != 1 {
			t.Errorf("owner/fact/version = %v %v %v %v", e.OwnerType, e.OwnerId, e.FactType, e.Version)
		}
		if e.Date == nil || e.Date.Raw == nil || *e.Date.Raw != "ABT 1850" {
			t.Errorf("date = %+v, want raw ABT 1850", e.Date)
		}
		for name, got := range map[string]*string{"type_detail": e.TypeDetail, "place": e.Place, "place_latitude": e.PlaceLatitude,
			"place_longitude": e.PlaceLongitude, "description": e.Description, "cause": e.Cause, "age": e.Age, "notes": e.Notes} {
			if got == nil || *got == "" {
				t.Errorf("%s missing from %s", name, rec.Body)
			}
		}
		if e.PlaceResolved == nil {
			t.Errorf("place_resolved missing from %s", rec.Body)
		}

		rec = sendStatus(t, server, http.MethodPost, familyPath, `{"fact_type":"family_engagement","date":"1880"}`, http.StatusCreated)
		if e := decodeLifeEvent(t, rec); e.OwnerType != "family" || e.OwnerId.String() != familyID {
			t.Errorf("family event owner = %v %v", e.OwnerType, e.OwnerId)
		}
	})

	t.Run("create refusals", func(t *testing.T) {
		unknown := uuid.NewString()
		for _, tc := range []struct {
			name, path, body string
			status           int
		}{
			{"unknown person", "/api/v1/persons/" + unknown + "/life-events", `{"fact_type":"person_burial"}`, http.StatusNotFound},
			{"unknown family", "/api/v1/families/" + unknown + "/life-events", `{"fact_type":"family_engagement"}`, http.StatusNotFound},
			{"record fact", personPath, `{"fact_type":"person_birth"}`, http.StatusBadRequest},
			{"family type on a person", personPath, `{"fact_type":"family_engagement"}`, http.StatusBadRequest},
			{"person type on a family", familyPath, `{"fact_type":"person_burial"}`, http.StatusBadRequest},
			{"marriage on a family", familyPath, `{"fact_type":"family_marriage"}`, http.StatusBadRequest},
			{"one coordinate", personPath, `{"fact_type":"person_burial","place":"Boston","place_latitude":"N42"}`, http.StatusBadRequest},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sendStatus(t, server, http.MethodPost, tc.path, tc.body, tc.status)
			})
		}
	})

	t.Run("update", func(t *testing.T) {
		created := decodeLifeEvent(t, sendStatus(t, server, http.MethodPost, personPath, `{"fact_type":"person_residence","place":"Cambridge","notes":"n"}`, http.StatusCreated))
		path := "/api/v1/life-events/" + created.Id.String()

		rec := sendStatus(t, server, http.MethodPut, path, fmt.Sprintf(`{"version":%d,"date":"about 1850","type_detail":"Lodger","notes":null}`, created.Version), http.StatusOK)
		updated := decodeLifeEvent(t, rec)
		if updated.Date == nil || *updated.Date.Raw != "ABT 1850" || updated.TypeDetail == nil || *updated.TypeDetail != "Lodger" ||
			updated.Notes != nil || updated.Version != created.Version+1 {
			t.Errorf("updated = %s", rec.Body)
		}

		sendStatus(t, server, http.MethodPut, path, fmt.Sprintf(`{"version":%d,"age":"1"}`, created.Version), http.StatusConflict)
		sendStatus(t, server, http.MethodPut, "/api/v1/life-events/"+uuid.NewString(), `{"version":1}`, http.StatusNotFound)
	})

	t.Run("delete", func(t *testing.T) {
		created := decodeLifeEvent(t, sendStatus(t, server, http.MethodPost, personPath, `{"fact_type":"person_burial"}`, http.StatusCreated))
		path := "/api/v1/life-events/" + created.Id.String()
		sendStatus(t, server, http.MethodDelete, path+"?version=9", "", http.StatusConflict)
		sendStatus(t, server, http.MethodDelete, fmt.Sprintf("%s?version=%d", path, created.Version), "", http.StatusNoContent)
		sendStatus(t, server, http.MethodDelete, path+"?version=1", "", http.StatusNotFound)
	})

	t.Run("delete of a cited event is refused", func(t *testing.T) {
		created := decodeLifeEvent(t, sendStatus(t, server, http.MethodPost, personPath, `{"fact_type":"person_burial"}`, http.StatusCreated))
		sourceID := createSource(t, server, "Register")
		citation := decodeBody(t, sendStatus(t, server, http.MethodPost, "/api/v1/citations", fmt.Sprintf(`{"source_id":%q,"fact_type":"person_burial","fact_owner_id":%q,"fact_id":%q}`,
			sourceID, personID, created.Id), http.StatusCreated))
		rec := sendStatus(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/life-events/%s?version=%d", created.Id, created.Version), "", http.StatusConflict)
		body := decodeBody(t, rec)
		if body["code"] != api.CodeConflict {
			t.Errorf("code = %v, want %s", body["code"], api.CodeConflict)
		}
		// The refusal points to the citation that blocks it (#1949).
		if msg, _ := body["message"].(string); !strings.Contains(msg, `"Register"`) {
			t.Errorf("message = %q, want it to name the source", msg)
		}
		details, _ := body["details"].(map[string]any)
		if details["citation_id"] != citation["id"] || details["source_id"] != sourceID {
			t.Errorf("details = %v, want citation_id %v and source_id %s", details, citation["id"], sourceID)
		}
	})

	t.Run("delete of an analyzed event is refused", func(t *testing.T) {
		created := decodeLifeEvent(t, sendStatus(t, server, http.MethodPost, personPath, `{"fact_type":"person_burial"}`, http.StatusCreated))
		sendStatus(t, server, http.MethodPost, "/api/v1/evidence-analyses", fmt.Sprintf(`{"fact_type":"person_burial","subject_id":%q,"fact_id":%q,"conclusion":"Buried 1880"}`,
			personID, created.Id), http.StatusCreated)
		rec := sendStatus(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/life-events/%s?version=%d", created.Id, created.Version), "", http.StatusConflict)
		if body := decodeBody(t, rec); body["code"] != api.CodeConflict {
			t.Errorf("code = %v, want %s", body["code"], api.CodeConflict)
		}
	})
}

// A life event's date is entered as a person's is: plain English is stored in
// GEDCOM form, and a date that does not exist is rejected with the same
// details a person's birth date gets, on create and on update (#1360).
func TestLifeEventWrites_DateInput(t *testing.T) {
	server := setupTestServer()
	personID := createPerson(t, server, "John", "Doe")
	personPath := "/api/v1/persons/" + personID + "/life-events"

	birth := decodeBody(t, sendStatus(t, server, http.MethodPost, "/api/v1/persons", `{"given_name":"Jane","birth_date":"31 FEB 1900"}`, http.StatusBadRequest))
	birthDetails, _ := birth["details"].(map[string]any)
	if birthDetails["field"] != "birth_date" {
		t.Fatalf("birth details = %v", birthDetails)
	}

	created := decodeLifeEvent(t, sendStatus(t, server, http.MethodPost, personPath, `{"fact_type":"person_burial","date":"about 1850"}`, http.StatusCreated))
	update := fmt.Sprintf(`{"version":%d,"date":"31 FEB 1900"}`, created.Version)
	for _, tc := range []struct{ name, method, path, body string }{
		{"create", http.MethodPost, personPath, `{"fact_type":"person_burial","date":"31 FEB 1900"}`},
		{"update", http.MethodPut, "/api/v1/life-events/" + created.Id.String(), update},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := decodeBody(t, sendStatus(t, server, tc.method, tc.path, tc.body, http.StatusBadRequest))
			details, _ := body["details"].(map[string]any)
			if details["field"] != "date" || details["unreadable"] != birthDetails["unreadable"] || body["code"] != birth["code"] {
				t.Errorf("code/details = %v/%v, want %v and birth's details %v for field date", body["code"], details, birth["code"], birthDetails)
			}
		})
	}

	rec := sendStatus(t, server, http.MethodPut, "/api/v1/life-events/"+created.Id.String(),
		fmt.Sprintf(`{"version":%d,"date":"about 1851"}`, created.Version), http.StatusOK)
	if e := decodeLifeEvent(t, rec); *e.Date.Raw != "ABT 1851" {
		t.Errorf("updated date = %v, want ABT 1851", *e.Date.Raw)
	}
}
