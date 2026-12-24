package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// importReport is the part of an import's report (GedcomImport) the tests
// read.
type importReport struct {
	ID       string          `json:"id"`
	State    string          `json:"state"`
	Filename string          `json:"filename"`
	Finished *time.Time      `json:"finished_at"`
	Result   json.RawMessage `json:"result"`
	Error    *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Progress *struct {
		Phase string `json:"phase"`
		Done  int64  `json:"done"`
		Total int64  `json:"total"`
	} `json:"progress"`
}

// gatedEventStore holds every append until released, so a test can act while
// an import is partway through storing. An append whose context ends first
// fails with its error, as a write the server cancels would.
type gatedEventStore struct {
	*memory.EventStore
	reachedOnce sync.Once
	reached     chan struct{} // closed at the first append
	release     chan struct{} // appends wait until it is closed
}

func newGatedEventStore() *gatedEventStore {
	return &gatedEventStore{EventStore: memory.NewEventStore(), reached: make(chan struct{}), release: make(chan struct{})}
}

func (s *gatedEventStore) wait(ctx context.Context) error {
	s.reachedOnce.Do(func() { close(s.reached) })
	select {
	case <-s.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *gatedEventStore) Append(ctx context.Context, streamID uuid.UUID, streamType string,
	events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	if err := s.wait(ctx); err != nil {
		return err
	}
	return s.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

func (s *gatedEventStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	if err := s.wait(ctx); err != nil {
		return err
	}
	return s.EventStore.AppendStreams(ctx, appends, opts...)
}

// awaitReached fails the test unless an import reaches the gate.
func (s *gatedEventStore) awaitReached(t *testing.T) {
	t.Helper()
	select {
	case <-s.reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the import never started storing")
	}
}

// newJobServer is an open-mode server whose events go through events, an
// event store over base, and whose import reports imports keeps.
func newJobServer(events repository.EventStore, base *memory.EventStore, imports repository.ImportStore) (*api.Server, *memory.ReadModelStore) {
	read := memory.NewReadModelStore()
	server := api.NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen},
		events, read, memory.NewSnapshotStore(base), nil, api.WithImportStore(imports))
	return server, read
}

// newPlainJobServer is newJobServer over a plain memory event store.
func newPlainJobServer(imports repository.ImportStore) *api.Server {
	events := memory.NewEventStore()
	server, _ := newJobServer(events, events, imports)
	return server
}

// importBody is a multipart body uploading file as name, and its content type.
func importBody(t *testing.T, name, file string) (*bytes.Buffer, string) {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, file); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body, writer.FormDataContentType()
}

// startImport posts file to POST /gedcom/imports.
func startImport(t *testing.T, server *api.Server, name, file string) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := importBody(t, name, file)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/imports", body)
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	return rec
}

// decodeReport parses an import's report from rec, which must have status.
func decodeReport(t *testing.T, rec *httptest.ResponseRecorder, status int) importReport {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, status, rec.Body.String())
	}
	var report importReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("parse report %q: %v", rec.Body.String(), err)
	}
	return report
}

