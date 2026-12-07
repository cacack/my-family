package command

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

type blockingMainlineStore struct {
	*memory.ReadModelStore
	onSaveFamilyChild func(ctx context.Context, branchID domain.BranchID, fc *repository.FamilyChildReadModel) error
}

func (s *blockingMainlineStore) SaveFamilyChild(ctx context.Context, branchID domain.BranchID, fc *repository.FamilyChildReadModel) error {
	if s.onSaveFamilyChild != nil {
		return s.onSaveFamilyChild(ctx, branchID, fc)
	}
	return s.ReadModelStore.SaveFamilyChild(ctx, branchID, fc)
}

func TestBeginBranchAncestryWrite_SerializesBranchAgainstMainline(t *testing.T) {
	ctx := context.Background()
	es := memory.NewEventStore()
	bs := memory.NewBranchStore()
	ss := memory.NewSnapshotStore(es)

	mainChildStarted := make(chan struct{})
	releaseMainline := make(chan struct{})

	rs := &blockingMainlineStore{
		ReadModelStore: memory.NewReadModelStore(),
	}
	rs.onSaveFamilyChild = func(ctx context.Context, branchID domain.BranchID, fc *repository.FamilyChildReadModel) error {
		if branchID.IsMain() {
			close(mainChildStarted)
			<-releaseMainline
			return errors.New("mainline child link projection failed")
		}
		return rs.ReadModelStore.SaveFamilyChild(ctx, branchID, fc)
	}

	h := NewHandlerWithBranches(es, rs, bs, ss)
	a, err := h.CreatePerson(ctx, CreatePersonInput{GivenName: "Person", Surname: "Alpha"})
	if err != nil {
		t.Fatalf("CreatePerson Alpha: %v", err)
	}
	b, err := h.CreatePerson(ctx, CreatePersonInput{GivenName: "Person", Surname: "Beta"})
	if err != nil {
		t.Fatalf("CreatePerson Beta: %v", err)
	}
	branch, err := h.CreateBranch(ctx, "hypothesis", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(1)
	var mainErr error
	go func() {
		defer wg.Done()
		_, mainErr = h.AddRelative(ctx, AddRelativeInput{
			TargetPersonID:    a.ID,
			Relation:          RelativeParent,
			ExistingPersonID:  &b.ID,
			ChildRelationType: "biological",
		})
	}()

	// Wait until mainline has appended its event and entered projection.
	<-mainChildStarted

	branchDone := make(chan error, 1)
	go func() {
		_, err := h.WithBranch(branch).AddRelative(ctx, AddRelativeInput{
			TargetPersonID:    b.ID,
			Relation:          RelativeParent,
			ExistingPersonID:  &a.ID,
			ChildRelationType: "biological",
		})
		branchDone <- err
	}()

	// Branch write must stay blocked until mainline finishes projecting/marking stale.
	select {
	case err := <-branchDone:
		close(releaseMainline)
		wg.Wait()
		t.Fatalf("branch AddRelative finished before mainline released lock: err=%v", err)
	case <-time.After(30 * time.Millisecond):
	}

	close(releaseMainline)
	wg.Wait()
	if mainErr != nil {
		t.Fatalf("mainline AddRelative returned unexpected error: %v", mainErr)
	}

	if err := <-branchDone; !errors.Is(err, ErrAncestryProjectionStale) {
		t.Fatalf("branch AddRelative err = %v, want ErrAncestryProjectionStale", err)
	}

	// Distinct branches still run concurrently when mainline is idle.
	branch2, err := h.CreateBranch(ctx, "hypothesis-2", "")
	if err != nil {
		t.Fatalf("CreateBranch 2: %v", err)
	}
	unlock1, err := h.WithBranch(branch).beginBranchAncestryWrite(ctx)
	if !errors.Is(err, ErrAncestryProjectionStale) {
		if unlock1 != nil {
			unlock1()
		}
		t.Fatalf("stale branch check err = %v, want ErrAncestryProjectionStale", err)
	}

	rs2 := memory.NewReadModelStore()
	h2 := NewHandlerWithBranches(memory.NewEventStore(), rs2, memory.NewBranchStore(), nil)
	unlockB1 := h2.ancestryLocks.lock(domain.BranchID(uuid.New()))
	defer unlockB1()

	b2Done := make(chan struct{})
	go func() {
		unlockB2 := h2.ancestryLocks.lock(domain.BranchID(branch2.ID))
		unlockB2()
		close(b2Done)
	}()
	select {
	case <-b2Done:
	case <-time.After(time.Second):
		t.Fatal("distinct branch lock unexpectedly blocked on another non-main branch lock")
	}
}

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
