// Package gedcom provides GEDCOM file import/export functionality.
package gedcom

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	gedcomgo "github.com/cacack/gedcom-go/v3"
	"github.com/cacack/gedcom-go/v3/decoder"
	"github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"github.com/cacack/my-family/internal/domain"
)

// noteJoin separates a record's several NOTE values in its single Notes
// field, so each stays a note of its own (#1859).
const noteJoin = domain.NoteSeparator

// mediaTextJoin separates the paragraphs of a media item's description,
// which is plain text shown as it is.
const mediaTextJoin = "\n\n"

// associationNoteJoin separates an association's NOTE values in its single
// Notes field.
const associationNoteJoin = "\n"

// NullPointer is the GEDCOM 7.0 null pointer: a structure pointing at it
// refers to something that has no record.
const NullPointer = "@VOID@"

// ImportResult contains the results of a GEDCOM import operation.
type ImportResult struct {
	PersonsImported       int
	FamiliesImported      int
	SourcesImported       int
	CitationsImported     int
	MediaImported         int // OBJE records parsed, linked or not
	RepositoriesImported  int
	EventsImported        int
	AttributesImported    int
	NotesImported         int
	SubmittersImported    int
	AssociationsImported  int
	LDSOrdinancesImported int
	Warnings              []string
	Errors                []string

	// Vendor is the detected vendor that created this GEDCOM file (e.g., "ancestry", "familysearch").
	// Empty string if vendor could not be determined.
	Vendor string

	// SchemaMappings holds GEDCOM 7.0 SCHMA tag→URI definitions from the header,
	// used to interpret vendor extension tags. Empty when the file has no SCHMA.
	SchemaMappings map[string]string

	// Version is the GEDCOM version the file declares.
	Version gedcom.Version

	// TagPathCounts counts the file's record lines by tag path, such as
	// INDI.BIRT.DATE, for NotKeptStructures (#1861). HEAD and TRLR describe
	// the file rather than the tree, so they are not counted. A family event
	// written on a person is counted under the family it is moved to
	// (moveFamilyEvents).
	TagPathCounts map[string]int

	// Places are the forms and EXIDs the file states on its records' PLAC
	// lines, in file order (placeFacts), for the caller to store on each
	// place (ADR-009 §8).
	Places []PlaceData

	// Mappings from GEDCOM XREFs to internal UUIDs
	PersonXrefToID     map[string]uuid.UUID
	FamilyXrefToID     map[string]uuid.UUID
	SourceXrefToID     map[string]uuid.UUID
	MediaXrefToID      map[string]uuid.UUID // the first owner's item (see MediaData.ID)
	RepositoryXrefToID map[string]uuid.UUID
	NoteXrefToID       map[string]uuid.UUID
	SubmitterXrefToID  map[string]uuid.UUID
}

// PersonNameData contains parsed name data for a person.
type PersonNameData struct {
	ID             uuid.UUID // The name's ID; a NAME.SOUR citation links to it (#1165)
	GivenName      string
	Surname        string
	NamePrefix     string          // Dr., Rev., Sir (NPFX)
	NameSuffix     string          // Jr., III, PhD (NSFX)
	SurnamePrefix  string          // von, de, van (SPFX)
	Nickname       string          // Informal name (NICK)
	NameType       domain.NameType // birth, married, aka (TYPE)
	NameTypePhrase string          // the TYPE's PHRASE (#1983)
	IsPrimary      bool            // First name is primary
	Notes          string          // NOTEs under the NAME, joined with noteJoin (#1165)
	GedcomValue    string          // the NAME value, written back on export (#1850)
}

// PersonData contains parsed person data ready for creation.
type PersonData struct {
	ID              uuid.UUID
	GedcomXref      string
	GivenName       string
	Surname         string
	NamePrefix      string          // Dr., Rev., Sir (NPFX)
	NameSuffix      string          // Jr., III, PhD (NSFX)
	SurnamePrefix   string          // von, de, van (SPFX)
	Nickname        string          // Informal name (NICK)
	NameType        domain.NameType // birth, married, aka (TYPE)
	Gender          domain.Gender
	BirthDate       string
	BirthPlace      string
	BirthPlaceLat   *string // Latitude in GEDCOM format (e.g., "N42.3601")
	BirthPlaceLong  *string // Longitude in GEDCOM format (e.g., "W71.0589")
	DeathDate       string
	DeathPlace      string
	DeathPlaceLat   *string // Latitude in GEDCOM format
	DeathPlaceLong  *string // Longitude in GEDCOM format
	Notes           string
	BirthNotes      string // NOTEs under BIRT, then a record BIRT's descriptor, joined with noteJoin (#1250, #1719)
	DeathNotes      string // NOTEs under DEAT, joined with noteJoin (#1250)
	BirthTypeDetail string // TYPE under BIRT (#1284)
	DeathTypeDetail string // TYPE under DEAT (#1284)
	Restriction     string // record-level RESN (ADR-008)

	// Names contains all name variants from the GEDCOM file.
	// The first name is also stored in the main GivenName/Surname fields.
	Names []PersonNameData

	// FamilySearchID is the FamilySearch Family Tree ID from the _FSFTID tag.
	// This is a vendor extension from FamilySearch.org that uniquely identifies
	// an individual in their Family Tree database. Format: alphanumeric like "KWCJ-QN7".
	FamilySearchID string

	// ExternalIDs are GEDCOM 7.0 external identifiers (EXID tags) linking this
	// person to records in external systems (FamilySearch, Find a Grave, etc.).
	ExternalIDs []domain.ExternalIdentifier

	// ReferenceNumbers and UIDs are the record's REFNs and UIDs (#1856).
	ReferenceNumbers []domain.ReferenceNumber
	UIDs             []string

	// GedcomExtensions are the record's extension structures, kept as
	// written (#1858).
	GedcomExtensions []domain.GedcomExtension
}

// ChildLinkData is what a child's FAMC to a family says beside its pedigree
// type: the PEDI PHRASE and the FAMC's NOTEs, joined with noteJoin (#1977).
type ChildLinkData struct {
	PedigreePhrase string
	Notes          string
}

// FamilyData contains parsed family data ready for creation.
type FamilyData struct {
	ID                 uuid.UUID
	GedcomXref         string
	Partner1ID         *uuid.UUID
	Partner2ID         *uuid.UUID
	RelationshipType   domain.RelationType
	MarriageDate       string
	MarriagePlace      string
	MarriagePlaceLat   *string // Latitude in GEDCOM format (e.g., "N39.7817")
	MarriagePlaceLong  *string // Longitude in GEDCOM format (e.g., "W89.6501")
	MarriageNotes      string  // NOTEs under MARR, joined with noteJoin (#1250)
	MarriageTypeDetail string  // TYPE under MARR (#1284)
	Notes              string  // the record's own NOTEs, joined with noteJoin (#1267)
	Restriction        string  // record-level RESN (ADR-008)
	ChildIDs           []uuid.UUID
	ChildRelTypes      []domain.ChildRelationType
	ChildExtensions    [][]domain.GedcomExtension // each CHIL's extensions, kept as written (#1858)
	ChildLinks         []ChildLinkData            // each child's FAMC phrase and notes (#1977)

	// ExternalIDs are GEDCOM 7.0 external identifiers (EXID tags) linking this
	// family to records in external systems.
	ExternalIDs []domain.ExternalIdentifier

	// ReferenceNumbers and UIDs are the record's REFNs and UIDs (#1856).
	ReferenceNumbers []domain.ReferenceNumber
	UIDs             []string

	// GedcomExtensions are the record's extension structures, kept as
	// written (#1858).
	GedcomExtensions []domain.GedcomExtension
}

// SourceData contains parsed source data ready for creation.
type SourceData struct {
	ID             uuid.UUID
	GedcomXref     string
	SourceType     string
	Title          string
	Author         string
	Publisher      string
	PublishDate    string     // PUBL.DATE as written, the date Ancestry writes under PUBL (#1860)
	RepositoryID   *uuid.UUID // Link to Repository entity
	RepositoryName string     // Fallback for unlinked repositories
	CallNumber     string     // CALN - location within repository
	Notes          string
	Restriction    string // _RESN: GEDCOM defines no RESN on a source (ADR-008)

	// ExternalIDs are GEDCOM 7.0 external identifiers (EXID tags) linking this
	// source to records in external systems.
	ExternalIDs []domain.ExternalIdentifier
}

// RepositoryData contains parsed repository data ready for creation.
type RepositoryData struct {
	ID         uuid.UUID
	GedcomXref string
	Name       string
	Address    string
	City       string
	State      string
	PostalCode string
	Country    string
	Phone      []string // PHON, in order
	Email      []string // EMAIL, in order
	Fax        []string // FAX, in order
	Website    []string // WWW, in order
	Notes      string

	// ExternalIDs are GEDCOM 7.0 external identifiers (EXID tags) linking this
	// repository to records in external systems.
	ExternalIDs []domain.ExternalIdentifier
}

// AncestryAPIDData represents an Ancestry Permanent Identifier from the _APID tag.
// This is a vendor-specific extension used by Ancestry.com to link GEDCOM data
// to their online databases.
type AncestryAPIDData struct {
	// Database is the Ancestry database ID (e.g., "7602")
	Database string

	// Record is the record ID within the database (e.g., "2771226")
	Record string

	// RawValue is the original unparsed APID value (e.g., "1,7602::2771226")
	RawValue string
}

// CitationData contains parsed citation data ready for creation.
type CitationData struct {
	ID          uuid.UUID
	SourceXref  string
	FactType    string
	FactOwnerID uuid.UUID
	FactID      *uuid.UUID // The life event or attribute the SOUR is under (#1294), or FactOwnerID under the birth, death or marriage on the record itself (#1319)
	Page        string
	Quality     string
	QuotedText  string
	EntryDate   string // DATA.DATE: when the cited entry was recorded, as written (#1853)
	Notes       string // NOTE values joined with noteJoin, pointers verbatim, stored as the citation's analysis (#1853)
	GedcomXref  string
	Restriction string // _RESN: GEDCOM defines no RESN on a citation (ADR-008)

	// AncestryAPID is the Ancestry Permanent Identifier from the _APID tag.
	// This links the citation to a specific record in an Ancestry database.
	AncestryAPID *AncestryAPIDData

	// ExternalIDs are the citation's vendor identifiers as typed external IDs:
	// the Ancestry APID, if any, typed ancestryAPIDExternalIDType (#1175).
	ExternalIDs []domain.ExternalIdentifier

	// GedcomExtensions are the citation's and its DATA's extension
	// structures, kept as written (#1858).
	GedcomExtensions []domain.GedcomExtension
}

// MediaData contains parsed media data ready for creation.
type MediaData struct {
	// ID is the ID of the item created for the first owner, which
	// ImportResult.MediaXrefToID maps the OBJE xref to; the import gives the
	// items of later owners new IDs.
	ID         uuid.UUID
	GedcomXref string // empty for an inline OBJE link (#1479)
	// Owners are the person, family and source records that link to the OBJE
	// record, at record level or below it, in file order, each once; for an
	// inline link, the record that contains it. A media item has one owner,
	// so the import creates one item per owner (#1435).
	Owners      []MediaOwner
	Restriction string // record-level RESN (ADR-008), or _RESN in 5.5.x
	Title       string
	MimeType    string
	MediaType   domain.MediaType
	FileRef     string // GEDCOM file reference (path or URL) - backwards compat
	Description string
	// GEDCOM 7.0 enhanced fields
	Files        []domain.MediaFile // Multiple file references (GEDCOM 7.0)
	Format       string             // Primary format/MIME type (FORM)
	Translations []string           // Translated titles (GEDCOM 7.0)
	// ExternalIDs holds the record's Ancestry _OID, and Date its DATE as
	// written (#1569).
	ExternalIDs []domain.ExternalIdentifier
	Date        string
	// Tags are the people the record's links mark in the photo, in file
	// order (ADR-015 §3, mediaOwnersAndTags). They attach to the record's
	// first item.
	Tags []MediaTagData
}

// MediaTagData is a person marked in an imported photo: a link from the
// person's record with a CROP, the CROP giving the box in pixels (ADR-015).
type MediaTagData struct {
	PersonID  uuid.UUID
	Left, Top int
	// Width and Height are nil when the CROP has none: the box runs to the
	// image's right or bottom edge.
	Width, Height *int
}

// MediaOwner is a record that links to an OBJE record, with what its link
// says about this use of the media (#1584): a title (TITL), the link's inline
// note text and a crop (CROP). A record linking an OBJE record more than once
// keeps its first link's, and the place of each (#1973).
type MediaOwner struct {
	EntityType string // "person", "family" or "source"
	EntityID   uuid.UUID
	Title      string
	// NoteText is the link's note text, a shared note's text in place of its
	// pointer (mediaNotes); unlike the *Notes fields it holds no pointers, so
	// renameCollidingNotes has nothing to rewrite.
	NoteText string
	// The crop, nil where the link has none. TOP and LEFT default to 0, so a
	// crop always has both; WIDTH and HEIGHT are nil when absent (the rest of
	// the image).
	CropLeft, CropTop, CropWidth, CropHeight *int
	// Position is where in the record the first link sat (#1753), and
	// MorePositions where the others did, in file order and each once (#1973).
	Position      MediaPosition
	MorePositions []MediaPosition
	// ProfilePhoto is set when a person's link marks the item their profile
	// photo with _PRIM Y (#1871); keepOneProfilePhoto leaves it on one image
	// per person.
	ProfilePhoto bool
}

// MediaPosition is where in its owner's record an OBJE link sits (#1753):
// under one of the owner's events or attributes, named by FactType and FactID
// as a citation names its fact (the owner's ID for the birth, death or
// marriage held on its record, #1319), or under a citation (CitationID). The
// zero value is a link on the record itself, or under a part of it the import
// keeps no ID for, such as an association.
type MediaPosition = domain.MediaPlace

// mediaPositions maps each OBJE link under an imported event, attribute or
// citation to its position; extractCitationsFromIndividual,
// extractNameCitations, extractCitationsFromFamily and citationsOf fill it.
type mediaPositions map[*gedcom.MediaLink]MediaPosition

// place records links as sitting at pos.
func (p mediaPositions) place(links []*gedcom.MediaLink, pos MediaPosition) {
	for _, link := range links {
		p[link] = pos
	}
}

// placeFact records the links of an event or attribute as sitting under it,
// when it is imported as factID (nil when it is not).
func (p mediaPositions) placeFact(links []*gedcom.MediaLink, factType domain.FactType, factID *uuid.UUID) {
	if factID != nil {
		p.place(links, MediaPosition{FactType: factType, FactID: factID})
	}
}

// placeCitation records the links of srcCit as sitting under citation.
func (p mediaPositions) placeCitation(srcCit *gedcom.SourceCitation, citation CitationData) {
	p.place(srcCit.Media, MediaPosition{CitationID: &citation.ID})
}

// EventData contains parsed life event data ready for creation.
type EventData struct {
	ID          uuid.UUID
	OwnerType   string // "person" or "family"
	OwnerID     uuid.UUID
	FactType    domain.FactType
	Date        string
	Place       string
	PlaceLat    *string // Latitude in GEDCOM format (e.g., "N42.3601")
	PlaceLong   *string // Longitude in GEDCOM format (e.g., "W71.0589")
	Address     *domain.Address
	Description string // The descriptor on a generic EVEN line
	TypeDetail  string // The event's TYPE (#1276)
	Cause       string // For death/burial events
	Age         string // Age at event
	IsNegated   bool   // Negative assertion (GEDCOM 7.0 NO tag)
	Notes       string // The event's NOTEs, joined with noteJoin (#1250)
	// HoldsRecordDetail marks the life event holding the detail of the BIRT,
	// DEAT or MARR the person or family record holds (deathLifeEvents,
	// recordDetailEvent, #1721).
	HoldsRecordDetail bool
	// GedcomExtensions are the event's extension structures, kept as
	// written (#1858).
	GedcomExtensions []domain.GedcomExtension
}

// AttributeData contains parsed attribute data ready for creation.
type AttributeData struct {
	ID         uuid.UUID
	PersonID   uuid.UUID
	FactType   domain.FactType
	Value      string
	Date       string
	Place      string
	PlaceLat   *string // Latitude in GEDCOM format (e.g., "N42.3601")
	PlaceLong  *string // Longitude in GEDCOM format (e.g., "W71.0589")
	TypeDetail string  // The attribute's TYPE (#1286)
	Notes      string  // The attribute's NOTEs, joined with noteJoin (#1286)
	// GedcomExtensions are the attribute's extension structures, kept as
	// written (#1858).
	GedcomExtensions []domain.GedcomExtension
}

// NoteData contains parsed note data ready for creation.
// GEDCOM supports two note styles:
// - Inline notes: embedded directly in an entity (stored in entity's Notes field)
// - Shared notes: top-level NOTE records that can be referenced by multiple entities via XRef
//
// GEDCOM 7.0 shared notes (SNOTE records) additionally carry a MIME media type,
// a BCP 47 language tag, and alternate-language translations.
type NoteData struct {
	ID           uuid.UUID
	GedcomXref   string                   // Cross-reference ID (e.g., "@N1@")
	Text         string                   // Full text with embedded newlines
	MIME         string                   // GEDCOM 7.0 SNOTE media type (e.g., "text/html")
	Language     string                   // GEDCOM 7.0 SNOTE BCP 47 language tag (e.g., "en")
	Translations []domain.NoteTranslation // GEDCOM 7.0 SNOTE alternate-language renderings
	Restriction  string                   // _RESN: GEDCOM defines no RESN on a note (ADR-008)
}

// SubmitterData contains parsed submitter data ready for creation.
// GEDCOM SUBM records track who created or submitted genealogical data.
type SubmitterData struct {
	ID         uuid.UUID
	GedcomXref string          // Cross-reference ID (e.g., "@U1@")
	Name       string          // Submitter's name (NAME)
	Address    *domain.Address // Structured address (ADDR)
	Phone      []string        // Phone numbers (PHON)
	Email      []string        // Email addresses (EMAIL)
	Language   string          // Preferred language (LANG) - only first is stored
}

// AssociationData contains parsed association data ready for creation.
// GEDCOM ASSO records link individuals with specific roles like godparents, witnesses, etc.
// An ASSO under an event (#1981) belongs to the event's owner, a person or a
// family, and names the event by FactType and FactID, as a citation does.
type AssociationData struct {
	ID            uuid.UUID
	PersonID      uuid.UUID       // The person who has the association, uuid.Nil for a family's
	FamilyID      *uuid.UUID      // The family who has the association (#1981)
	FactType      domain.FactType // The event the ASSO is under, "" on the INDI or FAM record (#1981)
	FactID        *uuid.UUID      // That event's ID, or the owner's for a record fact (#1319)
	AssociateXref string          // The associated person's XREF (resolved after person pass)
	AssociateID   uuid.UUID       // Resolved UUID of the associate, uuid.Nil for one with no record (#2121)
	Role          string          // Role: godparent, witness, or custom
	Phrase        string          // GEDCOM 7.0 PHRASE - human-readable description
	Notes         string          // Inline note text
	NoteXrefs     []string        // Note XREFs (resolved after note pass)
}

