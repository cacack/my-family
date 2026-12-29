// Package api provides the HTTP API server for the genealogy application.
package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"github.com/cacack/my-family/internal/auth"
	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/medialibrary"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// Resetter can reset its state to empty.
type Resetter interface {
	Reset()
}

// demoResetter holds the stores that can be reset in demo mode.
type demoResetter struct {
	eventStore    Resetter
	readStore     Resetter
	snapshotStore Resetter
	branchStore   Resetter
	settingsStore Resetter
}

// ServerOption configures optional server behavior.
type ServerOption func(*Server)

// WithDemoReset enables the demo reset endpoint by providing resettable stores.
func WithDemoReset(eventStore, readStore, snapshotStore, branchStore, settingsStore Resetter) ServerOption {
	return func(s *Server) {
		s.demo = &demoResetter{
			eventStore:    eventStore,
			readStore:     readStore,
			snapshotStore: snapshotStore,
			branchStore:   branchStore,
			settingsStore: settingsStore,
		}
	}
}

// WithBranchStore supplies the branch registry store backing the /branches
// endpoints and the ?branch= scope parameter (ADR-005). It is optional: without
// it the registry projections no-op, the /branches endpoints return 503, and a
// ?branch= scope resolves to 404 because no branch can exist.
func WithBranchStore(branchStore repository.BranchStore) ServerOption {
	return func(s *Server) {
		s.branchStore = branchStore
	}
}

// MediaFiles is the media directory as the server uses it, as
// storage.Stores.MediaFiles returns it.
type MediaFiles interface {
	command.MediaFiles
	// Open returns the file hash names, for the caller to close, and its size,
	// or an error wrapping mediafiles.ErrMissing when it is not there.
	Open(hash string) (file io.ReadCloser, size int64, err error)
}

// WithMediaFiles stores uploads as files, and serves them (ADR-020). It is
// optional: without it uploads are stored in the database.
func WithMediaFiles(files MediaFiles) ServerOption {
	return func(s *Server) {
		s.mediaFiles = files
	}
}

// WithMediaLibrary shows imported items the files their GEDCOM paths name in
// the user's own media folder (ADR-020 §7). It is optional: without it an item
// shows only a stored file.
func WithMediaLibrary(library *medialibrary.Library) ServerOption {
	return func(s *Server) {
		s.mediaLibrary = library
	}
}

// Server wraps the Echo server with application dependencies.
type Server struct {
	echo    *echo.Echo
	config  *config.Config
	proxies trustedProxies
	// readStore is the store every read goes through: the privacy
	// decorator over rawReadStore (ADR-008 §5). rawReadStore is for the
	// command handler and the demo seeder, which write.
	readStore           repository.ReadModelStore
	rawReadStore        repository.ReadModelStore
	commandHandler      *command.Handler
	personService       *query.PersonService
	familyService       *query.FamilyService
	pedigreeService     *query.PedigreeService
	descendancyService  *query.DescendancyService
	treeService         *query.TreeService
	ahnentafelService   *query.AhnentafelService
	sourceService       *query.SourceService
	historyService      *query.HistoryService
	rollbackService     *query.RollbackService
	browseService       *query.BrowseService
	qualityService      *query.QualityService
	snapshotService     *query.SnapshotService
	branchService       *query.BranchService       // nil unless WithBranchStore supplied
	branchHealthService *query.BranchHealthService // nil unless WithBranchStore supplied
	validationService   *query.ValidationService
	relationshipService *query.RelationshipService
	noteService         *query.NoteService
	submitterService    *query.SubmitterService
	repositoryService   *query.RepositoryService
	associationService  *query.AssociationService
	ldsOrdinanceService *query.LDSOrdinanceService
	exportService       *query.ExportService
	evidenceService     *query.EvidenceQueryService
	frontendFS          fs.FS
	demo                *demoResetter                // nil when not in demo mode
	branchStore         repository.BranchStore       // nil unless WithBranchStore supplied
	settingsStore       repository.SettingsStore     // nil unless WithSettingsStore supplied
	auth                *auth.Service                // nil only in open mode
	settings            repository.TreeSettingsStore // nil unless WithTreeSettings supplied
	backupCheck         BackupChecker                // nil unless WithBackup supplied
	backup              BackupWriter                 // nil unless WithBackup supplied
	emptyTree           TreeEmptier                  // nil unless WithEmptyTree supplied
	importStore         repository.ImportStore       // WithImportStore; in memory without it
	treeTransactor      repository.TreeTransactor    // WithTreeTransactor; the in-memory one without it
	mediaFiles          MediaFiles                   // WithMediaFiles; nil keeps uploads in the database
	mediaLibrary        *medialibrary.Library        // WithMediaLibrary; nil serves stored files only
	importSpool         string                       // WithImportSpool; empty without it
	imports             *importJobs
	// emptyTreeWait is how long the Empty tree action waits for running
	// writes; zero means defaultEmptyTreeWait. Tests shorten it.
	emptyTreeWait time.Duration
	// writes keeps the tree's writes out while it is emptied (#1869).
	writes   writeGate
	geocoder Geocoder        // nil unless WithGeocoder supplied
	build    BuildInfo       // WithBuildInfo; zero for a server built without one
	updates  UpdateChecker   // nil unless WithUpdateCheck supplied
	routes   map[string]bool // every registered route, by routeKey
	// visitorsProtected is repository.AnonymousViewingProtected; tests set it,
	// so they pass whichever way that kill switch is built (export_test.go).
	visitorsProtected bool
}

