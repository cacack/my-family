// Package main is the entry point for the My Family genealogy application.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/auth"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/demo"
	"github.com/cacack/my-family/internal/geocode"
	"github.com/cacack/my-family/internal/storage"
	"github.com/cacack/my-family/internal/updatecheck"
	"github.com/cacack/my-family/internal/web"
)

// Build-time variables injected by goreleaser.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "serve":
		if err := runServer(); err != nil {
			log.Fatal(err)
		}
	case "rebuild":
		if err := runRebuild(); err != nil {
			log.Fatal(err)
		}
	case "backup":
		if err := runBackup(os.Args[2:], os.Stdout); err != nil {
			log.Fatal(err)
		}
	case "verify-backup":
		if err := runVerifyBackup(os.Args[2:], os.Stdout); err != nil {
			log.Fatal(err)
		}
	case "restore":
		if err := runRestore(os.Args[2:], os.Stdout); err != nil {
			log.Fatal(err)
		}
	case "move-media":
		if err := runMoveMedia(os.Args[2:], os.Stdout); err != nil {
			log.Fatal(err)
		}
	case "regenerate-thumbnails":
		if err := runRegenerateThumbnails(os.Args[2:], os.Stdout); err != nil {
			log.Fatal(err)
		}
	case "user":
		if err := runUser(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "version":
		fmt.Printf("my-family %s (commit: %s, built: %s)\n", version, commit, date)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`My Family - Self-hosted genealogy software

Usage:
  myfamily <command>

Commands:
  serve     Start the HTTP server
  rebuild   Rebuild the read model from the event log (refused while the server runs)
  backup PATH
            Write a backup archive of the database, and of the uploads in MEDIA_DIR
            unless the owner's setting leaves them out, to PATH; the server may keep running
  verify-backup PATH
            Check that the backup archive at PATH is intact
  restore PATH
            Restore the backup archive at PATH into an empty database (refused while the server runs)
  move-media --confirm
            Move the uploads stored in the database to MEDIA_DIR (refused while the server runs).
            It changes the event log and cannot be undone without a backup: make one first
  regenerate-thumbnails
            Make the thumbnails of photos stored sideways again, turned upright as uploads
            now are (refused while the server runs); the photos themselves are unchanged
  user create [--username NAME] [--display-name NAME]
            Create an owner account; asks for the password, or reads it from stdin
  user reset-password --username NAME [--url URL]
            Print a single-use link, valid 24 hours, that sets NAME's password
  version   Show version information
  help      Show this help message

Environment Variables:
  DATABASE_URL   PostgreSQL connection string (if set, data is stored in PostgreSQL)
  SQLITE_PATH    SQLite database path, used when DATABASE_URL is unset (default: ./myfamily.db)
  MEDIA_DIR      Directory uploads are stored in as files; it must exist
                 (default: none, uploads are stored in the database)
  MEDIA_LIBRARY_DIR
                 Your own media folder, only read: imported media show the files their
                 GEDCOM paths name in it (default: none)
  PORT           HTTP server port (default: 8080)
  LOG_LEVEL      Log level: debug, info, warn, error (default: info)
  LOG_FORMAT     Log format: text, json (default: text)
  DEMO_MODE      Run in memory with sample data, no persistence; overrides
                 DATABASE_URL and SQLITE_PATH; implies AUTH_MODE=open (default: false)
  AUTH_MODE      accounts: everyone signs in (default). open: every request is
                 treated as the owner, with no sign-in; only for a trusted network
  TRUSTED_PROXIES
                 Comma-separated addresses or CIDR ranges of reverse proxies whose
                 X-Forwarded-For, -Proto and -Host are believed; unset, they are
                 ignored (default: none)
  AUTH_AUDIT_RETENTION_DAYS
                 Days the account audit log keeps an entry; a whole number
                 from 1 to 36500 (default: 365)`)
}

