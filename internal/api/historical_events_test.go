package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// noNetwork fails any outbound request made through the default transport.
type noNetwork struct{ t *testing.T }

func (n noNetwork) RoundTrip(r *http.Request) (*http.Response, error) {
	n.t.Errorf("unexpected outbound request to %s", r.URL)
	return nil, errors.New("no network in this test")
}

func historicalServer(t *testing.T) (*api.Server, *memory.ReadModelStore) {
	t.Helper()
	saved := http.DefaultTransport
	http.DefaultTransport = noNetwork{t}
	t.Cleanup(func() { http.DefaultTransport = saved })
	events := memory.NewEventStore()
	read := memory.NewReadModelStore()
	server := api.NewServer(&config.Config{AuthMode: config.AuthModeOpen, Port: 8080, LogFormat: "text"},
		events, read, memory.NewSnapshotStore(events), nil, api.WithBranchStore(memory.NewBranchStore()))
	return server, read
}

// GET /historical-events (#1032): the bundled events overlapping a span,
// with no network access.
func TestListHistoricalEvents(t *testing.T) {
	server, _ := historicalServer(t)

	rec := send(server, http.MethodGet, "/api/v1/historical-events?from=1865&to=1865", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rec.Code, rec.Body)
	}
	var body api.HistoricalEventList
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(body.Items, func(e api.HistoricalEvent) bool { return e.Id == "wikidata:Q8676" })
	if i < 0 || body.Total != len(body.Items) {
		t.Fatalf("GET = %s, want the American Civil War", rec.Body)
	}
	want := api.HistoricalEvent{Id: "wikidata:Q8676", Origin: api.HistoricalEventOriginBundled, Name: "American Civil War",
		StartYear: 1861, Category: api.HistoricalEventCategory("war")}
	got := body.Items[i]
	if got.EndYear == nil || *got.EndYear != 1865 {
		t.Errorf("end_year = %v, want 1865", got.EndYear)
	}
	if got.SourceUrl == nil || *got.SourceUrl != "https://www.wikidata.org/wiki/Q8676" {
		t.Errorf("source_url = %v, want the Wikidata item", got.SourceUrl)
	}
	if got.Countries == nil || !slices.Equal(*got.Countries, []string{"United States of America", "Confederate States of America"}) {
		t.Errorf("countries = %v, want the readable names of the Union and the Confederacy", got.Countries)
	}
	got.EndYear, got.SourceUrl, got.Countries = nil, nil, nil
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}

	// A worldwide event lists no countries (#2102).
	if pandemic := historicalEvent(t, send(server, http.MethodGet, "/api/v1/historical-events?from=1918&to=1918", ""), "wikidata:Q178275"); pandemic.Countries != nil {
		t.Errorf("worldwide countries = %v, want none", *pandemic.Countries)
	}

	// A bound left out leaves that side open.
	for path, wantCivilWar := range map[string]bool{
		"/api/v1/historical-events":           true,
		"/api/v1/historical-events?from=1866": false,
		"/api/v1/historical-events?to=1860":   false,
	} {
		rec := send(server, http.MethodGet, path, "")
		var open api.HistoricalEventList
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &open) != nil {
			t.Fatalf("GET %s = %d: %s", path, rec.Code, rec.Body)
		}
		has := slices.ContainsFunc(open.Items, func(e api.HistoricalEvent) bool { return e.Id == "wikidata:Q8676" })
		if has != wantCivilWar {
			t.Errorf("GET %s lists the American Civil War = %v, want %v", path, has, wantCivilWar)
		}
	}

	for _, path := range []string{
		"/api/v1/historical-events?from=1900&to=1899",
		"/api/v1/historical-events?from=x&to=1900",
	} {
		if rec := send(server, http.MethodGet, path, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400: %s", path, rec.Code, rec.Body)
		}
	}
}

