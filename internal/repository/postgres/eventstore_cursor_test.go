package postgres_test

import (
	"testing"

	pgstore "github.com/cacack/my-family/internal/repository/postgres"
	"github.com/cacack/my-family/internal/testutil/eventstoretest"
)

func TestEventStore_GlobalHistoryCursor(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	db, cleanup := setupPostgres(t)
	defer cleanup()
	store, err := pgstore.NewEventStore(db)
	if err != nil {
		t.Fatalf("create event store: %v", err)
	}
	eventstoretest.RunGlobalHistoryCursor(t, store)
}

func TestReadBranchTypes(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	db, cleanup := setupPostgres(t)
	defer cleanup()
	store, err := pgstore.NewEventStore(db)
	if err != nil {
		t.Fatalf("create event store: %v", err)
	}
	eventstoretest.RunReadBranchTypes(t, store)
}
