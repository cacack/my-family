package repository

import (
	"context"
	"fmt"

	"github.com/cacack/my-family/internal/domain"
)

// Restores (ADR-019 §2). A restore event carries the whole of the record it
// brings back, so its projection is that of the record's created event plus
// what other events of the stream added to it: a person's names and brick
// wall, a family's children, a conflict's resolution. The records a delete took
// along come back by their own events.

// projectPersonRestored saves the person with their names and brick wall. The
// names go first, as SavePerson records the version (see
// projectPersonCreated).
func (p *Projector) projectPersonRestored(ctx context.Context, e domain.PersonRestored, version int64, branchID domain.BranchID) error {
	for _, n := range e.Names {
		if err := p.readStore.SavePersonName(ctx, branchID, &PersonNameReadModel{
			ID: n.NameID, PersonID: e.PersonID,
			GivenName: n.GivenName, Surname: n.Surname,
			NamePrefix: n.NamePrefix, NameSuffix: n.NameSuffix, SurnamePrefix: n.SurnamePrefix,
			Nickname: n.Nickname, NameType: n.NameType, NameTypePhrase: n.NameTypePhrase,
			IsPrimary: n.IsPrimary, Notes: n.Notes, GedcomValue: n.GedcomValue,
			UpdatedAt: e.OccurredAt(),
		}); err != nil {
			return fmt.Errorf("restore name %s of person %s: %w", n.NameID, e.PersonID, err)
		}
	}
	person := PersonReadModelFromCreated(e.PersonCreated, version)
	if wall := e.BrickWall; wall != nil {
		since := wall.Since.UTC()
		person.BrickWallNote, person.BrickWallSince = wall.Note, &since
		if wall.ResolvedAt != nil {
			at := wall.ResolvedAt.UTC()
			person.BrickWallResolvedAt = &at
		}
	}
	if err := p.setLivingFacts(ctx, branchID, person); err != nil {
		return err
	}
	return p.saveCreatedPerson(ctx, person, e.ExternalIDs, branchID)
}

// projectFamilyRestored saves the family with its children, each of whose
// pedigree edges names the partners again unless it already names parents.
func (p *Projector) projectFamilyRestored(ctx context.Context, e domain.FamilyRestored, version int64, branchID domain.BranchID) error {
	family := familyReadModelFromCreated(e.FamilyCreated, version)
	family.ChildCount = len(e.Children)
	for _, c := range e.Children {
		if err := p.readStore.SaveFamilyChild(ctx, branchID, &FamilyChildReadModel{
			FamilyID: e.FamilyID, PersonID: c.PersonID,
			RelationshipType: c.RelationshipType, Sequence: c.Sequence,
			PedigreePhrase: c.PedigreePhrase, Notes: c.Notes, GedcomExtensions: c.GedcomExtensions,
		}); err != nil {
			return fmt.Errorf("restore child %s of family %s: %w", c.PersonID, e.FamilyID, err)
		}
		if err := p.fillPedigreeEdge(ctx, branchID, c.PersonID, family); err != nil {
			return err
		}
	}
	return p.saveCreatedFamily(ctx, family, e.ExternalIDs, branchID)
}

// projectEvidenceConflictRestored saves the conflict with its resolution.
func (p *Projector) projectEvidenceConflictRestored(ctx context.Context, e domain.EvidenceConflictRestored, version int64, branchID domain.BranchID) error {
	return p.saveDetectedConflict(ctx, e.EvidenceConflictDetected, e.Resolution, version, branchID)
}
