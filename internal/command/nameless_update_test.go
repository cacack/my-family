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

// An update may leave both name parts empty only when they already were (an
// imported person with no NAME stays editable); it may not make a named
// person nameless (#1709).
func TestUpdatePerson_NamelessRule(t *testing.T) {
	empty := ""
	blank := "  "
	tests := []struct {
		name           string
		given, surname string
		input          command.UpdatePersonInput
		wantInvalid    bool
		wantGiven      string
		wantSurname    string
	}{
		{
			name: "named person cleared of both parts", given: "John", surname: "Doe",
			input:       command.UpdatePersonInput{GivenName: &empty, Surname: command.Set(empty)},
			wantInvalid: true, wantGiven: "John", wantSurname: "Doe",
		},
		{
			name: "given-name-only person cleared of its given name", given: "Madonna",
			input:       command.UpdatePersonInput{GivenName: &empty},
			wantInvalid: true, wantGiven: "Madonna",
		},
		{
			name: "named person cleared of its given name keeps the surname", given: "John", surname: "Doe",
			input:     command.UpdatePersonInput{GivenName: &empty},
			wantGiven: "", wantSurname: "Doe",
		},
		{
			name:  "nameless person edited and left nameless",
			input: command.UpdatePersonInput{GivenName: &empty, Surname: command.Set(empty), Notes: command.Set("No name in the source")},
		},
		{
			name: "named person set to whitespace in both parts", given: "John", surname: "Doe",
			input:       command.UpdatePersonInput{GivenName: &blank, Surname: command.Set(blank)},
			wantInvalid: true, wantGiven: "John", wantSurname: "Doe",
		},
		{
			name:      "nameless person left whitespace-only",
			input:     command.UpdatePersonInput{GivenName: &blank, Surname: command.Set(blank)},
			wantGiven: blank, wantSurname: blank,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eventStore := memory.NewEventStore()
			readStore := memory.NewReadModelStore()
			handler := command.NewHandler(eventStore, readStore)
			ctx := context.Background()

			id := createPersonWithoutNames(t, eventStore, readStore, tt.given, tt.surname)
			input := tt.input
			input.ID = id
			input.Version = 1
			_, err := handler.UpdatePerson(ctx, input)
			if tt.wantInvalid {
				if !errors.Is(err, command.ErrInvalidInput) {
					t.Fatalf("UpdatePerson error = %v, want ErrInvalidInput", err)
				}
			} else if err != nil {
				t.Fatalf("UpdatePerson failed: %v", err)
			}

			got, _ := readStore.GetPerson(ctx, domain.MainBranchID, id)
			if got.GivenName != tt.wantGiven || got.Surname != tt.wantSurname {
				t.Errorf("name = %q/%q, want %q/%q", got.GivenName, got.Surname, tt.wantGiven, tt.wantSurname)
			}
		})
	}
}

// addNameDirectly records a NameAdded without AddName's validation, as an
// import of `1 NAME //` can leave a name with neither part.
func addNameDirectly(t *testing.T, eventStore repository.EventStore, readStore repository.ReadModelStore, personID uuid.UUID, given, surname string, primary bool) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	person, err := readStore.GetPerson(ctx, domain.MainBranchID, personID)
	if err != nil || person == nil {
		t.Fatalf("get person: %v", err)
	}
	pn := domain.NewPersonName(personID, given, surname)
	pn.IsPrimary = primary
	event := domain.NewNameAdded(pn)
	if err := eventStore.Append(ctx, personID, "Person", []domain.Event{event}, person.Version, repository.AppendScope{}); err != nil {
		t.Fatalf("append NameAdded: %v", err)
	}
	if err := repository.NewProjector(readStore, nil).Project(ctx, event, person.Version+1, domain.MainBranchID); err != nil {
		t.Fatalf("project NameAdded: %v", err)
	}
	return pn.ID
}

func TestUpdateName_NamelessRule(t *testing.T) {
	empty := ""
	blank := "  "
	notes := "No name in the source"
	tests := []struct {
		name           string
		given, surname string
		input          command.UpdateNameInput
		wantInvalid    bool
		wantGiven      string
		wantSurname    string
	}{
		{
			name: "named name cleared of both parts", given: "John", surname: "Doe",
			input:       command.UpdateNameInput{GivenName: &empty, Surname: &empty},
			wantInvalid: true, wantGiven: "John", wantSurname: "Doe",
		},
		{
			name: "named name cleared of its given name keeps the surname", given: "John", surname: "Doe",
			input:       command.UpdateNameInput{GivenName: &empty},
			wantSurname: "Doe",
		},
		{
			name:  "nameless name edited and left nameless",
			input: command.UpdateNameInput{GivenName: &empty, Surname: &empty, Notes: command.Set(notes)},
		},
		{
			name: "named name set to whitespace in both parts", given: "John", surname: "Doe",
			input:       command.UpdateNameInput{GivenName: &blank, Surname: &blank},
			wantInvalid: true, wantGiven: "John", wantSurname: "Doe",
		},
		{
			name:      "nameless name left whitespace-only",
			input:     command.UpdateNameInput{GivenName: &blank, Surname: &blank},
			wantGiven: blank, wantSurname: blank,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eventStore := memory.NewEventStore()
			readStore := memory.NewReadModelStore()
			handler := command.NewHandler(eventStore, readStore)
			ctx := context.Background()

			personID := createPersonWithoutNames(t, eventStore, readStore, tt.given, tt.surname)
			nameID := addNameDirectly(t, eventStore, readStore, personID, tt.given, tt.surname, true)
			input := tt.input
			input.PersonID = personID
			input.NameID = nameID
			_, err := handler.UpdateName(ctx, input)
			if tt.wantInvalid {
				if !errors.Is(err, command.ErrInvalidInput) {
					t.Fatalf("UpdateName error = %v, want ErrInvalidInput", err)
				}
			} else if err != nil {
				t.Fatalf("UpdateName failed: %v", err)
			}

			got, _ := readStore.GetPersonName(ctx, domain.MainBranchID, nameID)
			if got.GivenName != tt.wantGiven || got.Surname != tt.wantSurname {
				t.Errorf("name = %q/%q, want %q/%q", got.GivenName, got.Surname, tt.wantGiven, tt.wantSurname)
			}
		})
	}
}

