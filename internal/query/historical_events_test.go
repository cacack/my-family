package query_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/historicalevent"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// Events of the bundled set the cases below look for.
const (
	civilWar         = "wikidata:Q8676"     // 1861–1865, United States and Confederate States
	mexicanWar       = "wikidata:Q6683"     // 1846–1848, United States and Mexico
	franco           = "wikidata:Q46083"    // 1870–1871, France, Prussia and the German Empire
	flu1889          = "wikidata:Q10658304" // 1889–1892, worldwide
	revolutionaryWar = "wikidata:Q40949"    // 1775–1783, United States, Great Britain, England...
)

// historicalTree is a read store with one person, and the service reading it
// through the privacy decorator.
type historicalTree struct {
	raw     *memory.ReadModelStore
	service *query.PersonService
	person  uuid.UUID
}

func newHistoricalTree(t *testing.T, person repository.PersonReadModel) *historicalTree {
	t.Helper()
	raw := memory.NewReadModelStore()
	person.ID = uuid.New()
	person.GivenName = "Mary"
	person.Version = 1
	person.UpdatedAt = time.Now()
	if err := raw.SavePerson(context.Background(), domain.MainBranchID, &person); err != nil {
		t.Fatal(err)
	}
	return &historicalTree{raw: raw, service: query.NewPersonService(query.NewPrivacyStore(raw)), person: person.ID}
}

func (tr *historicalTree) event(t *testing.T, e repository.EventReadModel) {
	t.Helper()
	e.ID, e.OwnerType, e.OwnerID, e.Version = uuid.New(), "person", tr.person, 1
	if err := tr.raw.SaveEvent(context.Background(), domain.MainBranchID, &e); err != nil {
		t.Fatal(err)
	}
}

