package query

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// TreeService provides unified interactive tree (hourglass: ancestors, siblings,
// spouses, and descendants) queries.
type TreeService struct {
	readStore repository.ReadModelStore
}

// NewTreeService creates a new unified tree query service.
func NewTreeService(readStore repository.ReadModelStore) *TreeService {
	return &TreeService{readStore: readStore}
}

// TreeNode represents a person in the unified interactive family tree.
type TreeNode struct {
	ID            uuid.UUID       `json:"id"`
	GivenName     string          `json:"given_name"`
	Surname       string          `json:"surname"`
	Gender        string          `json:"gender,omitempty"`
	BirthDate     *domain.GenDate `json:"birth_date,omitempty"`
	BirthPlace    *string         `json:"birth_place,omitempty"`
	DeathDate     *domain.GenDate `json:"death_date,omitempty"`
	DeathPlace    *string         `json:"death_place,omitempty"`
	Generation    int             `json:"generation"`
	Living        bool            `json:"living"`             // living rule verdict today (ADR-008 §1)
	Private       bool            `json:"private,omitempty"`  // record marked private (ADR-008 §2)
	Redacted      bool            `json:"redacted,omitempty"` // placeholder for a protected person (ADR-008 §3)
	ChildFamilyID *uuid.UUID      `json:"child_family_id,omitempty"`
	HasFather     bool            `json:"has_father,omitempty"`
	HasMother     bool            `json:"has_mother,omitempty"`
	Father        *TreeNode       `json:"father,omitempty"`
	Mother        *TreeNode       `json:"mother,omitempty"`
	FamilyID      *uuid.UUID      `json:"family_id,omitempty"`
	Spouses       []SpouseInfo    `json:"spouses,omitempty"`
	Children      []*TreeNode     `json:"children,omitempty"`
}

// TreeResult contains the unified family tree around a focus person.
type TreeResult struct {
	Root                    *TreeNode   `json:"root"`
	Siblings                []*TreeNode `json:"siblings,omitempty"`
	TotalAncestors          int         `json:"total_ancestors"`
	TotalDescendants        int         `json:"total_descendants"`
	MaxAncestorGeneration   int         `json:"max_ancestor_generation"`
	MaxDescendantGeneration int         `json:"max_descendant_generation"`
}

// GetTreeInput contains options for retrieving a unified family tree.
type GetTreeInput struct {
	PersonID       uuid.UUID
	MaxGenerations int             // Maximum generations to traverse up and down (default 4, max 10)
	BranchID       domain.BranchID // Branch scope; zero value = MainBranchID (main line)
}

// GetTree returns the unified family tree (ancestors, siblings, spouses, and
// descendants) for a person on input.BranchID's view of the tree.
func (s *TreeService) GetTree(ctx context.Context, input GetTreeInput) (*TreeResult, error) {
	maxGen := input.MaxGenerations
	if maxGen <= 0 {
		maxGen = 4
	}
	if maxGen > 10 {
		maxGen = 10
	}

	person, err := s.readStore.GetPerson(ctx, input.BranchID, input.PersonID)
	if err != nil {
		return nil, err
	}
	if person == nil {
		return nil, ErrNotFound
	}

	cutoff := livingCutoff(ctx)
	root := newTreeNode(*person, 0, cutoff)

	// Build ancestors upward from root one generation at a time.
	if err := s.populateAncestors(ctx, input.BranchID, root, maxGen, cutoff); err != nil {
		return nil, err
	}

	// Load siblings from the focus person's parent family, if any.
	siblings, err := s.loadSiblings(ctx, input.BranchID, root, cutoff)
	if err != nil {
		return nil, err
	}

	// Build spouses and descendants downward for root first so lateral sibling
	// branches cannot claim descendants belonging to the focus lineage.
	siblings, err = s.populateDescendants(ctx, input.BranchID, root, siblings, maxGen, cutoff)
	if err != nil {
		return nil, err
	}

	totalAncestors := 0
	maxAncestorGen := 0
	countTreeAncestors(root, &totalAncestors, &maxAncestorGen)

	totalDescendants := 0
	maxDescendantGen := 0
	countTreeDescendants(root, &totalDescendants, &maxDescendantGen)

	return &TreeResult{
		Root:                    root,
		Siblings:                siblings,
		TotalAncestors:          totalAncestors,
		TotalDescendants:        totalDescendants,
		MaxAncestorGeneration:   maxAncestorGen,
		MaxDescendantGeneration: maxDescendantGen,
	}, nil
}