// LDSOrdinanceData contains parsed LDS temple ordinance data ready for creation.
// GEDCOM was originally developed by the LDS Church and includes tags for temple ordinances.
type LDSOrdinanceData struct {
	ID       uuid.UUID
	Type     domain.LDSOrdinanceType // BAPL, CONL, ENDL, SLGC, SLGS
	PersonID *uuid.UUID              // For individual ordinances (BAPL, CONL, ENDL, SLGC)
	FamilyID *uuid.UUID              // For spouse sealing (SLGS)
	// ParentFamilyID is the family an SLGC seals the child to (FAMC), nil
	// when it names none or one not in the file (#1857).
	ParentFamilyID *uuid.UUID
	Date           string  // Ordinance date
	Place          string  // Ordinance place (optional)
	PlaceLat       *string // Place latitude (PLAC.MAP.LATI), GEDCOM form (#1857)
	PlaceLong      *string // Place longitude (PLAC.MAP.LONG), GEDCOM form (#1857)
	Temple         string  // Temple code (TEMP)
	Status         string  // Status: COMPLETED, BIC, CHILD, EXCLUDED, etc.
	StatusDate     string  // When the status was set (STAT.DATE), as written
	StatusTime     string  // Time beneath StatusDate (STAT.DATE.TIME, GEDCOM 7.0), as written
	Notes          string  // NOTE values, joined like a record's (#1982)
}

// ImportProgressCallback reports parsing progress during a GEDCOM import.
// bytesRead is the cumulative number of bytes read from the input so far.
// totalBytes is the expected total size in bytes, or -1 when the size is unknown.
type ImportProgressCallback func(bytesRead, totalBytes int64)

// ImportOptions configures an import operation.
type ImportOptions struct {
	// TotalSize is the expected total size of the input in bytes. When greater
	// than zero it allows OnProgress to report a meaningful percentage. Leave
	// as zero when the size is unknown.
	TotalSize int64

	// OnProgress, when non-nil, is invoked periodically during parsing with the
	// cumulative bytes read and the total size (or -1 when unknown). The callback
	// must be cheap and non-blocking; parsing happens on the calling goroutine.
	// When nil there is zero progress-reporting overhead.
	OnProgress ImportProgressCallback

	// ExistingXrefs lists the stored xrefs of the records already in the tree
	// that the exporter keeps (sources, repositories, notes, submitters). A
	// NOTE record whose xref is among them is given a fresh xref, and this
	// file's NOTE pointers follow it, so a second file's @N1@ stays apart
	// from the tree's (#1228).
	ExistingXrefs []string
}

// Importer handles GEDCOM file parsing and conversion to domain events.
type Importer struct{}

// NewImporter creates a new GEDCOM importer.
func NewImporter() *Importer {
	return &Importer{}
}

// Import parses a GEDCOM file and returns structured data for import.
func (imp *Importer) Import(ctx context.Context, reader io.Reader) (*ImportResult, []PersonData, []FamilyData, []SourceData, []CitationData, []RepositoryData, []EventData, []AttributeData, []NoteData, []SubmitterData, []AssociationData, []LDSOrdinanceData, []MediaData, error) {
	return imp.ImportWithOptions(ctx, reader, ImportOptions{})
}

// readErrorRecorder reads r and records the first error other than io.EOF.
// The decoder reports such an error like a parse error, which the importer
// would take for a partial parse and import what was read before it.
type readErrorRecorder struct {
	r   io.Reader
	err error
}

func (rr *readErrorRecorder) Read(p []byte) (int, error) {
	n, err := rr.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && rr.err == nil {
		rr.err = err
	}
	return n, err
}

// ImportWithOptions parses a GEDCOM file with the given options and returns
// structured data for import. It is identical to Import but allows callers to
// receive progress callbacks during decoding (see ImportOptions).
// Every returned citation's SourceXref is a key of result.SourceXrefToID:
// citations of a source missing from the file are dropped with a warning.
func (imp *Importer) ImportWithOptions(ctx context.Context, reader io.Reader, importOpts ImportOptions) (*ImportResult, []PersonData, []FamilyData, []SourceData, []CitationData, []RepositoryData, []EventData, []AttributeData, []NoteData, []SubmitterData, []AssociationData, []LDSOrdinanceData, []MediaData, error) {
	result := &ImportResult{
		PersonXrefToID:     make(map[string]uuid.UUID),
		FamilyXrefToID:     make(map[string]uuid.UUID),
		SourceXrefToID:     make(map[string]uuid.UUID),
		MediaXrefToID:      make(map[string]uuid.UUID),
		RepositoryXrefToID: make(map[string]uuid.UUID),
		NoteXrefToID:       make(map[string]uuid.UUID),
		SubmitterXrefToID:  make(map[string]uuid.UUID),
	}

	// Parse GEDCOM using cacack/gedcom-go decoder with lenient mode
	// The decoder handles encoding detection (UTF-8, ANSEL, Windows-1252, ISO-8859-1) automatically
	// Lenient mode collects parse errors as diagnostics instead of failing
	opts := decoder.DefaultOptions()
	opts.Context = ctx

	// Wire progress reporting through to the decoder when requested. The decoder
	// reports -1 as the total when TotalSize is unknown (zero), matching our
	// ProgressCallback contract, so we forward callbacks unchanged.
	if importOpts.OnProgress != nil {
		opts.TotalSize = importOpts.TotalSize
		opts.OnProgress = decoder.ProgressCallback(importOpts.OnProgress)
	}

	file := &readErrorRecorder{r: reader}
	decodeResult, err := decoder.DecodeWithDiagnostics(file, opts)
	if err != nil && file.err == nil {
		// The decoder gave up before the end (a line over its limit, say). Read
		// the rest, so a cap on the reader still refuses a file that is over it.
		_, _ = io.Copy(io.Discard, file)
	}
	if file.err != nil {
		// The file was not read to its end, so whatever was parsed is only part
		// of it; importing that part would leave a tree the owner did not ask
		// for (#2116).
		return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("failed to read GEDCOM file: %w", file.err)
	}
	if err != nil {
		// If we got no usable results, fail immediately
		if decodeResult == nil || decodeResult.Document == nil || len(decodeResult.Document.Records) == 0 {
			return nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, fmt.Errorf("failed to parse GEDCOM: %w", err)
		}
		// Partial parse succeeded; add the fatal error as an import error
		result.Errors = append(result.Errors, fmt.Sprintf("GEDCOM parse error: %v", err))
	}

	doc := decodeResult.Document

	// Map decoder diagnostics to import warnings/errors
	for _, d := range decodeResult.Diagnostics {
		switch d.Severity {
		case decoder.SeverityError:
			result.Errors = append(result.Errors, d.String())
		default:
			result.Warnings = append(result.Warnings, d.String())
		}
	}

	// Run gedcom-go validation to catch structural issues, leaving out the
	// findings the decoder already reported (a redefined xref) so each
	// appears once. Validation issues are warnings; they don't fail import.
	issues, duplicateWarnings := validateImport(doc)
	for _, issue := range gedcomgo.WithoutDiagnosed(issues, decodeResult.Diagnostics) {
		result.Warnings = append(result.Warnings, issue.Error())
	}

	// Extract vendor information from the document
	result.Vendor = string(doc.Vendor)
	if doc.Header != nil {
		result.Version = doc.Header.Version
	}
	moveFamilyEvents(doc, result) // before anything reads the records' events or lines
	result.TagPathCounts = tagPathCounts(doc.Records)

	// Capture GEDCOM 7.0 schema definitions (SCHMA) so vendor extension tags can
	// be interpreted by consumers of the import result.
	if doc.Schema != nil && len(doc.Schema.TagMappings) > 0 {
		result.SchemaMappings = make(map[string]string, len(doc.Schema.TagMappings))
		for tag, uri := range doc.Schema.TagMappings {
			result.SchemaMappings[tag] = uri
		}
	}

	// First pass: create repository mappings (before sources)
	var repositories []RepositoryData
	for _, repo := range doc.Repositories() {
		repository := parseRepository(repo, result)
		repositories = append(repositories, repository)
		result.RepositoryXrefToID[repo.XRef] = repository.ID
	}

	// Second pass: create source mappings (links to repositories)
	var sources []SourceData
	for _, src := range doc.Sources() {
		source := parseSource(src, result)
		sources = append(sources, source)
		result.SourceXrefToID[src.XRef] = source.ID
	}

	// Third pass: create person mappings
	var persons []PersonData
	var citations []CitationData
	var events []EventData
	var attributes []AttributeData
	positions := make(mediaPositions)
	// The ID each GEDCOM event and attribute is imported with, for the
	// associations under them (seventh pass, #1981).
	eventIDs := make(map[*gedcom.Event]uuid.UUID)
	attributeIDs := make(map[*gedcom.Attribute]uuid.UUID)
	for _, indi := range doc.Individuals() {
		person := parseIndividual(indi, doc, result)
		result.PersonXrefToID[indi.XRef] = person.ID

		// Extract life events from individual
		personEvents, personEventIDs := extractEventsFromIndividual(indi, person.ID, result)
		maps.Copy(eventIDs, personEventIDs)
		placeEventExtensions(indi.Events, individualEventFactType, personEventIDs, personEvents, &person.GedcomExtensions)
		persons = append(persons, person) // after placeEventExtensions: person is appended by value
		events = append(events, personEvents...)

		// Extract attributes from individual
		personAttributes, personAttributeIDs := extractAttributesFromIndividual(indi, person.ID, result)
		maps.Copy(attributeIDs, personAttributeIDs)
		attributes = append(attributes, personAttributes...)

		// Extract citations from person events and attributes, each linked to
		// the life event or attribute it sits under (#1294)
		personCitations := extractCitationsFromIndividual(indi, person.ID, personEventIDs, personAttributeIDs, positions, result)
		citations = append(citations, personCitations...)
		citations = append(citations, extractNameCitations(indi, person, positions)...)
		// Those on the record itself cite the person as a whole (#1581)
		citations = append(citations, citationsOf(indi.SourceCitations, domain.FactPersonGeneral, person.ID, nil, positions)...)
	}

	// Fourth pass: create family mappings and resolve person references
	var families []FamilyData
	for _, fam := range doc.Families() {
		family := parseFamily(fam, doc, result)
		result.FamilyXrefToID[fam.XRef] = family.ID

		// Extract life events from family
		familyEvents, familyEventIDs := extractEventsFromFamily(fam, family.ID, result)
		maps.Copy(eventIDs, familyEventIDs)
		placeEventExtensions(fam.Events, func(t gedcom.EventType) domain.FactType {
			factType, _ := familyEventFactType(t)
			return factType
		}, familyEventIDs, familyEvents, &family.GedcomExtensions)
		families = append(families, family) // after placeEventExtensions: family is appended by value
		events = append(events, familyEvents...)

		// Extract citations from family events, each linked to the life event
		// it sits under (#1294)
		familyCitations := extractCitationsFromFamily(fam, family.ID, familyEventIDs, positions, result)
		citations = append(citations, familyCitations...)
		// Those on the record itself cite the family as a whole (#1581)
		citations = append(citations, citationsOf(fam.SourceCitations, domain.FactFamilyGeneral, family.ID, nil, positions)...)
	}

	// Fifth pass: parse shared (top-level) NOTE records
	// These are NOTE records that can be referenced by multiple entities via XRef
	// noteTexts maps each note's xref as the file's OBJE pointers give it to
	// the note, for the media pass (mediaNotes); renameCollidingNotes rekeys
	// NoteXrefToID, so it can't serve there.
	var notes []NoteData
	noteTexts := make(map[string]NoteData)
	for _, note := range doc.Notes() {
		noteData := parseNote(note)
		notes = append(notes, noteData)
		result.NoteXrefToID[note.XRef] = noteData.ID
		noteTexts[note.XRef] = noteData
	}

	// Also parse GEDCOM 7.0 shared note (SNOTE) records. Unlike plain NOTE
	// records, these carry a MIME media type, language tag, and translations.
	// SNOTE and NOTE are distinct record types, so there is no overlap.
	for _, snote := range doc.SharedNotes() {
		noteData := parseSharedNote(snote)
		notes = append(notes, noteData)
		result.NoteXrefToID[snote.XRef] = noteData.ID
		noteTexts[snote.XRef] = noteData
	}

	// Sixth pass: parse SUBM (submitter) records
	// These track who created or submitted the genealogical data
	var submitters []SubmitterData
	for _, subm := range doc.Submitters() {
		submitterData := parseSubmitter(subm)
		submitters = append(submitters, submitterData)
		result.SubmitterXrefToID[subm.XRef] = submitterData.ID
	}

	// Seventh pass: parse ASSO (association) records from individuals, their
	// events and attributes, and families (#2330) and their events (#1981),
	// with their citations. These are extracted after person XREFs are mapped
	// so we can resolve associate references
	var associations []AssociationData
	for _, indi := range doc.Individuals() {
		personID := result.PersonXrefToID[indi.XRef]
		personAssocs, assocCitations := extractAssociationsFromIndividual(indi, personID, eventIDs, attributeIDs, positions, result)
		associations = append(associations, personAssocs...)
		citations = append(citations, assocCitations...)
	}
	for _, fam := range doc.Families() {
		familyID := result.FamilyXrefToID[fam.XRef]
		familyAssocs, assocCitations := extractAssociationsFromFamily(fam, familyID, eventIDs, positions, result)
		associations = append(associations, familyAssocs...)
		citations = append(citations, assocCitations...)
	}

	citations = withKnownSources(citations, result)

	warnDroppedNestedNotes(doc, result)
	warnDroppedCitations(doc, result)
	warnReplacedChangeDates(doc, result)

	// Eighth pass: parse LDS ordinance records from individuals and families
	// GEDCOM was originally developed by the LDS Church and includes temple ordinance tags
	var ldsOrdinances []LDSOrdinanceData
	for _, indi := range doc.Individuals() {
		personID := result.PersonXrefToID[indi.XRef]
		personOrdinances := extractLDSOrdinancesFromIndividual(indi, personID, result)
		ldsOrdinances = append(ldsOrdinances, personOrdinances...)
	}
	for _, fam := range doc.Families() {
		familyID := result.FamilyXrefToID[fam.XRef]
		familyOrdinances := extractLDSOrdinancesFromFamily(fam, familyID, result)
		ldsOrdinances = append(ldsOrdinances, familyOrdinances...)
	}

	renameCollidingNotes(doc, importOpts.ExistingXrefs, notes, persons, families, events, attributes, sources, citations, repositories, associations, ldsOrdinances, result)

	// Ninth pass: parse OBJE (media object) records, then the inline OBJE
	// links that describe their media in place (#1479)
	// These contain full media metadata including multiple files and translations
	var mediaObjects []MediaData
	uses, inline := mediaLinks(doc, positions, noteTexts, result)
	for _, media := range mergeSharedMediaXrefs(doc.MediaObjects(), result) {
		mediaData := parseMediaObject(media, noteTexts, result)
		mediaData.Owners, mediaData.Tags = mediaOwnersAndTags(uses[media.XRef], mediaData.mayBeImage(), mediaNotePointers(media), noteTexts, result)
		mediaObjects = append(mediaObjects, mediaData)
		result.MediaXrefToID[media.XRef] = mediaData.ID
	}
	mediaObjects = append(mediaObjects, inline...)
	keepOneProfilePhoto(mediaObjects)

	result.Places = placeFacts(doc)

	result.PersonsImported = len(persons)
	result.FamiliesImported = len(families)
	result.SourcesImported = len(sources)
	result.CitationsImported = len(citations)
	result.RepositoriesImported = len(repositories)
	result.EventsImported = len(events)
	result.AttributesImported = len(attributes)
	result.NotesImported = len(notes)
	result.SubmittersImported = len(submitters)
	result.AssociationsImported = len(associations)
	result.LDSOrdinancesImported = len(ldsOrdinances)
	result.MediaImported = len(mediaObjects)

	// Last, so they don't bury the warnings about what the import left out.
	result.Warnings = append(result.Warnings, duplicateWarnings...)

	return result, persons, families, sources, citations, repositories, events, attributes, notes, submitters, associations, ldsOrdinances, mediaObjects, nil
}

// withKnownSources returns citations without those whose source is not in
// the file, which warnDroppedCitations warns of, so no citation returned names
// a source the import does not hold, as no family names a missing partner
// (#1646).
func withKnownSources(citations []CitationData, result *ImportResult) []CitationData {
	return slices.DeleteFunc(citations, func(c CitationData) bool {
		_, ok := result.SourceXrefToID[c.SourceXref]
		return !ok
	})
}

// parseIndividual converts a GEDCOM individual record to PersonData.
// The doc parameter provides access to other records for PEDI lookup.
// TODO: doc parameter reserved for future cross-record lookups
func parseIndividual(indi *gedcom.Individual, _ *gedcom.Document, result *ImportResult) PersonData {
	person := PersonData{
		ID:         uuid.New(),
		GedcomXref: indi.XRef,
	}

	// Parse ALL names with all components
	if len(indi.Names) > 0 {
		explicitGiven := namesWithGiven(indi.Tags)
		for i, name := range indi.Names {
			nameData := PersonNameData{
				ID:            uuid.New(),
				GivenName:     nameText(name.Given),
				Surname:       nameText(name.Surname),
				NamePrefix:    nameText(name.Prefix),
				NameSuffix:    nameText(name.Suffix),
				SurnamePrefix: nameText(name.SurnamePrefix),
				Nickname:      nameText(name.Nickname),
				IsPrimary:     i == 0, // First name is primary
				Notes:         storedNotes(name.NoteXRefs, name.InlineNotes),
				GedcomValue:   nameText(name.Full),
			}
			if !explicitGiven[i] && givenIsOtherParts(nameData) {
				nameData.GivenName = ""
			}
			nameData.NameType, nameData.NameTypePhrase = mapNameType(name.Type, strings.TrimSpace(name.TypePhrase))

			// A missing name part stays empty: no placeholder is invented
			// (docs/CONVENTIONS.md "Person names").

			person.Names = append(person.Names, nameData)

			// First name populates the main Person fields for display
			if i == 0 {
				person.GivenName = nameData.GivenName
				person.Surname = nameData.Surname
				person.NamePrefix = nameData.NamePrefix
				person.NameSuffix = nameData.NameSuffix
				person.SurnamePrefix = nameData.SurnamePrefix
				person.Nickname = nameData.Nickname
				person.NameType = nameData.NameType
			}
		}
		// Surname can be empty (historical records, royalty, single-name individuals)
	}
	// An individual with no NAME keeps both name parts empty; the parser
	// already warns about it (MISSING_NAME).

	// Parse sex
	switch strings.ToUpper(indi.Sex) {
	case "M":
		person.Gender = domain.GenderMale
	case "F":
		person.Gender = domain.GenderFemale
	default:
		person.Gender = domain.GenderUnknown
	}

	// Parse events for birth and death with date validation. The record
	// holds one of each (recordEvent); negated, bare and other births and
	// deaths are handled as LifeEvents (extractEventsFromIndividual).
	birth, death := recordEvent(indi, gedcom.EventBirth), recordEvent(indi, gedcom.EventDeath)
	for _, event := range indi.Events {
		switch event {
		case birth:
			person.BirthDate = importedDate(event.Date, event.ParsedDate)
			person.BirthPlace = event.PlaceName()
			// The record has no field for a descriptor, as in "1 BIRT
			// Something" with a DATE, so it is kept as the last birth note
			// (#1719). A death's descriptor takes a longer way: it is held on
			// a merged death life event (deathLifeEvents), which the exporter
			// writes as the DEAT's last NOTE, so both end up as a note.
			person.BirthNotes = joinNotes(eventNotes(event), domain.EscapeNoteText(event.Description))
			person.BirthTypeDetail = event.EventTypeDetail
			person.BirthPlaceLat, person.BirthPlaceLong = placeCoordinates(event.PlaceDetail, "Individual "+indi.XRef, "BIRT", result)
			// Validate the date if parsed
			if event.ParsedDate != nil {
				if err := event.ParsedDate.Validate(); err != nil {
					result.Warnings = append(result.Warnings,
						fmt.Sprintf("Individual %s: invalid birth date '%s': %v", indi.XRef, event.Date, err))
				}
			}
		case death:
			person.DeathDate = importedDate(event.Date, event.ParsedDate)
			person.DeathPlace = event.PlaceName()
			person.DeathNotes = eventNotes(event)
			person.DeathTypeDetail = event.EventTypeDetail
			person.DeathPlaceLat, person.DeathPlaceLong = placeCoordinates(event.PlaceDetail, "Individual "+indi.XRef, "DEAT", result)
			// Validate the date if parsed
			if event.ParsedDate != nil {
				if err := event.ParsedDate.Validate(); err != nil {
					result.Warnings = append(result.Warnings,
						fmt.Sprintf("Individual %s: invalid death date '%s': %v", indi.XRef, event.Date, err))
				}
			}
		}
	}

	person.Notes = recordNotes(indi.Tags, indi.NoteXRefs, indi.InlineNotes)
	person.Restriction = indi.Restriction

	// Extract FamilySearch Family Tree ID (vendor extension)
	person.FamilySearchID = indi.FamilySearchID

	// Extract GEDCOM 7.0 external identifiers (EXID). The FamilySearch ID is
	// kept as one too, since the read model stores external IDs but has no
	// vendor-tag field: export writes it as a FamilySearch EXID, which a
	// 5.5.1 export maps back to _FSFTID (#1175).
	person.ExternalIDs = withFamilySearchID(toDomainExternalIDs(indi.ExternalIDs), indi.FamilySearchID)
	person.ReferenceNumbers = toDomainReferenceNumbers(indi.RefNumbers)
	person.UIDs = nonEmpty(indi.UIDs)
	person.GedcomExtensions = extensionBlocks(indi.Tags, "", recordFieldExtensions)

	return person
}

