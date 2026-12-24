package memory_test

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func TestNewReadModelStore(t *testing.T) {
	store := memory.NewReadModelStore()
	if store == nil {
		t.Fatal("NewReadModelStore() returned nil")
	}
}

// Person CRUD operations

func TestReadModelStore_SaveAndGetPerson(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	person := &repository.PersonReadModel{
		ID:        uuid.New(),
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
		Gender:    domain.GenderMale,
		Version:   1,
		UpdatedAt: time.Now(),
	}

	// Save person
	err := store.SavePerson(ctx, domain.MainBranchID, person)
	if err != nil {
		t.Fatalf("SavePerson() failed: %v", err)
	}

	// Get person
	retrieved, err := store.GetPerson(ctx, domain.MainBranchID, person.ID)
	if err != nil {
		t.Fatalf("GetPerson() failed: %v", err)
	}

	if retrieved == nil {
		t.Fatal("GetPerson() returned nil")
	}

	// Verify fields
	if retrieved.ID != person.ID {
		t.Errorf("ID = %v, want %v", retrieved.ID, person.ID)
	}
	if retrieved.GivenName != person.GivenName {
		t.Errorf("GivenName = %s, want %s", retrieved.GivenName, person.GivenName)
	}
	if retrieved.Surname != person.Surname {
		t.Errorf("Surname = %s, want %s", retrieved.Surname, person.Surname)
	}
	if retrieved.Gender != person.Gender {
		t.Errorf("Gender = %s, want %s", retrieved.Gender, person.Gender)
	}
}

func TestReadModelStore_GetPersonNonExistent(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	nonExistentID := uuid.New()

	retrieved, err := store.GetPerson(ctx, domain.MainBranchID, nonExistentID)
	if err != nil {
		t.Fatalf("GetPerson() failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetPerson() for non-existent ID = %v, want nil", retrieved)
	}
}

func TestReadModelStore_UpdatePerson(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	person := &repository.PersonReadModel{
		ID:        personID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
		Version:   1,
		UpdatedAt: time.Now(),
	}

	// Save initial version
	err := store.SavePerson(ctx, domain.MainBranchID, person)
	if err != nil {
		t.Fatalf("SavePerson() failed: %v", err)
	}

	// Update person
	person.GivenName = "Jane"
	person.FullName = "Jane Doe"
	person.Version = 2
	person.UpdatedAt = time.Now()

	err = store.SavePerson(ctx, domain.MainBranchID, person)
	if err != nil {
		t.Fatalf("SavePerson() update failed: %v", err)
	}

	// Retrieve and verify update
	retrieved, err := store.GetPerson(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("GetPerson() failed: %v", err)
	}

	if retrieved.GivenName != "Jane" {
		t.Errorf("GivenName = %s, want Jane", retrieved.GivenName)
	}
	if retrieved.Version != 2 {
		t.Errorf("Version = %d, want 2", retrieved.Version)
	}
}

func TestReadModelStore_DeletePerson(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	person := &repository.PersonReadModel{
		ID:        uuid.New(),
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
		Version:   1,
		UpdatedAt: time.Now(),
	}

	// Save person
	err := store.SavePerson(ctx, domain.MainBranchID, person)
	if err != nil {
		t.Fatalf("SavePerson() failed: %v", err)
	}

	// Delete person
	err = store.DeletePerson(ctx, domain.MainBranchID, person.ID)
	if err != nil {
		t.Fatalf("DeletePerson() failed: %v", err)
	}

	// Verify person is deleted
	retrieved, err := store.GetPerson(ctx, domain.MainBranchID, person.ID)
	if err != nil {
		t.Fatalf("GetPerson() after delete failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetPerson() after delete = %v, want nil", retrieved)
	}
}

func TestReadModelStore_ListPersons(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Create test persons
	persons := []*repository.PersonReadModel{
		{
			ID:        uuid.New(),
			GivenName: "Alice",
			Surname:   "Anderson",
			FullName:  "Alice Anderson",
			UpdatedAt: time.Now().Add(-3 * time.Hour),
		},
		{
			ID:        uuid.New(),
			GivenName: "Bob",
			Surname:   "Brown",
			FullName:  "Bob Brown",
			UpdatedAt: time.Now().Add(-2 * time.Hour),
		},
		{
			ID:        uuid.New(),
			GivenName: "Charlie",
			Surname:   "Clark",
			FullName:  "Charlie Clark",
			UpdatedAt: time.Now().Add(-1 * time.Hour),
		},
		{
			ID:        uuid.New(),
			GivenName: "David",
			Surname:   "Brown",
			FullName:  "David Brown",
			UpdatedAt: time.Now(),
		},
	}

	for _, p := range persons {
		err := store.SavePerson(ctx, domain.MainBranchID, p)
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	tests := []struct {
		name       string
		opts       repository.ListOptions
		wantCount  int
		wantTotal  int
		wantFirst  string // surname of first result
		wantSecond string // surname of second result (if applicable)
	}{
		{
			name: "default sort by surname",
			opts: repository.ListOptions{
				Limit:  10,
				Offset: 0,
				Sort:   "surname",
				Order:  "asc",
			},
			wantCount:  4,
			wantTotal:  4,
			wantFirst:  "Anderson",
			wantSecond: "Brown",
		},
		{
			name: "sort by given_name",
			opts: repository.ListOptions{
				Limit:  10,
				Offset: 0,
				Sort:   "given_name",
				Order:  "asc",
			},
			wantCount:  4,
			wantTotal:  4,
			wantFirst:  "Anderson", // Alice Anderson
			wantSecond: "Brown",    // Bob Brown
		},
		{
			name: "sort by updated_at desc",
			opts: repository.ListOptions{
				Limit:  10,
				Offset: 0,
				Sort:   "updated_at",
				Order:  "desc",
			},
			wantCount:  4,
			wantTotal:  4,
			wantFirst:  "Brown", // David Brown (most recent)
			wantSecond: "Clark", // Charlie Clark
		},
		{
			name: "pagination first page",
			opts: repository.ListOptions{
				Limit:  2,
				Offset: 0,
				Sort:   "surname",
				Order:  "asc",
			},
			wantCount:  2,
			wantTotal:  4,
			wantFirst:  "Anderson",
			wantSecond: "Brown",
		},
		{
			name: "pagination second page",
			opts: repository.ListOptions{
				Limit:  2,
				Offset: 2,
				Sort:   "surname",
				Order:  "asc",
			},
			wantCount: 2,
			wantTotal: 4,
			wantFirst: "Brown",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results, total, err := store.ListPersons(ctx, tt.opts)
			if err != nil {
				t.Fatalf("ListPersons() failed: %v", err)
			}

			if len(results) != tt.wantCount {
				t.Errorf("len(results) = %d, want %d", len(results), tt.wantCount)
			}

			if total != tt.wantTotal {
				t.Errorf("total = %d, want %d", total, tt.wantTotal)
			}

			if len(results) > 0 {
				// Verify first result - always check surname
				firstValue := results[0].Surname
				if firstValue != tt.wantFirst {
					t.Errorf("first result surname = %s, want %s", firstValue, tt.wantFirst)
				}
			}

			if len(results) > 1 && tt.wantSecond != "" {
				// Verify second result - always check surname
				secondValue := results[1].Surname
				if secondValue != tt.wantSecond {
					t.Errorf("second result surname = %s, want %s", secondValue, tt.wantSecond)
				}
			}
		})
	}
}

func TestReadModelStore_ListPersonsWithBirthDates(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	birthDate1 := time.Date(1950, 1, 1, 0, 0, 0, 0, time.UTC)
	birthDate2 := time.Date(1960, 1, 1, 0, 0, 0, 0, time.UTC)

	persons := []*repository.PersonReadModel{
		{
			ID:            uuid.New(),
			GivenName:     "Alice",
			Surname:       "Anderson",
			FullName:      "Alice Anderson",
			BirthDateSort: &birthDate2,
			UpdatedAt:     time.Now(),
		},
		{
			ID:            uuid.New(),
			GivenName:     "Bob",
			Surname:       "Brown",
			FullName:      "Bob Brown",
			BirthDateSort: &birthDate1,
			UpdatedAt:     time.Now(),
		},
		{
			ID:        uuid.New(),
			GivenName: "Charlie",
			Surname:   "Clark",
			FullName:  "Charlie Clark",
			UpdatedAt: time.Now(),
		},
	}

	for _, p := range persons {
		err := store.SavePerson(ctx, domain.MainBranchID, p)
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	// Sort by birth date ascending - nulls should come last
	results, _, err := store.ListPersons(ctx, repository.ListOptions{
		Limit:  10,
		Offset: 0,
		Sort:   "birth_date",
		Order:  "asc",
	})
	if err != nil {
		t.Fatalf("ListPersons() failed: %v", err)
	}

	if len(results) != 3 {
		t.Fatalf("len(results) = %d, want 3", len(results))
	}

	// Bob (1950) should be first
	if results[0].GivenName != "Bob" {
		t.Errorf("first result = %s, want Bob", results[0].GivenName)
	}

	// Alice (1960) should be second
	if results[1].GivenName != "Alice" {
		t.Errorf("second result = %s, want Alice", results[1].GivenName)
	}

	// Charlie (null) should be last
	if results[2].GivenName != "Charlie" {
		t.Errorf("third result = %s, want Charlie", results[2].GivenName)
	}
}

func TestReadModelStore_SearchPersons(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Create test persons
	persons := []*repository.PersonReadModel{
		{
			ID:        uuid.New(),
			GivenName: "John",
			Surname:   "Smith",
			FullName:  "John Smith",
			UpdatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			GivenName: "Jane",
			Surname:   "Smith",
			FullName:  "Jane Smith",
			UpdatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			GivenName: "Bob",
			Surname:   "Johnson",
			FullName:  "Bob Johnson",
			UpdatedAt: time.Now(),
		},
	}

	for _, p := range persons {
		err := store.SavePerson(ctx, domain.MainBranchID, p)
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	tests := []struct {
		name      string
		query     string
		limit     int
		wantCount int
		wantNames []string
	}{
		{
			name:      "search by surname",
			query:     "Smith",
			limit:     10,
			wantCount: 2,
			wantNames: []string{"John Smith", "Jane Smith"},
		},
		{
			name:      "search by given name",
			query:     "Jane",
			limit:     10,
			wantCount: 1,
			wantNames: []string{"Jane Smith"},
		},
		{
			name:      "search by partial name",
			query:     "jo",
			limit:     10,
			wantCount: 2,
			wantNames: []string{"John Smith", "Bob Johnson"},
		},
		{
			name:      "search case insensitive",
			query:     "SMITH",
			limit:     10,
			wantCount: 2,
			wantNames: []string{"John Smith", "Jane Smith"},
		},
		{
			name:      "search with limit",
			query:     "Smith",
			limit:     1,
			wantCount: 1,
		},
		{
			name:      "search no results",
			query:     "Nonexistent",
			limit:     10,
			wantCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results, _, err := store.SearchPersons(ctx, repository.SearchOptions{Query: tt.query, Limit: tt.limit})
			if err != nil {
				t.Fatalf("SearchPersons() failed: %v", err)
			}

			if len(results) != tt.wantCount {
				t.Errorf("len(results) = %d, want %d", len(results), tt.wantCount)
			}

			// Verify expected names are present (order not guaranteed for map iteration)
			if tt.wantNames != nil && len(results) > 0 {
				foundNames := make(map[string]bool)
				for _, r := range results {
					foundNames[r.FullName] = true
				}
				for _, wantName := range tt.wantNames {
					if !foundNames[wantName] {
						t.Errorf("expected to find %s in results", wantName)
					}
				}
			}
		})
	}
}

// Family CRUD operations

func TestReadModelStore_SaveAndGetFamily(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	partner1ID := uuid.New()
	partner2ID := uuid.New()
	family := &repository.FamilyReadModel{
		ID:                uuid.New(),
		Partner1ID:        &partner1ID,
		Partner1GivenName: "John",
		Partner1Surname:   "Doe",
		Partner2ID:        &partner2ID,
		Partner2GivenName: "Jane",
		Partner2Surname:   "Doe",
		RelationshipType:  domain.RelationMarriage,
		ChildCount:        2,
		Version:           1,
		UpdatedAt:         time.Now(),
	}

	// Save family
	err := store.SaveFamily(ctx, domain.MainBranchID, family)
	if err != nil {
		t.Fatalf("SaveFamily() failed: %v", err)
	}

	// Get family
	retrieved, err := store.GetFamily(ctx, domain.MainBranchID, family.ID)
	if err != nil {
		t.Fatalf("GetFamily() failed: %v", err)
	}

	if retrieved == nil {
		t.Fatal("GetFamily() returned nil")
	}

	// Verify fields
	if retrieved.ID != family.ID {
		t.Errorf("ID = %v, want %v", retrieved.ID, family.ID)
	}
	if retrieved.Partner1ID == nil || *retrieved.Partner1ID != partner1ID {
		t.Errorf("Partner1ID = %v, want %v", retrieved.Partner1ID, partner1ID)
	}
	if retrieved.Partner2ID == nil || *retrieved.Partner2ID != partner2ID {
		t.Errorf("Partner2ID = %v, want %v", retrieved.Partner2ID, partner2ID)
	}
	if retrieved.RelationshipType != domain.RelationMarriage {
		t.Errorf("RelationshipType = %v, want %v", retrieved.RelationshipType, domain.RelationMarriage)
	}
	if retrieved.ChildCount != 2 {
		t.Errorf("ChildCount = %d, want 2", retrieved.ChildCount)
	}
}

func TestReadModelStore_GetFamilyNonExistent(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	nonExistentID := uuid.New()

	retrieved, err := store.GetFamily(ctx, domain.MainBranchID, nonExistentID)
	if err != nil {
		t.Fatalf("GetFamily() failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetFamily() for non-existent ID = %v, want nil", retrieved)
	}
}

func TestReadModelStore_DeleteFamily(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	familyID := uuid.New()
	family := &repository.FamilyReadModel{
		ID:        familyID,
		Version:   1,
		UpdatedAt: time.Now(),
	}

	// Save family with children
	err := store.SaveFamily(ctx, domain.MainBranchID, family)
	if err != nil {
		t.Fatalf("SaveFamily() failed: %v", err)
	}

	childID := uuid.New()
	child := &repository.FamilyChildReadModel{
		FamilyID:         familyID,
		PersonID:         childID,
		PersonGivenName:  "Child",
		PersonSurname:    "",
		RelationshipType: domain.ChildBiological,
	}
	err = store.SaveFamilyChild(ctx, domain.MainBranchID, child)
	if err != nil {
		t.Fatalf("SaveFamilyChild() failed: %v", err)
	}

	// Delete family
	err = store.DeleteFamily(ctx, domain.MainBranchID, familyID)
	if err != nil {
		t.Fatalf("DeleteFamily() failed: %v", err)
	}

	// Verify family is deleted
	retrieved, err := store.GetFamily(ctx, domain.MainBranchID, familyID)
	if err != nil {
		t.Fatalf("GetFamily() after delete failed: %v", err)
	}
	if retrieved != nil {
		t.Errorf("GetFamily() after delete = %v, want nil", retrieved)
	}

	// Verify children are also deleted
	children, err := store.GetFamilyChildren(ctx, domain.MainBranchID, familyID)
	if err != nil {
		t.Fatalf("GetFamilyChildren() after delete failed: %v", err)
	}
	if len(children) != 0 {
		t.Errorf("len(children) after delete = %d, want 0", len(children))
	}
}

func TestReadModelStore_ListFamilies(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Create test families
	for i := 0; i < 5; i++ {
		family := &repository.FamilyReadModel{
			ID:        uuid.New(),
			Version:   1,
			UpdatedAt: time.Now(),
		}
		err := store.SaveFamily(ctx, domain.MainBranchID, family)
		if err != nil {
			t.Fatalf("SaveFamily() failed: %v", err)
		}
	}

	tests := []struct {
		name      string
		opts      repository.ListOptions
		wantCount int
		wantTotal int
	}{
		{
			name: "list all",
			opts: repository.ListOptions{
				Limit:  10,
				Offset: 0,
			},
			wantCount: 5,
			wantTotal: 5,
		},
		{
			name: "pagination first page",
			opts: repository.ListOptions{
				Limit:  3,
				Offset: 0,
			},
			wantCount: 3,
			wantTotal: 5,
		},
		{
			name: "pagination second page",
			opts: repository.ListOptions{
				Limit:  3,
				Offset: 3,
			},
			wantCount: 2,
			wantTotal: 5,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results, total, err := store.ListFamilies(ctx, tt.opts)
			if err != nil {
				t.Fatalf("ListFamilies() failed: %v", err)
			}

			if len(results) != tt.wantCount {
				t.Errorf("len(results) = %d, want %d", len(results), tt.wantCount)
			}

			if total != tt.wantTotal {
				t.Errorf("total = %d, want %d", total, tt.wantTotal)
			}
		})
	}
}

