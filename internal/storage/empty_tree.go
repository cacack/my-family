package storage

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/cacack/my-family/internal/repository/postgres"
	"github.com/cacack/my-family/internal/repository/sqlite"
)

// EmptyTree removes every genealogy record (people, families, sources,
// citations, notes, media, places, branches, snapshots and the event log that
// records them) and keeps the accounts, sessions, API tokens, settings and the
// auth audit log (#1869). On a SQL backend it is one transaction, so a failure
// leaves the tree as it was. It runs while the server serves: the caller keeps
// its own writes out meanwhile (the API's write gate).
//
// The emptied database is what a new instance is once its owner and settings
// are set up, so a GEDCOM import into it produces the same records as an
// import into a new instance.
//
// It then deletes the media files (ADR-020 §6). The media lock is held from
// before the transaction until they are gone, and an upload or a backup that
// keeps it waiting makes it return repository.ErrTreeBusy with nothing
// changed. A file that cannot be deleted does not fail it, as the tree is
// already gone: it is logged, and counted in filesLeft.
//
// before is called once nothing refuses the empty; its error stops it.
func (s *Stores) EmptyTree(ctx context.Context, before func() error) (filesLeft int, err error) {
	if s.media != nil {
		release, err := s.mediaLock.lockAll(ctx)
		if err != nil {
			return 0, err
		}
		defer release()
	}
	if err := before(); err != nil {
		return 0, err
	}
	if err := s.emptyDatabase(ctx); err != nil {
		return 0, err
	}
	if s.media != nil {
		if filesLeft, err = s.media.Clear(); err != nil {
			slog.Warn("empty the tree: media files could not be deleted", "left", filesLeft, "error", err)
		}
	}
	return filesLeft, nil
}

// emptyDatabase removes the tree from the stores.
func (s *Stores) emptyDatabase(ctx context.Context) error {
	switch s.Backend {
	case BackendMemory:
		s.Memory.Events.Reset()
		s.Memory.ReadModel.Reset()
		s.Memory.Snapshots.Reset()
		s.Memory.Branches.Reset()
		return nil
	case BackendSQLite:
		if err := sqlite.EmptyTree(ctx, s.db); err != nil {
			return fmt.Errorf("empty the tree in %s: %w", s.Describe(), err)
		}
		return nil
	case BackendPostgres:
		if err := postgres.EmptyTree(ctx, s.db); err != nil {
			return fmt.Errorf("empty the tree in %s: %w", s.Describe(), err)
		}
		return nil
	default:
		return fmt.Errorf("empty the tree: unknown backend %q", s.Backend)
	}
}
