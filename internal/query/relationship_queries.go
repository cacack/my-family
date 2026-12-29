package query

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// RelationshipService provides relationship calculation queries between two people.
type RelationshipService struct {
	readStore       repository.ReadModelStore
	pedigreeService *PedigreeService
}

// NewRelationshipService creates a new relationship query service.
func NewRelationshipService(readStore repository.ReadModelStore) *RelationshipService {
	return &RelationshipService{
		readStore:       readStore,
		pedigreeService: NewPedigreeService(readStore),
	}
}

// RelationshipPathNode represents a person in a relationship path with their
// display name and privacy marks.
type RelationshipPathNode struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"` // Display name (e.g., "John Smith")
	PersonMarks
}

// pathNode returns p as a node of a relationship path.
func pathNode(p Person) RelationshipPathNode {
	return RelationshipPathNode{
		ID:          p.ID,
		Name:        personDisplayName(p),
		PersonMarks: PersonMarks{Living: p.Living, Private: p.Private, Redacted: p.Redacted},
	}
}

// RelationshipPath represents a single path of relationship through a common ancestor.
type RelationshipPath struct {
	Name                string                 `json:"name"`                  // Human-readable relationship name (e.g., "1st cousin")
	PathFromA           []RelationshipPathNode `json:"path_from_a"`           // Path from PersonA to common ancestor
	PathFromB           []RelationshipPathNode `json:"path_from_b"`           // Path from PersonB to common ancestor
	CommonAncestor      *Person                `json:"common_ancestor"`       // The lowest common ancestor
	GenerationDistanceA int                    `json:"generation_distance_a"` // Generations from A to common ancestor
	GenerationDistanceB int                    `json:"generation_distance_b"` // Generations from B to common ancestor
}

// RelationshipResult contains the complete relationship analysis between two people.
type RelationshipResult struct {
	PersonA   *Person            `json:"person_a"`
	PersonB   *Person            `json:"person_b"`
	Paths     []RelationshipPath `json:"paths"`
	IsRelated bool               `json:"is_related"`
	Summary   string             `json:"summary"` // Human-readable summary
}

// ancestorInfo stores information about an ancestor for LCA calculation.
type ancestorInfo struct {
	person     Person
	generation int
	path       []RelationshipPathNode // Path from the starting person to this ancestor
	parents    []uuid.UUID            // This ancestor's parents in the map; nil past the search depth
}

// maxGenerations is the limit for ancestor search to prevent excessive recursion.
const maxRelationshipGenerations = 15

// GetRelationship calculates the relationship between two people on branchID's
// view of the tree (#829): both persons and every pedigree edge walked resolve
// through the branch overlay, so a relationship the branch asserts (or removes)
// is the one reported. The zero value (MainBranchID) reads the mainline. A
// private person the caller may not see is not found, as on their own page
// (ADR-008 §3).
func (s *RelationshipService) GetRelationship(ctx context.Context, branchID domain.BranchID, personID1, personID2 uuid.UUID) (*RelationshipResult, error) {
	cutoff := livingCutoff(ctx)

	// Get person A
	personARM, err := s.readStore.GetPerson(ctx, branchID, personID1)
	if err != nil {
		return nil, err
	}
	if personARM == nil || personARM.Visibility == repository.Hidden {
		return nil, ErrNotFound
	}
	personA := convertReadModelToPerson(*personARM, cutoff)

	// Get person B
	personBRM, err := s.readStore.GetPerson(ctx, branchID, personID2)
	if err != nil {
		return nil, err
	}
	if personBRM == nil || personBRM.Visibility == repository.Hidden {
		return nil, ErrNotFound
	}
	personB := convertReadModelToPerson(*personBRM, cutoff)

	result := &RelationshipResult{
		PersonA: &personA,
		PersonB: &personB,
		Paths:   []RelationshipPath{},
	}

	// Handle same person case
	if personID1 == personID2 {
		node := pathNode(personA)
		result.IsRelated = true
		result.Summary = "same person"
		result.Paths = []RelationshipPath{{
			Name:                "self",
			PathFromA:           []RelationshipPathNode{node},
			PathFromB:           []RelationshipPathNode{node},
			GenerationDistanceA: 0,
			GenerationDistanceB: 0,
		}}
		return result, nil
	}

	// Build ancestor maps for both persons with paths. Each map holds its
	// person at generation 0, so a direct line (one person an ancestor of the
	// other) is just a common ancestor that is one of the two people.
	ancestorsA, err := s.buildAncestorMap(ctx, branchID, personA, cutoff)
	if err != nil {
		return nil, err
	}
	ancestorsB, err := s.buildAncestorMap(ctx, branchID, personB, cutoff)
	if err != nil {
		return nil, err
	}

	// One path per lowest common ancestor. Keying on the ancestor means no two
	// paths share one, and because A or B count as common ancestors when on the
	// other's line, every ancestor whose shortest route runs through them is
	// filtered out as not lowest, and each kept path takes a route around them:
	// no path passes through A or B except at its endpoints (#910).
	for _, ca := range s.findCommonAncestors(ancestorsA, ancestorsB) {
		infoA := ancestorsA[ca.person.ID]
		infoB := ancestorsB[ca.person.ID]

		path := RelationshipPath{
			PathFromA:           routeAroundOthers(ancestorsA, ancestorsB, ca.person.ID),
			PathFromB:           routeAroundOthers(ancestorsB, ancestorsA, ca.person.ID),
			CommonAncestor:      &ca.person,
			GenerationDistanceA: infoA.generation,
			GenerationDistanceB: infoB.generation,
		}
		path.Name = s.getRelationshipName(infoA.generation, infoB.generation)
		result.Paths = append(result.Paths, path)
	}

	// Set overall result
	result.IsRelated = len(result.Paths) > 0
	if result.IsRelated {
		result.Summary = s.buildSummary(result.Paths)
	} else {
		result.Summary = "not related"
	}

	return result, nil
}

