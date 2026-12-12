package query_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/repository/postgres"
	"github.com/cacack/my-family/internal/repository/sqlite"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// pagingBackends opens a fresh event store and read model on each backend.
var pagingBackends = map[string]func(t *testing.T) (repository.EventStore, repository.ReadModelStore){
	"memory": func(*testing.T) (repository.EventStore, repository.ReadModelStore) {
		return memory.NewEventStore(), memory.NewReadModelStore()
	},
	"sqlite": func(t *testing.T) (repository.EventStore, repository.ReadModelStore) {
		db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "paging.db")+"?_foreign_keys=on&_busy_timeout=5000")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = db.Close() })
		return mustOK(sqlite.NewEventStore(db)), mustOK(sqlite.NewReadModelStore(db))
	},
	"postgres": func(t *testing.T) (repository.EventStore, repository.ReadModelStore) {
		db, err := sql.Open("postgres", pgtest.NewDatabase(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return mustOK(postgres.NewEventStore(db)), mustOK(postgres.NewReadModelStore(db))
	},
}

// TestGetGlobalHistory_RestrictedReaderPaging pins ADR-008 §5's paging of the
// global change log (#2016) on every backend. A viewer who may not see living
// people reads on past them: each page holds limit entries while more visible
// ones exist, has_more is false once none follows, and no total is given. The
// gap of hidden entries is longer than one store batch, so reading on takes
// more than one store page. An owner keeps offset paging and the exact total.
func TestGetGlobalHistory_RestrictedReaderPaging(t *testing.T) {
	for name, open := range pagingBackends {
		t.Run(name, func(t *testing.T) {
			if name == "postgres" && testing.Short() {
				t.Skip("skipping integration test")
			}
			events, reads := open(t)
			ctx := context.Background()
			h := command.NewHandler(events, reads)
			create := func(given string, dead bool) uuid.UUID {
				t.Helper()
				in := command.CreatePersonInput{GivenName: given, Surname: "Example"}
				if dead {
					in.DeathDate = "1 JAN 1900"
				}
				return mustOK(h.CreatePerson(ctx, in)).ID
			}
			var dead []uuid.UUID
			var living uuid.UUID
			dead = append(dead, create("A", true))
			for range 110 {
				living = create("Living", false)
			}
			dead = append(dead, create("B", true), create("C", true), create("D", true))
			for range 5 {
				create("Living", false)
			}
			// Creating a person writes two entries: the person and its name.
			const logSize = 2 * (1 + 110 + 3 + 5)
			twice := func(ids ...uuid.UUID) []uuid.UUID {
				var out []uuid.UUID
				for _, id := range ids {
					out = append(out, id, id)
				}
				return out
			}

			history := query.NewHistoryService(events, query.NewPrivacyStore(reads))
			settings := repository.DefaultTreeSettings()
			settings.ViewersSeeLiving = false
			viewer := repository.ContextWithTreeSettings(
				repository.ContextWithPrincipal(ctx, repository.Principal{Role: repository.RoleViewer}), settings)
			owner := repository.ContextWithPrincipal(ctx, repository.Principal{Role: repository.RoleOwner})

			read := func(ctx context.Context, in query.GetGlobalHistoryInput) *query.ChangeHistoryResult {
				t.Helper()
				result, err := history.GetGlobalHistory(ctx, in)
				if err != nil {
					t.Fatalf("GetGlobalHistory(%+v): %v", in, err)
				}
				return result
			}
			subjects := func(result *query.ChangeHistoryResult) []uuid.UUID {
				ids := make([]uuid.UUID, len(result.Entries))
				for i, e := range result.Entries {
					ids[i] = e.EntityID
				}
				return ids
			}
			equal := func(label string, got, want []uuid.UUID) {
				t.Helper()
				if len(got) != len(want) {
					t.Fatalf("%s: subjects = %v, want %v", label, got, want)
				}
				for i := range got {
					if got[i] != want[i] {
						t.Fatalf("%s: subjects = %v, want %v", label, got, want)
					}
				}
			}

			first := read(viewer, query.GetGlobalHistoryInput{Limit: 4})
			equal("viewer's first page", subjects(first), twice(dead[:2]...))
			if !first.HasMore || !first.TotalWithheld || first.TotalCount != 0 {
				t.Errorf("viewer's first page: has_more=%v withheld=%v total=%d, want true, true, 0", first.HasMore, first.TotalWithheld, first.TotalCount)
			}
			last := read(viewer, query.GetGlobalHistoryInput{Limit: 4, After: new(first.Entries[3].ID)})
			equal("viewer's second page", subjects(last), twice(dead[2:]...))
			if last.HasMore || !last.TotalWithheld {
				t.Errorf("viewer's last page: has_more=%v withheld=%v, want false, true", last.HasMore, last.TotalWithheld)
			}
			odd := read(viewer, query.GetGlobalHistoryInput{Limit: 5})
			equal("viewer's page of five", subjects(odd), append(twice(dead[:2]...), dead[2]))
			if !odd.HasMore {
				t.Error("viewer's page of five: has_more = false while more follow")
			}

			livingEntry := read(owner, query.GetGlobalHistoryInput{Limit: 1, Offset: 2}).Entries[0]
			if livingEntry.EntityID == dead[0] {
				t.Fatal("owner's second entry is not a living person's")
			}
			for label, in := range map[string]query.GetGlobalHistoryInput{
				"an unknown cursor":              {Limit: 2, After: new(uuid.New())},
				"a cursor the viewer cannot see": {Limit: 2, After: new(livingEntry.ID)},
				"the nil UUID as a cursor":       {Limit: 2, After: new(uuid.Nil)},
			} {
				if _, err := history.GetGlobalHistory(viewer, in); !errors.Is(err, query.ErrHistoryAfterUnknown) {
					t.Errorf("viewer with %s: error = %v, want ErrHistoryAfterUnknown", label, err)
				}
			}
			if _, err := history.GetGlobalHistory(viewer, query.GetGlobalHistoryInput{Limit: 2, Offset: 2}); !errors.Is(err, query.ErrHistoryOffsetRefused) {
				t.Errorf("viewer with an offset: error = %v, want ErrHistoryOffsetRefused", err)
			}
			if _, err := history.GetGlobalHistory(owner, query.GetGlobalHistoryInput{Limit: 2, Offset: 2, After: new(first.Entries[3].ID)}); !errors.Is(err, query.ErrHistoryAfterWithOffset) {
				t.Errorf("owner with offset and after: error = %v, want ErrHistoryAfterWithOffset", err)
			}
			// A zero offset is no offset: it is not refused with a cursor.
			if _, err := history.GetGlobalHistory(owner, query.GetGlobalHistoryInput{Limit: 2, Offset: 0, After: new(first.Entries[3].ID)}); err != nil {
				t.Errorf("owner with after and a zero offset: error = %v, want none", err)
			}

			byOffset := read(owner, query.GetGlobalHistoryInput{Limit: 6, Offset: 222})
			equal("owner's page by offset", subjects(byOffset), twice(dead[1:]...))
			if byOffset.TotalWithheld || byOffset.TotalCount != logSize || !byOffset.HasMore || byOffset.Offset != 222 {
				t.Errorf("owner's page by offset: withheld=%v total=%d has_more=%v offset=%d, want false, %d, true, 222", byOffset.TotalWithheld, byOffset.TotalCount, byOffset.HasMore, byOffset.Offset, logSize)
			}
			lastLiving := read(owner, query.GetGlobalHistoryInput{Limit: 1, Offset: 221}).Entries[0]
			if lastLiving.EntityID != living {
				t.Fatalf("owner's entry 221 is about %s, want the last of the first living run %s", lastLiving.EntityID, living)
			}
			byCursor := read(owner, query.GetGlobalHistoryInput{Limit: 6, After: new(lastLiving.ID)})
			equal("owner's page by cursor", subjects(byCursor), twice(dead[1:]...))
			if byCursor.TotalWithheld || byCursor.TotalCount != logSize || !byCursor.HasMore {
				t.Errorf("owner's page by cursor: withheld=%v total=%d has_more=%v, want false, %d, true", byCursor.TotalWithheld, byCursor.TotalCount, byCursor.HasMore, logSize)
			}
		})
	}
}
