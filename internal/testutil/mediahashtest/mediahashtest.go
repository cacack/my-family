// Package mediahashtest runs a test written for media whose bytes are in the
// read model against media whose files are in the media directory (ADR-020).
package mediahashtest

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Store makes the wrapped store hold a hash wherever its caller gives it a
// file's or a thumbnail's bytes, and gives those bytes back on a read, so the
// rules for sharing files between branches are tested alike for both. The
// "hash" is the bytes themselves, as no store looks inside one.
type Store struct {
	repository.ReadModelStore
}

// SaveMedia saves the hashes media carries.
func (s Store) SaveMedia(ctx context.Context, branchID domain.BranchID, media *repository.MediaReadModel) error {
	hashed := *media
	hashed.ContentHash, hashed.ThumbnailHash = string(media.FileData), string(media.ThumbnailData)
	hashed.FileData, hashed.ThumbnailData = nil, nil
	return s.ReadModelStore.SaveMedia(ctx, branchID, &hashed)
}

// GetMediaWithData returns the item with its hashes as its bytes.
func (s Store) GetMediaWithData(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	media, err := s.ReadModelStore.GetMediaWithData(ctx, branchID, id)
	if err != nil || media == nil {
		return nil, err
	}
	media.FileData, media.ThumbnailData = bytesOf(media.ContentHash), bytesOf(media.ThumbnailHash)
	media.ContentHash, media.ThumbnailHash = "", ""
	return media, nil
}

// GetMediaThumbnail returns the thumbnail's hash as its bytes.
func (s Store) GetMediaThumbnail(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (repository.MediaContent, error) {
	thumb, err := s.ReadModelStore.GetMediaThumbnail(ctx, branchID, id)
	return repository.MediaContent{Data: bytesOf(thumb.Hash)}, err
}

func bytesOf(hash string) []byte {
	if hash == "" {
		return nil
	}
	return []byte(hash)
}

// CheckOneForm checks that main's row of an item holds its file and thumbnail
// in the form they were last saved in, as bytes or as hashes and never both,
// and that a save with neither keeps them.
func CheckOneForm(t *testing.T, store repository.ReadModelStore) {
	t.Helper()
	ctx := context.Background()
	id, owner := uuid.New(), uuid.New()
	for _, step := range []struct {
		name       string
		data, hash string // saved
		wantData   string
		wantHash   string
	}{
		{name: "bytes", data: "file", wantData: "file"},
		{name: "a hash over bytes", hash: "hash", wantHash: "hash"},
		{name: "neither over a hash", wantHash: "hash"},
		{name: "bytes over a hash", data: "again", wantData: "again"},
		{name: "neither over bytes", wantData: "again"},
	} {
		err := store.SaveMedia(ctx, domain.MainBranchID, &repository.MediaReadModel{
			ID: id, EntityType: "person", EntityID: owner, Title: "Photo", MimeType: "image/png", MediaType: domain.MediaPhoto,
			FileData: bytesOf(step.data), ThumbnailData: bytesOf(step.data), ContentHash: step.hash, ThumbnailHash: step.hash,
		})
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		row, err := store.GetMediaWithData(ctx, domain.MainBranchID, id)
		if err != nil || row == nil {
			t.Fatalf("%s: item = %v, %v", step.name, row, err)
		}
		thumb, err := store.GetMediaThumbnail(ctx, domain.MainBranchID, id)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if string(row.FileData) != step.wantData || row.ContentHash != step.wantHash {
			t.Errorf("%s: file = %q, hash %q, want %q, %q", step.name, row.FileData, row.ContentHash, step.wantData, step.wantHash)
		}
		if string(thumb.Data) != step.wantData || thumb.Hash != step.wantHash {
			t.Errorf("%s: thumbnail = %q, hash %q, want %q, %q", step.name, thumb.Data, thumb.Hash, step.wantData, step.wantHash)
		}
	}
}
