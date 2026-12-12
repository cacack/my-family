package command_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// testPDF is a minimal PDF file.
var testPDF = []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF")

// profilePhotoFixture is a handler with one person and the items uploaded
// for them (#1871).
type profilePhotoFixture struct {
	ctx        context.Context
	handler    *command.Handler
	eventStore *memory.EventStore
	readStore  *memory.ReadModelStore
	person     uuid.UUID
}

func newProfilePhotoFixture(t *testing.T) *profilePhotoFixture {
	t.Helper()
	f := &profilePhotoFixture{ctx: context.Background(), eventStore: memory.NewEventStore(), readStore: memory.NewReadModelStore()}
	f.handler = command.NewHandler(f.eventStore, f.readStore)
	f.person = f.createPerson(t, "John")
	return f
}

func (f *profilePhotoFixture) createPerson(t *testing.T, given string) uuid.UUID {
	t.Helper()
	p, err := f.handler.CreatePerson(f.ctx, command.CreatePersonInput{GivenName: given, Surname: "Doe"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}
	return p.ID
}

// upload uploads data for the owner and returns its ID.
func (f *profilePhotoFixture) upload(t *testing.T, entityType string, owner uuid.UUID, filename string, data []byte) uuid.UUID {
	t.Helper()
	r, err := f.handler.UploadMedia(f.ctx, command.UploadMediaInput{
		EntityType: entityType, EntityID: owner, Title: filename, Filename: filename, FileData: data,
	})
	if err != nil {
		t.Fatalf("UploadMedia %s: %v", filename, err)
	}
	return r.ID
}

// mark sets or clears the profile photo mark of item.
func (f *profilePhotoFixture) mark(t *testing.T, item uuid.UUID, on bool) error {
	t.Helper()
	m, err := f.readStore.GetMedia(f.ctx, domain.MainBranchID, item)
	if err != nil || m == nil {
		t.Fatalf("GetMedia %s = %v, %v", item, m, err)
	}
	_, err = f.handler.UpdateMedia(f.ctx, command.UpdateMediaInput{ID: item, ProfilePhoto: &on, Version: m.Version})
	return err
}

// marked returns the IDs of person's items marked their profile photo.
func (f *profilePhotoFixture) marked(t *testing.T, person uuid.UUID) []uuid.UUID {
	t.Helper()
	items, _, err := f.readStore.ListMediaForEntity(f.ctx, "person", person, repository.ListOptions{Limit: 100})
	if err != nil {
		t.Fatalf("ListMediaForEntity: %v", err)
	}
	var ids []uuid.UUID
	for _, m := range items {
		if m.ProfilePhoto {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// wantMarked fails unless person's marked items are exactly want.
func (f *profilePhotoFixture) wantMarked(t *testing.T, person uuid.UUID, want ...uuid.UUID) {
	t.Helper()
	got := f.marked(t, person)
	if len(got) != len(want) || (len(want) == 1 && got[0] != want[0]) {
		t.Errorf("marked items = %v, want %v", got, want)
	}
}

// An editor makes one of a person's images their profile photo, which
// clears the one they had, and can clear it (#1871).
func TestUpdateMedia_ProfilePhoto(t *testing.T) {
	f := newProfilePhotoFixture(t)
	first := f.upload(t, "person", f.person, "first.jpg", createTestJPEG())
	second := f.upload(t, "person", f.person, "second.jpg", createTestJPEG())

	if err := f.mark(t, first, true); err != nil {
		t.Fatalf("mark first: %v", err)
	}
	f.wantMarked(t, f.person, first)

	if err := f.mark(t, second, true); err != nil {
		t.Fatalf("mark second: %v", err)
	}
	f.wantMarked(t, f.person, second)

	photos, err := f.readStore.ListProfilePhotos(f.ctx, domain.MainBranchID, []uuid.UUID{f.person})
	if err != nil || len(photos) != 1 || photos[0].ID != second {
		t.Errorf("ListProfilePhotos = %+v, %v; want the second item", photos, err)
	}

	if err := f.mark(t, second, false); err != nil {
		t.Fatalf("clear second: %v", err)
	}
	f.wantMarked(t, f.person)
}

// Only a person's image can be their profile photo (#1871).
func TestUpdateMedia_ProfilePhotoRefused(t *testing.T) {
	f := newProfilePhotoFixture(t)
	family, err := f.handler.CreateFamily(f.ctx, command.CreateFamilyInput{Partner1ID: &f.person})
	if err != nil {
		t.Fatalf("CreateFamily: %v", err)
	}
	for name, item := range map[string]uuid.UUID{
		"a PDF":          f.upload(t, "person", f.person, "will.pdf", testPDF),
		"a family photo": f.upload(t, "family", family.ID, "wedding.jpg", createTestJPEG()),
	} {
		if err := f.mark(t, item, true); !errors.Is(err, command.ErrInvalidInput) {
			t.Errorf("marking %s: err = %v, want ErrInvalidInput", name, err)
		}
	}
	f.wantMarked(t, f.person)
}

// Deleting the profile photo leaves the person with none (#1871).
func TestDeleteMedia_ClearsProfilePhoto(t *testing.T) {
	f := newProfilePhotoFixture(t)
	item := f.upload(t, "person", f.person, "portrait.jpg", createTestJPEG())
	if err := f.mark(t, item, true); err != nil {
		t.Fatalf("mark: %v", err)
	}
	m, _ := f.readStore.GetMedia(f.ctx, domain.MainBranchID, item)
	if err := f.handler.DeleteMedia(f.ctx, item, m.Version, "test"); err != nil {
		t.Fatalf("DeleteMedia: %v", err)
	}
	photos, err := f.readStore.ListProfilePhotos(f.ctx, domain.MainBranchID, []uuid.UUID{f.person})
	if err != nil || len(photos) != 0 {
		t.Errorf("ListProfilePhotos = %+v, %v; want none", photos, err)
	}
}

// Attaching a file that is not an image to an imported profile photo clears
// the mark; an image keeps it (#1871).
func TestAttachMediaContent_ProfilePhoto(t *testing.T) {
	for _, tt := range []struct {
		name, filename string
		data           []byte
		want           bool
	}{
		{"an image keeps it", "john.jpg", createTestJPEG(), true},
		{"a PDF clears it", "john.pdf", testPDF, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			readStore := memory.NewReadModelStore()
			h := command.NewHandler(memory.NewEventStore(), readStore)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(profilePhotoGedcom)}); err != nil {
				t.Fatalf("ImportGedcom: %v", err)
			}
			media, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
			if err != nil {
				t.Fatalf("ListAllMedia: %v", err)
			}
			var portrait *repository.MediaReadModel
			for i := range media {
				if media[i].ProfilePhoto {
					portrait = &media[i]
				}
			}
			if portrait == nil {
				t.Fatal("import marked no profile photo")
			}
			if _, err := h.AttachMediaContent(ctx, command.AttachMediaContentInput{ID: portrait.ID, Filename: tt.filename, FileData: tt.data}); err != nil {
				t.Fatalf("AttachMediaContent: %v", err)
			}
			got, err := readStore.GetMedia(ctx, domain.MainBranchID, portrait.ID)
			if err != nil || got == nil {
				t.Fatalf("GetMedia = %v, %v", got, err)
			}
			if got.ProfilePhoto != tt.want {
				t.Errorf("ProfilePhoto = %v, want %v", got.ProfilePhoto, tt.want)
			}
		})
	}
}

// Rolling an item back to when it was the profile photo makes it one again
// and clears the person's other (#1871).
func TestRollbackMedia_ProfilePhoto(t *testing.T) {
	f := newProfilePhotoFixture(t)
	first := f.upload(t, "person", f.person, "first.jpg", createTestJPEG())
	second := f.upload(t, "person", f.person, "second.jpg", createTestJPEG())
	if err := f.mark(t, first, true); err != nil { // first at version 2
		t.Fatalf("mark first: %v", err)
	}
	if err := f.mark(t, second, true); err != nil { // clears first, at version 3
		t.Fatalf("mark second: %v", err)
	}

	if _, err := f.handler.RollbackMedia(f.ctx, first, 2); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	f.wantMarked(t, f.person, first)

	if _, err := f.handler.RollbackMedia(f.ctx, first, 1); err != nil {
		t.Fatalf("RollbackMedia to 1: %v", err)
	}
	f.wantMarked(t, f.person)
}

// A merge keeps the survivor's profile photo, and gives them the merged
// person's only when they have none (#1871).
func TestMergePersons_ProfilePhoto(t *testing.T) {
	for _, tt := range []struct {
		name         string
		survivorHas  bool
		wantSurvivor bool // whether the survivor's own photo is the one marked
	}{
		{"survivor keeps theirs", true, true},
		{"survivor takes the merged person's", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newProfilePhotoFixture(t)
			merged := f.createPerson(t, "Jon")
			own := f.upload(t, "person", f.person, "own.jpg", createTestJPEG())
			theirs := f.upload(t, "person", merged, "theirs.jpg", createTestJPEG())
			if tt.survivorHas {
				if err := f.mark(t, own, true); err != nil {
					t.Fatalf("mark own: %v", err)
				}
			}
			if err := f.mark(t, theirs, true); err != nil {
				t.Fatalf("mark theirs: %v", err)
			}

			survivor, _ := f.readStore.GetPerson(f.ctx, domain.MainBranchID, f.person)
			mergedPerson, _ := f.readStore.GetPerson(f.ctx, domain.MainBranchID, merged)
			if _, err := f.handler.MergePersons(f.ctx, command.MergePersonsInput{
				SurvivorID: f.person, MergedID: merged,
				SurvivorVersion: survivor.Version, MergedVersion: mergedPerson.Version,
			}); err != nil {
				t.Fatalf("MergePersons: %v", err)
			}
			want := theirs
			if tt.wantSurvivor {
				want = own
			}
			f.wantMarked(t, f.person, want)
		})
	}
}

