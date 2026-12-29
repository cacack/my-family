package repository

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// ErrBranchesUnsupported is returned by a branch-scoped WRITE when the underlying
// read-model schema predates branch support and cannot represent a branch's
// copy-on-write shadow row (ADR-005). SQLite cannot alter a table's PRIMARY KEY in
// place, so a database created before #669 keeps its single-column `id` key (as
// does one created before #757 for life_events, attributes and associations, or
// before #758 for sources, source_external_ids, citations and notes, or before
// #759 for media): a
// shadow row (same id, different branch_id) would violate it. Rather than let such
// a database look branch-capable and then fail with an opaque constraint error,
// branch writes are refused up front with this error. Mainline (MainBranchID)
// reads and writes are unaffected. `myfamily rebuild` re-creates the read-model
// tables at the current schema and restores full branch support (#680).
var ErrBranchesUnsupported = errors.New(
	"read-model schema predates branch support; stop the server and run `myfamily rebuild` to enable branch writes")

// MarshalNoteTranslations serializes shared-note (SNOTE) translations for storage
// in a text/JSON column. It returns an empty string when there are none, so
// callers can persist SQL NULL for notes without translations.
func MarshalNoteTranslations(translations []domain.NoteTranslation) string {
	if len(translations) == 0 {
		return ""
	}
	data, err := json.Marshal(translations)
	if err != nil {
		return ""
	}
	return string(data)
}

// UnmarshalNoteTranslations parses shared-note (SNOTE) translations from a
// text/JSON column. It returns nil for empty input, and logs and returns nil
// for malformed input so corrupt/legacy rows are visible rather than silently
// dropped.
func UnmarshalNoteTranslations(data string) []domain.NoteTranslation {
	if data == "" {
		return nil
	}
	var translations []domain.NoteTranslation
	if err := json.Unmarshal([]byte(data), &translations); err != nil {
		slog.Warn("failed to unmarshal note translations; dropping", "error", err)
		return nil
	}
	return translations
}

// UnmarshalAddress parses a structured address from a JSON column. It returns
// nil for empty input, and logs and returns nil for malformed input so a
// corrupt row is visible rather than silently read back as "no address".
func UnmarshalAddress(data []byte, table string, id uuid.UUID) *domain.Address {
	var addr domain.Address
	if !unmarshalJSONColumn(data, &addr, table, "address", id) {
		return nil
	}
	return &addr
}

// UnmarshalStrings parses a JSON string-array column (e.g. a submitter's phone
// or email list), with the same empty/malformed handling as UnmarshalAddress.
func UnmarshalStrings(data []byte, table, column string, id uuid.UUID) []string {
	var values []string
	if !unmarshalJSONColumn(data, &values, table, column, id) {
		return nil
	}
	return values
}

// MarshalJSONList serializes a list for a text/JSON column. It returns an
// empty string for an empty list, so callers store SQL NULL.
func MarshalJSONList[T any](values []T) string {
	if len(values) == 0 {
		return ""
	}
	data, err := json.Marshal(values)
	if err != nil {
		return ""
	}
	return string(data)
}

// UnmarshalReferenceNumbers parses a record's REFNs (#1856) from a JSON
// column, with the same empty/malformed handling as UnmarshalAddress.
func UnmarshalReferenceNumbers(data []byte, table string, id uuid.UUID) []domain.ReferenceNumber {
	var values []domain.ReferenceNumber
	if !unmarshalJSONColumn(data, &values, table, "reference_numbers", id) {
		return nil
	}
	return values
}

// UnmarshalGedcomExtensions parses a record's kept extension structures
// (#1858) from a JSON column, with the same empty/malformed handling as
// UnmarshalAddress.
func UnmarshalGedcomExtensions(data []byte, table string, id uuid.UUID) []domain.GedcomExtension {
	var values []domain.GedcomExtension
	if !unmarshalJSONColumn(data, &values, table, "gedcom_extensions", id) {
		return nil
	}
	return values
}

// MarshalCoordinateOrigin serializes a coordinate pair's origin (#1563) for
// a text/JSON column. It returns an empty string for none, so callers store
// SQL NULL, which reads as imported.
func MarshalCoordinateOrigin(origin *domain.CoordinateOrigin) string {
	if origin == nil {
		return ""
	}
	data, err := json.Marshal(origin)
	if err != nil {
		return ""
	}
	return string(data)
}

// UnmarshalCoordinateOrigin parses a coordinate pair's origin from a JSON
// column, with the same empty/malformed handling as UnmarshalAddress.
func UnmarshalCoordinateOrigin(data []byte, table, column string, id uuid.UUID) *domain.CoordinateOrigin {
	var origin domain.CoordinateOrigin
	if !unmarshalJSONColumn(data, &origin, table, column, id) {
		return nil
	}
	return &origin
}

// unmarshalJSONColumn decodes data into dst, reporting whether it holds a value.
func unmarshalJSONColumn(data []byte, dst any, table, column string, id uuid.UUID) bool {
	if len(data) == 0 {
		return false
	}
	if err := json.Unmarshal(data, dst); err != nil {
		slog.Warn("failed to unmarshal read-model JSON column; dropping",
			"table", table, "column", column, "id", id, "error", err)
		return false
	}
	return true
}

// PersonReadModel represents a person in the read model.
type PersonReadModel struct {
	ID                  uuid.UUID                `json:"id"`
	GivenName           string                   `json:"given_name"`
	Surname             string                   `json:"surname"`
	FullName            string                   `json:"full_name"`
	Gender              domain.Gender            `json:"gender,omitempty"`
	BirthDateRaw        string                   `json:"birth_date_raw,omitempty"`
	BirthDateSort       *time.Time               `json:"-"` // internal sort key; BC years cannot encode as JSON (#1065)
	BirthPlace          string                   `json:"birth_place,omitempty"`
	BirthPlaceLat       *string                  `json:"birth_place_lat,omitempty"`
	BirthPlaceLong      *string                  `json:"birth_place_long,omitempty"`
	BirthPlaceOrigin    *domain.CoordinateOrigin `json:"birth_place_origin,omitempty"` // nil reads as imported (#1563)
	DeathDateRaw        string                   `json:"death_date_raw,omitempty"`
	DeathDateSort       *time.Time               `json:"-"` // internal sort key; BC years cannot encode as JSON (#1065)
	DeathPlace          string                   `json:"death_place,omitempty"`
	DeathPlaceLat       *string                  `json:"death_place_lat,omitempty"`
	DeathPlaceLong      *string                  `json:"death_place_long,omitempty"`
	DeathPlaceOrigin    *domain.CoordinateOrigin `json:"death_place_origin,omitempty"` // nil reads as imported (#1563)
	Notes               string                   `json:"notes,omitempty"`
	BirthNotes          string                   `json:"birth_notes,omitempty"`       // NOTEs under BIRT (#1250)
	DeathNotes          string                   `json:"death_notes,omitempty"`       // NOTEs under DEAT (#1250)
	BirthTypeDetail     string                   `json:"birth_type_detail,omitempty"` // TYPE under BIRT (#1284)
	DeathTypeDetail     string                   `json:"death_type_detail,omitempty"` // TYPE under DEAT (#1284)
	ResearchStatus      domain.ResearchStatus    `json:"research_status,omitempty"`
	BrickWallNote       string                   `json:"brick_wall_note,omitempty"`
	BrickWallSince      *time.Time               `json:"brick_wall_since,omitempty"`
	BrickWallResolvedAt *time.Time               `json:"brick_wall_resolved_at,omitempty"`
	Restriction         domain.Restriction       `json:"restriction,omitempty"`       // GEDCOM RESN (ADR-008 §2)
	LivingOverride      domain.LivingOverride    `json:"living_override,omitempty"`   // editor's override of the living rule (ADR-008 §1)
	GedcomXref          string                   `json:"gedcom_xref,omitempty"`       // xref the person was imported under, kept on export (#1849)
	ReferenceNumbers    []domain.ReferenceNumber `json:"reference_numbers,omitempty"` // the record's REFNs (#1856)
	UIDs                []string                 `json:"uids,omitempty"`              // the record's UIDs (#1856)
	GedcomExtensions    []domain.GedcomExtension `json:"gedcom_extensions,omitempty"` // extensions kept as written (#1858)
	// DeathEvidence and LivingRefDate are the projected inputs of the living
	// rule (see SetLivingFacts); LivingFacts assembles them.
	DeathEvidence bool       `json:"-"`
	LivingRefDate *time.Time `json:"-"` // BC years cannot encode as JSON (#1065)
	Version       int64      `json:"version"`
	UpdatedAt     time.Time  `json:"updated_at"`
	// Visibility is Visible on every row a store returns. The read side sets
	// it on the placeholder it shows instead of a protected person
	// (PlaceholderPerson, ADR-008 §3): Placeholder for a living person, Hidden
	// for a private one, which keeps its slot in charts and families but is
	// not found on its own.
	Visibility Visibility `json:"-"`
}

// LivingFacts returns the person's living-rule inputs (ADR-008 §1).
func (p *PersonReadModel) LivingFacts() domain.LivingFacts {
	return domain.LivingFacts{Override: p.LivingOverride, DeathEvidence: p.DeathEvidence, ReferenceDate: p.LivingRefDate}
}

// FamilyReadModel represents a family in the read model. The partner names are
// not stored: every read resolves them from the person overlay of the branch
// it reads, and SaveFamily ignores them (#1207, see family_names.go).
type FamilyReadModel struct {
	ID                  uuid.UUID                `json:"id"`
	Partner1ID          *uuid.UUID               `json:"partner1_id,omitempty"`
	Partner1GivenName   string                   `json:"partner1_given_name,omitempty"`
	Partner1Surname     string                   `json:"partner1_surname,omitempty"`
	Partner2ID          *uuid.UUID               `json:"partner2_id,omitempty"`
	Partner2GivenName   string                   `json:"partner2_given_name,omitempty"`
	Partner2Surname     string                   `json:"partner2_surname,omitempty"`
	RelationshipType    domain.RelationType      `json:"relationship_type,omitempty"`
	MarriageDateRaw     string                   `json:"marriage_date_raw,omitempty"`
	MarriageDateSort    *time.Time               `json:"-"` // internal sort key; BC years cannot encode as JSON (#1065)
	MarriagePlace       string                   `json:"marriage_place,omitempty"`
	MarriagePlaceLat    *string                  `json:"marriage_place_lat,omitempty"`
	MarriagePlaceLong   *string                  `json:"marriage_place_long,omitempty"`
	MarriagePlaceOrigin *domain.CoordinateOrigin `json:"marriage_place_origin,omitempty"` // nil reads as imported (#1563)
	MarriageNotes       string                   `json:"marriage_notes,omitempty"`        // NOTEs under MARR (#1250)
	MarriageTypeDetail  string                   `json:"marriage_type_detail,omitempty"`  // TYPE under MARR (#1284)
	Notes               string                   `json:"notes,omitempty"`                 // the FAM record's own NOTEs (#1267)
	Restriction         domain.Restriction       `json:"restriction,omitempty"`           // GEDCOM RESN (ADR-008 §2)
	GedcomXref          string                   `json:"gedcom_xref,omitempty"`           // xref the family was imported under, kept on export (#1849)
	ReferenceNumbers    []domain.ReferenceNumber `json:"reference_numbers,omitempty"`     // the record's REFNs (#1856)
	UIDs                []string                 `json:"uids,omitempty"`                  // the record's UIDs (#1856)
	GedcomExtensions    []domain.GedcomExtension `json:"gedcom_extensions,omitempty"`     // extensions kept as written (#1858)
	ChildCount          int                      `json:"child_count"`
	Version             int64                    `json:"version"`
	UpdatedAt           time.Time                `json:"updated_at"`
}

