package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/repository"
)

// errLinkMainlineOnly is the 409 body for a link request that carries a
// ?branch= scope (command.ErrMediaLinkNotBranchScoped, #1868).
var errLinkMainlineOnly = Error{
	Code:    "link_mainline_only",
	Message: "Linking media is mainline-only; switch to the mainline to link it",
}

// LinkMedia implements StrictServerInterface: it links a media item to another
// owner without storing its file again (#1868).
func (ss *StrictServer) LinkMedia(ctx context.Context, request LinkMediaRequestObject) (LinkMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	if branch != nil {
		return LinkMedia409JSONResponse(errLinkMainlineOnly), nil
	}
	if request.Body == nil {
		return LinkMedia400JSONResponse{BadRequestJSONResponse{Code: "bad_request", Message: "Request body is required"}}, nil
	}
	if !request.Body.EntityType.Valid() {
		return LinkMedia400JSONResponse{BadRequestJSONResponse{Code: "bad_request", Message: "entity_type must be person, family or source"}}, nil
	}
	ownerType := string(request.Body.EntityType)
	found, err := ss.mediaOwnerFound(ctx, ownerType, request.Body.EntityId)
	if err != nil {
		return nil, err
	}
	if !found {
		return LinkMedia404JSONResponse{Code: "not_found", Message: "Owner not found"}, nil
	}

	result, err := ss.server.commandHandler.LinkMedia(ctx, command.LinkMediaInput{
		ID:         request.Id,
		EntityType: ownerType,
		EntityID:   request.Body.EntityId,
	})
	if err != nil {
		switch {
		case isMediaNotFound(err):
			return LinkMedia404JSONResponse{Code: "not_found", Message: "Media not found"}, nil
		case errors.Is(err, command.ErrMediaOwnerNotFound): // deleted since it was found above
			return LinkMedia404JSONResponse{Code: "not_found", Message: "Owner not found"}, nil
		case errors.Is(err, command.ErrMediaAlreadyLinked):
			return LinkMedia409JSONResponse{Code: "already_linked", Message: "The owner already shows this media"}, nil
		case errors.Is(err, repository.ErrConcurrencyConflict):
			return LinkMedia409JSONResponse{Code: CodeVersionConflict, Message: "Version conflict - entity was modified"}, nil
		case errors.Is(err, command.ErrInvalidInput):
			return LinkMedia400JSONResponse{BadRequestJSONResponse{Code: "bad_request", Message: err.Error()}}, nil
		}
		return nil, err
	}

	media, err := ss.mediaShown(ctx, domain.MainBranchID, result.ID)
	if err != nil {
		return nil, err
	}
	if media == nil {
		return nil, errors.New("failed to retrieve linked media")
	}
	media.Version = result.Version
	return LinkMedia201JSONResponse(convertMediaReadModelToGenerated(*media)), nil
}

// mediaOwnerFound reports whether the owner ownerType/id exists in the
// mainline view, as the upload routes check it.
func (ss *StrictServer) mediaOwnerFound(ctx context.Context, ownerType string, id uuid.UUID) (bool, error) {
	switch ownerType {
	case "person":
		person, err := ss.server.readStore.GetPerson(ctx, domain.MainBranchID, id)
		return personFound(person), err
	case "family":
		family, err := ss.server.readStore.GetFamily(ctx, domain.MainBranchID, id)
		return family != nil, err
	case "source":
		source, err := ss.server.readStore.GetSource(ctx, domain.MainBranchID, id)
		return source != nil, err
	}
	return false, nil
}

// ListMediaLinks implements StrictServerInterface: the owners that show a
// media item, its own first (#1868).
func (ss *StrictServer) ListMediaLinks(ctx context.Context, request ListMediaLinksRequestObject) (ListMediaLinksResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	branchID := branchScopeID(branch)
	media, err := ss.server.readStore.GetMedia(ctx, branchID, request.Id)
	if err != nil {
		return nil, err
	}
	if media == nil {
		return ListMediaLinks404JSONResponse{NotFoundJSONResponse{Code: "not_found", Message: "Media not found"}}, nil
	}

	items := []repository.MediaReadModel{*media}
	if media.GroupID != nil {
		group, err := ss.server.readStore.ListMediaInGroup(ctx, branchID, *media.GroupID)
		if err != nil {
			return nil, err
		}
		repository.SortMediaGroup(group)
		for _, m := range group {
			if m.ID != media.ID {
				items = append(items, m)
			}
		}
	}
	names, err := ss.mediaOwnerNames(ctx, branchID, items)
	if err != nil {
		return nil, err
	}
	links := make([]MediaLink, 0, len(items))
	for _, m := range items {
		links = append(links, MediaLink{
			MediaId:    m.ID,
			EntityType: MediaLinkEntityType(m.EntityType),
			EntityId:   m.EntityID,
			Name:       names[m.EntityID],
		})
	}
	return ListMediaLinks200JSONResponse(MediaLinkList{Items: links}), nil
}

