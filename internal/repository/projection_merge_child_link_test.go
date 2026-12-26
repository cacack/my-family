package repository_test

import (
	"context"
	"errors"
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

// failChildLinkSaveStore fails the save of a child link, once.
type failChildLinkSaveStore struct {
	repository.ReadModelStore
	armed bool
}

func (s *failChildLinkSaveStore) SaveFamilyChild(ctx context.Context, branchID domain.BranchID, child *repository.FamilyChildReadModel) error {
	if s.armed {
		s.armed = false
		return errInjectedSave
	}
	return s.ReadModelStore.SaveFamilyChild(ctx, branchID, child)
}

// TestProjector_PersonMerged_SameFamilyChildLinks proves that when both people
// are children of one family, the survivor's link takes what only the merged
// person's holds and keeps its own values otherwise (#2283): on main, on a
// branch, where main keeps both links, and on a re-run after the merge failed.
func TestProjector_PersonMerged_SameFamilyChildLinks(t *testing.T) {
	first, second := 1, 2
	ext := func(tag, value string) domain.GedcomExtension {
		return domain.GedcomExtension{Lines: []domain.GedcomLine{{Level: 1, Tag: tag, Value: value}}}
	}
	plain := domain.ChildLinkedToFamily{RelationshipType: domain.ChildBiological}
	adopted := domain.ChildLinkedToFamily{
		RelationshipType: domain.ChildAdopted, Sequence: &second,
		PedigreePhrase: "Adopted by the husband", Notes: "Adopted in 1901",
		GedcomExtensions: []domain.GedcomExtension{ext("_FREL", "Adopted"), ext("_MREL", "Natural")},
	}
	foster := domain.ChildLinkedToFamily{
		RelationshipType: domain.ChildFoster, Sequence: &first, Notes: "Placed in 1899",
		GedcomExtensions: []domain.GedcomExtension{ext("_FREL", "Foster")},
	}
	fosterWins := foster
	fosterWins.GedcomExtensions = []domain.GedcomExtension{ext("_FREL", "Foster"), ext("_MREL", "Natural")}

	for backend, open := range fullNameStores() {
		t.Run(backend, func(t *testing.T) {
			for _, tc := range []struct {
				name                   string
				survivor, merged, want domain.ChildLinkedToFamily
				onBranch, rerun        bool
			}{
				{name: "only the merged person's", survivor: plain, merged: adopted, want: adopted},
				{name: "only the survivor's", survivor: adopted, merged: plain, want: adopted},
				{name: "both differ", survivor: foster, merged: adopted, want: fosterWins},
				{name: "on a branch", survivor: plain, merged: adopted, want: adopted, onBranch: true},
				{name: "re-run after a failure", survivor: plain, merged: adopted, want: adopted, rerun: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					ctx := context.Background()
					readStore := &failChildLinkSaveStore{ReadModelStore: open(t)}
					projector := repository.NewProjector(readStore, nil)
					project := func(event domain.Event, version int64) {
						t.Helper()
						if err := projector.Project(ctx, event, version, domain.MainBranchID); err != nil {
							t.Fatalf("Project %s: %v", event.EventType(), err)
						}
					}

					family := domain.NewFamily()
					project(domain.NewFamilyCreated(family), 1)
					link := func(name string, l domain.ChildLinkedToFamily, version int64) repository.FamilyChildReadModel {
						t.Helper()
						person := domain.NewPerson(name, "Doe")
						project(domain.NewPersonCreated(person), 1)
						l.BaseEvent, l.FamilyID, l.PersonID = domain.NewBaseEvent(), family.ID, person.ID
						project(l, version)
						return repository.FamilyChildReadModel{
							FamilyID: family.ID, PersonID: person.ID, PersonGivenName: name, PersonSurname: "Doe",
							RelationshipType: l.RelationshipType, Sequence: l.Sequence,
							PedigreePhrase: l.PedigreePhrase, Notes: l.Notes, GedcomExtensions: l.GedcomExtensions,
						}
					}
					survivor, merged := link("John", tc.survivor, 2), link("Johnny", tc.merged, 3)

					branchID := domain.MainBranchID
					if tc.onBranch {
						branchID = domain.BranchID(uuid.New())
					}
					merge := domain.NewPersonMerged(survivor.PersonID, merged.PersonID, map[string]any{}, map[string]any{},
						nil, nil, nil, nil, nil)
					readStore.armed = tc.rerun
					err := projector.Project(ctx, merge, 2, branchID)
					if tc.rerun {
						if !errors.Is(err, errInjectedSave) {
							t.Fatalf("error = %v, want the injected failure", err)
						}
						err = projector.Project(ctx, merge, 2, branchID)
					}
					if err != nil {
						t.Fatalf("Project PersonMerged: %v", err)
					}

					want := survivor
					want.RelationshipType, want.Sequence = tc.want.RelationshipType, tc.want.Sequence
					want.PedigreePhrase, want.Notes = tc.want.PedigreePhrase, tc.want.Notes
					want.GedcomExtensions = tc.want.GedcomExtensions
					linksOf := func(branchID domain.BranchID) map[uuid.UUID]repository.FamilyChildReadModel {
						t.Helper()
						children, err := readStore.GetFamilyChildren(ctx, branchID, family.ID)
						if err != nil {
							t.Fatalf("GetFamilyChildren: %v", err)
						}
						links := make(map[uuid.UUID]repository.FamilyChildReadModel, len(children))
						for _, c := range children {
							links[c.PersonID] = c
						}
						return links
					}
					wantLinks := map[uuid.UUID]repository.FamilyChildReadModel{survivor.PersonID: want}
					if got := linksOf(branchID); !reflect.DeepEqual(got, wantLinks) {
						t.Errorf("links = %+v, want %+v", got, wantLinks)
					}
					if tc.onBranch {
						both := map[uuid.UUID]repository.FamilyChildReadModel{survivor.PersonID: survivor, merged.PersonID: merged}
						if got := linksOf(domain.MainBranchID); !reflect.DeepEqual(got, both) {
							t.Errorf("main's links = %+v, want %+v", got, both)
						}
					}
				})
			}
		})
	}
}

