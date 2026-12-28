package repository_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// failOnceStore fails the named read or save of a person's associations or
// ordinances, once.
type failOnceStore struct {
	repository.ReadModelStore
	fail string
}

func (s *failOnceStore) err(op string) error {
	if s.fail != op {
		return nil
	}
	s.fail = ""
	return errInjectedSave
}

func (s *failOnceStore) ListAssociationsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.AssociationReadModel, error) {
	if err := s.err("list associations"); err != nil {
		return nil, err
	}
	return s.ReadModelStore.ListAssociationsForPerson(ctx, branchID, personID)
}

func (s *failOnceStore) SaveAssociation(ctx context.Context, branchID domain.BranchID, association *repository.AssociationReadModel) error {
	if err := s.err("save association"); err != nil {
		return err
	}
	return s.ReadModelStore.SaveAssociation(ctx, branchID, association)
}

func (s *failOnceStore) ListLDSOrdinancesForPerson(ctx context.Context, personID uuid.UUID) ([]repository.LDSOrdinanceReadModel, error) {
	if err := s.err("list ordinances"); err != nil {
		return nil, err
	}
	return s.ReadModelStore.ListLDSOrdinancesForPerson(ctx, personID)
}

func (s *failOnceStore) SaveLDSOrdinance(ctx context.Context, ordinance *repository.LDSOrdinanceReadModel) error {
	if err := s.err("save ordinance"); err != nil {
		return err
	}
	return s.ReadModelStore.SaveLDSOrdinance(ctx, ordinance)
}

// TestProjector_PersonMerged_MovesAssociationsAndOrdinances proves a person
// merge moves the merged person's associations, on either side, and LDS
// ordinances to the survivor and drops an association between the two (#2282),
// also on a re-run after a read or save of them failed. On a branch main keeps
// its associations, and the main-only ordinances stay where they are.
func TestProjector_PersonMerged_MovesAssociationsAndOrdinances(t *testing.T) {
	for backend, open := range fullNameStores() {
		t.Run(backend, func(t *testing.T) {
			for _, tc := range []struct {
				name   string
				branch bool
				fail   string
			}{
				{name: "on main"},
				{name: "on a branch", branch: true},
				{name: "re-run after listing associations failed", fail: "list associations"},
				{name: "re-run after saving an association failed", fail: "save association"},
				{name: "re-run after listing ordinances failed", fail: "list ordinances"},
				{name: "re-run after saving an ordinance failed", fail: "save ordinance"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					ctx := context.Background()
					branchID := domain.MainBranchID
					if tc.branch {
						branchID = domain.BranchID(uuid.New())
					}
					store := &failOnceStore{ReadModelStore: open(t)}
					projector := repository.NewProjector(store, nil)
					project := func(event domain.Event) {
						t.Helper()
						if err := projector.Project(ctx, event, 1, domain.MainBranchID); err != nil {
							t.Fatalf("Project %s: %v", event.EventType(), err)
						}
					}

					survivor, merged, other := domain.NewPerson("John", "Doe"), domain.NewPerson("Jack", "Doe"), domain.NewPerson("Robin", "Roe")
					for _, person := range []*domain.Person{survivor, merged, other} {
						project(domain.NewPersonCreated(person))
					}
					owned := domain.NewAssociation(merged.ID, other.ID, "witness")
					named := domain.NewAssociation(other.ID, merged.ID, "godparent")
					self := domain.NewAssociation(survivor.ID, merged.ID, "friend")
					for _, association := range []*domain.Association{owned, named, self} {
						project(domain.NewAssociationCreated(association))
					}
					ordinance := domain.NewLDSOrdinance(domain.LDSBaptism)
					ordinance.PersonID = &merged.ID
					project(domain.NewLDSOrdinanceCreated(ordinance))

					merge := domain.NewPersonMerged(survivor.ID, merged.ID, map[string]any{}, map[string]any{}, nil, nil, nil, nil, nil)
					if tc.fail != "" {
						store.fail = tc.fail
						if err := projector.Project(ctx, merge, 2, branchID); !errors.Is(err, errInjectedSave) {
							t.Fatalf("first run: error = %v, want the injected failure", err)
						}
					}
					if err := projector.Project(ctx, merge, 2, branchID); err != nil {
						t.Fatalf("Project PersonMerged: %v", err)
					}

					// checkSides checks who an association links, by ID and name;
					// a nil person means it is gone.
					checkSides := func(scope string, branchID domain.BranchID, id uuid.UUID, person, associate *domain.Person) {
						t.Helper()
						got, err := store.GetAssociation(ctx, branchID, id)
						if err != nil {
							t.Fatalf("GetAssociation: %v", err)
						}
						if person == nil {
							if got != nil {
								t.Errorf("%s: association = %+v, want it gone", scope, got)
							}
							return
						}
						if got == nil || got.PersonID != person.ID || got.AssociateID != associate.ID ||
							got.PersonName != person.FullName() || got.AssociateName != associate.FullName() {
							t.Errorf("%s: association = %+v, want %s with %s", scope, got, person.FullName(), associate.FullName())
						}
					}
					checkSides("owned", branchID, owned.ID, survivor, other)
					checkSides("named", branchID, named.ID, other, survivor)
					checkSides("between the two", branchID, self.ID, nil, nil)
					holder := survivor
					if tc.branch {
						checkSides("main's owned", domain.MainBranchID, owned.ID, merged, other)
						checkSides("main's named", domain.MainBranchID, named.ID, other, merged)
						checkSides("main's between the two", domain.MainBranchID, self.ID, survivor, merged)
						holder = merged
					}
					got, err := store.GetLDSOrdinance(ctx, ordinance.ID)
					if err != nil || got == nil || got.PersonID == nil || *got.PersonID != holder.ID || got.PersonName != holder.FullName() {
						t.Errorf("ordinance = %+v, %v, want it on %s", got, err, holder.FullName())
					}
				})
			}
		})
	}
}