// runServer opens the configured store, serves until SIGINT/SIGTERM, then
// closes the store. It returns an error only for failures that must stop the
// process with a non-zero exit.
func runServer() error {
	// Load configuration
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		return err
	}

	// Before the store, as opening it can create the database, and nothing may
	// be written in the media library.
	if _, err := storage.OpenMediaLibrary(context.Background(), cfg); err != nil {
		return err
	}

	// Open the configured store: DEMO_MODE -> memory, DATABASE_URL -> PostgreSQL,
	// otherwise SQLite at SQLITE_PATH. A backend that cannot be opened stops the
	// server here; there is no silent fallback to memory.
	stores, err := storage.Open(cfg, storage.AccessServe)
	if err != nil {
		return fmt.Errorf("failed to open %s storage: %w", storage.Select(cfg), err)
	}
	defer func() {
		if err := stores.Close(); err != nil {
			log.Printf("Error closing storage: %v", err)
		}
	}()

	if warning := stores.ProjectionFailureWarning(context.Background()); warning != "" {
		log.Print(warning)
	}

	// Get frontend filesystem (embedded in production, local in dev)
	frontendFS, err := web.GetFileSystem()
	if err != nil {
		log.Printf("Warning: Frontend not available: %v", err)
		frontendFS = nil
	}

	log.Printf("Starting My Family server on port %d", cfg.Port)
	log.Printf("Database: %s", stores.Describe())
	if cfg.DemoMode {
		log.Printf("Mode: DEMO (sample data, no persistence)")
		if cfg.UsePostgreSQL() {
			log.Printf("Note: DATABASE_URL is ignored in demo mode")
		}
	}
	if frontendFS != nil {
		log.Printf("Frontend: Embedded")
	} else {
		log.Printf("Frontend: Not available (API only)")
	}

	server, err := newAPIServer(cfg, stores, frontendFS, log.Default())
	if err != nil {
		return err
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	// Serve until a signal, then drain in-flight requests before returning,
	// so the deferred Close never runs under a handler that is still writing.
	return serveUntilSignal(server, sigChan, shutdownTimeout)
}

// importSpoolKey names the uploads this server spools to the temporary
// directory after the database it serves, so a server on another database
// that shares the directory neither removes them at its start nor has them
// removed (#2169). A demo server's database is its own process's, so its key
// is its port, which no other server on the host holds at once.
func importSpoolKey(cfg *config.Config, stores *storage.Stores) string {
	id := string(stores.Backend) + ":" + stores.Location
	switch stores.Backend {
	case storage.BackendMemory:
		id = fmt.Sprintf("%s:%d", stores.Backend, cfg.Port)
	case storage.BackendPostgres:
		// The location of a key=value connection string is a placeholder,
		// the same for every database.
		id = string(stores.Backend) + ":" + storage.PostgresIdentity(cfg.DatabaseURL)
	case storage.BackendSQLite:
		// One file named through a relative path or a symlink is one database.
		if path, err := filepath.Abs(stores.Location); err == nil {
			if resolved, err := filepath.EvalSymlinks(path); err == nil {
				path = resolved
			}
			id = string(stores.Backend) + ":" + path
		}
	}
	// A name, not a secret: the id may derive from a connection string, and
	// FNV is a plain checksum that makes no password-hashing claim.
	h := fnv.New64a()
	h.Write([]byte(id))
	return hex.EncodeToString(h.Sum(nil))
}

