package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
)

// collectCarriedPlaceBlockers refuses a merge that would replay a person
// merge's drop of a media item while the places that merge carried to the
// item it kept of the group will not land on main (#2079). The merge deletes
// the dropped item on its own stream and adds its places to the kept item
// on the kept item's stream (carryWrites), so resolutions can split them: a
// "main" resolution of the kept item (main deleted or edited it since the
// fork) drops the carry while the delete still replays, and main would keep
// neither item holding those places. Each kept item whose carry is lost is a
// blocker against the drop of every item of its group; leaving the drop out
// keeps the dropped item, places and all, on main. A carry whose stream has
// an undecided conflict is the conflict report's. A drop already on main
// (resume) cannot be left out, so landedDropBlockers asks for the kept item
// instead. Otherwise a dropped item main does not have raises nothing: main
// deleted it itself, and a branch cannot make one, since only main can put an
// item in a media group (LinkMedia, an import) and a person merge drops only
// grouped items (#2080).
func (h *Handler) collectCarriedPlaceBlockers(ctx context.Context, plan evidencePlan, groups []streamGroup, branchID domain.BranchID, list *blockerList) error {
	lost, err := h.lostCarries(ctx, plan, groups, branchID)
	if err != nil || len(lost) == 0 {
		return err
	}
	for _, group := range groups {
		if _, ok := plan.replayed[group.streamID]; !ok || !isMediaStream(group.streamType) {
			continue
		}
		drops, err := mergeDrops(group)
		if err != nil {
			return err
		}
		if !drops {
			continue
		}
		if plan.landed[group.streamID] {
			if err := h.landedDropBlockers(ctx, group, lost, list); err != nil {
				return err
			}
			continue
		}
		item, err := h.readStore.GetMedia(ctx, domain.MainBranchID, group.streamID)
		if err != nil {
			return fmt.Errorf("getting media %s on main: %w", group.streamID, err)
		}
		if item == nil || item.GroupID == nil {
			continue
		}
		for _, keptID := range lost[*item.GroupID] {
			list.add(streamBlocker(group, BlockerDroppedMediaLosesPlaces, keptID, "media",
				"the branch's person merge deletes media %s and carries its places to the item it kept, media %s, "+
					"but those places will not land on main (that item was deleted there, or excluded by a \"main\" resolution); "+
					"leave the delete out to keep media %s with its places",
				group.streamID, keptID, group.streamID))
		}
	}
	return nil
}

// landedDropBlockers refuses a resume whose "main" resolution of a kept item
// loses the places an interrupted merge's drop, already on main, carried to
// it (#2079). The drop cannot be left out any more, so the fix is to bring
// the kept item along: its blocker suggests resolving it to branch. A kept
// item main no longer has cannot take the places either way, so it raises
// nothing; the drop can still be restored (#2077).
func (h *Handler) landedDropBlockers(ctx context.Context, group streamGroup, lost map[uuid.UUID][]uuid.UUID, list *blockerList) error {
	groupID, err := h.droppedGroupID(ctx, group.streamID)
	if err != nil || groupID == nil {
		return err
	}
	for _, keptID := range lost[*groupID] {
		kept, err := h.readStore.GetMedia(ctx, domain.MainBranchID, keptID)
		if err != nil {
			return fmt.Errorf("getting media %s on main: %w", keptID, err)
		}
		if kept == nil {
			continue
		}
		b := streamBlocker(group, BlockerDroppedMediaLosesPlaces, keptID, "media",
			"the branch's person merge already deleted media %s on main and carries its places to the item it kept, media %s, "+
				"but a \"main\" resolution of that item leaves them out; resolve media %s to branch to keep them",
			group.streamID, keptID, keptID)
		b.SuggestedResolution = FixIncludeReferenced
		list.add(b)
	}
	return nil
}

