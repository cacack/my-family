package memory_test

import (
	"testing"

	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/testutil/importstoretest"
)

func TestImportStore(t *testing.T) {
	importstoretest.Run(t, memory.NewImportStore())
}
