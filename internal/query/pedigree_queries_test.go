package query_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func setupPedigreeTestData(t *testing.T, readStore *memory.ReadModelStore) (child, father, mother, grandfather, grandmother uuid.UUID) {
	t.Helper()
	ctx := context.Background()

	// Create persons: child -> father -> grandfather, grandmother
	//                      -> mother
	child = uuid.New()
	father = uuid.New()
	mother = uuid.New()
	grandfather = uuid.New()
	grandmother = uuid.New()

	// Save persons
	persons := []repository.PersonReadModel{
		{ID: child, GivenName: "Junior", Surname: "Smith", FullName: "Junior Smith", Gender: domain.GenderMale},
		{ID: father, GivenName: "John", Surname: "Smith", FullName: "John Smith", Gender: domain.GenderMale},
		{ID: mother, GivenName: "Jane", Surname: "Doe", FullName: "Jane Doe", Gender: domain.GenderFemale},
		{ID: grandfather, GivenName: "George", Surname: "Smith", FullName: "George Smith", Gender: domain.GenderMale},
		{ID: grandmother, GivenName: "Mary", Surname: "Jones", FullName: "Mary Jones", Gender: domain.GenderFemale},
	}

	for _, p := range persons {
		pm := p
		if err := readStore.SavePerson(ctx, domain.MainBranchID, &pm); err != nil {
			t.Fatal(err)
		}
	}

	// Create pedigree edges
	// Child's parents are father and mother
	childEdge := &repository.PedigreeEdge{
		PersonID:   child,
		FatherID:   &father,
		FatherName: "John Smith",
		MotherID:   &mother,
		MotherName: "Jane Doe",
	}
	if err := readStore.SavePedigreeEdge(ctx, domain.MainBranchID, childEdge); err != nil {
		t.Fatal(err)
	}

	// Father's parents are grandfather and grandmother
	fatherEdge := &repository.PedigreeEdge{
		PersonID:   father,
		FatherID:   &grandfather,
		FatherName: "George Smith",
		MotherID:   &grandmother,
		MotherName: "Mary Jones",
	}
	if err := readStore.SavePedigreeEdge(ctx, domain.MainBranchID, fatherEdge); err != nil {
		t.Fatal(err)
	}

	return
}

