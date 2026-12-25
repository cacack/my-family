package command

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Common command errors.
var (
	ErrPersonNotFound    = errors.New("person not found")
	ErrVersionMismatch   = errors.New("version mismatch - person was modified")
	ErrPersonHasFamilies = errors.New("person is linked to families and cannot be deleted")
	ErrInvalidInput      = errors.New("invalid input")
)

// InvalidDateError is a newly entered date that was rejected, naming the
// field. It matches ErrInvalidInput and the underlying *domain.DateInputError
// with errors.Is and errors.As.
type InvalidDateError struct {
	Field string
	Err   error
}

func (e *InvalidDateError) Error() string {
	return fmt.Sprintf("%v: %s: %v", ErrInvalidInput, e.Field, e.Err)
}

func (e *InvalidDateError) Unwrap() []error { return []error{ErrInvalidInput, e.Err} }

// normalizeDateInput returns a newly entered date in the GEDCOM form it is
// stored in (see domain.NormalizeDateInput), or an *InvalidDateError. Only new
// input is checked, so a stored or imported date the parser can't read never
// blocks an unrelated edit.
func normalizeDateInput(field, value string) (string, error) {
	normalized, err := domain.NormalizeDateInput(value)
	if err != nil {
		return "", &InvalidDateError{Field: field, Err: err}
	}
	return normalized, nil
}

// recordChange is the per-field step of an Update* command for a text field:
// when input is not omitted and its new value (empty for a clear) differs
// from *field (which starts as the current value), it sets *field and records
// the new value under key in changes. A field equal to its current value is
// not a change (the edit form sends every field). A required field passes
// SetPtr of its pointer.
func recordChange[T ~string](changes map[string]any, key string, input Patch[string], field *T) {
	if v, ok := input.Change(); ok && T(v) != *field {
		*field = T(v)
		changes[key] = v
	}
}

// changedDate normalizes a date field's new input (see normalizeDateInput) and
// reports whether it differs from the current raw date. An input that is
// omitted or equal to the current text is not a change; a clear is the empty
// date.
func changedDate(field string, input Patch[string], current string) (string, bool, error) {
	v, ok := input.Change()
	if !ok || v == current {
		return "", false, nil
	}
	normalized, err := normalizeDateInput(field, v)
	if err != nil {
		return "", false, err
	}
	return normalized, normalized != current, nil
}

// CreatePersonInput contains the data for creating a new person.
type CreatePersonInput struct {
	GivenName      string
	Surname        string
	Gender         string
	BirthDate      string
	BirthPlace     string
	DeathDate      string
	DeathPlace     string
	Notes          string
	BirthNotes     string // the NOTEs on the birth (#1947)
	DeathNotes     string // the NOTEs on the death (#1947)
	ResearchStatus string
	// The birth and death place coordinates, each pair given together (#1604).
	BirthPlaceCoordinates CoordinatesPatch
	DeathPlaceCoordinates CoordinatesPatch
	LivingOverride        string // auto (or empty), living or deceased
	Private               bool   // creates the person private
}

// CreatePersonResult contains the result of creating a person.
type CreatePersonResult struct {
	ID      uuid.UUID
	Version int64
}

// errNameRequired rejects a create, or an update of a named person or name,
// that leaves neither a given name nor a surname.
var errNameRequired = fmt.Errorf("%w: given_name or surname is required", ErrInvalidInput)

// hasName reports whether a person or name has a given name or a surname.
// A part of only whitespace counts as empty, as it does in the web forms.
func hasName(givenName, surname string) bool {
	return strings.TrimSpace(givenName) != "" || strings.TrimSpace(surname) != ""
}

// checkNameKept enforces the update rule for names: an update may leave both
// parts empty only when they were already empty (an imported person with no
// NAME stays editable), never clear a name that had one. A rollback is exempt:
// it restores the given name and surname of the target version, even when both
// were empty (#1723).
func checkNameKept(beforeGiven, beforeSurname, afterGiven, afterSurname string) error {
	if hasName(beforeGiven, beforeSurname) && !hasName(afterGiven, afterSurname) {
		return errNameRequired
	}
	return nil
}

