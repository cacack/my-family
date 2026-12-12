package sqlite_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/sqlite"
)

func setupTestDB(t *testing.T) (*sqlite.EventStore, func()) {
	t.Helper()

	tmpFile, err := os.CreateTemp("", "myfamily-test-*.db")
	if err != nil {
		t.Fatalf("create temp file: %v", err)
	}
	tmpFile.Close()

	db, err := sqlite.OpenDB(tmpFile.Name())
	if err != nil {
		os.Remove(tmpFile.Name())
		t.Fatalf("open database: %v", err)
	}

	store, err := sqlite.NewEventStore(db)
	if err != nil {
		db.Close()
		os.Remove(tmpFile.Name())
		t.Fatalf("create event store: %v", err)
	}

	return store, func() {
		store.Close()
		os.Remove(tmpFile.Name())
	}
}

func TestEventStore_AppendAndRead(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	streamID := uuid.New()

	// Append first event
	event1 := domain.PersonCreated{
		BaseEvent: domain.BaseEvent{
			ID:        uuid.New(),
			Timestamp: time.Now(),
		},
		PersonID:  streamID,
		GivenName: "John",
		Surname:   "Doe",
	}

	err := store.Append(ctx, streamID, "Person", []domain.Event{event1}, -1, repository.MainScope)
	if err != nil {
		t.Fatalf("append first event: %v", err)
	}

	// Read stream
	events, err := store.ReadStream(ctx, streamID)
	if err != nil {
		t.Fatalf("read stream: %v", err)
	}

	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}

	if events[0].EventType != "PersonCreated" {
		t.Errorf("expected PersonCreated, got %s", events[0].EventType)
	}
	if events[0].Version != 1 {
		t.Errorf("expected version 1, got %d", events[0].Version)
	}

	// Append second event
	event2 := domain.PersonUpdated{
		BaseEvent: domain.BaseEvent{
			ID:        uuid.New(),
			Timestamp: time.Now(),
		},
		PersonID: streamID,
		Changes:  map[string]any{"given_name": "Jane"},
	}

	err = store.Append(ctx, streamID, "Person", []domain.Event{event2}, 1, repository.MainScope)
	if err != nil {
		t.Fatalf("append second event: %v", err)
	}

	// Read stream again
	events, err = store.ReadStream(ctx, streamID)
	if err != nil {
		t.Fatalf("read stream: %v", err)
	}

	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}

	if events[1].EventType != "PersonUpdated" {
		t.Errorf("expected PersonUpdated, got %s", events[1].EventType)
	}
	if events[1].Version != 2 {
		t.Errorf("expected version 2, got %d", events[1].Version)
	}
}

func TestEventStore_ConcurrencyConflict(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	streamID := uuid.New()

	// Append first event
	event1 := domain.PersonCreated{
		BaseEvent: domain.BaseEvent{
			ID:        uuid.New(),
			Timestamp: time.Now(),
		},
		PersonID:  streamID,
		GivenName: "John",
		Surname:   "Doe",
	}

	err := store.Append(ctx, streamID, "Person", []domain.Event{event1}, -1, repository.MainScope)
	if err != nil {
		t.Fatalf("append first event: %v", err)
	}

	// Try to append with wrong version
	event2 := domain.PersonUpdated{
		BaseEvent: domain.BaseEvent{
			ID:        uuid.New(),
			Timestamp: time.Now(),
		},
		PersonID: streamID,
		Changes:  map[string]any{"given_name": "Jane"},
	}

	err = store.Append(ctx, streamID, "Person", []domain.Event{event2}, 0, repository.MainScope)
	if err != repository.ErrConcurrencyConflict {
		t.Errorf("expected ErrConcurrencyConflict, got %v", err)
	}
}

func TestEventStore_ReadAll(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()

	// Create multiple streams with events
	for i := 0; i < 3; i++ {
		streamID := uuid.New()
		event := domain.PersonCreated{
			BaseEvent: domain.BaseEvent{
				ID:        uuid.New(),
				Timestamp: time.Now(),
			},
			PersonID:  streamID,
			GivenName: "Person",
			Surname:   "Test",
		}
		err := store.Append(ctx, streamID, "Person", []domain.Event{event}, -1, repository.MainScope)
		if err != nil {
			t.Fatalf("append event %d: %v", i, err)
		}
	}

	// Read all events
	events, err := store.ReadAll(ctx, 0, 10)
	if err != nil {
		t.Fatalf("read all: %v", err)
	}

	if len(events) != 3 {
		t.Errorf("expected 3 events, got %d", len(events))
	}

	// Verify positions are sequential
	for i, e := range events {
		expectedPosition := int64(i + 1)
		if e.Position != expectedPosition {
			t.Errorf("event %d: expected position %d, got %d", i, expectedPosition, e.Position)
		}
	}
}

func TestEventStore_GetStreamVersion(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	streamID := uuid.New()

	// Non-existent stream should return 0
	version, err := store.GetStreamVersion(ctx, streamID, domain.MainBranchID)
	if err != nil {
		t.Fatalf("get version: %v", err)
	}
	if version != 0 {
		t.Errorf("expected version 0 for non-existent stream, got %d", version)
	}

	// Append events
	event := domain.PersonCreated{
		BaseEvent: domain.BaseEvent{
			ID:        uuid.New(),
			Timestamp: time.Now(),
		},
		PersonID:  streamID,
		GivenName: "John",
		Surname:   "Doe",
	}
	err = store.Append(ctx, streamID, "Person", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		t.Fatalf("append: %v", err)
	}

	// Version should now be 1
	version, err = store.GetStreamVersion(ctx, streamID, domain.MainBranchID)
	if err != nil {
		t.Fatalf("get version: %v", err)
	}
	if version != 1 {
		t.Errorf("expected version 1, got %d", version)
	}
}