func TestGetPedigree(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	child, father, mother, grandfather, _ := setupPedigreeTestData(t, readStore)

	ctx := context.Background()
	result, err := svc.GetPedigree(ctx, query.GetPedigreeInput{
		PersonID:       child,
		MaxGenerations: 5,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify root
	if result.Root == nil {
		t.Fatal("Root should not be nil")
	}
	if result.Root.ID != child {
		t.Errorf("Root ID = %v, want %v", result.Root.ID, child)
	}
	if result.Root.GivenName != "Junior" {
		t.Errorf("Root given name = %s, want Junior", result.Root.GivenName)
	}
	if result.Root.Generation != 0 {
		t.Errorf("Root generation = %d, want 0", result.Root.Generation)
	}

	// Verify father
	if result.Root.Father == nil {
		t.Fatal("Father should not be nil")
	}
	if result.Root.Father.ID != father {
		t.Errorf("Father ID = %v, want %v", result.Root.Father.ID, father)
	}
	if result.Root.Father.Generation != 1 {
		t.Errorf("Father generation = %d, want 1", result.Root.Father.Generation)
	}

	// Verify mother
	if result.Root.Mother == nil {
		t.Fatal("Mother should not be nil")
	}
	if result.Root.Mother.ID != mother {
		t.Errorf("Mother ID = %v, want %v", result.Root.Mother.ID, mother)
	}

	// Verify grandfather (father's father)
	if result.Root.Father.Father == nil {
		t.Fatal("Grandfather should not be nil")
	}
	if result.Root.Father.Father.ID != grandfather {
		t.Errorf("Grandfather ID = %v, want %v", result.Root.Father.Father.ID, grandfather)
	}
	if result.Root.Father.Father.Generation != 2 {
		t.Errorf("Grandfather generation = %d, want 2", result.Root.Father.Father.Generation)
	}

	// Mother has no parents in test data
	if result.Root.Mother.Father != nil {
		t.Error("Mother's father should be nil (no data)")
	}

	// Verify counts
	if result.TotalAncestors != 4 {
		t.Errorf("TotalAncestors = %d, want 4", result.TotalAncestors)
	}
	if result.MaxGeneration != 2 {
		t.Errorf("MaxGeneration = %d, want 2", result.MaxGeneration)
	}
}

func TestGetPedigree_NotFound(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	ctx := context.Background()
	_, err := svc.GetPedigree(ctx, query.GetPedigreeInput{
		PersonID: uuid.New(),
	})
	if err != query.ErrNotFound {
		t.Errorf("Expected ErrNotFound, got %v", err)
	}
}

func TestGetPedigree_MaxGenerations(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	child, _, _, _, _ := setupPedigreeTestData(t, readStore)

	ctx := context.Background()

	// Request only 1 generation
	result, err := svc.GetPedigree(ctx, query.GetPedigreeInput{
		PersonID:       child,
		MaxGenerations: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Should have parents (generation 1) but no grandparents
	if result.Root.Father == nil {
		t.Error("Father should be present at generation 1")
	}
	if result.Root.Father.Father != nil {
		t.Error("Grandfather should be nil when max generation is 1")
	}
}

func TestGetPedigree_NoParents(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	ctx := context.Background()

	// Create a person with no parent data
	orphan := uuid.New()
	err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        orphan,
		GivenName: "Orphan",
		Surname:   "Child",
		FullName:  "Orphan Child",
	})
	if err != nil {
		t.Fatal(err)
	}

	result, err := svc.GetPedigree(ctx, query.GetPedigreeInput{
		PersonID: orphan,
	})
	if err != nil {
		t.Fatal(err)
	}

	if result.Root == nil {
		t.Fatal("Root should not be nil")
	}
	if result.Root.Father != nil {
		t.Error("Father should be nil")
	}
	if result.Root.Mother != nil {
		t.Error("Mother should be nil")
	}
	if result.TotalAncestors != 0 {
		t.Errorf("TotalAncestors = %d, want 0", result.TotalAncestors)
	}
}

func TestGetAncestors(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	child, father, mother, grandfather, grandmother := setupPedigreeTestData(t, readStore)

	ctx := context.Background()
	ancestors, err := svc.GetAncestors(ctx, domain.MainBranchID, child, 5)
	if err != nil {
		t.Fatal(err)
	}

	// Should have 4 ancestors: father, mother, grandfather, grandmother
	if len(ancestors) != 4 {
		t.Errorf("len(ancestors) = %d, want 4", len(ancestors))
	}

	// Check that all expected ancestors are present
	ancestorIDs := make(map[uuid.UUID]bool)
	for _, a := range ancestors {
		ancestorIDs[a.ID] = true
	}

	for _, expectedID := range []uuid.UUID{father, mother, grandfather, grandmother} {
		if !ancestorIDs[expectedID] {
			t.Errorf("Expected ancestor %v not found", expectedID)
		}
	}
}

func TestGetPedigree_DefaultMaxGenerations(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	child, _, _, _, _ := setupPedigreeTestData(t, readStore)

	ctx := context.Background()

	// Request with 0 max generations should default to 5
	result, err := svc.GetPedigree(ctx, query.GetPedigreeInput{
		PersonID:       child,
		MaxGenerations: 0,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Should still include all ancestors (only 2 generations in test data)
	if result.TotalAncestors != 4 {
		t.Errorf("TotalAncestors = %d, want 4", result.TotalAncestors)
	}
}

func TestGetPedigree_MaxGenerationsHardLimit(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	child, _, _, _, _ := setupPedigreeTestData(t, readStore)

	ctx := context.Background()

	// Request with max generations > 10 should be capped to 10
	result, err := svc.GetPedigree(ctx, query.GetPedigreeInput{
		PersonID:       child,
		MaxGenerations: 100, // Should be capped to 10
	})
	if err != nil {
		t.Fatal(err)
	}

	// Should still work and include all available ancestors
	if result.Root == nil {
		t.Fatal("Root should not be nil")
	}
}

func TestGetPedigree_CycleDetection(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	ctx := context.Background()

	// Create a circular reference (which shouldn't happen in real data but we should handle it)
	person1 := uuid.New()
	person2 := uuid.New()

	// Save persons
	err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        person1,
		GivenName: "Person1",
		Surname:   "Test",
		FullName:  "Person1 Test",
		Gender:    domain.GenderMale,
	})
	if err != nil {
		t.Fatal(err)
	}

	err = readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        person2,
		GivenName: "Person2",
		Surname:   "Test",
		FullName:  "Person2 Test",
		Gender:    domain.GenderFemale,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create circular edge (person1's father is person2, and person2's father is person1)
	err = readStore.SavePedigreeEdge(ctx, domain.MainBranchID, &repository.PedigreeEdge{
		PersonID:   person1,
		FatherID:   &person2,
		FatherName: "Person2 Test",
	})
	if err != nil {
		t.Fatal(err)
	}

	err = readStore.SavePedigreeEdge(ctx, domain.MainBranchID, &repository.PedigreeEdge{
		PersonID:   person2,
		FatherID:   &person1,
		FatherName: "Person1 Test",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Should not infinite loop due to cycle detection
	result, err := svc.GetPedigree(ctx, query.GetPedigreeInput{
		PersonID:       person1,
		MaxGenerations: 5,
	})
	if err != nil {
		t.Fatal(err)
	}

	if result.Root == nil {
		t.Fatal("Root should not be nil")
	}
	// Verify it handled the cycle gracefully
	if result.Root.Father == nil {
		t.Error("Should have father node")
	}
	// The cycle should be detected, so person2's father should be nil
	if result.Root.Father.Father != nil {
		t.Error("Cycle should have been detected, father's father should be nil")
	}
}

func TestGetAncestors_MaxGenerationsHardLimit(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	child, _, _, _, _ := setupPedigreeTestData(t, readStore)

	ctx := context.Background()

	// Request with 0 max generations should default to 5
	ancestors, err := svc.GetAncestors(ctx, domain.MainBranchID, child, 0)
	if err != nil {
		t.Fatal(err)
	}

	if len(ancestors) != 4 {
		t.Errorf("Expected 4 ancestors with default limit, got %d", len(ancestors))
	}

	// Request with > 10 should be capped to 10
	ancestors2, err := svc.GetAncestors(ctx, domain.MainBranchID, child, 100)
	if err != nil {
		t.Fatal(err)
	}

	if len(ancestors2) != 4 {
		t.Errorf("Expected 4 ancestors with capped limit, got %d", len(ancestors2))
	}
}

func TestGetAncestors_NegativeMaxGenerations(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	child, _, _, _, _ := setupPedigreeTestData(t, readStore)

	ctx := context.Background()

	// Negative max generations should default to 5
	ancestors, err := svc.GetAncestors(ctx, domain.MainBranchID, child, -1)
	if err != nil {
		t.Fatal(err)
	}

	if len(ancestors) != 4 {
		t.Errorf("Expected 4 ancestors with negative (defaulted) limit, got %d", len(ancestors))
	}
}

func TestGetAncestors_NoAncestors(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	ctx := context.Background()

	// Create person with no parents
	orphan := uuid.New()
	err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        orphan,
		GivenName: "Orphan",
		Surname:   "Child",
		FullName:  "Orphan Child",
	})
	if err != nil {
		t.Fatal(err)
	}

	ancestors, err := svc.GetAncestors(ctx, domain.MainBranchID, orphan, 5)
	if err != nil {
		t.Fatal(err)
	}

	if len(ancestors) != 0 {
		t.Errorf("Expected 0 ancestors for orphan, got %d", len(ancestors))
	}
}

func TestGetAncestors_CycleDetection(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	ctx := context.Background()

	// Create circular reference
	person1 := uuid.New()
	person2 := uuid.New()

	err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        person1,
		GivenName: "Person1",
		Surname:   "Test",
		FullName:  "Person1 Test",
	})
	if err != nil {
		t.Fatal(err)
	}

	err = readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        person2,
		GivenName: "Person2",
		Surname:   "Test",
		FullName:  "Person2 Test",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create circular edge
	err = readStore.SavePedigreeEdge(ctx, domain.MainBranchID, &repository.PedigreeEdge{
		PersonID:   person1,
		FatherID:   &person2,
		FatherName: "Person2 Test",
	})
	if err != nil {
		t.Fatal(err)
	}

	err = readStore.SavePedigreeEdge(ctx, domain.MainBranchID, &repository.PedigreeEdge{
		PersonID:   person2,
		FatherID:   &person1,
		FatherName: "Person1 Test",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Should not infinite loop
	ancestors, err := svc.GetAncestors(ctx, domain.MainBranchID, person1, 5)
	if err != nil {
		t.Fatal(err)
	}

	// With cycle detection, we should get both person2 and person1 once each
	// The cycle prevents infinite recursion
	if len(ancestors) > 2 {
		t.Errorf("Expected at most 2 ancestors (cycle detected), got %d", len(ancestors))
	}
}

func TestBuildNode_AllOptionalFields(t *testing.T) {
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	ctx := context.Background()

	// Create person with all optional fields populated
	person := uuid.New()
	err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:           person,
		GivenName:    "John",
		Surname:      "Doe",
		FullName:     "John Doe",
		Gender:       domain.GenderMale,
		BirthDateRaw: "15 MAR 1980",
		BirthPlace:   "Boston, MA",
		DeathDateRaw: "20 DEC 2050",
		DeathPlace:   "New York, NY",
	})
	if err != nil {
		t.Fatal(err)
	}

	result, err := svc.GetPedigree(ctx, query.GetPedigreeInput{
		PersonID:       person,
		MaxGenerations: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	if result.Root == nil {
		t.Fatal("Root should not be nil")
	}

	// Verify all optional fields are populated
	if result.Root.Gender == "" {
		t.Error("Gender should be set")
	}
	if result.Root.BirthDate == nil {
		t.Error("BirthDate should be set")
	}
	if result.Root.BirthPlace == nil {
		t.Error("BirthPlace should be set")
	}
	if result.Root.DeathDate == nil {
		t.Error("DeathDate should be set")
	}
	if result.Root.DeathPlace == nil {
		t.Error("DeathPlace should be set")
	}
}

func TestCountAncestors_NilNode(t *testing.T) {
	// This tests the countAncestors function with a nil node
	// which is an edge case that should be handled gracefully
	readStore := memory.NewReadModelStore()
	svc := query.NewPedigreeService(readStore)

	ctx := context.Background()

	// Create person with no parents
	orphan := uuid.New()
	err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        orphan,
		GivenName: "Orphan",
		Surname:   "Child",
		FullName:  "Orphan Child",
	})
	if err != nil {
		t.Fatal(err)
	}

	result, err := svc.GetPedigree(ctx, query.GetPedigreeInput{
		PersonID:       orphan,
		MaxGenerations: 5,
	})
	if err != nil {
		t.Fatal(err)
	}

	// countAncestors will be called with nil nodes (father/mother)
	if result.TotalAncestors != 0 {
		t.Errorf("TotalAncestors = %d, want 0", result.TotalAncestors)
	}
	if result.MaxGeneration != 0 {
		t.Errorf("MaxGeneration = %d, want 0", result.MaxGeneration)
	}
}

