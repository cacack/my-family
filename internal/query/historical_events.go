package query

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/historicalevent"
	"github.com/cacack/my-family/internal/repository"
)

// PersonHistoricalEvents are the historical events shown on a person's
// timeline (ADR-012 §3): those within Lifetime and, unless worldwide, in a
// country of the person's places. Events are the bundled set's, less those
// hidden for the tree; User are the user-entered ones (#1893). When the
// person has no lifetime to match against, NoLifetime says why and both are
// empty.
type PersonHistoricalEvents struct {
	Lifetime   historicalevent.Years
	NoLifetime historicalevent.NoLifetime
	Events     []historicalevent.Event
	User       []repository.HistoricalEventReadModel
}

// HistoricalEventList is every historical event overlapping a span: the
// bundled set's, with those hidden for the tree in Hidden, and the
// user-entered ones (#1893).
type HistoricalEventList struct {
	Bundled []historicalevent.Event
	Hidden  map[string]bool
	User    []repository.HistoricalEventReadModel
}

// ListHistoricalEvents returns the historical events whose years overlap from
// to to, both ends inclusive. User-entered events and hidden marks are
// main-only, so every branch reads the same.
func ListHistoricalEvents(ctx context.Context, store repository.ReadModelStore, from, to int) (*HistoricalEventList, error) {
	set, err := historicalevent.Bundled()
	if err != nil {
		return nil, err
	}
	hidden, err := hiddenHistoricalEvents(ctx, store)
	if err != nil {
		return nil, err
	}
	user, err := userHistoricalEvents(ctx, store, from, to, func(repository.HistoricalEventReadModel) bool { return true })
	if err != nil {
		return nil, err
	}
	return &HistoricalEventList{Bundled: set.Between(from, to), Hidden: hidden, User: user}, nil
}

// hiddenHistoricalEvents returns the IDs of the bundled events hidden for the
// tree.
func hiddenHistoricalEvents(ctx context.Context, store repository.ReadModelStore) (map[string]bool, error) {
	ids, err := store.ListHiddenHistoricalEvents(ctx)
	if err != nil {
		return nil, err
	}
	hidden := make(map[string]bool, len(ids))
	for _, id := range ids {
		hidden[id] = true
	}
	return hidden, nil
}

// userHistoricalEvents returns the user-entered events overlapping from to
// to for which keep holds, in ListHistoricalEvents order.
func userHistoricalEvents(ctx context.Context, store repository.ReadModelStore, from, to int, keep func(repository.HistoricalEventReadModel) bool) ([]repository.HistoricalEventReadModel, error) {
	all, err := store.ListHistoricalEvents(ctx)
	if err != nil {
		return nil, err
	}
	out := []repository.HistoricalEventReadModel{}
	for _, e := range all {
		if e.StartYear <= to && e.LastYear() >= from && keep(e) {
			out = append(out, e)
		}
	}
	return out, nil
}

// HistoricalEvents returns the historical events for the person personID on
// branchID as of now, or ErrNotFound when the person does not exist there or
// is private to the requester (ADR-008 §3). Only the records the requester may see are read (PrivacyStore), so a hidden
// record never causes a match, and a person not shown in full has no dates
// and so no events.
func (s *PersonService) HistoricalEvents(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, now time.Time) (*PersonHistoricalEvents, error) {
	set, err := historicalevent.Bundled()
	if err != nil {
		return nil, err
	}
	person, err := s.readStore.GetPerson(ctx, branchID, personID)
	if err != nil {
		return nil, err
	}
	// A private person is not found on its own, as in GetPersonCore.
	if person == nil || person.Visibility == repository.Hidden {
		return nil, ErrNotFound
	}
	events, err := s.readStore.ListEventsForPerson(ctx, branchID, personID)
	if err != nil {
		return nil, err
	}

	threshold := repository.TreeSettingsFrom(ctx).LivingThresholdYears
	span, reason := historicalevent.Lifetime(birthYear(*person, events), deathYear(person, events), threshold, now.UTC().Year())
	if reason != "" {
		return &PersonHistoricalEvents{NoLifetime: reason, Events: []historicalevent.Event{}, User: []repository.HistoricalEventReadModel{}}, nil
	}

	texts, err := s.personPlaceTexts(ctx, branchID, person, events)
	if err != nil {
		return nil, err
	}
	countries, aliases, err := s.countryPlaces(ctx, branchID, texts)
	if err != nil {
		return nil, err
	}
	hidden, err := hiddenHistoricalEvents(ctx, s.readStore)
	if err != nil {
		return nil, err
	}
	bundled := slices.DeleteFunc(set.Matching(span.From, span.To, countries, aliases), func(e historicalevent.Event) bool { return hidden[e.ID] })
	user, err := userHistoricalEvents(ctx, s.readStore, span.From, span.To, func(e repository.HistoricalEventReadModel) bool {
		return set.NamesMatch(e.Countries, countries, aliases)
	})
	if err != nil {
		return nil, err
	}
	return &PersonHistoricalEvents{Lifetime: span, Events: bundled, User: user}, nil
}

