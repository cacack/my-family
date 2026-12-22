package postgres_test

import (
	"testing"

	pgstore "github.com/cacack/my-family/internal/repository/postgres"
	"github.com/cacack/my-family/internal/testutil/treetxtest"
)

// openTxStores opens the stores of a new database and its tree transactor.
func openTxStores(t *testing.T) treetxtest.Stores {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	db, cleanup := setupPostgres(t)
	t.Cleanup(cleanup)
	read, err := pgstore.NewReadModelStore(db)
	if err != nil {
		t.Fatal(err)
	}
	events, err := pgstore.NewEventStore(db)
	if err != nil {
		t.Fatal(err)
	}
	return treetxtest.Stores{Events: events, ReadModel: read, Transactor: pgstore.NewTreeTransactor(db, read)}
}

func TestTreeTransactor(t *testing.T) {
	treetxtest.Run(t, openTxStores)
}

func TestTreeTx_SharedSuites(t *testing.T) {
	treetxtest.RunSharedSuites(t, openTxStores)
}
