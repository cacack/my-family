package command_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// droppedCopy merges Jane into John, which drops her copy of the group, and
// returns the copy's version before the delete.
func (lf *linkFixture) droppedCopy(t *testing.T) int64 {
	t.Helper()
	before := lf.get(t, lf.copied).Version
	lf.mergeLinked(t, lf.f.handler, domain.MainBranchID, lf.john, lf.jane)
	if m, _ := lf.f.readStore.GetMedia(context.Background(), domain.MainBranchID, lf.copied); m != nil {
		t.Fatalf("Jane's copy survived the merge: %+v", m)
	}
	return before
}

// dropAgain merges John into a new person, Alice, who has a copy of her own,
// which drops the restored copy once more. It returns Alice.
func (lf *linkFixture) dropAgain(t *testing.T) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	alice, err := lf.f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Alice", Surname: "Doe"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}
	if _, err := lf.f.handler.LinkMedia(ctx, command.LinkMediaInput{ID: lf.upload, EntityType: "person", EntityID: alice.ID}); err != nil {
		t.Fatalf("LinkMedia: %v", err)
	}
	lf.mergeLinked(t, lf.f.handler, domain.MainBranchID, alice.ID, lf.john)
	if m, _ := lf.f.readStore.GetMedia(ctx, domain.MainBranchID, lf.copied); m != nil {
		t.Fatalf("the copy survived the second merge: %+v", m)
	}
	return alice.ID
}

