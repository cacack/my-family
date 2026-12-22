package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func TestAPIToken_Lifecycle(t *testing.T) {
	m := newManaged(t)
	ctx := context.Background()

	for _, name := range []string{"", "  ", strings.Repeat("é", maxAPITokenNameLen+1)} {
		if _, err := m.svc.CreateAPIToken(ctx, m.by, m.session, name); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("CreateAPIToken(%q): err = %v, want ErrInvalidInput", name, err)
		}
	}
	created, err := m.svc.CreateAPIToken(ctx, m.by, m.session, " backup ")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	if created.Name != "backup" || created.UserID != m.owner.ID || !strings.HasPrefix(created.Token, APITokenPrefix) {
		t.Errorf("created = %+v, want the trimmed name, the owner and a prefixed token", created.APIToken)
	}
	if created.TokenHash != hashToken(created.Token) || strings.Contains(created.TokenHash, created.Token) {
		t.Error("the stored record is not the token's hash")
	}

	user, err := m.svc.AuthenticateAPIToken(ctx, created.Token)
	if err != nil || user.ID != m.owner.ID {
		t.Fatalf("AuthenticateAPIToken = %v, %v; want the owner", user, err)
	}
	tokens, err := m.svc.APITokens(ctx, m.owner.ID)
	if err != nil || len(tokens) != 1 || tokens[0].LastUsedAt == nil || !tokens[0].LastUsedAt.Equal(m.clock.Now()) {
		t.Fatalf("APITokens after use = %+v, %v; want one, last used now", tokens, err)
	}

	// Use within touchInterval writes nothing; use after it does.
	first := *tokens[0].LastUsedAt
	m.clock.advance(touchInterval / 2)
	if _, err := m.svc.AuthenticateAPIToken(ctx, created.Token); err != nil {
		t.Fatal(err)
	}
	if tokens, _ := m.svc.APITokens(ctx, m.owner.ID); !tokens[0].LastUsedAt.Equal(first) {
		t.Errorf("a use within %v moved last used to %v", touchInterval, tokens[0].LastUsedAt)
	}
	m.clock.advance(touchInterval)
	if _, err := m.svc.AuthenticateAPIToken(ctx, created.Token); err != nil {
		t.Fatal(err)
	}
	if tokens, _ := m.svc.APITokens(ctx, m.owner.ID); !tokens[0].LastUsedAt.Equal(m.clock.Now()) {
		t.Errorf("last used = %v, want %v", tokens[0].LastUsedAt, m.clock.Now())
	}

	for name, token := range map[string]string{
		"unknown": APITokenPrefix + "nope", "unprefixed": strings.TrimPrefix(created.Token, APITokenPrefix), "empty": "",
	} {
		if _, err := m.svc.AuthenticateAPIToken(ctx, token); !errors.Is(err, ErrNoAPIToken) {
			t.Errorf("AuthenticateAPIToken(%s): err = %v, want ErrNoAPIToken", name, err)
		}
	}

	other := Actor{UserID: uuid.New()}
	if err := m.svc.RevokeAPIToken(ctx, other, other.UserID, created.ID); !errors.Is(err, ErrAPITokenNotFound) {
		t.Errorf("RevokeAPIToken by another user: err = %v, want ErrAPITokenNotFound", err)
	}
	if err := m.svc.RevokeAPIToken(ctx, m.by, m.owner.ID, created.ID); err != nil {
		t.Fatalf("RevokeAPIToken: %v", err)
	}
	if _, err := m.svc.AuthenticateAPIToken(ctx, created.Token); !errors.Is(err, ErrNoAPIToken) {
		t.Errorf("AuthenticateAPIToken after revoke: err = %v, want ErrNoAPIToken", err)
	}
	actions := m.actions(t)
	if !slices.Contains(actions, repository.AuthActionAPITokenCreated) || !slices.Contains(actions, repository.AuthActionAPITokenRevoked) {
		t.Errorf("audit actions = %v, want token created and revoked", actions)
	}
}

func TestAPIToken_LimitPerUser(t *testing.T) {
	m := newManaged(t)
	ctx := context.Background()
	for i := range MaxAPITokensPerUser {
		if _, err := m.svc.CreateAPIToken(ctx, m.by, m.session, fmt.Sprintf("script %d", i)); err != nil {
			t.Fatalf("CreateAPIToken %d: %v", i, err)
		}
	}
	if _, err := m.svc.CreateAPIToken(ctx, m.by, m.session, "one too many"); !errors.Is(err, ErrAPITokenLimit) {
		t.Fatalf("CreateAPIToken past the limit: err = %v, want ErrAPITokenLimit", err)
	}
	if tokens, err := m.svc.APITokens(ctx, m.owner.ID); err != nil || len(tokens) != MaxAPITokensPerUser {
		t.Errorf("after the refusal, APITokens = %d tokens, %v; want %d", len(tokens), err, MaxAPITokensPerUser)
	}
}

