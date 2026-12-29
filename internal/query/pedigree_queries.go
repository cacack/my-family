package query

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// PedigreeService provides pedigree (ancestor tree) queries.
type PedigreeService struct {
	readStore repository.ReadModelStore
}

// NewPedigreeService creates a new pedigree query service.
func NewPedigreeService(readStore repository.ReadModelStore) *PedigreeService {
	return &PedigreeService{readStore: readStore}
}

// PedigreeNode represents a person in the pedigree tree.
type PedigreeNode struct {
	ID         uuid.UUID       `json:"id"`
	GivenName  string          `json:"given_name"`
	Surname    string          `json:"surname"`
	Gender     string          `json:"gender,omitempty"`
	BirthDate  *domain.GenDate `json:"birth_date,omitempty"`
	BirthPlace *string         `json:"birth_place,omitempty"`
	DeathDate  *domain.GenDate `json:"death_date,omitempty"`
	DeathPlace *string         `json:"death_place,omitempty"`
	Generation int             `json:"generation"`
	Living     bool            `json:"living"`             // living rule verdict today (ADR-008 §1)
	Private    bool            `json:"private,omitempty"`  // record marked private (ADR-008 §2)
	Redacted   bool            `json:"redacted,omitempty"` // placeholder for a protected person (ADR-008 §3)
	Father     *PedigreeNode   `json:"father,omitempty"`
	Mother     *PedigreeNode   `json:"mother,omitempty"`
}

// PedigreeResult contains the pedigree tree for a person.
type PedigreeResult struct {
	Root           *PedigreeNode `json:"root"`
	TotalAncestors int           `json:"total_ancestors"`
	MaxGeneration  int           `json:"max_generation"`
}

// GetPedigreeInput contains options for retrieving a pedigree.
type GetPedigreeInput struct {
	PersonID       uuid.UUID
	MaxGenerations int             // Maximum generations to traverse (default 5)
	BranchID       domain.BranchID // Branch scope; zero value = MainBranchID (main line)
}

// GetPedigree returns the ancestor tree for a person.
func (s *PedigreeService) GetPedigree(ctx context.Context, input GetPedigreeInput) (*PedigreeResult, error) {
	// Set default max generations
	maxGen := input.MaxGenerations
	if maxGen <= 0 {
		maxGen = 5
	}
	if maxGen > 10 {
		maxGen = 10 // Hard limit to prevent excessive recursion
	}

	// Get the root person
	person, err := s.readStore.GetPerson(ctx, input.BranchID, input.PersonID)
	if err != nil {
		return nil, err
	}
	if person == nil {
		return nil, ErrNotFound
	}

	// Read the ancestors a generation at a time, then build the tree from them
	ancestry, err := s.loadAncestry(ctx, input.BranchID, person, maxGen)
	if err != nil {
		return nil, err
	}
	visited := make(map[uuid.UUID]bool)
	root := ancestry.buildNode(input.PersonID, 0, maxGen, visited, livingCutoff(ctx))

	// Count total ancestors and max generation
	totalAncestors := 0
	maxGenReached := 0
	countAncestors(root, &totalAncestors, &maxGenReached)

	return &PedigreeResult{
		Root:           root,
		TotalAncestors: totalAncestors,
		MaxGeneration:  maxGenReached,
	}, nil
}

// ancestry holds the people and pedigree edges a pedigree walk reads.
type ancestry struct {
	people map[uuid.UUID]*repository.PersonReadModel
	edges  map[uuid.UUID]*repository.PedigreeEdge
}

// loadAncestry reads root's ancestors up to maxGen generations within the
// given branch, one batch of edges and one of people per generation, so the
// privacy checks behind them cost reads per generation, not per person
// (#1494). A failed read is returned, naming the generation, rather than
// cutting the tree short.
func (s *PedigreeService) loadAncestry(ctx context.Context, branchID domain.BranchID, root *repository.PersonReadModel, maxGen int) (ancestry, error) {
	a := ancestry{
		people: map[uuid.UUID]*repository.PersonReadModel{root.ID: root},
		edges:  make(map[uuid.UUID]*repository.PedigreeEdge),
	}
	seen := map[uuid.UUID]bool{root.ID: true}
	level := []uuid.UUID{root.ID}
	for gen := 0; gen < maxGen && len(level) > 0; gen++ {
		edges, err := s.readStore.GetPedigreeEdgesByPersonIDs(ctx, branchID, level)
		if err != nil {
			return ancestry{}, fmt.Errorf("read pedigree edges for generation %d: %w", gen, err)
		}
		var next []uuid.UUID
		for i := range edges {
			a.edges[edges[i].PersonID] = &edges[i]
			for _, id := range []*uuid.UUID{edges[i].FatherID, edges[i].MotherID} {
				if id != nil && !seen[*id] {
					seen[*id] = true
					next = append(next, *id)
				}
			}
		}
		if len(next) == 0 {
			break
		}
		people, err := s.readStore.GetPersonsByIDs(ctx, branchID, next)
		if err != nil {
			return ancestry{}, fmt.Errorf("read ancestors for generation %d: %w", gen+1, err)
		}
		for i := range people {
			a.people[people[i].ID] = &people[i]
		}
		level = next
	}
	return a, nil
}