// awaitImport polls the import at path (an import's URL, or the latest's)
// until it is no longer running, and returns its report.
func awaitImport(t *testing.T, server *api.Server, path string) importReport {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		report := decodeReport(t, do(t, server, http.MethodGet, path, ""), http.StatusOK)
		if report.State != "running" {
			return report
		}
		if time.Now().After(deadline) {
			t.Fatalf("import %s still running", report.ID)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// awaitFinalized waits until an import that reported its end has released the
// write gate, the last thing it does.
func awaitFinalized(t *testing.T, server *api.Server) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for server.TreeWritesHeldForTest() {
		if time.Now().After(deadline) {
			t.Fatal("an import that ended still holds the write gate")
		}
		time.Sleep(time.Millisecond)
	}
}

// importResultOf returns the result of the import rec answered: the body of
// POST /gedcom/import, or the awaited result of the import POST
// /gedcom/imports started.
func importResultOf(t *testing.T, server *api.Server, rec *httptest.ResponseRecorder) []byte {
	t.Helper()
	if rec.Code == http.StatusOK {
		return rec.Body.Bytes()
	}
	started := decodeReport(t, rec, http.StatusAccepted)
	report := awaitImport(t, server, "/api/v1/gedcom/imports/"+started.ID)
	if report.State != "completed" {
		t.Fatalf("import %s %s: %+v", report.ID, report.State, report.Error)
	}
	return report.Result
}

// TestStartGedcomImport_RunsAndReports: the start answers 202 at once with
// the running import, and the import's URL and the latest report its result
// once it completed (#2120).
func TestStartGedcomImport_RunsAndReports(t *testing.T) {
	server := newPlainJobServer(memory.NewImportStore())
	if rec := do(t, server, http.MethodGet, "/api/v1/gedcom/imports/latest", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("latest with no import = %d, want 404: %s", rec.Code, rec.Body.String())
	}

	started := decodeReport(t, startImport(t, server, "family.ged", testGedcom), http.StatusAccepted)
	if started.State != "running" || started.Filename != "family.ged" || started.Progress == nil {
		t.Fatalf("started = %+v, want family.ged running with progress", started)
	}

	report := awaitImport(t, server, "/api/v1/gedcom/imports/"+started.ID)
	if report.State != "completed" || report.Finished == nil || report.Progress != nil {
		t.Fatalf("report = %+v, want completed, finished, without progress", report)
	}
	var result struct {
		Persons  int `json:"persons_imported"`
		Families int `json:"families_imported"`
	}
	if err := json.Unmarshal(report.Result, &result); err != nil || result.Persons != 3 || result.Families != 1 {
		t.Errorf("result = %s (%v), want 3 persons and 1 family", report.Result, err)
	}
	if latest := decodeReport(t, do(t, server, http.MethodGet, "/api/v1/gedcom/imports/latest", ""), http.StatusOK); latest.ID != started.ID {
		t.Errorf("latest = %s, want %s", latest.ID, started.ID)
	}
	if rec := do(t, server, http.MethodGet, "/api/v1/gedcom/imports/"+uuid.NewString(), ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown import = %d, want 404", rec.Code)
	}
}

// TestStartGedcomImport_RefusedFile: a file the import refuses is reported
// failed with bad_request, and a request without a file is refused at once.
func TestStartGedcomImport_RefusedFile(t *testing.T) {
	server := newPlainJobServer(memory.NewImportStore())
	started := decodeReport(t, startImport(t, server, "empty.ged", ""), http.StatusAccepted)
	report := awaitImport(t, server, "/api/v1/gedcom/imports/"+started.ID)
	if report.State != "failed" || report.Error == nil || report.Error.Code != "bad_request" {
		t.Errorf("report = %+v, want failed with bad_request", report)
	}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	_ = writer.WriteField("other", "x")
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/imports", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "No file uploaded") {
		t.Errorf("no file = %d %s, want 400 No file uploaded", rec.Code, rec.Body.String())
	}
}

// TestImportGedcom_OutlivesClientDisconnect is #2120's first criterion: an
// import whose client closes the connection mid-import completes, with every
// record stored.
func TestImportGedcom_OutlivesClientDisconnect(t *testing.T) {
	events := newGatedEventStore()
	server, read := newJobServer(events, events.EventStore, memory.NewImportStore())
	// Catch the import request's context, to know when the server sees the
	// client go away.
	requestCtx := make(chan context.Context, 1)
	server.Echo().Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if c.Path() == "/api/v1/gedcom/import" {
				requestCtx <- c.Request().Context()
			}
			return next(c)
		}
	})
	httpServer := httptest.NewServer(server.Echo())
	defer httpServer.Close()

	clientCtx, disconnect := context.WithCancel(context.Background())
	body, contentType := importBody(t, "family.ged", testGedcom)
	req, err := http.NewRequestWithContext(clientCtx, http.MethodPost, httpServer.URL+"/api/v1/gedcom/import", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	clientDone := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		clientDone <- err
	}()

	events.awaitReached(t)
	disconnect()
	if err := <-clientDone; err == nil {
		t.Fatal("the client got a response although it disconnected mid-import")
	}
	select {
	case <-(<-requestCtx).Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the server never saw the client go away")
	}
	close(events.release)

	report := awaitImport(t, server, "/api/v1/gedcom/imports/latest")
	if report.State != "completed" {
		t.Fatalf("import %s after the client went away: %+v", report.State, report.Error)
	}
	if !strings.Contains(string(report.Result), `"persons_imported":3`) || !strings.Contains(string(report.Result), `"families_imported":1`) {
		t.Errorf("result = %s, want 3 persons and 1 family", report.Result)
	}
	_, total, err := read.ListPersons(context.Background(), repository.ListOptions{Limit: 10})
	if err != nil || total != 3 {
		t.Errorf("stored persons = %d (%v), want 3", total, err)
	}
}

