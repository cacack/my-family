// Package historicaleventtest is the shared suite of user-entered historical
// events and hidden bundled ones (#1893) every repository.ReadModelStore
// runs, so the backends cannot drift (DB-001).
package historicaleventtest

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// suite is one run: the store and how the run projects into it.
type suite struct {
	t         *testing.T
	ctx       context.Context
	store     repository.ReadModelStore
	projector *repository.Projector
}

// Run projects historical events into store, as a command or a replay does,
// and checks what it reads back: every field, the list order, an update in
// the JSON shape a replay decodes, a delete, and hiding and showing bundled
// events.
func Run(t *testing.T, store repository.ReadModelStore) {
	t.Helper()
	s := &suite{t: t, ctx: context.Background(), store: store, projector: repository.NewProjector(store, nil)}
	if got := s.list(); len(got) != 0 {
		t.Fatalf("ListHistoricalEvents on an empty store = %v, want none", got)
	}
	if got := s.hidden(); len(got) != 0 {
		t.Fatalf("ListHiddenHistoricalEvents on an empty store = %v, want none", got)
	}
	s.userEvents()
	s.hiddenEvents()
}

// project projects event through the log's JSON, so the projection sees
// what a replay sees.
func (s *suite) project(event domain.Event, version int64) {
	s.t.Helper()
	stored, err := repository.EncodeEvent(event.AggregateID(), "HistoricalEvent", event, version, version)
	if err != nil {
		s.t.Fatalf("encode %s: %v", event.EventType(), err)
	}
	decoded, err := stored.DecodeEvent()
	if err != nil {
		s.t.Fatalf("decode %s: %v", event.EventType(), err)
	}
	if err := s.projector.Project(s.ctx, decoded, version, domain.MainBranchID); err != nil {
		s.t.Fatalf("project %s: %v", event.EventType(), err)
	}
}

func (s *suite) list() []repository.HistoricalEventReadModel {
	s.t.Helper()
	events, err := s.store.ListHistoricalEvents(s.ctx)
	if err != nil {
		s.t.Fatalf("ListHistoricalEvents: %v", err)
	}
	return events
}

func (s *suite) hidden() []string {
	s.t.Helper()
	ids, err := s.store.ListHiddenHistoricalEvents(s.ctx)
	if err != nil {
		s.t.Fatalf("ListHiddenHistoricalEvents: %v", err)
	}
	return ids
}

// get returns the event with id, its UpdatedAt checked and zeroed.
func (s *suite) get(id uuid.UUID) repository.HistoricalEventReadModel {
	s.t.Helper()
	got, err := s.store.GetHistoricalEvent(s.ctx, id)
	if err != nil || got == nil {
		s.t.Fatalf("GetHistoricalEvent = %v, %v", got, err)
	}
	if got.UpdatedAt.IsZero() {
		s.t.Error("UpdatedAt is zero")
	}
	got.UpdatedAt = time.Time{}
	return *got
}

func (s *suite) userEvents() {
	t := s.t
	end := 1891
	fire := domain.NewHistoricalEvent("Mill fire", 1889, domain.HistoricalEventDisaster)
	fire.EndYear, fire.Countries, fire.Citations = &end, []string{"Scotland", "England"}, []string{"Dundee Courier, 3 Mar 1889"}
	flood := domain.NewHistoricalEvent("County flood", 1889, domain.HistoricalEventDisaster)
	fever := domain.NewHistoricalEvent("Fever", 1850, domain.HistoricalEventEpidemic)
	for _, e := range []*domain.HistoricalEvent{fire, flood, fever} {
		s.project(domain.NewHistoricalEventCreated(e), 1)
	}

	want := repository.HistoricalEventReadModel{ID: fire.ID, Name: "Mill fire", StartYear: 1889, EndYear: &end,
		Category: domain.HistoricalEventDisaster, Countries: []string{"Scotland", "England"},
		Citations: []string{"Dundee Courier, 3 Mar 1889"}, Version: 1}
	if got := s.get(fire.ID); !reflect.DeepEqual(got, want) {
		t.Errorf("GetHistoricalEvent = %+v, want %+v", got, want)
	}
	if missing, err := s.store.GetHistoricalEvent(s.ctx, uuid.New()); err != nil || missing != nil {
		t.Errorf("GetHistoricalEvent(unknown) = %v, %v; want nil", missing, err)
	}
	// By start year, then last year, then ID.
	if names := names(s.list()); !slices.Equal(names, []string{"Fever", "County flood", "Mill fire"}) {
		t.Errorf("ListHistoricalEvents = %v, want Fever, County flood, Mill fire", names)
	}

	s.project(domain.NewHistoricalEventUpdated(fire.ID, map[string]any{
		"name": "Great mill fire", "start_year": 1888, "end_year": nil,
		"countries": []string{"Scotland"}, "citations": nil, "category": "law",
	}), 2)
	want = repository.HistoricalEventReadModel{ID: fire.ID, Name: "Great mill fire", StartYear: 1888,
		Category: domain.HistoricalEventLaw, Countries: []string{"Scotland"}, Version: 2}
	if got := s.get(fire.ID); !reflect.DeepEqual(got, want) {
		t.Errorf("GetHistoricalEvent after update = %+v, want %+v", got, want)
	}
	// An update of an event the read model lacks is skipped.
	s.project(domain.NewHistoricalEventUpdated(uuid.New(), map[string]any{"name": "x"}), 2)

	s.project(domain.NewHistoricalEventDeleted(flood.ID, ""), 2)
	if names := names(s.list()); !slices.Equal(names, []string{"Fever", "Great mill fire"}) {
		t.Errorf("ListHistoricalEvents after delete = %v, want Fever, Great mill fire", names)
	}
}

func (s *suite) hiddenEvents() {
	for i, event := range []domain.Event{
		domain.NewBundledHistoricalEventHidden("wikidata:Q8676", "American Civil War"),
		domain.NewBundledHistoricalEventHidden("wikidata:Q46083", "Franco-Prussian War"),
		domain.NewBundledHistoricalEventHidden("wikidata:Q8676", "American Civil War"),
		domain.NewBundledHistoricalEventShown("wikidata:Q46083", "Franco-Prussian War"),
		domain.NewBundledHistoricalEventShown("wikidata:Q1", "Never hidden"),
	} {
		s.project(event, int64(i+1))
	}
	if got := s.hidden(); !slices.Equal(got, []string{"wikidata:Q8676"}) {
		s.t.Errorf("ListHiddenHistoricalEvents = %v, want [wikidata:Q8676]", got)
	}
}

func names(events []repository.HistoricalEventReadModel) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.Name
	}
	return out
}
