package integration_test

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// ListPersonNames (#1519) must give, for every person at once, exactly what
// GetPersonNames gives for that person, on main and through a branch
// overlay, on every backend.
func TestListPersonNames_MatchesPerPersonReads(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			rs := backend.setup(t).read
			main := domain.MainBranchID
			branch := domain.BranchID(uuid.New())
			now := time.Now().UTC()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			surnames := func(names []repository.PersonNameReadModel) []string {
				var out []string
				for _, n := range names {
					out = append(out, n.Surname)
				}
				return out
			}
			// check asserts ListPersonNames(b) gives want's surnames, in
			// order, and agrees with GetPersonNames(b) for every person.
			check := func(b domain.BranchID, want map[uuid.UUID][]string, people ...uuid.UUID) {
				t.Helper()
				listed, err := rs.ListPersonNames(ctx, b)
				must(err)
				got := make(map[uuid.UUID][]string, len(listed))
				for id, names := range listed {
					for _, n := range names {
						if n.PersonID != id {
							t.Errorf("name %s of person %s is listed under %s", n.ID, n.PersonID, id)
						}
					}
					got[id] = surnames(names)
				}
				if !maps.EqualFunc(got, want, slices.Equal) {
					t.Errorf("ListPersonNames on %s = %v, want %v", b, got, want)
				}
				for _, p := range people {
					single, err := rs.GetPersonNames(ctx, b, p)
					must(err)
					if !slices.Equal(surnames(single), got[p]) {
						t.Errorf("GetPersonNames(%s) on %s = %v, list says %v", p, b, surnames(single), got[p])
					}
				}
			}
			person := func() uuid.UUID {
				p := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Ann", Surname: "Smith", Version: 1, UpdatedAt: now}
				must(rs.SavePerson(ctx, main, p))
				return p.ID
			}
			name := func(b domain.BranchID, id, personID uuid.UUID, surname string, nameType domain.NameType, primary bool) {
				must(rs.SavePersonName(ctx, b, &repository.PersonNameReadModel{ID: id, PersonID: personID, GivenName: "Ann",
					Surname: surname, NameType: nameType, IsPrimary: primary, UpdatedAt: now}))
			}

			check(main, map[uuid.UUID][]string{})

			a, b, none := person(), person(), person()
			aBirth, aPrimary, bName := uuid.New(), uuid.New(), uuid.New()
			name(main, aBirth, a, "Birth", domain.NameTypeBirth, false)
			name(main, aPrimary, a, "Primary", "", true)
			name(main, bName, b, "Bee", "", true)
			onMain := map[uuid.UUID][]string{a: {"Primary", "Birth"}, b: {"Bee"}}
			check(main, onMain, a, b, none)

			// A branch renames a's birth name, deletes b's name and names
			// the person with none; main is untouched.
			name(branch, aBirth, a, "Branch", domain.NameTypeBirth, false)
			must(rs.DeletePersonName(ctx, branch, bName))
			name(branch, uuid.New(), none, "New", "", true)
			check(branch, map[uuid.UUID][]string{a: {"Primary", "Branch"}, none: {"New"}}, a, b, none)
			check(main, onMain, a, b, none)
		})
	}
}