// FamilyChildReadModel represents a child in a family. The person names are
// resolved on every read, not stored (#1207, see FamilyReadModel).
type FamilyChildReadModel struct {
	FamilyID         uuid.UUID                `json:"family_id"`
	PersonID         uuid.UUID                `json:"person_id"`
	PersonGivenName  string                   `json:"person_given_name"`
	PersonSurname    string                   `json:"person_surname"`
	RelationshipType domain.ChildRelationType `json:"relationship_type"`
	Sequence         *int                     `json:"sequence,omitempty"`
	PedigreePhrase   string                   `json:"pedigree_phrase,omitempty"`   // the FAMC's PEDI PHRASE (#1977)
	Notes            string                   `json:"notes,omitempty"`             // the FAMC's NOTEs (#1977)
	GedcomExtensions []domain.GedcomExtension `json:"gedcom_extensions,omitempty"` // the CHIL's extensions kept as written (#1858)
}

// PedigreeEdge represents a parent-child relationship for pedigree traversal.
// FatherName and MotherName are resolved on every read, not stored (#1207, see
// FamilyReadModel).
type PedigreeEdge struct {
	PersonID   uuid.UUID  `json:"person_id"`
	FatherID   *uuid.UUID `json:"father_id,omitempty"`
	MotherID   *uuid.UUID `json:"mother_id,omitempty"`
	FatherName string     `json:"father_name,omitempty"`
	MotherName string     `json:"mother_name,omitempty"`
}

// SourceReadModel represents a source in the read model.
type SourceReadModel struct {
	ID              uuid.UUID          `json:"id"`
	SourceType      domain.SourceType  `json:"source_type"`
	Title           string             `json:"title"`
	Author          string             `json:"author,omitempty"`
	Publisher       string             `json:"publisher,omitempty"`
	PublishDateRaw  string             `json:"publish_date_raw,omitempty"`
	PublishDateSort *time.Time         `json:"-"` // internal sort key; BC years cannot encode as JSON (#1065)
	URL             string             `json:"url,omitempty"`
	RepositoryID    *uuid.UUID         `json:"repository_id,omitempty"`
	RepositoryName  string             `json:"repository_name,omitempty"`
	CollectionName  string             `json:"collection_name,omitempty"`
	CallNumber      string             `json:"call_number,omitempty"`
	Notes           string             `json:"notes,omitempty"`
	GedcomXref      string             `json:"gedcom_xref,omitempty"`
	Restriction     domain.Restriction `json:"restriction,omitempty"` // GEDCOM RESN (ADR-008 §2)
	CitationCount   int                `json:"citation_count"`
	Version         int64              `json:"version"`
	UpdatedAt       time.Time          `json:"updated_at"`
}

// CitationReadModel represents a citation in the read model.
type CitationReadModel struct {
	ID            uuid.UUID            `json:"id"`
	SourceID      uuid.UUID            `json:"source_id"`
	SourceTitle   string               `json:"source_title"`
	FactType      domain.FactType      `json:"fact_type"`
	FactOwnerID   uuid.UUID            `json:"fact_owner_id"`
	FactID        *uuid.UUID           `json:"fact_id,omitempty"` // cited life event or attribute (#1294)
	Page          string               `json:"page,omitempty"`
	Volume        string               `json:"volume,omitempty"`
	SourceQuality domain.SourceQuality `json:"source_quality,omitempty"`
	InformantType domain.InformantType `json:"informant_type,omitempty"`
	EvidenceType  domain.EvidenceType  `json:"evidence_type,omitempty"`
	QuotedText    string               `json:"quoted_text,omitempty"`
	EntryDate     string               `json:"entry_date,omitempty"` // GEDCOM DATA.DATE, as written (#1853)
	Analysis      string               `json:"analysis,omitempty"`
	TemplateID    string               `json:"template_id,omitempty"`
	FieldsJSON    string               `json:"fields_json,omitempty"` // JSON-serialized map[string]string
	GedcomXref    string               `json:"gedcom_xref,omitempty"`
	Restriction   domain.Restriction   `json:"restriction,omitempty"` // GEDCOM RESN (ADR-008 §2)
	// GedcomExtensions are the citation's and its DATA's extensions kept as
	// written (#1858).
	GedcomExtensions []domain.GedcomExtension `json:"gedcom_extensions,omitempty"`
	Version          int64                    `json:"version"`
	CreatedAt        time.Time                `json:"created_at"`
}

// MediaContent is one stored file of a media item: its bytes, or the hash that
// names it in the media directory (ADR-020 §2). It is empty when none is
// stored.
type MediaContent struct {
	Data []byte
	Hash string
}

// Empty reports whether no file is stored.
func (c MediaContent) Empty() bool { return len(c.Data) == 0 && c.Hash == "" }

// MediaReadModel represents a media file in the read model.
type MediaReadModel struct {
	ID            uuid.UUID        `json:"id"`
	EntityType    string           `json:"entity_type"`
	EntityID      uuid.UUID        `json:"entity_id"`
	Title         string           `json:"title"`
	Description   string           `json:"description,omitempty"`
	MimeType      string           `json:"mime_type"`
	MediaType     domain.MediaType `json:"media_type"`
	Filename      string           `json:"filename"`
	FileSize      int64            `json:"file_size"`
	FileData      []byte           `json:"-"` // Excluded from JSON by default
	ThumbnailData []byte           `json:"-"` // Excluded from JSON by default
	// ContentHash and ThumbnailHash name files in the media directory
	// (ADR-020 §2), in place of FileData and ThumbnailData. They are internal:
	// GetMediaWithData alone returns them, and no API response carries one.
	ContentHash   string              `json:"-"`
	ThumbnailHash string              `json:"-"`
	HasContent    bool                `json:"has_content"`   // Whether a file is stored, as bytes or a hash, derived on every read like HasThumbnail (#1732); not stored, so SaveMedia ignores it
	HasThumbnail  bool                `json:"has_thumbnail"` // Derived on every read without loading bytes (#903); not stored, so SaveMedia ignores it
	CropLeft      *int                `json:"crop_left,omitempty"`
	CropTop       *int                `json:"crop_top,omitempty"`
	CropWidth     *int                `json:"crop_width,omitempty"`
	CropHeight    *int                `json:"crop_height,omitempty"`
	GedcomXref    string              `json:"gedcom_xref,omitempty"`
	Restriction   domain.Restriction  `json:"restriction,omitempty"` // GEDCOM RESN (ADR-008 §2)
	GroupID       *uuid.UUID          `json:"group_id,omitempty"`    // shared by the copies of one imported OBJE record (MediaCreated.GroupID)
	FactType      domain.FactType     `json:"fact_type,omitempty"`   // with FactID, the event or attribute the GEDCOM link sat under (domain.Media.FactType, #1753)
	FactID        *uuid.UUID          `json:"fact_id,omitempty"`
	CitationID    *uuid.UUID          `json:"citation_id,omitempty"`   // the citation the GEDCOM link sat under (#1753)
	MorePlaces    []domain.MediaPlace `json:"more_places,omitempty"`   // the item's other places (domain.Media.MorePlaces, #1973)
	ProfilePhoto  bool                `json:"profile_photo,omitempty"` // the owner's profile photo (domain.Media.ProfilePhoto, #1871)
	// The record's identifiers in other systems and its DATE, set by import
	// (domain.Media.ExternalIDs, #1569).
	ExternalIDs []domain.ExternalIdentifier `json:"external_ids,omitempty"`
	DateRaw     string                      `json:"date_raw,omitempty"`
	Version     int64                       `json:"version"`
	CreatedAt   time.Time                   `json:"created_at"`
	UpdatedAt   time.Time                   `json:"updated_at"`
	// GEDCOM 7.0 enhanced fields
	Files        []domain.MediaFile `json:"files,omitempty"`        // Multiple file references (GEDCOM 7.0)
	Format       string             `json:"format,omitempty"`       // Primary format/MIME type (FORM)
	Translations []string           `json:"translations,omitempty"` // Translated titles (GEDCOM 7.0)

	// FromLibrary reports that the content facts are those of a file in the
	// media library (ADR-020 §7), which the API sets; the stores never do.
	FromLibrary bool `json:"-"`

	// importedFiles is what LibraryPath reads once Privacy.ShowMediaFiles has
	// shortened Files. Unexported, so that no response can carry it.
	importedFiles []domain.MediaFile
}

// LibraryPath is the path of Files[i] as imported, whoever reads it, for
// looking the file up in the media library (ADR-020 §7). It is "" when there is
// no such file, or it names no path. Readers below editor may not see it
// (ADR-008 §4), so it is not for a response, an error or a header.
func (m *MediaReadModel) LibraryPath(i int) string {
	files := m.importedFiles
	if files == nil {
		files = m.Files
	}
	if i < 0 || i >= len(files) {
		return ""
	}
	return files[i].Path
}

// Places returns every place of m: its first, then MorePlaces.
func (m MediaReadModel) Places() []domain.MediaPlace {
	return domain.MediaPlaces(domain.MediaPlace{FactType: m.FactType, FactID: m.FactID, CitationID: m.CitationID}, m.MorePlaces)
}

// IsImage reports whether the item is an image (domain.IsImage), testing its
// stored file name, else its first file reference's path.
func (m MediaReadModel) IsImage() bool {
	return domain.MediaIsImage(m.MimeType, m.Filename, m.Files)
}

// MayBeImage reports whether the tags and the profile photo mark m has are to
// be used: not when it stores a file that is not an image. An item without a
// stored file may show an image of the media library whatever its GEDCOM type
// says (#2261). The stores cannot look there: the commands did before they
// marked or tagged it, and the import went by domain.MayBeImage, a
// stricter test of the type and path alone. m is as a store returned it, before
// ShowGroupContent or the library's facts are set on it.
func (m MediaReadModel) MayBeImage() bool {
	return !m.HasContent || m.IsImage()
}

