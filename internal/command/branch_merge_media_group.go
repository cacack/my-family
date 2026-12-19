package command

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// collectMediaGroupBlockers refuses a merge that would leave the items of one
// media group with different private marks on main (#1676). The items of a
// group are the copies an import made of one OBJE record linked from several
// owners, and they share their private mark (#1478): UpdateMedia marks them
// all, one MediaUpdated per item's own stream. Resolutions are per stream, so
// a merge that replays the mark on one copy and resolves another to main (or
// loses it to a conflict resolved the other way) would keep the photo visible
// through the copy left public.
//
// Only groups the replay changes the private mark of are checked, so a merge
// that edits a grouped item's title, or carries no mark at all, is never
// refused for a group main already holds out of step. For each such group,
// every item's mark after the merge is worked out (markAfterMerge) and each
// replayed mark change that survives the merge is a blocker against every
// item that would end up with the other mark. Its default fix leaves the changed copy out; including
// the other copy is suggested when a "main" resolution is what excluded it.
func (h *Handler) collectMediaGroupBlockers(ctx context.Context, plan evidencePlan, groups []streamGroup, branchID domain.BranchID, list *blockerList) error {
	type change struct {
		group   streamGroup
		private bool
	}
	var groupOrder []uuid.UUID
	changes := make(map[uuid.UUID][]change)
	for _, group := range groups {
		if _, ok := plan.replayed[group.streamID]; !ok || !isMediaStream(group.streamType) || endsInDelete(group.events) {
			continue
		}
		restriction, changed, err := privateMarkChangeOf(group)
		if err != nil {
			return err
		}
		if !changed {
			continue
		}
		item, err := h.groupedItem(ctx, branchID, group.streamID)
		if err != nil {
			return err
		}
		if item == nil || item.GroupID == nil {
			continue
		}
		if _, seen := changes[*item.GroupID]; !seen {
			groupOrder = append(groupOrder, *item.GroupID)
		}
		changes[*item.GroupID] = append(changes[*item.GroupID], change{group: group, private: restriction.IsPrivate()})
	}

	for _, groupID := range groupOrder {
		marks, err := h.groupMarksAfterMerge(ctx, plan, branchID, groupID)
		if err != nil {
			return err
		}
		after := make(map[uuid.UUID]bool, len(marks))
		for _, m := range marks {
			after[m.id] = m.private
		}
		for _, c := range changes[groupID] {
			// A change splits nothing when its copy will not be on main, or
			// when main has since set the copy's mark again (a landed
			// stream); that copy is still compared as the group's item.
			if private, survives := after[c.group.streamID]; !survives || private != c.private {
				continue
			}
			for _, m := range marks {
				if m.private == c.private {
					continue
				}
				list.add(streamBlocker(c.group, BlockerMediaGroupSplitsPrivate, m.id, "media",
					"the branch's media %s changes the private mark of its media group %s, but the group's item %s "+
						"would keep the other mark on main (excluded by a \"main\" resolution, or changed there); "+
						"merge the mark on every item of the group or on none",
					c.group.streamID, groupID, m.id))
			}
		}
	}
	if err := h.collectMediaFileBlockers(ctx, plan, groups, list); err != nil {
		return err
	}
	return h.collectCarriedPlaceBlockers(ctx, plan, groups, branchID, list)
}

