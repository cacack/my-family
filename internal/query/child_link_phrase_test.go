package query_test

import (
	"context"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository/memory"
)

// TestGetPerson_FamilyAsChildPedigreePhrase checks that a child's
// family_as_child carries its link's type and phrase, and the family's child
// entry the phrase and notes, as a GEDCOM import stored them (#1977).
func TestGetPerson_FamilyAsChildPedigreePhrase(t *testing.T) {
	const data = "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @I1@ INDI\n1 NAME John /Example/\n1 FAMS @F1@\n" +
		"0 @I3@ INDI\n1 NAME Mary /Example/\n1 FAMC @F1@\n2 PEDI OTHER\n3 PHRASE Stepchild of the husband\n2 NOTE A note on the child link\n" +
		"0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I3@\n0 TRLR\n"
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	if _, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "t.ged", Reader: strings.NewReader(data),
	}); err != nil {
		t.Fatalf("import: %v", err)
	}
	links, err := readStore.ListAllFamilyChildren(ctx, domain.MainBranchID)
	if err != nil || len(links) != 1 {
		t.Fatalf("child links = %+v, %v; want one", links, err)
	}
	link := links[0]

	detail, err := query.NewPersonService(readStore).GetPerson(ctx, domain.MainBranchID, link.PersonID)
	if err != nil {
		t.Fatalf("GetPerson: %v", err)
	}
	fac := detail.FamilyAsChild
	if fac == nil || fac.ChildRelationshipType == nil || *fac.ChildRelationshipType != string(domain.ChildOther) ||
		fac.PedigreePhrase == nil || *fac.PedigreePhrase != "Stepchild of the husband" {
		t.Errorf("FamilyAsChild = %+v, want type other and the phrase", fac)
	}

	family, err := query.NewFamilyService(readStore).GetFamily(ctx, domain.MainBranchID, link.FamilyID)
	if err != nil {
		t.Fatalf("GetFamily: %v", err)
	}
	if len(family.Children) != 1 || family.Children[0].PedigreePhrase != "Stepchild of the husband" ||
		family.Children[0].Notes != "A note on the child link" {
		t.Errorf("Children = %+v, want the phrase and note", family.Children)
	}
}
