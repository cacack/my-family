package gedcom

import (
	"slices"
	"strings"

	"github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// Extension structures the app has no field for are kept as written and
// written back where they sat (ADR-013, #1858): those on a person or family
// record, on a source citation and in its DATA, under a family's CHIL, and
// under an event or attribute.

// dataSubstructure is GedcomExtension.Under for an extension in a citation's
// DATA.
const dataSubstructure = "DATA"

// fatherRelationTag and motherRelationTag are the extensions gedcom-go reads
// under a CHIL line, the only ones the import keeps there and childLinkOf
// writes back: the child's relationship to the father and to the mother
// (Family.ChildLinks).
const (
	fatherRelationTag = "_FREL"
	motherRelationTag = "_MREL"
)

// recordFieldExtensions are the record-level extensions the import keeps in a
// field of their own, so they are not kept again as written: gedcom-go reads
// _UID into UIDs and _FSFTID into FamilySearchID.
var recordFieldExtensions = map[string]bool{"_UID": true, "_FSFTID": true}

// citationFieldExtensions are the citation extensions the import keeps in a
// field of their own: the Ancestry _APID (#1175) and the _RESN restriction
// (ADR-008 §2).
var citationFieldExtensions = map[string]bool{"_APID": true, extensionRestrictionTag: true}

// extensionBlocks returns the level-1 extension structures of tags, each with
// its subordinate lines, as kept under under. Levels in tags are relative to
// the line they sit under, which is level 0; anything before the first level-1
// line is skipped. fielded names the extensions the import keeps elsewhere.
// This is the rule the gedcom-go encoder writes such tags back by.
func extensionBlocks(tags []*gedcom.Tag, under string, fielded map[string]bool) []domain.GedcomExtension {
	var blocks []domain.GedcomExtension
	keep := false
	for _, t := range tags {
		if t == nil {
			continue
		}
		if t.Level <= 1 {
			keep = t.Level == 1 && isExtensionTag(t.Tag) && !fielded[t.Tag]
			if keep {
				blocks = append(blocks, domain.GedcomExtension{Under: under})
			}
		}
		if keep {
			last := &blocks[len(blocks)-1]
			last.Lines = append(last.Lines, domain.GedcomLine{Level: t.Level, Tag: t.Tag, Value: t.Value})
		}
	}
	return blocks
}

// placeEventExtensions keeps the extensions under each of an owner's events
// where the event's citations go (extractCitationsFromIndividual,
// extractCitationsFromFamily): on the life event ids gives it, or, for a
// non-negated BIRT, DEAT or MARR with none (the one the owner's record holds,
// or a bare one the import folds into it), on the record, kept under the
// event's tag. factType maps an event type to its fact type. The extensions
// of an event imported as neither are dropped with it.
func placeEventExtensions(gedEvents []*gedcom.Event, factType func(gedcom.EventType) domain.FactType, ids map[*gedcom.Event]uuid.UUID, lifeEvents []EventData, record *[]domain.GedcomExtension) {
	for _, event := range gedEvents {
		if event == nil || len(event.Tags) == 0 {
			continue
		}
		if id, ok := ids[event]; ok {
			if i := slices.IndexFunc(lifeEvents, func(e EventData) bool { return e.ID == id }); i >= 0 {
				lifeEvents[i].GedcomExtensions = append(lifeEvents[i].GedcomExtensions, extensionBlocks(event.Tags, "", nil)...)
			}
			continue
		}
		if !event.IsNegative && factType(event.Type).IsRecordFact() {
			*record = append(*record, extensionBlocks(event.Tags, string(event.Type), nil)...)
		}
	}
}

// isExtensionTag reports whether tag is an extension tag: one that begins
// with an underscore.
func isExtensionTag(tag string) bool {
	return strings.HasPrefix(tag, "_")
}

// citationExtensions returns the extensions of a source citation the import
// keeps: those on the citation, then those in its DATA.
func citationExtensions(srcCit *gedcom.SourceCitation) []domain.GedcomExtension {
	blocks := extensionBlocks(srcCit.Tags, "", citationFieldExtensions)
	if srcCit.Data != nil {
		blocks = append(blocks, extensionBlocks(srcCit.Data.Tags, dataSubstructure, nil)...)
	}
	return blocks
}

// childLinkExtensions returns the extensions under the CHIL line of childXRef
// in fam: its _FREL and _MREL, in that order, then its other extensions in
// file order (Family.ChildExtensions). The family keeps one link per child, so
// the other extensions of a second CHIL of the same child are kept under it
// too (#1979); gedcom-go reads the _FREL and _MREL of the first only.
func childLinkExtensions(fam *gedcom.Family, childXRef string) []domain.GedcomExtension {
	var blocks []domain.GedcomExtension
	if link := fam.LinkForChild(childXRef); link != nil {
		for _, line := range []domain.GedcomLine{
			{Level: 1, Tag: fatherRelationTag, Value: link.FatherRelation},
			{Level: 1, Tag: motherRelationTag, Value: link.MotherRelation},
		} {
			if line.Value != "" {
				blocks = append(blocks, domain.GedcomExtension{Lines: []domain.GedcomLine{line}})
			}
		}
	}
	for _, ext := range fam.ChildExtensions {
		if ext.XRef == childXRef {
			blocks = append(blocks, extensionBlocks(ext.Tags, "", nil)...)
		}
	}
	return blocks
}

// extensionTags returns the lines of the extensions kept under under, as
// gedcom-go tags relative to that line, in order.
func extensionTags(blocks []domain.GedcomExtension, under string) []*gedcom.Tag {
	var tags []*gedcom.Tag
	for _, b := range blocks {
		if b.Under != under {
			continue
		}
		for _, l := range b.Lines {
			tags = append(tags, &gedcom.Tag{Level: l.Level, Tag: l.Tag, Value: l.Value})
		}
	}
	return tags
}

// keepsExtensionsUnder reports whether a record keeps extensions under its
// event of type eventType, which then writes that event even when it holds
// nothing else, so they are not lost (#1858).
func keepsExtensionsUnder(blocks []domain.GedcomExtension, eventType gedcom.EventType) bool {
	return slices.ContainsFunc(blocks, func(b domain.GedcomExtension) bool { return b.Under == string(eventType) })
}

// setCitationExtensions writes a citation's kept extensions back onto
// citation, after the tags it already holds: those on the citation, and those
// in its DATA, which is written for them when the citation has no other DATA.
func setCitationExtensions(citation *gedcom.SourceCitation, blocks []domain.GedcomExtension) {
	citation.Tags = append(citation.Tags, extensionTags(blocks, "")...)
	if data := extensionTags(blocks, dataSubstructure); len(data) > 0 {
		if citation.Data == nil {
			citation.Data = &gedcom.SourceCitationData{}
		}
		citation.Data.Tags = data
	}
}

// childExtensionOf returns the ChildExtension that writes a CHIL's kept
// extensions other than _FREL and _MREL back, or false when it kept none.
func childExtensionOf(childXRef string, blocks []domain.GedcomExtension) (gedcom.ChildExtension, bool) {
	var others []domain.GedcomExtension
	for _, b := range blocks {
		if len(b.Lines) > 0 && b.Lines[0].Tag != fatherRelationTag && b.Lines[0].Tag != motherRelationTag {
			others = append(others, b)
		}
	}
	tags := extensionTags(others, "")
	return gedcom.ChildExtension{XRef: childXRef, Tags: tags}, len(tags) > 0
}

// childLinkOf returns the ChildLink that writes a CHIL's kept _FREL and _MREL
// back, or false when it kept neither.
func childLinkOf(childXRef string, blocks []domain.GedcomExtension) (gedcom.ChildLink, bool) {
	link := gedcom.ChildLink{XRef: childXRef}
	for _, t := range extensionTags(blocks, "") {
		if t.Level != 1 {
			continue
		}
		switch t.Tag {
		case fatherRelationTag:
			link.FatherRelation = t.Value
		case motherRelationTag:
			link.MotherRelation = t.Value
		}
	}
	return link, link.FatherRelation != "" || link.MotherRelation != ""
}
