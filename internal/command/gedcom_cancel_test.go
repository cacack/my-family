package command_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// gedcomOfPersons is a GEDCOM file of n persons, @I1@ to @In@, and one family
// of the first two.
func gedcomOfPersons(n int) string {
	var b strings.Builder
	b.WriteString("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "0 @I%d@ INDI\n1 NAME Person%d /Test/\n", i, i)
	}
	b.WriteString("0 @F1@ FAM\n1 HUSB @I1@\n1 WIFE @I2@\n0 TRLR\n")
	return b.String()
}

// hookedEventStore is an event store whose appends a test can watch and
// fail: before runs ahead of each append, with the streams it writes, and
// a non-nil error from it refuses the append, as a database would.
type hookedEventStore struct {
	repository.EventStore
	before func(ctx context.Context, streams []uuid.UUID, streamTypes []string) error
}

func (s *hookedEventStore) Append(ctx context.Context, streamID uuid.UUID, streamType string, events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	if err := s.before(ctx, []uuid.UUID{streamID}, []string{streamType}); err != nil {
		return err
	}
	return s.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

func (s *hookedEventStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend) error {
	ids := make([]uuid.UUID, len(appends))
	types := make([]string, len(appends))
	for i, a := range appends {
		ids[i], types[i] = a.StreamID, a.StreamType
	}
	if err := s.before(ctx, ids, types); err != nil {
		return err
	}
	return s.EventStore.AppendStreams(ctx, appends)
}

// After its context is cancelled, an import attempts no further record: the
// only stream written afterwards is the record in flight when it stopped,
// and the import itself is not recorded (#2119). It logs one line, with how
// far it got, not one per record it did not store.
func TestImportGedcom_CancelledPartway_StopsAndFails(t *testing.T) {
	const cancelAtPerson = 3

	var logs bytes.Buffer
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		mu            sync.Mutex
		personsBegun  []uuid.UUID
		afterCancel   = map[uuid.UUID]bool{}
		importStreams int
	)
	store := &hookedEventStore{EventStore: memory.NewEventStore()}
	store.before = func(ctx context.Context, streams []uuid.UUID, types []string) error {
		mu.Lock()
		defer mu.Unlock()
		if err := ctx.Err(); err != nil {
			for _, id := range streams {
				afterCancel[id] = true
			}
			return err
		}
		for i, id := range streams {
			switch types[i] {
			case "import":
				importStreams++
			case "person":
				if !containsID(personsBegun, id) {
					personsBegun = append(personsBegun, id)
					if len(personsBegun) == cancelAtPerson {
						cancel()
					}
				}
			}
		}
		return nil
	}
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(store, readStore)

	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "big.ged",
		Reader:   strings.NewReader(gedcomOfPersons(20)),
	})

	if result != nil {
		t.Errorf("result = %+v, want nil for a cancelled import", result)
	}
	if !errors.Is(err, command.ErrImportCancelled) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want ErrImportCancelled wrapping context.Canceled", err)
	}
	if !strings.Contains(err.Error(), "while storing persons") {
		t.Errorf("err = %q, want it to name the records it was storing", err)
	}
	if len(personsBegun) != cancelAtPerson {
		t.Fatalf("%d persons begun, want %d", len(personsBegun), cancelAtPerson)
	}
	inFlight := personsBegun[cancelAtPerson-1]
	for id := range afterCancel {
		if id != inFlight {
			t.Errorf("stream %s written after the cancel; only the person in flight (%s) may be", id, inFlight)
		}
	}
	if importStreams != 0 {
		t.Errorf("import recorded %d times, want 0 for a cancelled import", importStreams)
	}
	persons, _, err := readStore.ListPersons(context.Background(), repository.ListOptions{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(persons) > cancelAtPerson {
		t.Errorf("%d persons stored, want at most %d", len(persons), cancelAtPerson)
	}
	if n := strings.Count(logs.String(), "\n"); n != 1 {
		t.Errorf("logged %d lines, want 1:\n%s", n, logs.String())
	}
	if !strings.Contains(logs.String(), "import cancelled while storing persons, after storing 0 repositories, 0 sources, 2 persons") {
		t.Errorf("log %q does not say how far the import got", logs.String())
	}
}

// A cancel that lands while the import record is being written leaves the
// run unrecorded, so the import fails rather than reporting success (#2119).
func TestImportGedcom_CancelledWhileRecording_Fails(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &hookedEventStore{EventStore: memory.NewEventStore()}
	store.before = func(_ context.Context, _ []uuid.UUID, types []string) error {
		if types[0] == "import" {
			cancel()
			return context.Canceled
		}
		return nil
	}
	handler := command.NewHandler(store, memory.NewReadModelStore())

	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "small.ged",
		Reader:   strings.NewReader(gedcomOfPersons(3)),
	})

	if result != nil {
		t.Errorf("result = %+v, want nil for an import left unrecorded", result)
	}
	if !errors.Is(err, command.ErrImportCancelled) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want ErrImportCancelled wrapping context.Canceled", err)
	}
	if !strings.Contains(err.Error(), "while storing the import record, after storing 0 repositories, 0 sources, 3 persons") {
		t.Errorf("err = %q, want it to name the import record and count what was stored", err)
	}
}