func TestEventStore_DecodeEvents(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	streamID := uuid.New()

	// Create a person with all fields
	birthDate := domain.ParseGenDate("1 JAN 1850")
	event := domain.PersonCreated{
		BaseEvent: domain.BaseEvent{
			ID:        uuid.New(),
			Timestamp: time.Now(),
		},
		PersonID:   streamID,
		GivenName:  "John",
		Surname:    "Doe",
		Gender:     domain.GenderMale,
		BirthDate:  &birthDate,
		BirthPlace: "Springfield, IL, USA",
	}

	err := store.Append(ctx, streamID, "Person", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		t.Fatalf("append: %v", err)
	}

	// Read and decode
	events, err := store.ReadStream(ctx, streamID)
	if err != nil {
		t.Fatalf("read stream: %v", err)
	}

	decoded, err := events[0].DecodeEvent()
	if err != nil {
		t.Fatalf("decode event: %v", err)
	}

	personCreated, ok := decoded.(domain.PersonCreated)
	if !ok {
		t.Fatalf("expected PersonCreated, got %T", decoded)
	}

	if personCreated.GivenName != "John" {
		t.Errorf("expected GivenName John, got %s", personCreated.GivenName)
	}
	if personCreated.Surname != "Doe" {
		t.Errorf("expected Surname Doe, got %s", personCreated.Surname)
	}
	if personCreated.Gender != domain.GenderMale {
		t.Errorf("expected Gender male, got %s", personCreated.Gender)
	}
	if personCreated.BirthPlace != "Springfield, IL, USA" {
		t.Errorf("expected BirthPlace Springfield, IL, USA, got %s", personCreated.BirthPlace)
	}
}

func TestEventStore_MultipleEventsInBatch(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	streamID := uuid.New()

	// Append multiple events in one call
	events := []domain.Event{
		domain.PersonCreated{
			BaseEvent: domain.BaseEvent{ID: uuid.New(), Timestamp: time.Now()},
			PersonID:  streamID,
			GivenName: "John",
			Surname:   "Doe",
		},
		domain.PersonUpdated{
			BaseEvent: domain.BaseEvent{ID: uuid.New(), Timestamp: time.Now()},
			PersonID:  streamID,
			Changes:   map[string]any{"notes": "First update"},
		},
		domain.PersonUpdated{
			BaseEvent: domain.BaseEvent{ID: uuid.New(), Timestamp: time.Now()},
			PersonID:  streamID,
			Changes:   map[string]any{"notes": "Second update"},
		},
	}

	err := store.Append(ctx, streamID, "Person", events, -1, repository.MainScope)
	if err != nil {
		t.Fatalf("append batch: %v", err)
	}

	// Read and verify
	storedEvents, err := store.ReadStream(ctx, streamID)
	if err != nil {
		t.Fatalf("read stream: %v", err)
	}

	if len(storedEvents) != 3 {
		t.Fatalf("expected 3 events, got %d", len(storedEvents))
	}

	// Verify versions
	for i, e := range storedEvents {
		expectedVersion := int64(i + 1)
		if e.Version != expectedVersion {
			t.Errorf("event %d: expected version %d, got %d", i, expectedVersion, e.Version)
		}
	}
}

func TestEventStore_ReadStream_Empty(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	nonExistentStreamID := uuid.New()

	// Read non-existent stream
	events, err := store.ReadStream(ctx, nonExistentStreamID)
	if err != nil {
		t.Fatalf("read empty stream: %v", err)
	}

	if len(events) != 0 {
		t.Errorf("expected 0 events for non-existent stream, got %d", len(events))
	}
}

func TestEventStore_ReadAll_Pagination(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()

	// Create 5 events across different streams
	for i := 0; i < 5; i++ {
		streamID := uuid.New()
		event := domain.PersonCreated{
			BaseEvent: domain.BaseEvent{
				ID:        uuid.New(),
				Timestamp: time.Now(),
			},
			PersonID:  streamID,
			GivenName: "Person",
			Surname:   "Test",
		}
		err := store.Append(ctx, streamID, "Person", []domain.Event{event}, -1, repository.MainScope)
		if err != nil {
			t.Fatalf("append event %d: %v", i, err)
		}
	}

	// Read first 2 events
	events, err := store.ReadAll(ctx, 0, 2)
	if err != nil {
		t.Fatalf("read all (first page): %v", err)
	}

	if len(events) != 2 {
		t.Errorf("expected 2 events, got %d", len(events))
	}

	// Read next 2 events
	events, err = store.ReadAll(ctx, 2, 2)
	if err != nil {
		t.Fatalf("read all (second page): %v", err)
	}

	if len(events) != 2 {
		t.Errorf("expected 2 events, got %d", len(events))
	}

	// Read beyond available events
	events, err = store.ReadAll(ctx, 10, 10)
	if err != nil {
		t.Fatalf("read all (beyond): %v", err)
	}

	if len(events) != 0 {
		t.Errorf("expected 0 events beyond range, got %d", len(events))
	}
}