func TestReadModelStore_GetFamiliesForPerson(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	otherPersonID := uuid.New()

	// Create families where person is partner
	family1 := &repository.FamilyReadModel{
		ID:         uuid.New(),
		Partner1ID: &personID,
		Version:    1,
		UpdatedAt:  time.Now(),
	}
	err := store.SaveFamily(ctx, domain.MainBranchID, family1)
	if err != nil {
		t.Fatalf("SaveFamily() 1 failed: %v", err)
	}

	family2 := &repository.FamilyReadModel{
		ID:         uuid.New(),
		Partner2ID: &personID,
		Version:    1,
		UpdatedAt:  time.Now(),
	}
	err = store.SaveFamily(ctx, domain.MainBranchID, family2)
	if err != nil {
		t.Fatalf("SaveFamily() 2 failed: %v", err)
	}

	// Create family where person is not involved
	family3 := &repository.FamilyReadModel{
		ID:         uuid.New(),
		Partner1ID: &otherPersonID,
		Version:    1,
		UpdatedAt:  time.Now(),
	}
	err = store.SaveFamily(ctx, domain.MainBranchID, family3)
	if err != nil {
		t.Fatalf("SaveFamily() 3 failed: %v", err)
	}

	// Get families for person
	families, err := store.GetFamiliesForPerson(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("GetFamiliesForPerson() failed: %v", err)
	}

	if len(families) != 2 {
		t.Fatalf("len(families) = %d, want 2", len(families))
	}

	// Verify correct families are returned
	foundIDs := make(map[uuid.UUID]bool)
	for _, f := range families {
		foundIDs[f.ID] = true
	}

	if !foundIDs[family1.ID] {
		t.Errorf("expected to find family1 in results")
	}
	if !foundIDs[family2.ID] {
		t.Errorf("expected to find family2 in results")
	}
	if foundIDs[family3.ID] {
		t.Errorf("did not expect to find family3 in results")
	}
}

// FamilyChild operations

func TestReadModelStore_SaveAndGetFamilyChildren(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	familyID := uuid.New()
	childID := uuid.New()

	child := &repository.FamilyChildReadModel{
		FamilyID:         familyID,
		PersonID:         childID,
		PersonGivenName:  "Child",
		PersonSurname:    "Doe",
		RelationshipType: domain.ChildBiological,
	}

	// Save family child
	err := store.SaveFamilyChild(ctx, domain.MainBranchID, child)
	if err != nil {
		t.Fatalf("SaveFamilyChild() failed: %v", err)
	}

	// Get family children
	children, err := store.GetFamilyChildren(ctx, domain.MainBranchID, familyID)
	if err != nil {
		t.Fatalf("GetFamilyChildren() failed: %v", err)
	}

	if len(children) != 1 {
		t.Fatalf("len(children) = %d, want 1", len(children))
	}

	retrieved := children[0]
	if retrieved.FamilyID != familyID {
		t.Errorf("FamilyID = %v, want %v", retrieved.FamilyID, familyID)
	}
	if retrieved.PersonID != childID {
		t.Errorf("PersonID = %v, want %v", retrieved.PersonID, childID)
	}
	if retrieved.RelationshipType != domain.ChildBiological {
		t.Errorf("RelationshipType = %v, want %v", retrieved.RelationshipType, domain.ChildBiological)
	}
}

func TestReadModelStore_SaveFamilyChildUpdate(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	familyID := uuid.New()
	childID := uuid.New()

	child := &repository.FamilyChildReadModel{
		FamilyID:         familyID,
		PersonID:         childID,
		PersonGivenName:  "Child",
		PersonSurname:    "Doe",
		RelationshipType: domain.ChildBiological,
	}

	// Save initial
	err := store.SaveFamilyChild(ctx, domain.MainBranchID, child)
	if err != nil {
		t.Fatalf("SaveFamilyChild() failed: %v", err)
	}

	// Update relationship type
	child.RelationshipType = domain.ChildAdopted
	err = store.SaveFamilyChild(ctx, domain.MainBranchID, child)
	if err != nil {
		t.Fatalf("SaveFamilyChild() update failed: %v", err)
	}

	// Verify update
	children, err := store.GetFamilyChildren(ctx, domain.MainBranchID, familyID)
	if err != nil {
		t.Fatalf("GetFamilyChildren() failed: %v", err)
	}

	if len(children) != 1 {
		t.Fatalf("len(children) = %d, want 1", len(children))
	}

	if children[0].RelationshipType != domain.ChildAdopted {
		t.Errorf("RelationshipType = %v, want %v", children[0].RelationshipType, domain.ChildAdopted)
	}
}

func TestReadModelStore_DeleteFamilyChild(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	familyID := uuid.New()
	child1ID := uuid.New()
	child2ID := uuid.New()

	// Add two children
	child1 := &repository.FamilyChildReadModel{
		FamilyID:         familyID,
		PersonID:         child1ID,
		PersonGivenName:  "Child 1",
		PersonSurname:    "",
		RelationshipType: domain.ChildBiological,
	}
	err := store.SaveFamilyChild(ctx, domain.MainBranchID, child1)
	if err != nil {
		t.Fatalf("SaveFamilyChild() 1 failed: %v", err)
	}

	child2 := &repository.FamilyChildReadModel{
		FamilyID:         familyID,
		PersonID:         child2ID,
		PersonGivenName:  "Child 2",
		PersonSurname:    "",
		RelationshipType: domain.ChildBiological,
	}
	err = store.SaveFamilyChild(ctx, domain.MainBranchID, child2)
	if err != nil {
		t.Fatalf("SaveFamilyChild() 2 failed: %v", err)
	}

	// Delete one child
	err = store.DeleteFamilyChild(ctx, domain.MainBranchID, familyID, child1ID)
	if err != nil {
		t.Fatalf("DeleteFamilyChild() failed: %v", err)
	}

	// Verify only one child remains
	children, err := store.GetFamilyChildren(ctx, domain.MainBranchID, familyID)
	if err != nil {
		t.Fatalf("GetFamilyChildren() failed: %v", err)
	}

	if len(children) != 1 {
		t.Fatalf("len(children) = %d, want 1", len(children))
	}

	if children[0].PersonID != child2ID {
		t.Errorf("remaining child PersonID = %v, want %v", children[0].PersonID, child2ID)
	}
}

func TestReadModelStore_GetChildrenOfFamily(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	familyID := uuid.New()
	child1ID := uuid.New()
	child2ID := uuid.New()

	// Save persons
	person1 := &repository.PersonReadModel{
		ID:        child1ID,
		GivenName: "Alice",
		Surname:   "Doe",
		FullName:  "Alice Doe",
		UpdatedAt: time.Now(),
	}
	err := store.SavePerson(ctx, domain.MainBranchID, person1)
	if err != nil {
		t.Fatalf("SavePerson() 1 failed: %v", err)
	}

	person2 := &repository.PersonReadModel{
		ID:        child2ID,
		GivenName: "Bob",
		Surname:   "Doe",
		FullName:  "Bob Doe",
		UpdatedAt: time.Now(),
	}
	err = store.SavePerson(ctx, domain.MainBranchID, person2)
	if err != nil {
		t.Fatalf("SavePerson() 2 failed: %v", err)
	}

	// Save family children
	child1 := &repository.FamilyChildReadModel{
		FamilyID:         familyID,
		PersonID:         child1ID,
		PersonGivenName:  "Alice",
		PersonSurname:    "Doe",
		RelationshipType: domain.ChildBiological,
	}
	err = store.SaveFamilyChild(ctx, domain.MainBranchID, child1)
	if err != nil {
		t.Fatalf("SaveFamilyChild() 1 failed: %v", err)
	}

	child2 := &repository.FamilyChildReadModel{
		FamilyID:         familyID,
		PersonID:         child2ID,
		PersonGivenName:  "Bob",
		PersonSurname:    "Doe",
		RelationshipType: domain.ChildBiological,
	}
	err = store.SaveFamilyChild(ctx, domain.MainBranchID, child2)
	if err != nil {
		t.Fatalf("SaveFamilyChild() 2 failed: %v", err)
	}

	// Get children of family
	children, err := store.GetChildrenOfFamily(ctx, domain.MainBranchID, familyID)
	if err != nil {
		t.Fatalf("GetChildrenOfFamily() failed: %v", err)
	}

	if len(children) != 2 {
		t.Fatalf("len(children) = %d, want 2", len(children))
	}

	// Verify both persons are returned
	foundIDs := make(map[uuid.UUID]bool)
	for _, c := range children {
		foundIDs[c.ID] = true
	}

	if !foundIDs[child1ID] {
		t.Errorf("expected to find child1 in results")
	}
	if !foundIDs[child2ID] {
		t.Errorf("expected to find child2 in results")
	}
}

func TestReadModelStore_GetChildFamily(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	familyID := uuid.New()
	childID := uuid.New()
	otherChildID := uuid.New()

	// Save family
	family := &repository.FamilyReadModel{
		ID:        familyID,
		Version:   1,
		UpdatedAt: time.Now(),
	}
	err := store.SaveFamily(ctx, domain.MainBranchID, family)
	if err != nil {
		t.Fatalf("SaveFamily() failed: %v", err)
	}

	// Save family child
	child := &repository.FamilyChildReadModel{
		FamilyID:         familyID,
		PersonID:         childID,
		PersonGivenName:  "Child",
		PersonSurname:    "Doe",
		RelationshipType: domain.ChildBiological,
	}
	err = store.SaveFamilyChild(ctx, domain.MainBranchID, child)
	if err != nil {
		t.Fatalf("SaveFamilyChild() failed: %v", err)
	}

	// Get child family
	retrievedFamily, err := store.GetChildFamily(ctx, domain.MainBranchID, childID)
	if err != nil {
		t.Fatalf("GetChildFamily() failed: %v", err)
	}

	if retrievedFamily == nil {
		t.Fatal("GetChildFamily() returned nil")
	}

	if retrievedFamily.ID != familyID {
		t.Errorf("Family ID = %v, want %v", retrievedFamily.ID, familyID)
	}

	// Get child family for person not in any family
	retrievedFamily, err = store.GetChildFamily(ctx, domain.MainBranchID, otherChildID)
	if err != nil {
		t.Fatalf("GetChildFamily() for non-child failed: %v", err)
	}

	if retrievedFamily != nil {
		t.Errorf("GetChildFamily() for non-child = %v, want nil", retrievedFamily)
	}
}

// PedigreeEdge operations

func TestReadModelStore_SaveAndGetPedigreeEdge(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	fatherID := uuid.New()
	motherID := uuid.New()
	// The parent names resolve from the persons (#1207).
	for id, given := range map[uuid.UUID]string{fatherID: "John", motherID: "Jane"} {
		if err := store.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
			ID: id, GivenName: given, Surname: "Doe", FullName: given + " Doe",
		}); err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	edge := &repository.PedigreeEdge{
		PersonID: personID,
		FatherID: &fatherID,
		MotherID: &motherID,
	}

	// Save pedigree edge
	err := store.SavePedigreeEdge(ctx, domain.MainBranchID, edge)
	if err != nil {
		t.Fatalf("SavePedigreeEdge() failed: %v", err)
	}

	// Get pedigree edge
	retrieved, err := store.GetPedigreeEdge(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("GetPedigreeEdge() failed: %v", err)
	}

	if retrieved == nil {
		t.Fatal("GetPedigreeEdge() returned nil")
	}

	// Verify fields
	if retrieved.PersonID != personID {
		t.Errorf("PersonID = %v, want %v", retrieved.PersonID, personID)
	}
	if retrieved.FatherID == nil || *retrieved.FatherID != fatherID {
		t.Errorf("FatherID = %v, want %v", retrieved.FatherID, fatherID)
	}
	if retrieved.MotherID == nil || *retrieved.MotherID != motherID {
		t.Errorf("MotherID = %v, want %v", retrieved.MotherID, motherID)
	}
	if retrieved.FatherName != "John Doe" {
		t.Errorf("FatherName = %s, want John Doe", retrieved.FatherName)
	}
	if retrieved.MotherName != "Jane Doe" {
		t.Errorf("MotherName = %s, want Jane Doe", retrieved.MotherName)
	}
}

