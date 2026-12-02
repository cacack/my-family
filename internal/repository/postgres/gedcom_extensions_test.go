package postgres_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// The extension structures an import keeps as written are stored on a
// person, a family, a family's child link and a citation, and read back by
// their gets and listings (#1858).
func TestReadModelStore_GedcomExtensions(t *testing.T) {
	store, cleanup := setupReadModelStore(t)
	defer cleanup()
	ctx := context.Background()
	main := domain.MainBranchID
	ext := []domain.GedcomExtension{
		{Lines: []domain.GedcomLine{{Level: 1, Tag: "_WLNK"}, {Level: 2, Tag: "TITL", Value: "A web link"}}},
		{Under: "DATA", Lines: []domain.GedcomLine{{Level: 1, Tag: "_WWW", Value: "https://example.com"}}},
	}

	person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "John", Surname: "Example", FullName: "John Example", GedcomExtensions: ext, Version: 1}
	if err := store.SavePerson(ctx, main, person); err != nil {
		t.Fatalf("save person: %v", err)
	}
	if got, err := store.GetPerson(ctx, main, person.ID); err != nil || got == nil || !reflect.DeepEqual(got.GedcomExtensions, ext) {
		t.Errorf("GetPerson extensions = %+v, %v; want %+v", got, err, ext)
	}

	family := &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &person.ID, GedcomExtensions: ext, Version: 1}
	if err := store.SaveFamily(ctx, main, family); err != nil {
		t.Fatalf("save family: %v", err)
	}
	if got, err := store.GetFamily(ctx, main, family.ID); err != nil || got == nil || !reflect.DeepEqual(got.GedcomExtensions, ext) {
		t.Errorf("GetFamily extensions = %+v, %v; want %+v", got, err, ext)
	}

	child := &repository.FamilyChildReadModel{FamilyID: family.ID, PersonID: person.ID, RelationshipType: domain.ChildBiological, GedcomExtensions: ext[:1]}
	if err := store.SaveFamilyChild(ctx, main, child); err != nil {
		t.Fatalf("save family child: %v", err)
	}
	if got, err := store.GetFamilyChildren(ctx, main, family.ID); err != nil || len(got) != 1 || !reflect.DeepEqual(got[0].GedcomExtensions, ext[:1]) {
		t.Errorf("GetFamilyChildren = %+v, %v; want one with %+v", got, err, ext[:1])
	}
	if got, err := store.ListAllFamilyChildren(ctx, main); err != nil || len(got) != 1 || !reflect.DeepEqual(got[0].GedcomExtensions, ext[:1]) {
		t.Errorf("ListAllFamilyChildren = %+v, %v; want one with %+v", got, err, ext[:1])
	}

	citation := &repository.CitationReadModel{
		ID: uuid.New(), SourceID: uuid.New(), SourceTitle: "Register",
		FactType: domain.FactPersonBirth, FactOwnerID: person.ID, GedcomExtensions: ext, Version: 1,
	}
	if err := store.SaveCitation(ctx, main, citation); err != nil {
		t.Fatalf("save citation: %v", err)
	}
	if got, err := store.GetCitation(ctx, main, citation.ID); err != nil || got == nil || !reflect.DeepEqual(got.GedcomExtensions, ext) {
		t.Errorf("GetCitation extensions = %+v, %v; want %+v", got, err, ext)
	}
	if got, err := store.GetCitationsForFact(ctx, main, domain.FactPersonBirth, person.ID); err != nil || len(got) != 1 || !reflect.DeepEqual(got[0].GedcomExtensions, ext) {
		t.Errorf("GetCitationsForFact = %+v, %v; want one with %+v", got, err, ext)
	}

	// A save without extensions clears them.
	person.GedcomExtensions = nil
	if err := store.SavePerson(ctx, main, person); err != nil {
		t.Fatalf("resave person: %v", err)
	}
	if got, err := store.GetPerson(ctx, main, person.ID); err != nil || got == nil || got.GedcomExtensions != nil {
		t.Errorf("GetPerson after clearing = %+v, %v; want no extensions", got, err)
	}
}
