package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/labstack/echo/v4"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// WithImportStore keeps the report of each GEDCOM import in store, so it
// outlives a restart (#2120). Without it the reports are kept in memory.
func WithImportStore(store repository.ImportStore) ServerOption {
	return func(s *Server) {
		s.importStore = store
	}
}

// WithImportSpool spools this server's uploads under key, so its startup
// sweep (RemoveImportSpools) removes only what it spooled, and never the
// in-flight upload of another server sharing the temporary directory
// (#2169). Without it the key is empty.
func WithImportSpool(key string) ServerOption {
	return func(s *Server) {
		s.importSpool = key
	}
}

// importRunning is the code of a GEDCOM import refused because another is
// running.
const importRunning = "import_running"

// importsKept is how many import reports are kept: each import, once it
// ends, removes the reports of all but the imports started last (#2164), so
// the warnings they quote from their files do not pile up.
const importsKept = 10

// importSpoolPattern names the temporary file an upload is spooled to while
// it is imported, by the server whose spool key is key (see WithImportSpool).
func importSpoolPattern(key string) string {
	return "myfamily-import-" + key + "-*.ged"
}

// importStoppedMessage opens the message of an import the server stopped
// before it finished.
const importStoppedMessage = "The server stopped before this import finished. Nothing it stored is kept, and the tree is as it was before it"

// importJobs runs GEDCOM imports apart from the requests that start them
// (#2120): an import goes on when its client goes away, and is reported by ID
// until long after. One runs at a time. Each import's report is saved when it
// starts and when it ends; while it runs, its progress is kept in memory only.
type importJobs struct {
	store   repository.ImportStore
	handler *command.Handler
	writes  *writeGate
	now     func() time.Time
	log     *slog.Logger // where each import logs what it did (#2122)

	// ctx ends when the server shuts down, which stops a running import.
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu      sync.Mutex
	running *importJob // nil when no import runs
	closed  bool       // set by shutdown; start refuses once it is
	// unsaved holds the final reports the store refused, so an import whose
	// last save failed is not served as running from its first one.
	unsaved map[uuid.UUID]GedcomImport
}

// importJob is a running import. Its report is guarded by importJobs.mu, and
// replaced rather than changed in place, so a copy of it can be read after
// the lock is released.
type importJob struct {
	report GedcomImport
	// progress is how far it has got while it runs, which its report
	// carries as it is read (see current).
	progress importProgress
	actor    string // who started it, to attribute the records it stores
	log      importLog
	done     chan struct{} // closed once the import ended and its report is saved
}

// current is job's report with its progress as of now. j.mu must be held.
func (job *importJob) current(now time.Time) GedcomImport {
	report := job.report
	if report.State == GedcomImportStateRunning {
		report.Progress = job.progress.body(now)
	}
	return report
}

// errImportsClosed refuses an import started while the server shuts down.
var errImportsClosed = echo.NewHTTPError(http.StatusServiceUnavailable,
	"The server is shutting down. Start the import again once it is back.")

// errImportPanicked is an import that stopped on a panic, partway like one a
// shutdown stopped.
var errImportPanicked = errors.New("the import panicked")

// importRunningError refuses an import while another, of filename, runs.
type importRunningError struct{ filename string }

func (e *importRunningError) Error() string {
	return fmt.Sprintf("An import of %q is already running. Wait for it to finish, then start this one again.", e.filename)
}

// newImportJobs returns the imports of a server whose reports store keeps.
// An import its report says is running was stopped with an earlier server,
// so it reports it failed (#2120).
func newImportJobs(store repository.ImportStore, handler *command.Handler, writes *writeGate) *importJobs {
	ctx, stop := context.WithCancel(context.Background())
	jobs := &importJobs{
		store: store, handler: handler, writes: writes, now: time.Now, log: slog.Default(), ctx: ctx, stop: stop,
		unsaved: map[uuid.UUID]GedcomImport{},
	}
	if err := jobs.failInterrupted(context.Background()); err != nil {
		slog.Warn("could not check for an import the last server stopped", "error", err)
	}
	return jobs
}

