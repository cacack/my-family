package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/media"
	"github.com/cacack/my-family/internal/repository"
)

// Media command errors.
var (
	ErrMediaNotFound = errors.New("media not found")
	// ErrMediaHasContent refuses attaching a file to an item that already
	// stores one (#1504): replacing content is not supported.
	ErrMediaHasContent = errors.New("media already has content")
)

// Allowed MIME types for upload.
var allowedMimeTypes = map[string]bool{
	"image/jpeg":      true,
	"image/png":       true,
	"image/gif":       true,
	"image/webp":      true,
	"application/pdf": true,
	"image/tiff":      true,
}

// UploadMediaInput contains the data for uploading new media.
type UploadMediaInput struct {
	EntityType  string // "person", "family", "source"
	EntityID    uuid.UUID
	Title       string
	Description string
	MediaType   string // "photo", "document", etc.
	Filename    string
	FileData    []byte
	Private     bool // creates the media private
	// ProfilePhoto makes the new item its owner's profile photo (#1924),
	// clearing the one they had, as UpdateMedia does (#1871).
	ProfilePhoto bool
}

// UploadMediaResult contains the result of uploading media.
type UploadMediaResult struct {
	ID      uuid.UUID
	Version int64
}

// UploadMedia creates a new media record with optional thumbnail generation.
func (h *Handler) UploadMedia(ctx context.Context, input UploadMediaInput) (*UploadMediaResult, error) {
	// Validate required fields
	if input.Title == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalidInput)
	}
	if input.EntityID == uuid.Nil {
		return nil, fmt.Errorf("%w: entity_id is required", ErrInvalidInput)
	}
	mimeType, thumbnail, err := inspectMediaContent(input.FileData)
	if err != nil {
		return nil, err
	}

	// Create media entity
	m := domain.NewMedia(input.Title, input.EntityType, input.EntityID)
	m.Description = input.Description
	m.MimeType = mimeType
	m.MediaType = domain.MediaType(input.MediaType)
	m.Filename = input.Filename
	m.FileSize = int64(len(input.FileData))
	m.FileData = input.FileData
	m.ThumbnailData = thumbnail
	m.ProfilePhoto = input.ProfilePhoto

	// Validate media
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	// Create event
	event := domain.NewMediaCreated(m)
	event.Restriction = createdRestriction(input.Private)

	writes := []streamWrite{{streamID: m.ID, streamType: "Media", events: []domain.Event{event}, expectedVersion: -1}}
	// A new profile photo clears the owner's other in the same transaction.
	if m.ProfilePhoto {
		otherWrites, err := h.clearProfilePhotoWrites(ctx, m.EntityID, m.ID)
		if err != nil {
			return nil, err
		}
		writes = append(writes, otherWrites...)
	}

	// Execute command (append + project)
	versions, err := h.executeStreams(ctx, writes...)
	if err != nil {
		return nil, fmt.Errorf("executing upload media command: %w", err)
	}

	return &UploadMediaResult{
		ID:      m.ID,
		Version: versions[0],
	}, nil
}

// inspectMediaContent checks uploaded file bytes and returns their detected
// MIME type and, for an image, a thumbnail (nil when none could be made).
func inspectMediaContent(data []byte) (mimeType string, thumbnail []byte, err error) {
	// A reference-only (GEDCOM-imported) item stores no bytes (#1477), and the
	// API's has_content reports whether bytes are stored, so an upload must
	// never be empty.
	if len(data) == 0 {
		return "", nil, fmt.Errorf("%w: file data is required", ErrInvalidInput)
	}

	mimeType = detectMimeType(data)
	if !allowedMimeTypes[mimeType] {
		return "", nil, fmt.Errorf("%w: unsupported file type: %s", ErrInvalidInput, mimeType)
	}

	if media.IsImageMimeType(mimeType) {
		if thumb, err := media.GenerateThumbnail(data, media.DefaultThumbnailOptions()); err == nil && len(thumb) > 0 {
			thumbnail = thumb
		}
	}
	return mimeType, thumbnail, nil
}

// detectMimeType sniffs data's MIME type. http.DetectContentType has no TIFF
// signature, so TIFF's little-endian (II*\0) and big-endian (MM\0*) headers
// are matched here first (#1867).
func detectMimeType(data []byte) string {
	if bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*")) {
		return "image/tiff"
	}
	return http.DetectContentType(data)
}

// AttachMediaContentInput contains a file to store in an existing media item.
type AttachMediaContentInput struct {
	ID       uuid.UUID
	Filename string
	FileData []byte
}

