package sqlite_test

import (
	"testing"

	"github.com/cacack/my-family/internal/testutil/historicaleventtest"
)

// TestHistoricalEvents runs the shared #1893 suite against the sqlite
// backend; the memory and postgres packages run the same body (DB-001).
func TestHistoricalEvents(t *testing.T) {
	store, cleanup := setupTestReadModelDB(t)
	defer cleanup()
	historicaleventtest.Run(t, store)
}
