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