// newAPIServer builds the server `serve` runs on stores: the media library, the
// media directory and the check that it is the one the tree's files are in, the
// account service
// and its start-up checks, then the API with every store wired in, seeded
// with sample data in demo mode. It is everything `serve` does to the
// database before the first request.
func newAPIServer(cfg *config.Config, stores *storage.Stores, frontendFS fs.FS, logger *log.Logger) (*api.Server, error) {
	library, err := storage.OpenMediaLibrary(context.Background(), cfg)
	if err != nil {
		return nil, err
	}
	if err := stores.OpenMediaDir(context.Background(), cfg); err != nil {
		return nil, err
	}
	authService := auth.NewService(stores.Accounts, auth.WithSettings(stores.Settings),
		auth.WithAuditRetention(cfg.AuthAuditRetention()))
	if err := logAuthMode(cfg, authService, logger); err != nil {
		return nil, err
	}
	carryOverHomePerson(cfg, authService, logger)
	// Prune here as well as at sign-in, so an instance nobody signs in to,
	// open mode included, still drops what has expired (#1672).
	authService.Prune(context.Background())

	// No import runs yet, so an upload left spooled under this database's
	// key is one a server that was killed or crashed never finished
	// importing (#2164).
	spool := importSpoolKey(cfg, stores)
	api.RemoveImportSpools(spool)

	// Build server options
	serverOpts := []api.ServerOption{api.WithImportSpool(spool), api.WithBranchStore(stores.Branches), api.WithSettingsStore(stores.Settings), api.WithAuth(authService), api.WithTreeSettings(stores.Accounts),
		api.WithEmptyTree(stores.EmptyTree), api.WithImportStore(stores.Imports), api.WithTreeTransactor(stores.Transactor), api.WithBuildInfo(api.BuildInfo{Version: version, Commit: commit, Date: date, Database: aboutDatabase(stores.Backend)})}
	if files := stores.MediaFiles(); files != nil {
		serverOpts = append(serverOpts, api.WithMediaFiles(files))
		logger.Printf("Media: uploads are stored as files in %s", cfg.MediaDir)
	}
	if library != nil {
		serverOpts = append(serverOpts, api.WithMediaLibrary(library))
		logger.Printf("Media library: imported media show their files in %s", cfg.MediaLibraryDir)
		if there, _ := library.Check(context.Background()); !there {
			logger.Printf("Warning: MEDIA_LIBRARY_DIR (%s) is not there now, or is not a folder; its files show once it is", cfg.MediaLibraryDir)
		}
	}
	if cfg.DemoMode {
		mem := stores.Memory
		serverOpts = append(serverOpts, api.WithDemoReset(mem.Events, mem.ReadModel, mem.Snapshots, mem.Branches, mem.Settings))
	} else {
		serverOpts = append(serverOpts, api.WithBackup(stores.CheckBackup, func(ctx context.Context, full bool, w io.Writer) error {
			m, err := stores.Backup(ctx, full, w, version)
			switch {
			case err != nil || m.MissingMediaFiles() == 0:
			case !m.Media.Included:
				logger.Printf("Backup downloaded without the %d media files the tree refers to: the backup setting leaves uploads out", m.MissingMediaFiles())
			default:
				logger.Printf("Backup downloaded without %d media files that are missing from MEDIA_DIR", m.MissingMediaFiles())
			}
			return err
		}))
	}

	if cfg.GeocoderEnabled {
		provider := geocode.NewNominatim(cfg.GeocoderURL, cfg.GeocoderContact, version, nil)
		var lookupOpts []geocode.Option
		if stores.GeocodeCache != nil {
			lookupOpts = append(lookupOpts, geocode.WithStore(stores.GeocodeCache))
		}
		serverOpts = append(serverOpts, api.WithGeocoder(geocode.NewLookup(provider, lookupOpts...)))
		logger.Printf("Geocoder enabled: place names looked up are sent to %s", cfg.GeocoderURL)
	}

	if checker := updateCheckerFor(cfg, version); checker != nil {
		serverOpts = append(serverOpts, api.WithUpdateCheck(checker))
		logger.Printf("Update check enabled: the release list is fetched from GitHub at most once a day")
	}

	// Create server
	server := api.NewServer(cfg, stores.Events, stores.ReadModel, stores.Snapshots, frontendFS, serverOpts...)

	// Seed demo data if demo mode is enabled
	if cfg.DemoMode {
		if err := demo.SeedDemoData(context.Background(), server.CommandHandler(), stores.ReadModel); err != nil {
			return nil, fmt.Errorf("failed to seed demo data: %w", err)
		}
		logger.Printf("Demo data loaded: sample family tree ready")
	}
	return server, nil
}

