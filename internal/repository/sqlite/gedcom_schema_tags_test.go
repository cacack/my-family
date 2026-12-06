package sqlite_test

import (
	"testing"

	"github.com/cacack/my-family/internal/testutil/schematagtest"
)

// TestGedcomSchemaTags runs the shared #1852 suite against the sqlite
// backend; the memory and postgres packages run the same body (DB-001).
func TestGedcomSchemaTags(t *testing.T) {
	store, cleanup := setupTestReadModelDB(t)
	defer cleanup()
	schematagtest.Run(t, store)
}
