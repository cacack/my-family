package repository_test

import (
	"context"
	"testing"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// TestProjector_NameKeepsGedcomValueWhilePartsUnchanged checks, on every
// backend, that a name keeps the GEDCOM NAME value it was imported with until
// one of its parts changes (#1850): an update to its notes keeps it, and an
// edit to a part, or a rename of the person through its primary name, drops
// it, since it no longer spells the name.
func TestProjector_NameKeepsGedcomValueWhilePartsUnchanged(t *testing.T) {
	const value = "John Quincy /Example-Sample/"
	tests := []struct {
		name   string
		change func(person *domain.Person, pn domain.PersonName) domain.Event
		want   string
	}{
		{"notes updated", func(_ *domain.Person, pn domain.PersonName) domain.Event {
			pn.Notes = "A note"
			return domain.NewNameUpdated(&pn)
		}, value},
		{"demoted from primary", func(_ *domain.Person, pn domain.PersonName) domain.Event {
			pn.IsPrimary = false
			return domain.NewNameUpdated(&pn)
		}, value},
		{"surname edited", func(_ *domain.Person, pn domain.PersonName) domain.Event {
			pn.Surname = "Sample"
			return domain.NewNameUpdated(&pn)
		}, ""},
		{"suffix edited", func(_ *domain.Person, pn domain.PersonName) domain.Event {
			pn.NameSuffix = "Jr."
			return domain.NewNameUpdated(&pn)
		}, ""},
		{"person renamed", func(person *domain.Person, _ domain.PersonName) domain.Event {
			return domain.NewPersonUpdated(person.ID, map[string]any{"given_name": "Jack"})
		}, ""},
	}
	for backend, open := range fullNameStores() {
		t.Run(backend, func(t *testing.T) {
			readStore := open(t)
			ctx := context.Background()
			projector := repository.NewProjector(readStore, nil)
			project := func(t *testing.T, event domain.Event, version int64) {
				t.Helper()
				if err := projector.Project(ctx, event, version, domain.MainBranchID); err != nil {
					t.Fatalf("Project %s: %v", event.EventType(), err)
				}
			}
			gedcomValue := func(t *testing.T, pn *domain.PersonName) string {
				t.Helper()
				got, err := readStore.GetPersonName(ctx, domain.MainBranchID, pn.ID)
				if err != nil || got == nil {
					t.Fatalf("GetPersonName = %v, %v", got, err)
				}
				return got.GedcomValue
			}

			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					person := domain.NewPerson("John Quincy", "Example")
					pn := domain.NewPersonName(person.ID, "John Quincy", "Example")
					pn.IsPrimary = true
					pn.GedcomValue = value
					project(t, domain.NewPersonCreated(person), 1)
					project(t, domain.NewNameAdded(pn), 2)
					if got := gedcomValue(t, pn); got != value {
						t.Fatalf("GedcomValue after NameAdded = %q, want %q", got, value)
					}

					project(t, tt.change(person, *pn), 3)
					if got := gedcomValue(t, pn); got != tt.want {
						t.Errorf("GedcomValue = %q, want %q", got, tt.want)
					}
				})
			}
		})
	}
}

// TestProjector_NameTypePhrase checks, on every backend, that a name's type
// phrase is stored by NameAdded, changed by NameUpdated and cleared by one
// without it (#1983).
func TestProjector_NameTypePhrase(t *testing.T) {
	for backend, open := range fullNameStores() {
		t.Run(backend, func(t *testing.T) {
			readStore := open(t)
			ctx := context.Background()
			projector := repository.NewProjector(readStore, nil)
			person := domain.NewPerson("Ann", "Example")
			pn := domain.NewPersonName(person.ID, "Ann", "Example")
			pn.NameType, pn.NameTypePhrase = domain.NameTypeOther, "Monastic name"

			for i, step := range []struct {
				event  domain.Event
				phrase string
			}{
				{domain.NewPersonCreated(person), ""},
				{domain.NewNameAdded(pn), "Monastic name"},
				{domain.NewNameUpdated(&domain.PersonName{ID: pn.ID, PersonID: person.ID, GivenName: "Ann", Surname: "Example", NameType: domain.NameTypeOther, NameTypePhrase: "Stage name"}), "Stage name"},
				{domain.NewNameUpdated(&domain.PersonName{ID: pn.ID, PersonID: person.ID, GivenName: "Ann", Surname: "Example", NameType: domain.NameTypeMaiden}), ""},
			} {
				if err := projector.Project(ctx, step.event, int64(i+1), domain.MainBranchID); err != nil {
					t.Fatalf("Project %s: %v", step.event.EventType(), err)
				}
				if i == 0 {
					continue
				}
				got, err := readStore.GetPersonName(ctx, domain.MainBranchID, pn.ID)
				if err != nil || got == nil {
					t.Fatalf("GetPersonName = %v, %v", got, err)
				}
				if got.NameTypePhrase != step.phrase {
					t.Errorf("after %s: NameTypePhrase = %q, want %q", step.event.EventType(), got.NameTypePhrase, step.phrase)
				}
			}
		})
	}
}