// givenIsOtherParts reports whether n's given name is only the text its other
// parts put before the surname in a NAME value. A name with no given name has
// no GIVN line, so the parser takes the given name from the value: the "Dr."
// of "Dr. /Allen/", which its NPFX already holds. It can't tell that from a
// GIVN line with the same text, so ask namesWithGiven first.
func givenIsOtherParts(n PersonNameData) bool {
	given, _, _ := gedcom.SplitPersonalName(formatGedcomName(n.NamePrefix, "", n.SurnamePrefix, n.Surname, n.NameSuffix))
	return given != "" && n.GivenName == given
}

// namesWithGiven returns the positions of an individual's names, counted in
// file order, that have a GIVN line with a value.
func namesWithGiven(tags []*gedcom.Tag) map[int]bool {
	given := map[int]bool{}
	name, inName := -1, false
	for _, tag := range tags {
		if tag.Level == 1 {
			if inName = tag.Tag == "NAME"; inName {
				name++
			}
		} else if inName && tag.Level == 2 && tag.Tag == "GIVN" && strings.TrimSpace(tag.Value) != "" {
			given[name] = true
		}
	}
	return given
}

// nameText is a NAME part as stored: trimmed, and in Unicode NFC, so a name
// reads the same whichever encoding the file used. gedcom-go decodes ANSEL's
// combining marks as decomposed characters ("e" + U+0301), where UTF-8,
// UTF-16 and Windows-1252 files give the precomposed "é" (#1646).
// Only NAME parts are normalized, and only on import from now on: places,
// notes, titles and other text from an ANSEL file stay decomposed, and names
// imported earlier are not rewritten.
func nameText(s string) string {
	return norm.NFC.String(strings.TrimSpace(s))
}

// familySearchExternalIDType is the EXID TYPE for a FamilySearch Family Tree
// ID. The gedcom-go converter maps an EXID of this type to _FSFTID on a
// 5.5.x export.
const familySearchExternalIDType = "https://www.familysearch.org/ark"

// ancestryAPIDExternalIDType is the external-ID type under which a citation's
// Ancestry _APID is kept (#1175). GEDCOM defines no URI for it and 7.0 has no
// EXID on a citation, so it never reaches a file as a TYPE: export writes the
// value back as _APID.
const ancestryAPIDExternalIDType = "https://www.ancestry.com/apid"

// setAncestryAPID records an Ancestry APID (vendor extension) on citation,
// both as AncestryAPID and as an external ID, which is what the read model
// stores. A nil apid leaves citation unchanged.
//
// TODO(#1979): gedcom-go reads one _APID per citation, so a repeated one is
// lost (not_kept counts it); keep every one once it reads them all:
// https://github.com/cacack/gedcom-go/issues/1101
func setAncestryAPID(citation *CitationData, apid *gedcom.AncestryAPID) {
	if apid == nil {
		return
	}
	citation.AncestryAPID = &AncestryAPIDData{
		Database: apid.Database,
		Record:   apid.Record,
		RawValue: apid.Raw,
	}
	citation.ExternalIDs = []domain.ExternalIdentifier{{Value: apid.Raw, Type: ancestryAPIDExternalIDType}}
}

// withFamilySearchID appends the FamilySearch ID fsID to ids as a FamilySearch
// external identifier, unless it is empty or ids already holds it.
func withFamilySearchID(ids []domain.ExternalIdentifier, fsID string) []domain.ExternalIdentifier {
	if fsID == "" {
		return ids
	}
	for _, id := range ids {
		if id.Value == fsID && isFamilySearchExternalIDType(id.Type) {
			return ids
		}
	}
	return append(ids, domain.ExternalIdentifier{Value: fsID, Type: familySearchExternalIDType})
}

// toDomainExternalIDs converts gedcom-go EXID records to domain external
// identifiers, skipping any with an empty value.
func toDomainExternalIDs(exids []*gedcom.ExternalID) []domain.ExternalIdentifier {
	if len(exids) == 0 {
		return nil
	}
	result := make([]domain.ExternalIdentifier, 0, len(exids))
	for _, exid := range exids {
		if exid == nil || exid.Value == "" {
			continue
		}
		result = append(result, domain.ExternalIdentifier{
			Value: exid.Value,
			Type:  exid.Type,
		})
	}
	return result
}

// parseFamily converts a GEDCOM family record to FamilyData.
// The doc parameter provides access to individual records for PEDI lookup.
func parseFamily(fam *gedcom.Family, doc *gedcom.Document, result *ImportResult) FamilyData {
	family := FamilyData{
		ID:               uuid.New(),
		GedcomXref:       fam.XRef,
		RelationshipType: domain.RelationUnknown,
		Notes:            recordNotes(fam.Tags, fam.NoteXRefs, fam.InlineNotes),
		Restriction:      fam.Restriction,
	}

	// Link husband/wife (partner1/partner2). The family record is the
	// authority, so HUSB/WIFE resolve by xref alone: gedcom-go's
	// HusbandIndividual/WifeIndividual also demand the individual's FAMS and
	// would drop one-way links, which the validator reports instead.
	family.Partner1ID = resolvePartner(fam.Husband, doc.GetIndividual(fam.Husband), fam.XRef, "husband", result)
	family.Partner2ID = resolvePartner(fam.Wife, doc.GetIndividual(fam.Wife), fam.XRef, "wife", result)

	// Parse events for marriage with date validation. The record holds one
	// MARR (recordMarriage); negated and other marriages are handled as
	// LifeEvents (extractEventsFromFamily).
	if event := recordMarriage(fam); event != nil {
		family.RelationshipType = domain.RelationMarriage
		family.MarriageDate = importedDate(event.Date, event.ParsedDate)
		family.MarriagePlace = event.PlaceName()
		// The record has no field for a descriptor, so it is kept as the
		// last marriage note, as a record birth's is (#1719). Its age,
		// cause and address are kept on a life event (recordDetailEvent).
		family.MarriageNotes = joinNotes(eventNotes(event), domain.EscapeNoteText(event.Description))
		family.MarriageTypeDetail = event.EventTypeDetail
		family.MarriagePlaceLat, family.MarriagePlaceLong = placeCoordinates(event.PlaceDetail, "Family "+fam.XRef, "MARR", result)
		// Validate the date if parsed
		if event.ParsedDate != nil {
			if err := event.ParsedDate.Validate(); err != nil {
				result.Warnings = append(result.Warnings,
					fmt.Sprintf("Family %s: invalid marriage date '%s': %v", fam.XRef, event.Date, err))
			}
		}
	}

	// Link children by xref, for the same reason as the partners (CHIL is
	// the authority; a missing FAMC is the validator's to report). A CHIL
	// pointing to no individual record is warned about and left off.
	for _, childXRef := range fam.Children {
		child := doc.GetIndividual(childXRef)
		if child == nil {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Family %s: child %s not found", fam.XRef, childXRef))
			continue
		}
		family.ChildIDs = append(family.ChildIDs, result.PersonXrefToID[child.XRef])

		// Look up the child's FAMC for this family: its PEDI, PHRASE and NOTEs.
		link := childFamilyLink(child, fam.XRef)
		family.ChildRelTypes = append(family.ChildRelTypes, childPedigreeType(link))
		family.ChildExtensions = append(family.ChildExtensions, childLinkExtensions(fam, childXRef))
		var linkData ChildLinkData
		if link != nil {
			linkData = ChildLinkData{
				PedigreePhrase: link.PedigreePhrase,
				Notes:          storedNotes(link.NoteXRefs, link.InlineNotes),
			}
		}
		family.ChildLinks = append(family.ChildLinks, linkData)
	}

	// Extract GEDCOM 7.0 external identifiers (EXID)
	family.ExternalIDs = toDomainExternalIDs(fam.ExternalIDs)
	family.ReferenceNumbers = toDomainReferenceNumbers(fam.RefNumbers)
	family.UIDs = nonEmpty(fam.UIDs)
	family.GedcomExtensions = extensionBlocks(fam.Tags, "", recordFieldExtensions)

	return family
}

// toDomainReferenceNumbers converts gedcom-go REFNs to domain reference
// numbers, in file order, skipping any with an empty value.
func toDomainReferenceNumbers(refns []gedcom.RefNumber) []domain.ReferenceNumber {
	var result []domain.ReferenceNumber
	for _, r := range refns {
		if r.Value != "" {
			result = append(result, domain.ReferenceNumber{Value: r.Value, Type: r.Type})
		}
	}
	return result
}

// nonEmpty returns values without its empty strings, in order, or nil if none
// is left.
func nonEmpty(values []string) []string {
	var result []string
	for _, v := range values {
		if v != "" {
			result = append(result, v)
		}
	}
	return result
}

// warnReplacedChangeDates adds one warning counting the people and families
// whose CHAN change date the import does not keep: the app logs every change
// itself, so a record's change history starts at its import (#1856).
func warnReplacedChangeDates(doc *gedcom.Document, result *ImportResult) {
	var n int
	for _, indi := range doc.Individuals() {
		if indi.ChangeDate != nil {
			n++
		}
	}
	for _, fam := range doc.Families() {
		if fam.ChangeDate != nil {
			n++
		}
	}
	if n > 0 {
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"CHAN change dates not imported on %d people and families: the app keeps its own change history, which starts at this import", n))
	}
}

// resolvePartner maps a resolved partner individual to its internal UUID.
// xref is the raw GEDCOM reference (empty when no partner is declared) and
// indi is the result of gedcom-go's nil-safe traversal for that partner.
// A declared-but-unresolvable reference produces a warning and a nil result.
func resolvePartner(xref string, indi *gedcom.Individual, familyXRef, role string, result *ImportResult) *uuid.UUID {
	if xref == "" {
		return nil
	}
	if indi == nil {
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("Family %s: %s %s not found", familyXRef, role, xref))
		return nil
	}
	id := result.PersonXrefToID[indi.XRef]
	return &id
}

// childFamilyLink returns indi's first FAMC link to familyXRef, or nil if it
// has none.
func childFamilyLink(indi *gedcom.Individual, familyXRef string) *gedcom.FamilyLink {
	for i := range indi.ChildInFamilies {
		if indi.ChildInFamilies[i].FamilyXRef == familyXRef {
			return &indi.ChildInFamilies[i]
		}
	}
	return nil
}

// childPedigreeType returns the pedigree linkage type of a child's FAMC link
// (childFamilyLink) from its PEDI; a missing link is biological.
func childPedigreeType(link *gedcom.FamilyLink) domain.ChildRelationType {
	if link == nil {
		return domain.ChildBiological
	}
	switch strings.ToLower(link.Pedigree) {
	case "adopted", "adop":
		return domain.ChildAdopted
	case "foster":
		return domain.ChildFoster
	case "other":
		return domain.ChildOther // GEDCOM 7.0, usually with a PHRASE (#1977)
	case "sealing":
		// LDS sealing - treat as biological for now
		return domain.ChildBiological
	default:
		// birth, none, or an unknown pedigree type
		return domain.ChildBiological
	}
}

// renameCollidingNotes gives each NOTE record whose xref an existing record of
// the tree already holds a fresh @N<n>@ that neither the tree nor this file
// uses, and rewrites this file's NOTE pointers (kept as raw xrefs in Notes) to
// match. Without it, a second file's @N1@ is stored beside the tree's and an
// export cannot tell which one a pointer meant (#1228). Every note-bearing
// import type must be rewritten here; TestRenameCollidingNotes_EveryNoteField
// fails when a new Notes field is not.
func renameCollidingNotes(doc *gedcom.Document, existing []string, notes []NoteData, persons []PersonData, families []FamilyData, events []EventData, attributes []AttributeData, sources []SourceData, citations []CitationData, repositories []RepositoryData, associations []AssociationData, ldsOrdinances []LDSOrdinanceData, result *ImportResult) {
	inTree := make(map[string]bool, len(existing))
	for _, xref := range existing {
		if xref != "" {
			inTree[xref] = true
		}
	}
	used := make(map[string]bool, len(inTree)+len(doc.Records))
	for xref := range inTree {
		used[xref] = true
	}
	for _, rec := range doc.Records {
		used[rec.XRef] = true
	}

	renamed := map[string]string{}
	n := 0
	for i := range notes {
		old := notes[i].GedcomXref
		if !inTree[old] {
			continue
		}
		xref := ""
		for xref == "" || used[xref] {
			n++
			xref = fmt.Sprintf("@N%d@", n)
		}
		used[xref] = true
		notes[i].GedcomXref = xref
		// Keep NoteXrefToID keyed by the pointers as rewritten below.
		delete(result.NoteXrefToID, old)
		result.NoteXrefToID[xref] = notes[i].ID
		// A file defining one xref twice is already ambiguous; its pointers
		// follow the first record.
		if _, seen := renamed[old]; !seen {
			renamed[old] = xref
		}
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("Note %s renamed to %s: the tree already has a record with xref %s", old, xref, old))
	}
	if len(renamed) == 0 {
		return
	}

	rename := func(v string) (string, bool) {
		xref, ok := renamed[v]
		return xref, ok
	}
	for i := range persons {
		for j := range persons[i].Names {
			persons[i].Names[j].Notes = renameXrefs(persons[i].Names[j].Notes, noteJoin, rename)
		}
		persons[i].Notes = renameXrefs(persons[i].Notes, noteJoin, rename)
		persons[i].BirthNotes = renameXrefs(persons[i].BirthNotes, noteJoin, rename)
		persons[i].DeathNotes = renameXrefs(persons[i].DeathNotes, noteJoin, rename)
	}
	for i := range families {
		families[i].MarriageNotes = renameXrefs(families[i].MarriageNotes, noteJoin, rename)
		families[i].Notes = renameXrefs(families[i].Notes, noteJoin, rename)
		for j := range families[i].ChildLinks {
			families[i].ChildLinks[j].Notes = renameXrefs(families[i].ChildLinks[j].Notes, noteJoin, rename)
		}
	}
	for i := range events {
		events[i].Notes = renameXrefs(events[i].Notes, noteJoin, rename)
	}
	for i := range attributes {
		attributes[i].Notes = renameXrefs(attributes[i].Notes, noteJoin, rename)
	}
	for i := range sources {
		sources[i].Notes = renameXrefs(sources[i].Notes, noteJoin, rename)
	}
	for i := range citations {
		citations[i].Notes = renameXrefs(citations[i].Notes, noteJoin, rename)
	}
	for i := range repositories {
		repositories[i].Notes = renameXrefs(repositories[i].Notes, noteJoin, rename)
	}
	for i := range associations {
		associations[i].Notes = renameXrefs(associations[i].Notes, associationNoteJoin, rename)
	}
	for i := range ldsOrdinances {
		ldsOrdinances[i].Notes = renameXrefs(ldsOrdinances[i].Notes, noteJoin, rename)
	}
}

// recordNotes joins a record's NOTE values with noteJoin, in file order: its
// NOTE pointers (xrefs) verbatim and its inline text escaped so that none
// reads as a pointer (domain.EscapeNoteText, #1926). gedcom-go keeps the two
// in separate lists, so the raw tags give their order. Only the record's own
// level-1 NOTE lines count, and its GEDCOM 7.0 SNOTE pointers, kept like a
// NOTE pointer (#622): a NOTE nested under an ASSO, event, NAME or other
// substructure belongs to that substructure (#1246).
func recordNotes(tags []*gedcom.Tag, xrefs, inline []string) string {
	var notes []string
	for _, tag := range tags {
		if tag.Level != 1 || (tag.Tag != "NOTE" && tag.Tag != "SNOTE") {
			continue
		}
		// A 5.5.1 pointer can have spaces around it, but a 7.0 NOTE with one
		// before its "@N1@" is text, and then the next inline note starts with
		// it, before any CONT or CONC lines folded in.
		padded := len(xrefs) > 0 && strings.TrimSpace(tag.Value) == xrefs[0] &&
			(len(inline) == 0 || !strings.HasPrefix(inline[0], tag.Value))
		switch {
		case len(xrefs) > 0 && (tag.Value == xrefs[0] || padded):
			notes = append(notes, xrefs[0])
			xrefs = xrefs[1:]
		case len(inline) > 0:
			notes = append(notes, domain.EscapeNoteText(inline[0]))
			inline = inline[1:]
		}
	}
	return joinNotes(notes...)
}

// noteText returns the value of the NOTE line tags[idx]: a pointer verbatim,
// inline text with its CONT/CONC lines folded in.
func noteText(tags []*gedcom.Tag, idx int) string {
	if value := tags[idx].Value; gedcom.IsPointerXRef(strings.TrimSpace(value)) {
		return value
	}
	return foldContinuations(tags, idx)
}

// foldContinuations returns tags[idx].Value with its direct CONT/CONC
// subordinates folded in: CONT starts a new line, CONC concatenates.
func foldContinuations(tags []*gedcom.Tag, idx int) string {
	base := tags[idx].Level
	var b strings.Builder
	b.WriteString(tags[idx].Value)
	for _, sub := range tags[idx+1:] {
		if sub.Level <= base {
			break
		}
		if sub.Level != base+1 {
			continue
		}
		switch sub.Tag {
		case "CONT":
			b.WriteString("\n")
			b.WriteString(sub.Value)
		case "CONC":
			b.WriteString(sub.Value)
		}
	}
	return b.String()
}

// recordLabels names a record type in an import warning.
var recordLabels = map[gedcom.RecordType]string{
	gedcom.RecordTypeIndividual: "Individual",
	gedcom.RecordTypeFamily:     "Family",
	gedcom.RecordTypeSource:     "Source",
	gedcom.RecordTypeRepository: "Repository",
	gedcom.RecordTypeMedia:      "Media",
	gedcom.RecordTypeSubmitter:  "Submitter",
}

// recordKeepsNotes lists the record types whose own level-1 NOTE and SNOTE lines the
// import keeps: recordNotes, or for an OBJE record its media description
// (mediaNotes, #1756). A SUBM record has no notes field.
var recordKeepsNotes = map[gedcom.RecordType]bool{
	gedcom.RecordTypeIndividual: true,
	gedcom.RecordTypeFamily:     true,
	gedcom.RecordTypeSource:     true,
	gedcom.RecordTypeRepository: true,
	gedcom.RecordTypeMedia:      true,
}

