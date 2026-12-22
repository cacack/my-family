package memory_test

import (
	"context"
	"errors"
	"testing"

	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// TestTreeTransactor runs its work on the stores it was given, with no
// rollback: a failed savepoint's error is returned and its writes stay.
func TestTreeTransactor(t *testing.T) {
	events, read := memory.NewEventStore(), memory.NewReadModelStore()
	failed := errors.New("failed")
	ran := false
	err := memory.NewTreeTransactor(events, read).InTreeTransaction(context.Background(), func(tx repository.TreeTx) error {
		if tx.Events() != repository.EventStore(events) || tx.ReadModel() != repository.ReadModelStore(read) {
			t.Error("the transaction's stores are not the transactor's")
		}
		return tx.Savepoint(context.Background(), func() error {
			ran = true
			return failed
		})
	})
	if !ran || !errors.Is(err, failed) {
		t.Errorf("ran %v, err %v; want the savepoint run and its error returned", ran, err)
	}
}