func TestEventStore_ReadByStream(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	streamID := uuid.New()

	// Create multiple events for the stream
	baseTime := time.Now()
	events := []domain.Event{
		domain.PersonCreated{
			BaseEvent: domain.BaseEvent{ID: uuid.New(), Timestamp: baseTime},
			PersonID:  streamID,
			GivenName: "John",
			Surname:   "Doe",
		},
		domain.PersonUpdated{
			BaseEvent: domain.BaseEvent{ID: uuid.New(), Timestamp: baseTime.Add(time.Minute)},
			PersonID:  streamID,
			Changes:   map[string]any{"notes": "Update 1"},
		},
		domain.PersonUpdated{
			BaseEvent: domain.BaseEvent{ID: uuid.New(), Timestamp: baseTime.Add(2 * time.Minute)},
			PersonID:  streamID,
			Changes:   map[string]any{"notes": "Update 2"},
		},
	}

	err := store.Append(ctx, streamID, "Person", events, -1, repository.MainScope)
	if err != nil {
		t.Fatalf("append events: %v", err)
	}

	// Read first page
	page, err := store.ReadByStream(ctx, streamID, domain.MainBranchID, 2, 0)
	if err != nil {
		t.Fatalf("read by stream (first page): %v", err)
	}

	if len(page.Events) != 2 {
		t.Errorf("expected 2 events, got %d", len(page.Events))
	}
	if page.TotalCount != 3 {
		t.Errorf("expected total count 3, got %d", page.TotalCount)
	}
	if !page.HasMore {
		t.Error("expected HasMore to be true")
	}

	// Verify events are ordered by version ascending
	if page.Events[0].Version != 1 {
		t.Errorf("expected first event version 1, got %d", page.Events[0].Version)
	}
	if page.Events[1].Version != 2 {
		t.Errorf("expected second event version 2, got %d", page.Events[1].Version)
	}

	// Read second page
	page, err = store.ReadByStream(ctx, streamID, domain.MainBranchID, 2, 2)
	if err != nil {
		t.Fatalf("read by stream (second page): %v", err)
	}

	if len(page.Events) != 1 {
		t.Errorf("expected 1 event, got %d", len(page.Events))
	}
	if page.TotalCount != 3 {
		t.Errorf("expected total count 3, got %d", page.TotalCount)
	}
	if page.HasMore {
		t.Error("expected HasMore to be false")
	}
	if page.Events[0].Version != 3 {
		t.Errorf("expected event version 3, got %d", page.Events[0].Version)
	}
}

func TestEventStore_ReadByStream_Empty(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	nonExistentStreamID := uuid.New()

	// Read non-existent stream
	page, err := store.ReadByStream(ctx, nonExistentStreamID, domain.MainBranchID, 10, 0)
	if err != nil {
		t.Fatalf("read by stream (empty): %v", err)
	}

	if len(page.Events) != 0 {
		t.Errorf("expected 0 events, got %d", len(page.Events))
	}
	if page.TotalCount != 0 {
		t.Errorf("expected total count 0, got %d", page.TotalCount)
	}
	if page.HasMore {
		t.Error("expected HasMore to be false")
	}
}

