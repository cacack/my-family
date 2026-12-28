package query

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/cacack/my-family/internal/domain"
	gedcomfile "github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
)

// citedStructures lists the structures of a record that hold a citation, as
// their GEDCOM tag, with the date of a dated event.
func citedStructures(record []*gedcom.SourceCitation, events []*gedcom.Event, associations []*gedcom.Association) []string {
	var cited []string
	if len(record) > 0 {
		cited = append(cited, "record")
	}
	for _, event := range events {
		if len(event.SourceCitations) > 0 {
			cited = append(cited, strings.TrimSpace(string(event.Type)+" "+event.Date))
		}
	}
	for _, association := range associations {
		if len(association.SourceCitations) > 0 {
			cited = append(cited, "ASSO")
		}
	}
	return cited
}

// Each fact type's citation goes on the structure GEDCOM has for it, and on no
// other. A new fact type fails here until its place is decided.
func TestAttachCitations_PlacesEveryFactType(t *testing.T) {
	// Fact types whose structure is not simply that of their tag.
	special := map[domain.FactType]string{
		domain.FactPersonName:        "NAME",
		domain.FactPersonGender:      "SEX",
		domain.FactPersonAssociation: "ASSO",
		domain.FactFamilyAssociation: "ASSO",
		domain.FactPersonGeneral:     "record",
		domain.FactFamilyGeneral:     "record",
		domain.FactPersonBirth:       "BIRT 1 JAN 1850",
		domain.FactPersonDeath:       "DEAT 1 JAN 1900",
		domain.FactFamilyMarriage:    "MARR 1 JAN 1875",
	}
	attributes := []domain.FactType{
		domain.FactPersonOccupation, domain.FactPersonEducation,
		domain.FactPersonReligion, domain.FactPersonTitle, domain.FactPersonPhysicalDescription,
		domain.FactPersonNationality, domain.FactPersonCaste, domain.FactPersonProperty,
		domain.FactPersonSocialSecurityNumber, domain.FactPersonIdentificationNumber,
		domain.FactPersonChildrenCount, domain.FactPersonMarriageCount, domain.FactPersonGenericFact,
	}
	for _, factType := range domain.AllFactTypes() {
		t.Run(string(factType), func(t *testing.T) {
			want, ok := special[factType]
			if !ok {
				want = gedcomfile.FactTypeTag(factType)
				require.NotEmpty(t, want)
			}
			if slices.Contains(attributes, factType) {
				want = "attribute " + want
			}
			assert.Equal(t, []string{want}, placeCitation(factType, nil))
		})
	}
}

// A citation of a life event of the record's own type is not put on the
// record's own event.
func TestAttachCitations_LifeEventIsNotTheRecordFact(t *testing.T) {
	lifeEvent := uuid.New()
	assert.Equal(t, []string{"BIRT"}, placeCitation(domain.FactPersonBirth, &lifeEvent))
	assert.Equal(t, []string{"MARR"}, placeCitation(domain.FactFamilyMarriage, &lifeEvent))
}

// placeCitation attaches one citation of factType to a person or family with
// dated record facts and returns the structures that then hold it.
func placeCitation(factType domain.FactType, factID *uuid.UUID) []string {
	owner := uuid.New()
	citations := []repository.CitationReadModel{{ID: uuid.New(), SourceID: uuid.New(), FactType: factType, FactOwnerID: owner, FactID: factID}}
	if strings.HasPrefix(string(factType), "family_") {
		family := &gedcom.Family{Events: []*gedcom.Event{{Type: gedcom.EventMarriage, Date: "1 JAN 1875"}}}
		attachCitations(citations, nil, map[uuid.UUID]*gedcom.Family{owner: family})
		return citedStructures(family.SourceCitations, family.Events, family.Associations)
	}
	person := &gedcom.Individual{
		Names: []*gedcom.PersonalName{{Given: "Alma"}},
		Events: []*gedcom.Event{
			{Type: gedcom.EventBirth, Date: "1 JAN 1850"},
			{Type: gedcom.EventDeath, Date: "1 JAN 1900"},
		},
	}
	attachCitations(citations, map[uuid.UUID]*gedcom.Individual{owner: person}, nil)
	cited := citedStructures(person.SourceCitations, person.Events, person.Associations)
	for _, name := range person.Names {
		if len(name.SourceCitations) > 0 {
			cited = append(cited, "NAME")
		}
	}
	if person.SexDetail != nil && len(person.SexDetail.SourceCitations) > 0 {
		cited = append(cited, "SEX")
	}
	for _, attribute := range person.Attributes {
		if len(attribute.SourceCitations) > 0 {
			cited = append(cited, "attribute "+string(attribute.Type))
		}
	}
	return cited
}
