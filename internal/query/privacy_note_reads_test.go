package query_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// noteReadCounter counts every store call the note reads make. Its embedded
// ReadModelStore is nil, so a call it does not forward panics: the count
// cannot miss one.
type noteReadCounter struct {
	repository.ReadModelStore
	inner repository.ReadModelStore
	calls int
}

func (c *noteReadCounter) GetNote(ctx context.Context, b domain.BranchID, id uuid.UUID) (*repository.NoteReadModel, error) {
	c.calls++
	return c.inner.GetNote(ctx, b, id)
}

func (c *noteReadCounter) ListNotes(ctx context.Context, opts repository.ListOptions) ([]repository.NoteReadModel, int, error) {
	c.calls++
	return c.inner.ListNotes(ctx, opts)
}

func (c *noteReadCounter) ListAssociations(ctx context.Context, opts repository.ListOptions) ([]repository.AssociationReadModel, int, error) {
	c.calls++
	return c.inner.ListAssociations(ctx, opts)
}

func (c *noteReadCounter) ListPersons(ctx context.Context, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	c.calls++
	return c.inner.ListPersons(ctx, opts)
}

func (c *noteReadCounter) ListPersonNames(ctx context.Context, b domain.BranchID) (map[uuid.UUID][]repository.PersonNameReadModel, error) {
	c.calls++
	return c.inner.ListPersonNames(ctx, b)
}

func (c *noteReadCounter) ListFamilies(ctx context.Context, opts repository.ListOptions) ([]repository.FamilyReadModel, int, error) {
	c.calls++
	return c.inner.ListFamilies(ctx, opts)
}

func (c *noteReadCounter) ListEvents(ctx context.Context, opts repository.ListOptions) ([]repository.EventReadModel, int, error) {
	c.calls++
	return c.inner.ListEvents(ctx, opts)
}

func (c *noteReadCounter) ListAttributes(ctx context.Context, opts repository.ListOptions) ([]repository.AttributeReadModel, int, error) {
	c.calls++
	return c.inner.ListAttributes(ctx, opts)
}

func (c *noteReadCounter) ListCitations(ctx context.Context, opts repository.ListOptions) ([]repository.CitationReadModel, int, error) {
	c.calls++
	return c.inner.ListCitations(ctx, opts)
}

func (c *noteReadCounter) ListSources(ctx context.Context, opts repository.ListOptions) ([]repository.SourceReadModel, int, error) {
	c.calls++
	return c.inner.ListSources(ctx, opts)
}

func (c *noteReadCounter) ListRepositories(ctx context.Context, opts repository.ListOptions) ([]repository.RepositoryReadModel, int, error) {
	c.calls++
	return c.inner.ListRepositories(ctx, opts)
}

func (c *noteReadCounter) GetPersonName(ctx context.Context, b domain.BranchID, id uuid.UUID) (*repository.PersonNameReadModel, error) {
	c.calls++
	return c.inner.GetPersonName(ctx, b, id)
}

func (c *noteReadCounter) GetPersonsByIDs(ctx context.Context, b domain.BranchID, ids []uuid.UUID) ([]repository.PersonReadModel, error) {
	c.calls++
	return c.inner.GetPersonsByIDs(ctx, b, ids)
}

// TestPrivacyStore_NoteReadsDoNotGrowWithTree checks that a restricted
// reader's note reads make as many store calls on a tree of 100 people as on
// one of 10 (#1519).
func TestPrivacyStore_NoteReadsDoNotGrowWithTree(t *testing.T) {
	ctx, main, now := context.Background(), domain.MainBranchID, time.Now().UTC()
	// tree returns a store of people, each dead with a name, where one
	// name points to the shared note @DEAD@ and a living person to @LIVING@.
	tree := func(t *testing.T, people int) (*memory.ReadModelStore, []uuid.UUID) {
		t.Helper()
		raw := memory.NewReadModelStore()
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		for i := range people {
			p := &repository.PersonReadModel{ID: uuid.New(), GivenName: fmt.Sprintf("P%d", i), Surname: "Smith",
				DeathEvidence: true, Version: 1, UpdatedAt: now}
			must(raw.SavePerson(ctx, main, p))
			n := &repository.PersonNameReadModel{ID: uuid.New(), PersonID: p.ID, GivenName: p.GivenName, Surname: "Jones", UpdatedAt: now}
			if i == 0 {
				n.Notes = "@DEAD@"
			}
			must(raw.SavePersonName(ctx, main, n))
		}
		must(raw.SavePerson(ctx, main, &repository.PersonReadModel{ID: uuid.New(), GivenName: "Lena", Surname: "Smith",
			Notes: "@LIVING@", Version: 1, UpdatedAt: now}))
		var ids []uuid.UUID
		for _, xref := range []string{"@DEAD@", "@LIVING@"} {
			n := &repository.NoteReadModel{ID: uuid.New(), Text: xref, GedcomXref: xref, Version: 1, UpdatedAt: now}
			must(raw.SaveNote(ctx, main, n))
			ids = append(ids, n.ID)
		}
		return raw, ids
	}
	// calls returns the store calls of each note read, and fails when a read
	// shows a note it should not or hides one it should.
	calls := func(t *testing.T, readerCtx context.Context, people int) []int {
		t.Helper()
		raw, ids := tree(t, people)
		counter := &noteReadCounter{inner: raw}
		store := query.NewPrivacyStore(counter)
		var out []int
		for i, id := range ids {
			counter.calls = 0
			n, err := store.GetNote(readerCtx, main, id)
			if err != nil || (n != nil) != (i == 0) {
				t.Fatalf("GetNote(%d) = %v, %v; want shown %v", i, n, err, i == 0)
			}
			out = append(out, counter.calls)
		}
		counter.calls = 0
		listed, _, err := store.ListNotes(readerCtx, repository.ListOptions{Limit: 10})
		if err != nil || len(listed) != 1 || listed[0].ID != ids[0] {
			t.Fatalf("ListNotes = %v, %v; want only the note of the dead", listed, err)
		}
		return append(out, counter.calls)
	}
	for name, readerCtx := range map[string]context.Context{"viewer without living": strictViewerCtx, "visitor": visitorCtx} {
		t.Run(name, func(t *testing.T) {
			small, large := calls(t, readerCtx, 10), calls(t, readerCtx, 100)
			if fmt.Sprint(small) != fmt.Sprint(large) {
				t.Errorf("store calls of GetNote (dead, living) and ListNotes: %v on 10 people, %v on 100", small, large)
			}
		})
	}
}