// droppedGroupID returns the media group of an item main's log has deleted,
// rebuilt from its main events before the delete, or nil when main had no
// such item.
func (h *Handler) droppedGroupID(ctx context.Context, mediaID uuid.UUID) (*uuid.UUID, error) {
	events, err := h.mainStream(ctx, mediaID)
	if errors.Is(err, query.ErrNoEvents) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	last := -1
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].EventType == "MediaDeleted" {
			last = i
			break
		}
	}
	if last <= 0 {
		return nil, nil
	}
	scratch := newRestoreScratch(h.readStore)
	if err := scratch.replay(ctx, events[:last]); err != nil {
		return nil, err
	}
	item, err := scratch.GetMedia(ctx, domain.MainBranchID, mediaID)
	if err != nil || item == nil {
		return nil, err
	}
	return item.GroupID, nil
}

// lostCarries maps each media group to the kept items whose carry of places
// (carriesPlaces) will not land on main (carryLands), skipping a stream with
// an undecided conflict.
func (h *Handler) lostCarries(ctx context.Context, plan evidencePlan, groups []streamGroup, branchID domain.BranchID) (map[uuid.UUID][]uuid.UUID, error) {
	lost := make(map[uuid.UUID][]uuid.UUID) // media group -> kept items whose carry is lost
	for _, group := range groups {
		if !isMediaStream(group.streamType) || plan.undecided[group.streamID] {
			continue
		}
		carries, err := carriesPlaces(group)
		if err != nil {
			return nil, err
		}
		if !carries {
			continue
		}
		lands, err := h.carryLands(ctx, group, plan)
		if err != nil {
			return nil, err
		}
		if lands {
			continue
		}
		item, err := h.groupedItem(ctx, branchID, group.streamID)
		if err != nil {
			return nil, err
		}
		if item != nil && item.GroupID != nil {
			lost[*item.GroupID] = append(lost[*item.GroupID], group.streamID)
		}
	}
	return lost, nil
}

// carriesPlaces reports whether a media stream's replay holds a person
// merge's carry of places (domain.MediaAddPlacesChange), which only
// carryWrites writes.
func carriesPlaces(group streamGroup) (bool, error) {
	for _, evt := range group.events {
		if evt.EventType != "MediaUpdated" {
			continue
		}
		var payload domain.MediaUpdated
		if err := json.Unmarshal(evt.Data, &payload); err != nil {
			return false, fmt.Errorf("decoding media update on stream %s: %w", evt.StreamID, err)
		}
		if _, ok := payload.Changes[domain.MediaAddPlacesChange]; ok {
			return true, nil
		}
	}
	return false, nil
}

// carryLands reports whether a carry of places on group's item will be on
// main once the replay is done: the stream replays and its item is there to
// take it (main has it, or the replay creates it), or the replay goes on to
// delete the item itself. A stream already on main (resume) has landed it.
func (h *Handler) carryLands(ctx context.Context, group streamGroup, plan evidencePlan) (bool, error) {
	if _, ok := plan.replayed[group.streamID]; !ok || plan.removed[group.streamID] {
		return false, nil
	}
	if plan.landed[group.streamID] || endsInDelete(group.events) || groupDeletes(group, "MediaCreated") {
		return true, nil
	}
	item, err := h.readStore.GetMedia(ctx, domain.MainBranchID, group.streamID)
	if err != nil {
		return false, fmt.Errorf("getting media %s on main: %w", group.streamID, err)
	}
	return item != nil, nil
}

// mergeDrops reports whether a media stream's replay ends with a person
// merge's drop of its item (domain.MediaMergeDeleteReason).
func mergeDrops(group streamGroup) (bool, error) {
	if len(group.events) == 0 {
		return false, nil
	}
	last := group.events[len(group.events)-1]
	if last.EventType != "MediaDeleted" {
		return false, nil
	}
	var payload domain.MediaDeleted
	if err := json.Unmarshal(last.Data, &payload); err != nil {
		return false, fmt.Errorf("decoding media delete on stream %s: %w", last.StreamID, err)
	}
	return payload.Reason == domain.MediaMergeDeleteReason, nil
}
