package repository

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// Photo tags (ADR-015). A tag is its own stream; the deletes of its photo,
// the photo's owner or its person reach it here, in the projection, writing
// nothing to the tag's stream (§2). A rebuild meets those deletes in the same
// global order as the first run, so it rebuilds the same tags.

func (p *Projector) projectMediaTagCreated(ctx context.Context, e domain.MediaTagCreated, version int64, branchID domain.BranchID) error {
	return p.readStore.SaveMediaTag(ctx, branchID, &MediaTagReadModel{
		ID:        e.TagID,
		MediaID:   e.MediaID,
		PersonID:  e.PersonID,
		Left:      e.Left,
		Top:       e.Top,
		Width:     e.Width,
		Height:    e.Height,
		Version:   version,
		CreatedAt: e.OccurredAt(),
		UpdatedAt: e.OccurredAt(),
	})
}

// projectMediaTagUpdated applies the changes to the tag. A tag whose row is
// gone (its photo was deleted) changes nothing.
func (p *Projector) projectMediaTagUpdated(ctx context.Context, e domain.MediaTagUpdated, version int64, branchID domain.BranchID) error {
	tag, err := p.readStore.GetMediaTag(ctx, branchID, e.TagID)
	if err != nil || tag == nil {
		return err
	}
	for key, value := range e.Changes {
		switch key {
		case "person_id":
			tag.PersonID = parseOptionalUUID(value)
		case "left", "top":
			v, ok := changeInt(value)
			if !ok {
				return fmt.Errorf("media tag %s change %q: unsupported value %v (%T)", e.TagID, key, value, value)
			}
			if key == "left" {
				tag.Left = v
			} else {
				tag.Top = v
			}
		case "width", "height":
			var size *int
			if value != nil {
				v, ok := changeInt(value)
				if !ok {
					return fmt.Errorf("media tag %s change %q: unsupported value %v (%T)", e.TagID, key, value, value)
				}
				size = &v
			}
			if key == "width" {
				tag.Width = size
			} else {
				tag.Height = size
			}
		default:
			slog.Warn("projection: ignoring unknown change key", "event", "MediaTagUpdated", "key", key)
		}
	}
	tag.Version = version
	tag.UpdatedAt = e.OccurredAt()
	return p.readStore.SaveMediaTag(ctx, branchID, tag)
}

func (p *Projector) projectMediaTagDeleted(ctx context.Context, e domain.MediaTagDeleted, branchID domain.BranchID) error {
	return p.readStore.DeleteMediaTag(ctx, branchID, e.TagID)
}

// deletePhotoTags deletes every tag on the photo mediaID, ahead of the
// photo's own delete.
func (p *Projector) deletePhotoTags(ctx context.Context, branchID domain.BranchID, mediaID uuid.UUID) error {
	tags, err := p.readStore.ListMediaTagsForMedia(ctx, branchID, mediaID)
	if err != nil {
		return fmt.Errorf("list tags of media %s: %w", mediaID, err)
	}
	for _, tag := range tags {
		if err := p.readStore.DeleteMediaTag(ctx, branchID, tag.ID); err != nil {
			return fmt.Errorf("delete tag %s of media %s: %w", tag.ID, mediaID, err)
		}
	}
	return nil
}

// deleteOwnerPhotoTags deletes the tags on every media item the owner holds,
// ahead of the owner's delete, which removes those items in the store.
func (p *Projector) deleteOwnerPhotoTags(ctx context.Context, branchID domain.BranchID, entityType string, entityID uuid.UUID) error {
	items, err := ListAllOn(ctx, branchID, 500, func(ctx context.Context, opts ListOptions) ([]MediaReadModel, int, error) {
		return p.readStore.ListMediaForEntity(ctx, entityType, entityID, opts)
	})
	if err != nil {
		return fmt.Errorf("list media of %s %s: %w", entityType, entityID, err)
	}
	for _, item := range items {
		if err := p.deletePhotoTags(ctx, branchID, item.ID); err != nil {
			return err
		}
	}
	return nil
}

// relinkPersonTags points every tag naming the person fromID at toID, or
// leaves it an unknown face when toID is nil. The tag's version is kept: no
// event on its stream changed it.
func (p *Projector) relinkPersonTags(ctx context.Context, branchID domain.BranchID, fromID uuid.UUID, toID *uuid.UUID) error {
	tags, err := p.readStore.ListMediaTagsForPerson(ctx, branchID, fromID)
	if err != nil {
		return fmt.Errorf("list tags of person %s: %w", fromID, err)
	}
	for i := range tags {
		tags[i].PersonID = toID
		if err := p.readStore.SaveMediaTag(ctx, branchID, &tags[i]); err != nil {
			return fmt.Errorf("re-link tag %s of person %s: %w", tags[i].ID, fromID, err)
		}
	}
	return nil
}
