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

// factListCounter counts every store call the event and attribute lists
// make. Its embedded ReadModelStore is nil, so a call it does not forward
// panics: the count cannot miss one.
type factListCounter struct {
	repository.ReadModelStore
	inner repository.ReadModelStore
	calls int
}

func (c *factListCounter) ListEvents(ctx context.Context, opts repository.ListOptions) ([]repository.EventReadModel, int, error) {
	c.calls++
	return c.inner.ListEvents(ctx, opts)
}

func (c *factListCounter) ListAttributes(ctx context.Context, opts repository.ListOptions) ([]repository.AttributeReadModel, int, error) {
	c.calls++
	return c.inner.ListAttributes(ctx, opts)
}

// TestPrivacyStore_FactListsReadOnePage checks that a restricted reader's
// page of 10 events, or attributes, on a tree of 2,500 is one store call
// (#1592), and that the page leaves out the living person's rows.
func TestPrivacyStore_FactListsReadOnePage(t *testing.T) {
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
	const rows = 2500
	for i := range rows {
		owner := dead.ID
		if i%2 == 1 {
			owner = living.ID
		}
		must(raw.SaveEvent(ctx, main, &repository.EventReadModel{ID: uuid.New(), OwnerType: "person", OwnerID: owner,
			FactType: domain.FactPersonBirth, Version: 1, CreatedAt: now}))
		must(raw.SaveAttribute(ctx, main, &repository.AttributeReadModel{ID: uuid.New(), PersonID: owner,
			FactType: domain.FactPersonOccupation, Value: "farmer", Version: 1, CreatedAt: now}))
	}
	counter := &factListCounter{inner: raw}
	store := query.NewPrivacyStore(counter)
	page := repository.ListOptions{Limit: 10}

	events, total, err := store.ListEvents(strictViewerCtx, page)
	if err != nil || len(events) != 10 || total != rows/2 || counter.calls != 1 {
		t.Errorf("ListEvents: %d rows (total %d), %v, %d store calls; want 10 of %d in 1 call", len(events), total, err, counter.calls, rows/2)
	}
	for _, e := range events {
		if e.OwnerID != dead.ID {
			t.Errorf("ListEvents shows the living person's event %s", e.ID)
		}
	}

	counter.calls = 0
	attributes, total, err := store.ListAttributes(strictViewerCtx, page)
	if err != nil || len(attributes) != 10 || total != rows/2 || counter.calls != 1 {
		t.Errorf("ListAttributes: %d rows (total %d), %v, %d store calls; want 10 of %d in 1 call", len(attributes), total, err, counter.calls, rows/2)
	}
	for _, a := range attributes {
		if a.PersonID != dead.ID {
			t.Errorf("ListAttributes shows the living person's attribute %s", a.ID)
		}
	}
}
