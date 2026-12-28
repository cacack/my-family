package repository_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func TestProjector_PersonCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	person := domain.NewPerson("John", "Doe")
	person.Gender = domain.GenderMale
	person.SetBirthDate("1 JAN 1850")
	person.BirthPlace = "Springfield, IL"

	event := domain.NewPersonCreated(person)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project failed: %v", err)
	}

	// Verify person in read model
	rm, err := readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
	if err != nil {
		t.Fatalf("GetPerson failed: %v", err)
	}
	if rm == nil {
		t.Fatal("Person not found in read model")
	}
	if rm.GivenName != "John" {
		t.Errorf("GivenName = %s, want John", rm.GivenName)
	}
	if rm.Surname != "Doe" {
		t.Errorf("Surname = %s, want Doe", rm.Surname)
	}
	if rm.FullName != "John Doe" {
		t.Errorf("FullName = %s, want John Doe", rm.FullName)
	}
	if rm.Gender != domain.GenderMale {
		t.Errorf("Gender = %s, want male", rm.Gender)
	}
	if rm.BirthPlace != "Springfield, IL" {
		t.Errorf("BirthPlace = %s, want Springfield, IL", rm.BirthPlace)
	}
	if rm.Version != 1 {
		t.Errorf("Version = %d, want 1", rm.Version)
	}
}

func TestProjector_PersonUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create person first
	person := domain.NewPerson("John", "Doe")
	createEvent := domain.NewPersonCreated(person)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Update person
	changes := map[string]any{
		"given_name": "Jane",
		"surname":    "Smith",
	}
	updateEvent := domain.NewPersonUpdated(person.ID, changes)

	err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	// Verify updates
	rm, _ := readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
	if rm.GivenName != "Jane" {
		t.Errorf("GivenName = %s, want Jane", rm.GivenName)
	}
	if rm.Surname != "Smith" {
		t.Errorf("Surname = %s, want Smith", rm.Surname)
	}
	if rm.FullName != "Jane Smith" {
		t.Errorf("FullName = %s, want Jane Smith", rm.FullName)
	}
	if rm.Version != 2 {
		t.Errorf("Version = %d, want 2", rm.Version)
	}
}

func TestProjector_PersonDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create person first
	person := domain.NewPerson("John", "Doe")
	createEvent := domain.NewPersonCreated(person)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Delete person
	deleteEvent := domain.NewPersonDeleted(person.ID, "test")
	err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	// Verify deletion
	rm, _ := readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
	if rm != nil {
		t.Error("Person should be deleted")
	}
}

func TestProjector_FamilyCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create partners first
	p1 := domain.NewPerson("John", "Doe")
	p1.Gender = domain.GenderMale
	p2 := domain.NewPerson("Jane", "Doe")
	p2.Gender = domain.GenderFemale

	if err := projector.Project(ctx, domain.NewPersonCreated(p1), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project p1 failed: %v", err)
	}
	if err := projector.Project(ctx, domain.NewPersonCreated(p2), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project p2 failed: %v", err)
	}

	// Create family
	family := domain.NewFamilyWithPartners(&p1.ID, &p2.ID)
	family.RelationshipType = domain.RelationMarriage
	family.SetMarriageDate("1 JAN 1870")

	event := domain.NewFamilyCreated(family)
	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project family failed: %v", err)
	}

	// Verify family in read model
	rm, _ := readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if rm == nil {
		t.Fatal("Family not found in read model")
	}
	if rm.Partner1GivenName != "John" || rm.Partner1Surname != "Doe" {
		t.Errorf("Partner1 split = %q/%q, want John/Doe", rm.Partner1GivenName, rm.Partner1Surname)
	}
	if rm.Partner2GivenName != "Jane" || rm.Partner2Surname != "Doe" {
		t.Errorf("Partner2 split = %q/%q, want Jane/Doe", rm.Partner2GivenName, rm.Partner2Surname)
	}
	if rm.RelationshipType != domain.RelationMarriage {
		t.Errorf("RelationshipType = %s, want marriage", rm.RelationshipType)
	}
}

func TestProjector_ChildLinked(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create family with parents
	father := domain.NewPerson("John", "Doe")
	father.Gender = domain.GenderMale
	mother := domain.NewPerson("Jane", "Doe")
	mother.Gender = domain.GenderFemale
	child := domain.NewPerson("Jimmy", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(father), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(mother), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(child), 1, domain.MainBranchID)

	family := domain.NewFamilyWithPartners(&father.ID, &mother.ID)
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	// Link child
	fc := domain.NewFamilyChild(family.ID, child.ID, domain.ChildBiological)
	event := domain.NewChildLinkedToFamily(fc)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project child link failed: %v", err)
	}

	// Verify child in family
	children, _ := readStore.GetFamilyChildren(ctx, domain.MainBranchID, family.ID)
	if len(children) != 1 {
		t.Errorf("Expected 1 child, got %d", len(children))
	}
	if children[0].PersonID != child.ID {
		t.Error("Wrong child linked")
	}

	// Verify pedigree edge
	edge, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, child.ID)
	if edge == nil {
		t.Fatal("Pedigree edge not created")
	}
	if edge.FatherID == nil || *edge.FatherID != father.ID {
		t.Error("Father not set correctly in pedigree edge")
	}
	if edge.MotherID == nil || *edge.MotherID != mother.ID {
		t.Error("Mother not set correctly in pedigree edge")
	}
}

func TestProjector_ChildUnlinked(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Setup: Create family with child
	father := domain.NewPerson("John", "Doe")
	father.Gender = domain.GenderMale
	child := domain.NewPerson("Jimmy", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(father), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(child), 1, domain.MainBranchID)

	family := domain.NewFamilyWithPartners(&father.ID, nil)
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	fc := domain.NewFamilyChild(family.ID, child.ID, domain.ChildBiological)
	projector.Project(ctx, domain.NewChildLinkedToFamily(fc), 2, domain.MainBranchID)

	// Unlink child
	event := domain.NewChildUnlinkedFromFamily(family.ID, child.ID)
	err := projector.Project(ctx, event, 3, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project child unlink failed: %v", err)
	}

	// Verify child removed
	children, _ := readStore.GetFamilyChildren(ctx, domain.MainBranchID, family.ID)
	if len(children) != 0 {
		t.Errorf("Expected 0 children, got %d", len(children))
	}

	// Verify pedigree edge removed
	edge, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, child.ID)
	if edge != nil {
		t.Error("Pedigree edge should be removed")
	}
}

func TestProjector_UnknownEventIgnored(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Test with a GedcomImported event which is handled gracefully
	// (no projection action needed for this event type)
	event := domain.NewGedcomImported("test.ged", 100, 10, 5, nil, nil)
	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project should not error on GedcomImported: %v", err)
	}
}

func TestProjector_FamilyUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a family first
	family := domain.NewFamily()
	family.RelationshipType = domain.RelationMarriage
	family.SetMarriageDate("1 JAN 1870")
	family.MarriagePlace = "New York"

	createEvent := domain.NewFamilyCreated(family)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Test updating various fields
	tests := []struct {
		name     string
		changes  map[string]any
		validate func(t *testing.T, rm *repository.FamilyReadModel)
	}{
		{
			name: "update relationship type",
			changes: map[string]any{
				"relationship_type": "partnership",
			},
			validate: func(t *testing.T, rm *repository.FamilyReadModel) {
				if rm.RelationshipType != domain.RelationPartnership {
					t.Errorf("RelationshipType = %s, want partnership", rm.RelationshipType)
				}
			},
		},
		{
			name: "update marriage date",
			changes: map[string]any{
				"marriage_date": "15 JUN 1875",
			},
			validate: func(t *testing.T, rm *repository.FamilyReadModel) {
				if rm.MarriageDateRaw != "15 JUN 1875" {
					t.Errorf("MarriageDateRaw = %s, want '15 JUN 1875'", rm.MarriageDateRaw)
				}
				if rm.MarriageDateSort == nil {
					t.Error("MarriageDateSort should not be nil")
				}
			},
		},
		{
			name: "update marriage place",
			changes: map[string]any{
				"marriage_place": "Boston, MA",
			},
			validate: func(t *testing.T, rm *repository.FamilyReadModel) {
				if rm.MarriagePlace != "Boston, MA" {
					t.Errorf("MarriagePlace = %s, want 'Boston, MA'", rm.MarriagePlace)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updateEvent := domain.NewFamilyUpdated(family.ID, tt.changes)
			err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID)
			if err != nil {
				t.Fatalf("Project update failed: %v", err)
			}

			rm, err := readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
			if err != nil {
				t.Fatalf("GetFamily failed: %v", err)
			}
			if rm == nil {
				t.Fatal("Family not found")
			}

			tt.validate(t, rm)

			if rm.Version != 2 {
				t.Errorf("Version = %d, want 2", rm.Version)
			}
		})
	}
}

func TestProjector_FamilyUpdated_PartnerSwap(t *testing.T) {
	// Issue #483: changing partner1_id / partner2_id via FamilyUpdated must
	// refresh the denormalized split-name fields, otherwise the family row
	// keeps showing the former partner's name next to the new partner's ID.
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Seed three persons: the initial partners and a replacement.
	p1 := &domain.Person{ID: uuid.New(), GivenName: "John", Surname: "Doe"}
	p2 := &domain.Person{ID: uuid.New(), GivenName: "Jane", Surname: "Doe"}
	p3 := &domain.Person{ID: uuid.New(), GivenName: "Mary", Surname: "Smith"}
	for i, p := range []*domain.Person{p1, p2, p3} {
		if err := projector.Project(ctx, domain.NewPersonCreated(p), int64(i+1), domain.MainBranchID); err != nil {
			t.Fatalf("seed person %d: %v", i, err)
		}
	}

	// Create the family with p1 and p2.
	family := domain.NewFamily()
	family.Partner1ID = &p1.ID
	family.Partner2ID = &p2.ID
	family.RelationshipType = domain.RelationMarriage
	if err := projector.Project(ctx, domain.NewFamilyCreated(family), 4, domain.MainBranchID); err != nil {
		t.Fatalf("create family: %v", err)
	}

	// Swap partner1 to p3.
	update := domain.NewFamilyUpdated(family.ID, map[string]any{
		"partner1_id": p3.ID.String(),
	})
	if err := projector.Project(ctx, update, 5, domain.MainBranchID); err != nil {
		t.Fatalf("project update: %v", err)
	}

	rm, err := readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if err != nil || rm == nil {
		t.Fatalf("get family: %v (rm=%v)", err, rm)
	}
	if rm.Partner1ID == nil || *rm.Partner1ID != p3.ID {
		t.Errorf("Partner1ID = %v, want %v", rm.Partner1ID, p3.ID)
	}
	if rm.Partner1GivenName != "Mary" || rm.Partner1Surname != "Smith" {
		t.Errorf("Partner1 name = %q %q, want Mary Smith", rm.Partner1GivenName, rm.Partner1Surname)
	}
	// Partner2 must be untouched.
	if rm.Partner2GivenName != "Jane" || rm.Partner2Surname != "Doe" {
		t.Errorf("Partner2 name = %q %q, want Jane Doe", rm.Partner2GivenName, rm.Partner2Surname)
	}
}

func TestProjector_FamilyUpdated_NonExistent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Try to update a non-existent family (should not error, just skip)
	updateEvent := domain.NewFamilyUpdated(uuid.New(), map[string]any{"marriage_place": "Test"})
	err := projector.Project(ctx, updateEvent, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update should not fail for non-existent family: %v", err)
	}
}

func TestProjector_FamilyDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create family with children
	father := domain.NewPerson("John", "Doe")
	father.Gender = domain.GenderMale
	mother := domain.NewPerson("Jane", "Doe")
	mother.Gender = domain.GenderFemale
	child1 := domain.NewPerson("Jimmy", "Doe")
	child2 := domain.NewPerson("Jenny", "Doe")

	// Create persons
	projector.Project(ctx, domain.NewPersonCreated(father), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(mother), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(child1), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(child2), 1, domain.MainBranchID)

	// Create family
	family := domain.NewFamilyWithPartners(&father.ID, &mother.ID)
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	// Link children
	fc1 := domain.NewFamilyChild(family.ID, child1.ID, domain.ChildBiological)
	fc2 := domain.NewFamilyChild(family.ID, child2.ID, domain.ChildBiological)
	projector.Project(ctx, domain.NewChildLinkedToFamily(fc1), 2, domain.MainBranchID)
	projector.Project(ctx, domain.NewChildLinkedToFamily(fc2), 3, domain.MainBranchID)

	// Verify children are linked
	children, _ := readStore.GetFamilyChildren(ctx, domain.MainBranchID, family.ID)
	if len(children) != 2 {
		t.Errorf("Expected 2 children before deletion, got %d", len(children))
	}

	// Verify pedigree edges exist
	edge1, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, child1.ID)
	edge2, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, child2.ID)
	if edge1 == nil || edge2 == nil {
		t.Error("Pedigree edges should exist before deletion")
	}

	// Delete family
	deleteEvent := domain.NewFamilyDeleted(family.ID, "test deletion")
	err := projector.Project(ctx, deleteEvent, 4, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	// Verify family is deleted
	rm, _ := readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if rm != nil {
		t.Error("Family should be deleted")
	}

	// Verify children are unlinked
	children, _ = readStore.GetFamilyChildren(ctx, domain.MainBranchID, family.ID)
	if len(children) != 0 {
		t.Errorf("Expected 0 children after deletion, got %d", len(children))
	}

	// Verify pedigree edges are removed
	edge1, _ = readStore.GetPedigreeEdge(ctx, domain.MainBranchID, child1.ID)
	edge2, _ = readStore.GetPedigreeEdge(ctx, domain.MainBranchID, child2.ID)
	if edge1 != nil || edge2 != nil {
		t.Error("Pedigree edges should be removed after family deletion")
	}
}

func TestProjector_PersonUpdated_AllFields(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create person
	person := domain.NewPerson("John", "Doe")
	person.Gender = domain.GenderMale
	createEvent := domain.NewPersonCreated(person)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Test updating all possible fields
	tests := []struct {
		name     string
		changes  map[string]any
		validate func(t *testing.T, rm *repository.PersonReadModel)
	}{
		{
			name:    "update given_name",
			changes: map[string]any{"given_name": "Jane"},
			validate: func(t *testing.T, rm *repository.PersonReadModel) {
				if rm.GivenName != "Jane" {
					t.Errorf("GivenName = %s, want Jane", rm.GivenName)
				}
				if rm.FullName != "Jane Doe" {
					t.Errorf("FullName = %s, want Jane Doe", rm.FullName)
				}
			},
		},
		{
			name:    "update surname",
			changes: map[string]any{"surname": "Smith"},
			validate: func(t *testing.T, rm *repository.PersonReadModel) {
				if rm.Surname != "Smith" {
					t.Errorf("Surname = %s, want Smith", rm.Surname)
				}
				if rm.FullName != "Jane Smith" {
					t.Errorf("FullName = %s, want Jane Smith", rm.FullName)
				}
			},
		},
		{
			name:    "update gender",
			changes: map[string]any{"gender": "female"},
			validate: func(t *testing.T, rm *repository.PersonReadModel) {
				if rm.Gender != domain.GenderFemale {
					t.Errorf("Gender = %s, want female", rm.Gender)
				}
			},
		},
		{
			name:    "update birth_date",
			changes: map[string]any{"birth_date": "1 JAN 1850"},
			validate: func(t *testing.T, rm *repository.PersonReadModel) {
				if rm.BirthDateRaw != "1 JAN 1850" {
					t.Errorf("BirthDateRaw = %s, want '1 JAN 1850'", rm.BirthDateRaw)
				}
				if rm.BirthDateSort == nil {
					t.Error("BirthDateSort should not be nil")
				}
			},
		},
		{
			name:    "update birth_place",
			changes: map[string]any{"birth_place": "Springfield, IL"},
			validate: func(t *testing.T, rm *repository.PersonReadModel) {
				if rm.BirthPlace != "Springfield, IL" {
					t.Errorf("BirthPlace = %s, want 'Springfield, IL'", rm.BirthPlace)
				}
			},
		},
		{
			name:    "update death_date",
			changes: map[string]any{"death_date": "15 DEC 1900"},
			validate: func(t *testing.T, rm *repository.PersonReadModel) {
				if rm.DeathDateRaw != "15 DEC 1900" {
					t.Errorf("DeathDateRaw = %s, want '15 DEC 1900'", rm.DeathDateRaw)
				}
				if rm.DeathDateSort == nil {
					t.Error("DeathDateSort should not be nil")
				}
			},
		},
		{
			name:    "update death_place",
			changes: map[string]any{"death_place": "Chicago, IL"},
			validate: func(t *testing.T, rm *repository.PersonReadModel) {
				if rm.DeathPlace != "Chicago, IL" {
					t.Errorf("DeathPlace = %s, want 'Chicago, IL'", rm.DeathPlace)
				}
			},
		},
		{
			name:    "update notes",
			changes: map[string]any{"notes": "Test notes"},
			validate: func(t *testing.T, rm *repository.PersonReadModel) {
				if rm.Notes != "Test notes" {
					t.Errorf("Notes = %s, want 'Test notes'", rm.Notes)
				}
			},
		},
	}

	version := int64(1)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			version++
			updateEvent := domain.NewPersonUpdated(person.ID, tt.changes)
			err := projector.Project(ctx, updateEvent, version, domain.MainBranchID)
			if err != nil {
				t.Fatalf("Project update failed: %v", err)
			}

			rm, err := readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
			if err != nil {
				t.Fatalf("GetPerson failed: %v", err)
			}
			if rm == nil {
				t.Fatal("Person not found")
			}

			tt.validate(t, rm)

			if rm.Version != version {
				t.Errorf("Version = %d, want %d", rm.Version, version)
			}
		})
	}
}

func TestProjector_PersonCreated_WithDates(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Test with birth date but no death date
	person := domain.NewPerson("John", "Doe")
	person.SetBirthDate("1 JAN 1850")
	person.BirthPlace = "New York"

	event := domain.NewPersonCreated(person)
	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project failed: %v", err)
	}

	rm, _ := readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
	if rm.BirthDateRaw != "1 JAN 1850" {
		t.Errorf("BirthDateRaw = %s, want '1 JAN 1850'", rm.BirthDateRaw)
	}
	if rm.BirthDateSort == nil {
		t.Error("BirthDateSort should not be nil for valid date")
	}
	if rm.DeathDateRaw != "" {
		t.Errorf("DeathDateRaw should be empty, got %s", rm.DeathDateRaw)
	}
	if rm.DeathDateSort != nil {
		t.Error("DeathDateSort should be nil when no death date")
	}

	// Test with death date
	person2 := domain.NewPerson("Jane", "Doe")
	person2.SetDeathDate("15 DEC 1900")
	person2.DeathPlace = "Boston"

	event2 := domain.NewPersonCreated(person2)
	err = projector.Project(ctx, event2, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project failed: %v", err)
	}

	rm2, _ := readStore.GetPerson(ctx, domain.MainBranchID, person2.ID)
	if rm2.DeathDateRaw != "15 DEC 1900" {
		t.Errorf("DeathDateRaw = %s, want '15 DEC 1900'", rm2.DeathDateRaw)
	}
	if rm2.DeathDateSort == nil {
		t.Error("DeathDateSort should not be nil for valid date")
	}
}

func TestProjector_Integration(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Build a small family tree
	// Grandparents
	gf := domain.NewPerson("George", "Smith")
	gf.Gender = domain.GenderMale
	gm := domain.NewPerson("Martha", "Smith")
	gm.Gender = domain.GenderFemale

	// Parents
	f := domain.NewPerson("John", "Doe")
	f.Gender = domain.GenderMale
	m := domain.NewPerson("Jane", "Doe")
	m.Gender = domain.GenderFemale

	// Child
	c := domain.NewPerson("Jimmy", "Doe")

	// Create all persons
	for _, p := range []*domain.Person{gf, gm, f, m, c} {
		if err := projector.Project(ctx, domain.NewPersonCreated(p), 1, domain.MainBranchID); err != nil {
			t.Fatalf("Failed to create person: %v", err)
		}
	}

	// Create grandparent family
	gFamily := domain.NewFamilyWithPartners(&gf.ID, &gm.ID)
	projector.Project(ctx, domain.NewFamilyCreated(gFamily), 1, domain.MainBranchID)

	// Link father to grandparent family
	gfc := domain.NewFamilyChild(gFamily.ID, f.ID, domain.ChildBiological)
	projector.Project(ctx, domain.NewChildLinkedToFamily(gfc), 2, domain.MainBranchID)

	// Create parent family
	pFamily := domain.NewFamilyWithPartners(&f.ID, &m.ID)
	projector.Project(ctx, domain.NewFamilyCreated(pFamily), 1, domain.MainBranchID)

	// Link child to parent family
	pfc := domain.NewFamilyChild(pFamily.ID, c.ID, domain.ChildBiological)
	projector.Project(ctx, domain.NewChildLinkedToFamily(pfc), 2, domain.MainBranchID)

	// Verify: List all persons
	persons, total, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	if total != 5 {
		t.Errorf("Expected 5 persons, got %d", total)
	}
	if len(persons) != 5 {
		t.Errorf("Expected 5 persons in list, got %d", len(persons))
	}

	// Verify: Child's pedigree
	edge, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, c.ID)
	if edge == nil {
		t.Fatal("Child should have pedigree edge")
	}
	if edge.FatherID == nil || *edge.FatherID != f.ID {
		t.Error("Child's father incorrect")
	}
	if edge.MotherID == nil || *edge.MotherID != m.ID {
		t.Error("Child's mother incorrect")
	}

	// Verify: Father's pedigree (should have grandparents)
	fatherEdge, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, f.ID)
	if fatherEdge == nil {
		t.Fatal("Father should have pedigree edge")
	}
	if fatherEdge.FatherID == nil || *fatherEdge.FatherID != gf.ID {
		t.Error("Father's father (grandfather) incorrect")
	}
}

// Source/Citation projection tests

func TestProjector_SourceCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	source := domain.NewSource("Test Book", domain.SourceBook)
	source.Author = "John Smith"
	source.Publisher = "Test Press"
	gd := domain.ParseGenDate("1995")
	source.PublishDate = &gd

	event := domain.NewSourceCreated(source)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project failed: %v", err)
	}

	// Verify source in read model
	rm, err := readStore.GetSource(ctx, domain.MainBranchID, source.ID)
	if err != nil {
		t.Fatalf("GetSource failed: %v", err)
	}
	if rm == nil {
		t.Fatal("Source not found in read model")
	}
	if rm.Title != "Test Book" {
		t.Errorf("Title = %s, want Test Book", rm.Title)
	}
	if rm.SourceType != domain.SourceBook {
		t.Errorf("SourceType = %s, want book", rm.SourceType)
	}
	if rm.Author != "John Smith" {
		t.Errorf("Author = %s, want John Smith", rm.Author)
	}
	if rm.Version != 1 {
		t.Errorf("Version = %d, want 1", rm.Version)
	}
}

// TestProjector_SourceRepositoryID verifies the RepositoryID link carried by the
// SourceCreated/SourceUpdated events is projected onto the read model rather than
// dropped (issue #525).
func TestProjector_SourceRepositoryID(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	repoID := uuid.New()
	source := domain.NewSource("Linked Source", domain.SourceBook)
	source.RepositoryID = &repoID

	if err := projector.Project(ctx, domain.NewSourceCreated(source), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	rm, err := readStore.GetSource(ctx, domain.MainBranchID, source.ID)
	if err != nil {
		t.Fatalf("GetSource failed: %v", err)
	}
	if rm.RepositoryID == nil {
		t.Fatal("RepositoryID was dropped by the projection")
	}
	if *rm.RepositoryID != repoID {
		t.Errorf("RepositoryID = %s, want %s", rm.RepositoryID, repoID)
	}

	// Update the link to a different repository via a change-map (string form, as
	// it arrives after event replay).
	newRepoID := uuid.New()
	changes := map[string]any{"repository_id": newRepoID.String()}
	if err := projector.Project(ctx, domain.NewSourceUpdated(source.ID, changes), 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project update failed: %v", err)
	}
	rm, err = readStore.GetSource(ctx, domain.MainBranchID, source.ID)
	if err != nil {
		t.Fatalf("GetSource failed: %v", err)
	}
	if rm.RepositoryID == nil || *rm.RepositoryID != newRepoID {
		t.Errorf("RepositoryID after update = %v, want %s", rm.RepositoryID, newRepoID)
	}
}

func TestProjector_SourceUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create source first
	source := domain.NewSource("Original Title", domain.SourceBook)
	createEvent := domain.NewSourceCreated(source)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Update source
	changes := map[string]any{
		"title":     "Updated Title",
		"author":    "Jane Doe",
		"publisher": "New Publisher",
	}
	updateEvent := domain.NewSourceUpdated(source.ID, changes)

	err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	// Verify updates
	rm, _ := readStore.GetSource(ctx, domain.MainBranchID, source.ID)
	if rm.Title != "Updated Title" {
		t.Errorf("Title = %s, want Updated Title", rm.Title)
	}
	if rm.Author != "Jane Doe" {
		t.Errorf("Author = %s, want Jane Doe", rm.Author)
	}
	if rm.Publisher != "New Publisher" {
		t.Errorf("Publisher = %s, want New Publisher", rm.Publisher)
	}
	if rm.Version != 2 {
		t.Errorf("Version = %d, want 2", rm.Version)
	}
}

