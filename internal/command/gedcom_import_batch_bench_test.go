package command

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/lib/pq"

	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/repository/postgres"
	"github.com/cacack/my-family/internal/repository/sqlite"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// BenchmarkImportBatching measures the wall time of a GEDCOM import that
// commits its writes in batches of records against today's import, which
// commits each append and each projection write on its own (ADR-018, #1651).
// It imports syntheticGedcom into a new database on SQLite (on disk) and on
// PostgreSQL (skipped without Docker or MYFAMILY_TEST_POSTGRES_URL), with the
// in-memory store as the floor. Run it with -benchtime=1x, for example
//
//	go test ./internal/command -run '^$' -bench ImportBatching -benchtime 1x -timeout 60m
//
// and set the file's people with MYFAMILY_BENCH_PEOPLE (default 50000).
//
// The batched runs are a prototype, not the importer: protoBatchDB wraps the
// database driver so that, while a batch is open, every transaction the
// stores begin becomes a savepoint inside it, and the import's progress
// callback commits the batch every N records. The importer itself is
// unchanged. "whole import" is one transaction for the whole store step.
func BenchmarkImportBatching(b *testing.B) {
	people := 50_000
	if n, err := strconv.Atoi(os.Getenv("MYFAMILY_BENCH_PEOPLE")); err == nil && n > 0 {
		people = n
	}
	file := syntheticGedcom(people)

	backends := []struct {
		name string
		open func(testing.TB) (*sql.DB, *protoBatch, *Handler)
	}{
		{"sqlite", protoSQLiteHandler},
		{"sqlite, tuned", protoSQLiteTunedHandler},
		{"postgres", protoPostgresHandler},
	}
	// 0 is today's import, with no batch; -1 is one batch for the whole import.
	sizes := []int{0, 100, 1000, -1}

	b.Run(fmt.Sprintf("%d people/memory", people), func(b *testing.B) {
		for b.Loop() {
			h := NewHandler(memory.NewEventStore(), memory.NewReadModelStore())
			result, err := h.ImportGedcom(context.Background(), ImportGedcomInput{Filename: "bench.ged", FileSize: int64(len(file)), Reader: bytes.NewReader(file)})
			if err != nil {
				b.Fatal(err)
			}
			reportImport(b, result)
		}
	})
	for _, backend := range backends {
		for _, size := range sizes {
			b.Run(fmt.Sprintf("%d people/%s/%s", people, backend.name, batchName(size)), func(b *testing.B) {
				for b.Loop() {
					_, batch, h := backend.open(b)
					result, err := protoImportBatched(context.Background(), h, batch, file, size, 0)
					if err != nil {
						b.Fatal(err)
					}
					reportImport(b, result)
				}
			})
		}
	}
}

func batchName(size int) string {
	switch size {
	case 0:
		return "today (no batch)"
	case -1:
		return "whole import"
	default:
		return fmt.Sprintf("batch %d", size)
	}
}

func reportImport(b *testing.B, result *ImportGedcomResult) {
	b.ReportMetric(float64(result.PersonsImported), "persons")
	b.ReportMetric(float64(result.FamiliesImported), "families")
	b.ReportMetric(float64(len(result.Errors)), "errors")
}

// protoImportBatched imports file through h, committing every size records
// (size 0: no batch, as today; size -1: one batch for the whole import). On
// an error the open batch is rolled back. stopAfter, when above 0, stops
// the import once that many records are stored (the callback runs before a
// record is stored, so Stop closes one callback early).
func protoImportBatched(ctx context.Context, h *Handler, batch *protoBatch, file []byte, size int, stopAfter int64) (*ImportGedcomResult, error) {
	var batchErr error
	stop := make(chan struct{})
	input := ImportGedcomInput{Filename: "bench.ged", FileSize: int64(len(file)), Reader: bytes.NewReader(file), Stop: stop}
	if size != 0 || stopAfter > 0 {
		input.OnProgress = func(p ImportProgress) {
			if p.Phase != ImportStoring || batchErr != nil {
				return
			}
			if stopAfter > 0 && p.Done == stopAfter-1 {
				close(stop)
			}
			switch {
			case size == 0:
			case !batch.open:
				batchErr = batch.begin(ctx)
			case size > 0 && p.Done > 0 && p.Done%int64(size) == 0:
				if batchErr = batch.commit(ctx); batchErr == nil {
					batchErr = batch.begin(ctx)
				}
			}
		}
	}
	result, err := h.ImportGedcom(ctx, input)
	if err = errors.Join(err, batchErr); err != nil {
		return nil, errors.Join(err, batch.rollback(ctx))
	}
	return result, batch.commit(ctx)
}

// protoSQLiteHandler is a handler on a new SQLite database on disk, opened as
// sqlite.OpenDB opens it but through protoBatchDB.
func protoSQLiteHandler(tb testing.TB) (*sql.DB, *protoBatch, *Handler) {
	tb.Helper()
	return protoSQLiteHandlerDSN(tb, "")
}

// protoSQLiteTuned are the pragmas the tuned SQLite runs add: a 64 MB page
// cache instead of SQLite's default 2 MB, so a batch's pages are not spilled
// to the WAL before it commits, and savepoint journals kept in memory instead
// of temporary files.
const protoSQLiteTuned = "&_pragma=cache_size(-65536)&_pragma=temp_store(memory)"

