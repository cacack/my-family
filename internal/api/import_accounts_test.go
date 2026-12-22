package api_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/auth"
	"github.com/cacack/my-family/internal/geocode"
	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/storage"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// duringImportLimit is how long a request may take while an import stores
// its records: far below SQLite's 5 s busy timeout (ADR-018 §3, #2196).
const duringImportLimit = time.Second

// importFixture is an accounts-mode server over stores, opened as `serve`
// opens them, with a geocoder at stub, whose imports pause in a
// pausingTransactor.
func importFixture(t *testing.T, stores *storage.Stores, stub *geocodeStub) (*authFixture, *pausingTransactor) {
	t.Helper()
	t.Cleanup(func() { stores.Close() })
	svc := auth.NewService(stores.Accounts, auth.WithSettings(stores.Settings))
	pausing := newPausingTransactor(stores.Transactor)
	lookup := geocode.NewLookup(geocode.NewNominatim(stub.URL, "ada@example.com", "test", stub.Client()),
		geocode.WithInterval(time.Millisecond), geocode.WithStore(stores.GeocodeCache))
	server := api.NewServer(accountsConfig, stores.Events, stores.ReadModel, stores.Snapshots, nil,
		api.WithAuth(svc), api.WithTreeSettings(stores.Accounts), api.WithSettingsStore(stores.Settings),
		api.WithBranchStore(stores.Branches), api.WithImportStore(memory.NewImportStore()),
		api.WithTreeTransactor(pausing), api.WithGeocoder(lookup))
	return &authFixture{server: server, auth: svc}, pausing
}