// failInterrupted saves the outcome (settle) of the latest import when its
// report says it is running, as no import runs before this server starts one.
func (j *importJobs) failInterrupted(ctx context.Context) error {
	latest, ok, err := decodeImportReport(j.store.LatestImport(ctx))
	if err != nil || !ok || latest.State != GedcomImportStateRunning {
		return err
	}
	settled, err := j.settle(ctx, latest)
	if err != nil {
		return err
	}
	return j.save(ctx, settled)
}

// settle is report, which says running though no import runs it, as the
// import's outcome: completed when the import committed before the server
// that ran it stopped (#2197), so its record is stored, and failed otherwise.
// It returns the error that stops it checking, rather than guess.
func (j *importJobs) settle(ctx context.Context, report GedcomImport) (GedcomImport, error) {
	recorded, err := j.handler.RecordedImport(ctx, report.Id)
	if err != nil {
		return report, err
	}
	if recorded != nil {
		return committedImport(report, *recorded), nil
	}
	return interruptedImport(report), nil
}

// start starts importing upload, which it removes once the import ends, as
// the user ctx names. It refuses with an *importRunningError while another
// import runs, and with errImportsClosed once the server shuts down.
func (j *importJobs) start(ctx context.Context, upload *gedcomUpload) (*importJob, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		upload.remove()
		return nil, errImportsClosed
	}
	if j.running != nil {
		upload.remove()
		return nil, &importRunningError{filename: j.running.report.Filename}
	}
	job := &importJob{
		report: GedcomImport{
			Id:        uuid.New(),
			State:     GedcomImportStateRunning,
			Filename:  upload.filename,
			StartedAt: j.now().UTC(),
		},
		progress: importProgress{read: command.ImportProgress{Phase: command.ImportReading, Total: upload.size}},
		actor:    domain.ActorFromContext(ctx),
		done:     make(chan struct{}),
	}
	job.log = importLog{log: j.log, id: job.report.Id, by: actorFrom(ctx), filename: upload.filename, size: upload.size}
	job.progress.latest = job.progress.read
	if err := j.save(j.ctx, job.current(j.now())); err != nil {
		upload.remove()
		return nil, err
	}
	j.running = job
	// The import holds the write gate as a write request does, so the tree
	// is not emptied under it (#1869). It is taken here, not in run, so the
	// gate cannot be taken exclusively between the request and the import.
	j.writes.mu.RLock()
	j.wg.Add(1)
	go j.run(job, upload)
	return job, nil
}

// run imports upload and saves how the import ended.
func (j *importJobs) run(job *importJob, upload *gedcomUpload) {
	defer j.wg.Done()
	defer j.writes.mu.RUnlock()
	defer upload.remove()

	result, err := j.importFile(job, upload)

	j.mu.Lock()
	report := job.report
	last := job.progress.body(j.now())
	j.mu.Unlock()
	finished := j.now().UTC()
	report.FinishedAt = &finished
	if err != nil {
		report.State = GedcomImportStateFailed
		report.Error = importFailure(err)
	} else {
		report.State = GedcomImportStateCompleted
		body := importResultBody(result)
		report.Result = &body
	}
	job.log.ended(result, err, last, finished.Sub(report.StartedAt))

	// Saved without the server's context, so an import stopped by a
	// shutdown is still reported failed rather than left running. A report
	// the store refuses is kept in memory instead, so the import is not
	// served as running from the report saved when it started.
	saveErr := j.save(context.WithoutCancel(j.ctx), report)
	if saveErr != nil {
		slog.Error("could not save the report of a GEDCOM import", "import", report.Id, "error", saveErr)
	}

	// The ended report is published only now, with the import no longer
	// running, so a client that sees it end can start the next import.
	j.mu.Lock()
	job.report = report
	j.running = nil
	if saveErr != nil {
		j.unsaved[report.Id] = report
	}
	j.mu.Unlock()
	// Pruned after the last save, so that save cannot bring back a report
	// another import pruned while this one ran.
	j.prune(context.WithoutCancel(j.ctx))
	close(job.done)
}

