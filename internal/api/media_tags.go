package api

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Photo tag endpoints (ADR-015). Reads go through the privacy store, which
// hides the tags of a hidden photo and redacts each tag's person.

var (
	mediaTagPhotoNotFound = NotFoundJSONResponse{Code: "not_found", Message: "Media not found"}
	mediaTagNotFound      = NotFoundJSONResponse{Code: "not_found", Message: "Media tag not found"}
)

// ListMediaTags implements StrictServerInterface.
func (ss *StrictServer) ListMediaTags(ctx context.Context, request ListMediaTagsRequestObject) (ListMediaTagsResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	branchID := branchScopeID(branch)
	photo, err := ss.server.readStore.GetMedia(ctx, branchID, request.Id)
	if err != nil {
		return nil, err
	}
	if photo == nil {
		return ListMediaTags404JSONResponse{mediaTagPhotoNotFound}, nil
	}
	tags, err := ss.server.readStore.ListMediaTagsForMedia(ctx, branchID, request.Id)
	if err != nil {
		return nil, err
	}
	items, err := ss.convertMediaTags(ctx, branchID, tags)
	if err != nil {
		return nil, err
	}
	return ListMediaTags200JSONResponse{Items: items, Total: len(items)}, nil
}

// CreateMediaTag implements StrictServerInterface.
func (ss *StrictServer) CreateMediaTag(ctx context.Context, request CreateMediaTagRequestObject) (CreateMediaTagResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}
	result, err := ss.branchWriter(branch).CreateMediaTag(ctx, command.CreateMediaTagInput{
		MediaID:  request.Id,
		PersonID: request.Body.PersonId,
		Left:     request.Body.Left,
		Top:      request.Body.Top,
		Width:    request.Body.Width,
		Height:   request.Body.Height,
	})
	switch {
	case errors.Is(err, command.ErrMediaNotFound):
		return CreateMediaTag404JSONResponse{mediaTagPhotoNotFound}, nil
	case errors.Is(err, command.ErrInvalidInput):
		return CreateMediaTag400JSONResponse{BadRequestJSONResponse{Code: "invalid_input", Message: err.Error()}}, nil
	case err != nil:
		return nil, err
	}
	tag, err := ss.mediaTagResponse(ctx, branchScopeID(branch), result.ID)
	if err != nil {
		return nil, err
	}
	return CreateMediaTag201JSONResponse(*tag), nil
}

// UpdateMediaTag implements StrictServerInterface.
func (ss *StrictServer) UpdateMediaTag(ctx context.Context, request UpdateMediaTagRequestObject) (UpdateMediaTagResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}
	if onPhoto, err := ss.tagOnPhoto(ctx, branchScopeID(branch), request.Id, request.TagId); err != nil || !onPhoto {
		if err != nil {
			return nil, err
		}
		return UpdateMediaTag404JSONResponse{mediaTagNotFound}, nil
	}
	_, err = ss.branchWriter(branch).UpdateMediaTag(ctx, command.UpdateMediaTagInput{
		ID:       request.TagId,
		PersonID: patchOf(request.Body.PersonId),
		Left:     request.Body.Left,
		Top:      request.Body.Top,
		Width:    patchOf(request.Body.Width),
		Height:   patchOf(request.Body.Height),
		Version:  request.Body.Version,
	})
	switch {
	case errors.Is(err, command.ErrMediaTagNotFound), errors.Is(err, command.ErrMediaNotFound):
		return UpdateMediaTag404JSONResponse{mediaTagNotFound}, nil
	case errors.Is(err, repository.ErrConcurrencyConflict):
		return UpdateMediaTag409JSONResponse{ConflictJSONResponse{
			Code:    CodeVersionConflict,
			Message: "Version conflict - media tag was modified by another request",
		}}, nil
	case errors.Is(err, command.ErrInvalidInput):
		return UpdateMediaTag400JSONResponse{BadRequestJSONResponse{Code: "invalid_input", Message: err.Error()}}, nil
	case err != nil:
		return nil, err
	}
	tag, err := ss.mediaTagResponse(ctx, branchScopeID(branch), request.TagId)
	if err != nil {
		return nil, err
	}
	return UpdateMediaTag200JSONResponse(*tag), nil
}

// DeleteMediaTag implements StrictServerInterface.
func (ss *StrictServer) DeleteMediaTag(ctx context.Context, request DeleteMediaTagRequestObject) (DeleteMediaTagResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}
	if onPhoto, err := ss.tagOnPhoto(ctx, branchScopeID(branch), request.Id, request.TagId); err != nil || !onPhoto {
		if err != nil {
			return nil, err
		}
		return DeleteMediaTag404JSONResponse{mediaTagNotFound}, nil
	}
	err = ss.branchWriter(branch).DeleteMediaTag(ctx, request.TagId, request.Params.Version, "user request")
	switch {
	case errors.Is(err, command.ErrMediaTagNotFound):
		return DeleteMediaTag404JSONResponse{mediaTagNotFound}, nil
	case errors.Is(err, repository.ErrConcurrencyConflict):
		return DeleteMediaTag409JSONResponse{ConflictJSONResponse{
			Code:    CodeVersionConflict,
			Message: "Version conflict - media tag was modified by another request",
		}}, nil
	case err != nil:
		return nil, err
	}
	return DeleteMediaTag204Response{}, nil
}

