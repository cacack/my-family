package domain

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Repository represents a physical or digital location where source documents are stored.
// This maps to GEDCOM REPO records and supports GPS-compliant source documentation.
type Repository struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	StreetAddress string    `json:"street_address,omitempty"` // Renamed from Address to avoid conflict
	City          string    `json:"city,omitempty"`
	State         string    `json:"state,omitempty"`
	PostalCode    string    `json:"postal_code,omitempty"`
	Country       string    `json:"country,omitempty"`
	Phone         string    `json:"phone,omitempty"`
	Email         string    `json:"email,omitempty"`
	Fax           string    `json:"fax,omitempty"`
	Website       string    `json:"website,omitempty"`
	Notes         string    `json:"notes,omitempty"`
	GedcomXref    string    `json:"gedcom_xref,omitempty"` // Original GEDCOM @XREF@ for round-trip
	Version       int64     `json:"version"`               // Optimistic locking version
	// MorePhones, MoreEmails, MoreFaxes and MoreWebsites are the values after
	// the first, as in Address (#2002).
	MorePhones   []string `json:"more_phones,omitempty"`
	MoreEmails   []string `json:"more_emails,omitempty"`
	MoreFaxes    []string `json:"more_faxes,omitempty"`
	MoreWebsites []string `json:"more_websites,omitempty"`
}

// RepositoryValidationError represents a validation error for a Repository.
type RepositoryValidationError struct {
	Field   string
	Message string
}

func (e RepositoryValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// NewRepository creates a new Repository with the given name.
func NewRepository(name string) *Repository {
	return &Repository{
		ID:      uuid.New(),
		Name:    name,
		Version: 1,
	}
}

// Validate checks if the repository has valid data.
func (r *Repository) Validate() error {
	var errs []error

	// Required fields
	if r.Name == "" {
		errs = append(errs, RepositoryValidationError{Field: "name", Message: "cannot be empty"})
	}
	if len(r.Name) > 200 {
		errs = append(errs, RepositoryValidationError{Field: "name", Message: "cannot exceed 200 characters"})
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// FullAddress returns a formatted address string.
func (r *Repository) FullAddress() string {
	parts := []string{}
	if r.StreetAddress != "" {
		parts = append(parts, strings.ReplaceAll(r.StreetAddress, "\n", ", "))
	}
	if r.City != "" {
		parts = append(parts, r.City)
	}
	if r.State != "" {
		parts = append(parts, r.State)
	}
	if r.PostalCode != "" {
		parts = append(parts, r.PostalCode)
	}
	if r.Country != "" {
		parts = append(parts, r.Country)
	}

	result := ""
	for i, part := range parts {
		if i > 0 {
			result += ", "
		}
		result += part
	}
	return result
}

// GetAddress returns an Address struct representation of this repository's address fields.
// StreetAddress's lines fill Line1-Line3 and Line3 keeps any further lines.
// A street address without newlines (one stored before #1980, joined with
// ", ") stays whole in Line1.
func (r *Repository) GetAddress() *Address {
	lines := append(strings.SplitN(r.StreetAddress, "\n", 3), "", "") // pad so Line1-Line3 can be indexed
	addr := &Address{
		Line1:        lines[0],
		Line2:        lines[1],
		Line3:        lines[2],
		City:         r.City,
		State:        r.State,
		PostalCode:   r.PostalCode,
		Country:      r.Country,
		Phone:        r.Phone,
		Email:        r.Email,
		Fax:          r.Fax,
		Website:      r.Website,
		MorePhones:   r.MorePhones,
		MoreEmails:   r.MoreEmails,
		MoreFaxes:    r.MoreFaxes,
		MoreWebsites: r.MoreWebsites,
	}
	if addr.IsEmpty() {
		return nil
	}
	return addr
}

// SetContacts sets the repository's phone numbers, email addresses, fax
// numbers and websites, as Address.SetContacts does.
func (r *Repository) SetContacts(phones, emails, faxes, websites []string) {
	r.Phone, r.MorePhones = splitFirst(phones)
	r.Email, r.MoreEmails = splitFirst(emails)
	r.Fax, r.MoreFaxes = splitFirst(faxes)
	r.Website, r.MoreWebsites = splitFirst(websites)
}

// SetAddress sets the repository's address fields from an Address struct.
func (r *Repository) SetAddress(addr *Address) {
	if addr == nil {
		return
	}
	r.StreetAddress = addr.StreetAddress()
	r.City = addr.City
	r.State = addr.State
	r.PostalCode = addr.PostalCode
	r.Country = addr.Country
	r.Phone = addr.Phone
	r.Email = addr.Email
	r.Fax = addr.Fax
	r.Website = addr.Website
	r.MorePhones = addr.MorePhones
	r.MoreEmails = addr.MoreEmails
	r.MoreFaxes = addr.MoreFaxes
	r.MoreWebsites = addr.MoreWebsites
}
