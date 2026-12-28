package command

import (
	"context"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/medialibrary"
	"github.com/cacack/my-family/internal/repository"
)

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
// that of the media library's file when m shows it, found from its content, as
// a GEDCOM's FORM may be anything (#2261). It is m's own type when m or its
// group stores a file, and when the library has no file for m, does not answer
// in time, or finds one of no type it knows.
func (h *Handler) imageTestType(ctx context.Context, m *repository.MediaReadModel) (string, error) {
	path := m.LibraryPath(0)
	if h.mediaLibrary == nil || path == "" {
		return m.MimeType, nil
	}
	holder, err := repository.MediaContentHolder(ctx, h.readStore, h.branchID, m)
	if err != nil {
		return "", err
	}
	if holder != nil {
		return m.MimeType, nil
	}
	files, _ := h.mediaLibrary.Find(ctx, []string{path})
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
