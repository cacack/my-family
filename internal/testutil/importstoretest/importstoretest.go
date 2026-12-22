// Package importstoretest is the shared behaviour suite every
// repository.ImportStore implementation runs, so the backends cannot drift.
package importstoretest

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
)

// Run exercises store, which must start empty.
func Run(t *testing.T, store repository.ImportStore) {
	t.Helper()
	ctx := context.Background()

	if _, ok, err := store.LatestImport(ctx); err != nil || ok {
		t.Fatalf("LatestImport() on an empty store = ok %v, err %v; want none", ok, err)
	}
	if _, ok, err := store.Import(ctx, uuid.New()); err != nil || ok {
		t.Fatalf("Import(unknown) = ok %v, err %v; want none", ok, err)
	}

	save := func(id uuid.UUID, startedAt time.Time, report string) {
		t.Helper()
		if err := store.SaveImport(ctx, id, startedAt, []byte(report)); err != nil {
			t.Fatalf("SaveImport(%v) error = %v", id, err)
		}
	}
	get := func(id uuid.UUID) string {
		t.Helper()
		report, ok, err := store.Import(ctx, id)
		if err != nil || !ok {
			t.Fatalf("Import(%v) = ok %v, err %v", id, ok, err)
		}
		return string(report)
	}
	latest := func() string {
		t.Helper()
		report, ok, err := store.LatestImport(ctx)
		if err != nil || !ok {
			t.Fatalf("LatestImport() = ok %v, err %v", ok, err)
		}
		return string(report)
	}

	start := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	first, second := uuid.New(), uuid.New()
	save(first, start, `{"state":"running"}`)
	if got := latest(); got != `{"state":"running"}` {
		t.Errorf("LatestImport() = %s, want the only import", got)
	}

	// Saving again replaces the report.
	save(first, start, `{"state":"completed"}`)
	if got := get(first); got != `{"state":"completed"}` {
		t.Errorf("Import(first) = %s, want the replaced report", got)
	}

	// The latest is the one started last, not the one saved last.
	save(second, start.Add(time.Minute), `{"state":"failed"}`)
	save(first, start, `{"state":"completed","again":true}`)
	if got := latest(); got != `{"state":"failed"}` {
		t.Errorf("LatestImport() = %s, want the import started last", got)
	}
	if got := get(first); got != `{"state":"completed","again":true}` {
		t.Errorf("Import(first) = %s", got)
	}

	runPrune(t, store, start, first, second)
}

// runPrune exercises PruneImports on store, which holds the reports of first
// and second, started at start and a minute later.
func runPrune(t *testing.T, store repository.ImportStore, start time.Time, first, second uuid.UUID) {
	t.Helper()
	ctx := context.Background()

	// Pruning keeps the imports started last, whenever they were saved.
	third := uuid.New()
	for id, at := range map[uuid.UUID]time.Time{third: start.Add(2 * time.Minute), first: start} {
		report := `{"state":"completed"}`
		if id == third {
			report = `{"state":"third"}`
		}
		if err := store.SaveImport(ctx, id, at, []byte(report)); err != nil {
			t.Fatalf("SaveImport(%v) error = %v", id, err)
		}
	}
	prune := func(keep int) {
		t.Helper()
		if err := store.PruneImports(ctx, keep); err != nil {
			t.Fatalf("PruneImports(%d) error = %v", keep, err)
		}
	}
	gone := func(id uuid.UUID) bool {
		t.Helper()
		_, ok, err := store.Import(ctx, id)
		if err != nil {
			t.Fatalf("Import(%v) error = %v", id, err)
		}
		return !ok
	}
	prune(5)
	if gone(first) || gone(second) || gone(third) {
		t.Error("PruneImports(5) of three reports removed one")
	}
	prune(2)
	if !gone(first) || gone(second) || gone(third) {
		t.Error("PruneImports(2) did not remove only the import started first")
	}
	if got, _, _ := store.LatestImport(ctx); string(got) != `{"state":"third"}` {
		t.Errorf("LatestImport() after pruning = %s, want the import started last", got)
	}

	// Pruning to none removes every report.
	prune(0)
	if !gone(second) || !gone(third) {
		t.Error("PruneImports(0) left a report")
	}
	if _, ok, err := store.LatestImport(ctx); err != nil || ok {
		t.Errorf("LatestImport() after PruneImports(0) = ok %v, err %v; want none", ok, err)
	}
}
