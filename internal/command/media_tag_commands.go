package command

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/media"
	"github.com/cacack/my-family/internal/repository"
)

// ErrMediaTagNotFound is returned when a photo tag does not exist.
var ErrMediaTagNotFound = errors.New("media tag not found")

// mediaTagStream is the stream type of a photo tag (ADR-015).
const mediaTagStream = "MediaTag"

// CreateMediaTagInput contains the data for tagging a photo (ADR-015).
type CreateMediaTagInput struct {
	MediaID  uuid.UUID
	PersonID *uuid.UUID // nil for an unknown face
	Left     int
	Top      int
	Width    *int // nil: to the image's right edge
	Height   *int // nil: to the image's bottom edge
}

// CreateMediaTagResult contains the result of tagging a photo.
type CreateMediaTagResult struct {
	ID      uuid.UUID
	Version int64
}

// CreateMediaTag draws a box on a photo, naming the person in it or no one.
// The photo must exist on the handler's branch (ErrMediaNotFound) and be an
// image; the person, when given, must exist there; and the box must lie
// inside the image when the item holds its bytes (ErrInvalidInput).
func (h *Handler) CreateMediaTag(ctx context.Context, input CreateMediaTagInput) (*CreateMediaTagResult, error) {
	tag := domain.NewMediaTag(input.MediaID, input.PersonID, input.Left, input.Top, input.Width, input.Height)
	if err := h.checkMediaTag(ctx, tag); err != nil {
		return nil, err
	}
	version, err := h.execute(ctx, tag.ID.String(), mediaTagStream, []domain.Event{domain.NewMediaTagCreated(tag)}, -1)
	if err != nil {
		return nil, fmt.Errorf("executing create media tag command: %w", err)
	}
	return &CreateMediaTagResult{ID: tag.ID, Version: version}, nil
}

// UpdateMediaTagInput contains the changes to a photo tag. A field left
// omitted is unchanged; clearing PersonID leaves an unknown face, clearing
// Width or Height runs the box to the image's edge.
type UpdateMediaTagInput struct {
	ID       uuid.UUID
	PersonID Patch[uuid.UUID]
	Left     *int // required: cannot be cleared
	Top      *int // required: cannot be cleared
	Width    Patch[int]
	Height   Patch[int]
	Version  int64 // Required for optimistic locking
}

// UpdateMediaTagResult contains the result of updating a photo tag.
type UpdateMediaTagResult struct {
	Version int64
}

// UpdateMediaTag moves or resizes a tag's box, or changes or clears its
// person, under the rules CreateMediaTag checks.
func (h *Handler) UpdateMediaTag(ctx context.Context, input UpdateMediaTagInput) (*UpdateMediaTagResult, error) {
	current, err := h.readStore.GetMediaTag(ctx, h.branchID, input.ID)
	if err != nil {
		return nil, fmt.Errorf("getting media tag: %w", err)
	}
	if current == nil {
		return nil, ErrMediaTagNotFound
	}
	if current.Version != input.Version {
		return nil, repository.ErrConcurrencyConflict
	}

	changes := make(map[string]any)
	recordIDChange(changes, "person_id", input.PersonID, current.PersonID)
	if input.Left != nil && *input.Left != current.Left {
		changes["left"] = *input.Left
	}
	if input.Top != nil && *input.Top != current.Top {
		changes["top"] = *input.Top
	}
	recordOptionalChange(changes, "width", input.Width, current.Width)
	recordOptionalChange(changes, "height", input.Height, current.Height)
	if len(changes) == 0 {
		return &UpdateMediaTagResult{Version: current.Version}, nil
	}

	updated := domain.MediaTag{
		ID: current.ID, MediaID: current.MediaID, PersonID: current.PersonID,
		Left: current.Left, Top: current.Top, Width: current.Width, Height: current.Height,
	}
	if !input.PersonID.Omitted() {
		updated.PersonID = nil
		if id, ok := input.PersonID.Value(); ok {
			updated.PersonID = &id
		}
	}
	if input.Left != nil {
		updated.Left = *input.Left
	}
	if input.Top != nil {
		updated.Top = *input.Top
	}
	updated.Width = patchedInt(input.Width, updated.Width)
	updated.Height = patchedInt(input.Height, updated.Height)
	if err := h.checkMediaTag(ctx, &updated); err != nil {
		return nil, err
	}

	event := domain.NewMediaTagUpdated(input.ID, changes)
	version, err := h.execute(ctx, input.ID.String(), mediaTagStream, []domain.Event{event}, input.Version)
	if err != nil {
		return nil, fmt.Errorf("executing update media tag command: %w", err)
	}
	return &UpdateMediaTagResult{Version: version}, nil
}

// DeleteMediaTag removes a tag from its photo.
func (h *Handler) DeleteMediaTag(ctx context.Context, id uuid.UUID, version int64, reason string) error {
	current, err := h.readStore.GetMediaTag(ctx, h.branchID, id)
	if err != nil {
		return fmt.Errorf("getting media tag: %w", err)
	}
	if current == nil {
		return ErrMediaTagNotFound
	}
	if current.Version != version {
		return repository.ErrConcurrencyConflict
	}
	if _, err := h.execute(ctx, id.String(), mediaTagStream, []domain.Event{domain.NewMediaTagDeleted(id, reason)}, version); err != nil {
		return fmt.Errorf("executing delete media tag command: %w", err)
	}
	return nil
}

// patchedInt returns an optional integer after the update p.
func patchedInt(p Patch[int], current *int) *int {
	switch {
	case p.Cleared():
		return nil
	case p.Omitted():
		return current
	}
	v, _ := p.Value()
	return &v
}

// checkMediaTag checks a tag as ADR-015 §1 states: its own rules, its photo
// (on the handler's branch, an image), its person, and its box against the
// image when the item holds its bytes.
func (h *Handler) checkMediaTag(ctx context.Context, tag *domain.MediaTag) error {
	if err := tag.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	photo, err := h.readStore.GetMediaWithData(ctx, h.branchID, tag.MediaID)
	if err != nil {
		return fmt.Errorf("getting media: %w", err)
	}
	if photo == nil {
		return ErrMediaNotFound
	}
	image, err := h.isImage(ctx, photo)
	if err != nil {
		return err
	}
	if !image {
		return fmt.Errorf("%w: media %s is not an image", ErrInvalidInput, tag.MediaID)
	}
	if tag.PersonID != nil {
		person, err := h.readStore.GetPerson(ctx, h.branchID, *tag.PersonID)
		if err != nil {
			return fmt.Errorf("verifying person: %w", err)
		}
		if person == nil {
			return fmt.Errorf("%w: person %s not found", ErrInvalidInput, *tag.PersonID)
		}
	}
	data, err := h.mediaBytes(photo)
	if err != nil {
		return fmt.Errorf("reading media %s: %w", photo.ID, err)
	}
	if width, height, ok := media.ImageSize(data); ok {
		if err := tag.FitsImage(width, height); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
	}
	return nil
}
