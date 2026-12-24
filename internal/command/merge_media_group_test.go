package command_test

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// mergeLinked merges merged into survivor on h's branch.
func (lf *linkFixture) mergeLinked(t *testing.T, h *command.Handler, branchID domain.BranchID, survivor, merged uuid.UUID) *command.MergePersonsResult {
	t.Helper()
	ctx := context.Background()
	s, _ := lf.f.readStore.GetPerson(ctx, branchID, survivor)
	m, _ := lf.f.readStore.GetPerson(ctx, branchID, merged)
	res, err := h.MergePersons(ctx, command.MergePersonsInput{
		SurvivorID: survivor, MergedID: merged, SurvivorVersion: s.Version, MergedVersion: m.Version,
	})
	if err != nil {
		t.Fatalf("MergePersons: %v", err)
	}
	return res
}

// personMedia lists the media branchID shows person.
func (lf *linkFixture) personMedia(t *testing.T, branchID domain.BranchID, person uuid.UUID) []repository.MediaReadModel {
	t.Helper()
	items, _, err := lf.f.readStore.ListMediaForEntity(context.Background(), "person", person, repository.ListOptions{Limit: 100, BranchID: branchID})
	if err != nil {
		t.Fatalf("ListMediaForEntity: %v", err)
	}
	return items
}

// TestMergePersons_KeepsOneItemPerMediaGroup: merging two people who each
// have an item of one media group leaves the survivor its own item, and the
// merged person's is deleted (#2044). When the dropped item stored the file,
// the survivor's item takes it, thumbnail and all.
func TestMergePersons_KeepsOneItemPerMediaGroup(t *testing.T) {
	tests := []struct {
		name           string
		survivorIsJane bool // Jane has the copy, John the upload that stores the file
	}{
		{"dropped item stores the file", true},
		{"survivor's item stores the file", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lf := newLinkFixture(t)
			ctx := context.Background()
			survivor, merged, keptID, droppedID := lf.john, lf.jane, lf.upload, lf.copied
			if tt.survivorIsJane {
				survivor, merged, keptID, droppedID = lf.jane, lf.john, lf.copied, lf.upload
			}
			// The merged person's other, ungrouped media still moves.
			other, err := lf.f.handler.UploadMedia(ctx, command.UploadMediaInput{
				EntityType: "person", EntityID: merged, Title: "Other", Filename: "other.jpg", FileData: createTestJPEG(),
			})
			if err != nil {
				t.Fatalf("UploadMedia: %v", err)
			}
			upload, err := lf.f.readStore.GetMediaWithData(ctx, domain.MainBranchID, lf.upload)
			if err != nil || upload == nil {
				t.Fatalf("GetMediaWithData: %v, %v", upload, err)
			}

			res := lf.mergeLinked(t, lf.f.handler, domain.MainBranchID, survivor, merged)
			if res.Summary.MediaTransferred != 1 {
				t.Errorf("media transferred = %d, want 1 (the ungrouped item)", res.Summary.MediaTransferred)
			}

			items := lf.personMedia(t, domain.MainBranchID, survivor)
			var ids []uuid.UUID
			for _, m := range items {
				ids = append(ids, m.ID)
			}
			if len(items) != 2 || !slices.Contains(ids, keptID) || !slices.Contains(ids, other.ID) {
				t.Fatalf("survivor's media = %v, want their own item %s and the moved %s", ids, keptID, other.ID)
			}
			if m, _ := lf.f.readStore.GetMedia(ctx, domain.MainBranchID, droppedID); m != nil {
				t.Errorf("merged person's item of the group still exists: %+v", m)
			}
			kept, err := lf.f.readStore.GetMediaWithData(ctx, domain.MainBranchID, keptID)
			if err != nil || kept == nil || !kept.HasContent || !bytes.Equal(kept.FileData, upload.FileData) {
				t.Fatalf("survivor's item = %v, %v; want it storing the uploaded file", kept, err)
			}
			thumb, err := lf.f.readStore.GetMediaThumbnail(ctx, domain.MainBranchID, keptID)
			if err != nil || len(thumb.Data) == 0 {
				t.Errorf("survivor's item thumbnail = %d bytes, %v; want one", len(thumb.Data), err)
			}
		})
	}
}

