// Package eventstoretest is the shared EventStore contract suite every
// repository.EventStore runs, so the memory, SQLite and PostgreSQL stores
// cannot drift (DB-001).
package eventstoretest

import (
	"context"
	"errors"
	"sync"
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
	t.Run("an entry without events only checks its stream", f.checkOnlyEntry)
	t.Run("a main event after the expected head fails the append", f.movedMainHeadWritesNothing)
	t.Run("a branch event leaves the expected head", f.branchEventKeepsMainHead)
}

// RunExpectedHeadRace checks that ExpectMainHead's check and write are one
// step across two connections to one database (#1613): of two appends planned
// from the same head, exactly one is stored.
func RunExpectedHeadRace(t *testing.T, a, b repository.EventStore) {
	t.Helper()
	ctx := context.Background()
	f := fixture{store: a, ctx: ctx}
	f.seeded(t)
	for round := range 20 {
		head := f.mainHead(t)
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, store := range []repository.EventStore{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				id := uuid.New()
				errs[i] = store.AppendStreams(ctx, []repository.StreamAppend{
					{StreamID: id, StreamType: "Person", Events: []domain.Event{person(id)}, ExpectedVersion: -1, Scope: repository.MainScope},
				}, repository.ExpectMainHead(head))
			}()
		}
		wg.Wait()
		stored, moved := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				stored++
			case errors.Is(err, repository.ErrMainMoved):
				moved++
			default:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if stored != 1 || moved != 1 {
			t.Fatalf("round %d: %d appends stored and %d refused, want one of each", round, stored, moved)
		}
	}
}

// RunCheckOnlyRace checks that a check-only entry's check and the other
// entries' writes are one step across two connections to one database
// (#2047): of two appends that each write the stream the other checks, exactly
// one is stored and the other conflicts.
func RunCheckOnlyRace(t *testing.T, a, b repository.EventStore) {
	t.Helper()
	ctx := context.Background()
	f := fixture{store: a, ctx: ctx}
	for round := range 20 {
		ids := [2]uuid.UUID{f.seeded(t), f.seeded(t)}
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, store := range []repository.EventStore{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				written, checked := ids[i], ids[1-i]
				errs[i] = store.AppendStreams(ctx, []repository.StreamAppend{
					{StreamID: written, StreamType: "Person", Events: []domain.Event{updated(written)}, ExpectedVersion: 1, Scope: repository.MainScope},
					{StreamID: checked, StreamType: "Person", ExpectedVersion: 1, Scope: repository.MainScope},
				})
			}()
		}
		wg.Wait()
		stored, refused := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				stored++
			case errors.Is(err, repository.ErrConcurrencyConflict):
				refused++
			default:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if stored != 1 || refused != 1 {
			t.Fatalf("round %d: %d appends stored and %d refused, want one of each", round, stored, refused)
		}
	}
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

// checkOnlyEntry: an entry without events lets the batch through when its
// stream is at the expected version, 0 for one with no events, and refuses all
// of it otherwise. It stores nothing itself.
func (f fixture) checkOnlyEntry(t *testing.T) {
	a, none := f.seeded(t), uuid.New()
	batch := func(checked uuid.UUID, version int64) (uuid.UUID, error) {
		id := uuid.New()
		return id, f.store.AppendStreams(f.ctx, []repository.StreamAppend{
			{StreamID: id, StreamType: "Person", Events: []domain.Event{person(id)}, ExpectedVersion: -1, Scope: repository.MainScope},
			{StreamID: checked, StreamType: "Person", ExpectedVersion: version, Scope: repository.MainScope},
		})
	}
	for _, tt := range []struct {
		name    string
		stream  uuid.UUID
		version int64
		wantErr error
	}{
		{"current", a, 1, nil},
		{"moved", a, 0, repository.ErrConcurrencyConflict},
		{"ahead", a, 2, repository.ErrConcurrencyConflict},
		{"no events", none, 0, nil},
		{"no events, some expected", none, 1, repository.ErrConcurrencyConflict},
	} {
		was, before := f.version(t, tt.stream, domain.MainBranchID), len(f.log(t))
		id, err := batch(tt.stream, tt.version)
		if !errors.Is(err, tt.wantErr) {
			t.Fatalf("%s: AppendStreams = %v, want %v", tt.name, err, tt.wantErr)
		}
		stored := 0
		if tt.wantErr == nil {
			stored = 1
		}
		if got := int(f.version(t, id, domain.MainBranchID)); got != stored {
			t.Errorf("%s: the written stream is at version %d, want %d", tt.name, got, stored)
		}
		if got := len(f.log(t)); got != before+stored {
			t.Errorf("%s: log grew by %d events, want %d", tt.name, got-before, stored)
		}
		if got := f.version(t, tt.stream, domain.MainBranchID); got != was {
			t.Errorf("%s: the checked stream moved from version %d to %d", tt.name, was, got)
		}
	}
}

// mainHead is where main stands.
func (f fixture) mainHead(t *testing.T) repository.MainHead {
	t.Helper()
	var head repository.MainHead
	for _, e := range f.log(t) {
		if e.BranchID.IsMain() {
			head.Position = e.Position
			head.Events++
		}
	}
	return head
}

// movedMainHeadWritesNothing: the append's own stream is as it expects, but an
// event on another stream has moved main since the plan.
func (f fixture) movedMainHeadWritesNothing(t *testing.T) {
	a := f.seeded(t)
	head := f.mainHead(t)
	f.seeded(t)
	before := len(f.log(t))
	entry := []repository.StreamAppend{
		{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 1, Scope: repository.MainScope},
	}
	if err := f.store.AppendStreams(f.ctx, entry, repository.ExpectMainHead(head)); !errors.Is(err, repository.ErrMainMoved) {
		t.Fatalf("AppendStreams = %v, want ErrMainMoved", err)
	}
	// An event below a position already read moves only the count.
	missed := f.mainHead(t)
	missed.Events--
	if err := f.store.AppendStreams(f.ctx, entry, repository.ExpectMainHead(missed)); !errors.Is(err, repository.ErrMainMoved) {
		t.Fatalf("AppendStreams with an event missed = %v, want ErrMainMoved", err)
	}
	if got := len(f.log(t)); got != before {
		t.Errorf("log grew from %d to %d events, want none from the refused appends", before, got)
	}
	if err := f.store.AppendStreams(f.ctx, entry, repository.ExpectMainHead(f.mainHead(t))); err != nil {
		t.Fatalf("AppendStreams at the current head: %v", err)
	}
	if got := f.version(t, a, domain.MainBranchID); got != 2 {
		t.Errorf("a version = %d, want 2", got)
	}
}

func (f fixture) branchEventKeepsMainHead(t *testing.T) {
	a := f.seeded(t)
	head := f.mainHead(t)
	b := uuid.New()
	if err := f.store.Append(f.ctx, b, "Person", []domain.Event{person(b)}, -1, repository.AppendScope{BranchID: domain.BranchID(uuid.New())}); err != nil {
		t.Fatalf("branch append: %v", err)
	}
	if err := f.store.AppendStreams(f.ctx, []repository.StreamAppend{
		{StreamID: a, StreamType: "Person", Events: []domain.Event{updated(a)}, ExpectedVersion: 1, Scope: repository.MainScope},
	}, repository.ExpectMainHead(head)); err != nil {
		t.Fatalf("AppendStreams: %v", err)
	}
}
