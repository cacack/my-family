package gedcom_test

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	moderncsqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/sqlite"
)

// sqliteVariableFloor is the historical SQLITE_MAX_VARIABLE_NUMBER, the
// lowest bound-variable limit SQLite builds in the wild still carry.
const sqliteVariableFloor = 999

// A viewer's export of a tree with more people, families and sources than
// SQLite will bind at once still passes its privacy filter: each whole-tree
// owner set reaches the store in one bound array, never one variable per id
// (#1903). The connection's limit is lowered to the historical floor, so a
// lookup that bound each id would fail here.
func TestExport_PrivacyFilterOverMoreOwnersThanSQLiteBinds(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping large-tree export in short mode")
	}
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "large.db")+"?_foreign_keys=on&_busy_timeout=5000")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	store, err := sqlite.NewReadModelStore(db)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := moderncsqlite.Limit(conn, sqlite3.SQLITE_LIMIT_VARIABLE_NUMBER, sqliteVariableFloor); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close() // back to the pool of one, keeping its limit
	overLimit := make([]any, sqliteVariableFloor+1)
	if _, err := db.ExecContext(ctx, "SELECT "+strings.Repeat("?,", len(overLimit)-1)+"?", overLimit...); err == nil {
		t.Fatal("the lowered variable limit does not bite; the test would prove nothing")
	}

	// Every kind of owner outnumbers the limit. Even people are dead and shown,
	// odd ones living and hidden; family i's one partner is person i; even
	// sources are private. Each owner has one photo.
	main := domain.MainBranchID
	now := time.Now().UTC()
	n := sqliteVariableFloor + 1
	photo := func(entityType string, id uuid.UUID, file string) {
		t.Helper()
		if err := store.SaveMedia(ctx, main, &repository.MediaReadModel{ID: uuid.New(), EntityType: entityType, EntityID: id,
			Title: file, MediaType: domain.MediaPhoto, Filename: file, Version: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range n {
		dead := i%2 == 0
		p := &repository.PersonReadModel{ID: uuid.New(), GivenName: fmt.Sprintf("P%d", i), Surname: "Hollis",
			FullName: fmt.Sprintf("P%d Hollis", i), BirthDateRaw: "1990", DeathEvidence: dead, Version: 1, UpdatedAt: now}
		if err := store.SavePerson(ctx, main, p); err != nil {
			t.Fatal(err)
		}
		photo("person", p.ID, fmt.Sprintf("p%d.jpg", i))
		f := &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &p.ID, Version: 1, UpdatedAt: now}
		if err := store.SaveFamily(ctx, main, f); err != nil {
			t.Fatal(err)
		}
		photo("family", f.ID, fmt.Sprintf("f%d.jpg", i))
		s := &repository.SourceReadModel{ID: uuid.New(), SourceType: domain.SourceOther, Title: fmt.Sprintf("S%d", i), Version: 1, UpdatedAt: now}
		if dead {
			s.Restriction = "confidential"
		}
		if err := store.SaveSource(ctx, main, s); err != nil {
			t.Fatal(err)
		}
		photo("source", s.ID, fmt.Sprintf("s%d.jpg", i))
	}

	visitor := repository.ContextWithPrincipal(ctx, repository.Principal{Role: repository.RoleViewer, Anonymous: true})
	var buf bytes.Buffer
	if _, err := gedcom.NewExporter(query.NewPrivacyStore(store)).Export(visitor, &buf); err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	if got, want := strings.Count(out, "1 FILE "), 3*n/2; got != want {
		t.Errorf("visitor export writes %d photos, want %d (half of each kind)", got, want)
	}
	for file, shown := range map[string]bool{
		"p0.jpg": true, "p1.jpg": false, "f0.jpg": true, "f1.jpg": false, "s0.jpg": false, "s1.jpg": true,
		fmt.Sprintf("p%d.jpg", n-2): true, fmt.Sprintf("p%d.jpg", n-1): false,
	} {
		if got := strings.Contains(out, "1 FILE "+file+"\n"); got != shown {
			t.Errorf("visitor export holds %s: %v, want %v", file, got, shown)
		}
	}
}