// preparePersonCreate validates input and builds a new Person aggregate along
// with its initial [PersonCreated, NameAdded] events without writing anything.
func preparePersonCreate(input CreatePersonInput) (*domain.Person, []domain.Event, error) {
	if !hasName(input.GivenName, input.Surname) {
		return nil, nil, errNameRequired
	}
	birthDate, err := normalizeDateInput("birth_date", input.BirthDate)
	if err != nil {
		return nil, nil, err
	}
	deathDate, err := normalizeDateInput("death_date", input.DeathDate)
	if err != nil {
		return nil, nil, err
	}
	birth, err := createdCoordinates("birth_place", input.BirthPlace, input.BirthPlaceCoordinates)
	if err != nil {
		return nil, nil, err
	}
	death, err := createdCoordinates("death_place", input.DeathPlace, input.DeathPlaceCoordinates)
	if err != nil {
		return nil, nil, err
	}
	livingOverride, err := parseLivingOverride(input.LivingOverride)
	if err != nil {
		return nil, nil, err
	}

	person := domain.NewPerson(input.GivenName, input.Surname)
	if input.Gender != "" {
		person.Gender = domain.Gender(input.Gender)
	}
	if birthDate != "" {
		person.SetBirthDate(birthDate)
	}
	if input.BirthPlace != "" {
		person.BirthPlace = input.BirthPlace
	}
	if deathDate != "" {
		person.SetDeathDate(deathDate)
	}
	if input.DeathPlace != "" {
		person.DeathPlace = input.DeathPlace
	}
	if input.Notes != "" {
		person.Notes = input.Notes
	}
	if input.ResearchStatus != "" {
		person.ResearchStatus = domain.ParseResearchStatus(input.ResearchStatus)
	}

	if err := person.Validate(); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	// A person's name is its primary name (docs/CONVENTIONS.md "Person Name and
	// Primary Name"), recorded with the person so its Names list is never
	// empty (#1131).
	primary := domain.NewPersonName(person.ID, person.GivenName, person.Surname)
	primary.IsPrimary = true
	// Place coordinates and event notes are not domain.Person fields, so they
	// are set on the event directly, as GEDCOM import does.
	created := domain.NewPersonCreated(person)
	created.BirthNotes, created.DeathNotes = input.BirthNotes, input.DeathNotes
	created.BirthPlaceLat, created.BirthPlaceLong, created.BirthPlaceOrigin = birth.Lat, birth.Long, birth.Origin
	created.DeathPlaceLat, created.DeathPlaceLong, created.DeathPlaceOrigin = death.Lat, death.Long, death.Origin
	created.Restriction = createdRestriction(input.Private)
	created.LivingOverride = livingOverride
	return person, []domain.Event{created, domain.NewNameAdded(primary)}, nil
}

// CreatePerson creates a new person record.
func (h *Handler) CreatePerson(ctx context.Context, input CreatePersonInput) (*CreatePersonResult, error) {
	person, events, err := preparePersonCreate(input)
	if err != nil {
		return nil, err
	}

	version, err := h.execute(ctx, person.ID.String(), "Person", events, -1)
	if err != nil {
		return nil, fmt.Errorf("executing create person command: %w", err)
	}

	return &CreatePersonResult{
		ID:      person.ID,
		Version: version,
	}, nil
}

// UpdatePersonInput contains the data for updating a person.
type UpdatePersonInput struct {
	ID             uuid.UUID
	GivenName      *string // cannot be null; "" stores an empty given name
	Surname        Patch[string]
	Gender         Patch[string]
	BirthDate      Patch[string]
	BirthPlace     Patch[string]
	DeathDate      Patch[string]
	DeathPlace     Patch[string]
	Notes          Patch[string]
	BirthNotes     Patch[string] // the NOTEs on the birth; a clear empties them (#1718)
	DeathNotes     Patch[string] // the NOTEs on the death; a clear empties them (#1718)
	ResearchStatus Patch[string]
	LivingOverride Patch[string] // auto (or a clear), living or deceased
	Private        *bool         // marks or unmarks the person private
	Version        int64         // Required for optimistic locking
	// The birth and death place coordinates, each pair set or cleared
	// together (#1604).
	BirthPlaceCoordinates CoordinatesPatch
	DeathPlaceCoordinates CoordinatesPatch
}