// buildNode recursively builds a pedigree node and its ancestors from the
// loaded ancestry, judging the living rule against cutoff (see livingCutoff).
func (a ancestry) buildNode(personID uuid.UUID, generation, maxGen int, visited map[uuid.UUID]bool, cutoff time.Time) *PedigreeNode {
	// Check if we've already visited this person (cycle detection)
	if visited[personID] {
		return nil
	}
	visited[personID] = true

	person := a.people[personID]
	if person == nil {
		return nil
	}

	node := &PedigreeNode{
		ID:         person.ID,
		GivenName:  person.GivenName,
		Surname:    person.Surname,
		Generation: generation,
		Living:     person.LivingFacts().IsLiving(cutoff),
		Private:    person.Restriction.IsPrivate(),
		Redacted:   person.Visibility != repository.Visible,
	}

	// Set optional fields
	if person.Gender != "" {
		node.Gender = string(person.Gender)
	}
	if person.BirthDateRaw != "" {
		bd := domain.ParseGenDate(person.BirthDateRaw)
		node.BirthDate = &bd
	}
	if person.BirthPlace != "" {
		node.BirthPlace = &person.BirthPlace
	}
	if person.DeathDateRaw != "" {
		dd := domain.ParseGenDate(person.DeathDateRaw)
		node.DeathDate = &dd
	}
	if person.DeathPlace != "" {
		node.DeathPlace = &person.DeathPlace
	}

	// Don't recurse beyond max generations
	if generation >= maxGen {
		return node
	}

	edge := a.edges[personID]
	if edge == nil {
		return node
	}

	// Recursively build father's ancestors
	if edge.FatherID != nil {
		node.Father = a.buildNode(*edge.FatherID, generation+1, maxGen, visited, cutoff)
	}

	// Recursively build mother's ancestors
	if edge.MotherID != nil {
		node.Mother = a.buildNode(*edge.MotherID, generation+1, maxGen, visited, cutoff)
	}

	return node
}

// countAncestors counts total ancestors and finds max generation in the tree.
func countAncestors(node *PedigreeNode, total *int, maxGen *int) {
	if node == nil {
		return
	}

	if node.Generation > *maxGen {
		*maxGen = node.Generation
	}

	if node.Father != nil {
		*total++
		countAncestors(node.Father, total, maxGen)
	}
	if node.Mother != nil {
		*total++
		countAncestors(node.Mother, total, maxGen)
	}
}

// GetAncestors returns a flat list of ancestors up to a certain generation within the given branch.
// This is useful for simpler queries that don't need the tree structure.
func (s *PedigreeService) GetAncestors(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, maxGen int) ([]Person, error) {
	if maxGen <= 0 {
		maxGen = 5
	}
	if maxGen > 10 {
		maxGen = 10
	}

	var ancestors []Person
	visited := make(map[uuid.UUID]bool)

	s.collectAncestors(ctx, branchID, personID, 0, maxGen, visited, livingCutoff(ctx), &ancestors)

	return ancestors, nil
}

// collectAncestors recursively collects ancestors into a flat list within the given branch.
func (s *PedigreeService) collectAncestors(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, generation, maxGen int, visited map[uuid.UUID]bool, cutoff time.Time, ancestors *[]Person) {
	if generation >= maxGen {
		return
	}
	if visited[personID] {
		return
	}
	visited[personID] = true

	edge, err := s.readStore.GetPedigreeEdge(ctx, branchID, personID)
	if err != nil || edge == nil {
		return
	}

	// Add father if exists
	if edge.FatherID != nil {
		father, err := s.readStore.GetPerson(ctx, branchID, *edge.FatherID)
		if err == nil && father != nil {
			*ancestors = append(*ancestors, convertReadModelToPerson(*father, cutoff))
			s.collectAncestors(ctx, branchID, *edge.FatherID, generation+1, maxGen, visited, cutoff, ancestors)
		}
	}

	// Add mother if exists
	if edge.MotherID != nil {
		mother, err := s.readStore.GetPerson(ctx, branchID, *edge.MotherID)
		if err == nil && mother != nil {
			*ancestors = append(*ancestors, convertReadModelToPerson(*mother, cutoff))
			s.collectAncestors(ctx, branchID, *edge.MotherID, generation+1, maxGen, visited, cutoff, ancestors)
		}
	}
}
