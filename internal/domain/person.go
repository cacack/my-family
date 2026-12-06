package domain

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Person represents an individual in the family tree.
type Person struct {
	ID             uuid.UUID      `json:"id"`
	GivenName      string         `json:"given_name"`
	Surname        string         `json:"surname"`
	NamePrefix     string         `json:"name_prefix,omitempty"`    // Dr., Rev., Sir (NPFX)
	NameSuffix     string         `json:"name_suffix,omitempty"`    // Jr., III, PhD (NSFX)
	SurnamePrefix  string         `json:"surname_prefix,omitempty"` // von, de, van (SPFX)
	Nickname       string         `json:"nickname,omitempty"`       // Informal name (NICK)
	NameType       NameType       `json:"name_type,omitempty"`      // birth, married, aka (TYPE)
	Gender         Gender         `json:"gender,omitempty"`
	BirthDate      *GenDate       `json:"birth_date,omitempty"`
	BirthPlace     string         `json:"birth_place,omitempty"`
	DeathDate      *GenDate       `json:"death_date,omitempty"`
	DeathPlace     string         `json:"death_place,omitempty"`
	Notes          string         `json:"notes,omitempty"`
	ResearchStatus ResearchStatus `json:"research_status,omitempty"` // Confidence level (GPS-compliant)
	GedcomXref     string         `json:"gedcom_xref,omitempty"`     // Original GEDCOM @XREF@ for round-trip
	Version        int64          `json:"version"`                   // Optimistic locking version
}

// PersonValidationError represents a validation error for a Person.
type PersonValidationError struct {
	Field   string
	Message string
}