// prune removes the reports of all but the importsKept imports started last
// (#2164), and forgets each report held in memory once the store no longer
// keeps its import's, so the cutoff applies to those too. A report the store
// cannot be asked about is kept.
func (j *importJobs) prune(ctx context.Context) {
	if err := j.store.PruneImports(ctx, importsKept); err != nil {
		slog.Warn("could not remove the reports of earlier GEDCOM imports", "error", err)
		return
	}
	j.mu.Lock()
	ids := slices.Collect(maps.Keys(j.unsaved))
	j.mu.Unlock()
	for _, id := range ids {
		if _, ok, err := j.store.Import(ctx, id); err == nil && !ok {
			j.mu.Lock()
			delete(j.unsaved, id)
			j.mu.Unlock()
		}
	}
}

// importFile imports upload, reporting its progress on job. A panic in the
// import fails it, as the request's recovery no longer covers it.
func (j *importJobs) importFile(job *importJob, upload *gedcomUpload) (result *command.ImportGedcomResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("a GEDCOM import panicked", "import", job.report.Id, "panic", r, "stack", string(debug.Stack()))
			result, err = nil, fmt.Errorf("%w: %v", errImportPanicked, r)
		}
	}()
	file, err := os.Open(upload.path)
	if err != nil {
		return nil, fmt.Errorf("open the uploaded file: %w", err)
	}
	defer func() { _ = file.Close() }()
	// A shutdown stops the import between records, never mid-write, and
	// rolls back everything it stored (ADR-018).
	return j.handler.ImportGedcom(domain.ContextWithActor(context.WithoutCancel(j.ctx), job.actor), command.ImportGedcomInput{
		Filename: upload.filename,
		FileSize: upload.size,
		Reader:   file,
		ImportID: job.report.Id,
		Stop:     j.ctx.Done(),
		OnProgress: func(p command.ImportProgress) {
			j.mu.Lock()
			storing := p.Phase == command.ImportStoring && job.progress.storingSince.IsZero()
			job.progress.update(p, j.now)
			j.mu.Unlock()
			if storing {
				job.log.storing(p.Version, p.Total)
			}
		},
	})
}

// runningFilename is the file of the running import, or "" when none runs.
func (j *importJobs) runningFilename() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.running == nil {
		return ""
	}
	return j.running.report.Filename
}

// wait returns job's report once it ended, or ctx's error if ctx ends first.
func (j *importJobs) wait(ctx context.Context, job *importJob) (GedcomImport, error) {
	select {
	case <-job.done:
		return j.reportOf(job), nil
	case <-ctx.Done():
		return GedcomImport{}, ctx.Err()
	}
}

// reportOf returns a copy of job's report.
func (j *importJobs) reportOf(job *importJob) GedcomImport {
	j.mu.Lock()
	defer j.mu.Unlock()
	return job.current(j.now())
}

// get returns the report of the import id.
func (j *importJobs) get(ctx context.Context, id uuid.UUID) (GedcomImport, bool, error) {
	j.mu.Lock()
	if j.running != nil && j.running.report.Id == id {
		defer j.mu.Unlock()
		return j.running.current(j.now()), true, nil
	}
	report, ok := j.unsaved[id]
	j.mu.Unlock()
	if ok {
		return report, true, nil
	}
	report, ok, err := decodeImportReport(j.store.Import(ctx, id))
	if err != nil || !ok {
		return report, ok, err
	}
	report, err = j.reconcile(ctx, report)
	return report, true, err
}

// latest returns the report of the import started last.
func (j *importJobs) latest(ctx context.Context) (GedcomImport, bool, error) {
	j.mu.Lock()
	if j.running != nil {
		defer j.mu.Unlock()
		return j.running.current(j.now()), true, nil
	}
	j.mu.Unlock()
	report, ok, err := decodeImportReport(j.store.LatestImport(ctx))
	if err != nil || !ok {
		return report, ok, err
	}
	report, err = j.reconcile(ctx, report)
	return report, true, err
}