// populateAncestors attaches ChildFamilyID, HasFather, HasMother, and (up to
// maxGen) Father and Mother one generation at a time. Walking breadth-first
// ensures a person reachable along multiple lines (pedigree collapse) appears
// once at the shallowest generation that reaches them, so all of their
// ancestors within maxGen are included while preserving cycle protection.
func (s *TreeService) populateAncestors(
	ctx context.Context,
	branchID domain.BranchID,
	root *TreeNode,
	maxGen int,
	cutoff time.Time,
) error {
	visited := map[uuid.UUID]bool{root.ID: true}
	level := []*TreeNode{root}

	for generation := 0; len(level) > 0; generation++ {
		edgeByID, err := s.markAncestorParents(ctx, branchID, level)
		if err != nil {
			return err
		}
		if generation >= maxGen {
			break
		}
		next, err := s.nextAncestorGeneration(ctx, branchID, level, edgeByID, visited, generation+1, cutoff)
		if err != nil {
			return err
		}
		level = next
	}

	return nil
}

type ancestorClaim struct {
	child    *TreeNode
	parentID uuid.UUID
	isFather bool
}

// markAncestorParents populates ChildFamilyID, HasFather, and HasMother for
// every node in level via batched lookups and returns level's pedigree edges.
func (s *TreeService) markAncestorParents(
	ctx context.Context,
	branchID domain.BranchID,
	level []*TreeNode,
) (map[uuid.UUID]repository.PedigreeEdge, error) {
	levelIDs := make([]uuid.UUID, len(level))
	for i, node := range level {
		levelIDs[i] = node.ID
	}

	childFamilies, err := s.readStore.GetChildFamiliesByPersonIDs(ctx, branchID, levelIDs)
	if err != nil {
		return nil, err
	}

	edges, err := s.readStore.GetPedigreeEdgesByPersonIDs(ctx, branchID, levelIDs)
	if err != nil {
		return nil, err
	}
	edgeByID := make(map[uuid.UUID]repository.PedigreeEdge, len(edges))
	for _, e := range edges {
		edgeByID[e.PersonID] = e
	}

	for _, node := range level {
		applyNodeParentMarks(node, childFamilies, edgeByID)
	}
	return edgeByID, nil
}

func resolveParentMarks(
	personID uuid.UUID,
	childFamilies map[uuid.UUID]repository.FamilyReadModel,
	edgeByID map[uuid.UUID]repository.PedigreeEdge,
) (*uuid.UUID, bool, bool) {
	var childFamilyID *uuid.UUID
	var hasFather, hasMother bool
	edge, hasEdge := edgeByID[personID]
	if cf, hasCF := childFamilies[personID]; hasCF {
		var edgePtr *repository.PedigreeEdge
		if hasEdge {
			edgePtr = &edge
		}
		if edgePtr == nil || repository.ChildFamilyMatchRank(&cf, edgePtr) <= 1 {
			id := cf.ID
			childFamilyID = &id
		}
	}
	if hasEdge {
		hasFather = edge.FatherID != nil
		hasMother = edge.MotherID != nil
	}
	return childFamilyID, hasFather, hasMother
}

func applyNodeParentMarks(
	node *TreeNode,
	childFamilies map[uuid.UUID]repository.FamilyReadModel,
	edgeByID map[uuid.UUID]repository.PedigreeEdge,
) {
	node.ChildFamilyID, node.HasFather, node.HasMother = resolveParentMarks(node.ID, childFamilies, edgeByID)
}

// nextAncestorGeneration resolves and attaches the unvisited Father and Mother
// nodes for level in one batched person read.
func (s *TreeService) nextAncestorGeneration(
	ctx context.Context,
	branchID domain.BranchID,
	level []*TreeNode,
	edgeByID map[uuid.UUID]repository.PedigreeEdge,
	visited map[uuid.UUID]bool,
	generation int,
	cutoff time.Time,
) ([]*TreeNode, error) {
	var claims []ancestorClaim
	var parentIDs []uuid.UUID
	for _, node := range level {
		edge, hasEdge := edgeByID[node.ID]
		if !hasEdge {
			continue
		}
		if edge.FatherID != nil && !visited[*edge.FatherID] {
			visited[*edge.FatherID] = true
			claims = append(claims, ancestorClaim{child: node, parentID: *edge.FatherID, isFather: true})
			parentIDs = append(parentIDs, *edge.FatherID)
		}
		if edge.MotherID != nil && !visited[*edge.MotherID] {
			visited[*edge.MotherID] = true
			claims = append(claims, ancestorClaim{child: node, parentID: *edge.MotherID, isFather: false})
			parentIDs = append(parentIDs, *edge.MotherID)
		}
	}
	if len(parentIDs) == 0 {
		return nil, nil
	}

	parents, err := s.readStore.GetPersonsByIDs(ctx, branchID, parentIDs)
	if err != nil {
		return nil, err
	}
	parentByID := make(map[uuid.UUID]repository.PersonReadModel, len(parents))
	for _, p := range parents {
		parentByID[p.ID] = p
	}

	next := make([]*TreeNode, 0, len(claims))
	for _, c := range claims {
		parent, ok := parentByID[c.parentID]
		if !ok {
			continue
		}
		pNode := newTreeNode(parent, generation, cutoff)
		if c.isFather {
			c.child.Father = pNode
		} else {
			c.child.Mother = pNode
		}
		next = append(next, pNode)
	}
	return next, nil
}

