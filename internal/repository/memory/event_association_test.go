package memory_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// An association under an event names it by fact type and fact ID, and its
// owner is a person or a family (#1981): the family's are listed for the
// family and for their associate, and a family's delete takes them with it.
func TestReadModelStore_EventAssociations(t *testing.T) {
	store := memory.NewReadModelStore()
	ctx := context.Background()
	main := domain.MainBranchID

	familyID, personID, associateID, eventID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	family := repository.AssociationReadModel{
		ID: uuid.New(), FamilyID: &familyID, FactType: domain.FactFamilyMarriage, FactID: &familyID,
		AssociateID: associateID, Role: "witness", Phrase: "The officiant", Version: 1, UpdatedAt: now,
	}
	person := repository.AssociationReadModel{
		ID: uuid.New(), PersonID: personID, FactType: domain.FactPersonBaptism, FactID: &eventID,
		AssociateID: associateID, Role: "godparent", Version: 1, UpdatedAt: now,
	}
	// An associate with no record (#2121).
	void := repository.AssociationReadModel{
		ID: uuid.New(), PersonID: uuid.New(), FactType: domain.FactPersonBaptism, FactID: &eventID,
		Role: "witness", Phrase: "Jane Example", Version: 1, UpdatedAt: now,
	}
	for _, a := range []repository.AssociationReadModel{family, person, void} {
		if err := store.SaveAssociation(ctx, main, &a); err != nil {
			t.Fatalf("SaveAssociation: %v", err)
		}
	}

	same := func(got, want repository.AssociationReadModel) bool {
		return got.ID == want.ID && got.PersonID == want.PersonID && got.FactType == want.FactType &&
			(got.FamilyID == nil) == (want.FamilyID == nil) && (got.FamilyID == nil || *got.FamilyID == *want.FamilyID) &&
			got.FactID != nil && *got.FactID == *want.FactID && got.AssociateID == want.AssociateID
	}
	for _, want := range []repository.AssociationReadModel{family, person, void} {
		got, err := store.GetAssociation(ctx, main, want.ID)
		if err != nil || got == nil || !same(*got, want) {
			t.Errorf("GetAssociation = %+v, %v; want %+v", got, err, want)
		}
	}
	listed, err := store.ListAssociationsForFamily(ctx, main, familyID)
	if err != nil || len(listed) != 1 || !same(listed[0], family) {
		t.Errorf("ListAssociationsForFamily = %+v, %v; want the family's one", listed, err)
	}
	listed, err = store.ListAssociationsForPerson(ctx, main, associateID)
	if err != nil || len(listed) != 2 {
		t.Errorf("ListAssociationsForPerson(associate) = %+v, %v; want both", listed, err)
	}
	listed, err = store.ListAssociationsForPerson(ctx, main, personID)
	if err != nil || len(listed) != 1 || !same(listed[0], person) {
		t.Errorf("ListAssociationsForPerson(owner) = %+v, %v; want the person's one", listed, err)
	}

	if err := store.DeleteFamily(ctx, main, familyID); err != nil {
		t.Fatalf("DeleteFamily: %v", err)
	}
	if listed, err := store.ListAssociationsForFamily(ctx, main, familyID); err != nil || len(listed) != 0 {
		t.Errorf("after DeleteFamily, ListAssociationsForFamily = %+v, %v; want none", listed, err)
	}
	if got, err := store.GetAssociation(ctx, main, person.ID); err != nil || got == nil {
		t.Errorf("after DeleteFamily, the person's association = %+v, %v; want it kept", got, err)
	}
}