// AttachMediaContent stores an uploaded file in an existing item that has
// none, such as a GEDCOM-imported reference (#1504). Only the content fields
// change: the item keeps its title, owner, GEDCOM link, file references and
// private mark. It keeps its profile photo mark when the new file is an image,
// and clears it otherwise. It is mainline-only, like GEDCOM import:
// MediaContentAttached is not branch-aware, so a branch handler refuses it.
func (h *Handler) AttachMediaContent(ctx context.Context, input AttachMediaContentInput) (*UpdateMediaResult, error) {
	current, err := h.readStore.GetMedia(ctx, h.branchID, input.ID)
	if err != nil {
		return nil, fmt.Errorf("getting media: %w", err)
	}
	if current == nil {
		return nil, ErrMediaNotFound
	}
	// HasContent reports stored bytes, as the API's has_content does (#1732),
	// so an item the API shows as reference-only can always take a file.
	if current.HasContent {
		return nil, ErrMediaHasContent
	}

	mimeType, thumbnail, err := inspectMediaContent(input.FileData)
	if err != nil {
		return nil, err
	}

	events := []domain.Event{domain.NewMediaContentAttached(input.ID, mimeType, input.Filename, input.FileData, thumbnail)}
	// Only an image can be a profile photo, so a file that is not one clears
	// the mark (#1871).
	if current.ProfilePhoto && !domain.MediaIsImage(mimeType, input.Filename, nil) {
		events = append(events, domain.NewMediaUpdated(input.ID, map[string]any{"profile_photo": false}))
	}
	version, err := h.execute(ctx, input.ID.String(), "Media", events, current.Version)
	if err != nil {
		return nil, fmt.Errorf("executing attach media content command: %w", err)
	}
	return &UpdateMediaResult{Version: version}, nil
}

// UpdateMediaInput contains the data for updating media metadata.
type UpdateMediaInput struct {
	ID uuid.UUID
	// Title "" clears it. Any item may be untitled, uploaded or imported
	// (#1975, #2001): the API may clear an uploaded item's title too, and
	// the command layer adds no check beyond Media.Validate.
	Title       *string
	Description Patch[string]
	MediaType   *string // required: cannot be cleared
	CropLeft    Patch[int]
	CropTop     Patch[int]
	CropWidth   Patch[int]
	CropHeight  Patch[int]
	Private     *bool // marks or unmarks the media private
	// ProfilePhoto makes the item its owner's profile photo, or clears it
	// (#1871). Making it one clears the owner's other.
	ProfilePhoto *bool
	Version      int64 // Required for optimistic locking
}

// UpdateMediaResult contains the result of updating media.
type UpdateMediaResult struct {
	Version int64
}

// UpdateMedia updates media metadata (not the file itself).
func (h *Handler) UpdateMedia(ctx context.Context, input UpdateMediaInput) (*UpdateMediaResult, error) {
	// Get current media from read model
	current, err := h.readStore.GetMedia(ctx, h.branchID, input.ID)
	if err != nil {
		return nil, fmt.Errorf("getting media: %w", err)
	}
	if current == nil {
		return nil, ErrMediaNotFound
	}

	// Check version for optimistic locking
	if current.Version != input.Version {
		return nil, repository.ErrConcurrencyConflict
	}

	changes, err := mediaChanges(input, current)
	if err != nil {
		return nil, err
	}

	var writes []streamWrite
	itemWrite := -1 // index of the item's own write in writes, if it has one
	if len(changes) > 0 {
		itemWrite = len(writes)
		writes = append(writes, streamWrite{
			streamID: input.ID, streamType: "Media",
			events: []domain.Event{domain.NewMediaUpdated(input.ID, changes)}, expectedVersion: input.Version,
		})
	}

	// The rest of the group shares the title, description and private mark
	// (#1478, #1868). The mark goes to the group even when this item is
	// unchanged, so that resending it repairs a group left out of step; the
	// title and description go only when they change here, as the edit form
	// sends every field and an edit of something else must not overwrite
	// the copies' own. The group's writes go in the same transaction as the
	// item's own (ADR-014).
	if current.GroupID != nil {
		shared := sharedMediaChanges(changes)
		if input.Private != nil {
			shared.private = input.Private
		}
		groupWrites, err := h.mediaGroupWrites(ctx, *current.GroupID, shared, input.ID)
		if err != nil {
			return nil, err
		}
		writes = append(writes, groupWrites...)
	}

	// Clear the owner's other profile photo even when this item already is
	// one, so that resending the mark repairs an owner left with two.
	if input.ProfilePhoto != nil && *input.ProfilePhoto {
		otherWrites, err := h.clearProfilePhotoWrites(ctx, current.EntityID, input.ID)
		if err != nil {
			return nil, err
		}
		writes = append(writes, otherWrites...)
	}

	if len(writes) == 0 {
		return &UpdateMediaResult{Version: current.Version}, nil
	}
	versions, err := h.executeStreams(ctx, writes...)
	if err != nil {
		return nil, fmt.Errorf("executing update media command: %w", err)
	}
	version := current.Version
	if itemWrite >= 0 {
		version = versions[itemWrite]
	}
	return &UpdateMediaResult{Version: version}, nil
}