// loadSiblings returns the other visible children of root's parent family,
// ordered by birth date (undated last).
func (s *TreeService) loadSiblings(
	ctx context.Context,
	branchID domain.BranchID,
	root *TreeNode,
	cutoff time.Time,
) ([]*TreeNode, error) {
	if root.ChildFamilyID == nil {
		return nil, nil
	}
	links, err := s.readStore.GetFamilyChildren(ctx, branchID, *root.ChildFamilyID)
	if err != nil {
		return nil, err
	}
	var siblingIDs []uuid.UUID
	for _, link := range links {
		if link.PersonID != root.ID {
			siblingIDs = append(siblingIDs, link.PersonID)
		}
	}
	if len(siblingIDs) == 0 {
		return nil, nil
	}

	persons, err := s.readStore.GetPersonsByIDs(ctx, branchID, siblingIDs)
	if err != nil {
		return nil, err
	}
	personByID := make(map[uuid.UUID]repository.PersonReadModel, len(persons))
	for _, p := range persons {
		personByID[p.ID] = p
	}

	siblings := make([]*TreeNode, 0, len(siblingIDs))
	for _, id := range siblingIDs {
		person, ok := personByID[id]
		if !ok {
			continue
		}
		sib := newTreeNode(person, 0, cutoff)
		famID := *root.ChildFamilyID
		sib.ChildFamilyID = &famID
		sib.HasFather = root.HasFather
		sib.HasMother = root.HasMother
		siblings = append(siblings, sib)
	}
	sort.SliceStable(siblings, func(i, j int) bool {
		return genDateBefore(siblings[i].BirthDate, siblings[j].BirthDate)
	})
	return siblings, nil
}

// populateDescendants populates spouses and descendants one generation at a
// time for root first, reserving every descendant of the focus lineage in
// visited, and then populates lateral sibling branches so shared descendants
// remain under root and are counted in TotalDescendants.
func (s *TreeService) populateDescendants(
	ctx context.Context,
	branchID domain.BranchID,
	root *TreeNode,
	siblings []*TreeNode,
	maxGen int,
	cutoff time.Time,
) ([]*TreeNode, error) {
	visited := map[uuid.UUID]bool{root.ID: true}
	if err := s.populateLevelDescendants(ctx, branchID, []*TreeNode{root}, visited, maxGen, cutoff); err != nil {
		return nil, err
	}

	if len(siblings) == 0 {
		return nil, nil
	}

	sibLevel := make([]*TreeNode, 0, len(siblings))
	for _, sib := range siblings {
		if visited[sib.ID] {
			continue
		}
		visited[sib.ID] = true
		sibLevel = append(sibLevel, sib)
	}
	if err := s.populateLevelDescendants(ctx, branchID, sibLevel, visited, maxGen, cutoff); err != nil {
		return nil, err
	}
	return sibLevel, nil
}

