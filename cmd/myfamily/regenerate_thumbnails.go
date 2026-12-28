package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/storage"
)

const regenerateThumbnailsUsage = "usage: myfamily regenerate-thumbnails"

// errRegenerateThumbnailsMemory refuses the in-memory backend, whose photos are
// all uploaded by this release.
var errRegenerateThumbnailsMemory = errors.New("the in-memory backend has no earlier thumbnails to regenerate; unset DEMO_MODE")

// runRegenerateThumbnails runs `myfamily regenerate-thumbnails` (#2029).
func runRegenerateThumbnails(args []string, out io.Writer) error {
	if len(args) != 0 {
		return errors.New(regenerateThumbnailsUsage)
	}
	// Ctrl-C stops between photos; running it again does the rest.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return regenerateThumbnails(ctx, config.Load(), out)
}

// regenerateThumbnails makes the sideways thumbnails in cfg's database again.
// It holds the database alone, as it decides from the read model what to
// append, and refuses a read model that is behind the log for the same reason.
func regenerateThumbnails(ctx context.Context, cfg *config.Config, out io.Writer) (err error) {
	if storage.Select(cfg) == storage.BackendMemory {
		return errRegenerateThumbnailsMemory
	}
	if cfg.MediaDir != "" {
		// Or a container run without the media volume would keep the new
		// thumbnails in itself, and lose them.
		if err := storage.CheckMediaDirUsed(cfg.MediaDir); err != nil {
			return err
		}
	}
	stores, err := storage.Open(cfg, storage.AccessRebuild)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stores.Close()) }()
	if err := repository.CheckReadModelSchema(ctx, stores.Events, stores.ReadModel); err != nil {
		return err
	}
	if warning := stores.ProjectionFailureWarning(ctx); warning != "" {
		return fmt.Errorf("no thumbnail was regenerated. %s", warning)
	}
	if err := stores.OpenMediaDir(ctx, cfg); err != nil {
		return err
	}

	handler := command.NewHandlerWithBranches(stores.Events, stores.ReadModel, stores.Branches, stores.Snapshots)
	if files := stores.MediaFiles(); files != nil {
		handler = handler.WithMediaFiles(files)
	}
	result, err := handler.RegenerateSidewaysThumbnails(ctx)
	fmt.Fprintf(out, "Regenerated %d thumbnail(s) in %s.\n", result.Regenerated, stores.Describe())
	listMedia(out, "The file of %d photo(s) is missing from MEDIA_DIR or damaged, so they were not checked:", result.MissingFiles)
	listMedia(out, "No thumbnail could be made of %d photo(s), which stay as they were:", result.Failed)
	if result.OnBranches > 0 {
		fmt.Fprintf(out, "%d photo(s) that only an open research branch shows need a new thumbnail: run this again if a merge brings them to main.\n", result.OnBranches)
	}
	if errors.Is(err, repository.ErrConcurrencyConflict) {
		// A server or an earlier run was stopped after storing a photo's event
		// and before projecting it, which leaves no failure on record.
		return fmt.Errorf("regenerating thumbnails stopped, as the read model is behind the event log; run \"myfamily rebuild\", then this again to finish: %w", err)
	}
	if err != nil {
		return fmt.Errorf("regenerating thumbnails stopped; fix the cause and run it again to finish: %w", err)
	}
	// An event that did not project is logged and marked, not returned.
	if warning := stores.ProjectionFailureWarning(ctx); warning != "" {
		return errors.New(warning)
	}
	return nil
}

// listMedia writes heading, which takes the number of ids, and the ids, or
// nothing for none.
func listMedia(out io.Writer, heading string, ids []uuid.UUID) {
	if len(ids) == 0 {
		return
	}
	fmt.Fprintf(out, heading+"\n", len(ids))
	for _, id := range ids {
		fmt.Fprintf(out, "  media %s\n", id)
	}
}
