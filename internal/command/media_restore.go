package command

import (
	"cmp"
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
var ErrRestoreOwnerMissing = errors.New("cannot restore media: its owner no longer exists")

// ErrRestoreGroupGone refuses restoring a media item none of whose group is
// left: the group's file and shared fields went with it (#2077).
var ErrRestoreGroupGone = errors.New("cannot restore media: no item of its group remains")

// restorePageSize is the page size restoreMedia reads the log in.
const restorePageSize = 500

// restoreMedia restores an item a person merge dropped (#2077): a rollback of
// it to targetVersion, a version before the delete. The item comes back as it
// stood before the delete (MediaRestored), then takes targetVersion's fields
// as any rollback does (a MediaUpdated). Its owner and places under the
// owner's record go to the person the merge left, and the tags the delete
// removed come back on it as new tags, each person merged away named by the
// survivor and each person deleted since an unknown face (ADR-015 §2). It
// takes its group's current title, description and private mark, which
// edits since the merge gave only the items left (#1868), and is refused
// when no item of its group is left to hold its file. It does not take back the owner's profile photo mark, and the item the merge
// kept keeps the places and tags it took. Any other deleted item is refused,
// as before.
func (h *Handler) restoreMedia(ctx context.Context, mediaID uuid.UUID, targetVersion int64) (*RollbackResult, error) {
	if !h.branchID.IsMain() {
		return nil, ErrRollbackNotBranchScoped
	}
	if targetVersion < 1 {
		return nil, ErrRollbackInvalidVersion
	}
	events, err := h.mainStream(ctx, mediaID)
	if err != nil {
		return nil, err
	}
	deleted := events[len(events)-1]
	restorable, err := query.IsRestorableDelete(deleted)
	if err != nil {
		return nil, err
	}
	if !restorable {
		return nil, ErrRollbackDeletedEntity
	}
	if targetVersion >= deleted.Version {
		return nil, ErrRollbackInvalidVersion
	}

	scratch := newRestoreScratch(h.readStore)
	if err := scratch.replay(ctx, events[:len(events)-1]); err != nil {
		return nil, err
	}
	item, err := scratch.GetMedia(ctx, domain.MainBranchID, mediaID)
	if err != nil {
		return nil, fmt.Errorf("rebuilding media %s before its delete: %w", mediaID, err)
	}
	if item == nil {
		return nil, fmt.Errorf("rebuilding media %s before its delete: %w", mediaID, query.ErrNoEvents)
	}
	merges, err := h.mergedInto(ctx)
	if err != nil {
		return nil, err
	}
	owner, err := h.livePerson(ctx, merges, &item.EntityID)
	if err != nil {
		return nil, err
	}
	if item.EntityType != "person" || owner == nil {
		return nil, fmt.Errorf("%w: %s %s", ErrRestoreOwnerMissing, item.EntityType, item.EntityID)
	}
	if err := h.takeGroupFields(ctx, item); err != nil {
		return nil, err
	}
	restored := restoredItem(item, *owner)

	changes, err := h.rollbackService.ComputeRollbackChanges(ctx, "Media", mediaID, targetVersion)
	if err != nil {
		return nil, fmt.Errorf("computing rollback changes: %w", err)
	}
	delete(changes.Changes, "profile_photo")
	mediaEvents := []domain.Event{restored}
	var related []streamWrite
	if len(changes.Changes) > 0 {
		mediaEvents = append(mediaEvents, domain.NewMediaUpdated(mediaID, changes.Changes))
		model := &repository.MediaReadModel{ID: mediaID, EntityType: item.EntityType, EntityID: *owner, GroupID: item.GroupID}
		if related, err = h.mediaRollbackWrites(ctx, model, changes.Changes); err != nil {
			return nil, err
		}
	}

	tagWrites, err := h.restoredTagWrites(ctx, scratch, merges, mediaID, previousDelete(events[:len(events)-1]))
	if err != nil {
		return nil, err
	}
	writes := []streamWrite{{streamID: mediaID, streamType: "Media", events: mediaEvents, expectedVersion: deleted.Version}}
	writes = append(append(writes, related...), tagWrites...)
	versions, err := h.executeStreams(ctx, writes...)
	if err != nil {
		return nil, fmt.Errorf("executing restore: %w", err)
	}
	return &RollbackResult{EntityID: mediaID, EntityType: "Media", NewVersion: versions[0], Changes: changes.Changes}, nil
}

// mainStream returns the stream's main events in version order.
func (h *Handler) mainStream(ctx context.Context, streamID uuid.UUID) ([]repository.StoredEvent, error) {
	events, err := h.eventStore.ReadStream(ctx, streamID)
	if err != nil && !errors.Is(err, repository.ErrStreamNotFound) {
		return nil, fmt.Errorf("reading event stream: %w", err)
	}
	events = slices.DeleteFunc(events, func(e repository.StoredEvent) bool { return !e.BranchID.IsMain() })
	if len(events) == 0 {
		return nil, query.ErrNoEvents
	}
	slices.SortFunc(events, func(a, b repository.StoredEvent) int { return cmp.Compare(a.Version, b.Version) })
	return events, nil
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

// takeGroupFields gives item its group's current title, description and
// private mark, read from an item of the group left on main, or refuses with
// ErrRestoreGroupGone when none is left.
func (h *Handler) takeGroupFields(ctx context.Context, item *repository.MediaReadModel) error {
	if item.GroupID == nil {
		return fmt.Errorf("%w: media %s has no group", ErrRestoreGroupGone, item.ID)
	}
	items, err := h.readStore.ListMediaInGroup(ctx, domain.MainBranchID, *item.GroupID)
	if err != nil {
		return fmt.Errorf("listing media group: %w", err)
	}
	if len(items) == 0 {
		return fmt.Errorf("%w: group %s", ErrRestoreGroupGone, *item.GroupID)
	}
	item.Title, item.Description, item.Restriction = items[0].Title, items[0].Description, items[0].Restriction
	return nil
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
		MorePlaces: places[1:],
	})
}