func (s *TreeService) populateLevelDescendants(
	ctx context.Context,
	branchID domain.BranchID,
	level []*TreeNode,
	visited map[uuid.UUID]bool,
	maxGen int,
	cutoff time.Time,
) error {

	for generation := 0; len(level) > 0; generation++ {
		levelIDs := make([]uuid.UUID, len(level))
		for i, node := range level {
			levelIDs[i] = node.ID
		}
		families, err := s.readStore.GetFamiliesForPersons(ctx, branchID, levelIDs)
		if err != nil {
			return err
		}

		familiesOf := make(map[uuid.UUID][]repository.FamilyReadModel, len(level))
		for _, family := range families {
			for _, partnerID := range []*uuid.UUID{family.Partner1ID, family.Partner2ID} {
				if partnerID != nil {
					familiesOf[*partnerID] = append(familiesOf[*partnerID], family)
				}
			}
		}

		var spouseIDs []uuid.UUID
		for _, node := range level {
			sortFamiliesByMarriage(familiesOf[node.ID])
			for _, family := range familiesOf[node.ID] {
				if spouse := getTreeSpouseInfo(family, node.ID); spouse != nil {
					node.Spouses = append(node.Spouses, *spouse)
					spouseIDs = append(spouseIDs, spouse.ID)
				}
			}
		}
		if err := s.markTreeSpouses(ctx, branchID, level, spouseIDs, cutoff); err != nil {
			return err
		}

		if generation >= maxGen {
			break
		}

		next, err := s.nextTreeGeneration(ctx, branchID, level, familiesOf, families, visited, generation+1, cutoff)
		if err != nil {
			return err
		}
		level = next
	}

	return nil
}

// nextTreeGeneration resolves the children of every family in families and
// attaches each not-yet-visited child to the level node whose family claims
// them first.
func (s *TreeService) nextTreeGeneration(
	ctx context.Context,
	branchID domain.BranchID,
	level []*TreeNode,
	familiesOf map[uuid.UUID][]repository.FamilyReadModel,
	families []repository.FamilyReadModel,
	visited map[uuid.UUID]bool,
	generation int,
	cutoff time.Time,
) ([]*TreeNode, error) {
	familyIDs := make([]uuid.UUID, len(families))
	familyByID := make(map[uuid.UUID]repository.FamilyReadModel, len(families))
	for i, family := range families {
		familyIDs[i] = family.ID
		familyByID[family.ID] = family
	}
	links, err := s.readStore.GetFamilyChildrenByFamilyIDs(ctx, branchID, familyIDs)
	if err != nil {
		return nil, err
	}
	childrenOf := make(map[uuid.UUID][]uuid.UUID, len(families))
	for _, link := range links {
		childrenOf[link.FamilyID] = append(childrenOf[link.FamilyID], link.PersonID)
	}

	type claim struct {
		parent   *TreeNode
		familyID uuid.UUID
		childID  uuid.UUID
	}
	var claims []claim
	var childIDs []uuid.UUID
	for _, node := range level {
		for _, family := range familiesOf[node.ID] {
			for _, childID := range childrenOf[family.ID] {
				if visited[childID] {
					continue
				}
				visited[childID] = true
				claims = append(claims, claim{parent: node, familyID: family.ID, childID: childID})
				childIDs = append(childIDs, childID)
			}
		}
	}

	persons, err := s.readStore.GetPersonsByIDs(ctx, branchID, childIDs)
	if err != nil {
		return nil, err
	}
	personByID := make(map[uuid.UUID]repository.PersonReadModel, len(persons))
	for _, p := range persons {
		personByID[p.ID] = p
	}

	edges, err := s.readStore.GetPedigreeEdgesByPersonIDs(ctx, branchID, childIDs)
	if err != nil {
		return nil, err
	}
	edgeByID := make(map[uuid.UUID]repository.PedigreeEdge, len(edges))
	for _, e := range edges {
		edgeByID[e.PersonID] = e
	}

	next := make([]*TreeNode, 0, len(claims))
	for _, c := range claims {
		person, ok := personByID[c.childID]
		if !ok {
			continue
		}
		child := newTreeNode(person, generation, cutoff)
		familyID := c.familyID
		child.FamilyID = &familyID
		child.ChildFamilyID = &familyID
		if edge, hasEdge := edgeByID[c.childID]; hasEdge {
			child.HasFather = edge.FatherID != nil
			child.HasMother = edge.MotherID != nil
		} else if fam, hasFam := familyByID[c.familyID]; hasFam {
			child.HasFather = fam.Partner1ID != nil
			child.HasMother = fam.Partner2ID != nil
		}
		c.parent.Children = append(c.parent.Children, child)
		next = append(next, child)
	}
	for _, node := range level {
		sortTreeChildrenWithinFamilies(node.Children)
	}
	return next, nil
}

