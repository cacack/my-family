package domain_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/cacack/my-family/internal/domain"
)

// SetContacts keeps the first of each contact in its single field and the
// rest in its More field, and the getters give every value back in order
// (#1982).
func TestAddress_SetContacts(t *testing.T) {
	var a domain.Address
	a.SetContacts([]string{"p1", "p2", "p3"}, []string{"e1"}, nil, []string{"w1", "w2"})
	if a.Phone != "p1" || !slices.Equal(a.MorePhones, []string{"p2", "p3"}) || a.Email != "e1" || a.MoreEmails != nil ||
		a.Fax != "" || a.MoreFaxes != nil || a.Website != "w1" || !slices.Equal(a.MoreWebsites, []string{"w2"}) {
		t.Fatalf("SetContacts gave %+v", a)
	}
	for _, tc := range []struct {
		name      string
		got, want []string
	}{
		{"Phones", a.Phones(), []string{"p1", "p2", "p3"}},
		{"Emails", a.Emails(), []string{"e1"}},
		{"Faxes", a.Faxes(), nil},
		{"Websites", a.Websites(), []string{"w1", "w2"}},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Errorf("%s() = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
	if a.IsEmpty() {
		t.Error("IsEmpty() = true for an address with contacts")
	}
	if (&domain.Address{MoreFaxes: []string{"f2"}}).IsEmpty() {
		t.Error("IsEmpty() = true for an address with only a later fax")
	}
}

// Equal compares every field, the later contacts among them; nil equals only
// nil (#1982).
func TestAddress_Equal(t *testing.T) {
	a := &domain.Address{Line1: "1 Main St", City: "Springfield", Email: "e1", MoreEmails: []string{"e2"}}
	same := &domain.Address{Line1: "1 Main St", City: "Springfield", Email: "e1", MoreEmails: []string{"e2"}}
	if !a.Equal(same) {
		t.Errorf("%+v != %+v", a, same)
	}
	for _, other := range []*domain.Address{
		nil,
		{Line1: "1 Main St", City: "Springfield", Email: "e1"},
		{Line1: "1 Main St", City: "Shelbyville", Email: "e1", MoreEmails: []string{"e2"}},
		{Line1: "1 Main St", City: "Springfield", Email: "e1", MoreEmails: []string{"e3"}},
	} {
		if a.Equal(other) {
			t.Errorf("%+v == %+v", a, other)
		}
	}
	var none *domain.Address
	if !none.Equal(nil) {
		t.Error("nil != nil")
	}
}

// An address stored before the later contacts existed reads with none, and
// one with them reads them back (#1982).
func TestAddress_JSONContacts(t *testing.T) {
	var old domain.Address
	if err := json.Unmarshal([]byte(`{"line1":"1 Main St","email":"e1"}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.Email != "e1" || old.MoreEmails != nil || !slices.Equal(old.Emails(), []string{"e1"}) {
		t.Errorf("old JSON read as %+v", old)
	}
	want := domain.Address{Phone: "p1", MorePhones: []string{"p2"}, Website: "w1", MoreWebsites: []string{"w2"}}
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got domain.Address
	if err := json.Unmarshal(data, &got); err != nil || !got.Equal(&want) {
		t.Errorf("JSON %s read as %+v, %v; want %+v", data, got, err, want)
	}
}
