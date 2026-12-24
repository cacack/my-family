package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/cacack/my-family/internal/auth"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// newEmptyTreeServer is an open-mode server whose emptier counts its calls.
func newEmptyTreeServer(t *testing.T, read repository.ReadModelStore, calls *int) *Server {
	t.Helper()
	events := memory.NewEventStore()
	if read == nil {
		read = memory.NewReadModelStore()
	}
	server := NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}, events, read, memory.NewSnapshotStore(events), nil,
		WithEmptyTree(func(_ context.Context, before func() error) (int, error) {
			if err := before(); err != nil {
				return 0, err
			}
			*calls++
			return 0, nil
		}))
	server.emptyTreeWait = 50 * time.Millisecond
	return server
}

var emptyTreeConfirm = EmptyTreeRequestObject{Body: &EmptyTreeJSONRequestBody{Confirm: "empty tree"}}

// TestEmptyTree_WaitsForRunningWrites pins that the empty never runs while a
// change, such as an import, still runs: it refuses with tree_busy instead.
func TestEmptyTree_WaitsForRunningWrites(t *testing.T) {
	calls := 0
	server := newEmptyTreeServer(t, nil, &calls)
	ss := NewStrictServer(server)

	server.writes.mu.RLock()
	resp, err := ss.EmptyTree(context.Background(), emptyTreeConfirm)
	server.writes.mu.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	if busy, ok := resp.(EmptyTree409JSONResponse); !ok || busy.Code != "tree_busy" {
		t.Errorf("empty while a write runs = %#v, want 409 tree_busy", resp)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	server.writes.mu.RLock()
	resp, err = ss.EmptyTree(ctx, emptyTreeConfirm)
	server.writes.mu.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	if busy, ok := resp.(EmptyTree409JSONResponse); !ok || busy.Code != "tree_busy" {
		t.Errorf("empty for a cancelled request while a write runs = %#v, want 409 tree_busy", resp)
	}
	if calls != 0 {
		t.Errorf("the tree was emptied %d times while a write ran", calls)
	}

	// Once the write is done, the empty goes ahead and lets the next one in.
	if resp, err := ss.EmptyTree(context.Background(), emptyTreeConfirm); err != nil {
		t.Fatal(err)
	} else if _, ok := resp.(EmptyTree200JSONResponse); !ok || calls != 1 {
		t.Errorf("empty with no write running = %#v after %d calls, want 200 after 1", resp, calls)
	}
	if !server.writes.mu.TryRLock() {
		t.Fatal("the empty kept the write gate")
	}
	server.writes.mu.RUnlock()
}

// TestGateTreeWrites pins which requests the write gate holds back while the
// tree is emptied: every API change, and no read.
func TestGateTreeWrites(t *testing.T) {
	calls := 0
	server := newEmptyTreeServer(t, nil, &calls)
	server.writes.mu.Lock()
	defer func() {
		if !server.writes.mu.TryLock() {
			t.Error("a request kept the write gate")
		}
	}()

	serve := func(method, path, body string) <-chan int {
		done := make(chan int, 1)
		go func() {
			req := httptest.NewRequest(method, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			server.Echo().ServeHTTP(rec, req)
			done <- rec.Code
		}()
		return done
	}

	for _, path := range []string{"/api/v1/persons", "/healthz"} {
		select {
		case <-serve(http.MethodGet, path, ""):
		case <-time.After(2 * time.Second):
			t.Errorf("GET %s waited for the write gate", path)
		}
	}
	select {
	case code := <-serve(http.MethodPost, "/api/v1/tree/empty", `{"confirm":"empty tree"}`):
		if code != http.StatusConflict {
			t.Errorf("a second empty while one runs: %d, want 409", code)
		}
	case <-time.After(2 * time.Second):
		t.Error("the empty waited on its own gate")
	}

	write := serve(http.MethodPost, "/api/v1/persons", `{"given_name":"Ada","surname":"King"}`)
	select {
	case code := <-write:
		t.Fatalf("a change ran while the tree was emptied: %d", code)
	case <-time.After(100 * time.Millisecond):
	}
	server.writes.mu.Unlock()
	select {
	case code := <-write:
		if code != http.StatusCreated {
			t.Errorf("the held change: %d, want 201", code)
		}
	case <-time.After(2 * time.Second):
		t.Error("the held change never ran")
	}
}

// TestGateTreeWrites_AccountChangeDuringImport: an account change the
// database refused for an import is 409 import_running, telling the caller to
// try again, or, for an account created before its sign-in was refused, to
// sign in instead (#2196).
func TestGateTreeWrites_AccountChangeDuringImport(t *testing.T) {
	server := newEmptyTreeServer(t, nil, new(int))
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"refused", fmt.Errorf("sign in: %w", repository.ErrImportStoring), "try again once it is done"},
		{"created", fmt.Errorf("%w: %w", auth.ErrCreatedNotSignedIn, repository.ErrImportStoring), "Your account was created"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const path = "/api/v1/auth/invites/accept"
			rec := httptest.NewRecorder()
			c := server.Echo().NewContext(httptest.NewRequest(http.MethodPost, path, http.NoBody), rec)
			c.SetPath(path)
			if err := server.gateTreeWrites(func(echo.Context) error { return tc.err })(c); err != nil {
				t.Fatal(err)
			}
			if body := rec.Body.String(); rec.Code != http.StatusConflict || !strings.Contains(body, importRunning) || !strings.Contains(body, tc.want) {
				t.Errorf("= %d %s, want 409 import_running saying %q", rec.Code, body, tc.want)
			}
		})
	}
}