// updateCheckerFor returns the update check (#2113) for the running version,
// or nil when UPDATE_CHECK_ENABLED is off, so that nothing is ever asked.
func updateCheckerFor(cfg *config.Config, version string, opts ...updatecheck.Option) *updatecheck.Checker {
	if !cfg.UpdateCheckEnabled {
		return nil
	}
	return updatecheck.New(version, opts...)
}

// aboutDatabase names, for GET /about, the storage implementation the server
// actually opened.
func aboutDatabase(backend storage.Backend) api.AboutBuildDatabase {
	switch backend {
	case storage.BackendMemory:
		return api.AboutBuildDatabaseMemory
	case storage.BackendPostgres:
		return api.AboutBuildDatabasePostgresql
	default:
		return api.AboutBuildDatabaseSqlite
	}
}

// runRebuild opens the configured store, empties its read model and replays the
// event log into it (#845). It is the repair for a failed projection. Open
// refuses while a server holds the same database, and the server refuses to
// start while the rebuild holds it (#1232).
func runRebuild() error {
	cfg := config.Load()
	stores, err := storage.Open(cfg, storage.AccessRebuild)
	if err != nil {
		return fmt.Errorf("failed to open %s storage: %w", storage.Select(cfg), err)
	}
	defer func() {
		if err := stores.Close(); err != nil {
			log.Printf("Error closing storage: %v", err)
		}
	}()

	// Ctrl-C stops the replay between events; the saved rebuild state keeps
	// the read model flagged as out of sync until a rerun succeeds.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("Rebuilding the read model of %s from its event log", stores.Describe())
	result, err := stores.RebuildReadModel(ctx)
	if errors.Is(err, storage.ErrRebuildMemory) {
		return err
	}
	if err != nil {
		return fmt.Errorf("rebuild replayed %d events, %d failed: %w", result.Events, result.Failed, err)
	}
	if result.Backfilled > 0 {
		log.Printf("Logged imported coordinates and EXIDs of %d entities imported before they were kept in the event log", result.Backfilled)
	}
	if result.BackfilledBrickWalls > 0 {
		log.Printf("Logged the brick walls of %d persons marked before brick walls were kept in the event log", result.BackfilledBrickWalls)
	}
	if result.BackfilledSnapshots > 0 {
		log.Printf("Logged %d snapshots created before snapshots were kept in the event log", result.BackfilledSnapshots)
	}
	log.Printf("Rebuilt the read model: %d events replayed", result.Events)
	return nil
}

// shutdownTimeout bounds how long a SIGINT/SIGTERM waits for in-flight
// requests (a large export, say) and for a running GEDCOM import to stop and
// save its report, before connections are cut.
const shutdownTimeout = 30 * time.Second

// httpServer is the part of *api.Server that serveUntilSignal drives.
type httpServer interface {
	Start() error
	Shutdown(ctx context.Context) error
}

// serveUntilSignal runs srv until a value arrives on sig, then shuts it down
// gracefully (bounded by timeout) and returns only once that shutdown has
// finished. A server that stops on its own for any reason other than that
// shutdown (a port already in use, say) is an error, so the process exits
// non-zero and a restart-on-failure supervisor notices.
func serveUntilSignal(srv httpServer, sig <-chan os.Signal, timeout time.Duration) error {
	stop := make(chan struct{})
	shutdownDone := make(chan error, 1)
	go func() {
		select {
		case <-sig:
		case <-stop:
			shutdownDone <- nil
			return
		}
		log.Println("Shutting down server...")
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		shutdownDone <- srv.Shutdown(ctx)
	}()

	startErr := srv.Start()
	if !errors.Is(startErr, http.ErrServerClosed) {
		close(stop)
		// The goroutine may already be shutting down (a signal raced the
		// failure); wait for it either way so nothing outlives this call.
		if err := <-shutdownDone; err != nil {
			log.Printf("Error during shutdown: %v", err)
		}
		if startErr != nil {
			return fmt.Errorf("server stopped: %w", startErr)
		}
		return nil
	}

	// Start returns as soon as Shutdown begins; wait for the drain to finish.
	if err := <-shutdownDone; err != nil {
		log.Printf("Error during shutdown: %v", err)
	}
	return nil
}
