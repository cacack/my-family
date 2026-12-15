package command_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func TestCreatePerson(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	input := command.CreatePersonInput{
		GivenName:  "John",
		Surname:    "Doe",
		Gender:     "male",
		BirthDate:  "1 JAN 1850",
		BirthPlace: "Springfield, IL",
	}

	result, err := handler.CreatePerson(ctx, input)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	if result.ID == uuid.Nil {
		t.Error("Expected non-nil ID")
	}
	if result.Version != 2 {
		t.Errorf("Version = %d, want 2 (PersonCreated + NameAdded)", result.Version)
	}

	// Verify person in read model
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, result.ID)
	if person == nil {
		t.Fatal("Person not found in read model")
	}
	if person.GivenName != "John" {
		t.Errorf("GivenName = %s, want John", person.GivenName)
	}
}

// TestCreatePerson_RecordsPrimaryName proves a created person gets its primary
// name in the same command (#1131), and that replaying the log rebuilds it.
func TestCreatePerson_RecordsPrimaryName(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	result, err := handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Avery", Surname: "Example"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	if result.Version != 2 {
		t.Errorf("Version = %d, want 2 (PersonCreated + NameAdded)", result.Version)
	}

	assertPrimary := func(t *testing.T, store *memory.ReadModelStore) repository.PersonNameReadModel {
		t.Helper()
		names, err := store.GetPersonNames(ctx, domain.MainBranchID, result.ID)
		if err != nil {
			t.Fatalf("GetPersonNames: %v", err)
		}
		if len(names) != 1 {
			t.Fatalf("names = %+v, want one primary name", names)
		}
		n := names[0]
		if !n.IsPrimary || n.GivenName != "Avery" || n.Surname != "Example" || n.FullName != "Avery Example" {
			t.Errorf("name = %+v, want primary Avery Example", n)
		}
		person, _ := store.GetPerson(ctx, domain.MainBranchID, result.ID)
		if person == nil || person.Version != result.Version {
			t.Errorf("person = %+v, want version %d", person, result.Version)
		}
		return n
	}
	live := assertPrimary(t, readStore)

	events, err := eventStore.ReadStream(ctx, result.ID)
	if err != nil {
		t.Fatalf("ReadStream: %v", err)
	}
	replayed := memory.NewReadModelStore()
	projector := repository.NewProjector(replayed, nil)
	for _, stored := range events {
		event, err := stored.DecodeEvent()
		if err != nil {
			t.Fatalf("DecodeEvent: %v", err)
		}
		if err := projector.Project(ctx, event, stored.Version, domain.MainBranchID); err != nil {
			t.Fatalf("Project: %v", err)
		}
	}
	if got := assertPrimary(t, replayed); got.ID != live.ID {
		t.Errorf("replayed name id = %s, want %s", got.ID, live.ID)
	}
}

func TestCreatePerson_Validation(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Neither a given name nor a surname
	_, err := handler.CreatePerson(ctx, command.CreatePersonInput{})
	if !errors.Is(err, command.ErrInvalidInput) {
		t.Errorf("CreatePerson with no name error = %v, want ErrInvalidInput", err)
	}
}

// A person can be created private and with a living override (#1437); "auto"
// is the rule, and an unknown override is invalid input.
func TestCreatePerson_PrivacyMarks(t *testing.T) {
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	ctx := context.Background()

	for _, tc := range []struct {
		private     bool
		override    string
		restriction domain.Restriction
		want        domain.LivingOverride
	}{
		{true, "deceased", "confidential", domain.LivingOverrideDeceased},
		{false, "auto", "", domain.LivingOverrideAuto},
		{false, "", "", domain.LivingOverrideAuto},
	} {
		result, err := handler.CreatePerson(ctx, command.CreatePersonInput{Surname: "Tudor", Private: tc.private, LivingOverride: tc.override})
		if err != nil {
			t.Fatalf("CreatePerson(%+v): %v", tc, err)
		}
		person, err := readStore.GetPerson(ctx, domain.MainBranchID, result.ID)
		if err != nil || person == nil {
			t.Fatalf("GetPerson(%s) = %v, %v", result.ID, person, err)
		}
		if person.Restriction != tc.restriction || person.LivingOverride != tc.want {
			t.Errorf("CreatePerson(%+v): restriction %q, override %q", tc, person.Restriction, person.LivingOverride)
		}
	}

	_, err := handler.CreatePerson(ctx, command.CreatePersonInput{Surname: "Tudor", LivingOverride: "undead"})
	if !errors.Is(err, command.ErrInvalidInput) {
		t.Errorf("CreatePerson with an unknown override error = %v, want ErrInvalidInput", err)
	}
}

