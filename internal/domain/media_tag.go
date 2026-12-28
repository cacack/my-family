package domain

import (
	"errors"
	"math"
	"path"
	"strconv"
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

// SameAs reports whether t and u tag the same face: they name one person,
// whatever their boxes (a photo tags a person once, ADR-015), or both name no
// one with the same box. It is not field equality.
func (t MediaTag) SameAs(u MediaTag) bool {
	if t.PersonID != nil || u.PersonID != nil {
		return equalUUIDPtr(t.PersonID, u.PersonID)
	}
	same := func(x, y *int) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	return t.Left == u.Left && t.Top == u.Top && same(t.Width, u.Width) && same(t.Height, u.Height)
}

// MaxMediaTagPixel is the largest pixel value a tag's box takes: the read
// model stores the box in 32-bit integer columns.
const MaxMediaTagPixel = math.MaxInt32

// Validate checks the rules a tag holds whatever its image (ADR-015 §1): a
// photo, a corner at or right of and below the image's origin, and a size
// greater than 0 where one is given, every value at most MaxMediaTagPixel.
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
	for _, f := range []struct {
		name  string
		value *int
	}{{"left", &t.Left}, {"top", &t.Top}, {"width", t.Width}, {"height", t.Height}} {
		if f.value != nil && *f.value > MaxMediaTagPixel {
			errs = append(errs, MediaValidationError{Field: f.name, Message: "must be at most " + strconv.Itoa(MaxMediaTagPixel)})
		}
	}
	return errors.Join(errs...)
}

// FitsImage checks the box against an image of width x height pixels: the
// corner lies inside it, and the box ends at or before its right and bottom
// edges where a size is given (ADR-015 §1). The edge checks subtract rather
// than add, so a huge size cannot overflow past them.
func (t *MediaTag) FitsImage(width, height int) error {
	var errs []error
	if t.Left >= width {
		errs = append(errs, MediaValidationError{Field: "left", Message: "must be less than the image's width"})
	}
	if t.Top >= height {
		errs = append(errs, MediaValidationError{Field: "top", Message: "must be less than the image's height"})
	}
	if t.Width != nil && t.Left < width && *t.Width > width-t.Left {
		errs = append(errs, MediaValidationError{Field: "width", Message: "box ends past the image's right edge"})
	}
	if t.Height != nil && t.Top < height && *t.Height > height-t.Top {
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
// file path ends in an image extension. Case is ignored.
func IsImage(mimeType, filePath string) bool {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if mimeType != "" {
		return strings.HasPrefix(mimeType, "image/") || imageFormats[mimeType]
	}
	return imageFormats[fileExtension(filePath)]
}

// otherFormats are the common bare formats and file extensions that are not
// an image's.
var otherFormats = map[string]bool{
	// Documents, text, data and archives
	"pdf": true, "ps": true, "doc": true, "docx": true, "odt": true, "rtf": true, "pages": true,
	"wpd": true, "wps": true, "ole": true, // ole: an embedded object, a GEDCOM 5.5 format
	"txt": true, "text": true, "md": true, "htm": true, "html": true, "xhtml": true, "url": true,
	"xls": true, "xlsx": true, "ods": true, "csv": true, "ppt": true, "pptx": true, "odp": true,
	"xml": true, "json": true, "epub": true, "mobi": true, "ged": true, "gedcom": true,
	"zip": true, "gz": true, "7z": true, "rar": true, "tar": true,
	// Sound
	"audio": true, "wav": true, "mp3": true, "m4a": true, "aac": true, "ogg": true, "oga": true,
	"opus": true, "flac": true, "wma": true, "aif": true, "aiff": true, "mid": true, "midi": true, "amr": true,
	// Video
	"video": true, "mp4": true, "m4v": true, "mov": true, "avi": true, "mkv": true, "webm": true,
	"wmv": true, "flv": true, "mpg": true, "mpeg": true, "3gp": true, "ogv": true, "vob": true, "mts": true,
}

// MayBeImage reports whether an item known only by its type and file path may
// be an image (ADR-015 §1): it is one (IsImage), or it names a file and
// neither its type nor the path names another format. A type that says nothing
// is a word that is no known format, such as a GEDCOM FORM of photo, or
// application/octet-stream, which an export writes for an unknown one. It is
// the import's test; repository.MediaReadModel.MayBeImage, for items
// already imported, is true of any that stores no file, whatever its type.
func MayBeImage(mimeType, filePath string) bool {
	if IsImage(mimeType, filePath) {
		return true
	}
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if strings.Contains(mimeType, "/") && mimeType != "application/octet-stream" {
		return false
	}
	return strings.TrimSpace(filePath) != "" && !otherFormats[strings.TrimPrefix(mimeType, ".")] && !otherFormats[fileExtension(filePath)]
}

// fileExtension is the extension of filePath, a Windows path included, in
// lower case and without its dot.
func fileExtension(filePath string) string {
	return strings.TrimPrefix(strings.ToLower(path.Ext(strings.ReplaceAll(filePath, `\`, "/"))), ".")
}