// restoredTagWrites returns the writes that put back on mediaID the tags its
// delete removed, rebuilt in scratch from their own streams written after
// position since (previousDelete), each as a new tag naming the person as
// livePerson resolves them. It scans main's tag events in full: the update
// and delete of a tag do not name its item.
func (h *Handler) restoredTagWrites(ctx context.Context, scratch *restoreScratch, merges map[uuid.UUID]uuid.UUID, mediaID uuid.UUID, since int64) ([]streamWrite, error) {
	var tagEvents []repository.StoredEvent
	err := h.eachMainEvent(ctx, []string{"MediaTagCreated", "MediaTagUpdated", "MediaTagDeleted"}, func(e repository.StoredEvent) error {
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
		person, err := h.livePerson(ctx, merges, t.PersonID)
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

// mergedInto maps each person a person merge on main folded away to the
// person they were merged into.
func (h *Handler) mergedInto(ctx context.Context) (map[uuid.UUID]uuid.UUID, error) {
	merges := make(map[uuid.UUID]uuid.UUID)
	err := h.eachMainEvent(ctx, []string{"PersonMerged"}, func(e repository.StoredEvent) error {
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

// livePerson returns the person on main that id names now: id itself, or the
// person it was merged into, followed through later merges, or nil when that
// person is gone (or id is nil).
func (h *Handler) livePerson(ctx context.Context, merges map[uuid.UUID]uuid.UUID, id *uuid.UUID) (*uuid.UUID, error) {
	for hops := 0; id != nil && hops <= len(merges); hops++ {
		p, err := h.readStore.GetPerson(ctx, domain.MainBranchID, *id)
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

// eachMainEvent calls fn for each of main's own events of the given types, in
// log order.
func (h *Handler) eachMainEvent(ctx context.Context, types []string, fn func(repository.StoredEvent) error) error {
	q := repository.GlobalHistoryQuery{
		IncludeEventTypes: types, BranchID: &domain.MainBranchID, SkipTotal: true, Limit: restorePageSize,
	}
	for {
		page, err := h.eventStore.ReadGlobalHistory(ctx, q)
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

// restoreScratch is an in-memory read model that restoreMedia replays a
// deleted item's events into, to see the item as it stood before the delete.
// Life events and attributes are read from the live store: whether a place's
// fact still exists is decided as of now, as the projector of a restore
// decides it (projectMediaRestored).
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