// droppedNoteMaxLen caps how much of a file's own text a warning about a
// dropped note or citation repeats.
const droppedNoteMaxLen = 60

// CutText cuts text to droppedNoteMaxLen. A warning given once per line of a
// file cuts everything it repeats from the file, record pointers and tags
// included: a line can be 1 MiB long, so a small file could otherwise make
// gigabytes of warnings.
func CutText(text string) string {
	n := 0
	for i := range text {
		if n == droppedNoteMaxLen {
			return text[:i] + "..."
		}
		n++
	}
	return text
}

// droppedNotesPerPath caps the dropped notes warned about one by one under
// the same record type and path (e.g. INDI.BIRT.SOUR); the rest are counted
// in one summary warning, so a large file does not flood the result.
const droppedNotesPerPath = 5

// warnDroppedNestedNotes adds a warning for each NOTE or SNOTE line the
// import does not keep, naming the record, the substructure and the note, so
// the loss is visible (#1250). Kept are the level-1 NOTE lines of the record
// types in recordKeepsNotes, and the NOTEs directly under an individual's ASSO, NAME,
// events and imported attributes and a family's ASSO and imported events, MARR
// among them, the NOTEs directly under an LDS ordinance (#1982), the NOTEs directly under the source citations the import keeps on
// those (keptCitationNotes, #1853) or on a person or family record (#1581), and the NOTEs directly under the OBJE
// links the import keeps (keptLinkNotes).
func warnDroppedNestedNotes(doc *gedcom.Document, result *ImportResult) {
	counts := map[string]int{}
	var paths []string // keys of counts, in first-seen order
	for _, rec := range doc.Records {
		label := recordLabels[rec.Type]
		if label == "" {
			label = string(rec.Type)
		}
		personOrFamily := rec.Type == gedcom.RecordTypeIndividual || rec.IsFamily()
		for _, d := range droppedNotes(rec.Tags, recordKeepsNotes[rec.Type], personOrFamily, keptEventNotes(doc, rec), keptFacts(rec), keptCitationNotes(rec), keptLinkNotes(doc, rec)) {
			key := strings.Join(append([]string{string(rec.Type)}, d.path...), ".")
			if counts[key] == 0 {
				paths = append(paths, key)
			}
			counts[key]++
			if counts[key] > droppedNotesPerPath {
				continue
			}
			where := ""
			if len(d.path) > 0 {
				where = " under " + strings.Join(d.path, ".")
			}
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("%s %s: %s%s not imported: %q", label, rec.XRef, d.tag, where, d.text))
		}
	}
	for _, key := range paths {
		if n := counts[key] - droppedNotesPerPath; n > 0 {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%d more notes under %s not imported", n, key))
		}
	}
}

// warnDroppedCitations adds a warning for each SOUR line the import makes no
// citation of, naming the record, the substructure it sits under and the
// source, so no source link is lost silently (#1581): one under a structure
// the import keeps no citations of (keptCitations), such as a SEX or an LDS
// ordinance, one to a source that is not in the file (withKnownSources), or
// one that describes its source in place of pointing to a record. Unlike
// dropped notes they are not summed up past droppedNotesPerPath, since each
// link left out is to be named.
func warnDroppedCitations(doc *gedcom.Document, result *ImportResult) {
	for _, rec := range doc.Records {
		label := recordLabels[rec.Type]
		if label == "" {
			label = string(rec.Type)
		}
		kept := keptCitations(rec, result)
		var open []*gedcom.Tag // open[l-1] is the open level-l substructure
		for _, tag := range rec.Tags {
			if tag.Level < 1 {
				open = open[:0]
				continue
			}
			open = open[:min(len(open), tag.Level-1)]
			if tag.Tag == "SOUR" {
				source := strings.TrimSpace(tag.Value)
				_, inFile := result.SourceXrefToID[source]
				if !inFile || !kept(open) {
					result.Warnings = append(result.Warnings,
						fmt.Sprintf("%s %s: %s", label, CutText(rec.XRef), droppedCitation(open, source, inFile)))
				}
			}
			open = append(open, tag)
		}
	}
}

// droppedCitation words the warning about a SOUR to source under open that is
// not imported. An extension structure can be kept as written, the SOUR in it
// included (#1858), so there only the citation is said to be missing.
func droppedCitation(open []*gedcom.Tag, source string, inFile bool) string {
	where, what := "", "not imported"
	if len(open) > 0 {
		path := make([]string, len(open))
		for i, tag := range open {
			path[i] = CutText(blockName(tag))
			if isExtensionTag(tag.Tag) {
				what = "not imported as a citation"
			}
		}
		where = " under " + CutText(strings.Join(path, "."))
	}
	if gedcom.IsPointerXRef(source) && !inFile {
		return fmt.Sprintf("SOUR%s %s: no source %q in the file", where, what, CutText(source))
	}
	return fmt.Sprintf("SOUR%s %s: %q", where, what, CutText(source))
}

// keptCitations reports, for a record, whether a SOUR pointer directly under
// the open substructures is imported as a citation: one on a person or family
// record (#1581), one in a level-1 block keptCitationNotes names, or one under
// an ASSO that extractAssociations imports (#1981). It restates which
// structures' citations go through citationsOf, so change it with the callers
// of that; TestImport_AccountsForEverySourceLink checks the two agree.
func keptCitations(rec *gedcom.Record, result *ImportResult) func(open []*gedcom.Tag) bool {
	inBlock, facts := keptCitationNotes(rec), keptFacts(rec)
	indi, isIndividual := rec.GetIndividual()
	importedAsso := func(tag *gedcom.Tag) bool {
		_, ok := associateOf(strings.TrimSpace(tag.Value), result)
		return tag.Tag == "ASSO" && ok
	}
	return func(open []*gedcom.Tag) bool {
		switch len(open) {
		case 0:
			return isIndividual || rec.IsFamily()
		case 1:
			if open[0].Tag == "ASSO" {
				return (isIndividual || rec.IsFamily()) && importedAsso(open[0])
			}
			return inBlock(blockName(open[0]))
		case 2:
			// A person's ASSO under an attribute that is not imported goes on
			// the record (extractAssociationsFromIndividual).
			return importedAsso(open[1]) && (facts(blockName(open[0])) ||
				isIndividual && slices.ContainsFunc(indi.Attributes, func(a *gedcom.Attribute) bool {
					return a != nil && string(a.Type) == open[0].Tag
				}))
		}
		return false
	}
}

// keptEventNotes reports, for a record, whether the NOTEs directly under a
// level-1 block are kept.
func keptEventNotes(doc *gedcom.Document, rec *gedcom.Record) func(block string) bool {
	facts := keptFacts(rec)
	if indi, ok := rec.GetIndividual(); ok {
		return func(block string) bool {
			if block == "ASSO" || block == "NAME" {
				return true // every ASSO and NAME is imported with its notes (#1165)
			}
			if block == "BAPL" || block == "CONL" || block == "ENDL" || block == "SLGC" {
				return true // every ordinance gedcom-go types is imported with its notes (#1982)
			}
			if block == "FAMC" {
				// A FAMC's notes go on its child link (#1977). The block is
				// named by tag alone, so they count as kept only when every
				// FAMC of the person is a link the import makes.
				return keptChildLinks(doc, indi)
			}
			return facts(block)
		}
	}
	if rec.IsFamily() {
		return func(block string) bool {
			// An SLGS (#1982) and an ASSO (#2330) keep their notes.
			return block == "SLGS" || block == "ASSO" || facts(block)
		}
	}
	return facts
}

// keptChildLinks reports whether every FAMC of indi is a child link the
// import makes: one to a family record whose CHIL lists indi (parseFamily).
func keptChildLinks(doc *gedcom.Document, indi *gedcom.Individual) bool {
	for _, link := range indi.ChildInFamilies {
		fam := doc.GetFamily(link.FamilyXRef)
		if fam == nil || !slices.Contains(fam.Children, indi.XRef) {
			return false
		}
	}
	return true
}

// keptFacts reports, for a record, whether a level-1 block is an event or
// attribute the import keeps, with its notes and extensions
// (placeEventExtensions).
func keptFacts(rec *gedcom.Record) func(block string) bool {
	if indi, ok := rec.GetIndividual(); ok {
		return func(block string) bool {
			// Every event, BIRT and DEAT among them, keeps its notes, on the
			// person record or a life event (#1766).
			eventType := gedcom.EventType(strings.TrimPrefix(block, "NO "))
			if slices.ContainsFunc(indi.Events, func(e *gedcom.Event) bool {
				return e != nil && e.Type == eventType
			}) {
				return true
			}
			// An imported attribute keeps its notes (#1286).
			return slices.ContainsFunc(indi.Attributes, func(a *gedcom.Attribute) bool {
				_, ok := importedAttributeFactType(a)
				return ok && string(a.Type) == block
			})
		}
	}
	if rec.IsFamily() {
		return func(block string) bool {
			// Every MARR keeps its notes, on the family record or a life
			// event (#1776).
			_, ok := familyEventFactType(gedcom.EventType(strings.TrimPrefix(block, "NO ")))
			return ok
		}
	}
	return func(string) bool { return false }
}

// keptCitationNotes reports, for a record, whether the NOTEs directly under a
// SOUR citation pointing at a source record, in a level-1 block, are kept:
// those under the citations the extractCitationsFrom*, extractNameCitations
// and associationCitations calls import (#1853, #1981). A SEX's are not
// imported.
func keptCitationNotes(rec *gedcom.Record) func(block string) bool {
	facts := keptFacts(rec)
	_, isIndividual := rec.GetIndividual()
	return func(block string) bool {
		return isIndividual && block == "NAME" ||
			(isIndividual || rec.IsFamily()) && block == "ASSO" || facts(block)
	}
}

// keptLinkNotes reports, for a record, whether a NOTE directly under one of
// its OBJE links, given by its text (noteText), is kept: each call takes one
// note of the links whose notes the import keeps (itemMediaLinks) whose OBJE record,
// if they point to one, is in doc, so a second link to the same OBJE record
// with the same note, or a link to no record, still reports it dropped. Call
// it once per note line. The typed links don't say where in the record they
// sit, so a note is matched by its text alone (linkNoteKey), and when two
// links share a note the warning may name either one's path.
func keptLinkNotes(doc *gedcom.Document, rec *gedcom.Record) func(text string) bool {
	left := map[string]int{}
	for _, link := range itemMediaLinks(recordMediaLinks(rec)) {
		if link.MediaXRef != "" && doc.GetMediaObject(link.MediaXRef) == nil {
			continue
		}
		for _, note := range append(slices.Clone(link.NoteXRefs), link.InlineNotes...) {
			left[linkNoteKey(note)]++
		}
	}
	return func(text string) bool {
		key := linkNoteKey(text)
		if left[key] == 0 {
			return false
		}
		left[key]--
		return true
	}
}

// linkNoteKey is the form a link note is matched in by keptLinkNotes: the
// decoded note (trimmed pointer, "@@" unescaped) and its raw line value
// (noteText) both come out the same, with surrounding space trimmed and each
// run of "@" cut to one.
func linkNoteKey(note string) string {
	note = strings.TrimSpace(note)
	for strings.Contains(note, "@@") {
		note = strings.ReplaceAll(note, "@@", "@")
	}
	return note
}

// droppedNote is a NOTE or SNOTE line the import does not keep: its tag, the
// path of the substructure it sits under (empty for the record's own), and
// its text or pointer, cut to droppedNoteMaxLen.
type droppedNote struct {
	tag  string
	path []string
	text string
}

// blockName names a substructure by its tag, a 7.0 negative assertion as
// "NO <event>".
func blockName(tag *gedcom.Tag) string {
	if tag.Tag == "NO" {
		return "NO " + strings.TrimSpace(tag.Value)
	}
	return tag.Tag
}

// droppedNotes returns the non-empty NOTE and SNOTE lines in a record's tags
// that the import does not keep: a level-1 line unless keepsOwn, a line
// directly under an OBJE link unless keptLink reports true for its text, a
// level-2 line unless it is under a person's or family's own SOUR pointer
// (personOrFamily, #1581) or kept reports true for its level-1 block, a level-3 line
// directly under a level-2 SOUR pointer unless keptCitation reports true for
// its level-1 block, a level-3 line directly under a level-2 ASSO, or a
// level-4 one directly under a SOUR pointer in it, unless keptFact reports
// true for its level-1 block (#1981), and any deeper one. A line inside an extension structure
// the import keeps as written (keptInExtension) is kept: one on the record
// when personOrFamily, one on or in the DATA of a kept citation, or one directly under a level-1 block keptFact reports
// true for. A level-1 block is named by its tag, a 7.0 negative assertion as
// "NO <event>".
func droppedNotes(tags []*gedcom.Tag, keepsOwn, personOrFamily bool, kept, keptFact, keptCitation func(block string) bool, keptLink func(text string) bool) []droppedNote {
	var dropped []droppedNote
	var path []string    // path[l-1] names the open level-l substructure
	ownCites := false    // whether the open level-1 substructure is a SOUR pointer the import keeps (#1581)
	citesRecord := false // whether the open level-2 substructure is a SOUR pointer
	assoCites := false   // whether the open level-3 substructure is a SOUR pointer under a level-2 ASSO
	for i, tag := range tags {
		if tag.Level < 1 {
			path = path[:0]
			continue
		}
		path = path[:min(len(path), tag.Level-1)]
		if tag.Level == 1 {
			ownCites = personOrFamily && tag.Tag == "SOUR" && gedcom.IsPointerXRef(strings.TrimSpace(tag.Value))
		}
		if tag.Level == 2 {
			citesRecord = tag.Tag == "SOUR" && gedcom.IsPointerXRef(strings.TrimSpace(tag.Value))
		}
		if tag.Level <= 3 {
			assoCites = tag.Level == 3 && len(path) == 2 && path[1] == "ASSO" && tag.Tag == "SOUR" && gedcom.IsPointerXRef(strings.TrimSpace(tag.Value))
		}
		if tag.Tag == "NOTE" || tag.Tag == "SNOTE" {
			text := noteText(tags, i)
			var inCitation []string // the path below the kept citation the note is in, if any
			switch {
			case ownCites && len(path) > 0:
				inCitation = path[1:]
			case citesRecord && len(path) > 1 && keptCitation(path[0]):
				inCitation = path[2:]
			}
			var keep bool
			switch {
			case tag.Level == 1:
				keep = keepsOwn
			case keptInExtension(path, personOrFamily, len(path) > 1 && keptFact(path[0]), inCitation):
				keep = true
			case len(path) > 0 && path[len(path)-1] == "OBJE":
				keep = keptLink(text)
			case tag.Level == 2 && len(path) == 1:
				keep = ownCites || kept(path[0])
			case tag.Level == 3 && len(path) == 2 && citesRecord:
				keep = keptCitation(path[0])
			case tag.Level == 3 && len(path) == 2 && path[1] == "ASSO",
				tag.Level == 4 && len(path) == 3 && assoCites:
				keep = keptFact(path[0]) // an event's ASSO and its citations (#1981)
			}
			if !keep && text != "" {
				dropped = append(dropped, droppedNote{tag: tag.Tag, path: slices.Clone(path), text: CutText(text)})
			}
		}
		name := tag.Tag
		if tag.Level == 1 {
			name = blockName(tag)
		}
		path = append(path, name)
	}
	return dropped
}

// keptInExtension reports whether the substructure at path is inside an
// extension structure the import keeps as written (#1858): one on the record
// or under a CHIL, when the record keeps them, one under the event or
// attribute at path[0], when it is kept (factKept), or one on or in the DATA
// of a citation the import keeps, inCitation being the path below it. It
// follows extensionBlocks, childLinkExtensions, placeEventExtensions and
// citationExtensions.
func keptInExtension(path []string, recordKeeps, factKept bool, inCitation []string) bool {
	if recordKeeps && len(path) > 0 && isExtensionTag(path[0]) && !recordFieldExtensions[path[0]] {
		return true
	}
	if len(path) > 1 && isExtensionTag(path[1]) && (factKept || recordKeeps && path[0] == "CHIL") {
		return true
	}
	if len(inCitation) == 0 {
		return false
	}
	if isExtensionTag(inCitation[0]) {
		return !citationFieldExtensions[inCitation[0]]
	}
	return inCitation[0] == dataSubstructure && len(inCitation) > 1 && isExtensionTag(inCitation[1])
}

// eventNotes joins an event's NOTE values with noteJoin: its NOTE pointers,
// kept verbatim, then its inline text. gedcom-go keeps the two in separate
// lists, so their relative order in the file is not known; the encoder writes
// pointers first, so an export restores that order (#1250).
func eventNotes(event *gedcom.Event) string {
	return storedNotes(event.NoteXRefs, event.InlineNotes)
}

// noteValues returns an owner's NOTE pointers, verbatim, then its inline
// notes, escaped so that none reads as a pointer (domain.EscapeNoteText).
func noteValues(xrefs, inline []string) []string {
	values := slices.Clone(xrefs)
	for _, text := range inline {
		values = append(values, domain.EscapeNoteText(text))
	}
	return values
}

// storedNotes joins the noteValues of an owner with noteJoin.
func storedNotes(xrefs, inline []string) string {
	return joinNotes(noteValues(xrefs, inline)...)
}

// joinNotes joins the non-empty notes with noteJoin.
func joinNotes(notes ...string) string {
	return joinNonEmpty(noteJoin, notes...)
}

// joinNonEmpty joins the non-empty parts with sep.
func joinNonEmpty(sep string, parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}

// parseSource converts a GEDCOM source record to SourceData.
func parseSource(src *gedcom.Source, result *ImportResult) SourceData {
	source := SourceData{
		ID:         uuid.New(),
		GedcomXref: src.XRef,
		Title:      src.Title,
		Author:     src.Author,
	}
	publishDate, publishPlace := publicationDetails(src.Tags)
	source.PublishDate = publishDate
	source.Publisher = publisherWithPlace(src.Publication, publishPlace)

	// Link to repository if available. The domain models one repository per
	// source, so take the first REPO link in document order (v2's scalar
	// held the last); it carries the inline NAME and CALN subordinates.
	if len(src.RepositoryLinks) > 0 {
		link := src.RepositoryLinks[0]
		switch {
		case link.XRef != "":
			if repoID, ok := result.RepositoryXrefToID[link.XRef]; ok {
				source.RepositoryID = &repoID
			} else {
				// Repository not found, store the XRef as fallback name
				source.RepositoryName = link.XRef
			}
		case link.Inline != nil && link.Inline.Name != "":
			// Inline SOUR.REPO with a NAME subordinate (name-only source).
			source.RepositoryName = link.Inline.Name
		}
		// The domain models a single call number; GEDCOM allows several.
		if len(link.CallNumbers) > 0 {
			source.CallNumber = link.CallNumbers[0].Value
		}
	}

	source.Notes = recordNotes(src.Tags, src.NoteXRefs, src.InlineNotes)
	source.Restriction = extensionRestriction(src.Tags)

	// Default source type to "other" if not specified
	source.SourceType = string(domain.SourceOther)

	// Extract GEDCOM 7.0 external identifiers (EXID)
	source.ExternalIDs = toDomainExternalIDs(src.ExternalIDs)

	return source
}

