package storage

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// accountBackends opens a fresh set of stores on each backend, so one account
// contract proves memory, SQLite and PostgreSQL alike (DB-001).
func accountBackends() map[Backend]func(t *testing.T) *Stores {
	return map[Backend]func(t *testing.T) *Stores{
		BackendMemory: func(*testing.T) *Stores { return OpenMemory() },
		BackendSQLite: func(t *testing.T) *Stores {
			stores, err := OpenSQLite(filepath.Join(t.TempDir(), "myfamily.db"), AccessServe)
			if err != nil {
				t.Fatalf("OpenSQLite: %v", err)
			}
			return stores
		},
		BackendPostgres: func(t *testing.T) *Stores {
			stores, err := OpenPostgres(pgtest.NewDatabase(t), AccessServe)
			if err != nil {
				t.Fatalf("OpenPostgres: %v", err)
			}
			return stores
		},
	}
}

func TestAccountStore_Contract(t *testing.T) {
	for backend, open := range accountBackends() {
		t.Run(string(backend), func(t *testing.T) {
			stores := open(t)
			t.Cleanup(func() { _ = stores.Close() })
			runAccountStoreContract(t, stores.Accounts)
		})
	}
}

// refuseDeletesSQL makes every delete of a session or an invite fail, per SQL
// backend, as a locked or failing database would.
var refuseDeletesSQL = map[Backend][]string{
	BackendSQLite: {
		`CREATE TRIGGER refuse_session_delete BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT, 'cleanup refused'); END`,
		`CREATE TRIGGER refuse_invite_delete BEFORE DELETE ON invites BEGIN SELECT RAISE(ABORT, 'cleanup refused'); END`,
	},
	BackendPostgres: {
		`CREATE FUNCTION refuse_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'cleanup refused'; END $$`,
		`CREATE TRIGGER refuse_session_delete BEFORE DELETE ON sessions FOR EACH STATEMENT EXECUTE FUNCTION refuse_delete()`,
		`CREATE TRIGGER refuse_invite_delete BEFORE DELETE ON invites FOR EACH STATEMENT EXECUTE FUNCTION refuse_delete()`,
	},
}

// A write whose revocation fails changes nothing (#1669): disabling a user,
// demoting an owner and changing a password each end the sessions and revoke
// the links with the change, or leave all of it as it was. Only the SQL
// backends can fail mid-write; memory applies both under one lock.
func TestAccountStore_FailedRevocationChangesNothing(t *testing.T) {
	ctx := context.Background()
	now := at(time.Now())
	for backend, open := range accountBackends() {
		if backend == BackendMemory {
			continue
		}
		t.Run(string(backend), func(t *testing.T) {
			stores := open(t)
			t.Cleanup(func() { _ = stores.Close() })
			store := stores.Accounts
			var grace *repository.User
			for _, name := range []string{"ada", "grace"} {
				u := &repository.User{ID: uuid.New(), Username: name, DisplayName: name, PasswordHash: "h", CreatedAt: now}
				if err := store.CreateUser(ctx, u, repository.DefaultTreeID, repository.RoleOwner); err != nil {
					t.Fatalf("CreateUser(%s): %v", name, err)
				}
				grace = u
			}
			for _, hash := range []string{"g1", "g2"} {
				if err := store.CreateSession(ctx, &repository.Session{TokenHash: hash, UserID: grace.ID, CreatedAt: now, LastSeenAt: now}); err != nil {
					t.Fatalf("CreateSession: %v", err)
				}
			}
			if err := store.CreateInvite(ctx, &repository.Invite{TokenHash: "inv", TreeID: repository.DefaultTreeID,
				Role: repository.RoleViewer, CreatedBy: grace.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
				t.Fatalf("CreateInvite: %v", err)
			}
			for _, stmt := range refuseDeletesSQL[backend] {
				if _, err := stores.db.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("install failing cleanup: %v", err)
				}
			}

			disabled, newHash := true, "h2"
			for _, step := range []struct {
				what string
				err  error
			}{
				{"disabling", store.UpdateUser(ctx, grace.ID, repository.UserChange{Disabled: &disabled},
					repository.Revocation{EndSessions: true, RevokeLinks: true})},
				{"demoting", store.SetMemberRole(ctx, repository.DefaultTreeID, grace.ID, repository.RoleEditor,
					repository.Revocation{RevokeLinks: true})},
				{"changing the password", store.UpdateUser(ctx, grace.ID, repository.UserChange{PasswordHash: &newHash},
					repository.Revocation{EndSessions: true, KeepSession: "g1"})},
			} {
				if step.err == nil || !strings.Contains(step.err.Error(), "cleanup refused") {
					t.Errorf("%s with failing cleanup: err = %v, want the cleanup refused", step.what, step.err)
				}
			}

			if u, err := store.GetUser(ctx, grace.ID); err != nil || u.Disabled || u.PasswordHash != "h" {
				t.Errorf("after failed writes, user = %+v, %v; want unchanged", u, err)
			}
			if role, err := store.MemberRole(ctx, repository.DefaultTreeID, grace.ID); err != nil || role != repository.RoleOwner {
				t.Errorf("after a failed demotion, role = %q, %v; want owner", role, err)
			}
			for _, hash := range []string{"g1", "g2"} {
				if _, err := store.GetSession(ctx, hash); err != nil {
					t.Errorf("after failed writes, session %s: %v", hash, err)
				}
			}
			if invites, err := store.ListInvites(ctx, repository.DefaultTreeID, now); err != nil || len(invites) != 1 {
				t.Errorf("after failed writes, invites = %v, %v; want grace's", invites, err)
			}
		})
	}
}

// refuseTokenDeletesSQL makes every delete of an API token fail, per SQL
// backend.
var refuseTokenDeletesSQL = map[Backend][]string{
	BackendSQLite: {
		`CREATE TRIGGER refuse_token_delete BEFORE DELETE ON api_tokens BEGIN SELECT RAISE(ABORT, 'cleanup refused'); END`,
	},
	BackendPostgres: {
		`CREATE FUNCTION refuse_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'cleanup refused'; END $$`,
		`CREATE TRIGGER refuse_token_delete BEFORE DELETE ON api_tokens FOR EACH STATEMENT EXECUTE FUNCTION refuse_delete()`,
	},
}

