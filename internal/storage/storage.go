// Package storage selects and constructs the repository stores the server runs
// on (ADR-002). It is the single place that turns configuration into a concrete
// backend, so `serve` and the tests that exercise it build stores the same way.
//
// Selection, in order:
//
//  1. DEMO_MODE        -> in-memory stores (sample data, reset on demand, no persistence)
//  2. DATABASE_URL set -> PostgreSQL at that URL
//  3. otherwise        -> SQLite at SQLITE_PATH (default ./myfamily.db)
//
// Every SQL backend keeps all eight stores (event log, read model, snapshots,
// branch registry, settings, accounts, geocoder cache, import reports) in ONE database, which is the only topology the config
// surface can express (DB-006). Opening the stores also brings the schema up to
// date: the tables a rebuild does not re-create (event log, accounts,
// settings, geocoder cache, import reports) by numbered migrations, applied automatically, and a database a
// newer release migrated is refused before anything is touched (ADR-011); the
// read model and registries by the DDL each store runs when it is constructed.
// A server's Open then refuses a read model stamped with another schema version
// than this binary's, and asks for `myfamily rebuild` (#680, ADR-006).
//
// There is deliberately no silent fallback: if the selected backend cannot be
// opened (unreachable PostgreSQL, or a SQLite file in a missing directory) Open
// returns an error and the server refuses to start rather than quietly running
// in memory and losing every write on restart.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/geocode"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/repository/postgres"
	"github.com/cacack/my-family/internal/repository/sqlite"
)

// Backend names a storage implementation.
type Backend string

// The storage backends Open can construct.
const (
	BackendMemory   Backend = "memory"
	BackendSQLite   Backend = "sqlite"
	BackendPostgres Backend = "postgres"
)

// MemoryStores holds the concrete in-memory stores, which demo mode needs for
// its reset endpoint (the repository interfaces carry no Reset).
type MemoryStores struct {
	Events    *memory.EventStore
	ReadModel *memory.ReadModelStore
	Snapshots *memory.SnapshotStore
	Branches  *memory.BranchStore
	Settings  *memory.SettingsStore
	Accounts  *memory.AccountStore
}

// Stores is an opened set of repositories plus what is needed to describe and
// release them.
type Stores struct {
	// Backend is the implementation actually in use.
	Backend Backend
	// Location describes where the data lives, safe to log: the SQLite path,
	// or the PostgreSQL URL with any password redacted.
	Location string

	Events    repository.EventStore
	ReadModel repository.ReadModelStore
	Snapshots repository.SnapshotStore
	Branches  repository.BranchStore
	Settings  repository.SettingsStore
	// Accounts holds users, memberships and sessions: neither event log nor
	// read model, so RebuildReadModel leaves it alone (ADR-007).
	Accounts repository.AccountStore
	// GeocodeCache keeps the geocoder's answers across restarts (#1874). It
	// is nil for BackendMemory, whose Lookup caches in memory.
	GeocodeCache geocode.Store
	// Imports keeps the report of each GEDCOM import across restarts (#2120).
	Imports repository.ImportStore
	// Transactor stores a GEDCOM import's records in one transaction of the
	// event log and the read model (ADR-018).
	Transactor repository.TreeTransactor

	// Memory is non-nil only for BackendMemory.
	Memory *MemoryStores

	db     *sql.DB
	lock   dbLock
	access Access

	media     *mediafiles.Dir // nil unless OpenMediaDir opened one
	mediaLock *mediaLock      // nil only for BackendMemory
}

// Describe returns a one-line, log-safe description of the store in use.
func (s *Stores) Describe() string {
	switch s.Backend {
	case BackendSQLite:
		return "SQLite (" + s.Location + ")"
	case BackendPostgres:
		return "PostgreSQL (" + s.Location + ")"
	default:
		return "In-memory (no persistence)"
	}
}

// Close releases the database lock and the underlying database connection.
// It is a no-op for the in-memory backend and safe to call more than once.
func (s *Stores) Close() error {
	var errs []error
	if s.lock != nil {
		if err := s.lock.close(); err != nil {
			errs = append(errs, fmt.Errorf("release %s database lock: %w", s.Backend, err))
		}
		s.lock = nil
	}
	if s.db != nil {
		if err := s.db.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close %s database: %w", s.Backend, err))
		}
		s.db = nil
	}
	return errors.Join(errs...)
}

