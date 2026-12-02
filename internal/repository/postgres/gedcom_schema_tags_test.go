package postgres_test

import (
	"testing"

	"github.com/cacack/my-family/internal/testutil/schematagtest"
)

// TestGedcomSchemaTags runs the shared #1852 suite against the postgres
// backend; the memory and sqlite packages run the same body (DB-001).
func TestGedcomSchemaTags(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	store, cleanup := setupReadModelStore(t)
	defer cleanup()
	schematagtest.Run(t, store)
}