// A password reset whose API token removal fails changes nothing (#2072): the
// password, the sessions, the tokens and the reset itself stay as they were,
// so the reset can be used again once the removal works.
func TestAccountStore_FailedResetTokenRevocationChangesNothing(t *testing.T) {
	ctx := context.Background()
	now := at(time.Now())
	for backend, open := range accountBackends() {
		if backend == BackendMemory {
			continue
		}
		t.Run(string(backend), func(t *testing.T) {
			stores := open(t)
			t.Cleanup(func() { _ = stores.Close() })
			store := stores.Accounts
			grace := &repository.User{ID: uuid.New(), Username: "grace", DisplayName: "grace", PasswordHash: "h", CreatedAt: now}
			if err := store.CreateUser(ctx, grace, repository.DefaultTreeID, repository.RoleOwner); err != nil {
				t.Fatalf("CreateUser: %v", err)
			}
			if err := store.CreateSession(ctx, &repository.Session{TokenHash: "g1", UserID: grace.ID, CreatedAt: now, LastSeenAt: now}); err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
			if err := store.CreateAPIToken(ctx, &repository.APIToken{ID: uuid.New(), TokenHash: "tok", UserID: grace.ID, Name: "script", CreatedAt: now}, "g1", 10); err != nil {
				t.Fatalf("CreateAPIToken: %v", err)
			}
			if err := store.CreatePasswordReset(ctx, &repository.PasswordReset{TokenHash: "r1", UserID: grace.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
				t.Fatalf("CreatePasswordReset: %v", err)
			}
			for _, stmt := range refuseTokenDeletesSQL[backend] {
				if _, err := stores.db.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("install failing cleanup: %v", err)
				}
			}

			if _, _, err := store.UsePasswordReset(ctx, "r1", now, "h2"); err == nil || !strings.Contains(err.Error(), "cleanup refused") {
				t.Errorf("a reset with failing token cleanup: err = %v, want the cleanup refused", err)
			}
			if u, err := store.GetUser(ctx, grace.ID); err != nil || u.PasswordHash != "h" {
				t.Errorf("after a failed reset, user = %+v, %v; want the old password", u, err)
			}
			if _, err := store.GetSession(ctx, "g1"); err != nil {
				t.Errorf("after a failed reset, session: %v", err)
			}
			if _, err := store.GetAPIToken(ctx, "tok"); err != nil {
				t.Errorf("after a failed reset, API token: %v", err)
			}
			if resets, err := store.ListPasswordResets(ctx, now); err != nil || len(resets) != 1 {
				t.Errorf("after a failed reset, resets = %v, %v; want it still pending", resets, err)
			}
		})
	}
}

func TestAccountStore_ManagementContract(t *testing.T) {
	for backend, open := range accountBackends() {
		t.Run(string(backend), func(t *testing.T) {
			stores := open(t)
			t.Cleanup(func() { _ = stores.Close() })
			runAccountManagementContract(t, stores.Accounts)
		})
	}
}

func TestTreeSettingsStore_Contract(t *testing.T) {
	for backend, open := range accountBackends() {
		t.Run(string(backend), func(t *testing.T) {
			stores := open(t)
			t.Cleanup(func() { _ = stores.Close() })
			ctx := context.Background()
			store := stores.Accounts

			got, err := store.GetTreeSettings(ctx, repository.DefaultTreeID)
			if err != nil || got != repository.DefaultTreeSettings() {
				t.Fatalf("GetTreeSettings before any save = %+v, %v; want the defaults", got, err)
			}
			for _, want := range []repository.TreeSettings{
				{LivingThresholdYears: 100, ViewersSeeLiving: false, AnonymousAccess: repository.AnonymousAccessViewer},
				{LivingThresholdYears: 120, ViewersSeeLiving: true, AnonymousAccess: repository.AnonymousAccessNone},
			} {
				if err := store.SaveTreeSettings(ctx, repository.DefaultTreeID, want); err != nil {
					t.Fatalf("SaveTreeSettings(%+v): %v", want, err)
				}
				if got, err := store.GetTreeSettings(ctx, repository.DefaultTreeID); err != nil || got != want {
					t.Errorf("GetTreeSettings = %+v, %v; want %+v", got, err, want)
				}
			}
			if got, err := store.GetTreeSettings(ctx, uuid.New()); err != nil || got != repository.DefaultTreeSettings() {
				t.Errorf("GetTreeSettings of another tree = %+v, %v; want the defaults", got, err)
			}
		})
	}
}

func TestAccountStore_ExpiredLinksContract(t *testing.T) {
	for backend, open := range accountBackends() {
		t.Run(string(backend), func(t *testing.T) {
			stores := open(t)
			t.Cleanup(func() { _ = stores.Close() })
			runExpiredLinksContract(t, stores.Accounts)
		})
	}
}

func TestAccountStore_AuditRetentionContract(t *testing.T) {
	for backend, open := range accountBackends() {
		t.Run(string(backend), func(t *testing.T) {
			stores := open(t)
			t.Cleanup(func() { _ = stores.Close() })
			runAuditRetentionContract(t, stores.Accounts)
		})
	}
}

// runAuditRetentionContract checks that DeleteAuthAuditBefore removes the
// audit entries recorded before the cutoff and keeps the rest (#1433).
func runAuditRetentionContract(t *testing.T, store repository.AccountStore) {
	ctx := context.Background()
	cutoff := at(time.Now())
	if removed, err := store.DeleteAuthAuditBefore(ctx, cutoff); err != nil || removed != 0 {
		t.Fatalf("DeleteAuthAuditBefore on an empty log = %d, %v; want 0", removed, err)
	}
	for name, recorded := range map[string]time.Time{
		"old": cutoff.Add(-24 * time.Hour), "just-old": cutoff.Add(-time.Microsecond),
		"at-cutoff": cutoff, "recent": cutoff.Add(time.Hour),
	} {
		if err := store.AppendAuthAudit(ctx, &repository.AuthAuditEntry{
			At: recorded, Action: repository.AuthActionSignInFailed, Username: name, ClientIP: "192.0.2.1",
		}); err != nil {
			t.Fatalf("AppendAuthAudit(%s): %v", name, err)
		}
	}
	removed, err := store.DeleteAuthAuditBefore(ctx, cutoff)
	if err != nil {
		t.Fatalf("DeleteAuthAuditBefore: %v", err)
	}
	if removed != 2 {
		t.Errorf("DeleteAuthAuditBefore removed %d, want 2", removed)
	}
	entries, err := store.ListAuthAudit(ctx, 10, 0)
	if err != nil {
		t.Fatalf("ListAuthAudit: %v", err)
	}
	var kept []string
	for _, e := range entries {
		kept = append(kept, e.Username)
	}
	slices.Sort(kept)
	if !slices.Equal(kept, []string{"at-cutoff", "recent"}) {
		t.Errorf("entries kept = %v, want at-cutoff and recent", kept)
	}
}

