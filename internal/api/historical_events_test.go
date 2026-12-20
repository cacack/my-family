package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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
		StartYear: 1861, Category: api.HistoricalEventCategory("war"), SourceUrl: "https://www.wikidata.org/wiki/Q8676"}
	got := body.Items[i]
	if got.EndYear == nil || *got.EndYear != 1865 {
		t.Errorf("end_year = %v, want 1865", got.EndYear)
	}
	got.EndYear = nil
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}

	for _, path := range []string{
		"/api/v1/historical-events?from=1900&to=1899",
		"/api/v1/historical-events?from=1900",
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

	if code, _ := get(uuid.NewString()); code != http.StatusNotFound {
		t.Errorf("unknown person: GET = %d, want 404", code)
	}
	id := person("1855", "", "USA").String()
	if rec := send(server, http.MethodGet, "/api/v1/persons/"+id+"/historical-events?branch="+uuid.NewString(), ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown branch: GET = %d, want 404", rec.Code)
	}
}
