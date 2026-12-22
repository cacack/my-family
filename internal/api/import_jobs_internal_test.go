package api

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// failingImportStore fails every call with err, or saves and reads report.
type failingImportStore struct {
	err    error
	report []byte
}

func (s *failingImportStore) SaveImport(context.Context, uuid.UUID, time.Time, []byte) error {
	return s.err
}

func (s *failingImportStore) Import(context.Context, uuid.UUID) ([]byte, bool, error) {
	return s.report, s.report != nil, s.err
}

func (s *failingImportStore) LatestImport(context.Context) ([]byte, bool, error) {
	return s.report, s.report != nil, s.err
}

func (s *failingImportStore) PruneImports(context.Context, int) error {
	return s.err
}

func newImportJobsServer(store repository.ImportStore) *Server {
	events := memory.NewEventStore()
	return NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}, events,
		memory.NewReadModelStore(), memory.NewSnapshotStore(events), nil, WithImportStore(store))
}

// spooledUpload writes file to a temporary upload, as spoolGedcomUpload does.
func spooledUpload(t *testing.T, file string) *gedcomUpload {
	t.Helper()
	path := filepath.Join(t.TempDir(), "upload.ged")
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	return &gedcomUpload{filename: "upload.ged", path: path, size: int64(len(file))}
}

// TestImportJobs_StoreFailures: a report that cannot be saved refuses the
// import and removes its upload; one that cannot be read is the server's
// error, not "no import".
func TestImportJobs_StoreFailures(t *testing.T) {
	boom := errors.New("boom")
	server := newImportJobsServer(&failingImportStore{err: boom})

	upload := spooledUpload(t, "0 HEAD\n0 TRLR\n")
	if _, err := server.imports.start(context.Background(), upload); !errors.Is(err, boom) {
		t.Errorf("start with a failing store = %v, want boom", err)
	}
	if _, err := os.Stat(upload.path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused upload was left at %s", upload.path)
	}
	if _, _, err := server.imports.latest(context.Background()); !errors.Is(err, boom) {
		t.Errorf("latest with a failing store = %v, want boom", err)
	}
	if _, _, err := server.imports.get(context.Background(), uuid.New()); !errors.Is(err, boom) {
		t.Errorf("get with a failing store = %v, want boom", err)
	}

	corrupt := newImportJobsServer(&failingImportStore{report: []byte("not json")})
	if _, _, err := corrupt.imports.latest(context.Background()); err == nil || !strings.Contains(err.Error(), "decode import report") {
		t.Errorf("latest of a corrupt report = %v, want a decode error", err)
	}
}

// TestImportJobs_WaitEndsWithTheClient: a request that waits for an import
// stops waiting when its client goes away.
func TestImportJobs_WaitEndsWithTheClient(t *testing.T) {
	server := newImportJobsServer(memory.NewImportStore())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := server.imports.wait(ctx, &importJob{done: make(chan struct{})}); !errors.Is(err, context.Canceled) {
		t.Errorf("wait for a gone client = %v, want context.Canceled", err)
	}
}

// TestSpoolGedcomUpload_Refusals: what spoolGedcomUpload refuses, and the 400
// body each refusal is answered with.
func TestSpoolGedcomUpload_Refusals(t *testing.T) {
	if _, err := spoolGedcomUpload(nil, 100); !errors.Is(err, errNoGedcomFile) {
		t.Errorf("no body = %v, want errNoGedcomFile", err)
	}
	broken := multipart.NewReader(strings.NewReader("--boundary\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.ged\"\r\n\r\n0 HEAD\n"), "boundary")
	_, err := spoolGedcomUpload(broken, 100)
	if body, refused := uploadRefusal(err); !refused || body.Message != "Failed to read uploaded file" {
		t.Errorf("unreadable body = %v, refusal %v %q", err, refused, body.Message)
	}

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, _ := writer.CreateFormFile("file", "big.ged")
	_, _ = part.Write(bytes.Repeat([]byte("x"), 200))
	_ = writer.Close()
	_, err = spoolGedcomUpload(multipart.NewReader(&buf, writer.Boundary()), 100)
	if _, tooLarge := fileTooLargeBody(err); !tooLarge {
		t.Errorf("file over the limit = %v, want a fileTooLargeError", err)
	}

	if _, refused := uploadRefusal(errors.New("disk full")); refused {
		t.Error("the server's own error was answered as a refused upload")
	}
}

// TestRemoveImportSpools: the uploads an earlier server left spooled are
// removed, and nothing else (#2164).
func TestRemoveImportSpools(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	write := func(name string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("0 HEAD\n0 TRLR\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	left := write("myfamily-import-123456.ged")
	other := write("family.ged")
	backup := write("myfamily-backup-1.zip")
	if err := os.Mkdir(filepath.Join(dir, "myfamily-import-dir.ged"), 0o700); err != nil {
		t.Fatal(err)
	}

	if os.TempDir() == dir {
		RemoveImportSpools()
	} else {
		removeImportSpools(dir) // os.TempDir ignores TMPDIR on Windows
	}

	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the spooled upload was left at %s", left)
	}
	for _, path := range []string{other, backup, filepath.Join(dir, "myfamily-import-dir.ged")} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s, not a spooled upload, was removed: %v", path, err)
		}
	}

	removeImportSpools(filepath.Join(dir, "missing")) // logs, does not fail
}