func TestReadModelStore_GetPedigreeEdgeNonExistent(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	nonExistentID := uuid.New()

	retrieved, err := store.GetPedigreeEdge(ctx, domain.MainBranchID, nonExistentID)
	if err != nil {
		t.Fatalf("GetPedigreeEdge() failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetPedigreeEdge() for non-existent ID = %v, want nil", retrieved)
	}
}

func TestReadModelStore_DeletePedigreeEdge(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	fatherID := uuid.New()

	edge := &repository.PedigreeEdge{
		PersonID: personID,
		FatherID: &fatherID,
	}

	// Save pedigree edge
	err := store.SavePedigreeEdge(ctx, domain.MainBranchID, edge)
	if err != nil {
		t.Fatalf("SavePedigreeEdge() failed: %v", err)
	}

	// Delete pedigree edge
	err = store.DeletePedigreeEdge(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("DeletePedigreeEdge() failed: %v", err)
	}

	// Verify edge is deleted
	retrieved, err := store.GetPedigreeEdge(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("GetPedigreeEdge() after delete failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetPedigreeEdge() after delete = %v, want nil", retrieved)
	}
}

// Reset operation

func TestReadModelStore_Reset(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Add data
	personID := uuid.New()
	person := &repository.PersonReadModel{
		ID:        personID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
		UpdatedAt: time.Now(),
	}
	err := store.SavePerson(ctx, domain.MainBranchID, person)
	if err != nil {
		t.Fatalf("SavePerson() failed: %v", err)
	}

	familyID := uuid.New()
	family := &repository.FamilyReadModel{
		ID:        familyID,
		Version:   1,
		UpdatedAt: time.Now(),
	}
	err = store.SaveFamily(ctx, domain.MainBranchID, family)
	if err != nil {
		t.Fatalf("SaveFamily() failed: %v", err)
	}

	child := &repository.FamilyChildReadModel{
		FamilyID:         familyID,
		PersonID:         personID,
		PersonGivenName:  "John",
		PersonSurname:    "Doe",
		RelationshipType: domain.ChildBiological,
	}
	err = store.SaveFamilyChild(ctx, domain.MainBranchID, child)
	if err != nil {
		t.Fatalf("SaveFamilyChild() failed: %v", err)
	}

	edge := &repository.PedigreeEdge{
		PersonID: personID,
	}
	err = store.SavePedigreeEdge(ctx, domain.MainBranchID, edge)
	if err != nil {
		t.Fatalf("SavePedigreeEdge() failed: %v", err)
	}

	// Reset
	store.Reset()

	// Verify everything is cleared
	retrievedPerson, err := store.GetPerson(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("GetPerson() after reset failed: %v", err)
	}
	if retrievedPerson != nil {
		t.Errorf("GetPerson() after reset = %v, want nil", retrievedPerson)
	}

	retrievedFamily, err := store.GetFamily(ctx, domain.MainBranchID, familyID)
	if err != nil {
		t.Fatalf("GetFamily() after reset failed: %v", err)
	}
	if retrievedFamily != nil {
		t.Errorf("GetFamily() after reset = %v, want nil", retrievedFamily)
	}

	children, err := store.GetFamilyChildren(ctx, domain.MainBranchID, familyID)
	if err != nil {
		t.Fatalf("GetFamilyChildren() after reset failed: %v", err)
	}
	if len(children) != 0 {
		t.Errorf("len(children) after reset = %d, want 0", len(children))
	}

	retrievedEdge, err := store.GetPedigreeEdge(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("GetPedigreeEdge() after reset failed: %v", err)
	}
	if retrievedEdge != nil {
		t.Errorf("GetPedigreeEdge() after reset = %v, want nil", retrievedEdge)
	}
}

// Source CRUD operations

func TestReadModelStore_SaveAndGetSource(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	source := &repository.SourceReadModel{
		ID:         uuid.New(),
		SourceType: domain.SourceBook,
		Title:      "Census of 1900",
		Author:     "US Census Bureau",
		Publisher:  "NARA",
		Version:    1,
		UpdatedAt:  time.Now(),
	}

	// Save source
	err := store.SaveSource(ctx, domain.MainBranchID, source)
	if err != nil {
		t.Fatalf("SaveSource() failed: %v", err)
	}

	// Get source
	retrieved, err := store.GetSource(ctx, domain.MainBranchID, source.ID)
	if err != nil {
		t.Fatalf("GetSource() failed: %v", err)
	}

	if retrieved == nil {
		t.Fatal("GetSource() returned nil")
	}

	// Verify fields
	if retrieved.ID != source.ID {
		t.Errorf("ID = %v, want %v", retrieved.ID, source.ID)
	}
	if retrieved.Title != source.Title {
		t.Errorf("Title = %s, want %s", retrieved.Title, source.Title)
	}
	if retrieved.SourceType != source.SourceType {
		t.Errorf("SourceType = %s, want %s", retrieved.SourceType, source.SourceType)
	}
}

func TestReadModelStore_GetSourceNonExistent(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	nonExistentID := uuid.New()

	retrieved, err := store.GetSource(ctx, domain.MainBranchID, nonExistentID)
	if err != nil {
		t.Fatalf("GetSource() failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetSource() for non-existent ID = %v, want nil", retrieved)
	}
}

func TestReadModelStore_ListSources(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Create test sources
	sources := []*repository.SourceReadModel{
		{
			ID:         uuid.New(),
			SourceType: domain.SourceBook,
			Title:      "Book A",
			UpdatedAt:  time.Now().Add(-3 * time.Hour),
		},
		{
			ID:         uuid.New(),
			SourceType: domain.SourceCensus,
			Title:      "Census 1900",
			UpdatedAt:  time.Now().Add(-2 * time.Hour),
		},
		{
			ID:         uuid.New(),
			SourceType: domain.SourceBook,
			Title:      "Book B",
			UpdatedAt:  time.Now().Add(-1 * time.Hour),
		},
	}

	for _, s := range sources {
		err := store.SaveSource(ctx, domain.MainBranchID, s)
		if err != nil {
			t.Fatalf("SaveSource() failed: %v", err)
		}
	}

	tests := []struct {
		name      string
		opts      repository.ListOptions
		wantCount int
		wantTotal int
	}{
		{
			name: "list all",
			opts: repository.ListOptions{
				Limit:  10,
				Offset: 0,
				Sort:   "title",
				Order:  "asc",
			},
			wantCount: 3,
			wantTotal: 3,
		},
		{
			name: "pagination first page",
			opts: repository.ListOptions{
				Limit:  2,
				Offset: 0,
				Sort:   "title",
				Order:  "asc",
			},
			wantCount: 2,
			wantTotal: 3,
		},
		{
			name: "pagination second page",
			opts: repository.ListOptions{
				Limit:  2,
				Offset: 2,
				Sort:   "title",
				Order:  "asc",
			},
			wantCount: 1,
			wantTotal: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results, total, err := store.ListSources(ctx, tt.opts)
			if err != nil {
				t.Fatalf("ListSources() failed: %v", err)
			}

			if len(results) != tt.wantCount {
				t.Errorf("len(results) = %d, want %d", len(results), tt.wantCount)
			}

			if total != tt.wantTotal {
				t.Errorf("total = %d, want %d", total, tt.wantTotal)
			}
		})
	}
}

func TestReadModelStore_SearchSources(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Create test sources
	sources := []*repository.SourceReadModel{
		{
			ID:         uuid.New(),
			SourceType: domain.SourceBook,
			Title:      "Census of 1900",
			Author:     "US Census Bureau",
			UpdatedAt:  time.Now(),
		},
		{
			ID:         uuid.New(),
			SourceType: domain.SourceBook,
			Title:      "History of Springfield",
			Author:     "John Smith",
			UpdatedAt:  time.Now(),
		},
		{
			ID:         uuid.New(),
			SourceType: domain.SourceCensus,
			Title:      "Census of 1910",
			UpdatedAt:  time.Now(),
		},
	}

	for _, s := range sources {
		err := store.SaveSource(ctx, domain.MainBranchID, s)
		if err != nil {
			t.Fatalf("SaveSource() failed: %v", err)
		}
	}

	tests := []struct {
		name      string
		query     string
		limit     int
		wantCount int
	}{
		{
			name:      "search by title",
			query:     "Census",
			limit:     10,
			wantCount: 2,
		},
		{
			name:      "search by author",
			query:     "Smith",
			limit:     10,
			wantCount: 1,
		},
		{
			name:      "search case insensitive",
			query:     "CENSUS",
			limit:     10,
			wantCount: 2,
		},
		{
			name:      "search with limit",
			query:     "Census",
			limit:     1,
			wantCount: 1,
		},
		{
			name:      "search no results",
			query:     "Nonexistent",
			limit:     10,
			wantCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results, err := store.SearchSources(ctx, domain.MainBranchID, tt.query, tt.limit)
			if err != nil {
				t.Fatalf("SearchSources() failed: %v", err)
			}

			if len(results) != tt.wantCount {
				t.Errorf("len(results) = %d, want %d", len(results), tt.wantCount)
			}
		})
	}
}

func TestReadModelStore_DeleteSource(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	source := &repository.SourceReadModel{
		ID:         uuid.New(),
		SourceType: domain.SourceBook,
		Title:      "Test Source",
		UpdatedAt:  time.Now(),
	}

	// Save source
	err := store.SaveSource(ctx, domain.MainBranchID, source)
	if err != nil {
		t.Fatalf("SaveSource() failed: %v", err)
	}

	// Delete source
	err = store.DeleteSource(ctx, domain.MainBranchID, source.ID)
	if err != nil {
		t.Fatalf("DeleteSource() failed: %v", err)
	}

	// Verify deleted
	retrieved, err := store.GetSource(ctx, domain.MainBranchID, source.ID)
	if err != nil {
		t.Fatalf("GetSource() after delete failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetSource() after delete = %v, want nil", retrieved)
	}
}

// Citation CRUD operations

func TestReadModelStore_SaveAndGetCitation(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	sourceID := uuid.New()
	factOwnerID := uuid.New()

	citation := &repository.CitationReadModel{
		ID:            uuid.New(),
		SourceID:      sourceID,
		FactType:      domain.FactPersonBirth,
		FactOwnerID:   factOwnerID,
		Page:          "123",
		SourceQuality: domain.SourceOriginal,
		Version:       1,
	}

	// Save citation
	err := store.SaveCitation(ctx, domain.MainBranchID, citation)
	if err != nil {
		t.Fatalf("SaveCitation() failed: %v", err)
	}

	// Get citation
	retrieved, err := store.GetCitation(ctx, domain.MainBranchID, citation.ID)
	if err != nil {
		t.Fatalf("GetCitation() failed: %v", err)
	}

	if retrieved == nil {
		t.Fatal("GetCitation() returned nil")
	}

	// Verify fields
	if retrieved.ID != citation.ID {
		t.Errorf("ID = %v, want %v", retrieved.ID, citation.ID)
	}
	if retrieved.SourceID != sourceID {
		t.Errorf("SourceID = %v, want %v", retrieved.SourceID, sourceID)
	}
	if retrieved.FactType != domain.FactPersonBirth {
		t.Errorf("FactType = %s, want %s", retrieved.FactType, domain.FactPersonBirth)
	}
}

func TestReadModelStore_GetCitationNonExistent(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	nonExistentID := uuid.New()

	retrieved, err := store.GetCitation(ctx, domain.MainBranchID, nonExistentID)
	if err != nil {
		t.Fatalf("GetCitation() failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetCitation() for non-existent ID = %v, want nil", retrieved)
	}
}

func TestReadModelStore_GetCitationsForSource(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	sourceID := uuid.New()
	otherSourceID := uuid.New()
	factOwnerID := uuid.New()

	// Create citations for source
	citation1 := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    sourceID,
		FactType:    domain.FactPersonBirth,
		FactOwnerID: factOwnerID,
	}
	citation2 := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    sourceID,
		FactType:    domain.FactPersonDeath,
		FactOwnerID: factOwnerID,
	}
	citation3 := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    otherSourceID,
		FactType:    domain.FactPersonBirth,
		FactOwnerID: factOwnerID,
	}

	store.SaveCitation(ctx, domain.MainBranchID, citation1)
	store.SaveCitation(ctx, domain.MainBranchID, citation2)
	store.SaveCitation(ctx, domain.MainBranchID, citation3)

	// Get citations for source
	citations, err := store.GetCitationsForSource(ctx, domain.MainBranchID, sourceID)
	if err != nil {
		t.Fatalf("GetCitationsForSource() failed: %v", err)
	}

	if len(citations) != 2 {
		t.Errorf("len(citations) = %d, want 2", len(citations))
	}

	// Verify correct citations returned
	foundIDs := make(map[uuid.UUID]bool)
	for _, c := range citations {
		foundIDs[c.ID] = true
	}

	if !foundIDs[citation1.ID] {
		t.Error("expected to find citation1")
	}
	if !foundIDs[citation2.ID] {
		t.Error("expected to find citation2")
	}
	if foundIDs[citation3.ID] {
		t.Error("did not expect to find citation3")
	}
}

func TestReadModelStore_GetCitationsForPerson(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	sourceID := uuid.New()
	personID := uuid.New()
	otherPersonID := uuid.New()

	// Create citations for person
	citation1 := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    sourceID,
		FactType:    domain.FactPersonBirth,
		FactOwnerID: personID,
	}
	citation2 := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    sourceID,
		FactType:    domain.FactPersonDeath,
		FactOwnerID: personID,
	}
	citation3 := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    sourceID,
		FactType:    domain.FactPersonBirth,
		FactOwnerID: otherPersonID,
	}

	store.SaveCitation(ctx, domain.MainBranchID, citation1)
	store.SaveCitation(ctx, domain.MainBranchID, citation2)
	store.SaveCitation(ctx, domain.MainBranchID, citation3)

	// Get citations for person
	citations, err := store.GetCitationsForPerson(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("GetCitationsForPerson() failed: %v", err)
	}

	if len(citations) != 2 {
		t.Errorf("len(citations) = %d, want 2", len(citations))
	}
}