// publicationDetails returns the DATE and PLAC under a source's PUBL, which
// Ancestry writes though GEDCOM defines no substructure there (#1860). Each is
// the first of its kind, as written; "" when absent.
func publicationDetails(tags []*gedcom.Tag) (date, place string) {
	inPubl := false
	for _, tag := range tags {
		switch {
		case tag.Level <= 1:
			inPubl = tag.Level == 1 && tag.Tag == "PUBL"
		case inPubl && tag.Level == 2 && tag.Tag == "DATE" && date == "":
			date = strings.TrimSpace(tag.Value)
		case inPubl && tag.Level == 2 && tag.Tag == "PLAC" && place == "":
			place = strings.TrimSpace(tag.Value)
		}
	}
	return date, place
}

// publisherWithPlace folds a source's publication place (PUBL.PLAC) into its
// publisher text in the citation form "Place: Publisher", since a source has
// no field for the place (#1860). A publisher that already names the place is
// kept as is, and a place with no publisher stands alone. The exporter writes
// the publisher back as the PUBL text, with the publish date appended
// (publicationText), so "1 PUBL Example Press / 2 DATE 2011 / 2 PLAC Provo"
// exports as "1 PUBL Provo: Example Press, 2011".
func publisherWithPlace(publisher, place string) string {
	switch {
	case place == "", strings.Contains(publisher, place):
		return publisher
	case publisher == "":
		return place
	default:
		return place + ": " + publisher
	}
}

// parseRepository converts a GEDCOM repository record to RepositoryData.
// TODO: result parameter reserved for future error/warning tracking
func parseRepository(repo *gedcom.Repository, _ *ImportResult) RepositoryData {
	repository := RepositoryData{
		ID:         uuid.New(),
		GedcomXref: repo.XRef,
		Name:       repo.Name,
	}

	// Extract address components if available
	if repo.Address != nil {
		addr := repo.Address
		repository.Address = strings.Join(gedcomAddressLines(addr), "\n")
		repository.City = addr.City
		repository.State = addr.State
		repository.PostalCode = addr.PostalCode
		repository.Country = addr.Country
	}

	// Contact details are siblings of ADDR on the repository; each may repeat.
	repository.Phone, repository.Email, repository.Fax, repository.Website = repo.Phone, repo.Email, repo.Fax, repo.Website

	repository.Notes = recordNotes(repo.Tags, repo.NoteXRefs, repo.InlineNotes)

	// Extract GEDCOM 7.0 external identifiers (EXID)
	repository.ExternalIDs = toDomainExternalIDs(repo.ExternalIDs)

	return repository
}

// parseNote converts a GEDCOM note record to NoteData.
// gedcom-go folds CONT/CONC lines into Note.Text, the complete text.
func parseNote(note *gedcom.Note) NoteData {
	return NoteData{
		ID:          uuid.New(),
		GedcomXref:  note.XRef,
		Text:        note.Text,
		Restriction: extensionRestriction(note.Tags),
	}
}

// extensionRestrictionTag carries a restriction notice on a record type for
// which the GEDCOM version defines no RESN: sources, citations and notes, and
// media in 5.5 and 5.5.1 (ADR-008 §2).
const extensionRestrictionTag = "_RESN"

// extensionRestriction returns the restriction notice of a record that GEDCOM
// gives no RESN: its level-1 _RESN, or a level-1 RESN some vendor wrote there
// anyway.
func extensionRestriction(tags []*gedcom.Tag) string {
	for _, tag := range tags {
		if tag.Level == 1 && (tag.Tag == extensionRestrictionTag || tag.Tag == "RESN") {
			return strings.TrimSpace(tag.Value)
		}
	}
	return ""
}

// parseSharedNote converts a GEDCOM 7.0 shared note (SNOTE) record to NoteData,
// preserving its MIME media type, language tag, and alternate-language
// translations. gedcom-go folds CONT/CONC into both SharedNote.Text and each
// translation's Value, so multi-line text round-trips in full.
func parseSharedNote(snote *gedcom.SharedNote) NoteData {
	data := NoteData{
		ID:          uuid.New(),
		GedcomXref:  snote.XRef,
		Text:        snote.Text,
		MIME:        snote.MIME,
		Language:    snote.Language,
		Restriction: extensionRestriction(snote.Tags),
	}
	for _, tran := range snote.Translations {
		if tran == nil {
			continue
		}
		data.Translations = append(data.Translations, domain.NoteTranslation{
			Text:     tran.Value,
			MIME:     tran.MIME,
			Language: tran.Language,
		})
	}
	return data
}

// parseSubmitter converts a GEDCOM submitter record to SubmitterData.
func parseSubmitter(subm *gedcom.Submitter) SubmitterData {
	submitter := SubmitterData{
		ID:         uuid.New(),
		GedcomXref: subm.XRef,
		Name:       subm.Name,
		Phone:      subm.Phone,
		Email:      subm.Email,
	}

	// Convert address if present
	if subm.Address != nil {
		submitter.Address = convertGedcomAddress(subm.Address)
	}

	// GEDCOM allows multiple languages, we store only the first
	if len(subm.Language) > 0 {
		submitter.Language = subm.Language[0]
	}

	return submitter
}

// extractCitationsFromIndividual extracts all citations from individual events
// and attributes. A citation under an event imported as a life event (in
// eventIDs) or under an imported attribute (in attributeIDs) is linked to it,
// so two events of one fact type keep their own citations (#1294). It records
// in positions the OBJE links under those events, attributes and citations.
// TODO: result parameter reserved for future error/warning tracking
func extractCitationsFromIndividual(indi *gedcom.Individual, personID uuid.UUID, eventIDs map[*gedcom.Event]uuid.UUID, attributeIDs map[*gedcom.Attribute]uuid.UUID, positions mediaPositions, _ *ImportResult) []CitationData {
	var citations []CitationData

	for _, event := range indi.Events {
		// A GEDCOM 7.0 "NO OCCU" decodes as an event of type OCCU and is
		// imported as a negated generic event, so its citations follow that
		// event's fact type.
		factType := individualEventFactType(event.Type)
		factID := eventFactID(eventIDs, event, factType, personID)
		positions.placeFact(event.Media, factType, factID)

		for _, srcCit := range event.SourceCitations {
			if srcCit.SourceXRef == "" {
				continue
			}

			citation := CitationData{
				ID:          uuid.New(),
				SourceXref:  srcCit.SourceXRef,
				FactType:    string(factType),
				FactOwnerID: personID,
				FactID:      factID,
				Page:        srcCit.Page,
				Quality:     mapGedcomQualityToGPS(srcCit.Quality),
			}
			setCitationDetail(&citation, srcCit)
			citation.Restriction = extensionRestriction(srcCit.Tags)
			setAncestryAPID(&citation, srcCit.AncestryAPID)
			positions.placeCitation(srcCit, citation)

			citations = append(citations, citation)
		}
	}

	// An imported attribute's SOURs are cited against it, as a life event's
	// are (#1286, #1294).
	for _, ga := range indi.Attributes {
		factType, ok := importedAttributeFactType(ga)
		if !ok {
			continue
		}
		factID := factIDOf(attributeIDs, ga)
		positions.placeFact(ga.Media, factType, factID)
		for _, srcCit := range ga.SourceCitations {
			if srcCit.SourceXRef == "" {
				continue
			}
			citation := CitationData{
				ID:          uuid.New(),
				SourceXref:  srcCit.SourceXRef,
				FactType:    string(factType),
				FactOwnerID: personID,
				FactID:      factID,
				Page:        srcCit.Page,
				Quality:     mapGedcomQualityToGPS(srcCit.Quality),
			}
			setCitationDetail(&citation, srcCit)
			citation.Restriction = extensionRestriction(srcCit.Tags)
			setAncestryAPID(&citation, srcCit.AncestryAPID)
			positions.placeCitation(srcCit, citation)
			citations = append(citations, citation)
		}
	}

	return citations
}

// extractNameCitations extracts the citations under an individual's NAMEs as
// person_name citations, each linked to the person name it sits under (#1165).
// person.Names holds one entry per indi.Names entry, in the same order. It
// records in positions the OBJE links under those citations.
func extractNameCitations(indi *gedcom.Individual, person PersonData, positions mediaPositions) []CitationData {
	var citations []CitationData
	for i, name := range indi.Names {
		nameID := person.Names[i].ID
		for _, srcCit := range name.SourceCitations {
			if srcCit.SourceXRef == "" {
				continue
			}
			citation := CitationData{
				ID:          uuid.New(),
				SourceXref:  srcCit.SourceXRef,
				FactType:    string(domain.FactPersonName),
				FactOwnerID: person.ID,
				FactID:      &nameID,
				Page:        srcCit.Page,
				Quality:     mapGedcomQualityToGPS(srcCit.Quality),
			}
			setCitationDetail(&citation, srcCit)
			citation.Restriction = extensionRestriction(srcCit.Tags)
			setAncestryAPID(&citation, srcCit.AncestryAPID)
			positions.placeCitation(srcCit, citation)
			citations = append(citations, citation)
		}
	}
	return citations
}

// extractCitationsFromFamily extracts all citations from family events, each
// linked to the life event it sits under if the event is one (eventIDs; #1294).
// It records in positions the OBJE links under those events and citations.
// TODO: result parameter reserved for future error/warning tracking
func extractCitationsFromFamily(fam *gedcom.Family, familyID uuid.UUID, eventIDs map[*gedcom.Event]uuid.UUID, positions mediaPositions, _ *ImportResult) []CitationData {
	var citations []CitationData

	for _, event := range fam.Events {
		factType, ok := familyEventFactType(event.Type)
		if !ok {
			continue // Skip events we don't track citations for
		}
		factID := eventFactID(eventIDs, event, factType, familyID)
		positions.placeFact(event.Media, factType, factID)

		for _, srcCit := range event.SourceCitations {
			if srcCit.SourceXRef == "" {
				continue
			}

			citation := CitationData{
				ID:          uuid.New(),
				SourceXref:  srcCit.SourceXRef,
				FactType:    string(factType),
				FactOwnerID: familyID,
				FactID:      factID,
				Page:        srcCit.Page,
				Quality:     mapGedcomQualityToGPS(srcCit.Quality),
			}
			setCitationDetail(&citation, srcCit)
			citation.Restriction = extensionRestriction(srcCit.Tags)
			setAncestryAPID(&citation, srcCit.AncestryAPID)
			positions.placeCitation(srcCit, citation)

			citations = append(citations, citation)
		}
	}

	return citations
}

// eventFactID returns the fact ID that names event, of factType, owned by
// ownerID, for what sits under it (#1294): the ID it is imported with, the
// owner's for the birth, death or marriage held on the owner's record
// (#1319), or nil when it is neither.
func eventFactID(eventIDs map[*gedcom.Event]uuid.UUID, event *gedcom.Event, factType domain.FactType, ownerID uuid.UUID) *uuid.UUID {
	factID := factIDOf(eventIDs, event)
	if factID == nil && !event.IsNegative && factType.IsRecordFact() {
		factID = &ownerID
	}
	return factID
}

// factIDOf returns the ID a GEDCOM event or attribute is imported with, or nil
// if it is not imported as a life event or attribute (a birth, death or
// marriage, stored on the person or family).
func factIDOf[K comparable](ids map[K]uuid.UUID, key K) *uuid.UUID {
	id, ok := ids[key]
	if !ok {
		return nil
	}
	return &id
}

// setCitationDetail sets a citation's quoted text and entry date from its
// DATA, its notes from its NOTEs: pointers, kept verbatim, then inline text,
// as an event's are (eventNotes; #1853), and the extensions on it and in its
// DATA (#1858).
func setCitationDetail(citation *CitationData, srcCit *gedcom.SourceCitation) {
	citation.QuotedText = citationQuotedText(srcCit.Data)
	if srcCit.Data != nil {
		citation.EntryDate = srcCit.Data.Date
	}
	citation.Notes = storedNotes(srcCit.NoteXRefs, srcCit.InlineNotes)
	citation.GedcomExtensions = citationExtensions(srcCit)
}

// citationQuotedText returns a citation's DATA.TEXT passages joined with "\n",
// in document order, or "" when there are none. The domain keeps one quoted
// text; GEDCOM allows TEXT to repeat.
func citationQuotedText(data *gedcom.SourceCitationData) string {
	if data == nil {
		return ""
	}
	var parts []string
	for _, t := range data.Text {
		if t != nil && t.Value != "" {
			parts = append(parts, t.Value)
		}
	}
	return strings.Join(parts, "\n")
}

// mapGedcomQualityToGPS maps GEDCOM QUAY values (0-3) to GPS quality terms.
// QUAY 0 = Unreliable -> "negative"
// QUAY 1 = Questionable -> "indirect"
// QUAY 2 = Secondary evidence -> "secondary"
// QUAY 3 = Direct evidence -> "direct"
// No QUAY (nil) -> "" (no rating recorded)
func mapGedcomQualityToGPS(quay *int) string {
	if quay == nil {
		return ""
	}
	switch *quay {
	case 0:
		return "negative"
	case 1:
		return "indirect"
	case 2:
		return "secondary"
	case 3:
		return "direct"
	default:
		return ""
	}
}

// ValidateImportData checks for issues that would prevent import.
func ValidateImportData(persons []PersonData, families []FamilyData) error {
	if len(persons) == 0 && len(families) == 0 {
		return errors.New("GEDCOM file contains no individuals or families")
	}
	return nil
}

// individualEventFactTypes maps each individual event tag gedcom-go decodes to
// its fact type. A tag not listed (EVEN, or a negated attribute such as
// "NO OCCU") is a generic event; a family's event such as MARR never gets here,
// as moveFamilyEvents takes it off the individual first. The exporter writes
// the "Y" occurrence flag for every tag here but RESI
// (occurrenceFlagFactTypes), so a tag whose value is not that flag must be
// excluded there too.
var individualEventFactTypes = map[gedcom.EventType]domain.FactType{
	gedcom.EventBirth:            domain.FactPersonBirth,
	gedcom.EventDeath:            domain.FactPersonDeath,
	gedcom.EventBurial:           domain.FactPersonBurial,
	gedcom.EventCremation:        domain.FactPersonCremation,
	gedcom.EventBaptism:          domain.FactPersonBaptism,
	gedcom.EventChristening:      domain.FactPersonChristening,
	gedcom.EventEmigration:       domain.FactPersonEmigration,
	gedcom.EventImmigration:      domain.FactPersonImmigration,
	gedcom.EventNaturalization:   domain.FactPersonNaturalization,
	gedcom.EventCensus:           domain.FactPersonCensus,
	gedcom.EventResidence:        domain.FactPersonResidence,
	gedcom.EventAdoption:         domain.FactPersonAdoption,
	gedcom.EventBarMitzvah:       domain.FactPersonBarMitzvah,
	gedcom.EventBasMitzvah:       domain.FactPersonBasMitzvah,
	gedcom.EventBlessing:         domain.FactPersonBlessing,
	gedcom.EventAdultChristening: domain.FactPersonAdultChristening,
	gedcom.EventConfirmation:     domain.FactPersonConfirmation,
	gedcom.EventFirstCommunion:   domain.FactPersonFirstCommunion,
	gedcom.EventGraduation:       domain.FactPersonGraduation,
	gedcom.EventRetirement:       domain.FactPersonRetirement,
	gedcom.EventOrdination:       domain.FactPersonOrdination,
	gedcom.EventProbate:          domain.FactPersonProbate,
	gedcom.EventWill:             domain.FactPersonWill,
}

// individualEventFactType returns the fact type of an individual event tag,
// or FactPersonGenericEvent for a tag with none of its own.
func individualEventFactType(t gedcom.EventType) domain.FactType {
	if factType, ok := individualEventFactTypes[t]; ok {
		return factType
	}
	return domain.FactPersonGenericEvent
}

// importedDate returns the DATE value to store for a fact dated value, whose
// parsed form is parsed. A GEDCOM 7.0 PHRASE beside an exact date becomes the
// 5.5.1 interpreted date "INT <date> (<phrase>)", which the domain models as
// domain.DateInt; beside any other date it follows the value as
// "<date> (<phrase>)" (#1978), which the domain reads as that date with the
// phrase; and beside an empty DATE it becomes the 5.5.1 date phrase
// "(<phrase>)" (#1851). The exporter writes each back as a value and PHRASE
// at 7.0 (dates70). Any other value, including one the domain can't
// read, is stored as written.
func importedDate(value string, parsed *gedcom.Date) string {
	phrase := parsed.PhraseSubstructure(value)
	if phrase == "" {
		return value
	}
	if strings.TrimSpace(value) == "" {
		return "(" + phrase + ")"
	}
	switch gd := domain.ParseGenDate(value); {
	case gd.Year == nil:
		return value
	case gd.Qualifier == domain.DateExact:
		return "INT " + value + " (" + phrase + ")"
	}
	return value + " (" + phrase + ")"
}

// bareDeath reports whether event is a DEAT asserting only that the death
// happened, such as "1 DEAT Y": not negated, and with none of what the person
// record holds of a death (date, place, notes, TYPE). The record cannot hold
// such a death as evidence, so it is imported as a life event instead and
// stays death evidence for the living rule (#1436), merged with the
// individual's other deaths (deathLifeEvents). The
// exporter writes "1 DEAT Y" for any dateless, placeless death (toGedcomEvent):
// one that also has notes or TYPE re-imports to the record, which counts those
// as evidence too.
func bareDeath(event *gedcom.Event) bool {
	return event.Type == gedcom.EventDeath && !event.IsNegative && !hasDateOrPlace(event) &&
		eventNotes(event) == "" && event.EventTypeDetail == ""
}

// bareBirth reports whether event is "1 BIRT Y" and nothing the person
// record holds of a birth (date, place, notes, TYPE): it asserts only that the
// birth happened (#1454). Unlike a bare death, a BIRT with no "Y" asserts
// nothing and is not bare. Without a record birth it is imported as a birth
// life event, which the exporter writes back as "1 BIRT Y" (toGedcomEvent).
// With one it adds nothing unless it has an age, cause or address, and its
// citations go to the record; the exporter writes a dateless birth life event
// of a person with a record birth into that BIRT instead
// (mergeableBirthEvents, #1714).
func bareBirth(event *gedcom.Event) bool {
	return event.Type == gedcom.EventBirth && !event.IsNegative && event.Occurred && !hasDateOrPlace(event) &&
		eventNotes(event) == "" && event.EventTypeDetail == ""
}

// eventDetail reports whether a BIRT or MARR has an age, cause or address,
// which the person or family record has no fields for. It keeps a bare birth
// beside a record birth as a life event: it is the counterpart of
// mergeableBirthEvents, which writes a birth life event with any of them as a
// BIRT of its own, so the two must agree. The record's own BIRT or MARR keeps
// them on a life event (recordDetailEvent).
func eventDetail(event *gedcom.Event) bool {
	return event.Age != "" || event.Cause != "" || eventAddress(event) != nil
}

// recordDetailEvent returns the life event of factType that keeps the age,
// cause and address of the BIRT or MARR the record holds (recordEvent,
// recordMarriage), which the record has no fields for, or false when it has
// none (eventDetail). It is marked HoldsRecordDetail, as the death life event
// holding the record DEAT's detail is (deathLifeEvents), and the exporter
// writes it back into the record's BIRT or MARR (recordDetail), so a
// placed, undated record event keeps its detail beside a dated one (#1777).
// The record keeps the event's citations.
func recordDetailEvent(event *gedcom.Event, ownerType string, ownerID uuid.UUID, factType domain.FactType) (EventData, bool) {
	if event == nil || !eventDetail(event) {
		return EventData{}, false
	}
	return EventData{ID: uuid.New(), OwnerType: ownerType, OwnerID: ownerID, FactType: factType,
		Age: event.Age, Cause: event.Cause, Address: eventAddress(event), HoldsRecordDetail: true}, true
}

