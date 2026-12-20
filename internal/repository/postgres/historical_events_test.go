package postgres_test

import (
	"testing"

	"github.com/cacack/my-family/internal/testutil/historicaleventtest"
)

// TestHistoricalEvents runs the shared #1893 suite against the postgres
// backend; the memory and sqlite packages run the same body (DB-001).
func TestHistoricalEvents(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	store, cleanup := setupReadModelStore(t)
	defer cleanup()
	historicaleventtest.Run(t, store)
}