// UpdatePersonResult contains the result of updating a person.
type UpdatePersonResult struct {
	Version int64
}

// UpdatePerson updates an existing person record.
func (h *Handler) UpdatePerson(ctx context.Context, input UpdatePersonInput) (*UpdatePersonResult, error) {
	// Get current person from read model
	current, err := h.readStore.GetPerson(ctx, h.branchID, input.ID)
	if err != nil {
		return nil, fmt.Errorf("getting person: %w", err)
	}
	if current == nil {
		return nil, ErrPersonNotFound
	}

	// Check version for optimistic locking
	if current.Version != input.Version {
		return nil, repository.ErrConcurrencyConflict
	}

	// Build changes map. A field equal to its current value is not a change
	// (the edit form sends every field), so only differing fields are recorded.
	changes := make(map[string]any)

	// Apply and validate changes
	testPerson := &domain.Person{
		ID:             current.ID,
		GivenName:      current.GivenName,
		Surname:        current.Surname,
		Gender:         current.Gender,
		BirthPlace:     current.BirthPlace,
		DeathPlace:     current.DeathPlace,
		Notes:          current.Notes,
		ResearchStatus: current.ResearchStatus,
	}

	if current.BirthDateRaw != "" {
		bd := domain.ParseGenDate(current.BirthDateRaw)
		testPerson.BirthDate = &bd
	}
	if current.DeathDateRaw != "" {
		dd := domain.ParseGenDate(current.DeathDateRaw)
		testPerson.DeathDate = &dd
	}

	recordChange(changes, "given_name", SetPtr(input.GivenName), &testPerson.GivenName)
	recordChange(changes, "surname", input.Surname, &testPerson.Surname)
	recordChange(changes, "gender", input.Gender, &testPerson.Gender)
	birthDate, birthChanged, err := changedDate("birth_date", input.BirthDate, current.BirthDateRaw)
	if err != nil {
		return nil, err
	}
	if birthChanged {
		testPerson.SetBirthDate(birthDate)
		changes["birth_date"] = birthDate
	}
	recordChange(changes, "birth_place", input.BirthPlace, &testPerson.BirthPlace)
	deathDate, deathChanged, err := changedDate("death_date", input.DeathDate, current.DeathDateRaw)
	if err != nil {
		return nil, err
	}
	if deathChanged {
		testPerson.SetDeathDate(deathDate)
		changes["death_date"] = deathDate
	}
	recordChange(changes, "death_place", input.DeathPlace, &testPerson.DeathPlace)
	if err := recordPersonCoordinates(changes, input, current, testPerson); err != nil {
		return nil, err
	}
	recordChange(changes, "notes", keepSeparateNotes(input.Notes, current.Notes), &testPerson.Notes)
	birthNotes, deathNotes := current.BirthNotes, current.DeathNotes
	recordChange(changes, "birth_notes", keepSeparateNotes(input.BirthNotes, current.BirthNotes), &birthNotes)
	recordChange(changes, "death_notes", keepSeparateNotes(input.DeathNotes, current.DeathNotes), &deathNotes)
	// A clear leaves the status unset (""), recorded as nil: an empty string
	// in a stored event has always meant "unknown" (ParseResearchStatus).
	if input.ResearchStatus.Cleared() {
		if current.ResearchStatus != "" {
			testPerson.ResearchStatus = ""
			changes["research_status"] = nil
		}
	} else if status, ok := input.ResearchStatus.Value(); ok && domain.ParseResearchStatus(status) != current.ResearchStatus {
		testPerson.ResearchStatus = domain.ParseResearchStatus(status)
		changes["research_status"] = status
	}
	if err := recordLivingOverride(changes, input.LivingOverride, current.LivingOverride); err != nil {
		return nil, err
	}
	recordPrivate(changes, input.Private, current.Restriction)

	// No changes?
	if len(changes) == 0 {
		return &UpdatePersonResult{Version: current.Version}, nil
	}

	// Validate updated person
	if err := checkNameKept(current.GivenName, current.Surname, testPerson.GivenName, testPerson.Surname); err != nil {
		return nil, err
	}
	if err := testPerson.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	// Create event
	event := domain.NewPersonUpdated(input.ID, changes)

	// Execute command
	version, err := h.execute(ctx, input.ID.String(), "Person", []domain.Event{event}, input.Version)
	if err != nil {
		return nil, fmt.Errorf("executing update person command: %w", err)
	}

	return &UpdatePersonResult{Version: version}, nil
}