func TestProjector_SourceUpdated_AllFields(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create source
	source := domain.NewSource("Test Source", domain.SourceBook)
	createEvent := domain.NewSourceCreated(source)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Test updating each field individually
	tests := []struct {
		name     string
		changes  map[string]any
		validate func(t *testing.T, rm *repository.SourceReadModel)
	}{
		{
			name:    "update source_type",
			changes: map[string]any{"source_type": "census"},
			validate: func(t *testing.T, rm *repository.SourceReadModel) {
				if rm.SourceType != domain.SourceCensus {
					t.Errorf("SourceType = %s, want census", rm.SourceType)
				}
			},
		},
		{
			name:    "update publish_date",
			changes: map[string]any{"publish_date": "1 JAN 1995"},
			validate: func(t *testing.T, rm *repository.SourceReadModel) {
				if rm.PublishDateRaw != "1 JAN 1995" {
					t.Errorf("PublishDateRaw = %s, want '1 JAN 1995'", rm.PublishDateRaw)
				}
				if rm.PublishDateSort == nil {
					t.Error("PublishDateSort should not be nil")
				}
			},
		},
		{
			name:    "update url",
			changes: map[string]any{"url": "https://example.com"},
			validate: func(t *testing.T, rm *repository.SourceReadModel) {
				if rm.URL != "https://example.com" {
					t.Errorf("URL = %s, want https://example.com", rm.URL)
				}
			},
		},
		{
			name:    "update repository_name",
			changes: map[string]any{"repository_name": "National Archives"},
			validate: func(t *testing.T, rm *repository.SourceReadModel) {
				if rm.RepositoryName != "National Archives" {
					t.Errorf("RepositoryName = %s, want National Archives", rm.RepositoryName)
				}
			},
		},
		{
			name:    "update collection_name",
			changes: map[string]any{"collection_name": "Birth Records"},
			validate: func(t *testing.T, rm *repository.SourceReadModel) {
				if rm.CollectionName != "Birth Records" {
					t.Errorf("CollectionName = %s, want Birth Records", rm.CollectionName)
				}
			},
		},
		{
			name:    "update call_number",
			changes: map[string]any{"call_number": "BR-1850-1900"},
			validate: func(t *testing.T, rm *repository.SourceReadModel) {
				if rm.CallNumber != "BR-1850-1900" {
					t.Errorf("CallNumber = %s, want BR-1850-1900", rm.CallNumber)
				}
			},
		},
		{
			name:    "update notes",
			changes: map[string]any{"notes": "Test notes"},
			validate: func(t *testing.T, rm *repository.SourceReadModel) {
				if rm.Notes != "Test notes" {
					t.Errorf("Notes = %s, want Test notes", rm.Notes)
				}
			},
		},
	}

	version := int64(1)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			version++
			updateEvent := domain.NewSourceUpdated(source.ID, tt.changes)
			err := projector.Project(ctx, updateEvent, version, domain.MainBranchID)
			if err != nil {
				t.Fatalf("Project update failed: %v", err)
			}

			rm, err := readStore.GetSource(ctx, domain.MainBranchID, source.ID)
			if err != nil {
				t.Fatalf("GetSource failed: %v", err)
			}
			if rm == nil {
				t.Fatal("Source not found")
			}

			tt.validate(t, rm)

			if rm.Version != version {
				t.Errorf("Version = %d, want %d", rm.Version, version)
			}
		})
	}
}

func TestProjector_SourceDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create source first
	source := domain.NewSource("Test Source", domain.SourceBook)
	createEvent := domain.NewSourceCreated(source)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Delete source
	deleteEvent := domain.NewSourceDeleted(source.ID, "test deletion")
	err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	// Verify deletion
	rm, _ := readStore.GetSource(ctx, domain.MainBranchID, source.ID)
	if rm != nil {
		t.Error("Source should be deleted")
	}
}

func TestProjector_CitationCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create source first
	source := domain.NewSource("Test Source", domain.SourceBook)
	projector.Project(ctx, domain.NewSourceCreated(source), 1, domain.MainBranchID)

	// Create citation
	citation := domain.NewCitation(source.ID, domain.FactPersonBirth, uuid.New())
	citation.Page = "123"
	citation.SourceQuality = domain.SourceOriginal
	citation.InformantType = domain.InformantPrimary
	citation.EvidenceType = domain.EvidenceDirect

	event := domain.NewCitationCreated(citation)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project failed: %v", err)
	}

	// Verify citation in read model
	rm, err := readStore.GetCitation(ctx, domain.MainBranchID, citation.ID)
	if err != nil {
		t.Fatalf("GetCitation failed: %v", err)
	}
	if rm == nil {
		t.Fatal("Citation not found in read model")
	}
	if rm.SourceID != source.ID {
		t.Errorf("SourceID = %v, want %v", rm.SourceID, source.ID)
	}
	if rm.FactType != domain.FactPersonBirth {
		t.Errorf("FactType = %s, want person_birth", rm.FactType)
	}
	if rm.Page != "123" {
		t.Errorf("Page = %s, want 123", rm.Page)
	}
	if rm.Version != 1 {
		t.Errorf("Version = %d, want 1", rm.Version)
	}

	// Verify source citation count updated
	sourceRM, _ := readStore.GetSource(ctx, domain.MainBranchID, source.ID)
	if sourceRM.CitationCount != 1 {
		t.Errorf("Source CitationCount = %d, want 1", sourceRM.CitationCount)
	}
}

func TestProjector_CitationUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create source and citation first
	source := domain.NewSource("Test Source", domain.SourceBook)
	projector.Project(ctx, domain.NewSourceCreated(source), 1, domain.MainBranchID)

	citation := domain.NewCitation(source.ID, domain.FactPersonBirth, uuid.New())
	citation.Page = "100"
	createEvent := domain.NewCitationCreated(citation)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Update citation - test all fields
	tests := []struct {
		name     string
		changes  map[string]any
		validate func(t *testing.T, rm *repository.CitationReadModel)
	}{
		{
			name: "update GPS fields",
			changes: map[string]any{
				"source_quality": "derivative",
				"informant_type": "secondary",
				"evidence_type":  "indirect",
			},
			validate: func(t *testing.T, rm *repository.CitationReadModel) {
				if rm.SourceQuality != domain.SourceDerivative {
					t.Errorf("SourceQuality = %s, want derivative", rm.SourceQuality)
				}
				if rm.InformantType != domain.InformantSecondary {
					t.Errorf("InformantType = %s, want secondary", rm.InformantType)
				}
				if rm.EvidenceType != domain.EvidenceIndirect {
					t.Errorf("EvidenceType = %s, want indirect", rm.EvidenceType)
				}
			},
		},
		{
			name: "update page and volume",
			changes: map[string]any{
				"page":   "200",
				"volume": "Vol 2",
			},
			validate: func(t *testing.T, rm *repository.CitationReadModel) {
				if rm.Page != "200" {
					t.Errorf("Page = %s, want 200", rm.Page)
				}
				if rm.Volume != "Vol 2" {
					t.Errorf("Volume = %s, want Vol 2", rm.Volume)
				}
			},
		},
		{
			name: "update text fields",
			changes: map[string]any{
				"quoted_text": "Born on this date",
				"analysis":    "Primary evidence",
				"entry_date":  "3 MAR 1901",
			},
			validate: func(t *testing.T, rm *repository.CitationReadModel) {
				if rm.EntryDate != "3 MAR 1901" {
					t.Errorf("EntryDate = %s, want '3 MAR 1901'", rm.EntryDate)
				}
				if rm.QuotedText != "Born on this date" {
					t.Errorf("QuotedText = %s, want 'Born on this date'", rm.QuotedText)
				}
				if rm.Analysis != "Primary evidence" {
					t.Errorf("Analysis = %s, want 'Primary evidence'", rm.Analysis)
				}
			},
		},
		{
			name: "update template_id",
			changes: map[string]any{
				"template_id": "template-123",
			},
			validate: func(t *testing.T, rm *repository.CitationReadModel) {
				if rm.TemplateID != "template-123" {
					t.Errorf("TemplateID = %s, want 'template-123'", rm.TemplateID)
				}
			},
		},
	}

	version := int64(1)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			version++
			updateEvent := domain.NewCitationUpdated(citation.ID, tt.changes)
			err := projector.Project(ctx, updateEvent, version, domain.MainBranchID)
			if err != nil {
				t.Fatalf("Project update failed: %v", err)
			}

			rm, _ := readStore.GetCitation(ctx, domain.MainBranchID, citation.ID)
			tt.validate(t, rm)

			if rm.Version != version {
				t.Errorf("Version = %d, want %d", rm.Version, version)
			}
		})
	}
}

func TestProjector_CitationDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create source and citation first
	source := domain.NewSource("Test Source", domain.SourceBook)
	projector.Project(ctx, domain.NewSourceCreated(source), 1, domain.MainBranchID)

	citation := domain.NewCitation(source.ID, domain.FactPersonBirth, uuid.New())
	createEvent := domain.NewCitationCreated(citation)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Verify citation count is 1
	sourceRM, _ := readStore.GetSource(ctx, domain.MainBranchID, source.ID)
	if sourceRM.CitationCount != 1 {
		t.Errorf("Initial CitationCount = %d, want 1", sourceRM.CitationCount)
	}

	// Delete citation
	deleteEvent := domain.NewCitationDeleted(citation.ID, "test deletion")
	err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	// Verify deletion
	rm, _ := readStore.GetCitation(ctx, domain.MainBranchID, citation.ID)
	if rm != nil {
		t.Error("Citation should be deleted")
	}

	// Verify source citation count updated
	sourceRM, _ = readStore.GetSource(ctx, domain.MainBranchID, source.ID)
	if sourceRM.CitationCount != 0 {
		t.Errorf("CitationCount after delete = %d, want 0", sourceRM.CitationCount)
	}
}

func TestProjector_SourceUpdated_NonExistent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Try to update a non-existent source (should not error, just skip)
	updateEvent := domain.NewSourceUpdated(uuid.New(), map[string]any{"title": "Test"})
	err := projector.Project(ctx, updateEvent, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update should not fail for non-existent source: %v", err)
	}
}

func TestProjector_CitationUpdated_NonExistent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Try to update a non-existent citation (should not error, just skip)
	updateEvent := domain.NewCitationUpdated(uuid.New(), map[string]any{"page": "100"})
	err := projector.Project(ctx, updateEvent, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update should not fail for non-existent citation: %v", err)
	}
}

// Media Projection Tests

func TestProjector_MediaCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	entityID := uuid.New()
	media := domain.NewMedia("Family Photo", "person", entityID)
	media.Description = "A photo from 1950"
	media.MimeType = "image/jpeg"
	media.MediaType = domain.MediaPhoto
	media.Filename = "family.jpg"
	media.FileSize = 1024
	media.FileData = []byte("fake data")
	media.ThumbnailData = []byte("fake thumbnail")
	media.GedcomXref = "@M1@"

	event := domain.NewMediaCreated(media)
	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project MediaCreated failed: %v", err)
	}

	// Verify media was created
	retrieved, err := readStore.GetMediaWithData(ctx, domain.MainBranchID, media.ID)
	if err != nil {
		t.Fatalf("GetMediaWithData failed: %v", err)
	}
	if retrieved == nil {
		t.Fatal("Media not found after projection")
	}
	if retrieved.Title != "Family Photo" {
		t.Errorf("Title = %s, want Family Photo", retrieved.Title)
	}
	if retrieved.EntityType != "person" {
		t.Errorf("EntityType = %s, want person", retrieved.EntityType)
	}
	if retrieved.Version != 1 {
		t.Errorf("Version = %d, want 1", retrieved.Version)
	}
	if len(retrieved.FileData) == 0 {
		t.Error("FileData should be present")
	}
	if len(retrieved.ThumbnailData) == 0 {
		t.Error("ThumbnailData should be present")
	}
}

func TestProjector_MediaUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// First create the media
	entityID := uuid.New()
	media := domain.NewMedia("Original Title", "person", entityID)
	media.MimeType = "image/jpeg"
	media.FileSize = 1024
	media.FileData = []byte("fake data")

	createEvent := domain.NewMediaCreated(media)
	_ = projector.Project(ctx, createEvent, 1, domain.MainBranchID)

	// Update media
	changes := map[string]any{
		"title":       "Updated Title",
		"description": "New description",
		"media_type":  "document",
		"crop_left":   10,
		"crop_top":    20,
		"crop_width":  100,
		"crop_height": 150,
	}
	updateEvent := domain.NewMediaUpdated(media.ID, changes)
	err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project MediaUpdated failed: %v", err)
	}

	// Verify changes
	retrieved, _ := readStore.GetMedia(ctx, domain.MainBranchID, media.ID)
	if retrieved == nil {
		t.Fatal("Media not found after update")
	}
	if retrieved.Title != "Updated Title" {
		t.Errorf("Title = %s, want Updated Title", retrieved.Title)
	}
	if retrieved.Description != "New description" {
		t.Errorf("Description = %s, want New description", retrieved.Description)
	}
	if retrieved.MediaType != domain.MediaDocument {
		t.Errorf("MediaType = %s, want document", retrieved.MediaType)
	}
	if retrieved.Version != 2 {
		t.Errorf("Version = %d, want 2", retrieved.Version)
	}
	if retrieved.CropLeft == nil || *retrieved.CropLeft != 10 {
		t.Error("CropLeft not set correctly")
	}
}

// TestProjector_MediaUpdated_DecodedFromStore projects a MediaUpdated that
// went through the event store's JSON codec, as a merge replay or resume
// repair does: numbers arrive as float64 and structured values as generic
// JSON, and every change must still land (#759).
func TestProjector_MediaUpdated_DecodedFromStore(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	media := domain.NewMedia("Original", "person", uuid.New())
	occupation, baptism := uuid.New(), uuid.New()
	media.FactType, media.FactID = domain.FactPersonBaptism, &baptism
	media.MorePlaces = []domain.MediaPlace{{FactType: domain.FactPersonOccupation, FactID: &occupation}}
	if err := projector.Project(ctx, domain.NewMediaCreated(media), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project MediaCreated: %v", err)
	}

	changes := map[string]any{
		"crop_left":                   10,
		"crop_top":                    20,
		"crop_width":                  30,
		"crop_height":                 40,
		"files":                       []domain.MediaFile{{Path: "a.jpg", Format: "image/jpeg"}},
		"translations":                []string{"Titel"},
		domain.MediaUnplaceFactChange: baptism.String(),
	}
	stored, err := repository.EncodeEvent(media.ID, "Media", domain.NewMediaUpdated(media.ID, changes), 2, 2)
	if err != nil {
		t.Fatalf("EncodeEvent: %v", err)
	}
	decoded, err := stored.DecodeEvent()
	if err != nil {
		t.Fatalf("DecodeEvent: %v", err)
	}
	if err := projector.Project(ctx, decoded, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project decoded MediaUpdated: %v", err)
	}

	got, err := readStore.GetMedia(ctx, domain.MainBranchID, media.ID)
	if err != nil || got == nil {
		t.Fatalf("GetMedia: %v, %v", got, err)
	}
	for name, pair := range map[string]struct {
		got  *int
		want int
	}{
		"CropLeft": {got.CropLeft, 10}, "CropTop": {got.CropTop, 20},
		"CropWidth": {got.CropWidth, 30}, "CropHeight": {got.CropHeight, 40},
	} {
		if pair.got == nil || *pair.got != pair.want {
			t.Errorf("%s = %v, want %d", name, pair.got, pair.want)
		}
	}
	if len(got.Files) != 1 || got.Files[0].Path != "a.jpg" || got.Files[0].Format != "image/jpeg" {
		t.Errorf("Files = %+v, want one a.jpg image/jpeg", got.Files)
	}
	if len(got.Translations) != 1 || got.Translations[0] != "Titel" {
		t.Errorf("Translations = %v, want [Titel]", got.Translations)
	}
	if got.FactID != nil || got.FactType != "" || got.CitationID != nil ||
		len(got.MorePlaces) != 1 || got.MorePlaces[0].FactID == nil || *got.MorePlaces[0].FactID != occupation {
		t.Errorf("places = %+v, want the owner's record then the occupation", got.Places())
	}
}

// TestProjector_MediaUpdated_UnplaceKeepsPlacesAsTheyStand: a life event
// delete's move names only the event, so a replay of it (as a branch merge
// does) keeps every other place as it stands then, such as one a person merge
// moved meanwhile, and a malformed id is refused (#1945).
func TestProjector_MediaUpdated_UnplaceKeepsPlacesAsTheyStand(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	baptism, birth := uuid.New(), uuid.New()
	media := domain.NewMedia("Original", "person", uuid.New())
	media.FactType, media.FactID = domain.FactPersonBaptism, &baptism
	media.MorePlaces = []domain.MediaPlace{{FactType: domain.FactPersonBirth, FactID: &birth}}
	if err := projector.Project(ctx, domain.NewMediaCreated(media), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project MediaCreated: %v", err)
	}
	unplace := domain.NewMediaUpdated(media.ID, map[string]any{domain.MediaUnplaceFactChange: baptism.String()})
	if err := projector.Project(ctx, unplace, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project unplace: %v", err)
	}
	got, err := readStore.GetMedia(ctx, domain.MainBranchID, media.ID)
	if err != nil || got == nil {
		t.Fatalf("GetMedia: %v, %v", got, err)
	}
	want := []domain.MediaPlace{{}, {FactType: domain.FactPersonBirth, FactID: &birth}}
	if places := got.Places(); len(places) != 2 || !places[0].Equal(want[0]) || !places[1].Equal(want[1]) {
		t.Errorf("places = %+v, want the owner's record then the birth", places)
	}

	bad := domain.NewMediaUpdated(media.ID, map[string]any{domain.MediaUnplaceFactChange: "not-a-uuid"})
	if err := projector.Project(ctx, bad, 3, domain.MainBranchID); err == nil {
		t.Error("Project with a malformed unplace id: want an error")
	}
}

// TestProjector_MediaUpdated_AddPlaces: a person merge's carrying of a
// dropped item's places adds each one the item lacks, after its own, read
// from the stored JSON a replay decodes as well as from the event itself; a
// place under a life event gone by then lands on the owner's record, as a
// branch merge can replay one main deleted (#2067), even a death row of a
// record fact type; and a malformed value is refused (#2048).
func TestProjector_MediaUpdated_AddPlaces(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	owner, census, baptism, legacyDeath := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	birth := owner // the birth on the owner's record
	if err := readStore.SaveEvent(ctx, domain.MainBranchID, &repository.EventReadModel{
		ID: census, OwnerType: "person", OwnerID: owner, FactType: domain.FactPersonCensus,
	}); err != nil {
		t.Fatalf("SaveEvent: %v", err)
	}
	media := domain.NewMedia("Original", "person", owner)
	media.FactType, media.FactID = domain.FactPersonBirth, &birth
	if err := projector.Project(ctx, domain.NewMediaCreated(media), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project MediaCreated: %v", err)
	}
	add := domain.NewMediaUpdated(media.ID, map[string]any{domain.MediaAddPlacesChange: []domain.MediaPlace{
		{FactType: domain.FactPersonBirth, FactID: &birth}, {FactType: domain.FactPersonBaptism, FactID: &baptism},
		{FactType: domain.FactPersonCensus, FactID: &census}, {FactType: domain.FactPersonDeath, FactID: &legacyDeath},
	}})
	stored, err := repository.CanonicalizeChanges(add)
	if err != nil {
		t.Fatalf("CanonicalizeChanges: %v", err)
	}
	for version, event := range map[int64]domain.Event{2: add, 3: stored} {
		if err := projector.Project(ctx, event, version, domain.MainBranchID); err != nil {
			t.Fatalf("Project add places (version %d): %v", version, err)
		}
	}
	got, err := readStore.GetMedia(ctx, domain.MainBranchID, media.ID)
	if err != nil || got == nil {
		t.Fatalf("GetMedia: %v, %v", got, err)
	}
	want := []domain.MediaPlace{{FactType: domain.FactPersonBirth, FactID: &birth}, {}, {FactType: domain.FactPersonCensus, FactID: &census}}
	if places := got.Places(); !slices.EqualFunc(places, want, domain.MediaPlace.Equal) {
		t.Errorf("places = %+v, want %+v", places, want)
	}

	bad := domain.NewMediaUpdated(media.ID, map[string]any{domain.MediaAddPlacesChange: "not places"})
	if err := projector.Project(ctx, bad, 4, domain.MainBranchID); err == nil {
		t.Error("Project with malformed places: want an error")
	}
}

// TestProjector_MediaUpdated_CropValues covers the accepted and rejected
// shapes of a crop change value.
func TestProjector_MediaUpdated_CropValues(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		value   any
		want    *int
		wantErr bool
	}{
		{"int64", int64(7), intPtr(7), false},
		{"int32", int32(7), intPtr(7), false},
		{"json.Number", json.Number("7"), intPtr(7), false},
		{"nil clears", nil, nil, false},
		{"fractional float", 7.5, nil, true},
		{"bad json.Number", json.Number("x"), nil, true},
		{"string", "7", nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			readStore := memory.NewReadModelStore()
			projector := repository.NewProjector(readStore, nil)
			media := domain.NewMedia("M", "person", uuid.New())
			start := 3
			media.CropLeft = &start
			if err := projector.Project(ctx, domain.NewMediaCreated(media), 1, domain.MainBranchID); err != nil {
				t.Fatalf("Project MediaCreated: %v", err)
			}
			err := projector.Project(ctx, domain.NewMediaUpdated(media.ID, map[string]any{"crop_left": tc.value}), 2, domain.MainBranchID)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error for an unsupported crop value")
				}
				return
			}
			if err != nil {
				t.Fatalf("Project: %v", err)
			}
			got, _ := readStore.GetMedia(ctx, domain.MainBranchID, media.ID)
			if (got.CropLeft == nil) != (tc.want == nil) || (tc.want != nil && *got.CropLeft != *tc.want) {
				t.Errorf("CropLeft = %v, want %v", got.CropLeft, tc.want)
			}
		})
	}
}

// TestProjector_MediaContentAttached fills a reference-only item with a file
// and keeps everything else about it (#1504).
func TestProjector_MediaContentAttached(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	media := domain.NewMedia("Wedding", "person", uuid.New())
	media.GedcomXref = "@M1@"
	media.MimeType = "jpg"
	media.Files = []domain.MediaFile{{Path: "photos/wedding.jpg", Format: "jpg"}}
	created := domain.NewMediaCreated(media)
	created.Restriction = domain.RestrictionPrivacy
	if err := projector.Project(ctx, created, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project MediaCreated: %v", err)
	}

	attached := domain.NewMediaContentAttached(media.ID, "image/png", "wedding.png", []byte("bytes"), []byte("thumb"))
	if err := projector.Project(ctx, attached, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project MediaContentAttached: %v", err)
	}

	got, err := readStore.GetMediaWithData(ctx, domain.MainBranchID, media.ID)
	if err != nil || got == nil {
		t.Fatalf("GetMediaWithData = %v, %v", got, err)
	}
	if got.MimeType != "image/png" || got.Filename != "wedding.png" || got.FileSize != 5 ||
		string(got.FileData) != "bytes" || got.Version != 2 {
		t.Errorf("content = %s %s %d %q v%d, want image/png wedding.png 5 \"bytes\" v2",
			got.MimeType, got.Filename, got.FileSize, got.FileData, got.Version)
	}
	if thumb, _ := readStore.GetMediaThumbnail(ctx, domain.MainBranchID, media.ID); string(thumb.Data) != "thumb" {
		t.Errorf("thumbnail = %q, want \"thumb\"", thumb)
	}
	if got.Title != "Wedding" || got.GedcomXref != "@M1@" || got.EntityID != media.EntityID ||
		len(got.Files) != 1 || got.Files[0].Path != "photos/wedding.jpg" || !got.Restriction.IsPrivate() {
		t.Errorf("item = %+v, want its title, GEDCOM link, owner, files and private mark kept", got)
	}

	// An item no longer in the read model is skipped, as for MediaUpdated.
	if err := projector.Project(ctx, domain.NewMediaContentAttached(uuid.New(), "image/png", "x.png", []byte("x"), nil), 1, domain.MainBranchID); err != nil {
		t.Errorf("Project for a missing item = %v, want nil", err)
	}
}

