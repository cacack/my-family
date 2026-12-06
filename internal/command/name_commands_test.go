package command_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// createPersonWithoutNames records a person the way logs from before #1131 do,
// a PersonCreated with no NameAdded, so it has no names. CreatePerson always
// records a primary name now.
func createPersonWithoutNames(t *testing.T, eventStore repository.EventStore, readStore repository.ReadModelStore, given, surname string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	person := domain.NewPerson(given, surname)
	event := domain.NewPersonCreated(person)
	if err := eventStore.Append(ctx, person.ID, "Person", []domain.Event{event}, -1, repository.AppendScope{}); err != nil {
		t.Fatalf("append PersonCreated: %v", err)
	}
	if err := repository.NewProjector(readStore, nil).Project(ctx, event, 1, domain.MainBranchID); err != nil {
		t.Fatalf("project PersonCreated: %v", err)
	}
	return person.ID
}

func TestAddName_Success(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// First create a person
	personInput := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
		Gender:    "male",
	}
	personResult, err := handler.CreatePerson(ctx, personInput)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Add a name
	nameInput := command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "Johann",
		Surname:   "Doe",
		NameType:  "immigrant",
		IsPrimary: false,
	}
	result, err := handler.AddName(ctx, nameInput)
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	if result.PersonID != personResult.ID {
		t.Errorf("Expected PersonID %s, got %s", personResult.ID, result.PersonID)
	}
	if result.ID == uuid.Nil {
		t.Error("Expected non-nil ID")
	}
}

func TestAddName_FirstNameBecomesPrimary(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	personID := createPersonWithoutNames(t, eventStore, readStore, "John", "Doe")

	// Add first name - should become primary even if IsPrimary=false
	nameInput := command.AddNameInput{
		PersonID:  personID,
		GivenName: "John",
		Surname:   "Doe",
		NameType:  "birth",
		IsPrimary: false,
	}
	result, err := handler.AddName(ctx, nameInput)
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	if !result.IsPrimary {
		t.Error("First name should become primary")
	}
}