func TestReadModelStore_GetCitationsForFact(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	sourceID := uuid.New()
	personID := uuid.New()
	otherPersonID := uuid.New()

	// Create citations for person's birth fact
	citation1 := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    sourceID,
		FactType:    domain.FactPersonBirth,
		FactOwnerID: personID,
		Page:        "10",
	}
	citation2 := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    sourceID,
		FactType:    domain.FactPersonBirth,
		FactOwnerID: personID,
		Page:        "11",
	}
	// Create citation for same person but different fact
	citation3 := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    sourceID,
		FactType:    domain.FactPersonDeath,
		FactOwnerID: personID,
	}
	// Create citation for different person's birth
	citation4 := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    sourceID,
		FactType:    domain.FactPersonBirth,
		FactOwnerID: otherPersonID,
	}

	store.SaveCitation(ctx, domain.MainBranchID, citation1)
	store.SaveCitation(ctx, domain.MainBranchID, citation2)
	store.SaveCitation(ctx, domain.MainBranchID, citation3)
	store.SaveCitation(ctx, domain.MainBranchID, citation4)

	// Get citations for person's birth fact
	citations, err := store.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactPersonBirth, personID)
	if err != nil {
		t.Fatalf("GetCitationsForFact() failed: %v", err)
	}

	if len(citations) != 2 {
		t.Errorf("len(citations) = %d, want 2", len(citations))
	}

	// Verify correct citations returned
	foundIDs := make(map[uuid.UUID]bool)
	for _, c := range citations {
		foundIDs[c.ID] = true
		// All returned citations should match the fact type and owner
		if c.FactType != domain.FactPersonBirth {
			t.Errorf("FactType = %s, want %s", c.FactType, domain.FactPersonBirth)
		}
		if c.FactOwnerID != personID {
			t.Errorf("FactOwnerID = %v, want %v", c.FactOwnerID, personID)
		}
	}

	if !foundIDs[citation1.ID] {
		t.Error("expected to find citation1")
	}
	if !foundIDs[citation2.ID] {
		t.Error("expected to find citation2")
	}
	if foundIDs[citation3.ID] {
		t.Error("did not expect to find citation3 (different fact type)")
	}
	if foundIDs[citation4.ID] {
		t.Error("did not expect to find citation4 (different person)")
	}
}

func TestReadModelStore_DeleteCitation(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	citation := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    uuid.New(),
		FactType:    domain.FactPersonBirth,
		FactOwnerID: uuid.New(),
	}

	// Save citation
	err := store.SaveCitation(ctx, domain.MainBranchID, citation)
	if err != nil {
		t.Fatalf("SaveCitation() failed: %v", err)
	}

	// Delete citation
	err = store.DeleteCitation(ctx, domain.MainBranchID, citation.ID)
	if err != nil {
		t.Fatalf("DeleteCitation() failed: %v", err)
	}

	// Verify deleted
	retrieved, err := store.GetCitation(ctx, domain.MainBranchID, citation.ID)
	if err != nil {
		t.Fatalf("GetCitation() after delete failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetCitation() after delete = %v, want nil", retrieved)
	}
}

// Media CRUD operations

func TestReadModelStore_SaveAndGetMedia(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	entityID := uuid.New()
	media := &repository.MediaReadModel{
		ID:            uuid.New(),
		EntityType:    "person",
		EntityID:      entityID,
		Title:         "Test Photo",
		Description:   "A test photo",
		MimeType:      "image/jpeg",
		MediaType:     domain.MediaPhoto,
		Filename:      "test.jpg",
		FileSize:      1024,
		FileData:      []byte("fake image data"),
		ThumbnailData: []byte("fake thumbnail"),
		Version:       1,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}

	// Save media
	err := store.SaveMedia(ctx, domain.MainBranchID, media)
	if err != nil {
		t.Fatalf("SaveMedia() failed: %v", err)
	}

	// Get media (metadata only)
	retrieved, err := store.GetMedia(ctx, domain.MainBranchID, media.ID)
	if err != nil {
		t.Fatalf("GetMedia() failed: %v", err)
	}

	if retrieved == nil {
		t.Fatal("GetMedia() returned nil")
	}

	if retrieved.Title != media.Title {
		t.Errorf("Title = %s, want %s", retrieved.Title, media.Title)
	}

	// GetMedia should NOT include binary data
	if len(retrieved.FileData) > 0 {
		t.Error("GetMedia() should not include FileData")
	}
	if len(retrieved.ThumbnailData) > 0 {
		t.Error("GetMedia() should not include ThumbnailData")
	}
}

func TestReadModelStore_GetMediaWithData(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	entityID := uuid.New()
	media := &repository.MediaReadModel{
		ID:            uuid.New(),
		EntityType:    "person",
		EntityID:      entityID,
		Title:         "Test Photo",
		MimeType:      "image/jpeg",
		FileData:      []byte("fake image data"),
		ThumbnailData: []byte("fake thumbnail"),
		Version:       1,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}

	// Save media
	err := store.SaveMedia(ctx, domain.MainBranchID, media)
	if err != nil {
		t.Fatalf("SaveMedia() failed: %v", err)
	}

	// Get media with data
	retrieved, err := store.GetMediaWithData(ctx, domain.MainBranchID, media.ID)
	if err != nil {
		t.Fatalf("GetMediaWithData() failed: %v", err)
	}

	if retrieved == nil {
		t.Fatal("GetMediaWithData() returned nil")
	}

	// Should include binary data
	if len(retrieved.FileData) == 0 {
		t.Error("GetMediaWithData() should include FileData")
	}
	if len(retrieved.ThumbnailData) == 0 {
		t.Error("GetMediaWithData() should include ThumbnailData")
	}
}

func TestReadModelStore_GetMediaThumbnail(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	entityID := uuid.New()
	thumbnailData := []byte("fake thumbnail data")
	media := &repository.MediaReadModel{
		ID:            uuid.New(),
		EntityType:    "person",
		EntityID:      entityID,
		Title:         "Test Photo",
		ThumbnailData: thumbnailData,
		Version:       1,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}

	// Save media
	err := store.SaveMedia(ctx, domain.MainBranchID, media)
	if err != nil {
		t.Fatalf("SaveMedia() failed: %v", err)
	}

	// Get thumbnail
	retrieved, err := store.GetMediaThumbnail(ctx, domain.MainBranchID, media.ID)
	if err != nil {
		t.Fatalf("GetMediaThumbnail() failed: %v", err)
	}

	if !bytes.Equal(retrieved.Data, thumbnailData) {
		t.Errorf("GetMediaThumbnail() = %s, want %s", retrieved.Data, thumbnailData)
	}

	// Non-existent media
	retrieved, err = store.GetMediaThumbnail(ctx, domain.MainBranchID, uuid.New())
	if err != nil {
		t.Fatalf("GetMediaThumbnail() for non-existent failed: %v", err)
	}
	if !retrieved.Empty() {
		t.Error("GetMediaThumbnail() for non-existent should return none")
	}
}

func TestReadModelStore_ListMediaForEntity(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	entityID := uuid.New()
	otherEntityID := uuid.New()

	// Create media for entity
	for i := 0; i < 5; i++ {
		media := &repository.MediaReadModel{
			ID:         uuid.New(),
			EntityType: "person",
			EntityID:   entityID,
			Title:      "Photo " + string(rune('A'+i)),
			Version:    1,
			CreatedAt:  time.Now().Add(time.Duration(i) * time.Hour),
			UpdatedAt:  time.Now(),
		}
		_ = store.SaveMedia(ctx, domain.MainBranchID, media)
	}

	// Create media for different entity
	otherMedia := &repository.MediaReadModel{
		ID:         uuid.New(),
		EntityType: "person",
		EntityID:   otherEntityID,
		Title:      "Other Photo",
		Version:    1,
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}
	_ = store.SaveMedia(ctx, domain.MainBranchID, otherMedia)

	// List all for entity
	results, total, err := store.ListMediaForEntity(ctx, "person", entityID, repository.ListOptions{})
	if err != nil {
		t.Fatalf("ListMediaForEntity() failed: %v", err)
	}

	if total != 5 {
		t.Errorf("total = %d, want 5", total)
	}

	if len(results) != 5 {
		t.Errorf("len(results) = %d, want 5", len(results))
	}

	// Results should not include binary data
	for _, r := range results {
		if len(r.FileData) > 0 {
			t.Error("ListMediaForEntity() should not include FileData")
		}
	}

	// List with pagination
	results, total, err = store.ListMediaForEntity(ctx, "person", entityID, repository.ListOptions{Limit: 2, Offset: 1})
	if err != nil {
		t.Fatalf("ListMediaForEntity() with pagination failed: %v", err)
	}

	if total != 5 {
		t.Errorf("total with pagination = %d, want 5", total)
	}

	if len(results) != 2 {
		t.Errorf("len(results) with limit = %d, want 2", len(results))
	}
}

func TestReadModelStore_DeleteMedia(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	media := &repository.MediaReadModel{
		ID:         uuid.New(),
		EntityType: "person",
		EntityID:   uuid.New(),
		Title:      "To Delete",
		Version:    1,
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}

	// Save media
	err := store.SaveMedia(ctx, domain.MainBranchID, media)
	if err != nil {
		t.Fatalf("SaveMedia() failed: %v", err)
	}

	// Delete media
	err = store.DeleteMedia(ctx, domain.MainBranchID, media.ID)
	if err != nil {
		t.Fatalf("DeleteMedia() failed: %v", err)
	}

	// Verify deleted
	retrieved, err := store.GetMedia(ctx, domain.MainBranchID, media.ID)
	if err != nil {
		t.Fatalf("GetMedia() after delete failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetMedia() after delete = %v, want nil", retrieved)
	}
}

func TestReadModelStore_GetMedia_NotFound(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Get non-existent media
	retrieved, err := store.GetMedia(ctx, domain.MainBranchID, uuid.New())
	if err != nil {
		t.Fatalf("GetMedia() for non-existent failed: %v", err)
	}

	if retrieved != nil {
		t.Error("GetMedia() for non-existent should return nil")
	}

	// GetMediaWithData for non-existent
	retrieved, err = store.GetMediaWithData(ctx, domain.MainBranchID, uuid.New())
	if err != nil {
		t.Fatalf("GetMediaWithData() for non-existent failed: %v", err)
	}

	if retrieved != nil {
		t.Error("GetMediaWithData() for non-existent should return nil")
	}
}

// Event CRUD operations

func TestReadModelStore_SaveAndGetEvent(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	event := &repository.EventReadModel{
		ID:          uuid.New(),
		OwnerType:   "person",
		OwnerID:     personID,
		FactType:    domain.FactPersonBurial,
		DateRaw:     "15 JAN 1920",
		Place:       "Springfield Cemetery, IL",
		Description: "Burial service",
		Cause:       "Natural causes",
		Version:     1,
		CreatedAt:   time.Now(),
	}

	// Save event
	err := store.SaveEvent(ctx, domain.MainBranchID, event)
	if err != nil {
		t.Fatalf("SaveEvent() failed: %v", err)
	}

	// Get event
	retrieved, err := store.GetEvent(ctx, domain.MainBranchID, event.ID)
	if err != nil {
		t.Fatalf("GetEvent() failed: %v", err)
	}

	if retrieved == nil {
		t.Fatal("GetEvent() returned nil")
	}

	// Verify fields
	if retrieved.ID != event.ID {
		t.Errorf("ID = %v, want %v", retrieved.ID, event.ID)
	}
	if retrieved.OwnerType != "person" {
		t.Errorf("OwnerType = %s, want person", retrieved.OwnerType)
	}
	if retrieved.OwnerID != personID {
		t.Errorf("OwnerID = %v, want %v", retrieved.OwnerID, personID)
	}
	if retrieved.FactType != domain.FactPersonBurial {
		t.Errorf("FactType = %s, want %s", retrieved.FactType, domain.FactPersonBurial)
	}
	if retrieved.DateRaw != "15 JAN 1920" {
		t.Errorf("DateRaw = %s, want 15 JAN 1920", retrieved.DateRaw)
	}
	if retrieved.Place != "Springfield Cemetery, IL" {
		t.Errorf("Place = %s, want Springfield Cemetery, IL", retrieved.Place)
	}
	if retrieved.Cause != "Natural causes" {
		t.Errorf("Cause = %s, want Natural causes", retrieved.Cause)
	}
}

func TestReadModelStore_GetEventNonExistent(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	nonExistentID := uuid.New()

	retrieved, err := store.GetEvent(ctx, domain.MainBranchID, nonExistentID)
	if err != nil {
		t.Fatalf("GetEvent() failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetEvent() for non-existent ID = %v, want nil", retrieved)
	}
}

func TestReadModelStore_ListEventsForPerson(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	otherPersonID := uuid.New()

	// Create events for person
	events := []*repository.EventReadModel{
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  domain.FactPersonBurial,
			DateRaw:   "15 JAN 1920",
			Place:     "Springfield Cemetery",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  domain.FactPersonBaptism,
			DateRaw:   "1 FEB 1850",
			Place:     "First Church",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   otherPersonID,
			FactType:  domain.FactPersonBurial,
			DateRaw:   "20 MAR 1925",
			Version:   1,
			CreatedAt: time.Now(),
		},
	}

	for _, e := range events {
		err := store.SaveEvent(ctx, domain.MainBranchID, e)
		if err != nil {
			t.Fatalf("SaveEvent() failed: %v", err)
		}
	}

	// List events for person
	results, err := store.ListEventsForPerson(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("ListEventsForPerson() failed: %v", err)
	}

	if len(results) != 2 {
		t.Errorf("len(results) = %d, want 2", len(results))
	}

	// Verify all returned events belong to the person
	for _, e := range results {
		if e.OwnerID != personID {
			t.Errorf("Event OwnerID = %v, want %v", e.OwnerID, personID)
		}
	}
}