// mediaChanges returns the changes input makes to current, validated. A
// field equal to its current value is not a change (the edit form sends every
// field), so only differing fields are recorded.
func mediaChanges(input UpdateMediaInput, current *repository.MediaReadModel) (map[string]any, error) {
	changes := make(map[string]any)
	testMedia := domain.Media{
		ID:         current.ID,
		EntityType: current.EntityType,
		EntityID:   current.EntityID,
		Title:      current.Title,
		MediaType:  current.MediaType,
		FileSize:   current.FileSize,
		MimeType:   current.MimeType,
		Filename:   current.Filename,
		Files:      current.Files,
	}

	if input.Title != nil && *input.Title != current.Title {
		changes["title"] = *input.Title
		testMedia.Title = *input.Title
	}
	if description, ok := input.Description.Change(); ok && description != current.Description {
		changes["description"] = description
	}
	if input.MediaType != nil && string(current.MediaType) != *input.MediaType {
		changes["media_type"] = *input.MediaType
		testMedia.MediaType = domain.MediaType(*input.MediaType)
	}
	addCropChanges(changes, input, current)
	recordPrivate(changes, input.Private, current.Restriction)
	if input.ProfilePhoto != nil && *input.ProfilePhoto != current.ProfilePhoto {
		changes["profile_photo"] = *input.ProfilePhoto
		testMedia.ProfilePhoto = *input.ProfilePhoto
	}

	if len(changes) > 0 {
		if err := testMedia.Validate(); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
	}
	return changes, nil
}

// sharedMedia holds the changes an edit of one item of a media group gives
// the others: its title, description and private mark (#1478, #1868). A nil
// field is no change.
type sharedMedia struct {
	title       *string
	description *string
	private     *bool
}

// empty reports whether s holds no change.
func (s sharedMedia) empty() bool {
	return s.title == nil && s.description == nil && s.private == nil
}

// sharedMediaChanges returns the title and description in changes, an item's
// recorded MediaUpdated changes (a rollback's included), as the changes its
// group shares. A rollback to before the item had a description records it
// as nil, which clears it like an empty one. The private mark is read by the
// caller, which knows whether it was sent.
func sharedMediaChanges(changes map[string]any) sharedMedia {
	var shared sharedMedia
	if title, ok := changes["title"].(string); ok {
		shared.title = &title
	}
	if value, ok := changes["description"]; ok {
		description, _ := value.(string)
		shared.description = &description
	}
	return shared
}

// mediaGroupWrites returns the writes that give every item of a media group
// but except the shared changes: the copies of one item linked from several
// owners, such as an import makes of one OBJE record (#1478), which show the
// same file and so share its title, description and private mark (#1868). An
// item that already has them gets no write. The caller writes except itself.
func (h *Handler) mediaGroupWrites(ctx context.Context, groupID uuid.UUID, shared sharedMedia, except uuid.UUID) ([]streamWrite, error) {
	if shared.empty() {
		return nil, nil
	}
	items, err := h.readStore.ListMediaInGroup(ctx, h.branchID, groupID)
	if err != nil {
		return nil, fmt.Errorf("listing media group: %w", err)
	}
	var writes []streamWrite
	for _, item := range items {
		if item.ID == except {
			continue
		}
		changes := make(map[string]any)
		if shared.title != nil && *shared.title != item.Title {
			changes["title"] = *shared.title
		}
		if shared.description != nil && *shared.description != item.Description {
			changes["description"] = *shared.description
		}
		recordPrivate(changes, shared.private, item.Restriction)
		if len(changes) == 0 {
			continue
		}
		writes = append(writes, streamWrite{
			streamID: item.ID, streamType: "Media",
			events: []domain.Event{domain.NewMediaUpdated(item.ID, changes)}, expectedVersion: item.Version,
		})
	}
	return writes, nil
}

