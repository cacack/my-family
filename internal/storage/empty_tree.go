package storage

import (
	"context"
	"fmt"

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
func (s *Stores) EmptyTree(ctx context.Context) error {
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
