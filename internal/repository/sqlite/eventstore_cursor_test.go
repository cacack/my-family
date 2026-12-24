package sqlite_test

import (
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/testutil/eventstoretest"
)

func TestEventStore_GlobalHistoryCursor(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()
	eventstoretest.RunGlobalHistoryCursor(t, store)
}

func TestReadBranchTypes(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()
	eventstoretest.RunReadBranchTypes(t, store)
}

// TestReadBranchTypes_UsesIndex pins that a page of a log starts at its cursor
// and needs no sort: a replay reads many (#1613).
func TestReadBranchTypes_UsesIndex(t *testing.T) {
	store, cleanup := setupTestDB(t)
	defer cleanup()
	for _, except := range []bool{false, true} {
		plan, err := store.ReadBranchTypesPlan(repository.EventTypeFilter{Types: []string{"MediaCreated", "MediaRestored"}, Except: except})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(plan, "idx_events_branch_position (branch_id=? AND position>?)") || strings.Contains(plan, "TEMP B-TREE") {
			t.Errorf("except %v: plan %q, want an ordered walk of idx_events_branch_position", except, plan)
		}
	}
}
