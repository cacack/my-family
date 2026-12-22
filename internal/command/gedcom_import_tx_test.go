package command

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/repository/postgres"
	"github.com/cacack/my-family/internal/repository/sqlite"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// sqliteImportHandler is a handler on a new SQLite database on disk, whose
// imports store in one transaction as the server's do (ADR-018).
func sqliteImportHandler(tb testing.TB) *Handler {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "import.db")
	db, err := sqlite.OpenDB(path)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { db.Close() })
	readStore, err := sqlite.NewReadModelStore(db)
	if err != nil {
		tb.Fatal(err)
	}
	eventStore, err := sqlite.NewEventStore(db)
	if err != nil {
		tb.Fatal(err)
	}
	return NewHandler(eventStore, readStore).WithTreeTransactor(sqlite.NewTreeTransactor(path, readStore))
}

// postgresImportHandler is sqliteImportHandler on a new PostgreSQL database.
// It skips without a PostgreSQL server.
func postgresImportHandler(tb testing.TB) *Handler {
	tb.Helper()
	db, err := postgres.OpenDB(pgtest.NewDatabase(tb))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { db.Close() })
	readStore, err := postgres.NewReadModelStore(db)
	if err != nil {
		tb.Fatal(err)
	}
	eventStore, err := postgres.NewEventStore(db)
	if err != nil {
		tb.Fatal(err)
	}
	return NewHandler(eventStore, readStore).WithTreeTransactor(postgres.NewTreeTransactor(db, readStore))
}

// sqlImportHandlers are the SQL backends an import is tested on.
var sqlImportHandlers = []struct {
	name string
	open func(testing.TB) *Handler
}{
	{"sqlite", sqliteImportHandler},
	{"postgres", postgresImportHandler},
}

// treeCounts is what a tree holds: its events, persons and families, and the
// persons' names.
type treeCounts struct {
	events, persons, families int
	names                     []string
}