// TestMergePersons_DroppedProfilePhoto: when the dropped item is the merged
// person's profile photo and the survivor has none, the survivor's item of
// its group takes the mark, in the same write as the file it is handed.
func TestMergePersons_DroppedProfilePhoto(t *testing.T) {
	lf := newLinkFixture(t)
	ctx := context.Background()
	if _, err := lf.f.handler.UpdateMedia(ctx, command.UpdateMediaInput{
		ID: lf.upload, ProfilePhoto: new(true), Version: lf.get(t, lf.upload).Version,
	}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	lf.mergeLinked(t, lf.f.handler, domain.MainBranchID, lf.jane, lf.john)
	photos, err := lf.f.readStore.ListProfilePhotos(ctx, domain.MainBranchID, []uuid.UUID{lf.jane})
	if err != nil || len(photos) != 1 || photos[0].ID != lf.copied {
		t.Fatalf("Jane's profile photos = %v, %v; want her copy", photos, err)
	}
	if !lf.get(t, lf.copied).HasContent {
		t.Errorf("Jane's copy stores no file after the merge")
	}

	// A survivor with a photo of their own keeps it.
	lf = newLinkFixture(t)
	own, err := lf.f.handler.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: lf.jane, Title: "Own", Filename: "own.jpg", FileData: createTestJPEG(), ProfilePhoto: true,
	})
	if err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	if _, err := lf.f.handler.UpdateMedia(ctx, command.UpdateMediaInput{
		ID: lf.upload, ProfilePhoto: new(true), Version: lf.get(t, lf.upload).Version,
	}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	lf.mergeLinked(t, lf.f.handler, domain.MainBranchID, lf.jane, lf.john)
	photos, err = lf.f.readStore.ListProfilePhotos(ctx, domain.MainBranchID, []uuid.UUID{lf.jane})
	if err != nil || len(photos) != 1 || photos[0].ID != own.ID {
		t.Fatalf("Jane's profile photos = %v, %v; want her own", photos, err)
	}
}

// TestMergePersons_BranchKeepsOneItemPerMediaGroup: a merge on a branch drops
// the merged person's copy there too, and the branch merges. A branch cannot
// hand a file on, so when the merged person's item is the one whose file main
// stores, it moves to the survivor and the survivor's copy is dropped instead
// (#2048); the branch still merges, and main keeps the file.
func TestMergePersons_BranchKeepsOneItemPerMediaGroup(t *testing.T) {
	tests := []struct {
		name     string
		janeWins bool
	}{
		{"copy dropped", false},
		{"item storing the file kept, survivor's copy dropped", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lf := newLinkFixture(t)
			ctx := context.Background()
			branch, err := lf.f.handler.CreateBranch(ctx, "research", "")
			if err != nil {
				t.Fatalf("CreateBranch: %v", err)
			}
			branchID := domain.BranchID(branch.ID)
			survivor, merged := lf.john, lf.jane
			if tt.janeWins {
				survivor, merged = lf.jane, lf.john
			}
			lf.mergeLinked(t, lf.f.handler.WithBranch(branch), branchID, survivor, merged)
			items := lf.personMedia(t, branchID, survivor)
			if len(items) != 1 || (tt.janeWins && items[0].ID != lf.upload) {
				t.Fatalf("survivor's branch media = %+v, want one item (main's upload when Jane wins)", items)
			}
			for i := range items {
				if holder, err := repository.MediaContentHolder(ctx, lf.f.readStore, branchID, &items[i]); err != nil || holder == nil {
					t.Errorf("branch item %s's holder = %v, %v; want main's upload", items[i].ID, holder, err)
				}
			}
			if len(lf.personMedia(t, domain.MainBranchID, lf.john)) != 1 {
				t.Errorf("main's John lost his upload to a branch merge")
			}
			if _, err := lf.f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID}); err != nil {
				t.Fatalf("MergeBranch: %v", err)
			}
			items = lf.personMedia(t, domain.MainBranchID, survivor)
			if len(items) != 1 {
				t.Fatalf("survivor's media on main after the branch merge = %+v, want one item", items)
			}
			if holder, err := repository.MediaContentHolder(ctx, lf.f.readStore, domain.MainBranchID, &items[0]); err != nil || holder == nil || !holder.HasContent {
				t.Errorf("survivor's item on main after the branch merge shows no file: holder %v, %v", holder, err)
			}
		})
	}
}

