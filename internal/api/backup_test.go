package api_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/backup"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository"
)

var accountsConfig = &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeAccounts}

// tempBackups points os.CreateTemp at a fresh directory and returns it, so a
// test can see the server's temporary backup files.
func tempBackups(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

// passCheck is a backup check that finds nothing to refuse.
func passCheck(context.Context, bool) (int, error) { return 0, nil }

func TestDownloadBackup_Owner(t *testing.T) {
	dir := tempBackups(t)
	const archive = "PK fake archive"
	f := newAuthFixtureWith(t, accountsConfig, api.WithBackup(passCheck, func(_ context.Context, _ bool, w io.Writer) error {
		_, err := io.WriteString(w, archive)
		return err
	}))
	f.createOwner(t)
	rec := f.do(t, request{method: http.MethodGet, path: "/api/v1/backup", cookie: f.signIn(t)})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if got := rec.Body.String(); got != archive {
		t.Errorf("body = %q, want the archive", got)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="myfamily-backup-`) || !strings.HasSuffix(cd, `.zip"`) {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if rec.Header().Get("Content-Length") != "15" {
		t.Errorf("Content-Length = %q, want 15", rec.Header().Get("Content-Length"))
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "myfamily-backup-*")); len(left) != 0 {
		t.Errorf("temporary backup files left behind: %v", left)
	}
}

// TestCheckBackup_Owner: the check answers how many media files are
// missing and writes no archive (#1833, ADR-020 §6).
func TestCheckBackup_Owner(t *testing.T) {
	checked, written := false, false
	f := newAuthFixtureWith(t, accountsConfig, api.WithBackup(func(context.Context, bool) (int, error) {
		checked = true
		return 3, nil
	}, func(context.Context, bool, io.Writer) error {
		written = true
		return nil
	}))
	f.createOwner(t)
	rec := f.do(t, request{method: http.MethodGet, path: "/api/v1/backup/check", cookie: f.signIn(t)})
	if body := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || body != `{"missing_media_files":3}` {
		t.Errorf("status = %d, body %s, want 200 and 3 missing files", rec.Code, body)
	}
	if !checked || written {
		t.Errorf("checked = %v, written = %v; want the check run and no archive written", checked, written)
	}
}

func TestBackup_OwnerOnly(t *testing.T) {
	called := false
	f := newAuthFixtureWith(t, accountsConfig, api.WithBackup(func(context.Context, bool) (int, error) {
		called = true
		return 0, nil
	}, func(context.Context, bool, io.Writer) error {
		called = true
		return nil
	}))
	f.createOwner(t)
	members := map[repository.Role]*http.Cookie{}
	for _, role := range []repository.Role{repository.RoleEditor, repository.RoleViewer} {
		members[role] = f.addMember(t, role)
	}
	for _, path := range []string{"/api/v1/backup", "/api/v1/backup/check"} {
		for role, cookie := range members {
			rec := f.do(t, request{method: http.MethodGet, path: path, cookie: cookie})
			if !forbidden(rec) {
				t.Errorf("%s as %s: %d %s, want forbidden", path, role, rec.Code, rec.Body)
			}
		}
		if rec := f.do(t, request{method: http.MethodGet, path: path}); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s signed out: status = %d, want 401", path, rec.Code)
		}
	}
	if called {
		t.Error("a backup was checked or written for someone who is not the owner")
	}
}

func TestBackup_Unavailable(t *testing.T) {
	f := newAuthFixture(t)
	f.createOwner(t)
	for _, path := range []string{"/api/v1/backup", "/api/v1/backup/check"} {
		rec := f.do(t, request{method: http.MethodGet, path: path, cookie: f.signIn(t)})
		if rec.Code != http.StatusConflict || errorCodeOf(rec) != "backup_unavailable" {
			t.Errorf("%s without a backup: %d %s, want 409 backup_unavailable", path, rec.Code, rec.Body)
		}
	}
}

// TestCheckBackup_Failure: a check that fails for any reason but a refusal
// the owner can fix is a server error.
func TestCheckBackup_Failure(t *testing.T) {
	f := newAuthFixtureWith(t, accountsConfig, api.WithBackup(func(context.Context, bool) (int, error) {
		return 0, errors.New("disk on fire")
	}, func(context.Context, bool, io.Writer) error { return nil }))
	f.createOwner(t)
	rec := f.do(t, request{method: http.MethodGet, path: "/api/v1/backup/check", cookie: f.signIn(t)})
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

// TestDownloadBackup_Failure: a backup that fails for any reason but a
// refusal the owner can fix is a server error, and nothing partial is sent.
func TestDownloadBackup_Failure(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"io", errors.New("disk on fire")},
		{"canceled", fmt.Errorf("check the read model for values no event records: %w", context.Canceled)},
		{"failed check", errors.New("check the read model for values no event records (if it awaits `myfamily rebuild`, run that first): boom")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tempBackups(t)
			f := newAuthFixtureWith(t, accountsConfig, api.WithBackup(passCheck, func(_ context.Context, _ bool, w io.Writer) error {
				_, _ = io.WriteString(w, "partial")
				return tc.err
			}))
			f.createOwner(t)
			rec := f.do(t, request{method: http.MethodGet, path: "/api/v1/backup", cookie: f.signIn(t)})
			if rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want 500", rec.Code)
			}
			if strings.Contains(rec.Body.String(), "partial") {
				t.Errorf("a failed backup was sent: %s", rec.Body)
			}
			if left, _ := filepath.Glob(filepath.Join(dir, "myfamily-backup-*")); len(left) != 0 {
				t.Errorf("temporary backup files left behind: %v", left)
			}
		})
	}
}

// TestBackup_Refused: each reason storage refuses a backup for is a 409
// naming the fix, matched by sentinel however it is wrapped, not a failed
// download (#1830, #1834), and the check answers it with the same code and
// message (#1833).
func TestBackup_Refused(t *testing.T) {
	for _, tc := range []struct {
		name, code, fix string
		err             error
	}{
		{"store schema newer", "backup_schema_newer", "newer release", repository.ErrStoreSchemaNewer},
		{"store schema older", "backup_needs_restart", "Restart the server", repository.ErrStoreSchemaOlder},
		{"older table shape", "backup_needs_restart", "Restart the server", backup.ErrSourceShape},
		{"unstamped read model", "backup_needs_rebuild", "myfamily rebuild", backup.ErrReadModelUnstamped},
		{"read-model-only values", "backup_needs_rebuild", "myfamily rebuild", backup.ErrReadModelOnlyValues},
		{"media directory unavailable", "backup_media_unavailable", "MEDIA_DIR", backup.ErrMediaUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tempBackups(t)
			refused := fmt.Errorf("back up SQLite database %q: %w: detail", "/secret/path.db", tc.err)
			f := newAuthFixtureWith(t, accountsConfig, api.WithBackup(func(context.Context, bool) (int, error) {
				return 0, refused
			}, func(_ context.Context, _ bool, w io.Writer) error {
				_, _ = io.WriteString(w, "partial")
				return refused
			}))
			f.createOwner(t)
			cookie := f.signIn(t)
			var bodies []string
			for _, path := range []string{"/api/v1/backup", "/api/v1/backup/check"} {
				rec := f.do(t, request{method: http.MethodGet, path: path, cookie: cookie})
				if rec.Code != http.StatusConflict || errorCodeOf(rec) != tc.code {
					t.Fatalf("%s: %d %s, want 409 %s", path, rec.Code, rec.Body, tc.code)
				}
				body := rec.Body.String()
				if !strings.Contains(body, tc.fix) {
					t.Errorf("%s: message does not name the fix %q: %s", path, tc.fix, body)
				}
				if strings.Contains(body, "partial") || strings.Contains(body, "/secret/path.db") {
					t.Errorf("%s: refusal leaks the archive or the database path: %s", path, body)
				}
				bodies = append(bodies, body)
			}
			if bodies[0] != bodies[1] {
				t.Errorf("the check's refusal %s differs from the download's %s", bodies[1], bodies[0])
			}
			if left, _ := filepath.Glob(filepath.Join(dir, "myfamily-backup-*")); len(left) != 0 {
				t.Errorf("temporary backup files left behind: %v", left)
			}
		})
	}
}

// TestBackupSettings: the owner turns uploads in backups off and on, no one
// else may, and a request that does not say which changes nothing (#2249).
func TestBackupSettings(t *testing.T) {
	const path = "/api/v1/settings/backup"
	f := newAuthFixture(t)
	f.createOwner(t)
	owner := f.signIn(t)
	assertSaved := func(label string, want bool) {
		t.Helper()
		rec := f.do(t, request{method: http.MethodGet, path: path, cookie: owner})
		if body, wanted := strings.TrimSpace(rec.Body.String()), fmt.Sprintf(`{"include_media":%v}`, want); rec.Code != http.StatusOK || body != wanted {
			t.Errorf("%s: GET = %d %s, want 200 %s", label, rec.Code, body, wanted)
		}
	}
	assertSaved("default", true)
	for _, include := range []bool{false, true, false} {
		body := fmt.Sprintf(`{"include_media":%v}`, include)
		rec := f.do(t, request{method: http.MethodPut, path: path, cookie: owner, body: body})
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != body {
			t.Errorf("PUT %s = %d %s", body, rec.Code, rec.Body)
		}
		assertSaved("after a save", include)
	}
	if err := f.settings.SetBackupIncludesMedia(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{}`, `{"include_media":null}`, `{"include_media":"no"}`} {
		if rec := f.do(t, request{method: http.MethodPut, path: path, cookie: owner, body: body}); rec.Code != http.StatusBadRequest {
			t.Errorf("PUT %s = %d %s, want 400", body, rec.Code, rec.Body)
		}
	}
	for _, role := range []repository.Role{repository.RoleEditor, repository.RoleViewer} {
		cookie := f.addMember(t, role)
		for _, r := range []request{
			{method: http.MethodGet, path: path, cookie: cookie},
			{method: http.MethodPut, path: path, cookie: cookie, body: `{"include_media":false}`},
		} {
			if rec := f.do(t, r); !forbidden(rec) {
				t.Errorf("%s as %s: %d %s, want forbidden", r.method, role, rec.Code, rec.Body)
			}
		}
	}
	assertSaved("after refused changes", true)
}

func TestBackupSettings_StoreUnusable(t *testing.T) {
	for name, tc := range map[string]struct {
		store repository.SettingsStore
		want  int
	}{
		"none":    {nil, http.StatusServiceUnavailable},
		"failing": {failingSettings{}, http.StatusInternalServerError},
	} {
		server := setupSettingsServer(tc.store)
		for method, body := range map[string]string{http.MethodGet: "", http.MethodPut: `{"include_media":false}`} {
			if rec := do(t, server, method, "/api/v1/settings/backup", body); rec.Code != tc.want {
				t.Errorf("%s with settings store %s = %d %s, want %d", method, name, rec.Code, rec.Body, tc.want)
			}
		}
	}
}

// TestBackup_Full: only a request that asks for a full backup gets one that
// carries uploads whatever the setting says (ADR-020 §6).
func TestBackup_Full(t *testing.T) {
	var checked, written []bool
	f := newAuthFixtureWith(t, accountsConfig, api.WithBackup(func(_ context.Context, full bool) (int, error) {
		checked = append(checked, full)
		return 0, nil
	}, func(_ context.Context, full bool, _ io.Writer) error {
		written = append(written, full)
		return nil
	}))
	f.createOwner(t)
	cookie := f.signIn(t)
	for _, path := range []string{"/api/v1/backup", "/api/v1/backup/check"} {
		for _, query := range []string{"", "?full=false", "?full=true"} {
			if rec := f.do(t, request{method: http.MethodGet, path: path + query, cookie: cookie}); rec.Code != http.StatusOK {
				t.Errorf("GET %s%s = %d %s", path, query, rec.Code, rec.Body)
			}
		}
	}
	want := []bool{false, false, true}
	if !slices.Equal(checked, want) || !slices.Equal(written, want) {
		t.Errorf("full: checked %v, written %v; want %v", checked, written, want)
	}
}