// storedTree counts what h's stores hold.
func storedTree(t *testing.T, h *Handler) treeCounts {
	t.Helper()
	ctx := context.Background()
	events, err := h.eventStore.ReadAll(ctx, 0, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	persons, err := repository.ListAll(ctx, 1000, h.readStore.ListPersons)
	if err != nil {
		t.Fatal(err)
	}
	_, families, err := h.readStore.ListFamilies(ctx, repository.ListOptions{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	got := treeCounts{events: len(events), persons: len(persons), families: families}
	for _, p := range persons {
		got.names = append(got.names, p.FullName)
	}
	slices.Sort(got.names)
	return got
}

// TestImportGedcom_StoppedLeavesTreeUnchanged checks that an import stopped
// while it stores records, by its Stop or its context, leaves the event log
// and the read model as they were (ADR-018, #2192).
func TestImportGedcom_StoppedLeavesTreeUnchanged(t *testing.T) {
	if testing.Short() {
		t.Skip("imports on SQLite and PostgreSQL")
	}
	first, second := syntheticGedcom(30), syntheticGedcom(300)
	for _, backend := range sqlImportHandlers {
		for _, stopBy := range []string{"Stop", "context"} {
			t.Run(backend.name+"/"+stopBy, func(t *testing.T) {
				h := backend.open(t)
				ctx := context.Background()
				if _, err := h.ImportGedcom(ctx, ImportGedcomInput{Filename: "first.ged", Reader: bytes.NewReader(first)}); err != nil {
					t.Fatal(err)
				}
				before := storedTree(t, h)
				if before.persons != 30 || before.families != 10 {
					t.Fatalf("first import stored %d persons and %d families, want 30 and 10", before.persons, before.families)
				}

				ctx, cancel := context.WithCancel(ctx)
				defer cancel()
				stop := make(chan struct{})
				var stored int64
				_, err := h.ImportGedcom(ctx, ImportGedcomInput{
					Filename: "second.ged", Reader: bytes.NewReader(second), Stop: stop,
					OnProgress: func(p ImportProgress) {
						// Halfway through the persons, well into the store step.
						if p.Phase != ImportStoring || p.Done != 200 {
							return
						}
						stored = p.Done
						if stopBy == "Stop" {
							close(stop)
						} else {
							cancel()
						}
					},
				})
				if !errors.Is(err, ErrImportCancelled) {
					t.Fatalf("err = %v, want ErrImportCancelled", err)
				}
				if stored == 0 {
					t.Fatal("the import was not stopped while it stored records")
				}
				if after := storedTree(t, h); !sameTree(after, before) {
					t.Errorf("after the stopped import: %+v; want the tree as before: %+v", after, before)
				}
			})
		}
	}
}

func sameTree(a, b treeCounts) bool {
	return a.events == b.events && a.persons == b.persons && a.families == b.families && slices.Equal(a.names, b.names)
}

// errInjected is the failure failingTransactor injects.
var errInjected = errors.New("injected failure")

// failingTransactor is a TreeTransactor whose read model fails to save the
// persons of one surname, after the person's event is appended.
type failingTransactor struct {
	repository.TreeTransactor
	surname string
}

func (f failingTransactor) InTreeTransaction(ctx context.Context, fn func(repository.TreeTx) error) error {
	return f.TreeTransactor.InTreeTransaction(ctx, func(tx repository.TreeTx) error {
		return fn(failingTx{TreeTx: tx, surname: f.surname})
	})
}

type failingTx struct {
	repository.TreeTx
	surname string
}

func (f failingTx) ReadModel() repository.ReadModelStore {
	return failingReadModel{ReadModelStore: f.TreeTx.ReadModel(), surname: f.surname}
}

type failingReadModel struct {
	repository.ReadModelStore
	surname string
}

func (f failingReadModel) SavePerson(ctx context.Context, branchID domain.BranchID, person *repository.PersonReadModel) error {
	if person.Surname == f.surname {
		return errInjected
	}
	return f.ReadModelStore.SavePerson(ctx, branchID, person)
}

// TestImportGedcom_FailedRecordLeavesNothing checks that a record that fails
// in the middle of an import is reported, that nothing of it is in the event
// log or the read model, and that the records before and after it are stored
// (ADR-018, #2192). The failure comes after the record's event is appended.
func TestImportGedcom_FailedRecordLeavesNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("imports on SQLite and PostgreSQL")
	}
	file := []byte(`0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @I1@ INDI
1 NAME Ann /Before/
0 @I2@ INDI
1 NAME Bob /Fails/
0 @I3@ INDI
1 NAME Cal /After/
0 @F1@ FAM
1 HUSB @I1@
1 WIFE @I3@
0 TRLR
`)
	for _, backend := range sqlImportHandlers {
		t.Run(backend.name, func(t *testing.T) {
			h := backend.open(t)
			failing := h.WithTreeTransactor(failingTransactor{TreeTransactor: h.transactor, surname: "Fails"})
			ctx := context.Background()
			result, err := failing.ImportGedcom(ctx, ImportGedcomInput{Filename: "fails.ged", Reader: bytes.NewReader(file)})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Errors) != 1 || !strings.Contains(result.Errors[0], "@I2@") || !strings.Contains(result.Errors[0], errInjected.Error()) {
				t.Errorf("errors = %q, want the one of @I2@", result.Errors)
			}
			if result.PersonsImported != 2 || result.FamiliesImported != 1 {
				t.Errorf("imported %d persons and %d families, want 2 and 1", result.PersonsImported, result.FamiliesImported)
			}

			got := storedTree(t, h)
			if want := []string{"Ann Before", "Cal After"}; !slices.Equal(got.names, want) || got.families != 1 {
				t.Errorf("stored persons %q and %d families, want %q and 1", got.names, got.families, want)
			}
			events, err := h.eventStore.ReadAll(ctx, 0, 1000)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range events {
				// The import's own record names the failure in its errors.
				if e.EventType != "GedcomImported" && strings.Contains(string(e.Data), "Fails") {
					t.Errorf("event log holds %s of the failed record: %s", e.EventType, e.Data)
				}
			}
			if failures, err := h.readStore.ListProjectionFailures(ctx, 10); err != nil || len(failures) != 0 {
				t.Errorf("projection failures = %v, %v; want none: the failed record left no marker", failures, err)
			}
		})
	}
}