// markTreeSpouses sets the living, private, and redacted marks—and, for visible
// spouses, their structured name/gender and parent-slot flags—in batched reads.
func (s *TreeService) markTreeSpouses(
	ctx context.Context,
	branchID domain.BranchID,
	level []*TreeNode,
	spouseIDs []uuid.UUID,
	cutoff time.Time,
) error {
	if len(spouseIDs) == 0 {
		return nil
	}
	persons, err := s.readStore.GetPersonsByIDs(ctx, branchID, spouseIDs)
	if err != nil {
		return err
	}
	personByID := make(map[uuid.UUID]repository.PersonReadModel, len(persons))
	visibleIDs := make([]uuid.UUID, 0, len(persons))
	for _, p := range persons {
		personByID[p.ID] = p
		if p.Visibility == repository.Visible {
			visibleIDs = append(visibleIDs, p.ID)
		}
	}

	var childFamilies map[uuid.UUID]repository.FamilyReadModel
	var edgeByID map[uuid.UUID]repository.PedigreeEdge
	if len(visibleIDs) > 0 {
		childFamilies, err = s.readStore.GetChildFamiliesByPersonIDs(ctx, branchID, visibleIDs)
		if err != nil {
			return err
		}
		edges, err := s.readStore.GetPedigreeEdgesByPersonIDs(ctx, branchID, visibleIDs)
		if err != nil {
			return err
		}
		edgeByID = make(map[uuid.UUID]repository.PedigreeEdge, len(edges))
		for _, e := range edges {
			edgeByID[e.PersonID] = e
		}
	}

	for _, node := range level {
		for i := range node.Spouses {
			p, ok := personByID[node.Spouses[i].ID]
			if !ok {
				continue
			}
			node.Spouses[i].Living = p.LivingFacts().IsLiving(cutoff)
			node.Spouses[i].Private = p.Restriction.IsPrivate()
			node.Spouses[i].Redacted = p.Visibility != repository.Visible
			if p.Visibility == repository.Visible {
				node.Spouses[i].GivenName = p.GivenName
				node.Spouses[i].Surname = p.Surname
				if p.Gender != "" {
					node.Spouses[i].Gender = string(p.Gender)
				}
				node.Spouses[i].ChildFamilyID, node.Spouses[i].HasFather, node.Spouses[i].HasMother = resolveParentMarks(p.ID, childFamilies, edgeByID)
			}
		}
	}
	return nil
}

// sortTreeChildrenWithinFamilies orders children by birth date (undated last)
// inside each run of one family.
func sortTreeChildrenWithinFamilies(children []*TreeNode) {
	for start := 0; start < len(children); {
		end := start + 1
		for end < len(children) && *children[end].FamilyID == *children[start].FamilyID {
			end++
		}
		group := children[start:end]
		sort.SliceStable(group, func(i, j int) bool {
			return genDateBefore(group[i].BirthDate, group[j].BirthDate)
		})
		start = end
	}
}

func newTreeNode(person repository.PersonReadModel, generation int, cutoff time.Time) *TreeNode {
	node := &TreeNode{
		ID:         person.ID,
		GivenName:  person.GivenName,
		Surname:    person.Surname,
		Generation: generation,
		Living:     person.LivingFacts().IsLiving(cutoff),
		Private:    person.Restriction.IsPrivate(),
		Redacted:   person.Visibility != repository.Visible,
	}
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
	return node
}

func getTreeSpouseInfo(family repository.FamilyReadModel, personID uuid.UUID) *SpouseInfo {
	var spouseID *uuid.UUID
	var spouseName string

	if family.Partner1ID != nil && *family.Partner1ID != personID {
		spouseID = family.Partner1ID
		spouseName = domain.JoinFullName(family.Partner1GivenName, family.Partner1Surname)
	} else if family.Partner2ID != nil && *family.Partner2ID != personID {
		spouseID = family.Partner2ID
		spouseName = domain.JoinFullName(family.Partner2GivenName, family.Partner2Surname)
	}

	if spouseID == nil {
		return nil
	}

	info := &SpouseInfo{
		ID:       *spouseID,
		FamilyID: family.ID,
		Name:     spouseName,
	}
	if family.MarriageDateRaw != "" {
		md := domain.ParseGenDate(family.MarriageDateRaw)
		info.MarriageDate = &md
	}
	return info
}

func countTreeAncestors(node *TreeNode, total *int, maxGen *int) {
	if node == nil {
		return
	}
	if node.Generation > *maxGen {
		*maxGen = node.Generation
	}
	if node.Father != nil {
		*total++
		countTreeAncestors(node.Father, total, maxGen)
	}
	if node.Mother != nil {
		*total++
		countTreeAncestors(node.Mother, total, maxGen)
	}
}

func countTreeDescendants(node *TreeNode, total *int, maxGen *int) {
	if node == nil {
		return
	}
	if node.Generation > *maxGen {
		*maxGen = node.Generation
	}
	for _, child := range node.Children {
		*total++
		countTreeDescendants(child, total, maxGen)
	}
}
