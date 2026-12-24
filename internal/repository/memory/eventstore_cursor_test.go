package memory_test

import (
	"testing"

	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/testutil/eventstoretest"
)

func TestEventStore_GlobalHistoryCursor(t *testing.T) {
	eventstoretest.RunGlobalHistoryCursor(t, memory.NewEventStore())
}

func TestReadBranchTypes(t *testing.T) {
	eventstoretest.RunReadBranchTypes(t, memory.NewEventStore())
}