// NewServer creates a new API server with all dependencies. Unless
// cfg.OpenMode() is true (AUTH_MODE=open or DEMO_MODE), opts must include
// WithAuth; a zero AuthMode means accounts, so NewServer panics without it.
// It also panics on an invalid cfg.TrustedProxies, so callers run
// cfg.Validate first.
func NewServer(
	cfg *config.Config,
	eventStore repository.EventStore,
	readStore repository.ReadModelStore,
	snapshotStore repository.SnapshotStore,
	frontendFS fs.FS,
	opts ...ServerOption,
) *Server {
	proxies, err := cfg.TrustedProxyRanges()
	if err != nil {
		panic(err)
	}
	e := echo.New()
	e.HideBanner = true
	e.IPExtractor = clientIPExtractor(proxies)

	// Setup middleware stack (order matters)
	e.Use(middleware.Recover())
	e.Use(middleware.RequestID())

	// Configure logger based on config
	if cfg.LogFormat == "json" {
		e.Use(middleware.LoggerWithConfig(middleware.LoggerConfig{
			Format: `{"time":"${time_rfc3339}","id":"${id}","method":"${method}","uri":"${uri}","status":${status},"latency":"${latency_human}"}` + "\n",
		}))
	} else {
		e.Use(middleware.Logger())
	}

	// No CORS: the web UI is served from this origin, and no other origin may
	// read the API (ADR-007). A state-changing request from another origin is
	// refused outright.
	e.Use(refuseCrossOrigin(proxies))

	// Custom error handler
	e.HTTPErrorHandler = customErrorHandler

	// Build the server shell and apply options first so the command handler's
	// projector can route branch-lifecycle events into the configured branch
	// registry store (set via WithBranchStore).
	server := &Server{
		echo:              e,
		config:            cfg,
		proxies:           proxies,
		rawReadStore:      readStore,
		frontendFS:        frontendFS,
		visitorsProtected: repository.AnonymousViewingProtected,
	}
	for _, opt := range opts {
		opt(server)
	}
	if server.auth == nil && !cfg.OpenMode() {
		// Fail closed: without accounts nothing could sign in, and serving
		// unauthenticated would be open mode the operator did not choose.
		panic("api: NewServer requires WithAuth unless cfg.OpenMode() (set AuthMode to config.AuthModeOpen or pass WithAuth)")
	}

	// Create services. The snapshot store serves double duty on the command
	// handler: it is the snapshot registry the snapshot commands write through
	// their projection (issue #624), and it reports the head of the event log,
	// which is what pins a new branch's base position.
	cmdHandler := command.NewHandlerWithBranches(eventStore, readStore, server.branchStore, snapshotStore)
	if server.treeTransactor == nil {
		server.treeTransactor = memory.NewTreeTransactor(eventStore, readStore)
	}
	cmdHandler = cmdHandler.WithTreeTransactor(importGatedTransactor{TreeTransactor: server.treeTransactor, writes: &server.writes})
	cmdHandler = cmdHandler.WithMediaFiles(server.mediaFiles)
	if server.mediaLibrary != nil { // a nil *Library is not a nil interface
		cmdHandler = cmdHandler.WithMediaLibrary(server.mediaLibrary)
	}
	// Every read from here on shows the requester only what they may see.
	readStore = query.NewPrivacyStore(readStore)
	server.readStore = readStore
	personSvc := query.NewPersonService(readStore)
	familySvc := query.NewFamilyService(readStore)
	pedigreeSvc := query.NewPedigreeService(readStore)
	descendancySvc := query.NewDescendancyService(readStore)
	treeSvc := query.NewTreeService(readStore)
	ahnentafelSvc := query.NewAhnentafelService(pedigreeSvc)
	sourceSvc := query.NewSourceService(readStore)
	historySvc := query.NewHistoryService(eventStore, readStore)
	rollbackSvc := query.NewRollbackService(eventStore, readStore)
	browseSvc := query.NewBrowseService(readStore)
	qualitySvc := query.NewQualityService(readStore)
	snapshotSvc := query.NewSnapshotService(snapshotStore, eventStore, historySvc)
	validationSvc := query.NewValidationService(readStore)
	relationshipSvc := query.NewRelationshipService(readStore)
	noteSvc := query.NewNoteService(readStore)
	submitterSvc := query.NewSubmitterService(readStore)
	repositorySvc := query.NewRepositoryService(readStore)
	associationSvc := query.NewAssociationService(readStore)
	ldsOrdinanceSvc := query.NewLDSOrdinanceService(readStore)
	exportSvc := query.NewExportService(readStore)
	evidenceSvc := query.NewEvidenceQueryService(readStore)

	server.commandHandler = cmdHandler
	if server.importStore == nil {
		server.importStore = memory.NewImportStore()
	}
	server.imports = newImportJobs(server.importStore, cmdHandler, &server.writes)
	server.personService = personSvc
	server.familyService = familySvc
	server.pedigreeService = pedigreeSvc
	server.descendancyService = descendancySvc
	server.treeService = treeSvc
	server.ahnentafelService = ahnentafelSvc
	server.sourceService = sourceSvc
	server.historyService = historySvc
	server.rollbackService = rollbackSvc
	server.browseService = browseSvc
	server.qualityService = qualitySvc
	server.snapshotService = snapshotSvc
	// Branch queries are only meaningful with a registry to read; the handlers
	// return 503 while this is nil.
	if server.branchStore != nil {
		// The history names branches in their lifecycle entries (#832).
		historySvc.UseBranchStore(server.branchStore)
		server.branchService = query.NewBranchService(server.branchStore, eventStore, historySvc)
		server.branchHealthService = query.NewBranchHealthService(validationSvc, qualitySvc)
	}
	if server.auth != nil {
		// History and merge records name who made each change (ADR-007).
		historySvc.UseUserNames(server.auth)
	}
	server.validationService = validationSvc
	server.relationshipService = relationshipSvc
	server.noteService = noteSvc
	server.submitterService = submitterSvc
	server.repositoryService = repositorySvc
	server.associationService = associationSvc
	server.ldsOrdinanceService = ldsOrdinanceSvc
	server.exportService = exportSvc
	server.evidenceService = evidenceSvc

	// Register routes
	server.registerRoutes()

	return server
}