// TestAddName_FirstAlternateKeepsPersonName checks that adding a differing,
// non-primary name to a person with no names keeps the person's name: it is
// recorded as the primary name and the new name becomes an alternate (#1093).
func TestAddName_FirstAlternateKeepsPersonName(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	personID := createPersonWithoutNames(t, eventStore, readStore, "John", "Doe")
	result, err := handler.AddName(ctx, command.AddNameInput{
		PersonID:  personID,
		GivenName: "Jane",
		Surname:   "Married",
		NameType:  "married",
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}
	if result.IsPrimary {
		t.Error("an unmarked name differing from the person should stay an alternate")
	}

	person, err := readStore.GetPerson(ctx, domain.MainBranchID, personID)
	if err != nil || person == nil {
		t.Fatalf("GetPerson = %v, %v", person, err)
	}
	if person.GivenName != "John" || person.Surname != "Doe" {
		t.Errorf("person renamed to %s %s, want John Doe", person.GivenName, person.Surname)
	}
	names, err := readStore.GetPersonNames(ctx, domain.MainBranchID, personID)
	if err != nil || len(names) != 2 {
		t.Fatalf("names = %v, %v; want 2", names, err)
	}
	for _, n := range names {
		switch {
		case n.ID == result.ID && n.IsPrimary:
			t.Error("the added name should not be primary")
		case n.ID != result.ID && (!n.IsPrimary || n.GivenName != "John" || n.Surname != "Doe"):
			t.Errorf("recorded name = %+v, want primary John Doe", n)
		}
	}
}

// A surname-only person has a name, so its first unmarked alternate keeps it
// rather than renaming it (#1054).
func TestAddName_FirstAlternateKeepsSurnameOnlyName(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	personID := createPersonWithoutNames(t, eventStore, readStore, "", "Tudor")
	result, err := handler.AddName(ctx, command.AddNameInput{
		PersonID: personID,
		Surname:  "Tydder",
		NameType: "aka",
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}
	if result.IsPrimary {
		t.Error("an unmarked name differing from the person should stay an alternate")
	}
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, personID)
	if person.GivenName != "" || person.Surname != "Tudor" {
		t.Errorf("person renamed to %q %q, want \"\" \"Tudor\"", person.GivenName, person.Surname)
	}
}

func TestAddName_DemoteExistingPrimary(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	personInput := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
		Gender:    "male",
	}
	personResult, err := handler.CreatePerson(ctx, personInput)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Add first name (becomes primary)
	_, err = handler.AddName(ctx, command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "John",
		Surname:   "Doe",
		NameType:  "birth",
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	// Add second name as primary (should demote first)
	result, err := handler.AddName(ctx, command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "Johann",
		Surname:   "Doe",
		NameType:  "immigrant",
		IsPrimary: true,
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	if !result.IsPrimary {
		t.Error("New name should be primary")
	}
}

func TestAddName_PersonNotFound(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	nameInput := command.AddNameInput{
		PersonID:  uuid.New(), // Non-existent
		GivenName: "John",
		Surname:   "Doe",
		NameType:  "birth",
	}
	_, err := handler.AddName(ctx, nameInput)
	if err == nil {
		t.Fatal("Expected error for non-existent person")
	}
}

func TestAddName_InvalidInput(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person first
	personInput := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
		Gender:    "male",
	}
	personResult, err := handler.CreatePerson(ctx, personInput)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// A name with neither a given name nor a surname should fail
	nameInput := command.AddNameInput{
		PersonID: personResult.ID,
		NameType: "birth",
	}
	_, err = handler.AddName(ctx, nameInput)
	if !errors.Is(err, command.ErrInvalidInput) {
		t.Fatalf("AddName with no name parts error = %v, want ErrInvalidInput", err)
	}
}

func TestUpdateName_Success(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person and add a name
	personInput := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
		Gender:    "male",
	}
	personResult, err := handler.CreatePerson(ctx, personInput)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	nameResult, err := handler.AddName(ctx, command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "John",
		Surname:   "Doe",
		NameType:  "birth",
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	// Update the name
	newGiven := "Johnny"
	updateInput := command.UpdateNameInput{
		PersonID:  personResult.ID,
		NameID:    nameResult.ID,
		GivenName: &newGiven,
	}
	result, err := handler.UpdateName(ctx, updateInput)
	if err != nil {
		t.Fatalf("UpdateName failed: %v", err)
	}

	if result.ID != nameResult.ID {
		t.Errorf("Expected ID %s, got %s", nameResult.ID, result.ID)
	}
}

func TestUpdateName_SetAsPrimary(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	personInput := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
		Gender:    "male",
	}
	personResult, err := handler.CreatePerson(ctx, personInput)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Add primary name
	_, err = handler.AddName(ctx, command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "John",
		Surname:   "Doe",
		NameType:  "birth",
		IsPrimary: true,
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	// Add secondary name
	secondName, err := handler.AddName(ctx, command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "Johann",
		Surname:   "Doe",
		NameType:  "immigrant",
		IsPrimary: false,
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	// Update second name to be primary
	isPrimary := true
	result, err := handler.UpdateName(ctx, command.UpdateNameInput{
		PersonID:  personResult.ID,
		NameID:    secondName.ID,
		IsPrimary: &isPrimary,
	})
	if err != nil {
		t.Fatalf("UpdateName failed: %v", err)
	}

	if !result.IsPrimary {
		t.Error("Updated name should be primary")
	}
}

func TestUpdateName_NameNotFound(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	personInput := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
		Gender:    "male",
	}
	personResult, err := handler.CreatePerson(ctx, personInput)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	newGiven := "Johnny"
	_, err = handler.UpdateName(ctx, command.UpdateNameInput{
		PersonID:  personResult.ID,
		NameID:    uuid.New(), // Non-existent
		GivenName: &newGiven,
	})
	if err == nil {
		t.Fatal("Expected error for non-existent name")
	}
}

func TestUpdateName_PersonNotFound(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	newGiven := "Johnny"
	_, err := handler.UpdateName(ctx, command.UpdateNameInput{
		PersonID:  uuid.New(), // Non-existent
		NameID:    uuid.New(),
		GivenName: &newGiven,
	})
	if err == nil {
		t.Fatal("Expected error for non-existent person")
	}
}

func TestDeleteName_Success(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	personInput := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
		Gender:    "male",
	}
	personResult, err := handler.CreatePerson(ctx, personInput)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Add primary name
	_, err = handler.AddName(ctx, command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "John",
		Surname:   "Doe",
		NameType:  "birth",
		IsPrimary: true,
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	// Add secondary name
	secondName, err := handler.AddName(ctx, command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "Johann",
		Surname:   "Doe",
		NameType:  "immigrant",
		IsPrimary: false,
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	// Delete secondary name
	err = handler.DeleteName(ctx, command.DeleteNameInput{
		PersonID: personResult.ID,
		NameID:   secondName.ID,
	})
	if err != nil {
		t.Fatalf("DeleteName failed: %v", err)
	}
}

func TestDeleteName_CannotDeleteLast(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	personID := createPersonWithoutNames(t, eventStore, readStore, "John", "Doe")

	// Add one name
	nameResult, err := handler.AddName(ctx, command.AddNameInput{
		PersonID:  personID,
		GivenName: "John",
		Surname:   "Doe",
		NameType:  "birth",
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	// Try to delete the only name
	err = handler.DeleteName(ctx, command.DeleteNameInput{
		PersonID: personID,
		NameID:   nameResult.ID,
	})
	if err == nil {
		t.Fatal("Expected error when deleting last name")
	}
}

func TestDeleteName_CannotDeletePrimary(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	personInput := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
		Gender:    "male",
	}
	personResult, err := handler.CreatePerson(ctx, personInput)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Add primary name
	primaryName, err := handler.AddName(ctx, command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "John",
		Surname:   "Doe",
		NameType:  "birth",
		IsPrimary: true,
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	// Add secondary name
	_, err = handler.AddName(ctx, command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "Johann",
		Surname:   "Doe",
		NameType:  "immigrant",
		IsPrimary: false,
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	// Try to delete primary name
	err = handler.DeleteName(ctx, command.DeleteNameInput{
		PersonID: personResult.ID,
		NameID:   primaryName.ID,
	})
	if err == nil {
		t.Fatal("Expected error when deleting primary name")
	}
}

func TestDeleteName_PersonNotFound(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	err := handler.DeleteName(ctx, command.DeleteNameInput{
		PersonID: uuid.New(), // Non-existent
		NameID:   uuid.New(),
	})
	if err == nil {
		t.Fatal("Expected error for non-existent person")
	}
}

func TestDeleteName_NameNotFound(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	personInput := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
		Gender:    "male",
	}
	personResult, err := handler.CreatePerson(ctx, personInput)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Add a name first so there's at least one
	_, err = handler.AddName(ctx, command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "John",
		Surname:   "Doe",
		NameType:  "birth",
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	// Try to delete non-existent name
	err = handler.DeleteName(ctx, command.DeleteNameInput{
		PersonID: personResult.ID,
		NameID:   uuid.New(), // Non-existent
	})
	if err == nil {
		t.Fatal("Expected error for non-existent name")
	}
}

func TestAddName_WithAllFields(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	personInput := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
		Gender:    "male",
	}
	personResult, err := handler.CreatePerson(ctx, personInput)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Add name with all fields
	nameInput := command.AddNameInput{
		PersonID:      personResult.ID,
		GivenName:     "Johannes",
		Surname:       "von Doe",
		NamePrefix:    "Dr.",
		NameSuffix:    "Jr.",
		SurnamePrefix: "von",
		Nickname:      "Johnny",
		NameType:      "birth",
		IsPrimary:     true,
	}
	result, err := handler.AddName(ctx, nameInput)
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	if result.ID == uuid.Nil {
		t.Error("Expected non-nil ID")
	}
	if !result.IsPrimary {
		t.Error("Expected primary to be true")
	}
}

func TestUpdateName_AllFields(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person and add a name
	personInput := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
		Gender:    "male",
	}
	personResult, err := handler.CreatePerson(ctx, personInput)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	nameResult, err := handler.AddName(ctx, command.AddNameInput{
		PersonID:  personResult.ID,
		GivenName: "John",
		Surname:   "Doe",
		NameType:  "birth",
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}

	// Update all fields
	givenName := "Johannes"
	surname := "von Doe"
	namePrefix := "Dr."
	nameSuffix := "Jr."
	surnamePrefix := "von"
	nickname := "Johnny"
	nameType := "married"

	updateInput := command.UpdateNameInput{
		PersonID:      personResult.ID,
		NameID:        nameResult.ID,
		GivenName:     &givenName,
		Surname:       &surname,
		NamePrefix:    command.Set(namePrefix),
		NameSuffix:    command.Set(nameSuffix),
		SurnamePrefix: command.Set(surnamePrefix),
		Nickname:      command.Set(nickname),
		NameType:      &nameType,
	}
	result, err := handler.UpdateName(ctx, updateInput)
	if err != nil {
		t.Fatalf("UpdateName failed: %v", err)
	}

	if result.ID != nameResult.ID {
		t.Errorf("Expected ID %s, got %s", nameResult.ID, result.ID)
	}
}

// TestNameTypePhrase checks that AddName stores a name's type phrase, an
// UpdateName that leaves it out keeps it, and one that clears it drops it
// (#1983).
func TestNameTypePhrase(t *testing.T) {
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	ctx := context.Background()
	person, err := handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ann", Surname: "Example"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}
	added, err := handler.AddName(ctx, command.AddNameInput{
		PersonID: person.ID, GivenName: "Sister", Surname: "Mary", NameType: "other", NameTypePhrase: "Monastic name",
	})
	if err != nil {
		t.Fatalf("AddName: %v", err)
	}
	phrase := func() string {
		t.Helper()
		n, err := readStore.GetPersonName(ctx, domain.MainBranchID, added.ID)
		if err != nil || n == nil {
			t.Fatalf("GetPersonName = %v, %v", n, err)
		}
		return n.NameTypePhrase
	}
	if got := phrase(); got != "Monastic name" {
		t.Errorf("after AddName: phrase = %q, want %q", got, "Monastic name")
	}

	nickname := "Mae"
	if _, err := handler.UpdateName(ctx, command.UpdateNameInput{PersonID: person.ID, NameID: added.ID, Nickname: command.SetPtr(&nickname)}); err != nil {
		t.Fatalf("UpdateName: %v", err)
	}
	if got := phrase(); got != "Monastic name" {
		t.Errorf("after an update without it: phrase = %q, want %q", got, "Monastic name")
	}

	if _, err := handler.UpdateName(ctx, command.UpdateNameInput{PersonID: person.ID, NameID: added.ID, NameTypePhrase: command.Clear[string]()}); err != nil {
		t.Fatalf("UpdateName: %v", err)
	}
	if got := phrase(); got != "" {
		t.Errorf("after clearing: phrase = %q, want empty", got)
	}
}
