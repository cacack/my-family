package command

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// TestRestoreGate_OneAtATime: a second restore waits for the first, and gives
// up when its request does.
func TestRestoreGate_OneAtATime(t *testing.T) {
	gate := newRestoreGate()
	leave, err := gate.enter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := gate.enter(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("entering a held gate: err = %v, want context.Canceled", err)
	}
	leave()
	if leave, err = gate.enter(context.Background()); err != nil {
		t.Fatalf("entering a gate left: %v", err)
	}
	leave()
}

// TestReadFile_RefusesWhatIsNoFile: a reference to an event that is gone or
// carries no file is an error, never an empty file.
func TestReadFile_RefusesWhatIsNoFile(t *testing.T) {
	ctx := context.Background()
	events := memory.NewEventStore()
	h := NewHandler(events, memory.NewReadModelStore())
	person := uuid.New()
	created := domain.NewPersonCreated(&domain.Person{ID: person, GivenName: "Avery"})
	if err := events.Append(ctx, person, "Person", []domain.Event{created}, -1, repository.MainScope); err != nil {
		t.Fatal(err)
	}
	ref := func(position int64) []byte {
		return withFileRef(domain.MediaCreated{FileData: []byte("file")}, position).(domain.MediaCreated).FileData
	}
	r := &mainReplay{}
	if file, err := r.readFile(ctx, h, nil); err != nil || file.Data != nil || file.Thumbnail != nil || file.ContentHash != "" {
		t.Errorf("no reference: %+v, %v, want nothing", file, err)
	}
	if _, err := r.readFile(ctx, h, ref(1)); err == nil {
		t.Error("a PersonCreated was read as a file")
	}
	if _, err := r.readFile(ctx, h, ref(9)); !errors.Is(err, repository.ErrEventNotFound) {
		t.Errorf("an event that is gone: err = %v, want ErrEventNotFound", err)
	}

	// Nor is a thumbnail made again whose event is gone the earlier one.
	photo := domain.MediaCreated{BaseEvent: domain.NewBaseEvent(), MediaID: uuid.New(), FileData: []byte("file"), ThumbnailData: []byte("small")}
	if err := events.Append(ctx, photo.MediaID, "Media", []domain.Event{photo}, -1, repository.MainScope); err != nil {
		t.Fatal(err)
	}
	r.thumbnailRefs = map[string][]byte{string(ref(2)): ref(9)}
	if _, err := r.readFile(ctx, h, ref(2)); !errors.Is(err, repository.ErrEventNotFound) {
		t.Errorf("a new thumbnail that is gone: err = %v, want ErrEventNotFound", err)
	}
}

// typeReadStore counts ReadBranchTypes calls and runs afterRead, once, after
// the read that finds no more files.
type typeReadStore struct {
	*memory.EventStore
	reads     int
	afterRead func()
}

func (s *typeReadStore) ReadBranchTypes(ctx context.Context, branchID domain.BranchID, filter repository.EventTypeFilter, from int64, limit int) ([]repository.StoredEvent, error) {
	s.reads++
	page, err := s.EventStore.ReadBranchTypes(ctx, branchID, filter, from, limit)
	if after := s.afterRead; !filter.Except && len(page) == 0 && after != nil {
		s.afterRead = nil
		after()
	}
	return page, err
}

// TestReplayMain_ReadsTheLogOnce: the replay pages through main without
// reading again for each event, and does not miss a file event committed
// between its two kinds of page.
func TestReplayMain_ReadsTheLogOnce(t *testing.T) {
	ctx := context.Background()
	store := &typeReadStore{EventStore: memory.NewEventStore()}
	h := NewHandler(store, memory.NewReadModelStore())
	appendEvent := func(event domain.Event) {
		t.Helper()
		if err := store.Append(ctx, event.AggregateID(), "x", []domain.Event{event}, -1, repository.MainScope); err != nil {
			t.Fatal(err)
		}
	}
	person := func() domain.Event { return domain.NewPersonCreated(domain.NewPerson("Avery", "Sample")) }
	media := func() domain.Event {
		return domain.MediaCreated{BaseEvent: domain.NewBaseEvent(), MediaID: uuid.New(), EntityType: "person", EntityID: uuid.New(), Title: "Portrait"}
	}
	appendEvent(media())
	for range 100 {
		appendEvent(person())
	}
	noDelete := func(*mainReplay, func() error) error { return errors.New("not reached") }

	r, err := h.replayMain(ctx, 0, noDelete)
	if err != nil || r.head != (repository.MainHead{Position: 101, Events: 101}) {
		t.Fatalf("replay = %v, want head 101", err)
	}
	if store.reads > 6 {
		t.Errorf("the replay of 101 events made %d reads", store.reads)
	}

	// Read in order when it comes last.
	store.afterRead = func() { appendEvent(media()) }
	if r, err = h.replayMain(ctx, 0, noDelete); err != nil || r.head != (repository.MainHead{Position: 102, Events: 102}) {
		t.Errorf("replay = %v, want head 102", err)
	}
	// Refused when a later event was read before it.
	appendEvent(person())
	store.afterRead = func() {
		appendEvent(media())
		appendEvent(person())
	}
	if _, err = h.replayMain(ctx, 0, noDelete); !errors.Is(err, repository.ErrMainMoved) {
		t.Errorf("err = %v, want ErrMainMoved", err)
	}
}
