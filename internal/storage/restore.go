package storage

import (
	"context"
	"errors"
	"fmt"

	"github.com/cacack/my-family/internal/backup"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/repository"
)

// ErrRestoreMemory is returned by Restore on the in-memory backend, whose data
// does not outlive the process.
var ErrRestoreMemory = errors.New("the in-memory backend has nothing to restore into; unset DEMO_MODE")

// RestoreResult is what Restore loaded and replayed.
type RestoreResult struct {
	// Target describes the database restored into, as Stores.Describe does.
	Target string
	// Manifest is the restored archive's manifest; its event count and last
	// position are the restored log's.
	Manifest *backup.Manifest
	// Rebuild is the replay of the restored log into the read model.
	Rebuild repository.RebuildResult
	// MissingFiles is how many files the restored log refers to that the media
	// directory does not hold.
	MissingFiles int
}

// Restore restores the backup archive at path into the empty database cfg
// selects, following ADR-010's restore path: it verifies the archive before it
// opens the database, opens the database with the lock `rebuild` takes (so it
// refuses while a server holds it), loads the log and the carried tables into
// it in one transaction (refusing a database that holds data), then replays
// the log as `rebuild` does. Every refusal leaves the database unchanged.
//
// An archive whose log refers to files in the media directory needs MEDIA_DIR,
// even when it carries none of them, as `serve` would refuse the result
// (ADR-020 §6). Its files are stored before the log is loaded, in an empty
// database only; a failure after that leaves them for the next attempt.
//
// If the replay fails, the log is already committed; the error says so, and
// `myfamily rebuild` finishes the same replay.
func Restore(ctx context.Context, cfg *config.Config, path string) (RestoreResult, error) {
	backend := Select(cfg)
	if backend == BackendMemory {
		return RestoreResult{}, ErrRestoreMemory
	}
	archive, err := backup.OpenArchive(path)
	if err != nil {
		return RestoreResult{}, fmt.Errorf("verify %s: %w", path, err)
	}
	defer func() { _ = archive.Close() }()
	result := RestoreResult{Manifest: archive.Manifest}

	var media *mediafiles.Dir
	if archive.RefersToMedia() {
		if media, err = openRestoreMediaDir(cfg); err != nil {
			return result, err
		}
	}

	stores, err := Open(cfg, AccessRebuild)
	if err != nil {
		return result, err
	}
	defer func() { _ = stores.Close() }()
	result.Target = stores.Describe()

	dialect := stores.dialect()
	if media != nil {
		// First, so that files/ is never created, marking the directory as
		// initialized, for a database that turns out to hold another tree.
		if err := backup.CheckEmpty(ctx, stores.db); err != nil {
			return result, fmt.Errorf("restore into %s: %w", result.Target, err)
		}
		if err := media.Init(); err != nil {
			return result, fmt.Errorf("MEDIA_DIR: %w", err)
		}
		if err := archive.StoreMedia(ctx, media); err != nil {
			return result, err
		}
	}
	if err := archive.Load(ctx, stores.db, dialect); err != nil {
		return result, fmt.Errorf("restore into %s: %w", result.Target, err)
	}
	if result.Rebuild, err = stores.RebuildReadModel(ctx); err != nil {
		return result, fmt.Errorf("the event log and accounts are restored, but replaying the log into the read model failed; "+
			"fix the cause and run `myfamily rebuild` to finish it: %w", err)
	}
	if media != nil {
		if result.MissingFiles, err = backup.CountMissingMedia(ctx, stores.db, dialect, media); err != nil {
			return result, fmt.Errorf("the backup is restored, but counting the media files MEDIA_DIR lacks failed: %w", err)
		}
	}
	return result, nil
}

// openRestoreMediaDir returns the media directory cfg names, for an archive
// whose log refers to files in one.
func openRestoreMediaDir(cfg *config.Config) (*mediafiles.Dir, error) {
	if cfg.MediaDir == "" {
		return nil, errors.New("this backup's event log refers to uploads stored as files; " +
			"set MEDIA_DIR to the directory to restore them into")
	}
	dir, err := mediafiles.Open(cfg.MediaDir)
	if err != nil {
		return nil, fmt.Errorf("MEDIA_DIR: %w", err)
	}
	return dir, nil
}