// TestProjector_MediaThumbnailRegenerated replaces an item's thumbnail, held as
// bytes or as a hash, and keeps its file and everything else (#2029).
func TestProjector_MediaThumbnailRegenerated(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	m := domain.NewMedia("Porch", "person", uuid.New())
	m.MimeType, m.Filename, m.FileSize = "image/jpeg", "porch.jpg", 4
	m.FileData, m.ThumbnailData = []byte("file"), []byte("sideways")
	created := domain.NewMediaCreated(m)
	if err := projector.Project(ctx, created, 1, domain.MainBranchID); err != nil {
		t.Fatal(err)
	}

	inBytes := domain.NewMediaThumbnailRegenerated(m.ID, []byte("upright"))
	inBytes.Timestamp = created.OccurredAt().Add(time.Hour)
	inDirectory := domain.NewMediaThumbnailRegenerated(m.ID, nil)
	inDirectory.ThumbnailHash = "hash"
	for i, event := range []domain.MediaThumbnailRegenerated{inBytes, inDirectory} {
		version := int64(i + 2)
		if err := projector.Project(ctx, event, version, domain.MainBranchID); err != nil {
			t.Fatal(err)
		}
		thumb, err := readStore.GetMediaThumbnail(ctx, domain.MainBranchID, m.ID)
		if err != nil || !bytes.Equal(thumb.Data, event.ThumbnailData) || thumb.Hash != event.ThumbnailHash {
			t.Errorf("thumbnail = %+v, %v, want that of %+v", thumb, err, event)
		}
		got, err := readStore.GetMediaWithData(ctx, domain.MainBranchID, m.ID)
		if err != nil || got == nil {
			t.Fatalf("GetMediaWithData = %v, %v", got, err)
		}
		if string(got.FileData) != "file" || got.FileSize != 4 || got.Title != "Porch" || got.Version != version || !got.UpdatedAt.Equal(created.OccurredAt()) {
			t.Errorf("item = %+v, want only its version changed, to %d", got, version)
		}
	}

	if err := projector.Project(ctx, domain.NewMediaThumbnailRegenerated(uuid.New(), []byte("x")), 1, domain.MainBranchID); err != nil {
		t.Errorf("Project for a missing item = %v, want nil", err)
	}
}

func TestProjector_MediaDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// First create the media
	entityID := uuid.New()
	media := domain.NewMedia("To Delete", "person", entityID)
	createEvent := domain.NewMediaCreated(media)
	_ = projector.Project(ctx, createEvent, 1, domain.MainBranchID)

	// Delete media
	deleteEvent := domain.NewMediaDeleted(media.ID, "test deletion")
	err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project MediaDeleted failed: %v", err)
	}

	// Verify deletion
	retrieved, _ := readStore.GetMedia(ctx, domain.MainBranchID, media.ID)
	if retrieved != nil {
		t.Error("Media should be deleted")
	}
}

func TestProjector_MediaUpdated_NonExistent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Try to update a non-existent media (should not error, just skip)
	updateEvent := domain.NewMediaUpdated(uuid.New(), map[string]any{"title": "Test"})
	err := projector.Project(ctx, updateEvent, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update should not fail for non-existent media: %v", err)
	}
}

// LifeEvent Projection Tests

func TestProjector_LifeEventCreated_ForPerson(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person first
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	// Create a life event for this person
	lifeEvent := domain.NewLifeEvent(person.ID, domain.FactPersonBirth)
	gd := domain.ParseGenDate("1 JAN 1850")
	lifeEvent.Date = &gd
	lifeEvent.Place = "Springfield, IL"
	lifeEvent.Description = "Born at home"
	lifeEvent.Age = "0"

	event := domain.NewLifeEventCreatedFromModel(lifeEvent)
	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project LifeEventCreated failed: %v", err)
	}

	// Verify life event was created
	rm, err := readStore.GetEvent(ctx, domain.MainBranchID, lifeEvent.ID)
	if err != nil {
		t.Fatalf("GetEvent failed: %v", err)
	}
	if rm == nil {
		t.Fatal("Life event not found in read model")
	}
	if rm.OwnerType != "person" {
		t.Errorf("OwnerType = %s, want person", rm.OwnerType)
	}
	if rm.OwnerID != person.ID {
		t.Errorf("OwnerID = %v, want %v", rm.OwnerID, person.ID)
	}
	if rm.FactType != domain.FactPersonBirth {
		t.Errorf("FactType = %s, want person_birth", rm.FactType)
	}
	if rm.DateRaw != "1 JAN 1850" {
		t.Errorf("DateRaw = %s, want '1 JAN 1850'", rm.DateRaw)
	}
	if rm.DateSort == nil {
		t.Error("DateSort should not be nil for valid date")
	}
	if rm.Place != "Springfield, IL" {
		t.Errorf("Place = %s, want Springfield, IL", rm.Place)
	}
	if rm.Description != "Born at home" {
		t.Errorf("Description = %s, want 'Born at home'", rm.Description)
	}
	if rm.Age != "0" {
		t.Errorf("Age = %s, want '0'", rm.Age)
	}
	if rm.Version != 1 {
		t.Errorf("Version = %d, want 1", rm.Version)
	}
}

func TestProjector_LifeEventCreated_ForFamily(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a family
	family := domain.NewFamily()
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	// Create a life event for this family (e.g., marriage)
	lifeEvent := domain.NewFamilyLifeEvent(family.ID, domain.FactFamilyMarriage)
	gd := domain.ParseGenDate("15 JUN 1870")
	lifeEvent.Date = &gd
	lifeEvent.Place = "New York, NY"

	event := domain.NewLifeEventCreatedFromModel(lifeEvent)
	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project LifeEventCreated for family failed: %v", err)
	}

	// Verify life event was created
	rm, err := readStore.GetEvent(ctx, domain.MainBranchID, lifeEvent.ID)
	if err != nil {
		t.Fatalf("GetEvent failed: %v", err)
	}
	if rm == nil {
		t.Fatal("Life event not found in read model")
	}
	if rm.OwnerType != "family" {
		t.Errorf("OwnerType = %s, want family", rm.OwnerType)
	}
	if rm.OwnerID != family.ID {
		t.Errorf("OwnerID = %v, want %v", rm.OwnerID, family.ID)
	}
	if rm.FactType != domain.FactFamilyMarriage {
		t.Errorf("FactType = %s, want family_marriage", rm.FactType)
	}
	if rm.DateRaw != "15 JUN 1870" {
		t.Errorf("DateRaw = %s, want '15 JUN 1870'", rm.DateRaw)
	}
	if rm.Place != "New York, NY" {
		t.Errorf("Place = %s, want 'New York, NY'", rm.Place)
	}
}

func TestProjector_LifeEventCreated_WithCause(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	// Create a death event with cause
	lifeEvent := domain.NewLifeEvent(person.ID, domain.FactPersonDeath)
	gd := domain.ParseGenDate("15 DEC 1920")
	lifeEvent.Date = &gd
	lifeEvent.Place = "Chicago, IL"
	lifeEvent.Cause = "Natural causes"
	lifeEvent.Age = "70"

	event := domain.NewLifeEventCreatedFromModel(lifeEvent)
	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project LifeEventCreated failed: %v", err)
	}

	// Verify
	rm, _ := readStore.GetEvent(ctx, domain.MainBranchID, lifeEvent.ID)
	if rm == nil {
		t.Fatal("Life event not found")
	}
	if rm.Cause != "Natural causes" {
		t.Errorf("Cause = %s, want 'Natural causes'", rm.Cause)
	}
	if rm.Age != "70" {
		t.Errorf("Age = %s, want '70'", rm.Age)
	}
}

func TestProjector_LifeEventCreated_WithoutDate(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	// Create a life event without a date
	lifeEvent := domain.NewLifeEvent(person.ID, domain.FactPersonBirth)
	lifeEvent.Place = "Unknown location"

	event := domain.NewLifeEventCreatedFromModel(lifeEvent)
	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project LifeEventCreated failed: %v", err)
	}

	// Verify
	rm, _ := readStore.GetEvent(ctx, domain.MainBranchID, lifeEvent.ID)
	if rm == nil {
		t.Fatal("Life event not found")
	}
	if rm.DateRaw != "" {
		t.Errorf("DateRaw = %s, want empty string", rm.DateRaw)
	}
	if rm.DateSort != nil {
		t.Error("DateSort should be nil when no date provided")
	}
}

func TestProjector_LifeEventDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person and life event
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	lifeEvent := domain.NewLifeEvent(person.ID, domain.FactPersonBirth)
	createEvent := domain.NewLifeEventCreatedFromModel(lifeEvent)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Verify event exists
	rm, _ := readStore.GetEvent(ctx, domain.MainBranchID, lifeEvent.ID)
	if rm == nil {
		t.Fatal("Life event should exist before deletion")
	}

	// Delete life event
	deleteEvent := domain.NewLifeEventDeleted(lifeEvent.ID, "test deletion")
	err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	// Verify deletion
	rm, _ = readStore.GetEvent(ctx, domain.MainBranchID, lifeEvent.ID)
	if rm != nil {
		t.Error("Life event should be deleted")
	}
}

func TestProjector_LifeEventsList(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	// Create multiple life events for this person
	lifeEvent1 := domain.NewLifeEvent(person.ID, domain.FactPersonBirth)
	gd1 := domain.ParseGenDate("1 JAN 1850")
	lifeEvent1.Date = &gd1

	lifeEvent2 := domain.NewLifeEvent(person.ID, domain.FactPersonDeath)
	gd2 := domain.ParseGenDate("15 DEC 1920")
	lifeEvent2.Date = &gd2

	projector.Project(ctx, domain.NewLifeEventCreatedFromModel(lifeEvent1), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewLifeEventCreatedFromModel(lifeEvent2), 2, domain.MainBranchID)

	// List events for person
	events, err := readStore.ListEventsForPerson(ctx, domain.MainBranchID, person.ID)
	if err != nil {
		t.Fatalf("ListEventsForPerson failed: %v", err)
	}
	if len(events) != 2 {
		t.Errorf("Expected 2 events, got %d", len(events))
	}
}

// Attribute Projection Tests

func TestProjector_AttributeCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person first
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	// Create an attribute for this person
	attribute := domain.NewAttribute(person.ID, domain.FactPersonOccupation, "Blacksmith")
	gd := domain.ParseGenDate("1875")
	attribute.Date = &gd
	attribute.Place = "Springfield, IL"

	event := domain.NewAttributeCreatedFromModel(attribute)
	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project AttributeCreated failed: %v", err)
	}

	// Verify attribute was created
	rm, err := readStore.GetAttribute(ctx, domain.MainBranchID, attribute.ID)
	if err != nil {
		t.Fatalf("GetAttribute failed: %v", err)
	}
	if rm == nil {
		t.Fatal("Attribute not found in read model")
	}
	if rm.PersonID != person.ID {
		t.Errorf("PersonID = %v, want %v", rm.PersonID, person.ID)
	}
	if rm.FactType != domain.FactPersonOccupation {
		t.Errorf("FactType = %s, want person_occupation", rm.FactType)
	}
	if rm.Value != "Blacksmith" {
		t.Errorf("Value = %s, want Blacksmith", rm.Value)
	}
	if rm.DateRaw != "1875" {
		t.Errorf("DateRaw = %s, want '1875'", rm.DateRaw)
	}
	if rm.DateSort == nil {
		t.Error("DateSort should not be nil for valid date")
	}
	if rm.Place != "Springfield, IL" {
		t.Errorf("Place = %s, want Springfield, IL", rm.Place)
	}
	if rm.Version != 1 {
		t.Errorf("Version = %d, want 1", rm.Version)
	}
}

func TestProjector_AttributeCreated_WithoutDate(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	// Create an attribute without a date
	attribute := domain.NewAttribute(person.ID, domain.FactPersonOccupation, "Farmer")

	event := domain.NewAttributeCreatedFromModel(attribute)
	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project AttributeCreated failed: %v", err)
	}

	// Verify
	rm, _ := readStore.GetAttribute(ctx, domain.MainBranchID, attribute.ID)
	if rm == nil {
		t.Fatal("Attribute not found")
	}
	if rm.DateRaw != "" {
		t.Errorf("DateRaw = %s, want empty string", rm.DateRaw)
	}
	if rm.DateSort != nil {
		t.Error("DateSort should be nil when no date provided")
	}
	if rm.Value != "Farmer" {
		t.Errorf("Value = %s, want Farmer", rm.Value)
	}
}

func TestProjector_AttributeDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person and attribute
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	attribute := domain.NewAttribute(person.ID, domain.FactPersonOccupation, "Blacksmith")
	createEvent := domain.NewAttributeCreatedFromModel(attribute)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Verify attribute exists
	rm, _ := readStore.GetAttribute(ctx, domain.MainBranchID, attribute.ID)
	if rm == nil {
		t.Fatal("Attribute should exist before deletion")
	}

	// Delete attribute
	deleteEvent := domain.NewAttributeDeleted(attribute.ID, "test deletion")
	err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	// Verify deletion
	rm, _ = readStore.GetAttribute(ctx, domain.MainBranchID, attribute.ID)
	if rm != nil {
		t.Error("Attribute should be deleted")
	}
}

func TestProjector_AttributesList(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	// Create multiple attributes for this person
	attr1 := domain.NewAttribute(person.ID, domain.FactPersonOccupation, "Blacksmith")
	attr2 := domain.NewAttribute(person.ID, domain.FactPersonOccupation, "Farmer")

	projector.Project(ctx, domain.NewAttributeCreatedFromModel(attr1), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewAttributeCreatedFromModel(attr2), 2, domain.MainBranchID)

	// List attributes for person
	attrs, err := readStore.ListAttributesForPerson(ctx, domain.MainBranchID, person.ID)
	if err != nil {
		t.Fatalf("ListAttributesForPerson failed: %v", err)
	}
	if len(attrs) != 2 {
		t.Errorf("Expected 2 attributes, got %d", len(attrs))
	}
}

// Edge cases and error paths

func TestProjector_PersonUpdated_NonExistent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Try to update a non-existent person (should not error, just skip)
	updateEvent := domain.NewPersonUpdated(uuid.New(), map[string]any{"given_name": "Test"})
	err := projector.Project(ctx, updateEvent, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update should not fail for non-existent person: %v", err)
	}
}

func TestProjector_PersonUpdated_DateClearing(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create person with dates
	person := domain.NewPerson("John", "Doe")
	person.SetBirthDate("1 JAN 1850")
	person.SetDeathDate("15 DEC 1920")
	createEvent := domain.NewPersonCreated(person)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Verify dates are set
	rm, _ := readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
	if rm.BirthDateSort == nil {
		t.Fatal("BirthDateSort should be set initially")
	}
	if rm.DeathDateSort == nil {
		t.Fatal("DeathDateSort should be set initially")
	}

	// Update with invalid dates (should clear sort fields)
	changes := map[string]any{
		"birth_date": "UNKNOWN",
		"death_date": "ABOUT 1920",
	}
	updateEvent := domain.NewPersonUpdated(person.ID, changes)
	err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	// Verify raw dates updated but sort may be nil for unparseable dates
	rm, _ = readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
	if rm.BirthDateRaw != "UNKNOWN" {
		t.Errorf("BirthDateRaw = %s, want UNKNOWN", rm.BirthDateRaw)
	}
	// "UNKNOWN" should result in nil DateSort
	if rm.BirthDateSort != nil {
		t.Error("BirthDateSort should be nil for unparseable date 'UNKNOWN'")
	}
	if rm.DeathDateRaw != "ABOUT 1920" {
		t.Errorf("DeathDateRaw = %s, want 'ABOUT 1920'", rm.DeathDateRaw)
	}
}

// TestProjector_PersonUpdated_EventNotes: an update sets the birth and death
// notes, and a nil change (a rollback's clear) empties them (#1718).
func TestProjector_PersonUpdated_EventNotes(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	created := domain.NewPersonCreated(domain.NewPerson("John", "Doe"))
	created.BirthNotes, created.DeathNotes = "Born at sea", "Drowned"
	if err := projector.Project(ctx, created, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	steps := []struct {
		changes              map[string]any
		wantBirth, wantDeath string
	}{
		{map[string]any{"birth_notes": "Born in Cork"}, "Born in Cork", "Drowned"},
		{map[string]any{"death_notes": nil}, "Born in Cork", ""},
		{map[string]any{"birth_notes": ""}, "", ""},
	}
	for i, step := range steps {
		version := int64(i + 2)
		if err := projector.Project(ctx, domain.NewPersonUpdated(created.PersonID, step.changes), version, domain.MainBranchID); err != nil {
			t.Fatalf("Project update %d failed: %v", version, err)
		}
		rm, _ := readStore.GetPerson(ctx, domain.MainBranchID, created.PersonID)
		if rm.BirthNotes != step.wantBirth || rm.DeathNotes != step.wantDeath {
			t.Errorf("after %v: notes = %q, %q; want %q, %q", step.changes, rm.BirthNotes, rm.DeathNotes, step.wantBirth, step.wantDeath)
		}
	}
}

func TestProjector_FamilyUpdated_DateClearing(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create family with marriage date
	family := domain.NewFamily()
	family.SetMarriageDate("1 JAN 1870")
	createEvent := domain.NewFamilyCreated(family)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Verify date is set
	rm, _ := readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if rm.MarriageDateSort == nil {
		t.Fatal("MarriageDateSort should be set initially")
	}

	// Update with invalid date
	changes := map[string]any{
		"marriage_date": "UNKNOWN",
	}
	updateEvent := domain.NewFamilyUpdated(family.ID, changes)
	err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	// Verify raw date updated but sort is nil for unparseable dates
	rm, _ = readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if rm.MarriageDateRaw != "UNKNOWN" {
		t.Errorf("MarriageDateRaw = %s, want UNKNOWN", rm.MarriageDateRaw)
	}
	if rm.MarriageDateSort != nil {
		t.Error("MarriageDateSort should be nil for unparseable date 'UNKNOWN'")
	}
}

func TestProjector_SourceUpdated_DateClearing(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create source with publish date
	source := domain.NewSource("Test Source", domain.SourceBook)
	gd := domain.ParseGenDate("1995")
	source.PublishDate = &gd
	createEvent := domain.NewSourceCreated(source)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Verify date is set
	rm, _ := readStore.GetSource(ctx, domain.MainBranchID, source.ID)
	if rm.PublishDateSort == nil {
		t.Fatal("PublishDateSort should be set initially")
	}

	// Update with invalid date
	changes := map[string]any{
		"publish_date": "UNKNOWN",
	}
	updateEvent := domain.NewSourceUpdated(source.ID, changes)
	err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	// Verify raw date updated but sort is nil for unparseable dates
	rm, _ = readStore.GetSource(ctx, domain.MainBranchID, source.ID)
	if rm.PublishDateRaw != "UNKNOWN" {
		t.Errorf("PublishDateRaw = %s, want UNKNOWN", rm.PublishDateRaw)
	}
	if rm.PublishDateSort != nil {
		t.Error("PublishDateSort should be nil for unparseable date 'UNKNOWN'")
	}
}

func TestProjector_CitationUpdated_SourceChange(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create two sources
	source1 := domain.NewSource("Source 1", domain.SourceBook)
	source2 := domain.NewSource("Source 2", domain.SourceBook)
	projector.Project(ctx, domain.NewSourceCreated(source1), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewSourceCreated(source2), 1, domain.MainBranchID)

	// Create citation on source1
	citation := domain.NewCitation(source1.ID, domain.FactPersonBirth, uuid.New())
	createEvent := domain.NewCitationCreated(citation)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Verify source1 has citation count of 1
	s1, _ := readStore.GetSource(ctx, domain.MainBranchID, source1.ID)
	if s1.CitationCount != 1 {
		t.Errorf("Source1 CitationCount = %d, want 1", s1.CitationCount)
	}

	// Move citation to source2
	changes := map[string]any{
		"source_id": source2.ID.String(),
	}
	updateEvent := domain.NewCitationUpdated(citation.ID, changes)
	err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	// Verify source1 count decremented and source2 incremented
	s1, _ = readStore.GetSource(ctx, domain.MainBranchID, source1.ID)
	s2, _ := readStore.GetSource(ctx, domain.MainBranchID, source2.ID)
	if s1.CitationCount != 0 {
		t.Errorf("Source1 CitationCount after move = %d, want 0", s1.CitationCount)
	}
	if s2.CitationCount != 1 {
		t.Errorf("Source2 CitationCount after move = %d, want 1", s2.CitationCount)
	}

	// Verify citation has new source title
	c, _ := readStore.GetCitation(ctx, domain.MainBranchID, citation.ID)
	if c.SourceID != source2.ID {
		t.Errorf("Citation SourceID = %v, want %v", c.SourceID, source2.ID)
	}
	if c.SourceTitle != "Source 2" {
		t.Errorf("Citation SourceTitle = %s, want 'Source 2'", c.SourceTitle)
	}
}

func TestProjector_CitationUpdated_FactOwnerChange(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create source and citation
	source := domain.NewSource("Test Source", domain.SourceBook)
	projector.Project(ctx, domain.NewSourceCreated(source), 1, domain.MainBranchID)

	originalOwner := uuid.New()
	newOwner := uuid.New()

	citation := domain.NewCitation(source.ID, domain.FactPersonBirth, originalOwner)
	createEvent := domain.NewCitationCreated(citation)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Update fact owner and fact type
	changes := map[string]any{
		"fact_type":     "person_death",
		"fact_owner_id": newOwner.String(),
	}
	updateEvent := domain.NewCitationUpdated(citation.ID, changes)
	err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	// Verify updates
	c, _ := readStore.GetCitation(ctx, domain.MainBranchID, citation.ID)
	if c.FactType != domain.FactPersonDeath {
		t.Errorf("FactType = %s, want person_death", c.FactType)
	}
	if c.FactOwnerID != newOwner {
		t.Errorf("FactOwnerID = %v, want %v", c.FactOwnerID, newOwner)
	}
}

func TestProjector_ChildLinked_WithSingleParent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create family with only one parent
	mother := domain.NewPerson("Jane", "Doe")
	mother.Gender = domain.GenderFemale
	child := domain.NewPerson("Jimmy", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(mother), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(child), 1, domain.MainBranchID)

	family := domain.NewFamilyWithPartners(nil, &mother.ID)
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	// Link child
	fc := domain.NewFamilyChild(family.ID, child.ID, domain.ChildBiological)
	event := domain.NewChildLinkedToFamily(fc)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project child link failed: %v", err)
	}

	// Verify pedigree edge has only mother set
	edge, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, child.ID)
	if edge == nil {
		t.Fatal("Pedigree edge not created")
	}
	if edge.FatherID != nil {
		t.Error("FatherID should be nil when only mother is in family")
	}
	if edge.MotherID == nil || *edge.MotherID != mother.ID {
		t.Error("MotherID not set correctly")
	}
	if edge.MotherName != "Jane Doe" {
		t.Errorf("MotherName = %s, want 'Jane Doe'", edge.MotherName)
	}
}

func TestProjector_ChildUnlinked_NonExistentFamily(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Try to unlink a child from a non-existent family
	event := domain.NewChildUnlinkedFromFamily(uuid.New(), uuid.New())
	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	// Should not error, just skip (family doesn't exist in read model)
	if err != nil {
		t.Fatalf("Project child unlink should not fail for non-existent family: %v", err)
	}
}

func TestProjector_FamilyDeleted_NoChildren(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a family without children
	father := domain.NewPerson("John", "Doe")
	father.Gender = domain.GenderMale
	projector.Project(ctx, domain.NewPersonCreated(father), 1, domain.MainBranchID)

	family := domain.NewFamilyWithPartners(&father.ID, nil)
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	// Verify no children
	children, _ := readStore.GetFamilyChildren(ctx, domain.MainBranchID, family.ID)
	if len(children) != 0 {
		t.Errorf("Expected 0 children, got %d", len(children))
	}

	// Delete family without children
	deleteEvent := domain.NewFamilyDeleted(family.ID, "test deletion")
	err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	// Verify family is deleted
	rm, _ := readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if rm != nil {
		t.Error("Family should be deleted")
	}
}

func TestProjector_ChildLinked_NoFamily(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a child but no family
	child := domain.NewPerson("Jimmy", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(child), 1, domain.MainBranchID)

	// Link child to non-existent family
	// (This tests the path where family is nil)
	fc := domain.NewFamilyChild(uuid.New(), child.ID, domain.ChildBiological)
	event := domain.NewChildLinkedToFamily(fc)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project child link failed: %v", err)
	}

	// Should succeed but not create pedigree edge (no family)
	edge, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, child.ID)
	if edge != nil {
		t.Error("Pedigree edge should not be created when family doesn't exist")
	}
}

