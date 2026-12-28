package command_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// raceFixture is a media group of three items (#2047): John's upload stores
// the file, and Jane's and a source's copies show it.
type raceFixture struct {
	*linkFixture
	events *restoreStore
	third  uuid.UUID // the source's copy
}

func newRaceFixture(t *testing.T) *raceFixture {
	t.Helper()
	ctx := context.Background()
	lf, events := newRacingLinkFixture(t)
	src, err := lf.f.handler.CreateSource(ctx, command.CreateSourceInput{SourceType: "book", Title: "Directory"})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	third, err := lf.f.handler.LinkMedia(ctx, command.LinkMediaInput{ID: lf.upload, EntityType: "source", EntityID: src.ID})
	if err != nil {
		t.Fatalf("LinkMedia: %v", err)
	}
	return &raceFixture{linkFixture: lf, events: events, third: third.ID}
}

func (rf *raceFixture) deletePerson(id uuid.UUID) error {
	ctx := context.Background()
	p, err := rf.f.readStore.GetPerson(ctx, domain.MainBranchID, id)
	if err != nil {
		return err
	}
	if p == nil {
		return command.ErrPersonNotFound
	}
	return rf.f.handler.DeletePerson(ctx, command.DeletePersonInput{ID: id, Version: p.Version})
}

func (rf *raceFixture) deleteMedia(t *testing.T, id uuid.UUID) error {
	t.Helper()
	return rf.f.handler.DeleteMedia(context.Background(), id, rf.get(t, id).Version, "")
}

func (rf *raceFixture) link(id uuid.UUID, ownerType string, owner uuid.UUID) error {
	_, err := rf.f.handler.LinkMedia(context.Background(), command.LinkMediaInput{ID: id, EntityType: ownerType, EntityID: owner})
	return err
}

// race runs planned, with won landing after planned has read the tree and
// before it writes, and checks that planned fails with a conflict and stores
// nothing.
func (rf *raceFixture) race(t *testing.T, planned, won func() error) {
	t.Helper()
	ctx := context.Background()
	var before []repository.StoredEvent
	rf.events.beforeAppend = func() {
		if err := won(); err != nil {
			t.Errorf("the command that lands first: %v", err)
		}
		before, _ = rf.f.eventStore.ReadAll(ctx, 0, 1000)
	}
	if err := planned(); !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("the command that lands second = %v, want ErrConcurrencyConflict", err)
	}
	after, err := rf.f.eventStore.ReadAll(ctx, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Errorf("the refused command stored %d events, want none", len(after)-len(before))
	}
}

// showsFile checks that item id shows a file main stores.
func (rf *raceFixture) showsFile(t *testing.T, id uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	holder, err := repository.MediaContentHolder(ctx, rf.f.readStore, domain.MainBranchID, rf.get(t, id))
	if err != nil || holder == nil {
		t.Fatalf("holder of %s = %v, %v; want an item storing the file", id, holder, err)
	}
	data, err := rf.f.readStore.GetMediaWithData(ctx, domain.MainBranchID, holder.ID)
	if err != nil || data == nil || !bytes.Equal(data.FileData, createTestJPEG()) {
		t.Errorf("the file of %s is not readable from %s: %v", id, holder.ID, err)
	}
}

// TestMediaGroup_RemovalsRace (#2047): of two concurrent removals from a
// group, one of the item that stores the file and one of its heir, the second
// to land conflicts whichever it is, and the item left still shows the file,
// also once the refused one is run again.
func TestMediaGroup_RemovalsRace(t *testing.T) {
	type removal func(t *testing.T, rf *raceFixture) error
	ownerOfFile := func(_ *testing.T, rf *raceFixture) error { return rf.deletePerson(rf.john) }
	ownerOfHeir := func(_ *testing.T, rf *raceFixture) error { return rf.deletePerson(rf.jane) }
	file := func(t *testing.T, rf *raceFixture) error { return rf.deleteMedia(t, rf.upload) }
	heir := func(t *testing.T, rf *raceFixture) error { return rf.deleteMedia(t, rf.copied) }
	for _, tt := range []struct {
		name         string
		planned, won removal
	}{
		{"file's owner, after heir's owner", ownerOfFile, ownerOfHeir},
		{"heir's owner, after file's owner", ownerOfHeir, ownerOfFile},
		{"file, after heir's owner", file, ownerOfHeir},
		{"heir's owner, after file", ownerOfHeir, file},
		{"file's owner, after heir", ownerOfFile, heir},
		{"heir, after file's owner", heir, ownerOfFile},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rf := newRaceFixture(t)
			rf.race(t, func() error { return tt.planned(t, rf) }, func() error { return tt.won(t, rf) })
			rf.showsFile(t, rf.third)
			if err := tt.planned(t, rf); err != nil {
				t.Fatalf("second try: %v", err)
			}
			rf.showsFile(t, rf.third)
			if !rf.get(t, rf.third).HasContent {
				t.Error("the last item does not store the file")
			}
		})
	}
}

