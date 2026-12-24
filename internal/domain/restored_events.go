package domain

import (
	"time"

	"github.com/google/uuid"
)

// Restore events (ADR-019 §2). Each brings back a deleted record on its own
// stream, under its own id, and embeds the event that creates such a record: a
// restored record's payload is its whole state just before the delete, so a
// projection or a reader needs nothing but the event. They are mainline-only,
// as rollback is.
//
// DuplicateRestored is not one of them: it removes a dismissal. A reader tells
// a restore by RestoredEvent or CreatedEventType, never by the type's suffix.

// RestoredEvent is an event that brings a deleted record back.
type RestoredEvent interface {
	Event
	// Created is the restored record as the event that creates one.
	Created() Event
}

// createdOfRestored maps each restore event type to the type it embeds.
var createdOfRestored = map[string]string{
	"MediaRestored":            "MediaCreated",
	"PersonRestored":           "PersonCreated",
	"FamilyRestored":           "FamilyCreated",
	"SourceRestored":           "SourceCreated",
	"CitationRestored":         "CitationCreated",
	"LifeEventRestored":        "LifeEventCreated",
	"AttributeRestored":        "AttributeCreated",
	"AssociationRestored":      "AssociationCreated",
	"NoteRestored":             "NoteCreated",
	"MediaTagRestored":         "MediaTagCreated",
	"EvidenceAnalysisRestored": "EvidenceAnalysisCreated",
	"EvidenceConflictRestored": "EvidenceConflictDetected",
	"ResearchLogRestored":      "ResearchLogCreated",
	"ProofSummaryRestored":     "ProofSummaryCreated",
}

// IsRestoredEventType reports whether eventType brings a deleted record back.
func IsRestoredEventType(eventType string) bool {
	_, ok := createdOfRestored[eventType]
	return ok
}

// CreatedEventType returns the type of the created event a restore event
// embeds, whose payload its own holds, and any other type unchanged. A reader
// for which a restore is one more create switches on it.
func CreatedEventType(eventType string) string {
	if created, ok := createdOfRestored[eventType]; ok {
		return created
	}
	return eventType
}

// RestoredName is one of a restored person's names, with every field a name
// holds.
type RestoredName struct {
	NameID         uuid.UUID `json:"name_id"`
	GivenName      string    `json:"given_name"`
	Surname        string    `json:"surname,omitempty"`
	NamePrefix     string    `json:"name_prefix,omitempty"`
	NameSuffix     string    `json:"name_suffix,omitempty"`
	SurnamePrefix  string    `json:"surname_prefix,omitempty"`
	Nickname       string    `json:"nickname,omitempty"`
	NameType       NameType  `json:"name_type,omitempty"`
	NameTypePhrase string    `json:"name_type_phrase,omitempty"`
	IsPrimary      bool      `json:"is_primary"`
	Notes          string    `json:"notes,omitempty"`
	GedcomValue    string    `json:"gedcom_value,omitempty"`
}

