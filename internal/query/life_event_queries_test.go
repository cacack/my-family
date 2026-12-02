package query_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// The life event lists order by date, earliest first, undated last, whatever
// the store's fact-type order (#1620).
func TestListLifeEvents_DateOrder(t *testing.T) {
	ctx := context.Background()
	main := domain.MainBranchID
	store := memory.NewReadModelStore()
	personID, familyID := uuid.New(), uuid.New()
	if err := store.SavePerson(ctx, main, &repository.PersonReadModel{ID: personID, GivenName: "Ada", Version: 1, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveFamily(ctx, main, &repository.FamilyReadModel{ID: familyID, Version: 1, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	save := func(ownerType string, owner uuid.UUID, fact domain.FactType, date string) uuid.UUID {
		t.Helper()
		e := &repository.EventReadModel{ID: uuid.New(), OwnerType: ownerType, OwnerID: owner, FactType: fact, DateRaw: date, Version: 1}
		if date != "" {
			gd := domain.ParseGenDate(date)
			sort := gd.SortDate()
			e.DateSort = &sort
		}
		if err := store.SaveEvent(ctx, main, e); err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	undated := save("person", personID, domain.FactPersonBurial, "")
	residence := save("person", personID, domain.FactPersonResidence, "1900")
	census := save("person", personID, domain.FactPersonCensus, "1880")
	emigration := save("person", personID, domain.FactPersonEmigration, "44 BC")
	divorce := save("family", familyID, domain.FactFamilyDivorce, "1890")
	engagement := save("family", familyID, domain.FactFamilyEngagement, "1870")

	ids := func(events []repository.EventReadModel) []uuid.UUID {
		out := make([]uuid.UUID, len(events))
		for i, e := range events {
			out[i] = e.ID
		}
		return out
	}

	persons := query.NewPersonService(store)
	got, err := persons.ListLifeEvents(ctx, main, personID)
	if err != nil {
		t.Fatal(err)
	}
	if want := []uuid.UUID{emigration, census, residence, undated}; !slices.Equal(ids(got), want) {
		t.Errorf("person events = %v, want %v", ids(got), want)
	}

	families := query.NewFamilyService(store)
	got, err = families.ListLifeEvents(ctx, main, familyID)
	if err != nil {
		t.Fatal(err)
	}
	if want := []uuid.UUID{engagement, divorce}; !slices.Equal(ids(got), want) {
		t.Errorf("family events = %v, want %v", ids(got), want)
	}

	if _, err := persons.ListLifeEvents(ctx, main, uuid.New()); !errors.Is(err, query.ErrNotFound) {
		t.Errorf("unknown person: err = %v, want ErrNotFound", err)
	}
	if _, err := families.ListLifeEvents(ctx, main, uuid.New()); !errors.Is(err, query.ErrNotFound) {
		t.Errorf("unknown family: err = %v, want ErrNotFound", err)
	}
}