// recordPersonCoordinates validates and records the birth and death place
// coordinate pairs of an update (see recordCoordinates); updated holds the
// places as the update leaves them.
func recordPersonCoordinates(changes map[string]any, input UpdatePersonInput, current *repository.PersonReadModel, updated *domain.Person) error {
	if err := recordCoordinates(changes, "birth_place", current.BirthPlace, updated.BirthPlace, input.BirthPlaceCoordinates,
		placeCoordinates{current.BirthPlaceLat, current.BirthPlaceLong, current.BirthPlaceOrigin}); err != nil {
		return err
	}
	return recordCoordinates(changes, "death_place", current.DeathPlace, updated.DeathPlace, input.DeathPlaceCoordinates,
		placeCoordinates{current.DeathPlaceLat, current.DeathPlaceLong, current.DeathPlaceOrigin})
}

// DeletePersonInput contains the data for deleting a person.
type DeletePersonInput struct {
	ID      uuid.UUID
	Version int64
	Reason  string
}

// DeletePerson deletes a person record.
func (h *Handler) DeletePerson(ctx context.Context, input DeletePersonInput) error {
	// Get current person from read model
	current, err := h.readStore.GetPerson(ctx, h.branchID, input.ID)
	if err != nil {
		return fmt.Errorf("getting person: %w", err)
	}
	if current == nil {
		return ErrPersonNotFound
	}

	// Check version for optimistic locking
	if current.Version != input.Version {
		return repository.ErrConcurrencyConflict
	}

	// Check if person is linked to any families as partner
	families, err := h.readStore.GetFamiliesForPerson(ctx, h.branchID, input.ID)
	if err != nil {
		return fmt.Errorf("checking families for person: %w", err)
	}
	if len(families) > 0 {
		return ErrPersonHasFamilies
	}

	// Check if person is a child in any family
	childFamily, err := h.readStore.GetChildFamily(ctx, h.branchID, input.ID)
	if err != nil {
		return fmt.Errorf("getting child family: %w", err)
	}
	if childFamily != nil {
		return ErrPersonHasFamilies
	}

	// Deleting the person removes every association naming them, on either
	// side; a cited one would leave its citation behind (#1981).
	associations, err := h.readStore.ListAssociationsForPerson(ctx, h.branchID, input.ID)
	if err != nil {
		return fmt.Errorf("listing associations for person: %w", err)
	}
	for i := range associations {
		if err := h.checkAssociationUncited(ctx, &associations[i]); err != nil {
			return err
		}
	}

	// Create event
	event := domain.NewPersonDeleted(input.ID, input.Reason)

	// Execute command
	writes, err := h.ownerDeleteWrites(ctx, "person", streamWrite{
		streamID: input.ID, streamType: "Person", events: []domain.Event{event}, expectedVersion: input.Version,
	})
	if err != nil {
		return err
	}
	if _, err := h.executeStreams(ctx, writes...); err != nil {
		return fmt.Errorf("executing delete person command: %w", err)
	}
	return nil
}

// parseUUID parses a string to UUID.
func parseUUID(s string) (uuid.UUID, error) {
	return uuid.Parse(s)
}
