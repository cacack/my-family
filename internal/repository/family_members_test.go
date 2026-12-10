package repository_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// WithFamilyMembers adds each partner, and each child of a given family,
// that the person list leaves out, once, and returns the list as given when
// none is missing (#1516, #1528).
func TestWithFamilyMembers(t *testing.T) {
	ctx := context.Background()
	store := memory.NewReadModelStore()
	save := func() repository.PersonReadModel {
		p := repository.PersonReadModel{ID: uuid.New(), GivenName: "P", Version: 1}
		if err := store.SavePerson(ctx, domain.MainBranchID, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	listed, partner, child, otherChild := save(), save(), save(), save()
	family := repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &listed.ID, Partner2ID: &partner.ID}
	twice := repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &partner.ID}
	children := []repository.FamilyChildReadModel{
		{FamilyID: family.ID, PersonID: child.ID},
		{FamilyID: uuid.New(), PersonID: otherChild.ID}, // not an exported family's
	}
	ids := func(people []repository.PersonReadModel) []uuid.UUID {
		out := make([]uuid.UUID, len(people))
		for i, p := range people {
			out[i] = p.ID
		}
		return out
	}

	got, err := repository.WithFamilyMembers(ctx, store, []repository.PersonReadModel{listed}, []repository.FamilyReadModel{family, twice}, children)
	if err != nil {
		t.Fatal(err)
	}
	gotIDs := ids(got)
	if len(gotIDs) != 3 || gotIDs[0] != listed.ID || !slices.Contains(gotIDs, partner.ID) || !slices.Contains(gotIDs, child.ID) {
		t.Errorf("WithFamilyMembers = %v, want %v then partner %v and child %v", gotIDs, listed.ID, partner.ID, child.ID)
	}

	all := []repository.PersonReadModel{listed, partner}
	got, err = repository.WithFamilyMembers(ctx, store, all, []repository.FamilyReadModel{family}, nil)
	if err != nil || len(got) != 2 || &got[0] != &all[0] {
		t.Errorf("WithFamilyMembers with no one missing = %v, %v; want the list as given", ids(got), err)
	}
}