// birthYear is the year of the living rule's reference date (ADR-008 §1): the
// latest year the birth allows, else a christening's or baptism's; nil when
// there is none. person is a copy: SetLivingFacts sets its fields.
func birthYear(person repository.PersonReadModel, events []repository.EventReadModel) *int {
	repository.SetLivingFacts(&person, events)
	if person.LivingRefDate == nil {
		return nil
	}
	y := person.LivingRefDate.Year()
	return &y
}

// deathYear is the earliest year the person's deaths allow, the record's and
// the dated death life events that are not negated (the importer keeps a
// dated DEAT as a life event beside a placed, undated record death, #1777);
// nil when none has one.
func deathYear(person *repository.PersonReadModel, events []repository.EventReadModel) *int {
	raws := []string{person.DeathDateRaw}
	for _, e := range events {
		if e.FactType == domain.FactPersonDeath && !e.IsNegated {
			raws = append(raws, e.DateRaw)
		}
	}
	var year *int
	for _, raw := range raws {
		if raw == "" {
			continue
		}
		gd := domain.ParseGenDate(raw)
		if t, ok := domain.EarliestDate(&gd); ok && (year == nil || t.Year() < *year) {
			y := t.Year()
			year = &y
		}
	}
	return year
}

// personPlaceTexts returns the place texts of the person's records:
// birth, death, life events that are not negated, attributes, and the
// marriage of each family the person is a partner in.
func (s *PersonService) personPlaceTexts(ctx context.Context, branchID domain.BranchID, person *repository.PersonReadModel, events []repository.EventReadModel) ([]string, error) {
	texts := []string{person.BirthPlace, person.DeathPlace}
	for _, e := range events {
		if !e.IsNegated {
			texts = append(texts, e.Place)
		}
	}
	attributes, err := s.readStore.ListAttributesForPerson(ctx, branchID, person.ID)
	if err != nil {
		return nil, err
	}
	for _, a := range attributes {
		texts = append(texts, a.Place)
	}
	families, err := s.readStore.GetFamiliesForPerson(ctx, branchID, person.ID)
	if err != nil {
		return nil, err
	}
	for _, f := range families {
		texts = append(texts, f.MarriagePlace)
	}
	return texts, nil
}

// countryPlaces returns the resolved keys of the top-level places of texts,
// walking parents up with PlaceParents.Above (ADR-009 §4), and the aliases
// they were resolved through.
func (s *PersonService) countryPlaces(ctx context.Context, branchID domain.BranchID, texts []string) (map[string]bool, repository.PlaceAliases, error) {
	facts, err := s.readStore.ListPlaceFacts(ctx, branchID)
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.readStore.ListPlaceAliases(ctx)
	if err != nil {
		return nil, nil, err
	}
	aliases := repository.PlaceAliasesByKey(rows)
	var keys []string
	for _, text := range texts {
		if key := aliases.Resolve(repository.PlaceKey(text)); key != "" {
			keys = append(keys, key)
		}
	}
	up := repository.PlaceParentsByKey(facts).Above(keys, aliases)
	countries := make(map[string]bool)
	for _, key := range keys {
		for up[key] != "" {
			key = up[key]
		}
		countries[key] = true
	}
	return countries, aliases, nil
}