// TestStartGedcomImport_OneAtATime is #2120's fourth criterion: while an
// import runs, another is refused by both endpoints with import_running
// naming the running one's file; once it ended, the next starts. Its
// progress meanwhile covers the store phase (the sixth criterion).
func TestStartGedcomImport_OneAtATime(t *testing.T) {
	events := newGatedEventStore()
	server, _ := newJobServer(events, events.EventStore, memory.NewImportStore())
	first := decodeReport(t, startImport(t, server, "first.ged", testGedcom), http.StatusAccepted)
	events.awaitReached(t)

	running := decodeReport(t, do(t, server, http.MethodGet, "/api/v1/gedcom/imports/"+first.ID, ""), http.StatusOK)
	if running.State != "running" || running.Progress == nil || running.Progress.Phase != "storing" || running.Progress.Total < 4 {
		t.Errorf("running import = %+v, progress %+v; want it storing its records", running, running.Progress)
	}

	for _, path := range importEndpoints {
		body, contentType := importBody(t, "second.ged", testGedcom)
		req := httptest.NewRequest(http.MethodPost, path, body)
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Fatalf("%s while one runs = %d, want 409: %s", path, rec.Code, rec.Body.String())
		}
		refusal := decodeJSON(t, rec)
		if refusal["code"] != "import_running" || !strings.Contains(refusal["message"].(string), `"first.ged"`) {
			t.Errorf("%s refusal = %v, want import_running naming first.ged", path, refusal)
		}
	}

	// It holds the write gate, so the tree is not emptied under it (#1869).
	if !server.TreeWritesHeldForTest() {
		t.Error("a running import does not hold the write gate")
	}

	close(events.release)
	if report := awaitImport(t, server, "/api/v1/gedcom/imports/"+first.ID); report.State != "completed" {
		t.Fatalf("first import %s: %+v", report.State, report.Error)
	}
	awaitFinalized(t, server)
	second := decodeReport(t, startImport(t, server, "second.ged", testGedcom), http.StatusAccepted)
	if report := awaitImport(t, server, "/api/v1/gedcom/imports/"+second.ID); report.State != "completed" {
		t.Errorf("second import %s: %+v", report.State, report.Error)
	}
}

// TestImport_ShutdownReportsInterrupted is #2120's fifth criterion: a
// graceful shutdown stops a running import and saves it as failed, which the
// next server reports as stopped partway; and an import a server left
// running, as a crash would, the next server reports failed too.
func TestImport_ShutdownReportsInterrupted(t *testing.T) {
	imports := memory.NewImportStore()
	events := newGatedEventStore()
	server, _ := newJobServer(events, events.EventStore, imports)
	started := decodeReport(t, startImport(t, server, "family.ged", testGedcom), http.StatusAccepted)
	events.awaitReached(t)

	// The shutdown stops the import between records: the write it is in
	// finishes, and the next record is not stored.
	server.StopImportsForTest()
	close(events.release)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	next := newPlainJobServer(imports)
	report := decodeReport(t, do(t, next, http.MethodGet, "/api/v1/gedcom/imports/latest", ""), http.StatusOK)
	if report.ID != started.ID || report.State != "failed" || report.Error == nil ||
		report.Error.Code != "import_incomplete" || !strings.Contains(report.Error.Message, "server stopped") {
		t.Errorf("after a shutdown, latest = %+v, error %+v; want it failed, import_incomplete", report, report.Error)
	}
	if report.Finished == nil {
		t.Error("an import stopped by a shutdown has no finished_at")
	}

	// A report left running, as by a server that stopped unexpectedly.
	crashed := uuid.New()
	left, _ := json.Marshal(map[string]any{"id": crashed, "state": "running", "filename": "big.ged",
		"started_at": time.Now().UTC(), "progress": map[string]any{"phase": "storing", "done": 5, "total": 10}})
	if err := imports.SaveImport(context.Background(), crashed, time.Now().Add(time.Hour), left); err != nil {
		t.Fatal(err)
	}
	after := newPlainJobServer(imports)
	report = decodeReport(t, do(t, after, http.MethodGet, "/api/v1/gedcom/imports/"+crashed.String(), ""), http.StatusOK)
	if report.State != "failed" || report.Progress != nil || report.Error == nil || report.Error.Code != "import_incomplete" {
		t.Errorf("after a crash, the import = %+v, error %+v; want it failed, import_incomplete", report, report.Error)
	}
}

