package repository

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// WithFamilyMembers returns persons with each partner and child of families
// that persons leave out. A person list leaves out the people the principal
// may not see, but a family still needs their slot (ADR-008 §3), so they are
// read by ID, which the privacy decorator answers with their placeholders,
// and the family keeps its shape in an export. children are the family-child
// links of every family, of which only those of families count; nil fills
// the partner slots alone. persons is returned as given when nothing is
// missing, so an export for a principal who sees everyone is unchanged.
func WithFamilyMembers(ctx context.Context, rs ReadModelStore, persons []PersonReadModel, families []FamilyReadModel, children []FamilyChildReadModel) ([]PersonReadModel, error) {
	listed := make(map[uuid.UUID]bool, len(persons))
	for _, p := range persons {
		listed[p.ID] = true
	}
	var missing []uuid.UUID
	need := func(id *uuid.UUID) {
		if id != nil && !listed[*id] {
			listed[*id] = true
			missing = append(missing, *id)
		}
	}
	exported := make(map[uuid.UUID]bool, len(families))
	for _, f := range families {
		exported[f.ID] = true
		need(f.Partner1ID)
		need(f.Partner2ID)
	}
	for _, c := range children {
		if exported[c.FamilyID] {
			need(&c.PersonID)
		}
	}
	if len(missing) == 0 {
		return persons, nil
	}
	members, err := rs.GetPersonsByIDs(ctx, domain.MainBranchID, missing)
	if err != nil {
		return nil, fmt.Errorf("failed to read family members: %w", err)
	}
	return append(persons, members...), nil
}
