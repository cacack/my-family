package command

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// isMediaTagStream reports whether a stream type is a photo tag's (ADR-015).
func isMediaTagStream(streamType string) bool {
	return streamType == mediaTagStream
}

// tagPhotoOf folds a tag stream's replay: the photo a MediaTagCreated in it
// names (created), and whether it ends by deleting the tag.
func tagPhotoOf(group streamGroup) (mediaID uuid.UUID, created, deleted bool, err error) {
	for _, evt := range group.events {
		switch evt.EventType {
		case "MediaTagCreated":
			var payload struct {
				MediaID uuid.UUID `json:"media_id"`
			}
			if err := json.Unmarshal(evt.Data, &payload); err != nil {
				return uuid.Nil, false, false, fmt.Errorf("decoding media tag on stream %s: %w", evt.StreamID, err)
			}
			mediaID, created, deleted = payload.MediaID, true, false
		case "MediaTagDeleted":
			deleted = true
		}
	}
	return mediaID, created, deleted, nil
}

// checkTagPhotoSurvives refuses a replayed photo tag whose photo main will
// not have (ADR-015 §2), so the branch's tag is never dropped silently:
//
//   - a tag the branch created on a photo main has deleted, the replay
//     deletes, or a "main" resolution leaves out;
//   - an edit of a tag main no longer has: main's photo delete removed it
//     without an event on its stream, so the edit would land on nothing.
//
// A tag the replay ends by deleting is fine, and a stream with an undecided
// conflict is the conflict report's (main deleted the tag itself). Once that
// conflict is decided it never reaches here: "branch" is refused before the
// checks run (validateConflictResolutions) and "main" leaves the stream out.
func (h *Handler) checkTagPhotoSurvives(ctx context.Context, group streamGroup, plan evidencePlan, list *blockerList) error {
	if !isMediaTagStream(group.streamType) || plan.undecided[group.streamID] {
		return nil
	}
	mediaID, created, deleted, err := tagPhotoOf(group)
	if err != nil || deleted {
		return err
	}
	if !created {
		tag, err := h.readStore.GetMediaTag(ctx, domain.MainBranchID, group.streamID)
		if err != nil {
			return fmt.Errorf("checking media tag %s on main: %w", group.streamID, err)
		}
		if tag == nil {
			list.add(streamBlocker(group, BlockerMissingTagPhoto, group.streamID, "media_tag",
				"the branch edits photo tag %s, which main no longer has (its photo was deleted there)", group.streamID))
		}
		return nil
	}
	survives, err := h.tagPhotoSurvives(ctx, mediaID, plan)
	if err != nil || survives {
		return err
	}
	list.add(streamBlocker(group, BlockerMissingTagPhoto, mediaID, "media",
		"the branch's photo tag %s is on media %s, but that media will not exist on main "+
			"(deleted there or by the branch, or excluded by a \"main\" resolution)",
		group.streamID, mediaID))
	return nil
}

// tagPhotoSurvives reports whether main will have the photo once the replay
// is done: a replayed media stream decides it unless it deletes the item, or
// main has removed it since the claim; any other item is as main has it.
func (h *Handler) tagPhotoSurvives(ctx context.Context, mediaID uuid.UUID, plan evidencePlan) (bool, error) {
	if mediaGroup, ok := plan.replayed[mediaID]; ok {
		return !groupDeletes(mediaGroup, "MediaDeleted") && !plan.removed[mediaID], nil
	}
	item, err := h.readStore.GetMedia(ctx, domain.MainBranchID, mediaID)
	if err != nil {
		return false, fmt.Errorf("checking media %s on main: %w", mediaID, err)
	}
	return item != nil, nil
}

// tagPhotoGone reports whether main no longer has the photo of the tag events
// record: a photo's removal takes its tags' rows without writing to their
// streams.
func (h *Handler) tagPhotoGone(ctx context.Context, events []repository.StoredEvent, streamID uuid.UUID) (bool, error) {
	for i := len(events) - 1; i >= 0; i-- {
		if domain.CreatedEventType(events[i].EventType) != "MediaTagCreated" {
			continue
		}
		var payload struct {
			MediaID uuid.UUID `json:"media_id"`
		}
		if err := json.Unmarshal(events[i].Data, &payload); err != nil {
			return false, fmt.Errorf("decoding media tag on stream %s: %w", streamID, err)
		}
		photo, err := h.readStore.GetMedia(ctx, domain.MainBranchID, payload.MediaID)
		if err != nil {
			return false, fmt.Errorf("reading main media %s for media tag %s: %w", payload.MediaID, streamID, err)
		}
		return photo == nil, nil
	}
	return false, nil
}