// TestPedigreeService_BranchScope verifies pedigree traversal threads a single
// branchID through every person and edge lookup: the branch overlay wins for the
// person rows while the (un-overridden) pedigree edge falls back to main, and the
// MainBranchID traversal is unchanged.
func TestPedigreeService_BranchScope(t *testing.T) {
	readStore := memory.NewReadModelStore()
	service := query.NewPedigreeService(readStore)
	ctx := context.Background()
	branch := domain.BranchID(uuid.New())
	rootID := uuid.New()
	fatherID := uuid.New()

	// Main rows: root + father, with a pedigree edge linking them.
	if err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID: rootID, GivenName: "Root", Surname: "Main", FullName: "Root Main", Version: 1,
	}); err != nil {
		t.Fatalf("seed main root: %v", err)
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID: fatherID, GivenName: "Father", Surname: "Main", FullName: "Father Main", Version: 1,
	}); err != nil {
		t.Fatalf("seed main father: %v", err)
	}
	if err := readStore.SavePedigreeEdge(ctx, domain.MainBranchID, &repository.PedigreeEdge{
		PersonID: rootID, FatherID: &fatherID, FatherName: "Father Main",
	}); err != nil {
		t.Fatalf("seed main edge: %v", err)
	}

	// The branch overrides only the two person rows (surname). The edge is left to
	// fall back to main, so a correct implementation still finds the father.
	if err := readStore.SavePerson(ctx, branch, &repository.PersonReadModel{
		ID: rootID, GivenName: "Root", Surname: "Branch", FullName: "Root Branch", Version: 1,
	}); err != nil {
		t.Fatalf("seed branch root: %v", err)
	}
	if err := readStore.SavePerson(ctx, branch, &repository.PersonReadModel{
		ID: fatherID, GivenName: "Father", Surname: "Branch", FullName: "Father Branch", Version: 1,
	}); err != nil {
		t.Fatalf("seed branch father: %v", err)
	}

	// Branch pedigree: both the root and the father resolve to the branch rows.
	branchPed, err := service.GetPedigree(ctx, query.GetPedigreeInput{PersonID: rootID, MaxGenerations: 3, BranchID: branch})
	if err != nil {
		t.Fatalf("GetPedigree branch: %v", err)
	}
	if branchPed.Root.Surname != "Branch" {
		t.Errorf("branch root surname = %q, want Branch", branchPed.Root.Surname)
	}
	if branchPed.Root.Father == nil || branchPed.Root.Father.Surname != "Branch" {
		t.Errorf("branch father = %+v, want Branch surname (edge fell back to main, person overlaid on branch)", branchPed.Root.Father)
	}

	// Main pedigree is unchanged.
	mainPed, err := service.GetPedigree(ctx, query.GetPedigreeInput{PersonID: rootID, MaxGenerations: 3})
	if err != nil {
		t.Fatalf("GetPedigree main: %v", err)
	}
	if mainPed.Root.Surname != "Main" || mainPed.Root.Father == nil || mainPed.Root.Father.Surname != "Main" {
		t.Errorf("main pedigree root=%q father=%+v, want Main", mainPed.Root.Surname, mainPed.Root.Father)
	}

	// GetAncestors honors the branch scope too.
	branchAnc, err := service.GetAncestors(ctx, branch, rootID, 3)
	if err != nil {
		t.Fatalf("GetAncestors branch: %v", err)
	}
	if len(branchAnc) != 1 || branchAnc[0].Surname != "Branch" {
		t.Errorf("branch ancestors = %+v, want single Branch father", branchAnc)
	}
}