func TestProjector_ChildLinked_WithTwoMaleParents(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create two male parents (covers the edge case)
	father1 := domain.NewPerson("John", "Doe")
	father1.Gender = domain.GenderMale
	father2 := domain.NewPerson("Bob", "Smith")
	father2.Gender = domain.GenderMale
	child := domain.NewPerson("Jimmy", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(father1), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(father2), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(child), 1, domain.MainBranchID)

	family := domain.NewFamilyWithPartners(&father1.ID, &father2.ID)
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	// Link child
	fc := domain.NewFamilyChild(family.ID, child.ID, domain.ChildBiological)
	event := domain.NewChildLinkedToFamily(fc)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project child link failed: %v", err)
	}

	// Both partners must be parents: the second male takes the free slot (#1230).
	edge, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, child.ID)
	if edge == nil {
		t.Fatal("Pedigree edge not created")
	}
	if edge.FatherID == nil || *edge.FatherID != father1.ID {
		t.Error("FatherID should be father1")
	}
	if edge.MotherID == nil || *edge.MotherID != father2.ID {
		t.Error("MotherID should be father2 (the free slot)")
	}
}

func TestProjector_ChildLinked_WithTwoFemaleParents(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create two female parents
	mother1 := domain.NewPerson("Jane", "Doe")
	mother1.Gender = domain.GenderFemale
	mother2 := domain.NewPerson("Mary", "Smith")
	mother2.Gender = domain.GenderFemale
	child := domain.NewPerson("Jimmy", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(mother1), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(mother2), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(child), 1, domain.MainBranchID)

	family := domain.NewFamilyWithPartners(&mother1.ID, &mother2.ID)
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	// Link child
	fc := domain.NewFamilyChild(family.ID, child.ID, domain.ChildBiological)
	event := domain.NewChildLinkedToFamily(fc)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project child link failed: %v", err)
	}

	// Both partners must be parents: the second female takes the free slot (#1230).
	edge, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, child.ID)
	if edge == nil {
		t.Fatal("Pedigree edge not created")
	}
	if edge.FatherID == nil || *edge.FatherID != mother2.ID {
		t.Error("FatherID should be mother2 (the free slot)")
	}
	if edge.MotherID == nil || *edge.MotherID != mother1.ID {
		t.Error("MotherID should be mother1")
	}
}

func TestProjector_CitationCreated_NoSource(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create citation without creating source first
	citation := domain.NewCitation(uuid.New(), domain.FactPersonBirth, uuid.New())
	event := domain.NewCitationCreated(citation)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project CitationCreated should succeed even without source: %v", err)
	}

	// Verify citation was created (without source title)
	rm, _ := readStore.GetCitation(ctx, domain.MainBranchID, citation.ID)
	if rm == nil {
		t.Fatal("Citation not found")
	}
	if rm.SourceTitle != "" {
		t.Errorf("SourceTitle = %s, want empty string", rm.SourceTitle)
	}
}

func TestProjector_CitationDeleted_NoSource(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create citation without source
	sourceID := uuid.New()
	citation := domain.NewCitation(sourceID, domain.FactPersonBirth, uuid.New())
	createEvent := domain.NewCitationCreated(citation)
	projector.Project(ctx, createEvent, 1, domain.MainBranchID)

	// Delete citation (source doesn't exist, so citation count update should be skipped)
	deleteEvent := domain.NewCitationDeleted(citation.ID, "test deletion")
	err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project delete should succeed even without source: %v", err)
	}

	// Verify citation is deleted
	rm, _ := readStore.GetCitation(ctx, domain.MainBranchID, citation.ID)
	if rm != nil {
		t.Error("Citation should be deleted")
	}
}

func TestProjector_CitationDeleted_NonExistent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Try to delete non-existent citation
	deleteEvent := domain.NewCitationDeleted(uuid.New(), "test deletion")
	err := projector.Project(ctx, deleteEvent, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project delete should succeed for non-existent citation: %v", err)
	}
}

func TestProjector_FamilyCreated_NoPartners(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a family without partners
	family := domain.NewFamily()
	event := domain.NewFamilyCreated(family)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project FamilyCreated failed: %v", err)
	}

	// Verify family was created
	rm, _ := readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if rm == nil {
		t.Fatal("Family not found")
	}
	if rm.Partner1GivenName != "" || rm.Partner1Surname != "" {
		t.Errorf("Partner1 split = %q/%q, want empty", rm.Partner1GivenName, rm.Partner1Surname)
	}
	if rm.Partner2GivenName != "" || rm.Partner2Surname != "" {
		t.Errorf("Partner2 split = %q/%q, want empty", rm.Partner2GivenName, rm.Partner2Surname)
	}
}

func TestProjector_ChildUnlinked_WithChildCount(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create family with a child
	father := domain.NewPerson("John", "Doe")
	father.Gender = domain.GenderMale
	child := domain.NewPerson("Jimmy", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(father), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(child), 1, domain.MainBranchID)

	family := domain.NewFamilyWithPartners(&father.ID, nil)
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	// Link child
	fc := domain.NewFamilyChild(family.ID, child.ID, domain.ChildBiological)
	projector.Project(ctx, domain.NewChildLinkedToFamily(fc), 2, domain.MainBranchID)

	// Verify child count is 1
	rm, _ := readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if rm.ChildCount != 1 {
		t.Errorf("ChildCount = %d, want 1", rm.ChildCount)
	}

	// Unlink child
	unlinkEvent := domain.NewChildUnlinkedFromFamily(family.ID, child.ID)
	err := projector.Project(ctx, unlinkEvent, 3, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project unlink failed: %v", err)
	}

	// Verify child count is 0
	rm, _ = readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if rm.ChildCount != 0 {
		t.Errorf("ChildCount after unlink = %d, want 0", rm.ChildCount)
	}
}

// PersonMerged Projection Tests

func TestProjector_PersonMerged_Basic(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create survivor and merged person
	survivor := domain.NewPerson("John", "Doe")
	survivor.Gender = domain.GenderMale
	survivor.SetBirthDate("1 JAN 1850")

	merged := domain.NewPerson("Johnny", "Doe")
	merged.Gender = domain.GenderMale
	merged.SetBirthDate("ABT 1850")
	merged.BirthPlace = "Springfield, IL"

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Create PersonMerged event with resolved fields from merged
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{"full_name": "Johnny Doe"},        // merged snapshot
		map[string]any{"birth_place": "Springfield, IL"}, // resolved fields
		[]uuid.UUID{}, // affected families
		[]uuid.UUID{}, // affected citations
		[]uuid.UUID{}, // transferred names
		[]uuid.UUID{}, // transferred events
		[]uuid.UUID{}, // transferred media
	)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify survivor was updated
	survivorRM, _ := readStore.GetPerson(ctx, domain.MainBranchID, survivor.ID)
	if survivorRM == nil {
		t.Fatal("Survivor should exist after merge")
	}
	if survivorRM.BirthPlace != "Springfield, IL" {
		t.Errorf("BirthPlace = %s, want 'Springfield, IL'", survivorRM.BirthPlace)
	}
	if survivorRM.Version != 2 {
		t.Errorf("Version = %d, want 2", survivorRM.Version)
	}

	// Verify merged person was deleted
	mergedRM, _ := readStore.GetPerson(ctx, domain.MainBranchID, merged.ID)
	if mergedRM != nil {
		t.Error("Merged person should be deleted")
	}
}

func TestProjector_PersonMerged_WithResolvedFields(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create survivor with some fields
	survivor := domain.NewPerson("John", "Doe")
	survivor.Gender = domain.GenderMale
	survivorLat, survivorLong := "N40.7128", "W74.0060"
	survivor.DeathPlace = "Manhattan"

	// Create merged person with more fields
	merged := domain.NewPerson("Johnny", "Smith")
	merged.Gender = domain.GenderMale
	merged.SetBirthDate("1 JAN 1850")
	merged.BirthPlace = "Boston, MA"
	merged.SetDeathDate("15 DEC 1920")
	merged.DeathPlace = "New York, NY"
	merged.Notes = "Important notes"

	survivorCreated := domain.NewPersonCreated(survivor)
	survivorCreated.DeathPlaceLat, survivorCreated.DeathPlaceLong = &survivorLat, &survivorLong
	projector.Project(ctx, survivorCreated, 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Resolve multiple fields from merged
	resolvedFields := map[string]any{
		"given_name":      "Johnny",
		"surname":         "Smith",
		"birth_date":      "1 JAN 1850",
		"birth_place":     "Boston, MA",
		"death_date":      "15 DEC 1920",
		"death_place":     "New York, NY",
		"notes":           "Important notes",
		"research_status": "verified",
		// The birth and death TYPE follow the resolved date/place (#1352).
		"birth_type_detail": "Home birth",
		"death_type_detail": "Illness",
		// A place's coordinate pair follows the resolved place; nil clears it (#1799).
		"birth_place_lat":    "N42.3601",
		"birth_place_long":   "W71.0589",
		"birth_place_origin": map[string]any{"source": "geocoded", "provider": "Nominatim", "precision": "full"},
		"death_place_lat":    nil,
		"death_place_long":   nil,
		"death_place_origin": nil,
	}

	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		resolvedFields,
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify all fields were updated
	survivorRM, _ := readStore.GetPerson(ctx, domain.MainBranchID, survivor.ID)
	if survivorRM.GivenName != "Johnny" {
		t.Errorf("GivenName = %s, want Johnny", survivorRM.GivenName)
	}
	if survivorRM.Surname != "Smith" {
		t.Errorf("Surname = %s, want Smith", survivorRM.Surname)
	}
	if survivorRM.FullName != "Johnny Smith" {
		t.Errorf("FullName = %s, want 'Johnny Smith'", survivorRM.FullName)
	}
	if survivorRM.BirthDateRaw != "1 JAN 1850" {
		t.Errorf("BirthDateRaw = %s, want '1 JAN 1850'", survivorRM.BirthDateRaw)
	}
	if survivorRM.BirthDateSort == nil {
		t.Error("BirthDateSort should not be nil")
	}
	if survivorRM.BirthPlace != "Boston, MA" {
		t.Errorf("BirthPlace = %s, want 'Boston, MA'", survivorRM.BirthPlace)
	}
	if survivorRM.DeathDateRaw != "15 DEC 1920" {
		t.Errorf("DeathDateRaw = %s, want '15 DEC 1920'", survivorRM.DeathDateRaw)
	}
	if survivorRM.DeathDateSort == nil {
		t.Error("DeathDateSort should not be nil")
	}
	if survivorRM.DeathPlace != "New York, NY" {
		t.Errorf("DeathPlace = %s, want 'New York, NY'", survivorRM.DeathPlace)
	}
	if survivorRM.Notes != "Important notes" {
		t.Errorf("Notes = %s, want 'Important notes'", survivorRM.Notes)
	}
	if survivorRM.ResearchStatus != domain.ParseResearchStatus("verified") {
		t.Errorf("ResearchStatus = %s, want verified", survivorRM.ResearchStatus)
	}
	if survivorRM.BirthTypeDetail != "Home birth" || survivorRM.DeathTypeDetail != "Illness" {
		t.Errorf("BirthTypeDetail/DeathTypeDetail = %q/%q, want Home birth/Illness", survivorRM.BirthTypeDetail, survivorRM.DeathTypeDetail)
	}
	if survivorRM.BirthPlaceLat == nil || *survivorRM.BirthPlaceLat != "N42.3601" || survivorRM.BirthPlaceLong == nil || *survivorRM.BirthPlaceLong != "W71.0589" {
		t.Errorf("birth pair = %v %v, want N42.3601 W71.0589", survivorRM.BirthPlaceLat, survivorRM.BirthPlaceLong)
	}
	wantOrigin := domain.CoordinateOrigin{Source: domain.CoordinateGeocoded, Provider: "Nominatim", Precision: domain.MatchFull}
	if survivorRM.BirthPlaceOrigin == nil || *survivorRM.BirthPlaceOrigin != wantOrigin {
		t.Errorf("birth origin = %v, want %v", survivorRM.BirthPlaceOrigin, wantOrigin)
	}
	if survivorRM.DeathPlaceLat != nil || survivorRM.DeathPlaceLong != nil || survivorRM.DeathPlaceOrigin != nil {
		t.Errorf("death pair = %v %v (%v), want cleared", survivorRM.DeathPlaceLat, survivorRM.DeathPlaceLong, survivorRM.DeathPlaceOrigin)
	}
}

func TestProjector_PersonMerged_FamilyPartnerUpdate(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create survivor, merged, and spouse
	survivor := domain.NewPerson("John", "Doe")
	survivor.Gender = domain.GenderMale
	merged := domain.NewPerson("Johnny", "Doe")
	merged.Gender = domain.GenderMale
	spouse := domain.NewPerson("Jane", "Doe")
	spouse.Gender = domain.GenderFemale

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(spouse), 1, domain.MainBranchID)

	// Create family where merged person is partner1
	family := domain.NewFamilyWithPartners(&merged.ID, &spouse.ID)
	family.RelationshipType = domain.RelationMarriage
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	// Verify initial family state
	familyRM, _ := readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if familyRM.Partner1GivenName != "Johnny" || familyRM.Partner1Surname != "Doe" {
		t.Errorf("Initial Partner1 split = %q/%q, want Johnny/Doe", familyRM.Partner1GivenName, familyRM.Partner1Surname)
	}

	// Merge merged into survivor
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{family.ID},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify family was updated with survivor as partner
	familyRM, _ = readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if familyRM.Partner1ID == nil || *familyRM.Partner1ID != survivor.ID {
		t.Error("Partner1ID should be updated to survivor ID")
	}
	if familyRM.Partner1GivenName != "John" || familyRM.Partner1Surname != "Doe" {
		t.Errorf("Partner1 split = %q/%q, want John/Doe", familyRM.Partner1GivenName, familyRM.Partner1Surname)
	}
}

func TestProjector_PersonMerged_FamilyPartner2Update(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create survivor, merged, and spouse
	survivor := domain.NewPerson("Jane", "Doe")
	survivor.Gender = domain.GenderFemale
	merged := domain.NewPerson("Janet", "Doe")
	merged.Gender = domain.GenderFemale
	spouse := domain.NewPerson("John", "Doe")
	spouse.Gender = domain.GenderMale

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(spouse), 1, domain.MainBranchID)

	// Create family where merged person is partner2
	family := domain.NewFamilyWithPartners(&spouse.ID, &merged.ID)
	family.RelationshipType = domain.RelationMarriage
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	// Merge merged into survivor
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{family.ID},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify family was updated with survivor as partner2
	familyRM, _ := readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if familyRM.Partner2ID == nil || *familyRM.Partner2ID != survivor.ID {
		t.Error("Partner2ID should be updated to survivor ID")
	}
	if familyRM.Partner2GivenName != "Jane" || familyRM.Partner2Surname != "Doe" {
		t.Errorf("Partner2 split = %q/%q, want Jane/Doe", familyRM.Partner2GivenName, familyRM.Partner2Surname)
	}
}

func TestProjector_PersonMerged_CitationTransfer(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create persons
	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Create source and citation for merged person
	source := domain.NewSource("Test Source", domain.SourceBook)
	projector.Project(ctx, domain.NewSourceCreated(source), 1, domain.MainBranchID)

	citation := domain.NewCitation(source.ID, domain.FactPersonBirth, merged.ID)
	citation.Page = "123"
	projector.Project(ctx, domain.NewCitationCreated(citation), 1, domain.MainBranchID)

	// Verify citation is for merged person
	citationRM, _ := readStore.GetCitation(ctx, domain.MainBranchID, citation.ID)
	if citationRM.FactOwnerID != merged.ID {
		t.Error("Citation should be for merged person initially")
	}

	// Merge
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{},
		[]uuid.UUID{citation.ID},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify citation was transferred to survivor
	citationRM, _ = readStore.GetCitation(ctx, domain.MainBranchID, citation.ID)
	if citationRM.FactOwnerID != survivor.ID {
		t.Errorf("Citation FactOwnerID = %v, want %v", citationRM.FactOwnerID, survivor.ID)
	}
	if citationRM.FactID != nil {
		t.Errorf("unlinked citation FactID = %v, want none", citationRM.FactID)
	}
}

// A citation or evidence analysis naming the merged person's own birth
// (fact_id = the merged ID) names the survivor's after the merge (#1319).
func TestProjector_PersonMerged_RecordFactFollowsSurvivor(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()
	main := domain.MainBranchID
	mustProject := func(t *testing.T, p *repository.Projector, e domain.Event, version int64) {
		t.Helper()
		if err := p.Project(ctx, e, version, main); err != nil {
			t.Fatalf("project %s: %v", e.EventType(), err)
		}
	}

	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")
	mustProject(t, projector, domain.NewPersonCreated(survivor), 1)
	mustProject(t, projector, domain.NewPersonCreated(merged), 1)
	source := domain.NewSource("Baptismal register", domain.SourceBook)
	mustProject(t, projector, domain.NewSourceCreated(source), 1)

	citation := domain.NewCitation(source.ID, domain.FactPersonBirth, merged.ID)
	citation.FactID = &merged.ID
	mustProject(t, projector, domain.NewCitationCreated(citation), 1)
	analysis := domain.NewEvidenceAnalysis(domain.FactPersonBirth, merged.ID, "Born 1830")
	analysis.FactID = &merged.ID
	mustProject(t, projector, domain.NewEvidenceAnalysisCreated(analysis), 1)
	conflict := domain.NewEvidenceConflict(domain.FactPersonBirth, merged.ID, []uuid.UUID{analysis.ID}, "Dates disagree")
	conflict.FactID = &merged.ID
	mustProject(t, projector, domain.NewEvidenceConflictDetected(conflict), 1)
	summary := domain.NewProofSummary(domain.FactPersonBirth, merged.ID, "Born 1830", "The register is primary")
	summary.FactID = &merged.ID
	mustProject(t, projector, domain.NewProofSummaryCreated(summary), 1)
	media := domain.NewMedia("Birth photo", "person", merged.ID)
	media.FactType, media.FactID = domain.FactPersonBirth, &merged.ID
	mustProject(t, projector, domain.NewMediaCreated(media), 1)

	mustProject(t, projector, domain.NewPersonMerged(survivor.ID, merged.ID, map[string]any{}, map[string]any{},
		[]uuid.UUID{}, []uuid.UUID{citation.ID}, []uuid.UUID{}, []uuid.UUID{}, []uuid.UUID{}), 2)

	gotCitation, _ := readStore.GetCitation(ctx, main, citation.ID)
	if gotCitation == nil || gotCitation.FactID == nil || *gotCitation.FactID != survivor.ID {
		t.Errorf("citation fact_id = %+v, want the survivor %s", gotCitation, survivor.ID)
	}
	gotAnalysis, _ := readStore.GetEvidenceAnalysis(ctx, main, analysis.ID)
	if gotAnalysis == nil || gotAnalysis.FactID == nil || *gotAnalysis.FactID != survivor.ID {
		t.Errorf("analysis fact_id = %+v, want the survivor %s", gotAnalysis, survivor.ID)
	}
	gotConflict, _ := readStore.GetEvidenceConflict(ctx, main, conflict.ID)
	if gotConflict == nil || gotConflict.FactID == nil || *gotConflict.FactID != survivor.ID {
		t.Errorf("conflict fact_id = %+v, want the survivor %s", gotConflict, survivor.ID)
	}
	gotSummary, _ := readStore.GetProofSummary(ctx, main, summary.ID)
	if gotSummary == nil || gotSummary.FactID == nil || *gotSummary.FactID != survivor.ID {
		t.Errorf("proof summary fact_id = %+v, want the survivor %s", gotSummary, survivor.ID)
	}
	gotMedia, _ := readStore.GetMedia(ctx, main, media.ID)
	if gotMedia == nil || gotMedia.FactID == nil || *gotMedia.FactID != survivor.ID {
		t.Errorf("media fact_id = %+v, want the survivor %s", gotMedia, survivor.ID)
	}
}

func TestProjector_PersonMerged_NameTransfer(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create persons
	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Add alternate name to merged person
	personName := domain.NewPersonName(merged.ID, "Jonathan", "Doe")
	personName.IsPrimary = true
	nameEvent := domain.NewNameAdded(personName)
	projector.Project(ctx, nameEvent, 2, domain.MainBranchID)

	// Verify name is for merged person
	names, _ := readStore.GetPersonNames(ctx, domain.MainBranchID, merged.ID)
	if len(names) != 1 {
		t.Fatalf("Expected 1 name for merged person, got %d", len(names))
	}
	if names[0].IsPrimary != true {
		t.Error("Name should be primary before merge")
	}

	// Merge
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{personName.ID},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	err := projector.Project(ctx, event, 3, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify name was transferred to survivor (and is no longer primary)
	survivorNames, _ := readStore.GetPersonNames(ctx, domain.MainBranchID, survivor.ID)
	if len(survivorNames) != 1 {
		t.Fatalf("Expected 1 name for survivor, got %d", len(survivorNames))
	}
	if survivorNames[0].IsPrimary != false {
		t.Error("Transferred name should not be primary")
	}
	if survivorNames[0].GivenName != "Jonathan" {
		t.Errorf("GivenName = %s, want Jonathan", survivorNames[0].GivenName)
	}
}

func TestProjector_PersonMerged_EventTransfer(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create persons
	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Create life event for merged person
	lifeEvent := domain.NewLifeEvent(merged.ID, domain.FactPersonBirth)
	gd := domain.ParseGenDate("1 JAN 1850")
	lifeEvent.Date = &gd
	lifeEvent.Place = "Springfield, IL"
	projector.Project(ctx, domain.NewLifeEventCreatedFromModel(lifeEvent), 2, domain.MainBranchID)

	// Verify event is for merged person
	events, _ := readStore.ListEventsForPerson(ctx, domain.MainBranchID, merged.ID)
	if len(events) != 1 {
		t.Fatalf("Expected 1 event for merged person, got %d", len(events))
	}

	// Merge
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{lifeEvent.ID},
		[]uuid.UUID{},
	)

	err := projector.Project(ctx, event, 3, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify event was transferred to survivor
	survivorEvents, _ := readStore.ListEventsForPerson(ctx, domain.MainBranchID, survivor.ID)
	if len(survivorEvents) != 1 {
		t.Fatalf("Expected 1 event for survivor, got %d", len(survivorEvents))
	}
	if survivorEvents[0].OwnerID != survivor.ID {
		t.Errorf("Event OwnerID = %v, want %v", survivorEvents[0].OwnerID, survivor.ID)
	}
}

func TestProjector_PersonMerged_KeepsOneRecordDetailMark(t *testing.T) {
	for _, tc := range []struct {
		name     string
		resolved map[string]any
		// The owners whose birth and death events keep the mark.
		wantBirth, wantDeath string
	}{
		{"birth and death stay the survivor's", map[string]any{}, "survivor", "survivor"},
		{"death date resolves to the merged person", map[string]any{"death_date": "1900"}, "survivor", "merged"},
		{"death place resolves to the merged person", map[string]any{"death_place": "Boston"}, "survivor", "merged"},
		{"birth date resolves to the merged person", map[string]any{"birth_date": "1800"}, "merged", "survivor"},
		{"birth place resolves to the merged person", map[string]any{"birth_place": "Salem"}, "merged", "survivor"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readStore := memory.NewReadModelStore()
			projector := repository.NewProjector(readStore, nil)
			ctx := context.Background()

			survivor := domain.NewPerson("John", "Doe")
			merged := domain.NewPerson("Johnny", "Doe")
			projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
			projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

			marked := func(owner uuid.UUID, factType domain.FactType) uuid.UUID {
				ev := domain.NewLifeEvent(owner, factType)
				ev.Cause = "Fever"
				created := domain.NewLifeEventCreatedFromModel(ev)
				created.HoldsRecordDetail = true
				if err := projector.Project(ctx, created, 2, domain.MainBranchID); err != nil {
					t.Fatalf("Project LifeEventCreated failed: %v", err)
				}
				return ev.ID
			}
			owners := map[string]uuid.UUID{"survivor": survivor.ID, "merged": merged.ID}
			ids := map[domain.FactType]map[string]uuid.UUID{}
			for _, factType := range []domain.FactType{domain.FactPersonBirth, domain.FactPersonDeath} {
				ids[factType] = map[string]uuid.UUID{}
				for name, owner := range owners {
					ids[factType][name] = marked(owner, factType)
				}
			}

			// Projected twice: a resumed merge re-runs a PersonMerged that an
			// earlier attempt projected in part or in full (#685), and then
			// finds the transferred events among the survivor's.
			event := domain.NewPersonMerged(survivor.ID, merged.ID, map[string]any{}, tc.resolved, nil, nil, nil,
				[]uuid.UUID{ids[domain.FactPersonBirth]["merged"], ids[domain.FactPersonDeath]["merged"]}, nil)
			for range 2 {
				if err := projector.Project(ctx, event, 3, domain.MainBranchID); err != nil {
					t.Fatalf("Project PersonMerged failed: %v", err)
				}
			}

			events, err := readStore.ListEventsForPerson(ctx, domain.MainBranchID, survivor.ID)
			if err != nil {
				t.Fatalf("ListEventsForPerson failed: %v", err)
			}
			if len(events) != 4 {
				t.Fatalf("got %d events for survivor, want 4", len(events))
			}
			want := map[uuid.UUID]bool{
				ids[domain.FactPersonBirth][tc.wantBirth]: true,
				ids[domain.FactPersonDeath][tc.wantDeath]: true,
			}
			for _, ev := range events {
				if ev.HoldsRecordDetail != want[ev.ID] {
					t.Errorf("%s event %s HoldsRecordDetail = %v, want %v", ev.FactType, ev.ID, ev.HoldsRecordDetail, want[ev.ID])
				}
			}
		})
	}
}

