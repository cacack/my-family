package command_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

const citedFactsGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @S1@ SOUR
1 TITL Census
0 @I1@ INDI
1 NAME A /B/
1 CENS
2 DATE 1850
1 OCCU Farmer
0 @I2@ INDI
1 NAME C /D/
0 TRLR
`

// A citation may name the life event or attribute it cites (#1294): one of
// the citation's fact type and owner. Moving the citation to another owner
// unlinks it, and a rollback relinks it.
func TestCreateCitation_FactID(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(citedFactsGedcom)}); err != nil {
		t.Fatalf("import: %v", err)
	}
	persons, err := repository.ListAll(ctx, 10, readStore.ListPersons)
	if err != nil || len(persons) != 2 {
		t.Fatalf("persons = %v, %v", persons, err)
	}
	a, c := persons[0].ID, persons[1].ID
	if persons[0].GivenName != "A" {
		a, c = c, a
	}
	events, _ := readStore.ListEventsForPerson(ctx, domain.MainBranchID, a)
	attrs, _ := readStore.ListAttributesForPerson(ctx, domain.MainBranchID, a)
	sources, _ := repository.ListAll(ctx, 10, readStore.ListSources)
	if len(events) != 1 || len(attrs) != 1 || len(sources) != 1 {
		t.Fatalf("events %d, attributes %d, sources %d; want one each", len(events), len(attrs), len(sources))
	}
	census, occupation, sourceID := events[0].ID, attrs[0].ID, sources[0].ID

	input := func(factType domain.FactType, owner, factID uuid.UUID) command.CreateCitationInput {
		return command.CreateCitationInput{SourceID: sourceID, FactType: string(factType), FactOwnerID: owner, FactID: &factID}
	}
	for name, bad := range map[string]command.CreateCitationInput{
		"attribute of another fact type":  input(domain.FactPersonCensus, a, occupation),
		"attribute of another person":     input(domain.FactPersonOccupation, c, occupation),
		"life event of another person":    input(domain.FactPersonCensus, c, census),
		"life event of another fact type": input(domain.FactPersonOccupation, a, census),
		"no such fact":                    input(domain.FactPersonCensus, a, uuid.New()),
	} {
		if _, err := handler.CreateCitation(ctx, bad); !errors.Is(err, command.ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", name, err)
		}
	}

	created, err := handler.CreateCitation(ctx, input(domain.FactPersonOccupation, a, occupation))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	factIDOf := func() *uuid.UUID {
		t.Helper()
		got, err := readStore.GetCitation(ctx, domain.MainBranchID, created.ID)
		if err != nil || got == nil {
			t.Fatalf("get citation: %+v, %v", got, err)
		}
		return got.FactID
	}
	if got := factIDOf(); got == nil || *got != occupation {
		t.Fatalf("fact_id = %v, want %s", got, occupation)
	}

	// A page edit keeps the link; a move to another owner drops it.
	page := "p. 3"
	updated, err := handler.UpdateCitation(ctx, command.UpdateCitationInput{ID: created.ID, Page: command.Set(page), Version: created.Version})
	if err != nil {
		t.Fatalf("update page: %v", err)
	}
	if got := factIDOf(); got == nil || *got != occupation {
		t.Errorf("fact_id after page edit = %v, want %s", got, occupation)
	}
	if _, err := handler.UpdateCitation(ctx, command.UpdateCitationInput{ID: created.ID, FactOwnerID: &c, Version: updated.Version}); err != nil {
		t.Fatalf("update owner: %v", err)
	}
	if got := factIDOf(); got != nil {
		t.Errorf("fact_id after owner change = %s, want none", got)
	}

	// Rolling back to the first version relinks it.
	if _, err := handler.RollbackCitation(ctx, created.ID, 1); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if got := factIDOf(); got == nil || *got != occupation {
		t.Errorf("fact_id after rollback = %v, want %s", got, occupation)
	}
}

// A citation of the birth, death or marriage held on its owner's own record
// names the record: fact_id equals fact_owner_id (#1319). No other fact type
// may name its owner's record, and a birth may not name another record.
func TestCreateCitation_FactIDRecordFact(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(citedFactsGedcom)}); err != nil {
		t.Fatalf("import: %v", err)
	}
	persons, _ := repository.ListAll(ctx, 10, readStore.ListPersons)
	sources, _ := repository.ListAll(ctx, 10, readStore.ListSources)
	if len(persons) != 2 || len(sources) != 1 {
		t.Fatalf("persons %d, sources %d; want 2 and 1", len(persons), len(sources))
	}
	a, c, sourceID := persons[0].ID, persons[1].ID, sources[0].ID
	family := uuid.New()
	input := func(factType domain.FactType, owner, factID uuid.UUID) command.CreateCitationInput {
		return command.CreateCitationInput{SourceID: sourceID, FactType: string(factType), FactOwnerID: owner, FactID: &factID}
	}

	for _, ok := range []command.CreateCitationInput{
		input(domain.FactPersonBirth, a, a),
		input(domain.FactPersonDeath, a, a),
		input(domain.FactFamilyMarriage, family, family),
	} {
		created, err := handler.CreateCitation(ctx, ok)
		if err != nil {
			t.Fatalf("%s: create: %v", ok.FactType, err)
		}
		got, _ := readStore.GetCitation(ctx, domain.MainBranchID, created.ID)
		if got == nil || got.FactID == nil || *got.FactID != ok.FactOwnerID {
			t.Errorf("%s: fact_id = %+v, want the owner %s", ok.FactType, got, ok.FactOwnerID)
		}
	}
	for name, bad := range map[string]command.CreateCitationInput{
		"occupation naming the owner's record": input(domain.FactPersonOccupation, a, a),
		"birth naming another person's record": input(domain.FactPersonBirth, a, c),
	} {
		if _, err := handler.CreateCitation(ctx, bad); !errors.Is(err, command.ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", name, err)
		}
	}
}

// A citation of an association names it by its ID, under the association's
// owner, here a family whose marriage it is under (#1981).
func TestCreateCitation_FactIDAssociation(t *testing.T) {
	const witnessed = `0 HEAD