// registerRoutes sets up all API routes.
func (s *Server) registerRoutes() {
	api := s.echo.Group("/api/v1")

	// Resolve who is asking before any other check sees the request
	// (ADR-007). Registered on the Echo instance, like the checks below, so it
	// covers the generated strict routes too.
	s.echo.Use(s.authenticate)
	// GEDCOM exports are costly, so each user may start only a few (#387).
	s.echo.Use(limitExports())
	// Visitors need no account, so their costly reads are limited per
	// client address (#1414).
	s.echo.Use(limitAnonymousReads())

	// Refuse a branch-scoped GEDCOM import before it reaches either import
	// handler (#825). Registered on the Echo instance, not the group, because
	// the generated strict routes are registered on the instance too.
	s.echo.Use(refuseBranchScopedImport)
	// Bound a GEDCOM import's body before its handler reads the form (#2116).
	s.echo.Use(s.limitGedcomImportBody)
	// Refuse a JSON null on an update field that cannot be cleared (#1359).
	s.echo.Use(refuseNullOnRequiredFields)
	// Media bytes depend on who asks, so the browser keeps none (#1578).
	s.echo.Use(noStoreViewerShaped)
	// A change waits while the tree is emptied, and the empty waits for the
	// changes already running (#1869).
	s.echo.Use(s.gateTreeWrites)

	// App config (outside generated routes)
	api.GET("/config", s.getAppConfig)

	// Demo mode reset (outside generated routes)
	if s.demo != nil {
		api.POST("/demo/reset", s.resetDemo)
	}

	// API documentation (outside generated routes)
	s.registerDocsRoutes(api)

	// Use generated strict handler registration for all API routes
	// This provides compile-time type safety for all endpoints
	strictServer := NewStrictServer(s)
	strictHandler := NewStrictHandler(strictServer, nil)
	RegisterHandlersWithBaseURL(s.echo, strictHandler, "/api/v1")

	// authenticate refuses a registered route that declares no role.
	s.routes = make(map[string]bool)
	for _, route := range s.echo.Routes() {
		s.routes[routeKey(route.Method, route.Path)] = true
	}

	// Serve frontend if available
	if s.frontendFS != nil {
		// Serve static files
		fileServer := http.FileServer(http.FS(s.frontendFS))
		s.echo.GET("/*", echo.WrapHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Don't serve frontend for API routes
			if strings.HasPrefix(r.URL.Path, "/api/") {
				http.NotFound(w, r)
				return
			}

			// Try to serve the requested file
			path := r.URL.Path
			if path == "/" {
				path = "/index.html"
			}

			// Check if file exists
			if _, err := fs.Stat(s.frontendFS, strings.TrimPrefix(path, "/")); err == nil {
				fileServer.ServeHTTP(w, r)
				return
			}

			// Fall back to index.html for SPA routing
			r.URL.Path = "/"
			fileServer.ServeHTTP(w, r)
		})))
	}
}

