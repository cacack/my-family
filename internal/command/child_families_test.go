package command_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// childFamiliesGedcom has a child of a birth family, an adoptive family and a
// foster family that holds only the child (#1848).
const childFamiliesGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @X_I1@ INDI
1 NAME Child /Example/
1 SEX M
1 FAMC @X_F1@
1 FAMC @X_F2@
2 PEDI ADOPTED
1 FAMC @X_F3@
2 PEDI FOSTER
0 @X_I2@ INDI
1 NAME Birth /Father/
1 SEX M
1 FAMS @X_F1@
0 @X_I3@ INDI
1 NAME Adoptive /Mother/
1 SEX F
1 FAMS @X_F2@
0 @X_F1@ FAM
1 HUSB @X_I2@
1 CHIL @X_I1@
0 @X_F2@ FAM
1 WIFE @X_I3@
1 CHIL @X_I1@
0 @X_F3@ FAM
1 CHIL @X_I1@
0 TRLR
`

// childFamilies is the imported childFamiliesGedcom: the child, its birth
// father and adoptive mother, and the three families by role.
type childFamilies struct {
	child, father, mother   uuid.UUID
	birth, adoptive, foster uuid.UUID
	handler                 *command.Handler
	readStore               *memory.ReadModelStore
}

func importChildFamilies(t *testing.T) childFamilies {
	t.Helper()
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "c.ged", Reader: strings.NewReader(childFamiliesGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	cf := childFamilies{handler: handler, readStore: readStore}
	persons, _, err := readStore.ListPersons(ctx, repository.DefaultListOptions())
	if err != nil {
		t.Fatalf("ListPersons: %v", err)
	}
	for _, p := range persons {
		switch p.GivenName {
		case "Child":
			cf.child = p.ID
		case "Birth":
			cf.father = p.ID
		case "Adoptive":
			cf.mother = p.ID
		}
	}
	families, _, err := readStore.ListFamilies(ctx, repository.DefaultListOptions())
	if err != nil || len(families) != 3 {
		t.Fatalf("ListFamilies = %d families, %v; want 3", len(families), err)
	}
	for _, f := range families {
		switch {
		case f.Partner1ID != nil && *f.Partner1ID == cf.father:
			cf.birth = f.ID
		case f.Partner2ID != nil && *f.Partner2ID == cf.mother:
			cf.adoptive = f.ID
		default:
			cf.foster = f.ID
		}
	}
	return cf
}

// childRelations returns the child's relationship type in each family it is
// a child of.
func (cf childFamilies) childRelations(t *testing.T) map[uuid.UUID]domain.ChildRelationType {
	t.Helper()
	got := map[uuid.UUID]domain.ChildRelationType{}
	for _, familyID := range []uuid.UUID{cf.birth, cf.adoptive, cf.foster} {
		children, err := cf.readStore.GetFamilyChildren(context.Background(), domain.MainBranchID, familyID)
		if err != nil {
			t.Fatalf("GetFamilyChildren: %v", err)
		}
		for _, c := range children {
			if c.PersonID == cf.child {
				got[familyID] = c.RelationshipType
			}
		}
	}
	return got
}

func (cf childFamilies) edge(t *testing.T) *repository.PedigreeEdge {
	t.Helper()
	edge, err := cf.readStore.GetPedigreeEdge(context.Background(), domain.MainBranchID, cf.child)
	if err != nil {
		t.Fatalf("GetPedigreeEdge: %v", err)
	}
	return edge
}

// TestImportGedcom_ChildOfSeveralFamilies checks that each FAMC link is kept
// with its relationship, and that the child's pedigree edge is the birth
// family's, the first linked family that names a parent (#1848).
func TestImportGedcom_ChildOfSeveralFamilies(t *testing.T) {
	cf := importChildFamilies(t)
	got := cf.childRelations(t)
	want := map[uuid.UUID]domain.ChildRelationType{
		cf.birth:    domain.ChildBiological,
		cf.adoptive: domain.ChildAdopted,
		cf.foster:   domain.ChildFoster,
	}
	if len(got) != len(want) {
		t.Fatalf("child links = %v, want %v", got, want)
	}
	for id, rel := range want {
		if got[id] != rel {
			t.Errorf("child relation in %s = %q, want %q", id, got[id], rel)
		}
	}
	if edge := cf.edge(t); edge == nil || edge.FatherID == nil || *edge.FatherID != cf.father || edge.MotherID != nil {
		t.Errorf("child edge = %+v, want the birth father only", edge)
	}
}

// TestUnlinkChild_OneOfSeveralFamilies checks that a child is unlinked from
// any family it is in, not only the first, and that the pedigree edge then
// comes from a family the child is still in (#1848).
func TestUnlinkChild_OneOfSeveralFamilies(t *testing.T) {
	ctx := context.Background()
	cf := importChildFamilies(t)

	// Leaving the adoptive family keeps the birth family's edge.
	if err := cf.handler.UnlinkChild(ctx, command.UnlinkChildInput{FamilyID: cf.adoptive, ChildID: cf.child}); err != nil {
		t.Fatalf("UnlinkChild(adoptive): %v", err)
	}
	if got := cf.childRelations(t); len(got) != 2 || got[cf.adoptive] != "" {
		t.Errorf("child links after leaving the adoptive family = %v, want birth and foster", got)
	}
	if edge := cf.edge(t); edge == nil || edge.FatherID == nil || *edge.FatherID != cf.father {
		t.Errorf("child edge = %+v, want the birth father kept", edge)
	}

	// Leaving the birth family takes the edge from the foster family, which
	// names no parent.
	if err := cf.handler.UnlinkChild(ctx, command.UnlinkChildInput{FamilyID: cf.birth, ChildID: cf.child}); err != nil {
		t.Fatalf("UnlinkChild(birth): %v", err)
	}
	if edge := cf.edge(t); edge == nil || edge.FatherID != nil || edge.MotherID != nil {
		t.Errorf("child edge = %+v, want the foster family's, with no parent", edge)
	}

	// A family the child is not in is refused.
	err := cf.handler.UnlinkChild(ctx, command.UnlinkChildInput{FamilyID: cf.birth, ChildID: cf.child})
	if err != command.ErrChildNotInFamily {
		t.Errorf("UnlinkChild(birth) again = %v, want ErrChildNotInFamily", err)
	}
}

// TestImportGedcom_ChildLinkFailureWarns checks that a child link that cannot
// be kept is warned about by person and family (#1848).
func TestImportGedcom_ChildLinkFailureWarns(t *testing.T) {
	handler := command.NewHandler(failingStreamStore{memory.NewEventStore(), "family"}, memory.NewReadModelStore())
	result, err := handler.ImportGedcom(context.Background(), command.ImportGedcomInput{Filename: "c.ged", Reader: strings.NewReader(childFamiliesGedcom)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	for _, family := range []string{"@X_F1@", "@X_F2@", "@X_F3@"} {
		want := "Child @X_I1@ not linked to family " + family
		if !slices.ContainsFunc(result.Warnings, func(w string) bool { return strings.Contains(w, want) }) {
			t.Errorf("warnings %q lack %q", result.Warnings, want)
		}
	}
}

// TestImportGedcom_EmptyFamilyWarns checks that a family with no partner and
// no child is not imported, and says so.
func TestImportGedcom_EmptyFamilyWarns(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n0 @I1@ INDI\n1 NAME A /B/\n0 @F1@ FAM\n0 TRLR\n"
	result, err := command.NewHandler(memory.NewEventStore(), memory.NewReadModelStore()).ImportGedcom(context.Background(), command.ImportGedcomInput{Filename: "e.ged", Reader: strings.NewReader(data)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if result.FamiliesImported != 0 {
		t.Errorf("FamiliesImported = %d, want 0", result.FamiliesImported)
	}
	if !slices.Contains(result.Warnings, "Family @F1@ has no partners or children; not imported") {
		t.Errorf("warnings %q lack the empty family", result.Warnings)
	}
}

// TestUnlinkChild_EdgeFromRemainingFamilyWithParent checks that leaving the
// family that supplied the edge re-derives it from a remaining family that
// names a parent, not from one that holds only children, whatever their order.
func TestUnlinkChild_EdgeFromRemainingFamilyWithParent(t *testing.T) {
	cf := importChildFamilies(t)
	if err := cf.handler.UnlinkChild(context.Background(), command.UnlinkChildInput{FamilyID: cf.birth, ChildID: cf.child}); err != nil {
		t.Fatalf("UnlinkChild(birth): %v", err)
	}
	if edge := cf.edge(t); edge == nil || edge.MotherID == nil || *edge.MotherID != cf.mother || edge.FatherID != nil {
		t.Errorf("child edge = %+v, want the adoptive mother", edge)
	}
}

// TestUpdateFamily_ChildrenOnlyFamily checks that a family imported with only
// children can be edited without adding a partner (DI-005).
func TestUpdateFamily_ChildrenOnlyFamily(t *testing.T) {
	ctx := context.Background()
	cf := importChildFamilies(t)
	family, err := cf.readStore.GetFamily(ctx, domain.MainBranchID, cf.foster)
	if err != nil || family == nil {
		t.Fatalf("GetFamily(foster) = %v, %v", family, err)
	}
	if _, err := cf.handler.UpdateFamily(ctx, command.UpdateFamilyInput{
		ID: cf.foster, MarriagePlace: command.Set("Sample Town"), Version: family.Version,
	}); err != nil {
		t.Errorf("UpdateFamily(foster) = %v, want nil", err)
	}
}

// TestLinkChild_CircularThroughSecondFamily checks that the circular-ancestry
// guard follows every family a person is a child of: the adoptive mother
// cannot become the child of her adopted child.
func TestLinkChild_CircularThroughSecondFamily(t *testing.T) {
	ctx := context.Background()
	cf := importChildFamilies(t)
	family, err := cf.handler.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &cf.child})
	if err != nil {
		t.Fatalf("CreateFamily: %v", err)
	}
	_, err = cf.handler.LinkChild(ctx, command.LinkChildInput{FamilyID: family.ID, ChildID: cf.mother})
	if err != command.ErrCircularAncestry {
		t.Errorf("LinkChild(mother under child) = %v, want ErrCircularAncestry", err)
	}
}

// TestMergePersons_ChildOfSeveralFamilies checks that a person merge moves
// every child link of the merged person, and refuses a merge that would drop
// one (#1848).
func TestMergePersons_ChildOfSeveralFamilies(t *testing.T) {
	ctx := context.Background()
	cf := importChildFamilies(t)
	version := func(id uuid.UUID) int64 {
		t.Helper()
		p, err := cf.readStore.GetPerson(ctx, domain.MainBranchID, id)
		if err != nil || p == nil {
			t.Fatalf("GetPerson(%s) = %v, %v", id, p, err)
		}
		return p.Version
	}
	newPerson := func(given string) uuid.UUID {
		t.Helper()
		p, err := cf.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: given, Surname: "Example"})
		if err != nil {
			t.Fatalf("CreatePerson: %v", err)
		}
		return p.ID
	}
	merge := func(survivor, merged uuid.UUID) error {
		_, err := cf.handler.MergePersons(ctx, command.MergePersonsInput{
			SurvivorID: survivor, MergedID: merged, SurvivorVersion: version(survivor), MergedVersion: version(merged),
		})
		return err
	}

	// A survivor who is a child of the birth family only would lose the
	// merged child's adoptive and foster links.
	sibling := newPerson("Sibling")
	if _, err := cf.handler.LinkChild(ctx, command.LinkChildInput{FamilyID: cf.birth, ChildID: sibling}); err != nil {
		t.Fatalf("LinkChild(sibling): %v", err)
	}
	if err := merge(sibling, cf.child); !errors.Is(err, command.ErrChildFamilyConflict) {
		t.Errorf("merge child into birth-family sibling = %v, want ErrChildFamilyConflict", err)
	}
	// The reverse loses nothing: the birth family is one of the child's.
	if err := merge(cf.child, sibling); err != nil {
		t.Errorf("merge birth-family sibling into child = %v, want nil", err)
	}

	// A survivor who is no one's child takes every link.
	duplicate := newPerson("Duplicate")
	if err := merge(duplicate, cf.child); err != nil {
		t.Fatalf("merge child into duplicate: %v", err)
	}
	links, err := cf.readStore.ListAllFamilyChildren(ctx, domain.MainBranchID)
	if err != nil {
		t.Fatalf("ListAllFamilyChildren: %v", err)
	}
	got := map[uuid.UUID]bool{}
	for _, l := range links {
		if l.PersonID == cf.child {
			t.Errorf("child link to %s still names the merged person", l.FamilyID)
		}
		if l.PersonID == duplicate {
			got[l.FamilyID] = true
		}
	}
	if !got[cf.birth] || !got[cf.adoptive] || !got[cf.foster] {
		t.Errorf("survivor child links = %v, want birth, adoptive and foster", got)
	}
	if edge, err := cf.readStore.GetPedigreeEdge(ctx, domain.MainBranchID, duplicate); err != nil || edge == nil || edge.FatherID == nil || *edge.FatherID != cf.father {
		t.Errorf("survivor edge = %+v, %v; want the birth father", edge, err)
	}
}