// TestMediaGroup_RemovalsOfTwoStoredFilesRace: when two items of an imported
// group store the file, each removal leaves it to the other, so the second to
// land conflicts (#2047).
func TestMediaGroup_RemovalsOfTwoStoredFilesRace(t *testing.T) {
	ctx := context.Background()
	rf := newRaceFixture(t)
	copied, err := rf.f.readStore.GetMedia(ctx, domain.MainBranchID, rf.copied)
	if err != nil {
		t.Fatal(err)
	}
	attached := domain.NewMediaContentAttached(rf.copied, "image/jpeg", "directory.jpg", createTestJPEG(), nil)
	if err := rf.f.eventStore.Append(ctx, rf.copied, "Media", []domain.Event{attached}, copied.Version, repository.MainScope); err != nil {
		t.Fatal(err)
	}
	if err := repository.NewProjector(rf.f.readStore, nil).Project(ctx, attached, copied.Version+1, domain.MainBranchID); err != nil {
		t.Fatal(err)
	}
	rf.race(t, func() error { return rf.deletePerson(rf.john) }, func() error { return rf.deletePerson(rf.jane) })
	rf.showsFile(t, rf.third)
	if err := rf.deletePerson(rf.john); err != nil {
		t.Fatalf("second try: %v", err)
	}
	rf.showsFile(t, rf.third)
}

// TestLinkMedia_RacesOwnerDelete (#2047): of a link of an item and the delete
// of the item's owner, the second to land conflicts, so no copy is left
// without a file. The item is an upload in no group, of each kind of owner.
func TestLinkMedia_RacesOwnerDelete(t *testing.T) {
	ctx := context.Background()
	owners := map[string]func(t *testing.T, h *command.Handler) (uuid.UUID, func() error){
		"person": func(t *testing.T, h *command.Handler) (uuid.UUID, func() error) {
			p, err := h.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ann", Surname: "Roe"})
			if err != nil {
				t.Fatal(err)
			}
			return p.ID, func() error {
				return h.DeletePerson(ctx, command.DeletePersonInput{ID: p.ID, Version: p.Version})
			}
		},
		"family": func(t *testing.T, h *command.Handler) (uuid.UUID, func() error) {
			p, err := h.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ann", Surname: "Roe"})
			if err != nil {
				t.Fatal(err)
			}
			f, err := h.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &p.ID})
			if err != nil {
				t.Fatal(err)
			}
			return f.ID, func() error {
				return h.DeleteFamily(ctx, command.DeleteFamilyInput{ID: f.ID, Version: f.Version})
			}
		},
		"source": func(t *testing.T, h *command.Handler) (uuid.UUID, func() error) {
			s, err := h.CreateSource(ctx, command.CreateSourceInput{SourceType: "book", Title: "Album"})
			if err != nil {
				t.Fatal(err)
			}
			return s.ID, func() error { return h.DeleteSource(ctx, s.ID, s.Version, "") }
		},
	}
	for ownerType, create := range owners {
		for _, deleteFirst := range []bool{true, false} {
			name := ownerType + " delete lands second"
			if deleteFirst {
				name = ownerType + " delete lands first"
			}
			t.Run(name, func(t *testing.T) {
				rf := newRaceFixture(t)
				owner, del := create(t, rf.f.handler)
				up, err := rf.f.handler.UploadMedia(ctx, command.UploadMediaInput{
					EntityType: ownerType, EntityID: owner, Title: "Page", Filename: "page.jpg", FileData: createTestJPEG(),
				})
				if err != nil {
					t.Fatalf("UploadMedia: %v", err)
				}
				link := func() error { return rf.link(up.ID, "person", rf.jane) }
				if deleteFirst {
					rf.race(t, link, del)
				} else {
					rf.race(t, del, link)
					if err := del(); err != nil {
						t.Fatalf("second delete: %v", err)
					}
				}
				items := rf.personMedia(t, domain.MainBranchID, rf.jane)
				want := 2 // the fixture's copy and the new one
				if deleteFirst {
					want = 1
				}
				if len(items) != want {
					t.Errorf("Jane has %d items, want %d", len(items), want)
				}
				for _, m := range items {
					rf.showsFile(t, m.ID)
				}
			})
		}
	}
}