// RestoredBrickWall is a restored person's brick wall (#802).
type RestoredBrickWall struct {
	Note       string     `json:"note"`
	Since      time.Time  `json:"since"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
}

// RestoredChild is one of a restored family's child links.
type RestoredChild struct {
	PersonID         uuid.UUID         `json:"person_id"`
	RelationshipType ChildRelationType `json:"relationship_type"`
	Sequence         *int              `json:"sequence,omitempty"`
	PedigreePhrase   string            `json:"pedigree_phrase,omitempty"`
	Notes            string            `json:"notes,omitempty"`
	GedcomExtensions []GedcomExtension `json:"gedcom_extensions,omitempty"`
}

// Created is the restored item as a MediaCreated.
func (e MediaRestored) Created() Event { return e.MediaCreated }

// PersonRestored event brings back a person with the names and brick wall the person had.
type PersonRestored struct {
	PersonCreated
	// Names are all of the person's names, the primary one marked.
	Names []RestoredName `json:"names,omitempty"`
	// BrickWall is the person's brick wall, resolved or not.
	BrickWall *RestoredBrickWall `json:"brick_wall,omitempty"`
}

func (e PersonRestored) EventType() string { return "PersonRestored" }

// Created is the restored record as the event that creates one.
func (e PersonRestored) Created() Event { return e.PersonCreated }

// NewPersonRestored creates a PersonRestored event carrying record.
func NewPersonRestored(record PersonCreated, names []RestoredName, brickWall *RestoredBrickWall) PersonRestored {
	record.BaseEvent = NewBaseEvent()
	return PersonRestored{PersonCreated: record, Names: names, BrickWall: brickWall}
}

// FamilyRestored event brings back a family with its child links.
type FamilyRestored struct {
	FamilyCreated
	Children []RestoredChild `json:"children,omitempty"`
}

func (e FamilyRestored) EventType() string { return "FamilyRestored" }

// Created is the restored record as the event that creates one.
func (e FamilyRestored) Created() Event { return e.FamilyCreated }

// NewFamilyRestored creates a FamilyRestored event carrying record.
func NewFamilyRestored(record FamilyCreated, children []RestoredChild) FamilyRestored {
	record.BaseEvent = NewBaseEvent()
	return FamilyRestored{FamilyCreated: record, Children: children}
}

// SourceRestored event brings back a source.
type SourceRestored struct {
	SourceCreated
}

func (e SourceRestored) EventType() string { return "SourceRestored" }

// Created is the restored record as the event that creates one.
func (e SourceRestored) Created() Event { return e.SourceCreated }

// NewSourceRestored creates a SourceRestored event carrying record.
func NewSourceRestored(record SourceCreated) SourceRestored {
	record.BaseEvent = NewBaseEvent()
	return SourceRestored{SourceCreated: record}
}

// CitationRestored event brings back a citation.
type CitationRestored struct {
	CitationCreated
}

func (e CitationRestored) EventType() string { return "CitationRestored" }

// Created is the restored record as the event that creates one.
func (e CitationRestored) Created() Event { return e.CitationCreated }

// NewCitationRestored creates a CitationRestored event carrying record.
func NewCitationRestored(record CitationCreated) CitationRestored {
	record.BaseEvent = NewBaseEvent()
	return CitationRestored{CitationCreated: record}
}

// LifeEventRestored event brings back a life event.
type LifeEventRestored struct {
	LifeEventCreated
}

func (e LifeEventRestored) EventType() string { return "LifeEventRestored" }

// Created is the restored record as the event that creates one.
func (e LifeEventRestored) Created() Event { return e.LifeEventCreated }

// NewLifeEventRestored creates a LifeEventRestored event carrying record.
func NewLifeEventRestored(record LifeEventCreated) LifeEventRestored {
	record.BaseEvent = NewBaseEvent()
	return LifeEventRestored{LifeEventCreated: record}
}

// AttributeRestored event brings back an attribute.
type AttributeRestored struct {
	AttributeCreated
}

func (e AttributeRestored) EventType() string { return "AttributeRestored" }

// Created is the restored record as the event that creates one.
func (e AttributeRestored) Created() Event { return e.AttributeCreated }

// NewAttributeRestored creates an AttributeRestored event carrying record.
func NewAttributeRestored(record AttributeCreated) AttributeRestored {
	record.BaseEvent = NewBaseEvent()
	return AttributeRestored{AttributeCreated: record}
}

// AssociationRestored event brings back an association.
type AssociationRestored struct {
	AssociationCreated
}

func (e AssociationRestored) EventType() string { return "AssociationRestored" }

// Created is the restored record as the event that creates one.
func (e AssociationRestored) Created() Event { return e.AssociationCreated }

// NewAssociationRestored creates an AssociationRestored event carrying record.
func NewAssociationRestored(record AssociationCreated) AssociationRestored {
	record.BaseEvent = NewBaseEvent()
	return AssociationRestored{AssociationCreated: record}
}

// NoteRestored event brings back a note.
type NoteRestored struct {
	NoteCreated
}

func (e NoteRestored) EventType() string { return "NoteRestored" }

// Created is the restored record as the event that creates one.
func (e NoteRestored) Created() Event { return e.NoteCreated }

// NewNoteRestored creates a NoteRestored event carrying record.
func NewNoteRestored(record NoteCreated) NoteRestored {
	record.BaseEvent = NewBaseEvent()
	return NoteRestored{NoteCreated: record}
}

// MediaTagRestored event brings back a photo tag.
type MediaTagRestored struct {
	MediaTagCreated
}

func (e MediaTagRestored) EventType() string { return "MediaTagRestored" }

// Created is the restored record as the event that creates one.
func (e MediaTagRestored) Created() Event { return e.MediaTagCreated }

// NewMediaTagRestored creates a MediaTagRestored event carrying record.
func NewMediaTagRestored(record MediaTagCreated) MediaTagRestored {
	record.BaseEvent = NewBaseEvent()
	return MediaTagRestored{MediaTagCreated: record}
}

// EvidenceAnalysisRestored event brings back an evidence analysis.
type EvidenceAnalysisRestored struct {
	EvidenceAnalysisCreated
}

func (e EvidenceAnalysisRestored) EventType() string { return "EvidenceAnalysisRestored" }

// Created is the restored record as the event that creates one.
func (e EvidenceAnalysisRestored) Created() Event { return e.EvidenceAnalysisCreated }

// NewEvidenceAnalysisRestored creates an EvidenceAnalysisRestored event carrying record.
func NewEvidenceAnalysisRestored(record EvidenceAnalysisCreated) EvidenceAnalysisRestored {
	record.BaseEvent = NewBaseEvent()
	return EvidenceAnalysisRestored{EvidenceAnalysisCreated: record}
}

// EvidenceConflictRestored event brings back an evidence conflict with its resolution, if it had one.
type EvidenceConflictRestored struct {
	EvidenceConflictDetected
	Resolution string `json:"resolution,omitempty"`
}

func (e EvidenceConflictRestored) EventType() string { return "EvidenceConflictRestored" }

// Created is the restored record as the event that creates one.
func (e EvidenceConflictRestored) Created() Event { return e.EvidenceConflictDetected }

// NewEvidenceConflictRestored creates an EvidenceConflictRestored event carrying record.
func NewEvidenceConflictRestored(record EvidenceConflictDetected, resolution string) EvidenceConflictRestored {
	record.BaseEvent = NewBaseEvent()
	return EvidenceConflictRestored{EvidenceConflictDetected: record, Resolution: resolution}
}

// ResearchLogRestored event brings back a research log entry.
type ResearchLogRestored struct {
	ResearchLogCreated
}

func (e ResearchLogRestored) EventType() string { return "ResearchLogRestored" }

// Created is the restored record as the event that creates one.
func (e ResearchLogRestored) Created() Event { return e.ResearchLogCreated }

// NewResearchLogRestored creates a ResearchLogRestored event carrying record.
func NewResearchLogRestored(record ResearchLogCreated) ResearchLogRestored {
	record.BaseEvent = NewBaseEvent()
	return ResearchLogRestored{ResearchLogCreated: record}
}

// ProofSummaryRestored event brings back a proof summary.
type ProofSummaryRestored struct {
	ProofSummaryCreated
}

func (e ProofSummaryRestored) EventType() string { return "ProofSummaryRestored" }

// Created is the restored record as the event that creates one.
func (e ProofSummaryRestored) Created() Event { return e.ProofSummaryCreated }

// NewProofSummaryRestored creates a ProofSummaryRestored event carrying record.
func NewProofSummaryRestored(record ProofSummaryCreated) ProofSummaryRestored {
	record.BaseEvent = NewBaseEvent()
	return ProofSummaryRestored{ProofSummaryCreated: record}
}