// A partner of unknown gender takes whichever parent slot the other partner
// leaves free, so the pedigree shows both parents (#1082). So does the second
// partner of a same-gender couple (#1230).
func TestGetPedigree_UnknownGenderParent(t *testing.T) {
	tests := []struct {
		name             string
		gender1, gender2 string
		wantFather       int // 1 or 2: which partner must be the father; 0 = either
	}{
		{"unknown and female", "unknown", "female", 1},
		{"female and unknown", "female", "unknown", 2},
		{"male and unknown", "male", "unknown", 1},
		{"unknown and male", "unknown", "male", 2},
		{"both unknown", "unknown", "unknown", 0},
		{"both unset", "", "", 0},
		{"both male", "male", "male", 0},
		{"both female", "female", "female", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			readStore := memory.NewReadModelStore()
			handler := command.NewHandler(memory.NewEventStore(), readStore)
			svc := query.NewPedigreeService(readStore)

			mustPerson := func(name, gender string) uuid.UUID {
				t.Helper()
				p, err := handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: name, Surname: "Doe", Gender: gender})
				if err != nil {
					t.Fatal(err)
				}
				return p.ID
			}
			partner1 := mustPerson("One", tt.gender1)
			partner2 := mustPerson("Two", tt.gender2)
			child := mustPerson("Child", "")

			family, err := handler.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &partner1, Partner2ID: &partner2})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := handler.LinkChild(ctx, command.LinkChildInput{FamilyID: family.ID, ChildID: child}); err != nil {
				t.Fatal(err)
			}

			result, err := svc.GetPedigree(ctx, query.GetPedigreeInput{PersonID: child})
			if err != nil {
				t.Fatal(err)
			}
			root := result.Root
			if root.Father == nil || root.Mother == nil {
				t.Fatalf("pedigree parents = father %v, mother %v; want both partners", root.Father, root.Mother)
			}
			if got := map[uuid.UUID]bool{root.Father.ID: true, root.Mother.ID: true}; !got[partner1] || !got[partner2] {
				t.Errorf("pedigree parents = %v, %v; want %v and %v", root.Father.ID, root.Mother.ID, partner1, partner2)
			}
			if tt.wantFather == 1 && root.Father.ID != partner1 || tt.wantFather == 2 && root.Father.ID != partner2 {
				t.Errorf("father = %v, want partner %d", root.Father.ID, tt.wantFather)
			}
			if result.TotalAncestors != 2 {
				t.Errorf("TotalAncestors = %d, want 2", result.TotalAncestors)
			}
		})
	}
}