// personDisplayName returns a display name for a person.
func personDisplayName(p Person) string {
	name := domain.JoinFullName(p.GivenName, p.Surname)
	if name == "" {
		return "Unknown"
	}
	return name
}

// buildAncestorMap builds a map of the person (at generation 0) and all their
// ancestors with their generation distance and path, walking branchID's
// pedigree one generation at a time.
//
// Each generation costs two set-based reads whatever its size — the frontier's
// pedigree edges, then the parents not yet seen (#829) — rather than two reads
// per ancestor. Breadth-first order also means every ancestor is recorded at its
// shortest distance; within a generation the frontier keeps father-before-mother
// order, so where two equally short paths reach one ancestor (pedigree collapse)
// the paternal one is kept.
func (s *RelationshipService) buildAncestorMap(ctx context.Context, branchID domain.BranchID, person Person, cutoff time.Time) (map[uuid.UUID]ancestorInfo, error) {
	selfPath := []RelationshipPathNode{pathNode(person)}
	ancestors := map[uuid.UUID]ancestorInfo{person.ID: {person: person, generation: 0, path: selfPath}}
	seen := map[uuid.UUID]bool{person.ID: true}

	type frontierNode struct {
		id   uuid.UUID
		path []RelationshipPathNode
	}
	frontier := []frontierNode{{id: person.ID, path: selfPath}}

	for generation := 0; generation < maxRelationshipGenerations && len(frontier) > 0; generation++ {
		frontierIDs := make([]uuid.UUID, len(frontier))
		for i, node := range frontier {
			frontierIDs[i] = node.id
		}
		edges, err := s.readStore.GetPedigreeEdgesByPersonIDs(ctx, branchID, frontierIDs)
		if err != nil {
			return nil, err
		}
		edgeOf := make(map[uuid.UUID]repository.PedigreeEdge, len(edges))
		for _, edge := range edges {
			edgeOf[edge.PersonID] = edge
		}

		// The parents this generation discovers, in frontier order (father first).
		type discovery struct {
			parentID uuid.UUID
			child    frontierNode
		}
		var found []discovery
		var parentIDs []uuid.UUID
		for _, node := range frontier {
			edge, ok := edgeOf[node.id]
			if !ok {
				continue
			}
			for _, parentID := range []*uuid.UUID{edge.FatherID, edge.MotherID} {
				if parentID == nil || seen[*parentID] {
					continue
				}
				seen[*parentID] = true
				found = append(found, discovery{parentID: *parentID, child: node})
				parentIDs = append(parentIDs, *parentID)
			}
		}

		parents, err := s.readStore.GetPersonsByIDs(ctx, branchID, parentIDs)
		if err != nil {
			return nil, err
		}
		parentByID := make(map[uuid.UUID]Person, len(parents))
		for _, p := range parents {
			parentByID[p.ID] = convertReadModelToPerson(p, cutoff)
		}

		next := make([]frontierNode, 0, len(found))
		for _, d := range found {
			parent, ok := parentByID[d.parentID]
			if !ok {
				// The edge names a person this view cannot see (deleted on the
				// branch, say): the line stops here, as it does in the pedigree.
				continue
			}
			path := make([]RelationshipPathNode, len(d.child.path), len(d.child.path)+1)
			copy(path, d.child.path)
			path = append(path, pathNode(parent))
			ancestors[parent.ID] = ancestorInfo{person: parent, generation: generation + 1, path: path}
			next = append(next, frontierNode{id: parent.ID, path: path})
		}

		// Record each frontier person's visible parents, including ones an
		// earlier generation already reached, for filterToLowestCommonAncestors.
		for _, node := range frontier {
			edge, ok := edgeOf[node.id]
			if !ok {
				continue
			}
			info := ancestors[node.id]
			for _, parentID := range []*uuid.UUID{edge.FatherID, edge.MotherID} {
				if parentID == nil {
					continue
				}
				if _, visible := ancestors[*parentID]; visible {
					info.parents = append(info.parents, *parentID)
				}
			}
			ancestors[node.id] = info
		}
		frontier = next
	}

	return ancestors, nil
}