// tagOnPhoto reports whether the caller sees tag tagID on photo mediaID.
func (ss *StrictServer) tagOnPhoto(ctx context.Context, branchID domain.BranchID, mediaID, tagID uuid.UUID) (bool, error) {
	tag, err := ss.server.readStore.GetMediaTag(ctx, branchID, tagID)
	if err != nil {
		return false, err
	}
	return tag != nil && tag.MediaID == mediaID, nil
}

// mediaTagResponse reads a tag just written, as the caller sees it.
func (ss *StrictServer) mediaTagResponse(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*MediaTag, error) {
	tag, err := ss.server.readStore.GetMediaTag(ctx, branchID, id)
	if err != nil {
		return nil, err
	}
	if tag == nil {
		return nil, errors.New("failed to retrieve the media tag just written")
	}
	items, err := ss.convertMediaTags(ctx, branchID, []repository.MediaTagReadModel{*tag})
	if err != nil {
		return nil, err
	}
	return &items[0], nil
}

// convertMediaTags converts tags, naming each shown person in one batch. A
// redacted tag keeps its person's ID and has no name.
func (ss *StrictServer) convertMediaTags(ctx context.Context, branchID domain.BranchID, tags []repository.MediaTagReadModel) ([]MediaTag, error) {
	var ids []uuid.UUID
	for _, tag := range tags {
		if tag.PersonID != nil && !tag.Redacted {
			ids = append(ids, *tag.PersonID)
		}
	}
	names := make(map[uuid.UUID]string, len(ids))
	if len(ids) > 0 {
		people, err := ss.server.readStore.GetPersonsByIDs(ctx, branchID, ids)
		if err != nil {
			return nil, err
		}
		for _, p := range people {
			names[p.ID] = p.FullName
		}
	}
	items := make([]MediaTag, 0, len(tags))
	for _, tag := range tags {
		item := MediaTag{
			Id:        tag.ID,
			MediaId:   tag.MediaID,
			PersonId:  tag.PersonID,
			Left:      tag.Left,
			Top:       tag.Top,
			Width:     tag.Width,
			Height:    tag.Height,
			Version:   tag.Version,
			CreatedAt: tag.CreatedAt,
			UpdatedAt: tag.UpdatedAt,
		}
		switch {
		case tag.Redacted:
			item.Redacted = redactedFlag(true)
		case tag.PersonID != nil && names[*tag.PersonID] != "":
			name := names[*tag.PersonID]
			item.PersonName = &name
		}
		items = append(items, item)
	}
	return items, nil
}

// listPersonMedia lists the items a person owns and the photos they are
// tagged in (#1846), newest first, each once, as ListMediaForEntity orders
// one owner's items. An item the person is tagged in carries their first box
// in it. The privacy store already drops what the caller may not see: a
// protected person's tags and the photos it hides.
func (ss *StrictServer) listPersonMedia(ctx context.Context, branch *domain.Branch, personID uuid.UUID, limitParam, offsetParam *int) (MediaList, error) {
	branchID := branchScopeID(branch)
	tags, err := ss.server.readStore.ListMediaTagsForPerson(ctx, branchID, personID)
	if err != nil {
		return MediaList{}, err
	}
	if len(tags) == 0 {
		return ss.listOwnerMedia(ctx, branch, "person", personID, limitParam, offsetParam)
	}
	converted, err := ss.convertMediaTags(ctx, branchID, tags)
	if err != nil {
		return MediaList{}, err
	}
	boxes := make(map[uuid.UUID]MediaTag, len(converted))
	var taggedOnly []repository.MediaReadModel
	for _, tag := range converted {
		if _, seen := boxes[tag.MediaId]; seen {
			continue
		}
		boxes[tag.MediaId] = tag
		photo, err := ss.server.readStore.GetMedia(ctx, branchID, tag.MediaId)
		if err != nil {
			return MediaList{}, err
		}
		if photo != nil && (photo.EntityType != "person" || photo.EntityID != personID) {
			taggedOnly = append(taggedOnly, *photo)
		}
	}

	limit, offset := 20, 0
	if limitParam != nil {
		limit = *limitParam
	}
	if offsetParam != nil {
		offset = *offsetParam
	}
	// No request validator enforces the spec's bounds, and these values are
	// slice indexes here, so hold them to it (limit 1-100, offset from 0).
	limit = min(max(limit, 1), 100)
	offset = min(max(offset, 0), math.MaxInt-limit)
	// The page of the merged list needs at most the owned items up to its end.
	owned, ownedTotal, err := ss.server.readStore.ListMediaForEntity(ctx, "person", personID, repository.ListOptions{
		Limit:    offset + limit,
		BranchID: branchID,
	})
	if err != nil {
		return MediaList{}, err
	}
	merged := slices.Concat(owned, taggedOnly)
	slices.SortStableFunc(merged, func(a, b repository.MediaReadModel) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID.String(), a.ID.String()))
	})
	page := merged[min(offset, len(merged)):min(offset+limit, len(merged))]
	if err := repository.ShowGroupContent(ctx, ss.server.readStore, branchID, page); err != nil {
		return MediaList{}, err
	}

	items := make([]Media, len(page))
	for i, m := range page {
		items[i] = convertMediaReadModelToGenerated(m)
		if box, ok := boxes[m.ID]; ok {
			items[i].Tag = &box
		}
	}
	return MediaList{Items: items, Total: ownedTotal + len(taggedOnly)}, nil
}