// recordFailingTransactor is a TreeTransactor whose event store fails to
// append the import's own record (the "import" stream).
type recordFailingTransactor struct{ repository.TreeTransactor }

func (r recordFailingTransactor) InTreeTransaction(ctx context.Context, fn func(repository.TreeTx) error) error {
	return r.TreeTransactor.InTreeTransaction(ctx, func(tx repository.TreeTx) error {
		return fn(recordFailingTx{tx})
	})
}

type recordFailingTx struct{ repository.TreeTx }

func (r recordFailingTx) Events() repository.EventStore {
	return recordFailingEvents{r.TreeTx.Events()}
}

type recordFailingEvents struct{ repository.EventStore }

func (r recordFailingEvents) Append(ctx context.Context, streamID uuid.UUID, streamType string, events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	if streamType == "import" {
		return errInjected
	}
	return r.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

// TestImportGedcom_RecordFailureLeavesNothing: an import that cannot store
// its own record fails with ErrImportNotStored and leaves the tree as it was,
// so an import commits only with its record (#2197).
func TestImportGedcom_RecordFailureLeavesNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("imports on SQLite and PostgreSQL")
	}
	for _, backend := range sqlImportHandlers {
		t.Run(backend.name, func(t *testing.T) {
			h := backend.open(t)
			ctx := context.Background()
			before := storedTree(t, h)
			failing := h.WithTreeTransactor(recordFailingTransactor{h.transactor})
			_, err := failing.ImportGedcom(ctx, ImportGedcomInput{Filename: "a.ged", Reader: bytes.NewReader(syntheticGedcom(30))})
			if !errors.Is(err, ErrImportNotStored) || !errors.Is(err, errInjected) {
				t.Fatalf("err = %v, want ErrImportNotStored wrapping the record's failure", err)
			}
			if after := storedTree(t, h); !sameTree(after, before) {
				t.Errorf("after the failed import: %+v; want the tree as before: %+v", after, before)
			}
		})
	}
}

// commitFailingTransactor runs a transaction's work, then fails to commit it.
type commitFailingTransactor struct{ repository.TreeTransactor }

var errCommit = errors.New("commit failed")

func (c commitFailingTransactor) InTreeTransaction(ctx context.Context, fn func(repository.TreeTx) error) error {
	if err := c.TreeTransactor.InTreeTransaction(ctx, fn); err != nil {
		return err
	}
	return errCommit
}

// TestImportGedcom_TransactionFailureIsNotStored: an import whose
// transaction cannot commit fails with ErrImportNotStored, the database's
// failure, not the file's.
func TestImportGedcom_TransactionFailureIsNotStored(t *testing.T) {
	events, read := memory.NewEventStore(), memory.NewReadModelStore()
	h := NewHandler(events, read).WithTreeTransactor(commitFailingTransactor{memory.NewTreeTransactor(events, read)})
	_, err := h.ImportGedcom(context.Background(), ImportGedcomInput{Filename: "a.ged", Reader: bytes.NewReader(syntheticGedcom(3))})
	if !errors.Is(err, ErrImportNotStored) || !errors.Is(err, errCommit) || errors.Is(err, ErrImportCancelled) {
		t.Errorf("err = %v, want ErrImportNotStored wrapping the commit's failure", err)
	}
}

// TestImportGedcom_CountsEveryCitation: the import saves each source once,
// with every citation of the file counted (ADR-018).
func TestImportGedcom_CountsEveryCitation(t *testing.T) {
	if testing.Short() {
		t.Skip("imports on SQLite and PostgreSQL")
	}
	for _, backend := range sqlImportHandlers {
		t.Run(backend.name, func(t *testing.T) {
			h := backend.open(t)
			ctx := context.Background()
			for range 2 {
				if _, err := h.ImportGedcom(ctx, ImportGedcomInput{Filename: "a.ged", Reader: bytes.NewReader(syntheticGedcom(30))}); err != nil {
					t.Fatal(err)
				}
			}
			sources, _, err := h.readStore.ListSources(ctx, repository.ListOptions{Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			if len(sources) != 2 || sources[0].CitationCount != 30 || sources[1].CitationCount != 30 {
				t.Errorf("sources = %+v, want two, each cited 30 times", sources)
			}
		})
	}
}