// mediaOwnerNames names the owner of each of items, by its ID: a person's full
// name, a family's partners ("A & B"), a source's title. One not found has none.
func (ss *StrictServer) mediaOwnerNames(ctx context.Context, branchID domain.BranchID, items []repository.MediaReadModel) (map[uuid.UUID]string, error) {
	owners := make(map[string][]uuid.UUID)
	for _, m := range items {
		if !slices.Contains(owners[m.EntityType], m.EntityID) {
			owners[m.EntityType] = append(owners[m.EntityType], m.EntityID)
		}
	}
	names := make(map[uuid.UUID]string, len(items))
	if ids := owners["person"]; len(ids) > 0 {
		people, err := ss.server.readStore.GetPersonsByIDs(ctx, branchID, ids)
		if err != nil {
			return nil, err
		}
		for _, p := range people {
			names[p.ID] = p.FullName
		}
	}
	if ids := owners["family"]; len(ids) > 0 {
		families, err := ss.server.readStore.GetFamiliesByIDs(ctx, branchID, ids)
		if err != nil {
			return nil, err
		}
		for _, f := range families {
			names[f.ID] = f.PartnerNames()
		}
	}
	if ids := owners["source"]; len(ids) > 0 {
		sources, err := ss.server.readStore.GetSourcesByIDs(ctx, branchID, ids)
		if err != nil {
			return nil, err
		}
		for _, s := range sources {
			names[s.ID] = s.Title
		}
	}
	return names, nil
}

// mediaShown returns the media item id as branchID shows it, with the content
// of its group or the media library when it stores none (showMediaContent), or
// nil when it is not found.
func (ss *StrictServer) mediaShown(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	media, err := ss.server.readStore.GetMedia(ctx, branchID, id)
	if err != nil || media == nil {
		return nil, err
	}
	items := []repository.MediaReadModel{*media}
	if err := ss.showMediaContent(ctx, branchID, items); err != nil {
		return nil, err
	}
	return &items[0], nil
}

// mediaWithContent returns the media item id as branchID shows it, with the
// bytes or the hash of the file it shows: its own, else its group's
// (repository.MediaContentHolder, #1868). It returns nil when the item is not
// found, and the item with neither when it shows no stored file.
func (ss *StrictServer) mediaWithContent(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	media, err := ss.server.readStore.GetMediaWithData(ctx, branchID, id)
	if err != nil || media == nil || media.HasContent {
		return media, err
	}
	holder, err := ss.mediaContentHolder(ctx, branchID, media)
	if err != nil || holder == nil {
		return media, err
	}
	// The holder may be in main's view only (repository.MediaContentHolder).
	withData, err := ss.server.readStore.GetMediaWithData(ctx, branchID, holder.ID)
	if err == nil && withData == nil && branchID != domain.MainBranchID {
		withData, err = ss.server.readStore.GetMediaWithData(ctx, domain.MainBranchID, holder.ID)
	}
	if err != nil || withData == nil {
		return media, err
	}
	media.MimeType, media.Filename, media.FileSize = withData.MimeType, withData.Filename, withData.FileSize
	media.FileData, media.ContentHash = withData.FileData, withData.ContentHash
	return media, nil
}

// errNoMediaDir is why a file cannot be there on a server without MEDIA_DIR.
var errNoMediaDir = fmt.Errorf("%w: MEDIA_DIR is not set", mediafiles.ErrMissing)

// mediaFileMissing returns err, and logs media item id if err wraps
// mediafiles.ErrMissing; any other error is a fault of the server (ADR-020 §5).
func mediaFileMissing(id uuid.UUID, err error) error {
	if errors.Is(err, mediafiles.ErrMissing) {
		slog.Warn("media file missing", "media_id", id, "error", err)
	}
	return err
}