// MediaTagReadModel is a box on a photo, optionally naming the person in it
// (domain.MediaTag, ADR-015). PersonID nil is an unknown face.
type MediaTagReadModel struct {
	ID        uuid.UUID  `json:"id"`
	MediaID   uuid.UUID  `json:"media_id"`
	PersonID  *uuid.UUID `json:"person_id,omitempty"`
	Left      int        `json:"left"`
	Top       int        `json:"top"`
	Width     *int       `json:"width,omitempty"`
	Height    *int       `json:"height,omitempty"`
	Version   int64      `json:"version"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	// Redacted is set by query.PrivacyStore on a tag whose person is
	// protected: PersonID stays, the API names no one (ADR-015 §2). It is
	// never stored.
	Redacted bool `json:"-"`
}

// EventReadModel represents a life event in the read model.
type EventReadModel struct {
	ID             uuid.UUID             `json:"id"`
	OwnerType      string                `json:"owner_type"` // "person" or "family"
	OwnerID        uuid.UUID             `json:"owner_id"`
	FactType       domain.FactType       `json:"fact_type"`
	DateRaw        string                `json:"date_raw,omitempty"`
	DateSort       *time.Time            `json:"-"` // internal sort key; BC years cannot encode as JSON (#1065)
	Place          string                `json:"place,omitempty"`
	PlaceLat       *string               `json:"place_lat,omitempty"`
	PlaceLong      *string               `json:"place_long,omitempty"`
	Address        *domain.Address       `json:"address,omitempty"` // Structured address (RESI, etc.)
	Description    string                `json:"description,omitempty"`
	Cause          string                `json:"cause,omitempty"`           // For death/burial events
	Age            string                `json:"age,omitempty"`             // Age at event
	ResearchStatus domain.ResearchStatus `json:"research_status,omitempty"` // Confidence level
	IsNegated      bool                  `json:"is_negated,omitempty"`      // Negative assertion (GEDCOM 7.0 NO tag)
	Notes          string                `json:"notes,omitempty"`           // The event's own NOTEs (#1250)
	TypeDetail     string                `json:"type_detail,omitempty"`     // The event's GEDCOM TYPE (#1276)
	// HoldsRecordDetail marks the life event holding the detail of the BIRT,
	// DEAT or MARR the person or family record holds, which the exporter
	// writes back into it (#1721, #1777).
	HoldsRecordDetail bool                     `json:"holds_record_detail,omitempty"`
	GedcomExtensions  []domain.GedcomExtension `json:"gedcom_extensions,omitempty"` // extensions kept as written (#1858)
	Version           int64                    `json:"version"`
	CreatedAt         time.Time                `json:"created_at"`
}

// AttributeReadModel represents a person attribute in the read model.
type AttributeReadModel struct {
	ID        uuid.UUID       `json:"id"`
	PersonID  uuid.UUID       `json:"person_id"`
	FactType  domain.FactType `json:"fact_type"`
	Value     string          `json:"value"`
	DateRaw   string          `json:"date_raw,omitempty"`
	DateSort  *time.Time      `json:"-"` // internal sort key; BC years cannot encode as JSON (#1065)
	Place     string          `json:"place,omitempty"`
	PlaceLat  *string         `json:"place_lat,omitempty"`
	PlaceLong *string         `json:"place_long,omitempty"`
	// Notes and TypeDetail are the attribute's own NOTEs and GEDCOM TYPE (#1286).
	Notes            string                   `json:"notes,omitempty"`
	TypeDetail       string                   `json:"type_detail,omitempty"`
	GedcomExtensions []domain.GedcomExtension `json:"gedcom_extensions,omitempty"` // extensions kept as written (#1858)
	Version          int64                    `json:"version"`
	CreatedAt        time.Time                `json:"created_at"`
}

// NoteReadModel represents a shared GEDCOM note in the read model.
// GEDCOM supports two note styles:
// - Inline notes: embedded directly in an entity
// - Shared notes: top-level NOTE records that can be referenced by multiple entities via @N1@
type NoteReadModel struct {
	ID           uuid.UUID                `json:"id"`
	Text         string                   `json:"text"`                   // Full text with embedded newlines
	MIME         string                   `json:"mime,omitempty"`         // GEDCOM 7.0 SNOTE media type (e.g., "text/html")
	Language     string                   `json:"language,omitempty"`     // GEDCOM 7.0 SNOTE BCP 47 language tag (e.g., "en")
	Translations []domain.NoteTranslation `json:"translations,omitempty"` // GEDCOM 7.0 SNOTE alternate-language renderings
	GedcomXref   string                   `json:"gedcom_xref,omitempty"`  // GEDCOM cross-reference ID (e.g., "@N1@")
	Restriction  domain.Restriction       `json:"restriction,omitempty"`  // GEDCOM RESN (ADR-008 §2)
	Version      int64                    `json:"version"`
	UpdatedAt    time.Time                `json:"updated_at"`
}

// SubmitterReadModel represents a GEDCOM SUBM (Submitter) record in the read model.
// Submitters track who created or submitted genealogical data.
type SubmitterReadModel struct {
	ID         uuid.UUID       `json:"id"`
	Name       string          `json:"name"`                  // NAME - Submitter's name
	Address    *domain.Address `json:"address,omitempty"`     // ADDR - Structured address
	Phone      []string        `json:"phone,omitempty"`       // PHON - Multiple phone numbers
	Email      []string        `json:"email,omitempty"`       // EMAIL - Multiple email addresses
	Language   string          `json:"language,omitempty"`    // LANG - Preferred language
	MediaID    *uuid.UUID      `json:"media_id,omitempty"`    // OBJE - Link to submitter photo
	GedcomXref string          `json:"gedcom_xref,omitempty"` // GEDCOM cross-reference ID for round-trip
	Version    int64           `json:"version"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

// RepositoryReadModel represents a GEDCOM REPO (Repository) record in the read model.
// Repositories track physical or digital locations where source documents are stored.
type RepositoryReadModel struct {
	ID         uuid.UUID       `json:"id"`
	Name       string          `json:"name"`                  // NAME - Repository name
	Address    *domain.Address `json:"address,omitempty"`     // ADDR - Structured address (incl. phone/email/fax/website)
	Notes      string          `json:"notes,omitempty"`       // NOTE - Inline note text
	GedcomXref string          `json:"gedcom_xref,omitempty"` // GEDCOM cross-reference ID for round-trip
	Version    int64           `json:"version"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

// HistoricalEventReadModel is a user-entered historical event (#1893), shown
// beside the bundled set (ADR-012 §4). Main-only.
type HistoricalEventReadModel struct {
	ID        uuid.UUID                      `json:"id"`
	Name      string                         `json:"name"`
	StartYear int                            `json:"start_year"`
	EndYear   *int                           `json:"end_year,omitempty"`
	Category  domain.HistoricalEventCategory `json:"category"`
	Countries []string                       `json:"countries,omitempty"`
	Citations []string                       `json:"citations,omitempty"`
	Version   int64                          `json:"version"`
	UpdatedAt time.Time                      `json:"updated_at"`
}

// LastYear is the event's end year, or its start year for a single year.
func (h HistoricalEventReadModel) LastYear() int {
	if h.EndYear != nil {
		return *h.EndYear
	}
	return h.StartYear
}

// AssociationReadModel represents a GEDCOM ASSO (Association) record in the read model.
// Associations capture non-family relationships like godparents, witnesses, mentors, etc.
type AssociationReadModel struct {
	ID         uuid.UUID `json:"id"`
	PersonID   uuid.UUID `json:"person_id"`   // The individual owning the ASSO, uuid.Nil for a family's
	PersonName string    `json:"person_name"` // Denormalized for display
	// FamilyID, FactType and FactID are domain.Association's (#1981).
	FamilyID      *uuid.UUID      `json:"family_id,omitempty"`
	FactType      domain.FactType `json:"fact_type,omitempty"`
	FactID        *uuid.UUID      `json:"fact_id,omitempty"`
	AssociateID   uuid.UUID       `json:"associate_id"`          // The associated person, uuid.Nil for one with no record (#2121)
	AssociateName string          `json:"associate_name"`        // Denormalized for display
	Role          string          `json:"role"`                  // godparent, witness, or custom
	Phrase        string          `json:"phrase,omitempty"`      // GEDCOM 7.0 human-readable description
	Notes         string          `json:"notes,omitempty"`       // Inline note text
	NoteIDs       []uuid.UUID     `json:"note_ids,omitempty"`    // Linked Note entities
	GedcomXref    string          `json:"gedcom_xref,omitempty"` // GEDCOM cross-reference ID for round-trip
	Version       int64           `json:"version"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

// CitedAs returns the fact type and owner a citation of this association
// carries: family_association and the family for a family's, else
// person_association and the person (#1981).
func (a *AssociationReadModel) CitedAs() (domain.FactType, uuid.UUID) {
	if a.FamilyID != nil {
		return domain.FactFamilyAssociation, *a.FamilyID
	}
	return domain.FactPersonAssociation, a.PersonID
}

// LDSOrdinanceReadModel represents an LDS temple ordinance in the read model.
// GEDCOM was originally developed by the LDS Church and includes tags for temple ordinances
// (BAPL, CONL, ENDL, SLGC, SLGS). These are important for users with LDS heritage or data from FamilySearch.
type LDSOrdinanceReadModel struct {
	ID         uuid.UUID               `json:"id"`
	Type       domain.LDSOrdinanceType `json:"type"`                  // BAPL, CONL, ENDL, SLGC, SLGS
	TypeLabel  string                  `json:"type_label"`            // Human-readable: "Baptism (LDS)"
	PersonID   *uuid.UUID              `json:"person_id,omitempty"`   // For individual ordinances
	PersonName string                  `json:"person_name,omitempty"` // Denormalized for display
	FamilyID   *uuid.UUID              `json:"family_id,omitempty"`   // For SLGS (sealing to spouse)
	// ParentFamilyID is the family an SLGC seals the child to (FAMC, #1857).
	ParentFamilyID *uuid.UUID `json:"parent_family_id,omitempty"`
	DateRaw        string     `json:"date_raw,omitempty"` // Raw date string
	DateSort       *time.Time `json:"-"`                  // internal sort key; BC years cannot encode as JSON (#1065)
	Place          string     `json:"place,omitempty"`    // Location
	// PlaceLat and PlaceLong are the place's MAP coordinates (#1857).
	PlaceLat  *string `json:"place_lat,omitempty"`
	PlaceLong *string `json:"place_long,omitempty"`
	Temple    string  `json:"temple,omitempty"` // Temple code (TEMP)
	Status    string  `json:"status,omitempty"` // COMPLETED, BIC, CHILD, EXCLUDED, etc.
	// StatusDate is when the status was set (STAT.DATE), as written (#1857).
	StatusDate string `json:"status_date,omitempty"`
	// StatusTime is the time beneath StatusDate (STAT.DATE.TIME, GEDCOM 7.0),
	// as written (#1938).
	StatusTime string `json:"status_time,omitempty"`
	// Notes are the ordinance's NOTEs, joined like a record's (#1982).
	Notes     string    `json:"notes,omitempty"`
	Version   int64     `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
}

// EvidenceAnalysisReadModel represents an evidence analysis in the read model.
type EvidenceAnalysisReadModel struct {
	ID              uuid.UUID             `json:"id"`
	FactType        domain.FactType       `json:"fact_type"`
	SubjectID       uuid.UUID             `json:"subject_id"`
	FactID          *uuid.UUID            `json:"fact_id,omitempty"`           // fact instance; nil for the whole fact (#1304)
	CitationIDsJSON string                `json:"citation_ids_json,omitempty"` // JSON array of UUIDs
	Conclusion      string                `json:"conclusion"`
	ResearchStatus  domain.ResearchStatus `json:"research_status,omitempty"`
	Notes           string                `json:"notes,omitempty"`
	Version         int64                 `json:"version"`
	CreatedAt       time.Time             `json:"created_at"`
	UpdatedAt       time.Time             `json:"updated_at"`
}

// EvidenceConflictReadModel represents an evidence conflict in the read model.
type EvidenceConflictReadModel struct {
	ID              uuid.UUID             `json:"id"`
	FactType        domain.FactType       `json:"fact_type"`
	SubjectID       uuid.UUID             `json:"subject_id"`
	FactID          *uuid.UUID            `json:"fact_id,omitempty"`           // fact instance; nil for the whole fact (#1304)
	AnalysisIDsJSON string                `json:"analysis_ids_json,omitempty"` // JSON array of UUIDs
	Description     string                `json:"description"`
	Resolution      string                `json:"resolution,omitempty"`
	Status          domain.ConflictStatus `json:"status"`
	Version         int64                 `json:"version"`
	CreatedAt       time.Time             `json:"created_at"`
	UpdatedAt       time.Time             `json:"updated_at"`
}

// ResearchLogReadModel represents a research log entry in the read model.
type ResearchLogReadModel struct {
	ID                uuid.UUID              `json:"id"`
	SubjectID         uuid.UUID              `json:"subject_id"`
	SubjectType       string                 `json:"subject_type"` // "person" or "family"
	Repository        string                 `json:"repository"`
	SearchDescription string                 `json:"search_description"`
	Outcome           domain.ResearchOutcome `json:"outcome"`
	Notes             string                 `json:"notes,omitempty"`
	SearchDate        time.Time              `json:"search_date"`
	Version           int64                  `json:"version"`
	CreatedAt         time.Time              `json:"created_at"`
	UpdatedAt         time.Time              `json:"updated_at"`
}

// ProofSummaryReadModel represents a proof summary in the read model.
type ProofSummaryReadModel struct {
	ID              uuid.UUID             `json:"id"`
	FactType        domain.FactType       `json:"fact_type"`
	SubjectID       uuid.UUID             `json:"subject_id"`
	FactID          *uuid.UUID            `json:"fact_id,omitempty"` // fact instance; nil for the whole fact (#1304)
	Conclusion      string                `json:"conclusion"`
	Argument        string                `json:"argument"`
	AnalysisIDsJSON string                `json:"analysis_ids_json,omitempty"` // JSON array of UUIDs
	ResearchStatus  domain.ResearchStatus `json:"research_status,omitempty"`
	Version         int64                 `json:"version"`
	CreatedAt       time.Time             `json:"created_at"`
	UpdatedAt       time.Time             `json:"updated_at"`
}

// DuplicateDismissalReadModel is a duplicate pair a researcher marked as not a
// duplicate (#1036). ID is the pair's aggregate id (domain.DuplicatePair.ID);
// Person1ID and Person2ID are in canonical order. CreatedAt is when the pair
// was dismissed.
type DuplicateDismissalReadModel struct {
	ID        uuid.UUID `json:"id"`
	Person1ID uuid.UUID `json:"person1_id"`
	Person2ID uuid.UUID `json:"person2_id"`
	Reason    string    `json:"reason,omitempty"`
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ReadModelStore provides access to denormalized read models.
//
// Branch scoping (ADR-005) divides the methods below into four categories. Note that
// categories 3 and 4 both mean "main-only" for very different reasons — 3 is
// unfinished work, 4 is a decision.
//
// 1. BRANCH-SCOPED ENTITIES — the #669 slice (Person, PersonName, PersonExternalID,
// Family, FamilyExternalID, FamilyChild, PedigreeEdge), the person/family facts
// (LifeEvent, Attribute, Association; #757, sub-issue B of #676), the evidence
// (Source, SourceExternalID, Citation, Note; #758, sub-issue C), media
// metadata (Media; #759, sub-issue D — see the blob rule on the media methods
// below: only metadata forks, the file bytes stay shared) and the GPS artifacts
// (EvidenceAnalysis, EvidenceConflict, ResearchLog, ProofSummary; #760,
// sub-issue E), and duplicate-pair dismissals (DuplicateDismissal; #1036). These own
// branch_id-keyed tables. Their methods take an explicit domain.BranchID
// (single-row) or carry it on ListOptions/SearchOptions (list/search); a
// copy-on-write overlay resolves the branch's row for an entity else falls back to
// the reserved main row, and branch deletes write tombstones.
//
// 2. BRANCH-AWARE AGGREGATES (#756, sub-issue A of #676) — the browse and map
// aggregates: GetSurnameIndex, GetSurnamesByLetter, GetPersonsBySurname,
// GetPlaceHierarchy, GetPersonsByPlace, GetCemeteryIndex, GetPersonsByCemetery, and
// GetMapLocations. They own no table of their own; they aggregate `persons` (and,
// for the cemetery pair, `life_events`), so they resolve through the category-1
// overlay and need no new schema. They carry the scope the same way category 1
// does — an explicit branchID, or opts.BranchID for the list methods — and so
// report the branch's view of the tree, not main's.
//
// 3. MAIN-ONLY, PENDING — empty since #760 closed the last #676 sub-issue. Kept as
// a category so a future read model that is not yet branch-scoped has a named place
// to sit (and a reason to be listed here rather than silently main-only).
//
// 4. MAIN-ONLY BY DECISION — Submitter, Repository, RepositoryExternalID and
// LDSOrdinance will NOT gain a branch_id. They are file- and archive-level metadata
// and transcribed sacramental records — provenance of the dataset and the identity of
// real-world institutions, not genealogical claims a research hypothesis forks. Their
// absence from category 1 is a recorded decision, NOT an unfinished TODO: see
// docs/adr/005-research-branch-data-model.md, "Entities that stay main-only", which is
// also where to revisit it if a use case appears.
//
// Brick walls sit outside all four categories. They are event-sourced (#802, following
// #624's precedent for snapshots): BrickWallSet and BrickWallResolved live on the
// person's stream and are projected onto the person's row. Only main emits them so far,
// so GetBrickWalls constrains its query to main; branch-scoping them is an ordinary
// follow-up under #676, recorded in the ADR section above.
//
// The branch SCOPE is the distinct domain.BranchID type (not a bare uuid) so
// transposing it with an entity id is a compile error; the zero value equals
// domain.MainBranchID (main).
//
// Tombstone representation is an internal, backend-specific detail and NOT part of
// this contract: only the fact that a branch row is a tombstone is meaningful (memory
// stores a nil entry, or a flagged row for media, whose main tombstone must keep its
// shared bytes; SQLite/Postgres set a `deleted` flag on a shadow row whose other
// columns are unspecified). Every read path filters tombstones out identically, but do
// not rely on a tombstone row's field values being consistent across backends.
type ReadModelStore interface {
	// Person operations
	//
	// Person is a branch-scoped slice entity (ADR-005): single-row methods take
	// an explicit branchID; list/search carry it on the options struct. A zero
	// branchID (domain.MainBranchID) reproduces pre-branch, main-only behavior.
	GetPerson(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*PersonReadModel, error)
	// GetPersonsByIDs is GetPerson for many ids at once: ONE set-based read that
	// resolves the branch overlay for every id (a branch row wins, a branch
	// tombstone hides the main row, otherwise main's row) — the same answer N
	// GetPerson calls would give, without N round trips (#697). Ids with no
	// visible row are simply absent; duplicates are collapsed. The result is
	// ordered by id. An empty ids slice returns nil without touching the store.
	GetPersonsByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]PersonReadModel, error)
	ListPersons(ctx context.Context, opts ListOptions) ([]PersonReadModel, int, error)
	// SearchPersons returns one page of matches and the total number of matches,
	// which does not depend on Limit or Offset (#902).
	SearchPersons(ctx context.Context, opts SearchOptions) ([]PersonReadModel, int, error)
	SavePerson(ctx context.Context, branchID domain.BranchID, person *PersonReadModel) error
	DeletePerson(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Person name operations (branch-scoped slice entity)
	SavePersonName(ctx context.Context, branchID domain.BranchID, name *PersonNameReadModel) error
	GetPersonName(ctx context.Context, branchID domain.BranchID, nameID uuid.UUID) (*PersonNameReadModel, error)
	GetPersonNames(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]PersonNameReadModel, error)
	// ListPersonNames is GetPersonNames for every person at once: ONE read of
	// the names visible on branchID, keyed by person ID, each person's names
	// ordered as GetPersonNames orders them (#1519). Persons with no names are
	// absent from the map.
	ListPersonNames(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]PersonNameReadModel, error)
	DeletePersonName(ctx context.Context, branchID domain.BranchID, nameID uuid.UUID) error

	// Person external identifier operations (GEDCOM 7.0 EXID; branch-scoped slice entity)
	ReplacePersonExternalIDs(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, ids []PersonExternalIDReadModel) error
	GetPersonExternalIDs(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]PersonExternalIDReadModel, error)
	// ListPersonExternalIDs is GetPersonExternalIDs for every person at once:
	// ONE read of each bucket visible on branchID, resolved through the same
	// per-parent overlay, keyed by person ID and ordered by sequence (#617).
	// Persons with no identifiers are absent from the map.
	ListPersonExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]PersonExternalIDReadModel, error)

	// Family operations (branch-scoped slice entity)
	GetFamily(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*FamilyReadModel, error)
	// GetFamiliesByIDs is the batched GetFamily; see GetPersonsByIDs (#697).
	GetFamiliesByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]FamilyReadModel, error)
	ListFamilies(ctx context.Context, opts ListOptions) ([]FamilyReadModel, int, error)
	GetFamiliesForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]FamilyReadModel, error)
	// GetFamiliesForPersons is GetFamiliesForPerson for many persons at once: ONE
	// set-based read of every family visible on branchID in which any of
	// personIDs is a partner, matched against the winning (branch-resolved) row
	// so a branch that re-partners a family is answered by its own row (#829).
	// Each family appears once, ordered by id. An empty personIDs slice returns
	// nil without touching the store.
	GetFamiliesForPersons(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]FamilyReadModel, error)
	SaveFamily(ctx context.Context, branchID domain.BranchID, family *FamilyReadModel) error
	DeleteFamily(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Family external identifier operations (GEDCOM 7.0 EXID; branch-scoped slice entity)
	ReplaceFamilyExternalIDs(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID, ids []FamilyExternalIDReadModel) error
	GetFamilyExternalIDs(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]FamilyExternalIDReadModel, error)
	// ListFamilyExternalIDs is the all-families GetFamilyExternalIDs; see ListPersonExternalIDs.
	ListFamilyExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]FamilyExternalIDReadModel, error)

	// Family children operations (branch-scoped slice entity)
	// GetFamilyChildren returns one family's child links in the same order
	// GetFamilyChildrenByFamilyIDs documents, so every view of a family lists
	// its siblings identically.
	GetFamilyChildren(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]FamilyChildReadModel, error)
	// GetFamilyChildrenByFamilyIDs is GetFamilyChildren for many families at
	// once: ONE set-based read resolving the branch overlay of every family's
	// child links (#829). Rows are ordered by family id, then by sequence
	// (unsequenced children last), resolved surname, given name and person id
	// (CompareFamilyChildren), the same order on every backend. Duplicated family ids are collapsed; an empty
	// familyIDs slice returns nil without touching the store.
	GetFamilyChildrenByFamilyIDs(ctx context.Context, branchID domain.BranchID, familyIDs []uuid.UUID) ([]FamilyChildReadModel, error)
	// ListAllFamilyChildren returns every child link branchID sees, across all
	// families, in ONE set-based read (#838): the whole-tree counterpart of
	// GetFamilyChildren for callers that would otherwise call it once per family
	// (validation, orphan detection). Each (family, child) link resolves through
	// the overlay exactly as GetFamilyChildren resolves it; the result is ordered
	// by family id, then person id. Links of a family the scope no longer has
	// are NOT filtered out here — callers join against the families they list.
	ListAllFamilyChildren(ctx context.Context, branchID domain.BranchID) ([]FamilyChildReadModel, error)
	GetChildrenOfFamily(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]PersonReadModel, error)
	// GetChildFamilies returns every family the person is a child of, ordered
	// by family id on every backend; a person can be a child of several
	// (birth, adoptive, foster; #1848).
	GetChildFamilies(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]FamilyReadModel, error)
	// GetChildFamily returns the primary family where personID is linked as a
	// child, ordered by CompareChildFamilies so it agrees with GetPedigreeEdge
	// whenever multiple child links exist.
	GetChildFamily(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) (*FamilyReadModel, error)
	// GetChildFamiliesByPersonIDs is the batched GetChildFamily: ONE set-based
	// read returning the primary child family visible on branchID for each
	// person in personIDs, ordered per person by CompareChildFamilies. Persons
	// with no child family are absent; an empty personIDs slice returns nil
	// without touching the store.
	GetChildFamiliesByPersonIDs(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) (map[uuid.UUID]FamilyReadModel, error)
	SaveFamilyChild(ctx context.Context, branchID domain.BranchID, child *FamilyChildReadModel) error
	DeleteFamilyChild(ctx context.Context, branchID domain.BranchID, familyID, personID uuid.UUID) error

	// Pedigree operations (branch-scoped slice entity)
	GetPedigreeEdge(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) (*PedigreeEdge, error)
	// GetPedigreeEdgesByPersonIDs is the batched GetPedigreeEdge; see
	// GetPersonsByIDs (#697, #829). Persons with no visible edge are absent;
	// the result is ordered by person id. Each person yields at most one edge,
	// on main or a branch: the stores key edges by (person_id, branch_id) and
	// the overlay picks one of a person's main and branch rows, so callers may
	// map edges by PersonID (runKinshipLookupScenario checks this, #2094).
	GetPedigreeEdgesByPersonIDs(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]PedigreeEdge, error)
	SavePedigreeEdge(ctx context.Context, branchID domain.BranchID, edge *PedigreeEdge) error
	DeletePedigreeEdge(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) error

	// PurgeBranch hard-deletes every overlay row for branchID across the
	// branch-scoped tables: the seven slice tables (persons, person_names,
	// person_external_ids, families, family_external_ids, family_children,
	// pedigree_edges), the person/family fact tables (life_events, attributes,
	// associations; #757), the evidence tables (sources, source_external_ids,
	// citations, notes; #758), media (#759) and the GPS artifact tables
	// (evidence_analyses, evidence_conflicts, research_logs, proof_summaries;
	// #760). It backs the
	// branch-delete lifecycle (ADR-005): once a branch is archived its copy-on-write
	// rows and tombstones are dropped. It is a no-op for domain.MainBranchID — the
	// mainline is never purged. It also drops any mainline media tombstone that was
	// kept alive only to lend its file bytes to this branch (see the media blob
	// rule below).
	PurgeBranch(ctx context.Context, branchID domain.BranchID) error

	// Source operations (branch-scoped, #758)
	//
	// Source is a branch-scoped entity (ADR-005): single-row methods take an
	// explicit branchID; ListSources carries it on opts.BranchID. SearchSources
	// resolves the branch's view of every source FIRST and only then matches the
	// query against the winning rows, so a branch retitle is searchable under its
	// new title only and a branch-deleted source is never found. DeleteSource
	// cascades to the source's external identifiers and citations on the same
	// branch (and only that branch).
	GetSource(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*SourceReadModel, error)
	// GetSourcesByIDs is the batched GetSource; see GetPersonsByIDs (#697).
	GetSourcesByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]SourceReadModel, error)
	ListSources(ctx context.Context, opts ListOptions) ([]SourceReadModel, int, error)
	SearchSources(ctx context.Context, branchID domain.BranchID, query string, limit int) ([]SourceReadModel, error)
	SaveSource(ctx context.Context, branchID domain.BranchID, source *SourceReadModel) error
	DeleteSource(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Source external identifier operations (GEDCOM 7.0 EXID; branch-scoped per
	// source bucket, #758 — same model as ReplacePersonExternalIDs)
	ReplaceSourceExternalIDs(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID, ids []SourceExternalIDReadModel) error
	GetSourceExternalIDs(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID) ([]SourceExternalIDReadModel, error)
	// ListSourceExternalIDs is the all-sources GetSourceExternalIDs; see ListPersonExternalIDs.
	ListSourceExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]SourceExternalIDReadModel, error)

	// Citation operations (branch-scoped, #758; same shape as life events). The
	// per-source/per-person/per-fact lists resolve every citation through the
	// per-id overlay and re-apply their filter to the winning row.
	GetCitation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*CitationReadModel, error)
	// GetCitationsByIDs is the batched GetCitation; see GetPersonsByIDs (#697).
	GetCitationsByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]CitationReadModel, error)
	ListCitations(ctx context.Context, opts ListOptions) ([]CitationReadModel, int, error)
	GetCitationsForSource(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID) ([]CitationReadModel, error)
	// CountCitationsBySource counts, in ONE statement, the citations visible
	// on branchID of each of sourceIDs — the batched len(GetCitationsForSource),
	// resolved through the same overlay. A source with no citations (or one
	// that is unknown) is absent from the map. An empty set queries nothing.
	CountCitationsBySource(ctx context.Context, branchID domain.BranchID, sourceIDs []uuid.UUID) (map[uuid.UUID]int, error)
	// GetCitationsForSources is the batched GetCitationsForSource: in ONE
	// statement, the citations visible on branchID of any of sourceIDs,
	// resolved through the same overlay and in the same order. An empty set
	// queries nothing.
	GetCitationsForSources(ctx context.Context, branchID domain.BranchID, sourceIDs []uuid.UUID) ([]CitationReadModel, error)
	GetCitationsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]CitationReadModel, error)
	GetCitationsForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, factOwnerID uuid.UUID) ([]CitationReadModel, error)
	// GetCitationsForFactInstance returns the citations of one life event or
	// attribute, factID, of factType owned by factOwnerID: those linked to it
	// and those of the fact as a whole (no fact_id), but not those linked to
	// another instance of the same fact type (#1294).
	GetCitationsForFactInstance(ctx context.Context, branchID domain.BranchID, factType domain.FactType, factOwnerID, factID uuid.UUID) ([]CitationReadModel, error)
	SaveCitation(ctx context.Context, branchID domain.BranchID, citation *CitationReadModel) error
	// DeleteCitation cascades to the citation's external identifiers on the
	// same branch (and only that branch), as DeleteSource does to a source's.
	DeleteCitation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Citation external identifier operations (branch-scoped per citation
	// bucket, #1175 — same model as ReplaceSourceExternalIDs). GEDCOM has no
	// EXID on a citation; the bucket holds vendor identifiers such as an
	// Ancestry _APID, typed by URI.
	ReplaceCitationExternalIDs(ctx context.Context, branchID domain.BranchID, citationID uuid.UUID, ids []CitationExternalIDReadModel) error
	GetCitationExternalIDs(ctx context.Context, branchID domain.BranchID, citationID uuid.UUID) ([]CitationExternalIDReadModel, error)
	// ListCitationExternalIDs is the all-citations GetCitationExternalIDs; see ListPersonExternalIDs.
	ListCitationExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]CitationExternalIDReadModel, error)

	// Media operations (branch-scoped METADATA, #759)
	//
	// Media is a branch-scoped entity (ADR-005) for its metadata only — title,
	// description, media type, crop box, files, format, translations and entity
	// linkage. Single-row methods take an explicit branchID; ListMediaForEntity
	// carries it on opts.BranchID and, like the life-event lists, resolves every
	// media id the entity has on either side and re-applies the entity filter to
	// the WINNING row, so a branch that re-links an item (PersonMerged) lists it
	// under its new owner only.
	//
	// THE BLOB RULE — the file bytes (FileData, ThumbnailData) are shared, never
	// copied per branch. A file kept in the media directory has a hash
	// (ContentHash, ThumbnailHash) in place of its bytes, and the rule covers it
	// alike: wherever it says bytes or a byte column, read "the bytes or their
	// hash" (ADR-020 §2). No store reads the disk.
	//   - The bytes are written once, by MediaCreated, onto the row that created the
	//     item (its origin row: main for a mainline upload, the branch's row for an
	//     item uploaded on a branch, which is a new id and so owns its bytes). Two
	//     later events carry bytes: MediaContentAttached, which fills an item
	//     created with none (a GEDCOM reference, #1504), and
	//     MediaThumbnailRegenerated, which replaces the thumbnail alone (#2029).
	//     Both are mainline-only, so they too write main's row. While main's
	//     row holds the bytes, a mainline SaveMedia copies its content facts
	//     (MimeType, Filename, FileSize) onto every branch row of that id, so a
	//     shadow taken before the attach describes the bytes it falls back to.
	//   - A branch shadow row of an item that has a main row is METADATA ONLY: its
	//     byte columns are NULL. SaveMedia on a non-main branch stores no bytes for
	//     such an id even when handed some, and no SaveMedia ever clears bytes
	//     already stored (nil bytes mean "keep").
	//   - Merging a branch upload replays its MediaCreated onto main, so main's
	//     row takes the bytes and the branch's origin row becomes such a shadow:
	//     a mainline SaveMedia clears, on every branch row of that id, each byte
	//     column main's row now holds. The bytes are then stored once, on main,
	//     and the branch reads them through the fallback below.
	//   - GetMedia and the media lists never read the byte columns; they set
	//     HasContent and HasThumbnail by testing them on the winning and main
	//     rows.
	//     GetMediaWithData and GetMediaThumbnail resolve the metadata through the
	//     overlay (so a tombstone hides the bytes too) and read the bytes from the
	//     winning row, else from the main row.
	//   - A branch delete (tombstone) never touches main's row or its bytes. A
	//     mainline delete of an item that a branch still shows through a live
	//     shadow row keeps main's row as a tombstone — hidden from main and from
	//     every branch without its own row — so the shadow keeps its bytes; the
	//     tombstone is dropped once no live shadow remains (the branch deletes the
	//     item or is purged).
	//
	//   - A byte-less SaveMedia on a non-main branch of an id that has no row on
	//     that branch or on main stores nothing: it is a metadata edit of an item
	//     main deleted after the edit was read, and a shadow saved then would have
	//     no bytes to show.
	//   - The checks above read other branches' rows, so each backend makes them
	//     atomic with the write they guard: memory under its mutex, SQLite by
	//     serializing writers, PostgreSQL under a transaction-scoped advisory lock
	//     every media write takes first.
	//
	// DeletePerson, DeleteFamily and DeleteSource cascade to the media attached to
	// the deleted entity on the same branch, under the same rule.
	//
	// query.PrivacyStore reduces the Files of every media item a read below
	// returns (Privacy.MediaFiles); a new read that returns media must do the
	// same (#1678).
	GetMedia(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*MediaReadModel, error)
	GetMediaWithData(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*MediaReadModel, error) // Includes FileData or ContentHash
	GetMediaThumbnail(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (MediaContent, error)
	ListMediaForEntity(ctx context.Context, entityType string, entityID uuid.UUID, opts ListOptions) ([]MediaReadModel, int, error)
	// ListMediaInGroup returns every media item branchID sees whose GroupID is
	// groupID (the copies of one imported OBJE record, #1478), in no set order.
	ListMediaInGroup(ctx context.Context, branchID domain.BranchID, groupID uuid.UUID) ([]MediaReadModel, error)
	// ListProfilePhotos returns the profile photo branchID sees of each of
	// personIDs that has one (#1871), at most one per person: where a merge
	// left several marked, the most recently updated. No byte column is read.
	ListProfilePhotos(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]MediaReadModel, error)
	// ListAllMedia returns every media item branchID sees, across all owners,
	// in ListMediaForEntity's order (newest first, then id descending), so
	// grouping it by owner gives each owner's ListMediaForEntity (#1480).
	ListAllMedia(ctx context.Context, branchID domain.BranchID) ([]MediaReadModel, error)
	// ListMediaAwaitingFile returns a page of the media items opts.BranchID sees
	// that show no stored file, across all owners, newest first, and how many
	// there are in all (#1579). An item whose media group stores a file shows
	// that one (MediaContentHolder), so it is not listed. No byte column is read.
	ListMediaAwaitingFile(ctx context.Context, opts ListOptions) ([]MediaReadModel, int, error)
	SaveMedia(ctx context.Context, branchID domain.BranchID, media *MediaReadModel) error
	DeleteMedia(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Photo tag operations (branch-scoped, ADR-015). A tag is an id-keyed
	// overlay row like an association. Both lists order by created_at, then
	// id. Deletes of a photo, its owner or a tagged person reach the tags
	// through the projector, not through a store cascade.
	GetMediaTag(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*MediaTagReadModel, error)
	ListMediaTagsForMedia(ctx context.Context, branchID domain.BranchID, mediaID uuid.UUID) ([]MediaTagReadModel, error)
	ListMediaTagsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]MediaTagReadModel, error)
	SaveMediaTag(ctx context.Context, branchID domain.BranchID, tag *MediaTagReadModel) error
	DeleteMediaTag(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Life event operations (branch-scoped, #757)
	//
	// LifeEvent is a branch-scoped entity (ADR-005): single-row methods take an
	// explicit branchID; ListEvents carries it on opts.BranchID. The per-owner lists
	// resolve every row the owner has through the same per-id overlay, so a branch
	// sees main's untouched rows beside its own shadows and never a tombstoned one.
	GetEvent(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*EventReadModel, error)
	ListEvents(ctx context.Context, opts ListOptions) ([]EventReadModel, int, error)
	ListEventsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]EventReadModel, error)
	ListEventsForFamily(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]EventReadModel, error)
	SaveEvent(ctx context.Context, branchID domain.BranchID, event *EventReadModel) error
	DeleteEvent(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Attribute operations (branch-scoped, #757; same shape as life events)
	GetAttribute(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*AttributeReadModel, error)
	ListAttributes(ctx context.Context, opts ListOptions) ([]AttributeReadModel, int, error)
	ListAttributesForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]AttributeReadModel, error)
	SaveAttribute(ctx context.Context, branchID domain.BranchID, attribute *AttributeReadModel) error
	DeleteAttribute(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Note operations (branch-scoped, #758; same shape as life events)
	GetNote(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*NoteReadModel, error)
	ListNotes(ctx context.Context, opts ListOptions) ([]NoteReadModel, int, error)
	SaveNote(ctx context.Context, branchID domain.BranchID, note *NoteReadModel) error
	DeleteNote(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Submitter operations
	GetSubmitter(ctx context.Context, id uuid.UUID) (*SubmitterReadModel, error)
	ListSubmitters(ctx context.Context, opts ListOptions) ([]SubmitterReadModel, int, error)
	SaveSubmitter(ctx context.Context, submitter *SubmitterReadModel) error
	DeleteSubmitter(ctx context.Context, id uuid.UUID) error

	// Historical events (#1893): user-entered events and the bundled events
	// hidden for the tree, projected from the HistoricalEvent* and
	// BundledHistoricalEvent* events. MAIN-ONLY BY DECISION like submitters:
	// local context for every branch, not a claim a branch forks.

	// GetHistoricalEvent returns the user-entered event with id, or nil.
	GetHistoricalEvent(ctx context.Context, id uuid.UUID) (*HistoricalEventReadModel, error)
	// ListHistoricalEvents returns every user-entered event, ordered by start
	// year, then last year, then ID.
	ListHistoricalEvents(ctx context.Context) ([]HistoricalEventReadModel, error)
	SaveHistoricalEvent(ctx context.Context, event *HistoricalEventReadModel) error
	DeleteHistoricalEvent(ctx context.Context, id uuid.UUID) error
	// ListHiddenHistoricalEvents returns the IDs of the bundled events hidden
	// for the tree, in ID order.
	ListHiddenHistoricalEvents(ctx context.Context) ([]string, error)
	// SetHistoricalEventHidden hides the bundled event with id, or shows it
	// again; setting the state it is already in changes nothing.
	SetHistoricalEventHidden(ctx context.Context, id string, hidden bool) error

	// Repository operations
	GetRepository(ctx context.Context, id uuid.UUID) (*RepositoryReadModel, error)
	ListRepositories(ctx context.Context, opts ListOptions) ([]RepositoryReadModel, int, error)
	SaveRepository(ctx context.Context, repository *RepositoryReadModel) error
	DeleteRepository(ctx context.Context, id uuid.UUID) error

	// Repository external identifier operations (GEDCOM 7.0 EXID)
	ReplaceRepositoryExternalIDs(ctx context.Context, repositoryID uuid.UUID, ids []RepositoryExternalIDReadModel) error
	GetRepositoryExternalIDs(ctx context.Context, repositoryID uuid.UUID) ([]RepositoryExternalIDReadModel, error)
	// ListRepositoryExternalIDs is the all-repositories GetRepositoryExternalIDs
	// (main-only, like every repository method); see ListPersonExternalIDs.
	ListRepositoryExternalIDs(ctx context.Context) (map[uuid.UUID][]RepositoryExternalIDReadModel, error)

	// Association operations (branch-scoped, #757; same shape as life events)
	GetAssociation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*AssociationReadModel, error)
	ListAssociations(ctx context.Context, opts ListOptions) ([]AssociationReadModel, int, error)
	ListAssociationsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]AssociationReadModel, error)
	// ListAssociationsForFamily lists the associations the family owns: those
	// under its events (#1981).
	ListAssociationsForFamily(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]AssociationReadModel, error)
	SaveAssociation(ctx context.Context, branchID domain.BranchID, association *AssociationReadModel) error
	DeleteAssociation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// LDS Ordinance operations
	GetLDSOrdinance(ctx context.Context, id uuid.UUID) (*LDSOrdinanceReadModel, error)
	ListLDSOrdinances(ctx context.Context, opts ListOptions) ([]LDSOrdinanceReadModel, int, error)
	ListLDSOrdinancesForPerson(ctx context.Context, personID uuid.UUID) ([]LDSOrdinanceReadModel, error)
	ListLDSOrdinancesForFamily(ctx context.Context, familyID uuid.UUID) ([]LDSOrdinanceReadModel, error)
	SaveLDSOrdinance(ctx context.Context, ordinance *LDSOrdinanceReadModel) error
	DeleteLDSOrdinance(ctx context.Context, id uuid.UUID) error

	// GPS artifacts (branch-scoped, #760): evidence analyses, evidence conflicts,
	// research logs and proof summaries.
	//
	// Each is a branch-scoped entity (ADR-005) with the same shape as the life
	// events: single-row methods take an explicit branchID; the paged lists carry
	// it on opts.BranchID; and every filtered list (per fact, per subject, and
	// ListUnresolvedConflicts) resolves each id through the per-id overlay FIRST
	// and applies its predicate to the WINNING row. So a branch that resolves a
	// conflict no longer sees main's open row for it, and a branch that re-points
	// an artifact at another subject lists it under the new subject only.
	//
	// An EVIDENCE conflict is a genealogical finding (two analyses disagree about a
	// fact). It is unrelated to a MERGE conflict (ADR-005, §Conflict definition),
	// which is computed from the event log alone; nothing here feeds merge
	// conflict detection.
	//
	// DeletePerson and DeleteFamily cascade to every GPS artifact whose subject is
	// the deleted entity, on the same branch only (deleted on main, tombstoned on a
	// branch): the tables have no foreign key to their subject.
	GetEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*EvidenceAnalysisReadModel, error)
	ListEvidenceAnalyses(ctx context.Context, opts ListOptions) ([]EvidenceAnalysisReadModel, int, error)
	GetAnalysesForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, subjectID uuid.UUID) ([]EvidenceAnalysisReadModel, error)
	GetAnalysesBySubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]EvidenceAnalysisReadModel, error)
	SaveEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, analysis *EvidenceAnalysisReadModel) error
	DeleteEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Evidence conflict operations (branch-scoped, #760; see above)
	GetEvidenceConflict(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*EvidenceConflictReadModel, error)
	ListEvidenceConflicts(ctx context.Context, opts ListOptions) ([]EvidenceConflictReadModel, int, error)
	GetConflictsForSubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]EvidenceConflictReadModel, error)
	ListUnresolvedConflicts(ctx context.Context, branchID domain.BranchID) ([]EvidenceConflictReadModel, error)
	SaveEvidenceConflict(ctx context.Context, branchID domain.BranchID, conflict *EvidenceConflictReadModel) error
	DeleteEvidenceConflict(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Research log operations (branch-scoped, #760; see above)
	GetResearchLog(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*ResearchLogReadModel, error)
	ListResearchLogs(ctx context.Context, opts ListOptions) ([]ResearchLogReadModel, int, error)
	GetResearchLogsForSubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]ResearchLogReadModel, error)
	SaveResearchLog(ctx context.Context, branchID domain.BranchID, log *ResearchLogReadModel) error
	DeleteResearchLog(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Proof summary operations (branch-scoped, #760; see above)
	GetProofSummary(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*ProofSummaryReadModel, error)
	ListProofSummaries(ctx context.Context, opts ListOptions) ([]ProofSummaryReadModel, int, error)
	GetProofSummariesForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, subjectID uuid.UUID) ([]ProofSummaryReadModel, error)
	GetProofSummariesBySubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]ProofSummaryReadModel, error)
	SaveProofSummary(ctx context.Context, branchID domain.BranchID, summary *ProofSummaryReadModel) error
	DeleteProofSummary(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Duplicate dismissal operations (branch-scoped, #1036). A dismissal is keyed
	// by its pair id and has the GPS artifacts' overlay shape: a branch's row
	// wins over main's, a branch restore tombstones main's row, and
	// ListDuplicateDismissals sorts like the GPS lists (opts.Sort "created_at",
	// else updated_at). There is no cascade: a dismissal naming a person who no
	// longer exists simply never matches a detected pair.
	GetDuplicateDismissal(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*DuplicateDismissalReadModel, error)
	ListDuplicateDismissals(ctx context.Context, opts ListOptions) ([]DuplicateDismissalReadModel, int, error)
	SaveDuplicateDismissal(ctx context.Context, branchID domain.BranchID, dismissal *DuplicateDismissalReadModel) error
	DeleteDuplicateDismissal(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error

	// Browse operations
	//
	// These aggregate `persons` (and, for the cemetery pair, `life_events`), so they
	// see the branch overlay (ADR-005): single-row aggregates take an explicit
	// branchID, the paged ones carry it on opts.BranchID. The aggregates take the
	// reader's privacy and leave the people it protects out of their counts, in
	// the query (ADR-008 §5); the paged ones carry it on opts.Privacy. A store
	// trusts the privacy it is given, and the zero Privacy sees everyone; the
	// query.PrivacyStore (PV-001) replaces whatever its caller passes with the
	// principal's, so services above it pass Privacy{}.

	// GetSurnameIndex returns surname and initial-letter counts within the branch
	// overlay (ADR-005).
	GetSurnameIndex(ctx context.Context, branchID domain.BranchID, privacy Privacy) ([]SurnameEntry, []LetterCount, error)
	// GetSurnamesByLetter returns the surnames starting with letter within the
	// branch overlay (ADR-005).
	GetSurnamesByLetter(ctx context.Context, branchID domain.BranchID, letter string, privacy Privacy) ([]SurnameEntry, error)
	GetPersonsBySurname(ctx context.Context, surname string, opts ListOptions) ([]PersonReadModel, int, error)
	// GetPlaceHierarchy returns the places directly under the place with ID
	// parent (uuid.Nil for the top level) and the path down to it, from the
	// PlaceTree of the birth and death places within the branch overlay
	// (ADR-005, ADR-009 §4). An ID no place in the tree has gives an empty
	// level.
	GetPlaceHierarchy(ctx context.Context, branchID domain.BranchID, parent uuid.UUID, privacy Privacy) (*PlaceLevel, error)
	// GetPersonsByPlace returns the people whose birth or death place resolves
	// to the place with ID place or to a place beneath it in the same
	// PlaceTree, so a person is listed for each place whose count their
	// records add to.
	GetPersonsByPlace(ctx context.Context, place uuid.UUID, opts ListOptions) ([]PersonReadModel, int, error)
	// GetCemeteryIndex returns burial/cremation places, resolved through
	// place aliases, with the number of distinct owners whose branch-visible
	// life events place them there (ADR-005, #757).
	GetCemeteryIndex(ctx context.Context, branchID domain.BranchID, privacy Privacy) ([]CemeteryEntry, error)
	// GetPersonsByCemetery returns the people with a burial or cremation
	// whose place resolves, through place aliases, to the place place does.
	GetPersonsByCemetery(ctx context.Context, place string, opts ListOptions) ([]PersonReadModel, int, error)
	// ListPlaces returns the places in use within the branch overlay (ADR-009
	// §2, §6), built by Places from the place of every person's birth and
	// death, family marriage, life event and attribute that privacy shows. A
	// family's marriage place, life events and attributes count only where
	// their owner's own facts are shown: a person shown in full, a family that
	// is not private and has no protected partner (ADR-008 §3, ADR-009 §10).
	// It walks the hierarchy GetPlaceHierarchy walks, explicit parents
	// included, so it holds every place the browser shows; it counts uses,
	// where GetPlaceHierarchy counts people by birth and death place.
	ListPlaces(ctx context.Context, branchID domain.BranchID, privacy Privacy) ([]PlaceReadModel, error)
	// ListUnmappedPlaces returns the no-coordinates worklist (ADR-009 §9),
	// built by UnmappedPlaces from the same records, with their own pairs, as
	// ListPlaces reads.
	ListUnmappedPlaces(ctx context.Context, branchID domain.BranchID, privacy Privacy) ([]UnmappedPlace, error)

	// Place facts (ADR-009 §2): the places table, projected from PlaceUpdated.
	// MAIN-ONLY (PL-005): the table has no branch_id and every branch reads
	// main's facts. These reads apply no privacy; the query.PrivacyStore
	// returns only the facts of places visible to the principal (PL-006).

	// SavePlaceFacts inserts or replaces a place's facts, keyed by ID.
	SavePlaceFacts(ctx context.Context, facts *PlaceFactsReadModel) error
	// GetPlaceFacts returns the facts of the place with id, or nil when none
	// have been stated.
	GetPlaceFacts(ctx context.Context, id uuid.UUID) (*PlaceFactsReadModel, error)
	// ListPlaceFacts returns the facts of every place that has any, by key.
	// The facts are main's on every branch; branchID is the scope the
	// privacy decorator judges a place's visibility in.
	ListPlaceFacts(ctx context.Context, branchID domain.BranchID) ([]PlaceFactsReadModel, error)

	// Place aliases (ADR-009 §3): the place_aliases table, projected from
	// PlaceAliased and PlaceUnaliased. MAIN-ONLY (PL-005) like the facts, and
	// small, so the projector rewrites it whole.

	// ListPlaceAliases returns every row of place_aliases, by key.
	ListPlaceAliases(ctx context.Context) ([]PlaceAliasReadModel, error)
	// ReplacePlaceAliases replaces every row of place_aliases with aliases.
	ReplacePlaceAliases(ctx context.Context, aliases []PlaceAliasReadModel) error

	// Place dismissals (#1741): the place_dismissals table, projected from
	// PlaceSuggestionDismissed. MAIN-ONLY (PL-005) like the aliases.

	// ListPlaceDismissals returns every row of place_dismissals, by key and
	// other key.
	ListPlaceDismissals(ctx context.Context) ([]PlaceDismissalReadModel, error)
	// SavePlaceDismissal adds a row to place_dismissals; a row already there
	// is left as it is.
	SavePlaceDismissal(ctx context.Context, dismissal PlaceDismissalReadModel) error

	// Place forms and external IDs (ADR-009 §2, §8): the place_forms and
	// place_external_ids tables, projected from PlaceUpdated. MAIN-ONLY
	// (PL-005) like the facts; these reads apply no privacy, and the
	// query.PrivacyStore returns only the rows of visible places (PL-006).

	// ReplacePlaceForms replaces the forms of the place with placeID.
	ReplacePlaceForms(ctx context.Context, placeID uuid.UUID, forms []PlaceFormReadModel) error
	// ListPlaceForms returns every place's forms, keyed by place ID, each
	// place's by positional key.
	ListPlaceForms(ctx context.Context) (map[uuid.UUID][]PlaceFormReadModel, error)
	// ReplacePlaceExternalIDs replaces the external IDs of the place with
	// placeID, keeping their order.
	ReplacePlaceExternalIDs(ctx context.Context, placeID uuid.UUID, ids []PlaceExternalIDReadModel) error
	// ListPlaceExternalIDs returns every place's external IDs, keyed by place
	// ID, each place's in sequence order.
	ListPlaceExternalIDs(ctx context.Context) (map[uuid.UUID][]PlaceExternalIDReadModel, error)

	// GEDCOM schema tags (#1852): the gedcom_schema_tags table, projected
	// from GedcomImported. MAIN-ONLY like the place facts, and not private:
	// a tag's URI says what the tag means, nothing about a person.

	// ListGedcomSchemaTags returns the URI of each extension tag an imported
	// GEDCOM 7.0 file declared in its HEAD.SCHMA, keyed by tag.
	ListGedcomSchemaTags(ctx context.Context) (map[string]string, error)
	// SaveGedcomSchemaTags stores the URI of each tag in tags, replacing the
	// URI a tag already has: the latest import's declaration wins.
	SaveGedcomSchemaTags(ctx context.Context, tags map[string]string) error

	// Map operations

	// GetMapLocations aggregates person birth/death coordinates within the branch
	// overlay (ADR-005), leaving out the people privacy protects (ADR-008).
	GetMapLocations(ctx context.Context, branchID domain.BranchID, privacy Privacy) ([]MapLocation, error)

	// Brick wall operations
	//
	// Brick walls are event-sourced (#802): BrickWallSet and BrickWallResolved are
	// projected onto the person's row through SavePerson, so there is no write here.
	// MAIN-ONLY: only main writes them so far; branch-scoping them is follow-up under
	// #676 (ADR-005, "Entities that stay main-only"). The people privacy protects
	// are left out (ADR-008).
	GetBrickWalls(ctx context.Context, includeResolved bool, privacy Privacy) ([]BrickWallEntry, error)

	// Projection repair (#845)

	// ResetReadModel drops and re-creates every read-model table at this
	// binary's schema, including the projection-failure markers, so
	// RebuildReadModel can replay the event log into an empty read model of
	// the current shape (#680). The event log, branch registry, snapshot
	// registry, rebuild state and schema version are not touched.
	ResetReadModel(ctx context.Context) error
	// GetSchemaVersion returns the read-model schema version stamped in the
	// database, or 0 when none is (#680, ReadModelSchemaVersion).
	GetSchemaVersion(ctx context.Context) (int, error)
	// SetSchemaVersion stamps the read-model schema version, replacing any
	// earlier stamp.
	SetSchemaVersion(ctx context.Context, version int) error
	// SaveRebuildState stores, replacing any earlier one, the state of a
	// rebuild in progress: the values no event carries, saved before the reset
	// so an interrupted rebuild can still restore them. While it exists the
	// read model is out of sync with the event log.
	SaveRebuildState(ctx context.Context, state []byte) error
	// GetRebuildState returns the saved rebuild state, or nil when none is saved.
	GetRebuildState(ctx context.Context) ([]byte, error)
	// ClearRebuildState deletes the saved rebuild state once a rebuild succeeds.
	ClearRebuildState(ctx context.Context) error
	// RecordProjectionFailure stores a marker for an event that is in the log
	// but whose projection failed, so the drift outlives the process that saw it.
	RecordProjectionFailure(ctx context.Context, failure ProjectionFailure) error
	// ListProjectionFailures returns up to limit markers, oldest first.
	ListProjectionFailures(ctx context.Context, limit int) ([]ProjectionFailure, error)
}

// SurnameEntry represents a surname with count.
type SurnameEntry struct {
	Surname string `json:"surname"`
	Count   int    `json:"count"`
}

// LetterCount represents count of surnames by starting letter.
type LetterCount struct {
	Letter string `json:"letter"`
	Count  int    `json:"count"`
}

// CemeteryEntry represents a burial/cremation place with person count.
type CemeteryEntry struct {
	Place string `json:"place"`
	Count int    `json:"count"`
}

// MapLocation represents an aggregated geographic location for map display.
type MapLocation struct {
	// PlaceID is the ID of the place the location groups (ADR-009 §9);
	// Place is that place's name.
	PlaceID   uuid.UUID   `json:"place_id"`
	Place     string      `json:"place"`
	Latitude  float64     `json:"latitude"`
	Longitude float64     `json:"longitude"`
	EventType string      `json:"event_type"` // "birth" or "death"
	Count     int         `json:"count"`
	Persons   []MapPerson `json:"persons"`
	// Origins are the distinct sources of the pairs the location groups, in
	// AllCoordinateSources order (#1563).
	Origins []domain.CoordinateSource `json:"origins"`
}

// AddMapOrigin adds the source of a pair with stored origin to a map
// location's origins, keeping them distinct and in AllCoordinateSources
// order; a nil origin is imported (domain.EffectiveCoordinateOrigin).
func AddMapOrigin(origins []domain.CoordinateSource, stored *domain.CoordinateOrigin) []domain.CoordinateSource {
	source := domain.CoordinateImported
	if stored != nil {
		source = stored.Source
	}
	if slices.Contains(origins, source) {
		return origins
	}
	origins = append(origins, source)
	order := domain.AllCoordinateSources()
	slices.SortFunc(origins, func(a, b domain.CoordinateSource) int {
		return slices.Index(order, a) - slices.Index(order, b)
	})
	return origins
}

// MapPerson is a person pinned at a MapLocation, named so the map can list them,
// with the inputs of the living rule and the private mark (ADR-008) so the map
// can mark protected people.
type MapPerson struct {
	ID          uuid.UUID          `json:"id"`
	GivenName   string             `json:"given_name"`
	Surname     string             `json:"surname"`
	Restriction domain.Restriction `json:"-"`
	LivingFacts domain.LivingFacts `json:"-"`
}

// BrickWallEntry represents a person with a brick wall status for browsing.
type BrickWallEntry struct {
	PersonID   uuid.UUID  `json:"person_id"`
	PersonName string     `json:"person_name"`
	Note       string     `json:"note"`
	Since      time.Time  `json:"since"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
}

// PlaceEntry is a place in the place browser (PlaceTree): its ID, the name it
// shows at its level, its full name, the jurisdiction label of its level (""
// for none), its count and whether places sit under it.
type PlaceEntry struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	FullName    string    `json:"full_name"`
	Label       string    `json:"label,omitempty"`
	Count       int       `json:"count"`
	HasChildren bool      `json:"has_children"`
}

// PersonNameReadModel represents a name variant for a person in the read model.
type PersonNameReadModel struct {
	ID             uuid.UUID       `json:"id"`
	PersonID       uuid.UUID       `json:"person_id"`
	GivenName      string          `json:"given_name"`
	Surname        string          `json:"surname"`
	FullName       string          `json:"full_name"` // set by SavePersonName from the parts; see JoinFullName
	NamePrefix     string          `json:"name_prefix,omitempty"`
	NameSuffix     string          `json:"name_suffix,omitempty"`
	SurnamePrefix  string          `json:"surname_prefix,omitempty"`
	Nickname       string          `json:"nickname,omitempty"`
	NameType       domain.NameType `json:"name_type"`
	NameTypePhrase string          `json:"name_type_phrase,omitempty"` // free-text type description, the GEDCOM 7.0 TYPE PHRASE (#1983)
	IsPrimary      bool            `json:"is_primary"`
	Notes          string          `json:"notes,omitempty"`
	GedcomValue    string          `json:"gedcom_value,omitempty"` // GEDCOM NAME value it was imported with, written back on export (#1850)
	UpdatedAt      time.Time       `json:"updated_at"`
}

// JoinFullName is the name's full name by the one person_names.full_name rule
// (domain.JoinPersonName). Every store's SavePersonName stores it, whatever
// FullName the caller passed, so all backends agree (#1130).
func (n *PersonNameReadModel) JoinFullName() string {
	return domain.JoinPersonName(n.NamePrefix, n.GivenName, n.SurnamePrefix, n.Surname, n.NameSuffix)
}

// PersonExternalIDReadModel represents a single GEDCOM 7.0 external identifier
// (EXID) attached to a person. External identifiers link a person to a record in
// an external system (FamilySearch, Find a Grave, etc.). They are GEDCOM metadata
// captured on import and re-emitted on export, so — like place coordinates — they
// live only in the read model and are not part of the event schema.
type PersonExternalIDReadModel struct {
	PersonID uuid.UUID `json:"person_id"`
	// Sequence preserves the order in which identifiers appeared in the source
	// file so export round-trips deterministically.
	Sequence int    `json:"sequence"`
	Value    string `json:"value"`
	Type     string `json:"type,omitempty"`
}

// FamilyExternalIDReadModel represents a single GEDCOM 7.0 external identifier
// (EXID) attached to a family. Like PersonExternalIDReadModel, it is GEDCOM
// metadata captured on import and re-emitted on export, living only in the read
// model rather than the event schema.
type FamilyExternalIDReadModel struct {
	FamilyID uuid.UUID `json:"family_id"`
	// Sequence preserves source-file order so export round-trips deterministically.
	Sequence int    `json:"sequence"`
	Value    string `json:"value"`
	Type     string `json:"type,omitempty"`
}

// SourceExternalIDReadModel represents a single GEDCOM 7.0 external identifier
// (EXID) attached to a source. Like PersonExternalIDReadModel, it is GEDCOM
// metadata captured on import and re-emitted on export, living only in the read
// model rather than the event schema.
type SourceExternalIDReadModel struct {
	SourceID uuid.UUID `json:"source_id"`
	// Sequence preserves source-file order so export round-trips deterministically.
	Sequence int    `json:"sequence"`
	Value    string `json:"value"`
	Type     string `json:"type,omitempty"`
}

// CitationExternalIDReadModel represents a single external identifier attached
// to a citation (#1175), such as an Ancestry _APID. GEDCOM 7.0 has no EXID on a
// citation, so these are vendor identifiers kept as typed external IDs.
type CitationExternalIDReadModel struct {
	CitationID uuid.UUID `json:"citation_id"`
	// Sequence preserves source-file order so export round-trips deterministically.
	Sequence int    `json:"sequence"`
	Value    string `json:"value"`
	Type     string `json:"type,omitempty"`
}

// RepositoryExternalIDReadModel represents a single GEDCOM 7.0 external identifier
// (EXID) attached to a repository. Like PersonExternalIDReadModel, it is GEDCOM
// metadata captured on import and re-emitted on export, living only in the read
// model rather than the event schema.
type RepositoryExternalIDReadModel struct {
	RepositoryID uuid.UUID `json:"repository_id"`
	// Sequence preserves source-file order so export round-trips deterministically.
	Sequence int    `json:"sequence"`
	Value    string `json:"value"`
	Type     string `json:"type,omitempty"`
}

// ListOptions contains options for list queries.
type ListOptions struct {
	Limit  int
	Offset int
	Sort   string
	Order  string // "asc" or "desc"
	// ResearchStatus filters by research_status: certain, probable, possible,
	// unknown, "unset" for NULL, or "unassessed" for NULL or unknown.
	ResearchStatus *string
	// ConflictStatus filters ListEvidenceConflicts by status (open, resolved,
	// accepted). The predicate applies to each conflict's winning overlay row,
	// so a conflict a branch resolved is not listed as open there (#760).
	// Other lists ignore it.
	ConflictStatus *domain.ConflictStatus
	// Query filters ListSources to the sources whose title contains it, matched
	// as PostgreSQL's title ILIKE '%' || Query || '%' (see ContainsFold); the
	// total counts the matches only. Empty lists every source. Other lists
	// ignore it.
	Query string
	// BranchID scopes list queries over branch-aware slice entities (ADR-005).
	// The zero value (domain.MainBranchID) lists the mainline only, reproducing
	// pre-branch behavior. On a non-main branch the store returns the copy-on-write
	// overlay: the branch's row per entity when present, otherwise the main row,
	// with tombstoned entities resolving as absent.
	BranchID domain.BranchID
	// Privacy excludes, in the query, the records the reader may not see
	// (ADR-008 §5): ListPersons and the browse person lists exclude protected
	// people, ListFamilies and ListMediaForEntity private records, and
	// ListEvents and ListAttributes the rows whose owner is not shown (a
	// protected person, or a family that is private or has a protected
	// partner). Other lists ignore it. The zero value excludes nothing.
	Privacy Privacy
}

// SearchOptions contains options for advanced person search.
type SearchOptions struct {
	Query         string
	Fuzzy         bool
	Soundex       bool
	BirthDateFrom *time.Time
	BirthDateTo   *time.Time
	DeathDateFrom *time.Time
	DeathDateTo   *time.Time
	BirthPlace    string
	DeathPlace    string
	Sort          string // "relevance", "name", "birth_date", "death_date"
	Order         string // "asc", "desc"
	Limit         int
	Offset        int
	// BranchID scopes the search over the branch-aware person overlay (ADR-005).
	// The zero value (domain.MainBranchID) searches the mainline only.
	BranchID domain.BranchID
	// Privacy excludes protected people from the matches, in the query, so
	// they match by no name, date or place and add nothing to the total
	// (ADR-008 §5). The zero value excludes no one.
	Privacy Privacy
}

// Soundex returns the American Soundex code for a string.
// Returns "" for empty or non-alpha input.
func Soundex(s string) string {
	var letters []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' {
			c -= 32
		}
		if c >= 'A' && c <= 'Z' {
			letters = append(letters, c)
		}
	}
	if len(letters) == 0 {
		return ""
	}

	mapping := [26]byte{
		0, '1', '2', '3', 0, '1', '2', 0, 0, '2', '2', '4', '5',
		'5', 0, '1', '2', '6', '2', '3', 0, '1', 0, '2', 0, '2',
	}

	result := make([]byte, 0, 4)
	result = append(result, letters[0])

	lastCode := mapping[letters[0]-'A']
	for i := 1; i < len(letters) && len(result) < 4; i++ {
		ch := letters[i]
		code := mapping[ch-'A']
		if code != 0 {
			if code != lastCode {
				result = append(result, code)
			}
			lastCode = code
		} else if ch != 'H' && ch != 'W' {
			// Vowels and Y reset lastCode; H and W are transparent
			lastCode = 0
		}
	}

	for len(result) < 4 {
		result = append(result, '0')
	}
	return string(result)
}