// findCommonAncestors finds common ancestors between two ancestor maps.
// Returns the lowest common ancestors (smallest total generation distance).
func (s *RelationshipService) findCommonAncestors(ancestorsA, ancestorsB map[uuid.UUID]ancestorInfo) []ancestorInfo {
	var common []ancestorInfo

	for id, infoA := range ancestorsA {
		if infoB, ok := ancestorsB[id]; ok {
			// This is a common ancestor
			common = append(common, ancestorInfo{
				person:     infoA.person,
				generation: infoA.generation + infoB.generation, // Total distance for sorting
			})
		}
	}

	// The map walk above has no order, and callers show Paths[0] as the main
	// chain, so the order is fixed here (#974):
	//  1. smallest total generation distance first;
	//  2. on a tie, a direct line (A or B is itself the common ancestor) first;
	//  3. then by common ancestor ID, so every remaining tie has one answer.
	isDirect := func(ca ancestorInfo) bool {
		return ancestorsA[ca.person.ID].generation == 0 || ancestorsB[ca.person.ID].generation == 0
	}
	slices.SortFunc(common, func(x, y ancestorInfo) int {
		if c := cmp.Compare(x.generation, y.generation); c != 0 {
			return c
		}
		if dx, dy := isDirect(x), isDirect(y); dx != dy {
			if dx {
				return -1
			}
			return 1
		}
		return bytes.Compare(x.person.ID[:], y.person.ID[:])
	})

	// Keep only the lowest common ancestors (filter out ancestors of common ancestors)
	return s.filterToLowestCommonAncestors(common, ancestorsA, ancestorsB)
}

// filterToLowestCommonAncestors drops each common ancestor Y whose kinship is
// only that of a nearer common ancestor carried further back. Y is dropped when
//   - one person is the other's ancestor and lies on a shortest route to Y from
//     both, since the search does not walk past A or B (#910); or
//   - every shortest route to Y, from both people, runs through some other
//     common ancestor.
//
// Under pedigree collapse Y stays when either person reaches it by a shortest
// route that avoids the nearer common ancestors, whether that route is shorter
// than the one through them or ties with it (#975).
func (s *RelationshipService) filterToLowestCommonAncestors(common []ancestorInfo, ancestorsA, ancestorsB map[uuid.UUID]ancestorInfo) []ancestorInfo {
	if len(common) <= 1 {
		return common
	}

	// A direct line: the side whose person is the other's ancestor, with that
	// person's generation from the other side.
	type directLine struct {
		upper, lower map[uuid.UUID]ancestorInfo
		gen          int
	}
	var direct []directLine
	if info, ok := ancestorsA[startOf(ancestorsB)]; ok {
		direct = append(direct, directLine{upper: ancestorsB, lower: ancestorsA, gen: info.generation})
	}
	if info, ok := ancestorsB[startOf(ancestorsA)]; ok {
		direct = append(direct, directLine{upper: ancestorsA, lower: ancestorsB, gen: info.generation})
	}

	filtered := make([]ancestorInfo, 0, len(common))
	for _, ca := range common {
		y := ca.person.ID
		hidden := false
		for _, d := range direct {
			if d.upper[y].generation > 0 && d.gen+d.upper[y].generation <= d.lower[y].generation {
				hidden = true
			}
		}
		if !hidden {
			hidden = shortestRoute(ancestorsA, y, otherCommonAncestors(ancestorsA, ancestorsB, y)) == nil &&
				shortestRoute(ancestorsB, y, otherCommonAncestors(ancestorsB, ancestorsA, y)) == nil
		}
		if !hidden {
			filtered = append(filtered, ca)
		}
	}
	return filtered
}

