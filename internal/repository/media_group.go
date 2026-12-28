package repository

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// MediaGroupLister lists the items of a media group (ReadModelStore's
// ListMediaInGroup).
type MediaGroupLister interface {
	ListMediaInGroup(ctx context.Context, branchID domain.BranchID, groupID uuid.UUID) ([]MediaReadModel, error)
}

// SortMediaGroup orders the items of a media group oldest first, then by ID,
// so that a choice among them is the same on every read.
func SortMediaGroup(items []MediaReadModel) {
	slices.SortFunc(items, func(a, b MediaReadModel) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID.String(), b.ID.String()))
	})
}

// MediaContentHolder returns the item whose stored file m shows: m itself
// when it stores one, else the item of its media group that does. Linking an
// item to another owner copies it into the group without its bytes, so the
// file is stored once (#1868). It looks in branchID's view, then in main's,
// as a branch may not show the holder: a branch delete hides main's row,
// whose bytes stay, and a branch shadow taken before the link has no group.
// It returns nil when no item of the group stores a file. It sees only the
// items store lists: through the privacy decorator, a holder whose owner the
// viewer may not see is not listed, so the copy shows no file. This fails
// closed on purpose: do not look the holder up past the privacy filter
// (ADR-008, #2045).
func MediaContentHolder(ctx context.Context, store MediaGroupLister, branchID domain.BranchID, m *MediaReadModel) (*MediaReadModel, error) {
	if m.HasContent {
		return m, nil
	}
	if m.GroupID == nil {
		return nil, nil
	}
	views := []domain.BranchID{branchID}
	if branchID != domain.MainBranchID {
		views = append(views, domain.MainBranchID)
	}
	for _, view := range views {
		items, err := store.ListMediaInGroup(ctx, view, *m.GroupID)
		if err != nil {
			return nil, fmt.Errorf("listing media group: %w", err)
		}
		SortMediaGroup(items)
		for i := range items {
			if items[i].HasContent {
				return &items[i], nil
			}
		}
	}
	return nil, nil
}

// ShowGroupContent sets HasContent, HasThumbnail and the file facts
// (MimeType, Filename, FileSize) on each item of items that stores no file
// but whose media group does (MediaContentHolder), as it shows that file: a
// copy linked before the group stored one keeps the facts it copied then.
// A copy that shows no file gets FileSize 0: the size it copied from a holder
// the viewer may not see would tell that a hidden item stores the file
// (#2045). Each group is looked up once.
func ShowGroupContent(ctx context.Context, store MediaGroupLister, branchID domain.BranchID, items []MediaReadModel) error {
	holders := make(map[uuid.UUID]*MediaReadModel)
	for i := range items {
		m := &items[i]
		if m.HasContent || m.GroupID == nil {
			continue
		}
		holder, seen := holders[*m.GroupID]
		if !seen {
			var err error
			if holder, err = MediaContentHolder(ctx, store, branchID, m); err != nil {
				return err
			}
			holders[*m.GroupID] = holder
		}
		if holder == nil {
			m.FileSize = 0
			continue
		}
		m.HasContent = true
		m.HasThumbnail = holder.HasThumbnail
		m.MimeType, m.Filename, m.FileSize = holder.MimeType, holder.Filename, holder.FileSize
	}
	return nil
}

// MediaAwaitingFile returns those of items, all the media of one view, that
// show no stored file: neither they nor an item of their media group store
// one. mainItems is all the media of main's view, where a group's file may be
// when the view does not show it (MediaContentHolder).
func MediaAwaitingFile(items, mainItems []MediaReadModel) []MediaReadModel {
	stored := make(map[uuid.UUID]bool) // the groups that store a file
	for _, view := range [][]MediaReadModel{items, mainItems} {
		for i := range view {
			if view[i].HasContent && view[i].GroupID != nil {
				stored[*view[i].GroupID] = true
			}
		}
	}
	var awaiting []MediaReadModel
	for i := range items {
		if !items[i].HasContent && (items[i].GroupID == nil || !stored[*items[i].GroupID]) {
			awaiting = append(awaiting, items[i])
		}
	}
	return awaiting
}
