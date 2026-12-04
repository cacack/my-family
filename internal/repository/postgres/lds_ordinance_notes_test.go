package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// An ordinance's notes are stored, read back and replaced on update (#1982).
func TestReadModelStore_LDSOrdinanceNotes(t *testing.T) {
	store, cleanup := setupReadModelStore(t)
	defer cleanup()
	ctx := context.Background()

	personID := uuid.New()
	ord := &repository.LDSOrdinanceReadModel{
		ID: uuid.New(), Type: domain.LDSBaptism, TypeLabel: domain.LDSBaptism.Label(), PersonID: &personID,
		Notes: "@N1@\n\nAn ordinance note", Version: 1, UpdatedAt: time.Now(),
	}
	if err := store.SaveLDSOrdinance(ctx, ord); err != nil {
		t.Fatalf("save ordinance: %v", err)
	}
	if got, err := store.GetLDSOrdinance(ctx, ord.ID); err != nil || got == nil || got.Notes != ord.Notes {
		t.Fatalf("GetLDSOrdinance = %+v, %v; want notes %q", got, err, ord.Notes)
	}
	if got, err := store.ListLDSOrdinancesForPerson(ctx, personID); err != nil || len(got) != 1 || got[0].Notes != ord.Notes {
		t.Errorf("ListLDSOrdinancesForPerson = %+v, %v; want one with notes %q", got, err, ord.Notes)
	}
	ord.Notes, ord.Version = "", 2
	if err := store.SaveLDSOrdinance(ctx, ord); err != nil {
		t.Fatalf("update ordinance: %v", err)
	}
	if got, err := store.GetLDSOrdinance(ctx, ord.ID); err != nil || got == nil || got.Notes != "" {
		t.Errorf("GetLDSOrdinance after clearing = %+v, %v; want no notes", got, err)
	}
}
