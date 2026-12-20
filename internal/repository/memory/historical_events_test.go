package memory_test

import (
	"testing"

	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/testutil/historicaleventtest"
)

// TestHistoricalEvents runs the shared #1893 suite against the memory
// backend; the sqlite and postgres packages run the same body (DB-001).
func TestHistoricalEvents(t *testing.T) {
	historicaleventtest.Run(t, memory.NewReadModelStore())
}