// clearProfilePhotoWrites returns the writes that clear the profile photo
// mark of every item of person but except (#1871), in the same transaction as
// the write that marks except.
func (h *Handler) clearProfilePhotoWrites(ctx context.Context, person, except uuid.UUID) ([]streamWrite, error) {
	items, err := repository.ListAllOn(ctx, h.branchID, 500, func(ctx context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
		return h.readStore.ListMediaForEntity(ctx, "person", person, opts)
	})
	if err != nil {
		return nil, fmt.Errorf("listing media of person %s: %w", person, err)
	}
	var writes []streamWrite
	for _, item := range items {
		if item.ID == except || !item.ProfilePhoto {
			continue
		}
		writes = append(writes, streamWrite{
			streamID: item.ID, streamType: "Media",
			events:          []domain.Event{domain.NewMediaUpdated(item.ID, map[string]any{"profile_photo": false})},
			expectedVersion: item.Version,
		})
	}
	return writes, nil
}

// addCropChanges records each crop field in input that differs from current.
func addCropChanges(changes map[string]any, input UpdateMediaInput, current *repository.MediaReadModel) {
	recordOptionalChange(changes, "crop_left", input.CropLeft, current.CropLeft)
	recordOptionalChange(changes, "crop_top", input.CropTop, current.CropTop)
	recordOptionalChange(changes, "crop_width", input.CropWidth, current.CropWidth)
	recordOptionalChange(changes, "crop_height", input.CropHeight, current.CropHeight)
}

// DeleteMedia deletes a media record.
func (h *Handler) DeleteMedia(ctx context.Context, id uuid.UUID, version int64, reason string) error {
	// Get current media from read model
	current, err := h.readStore.GetMedia(ctx, h.branchID, id)
	if err != nil {
		return fmt.Errorf("getting media: %w", err)
	}
	if current == nil {
		return ErrMediaNotFound
	}

	// Check version for optimistic locking
	if current.Version != version {
		return repository.ErrConcurrencyConflict
	}

	// Create event
	event := domain.NewMediaDeleted(id, reason)

	// Execute command
	_, err = h.execute(ctx, id.String(), "Media", []domain.Event{event}, version)
	if err != nil {
		return fmt.Errorf("executing delete media command: %w", err)
	}
	return nil
}

// RollbackMedia rolls back media to a specific version.
// A rollback that changes the title, description or private mark of a group
// item gives them to the whole group, as UpdateMedia does (#1478, #1868), and
// one that restores the profile photo mark clears the owner's other (#1871),
// in the same transaction.
func (h *Handler) RollbackMedia(ctx context.Context, mediaID uuid.UUID, targetVersion int64) (*RollbackResult, error) {
	isDeleted := func(id uuid.UUID) (bool, error) {
		m, err := h.readStore.GetMedia(ctx, domain.MainBranchID, id)
		if err != nil {
			return false, err
		}
		return m == nil, nil
	}
	groupWrites := func(changes map[string]any) ([]streamWrite, error) {
		_, private := changes["restriction"]
		profilePhoto, _ := changes["profile_photo"].(bool)
		shared := sharedMediaChanges(changes)
		if !private && !profilePhoto && shared.empty() {
			return nil, nil
		}
		m, err := h.readStore.GetMedia(ctx, domain.MainBranchID, mediaID)
		if err != nil {
			return nil, fmt.Errorf("getting media: %w", err)
		}
		if m == nil {
			return nil, nil
		}
		// Only a person's image can be a profile photo, and an attached file is
		// not rolled back, so the mark is not restored onto what is no longer
		// one (#1871).
		if profilePhoto && (m.EntityType != "person" || !m.IsImage()) {
			delete(changes, "profile_photo")
			profilePhoto = false
		}
		var writes []streamWrite
		if m.GroupID != nil {
			if private {
				restriction, _ := changes["restriction"].(string)
				shared.private = new(domain.Restriction(restriction).IsPrivate())
			}
			if writes, err = h.mediaGroupWrites(ctx, *m.GroupID, shared, mediaID); err != nil {
				return nil, err
			}
		}
		// Restoring the profile photo mark clears the owner's other (#1871).
		if profilePhoto {
			others, err := h.clearProfilePhotoWrites(ctx, m.EntityID, mediaID)
			if err != nil {
				return nil, err
			}
			writes = append(writes, others...)
		}
		return writes, nil
	}
	return h.rollbackEntity(ctx, "Media", mediaID, targetVersion, isDeleted, groupWrites)
}
