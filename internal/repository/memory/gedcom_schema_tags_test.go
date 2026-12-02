package memory_test

import (
	"testing"

	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/testutil/schematagtest"
)

// TestGedcomSchemaTags runs the shared #1852 suite against the memory
// backend; the sqlite and postgres packages run the same body (DB-001).
func TestGedcomSchemaTags(t *testing.T) {
	schematagtest.Run(t, memory.NewReadModelStore())
}
