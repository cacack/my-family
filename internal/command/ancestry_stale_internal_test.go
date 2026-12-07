package command

import (
	"context"
	"testing"
	"time"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

type stubFailureLookupStore struct {
	*memory.ReadModelStore
	onList func(ctx context.Context) ([]repository.ProjectionFailure, error)
}

func (s *stubFailureLookupStore) ListProjectionFailures(ctx context.Context, limit int) ([]repository.ProjectionFailure, error) {
	return s.onList(ctx)
}

func TestRecordAncestryProjectionStale_BoundedLookupContext(t *testing.T) {
	t.Run("ignores parent cancellation, sets bounded deadline, and cancels after lookup", func(t *testing.T) {
		prevTimeout := ancestryFailureLookupTimeout
		ancestryFailureLookupTimeout = time.Second
		t.Cleanup(func() { ancestryFailureLookupTimeout = prevTimeout })

		family := domain.NewFamily()
		event := domain.NewFamilyCreated(family)

		var capturedCtx context.Context
		rs := &stubFailureLookupStore{
			ReadModelStore: memory.NewReadModelStore(),
			onList: func(ctx context.Context) ([]repository.ProjectionFailure, error) {
				capturedCtx = ctx
				if _, ok := ctx.Deadline(); !ok {
					t.Error("expected bounded deadline on ListProjectionFailures context")
				}
				if err := ctx.Err(); err != nil {
					t.Errorf("expected uncancelled lookup context, got %v", err)
				}
				return []repository.ProjectionFailure{{
					StreamID:  family.ID,
					BranchID:  domain.MainBranchID,
					EventType: event.EventType(),
				}}, nil
			},
		}

		h := NewHandler(memory.NewEventStore(), rs)
		cancelledCtx, cancelParent := context.WithCancel(context.Background())
		cancelParent()

		h.recordAncestryProjectionStale(cancelledCtx, event)

		if capturedCtx == nil {
			t.Fatal("ListProjectionFailures was not called")
		}
		if err := capturedCtx.Err(); err != context.Canceled {
			t.Errorf("lookup context after return err = %v, want context.Canceled", err)
		}
		if h.ancestryLocks.isStale(h.branchID) {
			t.Error("expected branch not to be marked stale when persistent marker exists")
		}
	})

	t.Run("marks branch stale when bounded lookup times out", func(t *testing.T) {
		prevTimeout := ancestryFailureLookupTimeout
		ancestryFailureLookupTimeout = 15 * time.Millisecond
		t.Cleanup(func() { ancestryFailureLookupTimeout = prevTimeout })

		family := domain.NewFamily()
		event := domain.NewFamilyCreated(family)

		rs := &stubFailureLookupStore{
			ReadModelStore: memory.NewReadModelStore(),
			onList: func(ctx context.Context) ([]repository.ProjectionFailure, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}

		h := NewHandler(memory.NewEventStore(), rs)
		h.recordAncestryProjectionStale(context.Background(), event)

		if !h.ancestryLocks.isStale(h.branchID) {
			t.Error("expected branch to be marked stale when ListProjectionFailures times out")
		}
	})
}