// runExpiredLinksContract checks that DeleteExpiredLinks removes the invites
// and resets that expire at or before now and keeps the rest.
func runExpiredLinksContract(t *testing.T, store repository.AccountStore) {
	ctx := context.Background()
	now := at(time.Now())
	owner := &repository.User{ID: uuid.New(), Username: "ada", DisplayName: "Ada", PasswordHash: "h", CreatedAt: now}
	if err := store.CreateUser(ctx, owner, repository.DefaultTreeID, repository.RoleOwner); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if removed, err := store.DeleteExpiredLinks(ctx, now); err != nil || removed != 0 {
		t.Fatalf("DeleteExpiredLinks with none = %d, %v; want 0", removed, err)
	}
	expiries := map[string]time.Time{"past": now.Add(-time.Hour), "now": now, "future": now.Add(time.Hour)}
	for name, expires := range expiries {
		if err := store.CreateInvite(ctx, &repository.Invite{TokenHash: "inv-" + name, TreeID: repository.DefaultTreeID,
			Role: repository.RoleViewer, CreatedBy: owner.ID, CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: expires}); err != nil {
			t.Fatalf("CreateInvite(%s): %v", name, err)
		}
		if err := store.CreatePasswordReset(ctx, &repository.PasswordReset{TokenHash: "r-" + name, UserID: owner.ID,
			CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: expires}); err != nil {
			t.Fatalf("CreatePasswordReset(%s): %v", name, err)
		}
	}
	removed, err := store.DeleteExpiredLinks(ctx, now)
	if err != nil {
		t.Fatalf("DeleteExpiredLinks: %v", err)
	}
	if removed != 4 {
		t.Errorf("DeleteExpiredLinks removed %d, want 4", removed)
	}
	// Listing from before every expiry shows what is still stored.
	before := now.Add(-2 * time.Hour)
	invites, err := store.ListInvites(ctx, repository.DefaultTreeID, before)
	if err != nil || len(invites) != 1 || invites[0].TokenHash != "inv-future" {
		t.Errorf("invites left = %+v, %v; want only inv-future", invites, err)
	}
	resets, err := store.ListPasswordResets(ctx, before)
	if err != nil || len(resets) != 1 || resets[0].TokenHash != "r-future" {
		t.Errorf("password resets left = %+v, %v; want only r-future", resets, err)
	}
}

