package api_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/repository/postgres"
	"github.com/cacack/my-family/internal/repository/sqlite"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// pausingTransactor runs the transactions of a TreeTransactor, and pauses
// one in its third savepoint, two records stored, until released.
type pausingTransactor struct {
	repository.TreeTransactor
	once    sync.Once
	reached chan struct{}
	release chan struct{}
}

func newPausingTransactor(inner repository.TreeTransactor) *pausingTransactor {
	return &pausingTransactor{TreeTransactor: inner, reached: make(chan struct{}), release: make(chan struct{})}
}

func (p *pausingTransactor) InTreeTransaction(ctx context.Context, fn func(repository.TreeTx) error) error {
	return p.TreeTransactor.InTreeTransaction(ctx, func(tx repository.TreeTx) error {
		return fn(&pausingTx{TreeTx: tx, p: p})
	})
}

type pausingTx struct {
	repository.TreeTx
	p     *pausingTransactor
	calls int
}

func (tx *pausingTx) Savepoint(ctx context.Context, fn func() error) error {
	tx.calls++
	if tx.calls == 3 {
		tx.p.once.Do(func() { close(tx.p.reached) })
		<-tx.p.release
	}
	return tx.TreeTx.Savepoint(ctx, fn)
}

// sqlTreeServers open an open-mode server on a new database of each SQL
// backend, whose imports pause in a pausingTransactor.
var sqlTreeServers = []struct {
	name string
	open func(t *testing.T) (*api.Server, *pausingTransactor)
}{
	{"sqlite", func(t *testing.T) (*api.Server, *pausingTransactor) {
		path := filepath.Join(t.TempDir(), "gate.db")
		db, err := sqlite.OpenDB(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		read, err := sqlite.NewReadModelStore(db)
		if err != nil {
			t.Fatal(err)
		}
		events, err := sqlite.NewEventStore(db)
		if err != nil {
			t.Fatal(err)
		}
		snapshots, err := sqlite.NewSnapshotStore(db)
		if err != nil {
			t.Fatal(err)
		}
		return treeServer(events, read, snapshots, sqlite.NewTreeTransactor(path, read))
	}},
	{"postgres", func(t *testing.T) (*api.Server, *pausingTransactor) {
		if testing.Short() {
			t.Skip("skipping integration test")
		}
		db, err := sql.Open("postgres", pgtest.NewDatabase(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		read, err := postgres.NewReadModelStore(db)
		if err != nil {
			t.Fatal(err)
		}
		events, err := postgres.NewEventStore(db)
		if err != nil {
			t.Fatal(err)
		}
		snapshots, err := postgres.NewSnapshotStore(db)
		if err != nil {
			t.Fatal(err)
		}
		return treeServer(events, read, snapshots, postgres.NewTreeTransactor(db, read))
	}},
}

func treeServer(events repository.EventStore, read repository.ReadModelStore, snapshots repository.SnapshotStore, transactor repository.TreeTransactor) (*api.Server, *pausingTransactor) {
	pausing := newPausingTransactor(transactor)
	server := api.NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen},
		events, read, snapshots, nil, api.WithImportStore(memory.NewImportStore()), api.WithTreeTransactor(pausing))
	return server, pausing
}

// personTotal is the total GET /persons reports.
func personTotal(t *testing.T, server *api.Server) int {
	t.Helper()
	rec := do(t, server, http.MethodGet, "/api/v1/persons", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /persons = %d: %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page.Total
}

const threePersons = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @I1@ INDI
1 NAME Ann /Import/
0 @I2@ INDI
1 NAME Bob /Import/
0 @I3@ INDI
1 NAME Cal /Import/
0 TRLR
`

// TestImport_TreeWritesRefusedAndReadsUnchanged: while an import stores its
// records, a change to the tree is refused with 409 import_running, a change
// to an account is not, and a read returns the tree as it was before the
// import; once it commits, both see it (ADR-018 §3, #2192).
func TestImport_TreeWritesRefusedAndReadsUnchanged(t *testing.T) {
	for _, backend := range sqlTreeServers {
		t.Run(backend.name, func(t *testing.T) {
			server, pausing := backend.open(t)
			if rec := do(t, server, http.MethodPost, "/api/v1/persons", `{"given_name":"Before","surname":"Import"}`); rec.Code != http.StatusCreated {
				t.Fatalf("create a person = %d: %s", rec.Code, rec.Body.String())
			}

			started := decodeReport(t, startImport(t, server, "three.ged", threePersons), http.StatusAccepted)
			select {
			case <-pausing.reached:
			case <-time.After(10 * time.Second):
				t.Fatal("the import never stored its records")
			}

			rec := do(t, server, http.MethodPost, "/api/v1/persons", `{"given_name":"During","surname":"Import"}`)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"import_running"`) || !strings.Contains(rec.Body.String(), "three.ged") {
				t.Errorf("create a person during the import = %d %s, want 409 import_running naming three.ged", rec.Code, rec.Body.String())
			}
			if rec := do(t, server, http.MethodPost, "/api/v1/auth/sign-out", ""); rec.Code == http.StatusConflict {
				t.Errorf("sign out during the import = 409, want it not refused: %s", rec.Body.String())
			}
			if got := personTotal(t, server); got != 1 {
				t.Errorf("GET /persons during the import = %d persons, want the 1 from before it", got)
			}

			close(pausing.release)
			if report := awaitImport(t, server, "/api/v1/gedcom/imports/"+started.ID); report.State != "completed" {
				t.Fatalf("import %s: %+v", report.State, report.Error)
			}
			awaitFinalized(t, server)
			if got := personTotal(t, server); got != 4 {
				t.Errorf("GET /persons after the import = %d persons, want 4", got)
			}
			if rec := do(t, server, http.MethodPost, "/api/v1/persons", `{"given_name":"After","surname":"Import"}`); rec.Code != http.StatusCreated {
				t.Errorf("create a person after the import = %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
