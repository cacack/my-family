package repository_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// TestProjector_PersonMerged_KeepsChildLinkDetails proves each child link a
// person merge moves to the survivor keeps its relationship type, order, PEDI
// phrase, notes and GEDCOM extensions (#1935), on main and on a branch, where
// main keeps the merged person's link.
func TestProjector_PersonMerged_KeepsChildLinkDetails(t *testing.T) {
	for backend, open := range fullNameStores() {
		t.Run(backend, func(t *testing.T) {
			for _, tc := range []struct {
				name     string
				branchID domain.BranchID
			}{
				{"on main", domain.MainBranchID},
				{"on a branch", domain.BranchID(uuid.New())},
			} {
				t.Run(tc.name, func(t *testing.T) {
					readStore := open(t)
					projector := repository.NewProjector(readStore, nil)
					ctx := context.Background()
					project := func(event domain.Event, version int64, branchID domain.BranchID) {
						t.Helper()
						if err := projector.Project(ctx, event, version, branchID); err != nil {
							t.Fatalf("Project %s: %v", event.EventType(), err)
						}
					}

					survivor, merged := domain.NewPerson("John", "Doe"), domain.NewPerson("Johnny", "Roe")
					project(domain.NewPersonCreated(survivor), 1, domain.MainBranchID)
					project(domain.NewPersonCreated(merged), 1, domain.MainBranchID)

					sequence := 2
					adopted := domain.NewFamilyChild(uuid.Nil, merged.ID, domain.ChildAdopted)
					adopted.Sequence = &sequence
					adopted.PedigreePhrase = "Adopted by the husband"
					adopted.Notes = "Adopted in 1901"
					links := []domain.ChildLinkedToFamily{
						domain.NewChildLinkedToFamily(adopted),
						domain.NewChildLinkedToFamily(domain.NewFamilyChild(uuid.Nil, merged.ID, domain.ChildFoster)),
					}
					links[0].GedcomExtensions = []domain.GedcomExtension{
						{Lines: []domain.GedcomLine{{Level: 1, Tag: "_FREL", Value: "Adopted"}}},
						{Lines: []domain.GedcomLine{{Level: 1, Tag: "_MREL", Value: "Natural"}}},
					}
					for i := range links {
						family := domain.NewFamily()
						links[i].FamilyID = family.ID
						project(domain.NewFamilyCreated(family), 1, domain.MainBranchID)
						project(links[i], 2, domain.MainBranchID)
					}

					project(domain.NewPersonMerged(survivor.ID, merged.ID, map[string]any{}, map[string]any{},
						nil, nil, nil, nil, nil), 2, tc.branchID)

					assertLink := func(branchID domain.BranchID, link domain.ChildLinkedToFamily, person *domain.Person) {
						t.Helper()
						children, err := readStore.GetFamilyChildren(ctx, branchID, link.FamilyID)
						if err != nil {
							t.Fatalf("GetFamilyChildren: %v", err)
						}
						want := []repository.FamilyChildReadModel{{
							FamilyID: link.FamilyID, PersonID: person.ID,
							PersonGivenName: person.GivenName, PersonSurname: person.Surname,
							RelationshipType: link.RelationshipType, Sequence: link.Sequence,
							PedigreePhrase: link.PedigreePhrase, Notes: link.Notes,
							GedcomExtensions: link.GedcomExtensions,
						}}
						if !reflect.DeepEqual(children, want) {
							t.Errorf("children of the %s family = %+v, want %+v", link.RelationshipType, children, want)
						}
					}
					for _, link := range links {
						assertLink(tc.branchID, link, survivor)
						if !tc.branchID.IsMain() {
							assertLink(domain.MainBranchID, link, merged)
						}
					}
				})
			}
		})
	}
}
