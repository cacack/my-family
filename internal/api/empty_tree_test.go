package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/repository"
)

// Emptying the tree (#1869): only the owner may, and only after typing the
// confirmation.

const emptyTreeBody = `{"confirm":"empty tree"}`

func TestEmptyTree_OwnerOnly(t *testing.T) {
	called := false
	f := newAuthFixtureWith(t, accountsConfig, api.WithEmptyTree(func(_ context.Context, before func() error) (int, error) {
		if err := before(); err != nil {
			return 0, err
		}
		called = true
		return 0, nil
	}))
	f.createOwner(t)
	for _, role := range []repository.Role{repository.RoleEditor, repository.RoleViewer} {
		rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/tree/empty", body: emptyTreeBody, cookie: f.addMember(t, role)})
		if !forbidden(rec) {
			t.Errorf("empty the tree as %s: %d %s, want forbidden", role, rec.Code, rec.Body)
		}
	}
	if rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/tree/empty", body: emptyTreeBody}); rec.Code != http.StatusUnauthorized {
		t.Errorf("empty the tree signed out: status = %d, want 401", rec.Code)
	}
	if called {
		t.Error("the tree was emptied for someone who is not the owner")
	}
}

func TestEmptyTree_NeedsTheConfirmation(t *testing.T) {
	called := false
	f := newAuthFixtureWith(t, accountsConfig, api.WithEmptyTree(func(_ context.Context, before func() error) (int, error) {
		if err := before(); err != nil {
			return 0, err
		}
		called = true
		return 0, nil
	}))
	f.createOwner(t)
	cookie := f.signIn(t)
	for _, body := range []string{`{"confirm":""}`, `{"confirm":"empty"}`, `{"confirm":"yes"}`, `{}`} {
		rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/tree/empty", body: body, cookie: cookie})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("empty the tree with %s: %d %s, want 400", body, rec.Code, rec.Body)
		}
	}
	if called {
		t.Error("the tree was emptied without the confirmation")
	}
}

func TestEmptyTree_Unavailable(t *testing.T) {
	f := newAuthFixtureWith(t, accountsConfig)
	f.createOwner(t)
	rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/tree/empty", body: emptyTreeBody, cookie: f.signIn(t)})
	if rec.Code != http.StatusConflict || errorCodeOf(rec) != "empty_tree_unavailable" {
		t.Errorf("empty the tree without an emptier: %d %s, want 409 empty_tree_unavailable", rec.Code, rec.Body)
	}
}

func TestEmptyTree_EmptiesAndRecordsWho(t *testing.T) {
	ctx := context.Background()
	var f *authFixture
	f = newAuthFixtureWith(t, accountsConfig, api.WithEmptyTree(func(_ context.Context, before func() error) (int, error) {
		if err := before(); err != nil {
			return 0, err
		}
		f.read.Reset()
		f.events.Reset()
		return 0, nil
	}))
	f.createOwner(t)
	cookie := f.signIn(t)
	for _, name := range []string{"Ada", "Byron"} {
		rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/persons", body: `{"given_name":"` + name + `","surname":"King"}`, cookie: cookie})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %s", name, rec.Code, rec.Body)
		}
	}

	// The confirmation is case- and space-insensitive, as the owner types it.
	rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/tree/empty", body: `{"confirm":" Empty Tree "}`, cookie: cookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("empty the tree: %d %s", rec.Code, rec.Body)
	}
	var held api.EmptyTreeResult
	if err := json.Unmarshal(rec.Body.Bytes(), &held); err != nil {
		t.Fatal(err)
	}
	if held != (api.EmptyTreeResult{Persons: 2}) {
		t.Errorf("the empty reports %+v, want 2 people", held)
	}
	if _, total, err := f.read.ListPersons(ctx, repository.ListOptions{Limit: 1}); err != nil || total != 0 {
		t.Errorf("people after the empty = %d, %v; want 0", total, err)
	}
	if rec := f.do(t, request{method: http.MethodGet, path: "/api/v1/auth/me", cookie: cookie}); rec.Code != http.StatusOK {
		t.Errorf("the owner's session after the empty: %d %s", rec.Code, rec.Body)
	}

	rec = f.do(t, request{method: http.MethodGet, path: "/api/v1/auth-audit", cookie: cookie})
	if rec.Code != http.StatusOK {
		t.Fatalf("read the auth audit log: %d %s", rec.Code, rec.Body)
	}
	var audit struct {
		Items []api.AuthAuditEntry `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &audit); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range audit.Items {
		if e.Action == api.AuthAuditEntryActionTreeEmptied {
			found = true
			if e.ActorName == nil || *e.ActorName != "Ada Lovelace" || e.Detail != "2 people, 0 families, 0 sources" {
				t.Errorf("tree_emptied entry = %+v, want Ada and the counts", e)
			}
		}
	}
	if !found {
		t.Errorf("the auth audit log has no tree_emptied entry: %s", rec.Body)
	}
}

func TestEmptyTree_Fails(t *testing.T) {
	f := newAuthFixtureWith(t, accountsConfig, api.WithEmptyTree(func(_ context.Context, before func() error) (int, error) {
		if err := before(); err != nil {
			return 0, err
		}
		return 0, errors.New("disk full")
	}))
	f.createOwner(t)
	rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/tree/empty", body: emptyTreeBody, cookie: f.signIn(t)})
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("a failed empty: %d %s, want 500", rec.Code, rec.Body)
	}
}