func TestReadModelStore_ListEventsForFamily(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	familyID := uuid.New()
	otherFamilyID := uuid.New()

	// Create events for family
	events := []*repository.EventReadModel{
		{
			ID:        uuid.New(),
			OwnerType: "family",
			OwnerID:   familyID,
			FactType:  domain.FactFamilyMarriageBann,
			DateRaw:   "1 JUN 1875",
			Place:     "Springfield Church",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			OwnerType: "family",
			OwnerID:   familyID,
			FactType:  domain.FactFamilyAnnulment,
			DateRaw:   "1 JAN 1890",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			OwnerType: "family",
			OwnerID:   otherFamilyID,
			FactType:  domain.FactFamilyEngagement,
			DateRaw:   "15 MAR 1880",
			Version:   1,
			CreatedAt: time.Now(),
		},
	}

	for _, e := range events {
		err := store.SaveEvent(ctx, domain.MainBranchID, e)
		if err != nil {
			t.Fatalf("SaveEvent() failed: %v", err)
		}
	}

	// List events for family
	results, err := store.ListEventsForFamily(ctx, domain.MainBranchID, familyID)
	if err != nil {
		t.Fatalf("ListEventsForFamily() failed: %v", err)
	}

	if len(results) != 2 {
		t.Errorf("len(results) = %d, want 2", len(results))
	}

	// Verify all returned events belong to the family
	for _, e := range results {
		if e.OwnerID != familyID {
			t.Errorf("Event OwnerID = %v, want %v", e.OwnerID, familyID)
		}
	}
}

func TestReadModelStore_UpdateEvent(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	eventID := uuid.New()
	event := &repository.EventReadModel{
		ID:        eventID,
		OwnerType: "person",
		OwnerID:   uuid.New(),
		FactType:  domain.FactPersonBurial,
		DateRaw:   "15 JAN 1920",
		Place:     "Old Cemetery",
		Version:   1,
		CreatedAt: time.Now(),
	}

	// Save initial version
	err := store.SaveEvent(ctx, domain.MainBranchID, event)
	if err != nil {
		t.Fatalf("SaveEvent() failed: %v", err)
	}

	// Update event
	event.Place = "New Cemetery"
	event.Version = 2

	err = store.SaveEvent(ctx, domain.MainBranchID, event)
	if err != nil {
		t.Fatalf("SaveEvent() update failed: %v", err)
	}

	// Retrieve and verify update
	retrieved, err := store.GetEvent(ctx, domain.MainBranchID, eventID)
	if err != nil {
		t.Fatalf("GetEvent() failed: %v", err)
	}

	if retrieved.Place != "New Cemetery" {
		t.Errorf("Place = %s, want New Cemetery", retrieved.Place)
	}
	if retrieved.Version != 2 {
		t.Errorf("Version = %d, want 2", retrieved.Version)
	}
}

func TestReadModelStore_DeleteEvent(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	event := &repository.EventReadModel{
		ID:        uuid.New(),
		OwnerType: "person",
		OwnerID:   uuid.New(),
		FactType:  domain.FactPersonBurial,
		Version:   1,
		CreatedAt: time.Now(),
	}

	// Save event
	err := store.SaveEvent(ctx, domain.MainBranchID, event)
	if err != nil {
		t.Fatalf("SaveEvent() failed: %v", err)
	}

	// Delete event
	err = store.DeleteEvent(ctx, domain.MainBranchID, event.ID)
	if err != nil {
		t.Fatalf("DeleteEvent() failed: %v", err)
	}

	// Verify event is deleted
	retrieved, err := store.GetEvent(ctx, domain.MainBranchID, event.ID)
	if err != nil {
		t.Fatalf("GetEvent() after delete failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetEvent() after delete = %v, want nil", retrieved)
	}
}

// Attribute CRUD operations

func TestReadModelStore_SaveAndGetAttribute(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	attribute := &repository.AttributeReadModel{
		ID:        uuid.New(),
		PersonID:  personID,
		FactType:  domain.FactPersonOccupation,
		Value:     "Blacksmith",
		DateRaw:   "1880",
		Place:     "Springfield, IL",
		Version:   1,
		CreatedAt: time.Now(),
	}

	// Save attribute
	err := store.SaveAttribute(ctx, domain.MainBranchID, attribute)
	if err != nil {
		t.Fatalf("SaveAttribute() failed: %v", err)
	}

	// Get attribute
	retrieved, err := store.GetAttribute(ctx, domain.MainBranchID, attribute.ID)
	if err != nil {
		t.Fatalf("GetAttribute() failed: %v", err)
	}

	if retrieved == nil {
		t.Fatal("GetAttribute() returned nil")
	}

	// Verify fields
	if retrieved.ID != attribute.ID {
		t.Errorf("ID = %v, want %v", retrieved.ID, attribute.ID)
	}
	if retrieved.PersonID != personID {
		t.Errorf("PersonID = %v, want %v", retrieved.PersonID, personID)
	}
	if retrieved.FactType != domain.FactPersonOccupation {
		t.Errorf("FactType = %s, want %s", retrieved.FactType, domain.FactPersonOccupation)
	}
	if retrieved.Value != "Blacksmith" {
		t.Errorf("Value = %s, want Blacksmith", retrieved.Value)
	}
	if retrieved.DateRaw != "1880" {
		t.Errorf("DateRaw = %s, want 1880", retrieved.DateRaw)
	}
	if retrieved.Place != "Springfield, IL" {
		t.Errorf("Place = %s, want Springfield, IL", retrieved.Place)
	}
}

func TestReadModelStore_GetAttributeNonExistent(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	nonExistentID := uuid.New()

	retrieved, err := store.GetAttribute(ctx, domain.MainBranchID, nonExistentID)
	if err != nil {
		t.Fatalf("GetAttribute() failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetAttribute() for non-existent ID = %v, want nil", retrieved)
	}
}

func TestReadModelStore_ListAttributesForPerson(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	otherPersonID := uuid.New()

	// Create attributes for person
	attributes := []*repository.AttributeReadModel{
		{
			ID:        uuid.New(),
			PersonID:  personID,
			FactType:  domain.FactPersonOccupation,
			Value:     "Blacksmith",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			PersonID:  personID,
			FactType:  domain.FactPersonResidence,
			Value:     "123 Main St",
			DateRaw:   "1880",
			Place:     "Springfield, IL",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			PersonID:  personID,
			FactType:  domain.FactPersonEducation,
			Value:     "Grammar School",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			PersonID:  otherPersonID,
			FactType:  domain.FactPersonOccupation,
			Value:     "Farmer",
			Version:   1,
			CreatedAt: time.Now(),
		},
	}

	for _, a := range attributes {
		err := store.SaveAttribute(ctx, domain.MainBranchID, a)
		if err != nil {
			t.Fatalf("SaveAttribute() failed: %v", err)
		}
	}

	// List attributes for person
	results, err := store.ListAttributesForPerson(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("ListAttributesForPerson() failed: %v", err)
	}

	if len(results) != 3 {
		t.Errorf("len(results) = %d, want 3", len(results))
	}

	// Verify all returned attributes belong to the person
	for _, a := range results {
		if a.PersonID != personID {
			t.Errorf("Attribute PersonID = %v, want %v", a.PersonID, personID)
		}
	}
}

func TestReadModelStore_UpdateAttribute(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	attrID := uuid.New()
	attribute := &repository.AttributeReadModel{
		ID:        attrID,
		PersonID:  uuid.New(),
		FactType:  domain.FactPersonOccupation,
		Value:     "Farmer",
		Version:   1,
		CreatedAt: time.Now(),
	}

	// Save initial version
	err := store.SaveAttribute(ctx, domain.MainBranchID, attribute)
	if err != nil {
		t.Fatalf("SaveAttribute() failed: %v", err)
	}

	// Update attribute
	attribute.Value = "Merchant"
	attribute.Version = 2

	err = store.SaveAttribute(ctx, domain.MainBranchID, attribute)
	if err != nil {
		t.Fatalf("SaveAttribute() update failed: %v", err)
	}

	// Retrieve and verify update
	retrieved, err := store.GetAttribute(ctx, domain.MainBranchID, attrID)
	if err != nil {
		t.Fatalf("GetAttribute() failed: %v", err)
	}

	if retrieved.Value != "Merchant" {
		t.Errorf("Value = %s, want Merchant", retrieved.Value)
	}
	if retrieved.Version != 2 {
		t.Errorf("Version = %d, want 2", retrieved.Version)
	}
}

func TestReadModelStore_DeleteAttribute(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	attribute := &repository.AttributeReadModel{
		ID:        uuid.New(),
		PersonID:  uuid.New(),
		FactType:  domain.FactPersonOccupation,
		Value:     "Farmer",
		Version:   1,
		CreatedAt: time.Now(),
	}

	// Save attribute
	err := store.SaveAttribute(ctx, domain.MainBranchID, attribute)
	if err != nil {
		t.Fatalf("SaveAttribute() failed: %v", err)
	}

	// Delete attribute
	err = store.DeleteAttribute(ctx, domain.MainBranchID, attribute.ID)
	if err != nil {
		t.Fatalf("DeleteAttribute() failed: %v", err)
	}

	// Verify attribute is deleted
	retrieved, err := store.GetAttribute(ctx, domain.MainBranchID, attribute.ID)
	if err != nil {
		t.Fatalf("GetAttribute() after delete failed: %v", err)
	}

	if retrieved != nil {
		t.Errorf("GetAttribute() after delete = %v, want nil", retrieved)
	}
}

func TestReadModelStore_MultipleAttributeTypes(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()

	// Test all attribute types
	attributeTypes := []domain.FactType{
		domain.FactPersonOccupation,
		domain.FactPersonResidence,
		domain.FactPersonEducation,
		domain.FactPersonReligion,
		domain.FactPersonTitle,
	}

	for i, factType := range attributeTypes {
		attr := &repository.AttributeReadModel{
			ID:        uuid.New(),
			PersonID:  personID,
			FactType:  factType,
			Value:     "Test Value " + string(rune('A'+i)),
			Version:   1,
			CreatedAt: time.Now(),
		}
		err := store.SaveAttribute(ctx, domain.MainBranchID, attr)
		if err != nil {
			t.Fatalf("SaveAttribute() for %s failed: %v", factType, err)
		}
	}

	// List all attributes
	results, err := store.ListAttributesForPerson(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("ListAttributesForPerson() failed: %v", err)
	}

	if len(results) != len(attributeTypes) {
		t.Errorf("len(results) = %d, want %d", len(results), len(attributeTypes))
	}

	// Verify each type is present
	foundTypes := make(map[domain.FactType]bool)
	for _, a := range results {
		foundTypes[a.FactType] = true
	}

	for _, factType := range attributeTypes {
		if !foundTypes[factType] {
			t.Errorf("expected to find attribute with FactType %s", factType)
		}
	}
}

func TestReadModelStore_MultipleEventTypes(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	familyID := uuid.New()

	// Test person event types
	personEventTypes := []domain.FactType{
		domain.FactPersonBurial,
		domain.FactPersonCremation,
		domain.FactPersonBaptism,
		domain.FactPersonChristening,
		domain.FactPersonEmigration,
		domain.FactPersonImmigration,
		domain.FactPersonNaturalization,
		domain.FactPersonCensus,
	}

	for i, factType := range personEventTypes {
		event := &repository.EventReadModel{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  factType,
			DateRaw:   "1 JAN 18" + string(rune('5'+i%5)) + "0",
			Version:   1,
			CreatedAt: time.Now(),
		}
		err := store.SaveEvent(ctx, domain.MainBranchID, event)
		if err != nil {
			t.Fatalf("SaveEvent() for person %s failed: %v", factType, err)
		}
	}

	// Test family event types
	familyEventTypes := []domain.FactType{
		domain.FactFamilyMarriageBann,
		domain.FactFamilyMarriageContract,
		domain.FactFamilyMarriageLicense,
		domain.FactFamilyMarriageSettlement,
		domain.FactFamilyAnnulment,
		domain.FactFamilyEngagement,
	}

	for i, factType := range familyEventTypes {
		event := &repository.EventReadModel{
			ID:        uuid.New(),
			OwnerType: "family",
			OwnerID:   familyID,
			FactType:  factType,
			DateRaw:   "1 JUN 187" + string(rune('0'+i)),
			Version:   1,
			CreatedAt: time.Now(),
		}
		err := store.SaveEvent(ctx, domain.MainBranchID, event)
		if err != nil {
			t.Fatalf("SaveEvent() for family %s failed: %v", factType, err)
		}
	}

	// List person events
	personResults, err := store.ListEventsForPerson(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("ListEventsForPerson() failed: %v", err)
	}

	if len(personResults) != len(personEventTypes) {
		t.Errorf("len(personResults) = %d, want %d", len(personResults), len(personEventTypes))
	}

	// List family events
	familyResults, err := store.ListEventsForFamily(ctx, domain.MainBranchID, familyID)
	if err != nil {
		t.Fatalf("ListEventsForFamily() failed: %v", err)
	}

	if len(familyResults) != len(familyEventTypes) {
		t.Errorf("len(familyResults) = %d, want %d", len(familyResults), len(familyEventTypes))
	}
}

// Browse tests

func TestReadModelStore_GetSurnameIndex(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Add persons with various surnames
	persons := []struct {
		surname string
		count   int
	}{
		{"Smith", 3},
		{"Anderson", 2},
		{"Brown", 1},
	}

	for _, p := range persons {
		for i := 0; i < p.count; i++ {
			person := &repository.PersonReadModel{
				ID:        uuid.New(),
				GivenName: "Person",
				Surname:   p.surname,
				FullName:  "Person " + p.surname,
				Version:   1,
				UpdatedAt: time.Now(),
			}
			err := store.SavePerson(ctx, domain.MainBranchID, person)
			if err != nil {
				t.Fatalf("SavePerson() failed: %v", err)
			}
		}
	}

	// Get surname index
	entries, letterCounts, err := store.GetSurnameIndex(ctx, domain.MainBranchID, repository.Privacy{})
	if err != nil {
		t.Fatalf("GetSurnameIndex() failed: %v", err)
	}

	if len(entries) != 3 {
		t.Errorf("len(entries) = %d, want 3", len(entries))
	}

	if len(letterCounts) == 0 {
		t.Error("letterCounts should not be empty")
	}
}

