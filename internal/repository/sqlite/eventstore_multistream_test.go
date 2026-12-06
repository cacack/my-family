package sqlite_test

import (
	"testing"

	"github.com/cacack/my-family/internal/testutil/eventstoretest"
)

func TestEventStore_AppendStreams(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()
	eventstoretest.RunAppendStreams(t, store)
}
