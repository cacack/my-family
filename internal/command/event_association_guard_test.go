package command_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// eventAssociations has an ASSO under a family's census and one under a
// person's baptism, the second with a citation.
const eventAssociations = `0 HEAD
1 GEDC
2 VERS 7.0
0 @S1@ SOUR
1 TITL Register
0 @I1@ INDI
1 NAME A /B/
1 BAPM
2 DATE 1880
2 ASSO @I2@
3 ROLE GODP
3 SOUR @S1@
1 FAMS @F1@
0 @I2@ INDI
1 NAME C /D/
0 @F1@ FAM
1 HUSB @I1@
1 CENS
2 DATE 1900
2 ASSO @I2@
3 ROLE WITN
0 TRLR
`

// A life event an association sits under, and an association a citation
// names, cannot be deleted: export would lose the association or the
// citation (#1981).
func TestDelete_RefusesEventAssociationDependents(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(eventAssociations)}); err != nil {
		t.Fatalf("import: %v", err)
	}
	families, _ := repository.ListAll(ctx, 10, readStore.ListFamilies)
	if len(families) != 1 {
		t.Fatalf("families = %d, want 1", len(families))
	}
	family := families[0]
	ownerID := family.Partner1ID

	t.Run("family event with an association", func(t *testing.T) {
		events, err := readStore.ListEventsForFamily(ctx, domain.MainBranchID, family.ID)
		if err != nil || len(events) != 1 {
			t.Fatalf("family events = %+v, %v; want the census", events, err)
		}
		err = handler.DeleteLifeEvent(ctx, events[0].ID, events[0].Version, "")
		if !errors.Is(err, command.ErrLifeEventHasAssociations) {
			t.Errorf("DeleteLifeEvent = %v, want ErrLifeEventHasAssociations", err)
		}
	})

	if ownerID == nil {
		t.Fatal("family has no partner 1")
	}
	assocs, err := readStore.ListAssociationsForPerson(ctx, domain.MainBranchID, *ownerID)
	if err != nil {
		t.Fatalf("ListAssociationsForPerson: %v", err)
	}
	var baptism *repository.AssociationReadModel
	for i := range assocs {
		if assocs[i].PersonID == *ownerID {
			baptism = &assocs[i]
		}
	}
	if baptism == nil || baptism.FactID == nil {
		t.Fatalf("person associations = %+v; want one under the baptism", assocs)
	}

	t.Run("person event with an association", func(t *testing.T) {
		events, err := readStore.ListEventsForPerson(ctx, domain.MainBranchID, *ownerID)
		if err != nil {
			t.Fatalf("ListEventsForPerson: %v", err)
		}
		for _, e := range events {
			if e.ID != *baptism.FactID {
				continue
			}
			// The baptism has no citation of its own; the one under the ASSO
			// names the association, so only the association guard applies.
			err := handler.DeleteLifeEvent(ctx, e.ID, e.Version, "")
			if !errors.Is(err, command.ErrLifeEventHasAssociations) {
				t.Errorf("DeleteLifeEvent = %v, want ErrLifeEventHasAssociations", err)
			}
			return
		}
		t.Fatalf("no life event %s among %+v", *baptism.FactID, events)
	})

	t.Run("association with a citation", func(t *testing.T) {
		err := handler.DeleteAssociation(ctx, baptism.ID, baptism.Version, "")
		if !errors.Is(err, command.ErrAssociationHasCitations) {
			t.Errorf("DeleteAssociation = %v, want ErrAssociationHasCitations", err)
		}
	})

	t.Run("association without a citation", func(t *testing.T) {
		famAssocs, err := readStore.ListAssociationsForFamily(ctx, domain.MainBranchID, family.ID)
		if err != nil || len(famAssocs) != 1 {
			t.Fatalf("family associations = %+v, %v; want one", famAssocs, err)
		}
		if err := handler.DeleteAssociation(ctx, famAssocs[0].ID, famAssocs[0].Version, ""); err != nil {
			t.Errorf("DeleteAssociation: %v", err)
		}
	})
}