// survivorAtChildLinkStore records the private mark on a person's row when
// their child link is saved.
type survivorAtChildLinkStore struct {
	repository.ReadModelStore
	marks map[uuid.UUID]domain.Restriction
}

func (s *survivorAtChildLinkStore) SaveFamilyChild(ctx context.Context, branchID domain.BranchID, child *repository.FamilyChildReadModel) error {
	if row, err := s.GetPerson(ctx, branchID, child.PersonID); err == nil && row != nil {
		s.marks[child.PersonID] = row.Restriction
	}
	return s.ReadModelStore.SaveFamilyChild(ctx, branchID, child)
}

// TestProjector_PersonMerged_ChildLinkArrivesProtected proves a private
// person's link details are never on a survivor without the private mark the
// merge gives them, whether the survivor has a link of their own that takes
// them (#2283) or the whole link moves (#1935).
func TestProjector_PersonMerged_ChildLinkArrivesProtected(t *testing.T) {
	for backend, open := range fullNameStores() {
		t.Run(backend, func(t *testing.T) {
			for _, tc := range []struct {
				name           string
				survivorLinked bool
				resolved       map[string]any
			}{
				{"same family", true, map[string]any{"restriction": string(domain.RestrictionConfidential)}},
				{"moved link", false, map[string]any{"restriction": string(domain.RestrictionConfidential)}},
				// The merge was recorded on a branch before main marked the merged person.
				{"marked since the merge was recorded", true, map[string]any{}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					ctx := context.Background()
					store := &survivorAtChildLinkStore{ReadModelStore: open(t), marks: map[uuid.UUID]domain.Restriction{}}
					projector := repository.NewProjector(store, nil)
					project := func(event domain.Event, version int64) {
						t.Helper()
						if err := projector.Project(ctx, event, version, domain.MainBranchID); err != nil {
							t.Fatalf("Project %s: %v", event.EventType(), err)
						}
					}
					family := domain.NewFamily()
					survivor := domain.NewPersonCreated(domain.NewPerson("John", "Doe"))
					merged := domain.NewPersonCreated(domain.NewPerson("Johnny", "Doe"))
					merged.Restriction = domain.RestrictionConfidential
					merged.LivingOverride = domain.LivingOverrideLiving
					mergedLink := domain.NewFamilyChild(family.ID, merged.PersonID, domain.ChildAdopted)
					mergedLink.Notes = "Adopted in 1901"
					project(domain.NewFamilyCreated(family), 1)
					project(survivor, 1)
					project(merged, 1)
					project(domain.NewChildLinkedToFamily(mergedLink), 2)
					if tc.survivorLinked {
						project(domain.NewChildLinkedToFamily(domain.NewFamilyChild(family.ID, survivor.PersonID, domain.ChildBiological)), 3)
					}
					project(domain.NewPersonMerged(survivor.PersonID, merged.PersonID, map[string]any{},
						tc.resolved, nil, nil, nil, nil, nil), 2)
					if got := store.marks[survivor.PersonID]; !got.IsPrivate() {
						t.Errorf("survivor's mark when the link details arrive = %q, want private", got)
					}
					row, err := store.GetPerson(ctx, domain.MainBranchID, survivor.PersonID)
					if err != nil || row == nil {
						t.Fatalf("GetPerson = %v, %v", row, err)
					}
					if !row.Restriction.IsPrivate() || row.LivingOverride != domain.LivingOverrideLiving {
						t.Errorf("survivor = restriction %q, living override %q; want the merged person's marks", row.Restriction, row.LivingOverride)
					}
				})
			}
		})
	}
}