// runAccountManagementContract covers members, invites, password resets and
// the auth audit log (#1410).
func runAccountManagementContract(t *testing.T, store repository.AccountStore) {
	ctx := context.Background()
	now := at(time.Now())
	owner := &repository.User{ID: uuid.New(), Username: "ada", DisplayName: "Ada", PasswordHash: "h1", CreatedAt: now}
	if err := store.CreateUser(ctx, owner, repository.DefaultTreeID, repository.RoleOwner); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	// Invites: an expired one and an unknown one are refused; a valid one
	// creates the user with its role, once.
	invite := &repository.Invite{TokenHash: "inv", TreeID: repository.DefaultTreeID, Role: repository.RoleEditor,
		CreatedBy: owner.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	expired := &repository.Invite{TokenHash: "old", TreeID: repository.DefaultTreeID, Role: repository.RoleOwner,
		CreatedBy: owner.ID, CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(-time.Hour)}
	for _, inv := range []*repository.Invite{invite, expired} {
		if err := store.CreateInvite(ctx, inv); err != nil {
			t.Fatalf("CreateInvite(%s): %v", inv.TokenHash, err)
		}
	}
	newUser := func(name string) *repository.User {
		return &repository.User{ID: uuid.New(), Username: name, DisplayName: name, PasswordHash: "h", CreatedAt: now}
	}
	for _, hash := range []string{"old", "missing"} {
		if _, err := store.AcceptInvite(ctx, hash, now, newUser("x-"+hash)); !errors.Is(err, repository.ErrLinkNotFound) {
			t.Errorf("AcceptInvite(%s): err = %v, want ErrLinkNotFound", hash, err)
		}
	}
	if _, err := store.AcceptInvite(ctx, "inv", now, newUser("ada")); !errors.Is(err, repository.ErrUsernameTaken) {
		t.Errorf("AcceptInvite with a taken username: err = %v, want ErrUsernameTaken", err)
	}
	grace := newUser("grace")
	got, err := store.AcceptInvite(ctx, "inv", now, grace)
	if err != nil {
		t.Fatalf("AcceptInvite: %v (a refused username must leave the invite usable)", err)
	}
	if got.Role != repository.RoleEditor || got.CreatedBy != owner.ID || got.TreeID != repository.DefaultTreeID || !got.ExpiresAt.Equal(invite.ExpiresAt) {
		t.Errorf("AcceptInvite = %+v, want %+v", got, invite)
	}
	if role, err := store.MemberRole(ctx, repository.DefaultTreeID, grace.ID); err != nil || role != repository.RoleEditor {
		t.Errorf("invited member's role = %q, %v; want editor", role, err)
	}
	if _, err := store.AcceptInvite(ctx, "inv", now, newUser("again")); !errors.Is(err, repository.ErrLinkNotFound) {
		t.Errorf("AcceptInvite twice: err = %v, want ErrLinkNotFound", err)
	}

	// Members, roles and the disabled flag.
	members, err := store.ListMembers(ctx, repository.DefaultTreeID)
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	if len(members) != 2 || members[0].User.ID != owner.ID || members[0].Role != repository.RoleOwner ||
		members[1].User.ID != grace.ID || members[1].Role != repository.RoleEditor || !members[0].User.CreatedAt.Equal(now) {
		t.Errorf("ListMembers = %+v, want ada (owner) then grace (editor)", members)
	}
	if members, err := store.ListMembers(ctx, uuid.New()); err != nil || len(members) != 0 {
		t.Errorf("ListMembers of another tree = %v, %v; want none", members, err)
	}
	if err := store.SetMemberRole(ctx, repository.DefaultTreeID, grace.ID, repository.RoleViewer, repository.Revocation{}); err != nil {
		t.Fatalf("SetMemberRole: %v", err)
	}
	if role, _ := store.MemberRole(ctx, repository.DefaultTreeID, grace.ID); role != repository.RoleViewer {
		t.Errorf("role after SetMemberRole = %q, want viewer", role)
	}
	if err := store.SetMemberRole(ctx, repository.DefaultTreeID, uuid.New(), repository.RoleViewer, repository.Revocation{}); !errors.Is(err, repository.ErrNotMember) {
		t.Errorf("SetMemberRole of a non-member: err = %v, want ErrNotMember", err)
	}
	// UpdateUser writes only the fields it is given (#1661).
	name, hash, disabled := "Grace H", "h2", true
	for _, step := range []struct {
		change       repository.UserChange
		name, hash   string
		wantDisabled bool
	}{
		{repository.UserChange{DisplayName: &name}, "Grace H", grace.PasswordHash, false},
		{repository.UserChange{PasswordHash: &hash}, "Grace H", "h2", false},
		{repository.UserChange{Disabled: &disabled}, "Grace H", "h2", true},
		{repository.UserChange{}, "Grace H", "h2", true},
	} {
		if err := store.UpdateUser(ctx, grace.ID, step.change, repository.Revocation{}); err != nil {
			t.Fatalf("UpdateUser(%+v): %v", step.change, err)
		}
		u, err := store.GetUser(ctx, grace.ID)
		if err != nil || u.DisplayName != step.name || u.PasswordHash != step.hash || u.Disabled != step.wantDisabled || u.Username != "grace" {
			t.Errorf("after UpdateUser(%+v), GetUser = %+v, %v; want %q, %q, disabled %v", step.change, u, err, step.name, step.hash, step.wantDisabled)
		}
	}
	if members, _ := store.ListMembers(ctx, repository.DefaultTreeID); len(members) != 2 || !members[1].User.Disabled {
		t.Errorf("ListMembers after disabling = %+v, want grace disabled", members)
	}
	missing := newUser("nobody")
	if err := store.UpdateUser(ctx, missing.ID, repository.UserChange{DisplayName: &name}, repository.Revocation{}); !errors.Is(err, repository.ErrUserNotFound) {
		t.Errorf("UpdateUser of an unknown user: err = %v, want ErrUserNotFound", err)
	}

	// A write that ends a user's sessions, keeping one.
	for _, hash := range []string{"g1", "g2", "g3"} {
		if err := store.CreateSession(ctx, &repository.Session{TokenHash: hash, UserID: grace.ID, CreatedAt: now, LastSeenAt: now}); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
	}
	if err := store.CreateSession(ctx, &repository.Session{TokenHash: "a1", UserID: owner.ID, CreatedAt: now, LastSeenAt: now}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.UpdateUser(ctx, grace.ID, repository.UserChange{}, repository.Revocation{EndSessions: true, KeepSession: "g2"}); err != nil {
		t.Fatalf("UpdateUser ending sessions: %v", err)
	}
	for hash, want := range map[string]bool{"g1": false, "g2": true, "g3": false, "a1": true} {
		if _, err := store.GetSession(ctx, hash); (err == nil) != want {
			t.Errorf("after UpdateUser ending sessions, session %s exists = %v, want %v", hash, err == nil, want)
		}
	}

	// Password resets: expired and unknown refused; a valid one sets the
	// password, ends every session, removes every API token and uses up
	// every reset of the user.
	tokenUsers := map[string]uuid.UUID{"tok-g1": grace.ID, "tok-g2": grace.ID, "tok-a1": owner.ID}
	sessions := map[uuid.UUID]string{grace.ID: "g2", owner.ID: "a1"}
	for hash, userID := range tokenUsers {
		if err := store.CreateAPIToken(ctx, &repository.APIToken{ID: uuid.New(), TokenHash: hash, UserID: userID, Name: hash, CreatedAt: now}, sessions[userID], 10); err != nil {
			t.Fatalf("CreateAPIToken(%s): %v", hash, err)
		}
	}
	for _, r := range []*repository.PasswordReset{
		{TokenHash: "r1", UserID: grace.ID, CreatedBy: owner.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{TokenHash: "r2", UserID: grace.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{TokenHash: "r-old", UserID: grace.ID, CreatedAt: now, ExpiresAt: now.Add(-time.Second)},
	} {
		if err := store.CreatePasswordReset(ctx, r); err != nil {
			t.Fatalf("CreatePasswordReset(%s): %v", r.TokenHash, err)
		}
	}
	for _, hash := range []string{"r-old", "missing"} {
		if _, _, err := store.UsePasswordReset(ctx, hash, now, "bad"); !errors.Is(err, repository.ErrLinkNotFound) {
			t.Errorf("UsePasswordReset(%s): err = %v, want ErrLinkNotFound", hash, err)
		}
	}
	userID, revoked, err := store.UsePasswordReset(ctx, "r1", now, "h3")
	if err != nil || userID != grace.ID {
		t.Fatalf("UsePasswordReset = %v, %v; want %v", userID, err, grace.ID)
	}
	var revokedNames []string
	for _, token := range revoked {
		revokedNames = append(revokedNames, token.Name)
	}
	slices.Sort(revokedNames)
	if want := []string{"tok-g1", "tok-g2"}; !slices.Equal(revokedNames, want) {
		t.Errorf("UsePasswordReset revoked %v, want %v", revokedNames, want)
	}
	for hash, userID := range tokenUsers {
		_, err := store.GetAPIToken(ctx, hash)
		if want := userID != grace.ID; (err == nil) != want {
			t.Errorf("after a reset, API token %s exists = %v, want %v", hash, err == nil, want)
		}
	}
	if u, _ := store.GetUser(ctx, grace.ID); u == nil || u.PasswordHash != "h3" {
		t.Errorf("password hash after reset = %+v, want h3", u)
	}
	if _, err := store.GetSession(ctx, "g2"); !errors.Is(err, repository.ErrSessionNotFound) {
		t.Errorf("a reset left a session: err = %v", err)
	}
	if _, err := store.GetSession(ctx, "a1"); err != nil {
		t.Errorf("a reset ended another user's session: %v", err)
	}
	if _, _, err := store.UsePasswordReset(ctx, "r2", now, "h4"); !errors.Is(err, repository.ErrLinkNotFound) {
		t.Errorf("a second reset of the same user: err = %v, want ErrLinkNotFound", err)
	}

	// A write that revokes the links one user issued leaves everyone else's.
	other := uuid.New()
	for _, inv := range []*repository.Invite{
		{TokenHash: "rev-inv", TreeID: repository.DefaultTreeID, Role: repository.RoleOwner, CreatedBy: owner.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{TokenHash: "keep-inv", TreeID: repository.DefaultTreeID, Role: repository.RoleViewer, CreatedBy: other, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
	} {
		if err := store.CreateInvite(ctx, inv); err != nil {
			t.Fatalf("CreateInvite(%s): %v", inv.TokenHash, err)
		}
	}
	for _, r := range []*repository.PasswordReset{
		{TokenHash: "rev-r", UserID: grace.ID, CreatedBy: owner.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{TokenHash: "keep-r", UserID: owner.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
	} {
		if err := store.CreatePasswordReset(ctx, r); err != nil {
			t.Fatalf("CreatePasswordReset(%s): %v", r.TokenHash, err)
		}
	}
	if err := store.SetMemberRole(ctx, repository.DefaultTreeID, owner.ID, repository.RoleOwner, repository.Revocation{RevokeLinks: true}); err != nil {
		t.Fatalf("SetMemberRole revoking links: %v", err)
	}
	if _, err := store.AcceptInvite(ctx, "rev-inv", now, newUser("rev")); !errors.Is(err, repository.ErrLinkNotFound) {
		t.Errorf("a revoked invite: err = %v, want ErrLinkNotFound", err)
	}
	if _, _, err := store.UsePasswordReset(ctx, "rev-r", now, "h5"); !errors.Is(err, repository.ErrLinkNotFound) {
		t.Errorf("a revoked reset: err = %v, want ErrLinkNotFound", err)
	}
	if _, err := store.AcceptInvite(ctx, "keep-inv", now, newUser("kept")); err != nil {
		t.Errorf("another issuer's invite was revoked: %v", err)
	}
	if _, _, err := store.UsePasswordReset(ctx, "keep-r", now, "h6"); err != nil {
		t.Errorf("a reset issued by no one was revoked: %v", err)
	}

	runPendingLinksContract(t, store, owner.ID, grace.ID, now)

	// The audit log: newest first, paged, with absent IDs kept absent.
	if entries, err := store.ListAuthAudit(ctx, 10, 0); err != nil || len(entries) != 0 {
		t.Errorf("ListAuthAudit on an empty log = %v, %v", entries, err)
	}
	appended := []repository.AuthAuditEntry{
		{At: now, Action: repository.AuthActionSignInFailed, Username: "eve", ClientIP: "192.0.2.1"},
		{At: now.Add(time.Second), Action: repository.AuthActionSignIn, ActorID: owner.ID, SubjectID: owner.ID, Username: "ada", ClientIP: "192.0.2.2"},
		{At: now.Add(2 * time.Second), Action: repository.AuthActionRoleChanged, ActorID: owner.ID, SubjectID: grace.ID, Username: "grace", Detail: "editor -> viewer"},
	}
	for i := range appended {
		if err := store.AppendAuthAudit(ctx, &appended[i]); err != nil {
			t.Fatalf("AppendAuthAudit: %v", err)
		}
	}
	entries, err := store.ListAuthAudit(ctx, 2, 0)
	if err != nil || len(entries) != 2 {
		t.Fatalf("ListAuthAudit(2, 0) = %d entries, %v; want 2", len(entries), err)
	}
	if e := entries[0]; e.Action != repository.AuthActionRoleChanged || e.ActorID != owner.ID || e.SubjectID != grace.ID ||
		e.Username != "grace" || e.Detail != "editor -> viewer" || !e.At.Equal(appended[2].At) {
		t.Errorf("newest entry = %+v, want %+v", e, appended[2])
	}
	if entries[1].Action != repository.AuthActionSignIn || entries[1].ClientIP != "192.0.2.2" {
		t.Errorf("second entry = %+v, want the sign-in", entries[1])
	}
	entries, err = store.ListAuthAudit(ctx, 2, entries[1].ID)
	if err != nil || len(entries) != 1 {
		t.Fatalf("ListAuthAudit(2, before the sign-in) = %v, %v; want the oldest entry", entries, err)
	}
	if e := entries[0]; e.Action != repository.AuthActionSignInFailed || e.ActorID != uuid.Nil || e.SubjectID != uuid.Nil || e.Username != "eve" {
		t.Errorf("oldest entry = %+v, want the failed sign-in with no actor or subject", e)
	}
}

func TestAccountStore_AuthAuditPagingContract(t *testing.T) {
	for backend, open := range accountBackends() {
		t.Run(string(backend), func(t *testing.T) {
			stores := open(t)
			t.Cleanup(func() { _ = stores.Close() })
			runAuthAuditPagingContract(t, stores.Accounts)
		})
	}
}

// runAuthAuditPagingContract walks a log of more than two pages by keyset and
// checks it gets every entry exactly once, newest first, even where entries
// share a timestamp, so an offset or an "at" cursor would skip or repeat
// them (#1577).
func runAuthAuditPagingContract(t *testing.T, store repository.AccountStore) {
	ctx := context.Background()
	const total, pageSize = 11, 4
	at := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	for i := range total {
		// Three entries to a second: pages end in the middle of a timestamp.
		entry := repository.AuthAuditEntry{
			At: at.Add(time.Duration(i/3) * time.Second), Action: repository.AuthActionSignInFailed,
			Username: fmt.Sprintf("u%02d", i), ClientIP: "192.0.2.1",
		}
		if err := store.AppendAuthAudit(ctx, &entry); err != nil {
			t.Fatalf("AppendAuthAudit(%d): %v", i, err)
		}
	}
	var got []string
	var before int64
	pages := 0
	for {
		page, err := store.ListAuthAudit(ctx, pageSize, before)
		if err != nil {
			t.Fatalf("ListAuthAudit(%d, %d): %v", pageSize, before, err)
		}
		if len(page) == 0 {
			break
		}
		pages++
		for i, e := range page {
			if before != 0 && e.ID >= before {
				t.Errorf("page %d: entry %s has ID %d, not below the cursor %d", pages, e.Username, e.ID, before)
			}
			if i > 0 && e.ID >= page[i-1].ID {
				t.Errorf("page %d: IDs not descending at %s", pages, e.Username)
			}
			got = append(got, e.Username)
		}
		before = page[len(page)-1].ID
		if pages > total {
			t.Fatal("paging never ended")
		}
	}
	want := make([]string, total)
	for i := range want {
		want[i] = fmt.Sprintf("u%02d", total-1-i)
	}
	if pages != 3 || !slices.Equal(got, want) {
		t.Errorf("walked %d pages: %v; want 3 pages of %v", pages, got, want)
	}
}

func TestAccountStore_AuthAuditVisibleInOrderContract(t *testing.T) {
	for backend, open := range accountBackends() {
		t.Run(string(backend), func(t *testing.T) {
			stores := open(t)
			t.Cleanup(func() { _ = stores.Close() })
			runAuthAuditVisibleInOrderContract(t, stores.Accounts)
		})
	}
}

// runAuthAuditVisibleInOrderContract appends from several writers at once
// while a reader lists the log, and checks that every list it reads holds
// every entry with an ID below its newest. An entry that became visible after
// a larger ID would be skipped by a keyset pager that had already read past
// it (#1674).
func runAuthAuditVisibleInOrderContract(t *testing.T, store repository.AccountStore) {
	ctx := context.Background()
	const writers, perWriter = 8, 25
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range perWriter {
				if err := store.AppendAuthAudit(ctx, &repository.AuthAuditEntry{
					At: time.Now().UTC(), Action: repository.AuthActionSignInFailed,
					Username: fmt.Sprintf("w%d-%d", w, i), ClientIP: "192.0.2.1",
				}); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()

	var seen [][]int64
	for reading := true; reading; {
		select {
		case <-done:
			reading = false
		default:
		}
		entries, err := store.ListAuthAudit(ctx, writers*perWriter, 0)
		if err != nil {
			t.Fatalf("ListAuthAudit: %v", err)
		}
		ids := make([]int64, len(entries))
		for i, e := range entries {
			ids[i] = e.ID
		}
		seen = append(seen, ids)
	}
	close(errs)
	for err := range errs {
		t.Fatalf("AppendAuthAudit: %v", err)
	}

	all := seen[len(seen)-1] // read after every writer finished
	if len(all) != writers*perWriter {
		t.Fatalf("log holds %d entries, want %d", len(all), writers*perWriter)
	}
	for n, ids := range seen {
		if len(ids) == 0 {
			continue
		}
		// Newest first: every final ID up to this read's newest, in order.
		want := all[slices.Index(all, ids[0]):]
		if !slices.Equal(ids, want) {
			t.Fatalf("read %d of %d saw %d entries up to ID %d, but %d had IDs up to it: one became visible after a larger ID",
				n+1, len(seen), len(ids), ids[0], len(want))
		}
	}
}

// runPendingLinksContract covers listing and revoking pending invites and
// password resets (#1430). It starts with every link of the store used up.
func runPendingLinksContract(t *testing.T, store repository.AccountStore, ownerID, userID uuid.UUID, now time.Time) {
	ctx := context.Background()
	if invites, err := store.ListInvites(ctx, repository.DefaultTreeID, now); err != nil || len(invites) != 0 {
		t.Fatalf("ListInvites with none pending = %v, %v; want none", invites, err)
	}
	if resets, err := store.ListPasswordResets(ctx, now); err != nil || len(resets) != 0 {
		t.Fatalf("ListPasswordResets with none pending = %v, %v; want none", resets, err)
	}

	older := repository.Invite{TokenHash: "p-inv-1", TreeID: repository.DefaultTreeID, Role: repository.RoleViewer,
		CreatedBy: ownerID, CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}
	newer := repository.Invite{TokenHash: "p-inv-2", TreeID: repository.DefaultTreeID, Role: repository.RoleOwner,
		CreatedBy: ownerID, CreatedAt: now, ExpiresAt: now.Add(2 * time.Hour)}
	for _, inv := range []repository.Invite{
		older, newer,
		{TokenHash: "p-inv-old", TreeID: repository.DefaultTreeID, Role: repository.RoleEditor,
			CreatedBy: ownerID, CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now},
		{TokenHash: "p-inv-tree", TreeID: uuid.New(), Role: repository.RoleEditor,
			CreatedBy: ownerID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
	} {
		if err := store.CreateInvite(ctx, &inv); err != nil {
			t.Fatalf("CreateInvite(%s): %v", inv.TokenHash, err)
		}
	}
	invites, err := store.ListInvites(ctx, repository.DefaultTreeID, now)
	if err != nil || len(invites) != 2 {
		t.Fatalf("ListInvites = %+v, %v; want the two unexpired invites to the tree", invites, err)
	}
	for i, want := range []repository.Invite{newer, older} {
		got := invites[i]
		if got.TokenHash != want.TokenHash || got.Role != want.Role || got.CreatedBy != want.CreatedBy ||
			got.TreeID != want.TreeID || !got.CreatedAt.Equal(want.CreatedAt) || !got.ExpiresAt.Equal(want.ExpiresAt) {
			t.Errorf("ListInvites[%d] = %+v, want %+v", i, got, want)
		}
	}

	for _, hash := range []string{"p-inv-old", "missing"} {
		if _, err := store.RevokeInvite(ctx, hash, now); !errors.Is(err, repository.ErrLinkNotFound) {
			t.Errorf("RevokeInvite(%s): err = %v, want ErrLinkNotFound", hash, err)
		}
	}
	revoked, err := store.RevokeInvite(ctx, newer.TokenHash, now)
	if err != nil || revoked.TokenHash != newer.TokenHash || revoked.Role != repository.RoleOwner || revoked.CreatedBy != ownerID {
		t.Fatalf("RevokeInvite = %+v, %v; want the owner invite", revoked, err)
	}
	if _, err := store.RevokeInvite(ctx, newer.TokenHash, now); !errors.Is(err, repository.ErrLinkNotFound) {
		t.Errorf("RevokeInvite twice: err = %v, want ErrLinkNotFound", err)
	}
	user := &repository.User{ID: uuid.New(), Username: "revoked-invitee", DisplayName: "R", PasswordHash: "h", CreatedAt: now}
	if _, err := store.AcceptInvite(ctx, newer.TokenHash, now, user); !errors.Is(err, repository.ErrLinkNotFound) {
		t.Errorf("AcceptInvite of a revoked invite: err = %v, want ErrLinkNotFound", err)
	}
	if invites, _ := store.ListInvites(ctx, repository.DefaultTreeID, now); len(invites) != 1 || invites[0].TokenHash != older.TokenHash {
		t.Errorf("ListInvites after revoking = %+v, want only %s", invites, older.TokenHash)
	}

	fromOwner := repository.PasswordReset{TokenHash: "p-r-1", UserID: userID, CreatedBy: ownerID,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	fromCLI := repository.PasswordReset{TokenHash: "p-r-2", UserID: ownerID,
		CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}
	for _, r := range []repository.PasswordReset{
		fromOwner, fromCLI,
		{TokenHash: "p-r-old", UserID: userID, CreatedAt: now.Add(-time.Hour), ExpiresAt: now},
	} {
		if err := store.CreatePasswordReset(ctx, &r); err != nil {
			t.Fatalf("CreatePasswordReset(%s): %v", r.TokenHash, err)
		}
	}
	resets, err := store.ListPasswordResets(ctx, now)
	if err != nil || len(resets) != 2 {
		t.Fatalf("ListPasswordResets = %+v, %v; want the two unexpired resets", resets, err)
	}
	for i, want := range []repository.PasswordReset{fromOwner, fromCLI} {
		got := resets[i]
		if got.TokenHash != want.TokenHash || got.UserID != want.UserID || got.CreatedBy != want.CreatedBy ||
			!got.CreatedAt.Equal(want.CreatedAt) || !got.ExpiresAt.Equal(want.ExpiresAt) {
			t.Errorf("ListPasswordResets[%d] = %+v, want %+v", i, got, want)
		}
	}

	for _, hash := range []string{"p-r-old", "missing"} {
		if _, err := store.RevokePasswordReset(ctx, hash, now); !errors.Is(err, repository.ErrLinkNotFound) {
			t.Errorf("RevokePasswordReset(%s): err = %v, want ErrLinkNotFound", hash, err)
		}
	}
	gotReset, err := store.RevokePasswordReset(ctx, fromCLI.TokenHash, now)
	if err != nil || gotReset.UserID != ownerID || gotReset.CreatedBy != uuid.Nil {
		t.Fatalf("RevokePasswordReset = %+v, %v; want the CLI-issued reset", gotReset, err)
	}
	if _, _, err := store.UsePasswordReset(ctx, fromCLI.TokenHash, now, "h-revoked"); !errors.Is(err, repository.ErrLinkNotFound) {
		t.Errorf("UsePasswordReset of a revoked reset: err = %v, want ErrLinkNotFound", err)
	}
	if resets, _ := store.ListPasswordResets(ctx, now); len(resets) != 1 || resets[0].TokenHash != fromOwner.TokenHash {
		t.Errorf("ListPasswordResets after revoking = %+v, want only %s", resets, fromOwner.TokenHash)
	}
}

// at returns a UTC time truncated to microseconds, the finest resolution every
// backend stores.
func at(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func runAccountStoreContract(t *testing.T, store repository.AccountStore) {
	ctx := context.Background()
	created := at(time.Now())
	owner := &repository.User{
		ID: uuid.New(), Username: "ada", DisplayName: "Ada Lovelace",
		PasswordHash: "$argon2id$hash", CreatedAt: created,
	}

	if n, err := store.CountMembers(ctx, repository.DefaultTreeID, repository.RoleOwner); err != nil || n != 0 {
		t.Fatalf("CountMembers on an empty store = %d, %v; want 0", n, err)
	}
	if err := store.CreateUser(ctx, owner, repository.DefaultTreeID, repository.RoleOwner); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if n, err := store.CountMembers(ctx, repository.DefaultTreeID, repository.RoleOwner); err != nil || n != 1 {
		t.Errorf("CountMembers = %d, %v; want 1", n, err)
	}
	if n, err := store.CountMembers(ctx, uuid.New(), repository.RoleOwner); err != nil || n != 0 {
		t.Errorf("CountMembers of another tree = %d, %v; want 0", n, err)
	}
	viewer := &repository.User{
		ID: uuid.New(), Username: "grace", DisplayName: "Grace Hopper",
		PasswordHash: "$argon2id$hash", CreatedAt: created,
	}
	if err := store.CreateUser(ctx, viewer, repository.DefaultTreeID, repository.RoleViewer); err != nil {
		t.Fatalf("CreateUser of a viewer: %v", err)
	}
	for _, tc := range []struct {
		name   string
		treeID uuid.UUID
		userID uuid.UUID
		want   repository.Role
		err    error
	}{
		{"owner", repository.DefaultTreeID, owner.ID, repository.RoleOwner, nil},
		{"viewer", repository.DefaultTreeID, viewer.ID, repository.RoleViewer, nil},
		{"unknown user", repository.DefaultTreeID, uuid.New(), "", repository.ErrNotMember},
		{"another tree", uuid.New(), owner.ID, "", repository.ErrNotMember},
	} {
		if role, err := store.MemberRole(ctx, tc.treeID, tc.userID); role != tc.want || !errors.Is(err, tc.err) {
			t.Errorf("MemberRole of %s = %q, %v; want %q, %v", tc.name, role, err, tc.want, tc.err)
		}
	}
	if n, err := store.CountMembers(ctx, repository.DefaultTreeID, repository.RoleOwner); err != nil || n != 1 {
		t.Errorf("CountMembers of owners with a viewer present = %d, %v; want 1", n, err)
	}

	// Members sort by username byte for byte on every backend: "_" sorts
	// before "a", where a PostgreSQL locale collation would ignore it.
	punctuated := &repository.User{
		ID: uuid.New(), Username: "ad_z", DisplayName: "Ad Z",
		PasswordHash: "$argon2id$hash", CreatedAt: created,
	}
	if err := store.CreateUser(ctx, punctuated, repository.DefaultTreeID, repository.RoleViewer); err != nil {
		t.Fatalf("CreateUser of a punctuated username: %v", err)
	}
	members, err := store.ListMembers(ctx, repository.DefaultTreeID)
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	var usernames []string
	for _, m := range members {
		usernames = append(usernames, m.User.Username)
	}
	if want := []string{"ad_z", "ada", "grace"}; !slices.Equal(usernames, want) {
		t.Errorf("ListMembers usernames = %v, want %v", usernames, want)
	}

	duplicate := *owner
	duplicate.ID = uuid.New()
	if err := store.CreateUser(ctx, &duplicate, repository.DefaultTreeID, repository.RoleOwner); !errors.Is(err, repository.ErrUsernameTaken) {
		t.Errorf("CreateUser with a taken username: err = %v, want ErrUsernameTaken", err)
	}
	if n, _ := store.CountMembers(ctx, repository.DefaultTreeID, repository.RoleOwner); n != 1 {
		t.Errorf("a refused CreateUser left a membership: CountMembers = %d, want 1", n)
	}

	// Concurrent creates of one new username: exactly one wins and every loser
	// sees ErrUsernameTaken, never a raw constraint error (#1451). On SQLite
	// the store's single connection runs these one at a time, so they never
	// overlap there; sqlite.TestAccountStore_CreateUserRacesAcrossConnections
	// races them across two handles instead.
	const racers = 8
	errs := make(chan error, racers)
	var wg sync.WaitGroup
	for range racers {
		wg.Go(func() {
			racer := &repository.User{
				ID: uuid.New(), Username: "racer", DisplayName: "Racer",
				PasswordHash: "$argon2id$hash", CreatedAt: created,
			}
			errs <- store.CreateUser(ctx, racer, repository.DefaultTreeID, repository.RoleViewer)
		})
	}
	wg.Wait()
	close(errs)
	var won int
	for err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, repository.ErrUsernameTaken):
			t.Errorf("racing CreateUser: err = %v, want nil or ErrUsernameTaken", err)
		}
	}
	if won != 1 {
		t.Errorf("racing CreateUser: %d creates succeeded, want 1", won)
	}

	for name, get := range map[string]func() (*repository.User, error){
		"GetUser":           func() (*repository.User, error) { return store.GetUser(ctx, owner.ID) },
		"GetUserByUsername": func() (*repository.User, error) { return store.GetUserByUsername(ctx, "ada") },
	} {
		got, err := get()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.ID != owner.ID || got.Username != owner.Username || got.DisplayName != owner.DisplayName ||
			got.PasswordHash != owner.PasswordHash || !got.CreatedAt.Equal(created) {
			t.Errorf("%s = %+v, want %+v", name, got, owner)
		}
	}
	if _, err := store.GetUser(ctx, uuid.New()); !errors.Is(err, repository.ErrUserNotFound) {
		t.Errorf("GetUser of an unknown id: err = %v, want ErrUserNotFound", err)
	}
	if _, err := store.GetUserByUsername(ctx, "nobody"); !errors.Is(err, repository.ErrUserNotFound) {
		t.Errorf("GetUserByUsername of an unknown name: err = %v, want ErrUserNotFound", err)
	}

	unknown := uuid.New()
	names, err := store.DisplayNames(ctx, []uuid.UUID{owner.ID, unknown})
	if err != nil {
		t.Fatalf("DisplayNames: %v", err)
	}
	if len(names) != 1 || names[owner.ID] != "Ada Lovelace" {
		t.Errorf("DisplayNames = %v, want only %s: Ada Lovelace", names, owner.ID)
	}
	if names, err := store.DisplayNames(ctx, nil); err != nil || len(names) != 0 {
		t.Errorf("DisplayNames(nil) = %v, %v; want empty", names, err)
	}

	// History names the users of a whole page of changes at once. More ids
	// than SQLite's historical bind-variable limit (999) still answer, so no
	// page size can make the lookup fail.
	ids := []uuid.UUID{owner.ID, viewer.ID}
	for range 1200 {
		ids = append(ids, uuid.New())
	}
	many, err := store.DisplayNames(ctx, ids)
	if err != nil {
		t.Fatalf("DisplayNames of %d ids: %v", len(ids), err)
	}
	if want := map[uuid.UUID]string{owner.ID: "Ada Lovelace", viewer.ID: "Grace Hopper"}; !maps.Equal(many, want) {
		t.Errorf("DisplayNames of %d ids = %v, want %v", len(ids), many, want)
	}

	// Sessions.
	session := &repository.Session{TokenHash: "hash-1", UserID: owner.ID, CreatedAt: created, LastSeenAt: created}
	if err := store.CreateSession(ctx, session); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	got, err := store.GetSession(ctx, "hash-1")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if got.UserID != owner.ID || !got.CreatedAt.Equal(created) || !got.LastSeenAt.Equal(created) {
		t.Errorf("GetSession = %+v, want %+v", got, session)
	}
	later := created.Add(time.Hour)
	if err := store.TouchSession(ctx, "hash-1", later); err != nil {
		t.Fatalf("TouchSession: %v", err)
	}
	if got, _ := store.GetSession(ctx, "hash-1"); got == nil || !got.LastSeenAt.Equal(later) {
		t.Errorf("after TouchSession, LastSeenAt = %v, want %v", got, later)
	}
	if err := store.TouchSession(ctx, "missing", later); !errors.Is(err, repository.ErrSessionNotFound) {
		t.Errorf("TouchSession of a missing session: err = %v, want ErrSessionNotFound", err)
	}
	if _, err := store.GetSession(ctx, "missing"); !errors.Is(err, repository.ErrSessionNotFound) {
		t.Errorf("GetSession of a missing session: err = %v, want ErrSessionNotFound", err)
	}

	// Expiry: one idle too long, one too old, one current.
	idle := &repository.Session{TokenHash: "idle", UserID: owner.ID, CreatedAt: later, LastSeenAt: created}
	old := &repository.Session{TokenHash: "old", UserID: owner.ID, CreatedAt: created.Add(-time.Hour), LastSeenAt: later}
	for _, s := range []*repository.Session{idle, old} {
		if err := store.CreateSession(ctx, s); err != nil {
			t.Fatalf("CreateSession(%s): %v", s.TokenHash, err)
		}
	}
	removed, err := store.DeleteExpiredSessions(ctx, created.Add(time.Minute), created)
	if err != nil {
		t.Fatalf("DeleteExpiredSessions: %v", err)
	}
	if removed != 2 {
		t.Errorf("DeleteExpiredSessions removed %d, want 2", removed)
	}
	for hash, want := range map[string]bool{"hash-1": true, "idle": false, "old": false} {
		_, err := store.GetSession(ctx, hash)
		if exists := err == nil; exists != want {
			t.Errorf("after expiry, session %s exists = %v, want %v (err %v)", hash, exists, want, err)
		}
	}

	if err := store.DeleteSession(ctx, "hash-1"); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := store.GetSession(ctx, "hash-1"); !errors.Is(err, repository.ErrSessionNotFound) {
		t.Errorf("GetSession after DeleteSession: err = %v, want ErrSessionNotFound", err)
	}
	if err := store.DeleteSession(ctx, "hash-1"); err != nil {
		t.Errorf("DeleteSession twice: %v", err)
	}
}

// TestRebuild_KeepsAccounts proves the account tables, tree settings included,
// survive a restart and `myfamily rebuild` leaves them alone on each SQL backend: they are neither event log nor read model
// (ADR-007).
func TestRebuild_KeepsAccounts(t *testing.T) {
	backends := map[Backend]func(t *testing.T) func(Access) (*Stores, error){
		BackendSQLite: func(t *testing.T) func(Access) (*Stores, error) {
			path := filepath.Join(t.TempDir(), "myfamily.db")
			return func(access Access) (*Stores, error) { return OpenSQLite(path, access) }
		},
		BackendPostgres: func(t *testing.T) func(Access) (*Stores, error) {
			url := pgtest.NewDatabase(t)
			return func(access Access) (*Stores, error) { return OpenPostgres(url, access) }
		},
	}
	for backend, opener := range backends {
		t.Run(string(backend), func(t *testing.T) {
			open := opener(t)
			ctx := context.Background()

			stores, err := open(AccessServe)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			now := at(time.Now())
			user := &repository.User{ID: uuid.New(), Username: "ada", DisplayName: "Ada", PasswordHash: "h", CreatedAt: now}
			if err := stores.Accounts.CreateUser(ctx, user, repository.DefaultTreeID, repository.RoleOwner); err != nil {
				t.Fatalf("CreateUser: %v", err)
			}
			if err := stores.Accounts.CreateSession(ctx, &repository.Session{TokenHash: "s", UserID: user.ID, CreatedAt: now, LastSeenAt: now}); err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
			if err := stores.Accounts.CreateAPIToken(ctx, &repository.APIToken{ID: uuid.New(), TokenHash: "t", UserID: user.ID, Name: "script", CreatedAt: now}, "s", 1); err != nil {
				t.Fatalf("CreateAPIToken: %v", err)
			}
			settings := repository.TreeSettings{LivingThresholdYears: 95, ViewersSeeLiving: false, AnonymousAccess: repository.AnonymousAccessViewer}
			if err := stores.Accounts.SaveTreeSettings(ctx, repository.DefaultTreeID, settings); err != nil {
				t.Fatalf("SaveTreeSettings: %v", err)
			}
			if err := stores.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}

			rebuild, err := open(AccessRebuild)
			if err != nil {
				t.Fatalf("open for rebuild: %v", err)
			}
			defer func() { _ = rebuild.Close() }()
			if _, err := rebuild.RebuildReadModel(ctx); err != nil {
				t.Fatalf("RebuildReadModel: %v", err)
			}
			if _, err := rebuild.Accounts.GetUser(ctx, user.ID); err != nil {
				t.Errorf("user gone after rebuild: %v", err)
			}
			if n, err := rebuild.Accounts.CountMembers(ctx, repository.DefaultTreeID, repository.RoleOwner); err != nil || n != 1 {
				t.Errorf("owner membership after rebuild: CountMembers = %d, %v; want 1", n, err)
			}
			if _, err := rebuild.Accounts.GetSession(ctx, "s"); err != nil {
				t.Errorf("session gone after rebuild: %v", err)
			}
			if _, err := rebuild.Accounts.GetAPIToken(ctx, "t"); err != nil {
				t.Errorf("API token gone after rebuild: %v", err)
			}
			if got, err := rebuild.Accounts.GetTreeSettings(ctx, repository.DefaultTreeID); err != nil || got != settings {
				t.Errorf("tree settings after reopen and rebuild = %+v, %v; want %+v", got, err, settings)
			}
		})
	}
}
