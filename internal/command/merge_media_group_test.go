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
			if err != nil || len(thumb) == 0 {
				t.Errorf("survivor's item thumbnail = %d bytes, %v; want one", len(thumb), err)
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
// hand a file on, so the merged person's item whose file main stores moves to
// the survivor as before, and the branch still merges.
func TestMergePersons_BranchKeepsOneItemPerMediaGroup(t *testing.T) {
	tests := []struct {
		name      string
		janeWins  bool
		wantItems int
	}{
		{"copy dropped", false, 1},
		{"item storing the file kept", true, 2},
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
			if len(items) != tt.wantItems {
				t.Fatalf("survivor's branch media = %+v, want %d items", items, tt.wantItems)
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
			if got := len(lf.personMedia(t, domain.MainBranchID, survivor)); got != tt.wantItems {
				t.Errorf("survivor's media on main after the branch merge = %d, want %d", got, tt.wantItems)
			}
		})
	}
}

// TestMergePersons_KeepsItemThatWouldLoseData: the merged person's item of a
// shared group moves as before, not dropped, when dropping it would lose a
// place the survivor's item lacks, the tags on it, or a crop or media type
// of its own, all kept per item. A link under the merged person's own birth
// counts as under the survivor's, and a matching crop and type drop it.
func TestMergePersons_KeepsItemThatWouldLoseData(t *testing.T) {
	otherFact := uuid.New()
	tests := []struct {
		name      string
		prepare   func(t *testing.T, lf *linkFixture)
		wantItems int
	}{
		{"place under another fact", func(t *testing.T, lf *linkFixture) {
			lf.setPlace(t, lf.copied, otherFact)
		}, 2},
		{"place under the merged person's own birth", func(t *testing.T, lf *linkFixture) {
			lf.setPlace(t, lf.copied, lf.jane)
			lf.setPlace(t, lf.upload, lf.john)
		}, 1},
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
		{"tag on the item", func(t *testing.T, lf *linkFixture) {
			if _, err := lf.f.handler.CreateMediaTag(context.Background(), command.CreateMediaTagInput{
				MediaID: lf.copied, PersonID: &lf.jane, Left: 1, Top: 1,
			}); err != nil {
				t.Fatalf("CreateMediaTag: %v", err)
			}
		}, 2},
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
