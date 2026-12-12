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

func TestBranchScenario_MediaTags(t *testing.T) {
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
	runMediaTagScenario(t, readStore, branchStore)
}

// runMediaTagScenario is the backend-agnostic photo tag scenario (ADR-015,
// #1844). Each backend package carries an identical copy; keeping the
// assertions byte-identical is the DB-001 parity guarantee.
//
// Shape: tags are created, updated (as a replay decodes the change) and
// deleted on main; a branch adds and removes tags without touching main; a
// person's delete leaves their tags unknown faces; the deletes of a photo
// and of a family or source owner take the photo's tags with them; and
// deleting the branch purges its rows.
func runMediaTagScenario(t *testing.T, readStore repository.ReadModelStore, branchStore repository.BranchStore) {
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
	ids := func(tags []repository.MediaTagReadModel) []uuid.UUID {
		out := make([]uuid.UUID, len(tags))
		for i := range tags {
			out[i] = tags[i].ID
		}
		return out
	}
	assertTags := func(label string, branchID domain.BranchID, mediaID uuid.UUID, want ...uuid.UUID) {
		t.Helper()
		tags, err := readStore.ListMediaTagsForMedia(ctx, branchID, mediaID)
		if err != nil {
			t.Fatalf("%s: ListMediaTagsForMedia: %v", label, err)
		}
		if got := ids(tags); !slices.Equal(got, want) {
			t.Errorf("%s: tags = %v, want %v", label, got, want)
		}
	}
	tagCreated := func(mediaID uuid.UUID, personID *uuid.UUID, left int) domain.MediaTagCreated {
		width := 4
		e := domain.NewMediaTagCreated(domain.NewMediaTag(mediaID, personID, left, 1, &width, nil))
		at = at.Add(time.Minute) // distinct times, so created_at orders the lists alike on every backend
		e.Timestamp = at
		return e
	}
	personCreated := func(given string) uuid.UUID {
		p := domain.NewPerson(given, "Tagged")
		project("create "+given, main, 1, domain.NewPersonCreated(p))
		return p.ID
	}
	mediaCreated := func(ownerType string, ownerID uuid.UUID) uuid.UUID {
		m := domain.NewMedia("Photo", ownerType, ownerID)
		m.MimeType = "image/jpeg"
		project("create media", main, 1, domain.NewMediaCreated(m))
		return m.ID
	}

	ada, bea := personCreated("Ada"), personCreated("Bea")
	photo := mediaCreated("person", ada)
	family := domain.NewFamilyWithPartners(&ada, &bea)
	project("create family", main, 1, domain.NewFamilyCreated(family))
	familyPhoto := mediaCreated("family", family.ID)
	source := domain.NewSource("Album", domain.SourceOther)
	project("create source", main, 1, domain.NewSourceCreated(source))
	sourcePhoto := mediaCreated("source", source.ID)

	adaTag, beaTag, faceTag := tagCreated(photo, &ada, 0), tagCreated(photo, &bea, 1), tagCreated(photo, nil, 2)
	onFamily, onSource := tagCreated(familyPhoto, &ada, 0), tagCreated(sourcePhoto, &bea, 0)
	for _, e := range []domain.MediaTagCreated{adaTag, beaTag, faceTag, onFamily, onSource} {
		project("create tag", main, 1, e)
	}
	assertTags("main after create", main, photo, adaTag.TagID, beaTag.TagID, faceTag.TagID)

	got, err := readStore.GetMediaTag(ctx, main, adaTag.TagID)
	if err != nil || got == nil {
		t.Fatalf("GetMediaTag(main, ada) = %v, %v", got, err)
	}
	if got.MediaID != photo || got.PersonID == nil || *got.PersonID != ada || got.Left != 0 || got.Top != 1 ||
		got.Width == nil || *got.Width != 4 || got.Height != nil || got.Version != 1 || !got.CreatedAt.Equal(adaTag.Timestamp) {
		t.Errorf("main ada tag = %+v", got)
	}

	// An update as a replay decodes it from the log: numbers as float64, the
	// person as a string, a cleared size as nil; an unknown key is ignored.
	project("move face", main, 2, domain.NewMediaTagUpdated(faceTag.TagID, map[string]any{
		"person_id": ada.String(), "left": float64(3), "top": float64(2), "width": nil, "height": float64(5), "colour": "red",
	}))
	if got, err := readStore.GetMediaTag(ctx, main, faceTag.TagID); err != nil || got == nil || got.PersonID == nil || *got.PersonID != ada ||
		got.Left != 3 || got.Top != 2 || got.Width != nil || got.Height == nil || *got.Height != 5 || got.Version != 2 {
		t.Errorf("moved face tag = %+v (err=%v)", got, err)
	}
	project("unname face", main, 3, domain.NewMediaTagUpdated(faceTag.TagID, map[string]any{"person_id": nil}))
	if got, err := readStore.GetMediaTag(ctx, main, faceTag.TagID); err != nil || got == nil || got.PersonID != nil {
		t.Errorf("unnamed face tag = %+v (err=%v)", got, err)
	}
	if err := projector.Project(ctx, domain.NewMediaTagUpdated(faceTag.TagID, map[string]any{"left": "x"}), 4, main); err == nil {
		t.Error("update with a non-number left: want error")
	}
	// An update or delete of a tag whose row is gone changes nothing.
	gone := uuid.New()
	project("update gone", main, 2, domain.NewMediaTagUpdated(gone, map[string]any{"left": float64(1)}))
	project("delete gone", main, 2, domain.NewMediaTagDeleted(gone, ""))
	if got, err := readStore.GetMediaTag(ctx, main, gone); err != nil || got != nil {
		t.Errorf("gone tag = %+v (err=%v), want none", got, err)
	}

	// A branch adds a tag and removes one; main is untouched.
	branch, err := domain.NewBranch("tags", "who is in the photo", 0)
	if err != nil {
		t.Fatalf("NewBranch: %v", err)
	}
	project("create branch", main, 1, domain.NewBranchCreated(branch))
	branchID := domain.BranchID(branch.ID)
	branchTag := tagCreated(photo, &bea, 5)
	project("branch tag", branchID, 1, branchTag)
	project("branch remove ada", branchID, 2, domain.NewMediaTagDeleted(adaTag.TagID, ""))
	assertTags("branch", branchID, photo, beaTag.TagID, faceTag.TagID, branchTag.TagID)
	assertTags("main beside branch", main, photo, adaTag.TagID, beaTag.TagID, faceTag.TagID)
	if tags, err := readStore.ListMediaTagsForPerson(ctx, branchID, bea); err != nil || !slices.Equal(ids(tags), []uuid.UUID{beaTag.TagID, onSource.TagID, branchTag.TagID}) {
		t.Errorf("Bea's branch tags = %v (err=%v)", ids(tags), err)
	}

	// Main deletes Bea: her tags stay, as unknown faces.
	project("delete bea", main, 2, domain.NewPersonDeleted(bea, ""))
	if tags, err := readStore.ListMediaTagsForPerson(ctx, main, bea); err != nil || len(tags) != 0 {
		t.Errorf("Bea's main tags after her delete = %v (err=%v), want none", ids(tags), err)
	}
	if got, err := readStore.GetMediaTag(ctx, main, beaTag.TagID); err != nil || got == nil || got.PersonID != nil || got.Version != 1 {
		t.Errorf("Bea's tag after her delete = %+v (err=%v), want an unknown face at version 1", got, err)
	}

	// An owner's delete takes its photos' tags; a photo's delete its own.
	project("delete family", main, 2, domain.NewFamilyDeleted(family.ID, ""))
	assertTags("family photo", main, familyPhoto)
	project("delete source", main, 2, domain.NewSourceDeleted(source.ID, ""))
	assertTags("source photo", main, sourcePhoto)
	if got, err := readStore.GetMediaTag(ctx, main, onSource.TagID); err != nil || got != nil {
		t.Errorf("tag on the source's photo = %+v (err=%v), want deleted", got, err)
	}
	project("delete photo", main, 2, domain.NewMediaDeleted(photo, ""))
	assertTags("deleted photo", main, photo)
	if tags, err := readStore.ListMediaTagsForPerson(ctx, main, ada); err != nil || len(tags) != 0 {
		t.Errorf("Ada's main tags = %v (err=%v), want none", ids(tags), err)
	}

	// Deleting the branch purges its rows.
	project("delete branch", main, 2, domain.NewBranchDeleted(branch.ID))
	if got, err := readStore.GetMediaTag(ctx, branchID, branchTag.TagID); err != nil || got != nil {
		t.Errorf("purged branch tag = %+v (err=%v), want none", got, err)
	}
}