// privacyReadCounter counts the reads the privacy decorator makes to redact
// pedigree edges (#1494).
type privacyReadCounter struct {
	repository.ReadModelStore

	mu    sync.Mutex
	reads int
}

func (c *privacyReadCounter) count() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
}

func (c *privacyReadCounter) GetFamiliesForPersons(ctx context.Context, b domain.BranchID, ids []uuid.UUID) ([]repository.FamilyReadModel, error) {
	c.count()
	return c.ReadModelStore.GetFamiliesForPersons(ctx, b, ids)
}

func (c *privacyReadCounter) GetFamilyChildrenByFamilyIDs(ctx context.Context, b domain.BranchID, ids []uuid.UUID) ([]repository.FamilyChildReadModel, error) {
	c.count()
	return c.ReadModelStore.GetFamilyChildrenByFamilyIDs(ctx, b, ids)
}

func (c *privacyReadCounter) GetPersonsByIDs(ctx context.Context, b domain.BranchID, ids []uuid.UUID) ([]repository.PersonReadModel, error) {
	c.count()
	return c.ReadModelStore.GetPersonsByIDs(ctx, b, ids)
}

// savePedigreeGenerations saves a root and gens generations of its
// ancestors. With full the root has both parents, otherwise only a father, so
// full doubles the ancestors in each generation. Each couple also has a
// private family of their own, so the decorator reads its children. The
// family that links the first person of the top generation to its parents is
// private, so a restricted reader's chart misses those two parents. It
// returns the root and those parents.
func savePedigreeGenerations(t *testing.T, store *memory.ReadModelStore, gens int, full bool) (uuid.UUID, []uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	main := domain.MainBranchID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	person := func(gender domain.Gender) uuid.UUID {
		p := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Anc", Surname: "Tor", FullName: "Anc Tor", Gender: gender, DeathEvidence: true}
		must(store.SavePerson(ctx, main, p))
		return p.ID
	}
	root := person(domain.GenderMale)
	level := []uuid.UUID{root}
	var hidden []uuid.UUID
	for g := 0; g < gens; g++ {
		var next []uuid.UUID
		for i, child := range level {
			father := person(domain.GenderMale)
			edge := &repository.PedigreeEdge{PersonID: child, FatherID: &father}
			family := &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &father}
			next = append(next, father)
			if full || g > 0 || i > 0 {
				mother := person(domain.GenderFemale)
				edge.MotherID, family.Partner2ID = &mother, &mother
				next = append(next, mother)
			}
			if g == gens-1 && i == 0 {
				family.Restriction = "privacy"
				hidden = next[len(next)-2:]
			}
			must(store.SavePedigreeEdge(ctx, main, edge))
			must(store.SaveFamily(ctx, main, family))
			must(store.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{FamilyID: family.ID, PersonID: child}))
			private := *family
			private.ID, private.Restriction = uuid.New(), "privacy"
			must(store.SaveFamily(ctx, main, &private))
		}
		level = next
	}
	return root, hidden
}

