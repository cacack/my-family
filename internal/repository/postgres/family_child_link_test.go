package postgres_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// A child link's type "other", its pedigree phrase and its notes are stored
// and read back by the child gets and listings (#1977).
func TestReadModelStore_FamilyChildPhraseAndNotes(t *testing.T) {
	store, cleanup := setupReadModelStore(t)
	defer cleanup()
	ctx := context.Background()
	main := domain.MainBranchID

	family := &repository.FamilyReadModel{ID: uuid.New(), Version: 1}
	if err := store.SaveFamily(ctx, main, family); err != nil {
		t.Fatalf("save family: %v", err)
	}
	want := repository.FamilyChildReadModel{
		FamilyID: family.ID, PersonID: uuid.New(), RelationshipType: domain.ChildOther,
		PedigreePhrase: "Stepchild of the husband", Notes: "A note on the child link",
	}
	if err := store.SaveFamilyChild(ctx, main, &want); err != nil {
		t.Fatalf("save family child: %v", err)
	}
	check := func(name string, got []repository.FamilyChildReadModel, err error) {
		t.Helper()
		if err != nil || len(got) != 1 || got[0].RelationshipType != want.RelationshipType ||
			got[0].PedigreePhrase != want.PedigreePhrase || got[0].Notes != want.Notes {
			t.Errorf("%s = %+v, %v; want one with type, phrase and notes of %+v", name, got, err, want)
		}
	}
	got, err := store.GetFamilyChildren(ctx, main, family.ID)
	check("GetFamilyChildren", got, err)
	got, err = store.ListAllFamilyChildren(ctx, main)
	check("ListAllFamilyChildren", got, err)
}
