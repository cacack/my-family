package memory_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func TestBranchStore_Create(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	branch := &domain.Branch{
		ID:           uuid.New(),
		Name:         "Test Branch",
		Description:  "Test description",
		BasePosition: 42,
		Status:       domain.BranchStatusActive,
		CreatedAt:    time.Now().UTC(),
	}

	if err := store.Create(ctx, branch); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	retrieved, err := store.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}

	if retrieved.ID != branch.ID {
		t.Errorf("ID = %v, want %v", retrieved.ID, branch.ID)
	}
	if retrieved.Name != branch.Name {
		t.Errorf("Name = %v, want %v", retrieved.Name, branch.Name)
	}
	if retrieved.Description != branch.Description {
		t.Errorf("Description = %v, want %v", retrieved.Description, branch.Description)
	}
	if retrieved.BasePosition != branch.BasePosition {
		t.Errorf("BasePosition = %v, want %v", retrieved.BasePosition, branch.BasePosition)
	}
	if retrieved.Status != branch.Status {
		t.Errorf("Status = %v, want %v", retrieved.Status, branch.Status)
	}
}

func TestBranchStore_Get_NotFound(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	_, err := store.Get(ctx, uuid.New())
	if err != repository.ErrBranchNotFound {
		t.Errorf("Get() error = %v, want %v", err, repository.ErrBranchNotFound)
	}
}

func TestBranchStore_Upsert(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	branch := &domain.Branch{
		ID:           uuid.New(),
		Name:         "Original",
		BasePosition: 1,
		Status:       domain.BranchStatusActive,
		CreatedAt:    time.Now().UTC(),
	}

	// Upsert as insert.
	if err := store.Upsert(ctx, branch); err != nil {
		t.Fatalf("Upsert() insert error = %v", err)
	}

	// Upsert as update (same ID).
	branch.Name = "Updated"
	branch.Status = domain.BranchStatusMerged
	if err := store.Upsert(ctx, branch); err != nil {
		t.Fatalf("Upsert() update error = %v", err)
	}

	retrieved, err := store.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if retrieved.Name != "Updated" {
		t.Errorf("Name = %v, want Updated", retrieved.Name)
	}
	if retrieved.Status != domain.BranchStatusMerged {
		t.Errorf("Status = %v, want %v", retrieved.Status, domain.BranchStatusMerged)
	}

	// Still a single row.
	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(list) != 1 {
		t.Errorf("List() returned %d items, want 1", len(list))
	}
}

func TestBranchStore_List(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	now := time.Now().UTC()
	branches := []*domain.Branch{
		{ID: uuid.New(), Name: "First", BasePosition: 1, Status: domain.BranchStatusActive, CreatedAt: now.Add(-2 * time.Hour)},
		{ID: uuid.New(), Name: "Second", BasePosition: 2, Status: domain.BranchStatusActive, CreatedAt: now.Add(-1 * time.Hour)},
		{ID: uuid.New(), Name: "Third", BasePosition: 3, Status: domain.BranchStatusActive, CreatedAt: now},
	}

	for _, b := range branches {
		if err := store.Create(ctx, b); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
	}

	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("List() returned %d items, want 3", len(list))
	}
	if list[0].Name != "Third" {
		t.Errorf("First item Name = %v, want Third", list[0].Name)
	}
	if list[1].Name != "Second" {
		t.Errorf("Second item Name = %v, want Second", list[1].Name)
	}
	if list[2].Name != "First" {
		t.Errorf("Third item Name = %v, want First", list[2].Name)
	}
}

func TestBranchStore_List_Empty(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if list == nil {
		t.Error("List() returned nil, want empty slice")
	}
	if len(list) != 0 {
		t.Errorf("List() returned %d items, want 0", len(list))
	}
}