func (e PersonValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// NewPerson creates a new Person with the given required fields.
func NewPerson(givenName, surname string) *Person {
	return &Person{
		ID:        uuid.New(),
		GivenName: givenName,
		Surname:   surname,
		Version:   1,
	}
}

// Validate checks if the person has valid data.
func (p *Person) Validate() error {
	var errs []error

	// Either name part may be empty: a source can record only a surname, or no
	// name at all. Creating a person still needs one (command.CreatePerson).
	if len(p.GivenName) > 100 {
		errs = append(errs, PersonValidationError{Field: "given_name", Message: "cannot exceed 100 characters"})
	}

	// Surname can be empty (historical records, royalty, single-name individuals)
	if len(p.Surname) > 100 {
		errs = append(errs, PersonValidationError{Field: "surname", Message: "cannot exceed 100 characters"})
	}

	// Gender validation
	if !p.Gender.IsValid() {
		errs = append(errs, PersonValidationError{Field: "gender", Message: fmt.Sprintf("invalid value: %s", p.Gender)})
	}

	// Research status validation
	if !p.ResearchStatus.IsValid() {
		errs = append(errs, PersonValidationError{Field: "research_status", Message: fmt.Sprintf("invalid value: %s", p.ResearchStatus)})
	}

	// Date validation
	if p.BirthDate != nil {
		if err := p.BirthDate.Validate(); err != nil {
			errs = append(errs, PersonValidationError{Field: "birth_date", Message: err.Error()})
		}
	}
	if p.DeathDate != nil {
		if err := p.DeathDate.Validate(); err != nil {
			errs = append(errs, PersonValidationError{Field: "death_date", Message: err.Error()})
		}
	}

	// Death date must be after or equal to birth date. Only dates with a year
	// can be ordered; a year-less date would compare as the zero time.
	if p.BirthDate != nil && p.DeathDate != nil && p.BirthDate.Year != nil && p.DeathDate.Year != nil {
		if p.DeathDate.Before(p.BirthDate) {
			errs = append(errs, PersonValidationError{Field: "death_date", Message: "cannot be before birth_date"})
		}
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// FullName returns the full name of the person.
func (p *Person) FullName() string {
	return JoinFullName(p.GivenName, p.Surname)
}

// JoinFullName joins a given name and surname with a single space, leaving no
// leading or trailing space when either part is empty. It is the rule for
// persons.full_name: the personFullNameExpr constants in repository/sqlite and
// repository/postgres must change with it. person_names.full_name follows
// JoinPersonName, which also folds in the prefixes and suffix.
func JoinFullName(givenName, surname string) string {
	switch {
	case surname == "":
		return givenName
	case givenName == "":
		return surname
	default:
		return givenName + " " + surname
	}
}

// SetBirthDate sets the birth date from a string.
func (p *Person) SetBirthDate(dateStr string) {
	if dateStr == "" {
		p.BirthDate = nil
		return
	}
	gd := ParseGenDate(dateStr)
	p.BirthDate = &gd
}

// SetDeathDate sets the death date from a string.
func (p *Person) SetDeathDate(dateStr string) {
	if dateStr == "" {
		p.DeathDate = nil
		return
	}
	gd := ParseGenDate(dateStr)
	p.DeathDate = &gd
}

// PersonName represents a name variant for a person (maiden, alias, immigrant, etc.).
type PersonName struct {
	ID             uuid.UUID `json:"id"`
	PersonID       uuid.UUID `json:"person_id"`
	GivenName      string    `json:"given_name"`
	Surname        string    `json:"surname,omitempty"`
	NamePrefix     string    `json:"name_prefix,omitempty"`      // Dr., Rev., Sir (NPFX)
	NameSuffix     string    `json:"name_suffix,omitempty"`      // Jr., III, PhD (NSFX)
	SurnamePrefix  string    `json:"surname_prefix,omitempty"`   // von, de, van (SPFX)
	Nickname       string    `json:"nickname,omitempty"`         // Informal name (NICK)
	NameType       NameType  `json:"name_type,omitempty"`        // birth, married, aka, immigrant, religious, professional, maiden, other
	NameTypePhrase string    `json:"name_type_phrase,omitempty"` // free-text description of the type, the GEDCOM 7.0 TYPE PHRASE (#1983)
	IsPrimary      bool      `json:"is_primary"`                 // Whether this is the display name
	Notes          string    `json:"notes,omitempty"`            // NOTEs under the GEDCOM NAME (#1165)
	GedcomValue    string    `json:"gedcom_value,omitempty"`     // GEDCOM NAME value it was imported with (#1850)
}

// PersonNameValidationError represents a validation error for a PersonName.
type PersonNameValidationError struct {
	Field   string
	Message string
}

func (e PersonNameValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// NewPersonName creates a new PersonName with the given required fields.
func NewPersonName(personID uuid.UUID, givenName, surname string) *PersonName {
	return &PersonName{
		ID:        uuid.New(),
		PersonID:  personID,
		GivenName: givenName,
		Surname:   surname,
	}
}

// Validate checks if the PersonName has valid data.
func (pn *PersonName) Validate() error {
	var errs []error

	// GivenName can be empty (a source may record only a surname)
	if len(pn.GivenName) > 100 {
		errs = append(errs, PersonNameValidationError{Field: "given_name", Message: "cannot exceed 100 characters"})
	}

	// Surname can be empty but cannot exceed 100 chars
	if len(pn.Surname) > 100 {
		errs = append(errs, PersonNameValidationError{Field: "surname", Message: "cannot exceed 100 characters"})
	}

	// NameType validation
	if !pn.NameType.IsValid() {
		errs = append(errs, PersonNameValidationError{Field: "name_type", Message: fmt.Sprintf("invalid value: %s", pn.NameType)})
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// FullName returns the name's full name; see JoinPersonName.
func (pn *PersonName) FullName() string {
	return JoinPersonName(pn.NamePrefix, pn.GivenName, pn.SurnamePrefix, pn.Surname, pn.NameSuffix)
}

// JoinPersonName is the rule for a person name's full name
// (person_names.full_name, on every read-model backend): name prefix, given
// name, surname prefix, surname and name suffix, in that order, joined by single
// spaces with empty parts skipped, so there is never a leading, trailing or
// doubled space. With only a given name and surname it equals JoinFullName.
func JoinPersonName(namePrefix, givenName, surnamePrefix, surname, nameSuffix string) string {
	parts := make([]string, 0, 5)
	for _, part := range []string{namePrefix, givenName, surnamePrefix, surname, nameSuffix} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " ")
}
