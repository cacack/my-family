package sqlite

import (
	"context"
	"database/sql"
	"fmt"
)

// treeTables is every table EmptyTree clears, children before the tables they
// reference: the read model, the snapshot and branch registries, any saved
// rebuild state, then the event log (events before streams, which events
// reference).
func treeTables() []string {
	return append(readModelTables(), "snapshots", "branches", "rebuild_state", "events", "streams")
}

// EmptyTree removes every genealogy record from the database in one
// transaction (#1869): the event log, the read model, and the branch and
// snapshot registries. Accounts, sessions, API tokens, settings and the auth
// audit log are left untouched, as are the read-model and store schema stamps,
// so the database is what a new instance is once its owner and settings are set
// up. A failure rolls back and leaves the tree as it was.
//
// Like a restore and `myfamily move-media`, this writes the event log other than
// through EventStore.Append, and it is the only one that removes events:
// emptying the tree is the owner discarding it, not a change to it (ARCHITECTURAL-INVARIANTS,
// ES-002). SQLite runs one writer at a time, so no append interleaves with it.
func EmptyTree(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, table := range treeTables() {
		// #nosec G202 -- table is from the fixed treeTables list, not user input
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return fmt.Errorf("empty %s: %w", table, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
