package memory_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// The shared account contracts run against every store in internal/storage;
// this covers the memory store's API token issuance and password reset in
// its own package.
func TestAccountStore_APITokenSessionAndReset(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	store := memory.NewAccountStore()
	grace := &repository.User{ID: uuid.New(), Username: "grace", DisplayName: "Grace", PasswordHash: "h", CreatedAt: now}
	ada := &repository.User{ID: uuid.New(), Username: "ada", DisplayName: "Ada", PasswordHash: "h", CreatedAt: now}
	for _, u := range []*repository.User{grace, ada} {
		if err := store.CreateUser(ctx, u, repository.DefaultTreeID, repository.RoleEditor); err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		if err := store.CreateSession(ctx, &repository.Session{TokenHash: "s-" + u.Username, UserID: u.ID, CreatedAt: now, LastSeenAt: now}); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
	}
	token := func(name string, userID uuid.UUID) *repository.APIToken {
		return &repository.APIToken{ID: uuid.New(), TokenHash: "t-" + name, UserID: userID, Name: name, CreatedAt: now}
	}

	for _, session := range []string{"missing", "s-ada"} {
		if err := store.CreateAPIToken(ctx, token("stray", grace.ID), session, 10); !errors.Is(err, repository.ErrSessionNotFound) {
			t.Errorf("CreateAPIToken through session %q: err = %v, want ErrSessionNotFound", session, err)
		}
	}
	for _, tok := range []*repository.APIToken{token("g1", grace.ID), token("g2", grace.ID)} {
		if err := store.CreateAPIToken(ctx, tok, "s-grace", 2); err != nil {
			t.Fatalf("CreateAPIToken(%s): %v", tok.Name, err)
		}
	}
	if err := store.CreateAPIToken(ctx, token("g3", grace.ID), "s-grace", 2); !errors.Is(err, repository.ErrAPITokenLimit) {
		t.Errorf("CreateAPIToken past the limit: err = %v, want ErrAPITokenLimit", err)
	}
	if err := store.CreateAPIToken(ctx, token("a1", ada.ID), "s-ada", 2); err != nil {
		t.Fatalf("CreateAPIToken(a1): %v", err)
	}

	resets := []*repository.PasswordReset{
		{TokenHash: "r-live", UserID: grace.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{TokenHash: "r-other", UserID: grace.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{TokenHash: "r-orphan", UserID: uuid.New(), CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
	}
	for _, r := range resets {
		if err := store.CreatePasswordReset(ctx, r); err != nil {
			t.Fatalf("CreatePasswordReset: %v", err)
		}
	}
	for _, hash := range []string{"missing", "r-orphan"} {
		if _, _, err := store.UsePasswordReset(ctx, hash, now, "new"); !errors.Is(err, repository.ErrLinkNotFound) {
			t.Errorf("UsePasswordReset(%s): err = %v, want ErrLinkNotFound", hash, err)
		}
	}
	userID, revoked, err := store.UsePasswordReset(ctx, "r-live", now, "new")
	if err != nil || userID != grace.ID {
		t.Fatalf("UsePasswordReset = %v, %v; want grace", userID, err)
	}
	if len(revoked) != 2 {
		t.Errorf("UsePasswordReset revoked %d tokens, want grace's 2", len(revoked))
	}
	for _, r := range revoked {
		if r.UserID != grace.ID {
			t.Errorf("UsePasswordReset revoked %s of another user", r.Name)
		}
	}
	if tokens, _ := store.ListAPITokens(ctx, grace.ID); len(tokens) != 0 {
		t.Errorf("after the reset, grace holds %d tokens", len(tokens))
	}
	if tokens, _ := store.ListAPITokens(ctx, ada.ID); len(tokens) != 1 {
		t.Errorf("the reset touched ada's tokens: she holds %d", len(tokens))
	}
	if _, _, err := store.UsePasswordReset(ctx, "r-other", now, "newer"); !errors.Is(err, repository.ErrLinkNotFound) {
		t.Errorf("a second reset link of the same user: err = %v, want ErrLinkNotFound", err)
	}
	if err := store.CreateAPIToken(ctx, token("late", grace.ID), "s-grace", 10); !errors.Is(err, repository.ErrSessionNotFound) {
		t.Errorf("CreateAPIToken through a session the reset ended: err = %v, want ErrSessionNotFound", err)
	}
}

// A change that expects a password hash is refused, writing nothing, once
// the stored hash is another (#2073).
func TestAccountStore_UpdateUserExpectPasswordHash(t *testing.T) {
	ctx := context.Background()
	store := memory.NewAccountStore()
	grace := &repository.User{ID: uuid.New(), Username: "grace", DisplayName: "Grace", PasswordHash: "h1", CreatedAt: time.Now().UTC()}
	if err := store.CreateUser(ctx, grace, repository.DefaultTreeID, repository.RoleEditor); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	stale, fresh, next := "h0", "h1", "h2"
	if err := store.UpdateUser(ctx, grace.ID, repository.UserChange{PasswordHash: &next, ExpectPasswordHash: &stale}, repository.Revocation{}); !errors.Is(err, repository.ErrPasswordHashChanged) {
		t.Errorf("UpdateUser over a stale hash: err = %v, want ErrPasswordHashChanged", err)
	}
	if u, err := store.GetUser(ctx, grace.ID); err != nil || u.PasswordHash != fresh {
		t.Errorf("after the refused change, grace = %+v, %v; want hash %q kept", u, err, fresh)
	}
	if err := store.UpdateUser(ctx, grace.ID, repository.UserChange{PasswordHash: &next, ExpectPasswordHash: &fresh}, repository.Revocation{}); err != nil {
		t.Fatalf("UpdateUser over the expected hash: %v", err)
	}
	if u, err := store.GetUser(ctx, grace.ID); err != nil || u.PasswordHash != next {
		t.Errorf("after the change, grace = %+v, %v; want hash %q", u, err, next)
	}
}
