package sqlite_test

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/sqlite"
)

// keptTables are the tables EmptyTree leaves as they are (#1869): the account,
// settings and geocoder cache tables the store migrations own, and the schema
// stamps.
var keptTables = map[string]bool{
	"users": true, "tree_memberships": true, "sessions": true, "api_tokens": true, "invites": true,
	"password_resets": true, "auth_audit": true, "site_settings": true, "tree_settings": true,
	"account_settings": true, "geocode_cache": true, "gedcom_imports": true, "store_schema": true, "read_model_schema": true,
}

// openTreeStores creates every genealogy store on a new database.
func openTreeStores(t *testing.T) (*sql.DB, *sqlite.EventStore, *sqlite.ReadModelStore, *sqlite.BranchStore) {
	t.Helper()
	db, cleanup := newTempDB(t)
	t.Cleanup(cleanup)
	events, err := sqlite.NewEventStore(db)
	if err != nil {
		t.Fatalf("event store: %v", err)
	}
	read, err := sqlite.NewReadModelStore(db)
	if err != nil {
		t.Fatalf("read model store: %v", err)
	}
	branches, err := sqlite.NewBranchStore(db)
	if err != nil {
		t.Fatalf("branch store: %v", err)
	}
	if _, err := sqlite.NewSnapshotStore(db); err != nil {
		t.Fatalf("snapshot store: %v", err)
	}
	return db, events, read, branches
}

// TestEmptyTree_CoversEveryTreeTable fails when a table is added without
// saying whether emptying the tree clears it or keeps it.
func TestEmptyTree_CoversEveryTreeTable(t *testing.T) {
	db, _, _, _ := openTreeStores(t)
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	defer rows.Close()
	var schema []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if !keptTables[name] {
			schema = append(schema, name)
		}
	}
	cleared := sqlite.TreeTables()
	sort.Strings(schema)
	sort.Strings(cleared)
	if strings.Join(schema, ",") != strings.Join(cleared, ",") {
		t.Errorf("tree tables in the schema:\n %v\nEmptyTree clears:\n %v", schema, cleared)
	}
}

func TestEmptyTree_ClearsTheTree(t *testing.T) {
	ctx := context.Background()
	db, events, read, branches := openTreeStores(t)
	personID := uuid.New()
	created := domain.PersonCreated{BaseEvent: domain.BaseEvent{ID: uuid.New(), Timestamp: time.Now()},
		PersonID: personID, GivenName: "Ada", Surname: "Example"}
	if err := events.Append(ctx, personID, "Person", []domain.Event{created}, -1, repository.MainScope); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := read.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{ID: personID, GivenName: "Ada", Surname: "Example", Version: 1, UpdatedAt: time.Now()}); err != nil {
		t.Fatalf("save person: %v", err)
	}
	if err := branches.Create(ctx, &domain.Branch{ID: uuid.New(), Name: "research", Status: domain.BranchStatusActive}); err != nil {
		t.Fatalf("create branch: %v", err)
	}

	if err := sqlite.EmptyTree(ctx, db); err != nil {
		t.Fatalf("EmptyTree: %v", err)
	}
	for _, table := range sqlite.TreeTables() {
		var n int
		if err := db.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s", table)).Scan(&n); err != nil { // #nosec G201 -- table names come from the package's own list
			t.Fatalf("count %s: %v", table, err)
		}
		if n != 0 {
			t.Errorf("%s holds %d rows after the empty, want none", table, n)
		}
	}
	// The emptied log takes the same stream again, from its first version.
	if err := events.Append(ctx, personID, "Person", []domain.Event{created}, -1, repository.MainScope); err != nil {
		t.Errorf("append after the empty: %v", err)
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.EmptyTree(ctx, db); err == nil {
		t.Error("EmptyTree on a closed database succeeded")
	}
}
