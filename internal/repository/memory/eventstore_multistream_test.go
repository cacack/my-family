package memory_test

import (
	"testing"

	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/testutil/eventstoretest"
)

func TestEventStore_AppendStreams(t *testing.T) {
	eventstoretest.RunAppendStreams(t, memory.NewEventStore())
}
