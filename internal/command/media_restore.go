package command

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// ErrRestoreOwnerMissing refuses restoring a media item whose owner is gone
// and was not merged into anyone (#2077).
var ErrRestoreOwnerMissing = errors.New("cannot restore the media item: the person it belongs to no longer exists")

// ErrRestoreGroupGone refuses restoring a media item none of whose group is
// left: the group's file and shared fields went with it (#2077).
var ErrRestoreGroupGone = errors.New("cannot restore the media item: no copy of it is left to take its file from")

// ErrRollbackDeletedMedia is the ErrRollbackDeletedEntity of a media item that
// was deleted itself, not with its owner nor by a person merge: no other
// record's restore brings it back.
var ErrRollbackDeletedMedia = fmt.Errorf("%w: only a media item removed by merging two people can be restored", ErrRollbackDeletedEntity)

// restoreMedia restores an item a person merge dropped (#2077): a rollback of
// it to targetVersion, a version before the delete. The item comes back as it
// stood before the delete (MediaRestored), then takes targetVersion's fields
// as any rollback does (a MediaUpdated). Its owner and places under the
// owner's record go to the person the merge left, and the tags the delete
// removed come back on it as new tags, each person merged away named by the
// survivor and each person deleted since an unknown face (ADR-015 §2). It
// takes its group's current title, description and private mark, which
// edits since the merge gave only the items left (#1868), and is refused
// when no item of its group is left to hold its file. It does not take back
// the owner's profile photo mark, and the item the merge kept keeps the places
// and tags it took.
//
// The owner and the group are read from a replay of main's log, and the append
// is refused with repository.ErrMainMoved when main has moved since (as
// restoreDeleted's is), so no change to either comes between the check and the
// write. The restore points offer a restore by the same two conditions
// (mediaRestorable in the query package): change them together.
func (h *Handler) restoreMedia(ctx context.Context, deleted *repository.StoredEvent, targetVersion int64) (*RollbackResult, error) {
	mediaID := deleted.StreamID
	changes, err := h.rollbackService.ComputeRollbackChanges(ctx, "Media", mediaID, targetVersion)
	if err != nil {
		return nil, fmt.Errorf("computing rollback changes: %w", err)
	}
	if !changes.IsRecreation {
		return nil, ErrRollbackInvalidVersion // the version is itself a delete
	}
	delete(changes.Changes, "profile_photo")
	events, err := h.mainStream(ctx, mediaID)
	if err != nil {
		return nil, err
	}
	if events[len(events)-1].Version != deleted.Version {
		return nil, repository.ErrConcurrencyConflict // changed since the rollback began
	}
	events = events[:len(events)-1]

	leave, err := h.restores.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	main, err := h.replayMainThrough(ctx, func(_ *mainReplay, _ *repository.StoredEvent, _ domain.Event, project func() error) error {
		return project()
	})
	if err != nil {
		return nil, fmt.Errorf("replaying the log: %w", err)
	}

	scratch := newRestoreScratch(main)
	if err := scratch.replay(ctx, events); err != nil {
		return nil, err
	}
	item, err := scratch.GetMedia(ctx, domain.MainBranchID, mediaID)
	if err != nil {
		return nil, fmt.Errorf("rebuilding media %s before its delete: %w", mediaID, err)
	}
	if item == nil {
		return nil, fmt.Errorf("rebuilding media %s before its delete: %w", mediaID, query.ErrNoEvents)
	}
	owner, err := query.LivePerson(ctx, main, main.merges, &item.EntityID)
	if err != nil {
		return nil, err
	}
	if item.EntityType != "person" || owner == nil {
		return nil, fmt.Errorf("%w: %s %s", ErrRestoreOwnerMissing, item.EntityType, item.EntityID)
	}
	group, err := mediaGroupLeft(ctx, main, item)
	if err != nil {
		return nil, err
	}
	item.Title, item.Description, item.Restriction = group[0].Title, group[0].Description, group[0].Restriction

	mediaEvents := []domain.Event{restoredItem(item, *owner)}
	var related []streamWrite
	if len(changes.Changes) > 0 {
		mediaEvents = append(mediaEvents, domain.NewMediaUpdated(mediaID, changes.Changes))
		model := &repository.MediaReadModel{ID: mediaID, EntityType: item.EntityType, EntityID: *owner, GroupID: item.GroupID}
		// The group's writes are planned on the replay too.
		planner := *h
		planner.readStore = main
		if related, err = planner.mediaRollbackWrites(ctx, model, changes.Changes); err != nil {
			return nil, err
		}
	}
	related = holdMediaGroup(group, related)

	tagWrites, err := h.restoredTagWrites(ctx, scratch, main, mediaID, previousDelete(events))
	if err != nil {
		return nil, err
	}
	writes := []streamWrite{{streamID: mediaID, streamType: "Media", events: mediaEvents, expectedVersion: deleted.Version}}
	writes = append(append(writes, related...), tagWrites...)
	versions, err := h.executeStreamsWith(ctx, []repository.AppendOption{repository.ExpectMainHead(main.head)}, writes...)
	if err != nil {
		return nil, fmt.Errorf("executing restore: %w", err)
	}
	return &RollbackResult{EntityID: mediaID, EntityType: "Media", NewVersion: versions[0], Changes: changes.Changes}, nil
}

