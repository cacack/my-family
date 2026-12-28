package memory_test

import (
	"testing"

	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/testutil/eventstoretest"
)

func TestEventStore_AppendStreams(t *testing.T) {
	eventstoretest.RunAppendStreams(t, memory.NewEventStore())
}

// TestEventStore_CheckOnlyRace races two appends to the one store: nothing
// else can hold a memory store.
func TestEventStore_CheckOnlyRace(t *testing.T) {
	store := memory.NewEventStore()
	eventstoretest.RunCheckOnlyRace(t, store, store)
}
