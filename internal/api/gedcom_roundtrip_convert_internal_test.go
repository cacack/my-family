package api

import (
	"slices"
	"testing"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
)

// An address's later contacts reach the API and come back from it, and an
// address with none sends none (#1982).
func TestConvertAddress_MoreContacts(t *testing.T) {
	want := &domain.Address{
		Phone: "p1", MorePhones: []string{"p2"}, Email: "e1", MoreEmails: []string{"e2", "e3"},
		Fax: "f1", MoreFaxes: []string{"f2"}, Website: "w1", MoreWebsites: []string{"w2"},
	}
	out := convertDomainAddressToGenerated(want)
	if out.MoreEmails == nil || !slices.Equal(*out.MoreEmails, want.MoreEmails) {
		t.Errorf("more_emails = %v, want %v", out.MoreEmails, want.MoreEmails)
	}
	if got := convertGeneratedAddressToDomain(out); !got.Equal(want) {
		t.Errorf("address came back as %+v, want %+v", got, want)
	}
	if out := convertDomainAddressToGenerated(&domain.Address{Phone: "p1"}); out.MorePhones != nil {
		t.Errorf("more_phones = %v for an address with one phone, want none", *out.MorePhones)
	}
}

// An ordinance's notes reach the API (#1982).
func TestConvertLDSOrdinance_Notes(t *testing.T) {
	out := convertQueryLDSOrdinanceToGenerated(query.LDSOrdinance{Type: domain.LDSBaptism, Notes: "An ordinance note"})
	if out.Notes == nil || *out.Notes != "An ordinance note" {
		t.Errorf("notes = %v, want %q", out.Notes, "An ordinance note")
	}
	if out := convertQueryLDSOrdinanceToGenerated(query.LDSOrdinance{Type: domain.LDSBaptism}); out.Notes != nil {
		t.Errorf("notes = %q for an ordinance with none, want none", *out.Notes)
	}
}