// holdMediaGroup returns writes with one to the item of group that stores its
// file, unless they have one: it records the group on that item again, as
// every link does (LinkMedia). A change to the group that was planned before
// the restore, such as the delete of the item or its owner (ownerDeleteWrites)
// or a new private mark, then conflicts on the item's version instead of
// missing the restored one.
func holdMediaGroup(group []repository.MediaReadModel, writes []streamWrite) []streamWrite {
	holder := group[0]
	if i := slices.IndexFunc(group, func(m repository.MediaReadModel) bool { return m.HasContent }); i >= 0 {
		holder = group[i]
	}
	if slices.ContainsFunc(writes, func(w streamWrite) bool { return w.streamID == holder.ID }) {
		return writes
	}
	return append(writes, holdGroupWrite(holder))
}

// holdGroupWrite returns a write that records on item, which has a media
// group, the group it is already in. It changes no field, but any other write
// planned on item's version conflicts with it.
func holdGroupWrite(item repository.MediaReadModel) streamWrite {
	return streamWrite{
		streamID: item.ID, streamType: "Media",
		events:          []domain.Event{domain.NewMediaUpdated(item.ID, map[string]any{"group_id": item.GroupID.String()})},
		expectedVersion: item.Version,
	}
}

// mainStream returns the stream's main events in version order.
func (h *Handler) mainStream(ctx context.Context, streamID uuid.UUID) ([]repository.StoredEvent, error) {
	return query.ReadMainStream(ctx, h.eventStore, streamID)
}

// previousDelete returns the log position of the last delete in events, or 0.
// The tags an earlier delete removed (with no tag event, ADR-015 §2) are not
// the item's since: a restore after it put them back as new tags.
func previousDelete(events []repository.StoredEvent) int64 {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].EventType == "MediaDeleted" {
			return events[i].Position
		}
	}
	return 0
}

// mediaGroupLeft returns the items of item's group that store's main has left,
// or refuses with ErrRestoreGroupGone when there is none.
func mediaGroupLeft(ctx context.Context, store repository.ReadModelStore, item *repository.MediaReadModel) ([]repository.MediaReadModel, error) {
	if item.GroupID == nil {
		return nil, fmt.Errorf("%w: media %s has no group", ErrRestoreGroupGone, item.ID)
	}
	items, err := store.ListMediaInGroup(ctx, domain.MainBranchID, *item.GroupID)
	if err != nil {
		return nil, fmt.Errorf("listing media group: %w", err)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("%w: group %s", ErrRestoreGroupGone, *item.GroupID)
	}
	return items, nil
}

