// Package mediatest holds the media checks every read-model store must pass.
package mediatest

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// CheckImportedDetails checks that store returns the details an import keeps
// of a media record that carries no file (#1569) as they were saved, on every
// read, and that a save without them clears them.
func CheckImportedDetails(t *testing.T, store repository.ReadModelStore) {
	t.Helper()
	ctx := context.Background()
	main := domain.MainBranchID
	now := time.Now().UTC()
	ids := []domain.ExternalIdentifier{
		{Value: "0dcb35cc-0045-4126-80c0-f70c6fab14a3", Type: domain.AncestryOIDType},
		{Value: "no type"},
	}
	files := []domain.MediaFile{{Format: "jpg", DeclaredSize: 1<<53 - 1, DeclaredWidth: 1242, DeclaredHeight: 2208}}
	item := &repository.MediaReadModel{
		ID: uuid.New(), EntityType: "person", EntityID: uuid.New(), Title: "Photo", MimeType: "jpg", MediaType: domain.MediaPhoto,
		Files: files, ExternalIDs: ids, DateRaw: "22 Jun 2018", Version: 1, CreatedAt: now, UpdatedAt: now,
	}

	check := func(step string, wantIDs []domain.ExternalIdentifier, wantFiles []domain.MediaFile, wantDate string) {
		t.Helper()
		if err := store.SaveMedia(ctx, main, item); err != nil {
			t.Fatalf("%s: SaveMedia: %v", step, err)
		}
		got, err := store.GetMedia(ctx, main, item.ID)
		if err != nil || got == nil {
			t.Fatalf("%s: GetMedia = %v, %v", step, got, err)
		}
		withData, err := store.GetMediaWithData(ctx, main, item.ID)
		if err != nil || withData == nil {
			t.Fatalf("%s: GetMediaWithData = %v, %v", step, withData, err)
		}
		listed, _, err := store.ListMediaForEntity(ctx, item.EntityType, item.EntityID, repository.DefaultListOptions())
		if err != nil || len(listed) != 1 {
			t.Fatalf("%s: ListMediaForEntity = %v, %v, want the item", step, listed, err)
		}
		for read, m := range map[string]*repository.MediaReadModel{"GetMedia": got, "GetMediaWithData": withData, "ListMediaForEntity": &listed[0]} {
			if !reflect.DeepEqual(m.ExternalIDs, wantIDs) {
				t.Errorf("%s: %s external IDs = %+v, want %+v", step, read, m.ExternalIDs, wantIDs)
			}
			if !reflect.DeepEqual(m.Files, wantFiles) {
				t.Errorf("%s: %s files = %+v, want %+v", step, read, m.Files, wantFiles)
			}
			if m.DateRaw != wantDate {
				t.Errorf("%s: %s date = %q, want %q", step, read, m.DateRaw, wantDate)
			}
			if m.FileSize != 0 || m.HasContent {
				t.Errorf("%s: %s file size = %d, has content = %v, want no content", step, read, m.FileSize, m.HasContent)
			}
		}
	}
	check("saved", ids, files, "22 Jun 2018")
	item.ExternalIDs, item.Files, item.DateRaw = nil, nil, ""
	check("cleared", nil, nil, "")
}

// CheckAwaitingFile checks ListMediaAwaitingFile (#1579): the items that show
// no stored file, paged newest first with their total, on main and on a branch.
func CheckAwaitingFile(t *testing.T, store repository.ReadModelStore) {
	t.Helper()
	ctx := context.Background()
	main, branch := domain.MainBranchID, domain.BranchID(uuid.New())
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Each item is newer than the one before it.
	add := func(on domain.BranchID, title string, group *uuid.UUID, file repository.MediaContent) *repository.MediaReadModel {
		t.Helper()
		created = created.Add(time.Hour)
		m := &repository.MediaReadModel{
			ID: uuid.New(), EntityType: "person", EntityID: uuid.New(), Title: title, MimeType: "image/jpeg", MediaType: domain.MediaPhoto,
			GroupID: group, FileData: file.Data, ContentHash: file.Hash, Version: 1, CreatedAt: created, UpdatedAt: created,
		}
		must(store.SaveMedia(ctx, on, m))
		return m
	}
	check := func(step string, on domain.BranchID, want ...string) {
		t.Helper()
		// A page of two at a time, then one past the end.
		for offset := 0; offset <= len(want)+1; offset += 2 {
			items, total, err := store.ListMediaAwaitingFile(ctx, repository.ListOptions{Limit: 2, Offset: offset, BranchID: on})
			if err != nil {
				t.Fatalf("%s: ListMediaAwaitingFile: %v", step, err)
			}
			titles := []string{}
			for _, m := range items {
				titles = append(titles, m.Title)
				if m.HasContent {
					t.Errorf("%s: %q has content", step, m.Title)
				}
			}
			if page := repository.Page(want, offset, 2); total != len(want) || !slices.Equal(titles, page) {
				t.Errorf("%s: from %d = %q of %d, want %q of %d", step, offset, titles, total, page, len(want))
			}
		}
	}
	none, stored := repository.MediaContent{}, repository.MediaContent{Data: []byte("file")}
	check("empty", main)

	letter := add(main, "letter", nil, none)
	add(main, "uploaded", nil, stored)
	portrait := add(main, "portrait", nil, none)
	hashed := add(main, "on disk", nil, repository.MediaContent{Hash: "0a1b"})
	linked, unfiled := uuid.New(), uuid.New()
	holder := add(main, "holder", &linked, stored)
	add(main, "linked copy", &linked, none)
	add(main, "deed 1", &unfiled, none)
	add(main, "deed 2", &unfiled, none)
	check("main", main, "deed 2", "deed 1", "portrait", "letter")
	check("fresh branch", branch, "deed 2", "deed 1", "portrait", "letter")

	// The branch retitles one item, deletes one, edits one whose file is on
	// main and deletes the holder, whose file stays.
	letter.Title = "letter (branch)"
	must(store.SaveMedia(ctx, branch, letter))
	must(store.DeleteMedia(ctx, branch, portrait.ID))
	hashed.ContentHash = ""
	must(store.SaveMedia(ctx, branch, hashed))
	must(store.DeleteMedia(ctx, branch, holder.ID))
	check("edited branch", branch, "deed 2", "deed 1", "letter (branch)")
	check("main beside it", main, "deed 2", "deed 1", "portrait", "letter")

	// A file the branch stores in a group shows on the branch only.
	add(branch, "deed scan", &unfiled, stored)
	check("branch with the deed", branch, "letter (branch)")
	check("main without the deed", main, "deed 2", "deed 1", "portrait", "letter")

	// A file attached on main shows on both.
	letter.Title, letter.FileData = "letter", []byte("scan")
	must(store.SaveMedia(ctx, main, letter))
	check("main with the letter", main, "deed 2", "deed 1", "portrait")
	check("branch with the letter", branch)

	// Main deletes the group's only file, so its copy waits for one.
	must(store.DeleteMedia(ctx, main, holder.ID))
	check("main without the holder", main, "deed 2", "deed 1", "linked copy", "portrait")
	check("branch without the holder", branch, "linked copy")
}