// ErrRebuildMemory is returned by RebuildReadModel on the in-memory backend,
// whose event log does not outlive the process, so there is nothing to repair.
var ErrRebuildMemory = errors.New("the in-memory backend has no persistent read model to rebuild; unset DEMO_MODE")

// RebuildReadModel empties the read model and replays the event log into it
// (#845); see repository.RebuildReadModel. The stores must have been opened
// for AccessRebuild, whose lock keeps every server out meanwhile (#1232).
func (s *Stores) RebuildReadModel(ctx context.Context) (repository.RebuildResult, error) {
	if s.Backend == BackendMemory {
		return repository.RebuildResult{}, ErrRebuildMemory
	}
	if s.access != AccessRebuild {
		return repository.RebuildResult{}, ErrRebuildNotExclusive
	}
	return repository.RebuildReadModel(ctx, s.Events, s.ReadModel, s.Branches, s.Snapshots)
}

// ProjectionFailureWarning returns a log line saying the read model is behind
// the event log, because a rebuild did not finish or naming the oldest failed
// projection, or "" when neither is recorded (#845).
func (s *Stores) ProjectionFailureWarning(ctx context.Context) string {
	state, err := s.ReadModel.GetRebuildState(ctx)
	if err != nil {
		return fmt.Sprintf("Warning: could not check for an unfinished rebuild: %v", err)
	}
	if state != nil {
		return "Warning: the read model is out of sync with the event log: a `myfamily rebuild` did not finish. " +
			"Stop the server and run `myfamily rebuild` again to repair it."
	}
	failures, err := s.ReadModel.ListProjectionFailures(ctx, 1)
	if err != nil {
		return fmt.Sprintf("Warning: could not check for failed projections: %v", err)
	}
	if len(failures) == 0 {
		return ""
	}
	f := failures[0]
	return fmt.Sprintf("Warning: the read model is out of sync with the event log: projecting %s (stream %s, version %d) failed at %s. "+
		"Stop the server and run `myfamily rebuild` to repair it.",
		f.EventType, f.StreamID, f.Version, f.FailedAt.Format("2006-01-02T15:04:05Z07:00"))
}

// Select reports which backend Open would construct for cfg.
func Select(cfg *config.Config) Backend {
	switch {
	case cfg.DemoMode:
		return BackendMemory
	case cfg.UsePostgreSQL():
		return BackendPostgres
	default:
		return BackendSQLite
	}
}

// Open selects a backend from cfg (see Select) and constructs all eight stores
// over it, running each store's schema setup. A SQL backend is first locked
// for access (see Access), so Open fails with ErrServerRunning or
// ErrRebuildRunning, before touching the database, when the two would
// overlap. The caller must Close the result, which releases the lock.
func Open(cfg *config.Config, access Access) (*Stores, error) {
	switch Select(cfg) {
	case BackendMemory:
		return OpenMemory(), nil
	case BackendPostgres:
		return OpenPostgres(cfg.DatabaseURL, access)
	default:
		return OpenSQLite(cfg.SQLitePath, access)
	}
}

// OpenMemory constructs the in-memory stores.
func OpenMemory() *Stores {
	events := memory.NewEventStore()
	mem := &MemoryStores{
		Events:    events,
		ReadModel: memory.NewReadModelStore(),
		Snapshots: memory.NewSnapshotStore(events),
		Branches:  memory.NewBranchStore(),
		Settings:  memory.NewSettingsStore(),
		Accounts:  memory.NewAccountStore(),
	}
	return &Stores{
		Backend:    BackendMemory,
		Location:   "memory",
		Events:     mem.Events,
		ReadModel:  mem.ReadModel,
		Snapshots:  mem.Snapshots,
		Branches:   mem.Branches,
		Settings:   mem.Settings,
		Accounts:   mem.Accounts,
		Imports:    memory.NewImportStore(),
		Transactor: memory.NewTreeTransactor(mem.Events, mem.ReadModel),
		Memory:     mem,
	}
}

