package sqlite_test

import (
	"path/filepath"
	"testing"

	"github.com/cacack/my-family/internal/repository/sqlite"
	"github.com/cacack/my-family/internal/testutil/eventstoretest"
)

func TestEventStore_AppendStreams(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()
	eventstoretest.RunAppendStreams(t, store)
}

// TestEventStore_ExpectedMainHeadRace and TestEventStore_CheckOnlyRace run two
// connections to one file, as a second process would hold.
func TestEventStore_ExpectedMainHeadRace(t *testing.T) {
	a, b := openTwice(t)
	eventstoretest.RunExpectedHeadRace(t, a, b)
}

func TestEventStore_CheckOnlyRace(t *testing.T) {
	a, b := openTwice(t)
	eventstoretest.RunCheckOnlyRace(t, a, b)
}

// openTwice returns two stores, each with its own connection to one new file.
func openTwice(t *testing.T) (a, b *sqlite.EventStore) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "race.db")
	open := func() *sqlite.EventStore {
		db, err := sqlite.OpenDB(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		store, err := sqlite.NewEventStore(db)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	return open(), open()
}