// A rollback does not restore the mark onto an item whose attached file is
// not an image, and so leaves the person's photo alone (#1871).
func TestRollbackMedia_ProfilePhotoNotImage(t *testing.T) {
	f := &profilePhotoFixture{ctx: context.Background(), readStore: memory.NewReadModelStore()}
	f.handler = command.NewHandler(memory.NewEventStore(), f.readStore)
	if _, err := f.handler.ImportGedcom(f.ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(profilePhotoGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	media, err := f.readStore.ListAllMedia(f.ctx, domain.MainBranchID)
	if err != nil {
		t.Fatalf("ListAllMedia: %v", err)
	}
	var portrait *repository.MediaReadModel
	for i := range media {
		if media[i].ProfilePhoto {
			portrait = &media[i]
		}
	}
	if portrait == nil {
		t.Fatal("import marked no profile photo")
	}
	if _, err := f.handler.AttachMediaContent(f.ctx, command.AttachMediaContentInput{ID: portrait.ID, Filename: "john.pdf", FileData: testPDF}); err != nil {
		t.Fatalf("AttachMediaContent: %v", err)
	}
	photo := f.upload(t, "person", portrait.EntityID, "photo.jpg", createTestJPEG())
	if err := f.mark(t, photo, true); err != nil {
		t.Fatalf("mark photo: %v", err)
	}

	if _, err := f.handler.RollbackMedia(f.ctx, portrait.ID, portrait.Version); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	f.wantMarked(t, portrait.EntityID, photo)
}

// A merged person left with two marked items by a branch merge gives the
// survivor only the one shown (#1871).
func TestMergePersons_ProfilePhotoTwoMarked(t *testing.T) {
	f := newProfilePhotoFixture(t)
	merged := f.createPerson(t, "Jon")
	older := f.upload(t, "person", merged, "older.jpg", createTestJPEG())
	newer := f.upload(t, "person", merged, "newer.jpg", createTestJPEG())
	if err := f.mark(t, newer, true); err != nil {
		t.Fatalf("mark newer: %v", err)
	}
	// What a branch merge can leave: a second mark, updated earlier.
	m, _ := f.readStore.GetMedia(f.ctx, domain.MainBranchID, older)
	m.ProfilePhoto = true
	m.UpdatedAt = m.UpdatedAt.Add(-time.Hour)
	if err := f.readStore.SaveMedia(f.ctx, domain.MainBranchID, m); err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}

	survivor, _ := f.readStore.GetPerson(f.ctx, domain.MainBranchID, f.person)
	mergedPerson, _ := f.readStore.GetPerson(f.ctx, domain.MainBranchID, merged)
	if _, err := f.handler.MergePersons(f.ctx, command.MergePersonsInput{
		SurvivorID: f.person, MergedID: merged,
		SurvivorVersion: survivor.Version, MergedVersion: mergedPerson.Version,
	}); err != nil {
		t.Fatalf("MergePersons: %v", err)
	}
	f.wantMarked(t, f.person, newer)
}

// An upload can be the person's profile photo from the start, which clears
// the one they had in the same command, and is refused where an update's
// mark would be (#1924).
func TestUploadMedia_ProfilePhoto(t *testing.T) {
	f := newProfilePhotoFixture(t)
	original := f.upload(t, "person", f.person, "original.jpg", createTestJPEG())
	if err := f.mark(t, original, true); err != nil {
		t.Fatalf("mark original: %v", err)
	}

	edited, err := f.handler.UploadMedia(f.ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: f.person, Title: "Edited", Filename: "edited.jpg",
		FileData: createTestJPEG(), ProfilePhoto: true,
	})
	if err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	if edited.Version != 1 {
		t.Errorf("new item version = %d, want 1", edited.Version)
	}
	f.wantMarked(t, f.person, edited.ID)

	family, err := f.handler.CreateFamily(f.ctx, command.CreateFamilyInput{Partner1ID: &f.person})
	if err != nil {
		t.Fatalf("CreateFamily: %v", err)
	}
	for _, tt := range []struct {
		name       string
		entityType string
		owner      uuid.UUID
		file       string
		data       []byte
	}{
		{"a PDF", "person", f.person, "will.pdf", testPDF},
		{"a family photo", "family", family.ID, "wedding.jpg", createTestJPEG()},
	} {
		_, err := f.handler.UploadMedia(f.ctx, command.UploadMediaInput{
			EntityType: tt.entityType, EntityID: tt.owner, Title: tt.file, Filename: tt.file,
			FileData: tt.data, ProfilePhoto: true,
		})
		if !errors.Is(err, command.ErrInvalidInput) {
			t.Errorf("uploading %s as a profile photo: err = %v, want ErrInvalidInput", tt.name, err)
		}
	}
	f.wantMarked(t, f.person, edited.ID)
}