func TestReadModelStore_GetSurnamesByLetter(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Add persons starting with 'S'
	surnames := []string{"Smith", "Simpson", "Sanders"}
	for _, surname := range surnames {
		person := &repository.PersonReadModel{
			ID:        uuid.New(),
			GivenName: "Person",
			Surname:   surname,
			FullName:  "Person " + surname,
			Version:   1,
			UpdatedAt: time.Now(),
		}
		err := store.SavePerson(ctx, domain.MainBranchID, person)
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	// Add person starting with 'J'
	person := &repository.PersonReadModel{
		ID:        uuid.New(),
		GivenName: "John",
		Surname:   "Jones",
		FullName:  "John Jones",
		Version:   1,
		UpdatedAt: time.Now(),
	}
	_ = store.SavePerson(ctx, domain.MainBranchID, person)

	// Get surnames starting with S
	entries, err := store.GetSurnamesByLetter(ctx, domain.MainBranchID, "S", repository.Privacy{})
	if err != nil {
		t.Fatalf("GetSurnamesByLetter() failed: %v", err)
	}

	if len(entries) != 3 {
		t.Errorf("len(entries) = %d, want 3", len(entries))
	}
}

func TestReadModelStore_GetPersonsBySurname(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Add multiple Smiths
	for i := 0; i < 3; i++ {
		person := &repository.PersonReadModel{
			ID:        uuid.New(),
			GivenName: "Person",
			Surname:   "Smith",
			FullName:  "Person Smith",
			Version:   1,
			UpdatedAt: time.Now(),
		}
		err := store.SavePerson(ctx, domain.MainBranchID, person)
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	// Add a Jones
	jones := &repository.PersonReadModel{
		ID:        uuid.New(),
		GivenName: "John",
		Surname:   "Jones",
		FullName:  "John Jones",
		Version:   1,
		UpdatedAt: time.Now(),
	}
	_ = store.SavePerson(ctx, domain.MainBranchID, jones)

	// Get Smiths
	opts := repository.ListOptions{Limit: 10}
	persons, total, err := store.GetPersonsBySurname(ctx, "Smith", opts)
	if err != nil {
		t.Fatalf("GetPersonsBySurname() failed: %v", err)
	}

	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(persons) != 3 {
		t.Errorf("len(persons) = %d, want 3", len(persons))
	}
}

func TestReadModelStore_GetPlaceHierarchy(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Add persons with places
	places := []string{
		"New York, NY, USA",
		"Boston, MA, USA",
		"London, England, UK",
	}
	for _, place := range places {
		person := &repository.PersonReadModel{
			ID:         uuid.New(),
			GivenName:  "Person",
			Surname:    "Test",
			FullName:   "Person Test",
			BirthPlace: place,
			Version:    1,
			UpdatedAt:  time.Now(),
		}
		err := store.SavePerson(ctx, domain.MainBranchID, person)
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	// Get top-level places
	level, err := store.GetPlaceHierarchy(ctx, domain.MainBranchID, uuid.Nil, repository.Privacy{})
	if err != nil {
		t.Fatalf("GetPlaceHierarchy() failed: %v", err)
	}

	if len(level.Places) == 0 {
		t.Error("entries should not be empty")
	}
}

func TestReadModelStore_GetPersonsByPlace(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Add persons from USA
	for i := 0; i < 3; i++ {
		person := &repository.PersonReadModel{
			ID:         uuid.New(),
			GivenName:  "Person",
			Surname:    "USA",
			FullName:   "Person USA",
			BirthPlace: "New York, USA",
			Version:    1,
			UpdatedAt:  time.Now(),
		}
		err := store.SavePerson(ctx, domain.MainBranchID, person)
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	// Add person from UK
	ukPerson := &repository.PersonReadModel{
		ID:         uuid.New(),
		GivenName:  "Person",
		Surname:    "UK",
		FullName:   "Person UK",
		BirthPlace: "London, UK",
		Version:    1,
		UpdatedAt:  time.Now(),
	}
	_ = store.SavePerson(ctx, domain.MainBranchID, ukPerson)

	// Get persons from USA
	opts := repository.ListOptions{Limit: 10}
	persons, total, err := store.GetPersonsByPlace(ctx, repository.PlaceID("usa"), opts)
	if err != nil {
		t.Fatalf("GetPersonsByPlace() failed: %v", err)
	}

	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(persons) != 3 {
		t.Errorf("len(persons) = %d, want 3", len(persons))
	}
}

func TestReadModelStore_GetCemeteryIndex_Empty(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	entries, err := store.GetCemeteryIndex(ctx, domain.MainBranchID, repository.Privacy{})
	if err != nil {
		t.Fatalf("GetCemeteryIndex() failed: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("len(entries) = %d, want 0", len(entries))
	}
}

func TestReadModelStore_GetCemeteryIndex(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	person1 := uuid.New()
	person2 := uuid.New()
	person3 := uuid.New()

	// Save persons so they can be looked up
	for _, id := range []uuid.UUID{person1, person2, person3} {
		err := store.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
			ID:        id,
			GivenName: "Person",
			Surname:   "Test",
			FullName:  "Person Test",
			Version:   1,
			UpdatedAt: time.Now(),
		})
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	// Create burial/cremation events at various places
	events := []*repository.EventReadModel{
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   person1,
			FactType:  domain.FactPersonBurial,
			Place:     "Oakwood Cemetery, Springfield, IL",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   person2,
			FactType:  domain.FactPersonBurial,
			Place:     "Oakwood Cemetery, Springfield, IL",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   person3,
			FactType:  domain.FactPersonCremation,
			Place:     "Rose Hills Memorial Park",
			Version:   1,
			CreatedAt: time.Now(),
		},
		// A non-burial event should not appear
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   person1,
			FactType:  domain.FactPersonBaptism,
			Place:     "St. Mary's Church",
			Version:   1,
			CreatedAt: time.Now(),
		},
		// A burial event with empty place should not appear
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   person1,
			FactType:  domain.FactPersonBurial,
			Place:     "",
			Version:   1,
			CreatedAt: time.Now(),
		},
	}

	for _, e := range events {
		if err := store.SaveEvent(ctx, domain.MainBranchID, e); err != nil {
			t.Fatalf("SaveEvent() failed: %v", err)
		}
	}

	entries, err := store.GetCemeteryIndex(ctx, domain.MainBranchID, repository.Privacy{})
	if err != nil {
		t.Fatalf("GetCemeteryIndex() failed: %v", err)
	}

	if len(entries) != 2 {
		t.Fatalf("len(entries) = %d, want 2", len(entries))
	}

	// Should be sorted alphabetically
	if entries[0].Place != "Oakwood Cemetery, Springfield, IL" {
		t.Errorf("entries[0].Place = %q, want %q", entries[0].Place, "Oakwood Cemetery, Springfield, IL")
	}
	if entries[0].Count != 2 {
		t.Errorf("entries[0].Count = %d, want 2", entries[0].Count)
	}
	if entries[1].Place != "Rose Hills Memorial Park" {
		t.Errorf("entries[1].Place = %q, want %q", entries[1].Place, "Rose Hills Memorial Park")
	}
	if entries[1].Count != 1 {
		t.Errorf("entries[1].Count = %d, want 1", entries[1].Count)
	}
}

func TestReadModelStore_GetCemeteryIndex_DistinctPersons(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	err := store.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        personID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
		Version:   1,
		UpdatedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("SavePerson() failed: %v", err)
	}

	// Same person has both burial and cremation at the same place
	for _, ft := range []domain.FactType{domain.FactPersonBurial, domain.FactPersonCremation} {
		err := store.SaveEvent(ctx, domain.MainBranchID, &repository.EventReadModel{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  ft,
			Place:     "Green Lawn Cemetery",
			Version:   1,
			CreatedAt: time.Now(),
		})
		if err != nil {
			t.Fatalf("SaveEvent() failed: %v", err)
		}
	}

	entries, err := store.GetCemeteryIndex(ctx, domain.MainBranchID, repository.Privacy{})
	if err != nil {
		t.Fatalf("GetCemeteryIndex() failed: %v", err)
	}

	if len(entries) != 1 {
		t.Fatalf("len(entries) = %d, want 1", len(entries))
	}
	// Count should be 1 (distinct person), not 2 (two events)
	if entries[0].Count != 1 {
		t.Errorf("entries[0].Count = %d, want 1 (distinct persons)", entries[0].Count)
	}
}

func TestReadModelStore_GetPersonsByCemetery(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	person1 := uuid.New()
	person2 := uuid.New()
	person3 := uuid.New()

	// Save persons
	persons := []struct {
		id      uuid.UUID
		given   string
		surname string
	}{
		{person1, "Alice", "Smith"},
		{person2, "Bob", "Jones"},
		{person3, "Charlie", "Brown"},
	}
	for _, p := range persons {
		err := store.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
			ID:        p.id,
			GivenName: p.given,
			Surname:   p.surname,
			FullName:  p.given + " " + p.surname,
			Version:   1,
			UpdatedAt: time.Now(),
		})
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	// person1 and person2 buried at same cemetery
	for _, pid := range []uuid.UUID{person1, person2} {
		err := store.SaveEvent(ctx, domain.MainBranchID, &repository.EventReadModel{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   pid,
			FactType:  domain.FactPersonBurial,
			Place:     "Oakwood Cemetery",
			Version:   1,
			CreatedAt: time.Now(),
		})
		if err != nil {
			t.Fatalf("SaveEvent() failed: %v", err)
		}
	}

	// person3 cremated elsewhere
	err := store.SaveEvent(ctx, domain.MainBranchID, &repository.EventReadModel{
		ID:        uuid.New(),
		OwnerType: "person",
		OwnerID:   person3,
		FactType:  domain.FactPersonCremation,
		Place:     "Rose Hills Memorial Park",
		Version:   1,
		CreatedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("SaveEvent() failed: %v", err)
	}

	// Query for Oakwood Cemetery
	opts := repository.ListOptions{Limit: 10}
	results, total, err := store.GetPersonsByCemetery(ctx, "Oakwood Cemetery", opts)
	if err != nil {
		t.Fatalf("GetPersonsByCemetery() failed: %v", err)
	}

	if total != 2 {
		t.Errorf("total = %d, want 2", total)
	}
	if len(results) != 2 {
		t.Errorf("len(results) = %d, want 2", len(results))
	}

	// Should be sorted by surname: Jones before Smith
	if len(results) == 2 {
		if results[0].Surname != "Jones" {
			t.Errorf("results[0].Surname = %q, want %q", results[0].Surname, "Jones")
		}
		if results[1].Surname != "Smith" {
			t.Errorf("results[1].Surname = %q, want %q", results[1].Surname, "Smith")
		}
	}
}

func TestReadModelStore_GetPersonsByCemetery_CaseInsensitive(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	err := store.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        personID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
		Version:   1,
		UpdatedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("SavePerson() failed: %v", err)
	}

	err = store.SaveEvent(ctx, domain.MainBranchID, &repository.EventReadModel{
		ID:        uuid.New(),
		OwnerType: "person",
		OwnerID:   personID,
		FactType:  domain.FactPersonBurial,
		Place:     "Oakwood Cemetery",
		Version:   1,
		CreatedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("SaveEvent() failed: %v", err)
	}

	// Search with different case
	opts := repository.ListOptions{Limit: 10}
	results, total, err := store.GetPersonsByCemetery(ctx, "oakwood cemetery", opts)
	if err != nil {
		t.Fatalf("GetPersonsByCemetery() failed: %v", err)
	}

	if total != 1 {
		t.Errorf("total = %d, want 1 (case-insensitive)", total)
	}
	if len(results) != 1 {
		t.Errorf("len(results) = %d, want 1", len(results))
	}
}

func TestReadModelStore_GetPersonsByCemetery_Pagination(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Create 5 persons all buried at the same cemetery
	for i := 0; i < 5; i++ {
		pid := uuid.New()
		err := store.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
			ID:        pid,
			GivenName: "Person",
			Surname:   "Test",
			FullName:  "Person Test",
			Version:   1,
			UpdatedAt: time.Now(),
		})
		if err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}

		err = store.SaveEvent(ctx, domain.MainBranchID, &repository.EventReadModel{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   pid,
			FactType:  domain.FactPersonBurial,
			Place:     "Central Cemetery",
			Version:   1,
			CreatedAt: time.Now(),
		})
		if err != nil {
			t.Fatalf("SaveEvent() failed: %v", err)
		}
	}

	// First page
	opts := repository.ListOptions{Limit: 2, Offset: 0}
	results, total, err := store.GetPersonsByCemetery(ctx, "Central Cemetery", opts)
	if err != nil {
		t.Fatalf("GetPersonsByCemetery() page 1 failed: %v", err)
	}
	if total != 5 {
		t.Errorf("total = %d, want 5", total)
	}
	if len(results) != 2 {
		t.Errorf("page 1 len(results) = %d, want 2", len(results))
	}

	// Second page
	opts = repository.ListOptions{Limit: 2, Offset: 2}
	results, _, err = store.GetPersonsByCemetery(ctx, "Central Cemetery", opts)
	if err != nil {
		t.Fatalf("GetPersonsByCemetery() page 2 failed: %v", err)
	}
	if len(results) != 2 {
		t.Errorf("page 2 len(results) = %d, want 2", len(results))
	}

	// Third page (last one, 1 remaining)
	opts = repository.ListOptions{Limit: 2, Offset: 4}
	results, _, err = store.GetPersonsByCemetery(ctx, "Central Cemetery", opts)
	if err != nil {
		t.Fatalf("GetPersonsByCemetery() page 3 failed: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("page 3 len(results) = %d, want 1", len(results))
	}
}

func TestReadModelStore_GetPersonsByCemetery_Empty(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	opts := repository.ListOptions{Limit: 10}
	results, total, err := store.GetPersonsByCemetery(ctx, "Nonexistent Cemetery", opts)
	if err != nil {
		t.Fatalf("GetPersonsByCemetery() failed: %v", err)
	}

	if total != 0 {
		t.Errorf("total = %d, want 0", total)
	}
	if len(results) != 0 {
		t.Errorf("len(results) = %d, want 0", len(results))
	}
}

// Map location tests

func TestReadModelStore_GetMapLocations_Empty(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	results, err := store.GetMapLocations(ctx, domain.MainBranchID, repository.Privacy{})
	if err != nil {
		t.Fatalf("GetMapLocations() failed: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("len(results) = %d, want 0", len(results))
	}
}

func TestReadModelStore_GetMapLocations_BirthOnly(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	lat := "N42.3601"
	lon := "W71.0589"
	person := &repository.PersonReadModel{
		ID:             uuid.New(),
		GivenName:      "John",
		Surname:        "Smith",
		FullName:       "John Smith",
		BirthPlace:     "Boston, Massachusetts, USA",
		BirthPlaceLat:  &lat,
		BirthPlaceLong: &lon,
		Version:        1,
		UpdatedAt:      time.Now(),
	}
	if err := store.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatalf("SavePerson() failed: %v", err)
	}

	results, err := store.GetMapLocations(ctx, domain.MainBranchID, repository.Privacy{})
	if err != nil {
		t.Fatalf("GetMapLocations() failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1", len(results))
	}
	if results[0].Place != "Boston, Massachusetts, USA" {
		t.Errorf("Place = %q, want %q", results[0].Place, "Boston, Massachusetts, USA")
	}
	if results[0].EventType != "birth" {
		t.Errorf("EventType = %q, want %q", results[0].EventType, "birth")
	}
	if results[0].Latitude != 42.3601 {
		t.Errorf("Latitude = %v, want %v", results[0].Latitude, 42.3601)
	}
	if results[0].Longitude != -71.0589 {
		t.Errorf("Longitude = %v, want %v", results[0].Longitude, -71.0589)
	}
	if results[0].Count != 1 {
		t.Errorf("Count = %d, want 1", results[0].Count)
	}
	want := []repository.MapPerson{{ID: person.ID, GivenName: "John", Surname: "Smith"}}
	if !reflect.DeepEqual(results[0].Persons, want) {
		t.Errorf("Persons = %+v, want %+v", results[0].Persons, want)
	}
}