// OpenSQLite opens (creating if needed) the SQLite database at path and
// constructs all eight stores over it, holding the lock for access on the file
// lockPath(path) until Close.
func OpenSQLite(path string, access Access) (*Stores, error) {
	db, lock, err := lockSQLite(path, access)
	if err != nil {
		return nil, err
	}
	// The read model is constructed FIRST: on a pre-#733 database it renames
	// its old `events` table to `life_events`, which the event store otherwise
	// refuses to touch (sqlite.ErrReadModelEventsTable).
	var readModel *sqlite.ReadModelStore
	s, err := build(BackendSQLite, path, db, lock, access,
		sqlite.NewStoreMigrator,
		func(db *sql.DB) (repository.ReadModelStore, error) {
			store, err := sqlite.NewReadModelStore(db)
			readModel = store
			return store, err
		},
		func(db *sql.DB) (repository.EventStore, error) { return sqlite.NewEventStore(db) },
		func(db *sql.DB) (repository.SnapshotStore, error) { return sqlite.NewSnapshotStore(db) },
		func(db *sql.DB) (repository.BranchStore, error) { return sqlite.NewBranchStore(db) },
		func(db *sql.DB) (repository.SettingsStore, error) { return sqlite.NewSettingsStore(db) },
		func(db *sql.DB) (repository.AccountStore, error) { return sqlite.NewAccountStore(db) },
		func(db *sql.DB) (geocode.Store, error) { return sqlite.NewGeocodeCacheStore(db) },
		func(db *sql.DB) (repository.ImportStore, error) { return sqlite.NewImportStore(db) },
	)
	if err != nil {
		return nil, err
	}
	transactor := sqlite.NewTreeTransactor(path, readModel)
	// SQLite takes one writer at a time: account and geocode-cache writes
	// give way to an import's transaction rather than wait for its write
	// lock (ADR-018 §3).
	s.Accounts = transactor.GuardAccounts(s.Accounts)
	s.GeocodeCache = transactor.GuardGeocodeCache(s.GeocodeCache)
	s.Transactor = transactor
	s.mediaLock = sqliteMediaLock(path)
	return s, nil
}

// lockSQLite locks the SQLite database at path for access, then opens it.
func lockSQLite(path string, access Access) (*sql.DB, dbLock, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil, errors.New("SQLite storage selected but SQLITE_PATH is empty")
	}
	lock, err := openFileLock(lockPath(path))
	if err != nil {
		return nil, nil, fmt.Errorf("open SQLite database %q: lock file: %w", path, err)
	}
	if err := acquire(lock, access); err != nil {
		return nil, nil, errors.Join(fmt.Errorf("open SQLite database %q: %w", path, err), lock.close())
	}
	db, err := sqlite.OpenDB(path)
	if err != nil {
		return nil, nil, errors.Join(fmt.Errorf("open SQLite database %q: %w", path, err), lock.close())
	}
	return db, lock, nil
}

// lockPath returns the lock file for the SQLite database at path: the
// database's real path, with symlinks resolved, plus ".lock". Without that, a
// server and a rebuild naming one database through a symlink to the file and
// through its real path would lock different files. A path that does not
// resolve (no database yet) is used as given.
func lockPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return path + ".lock"
}

// OpenPostgres connects to the PostgreSQL database at connStr and constructs
// all eight stores over it, holding a session advisory lock for access on a
// connection of its own until Close.
//
// No error it returns carries the connection string's password: lib/pq repeats
// the raw DSN in some of its errors (notably URL parse failures), so driver
// errors are scrubbed before they are wrapped, and a URL-shaped string that
// does not parse is rejected before it reaches the driver at all.
func OpenPostgres(connStr string, access Access) (*Stores, error) {
	db, lock, location, err := lockPostgres(connStr, access)
	if err != nil {
		return nil, err
	}
	// Read model first, for the same pre-#733 reason as SQLite.
	var readModel *postgres.ReadModelStore
	s, err := build(BackendPostgres, location, db, lock, access,
		postgres.NewStoreMigrator,
		func(db *sql.DB) (repository.ReadModelStore, error) {
			store, err := postgres.NewReadModelStore(db)
			readModel = store
			return store, err
		},
		func(db *sql.DB) (repository.EventStore, error) { return postgres.NewEventStore(db) },
		func(db *sql.DB) (repository.SnapshotStore, error) { return postgres.NewSnapshotStore(db) },
		func(db *sql.DB) (repository.BranchStore, error) { return postgres.NewBranchStore(db) },
		func(db *sql.DB) (repository.SettingsStore, error) { return postgres.NewSettingsStore(db) },
		func(db *sql.DB) (repository.AccountStore, error) { return postgres.NewAccountStore(db) },
		func(db *sql.DB) (geocode.Store, error) { return postgres.NewGeocodeCacheStore(db) },
		func(db *sql.DB) (repository.ImportStore, error) { return postgres.NewImportStore(db) },
	)
	if err != nil {
		return nil, err
	}
	s.Transactor = postgres.NewTreeTransactor(db, readModel)
	s.mediaLock = postgresMediaLock(db)
	return s, nil
}

