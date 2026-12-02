// Package eventstoretest is the shared EventStore contract suite every
// repository.EventStore runs, so the memory, SQLite and PostgreSQL stores
// cannot drift (DB-001).
package eventstoretest

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// RunAppendStreams is #1956's store contract: AppendStreams writes every entry
// or none, checks each entry's expected version (and seeds a branch's first
// write) against its stream as it stood before the call, as Append does,
// numbers positions in entry order, and refuses a batch that names a (stream,
// branch) pair twice. Each subtest sets up its own streams, so any one of them
// runs alone under -run.
func RunAppendStreams(t *testing.T, store repository.EventStore) {
	t.Helper()
	f := fixture{store: store, ctx: context.Background()}
	t.Run("writes every entry, positions in entry order", f.writesEveryEntry)
	t.Run("a stale entry writes nothing", f.staleEntryWritesNothing)
	t.Run("a stream named twice writes nothing", f.duplicateStreamWritesNothing)
	t.Run("a branch entry seeds from main as Append does", f.branchEntrySeedsFromMain)
	t.Run("a branch entry seeds from main as it stood before the call", f.branchEntrySeedsFromPreCallMain)
	t.Run("an empty batch is a no-op", f.emptyBatchIsNoOp)
}

type fixture struct {
	store repository.EventStore
	ctx   context.Context
}

func person(id uuid.UUID) domain.Event {
	return domain.NewPersonCreated(&domain.Person{ID: id, GivenName: "Ada", Surname: "Example"})
}

func updated(id uuid.UUID) domain.Event {
	return domain.NewPersonUpdated(id, map[string]any{"surname": "Byron"})
}

func (f fixture) log(t *testing.T) []repository.StoredEvent {
	t.Helper()
	events, err := f.store.ReadAll(f.ctx, 0, 100000)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return events
}

func (f fixture) version(t *testing.T, id uuid.UUID, branch domain.BranchID) int64 {
	t.Helper()
	v, err := f.store.GetStreamVersion(f.ctx, id, branch)
	if err != nil {
		t.Fatalf("GetStreamVersion: %v", err)
	}
	return v
}

// seeded returns a new stream at version 1 on main.
func (f fixture) seeded(t *testing.T) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := f.store.Append(f.ctx, id, "Person", []domain.Event{person(id)}, -1, repository.MainScope); err != nil {
		t.Fatalf("seed stream: %v", err)
	}
	return id
}

func (f fixture) writesEveryEntry(t *testing.T) {
	a, b := f.seeded(t), uuid.New()
	before := len(f.log(t))
	err := f.store.AppendStreams(f.ctx, []repository.StreamAppend{
		{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 1, Scope: repository.MainScope},
		{StreamID: b, StreamType: "Person", Events: []domain.Event{person(b), updated(b)}, ExpectedVersion: -1, Scope: repository.MainScope},
	})
	if err != nil {
		t.Fatalf("AppendStreams: %v", err)
	}
	if got := f.version(t, a, domain.MainBranchID); got != 2 {
		t.Errorf("a version = %d, want 2", got)
	}
	if got := f.version(t, b, domain.MainBranchID); got != 2 {
		t.Errorf("b version = %d, want 2", got)
	}
	events := f.log(t)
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
}

func (f fixture) staleEntryWritesNothing(t *testing.T) {
	a, c := f.seeded(t), uuid.New()
	before := len(f.log(t))
	err := f.store.AppendStreams(f.ctx, []repository.StreamAppend{
		{StreamID: c, StreamType: "Person", Events: []domain.Event{person(c)}, ExpectedVersion: -1, Scope: repository.MainScope},
		{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 2, Scope: repository.MainScope},
	})
	if !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("AppendStreams = %v, want ErrConcurrencyConflict", err)
	}
	if got := len(f.log(t)); got != before {
		t.Errorf("log grew from %d to %d events, want no events from the failed batch", before, got)
	}
	if got := f.version(t, c, domain.MainBranchID); got != 0 {
		t.Errorf("c version = %d, want 0: the earlier entry must roll back", got)
	}
}

func (f fixture) duplicateStreamWritesNothing(t *testing.T) {
	before := len(f.log(t))
	d := uuid.New()
	err := f.store.AppendStreams(f.ctx, []repository.StreamAppend{
		{StreamID: d, StreamType: "Person", Events: []domain.Event{person(d)}, ExpectedVersion: -1, Scope: repository.MainScope},
		{StreamID: d, StreamType: "Person", Events: []domain.Event{updated(d)}, ExpectedVersion: 1, Scope: repository.MainScope},
	})
	if !errors.Is(err, repository.ErrDuplicateStreamAppend) {
		t.Fatalf("AppendStreams = %v, want ErrDuplicateStreamAppend", err)
	}
	if got := len(f.log(t)); got != before {
		t.Errorf("log grew from %d to %d events, want none", before, got)
	}
}

func (f fixture) branchEntrySeedsFromMain(t *testing.T) {
	a := f.seeded(t)
	if err := f.store.Append(f.ctx, a, "Person", []domain.Event{updated(a)}, 1, repository.MainScope); err != nil {
		t.Fatalf("append a: %v", err)
	}
	branch := domain.BranchID(uuid.New())
	scope := repository.AppendScope{BranchID: branch}
	e := uuid.New()
	err := f.store.AppendStreams(f.ctx, []repository.StreamAppend{
		{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 2, Scope: scope},
		{StreamID: e, StreamType: "Person", Events: []domain.Event{person(e)}, ExpectedVersion: -1, Scope: scope},
	})
	if err != nil {
		t.Fatalf("AppendStreams: %v", err)
	}
	if got := f.version(t, a, branch); got != 3 {
		t.Errorf("a branch version = %d, want 3 (seeded from main's 2)", got)
	}
	if got := f.version(t, a, domain.MainBranchID); got != 2 {
		t.Errorf("a main version = %d, want 2: a branch write never touches main", got)
	}
	if got := f.version(t, e, branch); got != 1 {
		t.Errorf("e branch version = %d, want 1", got)
	}
}

// branchEntrySeedsFromPreCallMain: main and a branch both expect version 1.
// The main entry writes first, but the branch entry still seeds from main's
// pre-call version.
func (f fixture) branchEntrySeedsFromPreCallMain(t *testing.T) {
	a := f.seeded(t)
	branch := domain.BranchID(uuid.New())
	err := f.store.AppendStreams(f.ctx, []repository.StreamAppend{
		{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 1, Scope: repository.MainScope},
		{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 1, Scope: repository.AppendScope{BranchID: branch}},
	})
	if err != nil {
		t.Fatalf("AppendStreams: %v", err)
	}
	if got := f.version(t, a, domain.MainBranchID); got != 2 {
		t.Errorf("a main version = %d, want 2", got)
	}
	if got := f.version(t, a, branch); got != 2 {
		t.Errorf("a branch version = %d, want 2 (seeded from main's pre-call 1)", got)
	}
}

func (f fixture) emptyBatchIsNoOp(t *testing.T) {
	before := len(f.log(t))
	if err := f.store.AppendStreams(f.ctx, nil); err != nil {
		t.Fatalf("AppendStreams(nil) = %v", err)
	}
	if got := len(f.log(t)); got != before {
		t.Errorf("log grew from %d to %d events, want none", before, got)
	}
}
