package query

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// ListLifeEvents returns a person's life events on branchID in date order
// (see sortLifeEventsByDate), or ErrNotFound when the person does not exist
// there. A person the requester may not see in full has none (PrivacyStore).
// The death row an older import left unmarked as holding the record DEAT's
// detail is marked (repository.MarkLegacyDeathDetail, #2063).
func (s *PersonService) ListLifeEvents(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.EventReadModel, error) {
	person, err := s.readStore.GetPerson(ctx, branchID, personID)
	if err != nil {
		return nil, err
	}
	if person == nil {
		return nil, ErrNotFound
	}
	events, err := s.readStore.ListEventsForPerson(ctx, branchID, personID)
	if err != nil {
		return nil, err
	}
	repository.MarkLegacyDeathDetail(person, events)
	sortLifeEventsByDate(events)
	return events, nil
}

// ListLifeEvents returns a family's own life events on branchID in date order
// (see sortLifeEventsByDate), or ErrNotFound when the family does not exist
// there or the requester may not see it.
func (s *FamilyService) ListLifeEvents(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.EventReadModel, error) {
	family, err := s.readStore.GetFamily(ctx, branchID, familyID)
	if err != nil {
		return nil, err
	}
	if family == nil {
		return nil, ErrNotFound
	}
	events, err := s.readStore.ListEventsForFamily(ctx, branchID, familyID)
	if err != nil {
		return nil, err
	}
	sortLifeEventsByDate(events)
	return events, nil
}

// sortLifeEventsByDate orders events by date, earliest first, with undated
// events last. The store orders an owner's events by fact type first, which the
// GEDCOM export relies on, so the date order is applied here; the sort is
// stable, so events on the same date keep the store's order.
func sortLifeEventsByDate(events []repository.EventReadModel) {
	slices.SortStableFunc(events, func(a, b repository.EventReadModel) int {
		switch {
		case a.DateSort == nil && b.DateSort == nil:
			return 0
		case a.DateSort == nil:
			return 1
		case b.DateSort == nil:
			return -1
		}
		return a.DateSort.Compare(*b.DateSort)
	})
}