func TestProjector_PersonMerged_MediaTransfer(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create persons
	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Create media for merged person
	media := domain.NewMedia("Photo", "person", merged.ID)
	media.MimeType = "image/jpeg"
	media.FileData = []byte("fake data")
	projector.Project(ctx, domain.NewMediaCreated(media), 2, domain.MainBranchID)

	// Verify media is for merged person
	mediaList, _, _ := readStore.ListMediaForEntity(ctx, "person", merged.ID, repository.ListOptions{Limit: 100})
	if len(mediaList) != 1 {
		t.Fatalf("Expected 1 media for merged person, got %d", len(mediaList))
	}

	// Merge
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{media.ID},
	)

	err := projector.Project(ctx, event, 3, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify media was transferred to survivor
	survivorMedia, _, _ := readStore.ListMediaForEntity(ctx, "person", survivor.ID, repository.ListOptions{Limit: 100})
	if len(survivorMedia) != 1 {
		t.Fatalf("Expected 1 media for survivor, got %d", len(survivorMedia))
	}
	if survivorMedia[0].EntityID != survivor.ID {
		t.Errorf("Media EntityID = %v, want %v", survivorMedia[0].EntityID, survivor.ID)
	}
}

func TestProjector_PersonMerged_AttributeTransfer(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create persons
	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Create attribute for merged person
	attr := domain.NewAttribute(merged.ID, domain.FactPersonOccupation, "Blacksmith")
	projector.Project(ctx, domain.NewAttributeCreatedFromModel(attr), 2, domain.MainBranchID)

	// Verify attribute is for merged person
	attrs, _ := readStore.ListAttributesForPerson(ctx, domain.MainBranchID, merged.ID)
	if len(attrs) != 1 {
		t.Fatalf("Expected 1 attribute for merged person, got %d", len(attrs))
	}

	// Merge
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	err := projector.Project(ctx, event, 3, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify attribute was transferred to survivor
	survivorAttrs, _ := readStore.ListAttributesForPerson(ctx, domain.MainBranchID, survivor.ID)
	if len(survivorAttrs) != 1 {
		t.Fatalf("Expected 1 attribute for survivor, got %d", len(survivorAttrs))
	}
	if survivorAttrs[0].PersonID != survivor.ID {
		t.Errorf("Attribute PersonID = %v, want %v", survivorAttrs[0].PersonID, survivor.ID)
	}
	if survivorAttrs[0].Value != "Blacksmith" {
		t.Errorf("Attribute Value = %s, want 'Blacksmith'", survivorAttrs[0].Value)
	}
}

func TestProjector_PersonMerged_EvidenceAnalysisTransfer(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create persons
	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Create evidence analysis for merged person
	ea := &domain.EvidenceAnalysis{
		ID:             uuid.New(),
		FactType:       domain.FactPersonBirth,
		SubjectID:      merged.ID,
		CitationIDs:    []uuid.UUID{uuid.New()},
		Conclusion:     "Birth date confirmed",
		ResearchStatus: domain.ResearchStatusCertain,
		Notes:          "Based on birth certificate",
	}
	if err := projector.Project(ctx, domain.NewEvidenceAnalysisCreated(ea), 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project EvidenceAnalysisCreated failed: %v", err)
	}

	// Verify analysis is on merged person before merge
	mergedAnalyses, _ := readStore.GetAnalysesBySubject(ctx, domain.MainBranchID, merged.ID)
	if len(mergedAnalyses) != 1 {
		t.Fatalf("Expected 1 analysis for merged person, got %d", len(mergedAnalyses))
	}

	// Merge
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	if err := projector.Project(ctx, event, 3, domain.MainBranchID); err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify analysis was transferred to survivor
	survivorAnalyses, err := readStore.GetAnalysesBySubject(ctx, domain.MainBranchID, survivor.ID)
	if err != nil {
		t.Fatalf("GetAnalysesBySubject(survivor) failed: %v", err)
	}
	if len(survivorAnalyses) != 1 {
		t.Fatalf("Expected 1 analysis for survivor, got %d", len(survivorAnalyses))
	}
	if survivorAnalyses[0].SubjectID != survivor.ID {
		t.Errorf("Analysis SubjectID = %v, want %v", survivorAnalyses[0].SubjectID, survivor.ID)
	}
	if survivorAnalyses[0].ID != ea.ID {
		t.Errorf("Analysis ID = %v, want %v", survivorAnalyses[0].ID, ea.ID)
	}

	// Verify analysis no longer returned for merged person ID
	mergedAnalyses, err = readStore.GetAnalysesBySubject(ctx, domain.MainBranchID, merged.ID)
	if err != nil {
		t.Fatalf("GetAnalysesBySubject(merged) failed: %v", err)
	}
	if len(mergedAnalyses) != 0 {
		t.Errorf("Expected 0 analyses for merged person after merge, got %d", len(mergedAnalyses))
	}

	// Verify record read back directly has the new SubjectID
	rm, _ := readStore.GetEvidenceAnalysis(ctx, domain.MainBranchID, ea.ID)
	if rm == nil {
		t.Fatal("EvidenceAnalysis should still exist after merge")
	}
	if rm.SubjectID != survivor.ID {
		t.Errorf("Direct read SubjectID = %v, want %v", rm.SubjectID, survivor.ID)
	}
}

func TestProjector_PersonMerged_EvidenceConflictTransfer(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create persons
	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Create evidence conflict for merged person
	ec := &domain.EvidenceConflict{
		ID:          uuid.New(),
		FactType:    domain.FactPersonBirth,
		SubjectID:   merged.ID,
		AnalysisIDs: []uuid.UUID{uuid.New(), uuid.New()},
		Description: "Conflicting birth dates",
		Status:      domain.ConflictStatusOpen,
	}
	if err := projector.Project(ctx, domain.NewEvidenceConflictDetected(ec), 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project EvidenceConflictDetected failed: %v", err)
	}

	// Verify conflict is on merged person before merge
	mergedConflicts, _ := readStore.GetConflictsForSubject(ctx, domain.MainBranchID, merged.ID)
	if len(mergedConflicts) != 1 {
		t.Fatalf("Expected 1 conflict for merged person, got %d", len(mergedConflicts))
	}

	// Merge
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	if err := projector.Project(ctx, event, 3, domain.MainBranchID); err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify conflict was transferred to survivor
	survivorConflicts, err := readStore.GetConflictsForSubject(ctx, domain.MainBranchID, survivor.ID)
	if err != nil {
		t.Fatalf("GetConflictsForSubject(survivor) failed: %v", err)
	}
	if len(survivorConflicts) != 1 {
		t.Fatalf("Expected 1 conflict for survivor, got %d", len(survivorConflicts))
	}
	if survivorConflicts[0].SubjectID != survivor.ID {
		t.Errorf("Conflict SubjectID = %v, want %v", survivorConflicts[0].SubjectID, survivor.ID)
	}
	if survivorConflicts[0].ID != ec.ID {
		t.Errorf("Conflict ID = %v, want %v", survivorConflicts[0].ID, ec.ID)
	}

	// Verify conflict no longer returned for merged person ID
	mergedConflicts, err = readStore.GetConflictsForSubject(ctx, domain.MainBranchID, merged.ID)
	if err != nil {
		t.Fatalf("GetConflictsForSubject(merged) failed: %v", err)
	}
	if len(mergedConflicts) != 0 {
		t.Errorf("Expected 0 conflicts for merged person after merge, got %d", len(mergedConflicts))
	}

	// Verify record read back directly has the new SubjectID
	rm, _ := readStore.GetEvidenceConflict(ctx, domain.MainBranchID, ec.ID)
	if rm == nil {
		t.Fatal("EvidenceConflict should still exist after merge")
	}
	if rm.SubjectID != survivor.ID {
		t.Errorf("Direct read SubjectID = %v, want %v", rm.SubjectID, survivor.ID)
	}
}

func TestProjector_PersonMerged_ResearchLogTransfer(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create persons
	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Create research log for merged person
	rl := &domain.ResearchLog{
		ID:                uuid.New(),
		SubjectID:         merged.ID,
		SubjectType:       "person",
		Repository:        "National Archives",
		SearchDescription: "Census records",
		Outcome:           domain.ResearchOutcomeFound,
		Notes:             "Found in 1850 census",
		SearchDate:        time.Now().UTC(),
	}
	if err := projector.Project(ctx, domain.NewResearchLogCreated(rl), 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project ResearchLogCreated failed: %v", err)
	}

	// Verify log is on merged person before merge
	mergedLogs, _ := readStore.GetResearchLogsForSubject(ctx, domain.MainBranchID, merged.ID)
	if len(mergedLogs) != 1 {
		t.Fatalf("Expected 1 research log for merged person, got %d", len(mergedLogs))
	}

	// Merge
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	if err := projector.Project(ctx, event, 3, domain.MainBranchID); err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify research log was transferred to survivor
	survivorLogs, err := readStore.GetResearchLogsForSubject(ctx, domain.MainBranchID, survivor.ID)
	if err != nil {
		t.Fatalf("GetResearchLogsForSubject(survivor) failed: %v", err)
	}
	if len(survivorLogs) != 1 {
		t.Fatalf("Expected 1 research log for survivor, got %d", len(survivorLogs))
	}
	if survivorLogs[0].SubjectID != survivor.ID {
		t.Errorf("ResearchLog SubjectID = %v, want %v", survivorLogs[0].SubjectID, survivor.ID)
	}
	if survivorLogs[0].ID != rl.ID {
		t.Errorf("ResearchLog ID = %v, want %v", survivorLogs[0].ID, rl.ID)
	}

	// Verify log no longer returned for merged person ID
	mergedLogs, err = readStore.GetResearchLogsForSubject(ctx, domain.MainBranchID, merged.ID)
	if err != nil {
		t.Fatalf("GetResearchLogsForSubject(merged) failed: %v", err)
	}
	if len(mergedLogs) != 0 {
		t.Errorf("Expected 0 research logs for merged person after merge, got %d", len(mergedLogs))
	}

	// Verify record read back directly has the new SubjectID
	rm, _ := readStore.GetResearchLog(ctx, domain.MainBranchID, rl.ID)
	if rm == nil {
		t.Fatal("ResearchLog should still exist after merge")
	}
	if rm.SubjectID != survivor.ID {
		t.Errorf("Direct read SubjectID = %v, want %v", rm.SubjectID, survivor.ID)
	}
}

func TestProjector_PersonMerged_ProofSummaryTransfer(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create persons
	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Create proof summary for merged person
	ps := &domain.ProofSummary{
		ID:             uuid.New(),
		FactType:       domain.FactPersonBirth,
		SubjectID:      merged.ID,
		Conclusion:     "Birth year is 1850",
		Argument:       "Multiple sources agree on this date",
		AnalysisIDs:    []uuid.UUID{uuid.New()},
		ResearchStatus: domain.ResearchStatusProbable,
	}
	if err := projector.Project(ctx, domain.NewProofSummaryCreated(ps), 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project ProofSummaryCreated failed: %v", err)
	}

	// Verify summary is on merged person before merge
	mergedSummaries, _ := readStore.GetProofSummariesBySubject(ctx, domain.MainBranchID, merged.ID)
	if len(mergedSummaries) != 1 {
		t.Fatalf("Expected 1 proof summary for merged person, got %d", len(mergedSummaries))
	}

	// Merge
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	if err := projector.Project(ctx, event, 3, domain.MainBranchID); err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify proof summary was transferred to survivor
	survivorSummaries, err := readStore.GetProofSummariesBySubject(ctx, domain.MainBranchID, survivor.ID)
	if err != nil {
		t.Fatalf("GetProofSummariesBySubject(survivor) failed: %v", err)
	}
	if len(survivorSummaries) != 1 {
		t.Fatalf("Expected 1 proof summary for survivor, got %d", len(survivorSummaries))
	}
	if survivorSummaries[0].SubjectID != survivor.ID {
		t.Errorf("ProofSummary SubjectID = %v, want %v", survivorSummaries[0].SubjectID, survivor.ID)
	}
	if survivorSummaries[0].ID != ps.ID {
		t.Errorf("ProofSummary ID = %v, want %v", survivorSummaries[0].ID, ps.ID)
	}

	// Verify summary no longer returned for merged person ID
	mergedSummaries, err = readStore.GetProofSummariesBySubject(ctx, domain.MainBranchID, merged.ID)
	if err != nil {
		t.Fatalf("GetProofSummariesBySubject(merged) failed: %v", err)
	}
	if len(mergedSummaries) != 0 {
		t.Errorf("Expected 0 proof summaries for merged person after merge, got %d", len(mergedSummaries))
	}

	// Verify record read back directly has the new SubjectID
	rm, _ := readStore.GetProofSummary(ctx, domain.MainBranchID, ps.ID)
	if rm == nil {
		t.Fatal("ProofSummary should still exist after merge")
	}
	if rm.SubjectID != survivor.ID {
		t.Errorf("Direct read SubjectID = %v, want %v", rm.SubjectID, survivor.ID)
	}
}

func TestProjector_PersonMerged_PedigreeEdgeTransfer(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create grandparents
	grandfather := domain.NewPerson("George", "Doe")
	grandfather.Gender = domain.GenderMale
	grandmother := domain.NewPerson("Martha", "Doe")
	grandmother.Gender = domain.GenderFemale

	projector.Project(ctx, domain.NewPersonCreated(grandfather), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(grandmother), 1, domain.MainBranchID)

	// Create family for grandparents
	grandparentFamily := domain.NewFamilyWithPartners(&grandfather.ID, &grandmother.ID)
	projector.Project(ctx, domain.NewFamilyCreated(grandparentFamily), 1, domain.MainBranchID)

	// Create survivor (has no parents)
	survivor := domain.NewPerson("John", "Doe")
	survivor.Gender = domain.GenderMale
	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)

	// Create merged person as child of grandparents
	merged := domain.NewPerson("Johnny", "Doe")
	merged.Gender = domain.GenderMale
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Link merged person to grandparent family
	fc := domain.NewFamilyChild(grandparentFamily.ID, merged.ID, domain.ChildBiological)
	projector.Project(ctx, domain.NewChildLinkedToFamily(fc), 2, domain.MainBranchID)

	// Verify merged person has pedigree edge
	mergedEdge, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, merged.ID)
	if mergedEdge == nil {
		t.Fatal("Merged person should have pedigree edge before merge")
	}

	// Verify survivor has no pedigree edge
	survivorEdge, _ := readStore.GetPedigreeEdge(ctx, domain.MainBranchID, survivor.ID)
	if survivorEdge != nil {
		t.Fatal("Survivor should not have pedigree edge before merge")
	}

	// Merge
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	err := projector.Project(ctx, event, 3, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify survivor now has pedigree edge with grandparents
	survivorEdge, _ = readStore.GetPedigreeEdge(ctx, domain.MainBranchID, survivor.ID)
	if survivorEdge == nil {
		t.Fatal("Survivor should have pedigree edge after merge")
	}
	if survivorEdge.FatherID == nil || *survivorEdge.FatherID != grandfather.ID {
		t.Error("Survivor's father should be grandfather")
	}
	if survivorEdge.MotherID == nil || *survivorEdge.MotherID != grandmother.ID {
		t.Error("Survivor's mother should be grandmother")
	}

	// Verify merged person's pedigree edge is removed
	mergedEdge, _ = readStore.GetPedigreeEdge(ctx, domain.MainBranchID, merged.ID)
	if mergedEdge != nil {
		t.Error("Merged person's pedigree edge should be removed")
	}
}

func TestProjector_PersonMerged_SurvivorNotFound(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create only merged person (survivor doesn't exist)
	merged := domain.NewPerson("Johnny", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Try to merge (survivor doesn't exist)
	event := domain.NewPersonMerged(
		uuid.New(), // non-existent survivor
		merged.ID,
		map[string]any{},
		map[string]any{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	// Should not error, just skip
	if err != nil {
		t.Fatalf("Project should not fail for non-existent survivor: %v", err)
	}

	// Merged person should still exist (merge didn't proceed)
	mergedRM, _ := readStore.GetPerson(ctx, domain.MainBranchID, merged.ID)
	if mergedRM == nil {
		t.Error("Merged person should still exist when survivor is not found")
	}
}

func TestProjector_PersonMerged_GenderUpdate(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create survivor without gender
	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")
	merged.Gender = domain.GenderMale

	projector.Project(ctx, domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID)

	// Merge with gender from merged
	event := domain.NewPersonMerged(
		survivor.ID,
		merged.ID,
		map[string]any{},
		map[string]any{"gender": "male"},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
		[]uuid.UUID{},
	)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project PersonMerged failed: %v", err)
	}

	// Verify gender was updated
	survivorRM, _ := readStore.GetPerson(ctx, domain.MainBranchID, survivor.ID)
	if survivorRM.Gender != domain.GenderMale {
		t.Errorf("Gender = %s, want male", survivorRM.Gender)
	}
}

// LDS Ordinance Projection Tests

func TestProjector_LDSOrdinanceCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person first (for individual ordinances)
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	// Create LDS ordinance
	ordinance := domain.NewLDSOrdinance(domain.LDSBaptism)
	ordinance.SetPersonID(person.ID)
	ordinance.SetDate("15 JAN 1880")
	ordinance.SetTemple("SL")
	ordinance.SetStatus("COMPLETED")
	ordinance.SetPlace("Salt Lake City, Utah")

	event := domain.NewLDSOrdinanceCreated(ordinance)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project LDSOrdinanceCreated failed: %v", err)
	}

	// Verify ordinance in read model
	rm, err := readStore.GetLDSOrdinance(ctx, ordinance.ID)
	if err != nil {
		t.Fatalf("GetLDSOrdinance failed: %v", err)
	}
	if rm == nil {
		t.Fatal("LDS ordinance not found in read model")
	}
	if rm.Type != domain.LDSBaptism {
		t.Errorf("Type = %s, want BAPL", rm.Type)
	}
	if rm.TypeLabel != "Baptism (LDS)" {
		t.Errorf("TypeLabel = %s, want 'Baptism (LDS)'", rm.TypeLabel)
	}
	if rm.PersonID == nil || *rm.PersonID != person.ID {
		t.Errorf("PersonID = %v, want %v", rm.PersonID, person.ID)
	}
	if rm.PersonName != "John Doe" {
		t.Errorf("PersonName = %s, want 'John Doe'", rm.PersonName)
	}
	if rm.Temple != "SL" {
		t.Errorf("Temple = %s, want 'SL'", rm.Temple)
	}
	if rm.Status != "COMPLETED" {
		t.Errorf("Status = %s, want 'COMPLETED'", rm.Status)
	}
	if rm.Place != "Salt Lake City, Utah" {
		t.Errorf("Place = %s, want 'Salt Lake City, Utah'", rm.Place)
	}
	if rm.DateRaw != "15 JAN 1880" {
		t.Errorf("DateRaw = %s, want '15 JAN 1880'", rm.DateRaw)
	}
	if rm.Version != 1 {
		t.Errorf("Version = %d, want 1", rm.Version)
	}
}

func TestProjector_LDSOrdinanceCreated_SpouseSealing(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a family (for spouse sealing)
	partner1 := domain.NewPerson("John", "Doe")
	partner2 := domain.NewPerson("Jane", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(partner1), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(partner2), 1, domain.MainBranchID)

	family := domain.NewFamilyWithPartners(&partner1.ID, &partner2.ID)
	projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID)

	// Create spouse sealing ordinance
	ordinance := domain.NewLDSOrdinance(domain.LDSSealingSpouse)
	ordinance.SetFamilyID(family.ID)
	ordinance.SetDate("20 MAR 1882")
	ordinance.SetTemple("LOGAN")

	event := domain.NewLDSOrdinanceCreated(ordinance)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project LDSOrdinanceCreated for spouse sealing failed: %v", err)
	}

	// Verify ordinance in read model
	rm, err := readStore.GetLDSOrdinance(ctx, ordinance.ID)
	if err != nil {
		t.Fatalf("GetLDSOrdinance failed: %v", err)
	}
	if rm == nil {
		t.Fatal("LDS ordinance not found in read model")
	}
	if rm.Type != domain.LDSSealingSpouse {
		t.Errorf("Type = %s, want SLGS", rm.Type)
	}
	if rm.TypeLabel != "Sealing to Spouse" {
		t.Errorf("TypeLabel = %s, want 'Sealing to Spouse'", rm.TypeLabel)
	}
	if rm.FamilyID == nil || *rm.FamilyID != family.ID {
		t.Errorf("FamilyID = %v, want %v", rm.FamilyID, family.ID)
	}
	if rm.PersonID != nil {
		t.Errorf("PersonID should be nil for spouse sealing, got %v", rm.PersonID)
	}
}

func TestProjector_LDSOrdinanceUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person and ordinance first
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	ordinance := domain.NewLDSOrdinance(domain.LDSEndowment)
	ordinance.SetPersonID(person.ID)
	ordinance.SetDate("1 JAN 1885")
	createEvent := domain.NewLDSOrdinanceCreated(ordinance)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Update ordinance - test all fields
	tests := []struct {
		name     string
		changes  map[string]any
		validate func(t *testing.T, rm *repository.LDSOrdinanceReadModel)
	}{
		{
			name: "update date",
			changes: map[string]any{
				"date": "15 FEB 1885",
			},
			validate: func(t *testing.T, rm *repository.LDSOrdinanceReadModel) {
				if rm.DateRaw != "15 FEB 1885" {
					t.Errorf("DateRaw = %s, want '15 FEB 1885'", rm.DateRaw)
				}
			},
		},
		{
			name: "update temple and status",
			changes: map[string]any{
				"temple": "MANTI",
				"status": "COMPLETED",
			},
			validate: func(t *testing.T, rm *repository.LDSOrdinanceReadModel) {
				if rm.Temple != "MANTI" {
					t.Errorf("Temple = %s, want 'MANTI'", rm.Temple)
				}
				if rm.Status != "COMPLETED" {
					t.Errorf("Status = %s, want 'COMPLETED'", rm.Status)
				}
			},
		},
		{
			name: "update place",
			changes: map[string]any{
				"place": "Manti, Utah",
			},
			validate: func(t *testing.T, rm *repository.LDSOrdinanceReadModel) {
				if rm.Place != "Manti, Utah" {
					t.Errorf("Place = %s, want 'Manti, Utah'", rm.Place)
				}
			},
		},
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updateEvent := domain.NewLDSOrdinanceUpdated(ordinance.ID, tt.changes)
			err := projector.Project(ctx, updateEvent, int64(i+2), domain.MainBranchID)
			if err != nil {
				t.Fatalf("Project update failed: %v", err)
			}

			rm, err := readStore.GetLDSOrdinance(ctx, ordinance.ID)
			if err != nil {
				t.Fatalf("GetLDSOrdinance failed: %v", err)
			}
			tt.validate(t, rm)
		})
	}
}