// failingCounts fails the count the empty reports.
type failingCounts struct {
	repository.ReadModelStore
}

func (failingCounts) ListPersons(context.Context, repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	return nil, 0, errors.New("disk read failed")
}

func TestEmptyTree_CountFails(t *testing.T) {
	calls := 0
	server := newEmptyTreeServer(t, failingCounts{memory.NewReadModelStore()}, &calls)
	if _, err := NewStrictServer(server).EmptyTree(context.Background(), emptyTreeConfirm); err == nil || calls != 0 {
		t.Errorf("empty with a failing count = %v after %d calls, want an error and no empty", err, calls)
	}
}

// TestEmptyTree_MediaFiles: an emptier that finds the media files in use is
// answered as any other change under way, keeping the import reports, and the
// files it could not delete are reported (ADR-020 §6).
func TestEmptyTree_MediaFiles(t *testing.T) {
	events := memory.NewEventStore()
	left, busy := 0, true
	server := NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}, events, memory.NewReadModelStore(), memory.NewSnapshotStore(events), nil,
		WithEmptyTree(func(_ context.Context, before func() error) (int, error) {
			if busy {
				return 0, fmt.Errorf("emptying: %w", repository.ErrTreeBusy)
			}
			return left, before()
		}))
	ss := NewStrictServer(server)
	resp, err := ss.EmptyTree(context.Background(), emptyTreeConfirm)
	if err != nil {
		t.Fatal(err)
	}
	if refused, ok := resp.(EmptyTree409JSONResponse); !ok || refused.Code != "tree_busy" {
		t.Errorf("empty with the media files in use = %#v, want 409 tree_busy", resp)
	}
	busy, left = false, 4
	resp, err = ss.EmptyTree(context.Background(), emptyTreeConfirm)
	if err != nil {
		t.Fatal(err)
	}
	if done, ok := resp.(EmptyTree200JSONResponse); !ok || done.MediaFilesLeft != 4 {
		t.Errorf("empty = %#v, want 4 media files left", resp)
	}
}

// unreadableMediaFiles is a media directory on a failing disk.
type unreadableMediaFiles struct{}

var errDisk = errors.New("input/output error")

func (unreadableMediaFiles) Hold(context.Context) (func(), error) { return func() {}, nil }
func (unreadableMediaFiles) Put(data []byte) (string, error)      { return mediafiles.Hash(data), nil }
func (unreadableMediaFiles) Get(string) ([]byte, error)           { return nil, errDisk }
func (unreadableMediaFiles) Open(string) (io.ReadCloser, int64, error) {
	return nil, 0, errDisk
}

// TestMedia_UnreadableFile: a file that is there and cannot be read is a server
// error, not a missing file, and one the server has no directory for is missing
// (ADR-020 §5).
func TestMedia_UnreadableFile(t *testing.T) {
	ctx := context.Background()
	read := memory.NewReadModelStore()
	id := uuid.New()
	if err := read.SaveMedia(ctx, domain.MainBranchID, &repository.MediaReadModel{ID: id, EntityType: "person", EntityID: uuid.New(),
		FileSize: 1, ContentHash: mediafiles.Hash([]byte("x")), ThumbnailHash: mediafiles.Hash([]byte("y"))}); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		opts []ServerOption
		want int
	}{
		{"unreadable", []ServerOption{WithMediaFiles(unreadableMediaFiles{})}, http.StatusInternalServerError},
		{"no directory", nil, http.StatusNotFound},
	} {
		events := memory.NewEventStore()
		server := NewServer(&config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeOpen}, events, read, memory.NewSnapshotStore(events), nil, tt.opts...)
		for _, part := range []string{"content", "thumbnail"} {
			rec := httptest.NewRecorder()
			server.Echo().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/media/"+id.String()+"/"+part, http.NoBody))
			if rec.Code != tt.want || strings.Contains(rec.Body.String(), errDisk.Error()) {
				t.Errorf("%s: GET %s = %d %s, want %d without the cause", tt.name, part, rec.Code, rec.Body, tt.want)
			}
		}
	}
}