// Making a nameless alternate name primary would copy its empty parts onto a
// named person, so it is refused like clearing the person's name (#1709).
func TestUpdateName_PromotingNamelessNameKeepsPersonNamed(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	personID := createPersonWithoutNames(t, eventStore, readStore, "John", "Doe")
	addNameDirectly(t, eventStore, readStore, personID, "John", "Doe", true)
	namelessID := addNameDirectly(t, eventStore, readStore, personID, "", "", false)

	primary := true
	_, err := handler.UpdateName(ctx, command.UpdateNameInput{PersonID: personID, NameID: namelessID, IsPrimary: &primary})
	if !errors.Is(err, command.ErrInvalidInput) {
		t.Fatalf("UpdateName error = %v, want ErrInvalidInput", err)
	}
	got, _ := readStore.GetPerson(ctx, domain.MainBranchID, personID)
	if got.GivenName != "John" || got.Surname != "Doe" {
		t.Errorf("person name = %q/%q, want John/Doe", got.GivenName, got.Surname)
	}
}

// A rollback is exempt from the nameless-update rule: it restores
// the given name and surname of the target version, so a person rolled back to a
// version from before they were named has no name again (#1723). A name row added
// since is kept, with its given name and surname cleared to agree.
func TestRollbackPerson_ToBeforeNamed(t *testing.T) {
	given := "Jane"
	surname := "Roe"
	nameByUpdate := func(ctx context.Context, h *command.Handler, id uuid.UUID) error {
		_, err := h.UpdatePerson(ctx, command.UpdatePersonInput{ID: id, GivenName: &given, Surname: command.Set(surname), Version: 1})
		return err
	}
	nameByPrimaryName := func(ctx context.Context, h *command.Handler, id uuid.UUID) error {
		_, err := h.AddName(ctx, command.AddNameInput{PersonID: id, GivenName: given, Surname: surname, IsPrimary: true})
		return err
	}
	tests := []struct {
		name        string
		nameThem    func(ctx context.Context, h *command.Handler, id uuid.UUID) error
		deleteFirst bool
		wantNames   int // name rows left, all primary and nameless
	}{
		{name: "named by editing the person", nameThem: nameByUpdate},
		{name: "named by adding a primary name", nameThem: nameByPrimaryName, wantNames: 1},
		{name: "named, then deleted", nameThem: nameByUpdate, deleteFirst: true},
		{name: "named by adding a primary name, then deleted", nameThem: nameByPrimaryName, deleteFirst: true, wantNames: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eventStore := memory.NewEventStore()
			readStore := memory.NewReadModelStore()
			handler := command.NewHandler(eventStore, readStore)
			ctx := context.Background()

			id := createPersonWithoutNames(t, eventStore, readStore, "", "")
			if err := tt.nameThem(ctx, handler, id); err != nil {
				t.Fatalf("name the person: %v", err)
			}
			named, err := readStore.GetPerson(ctx, domain.MainBranchID, id)
			if err != nil || named == nil {
				t.Fatalf("get named person: %v", err)
			}
			if named.GivenName != given || named.Surname != surname {
				t.Fatalf("name before rollback = %q/%q, want %q/%q", named.GivenName, named.Surname, given, surname)
			}
			if tt.deleteFirst {
				if err := handler.DeletePerson(ctx, command.DeletePersonInput{ID: id, Version: named.Version}); err != nil {
					t.Fatalf("DeletePerson failed: %v", err)
				}
			}

			if _, err := handler.RollbackPerson(ctx, id, 1); err != nil {
				t.Fatalf("RollbackPerson failed: %v", err)
			}

			got, err := readStore.GetPerson(ctx, domain.MainBranchID, id)
			if err != nil || got == nil {
				t.Fatalf("get person after rollback: %v", err)
			}
			if got.GivenName != "" || got.Surname != "" || got.FullName != "" {
				t.Errorf("name = %q/%q (full %q), want none", got.GivenName, got.Surname, got.FullName)
			}
			names, err := readStore.GetPersonNames(ctx, domain.MainBranchID, id)
			if err != nil {
				t.Fatalf("GetPersonNames failed: %v", err)
			}
			if len(names) != tt.wantNames {
				t.Errorf("got %d name rows, want %d", len(names), tt.wantNames)
			}
			for _, n := range names {
				if !n.IsPrimary || n.GivenName != "" || n.Surname != "" {
					t.Errorf("name row = %q/%q (primary %v), want a primary name that agrees with the nameless person", n.GivenName, n.Surname, n.IsPrimary)
				}
			}
		})
	}
}