// TestLinkMedia_RacesDeleteOfTheNewOwner (#2047): of a link and the delete of
// the owner it links to, no copy is left on an owner that is gone, whichever
// lands first.
func TestLinkMedia_RacesDeleteOfTheNewOwner(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (rf *raceFixture, ann uuid.UUID, link, del func() error) {
		rf = newRaceFixture(t)
		p, err := rf.f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ann", Surname: "Roe"})
		if err != nil {
			t.Fatal(err)
		}
		return rf, p.ID,
			func() error { return rf.link(rf.upload, "person", p.ID) },
			func() error { return rf.deletePerson(p.ID) }
	}
	noCopy := func(t *testing.T, rf *raceFixture, ann uuid.UUID) {
		t.Helper()
		if items := rf.personMedia(t, domain.MainBranchID, ann); len(items) != 0 {
			t.Errorf("the deleted owner has %d items, want none", len(items))
		}
		rf.showsFile(t, rf.third)
	}
	t.Run("delete lands first", func(t *testing.T) {
		rf, ann, link, del := setup(t)
		rf.race(t, link, del)
		noCopy(t, rf, ann)
		if err := link(); !errors.Is(err, command.ErrMediaOwnerNotFound) {
			t.Errorf("second try = %v, want ErrMediaOwnerNotFound", err)
		}
	})
	t.Run("delete lands second", func(t *testing.T) {
		rf, ann, link, del := setup(t)
		rf.events.beforeAppend = func() {
			if err := link(); err != nil {
				t.Errorf("link: %v", err)
			}
		}
		if err := del(); err != nil {
			t.Fatalf("delete: %v", err)
		}
		noCopy(t, rf, ann)
	})
}

// TestMedia_OfAnOwnerThatIsGone: an item left behind by a deleted owner is not
// found, rather than in a conflict no retry can clear.
func TestMedia_OfAnOwnerThatIsGone(t *testing.T) {
	ctx := context.Background()
	rf := newRaceFixture(t)
	stray := rf.get(t, rf.copied)
	if err := rf.deletePerson(rf.jane); err != nil {
		t.Fatal(err)
	}
	group := uuid.New()
	stray.GroupID = &group // of its own, so that no item stores a file
	if err := rf.f.readStore.SaveMedia(ctx, domain.MainBranchID, stray); err != nil {
		t.Fatal(err)
	}
	if err := rf.link(stray.ID, "person", rf.john); !errors.Is(err, command.ErrMediaNotFound) {
		t.Errorf("LinkMedia = %v, want ErrMediaNotFound", err)
	}
	_, err := rf.f.handler.AttachMediaContent(ctx, command.AttachMediaContentInput{ID: stray.ID, Filename: "a.jpg", FileData: createTestJPEG()})
	if !errors.Is(err, command.ErrMediaNotFound) {
		t.Errorf("AttachMediaContent = %v, want ErrMediaNotFound", err)
	}
}

// TestLinkMedia_RacesLinkOfAnotherItem (#2047): links of two items of one
// group to one owner leave them one copy, and the second to land conflicts.
// Links to different owners, one after the other, all succeed.
func TestLinkMedia_RacesLinkOfAnotherItem(t *testing.T) {
	ctx := context.Background()
	rf := newRaceFixture(t)
	var people []uuid.UUID
	for range 3 {
		p, err := rf.f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ann", Surname: "Roe"})
		if err != nil {
			t.Fatal(err)
		}
		people = append(people, p.ID)
	}
	rf.race(t,
		func() error { return rf.link(rf.upload, "person", people[0]) },
		func() error { return rf.link(rf.copied, "person", people[0]) })
	if items := rf.personMedia(t, domain.MainBranchID, people[0]); len(items) != 1 {
		t.Errorf("the owner has %d copies, want 1", len(items))
	}
	if err := rf.link(rf.upload, "person", people[0]); !errors.Is(err, command.ErrMediaAlreadyLinked) {
		t.Errorf("second try = %v, want ErrMediaAlreadyLinked", err)
	}

	for i, item := range []uuid.UUID{rf.upload, rf.copied} {
		if err := rf.link(item, "person", people[i+1]); err != nil {
			t.Errorf("link to another owner: %v", err)
		}
	}
}

