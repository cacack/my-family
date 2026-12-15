package command_test

import (
	"context"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// lifeEventMedia places three items under a person's baptism: one only
// there, one also on the record, and one also under an attribute.
const lifeEventMedia = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE register.jpg
2 FORM jpg
2 TITL Register
0 @M2@ OBJE
1 FILE portrait.jpg
2 FORM jpg
2 TITL Portrait
0 @M3@ OBJE
1 FILE ledger.jpg
2 FORM jpg
2 TITL Ledger
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M2@
1 BAPM
2 DATE 1880
2 OBJE @M1@
2 OBJE @M2@
2 OBJE @M3@
1 OCCU Farmer
2 OBJE @M3@
0 TRLR
`

// Deleting a life event moves the media placed under it onto its owner's
// record, so no item's fact_id names the deleted event, and an export still
// links each item from the owner's record (#1945).
func TestDeleteLifeEvent_MovesItsMediaOntoTheOwner(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(lifeEventMedia)}); err != nil {
		t.Fatalf("import: %v", err)
	}
	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	if len(persons) != 1 {
		t.Fatalf("persons = %d, want 1", len(persons))
	}
	personID := persons[0].ID
	events, err := readStore.ListEventsForPerson(ctx, domain.MainBranchID, personID)
	if err != nil {
		t.Fatalf("ListEventsForPerson: %v", err)
	}
	var baptism *repository.EventReadModel
	for i := range events {
		if events[i].FactType == domain.FactPersonBaptism {
			baptism = &events[i]
		}
	}
	if baptism == nil {
		t.Fatalf("events = %+v, want a baptism", events)
	}

	if err := handler.DeleteLifeEvent(ctx, baptism.ID, baptism.Version, ""); err != nil {
		t.Fatalf("DeleteLifeEvent: %v", err)
	}

	media, _, err := readStore.ListMediaForEntity(ctx, "person", personID, repository.DefaultListOptions())
	if err != nil || len(media) != 3 {
		t.Fatalf("media = %+v, %v; want 3 items", media, err)
	}
	for _, m := range media {
		places := m.Places()
		for _, p := range places {
			if p.FactID != nil && *p.FactID == baptism.ID {
				t.Errorf("%s keeps a place under the deleted baptism: %+v", m.Title, places)
			}
		}
		if !places[0].Equal(domain.MediaPlace{}) {
			t.Errorf("%s first place = %+v, want the owner's record", m.Title, places[0])
		}
		want := 1
		if m.Title == "Ledger" {
			want = 2 // the record, then the occupation it stays under
			if places[len(places)-1].FactType != domain.FactPersonOccupation {
				t.Errorf("Ledger places = %+v, want the occupation kept", places)
			}
		}
		if len(places) != want {
			t.Errorf("%s places = %+v, want %d", m.Title, places, want)
		}
	}

	out := exportGedcom(t, readStore)
	if strings.Contains(out, "BAPM") {
		t.Errorf("export still writes the deleted baptism:\n%s", out)
	}
	if got := strings.Count(out, "\n1 OBJE @"); got != 3 {
		t.Errorf("export links %d items from the person's record, want 3:\n%s", got, out)
	}
	if got := strings.Count(out, "\n2 OBJE @"); got != 1 {
		t.Errorf("export links %d items under a fact, want 1 (the occupation):\n%s", got, out)
	}
}