// A source may record only a surname, so a person can be created without a
// given name (#1054).
func TestCreatePerson_SurnameOnly(t *testing.T) {
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	ctx := context.Background()

	result, err := handler.CreatePerson(ctx, command.CreatePersonInput{Surname: "Tudor"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, result.ID)
	if person.GivenName != "" || person.Surname != "Tudor" {
		t.Errorf("name = %q/%q, want \"\"/\"Tudor\"", person.GivenName, person.Surname)
	}
}

// An imported individual with no NAME has neither name part; it must still be
// editable in its other fields (#1054).
func TestUpdatePerson_NamelessPerson(t *testing.T) {
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	ctx := context.Background()

	ged := "0 HEAD\n1 GEDC\n2 VERS 5.5\n1 CHAR UTF-8\n0 @I1@ INDI\n1 SEX M\n0 TRLR\n"
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(ged)}); err != nil {
		t.Fatalf("ImportGedcom failed: %v", err)
	}
	persons, _ := repository.ListAll(ctx, 10, readStore.ListPersons)
	if len(persons) != 1 {
		t.Fatalf("len(persons) = %d, want 1", len(persons))
	}
	p := persons[0]
	if p.GivenName != "" || p.Surname != "" {
		t.Fatalf("name = %q/%q, want both empty", p.GivenName, p.Surname)
	}

	notes := "No name in the source"
	if _, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{ID: p.ID, Notes: command.Set(notes), Version: p.Version}); err != nil {
		t.Fatalf("UpdatePerson failed: %v", err)
	}
	got, _ := readStore.GetPerson(ctx, domain.MainBranchID, p.ID)
	if got.Notes != notes || got.GivenName != "" {
		t.Errorf("after update: notes %q, given name %q", got.Notes, got.GivenName)
	}
}

func TestCreatePerson_EmptySurname(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	result, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName:      "Madonna",
		Surname:        "",
		Gender:         "female",
		ResearchStatus: "possible",
	})
	if err != nil {
		t.Fatalf("CreatePerson with empty surname failed: %v", err)
	}
	if result.ID == uuid.Nil {
		t.Error("Expected non-nil ID")
	}
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, result.ID)
	if person == nil {
		t.Fatal("Person not found in read model")
	}
	if person.GivenName != "Madonna" {
		t.Errorf("GivenName = %s, want Madonna", person.GivenName)
	}
	if person.Surname != "" {
		t.Errorf("Surname = %s, want empty", person.Surname)
	}
}

func TestUpdatePerson(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person first
	createResult, _ := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})

	// Update person
	newName := "Jane"
	updateResult, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        createResult.ID,
		GivenName: &newName,
		Version:   createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdatePerson failed: %v", err)
	}

	if updateResult.Version != createResult.Version+1 {
		t.Errorf("Version = %d, want %d", updateResult.Version, createResult.Version+1)
	}

	// Verify update in read model
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if person.GivenName != "Jane" {
		t.Errorf("GivenName = %s, want Jane", person.GivenName)
	}
}

// A surname is optional (#911), so an update can clear it.
func TestUpdatePerson_ClearSurname(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	createResult, _ := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})

	empty := ""
	if _, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      createResult.ID,
		Surname: command.Set(empty),
		Version: createResult.Version,
	}); err != nil {
		t.Fatalf("UpdatePerson clearing surname failed: %v", err)
	}

	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if person.Surname != "" {
		t.Errorf("Surname = %q, want empty", person.Surname)
	}
}

func TestUpdatePerson_VersionConflict(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	createResult, _ := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})

	// Try to update with wrong version
	newName := "Jane"
	_, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        createResult.ID,
		GivenName: &newName,
		Version:   999, // Wrong version
	})
	if err == nil {
		t.Error("Expected concurrency conflict error")
	}
}

