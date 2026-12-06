package domain

import (
	"slices"
	"strings"
)

// Address represents a structured GEDCOM address.
// This is an embedded struct used by LifeEvent (RESI events), Repository,
// and Submitter entities. It does not have its own ID or events.
type Address struct {
	Line1      string `json:"line1,omitempty"`       // ADR1
	Line2      string `json:"line2,omitempty"`       // ADR2
	Line3      string `json:"line3,omitempty"`       // ADR3
	City       string `json:"city,omitempty"`        // CITY
	State      string `json:"state,omitempty"`       // STAE
	PostalCode string `json:"postal_code,omitempty"` // POST
	Country    string `json:"country,omitempty"`     // CTRY
	Phone      string `json:"phone,omitempty"`       // PHON
	Email      string `json:"email,omitempty"`       // EMAIL
	Fax        string `json:"fax,omitempty"`         // FAX
	Website    string `json:"website,omitempty"`     // WWW
	// MorePhones, MoreEmails, MoreFaxes and MoreWebsites are the PHON, EMAIL,
	// FAX and WWW values after the first, in order (#1982). Older addresses
	// have none.
	MorePhones   []string `json:"more_phones,omitempty"`
	MoreEmails   []string `json:"more_emails,omitempty"`
	MoreFaxes    []string `json:"more_faxes,omitempty"`
	MoreWebsites []string `json:"more_websites,omitempty"`
}

// String returns a single-line representation of the address.
// Components are joined with ", " in the order: lines, city, state, postal code, country.
func (a *Address) String() string {
	if a == nil {
		return ""
	}

	var parts []string

	// Address lines
	if a.Line1 != "" {
		parts = append(parts, a.Line1)
	}
	if a.Line2 != "" {
		parts = append(parts, a.Line2)
	}
	if a.Line3 != "" {
		parts = append(parts, a.Line3)
	}

	// City, State PostalCode format (common US format)
	cityStatePart := ""
	if a.City != "" {
		cityStatePart = a.City
	}
	if a.State != "" {
		if cityStatePart != "" {
			cityStatePart += ", " + a.State
		} else {
			cityStatePart = a.State
		}
	}
	if a.PostalCode != "" {
		if cityStatePart != "" {
			cityStatePart += " " + a.PostalCode
		} else {
			cityStatePart = a.PostalCode
		}
	}
	if cityStatePart != "" {
		parts = append(parts, cityStatePart)
	}

	// Country
	if a.Country != "" {
		parts = append(parts, a.Country)
	}

	return strings.Join(parts, ", ")
}

// IsEmpty returns true if all fields are empty.
func (a *Address) IsEmpty() bool {
	if a == nil {
		return true
	}
	return a.Line1 == "" &&
		a.Line2 == "" &&
		a.Line3 == "" &&
		a.City == "" &&
		a.State == "" &&
		a.PostalCode == "" &&
		a.Country == "" &&
		a.Phone == "" &&
		a.Email == "" &&
		a.Fax == "" &&
		a.Website == "" &&
		len(a.MorePhones) == 0 &&
		len(a.MoreEmails) == 0 &&
		len(a.MoreFaxes) == 0 &&
		len(a.MoreWebsites) == 0
}

// Equal reports whether a and b hold the same values; nil equals only nil.
func (a *Address) Equal(b *Address) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Line1 == b.Line1 && a.Line2 == b.Line2 && a.Line3 == b.Line3 &&
		a.City == b.City && a.State == b.State && a.PostalCode == b.PostalCode && a.Country == b.Country &&
		slices.Equal(a.Phones(), b.Phones()) && slices.Equal(a.Emails(), b.Emails()) &&
		slices.Equal(a.Faxes(), b.Faxes()) && slices.Equal(a.Websites(), b.Websites())
}

// Phones returns every phone number: Phone, then MorePhones.
func (a *Address) Phones() []string { return withMore(a.Phone, a.MorePhones) }

// Emails returns every email address: Email, then MoreEmails.
func (a *Address) Emails() []string { return withMore(a.Email, a.MoreEmails) }

// Faxes returns every fax number: Fax, then MoreFaxes.
func (a *Address) Faxes() []string { return withMore(a.Fax, a.MoreFaxes) }

// Websites returns every website: Website, then MoreWebsites.
func (a *Address) Websites() []string { return withMore(a.Website, a.MoreWebsites) }

// withMore returns first, unless empty, followed by more.
func withMore(first string, more []string) []string {
	var all []string
	if first != "" {
		all = append(all, first)
	}
	return append(all, more...)
}

// SetContacts sets the address's phone numbers, email addresses, fax numbers
// and websites: the first of each in Phone, Email, Fax and Website, the rest
// in MorePhones, MoreEmails, MoreFaxes and MoreWebsites.
func (a *Address) SetContacts(phones, emails, faxes, websites []string) {
	a.Phone, a.MorePhones = splitFirst(phones)
	a.Email, a.MoreEmails = splitFirst(emails)
	a.Fax, a.MoreFaxes = splitFirst(faxes)
	a.Website, a.MoreWebsites = splitFirst(websites)
}

// splitFirst returns the first of values and the rest, nil when there are
// none.
func splitFirst(values []string) (string, []string) {
	if len(values) == 0 {
		return "", nil
	}
	if len(values) == 1 {
		return values[0], nil
	}
	return values[0], slices.Clone(values[1:])
}

// StreetAddress returns the address lines joined with newlines, so
// Repository.GetAddress can split them back into lines.
func (a *Address) StreetAddress() string {
	if a == nil {
		return ""
	}

	var lines []string
	if a.Line1 != "" {
		lines = append(lines, a.Line1)
	}
	if a.Line2 != "" {
		lines = append(lines, a.Line2)
	}
	if a.Line3 != "" {
		lines = append(lines, a.Line3)
	}

	return strings.Join(lines, "\n")
}