// pedigreeIDs returns the ids of node and its ancestors.
func pedigreeIDs(node *query.PedigreeNode) map[uuid.UUID]bool {
	ids := map[uuid.UUID]bool{}
	var walk func(*query.PedigreeNode)
	walk = func(n *query.PedigreeNode) {
		if n != nil {
			ids[n.ID] = true
			walk(n.Father)
			walk(n.Mother)
		}
	}
	walk(node)
	return ids
}

// TestGetPedigree_PrivacyReadsPerGeneration shows a restricted reader's
// pedigree costs a fixed number of privacy reads per generation, however many
// ancestors each generation has (#1494), and still hides the parents a private
// family records while the owner's chart shows them (#2094).
func TestGetPedigree_PrivacyReadsPerGeneration(t *testing.T) {
	const gens = 4
	const perGeneration = 4 // edges: families, private children, parents; then the people
	reads := map[bool]int{}
	for _, full := range []bool{false, true} {
		raw := memory.NewReadModelStore()
		root, hidden := savePedigreeGenerations(t, raw, gens, full)
		counter := &privacyReadCounter{ReadModelStore: raw}
		svc := query.NewPedigreeService(query.NewPrivacyStore(counter))
		input := query.GetPedigreeInput{PersonID: root, MaxGenerations: gens}

		viewer, err := svc.GetPedigree(viewerCtx, input)
		if err != nil {
			t.Fatal(err)
		}
		reads[full] = counter.reads

		owner, err := svc.GetPedigree(ownerCtx, input)
		if err != nil {
			t.Fatal(err)
		}
		want := 1<<(gens+1) - 2 // every ancestor of a full tree
		if !full {
			want -= 1<<gens - 1 // the missing mother's line
		}
		if owner.TotalAncestors != want || owner.MaxGeneration != gens {
			t.Errorf("full=%v: owner pedigree has %d ancestors over %d generations, want %d over %d",
				full, owner.TotalAncestors, owner.MaxGeneration, want, gens)
		}
		if viewer.TotalAncestors != want-len(hidden) || viewer.MaxGeneration != gens {
			t.Errorf("full=%v: viewer pedigree has %d ancestors over %d generations, want %d over %d",
				full, viewer.TotalAncestors, viewer.MaxGeneration, want-len(hidden), gens)
		}
		ownerIDs, viewerIDs := pedigreeIDs(owner.Root), pedigreeIDs(viewer.Root)
		for _, id := range hidden {
			if !ownerIDs[id] {
				t.Errorf("full=%v: owner pedigree misses %v, a parent in a private family", full, id)
			}
			if viewerIDs[id] {
				t.Errorf("full=%v: viewer pedigree shows %v, a parent in a private family", full, id)
			}
		}
	}
	if reads[false] > perGeneration*gens {
		t.Errorf("privacy reads = %d over %d generations, want at most %d", reads[false], gens, perGeneration*gens)
	}
	if reads[true] != reads[false] {
		t.Errorf("privacy reads = %d for twice the ancestors, want %d", reads[true], reads[false])
	}
}

