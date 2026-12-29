package api

import (
	"context"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// privateFlag is a record's private flag as the API sends it: true, or
// omitted when the record is not private (ADR-008 §2).
func privateFlag(private bool) *bool {
	if !private {
		return nil
	}
	return &private
}

// redactedFlag is a person's redacted mark as the API sends it: true on the
// placeholder shown instead of a protected person, else omitted (ADR-008 §3).
func redactedFlag(redacted bool) *bool {
	if !redacted {
		return nil
	}
	return &redacted
}

// livingFlag is a person's living verdict as the API sends it, omitted on the
// placeholder shown instead of a protected person: worked out from the
// placeholder's empty record, it would say nothing true about them (ADR-008 §3).
func livingFlag(living, redacted bool) *bool {
	if redacted {
		return nil
	}
	return &living
}

// markFlags are a person's privacy marks as the API sends them.
func markFlags(m query.PersonMarks) (living, private, redacted *bool) {
	return livingFlag(m.Living, m.Redacted), privateFlag(m.Private), redactedFlag(m.Redacted)
}

// personMarks are the privacy marks of a person named on another record as
// the API sends them, or nil when they were not read.
func personMarks(m *query.PersonMarks) *PersonMarks {
	if m == nil {
		return nil
	}
	var marks PersonMarks
	marks.Living, marks.Private, marks.Redacted = markFlags(*m)
	return &marks
}

// relationshipPathNode is a person on a relationship path as the API sends it.
func relationshipPathNode(n query.RelationshipPathNode) RelationshipPathNode {
	node := RelationshipPathNode{Id: n.ID, Name: n.Name}
	node.Living, node.Private, node.Redacted = markFlags(n.PersonMarks)
	return node
}

// livingFields are a person's living verdict and override as the API sends
// them, with the empty (auto) override spelled "auto" (ADR-008 §1). Both are
// omitted on a placeholder, whose record is stripped (ADR-008 §3).
func livingFields(living bool, recorded domain.LivingOverride, redacted bool) (*bool, *LivingOverride) {
	if redacted {
		return nil, nil
	}
	override := LivingOverrideAuto
	if recorded != domain.LivingOverrideAuto {
		override = LivingOverride(recorded)
	}
	return &living, &override
}

// familyEventLogHidden reports whether the change history and restore points
// of family id are hidden from the principal on ctx: the family is not shown
// to them, or a partner is protected, so such a family's log is not found
// (ADR-008 read-surface table).
func (s *Server) familyEventLogHidden(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (bool, error) {
	family, err := s.readStore.GetFamily(ctx, branchID, id)
	if err != nil || family == nil {
		return true, err
	}
	var partners []uuid.UUID
	for _, p := range []*uuid.UUID{family.Partner1ID, family.Partner2ID} {
		if p != nil {
			partners = append(partners, *p)
		}
	}
	if len(partners) == 0 {
		return false, nil
	}
	people, err := s.readStore.GetPersonsByIDs(ctx, branchID, partners)
	if err != nil {
		return true, err
	}
	shown := 0
	for i := range people {
		if people[i].Visibility == repository.Visible {
			shown++
		}
	}
	return shown != len(partners), nil
}

// personFound is the existence check of the routes under /persons/{id}: a
// private person, whom the read store returns as a Hidden placeholder, is not
// found there, as on their own page (ADR-008 §3).
func personFound(p *repository.PersonReadModel) bool {
	return p != nil && p.Visibility != repository.Hidden
}

// chartRootFound is the existence check of the person-rooted charts (tree,
// pedigree, descendancy, ahnentafel): a private root is not found, as on their
// own page; the chart keeps placeholders only for relatives of a visible root
// (ADR-008 §3).
func (ss *StrictServer) chartRootFound(ctx context.Context, branch *domain.Branch, id uuid.UUID) (bool, error) {
	p, err := ss.server.readStore.GetPerson(ctx, branchScopeID(branch), id)
	if err != nil {
		return false, err
	}
	return personFound(p), nil
}