// TestImportJobs_KeepsTheLatestReports: an import, once it ends, removes the
// reports of all but the importsKept imports started last (#2164).
func TestImportJobs_KeepsTheLatestReports(t *testing.T) {
	store := memory.NewImportStore()
	ctx := context.Background()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ids := make([]uuid.UUID, importsKept)
	for i := range ids {
		ids[i] = uuid.New()
		report := `{"id":"` + ids[i].String() + `","state":"completed","filename":"a.ged","started_at":"2026-01-01T00:00:00Z"}`
		if err := store.SaveImport(ctx, ids[i], start.Add(time.Duration(i)*time.Minute), []byte(report)); err != nil {
			t.Fatal(err)
		}
	}
	server := newImportJobsServer(store)
	job, err := server.imports.start(ctx, spooledUpload(t, "0 HEAD\n0 TRLR\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.imports.wait(ctx, job); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Import(ctx, ids[0]); ok {
		t.Error("the report of the import started first was kept")
	}
	for _, id := range append(ids[1:], job.report.Id) {
		if _, ok, _ := store.Import(ctx, id); !ok {
			t.Errorf("the report of import %v was removed", id)
		}
	}
}

// TestImportJobs_PrunesAfterTheLastSave: an import whose report is older
// than the importsKept kept is pruned after its last save, so that save does
// not bring it back, and a report held in memory is forgotten once the store
// no longer keeps its import's (#2164).
func TestImportJobs_PrunesAfterTheLastSave(t *testing.T) {
	store := memory.NewImportStore()
	ctx := context.Background()
	later := time.Now().Add(time.Hour)
	for i := range importsKept {
		id := uuid.New()
		if err := store.SaveImport(ctx, id, later.Add(time.Duration(i)*time.Minute), []byte(`{"state":"completed"}`)); err != nil {
			t.Fatal(err)
		}
	}
	server := newImportJobsServer(store)
	pruned, kept := uuid.New(), uuid.New()
	if err := store.SaveImport(ctx, kept, later.Add(time.Hour), []byte(`{"state":"running"}`)); err != nil {
		t.Fatal(err)
	}
	server.imports.unsaved[pruned] = GedcomImport{Id: pruned, State: GedcomImportStateCompleted}
	server.imports.unsaved[kept] = GedcomImport{Id: kept, State: GedcomImportStateCompleted}

	job, err := server.imports.start(ctx, spooledUpload(t, "0 HEAD\n0 TRLR\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.imports.wait(ctx, job); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Import(ctx, job.report.Id); ok {
		t.Error("the report of the import started first was saved back after it was pruned")
	}
	if _, ok, _ := server.imports.get(ctx, pruned); ok {
		t.Error("a report held in memory outlived the cutoff")
	}
	if report, ok, _ := server.imports.get(ctx, kept); !ok || report.State != GedcomImportStateCompleted {
		t.Errorf("get(kept) = %v, %v; want the completed report held in memory", report.State, ok)
	}

	failing := newImportJobsServer(&failingImportStore{err: errors.New("boom")})
	failing.imports.unsaved[pruned] = GedcomImport{Id: pruned}
	failing.imports.prune(ctx)
	if _, ok := failing.imports.unsaved[pruned]; !ok {
		t.Error("a report held in memory was forgotten while the store fails")
	}
}

// TestEmptyTree_RemovesImportReports: emptying the tree removes every import
// report, the ones held in memory because the store refused them included,
// and fails, before emptying the tree, when the store cannot remove them
// (#2164).
func TestEmptyTree_RemovesImportReports(t *testing.T) {
	ctx := context.Background()
	store := memory.NewImportStore()
	events := memory.NewEventStore()
	server := NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}, events,
		memory.NewReadModelStore(), memory.NewSnapshotStore(events), nil,
		WithImportStore(store), WithEmptyTree(func(context.Context) error { return nil }))
	stored := uuid.New()
	if err := store.SaveImport(ctx, stored, time.Now(), []byte(`{"state":"completed"}`)); err != nil {
		t.Fatal(err)
	}
	unsaved := uuid.New()
	server.imports.unsaved[unsaved] = GedcomImport{Id: unsaved, State: GedcomImportStateCompleted}

	if _, err := NewStrictServer(server).EmptyTree(ctx, emptyTreeConfirm); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := server.imports.latest(ctx); ok || err != nil {
		t.Errorf("latest after the empty = ok %v, err %v; want none", ok, err)
	}
	for _, id := range []uuid.UUID{stored, unsaved} {
		if _, ok, err := server.imports.get(ctx, id); ok || err != nil {
			t.Errorf("get(%v) after the empty = ok %v, err %v; want none", id, ok, err)
		}
	}

	boom := errors.New("boom")
	emptied := false
	failing := NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}, events,
		memory.NewReadModelStore(), memory.NewSnapshotStore(events), nil,
		WithImportStore(&failingImportStore{err: boom}), WithEmptyTree(func(context.Context) error {
			emptied = true
			return nil
		}))
	if _, err := NewStrictServer(failing).EmptyTree(ctx, emptyTreeConfirm); !errors.Is(err, boom) {
		t.Errorf("empty with a failing import store = %v, want boom", err)
	}
	if emptied {
		t.Error("the tree was emptied although its import reports were not removed")
	}
}