func TestProjector_LDSOrdinanceUpdated_StatusChangeClearsStatusDate(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	ordinance := domain.NewLDSOrdinance(domain.LDSBaptism)
	ordinance.SetPersonID(person.ID)
	ordinance.Status = "BIC"
	ordinance.StatusDate = "1 JAN 1950"
	ordinance.StatusTime = "10:00"
	if err := projector.Project(ctx, domain.NewLDSOrdinanceCreated(ordinance), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	get := func() *repository.LDSOrdinanceReadModel {
		t.Helper()
		rm, err := readStore.GetLDSOrdinance(ctx, ordinance.ID)
		if err != nil {
			t.Fatalf("GetLDSOrdinance failed: %v", err)
		}
		return rm
	}

	// An edit that leaves the status alone keeps its date.
	if err := projector.Project(ctx, domain.NewLDSOrdinanceUpdated(ordinance.ID, map[string]any{"temple": "SLAKE", "status": "BIC"}), 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project update failed: %v", err)
	}
	if rm := get(); rm.StatusDate != "1 JAN 1950" || rm.StatusTime != "10:00" {
		t.Errorf("StatusDate, StatusTime after unchanged status = %q, %q; want %q, %q", rm.StatusDate, rm.StatusTime, "1 JAN 1950", "10:00")
	}

	// A new status drops the date that belonged to the old one.
	if err := projector.Project(ctx, domain.NewLDSOrdinanceUpdated(ordinance.ID, map[string]any{"status": "COMPLETED"}), 3, domain.MainBranchID); err != nil {
		t.Fatalf("Project update failed: %v", err)
	}
	rm := get()
	if rm.Status != "COMPLETED" || rm.StatusDate != "" || rm.StatusTime != "" {
		t.Errorf("Status, StatusDate, StatusTime = %q, %q, %q; want %q, \"\", \"\"", rm.Status, rm.StatusDate, rm.StatusTime, "COMPLETED")
	}
}

func TestProjector_LDSOrdinanceUpdated_PlaceChangeClearsCoordinates(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	lat, long := "N40.7608", "W111.8910"
	ordinance := domain.NewLDSOrdinance(domain.LDSBaptism)
	ordinance.SetPersonID(person.ID)
	ordinance.Place = "Salt Lake City, Utah"
	ordinance.PlaceLat, ordinance.PlaceLong = &lat, &long
	if err := projector.Project(ctx, domain.NewLDSOrdinanceCreated(ordinance), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	get := func() *repository.LDSOrdinanceReadModel {
		t.Helper()
		rm, err := readStore.GetLDSOrdinance(ctx, ordinance.ID)
		if err != nil {
			t.Fatalf("GetLDSOrdinance failed: %v", err)
		}
		return rm
	}
	if rm := get(); rm.PlaceLat == nil || *rm.PlaceLat != lat || rm.PlaceLong == nil || *rm.PlaceLong != long {
		t.Fatalf("created coordinates = %v, %v; want %s, %s", rm.PlaceLat, rm.PlaceLong, lat, long)
	}

	// An edit that leaves the place alone keeps its coordinates.
	if err := projector.Project(ctx, domain.NewLDSOrdinanceUpdated(ordinance.ID, map[string]any{"temple": "SLAKE", "place": "Salt Lake City, Utah"}), 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project update failed: %v", err)
	}
	if rm := get(); rm.PlaceLat == nil || rm.PlaceLong == nil {
		t.Errorf("coordinates after unchanged place = %v, %v; want kept", rm.PlaceLat, rm.PlaceLong)
	}

	// A new place drops the coordinates that located the old one.
	if err := projector.Project(ctx, domain.NewLDSOrdinanceUpdated(ordinance.ID, map[string]any{"place": "Provo, Utah"}), 3, domain.MainBranchID); err != nil {
		t.Fatalf("Project update failed: %v", err)
	}
	if rm := get(); rm.Place != "Provo, Utah" || rm.PlaceLat != nil || rm.PlaceLong != nil {
		t.Errorf("Place, PlaceLat, PlaceLong = %q, %v, %v; want %q, nil, nil", rm.Place, rm.PlaceLat, rm.PlaceLong, "Provo, Utah")
	}
}

func TestProjector_LDSOrdinanceUpdated_NonExistent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Try to update a non-existent ordinance (should not error, just skip)
	updateEvent := domain.NewLDSOrdinanceUpdated(uuid.New(), map[string]any{"temple": "SL"})
	err := projector.Project(ctx, updateEvent, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update should not fail for non-existent ordinance: %v", err)
	}
}

func TestProjector_LDSOrdinanceDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person and ordinance first
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	ordinance := domain.NewLDSOrdinance(domain.LDSConfirmation)
	ordinance.SetPersonID(person.ID)
	createEvent := domain.NewLDSOrdinanceCreated(ordinance)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Delete ordinance
	deleteEvent := domain.NewLDSOrdinanceDeleted(ordinance.ID, "test deletion")
	err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	// Verify deletion
	rm, _ := readStore.GetLDSOrdinance(ctx, ordinance.ID)
	if rm != nil {
		t.Error("LDS ordinance should be deleted")
	}
}

// Association Projection Tests

func TestProjector_AssociationCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create two persons first
	person := domain.NewPerson("John", "Doe")
	associate := domain.NewPerson("Jane", "Smith")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(associate), 1, domain.MainBranchID)

	// Create association
	association := domain.NewAssociation(person.ID, associate.ID, "godparent")
	association.Phrase = "Jane was the godmother"
	association.Notes = "Church record notes"

	event := domain.NewAssociationCreated(association)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project AssociationCreated failed: %v", err)
	}

	// Verify association in read model
	rm, err := readStore.GetAssociation(ctx, domain.MainBranchID, association.ID)
	if err != nil {
		t.Fatalf("GetAssociation failed: %v", err)
	}
	if rm == nil {
		t.Fatal("Association not found in read model")
	}
	if rm.PersonID != person.ID {
		t.Errorf("PersonID = %v, want %v", rm.PersonID, person.ID)
	}
	if rm.PersonName != "John Doe" {
		t.Errorf("PersonName = %s, want 'John Doe'", rm.PersonName)
	}
	if rm.AssociateID != associate.ID {
		t.Errorf("AssociateID = %v, want %v", rm.AssociateID, associate.ID)
	}
	if rm.AssociateName != "Jane Smith" {
		t.Errorf("AssociateName = %s, want 'Jane Smith'", rm.AssociateName)
	}
	if rm.Role != "godparent" {
		t.Errorf("Role = %s, want 'godparent'", rm.Role)
	}
	if rm.Phrase != "Jane was the godmother" {
		t.Errorf("Phrase = %s, want 'Jane was the godmother'", rm.Phrase)
	}
	if rm.Notes != "Church record notes" {
		t.Errorf("Notes = %s, want 'Church record notes'", rm.Notes)
	}
	if rm.Version != 1 {
		t.Errorf("Version = %d, want 1", rm.Version)
	}
}

func TestProjector_AssociationUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create persons and association first
	person := domain.NewPerson("John", "Doe")
	associate := domain.NewPerson("Jane", "Smith")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(associate), 1, domain.MainBranchID)

	association := domain.NewAssociation(person.ID, associate.ID, "witness")
	createEvent := domain.NewAssociationCreated(association)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Update association - test all fields
	tests := []struct {
		name     string
		changes  map[string]any
		validate func(t *testing.T, rm *repository.AssociationReadModel)
	}{
		{
			name: "update role",
			changes: map[string]any{
				"role": "godfather",
			},
			validate: func(t *testing.T, rm *repository.AssociationReadModel) {
				if rm.Role != "godfather" {
					t.Errorf("Role = %s, want 'godfather'", rm.Role)
				}
			},
		},
		{
			name: "update phrase and notes",
			changes: map[string]any{
				"phrase": "Served as godfather at baptism",
				"notes":  "From parish records",
			},
			validate: func(t *testing.T, rm *repository.AssociationReadModel) {
				if rm.Phrase != "Served as godfather at baptism" {
					t.Errorf("Phrase = %s, want 'Served as godfather at baptism'", rm.Phrase)
				}
				if rm.Notes != "From parish records" {
					t.Errorf("Notes = %s, want 'From parish records'", rm.Notes)
				}
			},
		},
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updateEvent := domain.NewAssociationUpdated(association.ID, tt.changes)
			err := projector.Project(ctx, updateEvent, int64(i+2), domain.MainBranchID)
			if err != nil {
				t.Fatalf("Project update failed: %v", err)
			}

			rm, err := readStore.GetAssociation(ctx, domain.MainBranchID, association.ID)
			if err != nil {
				t.Fatalf("GetAssociation failed: %v", err)
			}
			tt.validate(t, rm)
		})
	}
}

// TestProjector_AssociationUpdated_NoteIDsShapes pins the note_ids change in
// every shape it reaches the projector in: []uuid.UUID from a command, []any of
// strings once decoded from the event store (a rebuild or a branch merge
// replay), null to clear, and a malformed list that must be skipped whole.
func TestProjector_AssociationUpdated_NoteIDsShapes(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	association := domain.NewAssociation(uuid.New(), uuid.New(), "witness")
	if err := projector.Project(ctx, domain.NewAssociationCreated(association), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}
	noteA, noteB := uuid.New(), uuid.New()

	steps := []struct {
		name  string
		value any
		want  []uuid.UUID
	}{
		{"typed slice", []uuid.UUID{noteA}, []uuid.UUID{noteA}},
		{"decoded strings", []any{noteA.String(), noteB.String()}, []uuid.UUID{noteA, noteB}},
		{"malformed entry is skipped", []any{noteA.String(), 42}, []uuid.UUID{noteA, noteB}},
		{"unparseable id is skipped", []any{"not-a-uuid"}, []uuid.UUID{noteA, noteB}},
		{"unexpected type is skipped", "nope", []uuid.UUID{noteA, noteB}},
		{"null clears", nil, nil},
	}
	for i, step := range steps {
		update := domain.NewAssociationUpdated(association.ID, map[string]any{"note_ids": step.value})
		if err := projector.Project(ctx, update, int64(i+2), domain.MainBranchID); err != nil {
			t.Fatalf("%s: Project update failed: %v", step.name, err)
		}
		rm, err := readStore.GetAssociation(ctx, domain.MainBranchID, association.ID)
		if err != nil || rm == nil {
			t.Fatalf("%s: GetAssociation = %+v (err=%v)", step.name, rm, err)
		}
		if len(rm.NoteIDs) != len(step.want) {
			t.Fatalf("%s: NoteIDs = %v, want %v", step.name, rm.NoteIDs, step.want)
		}
		for j := range step.want {
			if rm.NoteIDs[j] != step.want[j] {
				t.Errorf("%s: NoteIDs = %v, want %v", step.name, rm.NoteIDs, step.want)
			}
		}
	}
}

func TestProjector_AssociationUpdated_NonExistent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Try to update a non-existent association (should not error, just skip)
	updateEvent := domain.NewAssociationUpdated(uuid.New(), map[string]any{"role": "witness"})
	err := projector.Project(ctx, updateEvent, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project update should not fail for non-existent association: %v", err)
	}
}

func TestProjector_AssociationDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create persons and association first
	person := domain.NewPerson("John", "Doe")
	associate := domain.NewPerson("Jane", "Smith")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)
	projector.Project(ctx, domain.NewPersonCreated(associate), 1, domain.MainBranchID)

	association := domain.NewAssociation(person.ID, associate.ID, "witness")
	createEvent := domain.NewAssociationCreated(association)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// Delete association
	deleteEvent := domain.NewAssociationDeleted(association.ID, "test deletion")
	err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	// Verify deletion
	rm, _ := readStore.GetAssociation(ctx, domain.MainBranchID, association.ID)
	if rm != nil {
		t.Error("Association should be deleted")
	}
}

// Name Projection Tests

func TestProjector_NameAdded(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person first
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	// Add an alternate name
	name := domain.NewPersonName(person.ID, "Johnny", "Doe")
	name.NameType = domain.NameTypeAKA
	name.Nickname = "Johnny Boy"
	name.IsPrimary = false

	event := domain.NewNameAdded(name)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project NameAdded failed: %v", err)
	}

	// Verify name in read model
	rm, err := readStore.GetPersonName(ctx, domain.MainBranchID, name.ID)
	if err != nil {
		t.Fatalf("GetPersonName failed: %v", err)
	}
	if rm == nil {
		t.Fatal("Name not found in read model")
	}
	if rm.PersonID != person.ID {
		t.Errorf("PersonID = %v, want %v", rm.PersonID, person.ID)
	}
	if rm.GivenName != "Johnny" {
		t.Errorf("GivenName = %s, want 'Johnny'", rm.GivenName)
	}
	if rm.Surname != "Doe" {
		t.Errorf("Surname = %s, want 'Doe'", rm.Surname)
	}
	if rm.NameType != domain.NameTypeAKA {
		t.Errorf("NameType = %s, want 'nickname'", rm.NameType)
	}
	if rm.Nickname != "Johnny Boy" {
		t.Errorf("Nickname = %s, want 'Johnny Boy'", rm.Nickname)
	}
	if rm.IsPrimary {
		t.Error("IsPrimary should be false")
	}
}

func TestProjector_NameAdded_WithPrefixes(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person first
	person := domain.NewPerson("Ludwig", "Beethoven")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	// Add a formal name with prefixes
	name := domain.NewPersonName(person.ID, "Ludwig", "Beethoven")
	name.NamePrefix = "Dr."
	name.NameSuffix = "Jr."
	name.SurnamePrefix = "van"
	name.NameType = domain.NameTypeBirth
	name.IsPrimary = true

	event := domain.NewNameAdded(name)

	err := projector.Project(ctx, event, 2, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project NameAdded failed: %v", err)
	}

	// Verify name in read model
	rm, err := readStore.GetPersonName(ctx, domain.MainBranchID, name.ID)
	if err != nil {
		t.Fatalf("GetPersonName failed: %v", err)
	}
	if rm == nil {
		t.Fatal("Name not found in read model")
	}
	if rm.NamePrefix != "Dr." {
		t.Errorf("NamePrefix = %s, want 'Dr.'", rm.NamePrefix)
	}
	if rm.NameSuffix != "Jr." {
		t.Errorf("NameSuffix = %s, want 'Jr.'", rm.NameSuffix)
	}
	if rm.SurnamePrefix != "van" {
		t.Errorf("SurnamePrefix = %s, want 'van'", rm.SurnamePrefix)
	}
	// Full name should include prefix components
	if rm.FullName != "Dr. Ludwig van Beethoven Jr." {
		t.Errorf("FullName = %s, want 'Dr. Ludwig van Beethoven Jr.'", rm.FullName)
	}
}

func TestProjector_NameUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person and add a name first
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	name := domain.NewPersonName(person.ID, "John", "Doe")
	name.IsPrimary = true
	addEvent := domain.NewNameAdded(name)
	if err := projector.Project(ctx, addEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project add failed: %v", err)
	}

	// Update the name
	name.GivenName = "Jonathan"
	name.Surname = "Doe-Smith"
	name.NameType = domain.NameTypeMarried

	updateEvent := domain.NewNameUpdated(name)
	err := projector.Project(ctx, updateEvent, 3, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project NameUpdated failed: %v", err)
	}

	// Verify updated name
	rm, err := readStore.GetPersonName(ctx, domain.MainBranchID, name.ID)
	if err != nil {
		t.Fatalf("GetPersonName failed: %v", err)
	}
	if rm.GivenName != "Jonathan" {
		t.Errorf("GivenName = %s, want 'Jonathan'", rm.GivenName)
	}
	if rm.Surname != "Doe-Smith" {
		t.Errorf("Surname = %s, want 'Doe-Smith'", rm.Surname)
	}
	if rm.NameType != domain.NameTypeMarried {
		t.Errorf("NameType = %s, want 'married'", rm.NameType)
	}
	if rm.FullName != "Jonathan Doe-Smith" {
		t.Errorf("FullName = %s, want 'Jonathan Doe-Smith'", rm.FullName)
	}
}

func TestProjector_NameRemoved(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Create a person and add a name first
	person := domain.NewPerson("John", "Doe")
	projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID)

	name := domain.NewPersonName(person.ID, "Johnny", "Doe")
	name.NameType = domain.NameTypeAKA
	addEvent := domain.NewNameAdded(name)
	if err := projector.Project(ctx, addEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project add failed: %v", err)
	}

	// Verify name exists
	rm, _ := readStore.GetPersonName(ctx, domain.MainBranchID, name.ID)
	if rm == nil {
		t.Fatal("Name should exist before removal")
	}

	// Remove the name
	removeEvent := domain.NewNameRemoved(person.ID, name.ID)
	err := projector.Project(ctx, removeEvent, 3, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project NameRemoved failed: %v", err)
	}

	// Verify deletion
	rm, _ = readStore.GetPersonName(ctx, domain.MainBranchID, name.ID)
	if rm != nil {
		t.Error("Name should be deleted")
	}
}

func TestProjector_EvidenceAnalysisCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	ea := &domain.EvidenceAnalysis{
		ID:             uuid.New(),
		FactType:       domain.FactPersonBirth,
		SubjectID:      uuid.New(),
		CitationIDs:    []uuid.UUID{uuid.New(), uuid.New()},
		Conclusion:     "Birth date confirmed",
		ResearchStatus: domain.ResearchStatusCertain,
		Notes:          "Based on birth certificate",
	}
	event := domain.NewEvidenceAnalysisCreated(ea)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project EvidenceAnalysisCreated failed: %v", err)
	}

	rm, err := readStore.GetEvidenceAnalysis(ctx, domain.MainBranchID, ea.ID)
	if err != nil {
		t.Fatalf("GetEvidenceAnalysis failed: %v", err)
	}
	if rm == nil {
		t.Fatal("EvidenceAnalysis not found in read model")
	}
	if rm.Conclusion != "Birth date confirmed" {
		t.Errorf("Conclusion = %s, want Birth date confirmed", rm.Conclusion)
	}
	if rm.ResearchStatus != domain.ResearchStatusCertain {
		t.Errorf("ResearchStatus = %s, want certain", rm.ResearchStatus)
	}
	if rm.CitationIDsJSON == "" {
		t.Error("CitationIDsJSON should not be empty")
	}
	if rm.Version != 1 {
		t.Errorf("Version = %d, want 1", rm.Version)
	}
}

func TestProjector_EvidenceAnalysisUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	ea := &domain.EvidenceAnalysis{
		ID:         uuid.New(),
		FactType:   domain.FactPersonBirth,
		SubjectID:  uuid.New(),
		Conclusion: "Initial conclusion",
	}
	createEvent := domain.NewEvidenceAnalysisCreated(ea)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	updateEvent := domain.NewEvidenceAnalysisUpdated(ea.ID, map[string]any{
		"conclusion": "Updated conclusion",
		"notes":      "New notes",
	})
	if err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	rm, err := readStore.GetEvidenceAnalysis(ctx, domain.MainBranchID, ea.ID)
	if err != nil {
		t.Fatalf("GetEvidenceAnalysis() failed: %v", err)
	}
	if rm.Conclusion != "Updated conclusion" {
		t.Errorf("Conclusion = %s, want Updated conclusion", rm.Conclusion)
	}
	if rm.Notes != "New notes" {
		t.Errorf("Notes = %s, want New notes", rm.Notes)
	}
	if rm.Version != 2 {
		t.Errorf("Version = %d, want 2", rm.Version)
	}
}

func TestProjector_EvidenceAnalysisDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	ea := &domain.EvidenceAnalysis{
		ID:         uuid.New(),
		FactType:   domain.FactPersonBirth,
		SubjectID:  uuid.New(),
		Conclusion: "Will be deleted",
	}
	createEvent := domain.NewEvidenceAnalysisCreated(ea)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	deleteEvent := domain.NewEvidenceAnalysisDeleted(ea.ID, "superseded")
	if err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	rm, err := readStore.GetEvidenceAnalysis(ctx, domain.MainBranchID, ea.ID)
	if err != nil {
		t.Fatalf("GetEvidenceAnalysis() failed: %v", err)
	}
	if rm != nil {
		t.Error("EvidenceAnalysis should be deleted")
	}
}

func TestProjector_EvidenceConflictDetected(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	ec := &domain.EvidenceConflict{
		ID:          uuid.New(),
		FactType:    domain.FactPersonBirth,
		SubjectID:   uuid.New(),
		AnalysisIDs: []uuid.UUID{uuid.New(), uuid.New()},
		Description: "Conflicting birth dates",
		Status:      domain.ConflictStatusOpen,
	}
	event := domain.NewEvidenceConflictDetected(ec)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project EvidenceConflictDetected failed: %v", err)
	}

	rm, err := readStore.GetEvidenceConflict(ctx, domain.MainBranchID, ec.ID)
	if err != nil {
		t.Fatalf("GetEvidenceConflict() failed: %v", err)
	}
	if rm == nil {
		t.Fatal("EvidenceConflict not found")
	}
	if rm.Description != "Conflicting birth dates" {
		t.Errorf("Description = %s, want Conflicting birth dates", rm.Description)
	}
	if rm.Status != domain.ConflictStatusOpen {
		t.Errorf("Status = %s, want open", rm.Status)
	}
}

func TestProjector_EvidenceConflictResolved(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	ec := &domain.EvidenceConflict{
		ID:          uuid.New(),
		FactType:    domain.FactPersonBirth,
		SubjectID:   uuid.New(),
		AnalysisIDs: []uuid.UUID{uuid.New(), uuid.New()},
		Description: "Conflicting dates",
		Status:      domain.ConflictStatusOpen,
	}
	createEvent := domain.NewEvidenceConflictDetected(ec)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	resolveEvent := domain.NewEvidenceConflictResolved(ec.ID, "Certificate is authoritative", domain.ConflictStatusResolved)
	if err := projector.Project(ctx, resolveEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project resolve failed: %v", err)
	}

	rm, err := readStore.GetEvidenceConflict(ctx, domain.MainBranchID, ec.ID)
	if err != nil {
		t.Fatalf("GetEvidenceConflict() failed: %v", err)
	}
	if rm.Status != domain.ConflictStatusResolved {
		t.Errorf("Status = %s, want resolved", rm.Status)
	}
	if rm.Resolution != "Certificate is authoritative" {
		t.Errorf("Resolution = %s, want Certificate is authoritative", rm.Resolution)
	}

	if err := projector.Project(ctx, domain.NewEvidenceConflictDeleted(ec.ID, "Merge reverted"), 3, domain.MainBranchID); err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}
	if rm, err := readStore.GetEvidenceConflict(ctx, domain.MainBranchID, ec.ID); err != nil || rm != nil {
		t.Errorf("after the delete the conflict = %+v, %v", rm, err)
	}
}

func TestProjector_ResearchLogCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	rl := &domain.ResearchLog{
		ID:                uuid.New(),
		SubjectID:         uuid.New(),
		SubjectType:       "person",
		Repository:        "National Archives",
		SearchDescription: "Census records",
		Outcome:           domain.ResearchOutcomeFound,
		Notes:             "Found in 1850 census",
		SearchDate:        time.Now().UTC(),
	}
	event := domain.NewResearchLogCreated(rl)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project ResearchLogCreated failed: %v", err)
	}

	rm, err := readStore.GetResearchLog(ctx, domain.MainBranchID, rl.ID)
	if err != nil {
		t.Fatalf("GetResearchLog() failed: %v", err)
	}
	if rm == nil {
		t.Fatal("ResearchLog not found")
	}
	if rm.Repository != "National Archives" {
		t.Errorf("Repository = %s, want National Archives", rm.Repository)
	}
	if rm.Outcome != domain.ResearchOutcomeFound {
		t.Errorf("Outcome = %s, want found", rm.Outcome)
	}
}

func TestProjector_ResearchLogUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	rl := &domain.ResearchLog{
		ID:                uuid.New(),
		SubjectID:         uuid.New(),
		SubjectType:       "person",
		Repository:        "National Archives",
		SearchDescription: "Census records",
		Outcome:           domain.ResearchOutcomeFound,
		SearchDate:        time.Now().UTC(),
	}
	createEvent := domain.NewResearchLogCreated(rl)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	updateEvent := domain.NewResearchLogUpdated(rl.ID, map[string]any{
		"notes":   "Updated notes",
		"outcome": "not_found",
	})
	if err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	rm, err := readStore.GetResearchLog(ctx, domain.MainBranchID, rl.ID)
	if err != nil {
		t.Fatalf("GetResearchLog() failed: %v", err)
	}
	if rm.Notes != "Updated notes" {
		t.Errorf("Notes = %s, want Updated notes", rm.Notes)
	}
	if rm.Outcome != domain.ResearchOutcomeNotFound {
		t.Errorf("Outcome = %s, want not_found", rm.Outcome)
	}
}

func TestProjector_ResearchLogDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	rl := &domain.ResearchLog{
		ID:                uuid.New(),
		SubjectID:         uuid.New(),
		SubjectType:       "person",
		Repository:        "National Archives",
		SearchDescription: "Census records",
		Outcome:           domain.ResearchOutcomeFound,
		SearchDate:        time.Now().UTC(),
	}
	createEvent := domain.NewResearchLogCreated(rl)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	deleteEvent := domain.NewResearchLogDeleted(rl.ID, "duplicate")
	if err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	rm, err := readStore.GetResearchLog(ctx, domain.MainBranchID, rl.ID)
	if err != nil {
		t.Fatalf("GetResearchLog() failed: %v", err)
	}
	if rm != nil {
		t.Error("ResearchLog should be deleted")
	}
}

