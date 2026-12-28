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

// A SOUR directly under an INDI and a FAM is a citation of the person and of
// the family as a whole, with its page and Ancestry ID (#1581).
func TestImportGedcom_RecordCitations(t *testing.T) {
	const file = `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @I1@ INDI
1 NAME John /Example/
1 SOUR @S1@
2 PAGE person page
2 _APID 1,7602::2771226
1 FAMS @F1@
0 @F1@ FAM
1 HUSB @I1@
1 SOUR @S1@
2 PAGE family page
2 _APID 1,2222::33
0 @S1@ SOUR
1 TITL An example source
0 TRLR
`
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(file)})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if result.CitationsImported != 2 || len(result.NotKept) != 0 {
		t.Errorf("citations %d, not kept %v; want 2 and none", result.CitationsImported, result.NotKept)
	}
	persons, _ := repository.ListAll(ctx, 10, readStore.ListPersons)
	families, _ := repository.ListAll(ctx, 10, readStore.ListFamilies)
	if len(persons) != 1 || len(families) != 1 {
		t.Fatalf("persons %d, families %d; want one each", len(persons), len(families))
	}
	for _, tc := range []struct {
		factType   domain.FactType
		owner      uuid.UUID
		page, apid string
	}{
		{domain.FactPersonGeneral, persons[0].ID, "person page", "1,7602::2771226"},
		{domain.FactFamilyGeneral, families[0].ID, "family page", "1,2222::33"},
	} {
		citations, err := readStore.GetCitationsForFact(ctx, domain.MainBranchID, tc.factType, tc.owner)
		if err != nil || len(citations) != 1 {
			t.Fatalf("%s citations = %+v, %v; want one", tc.factType, citations, err)
		}
		if c := citations[0]; c.Page != tc.page || c.FactID != nil {
			t.Errorf("%s citation: page %q, fact_id %v; want %q and none", tc.factType, c.Page, c.FactID, tc.page)
		}
		ids, err := readStore.GetCitationExternalIDs(ctx, domain.MainBranchID, citations[0].ID)
		if err != nil || len(ids) != 1 || ids[0].Value != tc.apid {
			t.Errorf("%s external IDs = %+v, %v; want %s", tc.factType, ids, err, tc.apid)
		}
	}

	// A fact_id would name an instance, which a record as a whole has none of.
	for _, factID := range []uuid.UUID{persons[0].ID, uuid.New()} {
		citations, _ := readStore.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactPersonGeneral, persons[0].ID)
		_, err := handler.CreateCitation(ctx, command.CreateCitationInput{
			SourceID: citations[0].SourceID, FactType: string(domain.FactPersonGeneral), FactOwnerID: persons[0].ID, FactID: &factID,
		})
		if !errors.Is(err, command.ErrInvalidInput) || !strings.Contains(err.Error(), "leave fact_id out") {
			t.Errorf("fact_id %s: err = %v, want ErrInvalidInput saying to leave it out", factID, err)
		}
	}
}

// A citation of a family that is not imported is left out with it, and says so
// (#1581).
func TestImportGedcom_CitationOfFamilyNotImported(t *testing.T) {
	const file = "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n0 @F1@ FAM\n1 SOUR @S1@\n0 @S1@ SOUR\n1 TITL Register\n0 TRLR\n"
	result, err := command.NewHandler(memory.NewEventStore(), memory.NewReadModelStore()).ImportGedcom(context.Background(),
		command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(file)})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if want := "Citation of source @S1@ not imported: @F1@, which it cites, was not"; !slices.Contains(result.Warnings, want) {
		t.Errorf("warnings = %q, want %q", result.Warnings, want)
	}
	if result.CitationsImported != 0 {
		t.Errorf("CitationsImported = %d, want 0", result.CitationsImported)
	}
}