func TestUpdatePerson_NotFound(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	newName := "Jane"
	_, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        uuid.New(),
		GivenName: &newName,
		Version:   1,
	})
	if err != command.ErrPersonNotFound {
		t.Errorf("Expected ErrPersonNotFound, got %v", err)
	}
}

func TestDeletePerson(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	createResult, _ := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})

	// Delete person
	err := handler.DeletePerson(ctx, command.DeletePersonInput{
		ID:      createResult.ID,
		Version: createResult.Version,
	})
	if err != nil {
		t.Fatalf("DeletePerson failed: %v", err)
	}

	// Verify deletion
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if person != nil {
		t.Error("Person should be deleted")
	}
}

func TestDeletePerson_NotFound(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	err := handler.DeletePerson(ctx, command.DeletePersonInput{
		ID:      uuid.New(),
		Version: 1,
	})
	if err != command.ErrPersonNotFound {
		t.Errorf("Expected ErrPersonNotFound, got %v", err)
	}
}

func TestDeletePerson_WithFamiliesAsPartner(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create two persons
	p1, _ := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	p2, _ := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "Jane",
		Surname:   "Doe",
	})

	// Create a family with p1 as partner
	_, _ = handler.CreateFamily(ctx, command.CreateFamilyInput{
		Partner1ID: &p1.ID,
		Partner2ID: &p2.ID,
	})

	// Try to delete p1 (should fail because they're in a family)
	err := handler.DeletePerson(ctx, command.DeletePersonInput{
		ID:      p1.ID,
		Version: p1.Version,
	})
	if err != command.ErrPersonHasFamilies {
		t.Errorf("Expected ErrPersonHasFamilies, got %v", err)
	}
}

func TestDeletePerson_WithFamiliesAsChild(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create parent and child
	parent, _ := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "Parent",
		Surname:   "Doe",
	})
	child, _ := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "Child",
		Surname:   "Doe",
	})

	// Create family and link child
	family, _ := handler.CreateFamily(ctx, command.CreateFamilyInput{
		Partner1ID: &parent.ID,
	})
	_, _ = handler.LinkChild(ctx, command.LinkChildInput{
		FamilyID: family.ID,
		ChildID:  child.ID,
	})

	// Try to delete child (should fail because they're in a family)
	err := handler.DeletePerson(ctx, command.DeletePersonInput{
		ID:      child.ID,
		Version: child.Version,
	})
	if err != command.ErrPersonHasFamilies {
		t.Errorf("Expected ErrPersonHasFamilies, got %v", err)
	}
}

func TestUpdatePerson_NoChanges(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	createResult, _ := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})

	// Update with no changes
	updateResult, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      createResult.ID,
		Version: createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdatePerson failed: %v", err)
	}

	// Version should remain the same
	if updateResult.Version != createResult.Version {
		t.Errorf("Version = %d, want %d (no changes)", updateResult.Version, createResult.Version)
	}
}

func TestUpdatePerson_AllFields(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	createResult, _ := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})

	// Update all fields
	newGiven := "Jane"
	newSurname := "Smith"
	newGender := "female"
	newBirthDate := "1 JAN 1900"
	newBirthPlace := "New York"
	newDeathDate := "31 DEC 1980"
	newDeathPlace := "Florida"
	newNotes := "Test notes"

	updateResult, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:         createResult.ID,
		GivenName:  &newGiven,
		Surname:    command.Set(newSurname),
		Gender:     command.Set(newGender),
		BirthDate:  command.Set(newBirthDate),
		BirthPlace: command.Set(newBirthPlace),
		DeathDate:  command.Set(newDeathDate),
		DeathPlace: command.Set(newDeathPlace),
		Notes:      command.Set(newNotes),
		Version:    createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdatePerson failed: %v", err)
	}

	if updateResult.Version != createResult.Version+1 {
		t.Errorf("Version = %d, want %d", updateResult.Version, createResult.Version+1)
	}

	// Verify all updates in read model
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if person.GivenName != "Jane" {
		t.Errorf("GivenName = %s, want Jane", person.GivenName)
	}
	if person.Surname != "Smith" {
		t.Errorf("Surname = %s, want Smith", person.Surname)
	}
	if person.Gender != "female" {
		t.Errorf("Gender = %s, want female", person.Gender)
	}
}

