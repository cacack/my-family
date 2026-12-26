package repository

import (
	"cmp"
	"slices"
	"strings"

	"github.com/cacack/my-family/internal/domain"
)

// ChildLinkField names one detail of a child link.
type ChildLinkField string

const (
	ChildLinkRelationshipType ChildLinkField = "relationship_type"
	ChildLinkPedigreePhrase   ChildLinkField = "pedigree_phrase"
	ChildLinkNotes            ChildLinkField = "notes"
	ChildLinkGedcomExtension  ChildLinkField = "gedcom_extension"
)

// DroppedChildLinkValue is a value of one of two child links that a person merge
// does not keep, as the other link holds another.
type DroppedChildLinkValue struct {
	Field ChildLinkField
	Value string // the dropped value
	Kept  string // the other link's, which the survivor's link now has
	// FromSurvivor is set when the dropped value was the survivor's own, which
	// only a biological type without a phrase can be; else it was the merged
	// person's.
	FromSurvivor bool
}

// MergeChildLinks returns the survivor's link to a family once a person merge
// folds the merged person's link to the same family into it, and the values it
// does not keep (#2283). The survivor's link takes what only the merged person's
// holds; where both hold different values the survivor's stays:
//
//   - The relationship type and its PEDI phrase are one value, as a phrase
//     describes its type. Biological without a phrase is also what a link
//     that states no type holds, so it gives way to any other type, whichever
//     person's it is. As it may have been meant, it is reported as dropped.
//   - The notes are one value.
//   - Each extension is a value of its own, told apart by its tag (_FREL).
//     It does not follow the type: _FREL and _MREL are about one parent each,
//     so they can rightly differ from it.
//   - The birth order is taken when the survivor's link has none. A different
//     one is not reported: it was the merged person's place among the children.
//
// Merging a link in again changes nothing, so a projection can be re-run.
//
// PersonMerged does not record the result: a replay derives it again. Changing
// a rule here therefore changes merges already made, and needs a new
// ReadModelSchemaVersion.
func MergeChildLinks(survivor, merged FamilyChildReadModel) (FamilyChildReadModel, []DroppedChildLinkValue) {
	kept := survivor
	var dropped []DroppedChildLinkValue
	kept.RelationshipType, kept.PedigreePhrase, dropped = mergeRelationship(survivor, merged)
	drop := func(field ChildLinkField, value, keptValue string) {
		dropped = append(dropped, DroppedChildLinkValue{Field: field, Value: value, Kept: keptValue})
	}

	switch {
	case merged.Notes == "" || merged.Notes == survivor.Notes:
	case survivor.Notes == "":
		kept.Notes = merged.Notes
	default:
		drop(ChildLinkNotes, merged.Notes, survivor.Notes)
	}

	kept.GedcomExtensions = slices.Clone(survivor.GedcomExtensions)
	for _, ext := range merged.GedcomExtensions {
		var same []string // the survivor's extensions with this one's tag
		held := false
		for _, own := range survivor.GedcomExtensions {
			if extensionTag(own) != extensionTag(ext) || own.Under != ext.Under {
				continue
			}
			same = append(same, extensionText(own))
			held = held || slices.Equal(own.Lines, ext.Lines)
		}
		switch {
		case held:
		case len(same) == 0:
			kept.GedcomExtensions = append(kept.GedcomExtensions, ext)
		default:
			drop(ChildLinkGedcomExtension, extensionText(ext), strings.Join(same, "\n"))
		}
	}

	if kept.Sequence == nil {
		kept.Sequence = merged.Sequence
	}
	return kept, dropped
}

// mergeRelationship returns the relationship type and PEDI phrase MergeChildLinks
// keeps, and what it drops of them.
func mergeRelationship(survivor, merged FamilyChildReadModel) (domain.ChildRelationType, string, []DroppedChildLinkValue) {
	survivorType := cmp.Or(survivor.RelationshipType, domain.ChildBiological)
	mergedType := cmp.Or(merged.RelationshipType, domain.ChildBiological)
	survivorStates := survivorType != domain.ChildBiological || survivor.PedigreePhrase != ""
	mergedStates := mergedType != domain.ChildBiological || merged.PedigreePhrase != ""

	var dropped []DroppedChildLinkValue
	if mergedStates && (!survivorStates || survivorType == mergedType && survivor.PedigreePhrase == "") {
		if mergedType != survivorType {
			dropped = append(dropped, DroppedChildLinkValue{
				Field: ChildLinkRelationshipType, Value: string(survivorType), Kept: string(mergedType), FromSurvivor: true,
			})
		}
		return mergedType, merged.PedigreePhrase, dropped
	}
	if mergedType != survivorType {
		dropped = append(dropped, DroppedChildLinkValue{
			Field: ChildLinkRelationshipType, Value: string(mergedType), Kept: string(survivorType),
		})
	}
	if merged.PedigreePhrase != "" && merged.PedigreePhrase != survivor.PedigreePhrase {
		dropped = append(dropped, DroppedChildLinkValue{
			Field: ChildLinkPedigreePhrase, Value: merged.PedigreePhrase, Kept: survivor.PedigreePhrase,
		})
	}
	return survivor.RelationshipType, survivor.PedigreePhrase, dropped
}

// extensionTag returns the tag of the extension's own line.
func extensionTag(ext domain.GedcomExtension) string {
	if len(ext.Lines) == 0 {
		return ""
	}
	return ext.Lines[0].Tag
}

// extensionText returns the extension as text, one line per GEDCOM line, each
// its tag and value, indented under the line it belongs to.
func extensionText(ext domain.GedcomExtension) string {
	lines := make([]string, len(ext.Lines))
	for i, l := range ext.Lines {
		lines[i] = strings.Repeat("  ", max(l.Level-1, 0)) + strings.TrimSpace(l.Tag+" "+l.Value)
	}
	return strings.Join(lines, "\n")
}