// TestRollbackMedia_RestoresDroppedCopy: a rollback of the copy a person merge
// dropped to a version before the merge restores it (#2077), owned by the
// survivor, with that version's fields and the tags the delete removed. It
// does not take back the profile photo mark the survivor's item took, and
// the kept item keeps the tags it took.
func TestRollbackMedia_RestoresDroppedCopy(t *testing.T) {
	ctx := context.Background()
	lf := newLinkFixture(t)
	lf.tag(t, lf.copied, &lf.jane, 5)
	lf.tag(t, lf.copied, nil, 30)
	if _, err := lf.f.handler.UpdateMedia(ctx, command.UpdateMediaInput{
		ID: lf.copied, ProfilePhoto: new(true), Version: lf.get(t, lf.copied).Version,
	}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	lf.updateCopy(t, command.UpdateMediaInput{Description: command.Set("Page 4")})
	described := lf.get(t, lf.copied).Version
	lf.updateCopy(t, command.UpdateMediaInput{Description: command.Set("Page 5")})
	before := lf.droppedCopy(t)

	res, err := lf.f.handler.RollbackMedia(ctx, lf.copied, described)
	if err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	if res.NewVersion != before+3 {
		t.Errorf("new version = %d, want %d: the delete, the restore and the rollback's update", res.NewVersion, before+3)
	}
	m := lf.get(t, lf.copied)
	if m.EntityID != lf.john || m.Description != "Page 4" || m.ProfilePhoto || m.Version != res.NewVersion {
		t.Errorf("restored copy = %+v, want John's, described Page 4, not his profile photo, at version %d", m, res.NewVersion)
	}
	if !m.Restriction.IsPrivate() || m.GroupID == nil || *m.GroupID != *lf.get(t, lf.upload).GroupID {
		t.Errorf("restored copy = %+v, want private and in the group", m)
	}
	// The description is the group's (#1868): the upload takes it too.
	if got := lf.get(t, lf.upload).Description; got != "Page 4" {
		t.Errorf("upload description = %q, want the group's Page 4", got)
	}
	photos, err := lf.f.readStore.ListProfilePhotos(ctx, domain.MainBranchID, []uuid.UUID{lf.john})
	if err != nil || len(photos) != 1 || photos[0].ID != lf.upload {
		t.Errorf("John's profile photos = %+v, %v; want only the upload", photos, err)
	}

	tags, err := lf.f.readStore.ListMediaTagsForMedia(ctx, domain.MainBranchID, lf.copied)
	if err != nil || len(tags) != 2 {
		t.Fatalf("restored tags = %+v, %v; want two", tags, err)
	}
	for _, tag := range tags {
		named := tag.PersonID != nil && *tag.PersonID == lf.john
		if (tag.Left == 5) != named || (tag.Left == 30) != (tag.PersonID == nil) {
			t.Errorf("restored tag %+v, want Jane's at 5 naming John and an unknown face at 30", tag)
		}
	}
	if kept, err := lf.f.readStore.ListMediaTagsForMedia(ctx, domain.MainBranchID, lf.upload); err != nil || len(kept) != 2 {
		t.Errorf("kept item tags = %+v, %v; want the two it took", kept, err)
	}

	// Restored, the item rolls back as any other; its owner stays.
	if _, err := lf.f.handler.RollbackMedia(ctx, lf.copied, 1); err != nil {
		t.Fatalf("RollbackMedia after the restore: %v", err)
	}
	if m := lf.get(t, lf.copied); m.EntityID != lf.john || m.Description != "" {
		t.Errorf("copy rolled back to version 1 = %+v, want John's with no description", m)
	}
}

// TestRollbackMedia_RestoreRefused: a deleted item is restored only from a
// person merge's drop, to a version before it, on main, and only while the
// person the merge left and an item of its group still exist.
func TestRollbackMedia_RestoreRefused(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		setup   func(t *testing.T, lf *linkFixture) (*command.Handler, int64)
		wantErr error
	}{
		{"deleted by hand", func(t *testing.T, lf *linkFixture) (*command.Handler, int64) {
			if err := lf.f.handler.DeleteMedia(ctx, lf.copied, lf.get(t, lf.copied).Version, "unlink"); err != nil {
				t.Fatalf("DeleteMedia: %v", err)
			}
			return lf.f.handler, 1
		}, command.ErrRollbackDeletedEntity},
		{"to the delete", func(t *testing.T, lf *linkFixture) (*command.Handler, int64) {
			return lf.f.handler, lf.droppedCopy(t) + 1
		}, command.ErrRollbackInvalidVersion},
		{"to version 0", func(t *testing.T, lf *linkFixture) (*command.Handler, int64) {
			lf.droppedCopy(t)
			return lf.f.handler, 0
		}, command.ErrRollbackInvalidVersion},
		{"on a branch", func(t *testing.T, lf *linkFixture) (*command.Handler, int64) {
			before := lf.droppedCopy(t)
			branch, err := lf.f.handler.CreateBranch(ctx, "research", "")
			if err != nil {
				t.Fatalf("CreateBranch: %v", err)
			}
			return lf.f.handler.WithBranch(branch), before
		}, command.ErrRollbackNotBranchScoped},
		{"survivor deleted since", func(t *testing.T, lf *linkFixture) (*command.Handler, int64) {
			before := lf.droppedCopy(t)
			john, _ := lf.f.readStore.GetPerson(ctx, domain.MainBranchID, lf.john)
			if err := lf.f.handler.DeletePerson(ctx, command.DeletePersonInput{ID: lf.john, Version: john.Version}); err != nil {
				t.Fatalf("DeletePerson: %v", err)
			}
			return lf.f.handler, before
		}, command.ErrRestoreOwnerMissing},
		{"group gone since", func(t *testing.T, lf *linkFixture) (*command.Handler, int64) {
			before := lf.droppedCopy(t)
			if err := lf.f.handler.DeleteMedia(ctx, lf.upload, lf.get(t, lf.upload).Version, "unlink"); err != nil {
				t.Fatalf("DeleteMedia: %v", err)
			}
			return lf.f.handler, before
		}, command.ErrRestoreGroupGone},
		{"to an earlier drop", func(t *testing.T, lf *linkFixture) (*command.Handler, int64) {
			dropped := lf.droppedCopy(t) + 1
			if _, err := lf.f.handler.RollbackMedia(ctx, lf.copied, dropped-1); err != nil {
				t.Fatalf("RollbackMedia: %v", err)
			}
			lf.dropAgain(t)
			return lf.f.handler, dropped
		}, command.ErrRollbackInvalidVersion},
		{"a person's id", func(t *testing.T, lf *linkFixture) (*command.Handler, int64) {
			jane, _ := lf.f.readStore.GetPerson(ctx, domain.MainBranchID, lf.jane)
			if err := lf.f.handler.DeletePerson(ctx, command.DeletePersonInput{ID: lf.jane, Version: jane.Version}); err != nil {
				t.Fatalf("DeletePerson: %v", err)
			}
			lf.copied = lf.jane
			return lf.f.handler, 1
		}, query.ErrNoEvents},
		{"a photo tag's id", func(t *testing.T, lf *linkFixture) (*command.Handler, int64) {
			lf.tag(t, lf.upload, &lf.john, 5)
			tags, err := lf.f.readStore.ListMediaTagsForMedia(ctx, domain.MainBranchID, lf.upload)
			if err != nil || len(tags) != 1 {
				t.Fatalf("tags = %+v, %v; want one", tags, err)
			}
			lf.copied = tags[0].ID
			return lf.f.handler, 1
		}, query.ErrNoEvents},
		{"never existed", func(t *testing.T, lf *linkFixture) (*command.Handler, int64) {
			lf.copied = uuid.New()
			return lf.f.handler, 1
		}, query.ErrNoEvents},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lf := newLinkFixture(t)
			h, version := tt.setup(t, lf)
			before, _ := lf.f.eventStore.ReadStream(ctx, lf.copied)
			if _, err := h.RollbackMedia(ctx, lf.copied, version); !errors.Is(err, tt.wantErr) {
				t.Errorf("RollbackMedia = %v, want %v", err, tt.wantErr)
			}
			if after, _ := lf.f.eventStore.ReadStream(ctx, lf.copied); len(after) != len(before) {
				t.Errorf("stream went from %d to %d events, want no write", len(before), len(after))
			}
		})
	}
}

