package command

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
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
	release := sync.OnceFunc(func() { close(releaseMainline) })
	t.Cleanup(release)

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

	mainDone := make(chan error, 1)
	go func() {
		_, err := h.AddRelative(ctx, AddRelativeInput{
			TargetPersonID:    a.ID,
			Relation:          RelativeParent,
			ExistingPersonID:  &b.ID,
			ChildRelationType: "biological",
		})
		mainDone <- err
	}()

	// Wait until mainline has appended its event and entered projection.
	select {
	case <-mainChildStarted:
	case err := <-mainDone:
		t.Fatalf("mainline AddRelative exited before SaveFamilyChild: %v", err)
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for mainline SaveFamilyChild")
	}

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
		release()
		select {
		case <-mainDone:
		case <-time.After(time.Second):
		}
		t.Fatalf("branch AddRelative finished before mainline released lock: err=%v", err)
	case <-time.After(30 * time.Millisecond):
	}

	release()
	select {
	case mainErr := <-mainDone:
		if mainErr != nil {
			t.Fatalf("mainline AddRelative returned unexpected error: %v", mainErr)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for mainline AddRelative to finish")
	}

	select {
	case err := <-branchDone:
		if !errors.Is(err, ErrAncestryProjectionStale) {
			t.Fatalf("branch AddRelative err = %v, want ErrAncestryProjectionStale", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for branch AddRelative to finish")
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

type familyReadSpyStore struct {
	*memory.ReadModelStore
	onGetFamily func(id uuid.UUID)
}

func (s *familyReadSpyStore) GetFamily(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.FamilyReadModel, error) {
	if s.onGetFamily != nil {
		s.onGetFamily(id)
	}
	return s.ReadModelStore.GetFamily(ctx, branchID, id)
}

func TestRollbackFamily_AcquiresAncestryLockAndBlocksDescendantCycle(t *testing.T) {
	ctx := context.Background()

	t.Run("acquires mainline ancestry lock before reading family", func(t *testing.T) {
		es := memory.NewEventStore()
		var readDuringLock atomic.Bool
		var lockHeld atomic.Bool
		rs := &familyReadSpyStore{
			ReadModelStore: memory.NewReadModelStore(),
			onGetFamily: func(uuid.UUID) {
				if lockHeld.Load() {
					readDuringLock.Store(true)
				}
			},
		}
		h := NewHandler(es, rs)

		p1, err := h.CreatePerson(ctx, CreatePersonInput{GivenName: "Alex", Surname: "One"})
		if err != nil {
			t.Fatalf("CreatePerson p1: %v", err)
		}
		fam, err := h.CreateFamily(ctx, CreateFamilyInput{Partner1ID: &p1.ID, RelationshipType: "marriage"})
		if err != nil {
			t.Fatalf("CreateFamily: %v", err)
		}
		if _, err := h.UpdateFamily(ctx, UpdateFamilyInput{
			ID:            fam.ID,
			MarriagePlace: Set("Boston"),
			Version:       fam.Version,
		}); err != nil {
			t.Fatalf("UpdateFamily: %v", err)
		}

		lockHeld.Store(true)
		unlockMain := h.ancestryLocks.lock(domain.MainBranchID)

		done := make(chan error, 1)
		go func() {
			_, err := h.RollbackFamily(ctx, fam.ID, 1)
			done <- err
		}()

		select {
		case err := <-done:
			unlockMain()
			t.Fatalf("RollbackFamily finished before mainline ancestry lock released: err=%v", err)
		case <-time.After(30 * time.Millisecond):
		}
		if readDuringLock.Load() {
			unlockMain()
			t.Fatal("RollbackFamily read family while mainline ancestry lock was held")
		}

		lockHeld.Store(false)
		unlockMain()
		if err := <-done; err != nil {
			t.Fatalf("RollbackFamily failed: %v", err)
		}
	})

	t.Run("refuses restoring partner who became descendant and preserves branch refusal", func(t *testing.T) {
		es := memory.NewEventStore()
		rs := memory.NewReadModelStore()
		bs := memory.NewBranchStore()
		ss := memory.NewSnapshotStore(es)
		h := NewHandlerWithBranches(es, rs, bs, ss)

		p1, err := h.CreatePerson(ctx, CreatePersonInput{GivenName: "Partner", Surname: "One"})
		if err != nil {
			t.Fatalf("CreatePerson p1: %v", err)
		}
		p2, err := h.CreatePerson(ctx, CreatePersonInput{GivenName: "Partner", Surname: "Two"})
		if err != nil {
			t.Fatalf("CreatePerson p2: %v", err)
		}
		child, err := h.CreatePerson(ctx, CreatePersonInput{GivenName: "Child", Surname: "One"})
		if err != nil {
			t.Fatalf("CreatePerson child: %v", err)
		}

		fam, err := h.CreateFamily(ctx, CreateFamilyInput{
			Partner1ID:       &p1.ID,
			Partner2ID:       &p2.ID,
			RelationshipType: "marriage",
		})
		if err != nil {
			t.Fatalf("CreateFamily: %v", err)
		}
		linkRes, err := h.LinkChild(ctx, LinkChildInput{
			FamilyID:     fam.ID,
			ChildID:      child.ID,
			RelationType: "biological",
		})
		if err != nil {
			t.Fatalf("LinkChild: %v", err)
		}
		if _, err := h.UpdateFamily(ctx, UpdateFamilyInput{
			ID:         fam.ID,
			Partner2ID: Clear[uuid.UUID](),
			Version:    linkRes.FamilyVersion,
		}); err != nil {
			t.Fatalf("UpdateFamily clear partner2: %v", err)
		}

		childFam, err := h.CreateFamily(ctx, CreateFamilyInput{
			Partner1ID:       &child.ID,
			RelationshipType: "marriage",
		})
		if err != nil {
			t.Fatalf("CreateFamily childFam: %v", err)
		}
		if _, err := h.LinkChild(ctx, LinkChildInput{
			FamilyID:     childFam.ID,
			ChildID:      p2.ID,
			RelationType: "biological",
		}); err != nil {
			t.Fatalf("LinkChild grandchild p2: %v", err)
		}

		beforeCount := es.EventCount()
		if _, err := h.RollbackFamily(ctx, fam.ID, 1); !errors.Is(err, ErrCircularAncestry) {
			t.Fatalf("RollbackFamily err = %v, want ErrCircularAncestry", err)
		}
		if got := es.EventCount(); got != beforeCount {
			t.Errorf("appended %d events on circular rollback refusal, want 0", got-beforeCount)
		}

		branch, err := h.CreateBranch(ctx, "rb-branch", "")
		if err != nil {
			t.Fatalf("CreateBranch: %v", err)
		}
		if _, err := h.WithBranch(branch).RollbackFamily(ctx, fam.ID, 1); !errors.Is(err, ErrRollbackNotBranchScoped) {
			t.Fatalf("branch RollbackFamily err = %v, want ErrRollbackNotBranchScoped", err)
		}
	})
}