// Clearing the old mark is part of the upload's one append: when the old
// photo changed since it was read, the upload fails whole and writes no new
// item (#1924, ADR-014).
func TestUploadMedia_ProfilePhotoConflictWritesNothing(t *testing.T) {
	f := newProfilePhotoFixture(t)
	original := f.upload(t, "person", f.person, "original.jpg", createTestJPEG())
	if err := f.mark(t, original, true); err != nil {
		t.Fatalf("mark original: %v", err)
	}
	// A concurrent change to the original, appended but not yet projected,
	// leaves the read model's version of it stale.
	rival := domain.NewMediaUpdated(original, map[string]any{"title": "Renamed"})
	if err := f.eventStore.Append(f.ctx, original, "Media", []domain.Event{rival}, 2, repository.MainScope); err != nil {
		t.Fatalf("rival append: %v", err)
	}
	before, err := f.eventStore.ReadAll(f.ctx, 0, 1000)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}

	_, err = f.handler.UploadMedia(f.ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: f.person, Title: "Edited", Filename: "edited.jpg",
		FileData: createTestJPEG(), ProfilePhoto: true,
	})
	if !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("UploadMedia: err = %v, want ErrConcurrencyConflict", err)
	}
	after, err := f.eventStore.ReadAll(f.ctx, 0, 1000)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(after) != len(before) {
		t.Errorf("events = %d after the failed upload, want %d: nothing written", len(after), len(before))
	}
	items, _, err := f.readStore.ListMediaForEntity(f.ctx, "person", f.person, repository.ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("ListMediaForEntity: %v", err)
	}
	if len(items) != 1 {
		t.Errorf("person has %d items after the failed upload, want the original only", len(items))
	}
	f.wantMarked(t, f.person, original)
}
