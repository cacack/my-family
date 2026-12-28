package postgres_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	pgstore "github.com/cacack/my-family/internal/repository/postgres"
)

func TestBranchScenario_ProfilePhotos(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	db, cleanup := setupPostgres(t)
	defer cleanup()

	readStore, err := pgstore.NewReadModelStore(db)
	if err != nil {
		t.Fatalf("create read model store: %v", err)
	}
	branchStore, err := pgstore.NewBranchStore(db)
	if err != nil {
		t.Fatalf("create branch store: %v", err)
	}
	runProfilePhotoScenario(t, readStore, branchStore)
}

// runProfilePhotoScenario is the backend-agnostic profile photo scenario
// (#1871). Each backend package carries an identical copy; keeping the
// assertions byte-identical is the DB-001 parity guarantee.
//
// Shape: an import marks a person's photo, which a read keeps; a mark on a
// file that is not an image or on a family's photo is not listed; a branch
// moves the mark without touching main; where two items are marked the most
// recently updated is listed; a rollback's nil clears the mark; and deleting
// the photo leaves the person with none.
func runProfilePhotoScenario(t *testing.T, readStore repository.ReadModelStore, branchStore repository.BranchStore) {
	t.Helper()
	ctx := context.Background()
	projector := repository.NewProjector(readStore, branchStore)
	main := domain.MainBranchID
	at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	project := func(label string, branchID domain.BranchID, version int64, e domain.Event) {
		t.Helper()
		if err := projector.Project(ctx, e, version, branchID); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
	}
	stamp := func(e domain.MediaUpdated) domain.MediaUpdated {
		at = at.Add(time.Minute) // distinct times, so the most recent mark is the same on every backend
		e.Timestamp = at
		return e
	}
	mediaCreated := func(ownerType string, ownerID uuid.UUID, mimeType string, data []byte, marked bool) uuid.UUID {
		m := domain.NewMedia("Photo", ownerType, ownerID)
		m.MimeType = mimeType
		m.ProfilePhoto = marked
		m.FileData, m.FileSize = data, int64(len(data))
		e := domain.NewMediaCreated(m)
		at = at.Add(time.Minute)
		e.Timestamp = at
		project("create media", main, 1, e)
		return m.ID
	}
	assertPhotos := func(label string, branchID domain.BranchID, people []uuid.UUID, want ...uuid.UUID) {
		t.Helper()
		photos, err := readStore.ListProfilePhotos(ctx, branchID, people)
		if err != nil {
			t.Fatalf("%s: ListProfilePhotos: %v", label, err)
		}
		got := make([]uuid.UUID, len(photos))
		for i := range photos {
			got[i] = photos[i].ID
			if !photos[i].ProfilePhoto || photos[i].EntityType != "person" {
				t.Errorf("%s: listed %+v, want a marked person's item", label, photos[i])
			}
		}
		slices.SortFunc(got, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
		want = slices.Clone(want)
		slices.SortFunc(want, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
		if !slices.Equal(got, want) {
			t.Errorf("%s: profile photos = %v, want %v", label, got, want)
		}
	}

	ada, bea, family := uuid.New(), uuid.New(), uuid.New()
	file := []byte("file")
	portrait := mediaCreated("person", ada, "image/jpeg", file, true)
	other := mediaCreated("person", ada, "image/jpeg", file, false)
	mediaCreated("person", bea, "application/pdf", file, true) // not an image: never a profile photo
	mediaCreated("family", family, "image/jpeg", file, true)   // not a person's
	people := []uuid.UUID{ada, bea, family}
	// Without a stored file, the type does not say it is no image (#2261).
	cleo := uuid.New()
	fileless := mediaCreated("person", cleo, "photo", nil, true)
	assertPhotos("no stored file", main, []uuid.UUID{cleo}, fileless)
	assertPhotos("main after import", main, people, portrait)
	assertPhotos("no people", main, nil)
	if got, err := readStore.GetMedia(ctx, main, portrait); err != nil || got == nil || !got.ProfilePhoto {
		t.Errorf("GetMedia(portrait) = %+v, %v; want marked", got, err)
	}
	if got, err := readStore.GetMediaWithData(ctx, main, other); err != nil || got == nil || got.ProfilePhoto {
		t.Errorf("GetMediaWithData(other) = %+v, %v; want unmarked", got, err)
	}

	// A branch moves the mark; main is untouched.
	branch, err := domain.NewBranch("portrait", "a better likeness", 0)
	if err != nil {
		t.Fatalf("NewBranch: %v", err)
	}
	project("create branch", main, 1, domain.NewBranchCreated(branch))
	branchID := domain.BranchID(branch.ID)
	project("branch clear", branchID, 2, stamp(domain.NewMediaUpdated(portrait, map[string]any{"profile_photo": false})))
	project("branch mark", branchID, 2, stamp(domain.NewMediaUpdated(other, map[string]any{"profile_photo": true})))
	assertPhotos("branch", branchID, people, other)
	assertPhotos("main beside branch", main, people, portrait)

	// Two marked on main, as a branch merge can leave: the later one is listed.
	project("main mark other", main, 2, stamp(domain.NewMediaUpdated(other, map[string]any{"profile_photo": true})))
	assertPhotos("two marked", main, people, other)

	// A rollback clears a mark with nil.
	project("rollback other", main, 3, stamp(domain.NewMediaUpdated(other, map[string]any{"profile_photo": nil})))
	assertPhotos("after rollback", main, people, portrait)

	project("delete portrait", main, 2, domain.NewMediaDeleted(portrait, ""))
	assertPhotos("after delete", main, people)
}