// TestImport_CommittedBeforeReportSavedReportsCompleted is #2197: an import
// that committed before the server that ran it stopped, so before it saved
// its report, the next server reports completed with the counts its record
// carries; a report left running with no such record it still reports failed.
// Both SQL backends run it too (internal/integration).
func TestImport_CommittedBeforeReportSavedReportsCompleted(t *testing.T) {
	ctx := context.Background()
	imports := memory.NewImportStore()
	events := memory.NewEventStore()
	server, _ := newJobServer(events, events, imports)
	started := decodeReport(t, startImport(t, server, "family.ged", testGedcom), http.StatusAccepted)
	if done := awaitImport(t, server, "/api/v1/gedcom/imports/"+started.ID); done.State != "completed" {
		t.Fatalf("import %s: %+v", done.State, done.Error)
	}

	// The report as saved when the import started: the server stopped
	// before it saved the import's end.
	id := uuid.MustParse(started.ID)
	startedAt := time.Now().UTC()
	running, _ := json.Marshal(map[string]any{"id": id, "state": "running", "filename": "family.ged", "started_at": startedAt})
	if err := imports.SaveImport(ctx, id, startedAt, running); err != nil {
		t.Fatal(err)
	}
	next, _ := newJobServer(events, events, imports)
	report := decodeReport(t, do(t, next, http.MethodGet, "/api/v1/gedcom/imports/latest", ""), http.StatusOK)
	var result struct {
		PersonsImported int `json:"persons_imported"`
		Warnings        []struct {
			Message string `json:"message"`
		} `json:"warnings"`
	}
	if report.Result != nil {
		_ = json.Unmarshal(report.Result, &result)
	}
	if report.ID != started.ID || report.State != "completed" || report.Error != nil || report.Progress != nil ||
		report.Finished == nil || result.PersonsImported != 3 {
		t.Errorf("a committed import after a restart = %+v, result %s; want it completed, 3 persons", report, report.Result)
	}
	if len(result.Warnings) == 0 || !strings.Contains(result.Warnings[0].Message, "before its report was saved") {
		t.Errorf("warnings = %+v; want the first to say the report was not saved", result.Warnings)
	}

	// The contrast: a report left running whose import recorded nothing.
	lost, lostAt := uuid.New(), startedAt.Add(time.Minute)
	left, _ := json.Marshal(map[string]any{"id": lost, "state": "running", "filename": "lost.ged", "started_at": lostAt})
	if err := imports.SaveImport(ctx, lost, lostAt, left); err != nil {
		t.Fatal(err)
	}
	after, _ := newJobServer(events, events, imports)
	report = decodeReport(t, do(t, after, http.MethodGet, "/api/v1/gedcom/imports/latest", ""), http.StatusOK)
	if report.ID != lost.String() || report.State != "failed" || report.Error == nil || report.Error.Code != "import_incomplete" {
		t.Errorf("an uncommitted import after a restart = %+v, error %+v; want it failed, import_incomplete", report, report.Error)
	}
}

