package integration_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/auth"
	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/storage"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// Emptying the tree before a fresh import (#1869).
//
// An owner empties a tree that holds people, families, sources, media, a
// research branch and a snapshot. Every genealogy list then reports nothing,
// while the owner's session, the other members, the API tokens and the
// settings are as they were, and the auth audit log names who emptied it. A
// GEDCOM import right after gives the same records as one into a new instance.

const emptyTreePassword = "correct horse battery staple"

// emptyTreeGedcom is the file both instances import: it holds people,
// families, a source and a repository.
var emptyTreeGedcom = filepath.Join("..", "..", "testdata", "gedcom-5.5", "555SAMPLE.GED")

// emptyTreeBackends are the backends the tree is emptied on. Memory opens one
// bundle per call, so the scenario keeps the bundle it opened.
var emptyTreeBackends = []struct {
	name string
	open func(t *testing.T) *storage.Stores
}{
	{"Memory", func(*testing.T) *storage.Stores { return storage.OpenMemory() }},
	{"SQLite", func(t *testing.T) *storage.Stores {
		return openStores(t, &config.Config{SQLitePath: filepath.Join(t.TempDir(), "myfamily.db")}, storage.AccessServe)
	}},
	{"Postgres", func(t *testing.T) *storage.Stores {
		return openStores(t, &config.Config{DatabaseURL: pgtest.NewDatabase(t)}, storage.AccessServe)
	}},
}

// emptyTreeInstance is a running instance: its stores, its accounts and the
// server over them.
type emptyTreeInstance struct {
	st     *storage.Stores
	auth   *auth.Service
	server *api.Server
}

func newEmptyTreeInstance(t *testing.T, st *storage.Stores) *emptyTreeInstance {
	t.Helper()
	t.Cleanup(func() { closeStores(t, st) })
	svc := auth.NewService(st.Accounts, auth.WithSettings(st.Settings))
	cfg := &config.Config{Port: 8080, LogFormat: "text", AuthMode: config.AuthModeAccounts}
	server := api.NewServer(cfg, st.Events, st.ReadModel, st.Snapshots, nil,
		api.WithAuth(svc), api.WithBranchStore(st.Branches), api.WithSettingsStore(st.Settings),
		api.WithTreeSettings(st.Accounts), api.WithEmptyTree(st.EmptyTree), api.WithImportStore(st.Imports))
	return &emptyTreeInstance{st: st, auth: svc, server: server}
}

// call sends a request as the holder of cookie, or of a bearer token.
func (in *emptyTreeInstance) call(t *testing.T, method, path, body string, cookie *http.Cookie, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	in.server.Echo().ServeHTTP(rec, req)
	return rec
}

// importOverAPI imports a one-person GEDCOM file through the API as the
// holder of cookie, so the import leaves its report.
func (in *emptyTreeInstance) importOverAPI(t *testing.T, cookie *http.Cookie) {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", "private.ged")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("0 HEAD\n1 GEDC\n2 VERS 5.5\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Pat /Private/\n0 TRLR\n"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	in.server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import over the API: %d %s", rec.Code, rec.Body)
	}
}

// signIn signs username in and returns the session cookie.
func (in *emptyTreeInstance) signIn(t *testing.T, username string) *http.Cookie {
	t.Helper()
	rec := in.call(t, http.MethodPost, "/api/v1/auth/sign-in",
		`{"username":"`+username+`","password":"`+emptyTreePassword+`"}`, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("sign in %s: %d %s", username, rec.Code, rec.Body)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == "myfamily_session" {
			return c
		}
	}
	t.Fatalf("sign in %s: no session cookie", username)
	return nil
}

// importFile imports the scenario's GEDCOM file through the command handler.
func (in *emptyTreeInstance) importFile(t *testing.T) *command.ImportGedcomResult {
	t.Helper()
	f, err := os.Open(emptyTreeGedcom)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	result, err := in.server.CommandHandler().ImportGedcom(context.Background(),
		command.ImportGedcomInput{Filename: "555SAMPLE.GED", Reader: f})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	return result
}