// bostonStub is a geocoder that finds Boston.
func bostonStub(t *testing.T) *geocodeStub {
	t.Helper()
	return newGeocodeStub(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[{"display_name":"Boston, Massachusetts, United States","lat":"42.36","lon":"-71.06"}]`)
	})
}

// awaitPaused waits until the import has stored two records and paused.
func awaitPaused(t *testing.T, pausing *pausingTransactor) {
	t.Helper()
	select {
	case <-pausing.reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the import never stored its records")
	}
}

// awaitCompleted releases the paused import and waits until job reports it
// completed and the import has released the write gate.
func (f *authFixture) awaitCompleted(t *testing.T, pausing *pausingTransactor, cookie *http.Cookie, job string) {
	t.Helper()
	close(pausing.release)
	deadline := time.Now().Add(30 * time.Second)
	for {
		report := decodeReport(t, f.do(t, request{method: http.MethodGet, path: job, cookie: cookie}), http.StatusOK)
		if report.State == "completed" {
			break
		}
		if report.State != "running" || time.Now().After(deadline) {
			t.Fatalf("import %s: %+v", report.State, report.Error)
		}
		time.Sleep(5 * time.Millisecond)
	}
	awaitFinalized(t, f.server)
}

// startImportAs posts file as name to POST /gedcom/imports as the user
// signed in with cookie, and returns the job's URL.
func (f *authFixture) startImportAs(t *testing.T, cookie *http.Cookie, name, file string) string {
	t.Helper()
	body, contentType := importBody(t, name, file)
	rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/gedcom/imports", body: body.String(),
		cookie: cookie, header: map[string]string{"Content-Type": contentType}})
	return "/api/v1/gedcom/imports/" + decodeReport(t, rec, http.StatusAccepted).ID
}

// timed runs r and returns its answer and how long it took.
func (f *authFixture) timed(t *testing.T, r request) (*httptest.ResponseRecorder, time.Duration) {
	t.Helper()
	start := time.Now()
	rec := f.do(t, r)
	return rec, time.Since(start)
}

// TestImport_SQLiteAccountWritesAnswerAtOnce: on SQLite, while an import
// holds the database's write lock, each account write the gate lets through
// answers within a second, never with a 500: it succeeds, or is refused with
// 409 import_running naming the import. A failed sign-in's audit entry is
// written once the import commits, a sign-out ends its session at once, a
// geocode answers, the progress endpoint is not held up, and the import
// still commits whole (#2196).
func TestImport_SQLiteAccountWritesAnswerAtOnce(t *testing.T) {
	stores, err := storage.OpenSQLite(filepath.Join(t.TempDir(), "accounts.db"), storage.AccessServe)
	if err != nil {
		t.Fatal(err)
	}
	f, pausing := importFixture(t, stores, bostonStub(t))
	f.createOwner(t)
	owner := f.signIn(t)
	grace := f.inviteAs(t, owner, "editor", "grace")
	f.inviteAs(t, owner, "viewer", "hal")
	users := f.users(t, owner)
	graceID, halID := users["grace"].Id.String(), users["hal"].Id.String()
	ownerToken := f.createToken(t, owner, "owner's")
	graceToken := f.createToken(t, grace, "grace's")
	link := func(path string) api.AccountLink {
		t.Helper()
		rec := f.do(t, request{method: http.MethodPost, path: path, body: `{"role":"viewer"}`, cookie: owner})
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST %s = %d: %s", path, rec.Code, rec.Body)
		}
		return decode[api.AccountLink](t, rec)
	}
	toAccept, toRevoke := link("/api/v1/invites"), link("/api/v1/invites")
	graceReset, halReset := link("/api/v1/users/"+graceID+"/password-reset"), link("/api/v1/users/"+halID+"/password-reset")

	job := f.startImportAs(t, owner, "three.ged", threePersons)
	awaitPaused(t, pausing)

	const refused = http.StatusConflict
	for _, tc := range []struct {
		name string
		req  request
		want int
	}{
		{"sign in with a wrong password", request{method: http.MethodPost, path: "/api/v1/auth/sign-in",
			body: `{"username":"ada","password":"wrong password"}`}, http.StatusUnauthorized},
		{"sign in", request{method: http.MethodPost, path: "/api/v1/auth/sign-in",
			body: `{"username":"ada","password":"` + ownerPassword + `"}`}, refused},
		{"set up", request{method: http.MethodPost, path: "/api/v1/auth/setup",
			body: `{"token":"x","username":"eve","display_name":"Eve","password":"` + ownerPassword + `"}`}, http.StatusConflict},
		{"change the display name", request{method: http.MethodPatch, path: "/api/v1/auth/me", cookie: owner,
			body: `{"display_name":"Ada King"}`}, refused},
		{"change the password", request{method: http.MethodPatch, path: "/api/v1/auth/me", cookie: owner,
			body: `{"current_password":"` + ownerPassword + `","new_password":"a brand new password"}`}, refused},
		{"create an API token", request{method: http.MethodPost, path: "/api/v1/auth/me/tokens", cookie: owner,
			body: `{"name":"during"}`}, refused},
		{"revoke an API token", request{method: http.MethodDelete, path: "/api/v1/auth/me/tokens/" + ownerToken.Id.String(), cookie: owner}, refused},
		{"accept an invite", request{method: http.MethodPost, path: "/api/v1/auth/invites/accept",
			body: `{"token":"` + toAccept.Token + `","username":"ivy","display_name":"Ivy","password":"` + ownerPassword + `"}`}, refused},
		{"reset a password", request{method: http.MethodPost, path: "/api/v1/auth/password-reset",
			body: `{"token":"` + graceReset.Token + `","password":"a brand new password"}`}, refused},
		{"disable a user", request{method: http.MethodPatch, path: "/api/v1/users/" + graceID, cookie: owner,
			body: `{"disabled":true}`}, refused},
		{"change a user's role", request{method: http.MethodPatch, path: "/api/v1/users/" + graceID, cookie: owner,
			body: `{"role":"viewer"}`}, refused},
		{"issue a password reset", request{method: http.MethodPost, path: "/api/v1/users/" + graceID + "/password-reset", cookie: owner}, refused},
		{"revoke a user's API token", request{method: http.MethodDelete, path: "/api/v1/users/" + graceID + "/tokens/" + graceToken.Id.String(), cookie: owner}, refused},
		{"create an invite", request{method: http.MethodPost, path: "/api/v1/invites", cookie: owner, body: `{"role":"viewer"}`}, refused},
		{"revoke an invite", request{method: http.MethodDelete, path: "/api/v1/invites/" + toRevoke.Id, cookie: owner}, refused},
		{"revoke a password reset", request{method: http.MethodDelete, path: "/api/v1/password-resets/" + halReset.Id, cookie: owner}, refused},
		{"sign out", request{method: http.MethodPost, path: "/api/v1/auth/sign-out", cookie: grace}, http.StatusNoContent},
		{"look up a place", request{method: http.MethodGet, path: geocodePath("Boston"), cookie: owner}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, took := f.timed(t, tc.req)
			if took > duringImportLimit {
				t.Errorf("took %v, want at most %v", took, duringImportLimit)
			}
			if rec.Code != tc.want {
				t.Fatalf("= %d %s, want %d", rec.Code, rec.Body, tc.want)
			}
			if tc.want == refused && tc.name != "set up" {
				if code := errorCode(t, rec); code != "import_running" || !strings.Contains(rec.Body.String(), "three.ged") {
					t.Errorf("= %s %s, want import_running naming three.ged", code, rec.Body)
				}
			}
		})
	}
	if rec := f.do(t, request{method: http.MethodGet, path: "/api/v1/auth/me", cookie: grace}); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /auth/me with the signed-out session during the import = %d, want 401", rec.Code)
	}

	// The progress endpoint answers at once while an account write runs.
	signedIn := make(chan time.Duration)
	go func() {
		start := time.Now()
		f.do(t, request{method: http.MethodPost, path: "/api/v1/auth/sign-in", body: `{"username":"ada","password":"` + ownerPassword + `"}`})
		signedIn <- time.Since(start)
	}()
	if rec, took := f.timed(t, request{method: http.MethodGet, path: job, cookie: owner}); rec.Code != http.StatusOK || took > duringImportLimit {
		t.Errorf("GET the import's progress during a sign-in = %d in %v, want 200 within %v", rec.Code, took, duringImportLimit)
	}
	if took := <-signedIn; took > duringImportLimit {
		t.Errorf("sign-in alongside the progress request took %v, want at most %v", took, duringImportLimit)
	}

	f.awaitCompleted(t, pausing, owner, job)

	if got := decode[api.PersonList](t, f.do(t, request{method: http.MethodGet, path: "/api/v1/persons", cookie: owner})).Total; got != 3 {
		t.Errorf("persons after the import = %d, want its 3", got)
	}
	failed := 0
	for _, e := range decode[api.AuthAuditList](t, f.do(t, request{method: http.MethodGet, path: "/api/v1/auth-audit", cookie: owner})).Items {
		if e.Action == api.AuthAuditEntryActionSignInFailed && e.Username == "ada" {
			failed++
		}
	}
	if failed != 1 {
		t.Errorf("failed sign-ins of ada in the audit log after the import = %d, want the 1 made during it", failed)
	}
	if rec := f.do(t, request{method: http.MethodGet, path: "/api/v1/auth/me", cookie: grace}); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /auth/me with the session signed out during the import = %d, want 401", rec.Code)
	}
	f.signIn(t)
}

// TestImport_PostgresAccountWritesRun: on PostgreSQL account writes do not
// wait for an import's transaction, so they are not refused while it stores
// its records (ADR-018 §3, #2196).
func TestImport_PostgresAccountWritesRun(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	stores, err := storage.OpenPostgres(pgtest.NewDatabase(t), storage.AccessServe)
	if err != nil {
		t.Fatal(err)
	}
	f, pausing := importFixture(t, stores, bostonStub(t))
	f.createOwner(t)
	owner := f.signIn(t)
	job := f.startImportAs(t, owner, "three.ged", threePersons)
	awaitPaused(t, pausing)

	for _, tc := range []struct {
		name string
		req  request
		want int
	}{
		{"sign in with a wrong password", request{method: http.MethodPost, path: "/api/v1/auth/sign-in",
			body: `{"username":"ada","password":"wrong password"}`}, http.StatusUnauthorized},
		{"sign in", request{method: http.MethodPost, path: "/api/v1/auth/sign-in",
			body: `{"username":"ada","password":"` + ownerPassword + `"}`}, http.StatusOK},
		{"create an API token", request{method: http.MethodPost, path: "/api/v1/auth/me/tokens", cookie: owner,
			body: `{"name":"during"}`}, http.StatusCreated},
		{"create an invite", request{method: http.MethodPost, path: "/api/v1/invites", cookie: owner, body: `{"role":"viewer"}`}, http.StatusCreated},
		{"look up a place", request{method: http.MethodGet, path: geocodePath("Boston"), cookie: owner}, http.StatusOK},
		{"sign out", request{method: http.MethodPost, path: "/api/v1/auth/sign-out", cookie: owner}, http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, took := f.timed(t, tc.req)
			if rec.Code != tc.want || took > duringImportLimit {
				t.Errorf("= %d in %v %s, want %d within %v", rec.Code, took, rec.Body, tc.want, duringImportLimit)
			}
		})
	}
	f.awaitCompleted(t, pausing, f.signIn(t), job)
}