// readFailingEventStore fails ReadStream while fail is set, as a database
// that cannot be read would.
type readFailingEventStore struct {
	*memory.EventStore
	fail *atomic.Bool
}

func (s readFailingEventStore) ReadStream(ctx context.Context, streamID uuid.UUID) ([]repository.StoredEvent, error) {
	if s.fail.Load() {
		return nil, errors.New("read failed")
	}
	return s.EventStore.ReadStream(ctx, streamID)
}

// TestImport_CommittedReportSettledOnRead is #2197 for a report the restart
// does not settle: one that is not the latest, and one whose record could not
// be read then. Reading the report checks for the import's record, so the
// committed import reads completed, and a check that fails is an error, not a
// failed import.
func TestImport_CommittedReportSettledOnRead(t *testing.T) {
	ctx := context.Background()
	imports := memory.NewImportStore()
	base := memory.NewEventStore()
	server, _ := newJobServer(base, base, imports)
	started := decodeReport(t, startImport(t, server, "family.ged", testGedcom), http.StatusAccepted)
	if done := awaitImport(t, server, "/api/v1/gedcom/imports/"+started.ID); done.State != "completed" {
		t.Fatalf("import %s: %+v", done.State, done.Error)
	}

	// The committed import's report left running, then a later one whose
	// import recorded nothing.
	id := uuid.MustParse(started.ID)
	startedAt := time.Now().UTC()
	running, _ := json.Marshal(map[string]any{"id": id, "state": "running", "filename": "family.ged", "started_at": startedAt})
	if err := imports.SaveImport(ctx, id, startedAt, running); err != nil {
		t.Fatal(err)
	}
	lost, lostAt := uuid.New(), startedAt.Add(time.Minute)
	left, _ := json.Marshal(map[string]any{"id": lost, "state": "running", "filename": "lost.ged", "started_at": lostAt})
	if err := imports.SaveImport(ctx, lost, lostAt, left); err != nil {
		t.Fatal(err)
	}

	// The restart cannot read the record, so it leaves the latest running.
	fail := &atomic.Bool{}
	fail.Store(true)
	next, _ := newJobServer(readFailingEventStore{base, fail}, base, imports)
	if rec := do(t, next, http.MethodGet, "/api/v1/gedcom/imports/latest", ""); rec.Code != http.StatusInternalServerError {
		t.Errorf("latest, its record unreadable = %d, want 500: %s", rec.Code, rec.Body.String())
	}

	fail.Store(false)
	report := decodeReport(t, do(t, next, http.MethodGet, "/api/v1/gedcom/imports/latest", ""), http.StatusOK)
	if report.ID != lost.String() || report.State != "failed" || report.Error == nil || report.Error.Code != "import_incomplete" {
		t.Errorf("latest, uncommitted = %+v, error %+v; want it failed, import_incomplete", report, report.Error)
	}
	report = decodeReport(t, do(t, next, http.MethodGet, "/api/v1/gedcom/imports/"+started.ID, ""), http.StatusOK)
	var result struct {
		PersonsImported int `json:"persons_imported"`
	}
	if err := json.Unmarshal(report.Result, &result); err != nil {
		t.Fatalf("result %s: %v", report.Result, err)
	}
	if report.State != "completed" || report.Error != nil || result.PersonsImported != 3 {
		t.Errorf("an earlier committed import = %+v, result %s; want it completed, 3 persons", report, report.Result)
	}
}

// TestStartGedcomImport_MalformedMultipartIs400: a request that is not
// multipart, or has no boundary, is the client's mistake, not a 500.
func TestStartGedcomImport_MalformedMultipartIs400(t *testing.T) {
	server := newPlainJobServer(memory.NewImportStore())
	for _, contentType := range []string{"text/plain", "multipart/form-data"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/imports", strings.NewReader("x"))
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("Content-Type %q = %d, want 400: %s", contentType, rec.Code, rec.Body.String())
		}
	}
}