// treeCounts counts what the tree holds, record kind by record kind.
func treeCounts(t *testing.T, st *storage.Stores) map[string]int {
	t.Helper()
	ctx := context.Background()
	counts := map[string]int{}
	total := func(name string, list func(context.Context, repository.ListOptions) (int, error)) {
		n, err := list(ctx, repository.ListOptions{Limit: 1})
		if err != nil {
			t.Fatalf("count %s: %v", name, err)
		}
		counts[name] = n
	}
	rm := st.ReadModel
	total("persons", func(ctx context.Context, o repository.ListOptions) (int, error) {
		_, n, err := rm.ListPersons(ctx, o)
		return n, err
	})
	total("families", func(ctx context.Context, o repository.ListOptions) (int, error) {
		_, n, err := rm.ListFamilies(ctx, o)
		return n, err
	})
	total("sources", func(ctx context.Context, o repository.ListOptions) (int, error) {
		_, n, err := rm.ListSources(ctx, o)
		return n, err
	})
	total("notes", func(ctx context.Context, o repository.ListOptions) (int, error) {
		_, n, err := rm.ListNotes(ctx, o)
		return n, err
	})
	total("repositories", func(ctx context.Context, o repository.ListOptions) (int, error) {
		_, n, err := rm.ListRepositories(ctx, o)
		return n, err
	})
	total("submitters", func(ctx context.Context, o repository.ListOptions) (int, error) {
		_, n, err := rm.ListSubmitters(ctx, o)
		return n, err
	})
	media, err := rm.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil {
		t.Fatalf("list media: %v", err)
	}
	counts["media"] = len(media)
	log, err := st.Events.ReadAll(ctx, 0, 100000)
	if err != nil {
		t.Fatalf("read the log: %v", err)
	}
	counts["events"] = len(log)
	branches, err := st.Branches.List(ctx)
	if err != nil {
		t.Fatalf("list branches: %v", err)
	}
	counts["branches"] = len(branches)
	snapshots, err := st.Snapshots.List(ctx, domain.MainBranchID)
	if err != nil {
		t.Fatalf("list snapshots: %v", err)
	}
	counts["snapshots"] = len(snapshots)
	return counts
}