func TestCreatePerson_WithOptionalFields(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	input := command.CreatePersonInput{
		GivenName:  "John",
		Surname:    "Doe",
		Gender:     "male",
		BirthDate:  "ABT 1850",
		BirthPlace: "Springfield, IL",
		DeathDate:  "BEF 1920",
		DeathPlace: "Chicago, IL",
		Notes:      "Test person with all fields",
		BirthNotes: "Born at sea",
		DeathNotes: "Drowned",
	}

	result, err := handler.CreatePerson(ctx, input)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Verify all fields in read model
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, result.ID)
	if person.Notes != "Test person with all fields" {
		t.Errorf("Notes = %s, want 'Test person with all fields'", person.Notes)
	}
	if person.BirthPlace != "Springfield, IL" {
		t.Errorf("BirthPlace = %s, want Springfield, IL", person.BirthPlace)
	}
	if person.DeathPlace != "Chicago, IL" {
		t.Errorf("DeathPlace = %s, want Chicago, IL", person.DeathPlace)
	}
	if person.BirthNotes != "Born at sea" || person.DeathNotes != "Drowned" {
		t.Errorf("BirthNotes, DeathNotes = %q, %q; want the created notes (#1947)", person.BirthNotes, person.DeathNotes)
	}
}

// ============================================================================
// Optimistic Locking / Version Conflict Tests for Person
// ============================================================================

func TestPersonUpdateStaleVersion(t *testing.T) {
	// Tests that updating with a stale version fails with version conflict error
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person (version 1)
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	if createResult.Version != 2 {
		t.Fatalf("Expected initial version 2 (PersonCreated + NameAdded), got %d", createResult.Version)
	}

	// First update succeeds (version 1 -> 2)
	newName := "Jane"
	updateResult, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        createResult.ID,
		GivenName: &newName,
		Version:   createResult.Version,
	})
	if err != nil {
		t.Fatalf("First update failed: %v", err)
	}
	if updateResult.Version != createResult.Version+1 {
		t.Fatalf("Expected version 3 after first update, got %d", updateResult.Version)
	}

	// Attempt update with stale version 1 (current is 2)
	staleName := "Stale"
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        createResult.ID,
		GivenName: &staleName,
		Version:   1, // Stale version
	})
	if err == nil {
		t.Fatal("Expected version conflict error for stale version update")
	}

	// Verify the person still has the name from the successful update
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if person.GivenName != "Jane" {
		t.Errorf("Person name = %s, want Jane (stale update should not have applied)", person.GivenName)
	}
}

func TestPersonConcurrentModificationScenario(t *testing.T) {
	// Simulates two concurrent updates to the same entity with the same base version
	// The second update should fail because the first one incremented the version
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Simulate two "concurrent" readers getting the same version
	baseVersion := createResult.Version // Both readers see version 1

	// First "concurrent" update succeeds
	name1 := "Alice"
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        createResult.ID,
		GivenName: &name1,
		Version:   baseVersion,
	})
	if err != nil {
		t.Fatalf("First concurrent update failed: %v", err)
	}

	// Second "concurrent" update with same base version should fail
	name2 := "Bob"
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        createResult.ID,
		GivenName: &name2,
		Version:   baseVersion, // Same stale version
	})
	if err == nil {
		t.Fatal("Expected version conflict error for second concurrent update")
	}

	// Verify only the first update was applied
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if person.GivenName != "Alice" {
		t.Errorf("Person name = %s, want Alice", person.GivenName)
	}
}

func TestPersonSequentialUpdatesSucceed(t *testing.T) {
	// Tests that sequential updates with correct version increments all succeed
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person (version 1)
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Sequential updates with correct versions
	updates := []struct {
		name            string
		expectedVersion int64
	}{
		{"Jane", 3},
		{"Alice", 4},
		{"Bob", 5},
	}

	currentVersion := createResult.Version
	for _, update := range updates {
		newName := update.name
		result, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{
			ID:        createResult.ID,
			GivenName: &newName,
			Version:   currentVersion,
		})
		if err != nil {
			t.Fatalf("Sequential update to %s failed: %v", update.name, err)
		}
		if result.Version != update.expectedVersion {
			t.Errorf("After update to %s: version = %d, want %d", update.name, result.Version, update.expectedVersion)
		}
		currentVersion = result.Version
	}

	// Verify final state
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if person.GivenName != "Bob" {
		t.Errorf("Final name = %s, want Bob", person.GivenName)
	}
	if person.Version != 5 {
		t.Errorf("Final version = %d, want 5", person.Version)
	}
}

