package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/google/uuid"
)

// MaxMediaTitleLength is the maximum title length, in characters.
const MaxMediaTitleLength = 500

// ValidEntityTypes for media attachment.
var ValidEntityTypes = []string{"person", "family", "source"}

// MediaFile represents a single file reference in a GEDCOM OBJE record.
// GEDCOM 7.0 supports multiple files per media object (e.g., high-res and thumbnail).
type MediaFile struct {
	Path         string             `json:"path"`                   // File path or URL (FILE)
	Format       string             `json:"format,omitempty"`       // MIME type (FORM) - e.g., "image/jpeg"
	MediaType    string             `json:"media_type,omitempty"`   // Type categorization (MEDI) - e.g., "PHOTO", "VIDEO"
	MediaPhrase  string             `json:"media_phrase,omitempty"` // MEDI's PHRASE, the free text that goes with MEDI OTHER (GEDCOM 7.0, #1976)
	Title        string             `json:"title,omitempty"`        // Title for this specific file (TITL)
	Translations []MediaTranslation `json:"translations,omitempty"` // GEDCOM 7.0 FILE-TRAN translations
	// What the GEDCOM file says of the file it names but does not carry, from
	// Ancestry's _SIZE, _WDTH and _HGHT under FORM (#1569): bytes and pixels, 0
	// when it does not say. Media.FileSize is the size of a stored file.
	DeclaredSize   int64 `json:"declared_size,omitempty"`
	DeclaredWidth  int   `json:"declared_width,omitempty"`
	DeclaredHeight int   `json:"declared_height,omitempty"`
}

// MediaTranslation represents an alternate version of a file (GEDCOM 7.0 FILE-TRAN).
// Examples: transcripts for audio, thumbnails for images, different format conversions.
type MediaTranslation struct {
	Path   string `json:"path"`   // File path or URL
	Format string `json:"format"` // MIME type of the translation
}

// Media represents a media file attached to an entity.
type Media struct {
	ID            uuid.UUID `json:"id"`
	EntityType    string    `json:"entity_type"` // "person", "family", "source"
	EntityID      uuid.UUID `json:"entity_id"`   // ID of attached entity
	Title         string    `json:"title"`       // Display title (required)
	Description   string    `json:"description,omitempty"`
	MimeType      string    `json:"mime_type,omitempty"`
	MediaType     MediaType `json:"media_type,omitempty"`
	Filename      string    `json:"filename,omitempty"`
	FileSize      int64     `json:"file_size,omitempty"`
	FileData      []byte    `json:"file_data,omitempty"`
	ThumbnailData []byte    `json:"thumbnail_data,omitempty"`
	CropLeft      *int      `json:"crop_left,omitempty"`
	CropTop       *int      `json:"crop_top,omitempty"`
	CropWidth     *int      `json:"crop_width,omitempty"`
	CropHeight    *int      `json:"crop_height,omitempty"`
	GedcomXref    string    `json:"gedcom_xref,omitempty"` // Original GEDCOM @XREF@ for round-trip
	// Where on its owner a GEDCOM import found the item's link (#1753): under
	// one of the owner's events or attributes, named by FactType and FactID as
	// a citation names its fact (the owner's ID for the birth, death or
	// marriage held on its record, #1319), or under a citation (CitationID).
	// All empty for a link on the owner's record itself.
	// These are the item's first place; MorePlaces holds the others, in file
	// order, where its owner linked it more than once (#1973).
	FactType   FactType     `json:"fact_type,omitempty"`
	FactID     *uuid.UUID   `json:"fact_id,omitempty"`
	CitationID *uuid.UUID   `json:"citation_id,omitempty"`
	MorePlaces []MediaPlace `json:"more_places,omitempty"`
	// ProfilePhoto marks the image that shows its owner, a person (#1871): a
	// GEDCOM _PRIM Y on the person's link. A person has at most one.
	ProfilePhoto bool `json:"profile_photo,omitempty"`
	// ExternalIDs are the record's identifiers in other systems, such as
	// Ancestry's _OID, and Date its DATE (#1569). Only an import sets them.
	ExternalIDs []ExternalIdentifier `json:"external_ids,omitempty"`
	Date        *GenDate             `json:"date,omitempty"`
	Version     int64                `json:"version"` // Optimistic locking version
	// GEDCOM 7.0 enhanced fields
	Files        []MediaFile `json:"files,omitempty"`        // Multiple file references (GEDCOM 7.0)
	Format       string      `json:"format,omitempty"`       // Primary format/MIME type (FORM)
	Translations []string    `json:"translations,omitempty"` // Translated titles (GEDCOM 7.0)
}

// MediaPlace is one place on its owner where a GEDCOM import found a media
// item's link (#1753, #1973): under an event or attribute (FactType and
// FactID), under a citation (CitationID), or, all empty, on the owner's
// record itself.
type MediaPlace struct {
	FactType   FactType   `json:"fact_type,omitempty"`
	FactID     *uuid.UUID `json:"fact_id,omitempty"`
	CitationID *uuid.UUID `json:"citation_id,omitempty"`
}

