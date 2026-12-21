package main

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/storage"
	"github.com/cacack/my-family/internal/updatecheck"
)

// failingTransport fails every request and counts them.
type failingTransport struct{ calls atomic.Int32 }

func (f *failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.calls.Add(1)
	return nil, errors.New("no network in tests")
}

// TestUpdateCheckerFor checks that the update check exists, and so can make
// a request, only when UPDATE_CHECK_ENABLED is set.
func TestUpdateCheckerFor(t *testing.T) {
	transport := &failingTransport{}
	client := updatecheck.WithClient(&http.Client{Transport: transport})

	if c := updateCheckerFor(&config.Config{}, "0.26.0", client); c != nil {
		t.Fatalf("updateCheckerFor(disabled) = %v, want nil", c)
	}
	if n := transport.calls.Load(); n != 0 {
		t.Errorf("disabled: %d requests made, want none", n)
	}

	c := updateCheckerFor(&config.Config{UpdateCheckEnabled: true}, "0.26.0", client)
	if c == nil {
		t.Fatal("updateCheckerFor(enabled) = nil")
	}
	if res := c.Status(context.Background()); res.State != updatecheck.StateFailed {
		t.Errorf("Status() = %+v, want failed through the given client", res)
	}
	if n := transport.calls.Load(); n != 1 {
		t.Errorf("enabled: %d requests made, want 1", n)
	}
}

// TestAboutDatabase checks every storage backend has its own name on the About
// page.
func TestAboutDatabase(t *testing.T) {
	for backend, want := range map[storage.Backend]api.AboutBuildDatabase{
		storage.BackendMemory:   api.AboutBuildDatabaseMemory,
		storage.BackendSQLite:   api.AboutBuildDatabaseSqlite,
		storage.BackendPostgres: api.AboutBuildDatabasePostgresql,
	} {
		if got := aboutDatabase(backend); got != want {
			t.Errorf("aboutDatabase(%q) = %q, want %q", backend, got, want)
		}
	}
}
