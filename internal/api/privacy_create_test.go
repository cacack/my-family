package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
)

// A record created with private: true is private from its first moment
// (#1437): a viewer never sees it, with no update in between, and its
// *Created event carries the restriction.

// createdEvent returns the data of the first event of the record's stream.
func createdEvent(t *testing.T, f *authFixture, id string) (string, map[string]any) {
	t.Helper()
	events, err := f.events.ReadStream(context.Background(), uuid.MustParse(id))
	if err != nil || len(events) == 0 {
		t.Fatalf("ReadStream(%s) = %d events, %v", id, len(events), err)
	}
	var data map[string]any
	if err := json.Unmarshal(events[0].Data, &data); err != nil {
		t.Fatalf("decode event: %v", err)
	}
	return events[0].EventType, data
}

func TestPrivacyCreate_PrivateFromTheFirstRequest(t *testing.T) {
	f, cookies := rolesFixture(t)
	owner, viewer := cookies[repository.RoleOwner], cookies[repository.RoleViewer]
	create := func(path, body string) string {
		t.Helper()
		rec := f.do(t, request{method: http.MethodPost, path: path, body: body, cookie: owner})
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST %s: %d %s", path, rec.Code, rec.Body)
		}
		return decode[map[string]any](t, rec)["id"].(string)
	}
	upload := func(personID string, fields map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		req, err := createMultipartRequest("/api/v1/persons/"+personID+"/media", "file", "photo.jpg", createTestJPEGImage(), fields)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(owner)
		rec := httptest.NewRecorder()
		f.server.Echo().ServeHTTP(rec, req)
		return rec
	}

	dead := create("/api/v1/persons", `{"given_name":"Dora","surname":"Smith","birth_date":"1850","death_date":"1920"}`)
	source := create("/api/v1/sources", `{"source_type":"other","title":"Open source"}`)

	person := create("/api/v1/persons", `{"given_name":"Petra","surname":"Smith","birth_date":"1850","death_date":"1920","private":true}`)
	family := create("/api/v1/families", fmt.Sprintf(`{"partner1_id":%q,"private":true}`, dead))
	privateSource := create("/api/v1/sources", `{"source_type":"other","title":"Secret source","private":true}`)
	citation := create("/api/v1/citations", fmt.Sprintf(
		`{"source_id":%q,"fact_type":"person_birth","fact_owner_id":%q,"page":"p. 1","private":true}`, source, dead))
	note := create("/api/v1/notes", `{"text":"Secret note","private":true}`)
	rec := upload(dead, map[string]string{"title": "Secret photo", "media_type": "photo", "private": "true"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	media := decode[map[string]any](t, rec)["id"].(string)

	for _, tc := range []struct {
		name, id, path, list, event string
	}{
		{"person", person, "/api/v1/persons/" + person, "/api/v1/persons", "PersonCreated"},
		{"family", family, "/api/v1/families/" + family, "/api/v1/families", "FamilyCreated"},
		{"source", privateSource, "/api/v1/sources/" + privateSource, "/api/v1/sources", "SourceCreated"},
		{"citation", citation, "/api/v1/citations/" + citation, "/api/v1/sources/" + source + "/citations", "CitationCreated"},
		{"note", note, "/api/v1/notes/" + note, "/api/v1/notes", "NoteCreated"},
		{"media", media, "/api/v1/media/" + media, "/api/v1/persons/" + dead + "/media", "MediaCreated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rec := f.do(t, request{method: http.MethodGet, path: tc.path, cookie: viewer}); rec.Code != http.StatusNotFound {
				t.Errorf("viewer GET %s = %d, want 404. Body: %s", tc.path, rec.Code, rec.Body)
			}
			rec := f.do(t, request{method: http.MethodGet, path: tc.list, cookie: viewer})
			if rec.Code != http.StatusOK {
				t.Fatalf("viewer GET %s = %d %s", tc.list, rec.Code, rec.Body)
			}
			if strings.Contains(rec.Body.String(), tc.id) {
				t.Errorf("viewer list %s shows the private record: %s", tc.list, rec.Body)
			}
			if rec := f.do(t, request{method: http.MethodGet, path: tc.path, cookie: owner}); rec.Code != http.StatusOK ||
				decode[map[string]any](t, rec)["private"] != true {
				t.Errorf("owner GET %s = %d %s, want 200 and private", tc.path, rec.Code, rec.Body)
			}
			eventType, data := createdEvent(t, f, tc.id)
			if eventType != tc.event || data["restriction"] != "confidential" {
				t.Errorf("first event = %s restriction %v, want %s restriction confidential", eventType, data["restriction"], tc.event)
			}
		})
	}

	// Left out, the mark is not set.
	_, data := createdEvent(t, f, source)
	if _, ok := data["restriction"]; ok {
		t.Errorf("source created without private has restriction %v", data["restriction"])
	}

	// A media upload's private part must be true or false; an empty one is a
	// form's unchecked box and leaves the item unmarked.
	for _, value := range []string{"maybe", "1", "TRUE"} {
		if rec := upload(dead, map[string]string{"title": "Photo", "private": value}); rec.Code != http.StatusBadRequest {
			t.Errorf("upload with private=%s: %d, want 400. Body: %s", value, rec.Code, rec.Body)
		}
	}
	rec = upload(dead, map[string]string{"title": "Unchecked", "media_type": "photo", "private": ""})
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload with an empty private part: %d %s", rec.Code, rec.Body)
	}
	unchecked := decode[map[string]any](t, rec)
	if _, ok := unchecked["private"]; ok && unchecked["private"] != false {
		t.Errorf("upload with an empty private part = %v, want it unmarked", unchecked["private"])
	}
}

func TestPrivacyCreate_LivingOverride(t *testing.T) {
	f, cookies := rolesFixture(t)
	owner := cookies[repository.RoleOwner]

	rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/persons", cookie: owner,
		body: `{"given_name":"Old","surname":"Smith","birth_date":"1850","living_override":"living"}`})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	resp := decode[map[string]any](t, rec)
	if resp["living"] != true || resp["living_override"] != "living" {
		t.Errorf("created person living = %v, override = %v; want true, living", resp["living"], resp["living_override"])
	}
	id := resp["id"].(string)
	if _, data := createdEvent(t, f, id); data["living_override"] != "living" {
		t.Errorf("PersonCreated living_override = %v, want living", data["living_override"])
	}

	// An unknown override is refused as an update refuses it, and creates
	// nothing.
	update := f.do(t, request{method: http.MethodPut, path: "/api/v1/persons/" + id, cookie: owner,
		body: fmt.Sprintf(`{"living_override":"undead","version":%v}`, resp["version"])})
	before, err := f.events.ReadAll(context.Background(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	create := f.do(t, request{method: http.MethodPost, path: "/api/v1/persons", cookie: owner,
		body: `{"given_name":"Bad","surname":"Smith","living_override":"undead"}`})
	if create.Code != http.StatusBadRequest || update.Code != http.StatusBadRequest {
		t.Fatalf("unknown living_override: create %d, update %d; want 400. Bodies: %s %s", create.Code, update.Code, create.Body, update.Body)
	}
	if got, want := decode[map[string]any](t, create)["code"], decode[map[string]any](t, update)["code"]; got != want {
		t.Errorf("create error code = %v, update's = %v", got, want)
	}
	after, err := f.events.ReadAll(context.Background(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Errorf("a refused create appended %d events", len(after)-len(before))
	}
}