// startOf returns the person an ancestor map was built for.
func startOf(ancestors map[uuid.UUID]ancestorInfo) uuid.UUID {
	for id, info := range ancestors {
		if info.generation == 0 {
			return id
		}
	}
	return uuid.Nil
}

// otherCommonAncestors returns the common ancestors of the two maps other than
// target and the person ancestors was built for.
func otherCommonAncestors(ancestors, other map[uuid.UUID]ancestorInfo, target uuid.UUID) map[uuid.UUID]bool {
	start := startOf(ancestors)
	avoid := make(map[uuid.UUID]bool)
	for id := range ancestors {
		if _, common := other[id]; common && id != target && id != start {
			avoid[id] = true
		}
	}
	return avoid
}

// shortestRoute returns a shortest path (of target's recorded generation) from
// the ancestor map's person to target that passes through none of avoid, or nil
// when there is none; a route always passes through its starting person.
// Within a generation it keeps the father-first order of buildAncestorMap.
func shortestRoute(ancestors map[uuid.UUID]ancestorInfo, target uuid.UUID, avoid map[uuid.UUID]bool) []RelationshipPathNode {
	info, ok := ancestors[target]
	if !ok || len(info.path) == 0 {
		return nil
	}
	start := info.path[0].ID
	if avoid[start] || avoid[target] {
		return nil
	}
	child := make(map[uuid.UUID]uuid.UUID)
	layer := []uuid.UUID{start}
	for gen := 1; gen <= info.generation; gen++ {
		var next []uuid.UUID
		for _, id := range layer {
			for _, parent := range ancestors[id].parents {
				if _, seen := child[parent]; seen || avoid[parent] || ancestors[parent].generation != gen {
					continue
				}
				child[parent] = id
				next = append(next, parent)
			}
		}
		layer = next
	}
	if _, reached := child[target]; !reached && target != start {
		return nil
	}

	path := make([]RelationshipPathNode, info.generation+1)
	for i, id := info.generation, target; i >= 0; i, id = i-1, child[id] {
		path[i] = pathNode(ancestors[id].person)
	}
	return path
}

// routeAroundOthers returns ancestors' path to the common ancestor ca,
// preferring a shortest route that avoids every other common ancestor, then one
// that avoids the other person (#910), then the recorded one. Under pedigree
// collapse with tied routes, this keeps the path to an outer ancestor from
// running through the inner one that would otherwise hide it (#975).
func routeAroundOthers(ancestors, other map[uuid.UUID]ancestorInfo, ca uuid.UUID) []RelationshipPathNode {
	if path := shortestRoute(ancestors, ca, otherCommonAncestors(ancestors, other, ca)); path != nil {
		return path
	}
	if otherPerson := startOf(other); otherPerson != ca {
		if path := shortestRoute(ancestors, ca, map[uuid.UUID]bool{otherPerson: true}); path != nil {
			return path
		}
	}
	return ancestors[ca].path
}

