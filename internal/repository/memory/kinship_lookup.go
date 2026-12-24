package memory

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Batched kinship lookups (#829): the set-based reads the descendancy and
// relationship services walk a tree with, one call per generation rather than
// one per person. Each resolves the branch overlay exactly as the matching
// single-row read does, and orders its rows the way the SQL backends do.

// GetPedigreeEdgesByPersonIDs retrieves the edges visible on branchID for
// personIDs, ordered by person id.
func (s *ReadModelStore) GetPedigreeEdgesByPersonIDs(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]repository.PedigreeEdge, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	edges := resolveRowsByIDs(s.pedigreeEdges, branchID, personIDs)
	if err := repository.ResolvePedigreeEdgeNames(ctx, s.personsByIDsLocked, branchID, edges); err != nil {
		return nil, err
	}
	return edges, nil
}

// GetFamiliesForPersons retrieves every family visible on branchID in which any
// of personIDs is a partner, each once, ordered by id.
func (s *ReadModelStore) GetFamiliesForPersons(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]repository.FamilyReadModel, error) {
	if len(personIDs) == 0 {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	wanted := make(map[uuid.UUID]bool, len(personIDs))
	for _, id := range personIDs {
		wanted[id] = true
	}
	isWanted := func(id *uuid.UUID) bool { return id != nil && wanted[*id] }

	var results []repository.FamilyReadModel
	seen := make(map[uuid.UUID]bool)
	for id := range wanted {
		for _, f := range resolveReferring(s.families, s.referrers, branchID, id) {
			if !seen[f.ID] && (isWanted(f.Partner1ID) || isWanted(f.Partner2ID)) {
				seen[f.ID] = true
				results = append(results, *f)
			}
		}
	}
	slices.SortFunc(results, func(a, b repository.FamilyReadModel) int {
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	return s.withFamilyNames(ctx, branchID, results)
}

// GetFamilyChildrenByFamilyIDs retrieves the child links visible on branchID of
// every family in familyIDs, ordered by family id and then compareFamilyChild.
func (s *ReadModelStore) GetFamilyChildrenByFamilyIDs(ctx context.Context, branchID domain.BranchID, familyIDs []uuid.UUID) ([]repository.FamilyChildReadModel, error) {
	if len(familyIDs) == 0 {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	sorted := slices.Clone(familyIDs)
	slices.SortFunc(sorted, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	sorted = slices.Compact(sorted)

	var results []repository.FamilyChildReadModel
	for _, familyID := range sorted {
		children, _ := resolveBucket(s.familyChildren, branchID, familyID)
		results = append(results, children...)
	}
	if err := repository.ResolveFamilyChildNames(ctx, s.personsByIDsLocked, branchID, results); err != nil {
		return nil, err
	}
	slices.SortStableFunc(results, repository.CompareFamilyChildren)
	return results, nil
}

// GetChildFamiliesByPersonIDs retrieves the primary child family visible on
// branchID for each person in personIDs, ordered per person by
// CompareChildFamilies. Persons with no child family are absent.
func (s *ReadModelStore) GetChildFamiliesByPersonIDs(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) (map[uuid.UUID]repository.FamilyReadModel, error) {
	if len(personIDs) == 0 {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	wanted := make(map[uuid.UUID]bool, len(personIDs))
	for _, id := range personIDs {
		wanted[id] = true
	}

	type candidate struct {
		family *repository.FamilyReadModel
		rel    domain.ChildRelationType
	}
	best := make(map[uuid.UUID]candidate, len(wanted))
	for familyID, children := range resolveAllBuckets(s.familyChildren, branchID) {
		var resolvedFam *repository.FamilyReadModel
		famChecked := false
		for _, child := range children {
			if !wanted[child.PersonID] {
				continue
			}
			if !famChecked {
				famChecked = true
				if f, ok := resolveRow(s.families, branchID, familyID); ok {
					resolvedFam = f
				}
			}
			if resolvedFam == nil {
				continue
			}
			var edge *repository.PedigreeEdge
			if resolvedEdge, ok := resolveRow(s.pedigreeEdges, branchID, child.PersonID); ok {
				edge = resolvedEdge
			}
			cur, hasCur := best[child.PersonID]
			if !hasCur || repository.CompareChildFamilies(resolvedFam, child.RelationshipType, cur.family, cur.rel, edge) < 0 {
				best[child.PersonID] = candidate{family: resolvedFam, rel: child.RelationshipType}
			}
		}
	}
	if len(best) == 0 {
		return map[uuid.UUID]repository.FamilyReadModel{}, nil
	}

	unique := make([]repository.FamilyReadModel, 0, len(best))
	idxByID := make(map[uuid.UUID]int, len(best))
	for _, c := range best {
		if _, exists := idxByID[c.family.ID]; !exists {
			idxByID[c.family.ID] = len(unique)
			unique = append(unique, *c.family)
		}
	}
	if err := repository.ResolveFamilyNames(ctx, s.personsByIDsLocked, branchID, unique); err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]repository.FamilyReadModel, len(best))
	for personID, c := range best {
		out[personID] = unique[idxByID[c.family.ID]]
	}
	return out, nil
}
