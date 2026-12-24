package eventstoretest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// RunGlobalHistoryCursor is #2016's store contract for paging the global
// change log by keyset (ADR-008 §5): ReadEvent finds an event by id, and
// GlobalHistoryQuery.After resumes after that event's place in the order,
// timestamp then position, even where the two disagree. store must be empty.
func RunGlobalHistoryCursor(t *testing.T, store repository.EventStore) {
	t.Helper()
	ctx := context.Background()
	t0 := time.Now().UTC().Truncate(time.Second)

	// Appended in position order a, b, c, d, snap; read in timestamp order
	// b, d, a, c, snap. a and c share a timestamp, so position orders them.
	a, b, c, d, snap := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	appendAt := func(id uuid.UUID, offset time.Duration) {
		t.Helper()
		e := domain.NewPersonCreated(&domain.Person{ID: id, GivenName: "Ada", Surname: "Example"})
		e.Timestamp = t0.Add(offset)
		if err := store.Append(ctx, id, "Person", []domain.Event{e}, -1, repository.MainScope); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	appendAt(a, 2*time.Second)
	appendAt(b, 0)
	appendAt(c, 2*time.Second)
	appendAt(d, 1500*time.Millisecond)
	marker := domain.SnapshotCreated{BaseEvent: domain.NewBaseEvent(), SnapshotID: snap, Name: "M"}
	marker.Timestamp = t0.Add(3 * time.Second)
	if err := store.Append(ctx, snap, "snapshot", []domain.Event{marker}, -1, repository.MainScope); err != nil {
		t.Fatalf("append snapshot: %v", err)
	}

	events, err := store.ReadAll(ctx, 0, 100)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	ids := make(map[uuid.UUID]uuid.UUID, len(events)) // stream -> event id
	for i := range events {
		ids[events[i].StreamID] = events[i].ID
	}
	cursor := func(stream uuid.UUID) *repository.HistoryPosition {
		t.Helper()
		evt, err := store.ReadEvent(ctx, ids[stream])
		if err != nil {
			t.Fatalf("ReadEvent: %v", err)
		}
		if evt.ID != ids[stream] || evt.StreamID != stream {
			t.Fatalf("ReadEvent returned event %s of stream %s, want %s of %s", evt.ID, evt.StreamID, ids[stream], stream)
		}
		pos := evt.PositionOf()
		return &pos
	}

	t.Run("SkipTotal leaves the total uncounted", func(t *testing.T) {
		checkSkipTotal(t, store, cursor(b))
	})

	t.Run("an unknown id is not found", func(t *testing.T) {
		if _, err := store.ReadEvent(ctx, uuid.New()); !errors.Is(err, repository.ErrEventNotFound) {
			t.Errorf("ReadEvent(unknown) error = %v, want ErrEventNotFound", err)
		}
	})

	tests := []struct {
		name    string
		after   uuid.UUID // stream whose event is the cursor; uuid.Nil for none
		limit   int
		want    []uuid.UUID
		hasMore bool
	}{
		{"no cursor reads from the top", uuid.Nil, 10, []uuid.UUID{b, d, a, c}, false},
		{"after an earlier timestamp", d, 10, []uuid.UUID{a, c}, false},
		{"a shared timestamp resumes by position", a, 10, []uuid.UUID{c}, false},
		{"a cursor at a later position but earlier time", b, 2, []uuid.UUID{d, a}, true},
		{"after the last event", c, 10, []uuid.UUID{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := repository.GlobalHistoryQuery{ExcludeEventTypes: []string{"SnapshotCreated"}, BranchID: &domain.MainBranchID, Limit: tt.limit}
			if tt.after != uuid.Nil {
				q.After = cursor(tt.after)
			}
			page, err := store.ReadGlobalHistory(ctx, q)
			if err != nil {
				t.Fatalf("ReadGlobalHistory: %v", err)
			}
			if page.TotalCount != 4 {
				t.Errorf("TotalCount = %d, want 4 (the whole filtered log, cursor aside)", page.TotalCount)
			}
			if page.HasMore != tt.hasMore {
				t.Errorf("HasMore = %v, want %v", page.HasMore, tt.hasMore)
			}
			got := make([]uuid.UUID, len(page.Events))
			for i := range page.Events {
				got[i] = page.Events[i].StreamID
			}
			if len(got) != len(tt.want) {
				t.Fatalf("streams = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("streams = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

// checkSkipTotal pages RunGlobalHistoryCursor's log after b with SkipTotal:
// the page and HasMore are as without it, and TotalCount is left zero.
func checkSkipTotal(t *testing.T, store repository.EventStore, after *repository.HistoryPosition) {
	t.Helper()
	page, err := store.ReadGlobalHistory(context.Background(), repository.GlobalHistoryQuery{
		ExcludeEventTypes: []string{"SnapshotCreated"}, BranchID: &domain.MainBranchID,
		After: after, Limit: 2, SkipTotal: true,
	})
	if err != nil {
		t.Fatalf("ReadGlobalHistory: %v", err)
	}
	if page.TotalCount != 0 || !page.HasMore || len(page.Events) != 2 {
		t.Errorf("TotalCount=%d HasMore=%v events=%d, want 0, true, 2", page.TotalCount, page.HasMore, len(page.Events))
	}
}

// RunReadBranchTypes is #1613's store contract for reading a branch's events
// by type: only the branch's own events the filter selects, past a position,
// in position order and capped. store must be empty.
func RunReadBranchTypes(t *testing.T, store repository.EventStore) {
	t.Helper()
	ctx := context.Background()
	branch := repository.AppendScope{BranchID: domain.BranchID(uuid.New())}
	person, other := uuid.New(), uuid.New()
	appendTo := func(id uuid.UUID, scope repository.AppendScope, events ...domain.Event) {
		t.Helper()
		if err := store.Append(ctx, id, "Person", events, -1, scope); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	created := func(id uuid.UUID) domain.Event {
		return domain.NewPersonCreated(&domain.Person{ID: id, GivenName: "Ada", Surname: "Example"})
	}
	appendTo(person, repository.MainScope, created(person), domain.NewPersonUpdated(person, map[string]any{"notes": "a"}))
	appendTo(uuid.New(), branch, created(uuid.New()))
	appendTo(other, repository.MainScope, created(other), domain.NewPersonDeleted(other, ""))

	read := func(filter repository.EventTypeFilter, from int64, limit int) (types []string, last int64) {
		t.Helper()
		events, err := store.ReadBranchTypes(ctx, domain.MainBranchID, filter, from, limit)
		if err != nil {
			t.Fatalf("ReadBranchTypes: %v", err)
		}
		for _, e := range events {
			types, last = append(types, e.EventType), e.Position
		}
		return types, last
	}
	only := repository.EventTypeFilter{Types: []string{"PersonCreated", "PersonDeleted"}}
	except := repository.EventTypeFilter{Types: []string{"PersonCreated", "PersonDeleted"}, Except: true}

	if got, _ := read(only, 0, 100); !slices.Equal(got, []string{"PersonCreated", "PersonCreated", "PersonDeleted"}) {
		t.Errorf("only = %v", got)
	}
	if got, _ := read(except, 0, 100); !slices.Equal(got, []string{"PersonUpdated"}) {
		t.Errorf("except = %v", got)
	}
	first, last := read(only, 0, 1)
	if !slices.Equal(first, []string{"PersonCreated"}) {
		t.Errorf("first page = %v", first)
	}
	if got, _ := read(only, last, 100); !slices.Equal(got, []string{"PersonCreated", "PersonDeleted"}) {
		t.Errorf("after the first page = %v", got)
	}
}