// getRelationshipName returns the human-readable relationship name based on generation distances.
// The name describes what PersonB is to PersonA (e.g., "PersonB is PersonA's parent").
// genA = generations from PersonA to common ancestor
// genB = generations from PersonB to common ancestor
func (s *RelationshipService) getRelationshipName(genA, genB int) string {
	// Direct line cases
	if genA == 0 && genB == 0 {
		return "self"
	}

	// A is an ancestor of B (genA=0): PersonB is PersonA's descendant
	if genA == 0 {
		return s.getDescendantName(genB)
	}

	// B is an ancestor of A (genB=0): PersonB is PersonA's ancestor
	if genB == 0 {
		return s.getAncestorName(genA)
	}

	// Siblings: both at generation 1 from common ancestor
	if genA == 1 && genB == 1 {
		return "sibling"
	}

	// Uncle/Aunt: PersonB is 1 gen from LCA, PersonA is 2 gens (PersonB is PersonA's uncle/aunt)
	// Nephew/Niece: PersonB is 2 gens from LCA, PersonA is 1 gen (PersonB is PersonA's nephew/niece)
	if genA == 2 && genB == 1 {
		return "uncle/aunt"
	}
	if genA == 1 && genB == 2 {
		return "nephew/niece"
	}

	// Grand-uncle/aunt: PersonB is 1 gen from LCA, PersonA is 3+ gens
	// genA=3, genB=1 -> grand-uncle/aunt (grandparent's sibling)
	// genA=4, genB=1 -> great-grand-uncle/aunt (great-grandparent's sibling)
	// Grand-nephew/niece: PersonB is 3+ gens from LCA, PersonA is 1 gen
	if genB == 1 && genA > 2 {
		return s.getGreatPrefix(genA-3) + "grand-uncle/aunt"
	}
	if genA == 1 && genB > 2 {
		return s.getGreatPrefix(genB-3) + "grand-nephew/niece"
	}

	// Cousins
	// Cousin degree = min(genA, genB) - 1
	// Removed = |genA - genB|
	minGen := genA
	if genB < minGen {
		minGen = genB
	}

	degree := minGen - 1
	removed := genA - genB
	if removed < 0 {
		removed = -removed
	}

	return s.getCousinName(degree, removed)
}

// getAncestorName returns the name for an ancestor at the given generation.
func (s *RelationshipService) getAncestorName(gen int) string {
	switch gen {
	case 1:
		return "parent"
	case 2:
		return "grandparent"
	default:
		return s.getGreatPrefix(gen-2) + "grandparent"
	}
}

// getDescendantName returns the name for a descendant at the given generation.
func (s *RelationshipService) getDescendantName(gen int) string {
	switch gen {
	case 1:
		return "child"
	case 2:
		return "grandchild"
	default:
		return s.getGreatPrefix(gen-2) + "grandchild"
	}
}

// getGreatPrefix returns the "great-" prefix for a given count.
func (s *RelationshipService) getGreatPrefix(count int) string {
	if count <= 0 {
		return ""
	}
	if count == 1 {
		return "great-"
	}
	if count == 2 {
		return "great-great-"
	}
	// For 3+, use ordinal: "3rd great-", "4th great-", etc.
	return fmt.Sprintf("%s great-", s.ordinal(count))
}

// getCousinName returns the name for a cousin relationship.
func (s *RelationshipService) getCousinName(degree, removed int) string {
	if degree <= 0 {
		return "related"
	}

	ordinalDegree := s.ordinal(degree)

	if removed == 0 {
		return ordinalDegree + " cousin"
	}

	removedStr := "once"
	if removed == 2 {
		removedStr = "twice"
	} else if removed == 3 {
		removedStr = "thrice"
	} else if removed > 3 {
		removedStr = fmt.Sprintf("%d times", removed)
	}

	return fmt.Sprintf("%s cousin %s removed", ordinalDegree, removedStr)
}

// ordinal returns the ordinal string for a number (1st, 2nd, 3rd, etc.).
func (s *RelationshipService) ordinal(n int) string {
	suffix := "th"
	switch n % 10 {
	case 1:
		if n%100 != 11 {
			suffix = "st"
		}
	case 2:
		if n%100 != 12 {
			suffix = "nd"
		}
	case 3:
		if n%100 != 13 {
			suffix = "rd"
		}
	}
	return fmt.Sprintf("%d%s", n, suffix)
}

// buildSummary creates a human-readable summary of the relationship.
func (s *RelationshipService) buildSummary(paths []RelationshipPath) string {
	if len(paths) == 0 {
		return "not related"
	}

	if len(paths) == 1 {
		return paths[0].Name
	}

	// Multiple paths - summarize uniquely
	names := make([]string, 0, len(paths))
	seen := make(map[string]bool)
	for _, p := range paths {
		if !seen[p.Name] {
			names = append(names, p.Name)
			seen[p.Name] = true
		}
	}

	if len(names) == 1 {
		return fmt.Sprintf("%s (via %d paths)", names[0], len(paths))
	}

	return strings.Join(names, "; ")
}
