package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/cacack/my-family/internal/repository"
)

// TreeTransactor is the PostgreSQL repository.TreeTransactor. Each
// transaction runs on a connection of the database's pool, which it holds
// until it ends; the other connections keep reading the tree as it was until
// the commit.
type TreeTransactor struct {
	db   *sql.DB
	read *ReadModelStore
}

// NewTreeTransactor returns the transactor of db, whose read model is read.
func NewTreeTransactor(db *sql.DB, read *ReadModelStore) *TreeTransactor {
	return &TreeTransactor{db: db, read: read}
}

// InTreeTransaction implements repository.TreeTransactor.
func (t *TreeTransactor) InTreeTransaction(ctx context.Context, fn func(repository.TreeTx) error) error {
	tx, err := t.db.BeginTx(ctx, nil)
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
