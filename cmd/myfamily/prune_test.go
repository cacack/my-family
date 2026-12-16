package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/storage"
)

// failingAuditPrune is an account store whose old audit entries cannot be
// deleted.
type failingAuditPrune struct {
	repository.AccountStore
}

func (failingAuditPrune) DeleteAuthAuditBefore(context.Context, time.Time) (int, error) {
	return 0, errors.New("disk full")
}

// TestNewAPIServer_PrunesAuthAudit checks that starting the server applies
// AUTH_AUDIT_RETENTION_DAYS with no sign-in, in open mode as well, and that a
// prune that fails is logged without stopping the start (#1672).
func TestNewAPIServer_PrunesAuthAudit(t *testing.T) {
	for _, tt := range []struct {
		name    string
		mode    config.AuthMode
		failing bool
		want    []string
	}{
		{name: "open mode", mode: config.AuthModeOpen, want: []string{"recent"}},
		{name: "accounts mode", mode: config.AuthModeAccounts, want: []string{"recent"}},
		{name: "failing prune", mode: config.AuthModeOpen, failing: true, want: []string{"old", "recent"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{
				SQLitePath:             filepath.Join(t.TempDir(), "myfamily.db"),
				AuthMode:               tt.mode,
				AuthAuditRetentionDays: "30",
			}
			stores, err := storage.Open(cfg, storage.AccessServe)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = stores.Close() })
			ctx := context.Background()
			_ = stores.ProjectionFailureWarning(ctx)
			now := time.Now()
			for name, age := range map[string]time.Duration{"old": 31 * 24 * time.Hour, "recent": 29 * 24 * time.Hour} {
				if err := stores.Accounts.AppendAuthAudit(ctx, &repository.AuthAuditEntry{At: now.Add(-age),
					Action: repository.AuthActionSignInFailed, Username: name}); err != nil {
					t.Fatal(err)
				}
			}
			accounts := stores.Accounts
			if tt.failing {
				stores.Accounts = failingAuditPrune{accounts}
			}
			var logged bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
			t.Cleanup(func() { slog.SetDefault(prev) })

			if _, err := newAPIServer(cfg, stores, nil, log.New(io.Discard, "", 0)); err != nil {
				t.Fatalf("newAPIServer: %v", err)
			}

			entries, err := accounts.ListAuthAudit(ctx, 100, 0)
			if err != nil {
				t.Fatal(err)
			}
			var kept []string
			for _, e := range entries {
				kept = append(kept, e.Username)
			}
			slices.Sort(kept)
			if !slices.Equal(kept, tt.want) {
				t.Errorf("audit entries kept = %v, want %v", kept, tt.want)
			}
			if gotLog := strings.Contains(logged.String(), "could not delete old audit entries"); gotLog != tt.failing {
				t.Errorf("log = %q, want the prune failure logged: %v", logged.String(), tt.failing)
			}
		})
	}
}
