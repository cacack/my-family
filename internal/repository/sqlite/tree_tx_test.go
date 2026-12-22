package sqlite_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/sqlite"
	"github.com/cacack/my-family/internal/testutil/treetxtest"
)

// openTxStores opens the stores of a new database file, and returns them,
// its tree transactor and the server's connection.
func openTxStores(t *testing.T) (treetxtest.Stores, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tree.db")
	db, err := sqlite.OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	read, err := sqlite.NewReadModelStore(db)
	if err != nil {
		t.Fatal(err)
	}
	events, err := sqlite.NewEventStore(db)
	if err != nil {
		t.Fatal(err)
	}
	return treetxtest.Stores{Events: events, ReadModel: read, Transactor: sqlite.NewTreeTransactor(path, read)}, db
}

func TestTreeTransactor(t *testing.T) {
	treetxtest.Run(t, func(t *testing.T) treetxtest.Stores {
		s, _ := openTxStores(t)
		return s
	})
}

func TestTreeTx_SharedSuites(t *testing.T) {
	treetxtest.RunSharedSuites(t, func(t *testing.T) treetxtest.Stores {
		s, _ := openTxStores(t)
		return s
	})
}

// TestTreeTransactor_ConnectionSettings checks that a tree transaction runs
// on a connection of its own, with a 64 MB page cache and temporary storage
// in memory, and that the server's connection keeps SQLite's defaults
// (ADR-018).
func TestTreeTransactor_ConnectionSettings(t *testing.T) {
	s, db := openTxStores(t)
	ctx := context.Background()
	pragmas := func(q repository.DBTX) (cacheSize, tempStore int) {
		t.Helper()
		if err := q.QueryRowContext(ctx, "PRAGMA cache_size").Scan(&cacheSize); err != nil {
			t.Fatal(err)
		}
		if err := q.QueryRowContext(ctx, "PRAGMA temp_store").Scan(&tempStore); err != nil {
			t.Fatal(err)
		}
		return cacheSize, tempStore
	}
	if err := s.Transactor.InTreeTransaction(ctx, func(tx repository.TreeTx) error {
		if cache, temp := pragmas(tx.(repository.DBTX)); cache != -65536 || temp != 2 {
			t.Errorf("tree transaction: cache_size %d, temp_store %d; want -65536 (64 MB) and 2 (memory)", cache, temp)
		}
		// The server's connection is free while the transaction runs.
		if cache, temp := pragmas(db); cache != -2000 || temp != 0 {
			t.Errorf("server connection: cache_size %d, temp_store %d; want SQLite's defaults -2000 and 0", cache, temp)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
