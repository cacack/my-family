package postgres_test

import (
	"testing"

	pgstore "github.com/cacack/my-family/internal/repository/postgres"
	"github.com/cacack/my-family/internal/testutil/eventstoretest"
)

func TestEventStore_AppendStreams(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	db, cleanup := setupPostgres(t)
	defer cleanup()
	store, err := pgstore.NewEventStore(db)
	if err != nil {
		t.Fatalf("create event store: %v", err)
	}
	eventstoretest.RunAppendStreams(t, store)
}

// TestEventStore_ExpectedMainHeadRace runs two stores on one database, whose
// own locks do not see each other, as two processes would.
func TestEventStore_ExpectedMainHeadRace(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	db, cleanup := setupPostgres(t)
	defer cleanup()
	open := func() *pgstore.EventStore {
		store, err := pgstore.NewEventStore(db)
		if err != nil {
			t.Fatalf("create event store: %v", err)
		}
		return store
	}
	eventstoretest.RunExpectedHeadRace(t, open(), open())
}