// recordEvent returns the BIRT or DEAT (by eventType) the person record
// holds, or nil: the first that is neither negated nor bare and has a date or
// a place, or with none of those the first that is neither. Every other one
// that is neither is imported as a life event, so a later BIRT or DEAT does
// not replace the record's date (#1766). The exporter writes the record's
// first, so a record with a date or a place keeps its role through a round
// trip, even an undated one beside a dated birth or death life event (#1777);
// an undated, placeless one with only notes or TYPE beside a dated one does
// not.
func recordEvent(indi *gedcom.Individual, eventType gedcom.EventType) *gedcom.Event {
	var first *gedcom.Event
	for _, event := range indi.Events {
		if event.Type != eventType || event.IsNegative || bareBirth(event) || bareDeath(event) {
			continue
		}
		if hasDateOrPlace(event) {
			return event
		}
		if first == nil {
			first = event
		}
	}
	return first
}

// hasDateOrPlace reports whether event has a date or a place: a place name or
// half a coordinate pair, as the exporter writes a place (toGedcomPlace),
// even under a valueless PLAC (#1807). recordEvent and recordMarriage take
// the first such one as the record, as the exporter writes the record's
// first (#1777), and the bare predicates never count one as bare, so its
// coordinates are kept.
func hasDateOrPlace(event *gedcom.Event) bool {
	if importedDate(event.Date, event.ParsedDate) != "" || event.PlaceName() != "" {
		return true
	}
	c := event.PlaceDetail
	return c != nil && c.Coordinates != nil && (c.Coordinates.Latitude != "" || c.Coordinates.Longitude != "")
}

// recordMarriage returns the MARR the family record holds, or nil: the first
// non-negated one that has a date or a place, or with none of those the first
// that is not bare, or with every one bare the first. Every other non-negated
// MARR that is not bare is imported as a life event, so a later MARR does not
// replace the record's date, place, notes and TYPE (#1776). The exporter
// writes the record's first, then the life events, so a record with a date
// or a place keeps its role through a round trip, even an undated one beside
// a dated marriage life event (#1777); one with neither beside a dated
// marriage does not.
func recordMarriage(fam *gedcom.Family) *gedcom.Event {
	var first, firstBare *gedcom.Event
	for _, event := range fam.Events {
		if event.Type != gedcom.EventMarriage || event.IsNegative {
			continue
		}
		switch {
		case hasDateOrPlace(event):
			return event
		case !bareMarriage(event) && first == nil:
			first = event
		case firstBare == nil:
			firstBare = event
		}
	}
	if first != nil {
		return first
	}
	return firstBare
}

// bareMarriage reports whether event is a non-negated MARR with nothing the
// family record or a life event would keep, as in "1 MARR Y": no date,
// place, notes, TYPE, descriptor or address. It only says the couple
// married, which the record says for any MARR (recordMarriage).
func bareMarriage(event *gedcom.Event) bool {
	return event.Type == gedcom.EventMarriage && !event.IsNegative && !hasDateOrPlace(event) &&
		eventNotes(event) == "" && event.EventTypeDetail == "" &&
		event.Description == "" && eventAddress(event) == nil
}

// deathLifeEvents returns the individual's dateless, placeless death life
// events, so a person has one death through import and export (#1456): one
// event merges every bare death with the cause, age, address and descriptor
// of the DEAT the person record holds (recordEvent), which the record has
// no fields for (#1455, #1707). A bare death whose details conflict with the
// merged ones, or that has a descriptor of its own (a payload other than
// "Y"), is kept as an event of its own, so none is dropped.
// With a record death, the merged event is kept only if it holds a detail,
// and the record keeps the merged DEATs' citations; the event is marked
// HoldsRecordDetail, and the exporter writes the two back as one DEAT
// (mergeableDeathDetails) whatever the order of the events' IDs (#1721).
// The returned map gives the event each other bare death is kept in, for its
// citations.
func deathLifeEvents(indi *gedcom.Individual, personID uuid.UUID) ([]EventData, map[*gedcom.Event]uuid.UUID) {
	newDeath := func() EventData {
		return EventData{ID: uuid.New(), OwnerType: "person", OwnerID: personID, FactType: domain.FactPersonDeath}
	}
	ids := make(map[*gedcom.Event]uuid.UUID)
	merged := newDeath()
	held := recordEvent(indi, gedcom.EventDeath)
	if held != nil {
		merged.HoldsRecordDetail = true
		mergeDeathDetail(&merged, held)
		// The record has no field for a descriptor, as in "1 DEAT Drowned"
		// with a DATE (#1707).
		merged.Description = held.Description
	}
	mergedBare := false
	var separate []EventData
	for _, event := range indi.Events {
		if !bareDeath(event) {
			continue
		}
		if event.Description == "" && mergeDeathDetail(&merged, event) {
			mergedBare = true
			if held == nil {
				ids[event] = merged.ID
			}
			continue
		}
		own := newDeath()
		own.Description = event.Description
		mergeDeathDetail(&own, event)
		separate = append(separate, own)
		ids[event] = own.ID
	}
	// Without a record death the merged event is the death itself; with one,
	// it is kept only to hold detail the record cannot.
	hasDetail := merged.Cause != "" || merged.Age != "" || merged.Address != nil || merged.Description != ""
	keepMerged := held == nil && mergedBare || hasDetail
	if !keepMerged {
		return separate, ids
	}
	return append([]EventData{merged}, separate...), ids
}

// mergeDeathDetail adds the cause, age and address of a DEAT to
// a death life event, unless one of them conflicts with the event's, and
// reports whether it did.
func mergeDeathDetail(into *EventData, event *gedcom.Event) bool {
	addr := eventAddress(event)
	conflicts := func(a, b string) bool { return a != "" && b != "" && a != b }
	if conflicts(into.Cause, event.Cause) || conflicts(into.Age, event.Age) ||
		into.Address != nil && addr != nil && !into.Address.Equal(addr) {
		return false
	}
	into.Cause = cmp.Or(into.Cause, event.Cause)
	into.Age = cmp.Or(into.Age, event.Age)
	if into.Address == nil {
		into.Address = addr
	}
	return true
}

// extractEventsFromIndividual extracts all life events from an individual,
// and returns with them the ID each GEDCOM event is imported with, for its
// citations (#1294).
// Birth and Death are excluded as they are stored on Person directly,
// unless they are negated (NO BIRT / NO DEAT), which represent negative assertions
// and must be stored as LifeEvents, or are a bare death (see bareDeath), or
// a bare birth of a person with no record birth (see bareBirth), or are not
// the one the record holds (see recordEvent).
func extractEventsFromIndividual(indi *gedcom.Individual, personID uuid.UUID, result *ImportResult) ([]EventData, map[*gedcom.Event]uuid.UUID) {
	var events []EventData
	owner := "Individual " + indi.XRef
	deaths, ids := deathLifeEvents(indi, personID)
	recordBirth, recordDeath := recordEvent(indi, gedcom.EventBirth), recordEvent(indi, gedcom.EventDeath)

	for _, event := range indi.Events {
		var factType domain.FactType

		// Negated birth/death events (NO BIRT / NO DEAT) are stored as LifeEvents,
		// not on Person fields, because they represent "event did NOT occur".
		if event.IsNegative && (event.Type == gedcom.EventBirth || event.Type == gedcom.EventDeath) {
			switch event.Type {
			case gedcom.EventBirth:
				factType = domain.FactPersonBirth
			case gedcom.EventDeath:
				factType = domain.FactPersonDeath
			}
			eventData := EventData{
				ID:          uuid.New(),
				OwnerType:   "person",
				OwnerID:     personID,
				FactType:    factType,
				Date:        importedDate(event.Date, event.ParsedDate),
				Place:       event.PlaceName(),
				Description: event.Description,
				TypeDetail:  event.EventTypeDetail,
				Cause:       event.Cause,
				Age:         event.Age,
				IsNegated:   true,
				Notes:       eventNotes(event),
			}
			eventData.PlaceLat, eventData.PlaceLong = placeCoordinates(event.PlaceDetail, owner, string(event.Type), result)
			eventData.Address = eventAddress(event)
			events = append(events, eventData)
			ids[event] = eventData.ID
			continue
		}

		switch event.Type {
		case gedcom.EventDeath:
			// A non-negated death is held by the person record or kept on a
			// dateless death life event (deathLifeEvents), added at the first,
			// except another death the record could hold, which is kept as a
			// life event of its own.
			if event == recordDeath || bareDeath(event) {
				events = append(events, deaths...)
				deaths = nil
				continue
			}
			factType = domain.FactPersonDeath
		case gedcom.EventBirth:
			// A non-negated birth is stored on the Person entity, except
			// another birth the record could hold, or a bare birth, which
			// are kept as life events. A bare birth beside a record birth is
			// kept only for an age, cause or address; otherwise it adds
			// nothing and its citations go to the record
			// (extractCitationsFromIndividual). The record birth's own age,
			// cause and address are kept on a life event (recordDetailEvent).
			if event == recordBirth {
				if detail, ok := recordDetailEvent(event, "person", personID, domain.FactPersonBirth); ok {
					events = append(events, detail)
				}
				continue
			}
			if bareBirth(event) && recordBirth != nil && !eventDetail(event) {
				continue
			}
			factType = domain.FactPersonBirth
		default:
			// RESI is imported once, as a life event: unlike an attribute, it
			// keeps the residence's coordinates, address, notes and citations.
			factType = individualEventFactType(event.Type)
		}

		eventData := EventData{
			ID:          uuid.New(),
			OwnerType:   "person",
			OwnerID:     personID,
			FactType:    factType,
			Date:        importedDate(event.Date, event.ParsedDate),
			Place:       event.PlaceName(),
			Description: event.Description,
			TypeDetail:  event.EventTypeDetail,
			Cause:       event.Cause,
			Age:         event.Age,
			IsNegated:   event.IsNegative,
			Notes:       eventNotes(event),
		}
		eventData.PlaceLat, eventData.PlaceLong = placeCoordinates(event.PlaceDetail, owner, string(event.Type), result)
		eventData.Address = eventAddress(event)
		events = append(events, eventData)
		ids[event] = eventData.ID
	}

	return events, ids
}

// gedcomAddressLines returns the non-empty lines of an address's text: the
// lines of the ADDR payload (Full), then each ADR1-ADR3 value that is not
// already one of them. Since gedcom-go v3.6.0 Line1-Line3 hold only
// ADR1-ADR3; the payload, the only address text in GEDCOM 7.0, is in Full.
// 5.x exporters often write a one-line payload and the rest of the address
// only in ADR2/ADR3, so those values are kept too (#1291).
func gedcomAddressLines(addr *gedcom.Address) []string {
	candidates := []string{addr.Line1, addr.Line2, addr.Line3}
	if addr.Full != "" {
		candidates = append(strings.Split(addr.Full, "\n"), candidates...)
	}
	var lines []string
	seen := make(map[string]bool)
	for _, line := range candidates {
		key := strings.TrimSpace(line)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		lines = append(lines, line)
	}
	return lines
}

// convertGedcomAddress converts a gedcom.Address to a domain.Address. The
// address text's lines fill Line1-Line3; Line3 keeps any further lines, so
// the export, which joins the lines back into the ADDR payload, loses none.
func convertGedcomAddress(addr *gedcom.Address) *domain.Address {
	if addr == nil {
		return nil
	}
	lines := gedcomAddressLines(addr)
	if len(lines) > 3 {
		lines = append(lines[:2], strings.Join(lines[2:], "\n"))
	}
	lines = append(lines, "", "", "") // pad so Line1-Line3 can be indexed
	domainAddr := &domain.Address{
		Line1:      lines[0],
		Line2:      lines[1],
		Line3:      lines[2],
		City:       addr.City,
		State:      addr.State,
		PostalCode: addr.PostalCode,
		Country:    addr.Country,
	}
	if domainAddr.IsEmpty() {
		return nil
	}
	return domainAddr
}

// eventAddress returns the address of an event: its ADDR structure
// (convertGedcomAddress) with every one of its PHON, EMAIL, FAX and WWW
// values, in order (#1855, #1982). It returns nil when the event has none of
// them.
//
// TODO(#1982): gedcom-go drops an extension under ADDR, so it cannot be kept
// here: https://github.com/cacack/gedcom-go/issues/1102
func eventAddress(event *gedcom.Event) *domain.Address {
	addr := convertGedcomAddress(event.Address)
	if addr == nil {
		addr = &domain.Address{}
	}
	addr.SetContacts(event.Phone, event.Email, event.Fax, event.Website)
	if addr.IsEmpty() {
		return nil
	}
	return addr
}

// extractAttributesFromIndividual extracts all attributes from an individual,
// and returns with them the ID each GEDCOM attribute is imported with, for its
// citations (#1294).
func extractAttributesFromIndividual(indi *gedcom.Individual, personID uuid.UUID, result *ImportResult) ([]AttributeData, map[*gedcom.Attribute]uuid.UUID) {
	var attributes []AttributeData
	ids := make(map[*gedcom.Attribute]uuid.UUID)

	// RESI decodes into indi.Events and is imported as a life event
	// (extractEventsFromIndividual), not here, so it is stored once. The
	// attributes are read from indi.Attributes, which gedcom-go fills from the
	// level-1 attribute lines only, with their DATE and PLAC (#1275). The raw
	// indi.Tags would also yield nested lines such as OBJE.TITL or BAPM.RELI.
	// Their coordinates, TYPE and NOTEs (here) and SOURs
	// (extractCitationsFromIndividual) are kept as a life event's are (#1286).
	// An attribute that is not imported is warned about (#1287).
	for _, ga := range indi.Attributes {
		if ga == nil {
			continue
		}
		factType, ok := importedAttributeFactType(ga)
		if !ok {
			reason := "has no value"
			if _, known := personAttributeFactTypes[ga.Type]; !known {
				reason = "has no person fact type"
			}
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Individual %s: attribute %s %s, not imported", indi.XRef, ga.Type, reason))
			continue
		}

		attr := AttributeData{
			ID:         uuid.New(),
			PersonID:   personID,
			FactType:   factType,
			Value:      ga.Value,
			Date:       importedDate(ga.Date, ga.ParsedDate),
			Place:      ga.PlaceName(),
			TypeDetail: ga.TypeDetail,
			Notes:      storedNotes(ga.NoteXRefs, ga.InlineNotes),
			// Its extensions, kept as written (#1858).
			GedcomExtensions: extensionBlocks(ga.Tags, "", nil),
		}
		attr.PlaceLat, attr.PlaceLong = placeCoordinates(ga.PlaceDetail, "Individual "+indi.XRef, string(ga.Type), result)

		attributes = append(attributes, attr)
		ids[ga] = attr.ID
	}

	return attributes, ids
}

// personAttributeFactTypes maps each attribute tag imported as a person
// attribute to its fact type.
var personAttributeFactTypes = map[gedcom.AttributeType]domain.FactType{
	gedcom.AttributeOccupation:          domain.FactPersonOccupation,
	gedcom.AttributeEducation:           domain.FactPersonEducation,
	gedcom.AttributeReligion:            domain.FactPersonReligion,
	gedcom.AttributeTitle:               domain.FactPersonTitle,
	gedcom.AttributePhysicalDescription: domain.FactPersonPhysicalDescription,
	gedcom.AttributeNationality:         domain.FactPersonNationality,
	gedcom.AttributeCaste:               domain.FactPersonCaste,
	gedcom.AttributeProperty:            domain.FactPersonProperty,
	gedcom.AttributeSSN:                 domain.FactPersonSocialSecurityNumber,
	gedcom.AttributeIDNumber:            domain.FactPersonIdentificationNumber,
	gedcom.AttributeNumberOfChildren:    domain.FactPersonChildrenCount,
	gedcom.AttributeNumberOfMarriages:   domain.FactPersonMarriageCount,
	gedcom.AttributeFact:                domain.FactPersonGenericFact,
}

// importedAttributeFactType returns the fact type of an attribute the import
// keeps: one whose tag is in personAttributeFactTypes and that has a value or,
// as GEDCOM 7.0 allows, a substructure the import keeps (#1854).
func importedAttributeFactType(ga *gedcom.Attribute) (domain.FactType, bool) {
	if ga == nil || (ga.Value == "" && !hasImportedSubstructure(ga)) {
		return "", false
	}
	factType, ok := personAttributeFactTypes[ga.Type]
	return factType, ok
}

// hasImportedSubstructure reports whether an attribute holds something the
// import keeps of it besides its value: a TYPE, date, place, note, cited
// source or media link. One with only substructures the import does not keep
// would export as a bare tag, which GEDCOM does not allow (#1854).
func hasImportedSubstructure(ga *gedcom.Attribute) bool {
	return ga.TypeDetail != "" ||
		importedDate(ga.Date, ga.ParsedDate) != "" ||
		ga.PlaceName() != "" ||
		len(ga.NoteXRefs) > 0 || len(ga.InlineNotes) > 0 ||
		slices.ContainsFunc(ga.SourceCitations, func(c *gedcom.SourceCitation) bool { return c != nil && c.SourceXRef != "" }) ||
		len(importedMediaLinks(ga.Media)) > 0
}

// extractAssociationsFromIndividual extracts the ASSO structures of an
// individual: those on its record, and those under its events and imported
// attributes, each named by the fact it sits under as its citations are
// (#1981), with the citations under each ASSO. An ASSO under an event or
// attribute the import keeps no fact for is kept on the record.
// GEDCOM associations link individuals with specific roles like godparents, witnesses, etc.
func extractAssociationsFromIndividual(indi *gedcom.Individual, personID uuid.UUID, eventIDs map[*gedcom.Event]uuid.UUID, attributeIDs map[*gedcom.Attribute]uuid.UUID, positions mediaPositions, result *ImportResult) ([]AssociationData, []CitationData) {
	owner := AssociationData{PersonID: personID}
	where := "Individual " + indi.XRef
	associations, citations := extractAssociations(indi.Associations, owner, where, positions, result)
	for _, event := range indi.Events {
		fact := owner
		fact.FactType = individualEventFactType(event.Type)
		if fact.FactID = eventFactID(eventIDs, event, fact.FactType, personID); fact.FactID == nil {
			fact.FactType = ""
		}
		a, c := extractAssociations(event.Associations, fact, where, positions, result)
		associations, citations = append(associations, a...), append(citations, c...)
	}
	for _, ga := range indi.Attributes {
		fact := owner
		if factType, ok := importedAttributeFactType(ga); ok {
			if fact.FactID = factIDOf(attributeIDs, ga); fact.FactID != nil {
				fact.FactType = factType
			}
		}
		a, c := extractAssociations(ga.Associations, fact, where, positions, result)
		associations, citations = append(associations, a...), append(citations, c...)
	}
	return associations, citations
}

// extractAssociationsFromFamily extracts the ASSO structures of a family:
// those on its record (GEDCOM 7.0, #2330), and those under its events, the
// marriage on its record among them, each named by the event it sits under
// (#1981), with the citations under each ASSO. One under an event the import
// does not keep is not imported.
func extractAssociationsFromFamily(fam *gedcom.Family, familyID uuid.UUID, eventIDs map[*gedcom.Event]uuid.UUID, positions mediaPositions, result *ImportResult) ([]AssociationData, []CitationData) {
	owner := AssociationData{FamilyID: &familyID}
	where := "Family " + fam.XRef
	associations, citations := extractAssociations(fam.Associations, owner, where, positions, result)
	for _, event := range fam.Events {
		factType, ok := familyEventFactType(event.Type)
		if !ok {
			continue
		}
		factID := eventFactID(eventIDs, event, factType, familyID)
		if factID == nil {
			continue
		}
		fact := owner
		fact.FactType, fact.FactID = factType, factID
		a, c := extractAssociations(event.Associations, fact, where, positions, result)
		associations, citations = append(associations, a...), append(citations, c...)
	}
	return associations, citations
}