// restoredItem returns the MediaRestored that brings item back owned by
// owner: a place on the record of the person merged away is on owner's.
func restoredItem(item *repository.MediaReadModel, owner uuid.UUID) domain.MediaRestored {
	places := item.Places()
	for i, place := range places {
		if place.FactID != nil && *place.FactID == item.EntityID {
			places[i].FactID = &owner
		}
	}
	return domain.NewMediaRestored(domain.MediaCreated{
		MediaID: item.ID, EntityType: item.EntityType, EntityID: owner,
		Title: item.Title, Description: item.Description,
		MimeType: item.MimeType, MediaType: item.MediaType, Filename: item.Filename, FileSize: item.FileSize,
		GedcomXref: item.GedcomXref,
		CropLeft:   item.CropLeft, CropTop: item.CropTop, CropWidth: item.CropWidth, CropHeight: item.CropHeight,
		Files: item.Files, Format: item.Format, Translations: item.Translations,
		Restriction: item.Restriction, GroupID: item.GroupID,
		FactType: places[0].FactType, FactID: places[0].FactID, CitationID: places[0].CitationID,
		MorePlaces:  places[1:],
		ExternalIDs: item.ExternalIDs, Date: genDateOf(item.DateRaw),
	})
}

// restoredTagWrites returns the writes that put back on mediaID the tags its
// delete removed, rebuilt in scratch from their own streams written after
// position since (previousDelete), each as a new tag naming the person as
// query.LivePerson resolves them in main. It scans main's tag events in full:
// the update and delete of a tag do not name its item.
func (h *Handler) restoredTagWrites(ctx context.Context, scratch *restoreScratch, main *mainReplay, mediaID uuid.UUID, since int64) ([]streamWrite, error) {
	var tagEvents []repository.StoredEvent
	err := query.EachMainEvent(ctx, h.eventStore, []string{"MediaTagCreated", "MediaTagUpdated", "MediaTagDeleted"}, func(e repository.StoredEvent) error {
		if e.Position > since {
			tagEvents = append(tagEvents, e)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := scratch.replay(ctx, tagEvents); err != nil {
		return nil, err
	}
	tags, err := scratch.ListMediaTagsForMedia(ctx, domain.MainBranchID, mediaID)
	if err != nil {
		return nil, fmt.Errorf("listing tags of media %s: %w", mediaID, err)
	}
	writes := make([]streamWrite, 0, len(tags))
	for _, t := range tags {
		person, err := query.LivePerson(ctx, main, main.merges, t.PersonID)
		if err != nil {
			return nil, err
		}
		tag := domain.NewMediaTag(mediaID, person, t.Left, t.Top, t.Width, t.Height)
		writes = append(writes, streamWrite{
			streamID: tag.ID, streamType: mediaTagStream,
			events: []domain.Event{domain.NewMediaTagCreated(tag)}, expectedVersion: -1,
		})
	}
	return writes, nil
}

// mergedInto is query.MergedInto on the handler's log.
func (h *Handler) mergedInto(ctx context.Context) (map[uuid.UUID]uuid.UUID, error) {
	return query.MergedInto(ctx, h.eventStore)
}

// restoreScratch is an in-memory read model that restoreMedia replays a
// deleted item's events into, to see the item as it stood before the delete.
// Life events and attributes are read from live, main as it is now: whether a
// place's fact still exists is decided as of now, as the projector of a
// restore decides it (projectMediaRestored).
type restoreScratch struct {
	*memory.ReadModelStore
	live repository.ReadModelStore
}

func newRestoreScratch(live repository.ReadModelStore) *restoreScratch {
	return &restoreScratch{ReadModelStore: memory.NewReadModelStore(), live: live}
}

// GetEvent reads the life event from the live store's main.
func (s *restoreScratch) GetEvent(ctx context.Context, _ domain.BranchID, id uuid.UUID) (*repository.EventReadModel, error) {
	return s.live.GetEvent(ctx, domain.MainBranchID, id)
}

// GetAttribute reads the attribute from the live store's main.
func (s *restoreScratch) GetAttribute(ctx context.Context, _ domain.BranchID, id uuid.UUID) (*repository.AttributeReadModel, error) {
	return s.live.GetAttribute(ctx, domain.MainBranchID, id)
}

// replay projects events into the scratch store on main.
func (s *restoreScratch) replay(ctx context.Context, events []repository.StoredEvent) error {
	projector := repository.NewProjector(s, nil)
	for _, e := range events {
		decoded, err := e.DecodeEvent()
		if err != nil {
			return fmt.Errorf("decoding %s: %w", e.EventType, err)
		}
		if err := projector.Project(ctx, decoded, e.Version, domain.MainBranchID); err != nil {
			return fmt.Errorf("replaying %s: %w", e.EventType, err)
		}
	}
	return nil
}
