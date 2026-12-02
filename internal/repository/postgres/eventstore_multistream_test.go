package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	pgstore "github.com/cacack/my-family/internal/repository/postgres"
)

func TestEventStore_AppendStreams(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	db, cleanup := setupPostgres(t)
	defer cleanup()
	store, err := pgstore.NewEventStore(db)
	if err != nil {
		t.Fatalf("create event store: %v", err)
	}
	runMultiStreamAppendScenario(t, store)
}

// runMultiStreamAppendScenario is #1956's store contract, kept identical across
// the memory, SQLite and PostgreSQL stores (DB-001): AppendStreams writes every
// entry or none, checks each entry's expected version (and seeds a branch's
// first write) as Append does, numbers positions in entry order, and refuses a
// batch that names a (stream, branch) pair twice.
func runMultiStreamAppendScenario(t *testing.T, store repository.EventStore) {
	t.Helper()
	ctx := context.Background()
	person := func(id uuid.UUID) domain.Event {
		return domain.NewPersonCreated(&domain.Person{ID: id, GivenName: "Ada", Surname: "Example"})
	}
	updated := func(id uuid.UUID) domain.Event {
		return domain.NewPersonUpdated(id, map[string]any{"surname": "Byron"})
	}
	logSize := func() int {
		t.Helper()
		events, err := store.ReadAll(ctx, 0, 100000)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		return len(events)
	}
	version := func(id uuid.UUID, branch domain.BranchID) int64 {
		t.Helper()
		v, err := store.GetStreamVersion(ctx, id, branch)
		if err != nil {
			t.Fatalf("GetStreamVersion: %v", err)
		}
		return v
	}

	// seeded returns a new stream at version 1 on main, so each subtest sets up
	// its own state and runs alone under -run.
	seeded := func(t *testing.T) uuid.UUID {
		t.Helper()
		id := uuid.New()
		if err := store.Append(ctx, id, "Person", []domain.Event{person(id)}, -1, repository.MainScope); err != nil {
			t.Fatalf("seed stream: %v", err)
		}
		return id
	}

	t.Run("writes every entry, positions in entry order", func(t *testing.T) {
		a, b := seeded(t), uuid.New()
		before := logSize()
		err := store.AppendStreams(ctx, []repository.StreamAppend{
			{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 1, Scope: repository.MainScope},
			{StreamID: b, StreamType: "Person", Events: []domain.Event{person(b), updated(b)}, ExpectedVersion: -1, Scope: repository.MainScope},
		})
		if err != nil {
			t.Fatalf("AppendStreams: %v", err)
		}
		if got := version(a, domain.MainBranchID); got != 2 {
			t.Errorf("a version = %d, want 2", got)
		}
		if got := version(b, domain.MainBranchID); got != 2 {
			t.Errorf("b version = %d, want 2", got)
		}
		events, err := store.ReadAll(ctx, 0, 100000)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if len(events) != before+3 {
			t.Fatalf("log holds %d events, want %d", len(events), before+3)
		}
		tail := events[before:]
		wantStreams := []uuid.UUID{a, b, b}
		for i, e := range tail {
			if e.StreamID != wantStreams[i] {
				t.Errorf("event %d of the batch is on stream %s, want %s", i, e.StreamID, wantStreams[i])
			}
			if i > 0 && e.Position <= tail[i-1].Position {
				t.Errorf("event %d position %d not after %d", i, e.Position, tail[i-1].Position)
			}
		}
	})

	t.Run("a stale entry writes nothing", func(t *testing.T) {
		a, c := seeded(t), uuid.New()
		before := logSize()
		err := store.AppendStreams(ctx, []repository.StreamAppend{
			{StreamID: c, StreamType: "Person", Events: []domain.Event{person(c)}, ExpectedVersion: -1, Scope: repository.MainScope},
			{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 2, Scope: repository.MainScope},
		})
		if !errors.Is(err, repository.ErrConcurrencyConflict) {
			t.Fatalf("AppendStreams = %v, want ErrConcurrencyConflict", err)
		}
		if got := logSize(); got != before {
			t.Errorf("log grew from %d to %d events, want no events from the failed batch", before, got)
		}
		if got := version(c, domain.MainBranchID); got != 0 {
			t.Errorf("c version = %d, want 0: the earlier entry must roll back", got)
		}
	})

	t.Run("a stream named twice writes nothing", func(t *testing.T) {
		before := logSize()
		d := uuid.New()
		err := store.AppendStreams(ctx, []repository.StreamAppend{
			{StreamID: d, StreamType: "Person", Events: []domain.Event{person(d)}, ExpectedVersion: -1, Scope: repository.MainScope},
			{StreamID: d, StreamType: "Person", Events: []domain.Event{updated(d)}, ExpectedVersion: 1, Scope: repository.MainScope},
		})
		if !errors.Is(err, repository.ErrDuplicateStreamAppend) {
			t.Fatalf("AppendStreams = %v, want ErrDuplicateStreamAppend", err)
		}
		if got := logSize(); got != before {
			t.Errorf("log grew from %d to %d events, want none", before, got)
		}
	})

	t.Run("a branch entry seeds from main as Append does", func(t *testing.T) {
		a := seeded(t)
		if err := store.Append(ctx, a, "Person", []domain.Event{updated(a)}, 1, repository.MainScope); err != nil {
			t.Fatalf("append a: %v", err)
		}
		branch := domain.BranchID(uuid.New())
		scope := repository.AppendScope{BranchID: branch}
		e := uuid.New()
		err := store.AppendStreams(ctx, []repository.StreamAppend{
			{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 2, Scope: scope},
			{StreamID: e, StreamType: "Person", Events: []domain.Event{person(e)}, ExpectedVersion: -1, Scope: scope},
		})
		if err != nil {
			t.Fatalf("AppendStreams: %v", err)
		}
		if got := version(a, branch); got != 3 {
			t.Errorf("a branch version = %d, want 3 (seeded from main's 2)", got)
		}
		if got := version(a, domain.MainBranchID); got != 2 {
			t.Errorf("a main version = %d, want 2: a branch write never touches main", got)
		}
		if got := version(e, branch); got != 1 {
			t.Errorf("e branch version = %d, want 1", got)
		}
	})

	t.Run("a branch entry seeds from main as it stood before the call", func(t *testing.T) {
		// Main and a branch both expect version 1. The main entry writes first,
		// but the branch entry still seeds from main's pre-call version.
		a := seeded(t)
		branch := domain.BranchID(uuid.New())
		err := store.AppendStreams(ctx, []repository.StreamAppend{
			{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 1, Scope: repository.MainScope},
			{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 1, Scope: repository.AppendScope{BranchID: branch}},
		})
		if err != nil {
			t.Fatalf("AppendStreams: %v", err)
		}
		if got := version(a, domain.MainBranchID); got != 2 {
			t.Errorf("a main version = %d, want 2", got)
		}
		if got := version(a, branch); got != 2 {
			t.Errorf("a branch version = %d, want 2 (seeded from main's pre-call 1)", got)
		}
	})

	t.Run("an empty batch is a no-op", func(t *testing.T) {
		before := logSize()
		if err := store.AppendStreams(ctx, nil); err != nil {
			t.Fatalf("AppendStreams(nil) = %v", err)
		}
		if got := logSize(); got != before {
			t.Errorf("log grew from %d to %d events, want none", before, got)
		}
	})
}
