package command

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/cacack/my-family/internal/repository"
)

// TestImportBatchProto_StoresWhatTheImporterStores checks that the batching
// prototype BenchmarkImportBatching times (ADR-018) stores what today's import
// stores, on SQLite: the same persons (names, birth dates and places), the same row counts and
// the same event types in the same order.
func TestImportBatchProto_StoresWhatTheImporterStores(t *testing.T) {
	if testing.Short() {
		t.Skip("imports on SQLite three times")
	}
	file := syntheticGedcom(300)
	want := protoImportStored(t, file, 0)
	if want.persons != 300 || want.families != 100 {
		t.Fatalf("today's import stored %+v, want 300 persons and 100 families", want)
	}
	for _, size := range []int{100, -1} {
		t.Run(batchName(size), func(t *testing.T) {
			if got := protoImportStored(t, file, size); !reflect.DeepEqual(got, want) {
				t.Errorf("stored %+v, want %+v as today", got, want)
			}
		})
	}
}

// protoImportStored imports file into a new SQLite database in batches of
// size records and returns what it stored.
func protoImportStored(t *testing.T, file []byte, size int) protoCounts {
	t.Helper()
	_, batch, h := protoSQLiteHandler(t)
	result, err := protoImportBatched(context.Background(), h, batch, file, size, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("errors: %v", result.Errors)
	}
	return protoStored(t, h)
}

// TestImportBatchProto_StoppedWholeImportLeavesNothing checks the atomicity
// ADR-018 decides on: an import that is one transaction and is stopped
// partway leaves no record and no event behind, where today's import keeps
// the records stored before the stop.
func TestImportBatchProto_StoppedWholeImportLeavesNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("imports on SQLite twice")
	}
	file := syntheticGedcom(300)
	for _, tc := range []struct {
		size        int
		wantPersons bool
	}{{0, true}, {-1, false}} {
		t.Run(batchName(tc.size), func(t *testing.T) {
			_, batch, h := protoSQLiteHandler(t)
			_, err := protoImportBatched(context.Background(), h, batch, file, tc.size, 150)
			if !errors.Is(err, ErrImportCancelled) {
				t.Fatalf("err = %v, want ErrImportCancelled", err)
			}
			got := protoStored(t, h)
			if (got.persons > 0) != tc.wantPersons || (got.events > 0) != tc.wantPersons {
				t.Errorf("after the stop: %d persons, %d events; want some: %v", got.persons, got.events, tc.wantPersons)
			}
			if tc.wantPersons && got.persons != 149 {
				t.Errorf("after the stop: %d persons, want the 149 stored before the 150th record", got.persons)
			}
			if !tc.wantPersons && (got.families != 0 || got.sources != 0 || got.repositories != 0) {
				t.Errorf("after the stop: %d families, %d sources, %d repositories; want none", got.families, got.sources, got.repositories)
			}
		})
	}
}

// TestImportBatchProto_SavepointUndoesOnlyItsWrites checks what keeps the
// per-record error report in a batch: a store transaction rolled back inside
// an open batch undoes its own writes and none of the batch's others.
func TestImportBatchProto_SavepointUndoesOnlyItsWrites(t *testing.T) {
	ctx := context.Background()
	db, batch, _ := protoSQLiteHandler(t)
	if _, err := db.ExecContext(ctx, "CREATE TABLE proto_rows (n INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err := batch.begin(ctx); err != nil {
		t.Fatal(err)
	}
	for n, commit := range []bool{true, false, true} {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO proto_rows (n) VALUES (?)", n); err != nil {
			t.Fatal(err)
		}
		if commit {
			err = tx.Commit()
		} else {
			err = tx.Rollback()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.commit(ctx); err != nil {
		t.Fatal(err)
	}
	var count, sum int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*), SUM(n) FROM proto_rows").Scan(&count, &sum); err != nil {
		t.Fatal(err)
	}
	if count != 2 || sum != 2 {
		t.Errorf("rows = %d (sum %d), want 2 (rows 0 and 2)", count, sum)
	}
}

// protoCounts is what an import stored: the rows of each kind, the persons'
// names (sorted) and the events' types (in log order).
type protoCounts struct {
	persons, families, sources, repositories, events int
	names                                            []string
	eventTypes                                       []string
}

// protoStored returns what h's stores hold.
func protoStored(t *testing.T, h *Handler) protoCounts {
	t.Helper()
	ctx := context.Background()
	persons, err := repository.ListAll(ctx, 500, h.readStore.ListPersons)
	if err != nil {
		t.Fatal(err)
	}
	_, families, err := h.readStore.ListFamilies(ctx, repository.ListOptions{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, sources, err := h.readStore.ListSources(ctx, repository.ListOptions{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, repositories, err := h.readStore.ListRepositories(ctx, repository.ListOptions{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	events, err := h.eventStore.ReadAll(ctx, 0, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	got := protoCounts{persons: len(persons), families: families, sources: sources, repositories: repositories, events: len(events)}
	for _, p := range persons {
		got.names = append(got.names, p.FullName+"|"+p.BirthDateRaw+"|"+p.BirthPlace)
	}
	sort.Strings(got.names)
	for _, e := range events {
		got.eventTypes = append(got.eventTypes, e.EventType)
	}
	return got
}
