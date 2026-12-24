package memory

import (
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// Reference lookups (#1613). The projector asks, for almost every event, for
// the rows that refer to one record: a person's life events, the families they
// are a partner in, the photos of an owner. Reading every row of a table to
// answer made a replay of the log quadratic in its size, so the store keeps
// which rows have referred to each record and reads only those.

// referrers maps a record's id to the ids of the rows, of any table and on any
// branch, that have been saved referring to it. It is a hint, as nameOwners is:
// an entry outlives the reference it was made for when the row is re-pointed or
// deleted, so a lookup resolves each id on its branch and then applies its own
// filter to the row, exactly as it would to every row of the table.
type referrers map[uuid.UUID]map[uuid.UUID]struct{}

// add records that row refers to each of targets. A nil target is skipped.
func (r referrers) add(row uuid.UUID, targets ...*uuid.UUID) {
	for _, target := range targets {
		if target == nil {
			continue
		}
		rows, ok := r[*target]
		if !ok {
			rows = make(map[uuid.UUID]struct{})
			r[*target] = rows
		}
		rows[row] = struct{}{}
	}
}

// resolveReferring returns the rows of m visible on branch that may refer to
// target: a superset the caller filters. It is resolveAllRows for a lookup by
// reference.
func resolveReferring[T any](m map[branchKey]*T, r referrers, branch domain.BranchID, target uuid.UUID) []*T {
	var rows []*T
	for id := range r[target] {
		if row, _ := resolveRow(m, branch, id); row != nil {
			rows = append(rows, row)
		}
	}
	return rows
}

// mediaReferring is resolveReferring for media rows, whose tombstones are
// marked rather than nil. Callers hold s.mu.
func (s *ReadModelStore) mediaReferring(branch domain.BranchID, target uuid.UUID) []*mediaRow {
	var rows []*mediaRow
	for id := range s.referrers[target] {
		if r := s.mediaWinner(branch, id); r != nil && !r.deleted {
			rows = append(rows, r)
		}
	}
	return rows
}

// familiesListingChild returns the ids of the families whose children on
// branch include personID. Callers hold s.mu.
func (s *ReadModelStore) familiesListingChild(branch domain.BranchID, personID uuid.UUID) []uuid.UUID {
	var families []uuid.UUID
	for id := range s.referrers[personID] {
		if children, ok := resolveBucket(s.familyChildren, branch, id); ok {
			for _, child := range children {
				if child.PersonID == personID {
					families = append(families, id)
					break
				}
			}
		}
	}
	return families
}

// trackMediaShadow records that a non-main branch has a row of its own for a
// media item. Callers hold s.mu.
func (s *ReadModelStore) trackMediaShadow(branch domain.BranchID, id uuid.UUID) {
	if branch == domain.MainBranchID {
		return
	}
	branches, ok := s.mediaShadows[id]
	if !ok {
		branches = make(map[domain.BranchID]struct{})
		s.mediaShadows[id] = branches
	}
	branches[branch] = struct{}{}
}