// groupWithoutFile adds a group of an item of John's and one of Jane's that
// store no file, as an import of a file it did not find makes.
func (rf *raceFixture) groupWithoutFile(t *testing.T) []uuid.UUID {
	t.Helper()
	ctx := context.Background()
	group := uuid.New()
	var items []uuid.UUID
	for _, owner := range []uuid.UUID{rf.john, rf.jane} {
		m := domain.NewMedia("Portrait", "person", owner)
		e := domain.NewMediaCreated(m)
		e.GroupID = &group
		if err := rf.f.eventStore.Append(ctx, m.ID, "Media", []domain.Event{e}, -1, repository.MainScope); err != nil {
			t.Fatal(err)
		}
		if err := repository.NewProjector(rf.f.readStore, nil).Project(ctx, e, 1, domain.MainBranchID); err != nil {
			t.Fatal(err)
		}
		items = append(items, m.ID)
	}
	return items
}

// TestAttachMediaContent_RacesTheGroup (#2047): a file attached to an item of
// a group that has none conflicts with one attached to another item, and with
// the delete of the item's owner.
func TestAttachMediaContent_RacesTheGroup(t *testing.T) {
	ctx := context.Background()
	for name, won := range map[string]func(rf *raceFixture, attach func(uuid.UUID) error) error{
		"attach to another item": func(rf *raceFixture, attach func(uuid.UUID) error) error { return attach(rf.copied) },
		"owner delete":           func(rf *raceFixture, _ func(uuid.UUID) error) error { return rf.deletePerson(rf.john) },
	} {
		t.Run(name, func(t *testing.T) {
			rf := newRaceFixture(t)
			items := rf.groupWithoutFile(t)
			rf.copied = items[1]
			attach := func(id uuid.UUID) error {
				_, err := rf.f.handler.AttachMediaContent(ctx, command.AttachMediaContentInput{ID: id, Filename: "a.jpg", FileData: createTestJPEG()})
				return err
			}
			rf.race(t, func() error { return attach(items[0]) }, func() error { return won(rf, attach) })
		})
	}
}

// groupReadHook runs beforeList ahead of the second listing of a media group.
type groupReadHook struct {
	repository.ReadModelStore
	lists      int
	beforeList func()
}

func (s *groupReadHook) ListMediaInGroup(ctx context.Context, branchID domain.BranchID, groupID uuid.UUID) ([]repository.MediaReadModel, error) {
	s.lists++
	if s.lists == 2 {
		s.beforeList()
	}
	return s.ReadModelStore.ListMediaInGroup(ctx, branchID, groupID)
}

// TestAttachMediaContent_FileTakenBeforeTheCheck (#2047): a file another item
// of the group takes after the attach found none, and before it reads the
// versions it checks, refuses the attach, so the group stores one file.
func TestAttachMediaContent_FileTakenBeforeTheCheck(t *testing.T) {
	ctx := context.Background()
	rf := newRaceFixture(t)
	items := rf.groupWithoutFile(t)
	attach := func(h *command.Handler, id uuid.UUID) error {
		_, err := h.AttachMediaContent(ctx, command.AttachMediaContentInput{ID: id, Filename: "a.jpg", FileData: createTestJPEG()})
		return err
	}
	hook := &groupReadHook{ReadModelStore: rf.f.readStore, beforeList: func() {
		if err := attach(rf.f.handler, items[1]); err != nil {
			t.Errorf("the attach that lands first: %v", err)
		}
	}}
	if err := attach(command.NewHandler(rf.f.eventStore, hook), items[0]); !errors.Is(err, command.ErrMediaHasContent) {
		t.Errorf("the attach that lands second = %v, want ErrMediaHasContent", err)
	}
	if rf.get(t, items[0]).HasContent || !rf.get(t, items[1]).HasContent {
		t.Error("want the file on the item that took it first only")
	}
}

// TestDeletePerson_PassesOverAnItemWithoutOwner: an item left behind by an
// owner that is gone is not given the group's file.
func TestDeletePerson_PassesOverAnItemWithoutOwner(t *testing.T) {
	ctx := context.Background()
	rf := newRaceFixture(t)
	stray := rf.get(t, rf.copied)
	stray.EntityID = uuid.New()
	if err := rf.f.readStore.SaveMedia(ctx, domain.MainBranchID, stray); err != nil {
		t.Fatal(err)
	}
	if err := rf.deletePerson(rf.john); err != nil {
		t.Fatalf("DeletePerson: %v", err)
	}
	if rf.get(t, rf.copied).HasContent || !rf.get(t, rf.third).HasContent {
		t.Error("the file went to the item without an owner, want it on the source's")
	}
}