// TestRollbackMedia_RestoreFollowsMerges: the copy goes to the person its
// owner's survivor was merged into later.
func TestRollbackMedia_RestoreFollowsMerges(t *testing.T) {
	ctx := context.Background()
	lf := newLinkFixture(t)
	before := lf.droppedCopy(t)
	bob, err := lf.f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Bob", Surname: "Doe"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}
	lf.mergeLinked(t, lf.f.handler, domain.MainBranchID, bob.ID, lf.john)
	if _, err := lf.f.handler.RollbackMedia(ctx, lf.copied, before); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	if m := lf.get(t, lf.copied); m.EntityID != bob.ID {
		t.Errorf("restored copy owner = %s, want Bob %s", m.EntityID, bob.ID)
	}
}

// TestRollbackMedia_RestoreTakesGroupFields: the copy comes back with the
// title, description and private mark its group was given after the merge,
// not those it had when dropped (#1868).
func TestRollbackMedia_RestoreTakesGroupFields(t *testing.T) {
	ctx := context.Background()
	lf := newLinkFixture(t)
	before := lf.droppedCopy(t)
	if _, err := lf.f.handler.UpdateMedia(ctx, command.UpdateMediaInput{
		ID: lf.upload, Title: new("Renamed"), Description: command.Set("Later"), Private: new(false),
		Version: lf.get(t, lf.upload).Version,
	}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	if _, err := lf.f.handler.RollbackMedia(ctx, lf.copied, before); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	if m := lf.get(t, lf.copied); m.Title != "Renamed" || m.Description != "Later" || m.Restriction.IsPrivate() {
		t.Errorf("restored copy = %+v, want the group's title, description and public mark", m)
	}
	if m := lf.get(t, lf.upload); m.Title != "Renamed" || m.Description != "Later" || m.Restriction.IsPrivate() {
		t.Errorf("upload = %+v, want its fields unchanged", m)
	}
}

// TestRollbackMedia_RestoreTwiceKeepsTags: an item restored, dropped by
// another merge and restored again comes back with its tags once, not with
// those its first delete removed as well.
func TestRollbackMedia_RestoreTwiceKeepsTags(t *testing.T) {
	ctx := context.Background()
	lf := newLinkFixture(t)
	lf.tag(t, lf.copied, &lf.jane, 5)
	if _, err := lf.f.handler.RollbackMedia(ctx, lf.copied, lf.droppedCopy(t)); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	before := lf.get(t, lf.copied).Version
	alice := lf.dropAgain(t)
	if _, err := lf.f.handler.RollbackMedia(ctx, lf.copied, before); err != nil {
		t.Fatalf("second RollbackMedia: %v", err)
	}
	tags, err := lf.f.readStore.ListMediaTagsForMedia(ctx, domain.MainBranchID, lf.copied)
	if err != nil || len(tags) != 1 || tags[0].PersonID == nil || *tags[0].PersonID != alice {
		t.Errorf("tags after the second restore = %+v, %v; want one naming Alice", tags, err)
	}
}

// newRacingLinkFixture is newLinkFixture on a log whose next append another
// command can be run ahead of.
func newRacingLinkFixture(t *testing.T) (*linkFixture, *restoreStore) {
	t.Helper()
	var events *restoreStore
	lf := newLinkFixtureWith(t, branchFixtureDeps{wrapEvents: func(store repository.EventStore) repository.EventStore {
		events = &restoreStore{EventStore: store.(*memory.EventStore)}
		return events
	}})
	return lf, events
}

// TestRollbackMedia_RestoreRacesGroupChange (#2081): the delete of the last
// item holding the group's file, or of the person the copy goes to, or a
// change of the group's private mark, made between a restore's checks and its
// write, fails the restore, which stores nothing; a second try decides on the
// tree as it is.
func TestRollbackMedia_RestoreRacesGroupChange(t *testing.T) {
	ctx := context.Background()
	deleteUpload := func(t *testing.T, lf *linkFixture) {
		if err := lf.f.handler.DeleteMedia(ctx, lf.upload, lf.get(t, lf.upload).Version, "unlink"); err != nil {
			t.Errorf("DeleteMedia: %v", err)
		}
	}
	tests := []struct {
		name      string
		change    func(t *testing.T, lf *linkFixture)
		wantRetry error
	}{
		{"last item deleted", deleteUpload, command.ErrRestoreGroupGone},
		{"owner deleted", func(t *testing.T, lf *linkFixture) {
			john, _ := lf.f.readStore.GetPerson(ctx, domain.MainBranchID, lf.john)
			if err := lf.f.handler.DeletePerson(ctx, command.DeletePersonInput{ID: lf.john, Version: john.Version}); err != nil {
				t.Errorf("DeletePerson: %v", err)
			}
		}, command.ErrRestoreOwnerMissing},
		{"private mark cleared", func(t *testing.T, lf *linkFixture) {
			if _, err := lf.f.handler.UpdateMedia(ctx, command.UpdateMediaInput{
				ID: lf.upload, Private: new(false), Version: lf.get(t, lf.upload).Version,
			}); err != nil {
				t.Errorf("UpdateMedia: %v", err)
			}
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lf, events := newRacingLinkFixture(t)
			version := lf.droppedCopy(t)
			before, err := lf.f.eventStore.ReadStream(ctx, lf.copied)
			if err != nil {
				t.Fatal(err)
			}
			events.beforeAppend = func() { tt.change(t, lf) }
			if _, err := lf.f.handler.RollbackMedia(ctx, lf.copied, version); !errors.Is(err, repository.ErrMainMoved) {
				t.Fatalf("RollbackMedia = %v, want ErrMainMoved", err)
			}
			after, err := lf.f.eventStore.ReadStream(ctx, lf.copied)
			if err != nil {
				t.Fatal(err)
			}
			if len(after) != len(before) {
				t.Errorf("the refused restore stored %d events", len(after)-len(before))
			}
			if m, err := lf.f.readStore.GetMedia(ctx, domain.MainBranchID, lf.copied); err != nil || m != nil {
				t.Errorf("copy = %+v, %v; want it still gone", m, err)
			}

			_, err = lf.f.handler.RollbackMedia(ctx, lf.copied, version)
			if !errors.Is(err, tt.wantRetry) {
				t.Fatalf("second RollbackMedia = %v, want %v", err, tt.wantRetry)
			}
			if tt.wantRetry == nil && lf.get(t, lf.copied).Restriction.IsPrivate() {
				t.Error("the copy came back private, want the group's public mark")
			}
		})
	}
}

// TestRollbackMedia_GroupChangeRacesRestore (#2081): a delete of the group's
// file or a change of its private mark planned before a restore and written
// after it conflicts, so neither misses the item the restore brought back.
func TestRollbackMedia_GroupChangeRacesRestore(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(lf *linkFixture, version int64) error{
		"last item deleted": func(lf *linkFixture, version int64) error {
			return lf.f.handler.DeleteMedia(ctx, lf.upload, version, "unlink")
		},
		"private mark cleared": func(lf *linkFixture, version int64) error {
			_, err := lf.f.handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: lf.upload, Private: new(false), Version: version})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			lf, events := newRacingLinkFixture(t)
			version := lf.droppedCopy(t)
			events.beforeAppend = func() {
				if _, err := lf.f.handler.RollbackMedia(ctx, lf.copied, version); err != nil {
					t.Errorf("RollbackMedia: %v", err)
				}
			}
			if err := change(lf, lf.get(t, lf.upload).Version); !errors.Is(err, repository.ErrConcurrencyConflict) {
				t.Fatalf("change = %v, want ErrConcurrencyConflict", err)
			}
			if err := change(lf, lf.get(t, lf.upload).Version); err != nil {
				t.Fatalf("change again: %v", err)
			}
			m := lf.get(t, lf.copied)
			switch name {
			case "last item deleted":
				if !m.HasContent {
					t.Error("the restored copy lost the group's file")
				}
			case "private mark cleared":
				if m.Restriction.IsPrivate() {
					t.Error("the restored copy kept the private mark the group dropped")
				}
			}
		})
	}
}