1 GEDC
2 VERS 7.0
0 @S1@ SOUR
1 TITL Register
0 @I1@ INDI
1 NAME A /B/
1 FAMS @F1@
0 @I2@ INDI
1 NAME C /D/
0 @F1@ FAM
1 HUSB @I1@
1 MARR
2 DATE 1900
2 ASSO @I2@
3 ROLE WITN
0 TRLR
`
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(witnessed)}); err != nil {
		t.Fatalf("import: %v", err)
	}
	families, _ := repository.ListAll(ctx, 10, readStore.ListFamilies)
	sources, _ := repository.ListAll(ctx, 10, readStore.ListSources)
	if len(families) != 1 || len(sources) != 1 {
		t.Fatalf("families %d, sources %d; want one each", len(families), len(sources))
	}
	familyID := families[0].ID
	assocs, err := readStore.ListAssociationsForFamily(ctx, domain.MainBranchID, familyID)
	if err != nil || len(assocs) != 1 {
		t.Fatalf("family associations = %+v, %v; want one", assocs, err)
	}
	assocID := assocs[0].ID
	input := func(factType domain.FactType, owner, factID uuid.UUID) command.CreateCitationInput {
		return command.CreateCitationInput{SourceID: sources[0].ID, FactType: string(factType), FactOwnerID: owner, FactID: &factID}
	}

	if _, err := handler.CreateCitation(ctx, input(domain.FactFamilyAssociation, familyID, assocID)); err != nil {
		t.Errorf("cite the family's association: %v", err)
	}
	for name, bad := range map[string]command.CreateCitationInput{
		"another owner":       input(domain.FactPersonAssociation, assocs[0].AssociateID, assocID),
		"no such association": input(domain.FactFamilyAssociation, familyID, uuid.New()),
		"person fact type for a family's association": input(domain.FactPersonAssociation, familyID, assocID),
	} {
		if _, err := handler.CreateCitation(ctx, bad); !errors.Is(err, command.ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", name, err)
		}
	}
}