// GET /persons/{id}/historical-events (#1032): the events of the person's
// lifetime and countries, or why there are none.
func TestGetPersonHistoricalEvents(t *testing.T) {
	ctx := context.Background()
	server, read := historicalServer(t)
	person := func(birth, death, place string) uuid.UUID {
		p := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Mary", BirthDateRaw: birth, BirthPlace: place,
			DeathDateRaw: death, Version: 1, UpdatedAt: time.Now()}
		if err := read.SavePerson(ctx, domain.MainBranchID, p); err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	get := func(id string) (int, api.PersonHistoricalEvents) {
		rec := send(server, http.MethodGet, "/api/v1/persons/"+id+"/historical-events", "")
		var body api.PersonHistoricalEvents
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
		}
		return rec.Code, body
	}

	code, body := get(person("1855", "1895", "Columbus, Ohio, USA").String())
	if code != http.StatusOK || body.Lifetime == nil || *body.Lifetime != (api.HistoricalLifetime{FromYear: 1855, ToYear: 1895}) || body.NoLifetimeReason != nil {
		t.Fatalf("GET = %d %+v, want the lifetime 1855–1895", code, body)
	}
	ids := make([]string, len(body.Items))
	for i, e := range body.Items {
		ids[i] = e.Id
	}
	if !slices.Contains(ids, "wikidata:Q8676") || slices.Contains(ids, "wikidata:Q46083") || body.Total != len(ids) {
		t.Errorf("events = %v, want the American Civil War and not the Franco-Prussian War", ids)
	}

	code, body = get(person("", "1895", "USA").String())
	if code != http.StatusOK || body.Lifetime != nil || body.NoLifetimeReason == nil ||
		*body.NoLifetimeReason != api.PersonHistoricalEventsNoLifetimeReasonNoBirthYear || body.Items == nil || len(body.Items) != 0 {
		t.Errorf("no birth: GET = %d %+v, want no_birth_year and no items", code, body)
	}

	// Each event says where it applied (#2102): a country-scoped one by
	// its countries' readable names, a worldwide one by none.
	rec := send(server, http.MethodGet, "/api/v1/persons/"+person("1855", "1925", "Columbus, Ohio, USA").String()+"/historical-events", "")
	if civilWar := historicalEvent(t, rec, "wikidata:Q8676"); civilWar.Countries == nil || !slices.Equal(*civilWar.Countries, []string{"United States of America", "Confederate States of America"}) {
		t.Errorf("country-scoped countries = %v, want the Union and the Confederacy", civilWar.Countries)
	}
	if pandemic := historicalEvent(t, rec, "wikidata:Q178275"); pandemic.Countries != nil {
		t.Errorf("worldwide countries = %v, want none", *pandemic.Countries)
	}

	if code, _ := get(uuid.NewString()); code != http.StatusNotFound {
		t.Errorf("unknown person: GET = %d, want 404", code)
	}
	id := person("1855", "", "USA").String()
	if rec := send(server, http.MethodGet, "/api/v1/persons/"+id+"/historical-events?branch="+uuid.NewString(), ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown branch: GET = %d, want 404", rec.Code)
	}
}

// historicalEvent returns the event with id in rec, a 200 list of events,
// failing the test if it is not there.
func historicalEvent(t *testing.T, rec *httptest.ResponseRecorder, id string) api.HistoricalEvent {
	t.Helper()
	var body struct{ Items []api.HistoricalEvent }
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("GET = %d, want a list of events: %s", rec.Code, rec.Body)
	}
	i := slices.IndexFunc(body.Items, func(e api.HistoricalEvent) bool { return e.Id == id })
	if i < 0 {
		t.Fatalf("events lack %s", id)
	}
	return body.Items[i]
}

