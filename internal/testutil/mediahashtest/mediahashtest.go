// Package mediahashtest runs a test written for media whose bytes are in the
// read model against media whose files are in the media directory (ADR-020).
package mediahashtest

import (
	"context"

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
