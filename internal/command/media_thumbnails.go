package command

import (
	"bytes"
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/media"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/repository"
)

// RegenerateThumbnailsResult is what RegenerateSidewaysThumbnails did.
type RegenerateThumbnailsResult struct {
	// Regenerated is how many items got a new thumbnail.
	Regenerated int
	// MissingFiles are the JPEG, PNG and TIFF items whose file is missing from the media
	// directory, or damaged there.
	MissingFiles []uuid.UUID
	// Failed are the items stored sideways no thumbnail could be made of.
	Failed []uuid.UUID
	// OnBranches is how many items that need a new thumbnail only an open
	// research branch shows. They are left as they are.
	OnBranches int
}

// thumbnailState is what a look at an item's stored file says of its thumbnail.
type thumbnailState int

const (
	thumbnailCurrent thumbnailState = iota // nothing to do
	thumbnailStale
	thumbnailFileMissing
	thumbnailFailed
)

// RegenerateSidewaysThumbnails makes the thumbnail of every JPEG, PNG and TIFF on
// main that is stored sideways (Orientation 5 to 8) again from its file, turned
// upright, as an upload has done since #2024, #2036 for a PNG and #2251 for a TIFF (#2029). It appends a
// MediaThumbnailRegenerated to each item whose thumbnail is not upright, so
// running it again appends nothing and finishes a run that stopped. (Only a
// square thumbnail can be made again by a build that encodes it differently;
// see thumbnailUpright.)
//
// It decides from the read model, so the caller makes sure that is in step with
// the log, and that nothing else writes meanwhile. An item only a branch shows
// is counted, not changed: the event is mainline-only, so such an item gets its
// thumbnail once the branch is merged and this runs again.
func (h *Handler) RegenerateSidewaysThumbnails(ctx context.Context) (RegenerateThumbnailsResult, error) {
	var result RegenerateThumbnailsResult
	if !h.branchID.IsMain() {
		return result, fmt.Errorf("%w: MediaThumbnailRegenerated", ErrEventTypeNotBranchAware)
	}
	items, err := h.readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil {
		return result, fmt.Errorf("listing media: %w", err)
	}
	onMain := make(map[uuid.UUID]bool, len(items))
	for i := range items {
		onMain[items[i].ID] = true
		state, thumbnail, err := h.checkThumbnail(ctx, domain.MainBranchID, &items[i])
		if err != nil {
			return result, err
		}
		switch state {
		case thumbnailFileMissing:
			result.MissingFiles = append(result.MissingFiles, items[i].ID)
		case thumbnailFailed:
			result.Failed = append(result.Failed, items[i].ID)
		case thumbnailStale:
			event := domain.NewMediaThumbnailRegenerated(items[i].ID, thumbnail)
			if _, err := h.execute(ctx, items[i].ID.String(), "Media", []domain.Event{event}, items[i].Version); err != nil {
				return result, fmt.Errorf("replacing the thumbnail of media %s: %w", items[i].ID, err)
			}
			result.Regenerated++
		}
	}
	result.OnBranches, err = h.countStaleOnBranches(ctx, onMain)
	return result, err
}

// countStaleOnBranches counts the items not in onMain that an active branch
// shows with a thumbnail to be made again.
func (h *Handler) countStaleOnBranches(ctx context.Context, onMain map[uuid.UUID]bool) (int, error) {
	if h.branchStore == nil {
		return 0, nil
	}
	branches, err := h.branchStore.List(ctx)
	if err != nil {
		return 0, fmt.Errorf("listing branches: %w", err)
	}
	seen := make(map[uuid.UUID]bool)
	count := 0
	for _, b := range branches {
		if b.Status != domain.BranchStatusActive {
			continue
		}
		items, err := h.readStore.ListAllMedia(ctx, domain.BranchID(b.ID))
		if err != nil {
			return 0, fmt.Errorf("listing media of branch %s: %w", b.ID, err)
		}
		for i := range items {
			if onMain[items[i].ID] || seen[items[i].ID] {
				continue
			}
			seen[items[i].ID] = true
			state, _, err := h.checkThumbnail(ctx, domain.BranchID(b.ID), &items[i])
			if err != nil {
				return 0, err
			}
			if state == thumbnailStale {
				count++
			}
		}
	}
	return count, nil
}

// thumbnailUpright reports whether shown, the thumbnail of a photo stored
// sideways, is as upright as want, which its file gives now. The two have the
// same sides then, and swapped ones otherwise. Equal bytes would ask too much:
// another build may encode the same picture differently. They have to decide
// for a square, whose sides say nothing.
func thumbnailUpright(shown, want []byte) bool {
	shownW, shownH, _ := media.ImageSize(shown)
	wantW, wantH, _ := media.ImageSize(want)
	if wantW != wantH {
		return shownW == wantW && shownH == wantH
	}
	return bytes.Equal(shown, want)
}

// checkThumbnail looks whether item's thumbnail is upright, and returns the one
// its file gives now when it is not. Only a JPEG, PNG or TIFF stored sideways is looked at.
func (h *Handler) checkThumbnail(ctx context.Context, branchID domain.BranchID, item *repository.MediaReadModel) (thumbnailState, []byte, error) {
	if err := ctx.Err(); err != nil {
		return thumbnailCurrent, nil, err
	}
	if !item.HasContent {
		return thumbnailCurrent, nil, nil
	}
	switch item.MimeType {
	case "image/jpeg", "image/png", "image/tiff":
	default:
		return thumbnailCurrent, nil, nil
	}
	stored, err := h.readStore.GetMediaWithData(ctx, branchID, item.ID)
	if err != nil {
		return thumbnailCurrent, nil, fmt.Errorf("reading media %s: %w", item.ID, err)
	}
	if stored == nil {
		return thumbnailCurrent, nil, nil
	}
	file, err := h.mediaBytes(stored)
	if err != nil {
		return thumbnailCurrent, nil, fmt.Errorf("reading the file of media %s: %w", item.ID, err)
	}
	if len(file) == 0 || (stored.ContentHash != "" && mediafiles.Hash(file) != stored.ContentHash) {
		return thumbnailFileMissing, nil, nil
	}
	if !media.StoredSideways(file) {
		return thumbnailCurrent, nil, nil
	}
	thumbnail, err := media.GenerateThumbnail(file, media.DefaultThumbnailOptions())
	if err != nil || len(thumbnail) == 0 {
		return thumbnailFailed, nil, nil //nolint:nilerr // reported as an item with no thumbnail, as an upload is stored without one
	}
	shown, err := h.readStore.GetMediaThumbnail(ctx, branchID, item.ID)
	if err != nil {
		return thumbnailCurrent, nil, fmt.Errorf("reading the thumbnail of media %s: %w", item.ID, err)
	}
	current, err := h.mediaBytes(&repository.MediaReadModel{FileData: shown.Data, ContentHash: shown.Hash})
	if err != nil {
		return thumbnailCurrent, nil, fmt.Errorf("reading the thumbnail of media %s: %w", item.ID, err)
	}
	if thumbnailUpright(current, thumbnail) || shown.Hash == mediafiles.Hash(thumbnail) {
		return thumbnailCurrent, nil, nil
	}
	return thumbnailStale, thumbnail, nil
}