// SoundexMatch returns true if two strings have the same Soundex code.
func SoundexMatch(a, b string) bool {
	sa, sb := Soundex(a), Soundex(b)
	return sa != "" && sb != "" && sa == sb
}

// DefaultListOptions returns sensible defaults for list queries.
func DefaultListOptions() ListOptions {
	return ListOptions{
		Limit:  20,
		Offset: 0,
		Sort:   "surname",
		Order:  "asc",
	}
}

// Page returns items[offset:offset+limit], clamped to the slice, for stores
// that match in Go and page the matches afterwards.
func Page[T any](items []T, offset, limit int) []T {
	start := min(max(offset, 0), len(items))
	return items[start : start+min(max(limit, 0), len(items)-start)]
}

// ListAll fetches all records using pagination to avoid truncation from hard-coded limits.
// It lists the mainline; ListAllOn lists a branch's view.
func ListAll[T any](ctx context.Context, pageSize int, listFn func(ctx context.Context, opts ListOptions) ([]T, int, error)) ([]T, error) {
	return ListAllOn(ctx, domain.MainBranchID, pageSize, listFn)
}

// ListAllOn is ListAll over branchID's view (ADR-005): every page is requested
// with opts.BranchID set, so a branch-scoped list resolves the overlay.
func ListAllOn[T any](ctx context.Context, branchID domain.BranchID, pageSize int, listFn func(ctx context.Context, opts ListOptions) ([]T, int, error)) ([]T, error) {
	var all []T
	for offset := 0; ; offset += pageSize {
		page, total, err := listFn(ctx, ListOptions{Limit: pageSize, Offset: offset, BranchID: branchID})
		if err != nil {
			return nil, err
		}
		if offset == 0 && total > 0 {
			all = make([]T, 0, total)
		}
		all = append(all, page...)
		if len(all) >= total || len(page) < pageSize {
			break
		}
	}
	return all, nil
}
