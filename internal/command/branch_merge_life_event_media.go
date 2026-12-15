package command

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// unplaceMergedLifeEventMedia moves every media item main still holds under a
// life event the merge's replay deleted onto its owner's record, with a
// MediaUpdated domain.MediaUnplaceFactChange on each item's own stream, as
// DeleteLifeEvent does (#1945, #2067). It runs once every stream the merge
// replays is on main, from MergeBranch and from ResumeMerge.
//
// The branch's delete logged that move on each item it held under the event,
// but streams resolve one by one, so main can still hold one there: the
// item's stream resolved to main, main placed it there after the fork, or
// the item's replay came before the event's, when the projection leaves the
// move unapplied (the event was still there). An event a merge keeps (its
// stream resolved to main) is not replayed, so its items stay under it.
//
// The moves are appended in one transaction at each item's read version, so
// a concurrent edit of an item is refused rather than overwritten, and they
// are stamped with the merge's provenance. What is left to move is read from
// main, never remembered, so a resume after any failure here (or after this
// ran) appends exactly what is still missing. Every media item main has is
// read, so none is missed whoever owns it now: a person merge may have moved
// the event's and its media's owner since the fork.
func (h *Handler) unplaceMergedLifeEventMedia(ctx context.Context, replayed []streamGroup, provenance *domain.MergeProvenance) error {
	deleted, err := h.lifeEventsDeletedOnMain(ctx, replayed)
	if err != nil || len(deleted) == 0 {
		return err
	}
	items, err := h.readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil {
		return fmt.Errorf("listing main's media: %w", err)
	}

	var appends []repository.StreamAppend
	var moves [][]domain.Event // each append's events, unstamped, to project
	for _, item := range items {
		var events, stamped []domain.Event
		places := item.Places()
		for _, eventID := range deleted {
			var moved bool
			if places, moved = domain.WithoutFactPlace(places, eventID); !moved {
				continue
			}
			unplace, err := repository.CanonicalizeChanges(domain.NewMediaUpdated(item.ID,
				map[string]any{domain.MediaUnplaceFactChange: eventID.String()}))
			if err != nil {
				return err
			}
			events = append(events, unplace)
			stamped = append(stamped, domain.Stamp(unplace,
				domain.EventMetadata{MergedFromBranch: provenance}, provenance.MergedAt))
		}
		if len(events) > 0 {
			appends = append(appends, repository.StreamAppend{
				StreamID: item.ID, StreamType: "Media", Events: stamped,
				ExpectedVersion: item.Version, Scope: repository.MainScope,
			})
			moves = append(moves, events)
		}
	}
	if len(appends) == 0 {
		return nil
	}
	if err := h.eventStore.AppendStreams(ctx, appends); err != nil {
		return fmt.Errorf("moving media off %d deleted life event(s): %w", len(deleted), err)
	}

	// As for any command, the moves are in the log now, so a projection
	// failure is reported (h.project) and repaired by a rebuild, not undone.
	for i, a := range appends {
		version := a.ExpectedVersion
		for _, event := range moves[i] {
			version++
			_ = h.project(ctx, event, version, domain.MainBranchID)
		}
	}
	return nil
}

// lifeEventsDeletedOnMain returns the life events a LifeEventDeleted in the
// replayed streams deleted that main no longer has, sorted.
func (h *Handler) lifeEventsDeletedOnMain(ctx context.Context, replayed []streamGroup) ([]uuid.UUID, error) {
	var deleted []uuid.UUID
	for _, group := range replayed {
		if !slices.ContainsFunc(group.events, func(e repository.StoredEvent) bool { return e.EventType == "LifeEventDeleted" }) {
			continue
		}
		live, err := h.readStore.GetEvent(ctx, domain.MainBranchID, group.streamID)
		if err != nil {
			return nil, fmt.Errorf("reading life event %s on main: %w", group.streamID, err)
		}
		if live == nil {
			deleted = append(deleted, group.streamID)
		}
	}
	slices.SortFunc(deleted, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return deleted, nil
}
