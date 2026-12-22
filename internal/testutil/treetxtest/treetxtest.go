// Package treetxtest is the shared contract suite of a SQL
// repository.TreeTransactor (ADR-018), so the SQLite and PostgreSQL ones
// cannot drift (DB-001): what a tree transaction commits and rolls back, and
// that the shared store suites pass on the stores bound to one.
package treetxtest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/testutil/eventstoretest"
	"github.com/cacack/my-family/internal/testutil/historicaleventtest"
	"github.com/cacack/my-family/internal/testutil/placetest"
	"github.com/cacack/my-family/internal/testutil/schematagtest"
)

// Stores are the stores of a new database as the server uses them, and the
// database's tree transactor.
type Stores struct {
	Events     repository.EventStore
	ReadModel  repository.ReadModelStore
	Transactor repository.TreeTransactor
}

// Open opens the stores of a new database.
type Open func(t *testing.T) Stores

// errRollBack ends a tree transaction, rolling it back.
var errRollBack = errors.New("roll back")

// Run is the tree transaction contract: a transaction commits every write
// when it succeeds and none when it fails or its context ends, a failed
// savepoint undoes its own writes and no other, and until the commit the
// server's stores read the tree as it was.
func Run(t *testing.T, open Open) {
	t.Helper()
	t.Run("a commit keeps every write", func(t *testing.T) {
		s := open(t)
		a := uuid.New()
		if err := s.Transactor.InTreeTransaction(context.Background(), func(tx repository.TreeTx) error {
			return writePerson(t, tx, a)
		}); err != nil {
			t.Fatal(err)
		}
		assertPersons(t, s, []uuid.UUID{a}, nil)
	})
	t.Run("an error rolls back every write", func(t *testing.T) {
		s := open(t)
		a := uuid.New()
		err := s.Transactor.InTreeTransaction(context.Background(), func(tx repository.TreeTx) error {
			if err := writePerson(t, tx, a); err != nil {
				return err
			}
			return errRollBack
		})
		if !errors.Is(err, errRollBack) {
			t.Fatalf("InTreeTransaction = %v, want %v", err, errRollBack)
		}
		assertPersons(t, s, nil, []uuid.UUID{a})
	})
	t.Run("an ended context rolls back every write", func(t *testing.T) {
		s := open(t)
		a := uuid.New()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		err := s.Transactor.InTreeTransaction(ctx, func(tx repository.TreeTx) error {
			if err := writePerson(t, tx, a); err != nil {
				return err
			}
			cancel()
			return ctx.Err()
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("InTreeTransaction = %v, want %v", err, context.Canceled)
		}
		assertPersons(t, s, nil, []uuid.UUID{a})
	})
	t.Run("a failed savepoint undoes its own writes and no other", func(t *testing.T) {
		s := open(t)
		a, b, c := uuid.New(), uuid.New(), uuid.New()
		ctx := context.Background()
		if err := s.Transactor.InTreeTransaction(ctx, func(tx repository.TreeTx) error {
			if err := tx.Savepoint(ctx, func() error { return writePerson(t, tx, a) }); err != nil {
				return err
			}
			err := tx.Savepoint(ctx, func() error {
				if err := writePerson(t, tx, b); err != nil {
					return err
				}
				// A statement that fails, which on PostgreSQL aborts the
				// transaction until the savepoint is rolled back.
				if _, err := tx.(repository.DBTX).ExecContext(ctx, "SELECT * FROM no_such_table"); err == nil {
					t.Error("a query of no table succeeded")
				}
				return errRollBack
			})
			if !errors.Is(err, errRollBack) {
				t.Errorf("Savepoint = %v, want %v", err, errRollBack)
			}
			return tx.Savepoint(ctx, func() error { return writePerson(t, tx, c) })
		}); err != nil {
			t.Fatal(err)
		}
		assertPersons(t, s, []uuid.UUID{a, c}, []uuid.UUID{b})
	})
	t.Run("the server reads the tree as it was until the commit", func(t *testing.T) {
		s := open(t)
		ctx := context.Background()
		a := uuid.New()
		if err := s.Transactor.InTreeTransaction(ctx, func(tx repository.TreeTx) error {
			if err := writePerson(t, tx, a); err != nil {
				return err
			}
			// The server's reads neither wait for the transaction nor see it.
			readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			events, err := s.Events.ReadAll(readCtx, 0, 10)
			if err != nil {
				t.Fatalf("ReadAll during the transaction: %v", err)
			}
			if len(events) != 0 {
				t.Errorf("ReadAll during the transaction = %d events, want 0", len(events))
			}
			if p, err := s.ReadModel.GetPerson(readCtx, domain.MainBranchID, a); err != nil || p != nil {
				t.Errorf("GetPerson during the transaction = %v, %v; want nothing", p, err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		assertPersons(t, s, []uuid.UUID{a}, nil)
	})
}

// RunSharedSuites runs the shared store suites against the stores bound to
// a tree transaction, where each store transaction is a savepoint. Each
// suite runs in a transaction of its own database, rolled back after it.
func RunSharedSuites(t *testing.T, open Open) {
	t.Helper()
	events := map[string]func(*testing.T, repository.EventStore){
		"AppendStreams":       eventstoretest.RunAppendStreams,
		"GlobalHistoryCursor": eventstoretest.RunGlobalHistoryCursor,
	}
	readModel := map[string]func(*testing.T, repository.ReadModelStore){
		"HistoricalEvents":         historicaleventtest.Run,
		"SchemaTags":               schematagtest.Run,
		"PlaceHierarchy":           placetest.RunHierarchy,
		"PlaceMatching":            placetest.RunMatching,
		"PlaceList":                placetest.RunPlaceList,
		"CoordinateOrigins":        placetest.RunCoordinateOrigins,
		"PlaceFacts":               placetest.RunPlaceFacts,
		"PlaceAliases":             placetest.RunPlaceAliases,
		"UnmappedPlaces":           placetest.RunUnmappedPlaces,
		"PlaceTree":                placetest.RunPlaceTree,
		"PlaceReadsAgree":          placetest.RunPlaceReadsAgree,
		"PlaceFormsAndExternalIDs": placetest.RunPlaceFormsAndExternalIDs,
		"PlaceSuggestions":         placetest.RunPlaceSuggestions,
	}
	inTx := func(t *testing.T, fn func(repository.TreeTx)) {
		t.Helper()
		err := open(t).Transactor.InTreeTransaction(context.Background(), func(tx repository.TreeTx) error {
			fn(tx)
			return errRollBack
		})
		if !errors.Is(err, errRollBack) {
			t.Fatalf("InTreeTransaction = %v, want the rollback", err)
		}
	}
	for name, run := range events {
		t.Run(name, func(t *testing.T) { inTx(t, func(tx repository.TreeTx) { run(t, tx.Events()) }) })
	}
	for name, run := range readModel {
		t.Run(name, func(t *testing.T) { inTx(t, func(tx repository.TreeTx) { run(t, tx.ReadModel()) }) })
	}
}

// writePerson stores the person id in tx as an import does: its event, then
// its read-model row.
func writePerson(t *testing.T, tx repository.TreeTx, id uuid.UUID) error {
	t.Helper()
	ctx := context.Background()
	person := &domain.Person{ID: id, GivenName: "Ada", Surname: id.String()[:8]}
	if err := tx.Events().Append(ctx, id, "person", []domain.Event{domain.NewPersonCreated(person)}, -1, repository.MainScope); err != nil {
		return err
	}
	return tx.ReadModel().SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID: id, GivenName: person.GivenName, Surname: person.Surname, Version: 1, UpdatedAt: time.Now(),
	})
}

// assertPersons checks that the server's stores hold the event and the row
// of each person of kept, and of none of gone.
func assertPersons(t *testing.T, s Stores, kept, gone []uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	events, err := s.Events.ReadAll(ctx, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != len(kept) {
		t.Errorf("event log holds %d events, want %d", len(events), len(kept))
	}
	streams := map[uuid.UUID]bool{}
	for _, e := range events {
		streams[e.StreamID] = true
	}
	for _, id := range kept {
		if p, err := s.ReadModel.GetPerson(ctx, domain.MainBranchID, id); err != nil || p == nil || !streams[id] {
			t.Errorf("person %s: row %v (%v), event %v; want both kept", id, p, err, streams[id])
		}
	}
	for _, id := range gone {
		if p, err := s.ReadModel.GetPerson(ctx, domain.MainBranchID, id); err != nil || p != nil || streams[id] {
			t.Errorf("person %s: row %v (%v), event %v; want neither", id, p, err, streams[id])
		}
	}
}
