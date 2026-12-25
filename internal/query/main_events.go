package query

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// mainEventPageSize is the page size EachMainEvent reads the log in.
const mainEventPageSize = 500

// EachMainEvent calls fn for each of main's own events of the given types, in
// log order.
func EachMainEvent(ctx context.Context, store repository.EventStore, types []string, fn func(repository.StoredEvent) error) error {
	q := repository.GlobalHistoryQuery{
		IncludeEventTypes: types, BranchID: &domain.MainBranchID, SkipTotal: true, Limit: mainEventPageSize,
	}
	for {
		page, err := store.ReadGlobalHistory(ctx, q)
		if err != nil {
			return fmt.Errorf("reading %v events: %w", types, err)
		}
		for _, e := range page.Events {
			if err := fn(e); err != nil {
				return err
			}
		}
		if !page.HasMore || len(page.Events) == 0 {
			return nil
		}
		after := page.Events[len(page.Events)-1].PositionOf()
		q.After = &after
	}
}

// MergedInto maps each person a person merge on main folded away to the
// person they were merged into.
func MergedInto(ctx context.Context, store repository.EventStore) (map[uuid.UUID]uuid.UUID, error) {
	merges := make(map[uuid.UUID]uuid.UUID)
	err := EachMainEvent(ctx, store, []string{"PersonMerged"}, func(e repository.StoredEvent) error {
		decoded, err := e.DecodeEvent()
		if err != nil {
			return fmt.Errorf("decoding merge: %w", err)
		}
		if merged, ok := decoded.(domain.PersonMerged); ok {
			merges[merged.MergedID] = merged.SurvivorID
		}
		return nil
	})
	return merges, err
}

// LivePerson returns the person on store's main that id names now: id itself,
// or the person it was merged into, followed through later merges, or nil when
// that person is gone (or id is nil).
func LivePerson(ctx context.Context, store repository.ReadModelStore, merges map[uuid.UUID]uuid.UUID, id *uuid.UUID) (*uuid.UUID, error) {
	for hops := 0; id != nil && hops <= len(merges); hops++ {
		p, err := store.GetPerson(ctx, domain.MainBranchID, *id)
		if err != nil {
			return nil, fmt.Errorf("getting person %s: %w", *id, err)
		}
		if p != nil {
			return id, nil
		}
		next, ok := merges[*id]
		if !ok {
			return nil, nil
		}
		id = &next
	}
	return nil, nil
}
