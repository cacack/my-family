package memory

import (
	"context"

	"github.com/cacack/my-family/internal/repository"
)

// TreeTransactor is the in-memory repository.TreeTransactor. It runs a
// transaction's work on its stores directly, with no rollback: the in-memory
// stores back tests and demo mode, and have nothing to keep (ADR-018).
type TreeTransactor struct {
	events repository.EventStore
	read   repository.ReadModelStore
}

// NewTreeTransactor returns the transactor of events and read.
func NewTreeTransactor(events repository.EventStore, read repository.ReadModelStore) *TreeTransactor {
	return &TreeTransactor{events: events, read: read}
}

// InTreeTransaction implements repository.TreeTransactor: it runs fn on the
// stores, and nothing it wrote is undone when it fails.
func (t *TreeTransactor) InTreeTransaction(_ context.Context, fn func(repository.TreeTx) error) error {
	return fn(treeTx{t})
}

type treeTx struct{ *TreeTransactor }

func (tx treeTx) Events() repository.EventStore                   { return tx.events }
func (tx treeTx) ReadModel() repository.ReadModelStore            { return tx.read }
func (treeTx) Savepoint(_ context.Context, fn func() error) error { return fn() }