func TestReadModelStore_GetMapLocations_BirthAndDeath(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	bLat, bLon := "N42.3601", "W71.0589"
	dLat, dLon := "N40.7128", "W74.0060"
	person := &repository.PersonReadModel{
		ID:             uuid.New(),
		GivenName:      "Jane",
		Surname:        "Doe",
		FullName:       "Jane Doe",
		BirthPlace:     "Boston, MA",
		BirthPlaceLat:  &bLat,
		BirthPlaceLong: &bLon,
		DeathPlace:     "New York, NY",
		DeathPlaceLat:  &dLat,
		DeathPlaceLong: &dLon,
		Version:        1,
		UpdatedAt:      time.Now(),
	}
	if err := store.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatalf("SavePerson() failed: %v", err)
	}

	results, err := store.GetMapLocations(ctx, domain.MainBranchID, repository.Privacy{})
	if err != nil {
		t.Fatalf("GetMapLocations() failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2 (one birth, one death)", len(results))
	}

	// Results should be sorted by place then event type
	birthFound, deathFound := false, false
	for _, r := range results {
		if r.EventType == "birth" {
			birthFound = true
			if r.Place != "Boston, MA" {
				t.Errorf("birth Place = %q, want %q", r.Place, "Boston, MA")
			}
		}
		if r.EventType == "death" {
			deathFound = true
			if r.Place != "New York, NY" {
				t.Errorf("death Place = %q, want %q", r.Place, "New York, NY")
			}
		}
	}
	if !birthFound {
		t.Error("birth location not found")
	}
	if !deathFound {
		t.Error("death location not found")
	}
}