func TestPersonDeleteVersionConflict(t *testing.T) {
	// Tests that deleting with a stale version fails
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Update person (version 1 -> 2)
	newName := "Jane"
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        createResult.ID,
		GivenName: &newName,
		Version:   createResult.Version,
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	// Attempt delete with stale version 1
	err = handler.DeletePerson(ctx, command.DeletePersonInput{
		ID:      createResult.ID,
		Version: 1, // Stale version
	})
	if err == nil {
		t.Fatal("Expected version conflict error for stale version delete")
	}

	// Verify person still exists
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if person == nil {
		t.Error("Person should still exist after failed delete")
	}
}

func TestPersonDeleteWithCorrectVersion(t *testing.T) {
	// Tests that delete succeeds with correct version after updates
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Update person (version 1 -> 2)
	newName := "Jane"
	updateResult, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        createResult.ID,
		GivenName: &newName,
		Version:   createResult.Version,
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	// Delete with correct version
	err = handler.DeletePerson(ctx, command.DeletePersonInput{
		ID:      createResult.ID,
		Version: updateResult.Version,
	})
	if err != nil {
		t.Fatalf("Delete with correct version failed: %v", err)
	}

	// Verify person is deleted
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if person != nil {
		t.Error("Person should be deleted")
	}
}

func TestPersonVersionConflictNoPartialState(t *testing.T) {
	// Tests that version conflict leaves no partial state changes
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person with initial values
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName:  "John",
		Surname:    "Doe",
		BirthPlace: "Boston",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Update to change values (version 1 -> 2)
	newPlace := "New York"
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:         createResult.ID,
		BirthPlace: command.Set(newPlace),
		Version:    createResult.Version,
	})
	if err != nil {
		t.Fatalf("First update failed: %v", err)
	}

	// Attempt update with stale version that would change multiple fields
	staleName := "Stale"
	stalePlace := "Chicago"
	staleNotes := "Should not appear"
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:         createResult.ID,
		GivenName:  &staleName,
		BirthPlace: command.Set(stalePlace),
		Notes:      command.Set(staleNotes),
		Version:    1, // Stale version
	})
	if err == nil {
		t.Fatal("Expected version conflict error")
	}

	// Verify no partial changes were applied
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if person.GivenName != "John" {
		t.Errorf("GivenName = %s, want John (no partial change)", person.GivenName)
	}
	if person.BirthPlace != "New York" {
		t.Errorf("BirthPlace = %s, want New York (from successful update)", person.BirthPlace)
	}
	if person.Notes != "" {
		t.Errorf("Notes = %s, want empty (stale update should not apply)", person.Notes)
	}
}

// TestUpdatePerson_ClearResearchStatus: a clear unsets the status rather than
// setting it to "unknown", and clearing an unset status is no change (#1359).
func TestUpdatePerson_ClearResearchStatus(t *testing.T) {
	ctx, _, readStore, handler := newTestHandler()
	created, err := handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", ResearchStatus: "probable"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}

	cleared, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{ID: created.ID,
		ResearchStatus: command.Clear[string](), Version: created.Version})
	if err != nil {
		t.Fatalf("UpdatePerson clear: %v", err)
	}
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, created.ID)
	if person.ResearchStatus != "" {
		t.Errorf("ResearchStatus = %q, want unset", person.ResearchStatus)
	}

	again, err := handler.UpdatePerson(ctx, command.UpdatePersonInput{ID: created.ID,
		ResearchStatus: command.Clear[string](), Version: cleared.Version})
	if err != nil {
		t.Fatalf("UpdatePerson clear again: %v", err)
	}
	if again.Version != cleared.Version {
		t.Errorf("version = %d, want %d: clearing an unset status is no change", again.Version, cleared.Version)
	}
}