// TestMergePersons_KeepsItemWithItsOwnCropOrType: the merged person's item of
// a shared group moves as before, not dropped, when it has a crop or media
// type of its own, both kept per item; a matching crop and type drop it.
func TestMergePersons_KeepsItemWithItsOwnCropOrType(t *testing.T) {
	tests := []struct {
		name      string
		prepare   func(t *testing.T, lf *linkFixture)
		wantItems int
	}{
		{"crop of its own", func(t *testing.T, lf *linkFixture) {
			lf.updateCopy(t, command.UpdateMediaInput{
				CropLeft: command.Set(1), CropTop: command.Set(2), CropWidth: command.Set(30), CropHeight: command.Set(40),
			})
		}, 2},
		{"media type of its own", func(t *testing.T, lf *linkFixture) {
			lf.updateCopy(t, command.UpdateMediaInput{MediaType: new("photo")})
		}, 2},
		{"crop and media type the survivor's item shares", func(t *testing.T, lf *linkFixture) {
			for _, id := range []uuid.UUID{lf.upload, lf.copied} {
				m := lf.get(t, id)
				if _, err := lf.f.handler.UpdateMedia(context.Background(), command.UpdateMediaInput{
					ID: id, Version: m.Version, MediaType: new("photo"),
					CropLeft: command.Set(1), CropTop: command.Set(2), CropWidth: command.Set(30), CropHeight: command.Set(40),
				}); err != nil {
					t.Fatalf("UpdateMedia %s: %v", id, err)
				}
			}
		}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lf := newLinkFixture(t)
			tt.prepare(t, lf)
			lf.mergeLinked(t, lf.f.handler, domain.MainBranchID, lf.john, lf.jane)
			if got := len(lf.personMedia(t, domain.MainBranchID, lf.john)); got != tt.wantItems {
				t.Errorf("survivor's media = %d items, want %d", got, tt.wantItems)
			}
		})
	}
}

// TestMergePersons_CarriesPlacesAndTags: the merged person's item of a shared
// group is dropped even when it has places or tags of its own, and the
// survivor's item takes them (#2048): the places it lacks as more places,
// a link under the merged person's own birth counting as under the
// survivor's, and the tags, deduplicated by person (an unknown face by its
// box), a tag naming the merged person counting as naming the survivor.
func TestMergePersons_CarriesPlacesAndTags(t *testing.T) {
	ctx := context.Background()
	otherFact := uuid.New()
	lf := newLinkFixture(t)
	if err := lf.f.readStore.SaveAttribute(ctx, domain.MainBranchID, &repository.AttributeReadModel{
		ID: otherFact, PersonID: lf.jane, FactType: domain.FactPersonOccupation, Value: "Clerk",
	}); err != nil {
		t.Fatalf("SaveAttribute: %v", err)
	}
	lf.setPlace(t, lf.upload, lf.john)
	lf.setPlace(t, lf.copied, lf.jane) // the same place once merged
	lf.addMorePlace(t, lf.copied, domain.MediaPlace{FactType: domain.FactPersonOccupation, FactID: &otherFact})
	jim, err := lf.f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Jim", Surname: "Doe"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}
	lf.tag(t, lf.upload, &lf.jane, 5) // relinked to John by the merge
	lf.tag(t, lf.upload, nil, 20)     // an unknown face
	lf.tag(t, lf.copied, &lf.john, 1) // John's tag, which the upload has once relinked
	lf.tag(t, lf.copied, &jim.ID, 2)  // carried over
	lf.tag(t, lf.copied, nil, 20)     // the same unknown face
	lf.tag(t, lf.copied, nil, 30)     // another unknown face, carried over

	lf.mergeLinked(t, lf.f.handler, domain.MainBranchID, lf.john, lf.jane)

	items := lf.personMedia(t, domain.MainBranchID, lf.john)
	if len(items) != 1 || items[0].ID != lf.upload {
		t.Fatalf("survivor's media = %+v, want only their upload", items)
	}
	wantPlaces := []domain.MediaPlace{
		{FactType: domain.FactPersonBirth, FactID: &lf.john},
		{FactType: domain.FactPersonOccupation, FactID: &otherFact},
	}
	if got := items[0].Places(); !slices.EqualFunc(got, wantPlaces, domain.MediaPlace.Equal) {
		t.Errorf("survivor's item places = %+v, want %+v", got, wantPlaces)
	}
	tags, err := lf.f.readStore.ListMediaTagsForMedia(ctx, domain.MainBranchID, lf.upload)
	if err != nil {
		t.Fatalf("ListMediaTagsForMedia: %v", err)
	}
	type face struct {
		person uuid.UUID
		left   int
	}
	var got []face
	for _, tag := range tags {
		f := face{left: tag.Left}
		if tag.PersonID != nil {
			f.person = *tag.PersonID
		}
		got = append(got, f)
	}
	want := []face{{lf.john, 5}, {uuid.Nil, 20}, {jim.ID, 2}, {uuid.Nil, 30}}
	if len(got) != len(want) {
		t.Fatalf("survivor's item tags = %+v, want %+v", got, want)
	}
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("survivor's item tags = %+v, missing %+v", got, w)
		}
	}
	if dropped, _ := lf.f.readStore.ListMediaTagsForMedia(ctx, domain.MainBranchID, lf.copied); len(dropped) != 0 {
		t.Errorf("dropped item still has tags: %+v", dropped)
	}

	// A rollback of the kept item keeps the places it took: the item that
	// held them is gone.
	if _, err := lf.f.handler.RollbackMedia(ctx, lf.upload, 1); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	if got := lf.get(t, lf.upload).Places(); !slices.EqualFunc(got, wantPlaces, domain.MediaPlace.Equal) {
		t.Errorf("places after rollback = %+v, want %+v", got, wantPlaces)
	}
}