// Creates at once cannot pass the limit together.
func TestAPIToken_LimitHoldsUnderConcurrentCreates(t *testing.T) {
	m := newManaged(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := range MaxAPITokensPerUser * 2 {
		wg.Go(func() {
			_, _ = m.svc.CreateAPIToken(ctx, m.by, m.session, fmt.Sprintf("script %d", i))
		})
	}
	wg.Wait()
	if tokens, _ := m.svc.APITokens(ctx, m.owner.ID); len(tokens) != MaxAPITokensPerUser {
		t.Errorf("after concurrent creates, %d tokens; want %d", len(tokens), MaxAPITokensPerUser)
	}
}

// A token is issued only through a session its user still holds: once a
// password reset ends the session, a create through it is refused and
// stores nothing, so the reset leaves no token behind.
func TestAPIToken_RefusedOnceTheSessionEnds(t *testing.T) {
	m := newManaged(t)
	ctx := context.Background()
	grace, session := m.invite(t, "grace", repository.RoleEditor)
	if _, err := m.svc.CreateAPIToken(ctx, Actor{UserID: grace.ID}, m.session, "borrowed"); !errors.Is(err, ErrNoSession) {
		t.Errorf("create through another user's session: err = %v, want ErrNoSession", err)
	}
	link, err := m.svc.IssuePasswordReset(ctx, m.by, grace.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.svc.ResetPassword(ctx, link.Token, "a brand new password", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.svc.CreateAPIToken(ctx, Actor{UserID: grace.ID}, session, "late"); !errors.Is(err, ErrNoSession) {
		t.Errorf("create through a session the reset ended: err = %v, want ErrNoSession", err)
	}
	if tokens, err := m.svc.APITokens(ctx, grace.ID); err != nil || len(tokens) != 0 {
		t.Errorf("APITokens = %+v, %v; want none", tokens, err)
	}
	if slices.Contains(m.actions(t), repository.AuthActionAPITokenCreated) {
		t.Error("audit records a token that was not created")
	}
}

// failingTokenInsert is a store whose API token inserts fail.
type failingTokenInsert struct {
	repository.AccountStore
}

func (failingTokenInsert) CreateAPIToken(context.Context, *repository.APIToken, string, int) error {
	return errDiskFull
}

func TestAPIToken_InsertFailure(t *testing.T) {
	svc := NewService(failingTokenInsert{memory.NewAccountStore()})
	if _, err := svc.CreateAPIToken(context.Background(), Actor{UserID: uuid.New()}, "", "x"); !errors.Is(err, errDiskFull) {
		t.Errorf("CreateAPIToken: err = %v, want the store's error", err)
	}
}

// An owner lists and revokes another user's tokens; the audit entry names
// the owner as actor and the token's user as subject.
func TestAPIToken_OwnerManagesAnotherUsersTokens(t *testing.T) {
	m := newManaged(t)
	ctx := context.Background()
	grace, session := m.invite(t, "grace", repository.RoleEditor)
	created, err := m.svc.CreateAPIToken(ctx, Actor{UserID: grace.ID}, session, "script")
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := m.svc.MemberAPITokens(ctx, grace.ID)
	if err != nil || len(tokens) != 1 || tokens[0].ID != created.ID {
		t.Fatalf("MemberAPITokens = %+v, %v; want grace's token", tokens, err)
	}
	if _, err := m.svc.MemberAPITokens(ctx, uuid.New()); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("MemberAPITokens of an unknown user: err = %v, want ErrUserNotFound", err)
	}
	if err := m.svc.RevokeAPIToken(ctx, m.by, m.owner.ID, created.ID); !errors.Is(err, ErrAPITokenNotFound) {
		t.Errorf("revoke under the wrong user: err = %v, want ErrAPITokenNotFound", err)
	}
	if err := m.svc.RevokeAPIToken(ctx, m.by, grace.ID, created.ID); err != nil {
		t.Fatalf("RevokeAPIToken: %v", err)
	}
	if _, err := m.svc.AuthenticateAPIToken(ctx, created.Token); !errors.Is(err, ErrNoAPIToken) {
		t.Errorf("AuthenticateAPIToken after the owner's revoke: err = %v, want ErrNoAPIToken", err)
	}
	entries, _, err := m.svc.AuthAudit(ctx, 1, "")
	if err != nil || len(entries) != 1 {
		t.Fatalf("AuthAudit = %+v, %v", entries, err)
	}
	if e := entries[0]; e.Action != repository.AuthActionAPITokenRevoked || e.ActorID != m.owner.ID || e.SubjectID != grace.ID || e.Detail != "script" {
		t.Errorf("audit entry = %+v, want api_token_revoked by the owner of grace's token", e)
	}
}

func TestAPIToken_RefusedForADisabledOrMissingUser(t *testing.T) {
	m := newManaged(t)
	ctx := context.Background()
	grace, session := m.invite(t, "grace", repository.RoleEditor)
	created, err := m.svc.CreateAPIToken(ctx, Actor{UserID: grace.ID}, session, "script")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.svc.SetDisabled(ctx, m.by, grace.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.svc.AuthenticateAPIToken(ctx, created.Token); !errors.Is(err, ErrNoAPIToken) {
		t.Errorf("token of a disabled user: err = %v, want ErrNoAPIToken", err)
	}

	// A token whose user row is gone authenticates no one.
	store := memory.NewAccountStore()
	svc := NewService(store)
	orphan := uuid.New()
	if err := store.CreateSession(ctx, &repository.Session{TokenHash: "session", UserID: orphan}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateAPIToken(ctx, &repository.APIToken{
		ID: uuid.New(), TokenHash: hashToken(APITokenPrefix + "orphan"), UserID: orphan, Name: "orphan", CreatedAt: time.Now(),
	}, "session", MaxAPITokensPerUser); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AuthenticateAPIToken(ctx, APITokenPrefix+"orphan"); !errors.Is(err, ErrNoAPIToken) {
		t.Errorf("token of a missing user: err = %v, want ErrNoAPIToken", err)
	}
}

// failingTokens is a store whose API token reads and writes fail.
type failingTokens struct {
	repository.AccountStore
}

var errDiskFull = errors.New("disk full")

func (failingTokens) CreateAPIToken(context.Context, *repository.APIToken, string, int) error {
	return errDiskFull
}
func (failingTokens) GetAPIToken(context.Context, string) (*repository.APIToken, error) {
	return nil, errDiskFull
}
func (failingTokens) DeleteAPIToken(context.Context, uuid.UUID, uuid.UUID) (*repository.APIToken, error) {
	return nil, errDiskFull
}

func (failingTokens) ListAPITokens(context.Context, uuid.UUID) ([]repository.APIToken, error) {
	return nil, errDiskFull
}

func TestAPIToken_StoreFailures(t *testing.T) {
	svc := NewService(failingTokens{memory.NewAccountStore()})
	ctx := context.Background()
	if _, err := svc.CreateAPIToken(ctx, Actor{UserID: uuid.New()}, "", "x"); !errors.Is(err, errDiskFull) {
		t.Errorf("CreateAPIToken: err = %v, want the store's error", err)
	}
	if _, err := svc.AuthenticateAPIToken(ctx, APITokenPrefix+"x"); !errors.Is(err, errDiskFull) || errors.Is(err, ErrNoAPIToken) {
		t.Errorf("AuthenticateAPIToken: err = %v, want the store's error", err)
	}
	if err := svc.RevokeAPIToken(ctx, Actor{UserID: uuid.New()}, uuid.New(), uuid.New()); !errors.Is(err, errDiskFull) || errors.Is(err, ErrAPITokenNotFound) {
		t.Errorf("RevokeAPIToken: err = %v, want the store's error", err)
	}
}

// TestPauseTouchesWhile: while touches are paused, a session's and an API
// token's use records nothing, and the first use once they resume does
// (ADR-018 §3).
func TestPauseTouchesWhile(t *testing.T) {
	m := newManaged(t)
	ctx := context.Background()
	created, err := m.svc.CreateAPIToken(ctx, m.by, m.session, "backup")
	if err != nil {
		t.Fatal(err)
	}
	paused := true
	m.svc.PauseTouchesWhile(func() bool { return paused })
	start := m.clock.Now()
	m.clock.advance(2 * touchInterval)

	lastSeen := func() time.Time {
		t.Helper()
		session, err := m.svc.store.GetSession(ctx, hashToken(m.session))
		if err != nil {
			t.Fatal(err)
		}
		return session.LastSeenAt
	}
	lastUsed := func() *time.Time {
		t.Helper()
		tokens, err := m.svc.APITokens(ctx, m.owner.ID)
		if err != nil {
			t.Fatal(err)
		}
		return tokens[0].LastUsedAt
	}
	use := func() {
		t.Helper()
		if _, err := m.svc.Authenticate(ctx, m.session); err != nil {
			t.Fatal(err)
		}
		if _, err := m.svc.AuthenticateAPIToken(ctx, created.Token); err != nil {
			t.Fatal(err)
		}
	}

	use()
	if got := lastSeen(); !got.Equal(start) {
		t.Errorf("paused: session last seen %v, want %v", got, start)
	}
	if got := lastUsed(); got != nil {
		t.Errorf("paused: token last used %v, want never", got)
	}

	paused = false
	use()
	if got := lastSeen(); !got.Equal(m.clock.Now()) {
		t.Errorf("resumed: session last seen %v, want %v", got, m.clock.Now())
	}
	if got := lastUsed(); got == nil || !got.Equal(m.clock.Now()) {
		t.Errorf("resumed: token last used %v, want %v", got, m.clock.Now())
	}
}
