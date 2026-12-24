package command

import (
	"context"
	"errors"
	"fmt"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/repository"
)

// MediaFiles stores uploads as files in the media directory (ADR-020), as
// storage.Stores.MediaFiles does.
type MediaFiles interface {
	// Hold keeps the files from being deleted by Empty tree, in this process
	// or another, until release is called. It waits for a deletion under way.
	Hold(ctx context.Context) (release func(), err error)
	// Put stores data durably and returns the hash that names it.
	Put(data []byte) (hash string, err error)
	// Get returns the file hash names, or an error wrapping
	// mediafiles.ErrMissing when it is not there.
	Get(hash string) ([]byte, error)
}

// WithMediaFiles returns a shallow copy of the handler that stores the files
// of new events in files, not in the events. Nil keeps them in the events.
func (h *Handler) WithMediaFiles(files MediaFiles) *Handler {
	scoped := *h
	scoped.mediaFiles = files
	return &scoped
}

// storeEventFiles moves the bytes the events of appends carry into the media
// directory, if one is set, leaving their hashes in the events (ADR-020 §1).
// Each file is stored when it returns, so appending the events afterwards never
// logs a file that was not. The caller appends and then calls release, which is
// never nil, so that Empty tree cannot delete a file between the two.
//
// executeStreams calls it, and RevertMerge, which appends for itself. Any other
// append straight to the event store logs the bytes, so one that can carry new
// file bytes must go through either. Merging a branch does not on purpose, as a
// replay copies each event as it is (§8).
func (h *Handler) storeEventFiles(ctx context.Context, appends []repository.StreamAppend) (release func(), err error) {
	release = func() {}
	if h.mediaFiles == nil {
		return release, nil
	}
	held := false
	for _, a := range appends {
		for i, event := range a.Events {
			if !carriesFileBytes(event) {
				continue
			}
			if !held {
				if release, err = h.mediaFiles.Hold(ctx); err != nil {
					return func() {}, fmt.Errorf("holding the media files: %w", err)
				}
				held = true
			}
			if a.Events[i], err = h.storeEventFile(event); err != nil {
				release()
				return func() {}, err
			}
		}
	}
	return release, nil
}

// carriesFileBytes reports whether event holds a file's or a thumbnail's bytes.
func carriesFileBytes(event domain.Event) bool {
	file, _ := domain.EventFileOf(event)
	return len(file.Data) > 0 || len(file.Thumbnail) > 0
}

// storeEventFile stores the files event carries and returns it with their
// hashes in place of the bytes.
func (h *Handler) storeEventFile(event domain.Event) (domain.Event, error) {
	put := func(data *[]byte, hash *string) error {
		if len(*data) == 0 {
			return nil
		}
		stored, err := h.mediaFiles.Put(*data)
		if err != nil {
			return err
		}
		*data, *hash = nil, stored
		return nil
	}
	file, _ := domain.EventFileOf(event)
	err := errors.Join(put(&file.Data, &file.ContentHash), put(&file.Thumbnail, &file.ThumbnailHash))
	return domain.WithEventFile(event, file), err
}

// mediaBytes returns the file photo itself stores, from its row or the media
// directory, or nil when it stores none or its file is missing.
func (h *Handler) mediaBytes(photo *repository.MediaReadModel) ([]byte, error) {
	if len(photo.FileData) > 0 || photo.ContentHash == "" || h.mediaFiles == nil {
		return photo.FileData, nil
	}
	data, err := h.mediaFiles.Get(photo.ContentHash)
	if errors.Is(err, mediafiles.ErrMissing) {
		return nil, nil
	}
	return data, err
}
