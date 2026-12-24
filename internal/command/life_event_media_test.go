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
	return lifeEventMediaBranchWith(t, branchFixtureDeps{})
}

// lifeEventMediaBranchWith is lifeEventMediaBranch on a fixture built with deps.
func lifeEventMediaBranchWith(t *testing.T, deps branchFixtureDeps) (*branchFixture, *domain.Branch, repository.EventReadModel, repository.MediaReadModel) {
	t.Helper()
	ctx := context.Background()
	f := newBranchFixtureWith(deps)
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
	assertMergeMovedOffEvent(t, f, register.ID, baptism.ID, branch.ID)
	assertRebuildKeepsOnRecord(t, f, register.ID)
}

// A media item the branch edited before deleting the life event it sat under
// replays before the event's delete, when the projection leaves its move
// unapplied (the event is still there); the merge moves it once the delete is
// on main, and a rebuild of the log does the same (#2067).
func TestMergeBranch_MediaReplayedBeforeItsLifeEventDeleteMoves(t *testing.T) {
	ctx := context.Background()
	f, branch, baptism, register := lifeEventMediaBranch(t)
	onBranch := f.handler.WithBranch(branch)
	if _, err := onBranch.UpdateMedia(ctx, command.UpdateMediaInput{ID: register.ID, Title: ptr("Branch"), Version: register.Version}); err != nil {
		t.Fatalf("branch UpdateMedia: %v", err)
	}
	if err := onBranch.DeleteLifeEvent(ctx, baptism.ID, baptism.Version, "theory"); err != nil {
		t.Fatalf("branch DeleteLifeEvent: %v", err)
	}

	if _, err := f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID}); err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	places := mainPlaces(t, f, register.ID)
	if len(places) != 1 || !places[0].Equal(domain.MediaPlace{}) {
		t.Errorf("Register places = %+v, want it moved onto the person's record", places)
	}
	assertMergeMovedOffEvent(t, f, register.ID, baptism.ID, branch.ID)
	assertRebuildKeepsOnRecord(t, f, register.ID)
}

// A merge moves every item main placed under a life event the branch deleted,
// however many the owner has: more than the 10,000 an earlier sweep read
// (#2067).
func TestMergeBranch_DeletedLifeEventMovesEveryItemMainAdded(t *testing.T) {
	if testing.Short() {
		t.Skip("projects over 10,000 media items")
	}
	ctx := context.Background()
	f, branch, baptism, _ := lifeEventMediaBranch(t)
	if err := f.handler.WithBranch(branch).DeleteLifeEvent(ctx, baptism.ID, baptism.Version, "theory"); err != nil {
		t.Fatalf("branch DeleteLifeEvent: %v", err)
	}
	// Placed on main after the branch's delete, so the branch never saw them.
	projector := repository.NewProjector(f.readStore, nil)
	added := make([]uuid.UUID, 10001)
	for i := range added {
		m := domain.NewMedia("Page", "person", baptism.OwnerID)
		m.FactType, m.FactID = domain.FactPersonBaptism, &baptism.ID
		created := domain.NewMediaCreated(m)
		if err := f.eventStore.Append(ctx, m.ID, "Media", []domain.Event{created}, -1, repository.MainScope); err != nil {
			t.Fatal(err)
		}
		if err := projector.Project(ctx, created, 1, domain.MainBranchID); err != nil {
			t.Fatal(err)
		}
		added[i] = m.ID
	}

	if _, err := f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID}); err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	for _, id := range added {
		if places := mainPlaces(t, f, id); len(places) != 1 || !places[0].Equal(domain.MediaPlace{}) {
			t.Fatalf("item %s places = %+v, want it moved onto the person's record", id, places)
		}
	}
}

