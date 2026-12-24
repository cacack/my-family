package sqlite_test

import (
	"testing"

	"github.com/cacack/my-family/internal/testutil/eventstoretest"
)

func TestEventStore_GlobalHistoryCursor(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()
	eventstoretest.RunGlobalHistoryCursor(t, store)
}

func TestReadBranchTypes(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()
	eventstoretest.RunReadBranchTypes(t, store)
}
