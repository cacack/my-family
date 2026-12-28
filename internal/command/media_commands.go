package command

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/media"
	"github.com/cacack/my-family/internal/repository"
)

// Media command errors.
var (
	ErrMediaNotFound = errors.New("media not found")
	// ErrMediaOwnerNotFound refuses linking an item to an owner main does not
	// have.
	ErrMediaOwnerNotFound = errors.New("media owner not found")
	// ErrMediaHasContent refuses attaching a file to an item that already
	// stores one (#1504): replacing content is not supported.
	ErrMediaHasContent = errors.New("media already has content")
	// ErrMediaAlreadyLinked refuses linking an item to an owner that already
	// shows it (#1868).
	ErrMediaAlreadyLinked = errors.New("media already linked to that owner")
	// ErrMediaLinkNotBranchScoped refuses linking on a branch-scoped handler:
	// a link shares the item's stored file, which only main's rows hold
	// (#1868), and unlinking the item that holds it hands the file on with the
	// mainline-only MediaContentAttached. Branch merges rely on it: a branch
	// cannot group an item, so its person merge never drops its own upload
	// (collectCarriedPlaceBlockers, #2080).
	ErrMediaLinkNotBranchScoped = errors.New("linking media is not supported on a branch-scoped handler")
)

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

	mimeType = media.DetectMimeType(data)
	if !media.UploadMimeTypes[mimeType] {
		return "", nil, fmt.Errorf("%w: unsupported file type: %s", ErrInvalidInput, mimeType)
	}

	if media.IsImageMimeType(mimeType) {
		if thumb, err := media.GenerateThumbnail(data, media.DefaultThumbnailOptions()); err == nil && len(thumb) > 0 {
			thumbnail = thumb
		}
	}
	return mimeType, thumbnail, nil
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
// and clears it otherwise, as do the other items of its group, which show the
// file too. It is mainline-only, like GEDCOM import:
// MediaContentAttached is not branch-aware, so a branch handler refuses it.
func (h *Handler) AttachMediaContent(ctx context.Context, input AttachMediaContentInput) (*UpdateMediaResult, error) {
	current, err := h.readStore.GetMedia(ctx, h.branchID, input.ID)
	if err != nil {
		return nil, fmt.Errorf("getting media: %w", err)
	}
	if current == nil {
		return nil, ErrMediaNotFound
	}
	// HasContent reports a stored file, as the API's has_content does (#1732),
	// so an item the API shows as reference-only can always take a file. An
	// item showing its group's file (#1868) already has one.
	holder, err := repository.MediaContentHolder(ctx, h.readStore, h.branchID, current)
	if err != nil {
		return nil, err
	}
	if holder != nil {
		return nil, ErrMediaHasContent
	}

	mimeType, thumbnail, err := inspectMediaContent(input.FileData)
	if err != nil {
		return nil, err
	}

	events := []domain.Event{domain.NewMediaContentAttached(input.ID, mimeType, input.Filename, input.FileData, thumbnail)}
	// Only an image can be a profile photo, so a file that is not one clears
	// the mark (#1871).
	image := domain.MediaIsImage(mimeType, input.Filename, nil)
	if current.ProfilePhoto && !image {
		events = append(events, domain.NewMediaUpdated(input.ID, map[string]any{"profile_photo": false}))
	}
	writes := []streamWrite{{streamID: input.ID, streamType: "Media", events: events, expectedVersion: current.Version}}
	// The group shows the file from this item, so it must still be there and
	// no other item of the group may take a file meanwhile (#2047). A branch
	// handler is refused below.
	if current.GroupID != nil && h.branchID.IsMain() {
		items, err := h.readStore.ListMediaInGroup(ctx, h.branchID, *current.GroupID)
		if err != nil {
			return nil, fmt.Errorf("listing media group: %w", err)
		}
		// The versions checked are the ones just read, so a file another item
		// took since the holder was looked up must show here.
		if slices.ContainsFunc(items, func(m repository.MediaReadModel) bool { return m.HasContent }) {
			return nil, ErrMediaHasContent
		}
		owner, found, err := h.checkMediaOwner(ctx, *current)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, ErrMediaNotFound
		}
		checks := checkMedia(items)
		for i, item := range items {
			if item.ID != input.ID && item.ProfilePhoto && !image {
				checks[i].events = []domain.Event{domain.NewMediaUpdated(item.ID, map[string]any{"profile_photo": false})}
			}
		}
		writes = joinWrites(writes, append(checks, owner))
	}
	versions, err := h.executeStreams(ctx, writes...)
	if err != nil {
		return nil, fmt.Errorf("executing attach media content command: %w", err)
	}
	return &UpdateMediaResult{Version: versions[0]}, nil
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

	mimeType := current.MimeType
	if input.ProfilePhoto != nil && *input.ProfilePhoto && !current.ProfilePhoto {
		if mimeType, err = h.imageTestType(ctx, current); err != nil {
			return nil, err
		}
	}
	changes, err := mediaChanges(input, current, mimeType)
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
// field), so only differing fields are recorded. mimeType is the type a new
// profile photo is judged by (imageTestType).
func mediaChanges(input UpdateMediaInput, current *repository.MediaReadModel, mimeType string) (map[string]any, error) {
	changes := make(map[string]any)
	// testMedia leaves out the mark current has: an import keeps one on what
	// only may be an image, which Validate refuses (#2300).
	testMedia := domain.Media{
		ID:         current.ID,
		EntityType: current.EntityType,
		EntityID:   current.EntityID,
		Title:      current.Title,
		MediaType:  current.MediaType,
		FileSize:   current.FileSize,
		MimeType:   mimeType,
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

	// Deleting an item linked from other owners unlinks it from its own: the
	// others keep the file it stores, handed on in the same transaction
	// (#1868).
	writes := []streamWrite{{
		streamID: id, streamType: "Media",
		events: []domain.Event{domain.NewMediaDeleted(id, reason)}, expectedVersion: version,
	}}
	handoff, err := h.mediaHandoffWrites(ctx, []repository.MediaReadModel{*current})
	if err != nil {
		return err
	}
	if _, err := h.executeStreams(ctx, joinWrites(writes, handoff)...); err != nil {
		return fmt.Errorf("executing delete media command: %w", err)
	}
	return nil
}

// DeleteMediaEverywhere deletes a media item and every other item of its
// media group, the copies linked from other owners (#1868), in one
// transaction. version is the item's own; the copies are deleted at the
// versions read. An item with no group is deleted alone, as DeleteMedia does.
func (h *Handler) DeleteMediaEverywhere(ctx context.Context, id uuid.UUID, version int64, reason string) error {
	current, err := h.readStore.GetMedia(ctx, h.branchID, id)
	if err != nil {
		return fmt.Errorf("getting media: %w", err)
	}
	if current == nil {
		return ErrMediaNotFound
	}
	if current.Version != version {
		return repository.ErrConcurrencyConflict
	}

	writes := []streamWrite{{
		streamID: id, streamType: "Media",
		events: []domain.Event{domain.NewMediaDeleted(id, reason)}, expectedVersion: version,
	}}
	if current.GroupID != nil {
		items, err := h.readStore.ListMediaInGroup(ctx, h.branchID, *current.GroupID)
		if err != nil {
			return fmt.Errorf("listing media group: %w", err)
		}
		for _, item := range items {
			if item.ID == id {
				continue
			}
			writes = append(writes, streamWrite{
				streamID: item.ID, streamType: "Media",
				events: []domain.Event{domain.NewMediaDeleted(item.ID, reason)}, expectedVersion: item.Version,
			})
		}
	}
	if _, err := h.executeStreams(ctx, writes...); err != nil {
		return fmt.Errorf("executing delete media everywhere command: %w", err)
	}
	return nil
}

// LinkMediaInput names a media item and the owner to link it to.
type LinkMediaInput struct {
	ID         uuid.UUID
	EntityType string // "person", "family", "source"
	EntityID   uuid.UUID
}

// LinkMedia links an existing media item to another owner without storing its
// file again (#1868): it adds a copy of the item to the owner, in the item's
// media group, as an import makes one item per owner of an OBJE record linked
// from several (#1478). The copy stores no bytes and shows the group's file
// (repository.MediaContentHolder). It shares the item's title, description
// and private mark, which the group keeps in step (UpdateMedia), and its file
// facts, so a GEDCOM export writes the group as one record; the crop, places
// and profile photo mark are each owner's own and start empty. The group is
// recorded on the item, starting one for an item with none, with the copy in
// one transaction. It is
// mainline-only (ErrMediaLinkNotBranchScoped). An owner main does not have is
// refused (ErrMediaOwnerNotFound), and an item whose own owner is gone is not
// found.
func (h *Handler) LinkMedia(ctx context.Context, input LinkMediaInput) (*UploadMediaResult, error) {
	if h.branchID != domain.MainBranchID {
		return nil, ErrMediaLinkNotBranchScoped
	}
	current, err := h.readStore.GetMedia(ctx, h.branchID, input.ID)
	if err != nil {
		return nil, fmt.Errorf("getting media: %w", err)
	}
	if current == nil {
		return nil, ErrMediaNotFound
	}

	copied := domain.NewMedia(current.Title, input.EntityType, input.EntityID)
	copied.Description = current.Description
	copied.MimeType = current.MimeType
	copied.MediaType = current.MediaType
	copied.Filename = current.Filename
	copied.FileSize = current.FileSize
	copied.GedcomXref = current.GedcomXref
	copied.Files = current.Files
	copied.Format = current.Format
	copied.Translations = current.Translations
	copied.ExternalIDs = current.ExternalIDs
	copied.Date = genDateOf(current.DateRaw)
	if err := copied.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	items := []repository.MediaReadModel{*current}
	group := current.GroupID
	if group == nil {
		group = new(uuid.New())
	} else if items, err = h.readStore.ListMediaInGroup(ctx, h.branchID, *group); err != nil {
		return nil, fmt.Errorf("listing media group: %w", err)
	}
	for _, item := range items {
		if item.EntityType == input.EntityType && item.EntityID == input.EntityID {
			return nil, ErrMediaAlreadyLinked
		}
	}

	// Every link records the group on the item linked, at the version read:
	// it starts the group of an item with none, and makes two concurrent
	// links of the item conflict instead of both adding a copy to one owner.
	// It checks the rest of the group too, so that links of two of its items
	// conflict as well, and the item's owner, whose delete removes the item
	// without writing to it and would leave the copy without a file (#2047).
	// It checks the owner linked to as well, so that no copy is added to one
	// deleted meanwhile; a delete that lands after the link removes the copy.
	event := domain.NewMediaCreated(copied)
	event.Restriction = current.Restriction
	event.GroupID = group
	owner, found, err := h.checkMediaOwner(ctx, *current)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrMediaNotFound
	}
	newOwner, found, err := h.checkMediaOwner(ctx, repository.MediaReadModel{
		ID: copied.ID, EntityType: copied.EntityType, EntityID: copied.EntityID,
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrMediaOwnerNotFound
	}
	writes := joinWrites([]streamWrite{
		{
			streamID: current.ID, streamType: "Media",
			events:          []domain.Event{domain.NewMediaUpdated(current.ID, map[string]any{"group_id": group.String()})},
			expectedVersion: current.Version,
		},
		{streamID: copied.ID, streamType: "Media", events: []domain.Event{event}, expectedVersion: -1},
	}, append(checkMedia(items), owner, newOwner))
	versions, err := h.executeStreams(ctx, writes...)
	if err != nil {
		return nil, fmt.Errorf("executing link media command: %w", err)
	}
	return &UploadMediaResult{ID: copied.ID, Version: versions[1]}, nil
}

// checkMedia returns a check-only write (streamWrite without events, ADR-014)
// for each of items: the command fails if one has changed since it was read.
func checkMedia(items []repository.MediaReadModel) []streamWrite {
	checks := make([]streamWrite, len(items))
	for i, m := range items {
		checks[i] = streamWrite{streamID: m.ID, streamType: "Media", expectedVersion: m.Version}
	}
	return checks
}

// checkMediaOwner returns a check-only write for the owner of m, and whether
// main has that owner. A command that counts on m staying checks its owner,
// as the owner's delete removes m without writing to m's stream (#2047). An
// owner main does not have is expected to have no events, so one deleted
// since m was read fails the command.
func (h *Handler) checkMediaOwner(ctx context.Context, m repository.MediaReadModel) (check streamWrite, found bool, err error) {
	check = streamWrite{streamID: m.EntityID}
	switch m.EntityType {
	case "person":
		check.streamType = "Person"
		var owner *repository.PersonReadModel
		if owner, err = h.readStore.GetPerson(ctx, domain.MainBranchID, m.EntityID); owner != nil {
			check.expectedVersion, found = owner.Version, true
		}
	case "family":
		check.streamType = familyStreamType
		var owner *repository.FamilyReadModel
		if owner, err = h.readStore.GetFamily(ctx, domain.MainBranchID, m.EntityID); owner != nil {
			check.expectedVersion, found = owner.Version, true
		}
	case "source":
		check.streamType = "Source"
		var owner *repository.SourceReadModel
		if owner, err = h.readStore.GetSource(ctx, domain.MainBranchID, m.EntityID); owner != nil {
			check.expectedVersion, found = owner.Version, true
		}
	default:
		err = fmt.Errorf("media %s has an unknown owner type %q", m.ID, m.EntityType)
	}
	if err != nil {
		return streamWrite{}, false, fmt.Errorf("getting the owner of media %s: %w", m.ID, err)
	}
	return check, found, nil
}

// ownerDeleteWrites returns the writes of a command that deletes an owner of
// media, write, followed by those that hand on the files its media store to
// the copies linked from other owners (mediaHandoffWrites, #1868), as the
// owner's delete removes its media from the read model. That removal writes
// nothing to the media's own streams, so the command checks each of them: a
// link of an item, a restore of a copy or a file handed to an item since the
// delete was planned then makes it conflict, rather than lose the file the
// others show (#2047, #2081).
func (h *Handler) ownerDeleteWrites(ctx context.Context, ownerType string, write streamWrite) ([]streamWrite, error) {
	if h.branchID != domain.MainBranchID {
		return []streamWrite{write}, nil
	}
	items, err := repository.ListAllOn(ctx, h.branchID, 500, func(ctx context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
		return h.readStore.ListMediaForEntity(ctx, ownerType, write.streamID, opts)
	})
	if err != nil {
		return nil, fmt.Errorf("listing media of %s %s: %w", ownerType, write.streamID, err)
	}
	handoff, err := h.mediaHandoffWrites(ctx, items)
	if err != nil {
		return nil, err
	}
	return joinWrites(joinWrites([]streamWrite{write}, handoff), checkMedia(items)), nil
}

// mediaHandoffWrites returns the writes that hand the file of each item of
// removing that stores one to another item of its media group (#1868), so
// that the copies linked from other owners keep showing it once the item is
// gone. The file goes to the oldest item of the group not in removing, with
// MediaContentAttached, in the same transaction as the removal. A group that
// keeps an item storing a file, or that already got one from this removal,
// gets no file, so it stays stored once; a group with no item left loses it
// with the removal. Either way the command counts on one item staying, the
// heir or the one that stores the file, so it checks that item and its owner,
// whose own delete would take the file with it (#2047). An item whose owner is
// already gone does not count as left. Only main's rows hold the bytes and
// MediaContentAttached is mainline-only, so a branch handler hands nothing
// on: a branch delete leaves main's row and its bytes, which the branch's
// copies still show (repository.MediaContentHolder), and a merge refuses to
// replay it while copies show the file (collectMediaFileBlockers).
func (h *Handler) mediaHandoffWrites(ctx context.Context, removing []repository.MediaReadModel) ([]streamWrite, error) {
	if h.branchID != domain.MainBranchID {
		return nil, nil
	}
	removed := make(map[uuid.UUID]bool, len(removing))
	for _, m := range removing {
		removed[m.ID] = true
	}
	handedOn := make(map[uuid.UUID]bool)
	var writes []streamWrite
	for _, m := range removing {
		if !m.HasContent || m.GroupID == nil || handedOn[*m.GroupID] {
			continue
		}
		items, err := h.readStore.ListMediaInGroup(ctx, h.branchID, *m.GroupID)
		if err != nil {
			return nil, fmt.Errorf("listing media group: %w", err)
		}
		remaining := slices.DeleteFunc(items, func(item repository.MediaReadModel) bool { return removed[item.ID] })
		heir, checks, err := h.mediaHeir(ctx, remaining)
		if err != nil {
			return nil, err
		}
		if heir == nil {
			continue
		}
		handedOn[*m.GroupID] = true
		writes = joinWrites(writes, checks)
		if heir.HasContent {
			continue
		}
		holder, err := h.readStore.GetMediaWithData(ctx, h.branchID, m.ID)
		if err != nil {
			return nil, fmt.Errorf("getting media content: %w", err)
		}
		if holder == nil {
			continue
		}
		thumbnail, err := h.readStore.GetMediaThumbnail(ctx, h.branchID, m.ID)
		if err != nil {
			return nil, fmt.Errorf("getting media thumbnail: %w", err)
		}
		attached := domain.NewMediaContentAttached(heir.ID, holder.MimeType, holder.Filename, holder.FileData, thumbnail.Data)
		// A file in the media directory is handed on by its hash.
		attached.ContentHash, attached.ThumbnailHash = holder.ContentHash, thumbnail.Hash
		if holder.ContentHash != "" {
			attached.FileSize = holder.FileSize
		}
		writes = addStreamEvents(writes, streamWrite{
			streamID: heir.ID, streamType: "Media",
			events:          []domain.Event{attached},
			expectedVersion: heir.Version,
		})
	}
	return writes, nil
}

// mediaHeir returns the item of remaining, what a removal leaves of a media
// group, that keeps the group's file: the oldest that stores one, else the
// oldest. With it come the check-only writes of that item and its owner. It
// passes over an item whose owner is gone, and returns nil when none is left.
// One that a person merge has moved to another owner since remaining was read
// is a conflict, as the merge writes nothing to the item's stream.
func (h *Handler) mediaHeir(ctx context.Context, remaining []repository.MediaReadModel) (*repository.MediaReadModel, []streamWrite, error) {
	repository.SortMediaGroup(remaining)
	slices.SortStableFunc(remaining, func(a, b repository.MediaReadModel) int {
		switch {
		case a.HasContent == b.HasContent:
			return 0
		case a.HasContent:
			return -1
		default:
			return 1
		}
	})
	for i := range remaining {
		owner, found, err := h.checkMediaOwner(ctx, remaining[i])
		if err != nil {
			return nil, nil, err
		}
		if found {
			return &remaining[i], append(checkMedia(remaining[i:i+1]), owner), nil
		}
		now, err := h.readStore.GetMedia(ctx, h.branchID, remaining[i].ID)
		if err != nil {
			return nil, nil, fmt.Errorf("getting media %s: %w", remaining[i].ID, err)
		}
		if now != nil && now.EntityID != remaining[i].EntityID {
			return nil, nil, repository.ErrConcurrencyConflict
		}
	}
	return nil, nil, nil
}

// RollbackMedia rolls back media to a specific version.
// A rollback that changes the title, description or private mark of a group
// item gives them to the whole group, as UpdateMedia does (#1478, #1868), and
// one that restores the profile photo mark clears the owner's other (#1871),
// in the same transaction. An item a person merge dropped is restored
// (restoreMedia, #2077).
func (h *Handler) RollbackMedia(ctx context.Context, mediaID uuid.UUID, targetVersion int64) (*RollbackResult, error) {
	if deleted, err := h.restorableDelete(ctx, "Media", mediaID, targetVersion); err != nil {
		return nil, err
	} else if deleted != nil {
		return h.restoreMedia(ctx, deleted, targetVersion)
	}
	isDeleted := func(id uuid.UUID) (bool, error) {
		m, err := h.readStore.GetMedia(ctx, domain.MainBranchID, id)
		if err != nil {
			return false, err
		}
		return m == nil, nil
	}
	groupWrites := func(changes map[string]any) ([]streamWrite, error) {
		if !mediaRollbackRelated(changes) {
			return nil, nil
		}
		m, err := h.readStore.GetMedia(ctx, domain.MainBranchID, mediaID)
		if err != nil {
			return nil, fmt.Errorf("getting media: %w", err)
		}
		if m == nil {
			return nil, nil
		}
		return h.mediaRollbackWrites(ctx, m, changes)
	}
	return h.rollbackEntity(ctx, "Media", mediaID, targetVersion, isDeleted, groupWrites)
}

// mediaRollbackRelated reports whether a media rollback's changes call for
// writes to other streams (mediaRollbackWrites).
func mediaRollbackRelated(changes map[string]any) bool {
	_, private := changes["restriction"]
	profilePhoto, _ := changes["profile_photo"].(bool)
	return private || profilePhoto || !sharedMediaChanges(changes).empty()
}

// mediaRollbackWrites returns the writes to other streams a rollback of m
// with changes calls for: its group takes the shared fields, and a restored
// profile photo mark clears the owner's other. It deletes a profile photo
// mark m cannot take from changes.
func (h *Handler) mediaRollbackWrites(ctx context.Context, m *repository.MediaReadModel, changes map[string]any) ([]streamWrite, error) {
	_, private := changes["restriction"]
	profilePhoto, _ := changes["profile_photo"].(bool)
	shared := sharedMediaChanges(changes)
	// Only a person's image can be a profile photo, and an attached file is
	// not rolled back, so the mark is not restored onto what is no longer
	// one (#1871).
	if profilePhoto {
		image, err := h.isImage(ctx, m)
		if err != nil {
			return nil, err
		}
		if m.EntityType != "person" || !image {
			delete(changes, "profile_photo")
			profilePhoto = false
		}
	}
	var writes []streamWrite
	if m.GroupID != nil {
		if private {
			restriction, _ := changes["restriction"].(string)
			shared.private = new(domain.Restriction(restriction).IsPrivate())
		}
		var err error
		if writes, err = h.mediaGroupWrites(ctx, *m.GroupID, shared, m.ID); err != nil {
			return nil, err
		}
	}
	// Restoring the profile photo mark clears the owner's other (#1871).
	if profilePhoto {
		others, err := h.clearProfilePhotoWrites(ctx, m.EntityID, m.ID)
		if err != nil {
			return nil, err
		}
		writes = append(writes, others...)
	}
	return writes, nil
}