func (tr *historicalTree) events(t *testing.T, ctx context.Context) *query.PersonHistoricalEvents {
	t.Helper()
	got, err := tr.service.HistoricalEvents(ctx, domain.MainBranchID, tr.person, time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func historicalIDs(r *query.PersonHistoricalEvents) []string {
	ids := make([]string, len(r.Events))
	for i, e := range r.Events {
		ids[i] = e.ID
	}
	return ids
}

// checkShows fails unless r shows each of want and none of not.
func checkShows(t *testing.T, r *query.PersonHistoricalEvents, want, not []string) {
	t.Helper()
	ids := historicalIDs(r)
	for _, id := range want {
		if !slices.Contains(ids, id) {
			t.Errorf("events %v do not include %s", ids, id)
		}
	}
	for _, id := range not {
		if slices.Contains(ids, id) {
			t.Errorf("events %v include %s", ids, id)
		}
	}
}

// The time rule (ADR-012 §3.1).
func TestHistoricalEvents_Time(t *testing.T) {
	for _, tc := range []struct {
		name      string
		person    repository.PersonReadModel
		events    []repository.EventReadModel
		ctx       context.Context
		want, not []string
		lifetime  historicalevent.Years
	}{
		{name: "birth to death, both inclusive",
			person: repository.PersonReadModel{BirthDateRaw: "1848", BirthPlace: "USA", DeathDateRaw: "1861"},
			want:   []string{mexicanWar, civilWar}, lifetime: historicalevent.Years{From: 1848, To: 1861}},
		{name: "christening stands in for birth",
			person: repository.PersonReadModel{BirthPlace: "USA", DeathDateRaw: "1870"},
			events: []repository.EventReadModel{{FactType: domain.FactPersonChristening, DateRaw: "1866"}},
			not:    []string{civilWar}, lifetime: historicalevent.Years{From: 1866, To: 1870}},
		{name: "birth range reads as its latest year",
			person: repository.PersonReadModel{BirthDateRaw: "BET 1840 AND 1866", BirthPlace: "USA", DeathDateRaw: "1900"},
			not:    []string{civilWar}, lifetime: historicalevent.Years{From: 1866, To: 1900}},
		{name: "death range reads as its earliest year",
			person: repository.PersonReadModel{BirthDateRaw: "1840", BirthPlace: "USA", DeathDateRaw: "BET 1860 AND 1880"},
			want:   []string{mexicanWar}, not: []string{civilWar}, lifetime: historicalevent.Years{From: 1840, To: 1860}},
		{name: "death with no lower bound counts as none",
			person: repository.PersonReadModel{BirthDateRaw: "1840", BirthPlace: "USA", DeathDateRaw: "BEF 1860"},
			want:   []string{civilWar}, lifetime: historicalevent.Years{From: 1840, To: 1950}},
		{name: "no death runs to birth plus the threshold",
			person: repository.PersonReadModel{BirthDateRaw: "1750", BirthPlace: "USA"},
			want:   []string{revolutionaryWar, mexicanWar}, not: []string{civilWar}, lifetime: historicalevent.Years{From: 1750, To: 1860}},
		{name: "the tree's threshold",
			person: repository.PersonReadModel{BirthDateRaw: "1750", BirthPlace: "USA"},
			ctx: func() context.Context {
				settings := repository.DefaultTreeSettings()
				settings.LivingThresholdYears = 120
				return repository.ContextWithTreeSettings(ownerCtx, settings)
			}(),
			want: []string{civilWar}, lifetime: historicalevent.Years{From: 1750, To: 1870}},
		{name: "a dated death life event bounds the span",
			person: repository.PersonReadModel{BirthDateRaw: "1840", BirthPlace: "USA", DeathPlace: "Ohio, USA"},
			events: []repository.EventReadModel{{FactType: domain.FactPersonDeath, DateRaw: "1860"}},
			want:   []string{mexicanWar}, not: []string{civilWar}, lifetime: historicalevent.Years{From: 1840, To: 1860}},
		{name: "the earliest death wins, a negated one ignored",
			person: repository.PersonReadModel{BirthDateRaw: "1840", BirthPlace: "USA", DeathDateRaw: "1900"},
			events: []repository.EventReadModel{{FactType: domain.FactPersonDeath, DateRaw: "1862"},
				{FactType: domain.FactPersonDeath, DateRaw: "1850", IsNegated: true}},
			want: []string{civilWar}, lifetime: historicalevent.Years{From: 1840, To: 1862}},
		{name: "no death runs to this year when earlier",
			person:   repository.PersonReadModel{BirthDateRaw: "1990", BirthPlace: "USA"},
			lifetime: historicalevent.Years{From: 1990, To: 2026}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := newHistoricalTree(t, tc.person)
			for _, e := range tc.events {
				tr.event(t, e)
			}
			ctx := tc.ctx
			if ctx == nil {
				ctx = ownerCtx
			}
			got := tr.events(t, ctx)
			if got.NoLifetime != "" || got.Lifetime != tc.lifetime {
				t.Errorf("lifetime = %v (%q), want %v", got.Lifetime, got.NoLifetime, tc.lifetime)
			}
			checkShows(t, got, tc.want, tc.not)
		})
	}

	for _, tc := range []struct {
		name   string
		person repository.PersonReadModel
		want   historicalevent.NoLifetime
	}{
		{"no birth year", repository.PersonReadModel{BirthPlace: "USA", DeathDateRaw: "1870"}, historicalevent.NoBirthYear},
		{"birth with no upper bound", repository.PersonReadModel{BirthDateRaw: "AFT 1850", BirthPlace: "USA"}, historicalevent.NoBirthYear},
		{"death before birth", repository.PersonReadModel{BirthDateRaw: "1870", BirthPlace: "USA", DeathDateRaw: "1850"}, historicalevent.DeathBeforeBirth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := newHistoricalTree(t, tc.person).events(t, ownerCtx)
			if got.NoLifetime != tc.want || got.Events == nil || len(got.Events) != 0 {
				t.Errorf("= %q with %v, want %q and no events", got.NoLifetime, historicalIDs(got), tc.want)
			}
		})
	}
}