func TestReadModelStore_GetMapLocations_Aggregation(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	lat, lon := "N42.3601", "W71.0589"
	for i := 0; i < 3; i++ {
		p := &repository.PersonReadModel{
			ID:             uuid.New(),
			GivenName:      fmt.Sprintf("Person%d", i),
			Surname:        "Test",
			FullName:       fmt.Sprintf("Person%d Test", i),
			BirthPlace:     "Boston, MA",
			BirthPlaceLat:  &lat,
			BirthPlaceLong: &lon,
			Version:        1,
			UpdatedAt:      time.Now(),
		}
		if err := store.SavePerson(ctx, domain.MainBranchID, p); err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	results, err := store.GetMapLocations(ctx, domain.MainBranchID, repository.Privacy{})
	if err != nil {
		t.Fatalf("GetMapLocations() failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("len(results) = %d, want 1 (aggregated)", len(results))
	}
	if results[0].Count != 3 {
		t.Errorf("Count = %d, want 3", results[0].Count)
	}
	if len(results[0].Persons) != 3 {
		t.Errorf("len(Persons) = %d, want 3", len(results[0].Persons))
	}
}

func TestReadModelStore_GetMapLocations_NoCoordinates(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// Person without coordinates should be excluded
	person := &repository.PersonReadModel{
		ID:         uuid.New(),
		GivenName:  "No",
		Surname:    "Coords",
		FullName:   "No Coords",
		BirthPlace: "Unknown Place",
		Version:    1,
		UpdatedAt:  time.Now(),
	}
	if err := store.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatalf("SavePerson() failed: %v", err)
	}

	results, err := store.GetMapLocations(ctx, domain.MainBranchID, repository.Privacy{})
	if err != nil {
		t.Fatalf("GetMapLocations() failed: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("len(results) = %d, want 0 (no coordinates)", len(results))
	}
}

func TestReadModelStore_GetMapLocations_AxisChecked(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	// #801: a direction letter from the other axis, or an out-of-range value,
	// is skipped rather than plotted; only the valid pins remain.
	str := func(s string) *string { return &s }
	persons := []*repository.PersonReadModel{
		{ID: uuid.New(), BirthPlace: "Boston", BirthPlaceLat: str("N42.3601"), BirthPlaceLong: str("W71.0589")},
		{ID: uuid.New(), BirthPlace: "Swapped Latitude", BirthPlaceLat: str("E42.3601"), BirthPlaceLong: str("W71.0589")},
		{ID: uuid.New(), BirthPlace: "Swapped Longitude", BirthPlaceLat: str("N42.3601"), BirthPlaceLong: str("S71.0589")},
		{ID: uuid.New(), BirthPlace: "Out Of Range", BirthPlaceLat: str("N95"), BirthPlaceLong: str("E10")},
		{ID: uuid.New(), DeathPlace: "Paris", DeathPlaceLat: str("N48.8566"), DeathPlaceLong: str("E2.3522")},
		{ID: uuid.New(), DeathPlace: "Bad Death", DeathPlaceLat: str("N48.8566"), DeathPlaceLong: str("E200")},
	}
	for _, p := range persons {
		p.Version = 1
		if err := store.SavePerson(ctx, domain.MainBranchID, p); err != nil {
			t.Fatalf("SavePerson() failed: %v", err)
		}
	}

	results, err := store.GetMapLocations(ctx, domain.MainBranchID, repository.Privacy{})
	if err != nil {
		t.Fatalf("GetMapLocations() failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("GetMapLocations = %+v, want only the Boston birth and Paris death pins", results)
	}
	for _, r := range results {
		if (r.Place != "Boston" || r.EventType != "birth") && (r.Place != "Paris" || r.EventType != "death") {
			t.Errorf("unexpected pin %+v", r)
		}
	}
}

// Global List methods for export

func TestReadModelStore_ListEvents(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	familyID := uuid.New()

	// Create some events for different owners
	events := []*repository.EventReadModel{
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  domain.FactPersonBurial,
			DateRaw:   "15 JAN 1920",
			Place:     "Springfield Cemetery",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  domain.FactPersonBaptism,
			DateRaw:   "25 DEC 1850",
			Place:     "St. Mary's Church",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			OwnerType: "family",
			OwnerID:   familyID,
			FactType:  domain.FactFamilyMarriage,
			DateRaw:   "10 JUN 1875",
			Place:     "Springfield, IL",
			Version:   1,
			CreatedAt: time.Now(),
		},
	}

	for _, e := range events {
		err := store.SaveEvent(ctx, domain.MainBranchID, e)
		if err != nil {
			t.Fatalf("SaveEvent() failed: %v", err)
		}
	}

	// Test ListEvents returns all events
	results, total, err := store.ListEvents(ctx, repository.ListOptions{Limit: 100})
	if err != nil {
		t.Fatalf("ListEvents() failed: %v", err)
	}

	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(results) != 3 {
		t.Errorf("len(results) = %d, want 3", len(results))
	}

	// Test with limit
	results, total, err = store.ListEvents(ctx, repository.ListOptions{Limit: 2})
	if err != nil {
		t.Fatalf("ListEvents() with limit failed: %v", err)
	}

	if total != 3 {
		t.Errorf("total with limit = %d, want 3", total)
	}
	if len(results) != 2 {
		t.Errorf("len(results) with limit = %d, want 2", len(results))
	}
}

func TestReadModelStore_ListCitations(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	sourceID := uuid.New()
	personID := uuid.New()

	// Create some citations
	citations := []*repository.CitationReadModel{
		{
			ID:          uuid.New(),
			SourceID:    sourceID,
			SourceTitle: "Census 1850",
			FactType:    domain.FactPersonBirth,
			FactOwnerID: personID,
			Page:        "p. 42",
			Version:     1,
			CreatedAt:   time.Now(),
		},
		{
			ID:          uuid.New(),
			SourceID:    sourceID,
			SourceTitle: "Census 1850",
			FactType:    domain.FactPersonDeath,
			FactOwnerID: personID,
			Page:        "p. 100",
			Version:     1,
			CreatedAt:   time.Now(),
		},
	}

	for _, c := range citations {
		err := store.SaveCitation(ctx, domain.MainBranchID, c)
		if err != nil {
			t.Fatalf("SaveCitation() failed: %v", err)
		}
	}

	// Test ListCitations returns all citations
	results, total, err := store.ListCitations(ctx, repository.ListOptions{Limit: 100})
	if err != nil {
		t.Fatalf("ListCitations() failed: %v", err)
	}

	if total != 2 {
		t.Errorf("total = %d, want 2", total)
	}
	if len(results) != 2 {
		t.Errorf("len(results) = %d, want 2", len(results))
	}

	// Test with limit
	results, total, err = store.ListCitations(ctx, repository.ListOptions{Limit: 1})
	if err != nil {
		t.Fatalf("ListCitations() with limit failed: %v", err)
	}

	if total != 2 {
		t.Errorf("total with limit = %d, want 2", total)
	}
	if len(results) != 1 {
		t.Errorf("len(results) with limit = %d, want 1", len(results))
	}
}

func TestReadModelStore_ListAttributes(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	person2ID := uuid.New()

	// Create some attributes for different persons
	attributes := []*repository.AttributeReadModel{
		{
			ID:        uuid.New(),
			PersonID:  personID,
			FactType:  domain.FactPersonOccupation,
			Value:     "Farmer",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			PersonID:  personID,
			FactType:  domain.FactPersonReligion,
			Value:     "Methodist",
			Version:   1,
			CreatedAt: time.Now(),
		},
		{
			ID:        uuid.New(),
			PersonID:  person2ID,
			FactType:  domain.FactPersonOccupation,
			Value:     "Merchant",
			Version:   1,
			CreatedAt: time.Now(),
		},
	}

	for _, a := range attributes {
		err := store.SaveAttribute(ctx, domain.MainBranchID, a)
		if err != nil {
			t.Fatalf("SaveAttribute() failed: %v", err)
		}
	}

	// Test ListAttributes returns all attributes
	results, total, err := store.ListAttributes(ctx, repository.ListOptions{Limit: 100})
	if err != nil {
		t.Fatalf("ListAttributes() failed: %v", err)
	}

	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(results) != 3 {
		t.Errorf("len(results) = %d, want 3", len(results))
	}

	// Test with limit
	results, total, err = store.ListAttributes(ctx, repository.ListOptions{Limit: 2})
	if err != nil {
		t.Fatalf("ListAttributes() with limit failed: %v", err)
	}

	if total != 3 {
		t.Errorf("total with limit = %d, want 3", total)
	}
	if len(results) != 2 {
		t.Errorf("len(results) with limit = %d, want 2", len(results))
	}
}

// Evidence Analysis CRUD operations

func TestReadModelStore_SaveAndGetEvidenceAnalysis(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	analysis := &repository.EvidenceAnalysisReadModel{
		ID:              uuid.New(),
		FactType:        domain.FactPersonBirth,
		SubjectID:       uuid.New(),
		CitationIDsJSON: `["` + uuid.New().String() + `"]`,
		Conclusion:      "Birth confirmed by certificate",
		ResearchStatus:  domain.ResearchStatusCertain,
		Notes:           "Primary source",
		Version:         1,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}

	err := store.SaveEvidenceAnalysis(ctx, domain.MainBranchID, analysis)
	if err != nil {
		t.Fatalf("SaveEvidenceAnalysis() failed: %v", err)
	}

	retrieved, err := store.GetEvidenceAnalysis(ctx, domain.MainBranchID, analysis.ID)
	if err != nil {
		t.Fatalf("GetEvidenceAnalysis() failed: %v", err)
	}
	if retrieved == nil {
		t.Fatal("EvidenceAnalysis not found")
	}
	if retrieved.Conclusion != "Birth confirmed by certificate" {
		t.Errorf("Conclusion = %s, want Birth confirmed by certificate", retrieved.Conclusion)
	}
	if retrieved.ResearchStatus != domain.ResearchStatusCertain {
		t.Errorf("ResearchStatus = %s, want certain", retrieved.ResearchStatus)
	}

	// Test not found
	notFound, err := store.GetEvidenceAnalysis(ctx, domain.MainBranchID, uuid.New())
	if err != nil {
		t.Fatalf("GetEvidenceAnalysis() not found failed: %v", err)
	}
	if notFound != nil {
		t.Error("Expected nil for non-existent analysis")
	}

	// Test delete
	err = store.DeleteEvidenceAnalysis(ctx, domain.MainBranchID, analysis.ID)
	if err != nil {
		t.Fatalf("DeleteEvidenceAnalysis() failed: %v", err)
	}
	deleted, err := store.GetEvidenceAnalysis(ctx, domain.MainBranchID, analysis.ID)
	if err != nil {
		t.Fatalf("GetEvidenceAnalysis() after delete failed: %v", err)
	}
	if deleted != nil {
		t.Error("Analysis should be deleted")
	}
}

func TestReadModelStore_ListEvidenceAnalyses(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		a := &repository.EvidenceAnalysisReadModel{
			ID:         uuid.New(),
			FactType:   domain.FactPersonBirth,
			SubjectID:  uuid.New(),
			Conclusion: fmt.Sprintf("Conclusion %d", i),
			Version:    1,
			CreatedAt:  time.Now(),
			UpdatedAt:  time.Now().Add(time.Duration(i) * time.Second),
		}
		if err := store.SaveEvidenceAnalysis(ctx, domain.MainBranchID, a); err != nil {
			t.Fatalf("SaveEvidenceAnalysis() failed: %v", err)
		}
	}

	results, total, err := store.ListEvidenceAnalyses(ctx, repository.ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("ListEvidenceAnalyses() failed: %v", err)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(results) != 3 {
		t.Errorf("len(results) = %d, want 3", len(results))
	}

	// Test pagination
	results, total, err = store.ListEvidenceAnalyses(ctx, repository.ListOptions{Limit: 2})
	if err != nil {
		t.Fatalf("ListEvidenceAnalyses() paginated failed: %v", err)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(results) != 2 {
		t.Errorf("len(results) = %d, want 2", len(results))
	}
}

// Evidence Conflict CRUD operations

func TestReadModelStore_SaveAndGetEvidenceConflict(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	conflict := &repository.EvidenceConflictReadModel{
		ID:              uuid.New(),
		FactType:        domain.FactPersonBirth,
		SubjectID:       uuid.New(),
		AnalysisIDsJSON: `["` + uuid.New().String() + `","` + uuid.New().String() + `"]`,
		Description:     "Conflicting birth dates",
		Status:          domain.ConflictStatusOpen,
		Version:         1,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}

	err := store.SaveEvidenceConflict(ctx, domain.MainBranchID, conflict)
	if err != nil {
		t.Fatalf("SaveEvidenceConflict() failed: %v", err)
	}

	retrieved, err := store.GetEvidenceConflict(ctx, domain.MainBranchID, conflict.ID)
	if err != nil {
		t.Fatalf("GetEvidenceConflict() failed: %v", err)
	}
	if retrieved == nil {
		t.Fatal("EvidenceConflict not found")
	}
	if retrieved.Description != "Conflicting birth dates" {
		t.Errorf("Description = %s, want Conflicting birth dates", retrieved.Description)
	}
	if retrieved.Status != domain.ConflictStatusOpen {
		t.Errorf("Status = %s, want open", retrieved.Status)
	}

	// Test update (resolve)
	conflict.Resolution = "Certificate is authoritative"
	conflict.Status = domain.ConflictStatusResolved
	conflict.Version = 2
	err = store.SaveEvidenceConflict(ctx, domain.MainBranchID, conflict)
	if err != nil {
		t.Fatalf("SaveEvidenceConflict() update failed: %v", err)
	}

	updated, err := store.GetEvidenceConflict(ctx, domain.MainBranchID, conflict.ID)
	if err != nil {
		t.Fatalf("GetEvidenceConflict() after update failed: %v", err)
	}
	if updated.Status != domain.ConflictStatusResolved {
		t.Errorf("Status after update = %s, want resolved", updated.Status)
	}
	if updated.Resolution != "Certificate is authoritative" {
		t.Errorf("Resolution = %s, want Certificate is authoritative", updated.Resolution)
	}

	// Test delete
	err = store.DeleteEvidenceConflict(ctx, domain.MainBranchID, conflict.ID)
	if err != nil {
		t.Fatalf("DeleteEvidenceConflict() failed: %v", err)
	}
	deleted, err := store.GetEvidenceConflict(ctx, domain.MainBranchID, conflict.ID)
	if err != nil {
		t.Fatalf("GetEvidenceConflict() after delete failed: %v", err)
	}
	if deleted != nil {
		t.Error("Conflict should be deleted")
	}
}

func TestReadModelStore_ListEvidenceConflicts(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		c := &repository.EvidenceConflictReadModel{
			ID:          uuid.New(),
			FactType:    domain.FactPersonBirth,
			SubjectID:   uuid.New(),
			Description: fmt.Sprintf("Conflict %d", i),
			Status:      domain.ConflictStatusOpen,
			Version:     1,
			CreatedAt:   time.Now(),
			UpdatedAt:   time.Now().Add(time.Duration(i) * time.Second),
		}
		if err := store.SaveEvidenceConflict(ctx, domain.MainBranchID, c); err != nil {
			t.Fatalf("SaveEvidenceConflict() failed: %v", err)
		}
	}

	results, total, err := store.ListEvidenceConflicts(ctx, repository.ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("ListEvidenceConflicts() failed: %v", err)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(results) != 3 {
		t.Errorf("len(results) = %d, want 3", len(results))
	}
}

// Research Log CRUD operations

func TestReadModelStore_SaveAndGetResearchLog(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	log := &repository.ResearchLogReadModel{
		ID:                uuid.New(),
		SubjectID:         uuid.New(),
		SubjectType:       "person",
		Repository:        "National Archives",
		SearchDescription: "Census records search",
		Outcome:           domain.ResearchOutcomeFound,
		Notes:             "Found in 1850 census",
		SearchDate:        time.Now().UTC(),
		Version:           1,
		CreatedAt:         time.Now(),
		UpdatedAt:         time.Now(),
	}

	err := store.SaveResearchLog(ctx, domain.MainBranchID, log)
	if err != nil {
		t.Fatalf("SaveResearchLog() failed: %v", err)
	}

	retrieved, err := store.GetResearchLog(ctx, domain.MainBranchID, log.ID)
	if err != nil {
		t.Fatalf("GetResearchLog() failed: %v", err)
	}
	if retrieved == nil {
		t.Fatal("ResearchLog not found")
	}
	if retrieved.Repository != "National Archives" {
		t.Errorf("Repository = %s, want National Archives", retrieved.Repository)
	}
	if retrieved.Outcome != domain.ResearchOutcomeFound {
		t.Errorf("Outcome = %s, want found", retrieved.Outcome)
	}

	// Test delete
	err = store.DeleteResearchLog(ctx, domain.MainBranchID, log.ID)
	if err != nil {
		t.Fatalf("DeleteResearchLog() failed: %v", err)
	}
	deleted, err := store.GetResearchLog(ctx, domain.MainBranchID, log.ID)
	if err != nil {
		t.Fatalf("GetResearchLog() after delete failed: %v", err)
	}
	if deleted != nil {
		t.Error("Research log should be deleted")
	}
}

func TestReadModelStore_ListResearchLogs(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		l := &repository.ResearchLogReadModel{
			ID:                uuid.New(),
			SubjectID:         uuid.New(),
			SubjectType:       "person",
			Repository:        fmt.Sprintf("Repo %d", i),
			SearchDescription: "Search",
			Outcome:           domain.ResearchOutcomeFound,
			SearchDate:        time.Now().UTC(),
			Version:           1,
			CreatedAt:         time.Now(),
			UpdatedAt:         time.Now().Add(time.Duration(i) * time.Second),
		}
		if err := store.SaveResearchLog(ctx, domain.MainBranchID, l); err != nil {
			t.Fatalf("SaveResearchLog() failed: %v", err)
		}
	}

	results, total, err := store.ListResearchLogs(ctx, repository.ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("ListResearchLogs() failed: %v", err)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(results) != 3 {
		t.Errorf("len(results) = %d, want 3", len(results))
	}
}

// Proof Summary CRUD operations

func TestReadModelStore_SaveAndGetProofSummary(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	summary := &repository.ProofSummaryReadModel{
		ID:              uuid.New(),
		FactType:        domain.FactPersonBirth,
		SubjectID:       uuid.New(),
		Conclusion:      "Birth year is 1850",
		Argument:        "Three independent sources corroborate this date",
		AnalysisIDsJSON: `["` + uuid.New().String() + `"]`,
		ResearchStatus:  domain.ResearchStatusProbable,
		Version:         1,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}

	err := store.SaveProofSummary(ctx, domain.MainBranchID, summary)
	if err != nil {
		t.Fatalf("SaveProofSummary() failed: %v", err)
	}

	retrieved, err := store.GetProofSummary(ctx, domain.MainBranchID, summary.ID)
	if err != nil {
		t.Fatalf("GetProofSummary() failed: %v", err)
	}
	if retrieved == nil {
		t.Fatal("ProofSummary not found")
	}
	if retrieved.Conclusion != "Birth year is 1850" {
		t.Errorf("Conclusion = %s, want Birth year is 1850", retrieved.Conclusion)
	}
	if retrieved.Argument != "Three independent sources corroborate this date" {
		t.Errorf("Argument = %s, want Three independent sources corroborate this date", retrieved.Argument)
	}

	// Test delete
	err = store.DeleteProofSummary(ctx, domain.MainBranchID, summary.ID)
	if err != nil {
		t.Fatalf("DeleteProofSummary() failed: %v", err)
	}
	deleted, err := store.GetProofSummary(ctx, domain.MainBranchID, summary.ID)
	if err != nil {
		t.Fatalf("GetProofSummary() after delete failed: %v", err)
	}
	if deleted != nil {
		t.Error("Proof summary should be deleted")
	}
}

func TestReadModelStore_ListProofSummaries(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		ps := &repository.ProofSummaryReadModel{
			ID:         uuid.New(),
			FactType:   domain.FactPersonBirth,
			SubjectID:  uuid.New(),
			Conclusion: fmt.Sprintf("Conclusion %d", i),
			Argument:   "Argument",
			Version:    1,
			CreatedAt:  time.Now(),
			UpdatedAt:  time.Now().Add(time.Duration(i) * time.Second),
		}
		if err := store.SaveProofSummary(ctx, domain.MainBranchID, ps); err != nil {
			t.Fatalf("SaveProofSummary() failed: %v", err)
		}
	}

	results, total, err := store.ListProofSummaries(ctx, repository.ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("ListProofSummaries() failed: %v", err)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(results) != 3 {
		t.Errorf("len(results) = %d, want 3", len(results))
	}
}

func TestReadModelStore_SaveAndGetRepository(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	repo := &repository.RepositoryReadModel{
		ID:         uuid.New(),
		Name:       "National Archives",
		Address:    &domain.Address{City: "Washington", State: "DC", Phone: "+1-866-272-6272"},
		Notes:      "Primary federal records repository",
		GedcomXref: "@R1@",
		Version:    1,
		UpdatedAt:  time.Now(),
	}

	if err := store.SaveRepository(ctx, repo); err != nil {
		t.Fatalf("SaveRepository() failed: %v", err)
	}

	retrieved, err := store.GetRepository(ctx, repo.ID)
	if err != nil {
		t.Fatalf("GetRepository() failed: %v", err)
	}
	if retrieved == nil {
		t.Fatal("Repository not found")
	}
	if retrieved.Name != "National Archives" {
		t.Errorf("Name = %s, want National Archives", retrieved.Name)
	}
	if retrieved.Notes != "Primary federal records repository" {
		t.Errorf("Notes = %s, want Primary federal records repository", retrieved.Notes)
	}
	if retrieved.GedcomXref != "@R1@" {
		t.Errorf("GedcomXref = %s, want @R1@", retrieved.GedcomXref)
	}
	if retrieved.Address == nil || retrieved.Address.City != "Washington" {
		t.Errorf("Address not round-tripped: %+v", retrieved.Address)
	}

	// Test delete
	if err := store.DeleteRepository(ctx, repo.ID); err != nil {
		t.Fatalf("DeleteRepository() failed: %v", err)
	}
	deleted, err := store.GetRepository(ctx, repo.ID)
	if err != nil {
		t.Fatalf("GetRepository() after delete failed: %v", err)
	}
	if deleted != nil {
		t.Error("Repository should be deleted")
	}
}

func TestReadModelStore_ListRepositories(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		repo := &repository.RepositoryReadModel{
			ID:        uuid.New(),
			Name:      fmt.Sprintf("Repo %d", i),
			Version:   1,
			UpdatedAt: time.Now().Add(time.Duration(i) * time.Second),
		}
		if err := store.SaveRepository(ctx, repo); err != nil {
			t.Fatalf("SaveRepository() failed: %v", err)
		}
	}

	results, total, err := store.ListRepositories(ctx, repository.ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("ListRepositories() failed: %v", err)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(results) != 3 {
		t.Errorf("len(results) = %d, want 3", len(results))
	}

	// Limit truncation: total still reflects all rows, page is capped.
	results, total, err = store.ListRepositories(ctx, repository.ListOptions{Limit: 2})
	if err != nil {
		t.Fatalf("ListRepositories(limit=2) failed: %v", err)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(results) != 2 {
		t.Errorf("len(results) = %d, want 2", len(results))
	}

	// Offset past the end returns an empty page.
	results, total, err = store.ListRepositories(ctx, repository.ListOptions{Limit: 10, Offset: 5})
	if err != nil {
		t.Fatalf("ListRepositories(offset=5) failed: %v", err)
	}
	if total != 3 {
		t.Errorf("total = %d, want 3", total)
	}
	if len(results) != 0 {
		t.Errorf("len(results) = %d, want 0", len(results))
	}

	// Default sort is updated_at descending (matches postgres/sqlite), so the
	// most recently updated repository (Repo 2) comes first.
	results, _, err = store.ListRepositories(ctx, repository.ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("ListRepositories(default) failed: %v", err)
	}
	if len(results) == 3 && results[0].Name != "Repo 2" {
		t.Errorf("default order: first = %s, want Repo 2 (newest updated_at)", results[0].Name)
	}

	// Explicit name sort orders alphabetically regardless of updated_at.
	results, _, err = store.ListRepositories(ctx, repository.ListOptions{Limit: 10, Sort: "name", Order: "asc"})
	if err != nil {
		t.Fatalf("ListRepositories(sort=name) failed: %v", err)
	}
	if len(results) == 3 && results[0].Name != "Repo 0" {
		t.Errorf("name sort ascending: first = %s, want Repo 0", results[0].Name)
	}
}

// "unassessed" lists persons with no status recorded and those marked unknown
// together, the one "Not assessed" bucket the UI shows (#1110).
func TestReadModelStore_ListPersons_UnassessedFilter(t *testing.T) {
	store := memory.NewReadModelStore()

	ctx := context.Background()

	statuses := map[string]domain.ResearchStatus{
		"Unset":   "",
		"Unknown": domain.ResearchStatusUnknown,
		"Certain": domain.ResearchStatusCertain,
	}
	for given, status := range statuses {
		person := &repository.PersonReadModel{
			ID:             uuid.New(),
			GivenName:      given,
			Surname:        "Filter",
			FullName:       given + " Filter",
			ResearchStatus: status,
			Version:        1,
			UpdatedAt:      time.Now(),
		}
		if err := store.SavePerson(ctx, domain.MainBranchID, person); err != nil {
			t.Fatalf("save person %s: %v", given, err)
		}
	}

	tests := []struct {
		filter string
		want   []string
	}{
		{"unassessed", []string{"Unknown", "Unset"}},
		{"unset", []string{"Unset"}},
		{"unknown", []string{"Unknown"}},
		{"certain", []string{"Certain"}},
	}
	for _, tt := range tests {
		t.Run(tt.filter, func(t *testing.T) {
			opts := repository.DefaultListOptions()
			opts.Sort = "given_name"
			filter := tt.filter
			opts.ResearchStatus = &filter
			results, total, err := store.ListPersons(ctx, opts)
			if err != nil {
				t.Fatalf("list persons: %v", err)
			}
			var got []string
			for _, p := range results {
				got = append(got, p.GivenName)
			}
			if total != len(tt.want) || fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Errorf("filter %q = %v (total %d), want %v", tt.filter, got, total, tt.want)
			}
		})
	}
}