// reconcile returns report, as read from the store: the final report held in
// memory when the store refused it, or its outcome (settle) when it says
// running but no import runs it. Such a report is one no import will finish:
// its last save failed, or the server that ran it stopped. The latter is also
// saved when the server starts (failInterrupted), but only for the latest
// import, and the former not at all. The check runs without j.mu held, as it
// reads the event store; a report no import runs never runs again.
func (j *importJobs) reconcile(ctx context.Context, report GedcomImport) (GedcomImport, error) {
	j.mu.Lock()
	unsaved, isUnsaved := j.unsaved[report.Id]
	live := j.running != nil && j.running.report.Id == report.Id
	j.mu.Unlock()
	if isUnsaved {
		return unsaved, nil
	}
	if report.State != GedcomImportStateRunning || live {
		return report, nil
	}
	return j.settle(ctx, report)
}

// interruptedImport is report as the failure of the import it reports running
// when no import runs it.
func interruptedImport(report GedcomImport) GedcomImport {
	report.State = GedcomImportStateFailed
	report.Progress = nil
	report.Error = &Error{Code: importIncomplete, Message: importStoppedMessage + "."}
	return report
}

// committedImportWarning opens the report of an import that committed before
// the server that ran it stopped, so before it saved its report.
const committedImportWarning = "The server stopped after this import was stored, before its report was saved. " +
	"Everything it imported is in the tree; this report gives what the import recorded, " +
	"without the lines it did not keep"

// committedImport is report as the completion of the import it reports
// running, which recorded imported when it committed (#2197): the counts,
// warnings and errors imported carries, but not the lines it did not keep,
// which are counted after the commit.
func committedImport(report GedcomImport, imported domain.GedcomImported) GedcomImport {
	finished := imported.Timestamp.UTC()
	report.State = GedcomImportStateCompleted
	report.FinishedAt = &finished
	report.Progress = nil
	report.Error = nil
	body := importResultBody(&command.ImportGedcomResult{
		PersonsImported:  imported.PersonsImported,
		FamiliesImported: imported.FamiliesImported,
		MediaImported:    imported.MediaImported,
		Warnings:         append([]string{committedImportWarning}, imported.Warnings...),
		Errors:           imported.Errors,
	})
	report.Result = &body
	return report
}

// removeAll removes every import report, as emptying the tree does (#2164):
// their warnings can quote the imported files. The caller holds the write
// gate exclusively, so no import runs.
func (j *importJobs) removeAll(ctx context.Context) error {
	if err := j.store.PruneImports(ctx, 0); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	clear(j.unsaved)
	return nil
}

// shutdown stops a running import and waits until its report is saved, or
// until ctx ends.
func (j *importJobs) shutdown(ctx context.Context) error {
	// An upload still spooling is refused when it asks to start, so no
	// import is added once the wait below begins.
	j.mu.Lock()
	j.closed = true
	j.mu.Unlock()
	j.stop()
	done := make(chan struct{})
	go func() {
		j.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for the running import to stop: %w", ctx.Err())
	}
}

func (j *importJobs) save(ctx context.Context, report GedcomImport) error {
	encoded, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("encode import report: %w", err)
	}
	return j.store.SaveImport(ctx, report.Id, report.StartedAt, encoded)
}

func decodeImportReport(encoded []byte, ok bool, err error) (GedcomImport, bool, error) {
	if err != nil || !ok {
		return GedcomImport{}, false, err
	}
	var report GedcomImport
	if err := json.Unmarshal(encoded, &report); err != nil {
		return GedcomImport{}, false, fmt.Errorf("decode import report: %w", err)
	}
	return report, true, nil
}