// TestStartGedcomImport_RefusedOnceShuttingDown: an upload that asks to start
// after the shutdown began is refused, not started and left unfinished.
func TestStartGedcomImport_RefusedOnceShuttingDown(t *testing.T) {
	imports := memory.NewImportStore()
	server := newPlainJobServer(imports)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if rec := startImport(t, server, "late.ged", testGedcom); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("start after shutdown = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if _, ok, _ := imports.LatestImport(ctx); ok {
		t.Error("an import refused for the shutdown left a report")
	}
}

// TestImport_OlderOrphanReportedFailed: a stored report that says running,
// though a later import has run since, is reported failed, not running for
// good.
func TestImport_OlderOrphanReportedFailed(t *testing.T) {
	imports := memory.NewImportStore()
	server := newPlainJobServer(imports)
	orphan := uuid.New()
	left, _ := json.Marshal(map[string]any{"id": orphan, "state": "running", "filename": "a.ged", "started_at": time.Now().UTC()})
	if err := imports.SaveImport(context.Background(), orphan, time.Now().Add(-time.Hour), left); err != nil {
		t.Fatal(err)
	}
	later := decodeReport(t, startImport(t, server, "b.ged", testGedcom), http.StatusAccepted)
	awaitImport(t, server, "/api/v1/gedcom/imports/"+later.ID)

	report := decodeReport(t, do(t, server, http.MethodGet, "/api/v1/gedcom/imports/"+orphan.String(), ""), http.StatusOK)
	if report.State != "failed" || report.Error == nil || report.Error.Code != "import_incomplete" {
		t.Errorf("orphaned import = %+v, error %+v; want it failed, import_incomplete", report, report.Error)
	}
}

// panickingEventStore panics on every append, as a bug in the import would.
type panickingEventStore struct{ *memory.EventStore }

func (s panickingEventStore) Append(context.Context, uuid.UUID, string, []domain.Event, int64, repository.AppendScope) error {
	panic("append exploded")
}

func (s panickingEventStore) AppendStreams(context.Context, []repository.StreamAppend, ...repository.AppendOption) error {
	panic("append exploded")
}

// TestStartGedcomImport_PanicFailsTheImport: an import that panics is
// reported failed, and the server goes on serving (#2120).
func TestStartGedcomImport_PanicFailsTheImport(t *testing.T) {
	events := panickingEventStore{memory.NewEventStore()}
	server, _ := newJobServer(events, events.EventStore, memory.NewImportStore())
	started := decodeReport(t, startImport(t, server, "family.ged", testGedcom), http.StatusAccepted)

	report := awaitImport(t, server, "/api/v1/gedcom/imports/"+started.ID)
	if report.State != "failed" || report.Error == nil || report.Error.Code != "import_incomplete" ||
		!strings.Contains(report.Error.Message, "stopped unexpectedly") {
		t.Errorf("a panicked import = %+v, error %+v; want it failed, import_incomplete", report, report.Error)
	}
}

// failingFinalSaveStore saves the first report of an import and refuses the
// rest, as a store that fails when the import ends would.
type failingFinalSaveStore struct {
	*memory.ImportStore
	mu    sync.Mutex
	saved map[uuid.UUID]bool
}

func (s *failingFinalSaveStore) SaveImport(ctx context.Context, id uuid.UUID, startedAt time.Time, report []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saved[id] {
		return context.DeadlineExceeded
	}
	s.saved[id] = true
	return s.ImportStore.SaveImport(ctx, id, startedAt, report)
}

// TestStartGedcomImport_FinalSaveFails: an import whose final report the
// store refuses is reported as it ended, not as running (#2120).
func TestStartGedcomImport_FinalSaveFails(t *testing.T) {
	imports := &failingFinalSaveStore{ImportStore: memory.NewImportStore(), saved: map[uuid.UUID]bool{}}
	server := newPlainJobServer(imports)
	started := decodeReport(t, startImport(t, server, "family.ged", testGedcom), http.StatusAccepted)

	if report := awaitImport(t, server, "/api/v1/gedcom/imports/"+started.ID); report.State != "completed" {
		t.Errorf("the import = %+v; want it completed", report)
	}
	if report := awaitImport(t, server, "/api/v1/gedcom/imports/latest"); report.ID != started.ID || report.State != "completed" {
		t.Errorf("latest = %+v; want the import completed", report)
	}
}