// Equal reports whether p and q are the same place.
func (p MediaPlace) Equal(q MediaPlace) bool {
	return p.FactType == q.FactType && equalUUIDPtr(p.FactID, q.FactID) && equalUUIDPtr(p.CitationID, q.CitationID)
}

func equalUUIDPtr(a, b *uuid.UUID) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// MediaPlaces returns every place of an item: first, then more.
func MediaPlaces(first MediaPlace, more []MediaPlace) []MediaPlace {
	return append([]MediaPlace{first}, more...)
}

// MediaUnplaceFactChange is the MediaUpdated change a life event delete
// writes (#1945): its value is the deleted event's id, and the item's places
// under it move onto the owner's record (WithoutFactPlace), applied to the
// places as they stand when it is projected. It is not a field of the item,
// so each reader of MediaUpdated changes handles it on its own terms:
//
//   - command.lifeEventMediaWrites writes it, and a branch merge that
//     replays the delete writes it for any item still under the event
//     (command.unplaceMergedLifeEventMedia, #2067);
//   - the repository projector applies it only once the event is gone;
//   - query.summarizeStreams and the history fold key each one by its event,
//     so two never conflict and a merge conflict values it as a place change;
//   - query's rollback fold skips it, as a rollback does not reverse it;
//   - query.fieldChanges shows it in change history as a place change.
//
// A new reader of MediaUpdated changes must handle it too.
const MediaUnplaceFactChange = "unplace_fact_id"

// MediaAddPlacesChange is the MediaUpdated change a person merge writes on
// the item it keeps of a media group when it drops the other (#2048): its
// value is a []MediaPlace, and each place the item lacks is added to its
// MorePlaces (WithPlaces), applied to the places as they stand when it is
// projected. Like MediaUnplaceFactChange it is not a field of the item, and
// every reader listed there handles it as it does that one: a rollback skips
// it, as the dropped item that held the places is gone, so taking them off
// would lose them.
const MediaAddPlacesChange = "add_places"

// MediaPlacesChange is the MediaUpdated change that sets all of an item's
// places, as a []MediaPlace, the first the item's own (#842). Only a merge
// revert writes it: the two changes above are one-way, so neither can put the
// earlier places back. Unlike them it is a plain field of the item. A place
// under a fact that is gone moves onto the owner's record when it is
// projected, as a restored item's does.
const MediaPlacesChange = "places"

// WithPlaces returns places with each of more it lacks appended, and whether
// any was.
func WithPlaces(places, more []MediaPlace) ([]MediaPlace, bool) {
	added := false
	for _, p := range more {
		if !slices.ContainsFunc(places, p.Equal) {
			places, added = append(places, p), true
		}
	}
	return places, added
}

// WithoutFactPlace returns places with each place under the fact id replaced
// by the owner's record, kept once, and whether any was (#1945). For a
// non-empty places it never returns an empty slice, so the result's first
// place can stand as the item's own (the projector reads places[0]).
func WithoutFactPlace(places []MediaPlace, id uuid.UUID) ([]MediaPlace, bool) {
	var out []MediaPlace
	moved := false
	for _, p := range places {
		if p.FactID != nil && *p.FactID == id {
			p, moved = MediaPlace{}, true
		}
		if !slices.ContainsFunc(out, p.Equal) {
			out = append(out, p)
		}
	}
	return out, moved
}

// Places returns every place of m (MediaPlaces).
func (m *Media) Places() []MediaPlace {
	return MediaPlaces(MediaPlace{FactType: m.FactType, FactID: m.FactID, CitationID: m.CitationID}, m.MorePlaces)
}

// validate reports what is wrong with p: a link sits under one event or one
// citation, never both.
func (p MediaPlace) validate() []error {
	var errs []error
	if (p.FactID == nil) != (p.FactType == "") {
		errs = append(errs, MediaValidationError{Field: "fact_id", Message: "fact_type and fact_id must be set together"})
	}
	if p.FactID != nil && p.CitationID != nil {
		errs = append(errs, MediaValidationError{Field: "citation_id", Message: "cannot be set with fact_id"})
	}
	return errs
}

// MarshalPlacesToJSON serializes places to JSON for database storage.
func MarshalPlacesToJSON(places []MediaPlace) ([]byte, error) {
	if len(places) == 0 {
		return nil, nil
	}
	return json.Marshal(places)
}

// UnmarshalPlacesFromJSON deserializes JSON to places.
func UnmarshalPlacesFromJSON(data []byte) ([]MediaPlace, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var places []MediaPlace
	if err := json.Unmarshal(data, &places); err != nil {
		return nil, fmt.Errorf("unmarshal media places: %w", err)
	}
	return places, nil
}

// MediaValidationError represents a validation error for a Media.
type MediaValidationError struct {
	Field   string
	Message string
}

