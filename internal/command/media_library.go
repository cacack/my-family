package command

import (
	"context"
	"errors"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/medialibrary"
	"github.com/cacack/my-family/internal/repository"
)

// ErrMediaLibraryTimeout refuses a command that needs to know whether an item
// is an image when the media library did not answer in time. Trying again may
// work, as "not an image" would wrongly deny (#2261).
var ErrMediaLibraryTimeout = errors.New("the media library did not answer in time")

// MediaLibrary finds files in the user's own media folder (ADR-020 §7), as
// medialibrary.Library does.
type MediaLibrary interface {
	// Find describes the file each of refs names, nil for one not found.
	Find(ctx context.Context, refs []string) (found []*medialibrary.File, timedOut []bool)
}

// WithMediaLibrary returns a shallow copy of the handler that judges whether
// an item is an image by its file in library, when that is the file it shows
// (#2261). Nil judges every item by its own type.
func (h *Handler) WithMediaLibrary(library MediaLibrary) *Handler {
	scoped := *h
	scoped.mediaLibrary = library
	return &scoped
}

// imageTestType returns the MIME type domain.MediaIsImage is to judge m by:
// that of the file m shows, its own or its group's stored one, else the media
// library's, found from its content, as a GEDCOM's FORM may be anything
// (#2261). It is m's own type when m shows no file, or the library finds one of
// no type it knows. When the library does not answer in time, an item that is an
// image by its own type is taken for one, and any other is
// ErrMediaLibraryTimeout.
func (h *Handler) imageTestType(ctx context.Context, m *repository.MediaReadModel) (string, error) {
	holder, err := repository.MediaContentHolder(ctx, h.readStore, h.branchID, m)
	if err != nil {
		return "", err
	}
	if holder != nil {
		return holder.MimeType, nil
	}
	path := m.LibraryPath(0)
	if h.mediaLibrary == nil || path == "" {
		return m.MimeType, nil
	}
	files, timedOut := h.mediaLibrary.Find(ctx, []string{path})
	if timedOut[0] && !m.IsImage() {
		return "", ErrMediaLibraryTimeout
	}
	if files[0] == nil || files[0].DetectedType == "" {
		return m.MimeType, nil
	}
	return files[0].DetectedType, nil
}

// isImage reports whether m is an image, by the file it shows (imageTestType).
func (h *Handler) isImage(ctx context.Context, m *repository.MediaReadModel) (bool, error) {
	mimeType, err := h.imageTestType(ctx, m)
	if err != nil {
		return false, err
	}
	return domain.MediaIsImage(mimeType, m.Filename, m.Files), nil
}
