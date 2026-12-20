package query_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// sourceListCounter counts every store call a source list makes. Its
// embedded ReadModelStore is nil, so a call it does not forward panics: the
// count cannot miss one.
type sourceListCounter struct {
	repository.ReadModelStore
	inner repository.ReadModelStore
	calls int
}

func (c *sourceListCounter) ListSources(ctx context.Context, opts repository.ListOptions) ([]repository.SourceReadModel, int, error) {
	c.calls++
	return c.inner.ListSources(ctx, opts)
}

func (c *sourceListCounter) GetCitationsForSources(ctx context.Context, branchID domain.BranchID, sourceIDs []uuid.UUID) ([]repository.CitationReadModel, error) {
	c.calls++
	return c.inner.GetCitationsForSources(ctx, branchID, sourceIDs)
}

func (c *sourceListCounter) GetPersonsByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.PersonReadModel, error) {
	c.calls++
	return c.inner.GetPersonsByIDs(ctx, branchID, ids)
}

func (c *sourceListCounter) GetSourcesByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.SourceReadModel, error) {
	c.calls++
	return c.inner.GetSourcesByIDs(ctx, branchID, ids)
}

// TestPrivacyStore_SourceListCountsCitationsInOneRead checks that a
// restricted reader's page of sources costs as many store calls for 50
// sources as for 5 (#1591), and that each source counts only the citation
// the reader may see: 1 of its 2 for the viewer, both for an owner.
func TestPrivacyStore_SourceListCountsCitationsInOneRead(t *testing.T) {
	ctx, main, now := context.Background(), domain.MainBranchID, time.Now().UTC()
	raw := memory.NewReadModelStore()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dead := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Dora", DeathEvidence: true, Version: 1, UpdatedAt: now}
	living := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Lena", Version: 1, UpdatedAt: now}
	must(raw.SavePerson(ctx, main, dead))
	must(raw.SavePerson(ctx, main, living))
	const sources = 50
	for range sources {
		src := &repository.SourceReadModel{ID: uuid.New(), SourceType: domain.SourceOther, Title: "Register", CitationCount: 2, Version: 1, UpdatedAt: now}
		must(raw.SaveSource(ctx, main, src))
		for _, owner := range []uuid.UUID{dead.ID, living.ID} {
			must(raw.SaveCitation(ctx, main, &repository.CitationReadModel{ID: uuid.New(), SourceID: src.ID, SourceTitle: src.Title,
				FactType: domain.FactPersonBirth, FactOwnerID: owner, Version: 1, CreatedAt: now}))
		}
	}
	counter := &sourceListCounter{inner: raw}
	store := query.NewPrivacyStore(counter)

	calls := make(map[int]int)
	for _, limit := range []int{5, sources} {
		counter.calls = 0
		page, total, err := store.ListSources(strictViewerCtx, repository.ListOptions{Limit: limit})
		if err != nil || len(page) != limit || total != sources {
			t.Fatalf("ListSources(limit %d) = %d rows (total %d), %v; want %d of %d", limit, len(page), total, err, limit, sources)
		}
		for _, src := range page {
			if src.CitationCount != 1 {
				t.Errorf("viewer sees source %s with %d citations, want 1", src.ID, src.CitationCount)
			}
		}
		calls[limit] = counter.calls
	}
	if calls[5] != calls[sources] {
		t.Errorf("ListSources made %d store calls for 5 sources and %d for %d; want the same", calls[5], calls[sources], sources)
	}

	page, _, err := query.NewPrivacyStore(raw).ListSources(ownerCtx, repository.ListOptions{Limit: sources})
	if err != nil || len(page) != sources {
		t.Fatalf("owner ListSources = %d rows, %v; want %d", len(page), err, sources)
	}
	for _, src := range page {
		if src.CitationCount != 2 {
			t.Errorf("owner sees source %s with %d citations, want 2", src.ID, src.CitationCount)
		}
	}
}