// lockPostgres connects to the PostgreSQL database at connStr and locks it
// for access, returning the log-safe location as well.
func lockPostgres(connStr string, access Access) (*sql.DB, dbLock, string, error) {
	if strings.Contains(connStr, "://") {
		if !validURL(connStr) {
			// Deliberately not wrapping err: url.Error quotes the whole input,
			// and even its fragment (e.g. an invalid escape) is part of the
			// password.
			return nil, nil, "", errors.New("DATABASE_URL is not a valid URL; " +
				"check that special characters in the password (such as %, @, / or spaces) are percent-encoded")
		}
	}
	location := redactPostgres(connStr)
	db, err := postgres.OpenDB(connStr)
	if err != nil {
		return nil, nil, "", fmt.Errorf("open PostgreSQL database %s: %w", location, scrubError(err, connStr))
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		return nil, nil, "", errors.Join(fmt.Errorf("open PostgreSQL database %s: lock connection: %w", location, scrubError(err, connStr)), db.Close())
	}
	lock := &advisoryLock{conn: conn, key: advisoryLockKey}
	if err := acquire(lock, access); err != nil {
		return nil, nil, "", errors.Join(fmt.Errorf("open PostgreSQL database %s: %w", location, err), lock.close(), db.Close())
	}
	return db, lock, location, nil
}

// build constructs the stores over db in a fixed order and closes db and
// releases lock if any step fails, so a failed Open leaks nothing. It first
// refuses a store schema newer than this binary's (repository.ErrStoreSchemaNewer),
// for every access, before anything is constructed. The read model comes next,
// because on a pre-#733 database it renames its old `events` table out of the
// event log's way (DB-007); then the store migrations run, and the other
// stores are constructed. For AccessServe it then refuses a read model whose
// schema version is not this binary's (repository.CheckReadModelSchema).
func build(
	backend Backend,
	location string,
	db *sql.DB,
	lock dbLock,
	access Access,
	newMigrator func(*sql.DB) *repository.StoreMigrator,
	newReadModel func(*sql.DB) (repository.ReadModelStore, error),
	newEvents func(*sql.DB) (repository.EventStore, error),
	newSnapshots func(*sql.DB) (repository.SnapshotStore, error),
	newBranches func(*sql.DB) (repository.BranchStore, error),
	newSettings func(*sql.DB) (repository.SettingsStore, error),
	newAccounts func(*sql.DB) (repository.AccountStore, error),
	newGeocodeCache func(*sql.DB) (geocode.Store, error),
	newImports func(*sql.DB) (repository.ImportStore, error),
) (*Stores, error) {
	s := &Stores{Backend: backend, Location: location, db: db, lock: lock, access: access}
	fail := func(what string, err error) (*Stores, error) {
		return nil, errors.Join(
			fmt.Errorf("initialize %s %s store: %w", backend, what, err),
			s.Close(),
		)
	}
	ctx := context.Background()
	migrator := newMigrator(db)
	if err := migrator.Check(ctx); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	var err error
	if s.ReadModel, err = newReadModel(db); err != nil {
		return fail("read model", err)
	}
	if err := migrator.Run(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("migrate %s store schema: %w", backend, err), s.Close())
	}
	if s.Events, err = newEvents(db); err != nil {
		return fail("event", err)
	}
	if s.Snapshots, err = newSnapshots(db); err != nil {
		return fail("snapshot", err)
	}
	if s.Branches, err = newBranches(db); err != nil {
		return fail("branch", err)
	}
	if s.Settings, err = newSettings(db); err != nil {
		return fail("settings", err)
	}
	if s.Accounts, err = newAccounts(db); err != nil {
		return fail("account", err)
	}
	if s.GeocodeCache, err = newGeocodeCache(db); err != nil {
		return fail("geocode cache", err)
	}
	if s.Imports, err = newImports(db); err != nil {
		return fail("import", err)
	}
	// A server never runs on a read model of another schema version, which it
	// might not be able to read or write; the rebuild is what fixes that, so
	// it is not checked (#680).
	if access == AccessServe {
		if err := repository.CheckReadModelSchema(ctx, s.Events, s.ReadModel); err != nil {
			return nil, errors.Join(err, s.Close())
		}
	}
	return s, nil
}