func TestEventStore_BranchIDRoundTrip(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	branchID := domain.BranchID(uuid.New())
	streamID := uuid.New()

	event := domain.PersonCreated{
		BaseEvent: domain.BaseEvent{ID: uuid.New(), Timestamp: time.Now()},
		PersonID:  streamID,
		GivenName: "Jane",
		Surname:   "Roe",
	}

	if err := store.Append(ctx, streamID, "Person", []domain.Event{event}, -1, repository.AppendScope{BranchID: branchID}); err != nil {
		t.Fatalf("Append() failed: %v", err)
	}

	stream, err := store.ReadStream(ctx, streamID)
	if err != nil {
		t.Fatalf("ReadStream() failed: %v", err)
	}
	if len(stream) != 1 {
		t.Fatalf("ReadStream() returned %d events, want 1", len(stream))
	}
	if stream[0].BranchID != branchID {
		t.Errorf("ReadStream BranchID = %v, want %v", stream[0].BranchID, branchID)
	}

	all, err := store.ReadAll(ctx, 0, 10)
	if err != nil {
		t.Fatalf("ReadAll() failed: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("ReadAll() returned %d events, want 1", len(all))
	}
	if all[0].BranchID != branchID {
		t.Errorf("ReadAll BranchID = %v, want %v", all[0].BranchID, branchID)
	}
}

func TestEventStore_MainBranchDefault(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	streamID := uuid.New()

	event := domain.PersonCreated{
		BaseEvent: domain.BaseEvent{ID: uuid.New(), Timestamp: time.Now()},
		PersonID:  streamID,
		GivenName: "John",
		Surname:   "Doe",
	}

	if err := store.Append(ctx, streamID, "Person", []domain.Event{event}, -1, repository.MainScope); err != nil {
		t.Fatalf("Append() failed: %v", err)
	}

	stream, err := store.ReadStream(ctx, streamID)
	if err != nil {
		t.Fatalf("ReadStream() failed: %v", err)
	}
	if len(stream) != 1 {
		t.Fatalf("ReadStream() returned %d events, want 1", len(stream))
	}
	if stream[0].BranchID != domain.MainBranchID {
		t.Errorf("BranchID = %v, want MainBranchID %v", stream[0].BranchID, domain.MainBranchID)
	}
}

// TestEventStore_BranchVersioning drives the ADR-005 per-branch versioning
// scenario against sqlite.
func TestEventStore_BranchVersioning(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()
	runBranchVersioningScenario(t, store)
}

// runBranchVersioningScenario exercises per-(stream, branch) optimistic versioning
// and ReadBranch (ADR-005). Each backend package carries an identical copy of this
// body (there is no shared test harness in this repo, see branch_scenario_test.go);
// keeping the assertions byte-identical is the DB-001 parity guarantee. Fixtures
// use neutral placeholder names only (public repo -- no real PII).
func runBranchVersioningScenario(t *testing.T, store repository.EventStore) {
	t.Helper()
	ctx := context.Background()

	person := domain.NewPerson("Alex", "Placeholder")
	streamID := person.ID
	branchA := repository.AppendScope{BranchID: domain.BranchID(uuid.New())}
	branchB := repository.AppendScope{BranchID: domain.BranchID(uuid.New())}

	// --- Main reaches version 3. ---
	mainEvents := []domain.Event{
		domain.NewPersonCreated(person),
		domain.NewPersonUpdated(streamID, map[string]any{"birth_place": "Placeville"}),
		domain.NewPersonUpdated(streamID, map[string]any{"notes": "seeded on main"}),
	}
	for i, ev := range mainEvents {
		expected := int64(i) // -1 for the create, then the version it follows
		if i == 0 {
			expected = -1
		}
		if err := store.Append(ctx, streamID, "Person", []domain.Event{ev}, expected, repository.MainScope); err != nil {
			t.Fatalf("main append %d: %v", i, err)
		}
	}
	if v, err := store.GetStreamVersion(ctx, streamID, domain.MainBranchID); err != nil || v != 3 {
		t.Fatalf("main version after seeding = %d (err %v), want 3", v, err)
	}

	// The branches fork from main's tip.
	all, err := store.ReadAll(ctx, 0, 100)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("ReadAll after seeding returned %d events, want 3", len(all))
	}

	// --- Seeding: a branch's first write continues main's version line at 4. ---
	branchEdit := domain.NewPersonUpdated(streamID, map[string]any{"surname": "Revised-A"})
	if err := store.Append(ctx, streamID, "Person", []domain.Event{branchEdit}, 3, branchA); err != nil {
		t.Fatalf("branch A append (seeded from main v3): %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchA.BranchID); err != nil || v != 4 {
		t.Fatalf("branch A version = %d (err %v), want 4", v, err)
	}
	// The branch write did not advance main.
	if v, err := store.GetStreamVersion(ctx, streamID, domain.MainBranchID); err != nil || v != 3 {
		t.Fatalf("main version after branch A write = %d (err %v), want 3 (unchanged)", v, err)
	}

	// --- No cross-branch contention: a second branch writes the SAME stream from
	// the same base without either side seeing ErrConcurrencyConflict. ---
	if err := store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"surname": "Revised-B"})}, 3, branchB); err != nil {
		t.Fatalf("branch B append to the same stream: %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchB.BranchID); err != nil || v != 4 {
		t.Fatalf("branch B version = %d (err %v), want 4", v, err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchA.BranchID); err != nil || v != 4 {
		t.Fatalf("branch A version after branch B write = %d (err %v), want 4 (unchanged)", v, err)
	}

	// --- Main advances afterwards without contending with either branch. ---
	if err := store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "main moved on"})}, 3, repository.MainScope); err != nil {
		t.Fatalf("main append after branch writes: %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, domain.MainBranchID); err != nil || v != 4 {
		t.Fatalf("main version after its own 4th write = %d (err %v), want 4", v, err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchA.BranchID); err != nil || v != 4 {
		t.Fatalf("branch A version after main advanced = %d (err %v), want 4 (unchanged)", v, err)
	}

	// --- An untouched stream seeds from main's CURRENT version (#844): a branch
	// forked when main was at 3 that first writes after main reached 4 must accept
	// the version its live-overlay read shows (4), and refuse the as-of-fork 3. ---
	branchC := repository.AppendScope{BranchID: domain.BranchID(uuid.New())}
	err = store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "as-of-fork"})}, 3, branchC)
	if !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("branch C append at the as-of-fork version: want ErrConcurrencyConflict, got %v", err)
	}
	if err := store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "live overlay"})}, 4, branchC); err != nil {
		t.Fatalf("branch C append at main's current version: %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchC.BranchID); err != nil || v != 5 {
		t.Fatalf("branch C version = %d (err %v), want 5 (continuing main's current line)", v, err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, domain.MainBranchID); err != nil || v != 4 {
		t.Fatalf("main version after branch C write = %d (err %v), want 4 (unchanged)", v, err)
	}

	// --- A stream the branch reads through its own cross-stream shadow row
	// (#844): the caller reports that row's version as OverlayVersion, and the
	// branch's first write seeds from it instead of main's current version. ---
	branchD := repository.AppendScope{BranchID: domain.BranchID(uuid.New()), OverlayVersion: 9}
	err = store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "ahead of main"})}, 9, branchD)
	if !errors.Is(err, repository.ErrInvalidOverlayVersion) {
		t.Fatalf("branch D append with an overlay version ahead of main: want ErrInvalidOverlayVersion, got %v", err)
	}
	branchD.OverlayVersion = 3
	err = store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "main current"})}, 4, branchD)
	if !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("branch D append at main's version past its shadow: want ErrConcurrencyConflict, got %v", err)
	}
	if err := store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "shadow"})}, 3, branchD); err != nil {
		t.Fatalf("branch D append at its shadow row's version: %v", err)
	}
	// Once the branch has appended, its own line governs; OverlayVersion is ignored.
	branchD.OverlayVersion = 2
	if err := store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "own line"})}, 4, branchD); err != nil {
		t.Fatalf("branch D second append on its own line: %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchD.BranchID); err != nil || v != 5 {
		t.Fatalf("branch D version = %d (err %v), want 5 (continuing its shadow's line)", v, err)
	}

	// --- Optimistic concurrency still bites WITHIN a branch. ---
	err = store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "stale"})}, 3, branchA)
	if !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("stale branch A append: want ErrConcurrencyConflict, got %v", err)
	}

	// --- expectedVersion -1 means "no prior events for this stream ON THIS BRANCH":
	// an aggregate created on a branch starts its own line at 1. ---
	branchOnly := domain.NewPerson("Sam", "Hypothesis")
	if err := store.Append(ctx, branchOnly.ID, "Person",
		[]domain.Event{domain.NewPersonCreated(branchOnly)}, -1, branchA); err != nil {
		t.Fatalf("branch A create of a new aggregate: %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, branchOnly.ID, branchA.BranchID); err != nil || v != 1 {
		t.Fatalf("branch A version of branch-only aggregate = %d (err %v), want 1", v, err)
	}
	if v, err := store.GetStreamVersion(ctx, branchOnly.ID, domain.MainBranchID); err != nil || v != 0 {
		t.Fatalf("main version of branch-only aggregate = %d (err %v), want 0", v, err)
	}

	// --- ReadBranch returns a branch's OWN events, in position order. ---
	aEvents, err := store.ReadBranch(ctx, branchA.BranchID, 0, 100)
	if err != nil {
		t.Fatalf("ReadBranch(A): %v", err)
	}
	if len(aEvents) != 2 {
		t.Fatalf("ReadBranch(A) returned %d events, want 2 (its own deltas only)", len(aEvents))
	}
	for i, ev := range aEvents {
		if ev.BranchID != branchA.BranchID {
			t.Fatalf("ReadBranch(A) event %d has branch %v, want %v", i, ev.BranchID, branchA.BranchID)
		}
		if i > 0 && ev.Position <= aEvents[i-1].Position {
			t.Fatalf("ReadBranch(A) not ordered by position: %d after %d", ev.Position, aEvents[i-1].Position)
		}
	}
	// fromPosition is exclusive (same convention as ReadAll).
	rest, err := store.ReadBranch(ctx, branchA.BranchID, aEvents[0].Position, 100)
	if err != nil {
		t.Fatalf("ReadBranch(A, from tip of first): %v", err)
	}
	if len(rest) != 1 || rest[0].Position != aEvents[1].Position {
		t.Fatalf("ReadBranch(A) exclusive fromPosition: got %d events, want the 1 after position %d", len(rest), aEvents[0].Position)
	}
	// limit caps the result.
	limited, err := store.ReadBranch(ctx, branchA.BranchID, 0, 1)
	if err != nil {
		t.Fatalf("ReadBranch(A, limit 1): %v", err)
	}
	if len(limited) != 1 {
		t.Fatalf("ReadBranch(A, limit 1) returned %d events, want 1", len(limited))
	}
	// Main's own events are exactly the four main appends -- no branch deltas.
	mainOwn, err := store.ReadBranch(ctx, domain.MainBranchID, 0, 100)
	if err != nil {
		t.Fatalf("ReadBranch(main): %v", err)
	}
	if len(mainOwn) != 4 {
		t.Fatalf("ReadBranch(main) returned %d events, want 4", len(mainOwn))
	}
	for _, ev := range mainOwn {
		if !ev.BranchID.IsMain() {
			t.Fatalf("ReadBranch(main) returned a %v event", ev.BranchID)
		}
	}
}