// The place rule (ADR-012 §3).
func TestHistoricalEvents_Place(t *testing.T) {
	ctx := context.Background()
	lifetime := repository.PersonReadModel{BirthDateRaw: "1855", DeathDateRaw: "1895"}
	with := func(birthPlace, deathPlace string) repository.PersonReadModel {
		p := lifetime
		p.BirthPlace, p.DeathPlace = birthPlace, deathPlace
		return p
	}

	t.Run("another country's event is not shown", func(t *testing.T) {
		tr := newHistoricalTree(t, with("Paris, Seine, France", "Lyon, France"))
		checkShows(t, tr.events(t, ownerCtx), []string{franco}, []string{civilWar})
	})
	t.Run("a worldwide event is shown to everyone alive then", func(t *testing.T) {
		tr := newHistoricalTree(t, with("Paris, France", ""))
		checkShows(t, tr.events(t, ownerCtx), []string{flu1889}, nil)
		tr = newHistoricalTree(t, with("", ""))
		checkShows(t, tr.events(t, ownerCtx), []string{flu1889}, []string{civilWar, franco})
	})
	t.Run("a one-part place matches no country", func(t *testing.T) {
		tr := newHistoricalTree(t, with("Boston", ""))
		checkShows(t, tr.events(t, ownerCtx), []string{flu1889}, []string{civilWar})
	})
	t.Run("a one-part place that is a country", func(t *testing.T) {
		tr := newHistoricalTree(t, with("usa", ""))
		checkShows(t, tr.events(t, ownerCtx), []string{civilWar}, nil)
	})
	t.Run("the top-level place of a GEDCOM-style text", func(t *testing.T) {
		tr := newHistoricalTree(t, with("Boston, Suffolk, Massachusetts, United States", ""))
		checkShows(t, tr.events(t, ownerCtx), []string{civilWar}, []string{franco})
	})
	t.Run("a top-level place aliased to a listed country name", func(t *testing.T) {
		tr := newHistoricalTree(t, with("Springfield, Columbia", ""))
		checkShows(t, tr.events(t, ownerCtx), nil, []string{civilWar})
		if err := tr.raw.ReplacePlaceAliases(ctx, []repository.PlaceAliasReadModel{{Key: "columbia", TargetKey: "usa", ResolvedKey: "usa"}}); err != nil {
			t.Fatal(err)
		}
		checkShows(t, tr.events(t, ownerCtx), []string{civilWar}, nil)
	})
	t.Run("a listed name aliased to the top-level place", func(t *testing.T) {
		tr := newHistoricalTree(t, with("Springfield, Columbia", ""))
		if err := tr.raw.ReplacePlaceAliases(ctx, []repository.PlaceAliasReadModel{{Key: "usa", TargetKey: "columbia", ResolvedKey: "columbia"}}); err != nil {
			t.Fatal(err)
		}
		checkShows(t, tr.events(t, ownerCtx), []string{civilWar}, nil)
	})
	t.Run("an explicit parent leads to the country", func(t *testing.T) {
		tr := newHistoricalTree(t, with("Springfield", ""))
		if err := tr.raw.SavePlaceFacts(ctx, &repository.PlaceFactsReadModel{ID: repository.PlaceID("springfield"), Key: "springfield", ParentKey: "united states", Version: 1}); err != nil {
			t.Fatal(err)
		}
		checkShows(t, tr.events(t, ownerCtx), []string{civilWar}, nil)
	})
	t.Run("life events, attributes and marriages are walked", func(t *testing.T) {
		tr := newHistoricalTree(t, with("Paris, France", ""))
		tr.event(t, repository.EventReadModel{FactType: domain.FactPersonResidence, Place: "Chicago, Illinois, USA"})
		checkShows(t, tr.events(t, ownerCtx), []string{civilWar, franco}, nil)

		tr = newHistoricalTree(t, with("Paris, France", ""))
		if err := tr.raw.SaveAttribute(ctx, domain.MainBranchID, &repository.AttributeReadModel{ID: uuid.New(), PersonID: tr.person,
			FactType: domain.FactPersonOccupation, Value: "Farmer", Place: "Ohio, USA", Version: 1}); err != nil {
			t.Fatal(err)
		}
		checkShows(t, tr.events(t, ownerCtx), []string{civilWar}, nil)

		tr = newHistoricalTree(t, with("Paris, France", ""))
		if err := tr.raw.SaveFamily(ctx, domain.MainBranchID, &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &tr.person,
			MarriagePlace: "Ohio, USA", Version: 1, UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		checkShows(t, tr.events(t, ownerCtx), []string{civilWar}, nil)
	})
	t.Run("a negated life event is not walked", func(t *testing.T) {
		tr := newHistoricalTree(t, with("Paris, France", ""))
		tr.event(t, repository.EventReadModel{FactType: domain.FactPersonResidence, Place: "Ohio, USA", IsNegated: true})
		checkShows(t, tr.events(t, ownerCtx), nil, []string{civilWar})
	})
	t.Run("a record hidden from the reader causes no match", func(t *testing.T) {
		tr := newHistoricalTree(t, with("Paris, France", ""))
		if err := tr.raw.SaveFamily(ctx, domain.MainBranchID, &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &tr.person,
			MarriagePlace: "Ohio, USA", Restriction: "privacy", Version: 1, UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		checkShows(t, tr.events(t, viewerCtx), nil, []string{civilWar})
		checkShows(t, tr.events(t, ownerCtx), []string{civilWar}, nil)
	})
}

func TestHistoricalEvents_NotFound(t *testing.T) {
	tr := newHistoricalTree(t, repository.PersonReadModel{})
	_, err := tr.service.HistoricalEvents(ownerCtx, domain.MainBranchID, uuid.New(), time.Now())
	if !errors.Is(err, query.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}

	// A private person is not found by a reader it is hidden from (ADR-008 §3).
	tr = newHistoricalTree(t, repository.PersonReadModel{BirthDateRaw: "1850", DeathDateRaw: "1900", Restriction: "privacy"})
	if _, err := tr.service.HistoricalEvents(viewerCtx, domain.MainBranchID, tr.person, time.Now()); !errors.Is(err, query.ErrNotFound) {
		t.Fatalf("private person: err = %v, want ErrNotFound", err)
	}
	if _, err := tr.service.HistoricalEvents(ownerCtx, domain.MainBranchID, tr.person, time.Now()); err != nil {
		t.Fatalf("private person, owner: err = %v", err)
	}
}

// User-entered events are matched to a person by the bundled set's rule, and
// a bundled event hidden for the tree is left off (#1893).
func TestHistoricalEvents_UserAndHidden(t *testing.T) {
	ctx := context.Background()
	tr := newHistoricalTree(t, repository.PersonReadModel{BirthDateRaw: "1855", DeathDateRaw: "1895", BirthPlace: "Columbus, Ohio, USA"})
	end := 1890
	user := func(name string, start int, endYear *int, countries ...string) {
		t.Helper()
		if err := tr.raw.SaveHistoricalEvent(ctx, &repository.HistoricalEventReadModel{ID: uuid.New(), Name: name, StartYear: start,
			EndYear: endYear, Category: domain.HistoricalEventDisaster, Countries: countries, Version: 1}); err != nil {
			t.Fatal(err)
		}
	}
	user("Mill fire", 1889, nil, "United States") // another name of the person's country
	user("County flood", 1850, &end)              // worldwide, overlapping the lifetime
	user("Scottish storm", 1879, nil, "Scotland") // another country
	user("Later fire", 1896, nil)                 // after the death
	if err := tr.raw.SetHistoricalEventHidden(ctx, civilWar, true); err != nil {
		t.Fatal(err)
	}

	got := tr.events(t, ownerCtx)
	checkShows(t, got, []string{flu1889}, []string{civilWar})
	var names []string
	for _, e := range got.User {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, []string{"County flood", "Mill fire"}) {
		t.Errorf("user events = %v, want County flood, Mill fire", names)
	}

	list, err := query.ListHistoricalEvents(ctx, tr.raw, 1860, 1862)
	if err != nil {
		t.Fatal(err)
	}
	if !list.Hidden[civilWar] || !slices.ContainsFunc(list.Bundled, func(e historicalevent.Event) bool { return e.ID == civilWar }) {
		t.Errorf("ListHistoricalEvents lists the hidden American Civil War = %v, hidden = %v; want it listed and marked", list.Bundled, list.Hidden)
	}
	if len(list.User) != 1 || list.User[0].Name != "County flood" {
		t.Errorf("ListHistoricalEvents user events = %v, want County flood", list.User)
	}
}
