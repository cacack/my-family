package repository_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/sqlite"
)

// openRowsDB opens a new SQLite database with a table of numbers.
func openRowsDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlite.OpenDB(filepath.Join(t.TempDir(), "rows.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec("CREATE TABLE rows (n INTEGER)"); err != nil {
		t.Fatal(err)
	}
	return db
}

func sumRows(t *testing.T, db *sql.DB) (count, sum int) {
	t.Helper()
	if err := db.QueryRow("SELECT COUNT(*), COALESCE(SUM(n), 0) FROM rows").Scan(&count, &sum); err != nil {
		t.Fatal(err)
	}
	return count, sum
}

// beginTreeTx begins a SQLTreeTx on db with no stores bound.
func beginTreeTx(t *testing.T, db *sql.DB) *repository.SQLTreeTx {
	t.Helper()
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return repository.NewSQLTreeTx(tx, func(*repository.SQLTreeTx) (repository.EventStore, repository.ReadModelStore) {
		return nil, nil
	})
}

func insert(ctx context.Context, q repository.DBTX, n int) error {
	_, err := q.ExecContext(ctx, "INSERT INTO rows (n) VALUES (?)", n)
	return err
}

// TestBeginStoreTx_SavepointsInATreeTx: a store's own transaction is a
// savepoint of the tree transaction, nested ones too; its rollback undoes
// its own writes only, and it ends once, as *sql.Tx does.
func TestBeginStoreTx_SavepointsInATreeTx(t *testing.T) {
	ctx := context.Background()
	db := openRowsDB(t)
	tree := beginTreeTx(t, db)
	err := repository.RunTreeTx(tree, func(repository.TreeTx) error {
		kept, err := repository.BeginStoreTx(ctx, tree)
		if err != nil {
			return err
		}
		if err := insert(ctx, kept, 1); err != nil {
			return err
		}
		nested, err := repository.BeginStoreTx(ctx, kept)
		if err != nil {
			return err
		}
		if err := insert(ctx, nested, 10); err != nil {
			return err
		}
		if err := nested.Rollback(); err != nil {
			return err
		}
		if err := nested.Commit(); !errors.Is(err, sql.ErrTxDone) {
			t.Errorf("Commit after Rollback = %v, want sql.ErrTxDone", err)
		}
		if err := kept.Commit(); err != nil {
			return err
		}
		if err := kept.Rollback(); !errors.Is(err, sql.ErrTxDone) {
			t.Errorf("Rollback after Commit = %v, want sql.ErrTxDone", err)
		}
		return tree.Savepoint(ctx, func() error { return insert(ctx, tree, 100) })
	})
	if err != nil {
		t.Fatal(err)
	}
	if count, sum := sumRows(t, db); count != 2 || sum != 101 {
		t.Errorf("rows = %d (sum %d), want 1 and 100", count, sum)
	}
}

// TestRunTreeTx_RollsBack: an error, or a panic, rolls the whole
// transaction back.
func TestRunTreeTx_RollsBack(t *testing.T) {
	ctx := context.Background()
	db := openRowsDB(t)
	failed := errors.New("failed")
	tree := beginTreeTx(t, db)
	if err := repository.RunTreeTx(tree, func(repository.TreeTx) error {
		if err := insert(ctx, tree, 1); err != nil {
			return err
		}
		return failed
	}); !errors.Is(err, failed) {
		t.Errorf("RunTreeTx = %v, want %v", err, failed)
	}

	tree = beginTreeTx(t, db)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_ = repository.RunTreeTx(tree, func(repository.TreeTx) error {
			if err := insert(ctx, tree, 2); err != nil {
				return err
			}
			panic("boom")
		})
	}()
	if count, _ := sumRows(t, db); count != 0 {
		t.Errorf("rows = %d after a failed and a panicked transaction, want 0", count)
	}
}

// TestBeginStoreTx_OnTheDatabase: on the database, a store's transaction is
// one of its own; on anything else it is refused.
func TestBeginStoreTx_OnTheDatabase(t *testing.T) {
	ctx := context.Background()
	db := openRowsDB(t)
	tx, err := repository.BeginStoreTx(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if err := insert(ctx, tx, 5); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if count, _ := sumRows(t, db); count != 1 {
		t.Errorf("rows = %d, want 1", count)
	}
	raw, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Rollback()
	if _, err := repository.BeginStoreTx(ctx, raw); err == nil {
		t.Error("BeginStoreTx on a bare *sql.Tx succeeded, want it refused")
	}
}

// TestSavepoint_ReleaseFails: a savepoint that cannot be released reports
// the failure, and it is rolled back to rather than left open. (SQLite fails
// a RELEASE only for a savepoint that is gone, so this one is released
// early; on PostgreSQL it is one whose statement failed.)
func TestSavepoint_ReleaseFails(t *testing.T) {
	ctx := context.Background()
	db := openRowsDB(t)
	tree := beginTreeTx(t, db)
	var released error
	err := repository.RunTreeTx(tree, func(repository.TreeTx) error {
		released = tree.Savepoint(ctx, func() error {
			_, err := tree.ExecContext(ctx, "RELEASE SAVEPOINT sp_1")
			return err
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if released == nil {
		t.Error("Savepoint = nil for a savepoint it could not release")
	}
}
