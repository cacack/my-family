package sqlite_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/sqlite"
)

// TestAccountStore_CleanupUsesIndexes pins that the expired-session and
// audit-retention deletes search an index instead of scanning their table
// (#1433). The session delete ORs two times, so it needs one index per time.
func TestAccountStore_CleanupUsesIndexes(t *testing.T) {
	db, err := sqlite.OpenDB(filepath.Join(t.TempDir(), "myfamily.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := sqlite.NewAccountStore(db); err != nil {
		t.Fatalf("NewAccountStore: %v", err)
	}
	wantIndexes := map[string][]string{
		"sessions":      {"idx_sessions_last_seen_at", "idx_sessions_created_at"},
		"auth_audit":    {"idx_auth_audit_at"},
		"geocode_cache": {"idx_geocode_cache_stored_at"},
	}
	for table, query := range sqlite.CleanupDeletes {
		args := make([]any, strings.Count(query, "?"))
		for i := range args {
			args[i] = "2026-01-01T00:00:00.000000Z"
		}
		rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatalf("%s: explain: %v", table, err)
		}
		var steps []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatalf("%s: scan plan: %v", table, err)
			}
			steps = append(steps, detail)
		}
		if err := rows.Close(); err != nil {
			t.Fatalf("%s: plan: %v", table, err)
		}
		plan := strings.Join(steps, " | ")
		t.Logf("%s: %s", table, plan)
		if strings.Contains(plan, "SCAN "+table) {
			t.Errorf("%s: plan %q scans the table", table, plan)
		}
		for _, index := range wantIndexes[table] {
			if !strings.Contains(plan, "USING INDEX "+index) {
				t.Errorf("%s: plan %q, want a search of %s", table, plan, index)
			}
		}
	}
}

// TestAccountStore_CreateUserRacesAcrossConnections pins that concurrent
// creates of one username through two database handles on the same file,
// which do overlap (each handle has its own connection), leave exactly one
// winner and give every loser ErrUsernameTaken, never a raw constraint or
// SQLITE_BUSY error (#1451, #1654). The account contract's racing case cannot
// show this: one store's single connection runs its creates one at a time.
func TestAccountStore_CreateUserRacesAcrossConnections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "myfamily.db")
	stores := make([]*sqlite.AccountStore, 2)
	for i := range stores {
		db, err := sqlite.OpenDB(path)
		if err != nil {
			t.Fatalf("open database handle %d: %v", i, err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if stores[i], err = sqlite.NewAccountStore(db); err != nil {
			t.Fatalf("NewAccountStore on handle %d: %v", i, err)
		}
	}

	ctx := context.Background()
	const rounds, racers = 10, 8
	for round := range rounds {
		username := fmt.Sprintf("racer%d", round)
		start := make(chan struct{})
		errs := make(chan error, racers)
		var wg sync.WaitGroup
		for i := range racers {
			store := stores[i%len(stores)]
			wg.Go(func() {
				user := &repository.User{
					ID: uuid.New(), Username: username, DisplayName: "Racer",
					PasswordHash: "$argon2id$hash", CreatedAt: time.Now().UTC(),
				}
				<-start
				errs <- store.CreateUser(ctx, user, repository.DefaultTreeID, repository.RoleViewer)
			})
		}
		close(start)
		wg.Wait()
		close(errs)
		var won int
		for err := range errs {
			switch {
			case err == nil:
				won++
			case !errors.Is(err, repository.ErrUsernameTaken):
				t.Errorf("round %d: racing CreateUser: err = %v, want nil or ErrUsernameTaken", round, err)
			}
		}
		if won != 1 {
			t.Errorf("round %d: racing CreateUser: %d creates succeeded, want 1", round, won)
		}
	}
}