// failingPedigreeStore fails a batch read whose ids include the given person.
type failingPedigreeStore struct {
	repository.ReadModelStore
	edgesFailOn  uuid.UUID
	peopleFailOn uuid.UUID
	err          error
}

func (s *failingPedigreeStore) GetPedigreeEdgesByPersonIDs(ctx context.Context, b domain.BranchID, ids []uuid.UUID) ([]repository.PedigreeEdge, error) {
	if slices.Contains(ids, s.edgesFailOn) {
		return nil, s.err
	}
	return s.ReadModelStore.GetPedigreeEdgesByPersonIDs(ctx, b, ids)
}

func (s *failingPedigreeStore) GetPersonsByIDs(ctx context.Context, b domain.BranchID, ids []uuid.UUID) ([]repository.PersonReadModel, error) {
	if slices.Contains(ids, s.peopleFailOn) {
		return nil, s.err
	}
	return s.ReadModelStore.GetPersonsByIDs(ctx, b, ids)
}

// A failed ancestor read surfaces as an error instead of a shorter tree.
func TestGetPedigree_PropagatesAncestorReadErrors(t *testing.T) {
	readStore := memory.NewReadModelStore()
	child, father, _, grandfather, _ := setupPedigreeTestData(t, readStore)
	boom := errors.New("boom")

	tests := []struct {
		name  string
		store *failingPedigreeStore
	}{
		{"edges", &failingPedigreeStore{ReadModelStore: readStore, edgesFailOn: father, err: boom}},
		{"people", &failingPedigreeStore{ReadModelStore: readStore, peopleFailOn: grandfather, err: boom}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := query.NewPedigreeService(tt.store)
			result, err := svc.GetPedigree(context.Background(), query.GetPedigreeInput{PersonID: child})
			if !errors.Is(err, boom) {
				t.Fatalf("GetPedigree error = %v, want %v", err, boom)
			}
			if result != nil {
				t.Errorf("GetPedigree result = %+v, want nil", result)
			}
		})
	}
}