// collectMediaFileBlockers refuses a merge whose replay deletes, on main, the
// item that stores the file of a media group while copies linked from other
// owners stay (#1868): a MediaDeleted of the item, or its owner's delete,
// whose cascade removes it, including an owner the replay merges into the
// deleted person. A mainline delete hands the file to a copy
// (mediaHandoffWrites), but a branch delete cannot, as the bytes and
// MediaContentAttached are mainline-only, so the replay would leave every
// copy without its file. Each such copy is a blocker against the deleting
// stream; deleting the item on the mainline instead hands the file on. A
// stream already on main (resume) has removed the item already.
func (h *Handler) collectMediaFileBlockers(ctx context.Context, plan evidencePlan, groups []streamGroup, list *blockerList) error {
	for _, group := range groups {
		if _, ok := plan.replayed[group.streamID]; !ok || plan.landed[group.streamID] || !endsInDelete(group.events) {
			continue
		}
		var deleted []repository.MediaReadModel
		if isMediaStream(group.streamType) {
			item, err := h.readStore.GetMedia(ctx, domain.MainBranchID, group.streamID)
			if err != nil {
				return fmt.Errorf("getting media %s on main: %w", group.streamID, err)
			}
			if item != nil {
				deleted = append(deleted, *item)
			}
		} else if entityType, _, ok := ownerDeleteOf(group); ok {
			// A person the replay merges into the deleted one (#834) hands it
			// their media first, so its delete removes theirs too; on a
			// resume, so does one a landed merge whose projection the repair
			// redoes merges into it (mediaMergedInto).
			owners := []uuid.UUID{group.streamID}
			if entityType == "person" {
				for merged := range plan.mediaMergedInto {
					if survivor, _ := finalMergeSurvivor(merged, plan.mediaMergedInto); survivor == group.streamID {
						owners = append(owners, merged)
					}
				}
				// Map order is random; keep the blockers in one order.
				slices.SortFunc(owners[1:], func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
			}
			for _, owner := range owners {
				items, err := repository.ListAllOn(ctx, domain.MainBranchID, mediaPageSize, func(ctx context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
					return h.readStore.ListMediaForEntity(ctx, entityType, owner, opts)
				})
				if err != nil {
					return fmt.Errorf("listing media of %s %s on main: %w", entityType, owner, err)
				}
				deleted = append(deleted, items...)
			}
		}
		for i := range deleted {
			if !deleted[i].HasContent || deleted[i].GroupID == nil {
				continue
			}
			stranded, err := h.copiesLeftWithoutFile(ctx, plan, deleted[i])
			if err != nil {
				return err
			}
			for _, copyID := range stranded {
				list.add(streamBlocker(group, BlockerDeleteStrandsMediaFile, copyID, "media",
					"the branch's stream %s deletes media %s from main, which stores the file its media group's item %s "+
						"shows; merging would leave that item without its file, so delete the media on the mainline instead",
					group.streamID, deleted[i].ID, copyID))
			}
		}
	}
	return nil
}

// copiesLeftWithoutFile returns the items of holder's media group on main,
// other than holder, that will still be on main after the replay when none of
// them stores a file: the copies that show holder's file and would lose it.
func (h *Handler) copiesLeftWithoutFile(ctx context.Context, plan evidencePlan, holder repository.MediaReadModel) ([]uuid.UUID, error) {
	items, err := h.readStore.ListMediaInGroup(ctx, domain.MainBranchID, *holder.GroupID)
	if err != nil {
		return nil, fmt.Errorf("listing media group %s on main: %w", *holder.GroupID, err)
	}
	repository.SortMediaGroup(items)
	var copies []uuid.UUID
	for i := range items {
		if items[i].ID == holder.ID {
			continue
		}
		_, exists, err := h.markAfterMerge(ctx, plan, items[i])
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		if items[i].HasContent {
			return nil, nil
		}
		copies = append(copies, items[i].ID)
	}
	return copies, nil
}

// itemMark is one media item's private mark after a merge.
type itemMark struct {
	id      uuid.UUID
	private bool
}

// groupMarksAfterMerge returns the private mark every item of a media group
// will have on main after the replay, in the order the branch lists them and
// then any item only main lists. An item that will not exist on main is left
// out.
func (h *Handler) groupMarksAfterMerge(ctx context.Context, plan evidencePlan, branchID domain.BranchID, groupID uuid.UUID) ([]itemMark, error) {
	onBranch, err := h.readStore.ListMediaInGroup(ctx, branchID, groupID)
	if err != nil {
		return nil, fmt.Errorf("listing media group %s on the branch: %w", groupID, err)
	}
	onMain, err := h.readStore.ListMediaInGroup(ctx, domain.MainBranchID, groupID)
	if err != nil {
		return nil, fmt.Errorf("listing media group %s on main: %w", groupID, err)
	}
	seen := make(map[uuid.UUID]bool, len(onBranch)+len(onMain))
	var marks []itemMark
	for _, items := range [][]repository.MediaReadModel{onBranch, onMain} {
		for _, item := range items {
			if seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			private, exists, err := h.markAfterMerge(ctx, plan, item)
			if err != nil {
				return nil, err
			}
			if exists {
				marks = append(marks, itemMark{id: item.ID, private: private})
			}
		}
	}
	return marks, nil
}

// groupedItem returns the media item a stream changes, for its group: the
// branch's row, or main's when the branch has none. A branch that deleted
// the item's owner removed its row there without a MediaDeleted, yet the
// stream's mark change still replays onto main's copy, so its group must
// still be checked.
func (h *Handler) groupedItem(ctx context.Context, branchID domain.BranchID, mediaID uuid.UUID) (*repository.MediaReadModel, error) {
	item, err := h.readStore.GetMedia(ctx, branchID, mediaID)
	if err != nil {
		return nil, fmt.Errorf("getting media %s on the branch: %w", mediaID, err)
	}
	if item != nil {
		return item, nil
	}
	item, err = h.readStore.GetMedia(ctx, domain.MainBranchID, mediaID)
	if err != nil {
		return nil, fmt.Errorf("getting media %s on main: %w", mediaID, err)
	}
	return item, nil
}

// markAfterMerge works out one media item's private mark on main after the
// replay: the last mark its replayed stream sets, or else main's own. A
// stream an interrupted merge already landed (resume only) has main's
// current mark, read from main's log, since main may have set it again
// after the landing. exists is false when the item will not be on main: the
// replay deletes it or its owner (whose delete removes its media; see
// replayDeletesOwner), or main
// does not have it and the replay does not create it.
func (h *Handler) markAfterMerge(ctx context.Context, plan evidencePlan, listed repository.MediaReadModel) (private, exists bool, err error) {
	mediaID := listed.ID
	if replayDeletesOwner(plan, listed) {
		return false, false, nil
	}
	if plan.landed[mediaID] {
		return h.landedMark(ctx, mediaID)
	}
	if group, replayed := plan.replayed[mediaID]; replayed {
		if endsInDelete(group.events) {
			return false, false, nil
		}
		restriction, sets, err := privateMarkOf(group)
		if err != nil {
			return false, false, err
		}
		if sets {
			return restriction.IsPrivate(), true, nil
		}
	}
	item, err := h.readStore.GetMedia(ctx, domain.MainBranchID, mediaID)
	if err != nil {
		return false, false, fmt.Errorf("getting media %s on main: %w", mediaID, err)
	}
	if item == nil {
		return false, false, nil
	}
	return item.Restriction.IsPrivate(), true, nil
}

// replayDeletesOwner reports whether the replay deletes a media item's
// owner, which removes the item without a MediaDeleted. A person owner the
// replay merges into another (#834) hands the item to the survivor, so the
// survivor's delete removes it too, and so does a merge already on main whose
// projection a resume redoes (mediaMergedInto).
func replayDeletesOwner(plan evidencePlan, listed repository.MediaReadModel) bool {
	owners := []uuid.UUID{listed.EntityID}
	if survivor, merged := finalMergeSurvivor(listed.EntityID, plan.mediaMergedInto); merged && listed.EntityType == "person" {
		owners = append(owners, survivor)
	}
	for _, id := range owners {
		if owner, replayed := plan.replayed[id]; replayed && endsInDelete(owner.events) {
			return true
		}
	}
	return false
}

// landedMark returns the private mark main's log leaves a landed media item
// with. Main's read model may lag the log for a landed stream (the resume
// repairs it later), so the mark is read from the log, and the row only says
// whether the item is still there: an owner delete removes it without a
// MediaDeleted.
func (h *Handler) landedMark(ctx context.Context, mediaID uuid.UUID) (private, exists bool, err error) {
	events, err := h.readMainStreams(ctx, []uuid.UUID{mediaID})
	if err != nil {
		return false, false, err
	}
	onMain := streamGroup{streamID: mediaID, events: events[mediaID]}
	if endsInDelete(onMain.events) {
		return false, false, nil
	}
	item, err := h.readStore.GetMedia(ctx, domain.MainBranchID, mediaID)
	if err != nil {
		return false, false, fmt.Errorf("getting media %s on main: %w", mediaID, err)
	}
	if item == nil {
		return false, false, nil
	}
	restriction, sets, err := privateMarkOf(onMain)
	if err != nil {
		return false, false, err
	}
	if !sets {
		return item.Restriction.IsPrivate(), true, nil
	}
	return restriction.IsPrivate(), true, nil
}

// setsSameMark reports whether replaying other leaves its item with the
// private mark changed's replay sets, so including other keeps the group
// whole. A stream that cannot be read is not offered.
func setsSameMark(changed, other streamGroup) bool {
	want, wantSets, err := privateMarkOf(changed)
	if err != nil || !wantSets {
		return false
	}
	got, sets, err := privateMarkOf(other)
	return err == nil && sets && got.IsPrivate() == want.IsPrivate()
}

// privateMarkChangeOf returns the restriction the last private-mark change in
// a media stream's replay sets: a MediaUpdated that changes "restriction".
func privateMarkChangeOf(group streamGroup) (domain.Restriction, bool, error) {
	return lastRestriction(group, false)
}

// privateMarkOf returns the restriction a media stream's replay leaves its
// item with: the last MediaUpdated that changes it, or the MediaCreated that
// set it.
func privateMarkOf(group streamGroup) (domain.Restriction, bool, error) {
	return lastRestriction(group, true)
}

// lastRestriction reads a media stream's replay for the restriction it leaves
// set, reading a "restriction" change with the projector's own
// repository.ChangeText. withCreate also counts
// the restriction a MediaCreated sets.
func lastRestriction(group streamGroup, withCreate bool) (restriction domain.Restriction, sets bool, err error) {
	for _, evt := range group.events {
		switch {
		case evt.EventType == "MediaUpdated":
			var payload domain.MediaUpdated
			if err := json.Unmarshal(evt.Data, &payload); err != nil {
				return "", false, fmt.Errorf("decoding media update on stream %s: %w", evt.StreamID, err)
			}
			v, ok := payload.Changes["restriction"]
			if !ok {
				continue
			}
			if s, ok := repository.ChangeText(v); ok {
				restriction, sets = domain.Restriction(s), true
			}
		case withCreate && evt.EventType == "MediaCreated":
			var payload struct {
				Restriction domain.Restriction `json:"restriction"`
			}
			if err := json.Unmarshal(evt.Data, &payload); err != nil {
				return "", false, fmt.Errorf("decoding media create on stream %s: %w", evt.StreamID, err)
			}
			restriction, sets = payload.Restriction, true
		}
	}
	return restriction, sets, nil
}