// validURL reports whether a URL-form connection string parses cleanly,
// including its query (whose malformed pairs url.URL.Query would drop).
func validURL(connStr string) bool {
	u, err := url.Parse(connStr)
	if err != nil {
		return false
	}
	_, err = url.ParseQuery(u.RawQuery)
	return err == nil
}

// redactPostgres returns a log-safe rendering of a PostgreSQL connection
// string: a URL with its password masked, or a placeholder for the key=value
// form (which cannot be redacted reliably and may carry a password).
func redactPostgres(connStr string) string {
	u, err := url.Parse(connStr)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "connection string not shown"
	}
	// lib/pq also accepts the password as a query parameter. u.Query() would
	// silently drop a malformed pair (and leave it in RawQuery), so a query
	// that does not parse cleanly is not shown at all.
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "connection string not shown"
	}
	if q.Has("password") {
		q.Set("password", "xxxxx")
		u.RawQuery = q.Encode()
	}
	return u.Redacted()
}

// PostgresIdentity names the database a PostgreSQL connection string opens,
// for a key that is hashed and never shown: the log-safe location of a URL,
// or the key=value form with its password masked. Unlike the location, it
// tells apart key=value strings that differ in anything but the password.
func PostgresIdentity(connStr string) string {
	if strings.Contains(connStr, "://") {
		return redactPostgres(connStr)
	}
	return passwordKV.ReplaceAllString(connStr, "password=xxxxx")
}

// passwordKV matches a password in lib/pq's key=value connection-string form,
// quoted or bare.
var passwordKV = regexp.MustCompile(`(?i)\bpassword\s*=\s*('(?:[^'\\]|\\.)*'|\S+)`)

// postgresSecrets returns the substrings of connStr that must never appear in
// output: the whole string and every form of its password (URL userinfo, the
// password query parameter, or the key=value password), escaped and unescaped.
func postgresSecrets(connStr string) []string {
	secrets := []string{connStr}
	add := func(v string) {
		if v == "" {
			return
		}
		secrets = append(secrets, v)
		if unq, err := url.PathUnescape(v); err == nil && unq != v {
			secrets = append(secrets, unq)
		}
		if unq, err := url.QueryUnescape(v); err == nil && unq != v {
			secrets = append(secrets, unq)
		}
		if t := strings.Trim(v, "'"); t != v {
			secrets = append(secrets, t)
		}
	}
	if u, err := url.Parse(connStr); err == nil {
		if pw, ok := u.User.Password(); ok {
			add(pw)
			add(url.PathEscape(pw))
			add(url.QueryEscape(pw))
		}
		for _, pw := range u.Query()["password"] {
			add(pw)
			add(url.QueryEscape(pw))
		}
	}
	for _, m := range passwordKV.FindAllStringSubmatch(connStr, -1) {
		add(m[1])
	}
	return secrets
}

// scrubbedError is a driver error whose text has had the connection string's
// secrets removed. It still unwraps to the original for errors.Is/As.
type scrubbedError struct {
	msg string
	err error
}

func (e *scrubbedError) Error() string { return e.msg }
func (e *scrubbedError) Unwrap() error { return e.err }

// scrubError removes the connection string and its password from err's text.
func scrubError(err error, connStr string) error {
	msg := err.Error()
	secrets := postgresSecrets(connStr)
	// Longest first, so the whole DSN is replaced before its password is.
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	for _, s := range secrets {
		if s == connStr {
			msg = strings.ReplaceAll(msg, s, "<connection string>")
		} else {
			msg = strings.ReplaceAll(msg, s, "xxxxx")
		}
	}
	return &scrubbedError{msg: msg, err: err}
}
