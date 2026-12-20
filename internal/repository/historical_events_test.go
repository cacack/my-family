package repository_test

import (
	"testing"

	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/testutil/historicaleventtest"
)

// TestProjector_HistoricalEvents runs the shared #1893 suite, which projects
// every historical event type, so the projector's handling is covered here.
func TestProjector_HistoricalEvents(t *testing.T) {
	historicaleventtest.Run(t, memory.NewReadModelStore())
}
