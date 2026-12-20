package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/updatecheck"
)

// fakeUpdates is an UpdateChecker that returns a fixed result.
type fakeUpdates struct{ result updatecheck.Result }

func (f fakeUpdates) Status(context.Context) updatecheck.Result { return f.result }

var testBuild = api.WithBuildInfo("0.26.0", "639eccbe", "2026-12-20T12:00:00Z")

func aboutOf(t *testing.T, f *authFixture, r request) (api.About, string) {
	t.Helper()
	r.method, r.path = http.MethodGet, "/api/v1/about"
	rec := f.do(t, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /about = %d: %s", rec.Code, rec.Body)
	}
	var about api.About
	if err := json.Unmarshal(rec.Body.Bytes(), &about); err != nil {
		t.Fatal(err)
	}
	return about, rec.Body.String()
}

// ownerBuild is what the owner of a server with testBuild and no update check
// is shown.
func ownerBuild(database api.AboutBuildDatabase) *api.AboutBuild {
	return &api.AboutBuild{Commit: "639eccbe", BuildDate: "2026-12-20T12:00:00Z", Database: database,
		Update: api.UpdateStatus{State: api.UpdateStatusStateOff}}
}

func TestGetAbout_ByPrincipal(t *testing.T) {
	f := newAuthFixtureWith(t, accountsConfig, testBuild)
	f.createOwner(t)
	owner := f.signIn(t)
	f.openToVisitors(t)

	tests := []struct {
		name      string
		r         request
		wantBuild bool
	}{
		{name: "visitor", r: request{}},
		{name: "owner previewing as a visitor", r: request{cookie: owner, more: []*http.Cookie{{Name: "myfamily_preview", Value: "visitor"}}}},
		{name: "viewer", r: request{cookie: f.addMember(t, repository.RoleViewer)}},
		{name: "editor", r: request{cookie: f.addMember(t, repository.RoleEditor)}},
		{name: "owner", r: request{cookie: owner}, wantBuild: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			about, body := aboutOf(t, f, tt.r)
			anonymous := tt.r.cookie == nil || len(tt.r.more) > 0
			switch {
			case anonymous:
				if body != "{}\n" {
					t.Errorf("GET /about = %s, want {}", body)
				}
			case about.Version == nil || *about.Version != "0.26.0":
				t.Errorf("version = %v, want 0.26.0", about.Version)
			}
			if tt.wantBuild {
				if want := ownerBuild(api.AboutBuildDatabaseSqlite); about.Build == nil || *about.Build != *want {
					t.Errorf("build = %+v, want %+v", about.Build, want)
				}
			} else if about.Build != nil {
				t.Errorf("build = %+v, want none", about.Build)
			}
		})
	}
}

func TestGetAbout_VisitorNotLetIn(t *testing.T) {
	f := newAuthFixtureWith(t, accountsConfig, testBuild)
	f.createOwner(t)
	if rec := f.do(t, request{method: http.MethodGet, path: "/api/v1/about"}); !unauthenticated(rec) {
		t.Errorf("GET /about without a session = %d %s, want 401", rec.Code, rec.Body)
	}
}

func TestGetAbout_OpenModeIsOwner(t *testing.T) {
	tests := []struct {
		name string
		cfg  *config.Config
		want api.AboutBuildDatabase
	}{
		{name: "sqlite", cfg: &config.Config{AuthMode: config.AuthModeOpen}, want: api.AboutBuildDatabaseSqlite},
		{name: "postgresql", cfg: &config.Config{AuthMode: config.AuthModeOpen, DatabaseURL: "postgres://localhost/x"}, want: api.AboutBuildDatabasePostgresql},
		{name: "demo", cfg: &config.Config{DemoMode: true}, want: api.AboutBuildDatabaseMemory},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAuthFixtureWith(t, tt.cfg, testBuild)
			about, _ := aboutOf(t, f, request{})
			if about.Version == nil || *about.Version != "0.26.0" {
				t.Errorf("version = %v, want 0.26.0", about.Version)
			}
			if want := ownerBuild(tt.want); about.Build == nil || *about.Build != *want {
				t.Errorf("build = %+v, want %+v", about.Build, want)
			}
		})
	}
}

func TestGetAbout_UpdateStatus(t *testing.T) {
	checked := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		result updatecheck.Result
		want   string
	}{
		{name: "available", result: updatecheck.Result{State: updatecheck.StateAvailable, LatestVersion: "v0.27.0",
			URL: "https://github.com/cacack/my-family/releases/tag/v0.27.0", CheckedAt: checked},
			want: `{"checked_at":"2026-12-20T12:00:00Z","latest_version":"v0.27.0","state":"available","url":"https://github.com/cacack/my-family/releases/tag/v0.27.0"}`},
		{name: "up to date", result: updatecheck.Result{State: updatecheck.StateUpToDate, CheckedAt: checked},
			want: `{"checked_at":"2026-12-20T12:00:00Z","state":"up_to_date"}`},
		{name: "failed", result: updatecheck.Result{State: updatecheck.StateFailed, CheckedAt: checked},
			want: `{"checked_at":"2026-12-20T12:00:00Z","state":"failed"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAuthFixtureWith(t, &config.Config{AuthMode: config.AuthModeOpen}, testBuild,
				api.WithUpdateCheck(fakeUpdates{tt.result}))
			about, _ := aboutOf(t, f, request{})
			if about.Build == nil {
				t.Fatal("no build block")
			}
			got, err := json.Marshal(about.Build.Update)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("update = %s, want %s", got, tt.want)
			}
		})
	}
}

// TestGetAbout_NotInAppConfig checks the version stays out of /config, which
// a visitor reads.
func TestGetAbout_NotInAppConfig(t *testing.T) {
	f := newAuthFixtureWith(t, &config.Config{AuthMode: config.AuthModeOpen}, testBuild)
	cfg := appConfigOf(t, f, nil)
	for _, key := range []string{"version", "build", "commit"} {
		if _, ok := cfg[key]; ok {
			t.Errorf("GET /config has %q", key)
		}
	}
}
