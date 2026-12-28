// Package mediatest holds the media checks every read-model store must pass.
package mediatest

import (
	"context"
	"reflect"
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