func TestEmptyTree_ThenImportMatchesANewInstance(t *testing.T) {
	for _, b := range emptyTreeBackends {
		t.Run(b.name, func(t *testing.T) {
			ctx := context.Background()
			in := newEmptyTreeInstance(t, b.open(t))

			// The accounts and settings the empty must keep.
			owner, err := in.auth.CreateOwner(ctx, auth.CommandLine, "owner", "Owner", emptyTreePassword)
			if err != nil {
				t.Fatalf("create owner: %v", err)
			}
			byOwner := auth.Actor{UserID: owner.ID, ClientIP: "test"}
			invite, err := in.auth.CreateInvite(ctx, byOwner, repository.RoleEditor)
			if err != nil {
				t.Fatalf("invite: %v", err)
			}
			if _, _, _, err := in.auth.AcceptInvite(ctx, invite.Token, "eve", "Eve", emptyTreePassword, "test"); err != nil {
				t.Fatalf("accept invite: %v", err)
			}
			_, session, err := in.auth.SignIn(ctx, "owner", emptyTreePassword, "test")
			if err != nil {
				t.Fatalf("sign in: %v", err)
			}
			token, err := in.auth.CreateAPIToken(ctx, byOwner, session, "nightly import")
			if err != nil {
				t.Fatalf("create API token: %v", err)
			}
			settings := repository.DefaultTreeSettings()
			settings.LivingThresholdYears, settings.ViewersSeeLiving = 95, false
			if err := in.st.Accounts.SaveTreeSettings(ctx, repository.DefaultTreeID, settings); err != nil {
				t.Fatalf("save tree settings: %v", err)
			}

			// A tree with every kind of record, a branch, a snapshot and an
			// uploaded media file.
			in.importFile(t)
			h := in.server.CommandHandler()
			persons, err := repository.ListAll(ctx, 100, in.st.ReadModel.ListPersons)
			if err != nil || len(persons) == 0 {
				t.Fatalf("imported persons = %d, %v", len(persons), err)
			}
			if _, err := h.UploadMedia(ctx, command.UploadMediaInput{EntityType: "person", EntityID: persons[0].ID,
				Title: "Portrait", MediaType: "photo", Filename: "portrait.png", FileData: testPNG(t, 7)}); err != nil {
				t.Fatalf("upload media: %v", err)
			}
			if _, err := h.CreateBranch(ctx, "research", ""); err != nil {
				t.Fatalf("create branch: %v", err)
			}
			if _, err := h.CreateSnapshot(ctx, "before the refresh", ""); err != nil {
				t.Fatalf("create snapshot: %v", err)
			}
			// An import over the API, whose report can quote the file.
			cookie := in.signIn(t, "owner")
			in.importOverAPI(t, cookie)
			if rec := in.call(t, http.MethodGet, "/api/v1/gedcom/imports/latest", "", cookie, ""); rec.Code != http.StatusOK {
				t.Fatalf("GET the latest import before the empty: %d %s", rec.Code, rec.Body)
			}
			before := treeCounts(t, in.st)
			for _, kind := range []string{"persons", "families", "sources", "media", "events", "branches", "snapshots"} {
				if before[kind] == 0 {
					t.Fatalf("the tree holds no %s before the empty: %v", kind, before)
				}
			}

			membersBefore, err := in.auth.Members(ctx)
			if err != nil {
				t.Fatal(err)
			}
			tokensBefore, err := in.auth.APITokens(ctx, owner.ID)
			if err != nil {
				t.Fatal(err)
			}

			rec := in.call(t, http.MethodPost, "/api/v1/tree/empty", `{"confirm":"empty tree"}`, cookie, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("empty the tree: %d %s", rec.Code, rec.Body)
			}
			held := decodeJSON(t, rec)
			if int(held["persons"].(float64)) != before["persons"] || int(held["families"].(float64)) != before["families"] ||
				int(held["sources"].(float64)) != before["sources"] {
				t.Errorf("the empty reports %v, the tree held %v", held, before)
			}

			// Every genealogy list reports a total of 0 (the API's lists, and
			// the store's for what the API lists only per record).
			for _, path := range []string{"/api/v1/persons", "/api/v1/families", "/api/v1/sources"} {
				rec := in.call(t, http.MethodGet, path, "", cookie, "")
				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s after the empty: %d %s", path, rec.Code, rec.Body)
				}
				if total := decodeJSON(t, rec)["total"]; total != float64(0) {
					t.Errorf("GET %s total = %v, want 0", path, total)
				}
			}
			if rec := in.call(t, http.MethodGet, "/api/v1/persons/"+persons[0].ID.String()+"/media", "", cookie, ""); rec.Code != http.StatusNotFound {
				if total := decodeJSON(t, rec)["total"]; total != float64(0) {
					t.Errorf("GET the old person's media: %d, total %v; want 404 or 0", rec.Code, total)
				}
			}
			// The import reports are gone with the tree (#2164).
			if rec := in.call(t, http.MethodGet, "/api/v1/gedcom/imports/latest", "", cookie, ""); rec.Code != http.StatusNotFound {
				t.Errorf("GET the latest import after the empty: %d %s, want 404", rec.Code, rec.Body)
			}
			for kind, n := range treeCounts(t, in.st) {
				if n != 0 {
					t.Errorf("after the empty the tree holds %d %s, want 0", n, kind)
				}
			}

			// The owner's session, the other members, the API tokens and the
			// settings are as they were.
			if rec := in.call(t, http.MethodGet, "/api/v1/auth/me", "", cookie, ""); rec.Code != http.StatusOK {
				t.Errorf("the owner's session after the empty: %d %s", rec.Code, rec.Body)
			}
			if rec := in.call(t, http.MethodGet, "/api/v1/persons", "", nil, token.Token); rec.Code != http.StatusOK {
				t.Errorf("the API token after the empty: %d %s", rec.Code, rec.Body)
			}
			if members, err := in.auth.Members(ctx); err != nil || !reflect.DeepEqual(memberIDs(members), memberIDs(membersBefore)) {
				t.Errorf("members after the empty = %v, %v; want %v", memberIDs(members), err, memberIDs(membersBefore))
			}
			if tokens, err := in.auth.APITokens(ctx, owner.ID); err != nil || len(tokens) != len(tokensBefore) || tokens[0].ID != tokensBefore[0].ID {
				t.Errorf("API tokens after the empty = %v, %v; want %v", tokens, err, tokensBefore)
			}
			if got, err := in.st.Accounts.GetTreeSettings(ctx, repository.DefaultTreeID); err != nil || got != settings {
				t.Errorf("tree settings after the empty = %+v, %v; want %+v", got, err, settings)
			}
			in.signIn(t, "eve")

			// The auth audit log records who emptied the tree.
			audit, _, err := in.auth.AuthAudit(ctx, 10, "")
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(audit, func(e repository.AuthAuditEntry) bool { return e.Action == repository.AuthActionTreeEmptied })
			if i < 0 {
				t.Fatalf("the auth audit log has no tree_emptied entry: %+v", audit)
			}
			if audit[i].ActorID != owner.ID || audit[i].At.IsZero() {
				t.Errorf("tree_emptied entry = %+v, want the owner and a time", audit[i])
			}

			// An import right after gives what an import into a new
			// instance gives.
			got := in.importFile(t)
			fresh := newEmptyTreeInstance(t, b.open(t))
			want := fresh.importFile(t)
			got.ImportID, want.ImportID = uuid.Nil, uuid.Nil
			if !reflect.DeepEqual(got, want) {
				t.Errorf("import into the emptied tree = %+v, into a new instance = %+v", got, want)
			}
			if gotCounts, wantCounts := treeCounts(t, in.st), treeCounts(t, fresh.st); !reflect.DeepEqual(gotCounts, wantCounts) {
				t.Errorf("the emptied tree holds %v after the import, a new instance %v", gotCounts, wantCounts)
			}
		})
	}
}

func memberIDs(members []repository.Member) []uuid.UUID {
	ids := make([]uuid.UUID, len(members))
	for i, m := range members {
		ids[i] = m.User.ID
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return ids
}