func (e MediaValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// NewMedia creates a new Media with the given required fields.
func NewMedia(title string, entityType string, entityID uuid.UUID) *Media {
	return &Media{
		ID:         uuid.New(),
		Title:      title,
		EntityType: entityType,
		EntityID:   entityID,
		Version:    1,
	}
}

// Validate checks if the media has valid data.
func (m *Media) Validate() error {
	var errs []error

	// Title optional, as an imported OBJE may have none (#1975); max
	// MaxMediaTitleLength chars. An upload requires one (UploadMedia).
	if utf8.RuneCountInString(m.Title) > MaxMediaTitleLength {
		errs = append(errs, MediaValidationError{Field: "title", Message: fmt.Sprintf("cannot exceed %d characters", MaxMediaTitleLength)})
	}

	// EntityType must be valid
	if !isValidEntityType(m.EntityType) {
		errs = append(errs, MediaValidationError{Field: "entity_type", Message: fmt.Sprintf("must be one of: person, family, source; got: %s", m.EntityType)})
	}

	// EntityID required
	if m.EntityID == uuid.Nil {
		errs = append(errs, MediaValidationError{Field: "entity_id", Message: "cannot be empty"})
	}

	for _, place := range m.Places() {
		errs = append(errs, place.validate()...)
	}

	// MediaType validation
	if !m.MediaType.IsValid() {
		errs = append(errs, MediaValidationError{Field: "media_type", Message: fmt.Sprintf("invalid value: %s", m.MediaType)})
	}

	// If FileData present, require FileSize and MimeType
	if len(m.FileData) > 0 {
		if m.FileSize <= 0 {
			errs = append(errs, MediaValidationError{Field: "file_size", Message: "must be greater than 0 when file data is present"})
		}
		if m.MimeType == "" {
			errs = append(errs, MediaValidationError{Field: "mime_type", Message: "required when file data is present"})
		}
	}

	// The upload size limit is the server's setting (MEDIA_MAX_FILE_SIZE_MB,
	// #1866), enforced as the upload is read, not here: an item stored under
	// a higher limit stays valid after the limit is lowered.

	if m.ProfilePhoto {
		errs = append(errs, m.validateProfilePhoto()...)
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// validateProfilePhoto reports why m cannot be its owner's profile photo:
// only a person's image can be (#1871).
func (m *Media) validateProfilePhoto() []error {
	var errs []error
	if m.EntityType != "person" {
		errs = append(errs, MediaValidationError{Field: "profile_photo", Message: "only a person's media can be a profile photo"})
	}
	if !MediaIsImage(m.MimeType, m.Filename, m.Files) {
		errs = append(errs, MediaValidationError{Field: "profile_photo", Message: "only an image can be a profile photo"})
	}
	return errs
}

// MediaIsImage reports whether an item is an image (IsImage), testing its
// stored file name, else its first file reference's path.
func MediaIsImage(mimeType, filename string, files []MediaFile) bool {
	if filename == "" && len(files) > 0 {
		filename = files[0].Path
	}
	return IsImage(mimeType, filename)
}

// isValidEntityType checks if the entity type is valid.
func isValidEntityType(entityType string) bool {
	for _, valid := range ValidEntityTypes {
		if entityType == valid {
			return true
		}
	}
	return false
}

// MarshalFilesToJSON serializes the Files slice to JSON for database storage.
func MarshalFilesToJSON(files []MediaFile) ([]byte, error) {
	if len(files) == 0 {
		return nil, nil
	}
	return json.Marshal(files)
}

// UnmarshalFilesFromJSON deserializes JSON to a Files slice.
func UnmarshalFilesFromJSON(data []byte) ([]MediaFile, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var files []MediaFile
	if err := json.Unmarshal(data, &files); err != nil {
		return nil, fmt.Errorf("unmarshal media files: %w", err)
	}
	return files, nil
}

// MarshalExternalIDsToJSON serializes a media item's external IDs to JSON for
// database storage.
func MarshalExternalIDsToJSON(ids []ExternalIdentifier) ([]byte, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return json.Marshal(ids)
}

// UnmarshalExternalIDsFromJSON deserializes JSON to external IDs.
func UnmarshalExternalIDsFromJSON(data []byte) ([]ExternalIdentifier, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var ids []ExternalIdentifier
	if err := json.Unmarshal(data, &ids); err != nil {
		return nil, fmt.Errorf("unmarshal external ids: %w", err)
	}
	return ids, nil
}

// MarshalTranslationsToJSON serializes the Translations slice to JSON for database storage.
func MarshalTranslationsToJSON(translations []string) ([]byte, error) {
	if len(translations) == 0 {
		return nil, nil
	}
	return json.Marshal(translations)
}

// UnmarshalTranslationsFromJSON deserializes JSON to a Translations slice.
func UnmarshalTranslationsFromJSON(data []byte) ([]string, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var translations []string
	if err := json.Unmarshal(data, &translations); err != nil {
		return nil, fmt.Errorf("unmarshal translations: %w", err)
	}
	return translations, nil
}