func TestProjector_ProofSummaryCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	ps := &domain.ProofSummary{
		ID:             uuid.New(),
		FactType:       domain.FactPersonBirth,
		SubjectID:      uuid.New(),
		Conclusion:     "Birth year is 1850",
		Argument:       "Multiple sources agree on this date",
		AnalysisIDs:    []uuid.UUID{uuid.New()},
		ResearchStatus: domain.ResearchStatusProbable,
	}
	event := domain.NewProofSummaryCreated(ps)

	err := projector.Project(ctx, event, 1, domain.MainBranchID)
	if err != nil {
		t.Fatalf("Project ProofSummaryCreated failed: %v", err)
	}

	rm, err := readStore.GetProofSummary(ctx, domain.MainBranchID, ps.ID)
	if err != nil {
		t.Fatalf("GetProofSummary() failed: %v", err)
	}
	if rm == nil {
		t.Fatal("ProofSummary not found")
	}
	if rm.Conclusion != "Birth year is 1850" {
		t.Errorf("Conclusion = %s, want Birth year is 1850", rm.Conclusion)
	}
	if rm.Argument != "Multiple sources agree on this date" {
		t.Errorf("Argument = %s, want Multiple sources agree on this date", rm.Argument)
	}
	if rm.ResearchStatus != domain.ResearchStatusProbable {
		t.Errorf("ResearchStatus = %s, want probable", rm.ResearchStatus)
	}
}

func TestProjector_ProofSummaryUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	ps := &domain.ProofSummary{
		ID:         uuid.New(),
		FactType:   domain.FactPersonBirth,
		SubjectID:  uuid.New(),
		Conclusion: "Initial conclusion",
		Argument:   "Initial argument",
	}
	createEvent := domain.NewProofSummaryCreated(ps)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	updateEvent := domain.NewProofSummaryUpdated(ps.ID, map[string]any{
		"conclusion": "Revised conclusion",
		"argument":   "Stronger argument",
	})
	if err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	rm, err := readStore.GetProofSummary(ctx, domain.MainBranchID, ps.ID)
	if err != nil {
		t.Fatalf("GetProofSummary() failed: %v", err)
	}
	if rm.Conclusion != "Revised conclusion" {
		t.Errorf("Conclusion = %s, want Revised conclusion", rm.Conclusion)
	}
	if rm.Argument != "Stronger argument" {
		t.Errorf("Argument = %s, want Stronger argument", rm.Argument)
	}
	if rm.Version != 2 {
		t.Errorf("Version = %d, want 2", rm.Version)
	}
}

func TestProjector_ProofSummaryDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	ps := &domain.ProofSummary{
		ID:         uuid.New(),
		FactType:   domain.FactPersonBirth,
		SubjectID:  uuid.New(),
		Conclusion: "Will be deleted",
		Argument:   "Obsolete argument",
	}
	createEvent := domain.NewProofSummaryCreated(ps)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	deleteEvent := domain.NewProofSummaryDeleted(ps.ID, "obsolete")
	if err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	rm, err := readStore.GetProofSummary(ctx, domain.MainBranchID, ps.ID)
	if err != nil {
		t.Fatalf("GetProofSummary() failed: %v", err)
	}
	if rm != nil {
		t.Error("ProofSummary should be deleted")
	}
}

func TestProjector_RepositoryCreated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	repo := domain.NewRepository("National Archives")
	repo.StreetAddress = "700 Pennsylvania Ave NW"
	repo.City = "Washington"
	repo.State = "DC"
	repo.PostalCode = "20408"
	repo.Country = "USA"
	repo.Phone = "+1-866-272-6272"
	repo.Email = "archives@example.gov"
	repo.Website = "https://www.archives.gov"
	repo.Notes = "Primary federal records repository"
	repo.GedcomXref = "@R1@"

	createEvent := domain.NewRepositoryCreated(repo)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	rm, err := readStore.GetRepository(ctx, repo.ID)
	if err != nil {
		t.Fatalf("GetRepository() failed: %v", err)
	}
	if rm == nil {
		t.Fatal("Repository should exist after create")
	}
	if rm.Name != "National Archives" {
		t.Errorf("Name = %s, want National Archives", rm.Name)
	}
	if rm.Notes != "Primary federal records repository" {
		t.Errorf("Notes = %s, want Primary federal records repository", rm.Notes)
	}
	if rm.GedcomXref != "@R1@" {
		t.Errorf("GedcomXref = %s, want @R1@", rm.GedcomXref)
	}
	if rm.Version != 1 {
		t.Errorf("Version = %d, want 1", rm.Version)
	}
	if rm.Address == nil {
		t.Fatal("Address should be populated from flat fields")
	}
	if rm.Address.City != "Washington" {
		t.Errorf("Address.City = %s, want Washington", rm.Address.City)
	}
	if rm.Address.Phone != "+1-866-272-6272" {
		t.Errorf("Address.Phone = %s, want +1-866-272-6272", rm.Address.Phone)
	}
}

func TestProjector_RepositoryUpdated(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	repo := domain.NewRepository("Old Name")
	createEvent := domain.NewRepositoryCreated(repo)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	newAddr := &domain.Address{City: "Boston", State: "MA"}
	updateEvent := domain.NewRepositoryUpdated(repo.ID, map[string]any{
		"name":        "New Name",
		"address":     newAddr,
		"notes":       "Updated notes",
		"gedcom_xref": "@R9@",
	})
	if err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	rm, err := readStore.GetRepository(ctx, repo.ID)
	if err != nil {
		t.Fatalf("GetRepository() failed: %v", err)
	}
	if rm == nil {
		t.Fatal("Repository should exist after update")
	}
	if rm.Name != "New Name" {
		t.Errorf("Name = %s, want New Name", rm.Name)
	}
	if rm.Notes != "Updated notes" {
		t.Errorf("Notes = %s, want Updated notes", rm.Notes)
	}
	if rm.GedcomXref != "@R9@" {
		t.Errorf("GedcomXref = %s, want @R9@", rm.GedcomXref)
	}
	if rm.Address == nil || rm.Address.City != "Boston" {
		t.Errorf("Address not updated: %+v", rm.Address)
	}
	if rm.Version != 2 {
		t.Errorf("Version = %d, want 2", rm.Version)
	}
}

// TestProjector_RepositoryUpdated_ReplayAddress simulates reprojection from the
// event store, where Changes is decoded from JSON and "address" arrives as
// map[string]any rather than *domain.Address. The projection must still apply it.
func TestProjector_RepositoryUpdated_ReplayAddress(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	repo := domain.NewRepository("Old Name")
	if err := projector.Project(ctx, domain.NewRepositoryCreated(repo), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// As it would look after JSON round-trip through the event store.
	updateEvent := domain.NewRepositoryUpdated(repo.ID, map[string]any{
		"address": map[string]any{"city": "Boston", "state": "MA"},
	})
	if err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	rm, err := readStore.GetRepository(ctx, repo.ID)
	if err != nil {
		t.Fatalf("GetRepository() failed: %v", err)
	}
	if rm == nil || rm.Address == nil {
		t.Fatalf("Address dropped on replay: %+v", rm)
	}
	if rm.Address.City != "Boston" || rm.Address.State != "MA" {
		t.Errorf("Address = %+v, want City=Boston State=MA", rm.Address)
	}
}

func TestProjector_RepositoryUpdated_NonExistent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	// Updating a repository absent from the read model is a no-op (no error).
	updateEvent := domain.NewRepositoryUpdated(uuid.New(), map[string]any{"name": "Ghost"})
	if err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project update of missing repository should be a no-op, got: %v", err)
	}
}

func TestProjector_RepositoryDeleted(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	repo := domain.NewRepository("To Delete")
	createEvent := domain.NewRepositoryCreated(repo)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	deleteEvent := domain.NewRepositoryDeleted(repo.ID, "test")
	if err := projector.Project(ctx, deleteEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project delete failed: %v", err)
	}

	rm, err := readStore.GetRepository(ctx, repo.ID)
	if err != nil {
		t.Fatalf("GetRepository() failed: %v", err)
	}
	if rm != nil {
		t.Error("Repository should be deleted")
	}
}

func TestProjector_PersonUpdated_UnknownKeyIgnored(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	person := domain.NewPerson("John", "Doe")
	createEvent := domain.NewPersonCreated(person)
	if err := projector.Project(ctx, createEvent, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project create failed: %v", err)
	}

	// An unrecognized change key is logged and skipped; known keys still apply.
	changes := map[string]any{
		"given_name":  "Jane",
		"no_such_key": "value",
	}
	updateEvent := domain.NewPersonUpdated(person.ID, changes)
	if err := projector.Project(ctx, updateEvent, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project update failed: %v", err)
	}

	rm, _ := readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
	if rm.GivenName != "Jane" {
		t.Errorf("GivenName = %s, want Jane", rm.GivenName)
	}
}

// --- Branch-aware projection routing (ADR-005) ---

// TestProjector_BranchScopedSliceRows verifies that projecting slice events under
// a non-main branch id writes branch-scoped rows that are visible on that branch
// but invisible on main.
func TestProjector_BranchScopedSliceRows(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()
	branchID := domain.BranchID(uuid.New())

	// Project a Person on the branch only.
	person := domain.NewPerson("Branch", "Only")
	if err := projector.Project(ctx, domain.NewPersonCreated(person), 1, branchID); err != nil {
		t.Fatalf("Project person on branch failed: %v", err)
	}

	// Project a Family on the branch only.
	family := domain.NewFamily()
	if err := projector.Project(ctx, domain.NewFamilyCreated(family), 1, branchID); err != nil {
		t.Fatalf("Project family on branch failed: %v", err)
	}

	// Visible on the branch.
	if got, _ := readStore.GetPerson(ctx, branchID, person.ID); got == nil {
		t.Error("person not found on its branch")
	}
	if got, _ := readStore.GetFamily(ctx, branchID, family.ID); got == nil {
		t.Error("family not found on its branch")
	}

	// Invisible on main (branch-only rows do not leak to the mainline).
	if got, _ := readStore.GetPerson(ctx, domain.MainBranchID, person.ID); got != nil {
		t.Error("branch-only person leaked onto main")
	}
	if got, _ := readStore.GetFamily(ctx, domain.MainBranchID, family.ID); got != nil {
		t.Error("branch-only family leaked onto main")
	}
}

// TestProjector_BranchDeleteWritesTombstone verifies that a Deleted event on a
// non-main branch hides the main row on that branch (tombstone) without removing
// it from main.
func TestProjector_BranchDeleteWritesTombstone(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()
	branchID := domain.BranchID(uuid.New())

	// Create a person on main.
	person := domain.NewPerson("Main", "Person")
	if err := projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project person on main failed: %v", err)
	}

	// Delete it on the branch -> tombstone.
	if err := projector.Project(ctx, domain.NewPersonDeleted(person.ID, "merge test"), 2, branchID); err != nil {
		t.Fatalf("Project delete on branch failed: %v", err)
	}

	// Hidden on the branch.
	if got, _ := readStore.GetPerson(ctx, branchID, person.ID); got != nil {
		t.Error("tombstoned person still visible on branch")
	}
	// Still present on main.
	if got, _ := readStore.GetPerson(ctx, domain.MainBranchID, person.ID); got == nil {
		t.Error("branch delete removed the person from main")
	}
}

// TestProjector_BranchLifecycleRegistry verifies the three branch-lifecycle
// handlers drive the event-sourced branch registry (PR-004).
func TestProjector_BranchLifecycleRegistry(t *testing.T) {
	readStore := memory.NewReadModelStore()
	branchStore := memory.NewBranchStore()
	projector := repository.NewProjector(readStore, branchStore)
	ctx := context.Background()

	branch, err := domain.NewBranch("experiment", "a side line", 42)
	if err != nil {
		t.Fatalf("NewBranch failed: %v", err)
	}

	// BranchCreated -> Upsert into the registry as active.
	if err := projector.Project(ctx, domain.NewBranchCreated(branch), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project BranchCreated failed: %v", err)
	}
	got, err := branchStore.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("registry Get after create failed: %v", err)
	}
	if got.Name != "experiment" || got.BasePosition != 42 {
		t.Errorf("registry row = %+v, want name=experiment base=42", got)
	}
	if got.Status != domain.BranchStatusActive {
		t.Errorf("status = %s, want active", got.Status)
	}

	// BranchMerged -> status merged, with the merge record.
	merged := domain.NewBranchMerged(branch.ID, 42, 100, "sources reconciled", nil)
	if err := projector.Project(ctx, merged, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project BranchMerged failed: %v", err)
	}
	got, err = branchStore.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("registry Get after merge failed: %v", err)
	}
	if got.Status != domain.BranchStatusMerged {
		t.Errorf("status = %s, want merged", got.Status)
	}
	if got.MergedAt == nil || !got.MergedAt.Equal(merged.OccurredAt()) {
		t.Errorf("MergedAt = %v, want the event timestamp %v", got.MergedAt, merged.OccurredAt())
	}
	if got.MergeNote != "sources reconciled" {
		t.Errorf("MergeNote = %q, want %q", got.MergeNote, "sources reconciled")
	}

	// BranchMergeReverted -> when, and still merged.
	reverted := domain.NewBranchMergeReverted(branch.ID, merged.ID, "", nil, nil, nil, 1)
	if err := projector.Project(ctx, reverted, 3, domain.MainBranchID); err != nil {
		t.Fatalf("Project BranchMergeReverted failed: %v", err)
	}
	if got, _ = branchStore.Get(ctx, branch.ID); got.Status != domain.BranchStatusMerged || got.RevertedAt == nil || !got.RevertedAt.Equal(reverted.OccurredAt()) {
		t.Errorf("after the revert = %+v, want merged and reverted at %v", got, reverted.OccurredAt())
	}
	if err := repository.NewProjector(readStore, nil).Project(ctx, reverted, 3, domain.MainBranchID); err != nil {
		t.Errorf("without a registry BranchMergeReverted should no-op, got %v", err)
	}

	// BranchDeleted -> status archived.
	if err := projector.Project(ctx, domain.NewBranchMergeResumed(branch.ID, 1, nil, nil), 3, domain.MainBranchID); err != nil {
		t.Errorf("BranchMergeResumed should no-op, got %v", err)
	}
	if err := projector.Project(ctx, domain.NewBranchDeleted(branch.ID), 3, domain.MainBranchID); err != nil {
		t.Fatalf("Project BranchDeleted failed: %v", err)
	}
	if got, _ = branchStore.Get(ctx, branch.ID); got.Status != domain.BranchStatusArchived {
		t.Errorf("status = %s, want archived", got.Status)
	}
}

// TestProjector_BranchMergedPurgesOverlay verifies the merge projection writes
// the merge record and drops the branch's copy-on-write overlay rows, leaving
// main untouched — and that replaying the same event is a no-op (issue #55).
func TestProjector_BranchMergedPurgesOverlay(t *testing.T) {
	readStore := memory.NewReadModelStore()
	branchStore := memory.NewBranchStore()
	projector := repository.NewProjector(readStore, branchStore)
	ctx := context.Background()

	branch, err := domain.NewBranch("experiment", "", 0)
	if err != nil {
		t.Fatalf("NewBranch failed: %v", err)
	}
	branchID := domain.BranchID(branch.ID)
	if err := projector.Project(ctx, domain.NewBranchCreated(branch), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project BranchCreated failed: %v", err)
	}

	// One person on main, one only on the branch.
	mainPerson := domain.NewPerson("Main", "Person")
	if err := projector.Project(ctx, domain.NewPersonCreated(mainPerson), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project main person failed: %v", err)
	}
	branchPerson := domain.NewPerson("Branch", "Person")
	if err := projector.Project(ctx, domain.NewPersonCreated(branchPerson), 1, branchID); err != nil {
		t.Fatalf("Project branch person failed: %v", err)
	}
	if got, _ := readStore.GetPerson(ctx, branchID, branchPerson.ID); got == nil {
		t.Fatal("branch overlay row missing before the merge")
	}

	merged := domain.NewBranchMerged(branch.ID, 0, 2, "folded into main", nil)
	if err := projector.Project(ctx, merged, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project BranchMerged failed: %v", err)
	}

	assertMergedAndPurged := func(stage string) {
		t.Helper()
		got, err := branchStore.Get(ctx, branch.ID)
		if err != nil {
			t.Fatalf("%s: registry Get failed: %v", stage, err)
		}
		if got.Status != domain.BranchStatusMerged {
			t.Errorf("%s: status = %s, want merged", stage, got.Status)
		}
		if got.MergedAt == nil || !got.MergedAt.Equal(merged.OccurredAt()) {
			t.Errorf("%s: MergedAt = %v, want %v", stage, got.MergedAt, merged.OccurredAt())
		}
		if got.MergeNote != "folded into main" {
			t.Errorf("%s: MergeNote = %q, want %q", stage, got.MergeNote, "folded into main")
		}
		if row, _ := readStore.GetPerson(ctx, branchID, branchPerson.ID); row != nil {
			t.Errorf("%s: branch overlay row survived the merge", stage)
		}
		if row, _ := readStore.GetPerson(ctx, domain.MainBranchID, mainPerson.ID); row == nil {
			t.Errorf("%s: merge purged a mainline row", stage)
		}
	}

	assertMergedAndPurged("after merge")

	// Replay (projection rebuild) must reach the same state, not error.
	if err := projector.Project(ctx, merged, 2, domain.MainBranchID); err != nil {
		t.Fatalf("replaying BranchMerged failed: %v", err)
	}
	assertMergedAndPurged("after replay")
}

// TestProjector_BranchLifecycleNilStore verifies branch-lifecycle events no-op
// (rather than panic) when no branch registry store is wired.
func TestProjector_BranchLifecycleNilStore(t *testing.T) {
	projector := repository.NewProjector(memory.NewReadModelStore(), nil)
	ctx := context.Background()

	branch, _ := domain.NewBranch("x", "", 0)
	if err := projector.Project(ctx, domain.NewBranchCreated(branch), 1, domain.MainBranchID); err != nil {
		t.Errorf("BranchCreated with nil store should no-op, got %v", err)
	}
	if err := projector.Project(ctx, domain.NewBranchMerged(branch.ID, 0, 1, "", nil), 2, domain.MainBranchID); err != nil {
		t.Errorf("BranchMerged with nil store should no-op, got %v", err)
	}
	if err := projector.Project(ctx, domain.NewBranchDeleted(branch.ID), 3, domain.MainBranchID); err != nil {
		t.Errorf("BranchDeleted with nil store should no-op, got %v", err)
	}
}

// TestProjector_ChildLinkIsIdempotent: a child link or unlink sets the family's
// child count and version absolutely, so projecting the same event again — as
// concurrent merge-resume repairs can (#685) — does not drift the row, and an
// event projected late never lowers the version.
func TestProjector_ChildLinkIsIdempotent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	parent := domain.NewPerson("John", "Doe")
	first := domain.NewPerson("Jimmy", "Doe")
	second := domain.NewPerson("Jenny", "Doe")
	for _, person := range []*domain.Person{parent, first, second} {
		if err := projector.Project(ctx, domain.NewPersonCreated(person), 1, domain.MainBranchID); err != nil {
			t.Fatalf("Project person failed: %v", err)
		}
	}
	family := domain.NewFamilyWithPartners(&parent.ID, nil)
	if err := projector.Project(ctx, domain.NewFamilyCreated(family), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project family failed: %v", err)
	}

	assertRow := func(t *testing.T, wantCount int, wantVersion int64) {
		t.Helper()
		row, err := readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
		if err != nil || row == nil {
			t.Fatalf("GetFamily = %v (err %v)", row, err)
		}
		if row.ChildCount != wantCount || row.Version != wantVersion {
			t.Errorf("family row count/version = %d/%d, want %d/%d", row.ChildCount, row.Version, wantCount, wantVersion)
		}
	}

	linkFirst := domain.NewChildLinkedToFamily(domain.NewFamilyChild(family.ID, first.ID, domain.ChildBiological))
	linkSecond := domain.NewChildLinkedToFamily(domain.NewFamilyChild(family.ID, second.ID, domain.ChildBiological))
	unlinkFirst := domain.NewChildUnlinkedFromFamily(family.ID, first.ID)

	steps := []struct {
		name        string
		event       domain.Event
		version     int64
		wantCount   int
		wantVersion int64
	}{
		{"link", linkFirst, 2, 1, 2},
		{"same link again", linkFirst, 2, 1, 2},
		{"second link", linkSecond, 3, 2, 3},
		{"first link projected late", linkFirst, 2, 2, 3},
		{"unlink", unlinkFirst, 4, 1, 4},
		{"same unlink again", unlinkFirst, 4, 1, 4},
	}
	for _, step := range steps {
		if err := projector.Project(ctx, step.event, step.version, domain.MainBranchID); err != nil {
			t.Fatalf("%s: Project failed: %v", step.name, err)
		}
		t.Run(step.name, func(t *testing.T) { assertRow(t, step.wantCount, step.wantVersion) })
	}
}

// TestProjector_SnapshotLifecycleRegistry covers issue #624: the snapshot
// registry is written by the projection, and replaying is idempotent.
func TestProjector_SnapshotLifecycleRegistry(t *testing.T) {
	snapshotStore := memory.NewSnapshotStore(memory.NewEventStore())
	projector := repository.NewProjectorWithSnapshots(memory.NewReadModelStore(), nil, snapshotStore)
	ctx := context.Background()

	snapshot, err := domain.NewSnapshot("Pre-DNA results", "before the test", 42)
	if err != nil {
		t.Fatalf("NewSnapshot failed: %v", err)
	}
	created := domain.NewSnapshotCreated(snapshot)

	// SnapshotCreated -> Upsert into the registry.
	if err := projector.Project(ctx, created, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project SnapshotCreated failed: %v", err)
	}
	got, err := snapshotStore.Get(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("registry Get after create failed: %v", err)
	}
	if got.Name != "Pre-DNA results" || got.Description != "before the test" || got.Position != 42 {
		t.Errorf("registry row = %+v, want name/description/position from the event", got)
	}
	if !got.CreatedAt.Equal(created.OccurredAt()) {
		t.Errorf("CreatedAt = %s, want the event timestamp %s", got.CreatedAt, created.OccurredAt())
	}

	// Replaying SnapshotCreated must be a no-op, not a duplicate-key failure.
	if err := projector.Project(ctx, created, 1, domain.MainBranchID); err != nil {
		t.Fatalf("replaying SnapshotCreated failed: %v", err)
	}
	all, err := snapshotStore.List(ctx, domain.MainBranchID)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(all) != 1 {
		t.Errorf("registry holds %d snapshots after a replay, want 1", len(all))
	}

	// SnapshotDeleted -> row gone.
	deleted := domain.NewSnapshotDeleted(snapshot.ID, domain.MainBranchID)
	if err := projector.Project(ctx, deleted, 2, domain.MainBranchID); err != nil {
		t.Fatalf("Project SnapshotDeleted failed: %v", err)
	}
	if _, err := snapshotStore.Get(ctx, snapshot.ID); !errors.Is(err, repository.ErrSnapshotNotFound) {
		t.Errorf("Get after delete = %v, want ErrSnapshotNotFound", err)
	}

	// Replaying the delete against an already-missing row must also no-op, or a
	// projection rebuild would fail partway through.
	if err := projector.Project(ctx, deleted, 2, domain.MainBranchID); err != nil {
		t.Errorf("replaying SnapshotDeleted failed: %v", err)
	}
}

// TestProjector_SnapshotLifecycleNilStore mirrors the branch case: with no
// registry wired the handlers warn and no-op rather than panicking.
func TestProjector_SnapshotLifecycleNilStore(t *testing.T) {
	projector := repository.NewProjector(memory.NewReadModelStore(), nil)
	ctx := context.Background()

	snapshot, _ := domain.NewSnapshot("x", "", 0)
	if err := projector.Project(ctx, domain.NewSnapshotCreated(snapshot), 1, domain.MainBranchID); err != nil {
		t.Errorf("SnapshotCreated with nil store should no-op, got %v", err)
	}
	if err := projector.Project(ctx, domain.NewSnapshotDeleted(snapshot.ID, domain.MainBranchID), 2, domain.MainBranchID); err != nil {
		t.Errorf("SnapshotDeleted with nil store should no-op, got %v", err)
	}
}

func intPtr(v int) *int { return &v }