// importFailure is how a failed import is reported: import_incomplete when
// the server stopped it partway, it panicked or the database could not store
// it, which rolled back what it stored (ADR-018), and bad_request when the
// file was refused.
func importFailure(err error) *Error {
	if errors.Is(err, errImportPanicked) {
		return &Error{Code: importIncomplete, Message: "The import stopped unexpectedly. Nothing it stored is kept, and the tree is as it was before it: " + err.Error()}
	}
	if errors.Is(err, command.ErrImportCancelled) {
		return &Error{Code: importIncomplete, Message: importStoppedMessage + ": " + err.Error()}
	}
	if errors.Is(err, command.ErrImportNotStored) {
		return &Error{Code: importIncomplete, Message: "The database could not store the import. Nothing it stored is kept, and the tree is as it was before it: " + err.Error()}
	}
	return &Error{Code: importErrorCode(err), Message: err.Error()}
}

// importResultBody is a completed import's result as the API returns it.
func importResultBody(result *command.ImportGedcomResult) ImportResult {
	warnings := make([]ImportWarning, len(result.Warnings))
	for i, w := range result.Warnings {
		warnings[i] = ImportWarning{Message: w} // lines are not tracked
	}
	body := ImportResult{
		Success:          true,
		PersonsImported:  result.PersonsImported,
		FamiliesImported: result.FamiliesImported,
		MediaImported:    result.MediaImported,
		NotKept:          importNotKept(result),
		Warnings:         &warnings,
	}
	if len(result.Errors) > 0 {
		errs := make([]ImportError, len(result.Errors))
		for i, e := range result.Errors {
			errs[i] = ImportError{Message: e}
		}
		body.Errors = &errs
	}
	return body
}

// gedcomUpload is an uploaded GEDCOM file spooled to a temporary file, so
// its import can outlive the request that sent it.
type gedcomUpload struct {
	filename string
	path     string
	size     int64
}

func (u *gedcomUpload) remove() {
	if err := os.Remove(u.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("could not remove an uploaded GEDCOM file", "path", u.path, "error", err)
	}
}

// RemoveImportSpools removes the uploads spooled to the temporary directory
// under key that no import will finish (#2164): an import removes its upload
// when it ends, but not when the server is killed or crashes under it. Call it
// before the server starts, while no import of this process runs. Uploads
// spooled under another key, by a server on another database, are left alone
// (#2169); a second server on the same database shares the key (#2186).
func RemoveImportSpools(key string) {
	removeImportSpools(os.TempDir(), key)
}

// removeImportSpools removes every upload spooled in dir under key.
func removeImportSpools(dir, key string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		slog.Warn("could not look for GEDCOM uploads left spooled", "dir", dir, "error", err)
		return
	}
	for _, entry := range entries {
		if matched, _ := filepath.Match(importSpoolPattern(key), entry.Name()); matched && entry.Type().IsRegular() {
			slog.Info("removing a GEDCOM upload an earlier server left spooled", "file", entry.Name())
			(&gedcomUpload{path: filepath.Join(dir, entry.Name())}).remove()
		}
	}
}

// Why an upload is refused with 400.
var (
	errNoGedcomFile           = errors.New("no file uploaded")
	errGedcomUploadUnreadable = errors.New("failed to read uploaded file")
)

// uploadReadError is a failure to read the upload from the client, as opposed
// to a failure to write it to the spool.
type uploadReadError struct{ err error }

func (e *uploadReadError) Error() string { return e.err.Error() }
func (e *uploadReadError) Unwrap() error { return e.err }

// uploadSource marks the errors of reading the upload as *uploadReadError.
type uploadSource struct{ r io.Reader }

func (u uploadSource) Read(p []byte) (int, error) {
	n, err := u.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = &uploadReadError{err}
	}
	return n, err
}

