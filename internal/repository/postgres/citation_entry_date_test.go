package postgres_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// A citation's entry date (GEDCOM DATA.DATE) is stored as written, read back
// by a get and a fact listing, and cleared by a save without one (#1853).
func TestReadModelStore_CitationEntryDate(t *testing.T) {
	store, cleanup := setupReadModelStore(t)
	defer cleanup()
	ctx := context.Background()

	owner := uuid.New()
	c := &repository.CitationReadModel{
		ID: uuid.New(), SourceID: uuid.New(), SourceTitle: "Register",
		FactType: domain.FactPersonBirth, FactOwnerID: owner,
		EntryDate: "3 MAR 1901", Analysis: "Recorded a year late", Version: 1,
	}
	if err := store.SaveCitation(ctx, domain.MainBranchID, c); err != nil {
		t.Fatalf("save citation: %v", err)
	}
	got, err := store.GetCitation(ctx, domain.MainBranchID, c.ID)
	if err != nil || got == nil || got.EntryDate != "3 MAR 1901" || got.Analysis != "Recorded a year late" {
		t.Fatalf("GetCitation = %+v, %v; want entry date 3 MAR 1901 and the analysis", got, err)
	}
	listed, err := store.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactPersonBirth, owner)
	if err != nil || len(listed) != 1 || listed[0].EntryDate != "3 MAR 1901" {
		t.Fatalf("GetCitationsForFact = %+v, %v; want one with entry date 3 MAR 1901", listed, err)
	}

	c.EntryDate = ""
	if err := store.SaveCitation(ctx, domain.MainBranchID, c); err != nil {
		t.Fatalf("resave citation: %v", err)
	}
	if got, err := store.GetCitation(ctx, domain.MainBranchID, c.ID); err != nil || got == nil || got.EntryDate != "" {
		t.Fatalf("GetCitation after clearing = %+v, %v; want no entry date", got, err)
	}
}
