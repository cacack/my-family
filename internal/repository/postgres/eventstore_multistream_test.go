package postgres_test

import (
	"context"
	"errors"
	"testing"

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

// TestEventStore_ExpectedMainHeadRace runs two stores on one database, whose
// own locks do not see each other, as two processes would.
func TestEventStore_ExpectedMainHeadRace(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	db, cleanup := setupPostgres(t)
	defer cleanup()
	open := func() *pgstore.EventStore {
		store, err := pgstore.NewEventStore(db)
		if err != nil {
			t.Fatalf("create event store: %v", err)
		}
		return store
	}
	eventstoretest.RunExpectedHeadRace(t, open(), open())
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
