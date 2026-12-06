package failstoretest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/testutil/failstoretest"
)

// appendOne makes one append, through Append or AppendStreams.
func appendOne(ctx context.Context, s *failstoretest.Store, streams bool) error {
	events := []domain.Event{domain.NewNoteCreated(domain.NewNote("A note"))}
	if streams {
		return s.AppendStreams(ctx, []repository.StreamAppend{{
			StreamID: uuid.New(), StreamType: "Note", Events: events, ExpectedVersion: -1, Scope: repository.MainScope,
		}})
	}
	return s.Append(ctx, uuid.New(), "Note", events, -1, repository.MainScope)
}

func TestStore_FailsTheNthAppend(t *testing.T) {
	for _, tc := range []struct {
		name    string
		streams bool
	}{{"Append", false}, {"AppendStreams", true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			inner := memory.NewEventStore()
			s := failstoretest.New(inner)
			if err := appendOne(ctx, s, tc.streams); err != nil {
				t.Fatalf("unarmed append: %v", err)
			}

			s.FailAt(2)
			if err := appendOne(ctx, s, tc.streams); err != nil || s.Fired() {
				t.Fatalf("append 1 = %v, fired %v; want it stored", err, s.Fired())
			}
			if err := appendOne(ctx, s, tc.streams); !errors.Is(err, failstoretest.ErrInjected) || !s.Fired() {
				t.Fatalf("append 2 = %v, fired %v; want the injected failure", err, s.Fired())
			}
			if err := appendOne(ctx, s, tc.streams); err != nil {
				t.Fatalf("append 3 = %v; want only the armed append to fail", err)
			}
			if s.Calls() != 3 || len(s.Written()) != 2 {
				t.Errorf("Calls = %d, Written = %d; want 3 calls, 2 written", s.Calls(), len(s.Written()))
			}
			stored, err := inner.ReadAll(ctx, 0, 100)
			if err != nil || len(stored) != 3 {
				t.Errorf("inner store holds %d events (%v), want 3: the failed append stores nothing", len(stored), err)
			}

			s.FailAt(0)
			if err := appendOne(ctx, s, tc.streams); err != nil || s.Fired() || s.Calls() != 1 || len(s.Written()) != 1 {
				t.Errorf("after disarm: err %v, fired %v, calls %d, written %d", err, s.Fired(), s.Calls(), len(s.Written()))
			}
		})
	}
}