// Start starts the HTTP server.
func (s *Server) Start() error {
	addr := fmt.Sprintf(":%d", s.config.Port)
	return s.echo.Start(addr)
}

// Shutdown gracefully shuts down the server: it stops a running GEDCOM
// import, which it reports failed (#2120), stops accepting connections and
// waits for in-flight requests to finish, so a caller that closes the stores
// afterwards never pulls the database out from under a running write. If ctx
// expires first, the remaining connections are closed forcibly and the
// context error is returned (joined with any error from the forced close).
func (s *Server) Shutdown(ctx context.Context) error {
	importErr := s.imports.shutdown(ctx)
	if err := s.echo.Shutdown(ctx); err != nil {
		return errors.Join(importErr, fmt.Errorf("graceful shutdown: %w", err), s.echo.Close())
	}
	return importErr
}

// Echo returns the underlying Echo instance (for testing).
func (s *Server) Echo() *echo.Echo {
	return s.echo
}

// CommandHandler returns the command handler (for testing/seeding).
func (s *Server) CommandHandler() *command.Handler {
	return s.commandHandler
}

// trustedProxies are the TRUSTED_PROXIES ranges: the only peers whose
// forwarded headers (X-Forwarded-For, X-Forwarded-Proto, X-Forwarded-Host)
// are believed, since any client can send them (#1664, ADR-007).
type trustedProxies []*net.IPNet

// sent reports whether req came straight from a trusted proxy.
func (p trustedProxies) sent(req *http.Request) bool {
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		host = req.RemoteAddr
	}
	// A link-local peer can carry a zone (fe80::1%eth0), which ParseIP refuses.
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip := net.IP(addr.WithZone("").AsSlice())
	for _, r := range p {
		if r.Contains(ip) {
			return true
		}
	}
	return false
}

// clientIPExtractor says where c.RealIP(), the key of the per-client rate
// limits and the audit log's address, comes from. With no trusted proxies it
// is the TCP peer, never X-Forwarded-For or X-Real-IP, since those headers
// are client-controlled (GO-2026-6872, GO-2026-6875). With them it is the
// nearest X-Forwarded-For address that is not a trusted proxy, read only when
// the peer is one; Echo's default trust of loopback and private addresses is
// turned off, so only the listed ranges are believed.
func clientIPExtractor(proxies trustedProxies) echo.IPExtractor {
	if len(proxies) == 0 {
		return echo.ExtractIPDirect()
	}
	options := []echo.TrustOption{
		echo.TrustLoopback(false), echo.TrustLinkLocal(false), echo.TrustPrivateNet(false),
	}
	for _, r := range proxies {
		options = append(options, echo.TrustIPRange(r))
	}
	return echo.ExtractIPFromXFFHeader(options...)
}