// protoSQLiteTunedHandler is protoSQLiteHandler with protoSQLiteTuned.
func protoSQLiteTunedHandler(tb testing.TB) (*sql.DB, *protoBatch, *Handler) {
	tb.Helper()
	return protoSQLiteHandlerDSN(tb, protoSQLiteTuned)
}

func protoSQLiteHandlerDSN(tb testing.TB, pragmas string) (*sql.DB, *protoBatch, *Handler) {
	tb.Helper()
	probe, err := sql.Open(sqlite.DriverName, "")
	if err != nil {
		tb.Fatal(err)
	}
	inner := probe.Driver()
	_ = probe.Close()
	db, batch := protoBatchDB(inner, sqlite.DSN(filepath.Join(tb.TempDir(), "bench.db"))+pragmas)
	tb.Cleanup(func() { db.Close() })
	eventStore, err := sqlite.NewEventStore(db)
	if err != nil {
		tb.Fatal(err)
	}
	readStore, err := sqlite.NewReadModelStore(db)
	if err != nil {
		tb.Fatal(err)
	}
	return db, batch, NewHandler(eventStore, readStore)
}

// protoPostgresHandler is a handler on a new PostgreSQL database, on one
// connection through protoBatchDB. It skips without a PostgreSQL server.
func protoPostgresHandler(tb testing.TB) (*sql.DB, *protoBatch, *Handler) {
	tb.Helper()
	db, batch := protoBatchDB(&pq.Driver{}, pgtest.NewDatabase(tb))
	tb.Cleanup(func() { db.Close() })
	eventStore, err := postgres.NewEventStore(db)
	if err != nil {
		tb.Fatal(err)
	}
	readStore, err := postgres.NewReadModelStore(db)
	if err != nil {
		tb.Fatal(err)
	}
	return db, batch, NewHandler(eventStore, readStore)
}

// protoBatchDB opens dsn through inner on ONE connection, so that a batch
// begun on it covers every statement the stores run. While the batch is
// open, a transaction a store begins is a savepoint in it: its commit
// releases the savepoint and its rollback undoes only its own writes, so a
// record that fails is still undone alone and reported.
func protoBatchDB(inner driver.Driver, dsn string) (*sql.DB, *protoBatch) {
	batch := &protoBatch{}
	db := sql.OpenDB(protoConnector{inner: inner, dsn: dsn, batch: batch})
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(time.Hour)
	batch.db = db
	return db, batch
}

// protoBatch is the batch open on a protoBatchDB, if any.
type protoBatch struct {
	db         *sql.DB
	open       bool
	savepoints int
}

func (p *protoBatch) begin(ctx context.Context) error {
	if _, err := p.db.ExecContext(ctx, "BEGIN"); err != nil {
		return err
	}
	p.open = true
	return nil
}

func (p *protoBatch) commit(ctx context.Context) error {
	if !p.open {
		return nil
	}
	p.open = false
	_, err := p.db.ExecContext(ctx, "COMMIT")
	return err
}

func (p *protoBatch) rollback(ctx context.Context) error {
	if !p.open {
		return nil
	}
	p.open = false
	_, err := p.db.ExecContext(ctx, "ROLLBACK")
	return err
}

type protoConnector struct {
	inner driver.Driver
	dsn   string
	batch *protoBatch
}

func (c protoConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.inner.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &protoConn{Conn: conn, batch: c.batch}, nil
}

func (c protoConnector) Driver() driver.Driver { return c.inner }

// protoConn passes everything to the driver's connection, but begins a
// savepoint instead of a transaction while a batch is open.
type protoConn struct {
	driver.Conn
	batch *protoBatch
}

func (c *protoConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *protoConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if c.batch.open {
		c.batch.savepoints++
		name := "proto_" + strconv.Itoa(c.batch.savepoints)
		if _, err := c.ExecContext(ctx, "SAVEPOINT "+name, nil); err != nil {
			return nil, err
		}
		return &protoSavepoint{conn: c, name: name}, nil
	}
	if b, ok := c.Conn.(driver.ConnBeginTx); ok {
		return b.BeginTx(ctx, opts)
	}
	return c.Conn.Begin() //nolint:staticcheck // the driver's fallback when it has no BeginTx
}

func (c *protoConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if p, ok := c.Conn.(driver.ConnPrepareContext); ok {
		return p.PrepareContext(ctx, query)
	}
	return c.Prepare(query)
}

func (c *protoConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if e, ok := c.Conn.(driver.ExecerContext); ok {
		return e.ExecContext(ctx, query, args)
	}
	return nil, driver.ErrSkip
}

func (c *protoConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if q, ok := c.Conn.(driver.QueryerContext); ok {
		return q.QueryContext(ctx, query, args)
	}
	return nil, driver.ErrSkip
}

func (c *protoConn) CheckNamedValue(v *driver.NamedValue) error {
	if n, ok := c.Conn.(driver.NamedValueChecker); ok {
		return n.CheckNamedValue(v)
	}
	return driver.ErrSkip
}

func (c *protoConn) ResetSession(ctx context.Context) error {
	if r, ok := c.Conn.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

type protoSavepoint struct {
	conn *protoConn
	name string
}

func (s *protoSavepoint) Commit() error {
	_, err := s.conn.ExecContext(context.Background(), "RELEASE SAVEPOINT "+s.name, nil)
	return err
}

func (s *protoSavepoint) Rollback() error {
	ctx := context.Background()
	if _, err := s.conn.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+s.name, nil); err != nil {
		return err
	}
	_, err := s.conn.ExecContext(ctx, "RELEASE SAVEPOINT "+s.name, nil)
	return err
}