// TestEventStore_ReadByStream_BranchScoped proves the ADR-005 isolation rule for
// entity history: branch and main share a stream id, so an unfiltered read would
// present a branch's in-progress edits as part of main's audit trail. The filter
// is in the SQL, alongside the COUNT(*) OVER(), so TotalCount and HasMore
// describe the requested branch only.
func TestEventStore_ReadByStream_BranchScoped(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	streamID := uuid.New()
	branchID := domain.BranchID(uuid.New())

	mainEvents := []domain.Event{
		domain.NewPersonCreated(domain.NewPerson("Main", "Person")),
		domain.NewPersonUpdated(streamID, map[string]any{"notes": "main edit"}),
	}
	if err := store.Append(ctx, streamID, "Person", mainEvents, -1, repository.MainScope); err != nil {
		t.Fatalf("Append() main failed: %v", err)
	}

	branchScope := repository.AppendScope{BranchID: branchID}
	branchEvents := []domain.Event{
		domain.NewPersonUpdated(streamID, map[string]any{"notes": "branch edit 1"}),
		domain.NewPersonUpdated(streamID, map[string]any{"notes": "branch edit 2"}),
		domain.NewPersonUpdated(streamID, map[string]any{"notes": "branch edit 3"}),
	}
	if err := store.Append(ctx, streamID, "Person", branchEvents, -1, branchScope); err != nil {
		t.Fatalf("Append() branch failed: %v", err)
	}

	mainPage, err := store.ReadByStream(ctx, streamID, domain.MainBranchID, 10, 0)
	if err != nil {
		t.Fatalf("ReadByStream() main failed: %v", err)
	}
	if mainPage.TotalCount != 2 {
		t.Errorf("main TotalCount = %d, want 2 (branch events must not be counted)", mainPage.TotalCount)
	}
	if len(mainPage.Events) != 2 {
		t.Fatalf("main len(Events) = %d, want 2", len(mainPage.Events))
	}
	if mainPage.HasMore {
		t.Errorf("main HasMore = true, want false")
	}
	for _, evt := range mainPage.Events {
		if !evt.BranchID.IsMain() {
			t.Errorf("branch event %s leaked into main history", evt.ID)
		}
	}

	branchPage, err := store.ReadByStream(ctx, streamID, branchID, 10, 0)
	if err != nil {
		t.Fatalf("ReadByStream() branch failed: %v", err)
	}
	if branchPage.TotalCount != 3 {
		t.Errorf("branch TotalCount = %d, want 3", branchPage.TotalCount)
	}
	for _, evt := range branchPage.Events {
		if evt.BranchID != branchID {
			t.Errorf("event %s on branch page has branch %v, want %v", evt.ID, evt.BranchID, branchID)
		}
	}

	// Pagination is computed over the filtered set: one main event of two left.
	paged, err := store.ReadByStream(ctx, streamID, domain.MainBranchID, 1, 0)
	if err != nil {
		t.Fatalf("ReadByStream() paged failed: %v", err)
	}
	if paged.TotalCount != 2 || !paged.HasMore {
		t.Errorf("paged TotalCount/HasMore = %d/%v, want 2/true", paged.TotalCount, paged.HasMore)
	}
}