// TestSnapshotEvents_PreBranchPayloadDecodesAsMainline: SnapshotCreated and
// SnapshotDeleted written before issue #839 carry no branch_id. They must still
// decode (ES-007), and a replayed pre-#839 SnapshotCreated must project as a
// mainline snapshot — which is what every snapshot was then.
func TestSnapshotEvents_PreBranchPayloadDecodesAsMainline(t *testing.T) {
	ctx := context.Background()
	snapshotID := uuid.New()
	legacyCreated := `{"id":"` + uuid.New().String() + `","timestamp":"2026-01-02T03:04:05Z",` +
		`"snapshot_id":"` + snapshotID.String() + `","name":"Legacy","position":9}`
	stored := repository.StoredEvent{
		ID: uuid.New(), StreamID: snapshotID, StreamType: "snapshot",
		EventType: "SnapshotCreated", Data: json.RawMessage(legacyCreated), Version: 1, Position: 10,
	}
	decoded, err := stored.DecodeEvent()
	if err != nil {
		t.Fatalf("DecodeEvent(legacy SnapshotCreated) failed: %v", err)
	}
	created, ok := decoded.(domain.SnapshotCreated)
	if !ok || created.BranchID != uuid.Nil {
		t.Fatalf("decoded = %+v, want a SnapshotCreated on the mainline", decoded)
	}

	snapshotStore := memory.NewSnapshotStore(memory.NewEventStore())
	projector := repository.NewProjectorWithSnapshots(memory.NewReadModelStore(), nil, snapshotStore)
	if err := projector.Project(ctx, created, 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project failed: %v", err)
	}
	mainList, err := snapshotStore.List(ctx, domain.MainBranchID)
	if err != nil || len(mainList) != 1 || mainList[0].Position != 9 {
		t.Fatalf("mainline list = %+v, %v; want the legacy snapshot", mainList, err)
	}

	legacyDeleted := `{"id":"` + uuid.New().String() + `","timestamp":"2026-01-02T03:04:05Z",` +
		`"snapshot_id":"` + snapshotID.String() + `"}`
	stored.EventType = "SnapshotDeleted"
	stored.Data = json.RawMessage(legacyDeleted)
	decoded, err = stored.DecodeEvent()
	if err != nil {
		t.Fatalf("DecodeEvent(legacy SnapshotDeleted) failed: %v", err)
	}
	if deleted, ok := decoded.(domain.SnapshotDeleted); !ok || deleted.BranchID != uuid.Nil || deleted.SnapshotID != snapshotID {
		t.Fatalf("decoded = %+v, want a mainline SnapshotDeleted", decoded)
	}
}

// TestProjector_BranchSnapshotKeepsBranch: SnapshotCreated's payload branch is
// what the registry row records (issue #839).
func TestProjector_BranchSnapshotKeepsBranch(t *testing.T) {
	ctx := context.Background()
	snapshotStore := memory.NewSnapshotStore(memory.NewEventStore())
	projector := repository.NewProjectorWithSnapshots(memory.NewReadModelStore(), nil, snapshotStore)

	branch := domain.BranchID(uuid.New())
	snapshot, err := domain.NewSnapshotOn(branch, "On a branch", "", 12)
	if err != nil {
		t.Fatalf("NewSnapshotOn failed: %v", err)
	}
	if err := projector.Project(ctx, domain.NewSnapshotCreated(snapshot), 1, domain.MainBranchID); err != nil {
		t.Fatalf("Project failed: %v", err)
	}
	got, err := snapshotStore.Get(ctx, snapshot.ID)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if got.BranchID != branch {
		t.Errorf("BranchID = %v, want %v", got.BranchID, branch)
	}
}

// TestProjector_PersonMerged_SurvivorInOtherChildFamilyRecountsChildren: a
// person merge that meets a survivor who is already a child of a different
// family (a log written before the merge guards, or a branch replay the merge
// command did not catch) cannot keep the merged person's parentage — a person
// has one child family — but it must leave the family's child count matching
// its child rows.
func TestProjector_PersonMerged_SurvivorInOtherChildFamilyRecountsChildren(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	survivor := domain.NewPerson("John", "Doe")
	merged := domain.NewPerson("Johnny", "Doe")
	for _, p := range []*domain.Person{survivor, merged} {
		if err := projector.Project(ctx, domain.NewPersonCreated(p), 1, domain.MainBranchID); err != nil {
			t.Fatalf("PersonCreated: %v", err)
		}
	}
	families := [2]*domain.Family{domain.NewFamily(), domain.NewFamily()}
	for i, child := range []uuid.UUID{survivor.ID, merged.ID} {
		if err := projector.Project(ctx, domain.NewFamilyCreated(families[i]), 1, domain.MainBranchID); err != nil {
			t.Fatalf("FamilyCreated: %v", err)
		}
		link := domain.NewChildLinkedToFamily(domain.NewFamilyChild(families[i].ID, child, domain.ChildBiological))
		if err := projector.Project(ctx, link, 2, domain.MainBranchID); err != nil {
			t.Fatalf("ChildLinkedToFamily: %v", err)
		}
	}
	if f, _ := readStore.GetFamily(ctx, domain.MainBranchID, families[1].ID); f == nil || f.ChildCount != 1 {
		t.Fatalf("merged person's family before the merge = %+v, want one child", f)
	}

	event := domain.NewPersonMerged(survivor.ID, merged.ID, map[string]any{}, map[string]any{},
		nil, nil, nil, nil, nil)
	if err := projector.Project(ctx, event, 2, domain.MainBranchID); err != nil {
		t.Fatalf("PersonMerged: %v", err)
	}

	f, err := readStore.GetFamily(ctx, domain.MainBranchID, families[1].ID)
	if err != nil || f == nil {
		t.Fatalf("GetFamily = %+v, %v", f, err)
	}
	children, err := readStore.GetFamilyChildren(ctx, domain.MainBranchID, families[1].ID)
	if err != nil {
		t.Fatalf("GetFamilyChildren: %v", err)
	}
	if f.ChildCount != len(children) {
		t.Errorf("child count = %d with %d child rows, want them to agree", f.ChildCount, len(children))
	}
	if cf, _ := readStore.GetChildFamily(ctx, domain.MainBranchID, survivor.ID); cf == nil || cf.ID != families[0].ID {
		t.Errorf("survivor's child family = %+v, want their own kept", cf)
	}
}

// TestProjector_BranchResearchRecord pins the #835 research record through the
// projection: BranchCreated carries it into the registry, BranchUpdated
// overwrites it in full without touching status or the merge record, and a
// pre-#835 BranchCreated (no outcome) reads as open.
func TestProjector_BranchResearchRecord(t *testing.T) {
	readStore := memory.NewReadModelStore()
	branchStore := memory.NewBranchStore()
	projector := repository.NewProjector(readStore, branchStore)
	ctx := context.Background()

	personID, familyID, proofID := uuid.New(), uuid.New(), uuid.New()
	branch, err := domain.NewBranchWithResearch("mary", "", 7, domain.BranchResearch{
		Hypothesis: "Was Mary the daughter of John?",
		Subjects:   []domain.BranchSubject{{Type: domain.BranchSubjectPerson, ID: personID}},
	})
	if err != nil {
		t.Fatalf("NewBranchWithResearch: %v", err)
	}
	if err := projector.Project(ctx, domain.NewBranchCreated(branch), 1, domain.BranchID(branch.ID)); err != nil {
		t.Fatalf("Project BranchCreated: %v", err)
	}
	got, err := branchStore.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Hypothesis != branch.Hypothesis || got.Outcome != domain.BranchOutcomeOpen ||
		len(got.Subjects) != 1 || got.Subjects[0].ID != personID {
		t.Errorf("after create = %+v", got)
	}

	merged := domain.NewBranchMerged(branch.ID, 7, 9, "done", nil)
	if err := projector.Project(ctx, merged, 2, domain.BranchID(branch.ID)); err != nil {
		t.Fatalf("Project BranchMerged: %v", err)
	}

	edited := *got
	edited.Description = "now described"
	edited.Hypothesis = "Mary was John's daughter"
	edited.Subjects = []domain.BranchSubject{{Type: domain.BranchSubjectFamily, ID: familyID}}
	edited.Outcome = domain.BranchOutcomeProved
	edited.ProofSummaryIDs = []uuid.UUID{proofID}
	if err := projector.Project(ctx, domain.NewBranchUpdated(&edited, []string{"outcome"}), 3, domain.BranchID(branch.ID)); err != nil {
		t.Fatalf("Project BranchUpdated: %v", err)
	}
	got, err = branchStore.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != domain.BranchStatusMerged || got.MergeNote != "done" || got.MergedAt == nil {
		t.Errorf("BranchUpdated disturbed the merge record: %+v", got)
	}
	if got.Description != "now described" || got.Hypothesis != "Mary was John's daughter" ||
		got.Outcome != domain.BranchOutcomeProved || len(got.Subjects) != 1 || got.Subjects[0] != edited.Subjects[0] ||
		len(got.ProofSummaryIDs) != 1 || got.ProofSummaryIDs[0] != proofID {
		t.Errorf("after update = %+v", got)
	}

	// A legacy BranchCreated with no research fields reads as open.
	legacy := domain.BranchCreated{BaseEvent: domain.NewBaseEvent(), BranchID: uuid.New(), Name: "old", BasePosition: 1}
	if err := projector.Project(ctx, legacy, 1, domain.BranchID(legacy.BranchID)); err != nil {
		t.Fatalf("Project legacy BranchCreated: %v", err)
	}
	if got, err = branchStore.Get(ctx, legacy.BranchID); err != nil || got.Outcome != domain.BranchOutcomeOpen {
		t.Errorf("legacy branch = %+v, %v; want outcome open", got, err)
	}

	// Updating a branch the registry does not know is an error, not a silent drop.
	missing := domain.NewBranchUpdated(&domain.Branch{ID: uuid.New()}, nil)
	if err := projector.Project(ctx, missing, 2, domain.BranchID(missing.BranchID)); !errors.Is(err, repository.ErrBranchNotFound) {
		t.Errorf("update of unknown branch = %v, want ErrBranchNotFound", err)
	}

	// Without a branch store the event is dropped, not an error.
	noRegistry := repository.NewProjector(readStore, nil)
	if err := noRegistry.Project(ctx, domain.NewBranchUpdated(&edited, nil), 4, domain.BranchID(branch.ID)); err != nil {
		t.Errorf("no-registry BranchUpdated = %v, want nil", err)
	}
}

// TestProjector_BranchCloseRecord pins the #836 close record through the
// projection: a BranchDeleted carrying an outcome and reason archives the
// branch with both and its OccurredAt as closed_at; a pre-#836 BranchDeleted
// (no outcome) archives it and keeps the outcome it had.
func TestProjector_BranchCloseRecord(t *testing.T) {
	readStore := memory.NewReadModelStore()
	branchStore := memory.NewBranchStore()
	projector := repository.NewProjector(readStore, branchStore)
	ctx := context.Background()

	branch, err := domain.NewBranch("theory", "", 1)
	if err != nil {
		t.Fatalf("NewBranch: %v", err)
	}
	if err := projector.Project(ctx, domain.NewBranchCreated(branch), 1, domain.BranchID(branch.ID)); err != nil {
		t.Fatalf("Project BranchCreated: %v", err)
	}
	closed := domain.NewBranchClosed(branch.ID, domain.BranchOutcomeSuperseded, "Covered by another line")
	if err := projector.Project(ctx, closed, 2, domain.BranchID(branch.ID)); err != nil {
		t.Fatalf("Project BranchDeleted: %v", err)
	}
	got, err := branchStore.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != domain.BranchStatusArchived || got.Outcome != domain.BranchOutcomeSuperseded ||
		got.CloseReason != "Covered by another line" || got.ClosedAt == nil || !got.ClosedAt.Equal(closed.OccurredAt()) {
		t.Errorf("after close = %+v", got)
	}

	legacyBranch, err := domain.NewBranchWithResearch("old", "", 1, domain.BranchResearch{Outcome: domain.BranchOutcomeInconclusive})
	if err != nil {
		t.Fatalf("NewBranchWithResearch: %v", err)
	}
	if err := projector.Project(ctx, domain.NewBranchCreated(legacyBranch), 1, domain.BranchID(legacyBranch.ID)); err != nil {
		t.Fatalf("Project BranchCreated: %v", err)
	}
	if err := projector.Project(ctx, domain.NewBranchDeleted(legacyBranch.ID), 2, domain.BranchID(legacyBranch.ID)); err != nil {
		t.Fatalf("Project legacy BranchDeleted: %v", err)
	}
	if got, err = branchStore.Get(ctx, legacyBranch.ID); err != nil || got.Status != domain.BranchStatusArchived ||
		got.Outcome != domain.BranchOutcomeInconclusive || got.CloseReason != "" {
		t.Errorf("legacy close = %+v, %v", got, err)
	}

	// Closing a branch the registry does not know is an error.
	if err := projector.Project(ctx, domain.NewBranchClosed(uuid.New(), domain.BranchOutcomeAbandoned, ""), 2, domain.MainBranchID); err == nil {
		t.Error("closing an unknown branch succeeded, want an error")
	}
}

// A merge adds the merged person's birth and death notes to the survivor's as
// separate notes, NOTE pointers included, whichever side holds several
// (#1859).
func TestProjector_PersonMerged_KeepsNotesSeparate(t *testing.T) {
	sep := domain.NoteSeparator
	tests := []struct {
		name, survivor, merged string
		want                   []string
	}{
		{"survivor holds several", "@N1@" + sep + "Text", "@N2@", []string{"@N1@", "Text", "@N2@"}},
		{"merged holds several", "A", "C" + sep + "D", []string{"A", "C", "D"}},
		{"legacy pointer and text", "@N1@\n\nText", "B", []string{"@N1@", "Text", "B"}},
		{"merged has none", "A" + sep + "B", "", []string{"A", "B"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			readStore := memory.NewReadModelStore()
			projector := repository.NewProjector(readStore, nil)
			ctx := context.Background()

			survivor := domain.NewPerson("John", "Doe")
			merged := domain.NewPerson("Johnny", "Doe")
			created := domain.NewPersonCreated(survivor)
			created.BirthNotes, created.DeathNotes = tt.survivor, tt.survivor
			if err := projector.Project(ctx, created, 1, domain.MainBranchID); err != nil {
				t.Fatalf("Project survivor: %v", err)
			}
			if err := projector.Project(ctx, domain.NewPersonCreated(merged), 1, domain.MainBranchID); err != nil {
				t.Fatalf("Project merged: %v", err)
			}
			event := domain.NewPersonMerged(survivor.ID, merged.ID,
				map[string]any{"birth_notes": tt.merged, "death_notes": tt.merged}, map[string]any{},
				nil, nil, nil, nil, nil)
			if err := projector.Project(ctx, event, 2, domain.MainBranchID); err != nil {
				t.Fatalf("Project PersonMerged: %v", err)
			}

			rm, _ := readStore.GetPerson(ctx, domain.MainBranchID, survivor.ID)
			if rm == nil {
				t.Fatal("survivor missing after merge")
			}
			for what, got := range map[string]string{"birth": rm.BirthNotes, "death": rm.DeathNotes} {
				if notes := domain.SplitNotes(got); !slices.Equal(notes, tt.want) {
					t.Errorf("%s notes = %q, want %q", what, notes, tt.want)
				}
			}
		})
	}
}

// TestProjector_LifeEventUnplaceWaitsForTheDelete: a life event delete's
// move of an item off the event applies only once the event is gone, so a
// branch merge that keeps the event moves none of its items off it, and the
// delete itself writes nothing to the item, which has its own events
// (#2067).
func TestProjector_LifeEventUnplaceWaitsForTheDelete(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()
	main := domain.MainBranchID

	personID := uuid.New()
	baptism := domain.NewLifeEvent(personID, domain.FactPersonBaptism)
	if err := projector.Project(ctx, domain.NewLifeEventCreatedFromModel(baptism), 1, main); err != nil {
		t.Fatalf("Project LifeEventCreated: %v", err)
	}
	media := domain.NewMedia("Register", "person", personID)
	media.FactType, media.FactID = domain.FactPersonBaptism, &baptism.ID
	if err := projector.Project(ctx, domain.NewMediaCreated(media), 1, main); err != nil {
		t.Fatalf("Project MediaCreated: %v", err)
	}
	underBaptism := func() bool {
		t.Helper()
		got, err := readStore.GetMedia(ctx, main, media.ID)
		if err != nil || got == nil {
			t.Fatalf("GetMedia: %v, %v", got, err)
		}
		return got.FactID != nil && *got.FactID == baptism.ID
	}

	unplace := domain.NewMediaUpdated(media.ID, map[string]any{domain.MediaUnplaceFactChange: baptism.ID.String()})
	if err := projector.Project(ctx, unplace, 2, main); err != nil {
		t.Fatalf("Project unplace: %v", err)
	}
	if !underBaptism() {
		t.Error("unplace moved the item off a baptism that still exists")
	}
	if err := projector.Project(ctx, domain.NewLifeEventDeleted(baptism.ID, ""), 2, main); err != nil {
		t.Fatalf("Project LifeEventDeleted: %v", err)
	}
	if !underBaptism() {
		t.Error("projecting the delete moved the item, which has no event of its own for it")
	}
	if err := projector.Project(ctx, unplace, 3, main); err != nil {
		t.Fatalf("Project unplace after the delete: %v", err)
	}
	if underBaptism() {
		t.Error("the item is still under the deleted baptism")
	}
}

// TestProjector_MediaUpdated_Places: a merge revert sets all of an item's
// places at once (#842), those under a life event gone since on the owner's
// record, and none at all being the owner's record.
func TestProjector_MediaUpdated_Places(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx, main := context.Background(), domain.MainBranchID
	owner, census, gone := uuid.New(), uuid.New(), uuid.New()
	if err := readStore.SaveEvent(ctx, main, &repository.EventReadModel{ID: census, OwnerType: "person", OwnerID: owner, FactType: domain.FactPersonCensus}); err != nil {
		t.Fatalf("SaveEvent: %v", err)
	}
	mediaID := uuid.New()
	if err := projector.Project(ctx, domain.MediaCreated{BaseEvent: domain.NewBaseEvent(), MediaID: mediaID, EntityType: "person", EntityID: owner, Title: "Census page"}, 1, main); err != nil {
		t.Fatalf("Project MediaCreated: %v", err)
	}
	atCensus, atBirth := domain.MediaPlace{FactType: domain.FactPersonCensus, FactID: &census}, domain.MediaPlace{FactType: domain.FactPersonBirth}
	for i, tc := range []struct{ set, want []domain.MediaPlace }{
		{[]domain.MediaPlace{atCensus, atBirth}, []domain.MediaPlace{atCensus, atBirth}},
		{[]domain.MediaPlace{{FactType: domain.FactPersonResidence, FactID: &gone}, atBirth}, []domain.MediaPlace{{}, atBirth}},
		{nil, []domain.MediaPlace{{}}},
	} {
		if err := projector.Project(ctx, domain.NewMediaUpdated(mediaID, map[string]any{domain.MediaPlacesChange: tc.set}), int64(i+2), main); err != nil {
			t.Fatalf("Project places: %v", err)
		}
		got, err := readStore.GetMedia(ctx, main, mediaID)
		if err != nil || got == nil || !slices.EqualFunc(got.Places(), tc.want, domain.MediaPlace.Equal) {
			t.Errorf("places = %+v, %v, want %+v", got.Places(), err, tc.want)
		}
	}
	if err := projector.Project(ctx, domain.NewMediaUpdated(mediaID, map[string]any{domain.MediaPlacesChange: "not places"}), 5, main); err == nil {
		t.Error("malformed places: want an error")
	}
}

// TestProjector_NameUpdated_GedcomValue: an update that carries the imported
// NAME value sets it with the parts (#842), and one that does not drops it
// when the parts change.
func TestProjector_NameUpdated_GedcomValue(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx, main := context.Background(), domain.MainBranchID
	person := domain.NewPerson("Ada", "Sample")
	name := domain.NewPersonName(person.ID, "Ada", "Sample")
	name.GedcomValue = "Ada  /SAMPLE/"
	renamed := domain.NameUpdated{BaseEvent: domain.NewBaseEvent(), PersonID: person.ID, NameID: name.ID, GivenName: "Augusta", Surname: "Sample"}
	back := domain.NameUpdated{BaseEvent: domain.NewBaseEvent(), PersonID: person.ID, NameID: name.ID, GivenName: "Ada", Surname: "Sample", GedcomValue: "Ada  /SAMPLE/"}
	for i, step := range []struct {
		event domain.Event
		want  string
	}{{domain.NewPersonCreated(person), ""}, {domain.NewNameAdded(name), "Ada  /SAMPLE/"}, {renamed, ""}, {back, "Ada  /SAMPLE/"}} {
		if err := projector.Project(ctx, step.event, int64(i+1), main); err != nil {
			t.Fatalf("Project %s: %v", step.event.EventType(), err)
		}
		if i == 0 {
			continue
		}
		if got, err := readStore.GetPersonName(ctx, main, name.ID); err != nil || got.GedcomValue != step.want {
			t.Errorf("after %s the value = %+v, %v, want %q", step.event.EventType(), got, err, step.want)
		}
	}
}

// TestProjector_MediaRestored: a restore writes the item back, with no bytes,
// at its version, and a place under a life event gone since lands on the
// owner's record (#2077).
func TestProjector_MediaRestored(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	owner, census, gone, group := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if err := readStore.SaveEvent(ctx, domain.MainBranchID, &repository.EventReadModel{
		ID: census, OwnerType: "person", OwnerID: owner, FactType: domain.FactPersonCensus,
	}); err != nil {
		t.Fatalf("SaveEvent: %v", err)
	}
	mediaID := uuid.New()
	restored := domain.NewMediaRestored(domain.MediaCreated{
		MediaID: mediaID, EntityType: "person", EntityID: owner, Title: "Census page", GroupID: &group,
		FactType: domain.FactPersonBirth, FactID: &owner, FileData: []byte{1},
		MorePlaces: []domain.MediaPlace{{FactType: domain.FactPersonCensus, FactID: &census}, {FactType: domain.FactPersonResidence, FactID: &gone}},
	})
	if err := projector.Project(ctx, restored, 4, domain.MainBranchID); err != nil {
		t.Fatalf("Project MediaRestored: %v", err)
	}
	got, err := readStore.GetMediaWithData(ctx, domain.MainBranchID, mediaID)
	if err != nil || got == nil {
		t.Fatalf("GetMediaWithData: %v, %v", got, err)
	}
	if got.Version != 4 || got.Title != "Census page" || got.GroupID == nil || *got.GroupID != group || len(got.FileData) != 0 {
		t.Errorf("restored = %+v, want Census page in its group at version 4 with no bytes", got)
	}
	want := []domain.MediaPlace{{FactType: domain.FactPersonBirth, FactID: &owner}, {FactType: domain.FactPersonCensus, FactID: &census}, {}}
	if places := got.Places(); !slices.EqualFunc(places, want, domain.MediaPlace.Equal) {
		t.Errorf("places = %+v, want %+v", places, want)
	}
}

// TestProjector_MediaRestored_GoneFactsKeepRecordOnce: places under life
// events gone since the drop all move to the owner's record, which the item
// already has, and the record is kept once (WithoutFactPlace).
func TestProjector_MediaRestored_GoneFactsKeepRecordOnce(t *testing.T) {
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil)
	ctx := context.Background()

	owner, gone, goneToo := uuid.New(), uuid.New(), uuid.New()
	mediaID := uuid.New()
	restored := domain.NewMediaRestored(domain.MediaCreated{
		MediaID: mediaID, EntityType: "person", EntityID: owner, Title: "Census page", FileData: []byte{1},
		MorePlaces: []domain.MediaPlace{{FactType: domain.FactPersonResidence, FactID: &gone}, {FactType: domain.FactPersonCensus, FactID: &goneToo}},
	})
	if err := projector.Project(ctx, restored, 4, domain.MainBranchID); err != nil {
		t.Fatalf("Project MediaRestored: %v", err)
	}
	got, err := readStore.GetMedia(ctx, domain.MainBranchID, mediaID)
	if err != nil || got == nil {
		t.Fatalf("GetMedia: %v, %v", got, err)
	}
	if places := got.Places(); len(places) != 1 || !places[0].Equal(domain.MediaPlace{}) {
		t.Errorf("places = %+v, want the owner's record once", places)
	}
}

// TestProjector_DeferredCitationCounts: a projector that defers citation
// counts saves each source once, at the flush, with every citation it
// projected counted, as of the latest (ADR-018).
func TestProjector_DeferredCitationCounts(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	projector := repository.NewProjector(readStore, nil).WithDeferredCitationCounts()
	source := domain.NewSource("Parish register", domain.SourceBook)
	if err := projector.Project(ctx, domain.NewSourceCreated(source), 1, domain.MainBranchID); err != nil {
		t.Fatal(err)
	}
	var last time.Time
	for range 3 {
		event := domain.NewCitationCreated(domain.NewCitation(source.ID, domain.FactPersonBirth, uuid.New()))
		if err := projector.Project(ctx, event, 1, domain.MainBranchID); err != nil {
			t.Fatal(err)
		}
		last = event.OccurredAt()
	}
	count := func() *repository.SourceReadModel {
		t.Helper()
		got, err := readStore.GetSource(ctx, domain.MainBranchID, source.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := count().CitationCount; got != 0 {
		t.Errorf("before the flush: %d citations counted, want 0", got)
	}
	if err := projector.FlushCitationCounts(ctx); err != nil {
		t.Fatal(err)
	}
	if got := count(); got.CitationCount != 3 || !got.UpdatedAt.Equal(last) {
		t.Errorf("after the flush: %d citations, updated %v; want 3, %v", got.CitationCount, got.UpdatedAt, last)
	}
	if err := projector.FlushCitationCounts(ctx); err != nil || count().CitationCount != 3 {
		t.Errorf("a second flush changed the count to %d (%v)", count().CitationCount, err)
	}
}
