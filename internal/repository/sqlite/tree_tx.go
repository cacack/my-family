package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/cacack/my-family/internal/repository"
)

// treeTxParams are the settings of a tree transaction's connection beyond
// dsnParams (ADR-018): a 64 MB page cache instead of SQLite's default 2 MB,
// so the transaction's pages are not spilled to the WAL before it commits;
// savepoint journals in memory rather than temporary files; and BEGIN
// IMMEDIATE, so the transaction takes the write lock as it begins, waiting
// out the busy timeout, instead of failing on its first write when another
// connection wrote since its first read.
const treeTxParams = "&_pragma=cache_size(-65536)&_pragma=temp_store(memory)&_txlock=immediate"

// TreeTransactor is the SQLite repository.TreeTransactor. Each transaction
// runs on a connection of its own to the database file, opened for it and
// closed after it, so the server's connection keeps reading the tree as it
// was until the commit (WAL), with its own settings unchanged. Its
// transactions run one at a time, and the stores it guards (GuardAccounts,
// GuardGeocodeCache) give way to them.
type TreeTransactor struct {
	path string
	read *ReadModelStore
	lock importLock
}

// NewTreeTransactor returns the transactor of the database file at path,
// whose read model is read.
func NewTreeTransactor(path string, read *ReadModelStore) *TreeTransactor {
	return &TreeTransactor{path: path, read: read}
}

// InTreeTransaction implements repository.TreeTransactor.
func (t *TreeTransactor) InTreeTransaction(ctx context.Context, fn func(repository.TreeTx) error) (err error) {
	t.lock.begin()
	defer t.lock.end()
	db, err := sql.Open(DriverName, DSN(t.path)+treeTxParams)
	if err != nil {
		return fmt.Errorf("open the tree transaction's connection: %w", err)
	}
	db.SetMaxOpenConns(1)
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close the tree transaction's connection: %w", closeErr))
		}
	}()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin the tree transaction: %w", err)
	}
	return repository.RunTreeTx(repository.NewSQLTreeTx(tx, t.bind), fn)
}

// bind returns the event store and the read model running on tx.
func (t *TreeTransactor) bind(tx *repository.SQLTreeTx) (repository.EventStore, repository.ReadModelStore) {
	return &EventStore{db: tx}, t.read.bound(tx)
}

// bound returns a copy of s that runs its statements on tx.
func (s *ReadModelStore) bound(tx *repository.SQLTreeTx) *ReadModelStore {
	bound := *s
	bound.db = tx
	return &bound
}