// TestEventStore_ReadStreamsForBranch covers the set-based accessor branch
// compare relies on: one call for many streams, filtered to a branch and to
// positions after a fork point, ordered by position, capped by SQL.
func TestEventStore_ReadStreamsForBranch(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	first := uuid.New()
	second := uuid.New()
	unrelated := uuid.New()
	branchID := domain.BranchID(uuid.New())

	seed := func(streamID uuid.UUID, scope repository.AppendScope, note string) {
		t.Helper()
		evt := domain.NewPersonUpdated(streamID, map[string]any{"notes": note})
		if err := store.Append(ctx, streamID, "Person", []domain.Event{evt}, -1, scope); err != nil {
			t.Fatalf("Append(%s) failed: %v", note, err)
		}
	}

	seed(first, repository.MainScope, "pre-fork")   // position 1
	seed(second, repository.MainScope, "pre-fork")  // position 2
	basePosition := int64(2)                        // the fork point
	seed(second, repository.MainScope, "post-1")    // position 3
	seed(first, repository.MainScope, "post-2")     // position 4
	seed(unrelated, repository.MainScope, "post-3") // position 5
	seed(first, repository.AppendScope{BranchID: branchID}, "branch")

	t.Run("empty stream set reads nothing", func(t *testing.T) {
		events, err := store.ReadStreamsForBranch(ctx, nil, domain.MainBranchID, 0, 100)
		if err != nil {
			t.Fatalf("ReadStreamsForBranch() failed: %v", err)
		}
		if len(events) != 0 {
			t.Errorf("len(events) = %d, want 0", len(events))
		}
	})

	t.Run("scoped to branch, position and stream set", func(t *testing.T) {
		events, err := store.ReadStreamsForBranch(ctx, []uuid.UUID{first, second}, domain.MainBranchID, basePosition, 100)
		if err != nil {
			t.Fatalf("ReadStreamsForBranch() failed: %v", err)
		}
		if len(events) != 2 {
			t.Fatalf("len(events) = %d, want 2", len(events))
		}
		if events[0].Position != 3 || events[1].Position != 4 {
			t.Errorf("positions = %d,%d, want 3,4", events[0].Position, events[1].Position)
		}
		for _, evt := range events {
			if !evt.BranchID.IsMain() {
				t.Errorf("event %s is not on main", evt.ID)
			}
			if evt.StreamID == unrelated {
				t.Errorf("event from a stream outside the set leaked in")
			}
		}
	})

	t.Run("branch side sees only its own events", func(t *testing.T) {
		events, err := store.ReadStreamsForBranch(ctx, []uuid.UUID{first, second}, branchID, basePosition, 100)
		if err != nil {
			t.Fatalf("ReadStreamsForBranch() failed: %v", err)
		}
		if len(events) != 1 {
			t.Fatalf("len(events) = %d, want 1", len(events))
		}
		if events[0].BranchID != branchID {
			t.Errorf("BranchID = %v, want %v", events[0].BranchID, branchID)
		}
	})

	t.Run("limit is applied by the store", func(t *testing.T) {
		events, err := store.ReadStreamsForBranch(ctx, []uuid.UUID{first, second}, domain.MainBranchID, basePosition, 1)
		if err != nil {
			t.Fatalf("ReadStreamsForBranch() failed: %v", err)
		}
		if len(events) != 1 {
			t.Fatalf("len(events) = %d, want 1", len(events))
		}
		if events[0].Position != 3 {
			t.Errorf("Position = %d, want 3 (oldest first)", events[0].Position)
		}
	})
}

// TestEventStore_ReadStreamsForBranch_Chunked drives more streams than SQLite
// will bind in one statement (the conservative 999-variable floor), so the read
// must split into several IN clauses and still return one position-ordered,
// capped result. A branch touching this many aggregates is unusual but must not
// fail outright.
func TestEventStore_ReadStreamsForBranch_Chunked(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()

	const streamCount = 1200 // > 999 - 3, so at least two chunks
	streamIDs := make([]uuid.UUID, streamCount)
	for i := range streamIDs {
		streamIDs[i] = uuid.New()
		evt := domain.NewPersonUpdated(streamIDs[i], map[string]any{"notes": "seed"})
		if err := store.Append(ctx, streamIDs[i], "Person", []domain.Event{evt}, -1, repository.MainScope); err != nil {
			t.Fatalf("Append(%d) failed: %v", i, err)
		}
	}

	events, err := store.ReadStreamsForBranch(ctx, streamIDs, domain.MainBranchID, 0, streamCount)
	if err != nil {
		t.Fatalf("ReadStreamsForBranch() failed: %v", err)
	}
	if len(events) != streamCount {
		t.Fatalf("len(events) = %d, want %d", len(events), streamCount)
	}
	for i := 1; i < len(events); i++ {
		if events[i-1].Position >= events[i].Position {
			t.Fatalf("events out of position order at %d: %d then %d", i, events[i-1].Position, events[i].Position)
		}
	}

	// The cap holds across chunks, and keeps the globally oldest events.
	capped, err := store.ReadStreamsForBranch(ctx, streamIDs, domain.MainBranchID, 0, 5)
	if err != nil {
		t.Fatalf("ReadStreamsForBranch() capped failed: %v", err)
	}
	if len(capped) != 5 {
		t.Fatalf("len(capped) = %d, want 5", len(capped))
	}
	if capped[0].Position != 1 || capped[4].Position != 5 {
		t.Errorf("capped positions = %d..%d, want 1..5", capped[0].Position, capped[4].Position)
	}
}

// TestEventStore_FirstAppendCreatesStreamRow pins the parent-row invariant that a
// caller-side expectedVersion must never be able to violate.
//
// The events table carries FOREIGN KEY (stream_id) REFERENCES streams(id), and
// production opens SQLite with _foreign_keys=on (see OpenDB). Append previously
// inserted the streams parent row only when expectedVersion was the -1 sentinel,
// so a first append that passed 0 — an equivalent claim of "no events yet" —
// wrote an event pointing at a missing parent and failed the foreign key on both
// SQL backends. CreateFamily did exactly that.
//
// This test lives at the store level and against SQLite specifically because the
// command-layer tests run on the memory backend, which enforces no foreign key
// and therefore could not observe the bug.
func TestEventStore_FirstAppendCreatesStreamRow(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()

	for _, tc := range []struct {
		name            string
		expectedVersion int64
	}{
		{"new-stream sentinel", -1},
		{"zero on an empty stream", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			streamID := uuid.New()
			evt := domain.NewPersonCreated(&domain.Person{ID: streamID})

			if err := store.Append(ctx, streamID, "person", []domain.Event{evt}, tc.expectedVersion, repository.MainScope); err != nil {
				t.Fatalf("Append(expectedVersion=%d) on a new stream failed: %v", tc.expectedVersion, err)
			}

			got, err := store.ReadStream(ctx, streamID)
			if err != nil {
				t.Fatalf("ReadStream() failed: %v", err)
			}
			if len(got) != 1 {
				t.Fatalf("len(events) = %d, want 1", len(got))
			}
			if got[0].Version != 1 {
				t.Errorf("version = %d, want 1", got[0].Version)
			}
		})
	}
}