// openMediaFile returns the file media, as mediaWithContent returned it, shows,
// for the caller to close, and its size, 0 when it shows none. A file in the
// media directory is not read here, so asking whether it is there is cheap. One
// whose size is not the one recorded is as good as missing.
func (ss *StrictServer) openMediaFile(media *repository.MediaReadModel) (io.ReadCloser, int64, error) {
	if len(media.FileData) > 0 || media.ContentHash == "" {
		return io.NopCloser(bytes.NewReader(media.FileData)), int64(len(media.FileData)), nil
	}
	if ss.server.mediaFiles == nil {
		return nil, 0, mediaFileMissing(media.ID, errNoMediaDir)
	}
	file, size, err := ss.server.mediaFiles.Open(media.ContentHash)
	if err != nil {
		return nil, 0, mediaFileMissing(media.ID, err)
	}
	if size != media.FileSize {
		_ = file.Close()
		return nil, 0, mediaFileMissing(media.ID, fmt.Errorf("%w: the file in its place is %d bytes, not the %d recorded",
			mediafiles.ErrMissing, size, media.FileSize))
	}
	return file, size, nil
}

// mediaThumbnail returns the thumbnail of the media item id as branchID shows
// it: its own, else its group's (repository.MediaContentHolder, #1868). It
// returns nil when there is none, or its file is missing. An item that shows no
// stored file has that of its file in the media library.
func (ss *StrictServer) mediaThumbnail(ctx context.Context, branchID domain.BranchID, id uuid.UUID) ([]byte, error) {
	thumbnail, libraryPath, err := ss.mediaThumbnailContent(ctx, branchID, id)
	if err != nil {
		return nil, err
	}
	if thumbnail.Empty() {
		if ss.server.mediaLibrary == nil || libraryPath == "" {
			return nil, nil
		}
		return ss.server.mediaLibrary.Thumbnail(ctx, libraryPath), nil
	}
	if thumbnail.Hash == "" {
		return thumbnail.Data, nil
	}
	if ss.server.mediaFiles == nil {
		_ = mediaFileMissing(id, errNoMediaDir)
		return nil, nil
	}
	data, err := ss.server.mediaFiles.Get(thumbnail.Hash)
	if errors.Is(mediaFileMissing(id, err), mediafiles.ErrMissing) {
		return nil, nil
	}
	return data, err
}

// mediaThumbnailContent returns the thumbnail mediaThumbnail reads: its bytes,
// or the hash of its file. When the item shows no stored file at all, it
// returns the path to look up in the media library instead; a stored file
// without a thumbnail has neither, as it wins over the library's.
func (ss *StrictServer) mediaThumbnailContent(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (thumbnail repository.MediaContent, libraryPath string, err error) {
	thumbnail, err = ss.server.readStore.GetMediaThumbnail(ctx, branchID, id)
	if err != nil || !thumbnail.Empty() {
		return thumbnail, "", err
	}
	media, err := ss.server.readStore.GetMedia(ctx, branchID, id)
	if err != nil || media == nil {
		return repository.MediaContent{}, "", err
	}
	holder, err := ss.mediaContentHolder(ctx, branchID, media)
	if err != nil {
		return repository.MediaContent{}, "", err
	}
	if holder == nil {
		return repository.MediaContent{}, media.LibraryPath(0), nil
	}
	if holder.ID == id {
		return repository.MediaContent{}, "", nil
	}
	// The holder may be in main's view only (repository.MediaContentHolder).
	thumbnail, err = ss.server.readStore.GetMediaThumbnail(ctx, branchID, holder.ID)
	if err == nil && thumbnail.Empty() && branchID != domain.MainBranchID {
		thumbnail, err = ss.server.readStore.GetMediaThumbnail(ctx, domain.MainBranchID, holder.ID)
	}
	return thumbnail, "", err
}

// mediaContentHolder is repository.MediaContentHolder over the server's store.
func (ss *StrictServer) mediaContentHolder(ctx context.Context, branchID domain.BranchID, media *repository.MediaReadModel) (*repository.MediaReadModel, error) {
	return repository.MediaContentHolder(ctx, ss.server.readStore, branchID, media)
}