// TestMergePersons_HandsFileToAFamilyItChecks: a merge that hands a dropped
// item's file to a copy of a family whose child links it also checks names
// that family's stream once.
func TestMergePersons_HandsFileToAFamilyItChecks(t *testing.T) {
	ctx := context.Background()
	f := newBranchFixture()
	lf := &linkFixture{f: f}
	parent, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ann", Surname: "Doe"})
	if err != nil {
		t.Fatal(err)
	}
	family, err := f.handler.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &parent.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []*uuid.UUID{&lf.john, &lf.jane} {
		res, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Person", Surname: "Doe"})
		if err != nil {
			t.Fatal(err)
		}
		*p = res.ID
		if _, err := f.handler.LinkChild(ctx, command.LinkChildInput{FamilyID: family.ID, ChildID: res.ID}); err != nil {
			t.Fatal(err)
		}
	}
	up, err := f.handler.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: lf.john, Title: "Directory", Filename: "directory.jpg", FileData: createTestJPEG(),
	})
	if err != nil {
		t.Fatal(err)
	}
	familys, err := f.handler.LinkMedia(ctx, command.LinkMediaInput{ID: up.ID, EntityType: "family", EntityID: family.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.handler.LinkMedia(ctx, command.LinkMediaInput{ID: up.ID, EntityType: "person", EntityID: lf.jane}); err != nil {
		t.Fatal(err)
	}

	// The family changes after the merge compared its child links and before it
	// reads the family again as the copy's owner: the older read decides.
	jane, _ := f.readStore.GetPerson(ctx, domain.MainBranchID, lf.jane)
	john, _ := f.readStore.GetPerson(ctx, domain.MainBranchID, lf.john)
	hook := &afterGroupRead{ReadModelStore: f.readStore, then: func() {
		fam, err := f.readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.handler.UpdateFamily(ctx, command.UpdateFamilyInput{ID: family.ID, MarriagePlace: command.Set("Lyon"), Version: fam.Version}); err != nil {
			t.Fatal(err)
		}
	}}
	_, err = command.NewHandler(f.eventStore, hook).MergePersons(ctx, command.MergePersonsInput{
		SurvivorID: lf.jane, MergedID: lf.john, SurvivorVersion: jane.Version, MergedVersion: john.Version,
	})
	if !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Errorf("merge around a change of the family = %v, want ErrConcurrencyConflict", err)
	}

	lf.mergeLinked(t, f.handler, domain.MainBranchID, lf.jane, lf.john)
	if !lf.get(t, familys.ID).HasContent {
		t.Error("the family's copy does not store the file")
	}
}

// TestDeletePerson_HeirMovedByAMerge: a merge that moves the last copy to
// another person, after a delete of the file's owner read the group and before
// it looks the copy's owner up, makes the delete conflict, not take the copy
// for one without an owner and lose its file.
func TestDeletePerson_HeirMovedByAMerge(t *testing.T) {
	ctx := context.Background()
	lf := newLinkFixture(t)
	mary, err := lf.f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Mary", Surname: "Doe"})
	if err != nil {
		t.Fatal(err)
	}
	hook := &afterGroupRead{ReadModelStore: lf.f.readStore, then: func() {
		lf.mergeLinked(t, lf.f.handler, domain.MainBranchID, mary.ID, lf.jane)
	}}
	john, err := lf.f.readStore.GetPerson(ctx, domain.MainBranchID, lf.john)
	if err != nil {
		t.Fatal(err)
	}
	del := command.DeletePersonInput{ID: lf.john, Version: john.Version}
	if err := command.NewHandler(lf.f.eventStore, hook).DeletePerson(ctx, del); !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("DeletePerson = %v, want ErrConcurrencyConflict", err)
	}
	if err := lf.f.handler.DeletePerson(ctx, del); err != nil {
		t.Fatalf("second try: %v", err)
	}
	if !lf.get(t, lf.copied).HasContent {
		t.Error("the copy that is left does not store the file")
	}
}

// afterGroupRead runs then once, after the first listing of a media group.
type afterGroupRead struct {
	repository.ReadModelStore
	then func()
}

func (s *afterGroupRead) ListMediaInGroup(ctx context.Context, branchID domain.BranchID, groupID uuid.UUID) ([]repository.MediaReadModel, error) {
	items, err := s.ReadModelStore.ListMediaInGroup(ctx, branchID, groupID)
	if then := s.then; then != nil {
		s.then = nil
		then()
	}
	return items, err
}