// TestEventStore_ReadGlobalHistory pins the store-level global history filters
// (#739): exclusion, inclusion, branch and time filters all apply before
// pagination, so the total describes the set the page is cut from.
func TestEventStore_ReadGlobalHistory(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()
	t0 := time.Now().UTC().Truncate(time.Second)
	at := func(e domain.Event, offset time.Duration) domain.Event {
		switch ev := e.(type) {
		case domain.PersonCreated:
			ev.Timestamp = t0.Add(offset)
			return ev
		case domain.PersonUpdated:
			ev.Timestamp = t0.Add(offset)
			return ev
		case domain.SnapshotCreated:
			ev.Timestamp = t0.Add(offset)
			return ev
		}
		return e
	}
	appendAt := func(streamID uuid.UUID, streamType string, scope repository.AppendScope, e domain.Event, offset time.Duration) {
		t.Helper()
		if err := store.Append(ctx, streamID, streamType, []domain.Event{at(e, offset)}, -1, scope); err != nil {
			t.Fatalf("append %s: %v", e.EventType(), err)
		}
	}
	p1, p2, p3, snap := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	appendAt(p1, "Person", repository.MainScope, domain.NewPersonCreated(&domain.Person{ID: p1, GivenName: "A", Surname: "One"}), 0)
	appendAt(snap, "snapshot", repository.MainScope, domain.SnapshotCreated{BaseEvent: domain.NewBaseEvent(), SnapshotID: snap, Name: "M"}, time.Second)
	appendAt(p2, "Person", repository.MainScope, domain.NewPersonCreated(&domain.Person{ID: p2, GivenName: "B", Surname: "Two"}), 2*time.Second)
	branch := domain.BranchID(uuid.New())
	appendAt(p1, "Person", repository.AppendScope{BranchID: branch}, domain.NewPersonUpdated(p1, map[string]any{"surname": "Branch"}), 3*time.Second)
	appendAt(p3, "Person", repository.MainScope, domain.NewPersonCreated(&domain.Person{ID: p3, GivenName: "C", Surname: "Three"}), 4*time.Second)

	main := domain.MainBranchID
	read := func(q repository.GlobalHistoryQuery) *repository.HistoryPage {
		t.Helper()
		page, err := store.ReadGlobalHistory(ctx, q)
		if err != nil {
			t.Fatalf("ReadGlobalHistory(%+v): %v", q, err)
		}
		return page
	}
	check := func(label string, page *repository.HistoryPage, total int, hasMore bool, streams ...uuid.UUID) {
		t.Helper()
		if page.TotalCount != total || page.HasMore != hasMore || len(page.Events) != len(streams) {
			t.Fatalf("%s: total=%d hasMore=%v events=%d, want %d %v %d", label, page.TotalCount, page.HasMore, len(page.Events), total, hasMore, len(streams))
		}
		for i, s := range streams {
			if page.Events[i].StreamID != s {
				t.Errorf("%s: event %d stream = %s, want %s", label, i, page.Events[i].StreamID, s)
			}
		}
	}

	mainline := repository.GlobalHistoryQuery{ExcludeEventTypes: []string{"SnapshotCreated"}, BranchID: &main}
	q := mainline
	q.Limit = 2
	check("first page", read(q), 3, true, p1, p2)
	q.Offset = 2
	check("last page", read(q), 3, false, p3)
	q.Offset = 10
	check("past the end keeps the total", read(q), 3, false)
	q.Offset, q.Limit = 0, 0
	check("zero limit", read(q), 3, true)

	check("branch events only", read(repository.GlobalHistoryQuery{IncludeEventTypes: []string{"PersonUpdated"}, Limit: 10}), 1, false, p1)
	check("include and exclude", read(repository.GlobalHistoryQuery{IncludeEventTypes: []string{"PersonCreated", "SnapshotCreated"}, ExcludeEventTypes: []string{"SnapshotCreated"}, Limit: 10}), 3, false, p1, p2, p3)
	check("time window", read(repository.GlobalHistoryQuery{FromTime: t0.Add(1500 * time.Millisecond), ToTime: t0.Add(2500 * time.Millisecond), Limit: 10}), 1, false, p2)
	check("every branch", read(repository.GlobalHistoryQuery{Limit: 10}), 5, false, p1, snap, p2, p1, p3)
}

// TestEventStore_ReadGlobalHistory_UsesIndex pins that the global history
// page walks an index in order rather than scanning the mainline log and
// sorting it, and that the count needs no table rows. The mainline alone walks
// idx_events_branch_julian_position; with the branch lifecycle kept from every
// branch (#832) it walks idx_events_julian_position_branch, filtering the
// branch as it goes, rather than OR-ing two index searches and sorting.
func TestEventStore_ReadGlobalHistory_UsesIndex(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	main := domain.MainBranchID
	type planCase struct {
		query repository.GlobalHistoryQuery
		index string
	}
	queries := map[string]planCase{
		"mainline": {repository.GlobalHistoryQuery{ExcludeEventTypes: []string{"SnapshotCreated", "GedcomImported"}, BranchID: &main, Limit: 20},
			"idx_events_branch_julian_position"},
		"time window": {repository.GlobalHistoryQuery{
			FromTime: time.Now().Add(-time.Hour), ToTime: time.Now(),
			IncludeEventTypes: []string{"PersonCreated"}, ExcludeEventTypes: []string{"SnapshotCreated"}, BranchID: &main, Limit: 20,
		}, "idx_events_branch_julian_position"},
		"mainline with branch lifecycle": {repository.GlobalHistoryQuery{
			ExcludeEventTypes: []string{"SnapshotCreated", "GedcomImported"}, BranchID: &main,
			AnyBranchEventTypes: []string{"BranchCreated", "BranchMerged", "BranchDeleted"}, Limit: 20,
		}, "idx_events_julian_position_branch"},
		"mainline with branch lifecycle after a cursor": {repository.GlobalHistoryQuery{
			ExcludeEventTypes: []string{"SnapshotCreated", "GedcomImported"}, BranchID: &main,
			AnyBranchEventTypes: []string{"BranchCreated", "BranchMerged", "BranchDeleted"}, Limit: 20,
			After: &repository.HistoryPosition{Timestamp: time.Now().Add(-time.Hour), Position: 7},
		}, "idx_events_julian_position_branch"},
	}
	for name, c := range queries {
		page, count, err := store.GlobalHistoryPlan(c.query)
		if err != nil {
			t.Fatalf("%s: explain: %v", name, err)
		}
		pagePlan, countPlan := strings.Join(page, " | "), strings.Join(count, " | ")
		if !strings.Contains(pagePlan, c.index) || strings.Contains(pagePlan, "TEMP B-TREE") {
			t.Errorf("%s: page plan %q, want an ordered walk of %s", name, pagePlan, c.index)
		}
		if !strings.Contains(countPlan, "COVERING INDEX "+c.index) {
			t.Errorf("%s: count plan %q, want a covering index", name, countPlan)
		}
	}
}

