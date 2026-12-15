package command_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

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

// lifeEventMediaBranch imports lifeEventMedia on main, forks a branch, and
// returns the fixture, the branch, the baptism and the Register item placed
// only under it.
func lifeEventMediaBranch(t *testing.T) (*branchFixture, *domain.Branch, repository.EventReadModel, repository.MediaReadModel) {
	t.Helper()
	ctx := context.Background()
	f := newBranchFixture()
	if _, err := f.handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(lifeEventMedia)}); err != nil {
		t.Fatalf("import: %v", err)
	}
	events, err := repository.ListAll(ctx, 100, f.readStore.ListEvents)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(events, func(e repository.EventReadModel) bool { return e.FactType == domain.FactPersonBaptism })
	media, err := f.readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil {
		t.Fatal(err)
	}
	j := slices.IndexFunc(media, func(m repository.MediaReadModel) bool { return m.Title == "Register" })
	if i < 0 || j < 0 {
		t.Fatalf("baptism %d, Register %d: want both imported", i, j)
	}
	branch, err := f.handler.CreateBranch(ctx, "baptism-theory", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	return f, branch, events[i], media[j]
}

// mainPlaces returns the places main holds for a media item.
func mainPlaces(t *testing.T, f *branchFixture, id uuid.UUID) []domain.MediaPlace {
	t.Helper()
	m, err := f.readStore.GetMedia(context.Background(), domain.MainBranchID, id)
	if err != nil || m == nil {
		t.Fatalf("GetMedia(%s) = %v, %v", id, m, err)
	}
	return m.Places()
}

// A merge that keeps main's edit of a life event the branch deleted keeps the
// media placed under it there: the branch's move of the media, replayed on
// the media's own stream, finds the event still on main (#2067).
func TestMergeBranch_KeptLifeEventKeepsItsMedia(t *testing.T) {
	ctx := context.Background()
	f, branch, baptism, register := lifeEventMediaBranch(t)
	if err := f.handler.WithBranch(branch).DeleteLifeEvent(ctx, baptism.ID, baptism.Version, "theory"); err != nil {
		t.Fatalf("branch DeleteLifeEvent: %v", err)
	}
	if _, err := f.handler.UpdateLifeEvent(ctx, command.UpdateLifeEventInput{ID: baptism.ID, Version: baptism.Version, Place: command.Set("Cork")}); err != nil {
		t.Fatalf("main UpdateLifeEvent: %v", err)
	}

	if _, err := f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID,
		Resolutions: map[uuid.UUID]command.MergeResolution{baptism.ID: command.ResolveMain}}); err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	if e, _ := f.readStore.GetEvent(ctx, domain.MainBranchID, baptism.ID); e == nil {
		t.Fatal("main lost the baptism it kept")
	}
	places := mainPlaces(t, f, register.ID)
	if len(places) != 1 || places[0].FactID == nil || *places[0].FactID != baptism.ID {
		t.Errorf("Register places = %+v, want it still under the kept baptism", places)
	}
}

// A merge that replays a life event delete but keeps main's copy of a media
// item placed under it (its stream resolved to main) still moves the item off
// the deleted event, so no fact_id names it (#2067).
func TestMergeBranch_DeletedLifeEventMovesKeptMedia(t *testing.T) {
	ctx := context.Background()
	f, branch, baptism, register := lifeEventMediaBranch(t)
	onBranch := f.handler.WithBranch(branch)
	if err := onBranch.DeleteLifeEvent(ctx, baptism.ID, baptism.Version, "theory"); err != nil {
		t.Fatalf("branch DeleteLifeEvent: %v", err)
	}
	m, err := f.readStore.GetMedia(ctx, domain.BranchID(branch.ID), register.ID)
	if err != nil || m == nil {
		t.Fatalf("branch GetMedia = %v, %v", m, err)
	}
	if _, err := onBranch.UpdateMedia(ctx, command.UpdateMediaInput{ID: register.ID, Title: ptr("Branch"), Version: m.Version}); err != nil {
		t.Fatalf("branch UpdateMedia: %v", err)
	}
	if _, err := f.handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: register.ID, Title: ptr("Main"), Version: register.Version}); err != nil {
		t.Fatalf("main UpdateMedia: %v", err)
	}

	if _, err := f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID,
		Resolutions: map[uuid.UUID]command.MergeResolution{register.ID: command.ResolveMain}}); err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	if e, _ := f.readStore.GetEvent(ctx, domain.MainBranchID, baptism.ID); e != nil {
		t.Fatal("main kept the baptism the branch deleted")
	}
	places := mainPlaces(t, f, register.ID)
	if len(places) != 1 || !places[0].Equal(domain.MediaPlace{}) {
		t.Errorf("Register places = %+v, want it moved onto the person's record", places)
	}
}
