package query

import (
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/cacack/my-family/internal/domain"
	gedcomfile "github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
)

// citedFact is one fact instance citations name: a fact type of an owner, and
// the life event, attribute or association cited. factID is the owner's own ID
// for a citation of the fact held on the record or of the fact as a whole.
type citedFact struct {
	factType domain.FactType
	ownerID  uuid.UUID
	factID   uuid.UUID
}

// attachCitations puts each citation under the name, event or attribute it
// cites, or on the record for one of the person or family as a whole, in the validator's individuals and families, so the validator counts a
// person as sourced as it does for a GEDCOM file, and finds the sources nothing
// cites (#2234). A citation whose owner is not in the view is left out.
//
// gedcom-go asks only whether a person has a citation on the record, a name, an
// event or an attribute, not which of them holds it. Citations still go where a
// file has them, not all on the record, so that what counts as sourced stays its decision.
//
// The view holds only a person's primary name, birth and death and a family's
// marriage. A citation of any other name goes under the one name, and any other
// cited event or attribute is added with its type and citations alone: with no
// date or place, the date and duplicate checks pass it over.
func attachCitations(citations []repository.CitationReadModel, individuals map[uuid.UUID]*gedcom.Individual, families map[uuid.UUID]*gedcom.Family) {
	slots := make(map[citedFact]*[]*gedcom.SourceCitation)
	for i := range citations {
		c := &citations[i]
		fact := citedFact{factType: c.FactType, ownerID: c.FactOwnerID, factID: c.FactOwnerID}
		if c.FactID != nil {
			fact.factID = *c.FactID
		}
		slot, ok := slots[fact]
		if !ok {
			if individual := individuals[c.FactOwnerID]; individual != nil {
				slot = individualCitationSlot(individual, fact)
			} else if family := families[c.FactOwnerID]; family != nil {
				slot = familyCitationSlot(family, fact)
			}
			slots[fact] = slot
		}
		if slot != nil {
			*slot = append(*slot, &gedcom.SourceCitation{SourceXRef: sourceXRef(c.SourceID)})
		}
	}
}

// individualCitationSlot returns the citation list of fact on individual,
// adding the structure that holds it when the view has none.
func individualCitationSlot(individual *gedcom.Individual, fact citedFact) *[]*gedcom.SourceCitation {
	switch {
	case fact.factType.IsGeneralFact():
		return &individual.SourceCitations
	case fact.factType == domain.FactPersonName:
		if len(individual.Names) == 0 {
			individual.Names = []*gedcom.PersonalName{{}}
		}
		return &individual.Names[0].SourceCitations
	case fact.factType == domain.FactPersonGender:
		if individual.SexDetail == nil {
			individual.SexDetail = &gedcom.SexDetail{}
		}
		return &individual.SexDetail.SourceCitations
	case fact.factType.IsAssociationFact():
		return associationCitationSlot(&individual.Associations)
	case fact.factType.IsRecordFact() || slices.Contains(domain.PersonLifeEventFactTypes(), fact.factType):
		return eventCitationSlot(&individual.Events, fact)
	}
	attribute := &gedcom.Attribute{Type: gedcom.AttributeType(gedcomfile.FactTypeTag(fact.factType))}
	individual.Attributes = append(individual.Attributes, attribute)
	return &attribute.SourceCitations
}

// familyCitationSlot is individualCitationSlot for a family.
func familyCitationSlot(family *gedcom.Family, fact citedFact) *[]*gedcom.SourceCitation {
	switch {
	case fact.factType.IsGeneralFact():
		return &family.SourceCitations
	case fact.factType.IsAssociationFact():
		return associationCitationSlot(&family.Associations)
	}
	return eventCitationSlot(&family.Events, fact)
}

// eventCitationSlot returns the citation list of fact among events: that of the
// record's own birth, death or marriage when fact is it and the view holds it,
// else that of an event added for fact.
func eventCitationSlot(events *[]*gedcom.Event, fact citedFact) *[]*gedcom.SourceCitation {
	eventType := gedcom.EventType(gedcomfile.FactTypeTag(fact.factType))
	if fact.factType.IsRecordFact() && fact.factID == fact.ownerID {
		// Only the record's own event has a date here.
		for _, event := range *events {
			if event.Type == eventType && event.Date != "" {
				return &event.SourceCitations
			}
		}
	}
	event := &gedcom.Event{Type: eventType}
	*events = append(*events, event)
	return &event.SourceCitations
}

// associationCitationSlot returns the citation list of an association added to
// associations. It names no one: the associate may be withheld (ADR-008).
func associationCitationSlot(associations *[]*gedcom.Association) *[]*gedcom.SourceCitation {
	association := &gedcom.Association{IndividualXRef: gedcomNullPointer}
	*associations = append(*associations, association)
	return &association.SourceCitations
}