// TestEventStore_CountMainDrift covers the "main moved underneath" counts: one
// set-based call for several branches, main events after each fork point, the
// subset on streams the branch wrote, excluded event types, and the cap.
func TestEventStore_CountMainDrift(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()

	ctx := context.Background()

	touched := uuid.New()
	untouched := uuid.New()
	metadata := uuid.New()
	branchID := domain.BranchID(uuid.New())
	idleBranchID := domain.BranchID(uuid.New())

	seed := func(streamID uuid.UUID, scope repository.AppendScope, evt domain.Event) {
		t.Helper()
		if err := store.Append(ctx, streamID, "Person", []domain.Event{evt}, -1, scope); err != nil {
			t.Fatalf("Append failed: %v", err)
		}
	}
	update := func(streamID uuid.UUID) domain.Event {
		return domain.NewPersonUpdated(streamID, map[string]any{"notes": "x"})
	}

	seed(touched, repository.MainScope, update(touched))     // position 1
	seed(untouched, repository.MainScope, update(untouched)) // position 2
	basePosition := int64(2)                                 // the fork point
	branchScope := repository.AppendScope{BranchID: branchID}
	seed(touched, branchScope, update(touched))                                  // position 3, branch
	seed(metadata, branchScope, domain.NewPersonDeleted(metadata, "excluded"))   // position 4, branch, excluded type
	seed(touched, repository.MainScope, update(touched))                         // position 5
	seed(untouched, repository.MainScope, update(untouched))                     // position 6
	seed(metadata, repository.MainScope, domain.NewPersonDeleted(metadata, "x")) // position 7, excluded type
	seed(touched, repository.MainScope, update(touched))                         // position 8

	excluded := []string{"PersonDeleted"}

	t.Run("empty scope set", func(t *testing.T) {
		counts, err := store.CountMainDrift(ctx, nil, excluded, 100)
		if err != nil {
			t.Fatalf("CountMainDrift failed: %v", err)
		}
		if len(counts) != 0 {
			t.Errorf("len(counts) = %d, want 0", len(counts))
		}
	})

	t.Run("non-positive limit", func(t *testing.T) {
		counts, err := store.CountMainDrift(ctx, []repository.DriftScope{{BranchID: branchID, BasePosition: basePosition}}, excluded, 0)
		if err != nil {
			t.Fatalf("CountMainDrift failed: %v", err)
		}
		if len(counts) != 0 {
			t.Errorf("len(counts) = %d, want 0", len(counts))
		}
	})

	t.Run("counts every branch in one call", func(t *testing.T) {
		counts, err := store.CountMainDrift(ctx, []repository.DriftScope{
			{BranchID: branchID, BasePosition: basePosition},
			{BranchID: idleBranchID, BasePosition: 5},
		}, excluded, 100)
		if err != nil {
			t.Fatalf("CountMainDrift failed: %v", err)
		}
		if len(counts) != 2 {
			t.Fatalf("len(counts) = %d, want 2", len(counts))
		}
		// Main after 2: positions 5, 6, 8 (7 is an excluded type). On the
		// branch's streams: 5 and 8 (the excluded-type branch write to
		// `metadata` does not make that stream "touched").
		if got := counts[branchID]; got.MainChanges != 3 || got.MainChangesOnBranchStreams != 2 {
			t.Errorf("branch counts = %+v, want {3 2}", got)
		}
		// Main after 5: positions 6 and 8; the idle branch wrote nothing.
		if got := counts[idleBranchID]; got.MainChanges != 2 || got.MainChangesOnBranchStreams != 0 {
			t.Errorf("idle branch counts = %+v, want {2 0}", got)
		}
	})

	t.Run("nothing excluded", func(t *testing.T) {
		counts, err := store.CountMainDrift(ctx, []repository.DriftScope{{BranchID: branchID, BasePosition: basePosition}}, nil, 100)
		if err != nil {
			t.Fatalf("CountMainDrift failed: %v", err)
		}
		if got := counts[branchID]; got.MainChanges != 4 || got.MainChangesOnBranchStreams != 3 {
			t.Errorf("counts = %+v, want {4 3}", got)
		}
	})

	t.Run("duplicate scope uses the earliest base", func(t *testing.T) {
		counts, err := store.CountMainDrift(ctx, []repository.DriftScope{
			{BranchID: branchID, BasePosition: 6},
			{BranchID: branchID, BasePosition: basePosition},
		}, excluded, 100)
		if err != nil {
			t.Fatalf("CountMainDrift failed: %v", err)
		}
		if got := counts[branchID]; len(counts) != 1 || got.MainChanges != 3 {
			t.Errorf("counts = %+v, want one entry with MainChanges 3", counts)
		}
	})

	t.Run("limit caps each count", func(t *testing.T) {
		counts, err := store.CountMainDrift(ctx, []repository.DriftScope{{BranchID: branchID, BasePosition: basePosition}}, excluded, 1)
		if err != nil {
			t.Fatalf("CountMainDrift failed: %v", err)
		}
		if got := counts[branchID]; got.MainChanges != 1 || got.MainChangesOnBranchStreams != 1 {
			t.Errorf("counts = %+v, want {1 1}", got)
		}
	})
}
