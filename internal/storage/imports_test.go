package storage

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestImports_SurviveRestart: an import's report saved before a restart is
// read after it, so the next server can report an import the last one ran
// (#2120).
func TestImports_SurviveRestart(t *testing.T) {
	for backend, database := range reopenableBackends() {
		t.Run(string(backend), func(t *testing.T) {
			ctx := context.Background()
			open := database(t)

			first := open(t)
			id := uuid.New()
			if err := first.Imports.SaveImport(ctx, id, time.Now(), []byte(`{"state":"running"}`)); err != nil {
				t.Fatalf("SaveImport: %v", err)
			}
			if err := first.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}

			second := open(t)
			t.Cleanup(func() { _ = second.Close() })
			report, ok, err := second.Imports.LatestImport(ctx)
			if err != nil || !ok || string(report) != `{"state":"running"}` {
				t.Errorf("LatestImport after restart = %s, %v, %v; want the saved report", report, ok, err)
			}
		})
	}
}