// spoolGedcomUpload reads the part named "file" of body to a temporary file
// spooled under key (see WithImportSpool).
// It fails with errNoGedcomFile, errGedcomUploadUnreadable, or a
// *fileTooLargeError for a file over limit bytes; any other error, such as a
// failed write of the spool, is the server's.
func spoolGedcomUpload(body *multipart.Reader, limit int64, key string) (*gedcomUpload, error) {
	if body == nil {
		return nil, errNoGedcomFile
	}
	var part *multipart.Part
	for {
		p, err := body.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, errNoGedcomFile
		}
		if bodyTooLarge(err) {
			return nil, &fileTooLargeError{limit: limit}
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errGedcomUploadUnreadable, err)
		}
		if p.FormName() == "file" {
			part = p
			break
		}
		_ = p.Close()
	}
	defer func() { _ = part.Close() }()

	file, err := os.CreateTemp("", importSpoolPattern(key))
	if err != nil {
		return nil, fmt.Errorf("spool the uploaded file: %w", err)
	}
	upload := &gedcomUpload{filename: part.FileName(), path: file.Name()}
	upload.size, err = io.Copy(file, &cappedImportReader{r: uploadSource{part}, limit: limit})
	if closeErr := file.Close(); err == nil && closeErr != nil {
		err = fmt.Errorf("spool the uploaded file: %w", closeErr)
	}
	if err != nil {
		upload.remove()
		var tooLarge *fileTooLargeError
		var readErr *uploadReadError
		switch {
		case errors.As(err, &tooLarge):
			return nil, err
		case errors.As(err, &readErr):
			return nil, fmt.Errorf("%w: %w", errGedcomUploadUnreadable, err)
		}
		return nil, fmt.Errorf("spool the uploaded file: %w", err)
	}
	return upload, nil
}

// uploadRefusal is the 400 body of an upload spoolGedcomUpload refused, or
// false when err is the server's own.
func uploadRefusal(err error) (Error, bool) {
	switch {
	case errors.Is(err, errNoGedcomFile):
		return Error{Code: "bad_request", Message: "No file uploaded"}, true
	case errors.Is(err, errGedcomUploadUnreadable):
		return Error{Code: "bad_request", Message: "Failed to read uploaded file"}, true
	}
	return Error{}, false
}

// StartGedcomImport implements StrictServerInterface (#2120).
func (ss *StrictServer) StartGedcomImport(ctx context.Context, request StartGedcomImportRequestObject) (StartGedcomImportResponseObject, error) {
	limit := ss.server.config.GedcomMaxImportSize()
	upload, err := spoolGedcomUpload(request.Body, limit, ss.server.importSpool)
	if body, tooLarge := fileTooLargeBody(err); tooLarge {
		return StartGedcomImport413JSONResponse(body), nil
	}
	if body, refused := uploadRefusal(err); refused {
		return StartGedcomImport400JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	job, err := ss.server.imports.start(ctx, upload)
	var running *importRunningError
	if errors.As(err, &running) {
		return StartGedcomImport409JSONResponse{ImportRunningJSONResponse{Code: importRunning, Message: running.Error()}}, nil
	}
	if err != nil {
		return nil, err
	}
	return StartGedcomImport202JSONResponse(ss.server.imports.reportOf(job)), nil
}

// GetGedcomImport implements StrictServerInterface (#2120).
func (ss *StrictServer) GetGedcomImport(ctx context.Context, request GetGedcomImportRequestObject) (GetGedcomImportResponseObject, error) {
	report, ok, err := ss.server.imports.get(ctx, request.ImportId)
	if err != nil {
		return nil, err
	}
	if !ok {
		return GetGedcomImport404JSONResponse{NotFoundJSONResponse{Code: CodeNotFound, Message: "Import not found"}}, nil
	}
	return GetGedcomImport200JSONResponse(report), nil
}

// GetLatestGedcomImport implements StrictServerInterface (#2120).
func (ss *StrictServer) GetLatestGedcomImport(ctx context.Context, _ GetLatestGedcomImportRequestObject) (GetLatestGedcomImportResponseObject, error) {
	report, ok, err := ss.server.imports.latest(ctx)
	if err != nil {
		return nil, err
	}
	if !ok {
		return GetLatestGedcomImport404JSONResponse{NotFoundJSONResponse{Code: CodeNotFound, Message: "No import has run"}}, nil
	}
	return GetLatestGedcomImport200JSONResponse(report), nil
}