// associateOf returns the ID of the person an ASSO pointing at xref names:
// uuid.Nil for the null pointer, whose associate has no record (#2121). ok is
// false when xref names an individual the file lacks.
func associateOf(xref string, result *ImportResult) (id uuid.UUID, ok bool) {
	id, ok = result.PersonXrefToID[xref]
	return id, ok || xref == NullPointer
}

// extractAssociations extracts assocs as associations of owner, whose
// PersonID or FamilyID and FactType and FactID it copies, and the citations
// under them, each naming its association as its fact (#1981). where names
// the record in warnings.
func extractAssociations(assocs []*gedcom.Association, owner AssociationData, where string, positions mediaPositions, result *ImportResult) ([]AssociationData, []CitationData) {
	var associations []AssociationData
	var citations []CitationData

	for _, assoc := range assocs {
		// Skip if no associate reference
		if assoc.IndividualXRef == "" {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("%s: association without IndividualXRef, skipping", where))
			continue
		}

		// Look up the associate's UUID
		associateID, found := associateOf(assoc.IndividualXRef, result)
		if !found {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("%s: association references unknown individual %s, skipping", where, assoc.IndividualXRef))
			continue
		}

		// Map GEDCOM role to lowercase
		role := mapAssociationRole(assoc.Role)
		if role == "" {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("%s: association without role, using 'unknown'", where))
			role = "unknown"
		}

		associationData := owner
		associationData.ID = uuid.New()
		associationData.AssociateXref = assoc.IndividualXRef
		associationData.AssociateID = associateID
		associationData.Role = role
		associationData.Phrase = assoc.Phrase

		// Combine notes into a single string. Pointers are kept verbatim, as
		// v2's interleaved Notes slice did; v3 groups them ahead of the text.
		associationData.Notes = strings.Join(noteValues(assoc.NoteXRefs, assoc.InlineNotes), associationNoteJoin)

		associations = append(associations, associationData)
		citations = append(citations, associationCitations(assoc, associationData, positions)...)
	}

	return associations, citations
}

// associationCitations returns the citations under an ASSO, each naming the
// association a as its fact (#1981): a person_association or
// family_association of a's owner, with the association's ID as fact_id.
func associationCitations(assoc *gedcom.Association, a AssociationData, positions mediaPositions) []CitationData {
	factType, ownerID := domain.FactPersonAssociation, a.PersonID
	if a.FamilyID != nil {
		factType, ownerID = domain.FactFamilyAssociation, *a.FamilyID
	}
	return citationsOf(assoc.SourceCitations, factType, ownerID, &a.ID, positions)
}

// citationsOf converts the citations under one structure, each citing the
// factType of ownerID that factID names. It leaves out those that point to no
// source record, and records in positions the OBJE links under the others. A
// new caller also needs its structure named in keptCitations, or the import
// warns that citations it kept were dropped.
func citationsOf(srcCits []*gedcom.SourceCitation, factType domain.FactType, ownerID uuid.UUID, factID *uuid.UUID, positions mediaPositions) []CitationData {
	var citations []CitationData
	for _, srcCit := range srcCits {
		if srcCit.SourceXRef == "" {
			continue
		}
		citation := CitationData{
			ID:          uuid.New(),
			SourceXref:  srcCit.SourceXRef,
			FactType:    string(factType),
			FactOwnerID: ownerID,
			FactID:      factID,
			Page:        srcCit.Page,
			Quality:     mapGedcomQualityToGPS(srcCit.Quality),
		}
		setCitationDetail(&citation, srcCit)
		citation.Restriction = extensionRestriction(srcCit.Tags)
		setAncestryAPID(&citation, srcCit.AncestryAPID)
		positions.placeCitation(srcCit, citation)
		citations = append(citations, citation)
	}
	return citations
}

// mapAssociationRole converts GEDCOM RELA values to lowercase role names.
// GODP -> godparent, WITN -> witness, custom values -> lowercase.
func mapAssociationRole(gedcomRole string) string {
	switch strings.ToUpper(gedcomRole) {
	case "GODP":
		return domain.RoleGodparent
	case "WITN":
		return domain.RoleWitness
	default:
		// Custom role: lowercase and trim
		return strings.ToLower(strings.TrimSpace(gedcomRole))
	}
}

// extractEventsFromFamily extracts all life events from a family, and returns
// with them the ID each GEDCOM event is imported with, for its citations
// (#1294).
// The marriage the record holds (recordMarriage) is excluded as it is stored
// on Family directly, but for its age, cause and address (recordDetailEvent),
// as is a bare marriage beside it (see bareMarriage), whose citations go to
// the record. A negated marriage (NO MARR), which
// represents a negative assertion, and every other marriage are stored as
// LifeEvents.
func extractEventsFromFamily(fam *gedcom.Family, familyID uuid.UUID, result *ImportResult) ([]EventData, map[*gedcom.Event]uuid.UUID) {
	var events []EventData
	ids := make(map[*gedcom.Event]uuid.UUID)
	owner := "Family " + fam.XRef
	marriage := recordMarriage(fam)

	for _, event := range fam.Events {
		// Negated marriage events (NO MARR) are stored as LifeEvents,
		// not on Family fields, because they represent "event did NOT occur".
		if event.IsNegative && event.Type == gedcom.EventMarriage {
			eventData := EventData{
				ID:          uuid.New(),
				OwnerType:   "family",
				OwnerID:     familyID,
				FactType:    domain.FactFamilyMarriage,
				Date:        importedDate(event.Date, event.ParsedDate),
				Place:       event.PlaceName(),
				Description: event.Description,
				TypeDetail:  event.EventTypeDetail,
				IsNegated:   true,
				Notes:       eventNotes(event),
			}
			eventData.PlaceLat, eventData.PlaceLong = placeCoordinates(event.PlaceDetail, owner, string(event.Type), result)
			eventData.Address = eventAddress(event)
			events = append(events, eventData)
			ids[event] = eventData.ID
			continue
		}

		if event == marriage {
			if detail, ok := recordDetailEvent(event, "family", familyID, domain.FactFamilyMarriage); ok {
				events = append(events, detail)
			}
			continue
		}
		if bareMarriage(event) {
			continue
		}
		factType, ok := familyEventFactType(event.Type)
		if !ok {
			// Skip unrecognized family event types
			continue
		}

		eventData := EventData{
			ID:          uuid.New(),
			OwnerType:   "family",
			OwnerID:     familyID,
			FactType:    factType,
			Date:        importedDate(event.Date, event.ParsedDate),
			Place:       event.PlaceName(),
			Description: event.Description,
			TypeDetail:  event.EventTypeDetail,
			IsNegated:   event.IsNegative,
			Notes:       eventNotes(event),
		}
		eventData.PlaceLat, eventData.PlaceLong = placeCoordinates(event.PlaceDetail, owner, string(event.Type), result)
		eventData.Address = eventAddress(event)
		events = append(events, eventData)
		ids[event] = eventData.ID
	}

	return events, ids
}

// familyEventFactTypes maps each family event tag gedcom-go decodes to its
// fact type. The exporter writes the "Y" occurrence
// flag for every tag here but RESI and EVEN (occurrenceFlagFactTypes), so a
// tag whose value is not that flag must be excluded there too.
var familyEventFactTypes = map[gedcom.EventType]domain.FactType{
	gedcom.EventMarriage:           domain.FactFamilyMarriage,
	gedcom.EventDivorce:            domain.FactFamilyDivorce,
	gedcom.EventMarriageBann:       domain.FactFamilyMarriageBann,
	gedcom.EventMarriageContract:   domain.FactFamilyMarriageContract,
	gedcom.EventMarriageLicense:    domain.FactFamilyMarriageLicense,
	gedcom.EventMarriageSettlement: domain.FactFamilyMarriageSettlement,
	gedcom.EventAnnulment:          domain.FactFamilyAnnulment,
	gedcom.EventEngagement:         domain.FactFamilyEngagement,
	gedcom.EventDivorceFiling:      domain.FactFamilyDivorceFiling,
	gedcom.EventCensus:             domain.FactFamilyCensus,
	gedcom.EventResidence:          domain.FactFamilyResidence,
	gedcom.EventGeneric:            domain.FactFamilyGenericEvent,
}

// familyEventFactType maps a family event type to its fact type; ok is false
// for a type the importer does not keep.
func familyEventFactType(eventType gedcom.EventType) (factType domain.FactType, ok bool) {
	factType, ok = familyEventFactTypes[eventType]
	return factType, ok
}

// mapNameType converts a GEDCOM name TYPE value and its PHRASE to a domain
// NameType and type phrase. OTHER with the PHRASE "religious" is the 7.0 form
// the exporter writes for a religious name, so it reads back as one (#1983).
func mapNameType(gedcomType, phrase string) (domain.NameType, string) {
	switch strings.ToLower(gedcomType) {
	case "birth":
		return domain.NameTypeBirth, phrase
	case "married", "marriage":
		return domain.NameTypeMarried, phrase
	case "aka", "alias":
		return domain.NameTypeAKA, phrase
	case "immigrant", "immigration":
		return domain.NameTypeImmigrant, phrase
	case "religious":
		return domain.NameTypeReligious, phrase
	case "professional", "stage":
		return domain.NameTypeProfessional, phrase
	case "maiden":
		return domain.NameTypeMaiden, phrase
	case "other":
		if strings.EqualFold(phrase, religiousNamePhrase) {
			return domain.NameTypeReligious, ""
		}
		return domain.NameTypeOther, phrase
	default:
		// Return empty for unknown types (valid per NameType.IsValid)
		return "", ""
	}
}

// extractLDSOrdinancesFromIndividual extracts LDS ordinance records from an individual.
// Individual ordinances: BAPL (Baptism), CONL (Confirmation), ENDL (Endowment), SLGC (Sealing to Parents)
// An SLGC's FAMC is resolved through result.FamilyXrefToID; one naming no
// family in the file, or a FAMC under another ordinance, is dropped with a
// warning (#1857).
func extractLDSOrdinancesFromIndividual(indi *gedcom.Individual, personID uuid.UUID, result *ImportResult) []LDSOrdinanceData {
	var ordinances []LDSOrdinanceData

	for _, ord := range indi.LDSOrdinances {
		// Map gedcom ordinance type to domain type
		var ordType domain.LDSOrdinanceType
		switch ord.Type {
		case gedcom.LDSBaptism:
			ordType = domain.LDSBaptism
		case gedcom.LDSConfirmation:
			ordType = domain.LDSConfirmation
		case gedcom.LDSEndowment:
			ordType = domain.LDSEndowment
		case gedcom.LDSSealingChild:
			ordType = domain.LDSSealingChild
		default:
			// Skip unknown ordinance types
			continue
		}

		var parentFamilyID *uuid.UUID
		if ord.FamilyXRef != "" {
			id, ok := result.FamilyXrefToID[ord.FamilyXRef]
			switch {
			case ordType != domain.LDSSealingChild:
				result.Warnings = append(result.Warnings,
					fmt.Sprintf("Individual %s: FAMC %s under %s not imported: only a sealing to parents (SLGC) names a family", indi.XRef, ord.FamilyXRef, ord.Type))
			case !ok:
				result.Warnings = append(result.Warnings,
					fmt.Sprintf("Individual %s: SLGC family %s not found", indi.XRef, ord.FamilyXRef))
			default:
				parentFamilyID = &id
			}
		}

		data := LDSOrdinanceData{
			ID:             uuid.New(),
			Type:           ordType,
			PersonID:       &personID,
			ParentFamilyID: parentFamilyID,
			Date:           importedDate(ord.Date, ord.ParsedDate),
			Place:          ord.Place,
			Temple:         ord.Temple,
			Status:         ord.Status,
			StatusDate:     ord.StatusDate,
			StatusTime:     ord.StatusTime,
			Notes:          ldsOrdinanceNotes(ord),
		}
		data.PlaceLat, data.PlaceLong = ldsPlaceCoordinates(ord, "Individual "+indi.XRef, result)
		ordinances = append(ordinances, data)
	}

	return ordinances
}

// ldsOrdinanceNotes joins an ordinance's NOTE values like eventNotes: its
// NOTE pointers, kept verbatim, then its inline text (#1982).
func ldsOrdinanceNotes(ord *gedcom.LDSOrdinance) string {
	return storedNotes(ord.NoteXRefs, ord.InlineNotes)
}

// extractLDSOrdinancesFromFamily extracts LDS ordinance records from a family.
// Family ordinance: SLGS (Sealing to Spouse)
func extractLDSOrdinancesFromFamily(fam *gedcom.Family, familyID uuid.UUID, result *ImportResult) []LDSOrdinanceData {
	var ordinances []LDSOrdinanceData

	// Extract SLGS (Sealing to Spouse) from family's LDS ordinances
	for _, ord := range fam.LDSOrdinances {
		if ord.Type == gedcom.LDSSealingSpouse {
			data := LDSOrdinanceData{
				ID:         uuid.New(),
				Type:       domain.LDSSealingSpouse,
				FamilyID:   &familyID,
				Date:       importedDate(ord.Date, ord.ParsedDate),
				Place:      ord.Place,
				Temple:     ord.Temple,
				Status:     ord.Status,
				StatusDate: ord.StatusDate,
				StatusTime: ord.StatusTime,
				Notes:      ldsOrdinanceNotes(ord),
			}
			data.PlaceLat, data.PlaceLong = ldsPlaceCoordinates(ord, "Family "+fam.XRef, result)
			ordinances = append(ordinances, data)
		}
	}

	return ordinances
}

// mergeSharedMediaXrefs returns media with one OBJE record per xref: a link
// names its record by xref alone, so the links to records sharing one all go to
// one item (#1902).
func mergeSharedMediaXrefs(media []*gedcom.MediaObject, result *ImportResult) []*gedcom.MediaObject {
	var groups [][]*gedcom.MediaObject // the records of each xref, in file order
	index := make(map[string]int)      // each xref's place in groups
	for _, m := range media {
		if i, shared := index[m.XRef]; shared && m.XRef != "" {
			groups[i] = append(groups[i], m)
			continue
		}
		index[m.XRef] = len(groups)
		groups = append(groups, []*gedcom.MediaObject{m})
	}
	merged := make([]*gedcom.MediaObject, len(groups))
	for i, group := range groups {
		merged[i] = group[0]
		if len(group) > 1 {
			merged[i] = mergeMediaRecords(group, result)
		}
	}
	return merged
}

// mergeMediaRecords returns the record to import for the OBJE records of one
// xref: the first that names a file, or the first when none does. It is private
// when any of them is, as a link may have meant the private one. A warning
// names the xref and the files of the other records.
func mergeMediaRecords(records []*gedcom.MediaObject, result *ImportResult) *gedcom.MediaObject {
	kept, which := records[0], "the first"
	if i := slices.IndexFunc(records, namesFile); i > 0 {
		kept, which = records[i], "the first with a file"
	}

	seen := make(map[string]bool)
	for _, f := range kept.Files {
		seen[f.FileRef] = true
	}
	var lost []string
	for _, m := range records {
		for _, f := range m.Files {
			if f.FileRef != "" && !seen[f.FileRef] {
				seen[f.FileRef] = true
				lost = append(lost, f.FileRef)
			}
		}
	}
	warning := fmt.Sprintf("%d media records share the xref %s; only %s is used, with the links to all of them", len(records), kept.XRef, which)
	if len(lost) > 0 {
		var names []string
		for _, path := range lost[:min(len(lost), sharedMediaLostFiles)] {
			names = append(names, strconv.Quote(CutText(path)))
		}
		warning += "; not imported: " + strings.Join(names, ", ")
		if more := len(lost) - len(names); more > 0 {
			warning += fmt.Sprintf(" and %d more", more)
		}
	}
	result.Warnings = append(result.Warnings, warning)

	if !slices.ContainsFunc(records, func(m *gedcom.MediaObject) bool {
		return domain.Restriction(mediaRestriction(m)).IsPrivate()
	}) {
		return kept
	}
	private := *kept
	private.Restriction = string(domain.Restriction(mediaRestriction(kept)).WithPrivate(true))
	return &private
}

// sharedMediaLostFiles caps the files one shared xref warning names.
const sharedMediaLostFiles = 5

// namesFile reports whether an OBJE record names a file.
func namesFile(media *gedcom.MediaObject) bool {
	return slices.ContainsFunc(media.Files, func(f *gedcom.MediaFile) bool { return f.FileRef != "" })
}

// mediaRestriction returns the restriction notice of an OBJE record: its RESN,
// or its _RESN in 5.5.x (extensionRestriction).
func mediaRestriction(media *gedcom.MediaObject) string {
	if media.Restriction != "" {
		return media.Restriction
	}
	return extensionRestriction(media.Tags)
}

// parseMediaObject converts a GEDCOM media object (OBJE) record to MediaData.
// Note: This parses top-level OBJE records; mediaLinks finds the records that
// link to them. A record with no FILE is still imported, as a document, with
// a warning (#1585).
func parseMediaObject(media *gedcom.MediaObject, noteTexts map[string]NoteData, result *ImportResult) MediaData {
	mediaData := parseMediaFiles(media.Files)
	if len(media.Files) == 0 {
		mediaData.MediaType = mapGedcomMediaType("")
		result.Warnings = append(result.Warnings,
			fmt.Sprintf("Media %s has no FILE; imported as a document with no file", media.XRef))
	}
	mediaData.GedcomXref = media.XRef
	mediaData.Description = mediaNotes("Media "+media.XRef, mediaNotePointers(media), media.InlineNotes, noteTexts, result)
	mediaData.Restriction = mediaRestriction(media)
	applyRecordLevelTitleAndForm(&mediaData, media.Tags)
	if oid := levelOneTagValue(media.Tags, ancestryOIDTag); oid != "" {
		mediaData.ExternalIDs = []domain.ExternalIdentifier{{Value: oid, Type: domain.AncestryOIDType}}
	}
	mediaData.Date = levelOneTagValue(media.Tags, "DATE")
	warnEmptyMediaForms("Media "+media.XRef, mediaData.Files, result)
	return mediaData
}

// warnEmptyMediaForms warns, for where, of each file or translation in files
// with an empty FORM, naming the value export writes in its place (mediaForm,
// #1974).
func warnEmptyMediaForms(where string, files []domain.MediaFile, result *ImportResult) {
	warn := func(path, form string) {
		if form == "" {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("%s FILE %q has an empty FORM; it will be exported as FORM %s", where, path, mediaForm(path, form)))
		}
	}
	for _, f := range files {
		warn(f.Path, f.Format)
		for _, t := range f.Translations {
			warn(t.Path, t.Format)
		}
	}
}

// mediaNotePointers returns the shared notes an OBJE record points to, NOTE
// pointers then SNOTE ones.
func mediaNotePointers(media *gedcom.MediaObject) []string {
	return append(slices.Clone(media.NoteXRefs), media.SharedNoteXRefs...)
}

// applyRecordLevelTitleAndForm fills the title and format an OBJE record gives
// at level 1 in the GEDCOM 5.5 layout, which gedcom-go keeps only as raw tags
// (#1755). A TITL or FORM under the first FILE takes precedence.
func applyRecordLevelTitleAndForm(mediaData *MediaData, tags []*gedcom.Tag) {
	if mediaData.Title == "" {
		mediaData.Title = levelOneTagValue(tags, "TITL")
	}
	if mediaData.Format != "" {
		return
	}
	form := levelOneTagValue(tags, "FORM")
	mediaData.Format = form
	mediaData.MimeType = form
	if len(mediaData.Files) > 0 {
		mediaData.Files[0].Format = form
	}
}