// A cancel after the import is recorded leaves it a success; only the count
// of what it did not keep is skipped, with a warning that does not claim the
// import was cancelled.
func TestImportGedcom_CancelledAfterRecording_Succeeds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &hookedEventStore{EventStore: memory.NewEventStore()}
	store.before = func(_ context.Context, _ []uuid.UUID, types []string) error {
		if types[0] == "import" {
			cancel() // the memory store still appends
		}
		return nil
	}
	handler := command.NewHandler(store, memory.NewReadModelStore())

	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "small.ged",
		Reader:   strings.NewReader(gedcomOfPersons(3)),
	})

	if err != nil {
		t.Fatalf("err = %v, want success for a recorded import", err)
	}
	if result.PersonsImported != 3 {
		t.Errorf("PersonsImported = %d, want 3", result.PersonsImported)
	}
	if result.NotKept != nil {
		t.Errorf("NotKept = %v, want nil when the count was skipped", result.NotKept)
	}
	warnings := strings.Join(result.Warnings, "\n")
	if !strings.Contains(warnings, "Could not count the structures the import did not keep: the request ended before they were counted: context canceled") {
		t.Errorf("warnings = %q, want the skipped count explained", warnings)
	}
	if strings.Contains(warnings, "import cancelled") {
		t.Errorf("warnings = %q, must not say a recorded import was cancelled", warnings)
	}
}

func containsID(ids []uuid.UUID, id uuid.UUID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// A record that fails for its own reasons is reported in errors, and the
// import goes on past it.
func TestImportGedcom_BadRecordAmongGood_Continues(t *testing.T) {
	var failed uuid.UUID
	seen := map[uuid.UUID]bool{}
	store := &hookedEventStore{EventStore: memory.NewEventStore()}
	store.before = func(_ context.Context, streams []uuid.UUID, types []string) error {
		if types[0] != "person" {
			return nil
		}
		if !seen[streams[0]] {
			seen[streams[0]] = true
			if len(seen) == 2 {
				failed = streams[0]
			}
		}
		if streams[0] == failed {
			return errors.New("disk on fire")
		}
		return nil
	}
	readStore := memory.NewReadModelStore()

	result, err := command.NewHandler(store, readStore).ImportGedcom(context.Background(), command.ImportGedcomInput{
		Filename: "one-bad.ged",
		Reader:   strings.NewReader(gedcomOfPersons(5)),
	})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if result.PersonsImported != 4 {
		t.Errorf("PersonsImported = %d, want 4", result.PersonsImported)
	}
	if len(result.Errors) != 1 || !strings.Contains(result.Errors[0], "Failed to import person @I2@") {
		t.Errorf("Errors = %q, want one error for @I2@", result.Errors)
	}
}

// cancellingReader cancels the import's context partway through the file,
// and then fails the read, as a dropped upload does.
type cancellingReader struct {
	cancel context.CancelFunc
}

func (c *cancellingReader) Read(p []byte) (int, error) {
	c.cancel()
	return 0, io.ErrUnexpectedEOF
}

// An import cancelled while the file is read fails as cancelled, not as a bad
// file, and logs one line saying so.
func TestImportGedcom_CancelledWhileReading(t *testing.T) {
	var logs bytes.Buffer
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	readStore := memory.NewReadModelStore()
	_, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "dropped.ged",
		Reader:   &cancellingReader{cancel: cancel},
	})
	if !errors.Is(err, command.ErrImportCancelled) {
		t.Fatalf("err = %v, want ErrImportCancelled", err)
	}
	if n := strings.Count(logs.String(), "GEDCOM import stopped"); n != 1 {
		t.Errorf("logged %d stop lines, want 1:\n%s", n, logs.String())
	}
}
