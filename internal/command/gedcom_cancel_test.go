package command_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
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

func (s *hookedEventStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	ids := make([]uuid.UUID, len(appends))
	types := make([]string, len(appends))
	for i, a := range appends {
		ids[i], types[i] = a.StreamID, a.StreamType
	}
	if err := s.before(ctx, ids, types); err != nil {
		return err
	}
	return s.EventStore.AppendStreams(ctx, appends, opts...)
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
	if !strings.Contains(logs.String(), "import cancelled while storing persons, after 0 repositories, 0 sources, 2 persons") {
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
	if !strings.Contains(err.Error(), "while storing the import record, after 0 repositories, 0 sources, 3 persons") {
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
	if result.NotKept != nil || result.NotKeptCounted {
		t.Errorf("NotKept = %v, NotKeptCounted = %v, want nil and false when the count was skipped", result.NotKept, result.NotKeptCounted)
	}
	if len(result.Warnings) == 0 || result.Warnings[0] != "The lines the import did not keep were not counted: the import was stopped first: context canceled" {
		t.Errorf("warnings = %q, want the skipped count explained first", result.Warnings)
	}
	warnings := strings.Join(result.Warnings, "\n")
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

	// The failure is reported as it happens, before the next record (#2123).
	failuresBefore := map[int64]command.ImportProgress{}
	result, err := command.NewHandler(store, readStore).ImportGedcom(context.Background(), command.ImportGedcomInput{
		Filename: "one-bad.ged",
		Reader:   strings.NewReader(gedcomOfPersons(5)),
		OnProgress: func(p command.ImportProgress) {
			if p.Phase == command.ImportStoring {
				failuresBefore[p.Done] = p
			}
		},
	})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if p := failuresBefore[1]; p.Failures != 0 || p.LastFailure != "" {
		t.Errorf("before the second person: %d failures, %q; want none", p.Failures, p.LastFailure)
	}
	if p := failuresBefore[2]; p.Failures != 1 || !strings.Contains(p.LastFailure, "Failed to import person @I2@") {
		t.Errorf("after the second person: %d failures, %q; want its failure", p.Failures, p.LastFailure)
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

// gedcomOfEveryRecordType holds two records of each type an import stores, so
// a cancel after any one append lands inside, or at the start of, a stage.
const gedcomOfEveryRecordType = `0 HEAD
1 GEDC
2 VERS 5.5.1
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
1 SUBM @U1@
0 @U1@ SUBM
1 NAME First Submitter
0 @U2@ SUBM
1 NAME Second Submitter
0 @R1@ REPO
1 NAME First Archive
0 @R2@ REPO
1 NAME Second Archive
0 @S1@ SOUR
1 TITL First Register
1 REPO @R1@
0 @S2@ SOUR
1 TITL Second Register
1 REPO @R2@
0 @N1@ NOTE First shared note
0 @N2@ NOTE Second shared note
0 @M1@ OBJE
1 FILE photo1.jpg
2 FORM jpg
1 TITL First Photo
0 @M2@ OBJE
1 FILE photo2.jpg
2 FORM jpg
1 TITL Second Photo
0 @I1@ INDI
1 NAME John /Smith/
1 SEX M
1 BIRT
2 DATE 1 JAN 1900
2 PLAC Boston, Massachusetts, USA
3 FORM City, State, Country
2 SOUR @S1@
3 PAGE p. 1
1 DEAT
2 DATE 1 JAN 1970
2 PLAC Miami, Florida, USA
1 OCCU Farmer
1 RELI Methodist
1 BAPL
2 DATE 1 JAN 1910
1 ENDL
2 DATE 1 JAN 1920
1 ASSO @I2@
2 RELA Friend
1 ASSO @I3@
2 RELA Godfather
1 NOTE @N1@
1 OBJE @M1@
1 SOUR @S2@
2 PAGE p. 2
1 FAMS @F1@
0 @I2@ INDI
1 NAME Mary /Jones/
1 SEX F
1 BIRT
2 DATE 1 JAN 1902
2 PLAC Salem, Massachusetts, USA
1 NOTE @N2@
1 OBJE @M2@
1 FAMS @F1@
0 @I3@ INDI
1 NAME Robert /Smith/
1 SEX M
1 FAMC @F1@
1 FAMS @F2@
0 @F1@ FAM
1 HUSB @I1@
1 WIFE @I2@
1 CHIL @I3@
1 MARR
2 DATE 1 JUN 1925
2 PLAC Boston, Massachusetts, USA
1 DIV
2 DATE 1 JUN 1935
1 SLGS
2 DATE 1 JAN 1930
0 @F2@ FAM
1 HUSB @I3@
1 SLGS
2 DATE 1 JAN 1950
0 TRLR
`

// stoppedStage matches the stage a cancelled import names in its error.
var stoppedStage = regexp.MustCompile(`while storing (.+?), after `)

// A cancel after any append stops the import at the next record it would
// store, at every stage: each stage checks the context before its records
// and before the import is recorded (#2119).
func TestImportGedcom_CancelledAtEachStage(t *testing.T) {
	stages := map[string]bool{}
	for cancelAt := 1; ; cancelAt++ {
		if cancelAt > 500 {
			t.Fatal("import still cancelled after 500 appends")
		}
		ctx, cancel := context.WithCancel(context.Background())
		var inFlight []uuid.UUID
		var strays []string
		appends := 0
		store := &hookedEventStore{EventStore: memory.NewEventStore()}
		store.before = func(_ context.Context, ids []uuid.UUID, types []string) error {
			appends++
			switch {
			case appends == cancelAt:
				inFlight = ids
				cancel() // this append still lands; only the record in flight may follow
			case appends > cancelAt:
				for i, id := range ids {
					if !containsID(inFlight, id) {
						strays = append(strays, types[i])
					}
				}
			}
			return nil
		}
		result, err := command.NewHandler(store, memory.NewReadModelStore()).ImportGedcom(ctx, command.ImportGedcomInput{
			Filename: "every-type.ged",
			Reader:   strings.NewReader(gedcomOfEveryRecordType),
		})
		cancel()
		if len(strays) > 0 {
			t.Fatalf("cancel at append %d: wrote %v streams after the cancel, besides the record in flight", cancelAt, strays)
		}
		if err == nil {
			if appends != cancelAt {
				t.Fatalf("cancel at append %d of %d did not stop the import", cancelAt, appends)
			}
			break // the cancel landed on the import record itself
		}
		if result != nil || !errors.Is(err, command.ErrImportCancelled) {
			t.Fatalf("cancel at append %d: result = %v, err = %v, want ErrImportCancelled", cancelAt, result, err)
		}
		m := stoppedStage.FindStringSubmatch(err.Error())
		if m == nil {
			t.Fatalf("cancel at append %d: err %q names no stage", cancelAt, err)
		}
		stages[m[1]] = true
	}
	for _, want := range []string{
		"repositories", "sources", "persons", "families", "citations", "events", "attributes",
		"places", "notes", "submitters", "associations", "LDS ordinances", "media", "the import record",
	} {
		if !stages[want] {
			t.Errorf("no cancel stopped the import while storing %s; stopped at %v", want, stages)
		}
	}
}

// failingXrefsStore refuses to list sources once the context is done, as a
// database does.
type failingXrefsStore struct {
	repository.ReadModelStore
}

func (s failingXrefsStore) ListSources(ctx context.Context, opts repository.ListOptions) ([]repository.SourceReadModel, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	return s.ReadModelStore.ListSources(ctx, opts)
}

// An import cancelled before it reads the tree's stored xrefs fails as
// cancelled, not as a failed read.
func TestImportGedcom_CancelledBeforeReadingXrefs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := command.NewHandler(memory.NewEventStore(), failingXrefsStore{memory.NewReadModelStore()}).ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "late.ged",
		Reader:   strings.NewReader(gedcomOfPersons(2)),
	})
	if !errors.Is(err, command.ErrImportCancelled) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want ErrImportCancelled wrapping context.Canceled", err)
	}
	if strings.Contains(err.Error(), "failed to read existing GEDCOM xrefs") {
		t.Errorf("err = %q, want a cancel, not a failed read", err)
	}
}