// TestMergePersons_BranchCarriesPlacesAndTags: a merge on a branch gives the
// item it keeps the places and tags of the one it drops, and the branch
// merge replays them onto main (#2048).
func TestMergePersons_BranchCarriesPlacesAndTags(t *testing.T) {
	for _, janeWins := range []bool{false, true} {
		lf := newLinkFixture(t)
		ctx := context.Background()
		otherFact := uuid.New()
		survivor, merged, keptID, droppedID := lf.john, lf.jane, lf.upload, lf.copied
		if janeWins { // John's item stores the file, so Jane's copy is dropped
			survivor, merged = lf.jane, lf.john
		}
		// A birth life event of its own, not the one on the owner's record.
		if err := lf.f.readStore.SaveEvent(ctx, domain.MainBranchID, &repository.EventReadModel{
			ID: otherFact, OwnerType: "person", OwnerID: merged, FactType: domain.FactPersonBirth,
		}); err != nil {
			t.Fatalf("SaveEvent: %v", err)
		}
		lf.setPlace(t, droppedID, otherFact)
		lf.tag(t, droppedID, &survivor, 1)
		branch, err := lf.f.handler.CreateBranch(ctx, "research", "")
		if err != nil {
			t.Fatalf("CreateBranch: %v", err)
		}
		branchID := domain.BranchID(branch.ID)
		lf.mergeLinked(t, lf.f.handler.WithBranch(branch), branchID, survivor, merged)
		if _, err := lf.f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID}); err != nil {
			t.Fatalf("MergeBranch: %v", err)
		}
		items := lf.personMedia(t, domain.MainBranchID, survivor)
		if len(items) != 1 || items[0].ID != keptID {
			t.Fatalf("janeWins=%v: survivor's media on main = %+v, want only %s", janeWins, items, keptID)
		}
		if !slices.ContainsFunc(items[0].Places(), domain.MediaPlace{FactType: domain.FactPersonBirth, FactID: &otherFact}.Equal) {
			t.Errorf("janeWins=%v: kept item places = %+v, want the dropped item's", janeWins, items[0].Places())
		}
		tags, err := lf.f.readStore.ListMediaTagsForMedia(ctx, domain.MainBranchID, keptID)
		if err != nil || len(tags) != 1 || tags[0].PersonID == nil || *tags[0].PersonID != survivor {
			t.Errorf("janeWins=%v: kept item tags = %+v, %v; want the survivor's", janeWins, tags, err)
		}
		if !lf.get(t, lf.upload).HasContent {
			t.Errorf("janeWins=%v: main's upload lost its file", janeWins)
		}
	}
}