// ancestryOIDTag is the extension under which Ancestry gives a media record its
// own ID for the item (#1569).
const ancestryOIDTag = "_OID"

// declaredNumber returns the first level-1 tag named name as a whole number of
// at most bits bits, or 0 when there is none or it is not a positive one.
func declaredNumber(tags []*gedcom.Tag, name string, bits int) int64 {
	n, err := strconv.ParseInt(levelOneTagValue(tags, name), 10, bits)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// levelOneTagValue returns the trimmed value of the first level-1 tag named
// name, or "" if there is none.
func levelOneTagValue(tags []*gedcom.Tag, name string) string {
	for _, tag := range tags {
		if tag.Level == 1 && tag.Tag == name {
			return strings.TrimSpace(tag.Value)
		}
	}
	return ""
}

// parseInlineMedia converts an inline OBJE link (no pointer) to MediaData
// owned by owner: the link's title, else its first file's, else none (#1975).
// The link's notes and crop are owner's (linkOwner); where names the linking
// record in a warning.
func parseInlineMedia(link *gedcom.MediaLink, owner MediaOwner, where string, result *ImportResult) MediaData {
	mediaData := parseMediaFiles(link.Files)
	mediaData.Owners = []MediaOwner{owner}
	if link.Title != "" {
		mediaData.Title = link.Title
	}
	warnEmptyMediaForms(where, mediaData.Files, result)
	return mediaData
}

// parseMediaFiles converts the files of an OBJE record or inline link to a new
// MediaData; the first file fills the single-file fields and the title.
func parseMediaFiles(files []*gedcom.MediaFile) MediaData {
	mediaData := MediaData{ID: uuid.New()}
	for i, file := range files {
		domainFile := domain.MediaFile{
			Path:        file.FileRef,
			Format:      file.Form,
			MediaType:   file.MediaType,
			MediaPhrase: file.MediaPhrase,
			Title:       file.Title,
			// 54 bits is the largest size JSON readers keep exact.
			DeclaredSize:   declaredNumber(file.FormTags, "_SIZE", 54),
			DeclaredWidth:  int(declaredNumber(file.FormTags, "_WDTH", 32)),
			DeclaredHeight: int(declaredNumber(file.FormTags, "_HGHT", 32)),
		}

		// Parse translations for this file
		for _, trans := range file.Translations {
			domainFile.Translations = append(domainFile.Translations, domain.MediaTranslation{
				Path:   trans.FileRef,
				Format: trans.Form,
			})
		}

		mediaData.Files = append(mediaData.Files, domainFile)

		// First file's data is used for legacy single-file fields
		if i == 0 {
			mediaData.FileRef = file.FileRef
			mediaData.MimeType = file.Form
			mediaData.Format = file.Form
			mediaData.Title = file.Title
			// Map GEDCOM media type (MEDI) to domain MediaType
			mediaData.MediaType = mapGedcomMediaType(file.MediaType)
		}
	}
	return mediaData
}

// mediaLinkUse is one pointer link to an OBJE record: the record it sits in
// (owner, naming the record and the link's position) and where, naming that
// record in a warning.
type mediaLinkUse struct {
	owner MediaOwner
	link  *gedcom.MediaLink
	where string
}

// mediaLinks follows every OBJE link in the person, family and source records:
// at record level and under their names, events, attributes, associations and
// citations. It returns, per OBJE xref, every link to it in file order, a
// record's numbered links first (importedMediaLinks; mediaOwnersAndTags makes
// them owners and tags), and an item for each inline link that names a file,
// owned by the record that contains it. Each link carries its position in
// positions (#1753, #1973), so the extractCitationsFrom* and
// extractNameCitations calls that fill positions must run first.
func mediaLinks(doc *gedcom.Document, positions mediaPositions, noteTexts map[string]NoteData, result *ImportResult) (map[string][]mediaLinkUse, []MediaData) {
	uses := make(map[string][]mediaLinkUse)
	var inline []MediaData
	add := func(links []*gedcom.MediaLink, owner MediaOwner, where string) {
		for _, link := range importedMediaLinks(links) {
			owner.Position = positions[link]
			if xref := link.MediaXRef; xref != "" {
				uses[xref] = append(uses[xref], mediaLinkUse{owner: owner, link: link, where: where})
			} else {
				inline = append(inline, parseInlineMedia(link, linkOwner(owner, link, nil, noteTexts, where, result), where, result))
			}
		}
	}
	for _, indi := range doc.Individuals() {
		add(individualMediaLinks(indi), MediaOwner{EntityType: "person", EntityID: result.PersonXrefToID[indi.XRef]}, "Individual "+indi.XRef)
	}
	for _, fam := range doc.Families() {
		add(familyMediaLinks(fam), MediaOwner{EntityType: "family", EntityID: result.FamilyXrefToID[fam.XRef]}, "Family "+fam.XRef)
	}
	for _, src := range doc.Sources() {
		add(src.Media, MediaOwner{EntityType: "source", EntityID: result.SourceXrefToID[src.XRef]}, "Source "+src.XRef)
	}
	return uses, inline
}

// mediaOwnersAndTags turns the links to one OBJE record, in file order, into
// the owners of its items and the people tagged in it (ADR-015 §3). When the
// record may be an image (mayBeImage) and is linked more than once, each link
// from a person with a CROP is a tag, except a lone linking record's first link; the other links
// make the owners, and when there are none, the first tag's person also owns
// the item, with no crop. Otherwise every link makes an owner. An owner is
// each linking record once: its first link gives the item its title, notes
// and crop (linkOwner, #1584), and each link a place (#1973). recordNotes are
// the record's own note pointers (#1774).
func mediaOwnersAndTags(uses []mediaLinkUse, image bool, recordNotes []string, noteTexts map[string]NoteData, result *ImportResult) ([]MediaOwner, []MediaTagData) {
	var tags []MediaTagData
	rest := uses
	if image && len(uses) > 1 {
		// A record that is the only one linking the image makes its item
		// from its first link, crop and all, as before tags (#2025).
		oneRecord := !slices.ContainsFunc(uses, func(use mediaLinkUse) bool { return use.owner.EntityID != uses[0].owner.EntityID })
		rest = nil
		for i, use := range uses {
			if use.owner.EntityType == "person" && use.link.Crop != nil && (i > 0 || !oneRecord) {
				tags = append(tags, cropTag(use.owner.EntityID, use.link.Crop))
			} else {
				rest = append(rest, use)
			}
		}
		if len(rest) == 0 {
			owner := linkOwner(uses[0].owner, uses[0].link, recordNotes, noteTexts, uses[0].where, result)
			owner.CropLeft, owner.CropTop, owner.CropWidth, owner.CropHeight = nil, nil, nil, nil
			return []MediaOwner{owner}, tags
		}
	}
	var owners []MediaOwner
	index := make(map[uuid.UUID]int) // each owner's entry in owners
	for _, use := range rest {
		if i, ok := index[use.owner.EntityID]; ok {
			owners[i].addPosition(use.owner.Position)
			owners[i].ProfilePhoto = owners[i].ProfilePhoto || marksProfilePhoto(use.owner, use.link)
			continue
		}
		index[use.owner.EntityID] = len(owners)
		owners = append(owners, linkOwner(use.owner, use.link, recordNotes, noteTexts, use.where, result))
	}
	return owners, tags
}

// cropTag is the tag of person a link's CROP gives: an absent WIDTH or
// HEIGHT, decoded as 0, runs the box to the image's edge.
func cropTag(person uuid.UUID, crop *gedcom.CropRegion) MediaTagData {
	tag := MediaTagData{PersonID: person, Left: crop.Left, Top: crop.Top}
	if crop.Width != 0 {
		tag.Width = new(crop.Width)
	}
	if crop.Height != 0 {
		tag.Height = new(crop.Height)
	}
	return tag
}

// isImage reports whether the record's media is an image (domain.IsImage),
// by its first file's FORM or path.
func (m MediaData) isImage() bool {
	return domain.IsImage(m.MimeType, m.FileRef)
}

// mayBeImage reports whether the record's media may be an image
// (domain.MayBeImage), by its first file's FORM or path: a FORM may be
// anything, such as photo (#2300).
func (m MediaData) mayBeImage() bool {
	return domain.MayBeImage(m.MimeType, m.FileRef)
}

// addPosition adds pos to o's positions, unless o has it already: two links
// in one place are written back as one.
func (o *MediaOwner) addPosition(pos MediaPosition) {
	if !slices.ContainsFunc(append([]MediaPosition{o.Position}, o.MorePositions...), pos.Equal) {
		o.MorePositions = append(o.MorePositions, pos)
	}
}

// importedMediaLinks returns the links of one record that the import keeps:
// each pointer link, the first to an OBJE record giving its item and the
// others its places (#1973), and each inline link that names a file (#1479).
// Links an export numbered (linkOrder) come first, in that order; the others
// stay in the order read.
func importedMediaLinks(links []*gedcom.MediaLink) []*gedcom.MediaLink {
	kept := slices.DeleteFunc(slices.Clone(links), func(link *gedcom.MediaLink) bool {
		return link == nil || (link.MediaXRef == "" && !slices.ContainsFunc(link.Files, hasFileRef))
	})
	slices.SortStableFunc(kept, func(a, b *gedcom.MediaLink) int { return cmp.Compare(linkOrder(a), linkOrder(b)) })
	return kept
}

// linkOrderTag is the extension under an OBJE link that gives its number
// among its record's links to that OBJE record, from 1. An export writes it
// where the order of an item's places is not the order its links are read in
// (placedMedia.numberLinks, #2032).
const linkOrderTag = "_LINK_ORDER"

// linkOrder is the number linkOrderTag gives link, or math.MaxUint64, after
// any number it accepts, when it gives none.
func linkOrder(link *gedcom.MediaLink) uint64 {
	for _, t := range link.Tags {
		if t != nil && t.Level == 1 && t.Tag == linkOrderTag {
			if n, err := strconv.ParseUint(strings.TrimSpace(t.Value), 10, 63); err == nil && n > 0 {
				return n
			}
		}
	}
	return math.MaxUint64
}

// itemMediaLinks returns the links of importedMediaLinks whose title, notes
// and crop an item takes (linkOwner): the first pointer link to each OBJE
// record, and each inline link.
func itemMediaLinks(links []*gedcom.MediaLink) []*gedcom.MediaLink {
	var kept []*gedcom.MediaLink
	for _, link := range importedMediaLinks(links) {
		if link.MediaXRef == "" || !slices.ContainsFunc(kept, func(k *gedcom.MediaLink) bool { return k.MediaXRef == link.MediaXRef }) {
			kept = append(kept, link)
		}
	}
	return kept
}

// recordMediaLinks returns the OBJE links mediaLinks follows in rec: those of
// a person, family or source record, none for another record type.
func recordMediaLinks(rec *gedcom.Record) []*gedcom.MediaLink {
	if indi, ok := rec.GetIndividual(); ok {
		return individualMediaLinks(indi)
	}
	if fam, ok := rec.GetFamily(); ok {
		return familyMediaLinks(fam)
	}
	if src, ok := rec.GetSource(); ok {
		return src.Media
	}
	return nil
}

// mediaNotes joins the notes of an OBJE record or link with mediaTextJoin: the
// text of each shared note it points to, then its inline text (#1756). A
// media description is plain text, so a pointer is replaced by its note's
// text. A pointer to no note record in the file, or to a private note (whose
// text would lose its restriction in the description), is left out with a
// warning naming where it is. A note pointed to twice is given once, and an
// HTML note's text without its markup (htmlToText) (#1774).
func mediaNotes(where string, pointers, inline []string, noteTexts map[string]NoteData, result *ImportResult) string {
	var notes []string
	for i, ptr := range pointers {
		note, ok := noteTexts[ptr]
		switch {
		case slices.Contains(pointers[:i], ptr):
		case !ok:
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("%s: OBJE note %s points to no note record; not imported", where, ptr))
		case domain.Restriction(note.Restriction).IsPrivate():
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("%s: OBJE note %s is private; its text is left out of the media description", where, ptr))
		case isHTMLNote(note):
			notes = append(notes, htmlToText(note.Text))
		default:
			notes = append(notes, note.Text)
		}
	}
	return joinNonEmpty(mediaTextJoin, append(notes, inline...)...)
}

// OwnerText returns the title and description of owner's item: the link's
// title in place of the record's, and the record's notes followed by the
// link's. A title over domain.MaxMediaTitleLength characters is shortened to
// fit, ending in "…", and kept whole as the description's first paragraph;
// shortened reports this (#1761).
func (m MediaData) OwnerText(owner MediaOwner) (title, description string, shortened bool) {
	title = m.Title
	if owner.Title != "" {
		title = owner.Title
	}
	description = joinNonEmpty(mediaTextJoin, m.Description, owner.NoteText)
	if runes := []rune(title); len(runes) > domain.MaxMediaTitleLength {
		description = joinNonEmpty(mediaTextJoin, title, description)
		title = string(runes[:domain.MaxMediaTitleLength-1]) + "…"
		shortened = true
	}
	return title, description, shortened
}

// linkOwner returns owner with the title, notes (mediaNotes) and crop of its
// link; where names the linking record in a warning. A shared note the linked
// OBJE record also points to (recordNotes) is left to the record's
// description, so the item gives its text once (#1774).
func linkOwner(owner MediaOwner, link *gedcom.MediaLink, recordNotes []string, noteTexts map[string]NoteData, where string, result *ImportResult) MediaOwner {
	owner.Title = link.Title
	owner.ProfilePhoto = marksProfilePhoto(owner, link)
	pointers := slices.DeleteFunc(slices.Clone(link.NoteXRefs), func(ptr string) bool { return slices.Contains(recordNotes, ptr) })
	owner.NoteText = mediaNotes(where, pointers, link.InlineNotes, noteTexts, result)
	// TODO(#1976): keep the extension tags under CROP once gedcom-go decodes
	// them: https://github.com/cacack/gedcom-go/issues/1100
	if c := link.Crop; c != nil {
		owner.CropLeft, owner.CropTop = new(c.Left), new(c.Top)
		if c.Width != 0 {
			owner.CropWidth = new(c.Width)
		}
		if c.Height != 0 {
			owner.CropHeight = new(c.Height)
		}
	}
	return owner
}

// profilePhotoTag is the extension under a person's OBJE link that marks the
// linked image their primary photo (Ancestry, RootsMagic and others, #1871).
const profilePhotoTag = "_PRIM"

// marksProfilePhoto reports whether link, from owner, marks its media the
// owner's profile photo: a person's link with _PRIM Y.
func marksProfilePhoto(owner MediaOwner, link *gedcom.MediaLink) bool {
	if owner.EntityType != "person" {
		return false
	}
	return slices.ContainsFunc(link.Tags, func(t *gedcom.Tag) bool {
		return t != nil && t.Level == 1 && t.Tag == profilePhotoTag && strings.EqualFold(strings.TrimSpace(t.Value), "Y")
	})
}

// keepOneProfilePhoto leaves each person at most one profile photo among
// items (#1871): the first image their links mark, OBJE records in file
// order before inline links, or with none the first item that may be one
// (#2300). A mark on any other item is dropped, as only an image can be one.
func keepOneProfilePhoto(items []MediaData) {
	chosen := make(map[uuid.UUID]*MediaOwner) // each person's owner entry on the photo kept
	for _, eligible := range []func(MediaData) bool{MediaData.isImage, MediaData.mayBeImage} {
		for i := range items {
			for j := range items[i].Owners {
				owner := &items[i].Owners[j]
				if owner.ProfilePhoto && chosen[owner.EntityID] == nil && eligible(items[i]) {
					chosen[owner.EntityID] = owner
				}
			}
		}
	}
	for i := range items {
		for j := range items[i].Owners {
			owner := &items[i].Owners[j]
			owner.ProfilePhoto = chosen[owner.EntityID] == owner
		}
	}
}

// hasFileRef reports whether file names a file. A 5.5 inline OBJE with FORM
// but no FILE (e.g. an embedded BLOB) decodes to a file with an empty FileRef.
func hasFileRef(file *gedcom.MediaFile) bool {
	return file != nil && file.FileRef != ""
}

// individualMediaLinks returns the OBJE links anywhere in a person record,
// record-level ones first.
func individualMediaLinks(indi *gedcom.Individual) []*gedcom.MediaLink {
	links := slices.Clone(indi.Media)
	links = append(links, citationMediaLinks(indi.SourceCitations)...)
	for _, name := range indi.Names {
		if name != nil {
			links = append(links, citationMediaLinks(name.SourceCitations)...)
		}
	}
	links = append(links, associationMediaLinks(indi.Associations)...)
	for _, ev := range indi.Events {
		links = append(links, eventMediaLinks(ev)...)
	}
	for _, attr := range indi.Attributes {
		links = append(links, attributeMediaLinks(attr)...)
	}
	return links
}

// familyMediaLinks returns the OBJE links anywhere in a family record,
// record-level ones first.
func familyMediaLinks(fam *gedcom.Family) []*gedcom.MediaLink {
	links := slices.Clone(fam.Media)
	links = append(links, citationMediaLinks(fam.SourceCitations)...)
	links = append(links, associationMediaLinks(fam.Associations)...)
	for _, ev := range fam.Events {
		links = append(links, eventMediaLinks(ev)...)
	}
	for _, attr := range fam.Attributes {
		links = append(links, attributeMediaLinks(attr)...)
	}
	return links
}

func eventMediaLinks(ev *gedcom.Event) []*gedcom.MediaLink {
	if ev == nil {
		return nil
	}
	links := slices.Clone(ev.Media)
	links = append(links, citationMediaLinks(ev.SourceCitations)...)
	return append(links, associationMediaLinks(ev.Associations)...)
}

func attributeMediaLinks(attr *gedcom.Attribute) []*gedcom.MediaLink {
	if attr == nil {
		return nil
	}
	links := slices.Clone(attr.Media)
	links = append(links, citationMediaLinks(attr.SourceCitations)...)
	return append(links, associationMediaLinks(attr.Associations)...)
}

func associationMediaLinks(assocs []*gedcom.Association) []*gedcom.MediaLink {
	var links []*gedcom.MediaLink
	for _, assoc := range assocs {
		if assoc != nil {
			links = append(links, citationMediaLinks(assoc.SourceCitations)...)
		}
	}
	return links
}

func citationMediaLinks(citations []*gedcom.SourceCitation) []*gedcom.MediaLink {
	var links []*gedcom.MediaLink
	for _, sc := range citations {
		if sc != nil {
			links = append(links, sc.Media...)
		}
	}
	return links
}

// mapGedcomMediaType converts GEDCOM MEDI values to domain MediaType.
// GEDCOM 7.0 MEDI types: AUDIO, BOOK, CARD, ELECTRONIC, FICHE, FILM, MAGAZINE,
// MANUSCRIPT, MAP, NEWSPAPER, PHOTO, TOMBSTONE, VIDEO
func mapGedcomMediaType(medi string) domain.MediaType {
	switch strings.ToUpper(medi) {
	case "PHOTO", "PHOTOGRAPH", "IMAGE": // Ancestry writes image (#1569)
		return domain.MediaPhoto
	case "AUDIO":
		return domain.MediaAudio
	case "VIDEO":
		return domain.MediaVideo
	case "BOOK", "MAGAZINE", "NEWSPAPER", "MANUSCRIPT":
		return domain.MediaDocument
	case "ELECTRONIC", "FICHE", "FILM":
		return domain.MediaDocument
	case "CARD", "MAP", "TOMBSTONE":
		return domain.MediaPhoto // Treat as photos/images
	default:
		return domain.MediaDocument // Default to document
	}
}