// When the merge's move of media off a life event it deleted fails, every
// stream is already on main; a resume finds the items still under the deleted
// event and moves them (#2067).
func TestResumeMerge_FinishesTheMoveOffADeletedLifeEvent(t *testing.T) {
	failing := &failingStreamsStore{}
	f, branch, baptism, register := lifeEventMediaBranchWith(t, branchFixtureDeps{
		wrapEvents: func(inner repository.EventStore) repository.EventStore {
			failing.EventStore = inner
			return failing
		},
	})
	ctx := context.Background()
	onBranch := f.handler.WithBranch(branch)
	if err := onBranch.DeleteLifeEvent(ctx, baptism.ID, baptism.Version, "theory"); err != nil {
		t.Fatalf("branch DeleteLifeEvent: %v", err)
	}
	if _, err := f.handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: register.ID, Title: ptr("Main"), Version: register.Version}); err != nil {
		t.Fatalf("main UpdateMedia: %v", err)
	}
	m, err := f.readStore.GetMedia(ctx, domain.BranchID(branch.ID), register.ID)
	if err != nil || m == nil {
		t.Fatalf("branch GetMedia = %v, %v", m, err)
	}
	if _, err := onBranch.UpdateMedia(ctx, command.UpdateMediaInput{ID: register.ID, Title: ptr("Branch"), Version: m.Version}); err != nil {
		t.Fatalf("branch UpdateMedia: %v", err)
	}

	failing.fail = true
	_, err = f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID,
		Resolutions: map[uuid.UUID]command.MergeResolution{register.ID: command.ResolveMain}})
	if !errors.Is(err, command.ErrMergePartiallyApplied) {
		t.Fatalf("MergeBranch = %v, want ErrMergePartiallyApplied", err)
	}
	if places := mainPlaces(t, f, register.ID); places[0].FactID == nil {
		t.Fatalf("Register places = %+v, want it still under the baptism after the failed move", places)
	}

	failing.fail = false
	if _, err := f.handler.ResumeMerge(ctx, command.ResumeMergeInput{BranchID: branch.ID}); err != nil {
		t.Fatalf("ResumeMerge: %v", err)
	}
	places := mainPlaces(t, f, register.ID)
	if len(places) != 1 || !places[0].Equal(domain.MediaPlace{}) {
		t.Errorf("Register places = %+v, want it moved onto the person's record", places)
	}
	assertMergeMovedOffEvent(t, f, register.ID, baptism.ID, branch.ID)
	if _, err := f.handler.ResumeMerge(ctx, command.ResumeMergeInput{BranchID: branch.ID}); err != nil {
		t.Fatalf("second ResumeMerge: %v", err)
	}
	assertMergeMovedOffEvent(t, f, register.ID, baptism.ID, branch.ID)
}

// failingStreamsStore refuses every AppendStreams while fail is set. A merge
// replays through Append, so only its move of media off deleted life events
// meets it.
type failingStreamsStore struct {
	repository.EventStore
	fail bool
}

func (s *failingStreamsStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	if s.fail {
		return errors.New("injected AppendStreams failure")
	}
	return s.EventStore.AppendStreams(ctx, appends, opts...)
}

// assertMergeMovedOffEvent checks that main's log holds exactly one move of
// the item off the life event, stamped with the merge of the branch.
func assertMergeMovedOffEvent(t *testing.T, f *branchFixture, mediaID, eventID, branchID uuid.UUID) {
	t.Helper()
	page, err := f.eventStore.ReadByStream(context.Background(), mediaID, domain.MainBranchID, 100, 0)
	if err != nil {
		t.Fatalf("ReadByStream: %v", err)
	}
	var moves []repository.StoredEvent
	for _, evt := range page.Events {
		decoded, err := evt.DecodeEvent()
		if err != nil {
			t.Fatal(err)
		}
		if u, ok := decoded.(domain.MediaUpdated); ok && u.Changes[domain.MediaUnplaceFactChange] == eventID.String() {
			moves = append(moves, evt)
		}
	}
	if len(moves) == 0 {
		t.Fatal("main's log has no move of the item off the deleted life event")
	}
	last := moves[len(moves)-1]
	metadata, err := last.DecodeMetadata()
	if err != nil {
		t.Fatal(err)
	}
	if metadata.MergedFromBranch == nil || metadata.MergedFromBranch.BranchID != branchID {
		t.Errorf("last move's metadata = %+v, want the merge of branch %s", metadata, branchID)
	}
	if len(moves) > 2 {
		t.Errorf("main's log has %d moves of the item off the event, want at most the branch's and the merge's", len(moves))
	}
}

// assertRebuildKeepsOnRecord rebuilds a read model from the fixture's log and
// checks the item is on its owner's record there too.
func assertRebuildKeepsOnRecord(t *testing.T, f *branchFixture, mediaID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	rebuilt := memory.NewReadModelStore()
	if res, err := repository.RebuildReadModel(ctx, f.eventStore, rebuilt, memory.NewBranchStore(), memory.NewSnapshotStore(f.eventStore)); err != nil || res.Failed != 0 {
		t.Fatalf("RebuildReadModel = %+v, %v", res, err)
	}
	m, err := rebuilt.GetMedia(ctx, domain.MainBranchID, mediaID)
	if err != nil || m == nil {
		t.Fatalf("rebuilt GetMedia = %v, %v", m, err)
	}
	if places := m.Places(); len(places) != 1 || !places[0].Equal(domain.MediaPlace{}) {
		t.Errorf("rebuilt places = %+v, want the item on its owner's record", places)
	}
}