// TestMergePersons_BranchCarriedPlaceUnderEventMainDeleted: a merge on a
// branch carries the dropped item's place under a life event, which main
// deletes after the fork; when the branch merges with the delete of the
// dropped item winning, the kept item does not land under the deleted event
// but on its owner's record, as the delete would have moved it (#2048, #2067).
func TestMergePersons_BranchCarriedPlaceUnderEventMainDeleted(t *testing.T) {
	ctx := context.Background()
	lf := newLinkFixture(t)
	census, err := lf.f.handler.CreateLifeEvent(ctx, command.CreateLifeEventInput{
		PersonID: &lf.jane, FactType: domain.FactPersonCensus, Date: "1910",
	})
	if err != nil {
		t.Fatalf("CreateLifeEvent: %v", err)
	}
	m, err := lf.f.readStore.GetMediaWithData(ctx, domain.MainBranchID, lf.copied)
	if err != nil || m == nil {
		t.Fatalf("GetMediaWithData = %v, %v", m, err)
	}
	m.FactType, m.FactID = domain.FactPersonCensus, &census.ID
	if err := lf.f.readStore.SaveMedia(ctx, domain.MainBranchID, m); err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}

	branch, err := lf.f.handler.CreateBranch(ctx, "research", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	lf.mergeLinked(t, lf.f.handler.WithBranch(branch), domain.BranchID(branch.ID), lf.john, lf.jane)
	if err := lf.f.handler.DeleteLifeEvent(ctx, census.ID, census.Version, "not a census"); err != nil {
		t.Fatalf("DeleteLifeEvent on main: %v", err)
	}
	if _, err := lf.f.handler.MergeBranch(ctx, command.MergeBranchInput{
		BranchID: branch.ID, Resolutions: map[uuid.UUID]command.MergeResolution{lf.copied: command.ResolveBranch},
	}); err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}

	items := lf.personMedia(t, domain.MainBranchID, lf.john)
	if len(items) != 1 || items[0].ID != lf.upload {
		t.Fatalf("survivor's media on main = %+v, want only their upload", items)
	}
	if got := items[0].Places(); !slices.EqualFunc(got, []domain.MediaPlace{{}}, domain.MediaPlace.Equal) {
		t.Errorf("kept item places = %+v, want only the owner's record", got)
	}
}

// tag draws a box at (left, left) on item naming person, or no one.
func (lf *linkFixture) tag(t *testing.T, item uuid.UUID, person *uuid.UUID, left int) {
	t.Helper()
	if _, err := lf.f.handler.CreateMediaTag(context.Background(), command.CreateMediaTagInput{
		MediaID: item, PersonID: person, Left: left, Top: left,
	}); err != nil {
		t.Fatalf("CreateMediaTag: %v", err)
	}
}

// addMorePlace records in the read model another place of item, as an
// import would (#1973).
func (lf *linkFixture) addMorePlace(t *testing.T, item uuid.UUID, place domain.MediaPlace) {
	t.Helper()
	ctx := context.Background()
	m, err := lf.f.readStore.GetMediaWithData(ctx, domain.MainBranchID, item)
	if err != nil || m == nil {
		t.Fatalf("GetMediaWithData %s = %v, %v", item, m, err)
	}
	m.MorePlaces = append(m.MorePlaces, place)
	if err := lf.f.readStore.SaveMedia(ctx, domain.MainBranchID, m); err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}
}

// updateCopy applies input to the merged person's copy.
func (lf *linkFixture) updateCopy(t *testing.T, input command.UpdateMediaInput) {
	t.Helper()
	input.ID, input.Version = lf.copied, lf.get(t, lf.copied).Version
	if _, err := lf.f.handler.UpdateMedia(context.Background(), input); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
}