// TestRollbackMedia_OwnerDeleteRacesRestore (#2081): the delete of the person
// who owns the group's last item, planned before a restore and written after
// it, conflicts, and a second try hands the file to the restored item.
func TestRollbackMedia_OwnerDeleteRacesRestore(t *testing.T) {
	ctx := context.Background()
	lf, events := newRacingLinkFixture(t)
	version := lf.droppedCopy(t)
	ann, err := lf.f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ann", Surname: "Roe"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}
	annsCopy, err := lf.f.handler.LinkMedia(ctx, command.LinkMediaInput{ID: lf.upload, EntityType: "person", EntityID: ann.ID})
	if err != nil {
		t.Fatalf("LinkMedia: %v", err)
	}
	if err := lf.f.handler.DeleteMedia(ctx, lf.upload, lf.get(t, lf.upload).Version, "unlink"); err != nil {
		t.Fatalf("DeleteMedia: %v", err)
	}
	events.beforeAppend = func() {
		if _, err := lf.f.handler.RollbackMedia(ctx, lf.copied, version); err != nil {
			t.Errorf("RollbackMedia: %v", err)
		}
	}
	deleteAnn := func() error {
		return lf.f.handler.DeletePerson(ctx, command.DeletePersonInput{ID: ann.ID, Version: ann.Version})
	}
	if err := deleteAnn(); !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("DeletePerson = %v, want ErrConcurrencyConflict", err)
	}
	if err := deleteAnn(); err != nil {
		t.Fatalf("DeletePerson again: %v", err)
	}
	if !lf.get(t, lf.copied).HasContent {
		t.Error("the restored copy lost the group's file")
	}

	// Her restore brings her item back to the group.
	if _, err := lf.f.handler.RollbackPerson(ctx, ann.ID, ann.Version); err != nil {
		t.Fatalf("RollbackPerson: %v", err)
	}
	if m, restored := lf.get(t, annsCopy.ID), lf.get(t, lf.copied); m.EntityID != ann.ID || m.GroupID == nil || *m.GroupID != *restored.GroupID {
		t.Errorf("Ann's item = %+v, want it hers and in the group", m)
	}
}

// TestRollbackMedia_RestoreReadsTheLog (#2081): a delete of the group's last
// item that the read model has not caught up with still refuses the restore.
func TestRollbackMedia_RestoreReadsTheLog(t *testing.T) {
	ctx := context.Background()
	lf := newLinkFixture(t)
	version := lf.droppedCopy(t)
	upload := lf.get(t, lf.upload)
	if err := lf.f.eventStore.Append(ctx, lf.upload, "Media", []domain.Event{domain.NewMediaDeleted(lf.upload, "unlink")}, upload.Version, repository.MainScope); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, err := lf.f.handler.RollbackMedia(ctx, lf.copied, version); !errors.Is(err, command.ErrRestoreGroupGone) {
		t.Errorf("RollbackMedia = %v, want ErrRestoreGroupGone", err)
	}
}
