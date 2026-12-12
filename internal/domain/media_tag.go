package domain

import (
	"errors"
	"path"
	"strings"

	"github.com/google/uuid"
)

// MediaTag is one box on a photo, optionally naming the person in it
// (ADR-015). The box is in pixels of the original image: Left and Top are its
// top-left corner, Width and Height its size, nil meaning to the image's right
// or bottom edge, as GEDCOM CROP and the media crop allow. A tag with no
// PersonID is an unknown face.
type MediaTag struct {
	ID       uuid.UUID  `json:"id"`
	MediaID  uuid.UUID  `json:"media_id"`
	PersonID *uuid.UUID `json:"person_id,omitempty"`
	Left     int        `json:"left"`
	Top      int        `json:"top"`
	Width    *int       `json:"width,omitempty"`
	Height   *int       `json:"height,omitempty"`
	Version  int64      `json:"version"`
}

// NewMediaTag creates a tag with a new ID on the photo mediaID.
func NewMediaTag(mediaID uuid.UUID, personID *uuid.UUID, left, top int, width, height *int) *MediaTag {
	return &MediaTag{
		ID:       uuid.New(),
		MediaID:  mediaID,
		PersonID: personID,
		Left:     left,
		Top:      top,
		Width:    width,
		Height:   height,
		Version:  1,
	}
}

// Validate checks the rules a tag holds whatever its image (ADR-015 §1): a
// photo, a corner at or right of and below the image's origin, and a size
// greater than 0 where one is given.
func (t *MediaTag) Validate() error {
	var errs []error
	if t.MediaID == uuid.Nil {
		errs = append(errs, MediaValidationError{Field: "media_id", Message: "cannot be empty"})
	}
	if t.PersonID != nil && *t.PersonID == uuid.Nil {
		errs = append(errs, MediaValidationError{Field: "person_id", Message: "cannot be empty"})
	}
	if t.Left < 0 {
		errs = append(errs, MediaValidationError{Field: "left", Message: "must be at least 0"})
	}
	if t.Top < 0 {
		errs = append(errs, MediaValidationError{Field: "top", Message: "must be at least 0"})
	}
	if t.Width != nil && *t.Width <= 0 {
		errs = append(errs, MediaValidationError{Field: "width", Message: "must be greater than 0"})
	}
	if t.Height != nil && *t.Height <= 0 {
		errs = append(errs, MediaValidationError{Field: "height", Message: "must be greater than 0"})
	}
	return errors.Join(errs...)
}

// FitsImage checks the box against an image of width x height pixels: the
// corner lies inside it, and the box ends at or before its right and bottom
// edges where a size is given (ADR-015 §1).
func (t *MediaTag) FitsImage(width, height int) error {
	var errs []error
	if t.Left >= width {
		errs = append(errs, MediaValidationError{Field: "left", Message: "must be less than the image's width"})
	}
	if t.Top >= height {
		errs = append(errs, MediaValidationError{Field: "top", Message: "must be less than the image's height"})
	}
	if t.Width != nil && t.Left+*t.Width > width {
		errs = append(errs, MediaValidationError{Field: "width", Message: "box ends past the image's right edge"})
	}
	if t.Height != nil && t.Top+*t.Height > height {
		errs = append(errs, MediaValidationError{Field: "height", Message: "box ends past the image's bottom edge"})
	}
	return errors.Join(errs...)
}

// imageFormats are the bare image formats a GEDCOM import stores verbatim as
// an item's type (FORM), and the file extensions that mark an untyped item
// as an image (ADR-015 §1).
var imageFormats = map[string]bool{
	"jpg": true, "jpeg": true, "png": true, "gif": true, "bmp": true,
	"tif": true, "tiff": true, "webp": true,
}

// IsImage reports whether a media item is an image (ADR-015 §1): its MIME
// type is image/*, or its type is a bare image format, or, with no type, its
// file path ends in an image extension. Case is ignored. It is the one test
// both the tag commands and the GEDCOM import use.
func IsImage(mimeType, filePath string) bool {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if mimeType != "" {
		return strings.HasPrefix(mimeType, "image/") || imageFormats[mimeType]
	}
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(strings.ReplaceAll(filePath, `\`, "/"))), ".")
	return imageFormats[ext]
}