func TestBranchStore_Delete(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	branch := &domain.Branch{
		ID:        uuid.New(),
		Name:      "To Delete",
		Status:    domain.BranchStatusActive,
		CreatedAt: time.Now().UTC(),
	}
	if err := store.Create(ctx, branch); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if err := store.Delete(ctx, branch.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	_, err := store.Get(ctx, branch.ID)
	if err != repository.ErrBranchNotFound {
		t.Errorf("Get() after delete error = %v, want %v", err, repository.ErrBranchNotFound)
	}
}

func TestBranchStore_Delete_NotFound(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	err := store.Delete(ctx, uuid.New())
	if err != repository.ErrBranchNotFound {
		t.Errorf("Delete() error = %v, want %v", err, repository.ErrBranchNotFound)
	}
}

func TestBranchStore_UpdateStatus(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	branch := &domain.Branch{
		ID:        uuid.New(),
		Name:      "To Merge",
		Status:    domain.BranchStatusActive,
		CreatedAt: time.Now().UTC(),
	}
	if err := store.Create(ctx, branch); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	if err := store.UpdateStatus(ctx, branch.ID, domain.BranchStatusMerged); err != nil {
		t.Fatalf("UpdateStatus() error = %v", err)
	}

	retrieved, err := store.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if retrieved.Status != domain.BranchStatusMerged {
		t.Errorf("Status = %v, want %v", retrieved.Status, domain.BranchStatusMerged)
	}
}

func TestBranchStore_UpdateStatus_NotFound(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	err := store.UpdateStatus(ctx, uuid.New(), domain.BranchStatusMerged)
	if err != repository.ErrBranchNotFound {
		t.Errorf("UpdateStatus() error = %v, want %v", err, repository.ErrBranchNotFound)
	}
}

func TestBranchStore_Reset(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	branch := &domain.Branch{
		ID:        uuid.New(),
		Name:      "Test",
		Status:    domain.BranchStatusActive,
		CreatedAt: time.Now().UTC(),
	}
	if err := store.Create(ctx, branch); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	store.Reset()

	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(list) != 0 {
		t.Errorf("List() after Reset() returned %d items, want 0", len(list))
	}
}

// TestBranchStore_MarkMerged asserts the merge record — status, timestamp and
// note written together (issue #55). The same assertions run against the SQLite
// and PostgreSQL stores (DB-001 parity).
func TestBranchStore_MarkMerged(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	branch := &domain.Branch{
		ID:        uuid.New(),
		Name:      "To Merge",
		Status:    domain.BranchStatusActive,
		CreatedAt: time.Now().UTC(),
	}
	if err := store.Create(ctx, branch); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	mergedAt := time.Now().UTC().Truncate(time.Millisecond)
	if err := store.MarkMerged(ctx, branch.ID, mergedAt, "verified against the 1880 census"); err != nil {
		t.Fatalf("MarkMerged() error = %v", err)
	}

	retrieved, err := store.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if retrieved.Status != domain.BranchStatusMerged {
		t.Errorf("Status = %v, want %v", retrieved.Status, domain.BranchStatusMerged)
	}
	if retrieved.MergedAt == nil {
		t.Fatal("MergedAt = nil, want the merge timestamp")
	}
	if !retrieved.MergedAt.Equal(mergedAt) {
		t.Errorf("MergedAt = %v, want %v", retrieved.MergedAt, mergedAt)
	}
	if retrieved.MergeNote != "verified against the 1880 census" {
		t.Errorf("MergeNote = %q, want the note", retrieved.MergeNote)
	}
	if retrieved.RevertedAt != nil {
		t.Errorf("RevertedAt = %v before any revert", retrieved.RevertedAt)
	}

	reverted := time.Now().UTC().Truncate(time.Millisecond)
	if err := store.MarkMergeReverted(ctx, branch.ID, reverted); err != nil {
		t.Fatalf("MarkMergeReverted() error = %v", err)
	}
	retrieved, err = store.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if retrieved.Status != domain.BranchStatusMerged || retrieved.RevertedAt == nil || !retrieved.RevertedAt.Equal(reverted) {
		t.Errorf("after a revert = %+v, want merged and reverted at %v", retrieved, reverted)
	}
	if err := store.MarkMergeReverted(ctx, uuid.New(), reverted); err != repository.ErrBranchNotFound {
		t.Errorf("MarkMergeReverted() of no branch = %v, want %v", err, repository.ErrBranchNotFound)
	}
}

// TestBranchStore_MarkMerged_NotFound covers the missing-row contract.
func TestBranchStore_MarkMerged_NotFound(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	err := store.MarkMerged(ctx, uuid.New(), time.Now().UTC(), "note")
	if err != repository.ErrBranchNotFound {
		t.Errorf("MarkMerged() error = %v, want %v", err, repository.ErrBranchNotFound)
	}
}

// TestBranchStore_UnmergedHasNoMergeRecord pins the nullable contract: a branch
// that was never merged reads back a nil MergedAt, not the zero time.
func TestBranchStore_UnmergedHasNoMergeRecord(t *testing.T) {
	store := memory.NewBranchStore()
	ctx := context.Background()

	branch := &domain.Branch{
		ID:        uuid.New(),
		Name:      "Never Merged",
		Status:    domain.BranchStatusActive,
		CreatedAt: time.Now().UTC(),
	}
	if err := store.Create(ctx, branch); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	retrieved, err := store.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if retrieved.MergedAt != nil {
		t.Errorf("MergedAt = %v, want nil", retrieved.MergedAt)
	}
	if retrieved.MergeNote != "" {
		t.Errorf("MergeNote = %q, want empty", retrieved.MergeNote)
	}

	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(list) != 1 || list[0].MergedAt != nil || list[0].MergeNote != "" {
		t.Errorf("List() merge fields = %+v, want nil/empty", list[0])
	}
}
