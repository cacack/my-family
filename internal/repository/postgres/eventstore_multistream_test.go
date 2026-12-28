package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	pgstore "github.com/cacack/my-family/internal/repository/postgres"
	"github.com/cacack/my-family/internal/testutil/eventstoretest"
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
	eventstoretest.RunAppendStreams(t, store)
}

// TestEventStore_ExpectedMainHeadRace and TestEventStore_CheckOnlyRace run two
// stores on one database, whose own locks do not see each other, as two
// processes would.
func TestEventStore_ExpectedMainHeadRace(t *testing.T) {
	a, b := openTwice(t)
	eventstoretest.RunExpectedHeadRace(t, a, b)
}

func TestEventStore_CheckOnlyRace(t *testing.T) {
	a, b := openTwice(t)
	eventstoretest.RunCheckOnlyRace(t, a, b)
}

// openTwice returns two stores on one new database.
func openTwice(t *testing.T) (a, b *pgstore.EventStore) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	db, cleanup := setupPostgres(t)
	t.Cleanup(cleanup)
	open := func() *pgstore.EventStore {
		store, err := pgstore.NewEventStore(db)
		if err != nil {
			t.Fatalf("create event store: %v", err)
		}
		return store
	}
	return open(), open()
}

// TestEventStore_ExpectedMainHeadSeesALateCommit: an append that took its
// position first but commits after the log was read lies below the head read,
// and still refuses the append planned without it (#1613).
func TestEventStore_ExpectedMainHeadSeesALateCommit(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	ctx := context.Background()
	db, cleanup := setupPostgres(t)
	defer cleanup()
	store, err := pgstore.NewEventStore(db)
	if err != nil {
		t.Fatalf("create event store: %v", err)
	}
	add := func(opts ...repository.AppendOption) error {
		person := domain.NewPerson("Ada", "Example")
		return store.AppendStreams(ctx, []repository.StreamAppend{{
			StreamID: person.ID, StreamType: "Person", Events: []domain.Event{domain.NewPersonCreated(person)},
			ExpectedVersion: -1, Scope: repository.MainScope,
		}}, opts...)
	}

	late, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = late.Rollback() }()
	id := uuid.New()
	if _, err := late.ExecContext(ctx, `INSERT INTO streams (id, type) VALUES ($1, 'Person')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := late.ExecContext(ctx, `INSERT INTO events (stream_id, stream_type, version, event_type, data, timestamp)
		VALUES ($1, 'Person', 1, 'PersonDeleted', '{}', NOW())`, id); err != nil {
		t.Fatal(err)
	}
	if err := add(); err != nil {
		t.Fatal(err)
	}
	read, err := store.ReadBranch(ctx, domain.MainBranchID, 0, 10)
	if err != nil || len(read) != 1 {
		t.Fatalf("read %d events, %v, want only the committed one", len(read), err)
	}
	head := repository.MainHead{Position: read[0].Position, Events: 1}
	if err := late.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := add(repository.ExpectMainHead(head)); !errors.Is(err, repository.ErrMainMoved) {
		t.Errorf("err = %v, want ErrMainMoved", err)
	}
}

// An entry without events checks its stream against an append another server
// has under way: it waits for that append's commit and is then refused (#2283).
func TestEventStore_CheckOnlyEntrySeesALateCommit(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	db, cleanup := setupPostgres(t)
	defer cleanup()
	ctx := context.Background()
	store, err := pgstore.NewEventStore(db)
	if err != nil {
		t.Fatal(err)
	}
	family := domain.NewFamilyCreated(domain.NewFamily())
	if err := store.Append(ctx, family.FamilyID, "Family", []domain.Event{family}, -1, repository.MainScope); err != nil {
		t.Fatal(err)
	}

	// The other server's append, stored but not committed.
	other, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback() }()
	if _, err := other.ExecContext(ctx, `
		INSERT INTO events (stream_id, stream_type, branch_id, version, event_type, data, timestamp)
		SELECT stream_id, stream_type, branch_id, 2, event_type, data, timestamp FROM events WHERE stream_id = $1
	`, family.FamilyID); err != nil {
		t.Fatal(err)
	}

	person := domain.NewPersonCreated(domain.NewPerson("John", "Doe"))
	done := make(chan error, 1)
	go func() {
		done <- store.AppendStreams(ctx, []repository.StreamAppend{
			{StreamID: person.PersonID, StreamType: "Person", Events: []domain.Event{person}, ExpectedVersion: -1, Scope: repository.MainScope},
			{StreamID: family.FamilyID, StreamType: "Family", ExpectedVersion: 1, Scope: repository.MainScope},
		})
	}()
	select {
	case err := <-done:
		t.Fatalf("the append did not wait for the other server's: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := other.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("append = %v, want ErrConcurrencyConflict", err)
	}
	if events, err := store.ReadStream(ctx, person.PersonID); err != nil || len(events) != 0 {
		t.Errorf("person's events = %d, %v; want none stored", len(events), err)
	}
}