// setPlace records in the read model that the GEDCOM link of item sat under
// the birth fact factID, as an import would (#1753).
func (lf *linkFixture) setPlace(t *testing.T, item, factID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	m, err := lf.f.readStore.GetMediaWithData(ctx, domain.MainBranchID, item)
	if err != nil || m == nil {
		t.Fatalf("GetMediaWithData %s = %v, %v", item, m, err)
	}
	m.FactType, m.FactID = domain.FactPersonBirth, &factID
	if err := lf.f.readStore.SaveMedia(ctx, domain.MainBranchID, m); err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}
}

// twoItemsOfAGroup gives a third person, Bob, a copy of the group, then
// merges Jane into Bob (intoBob) or John while her copy's media type differs,
// so that person keeps both items, and sets her copy back to the group's
// type: an earlier merge can leave a person two items of one group (#2078).
func (lf *linkFixture) twoItemsOfAGroup(t *testing.T, intoBob bool) (bob, bobCopy uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	res, err := lf.f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Bob", Surname: "Doe"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}
	linked, err := lf.f.handler.LinkMedia(ctx, command.LinkMediaInput{ID: lf.upload, EntityType: "person", EntityID: res.ID})
	if err != nil {
		t.Fatalf("LinkMedia: %v", err)
	}
	into := lf.john
	if intoBob {
		into = res.ID
	}
	lf.updateCopy(t, command.UpdateMediaInput{MediaType: new("photo")})
	lf.mergeLinked(t, lf.f.handler, domain.MainBranchID, into, lf.jane)
	lf.updateCopy(t, command.UpdateMediaInput{MediaType: new("document")})
	return res.ID, linked.ID
}

// TestMergePersons_TwoDroppedItemsCarryOnce: when the merged person has two
// items of a group, both dropped into the survivor's, a tag both carry is
// created on the kept item once (#2078).
func TestMergePersons_TwoDroppedItemsCarryOnce(t *testing.T) {
	lf := newLinkFixture(t)
	ctx := context.Background()
	bob, bobCopy := lf.twoItemsOfAGroup(t, true)
	lf.tag(t, bobCopy, &bob, 1)
	lf.tag(t, lf.copied, &bob, 2)

	lf.mergeLinked(t, lf.f.handler, domain.MainBranchID, lf.john, bob)
	if items := lf.personMedia(t, domain.MainBranchID, lf.john); len(items) != 1 || items[0].ID != lf.upload {
		t.Fatalf("John's media = %+v, want only %s", items, lf.upload)
	}
	tags, err := lf.f.readStore.ListMediaTagsForMedia(ctx, domain.MainBranchID, lf.upload)
	if err != nil || len(tags) != 1 || tags[0].PersonID == nil || *tags[0].PersonID != lf.john {
		t.Errorf("kept item tags = %+v, %v; want one naming John", tags, err)
	}
}

// TestMergePersons_BranchKeepsItemThatTookTags: on a branch, the merged
// person's two items of a group are main's upload and a copy; once the copy
// is dropped into the survivor's item, that item is not then dropped for the
// upload, which would take the copy's tags with it (#2078).
func TestMergePersons_BranchKeepsItemThatTookTags(t *testing.T) {
	lf := newLinkFixture(t)
	ctx := context.Background()
	bob, _ := lf.twoItemsOfAGroup(t, false) // John has the upload and Jane's copy
	lf.tag(t, lf.copied, &lf.john, 1)
	branch, err := lf.f.handler.CreateBranch(ctx, "research", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	branchID := domain.BranchID(branch.ID)

	lf.mergeLinked(t, lf.f.handler.WithBranch(branch), branchID, bob, lf.john)
	var tagged int
	for _, m := range lf.personMedia(t, branchID, bob) {
		tags, err := lf.f.readStore.ListMediaTagsForMedia(ctx, branchID, m.ID)
		if err != nil {
			t.Fatalf("ListMediaTagsForMedia: %v", err)
		}
		for _, tag := range tags {
			if tag.PersonID != nil && *tag.PersonID == bob {
				tagged++
			}
		}
	}
	if tagged != 1 {
		t.Errorf("Bob's items on the branch have %d tags naming him, want 1 (the copy's, carried)", tagged)
	}
}