// The write endpoints of user-entered historical events refuse what they
// cannot do (#1893).
func TestHistoricalEventWrites_Refusals(t *testing.T) {
	server, _ := historicalServer(t)
	unknown := "/api/v1/historical-events/" + uuid.NewString()
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPost, "/api/v1/historical-events", `{"name":"Fire","start_year":1889,"end_year":1880,"category":"disaster"}`, http.StatusBadRequest},
		// A year no store's integer column holds is refused before it is appended.
		{http.MethodPost, "/api/v1/historical-events", `{"name":"Fire","start_year":2147483648,"category":"disaster"}`, http.StatusBadRequest},
		{http.MethodPut, unknown, `{"version":1,"name":"Fire"}`, http.StatusNotFound},
		{http.MethodDelete, unknown + "?version=1", "", http.StatusNotFound},
		{http.MethodGet, unknown + "/restore-points", "", http.StatusNotFound},
		{http.MethodPost, unknown + "/rollback", `{"target_version":1}`, http.StatusNotFound},
		{http.MethodPut, "/api/v1/historical-events/bundled/wikidata:Q1/hidden", "", http.StatusNotFound},
		{http.MethodDelete, "/api/v1/historical-events/bundled/wikidata:Q1/hidden", "", http.StatusNotFound},
		{http.MethodDelete, "/api/v1/historical-events/bundled/wikidata:Q8676/hidden", "", http.StatusNoContent},
		// The web client escapes the id's colon.
		{http.MethodPut, "/api/v1/historical-events/bundled/wikidata%3AQ8676/hidden", "", http.StatusNoContent},
	} {
		if rec := send(server, tc.method, tc.path, tc.body); rec.Code != tc.want {
			t.Errorf("%s %s = %d, want %d: %s", tc.method, tc.path, rec.Code, tc.want, rec.Body)
		}
	}

	rec := send(server, http.MethodPost, "/api/v1/historical-events", `{"name":"Fire","start_year":1889,"category":"disaster"}`)
	var created api.HistoricalEvent
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &created) != nil {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body)
	}
	path := "/api/v1/historical-events/" + created.Id

	// Another record's stream, such as a person's, has no historical-event
	// restore points, though they are read by stream ID.
	rec = send(server, http.MethodPost, "/api/v1/persons", `{"given_name":"Ann","surname":"Test"}`)
	var person api.Person
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &person) != nil {
		t.Fatalf("POST person = %d: %s", rec.Code, rec.Body)
	}
	if rec := send(server, http.MethodGet, "/api/v1/historical-events/"+person.Id.String()+"/restore-points", ""); rec.Code != http.StatusNotFound {
		t.Errorf("a person's restore points through historical events = %d, want 404: %s", rec.Code, rec.Body)
	}
	if rec := send(server, http.MethodGet, path+"/restore-points", ""); rec.Code != http.StatusOK {
		t.Errorf("restore points = %d, want 200: %s", rec.Code, rec.Body)
	}

	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPut, path, `{"version":1,"end_year":1800}`, http.StatusBadRequest},
		{http.MethodPut, path, `{"version":9,"name":"Mill fire"}`, http.StatusConflict},
		{http.MethodPut, path, `{"version":1,"category":"law"}`, http.StatusOK},
		{http.MethodPost, path + "/rollback", `{"target_version":5}`, http.StatusBadRequest},
		{http.MethodDelete, path + "?version=1", "", http.StatusConflict},
		{http.MethodDelete, path + "?version=2", "", http.StatusNoContent},
		{http.MethodPost, path + "/rollback", `{"target_version":1}`, http.StatusConflict},
	} {
		if rec := send(server, tc.method, tc.path, tc.body); rec.Code != tc.want {
			t.Errorf("%s %s %s = %d, want %d: %s", tc.method, tc.path, tc.body, rec.Code, tc.want, rec.Body)
		}
	}
}

// An event none of the specific categories fits is entered as "other"
// (#2101); a category not in the list is refused.
func TestCreateHistoricalEvent_OtherCategory(t *testing.T) {
	server, _ := historicalServer(t)
	rec := send(server, http.MethodPost, "/api/v1/historical-events", `{"name":"Mill strike","start_year":1911,"category":"other"}`)
	var created api.HistoricalEvent
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &created) != nil {
		t.Fatalf("POST = %d, want 201: %s", rec.Code, rec.Body)
	}
	if created.Category != api.HistoricalEventCategoryOther {
		t.Errorf("category = %q, want other", created.Category)
	}
	if rec := send(server, http.MethodPost, "/api/v1/historical-events", `{"name":"Mill strike","start_year":1911,"category":"strike"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown category = %d, want 400: %s", rec.Code, rec.Body)
	}
}
