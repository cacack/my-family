package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/auth"
	"github.com/cacack/my-family/internal/repository"
)

// interleavedStore runs between, once, just before its first UpdateUser:
// after the service using it has read the user row and before it writes.
type interleavedStore struct {
	repository.AccountStore
	between func()
}

func (s *interleavedStore) UpdateUser(ctx context.Context, id uuid.UUID, change repository.UserChange, revoke repository.Revocation) error {
	if between := s.between; between != nil {
		s.between = nil
		between()
	}
	return s.AccountStore.UpdateUser(ctx, id, change, revoke)
}

// TestAccountEdits_TwoServicesInterleave has two auth services, each with its
// own connection to one database, change different fields of one account,
// the second writing between the first's read and its write. Neither change
// may undo the other (#1661).
func TestAccountEdits_TwoServicesInterleave(t *testing.T) {
	const oldPassword, newPassword = "correct horse battery", "staple paper clip tree"
	newName := "Grace Hopper"
	changeAccount := func(t *testing.T, svc *auth.Service, id uuid.UUID) {
		t.Helper()
		pw := newPassword
		if _, err := svc.UpdateAccount(context.Background(), auth.Actor{UserID: id}, "",
			auth.AccountChange{DisplayName: &newName, CurrentPassword: oldPassword, NewPassword: &pw}); err != nil {
			t.Fatalf("UpdateAccount: %v", err)
		}
	}
	disable := func(t *testing.T, svc *auth.Service, id uuid.UUID) {
		t.Helper()
		if _, err := svc.SetDisabled(context.Background(), auth.CommandLine, id, true); err != nil {
			t.Fatalf("SetDisabled: %v", err)
		}
	}
	modes := []struct {
		name           string
		first, between func(t *testing.T, svc *auth.Service, id uuid.UUID)
	}{
		{"disable keeps a password and name set meanwhile", disable, changeAccount},
		{"password and name change keep a disable set meanwhile", changeAccount, disable},
	}

	for backend, open := range sharedDatabaseBackends() {
		for _, mode := range modes {
			t.Run(string(backend)+"/"+mode.name, func(t *testing.T) {
				ctx := context.Background()
				storesA, storesB := open(t)
				hash, err := auth.HashPassword(ctx, oldPassword)
				if err != nil {
					t.Fatalf("HashPassword: %v", err)
				}
				grace := &repository.User{ID: uuid.New(), Username: "grace", DisplayName: "grace", PasswordHash: hash, CreatedAt: at(time.Now())}
				if err := storesA.Accounts.CreateUser(ctx, grace, repository.DefaultTreeID, repository.RoleEditor); err != nil {
					t.Fatalf("CreateUser: %v", err)
				}

				svcB := auth.NewService(storesB.Accounts)
				storeA := &interleavedStore{AccountStore: storesA.Accounts}
				storeA.between = func() { mode.between(t, svcB, grace.ID) }
				mode.first(t, auth.NewService(storeA), grace.ID)
				if storeA.between != nil {
					t.Fatal("the second service's change never ran")
				}

				u, err := storesB.Accounts.GetUser(ctx, grace.ID)
				if err != nil {
					t.Fatalf("GetUser: %v", err)
				}
				if !u.Disabled {
					t.Error("the account is enabled again, want the disable kept")
				}
				if u.DisplayName != newName {
					t.Errorf("display name = %q, want %q kept", u.DisplayName, newName)
				}
				if ok, err := auth.VerifyPassword(ctx, newPassword, u.PasswordHash); err != nil || !ok {
					t.Errorf("the new password does not verify (%v, %v), want the change kept", ok, err)
				}
			})
		}
	}
}

// TestAccountEdits_ResetBetweenVerifyAndWrite has a password reset, through a
// second service on the same database, land between a password change's
// verify of the current password and its write. The reset's password must
// stand and the change, verified against the replaced hash, be refused
// (#2073).
func TestAccountEdits_ResetBetweenVerifyAndWrite(t *testing.T) {
	const oldPassword, changedPassword, resetPassword = "correct horse battery", "staple paper clip tree", "owner issued recovery"
	for backend, open := range sharedDatabaseBackends() {
		t.Run(string(backend), func(t *testing.T) {
			ctx := context.Background()
			storesA, storesB := open(t)
			hash, err := auth.HashPassword(ctx, oldPassword)
			if err != nil {
				t.Fatalf("HashPassword: %v", err)
			}
			grace := &repository.User{ID: uuid.New(), Username: "grace", DisplayName: "grace", PasswordHash: hash, CreatedAt: at(time.Now())}
			if err := storesA.Accounts.CreateUser(ctx, grace, repository.DefaultTreeID, repository.RoleEditor); err != nil {
				t.Fatalf("CreateUser: %v", err)
			}

			svcB := auth.NewService(storesB.Accounts)
			storeA := &interleavedStore{AccountStore: storesA.Accounts}
			storeA.between = func() {
				link, err := svcB.IssuePasswordReset(ctx, auth.CommandLine, grace.ID)
				if err != nil {
					t.Fatalf("IssuePasswordReset: %v", err)
				}
				if err := svcB.ResetPassword(ctx, link.Token, resetPassword, "cli"); err != nil {
					t.Fatalf("ResetPassword: %v", err)
				}
			}
			pw := changedPassword
			_, err = auth.NewService(storeA).UpdateAccount(ctx, auth.Actor{UserID: grace.ID}, "",
				auth.AccountChange{CurrentPassword: oldPassword, NewPassword: &pw})
			if storeA.between != nil {
				t.Fatal("the reset never ran")
			}
			if !errors.Is(err, auth.ErrInvalidCredentials) {
				t.Errorf("UpdateAccount after a reset: err = %v, want ErrInvalidCredentials", err)
			}

			if _, _, err := svcB.SignIn(ctx, "grace", resetPassword, "test"); err != nil {
				t.Errorf("signing in with the reset's password: %v, want it kept", err)
			}
			if _, _, err := svcB.SignIn(ctx, "grace", changedPassword, "test"); !errors.Is(err, auth.ErrInvalidCredentials) {
				t.Errorf("signing in with the refused change's password: err = %v, want ErrInvalidCredentials", err)
			}
		})
	}
}

// TestAccountStore_ExpectPasswordHash checks UpdateUser writes a password
// only over the hash the change expects, and that a refused change writes
// and revokes nothing (#2073).
func TestAccountStore_ExpectPasswordHash(t *testing.T) {
	for backend, open := range accountBackends() {
		t.Run(string(backend), func(t *testing.T) {
			ctx := context.Background()
			stores := open(t)
			t.Cleanup(func() { _ = stores.Close() })
			store := stores.Accounts
			now := at(time.Now())
			ada := &repository.User{ID: uuid.New(), Username: "ada", DisplayName: "ada", PasswordHash: "h1", CreatedAt: now}
			if err := store.CreateUser(ctx, ada, repository.DefaultTreeID, repository.RoleOwner); err != nil {
				t.Fatalf("CreateUser: %v", err)
			}
			if err := store.CreateSession(ctx, &repository.Session{TokenHash: "s", UserID: ada.ID, CreatedAt: now, LastSeenAt: now}); err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
			endSessions := repository.Revocation{EndSessions: true}
			change := func(expect, hash, name string) repository.UserChange {
				return repository.UserChange{DisplayName: &name, PasswordHash: &hash, ExpectPasswordHash: &expect}
			}

			err := store.UpdateUser(ctx, ada.ID, change("stale", "h2", "Ada"), endSessions)
			if !errors.Is(err, repository.ErrPasswordHashChanged) {
				t.Fatalf("UpdateUser with a stale expected hash: err = %v, want ErrPasswordHashChanged", err)
			}
			if u, err := store.GetUser(ctx, ada.ID); err != nil || u.PasswordHash != "h1" || u.DisplayName != "ada" {
				t.Errorf("a refused UpdateUser changed the user: %+v, %v", u, err)
			}
			if _, err := store.GetSession(ctx, "s"); err != nil {
				t.Errorf("a refused UpdateUser ended a session: %v", err)
			}
			if err := store.UpdateUser(ctx, uuid.New(), change("h1", "h2", "x"), endSessions); !errors.Is(err, repository.ErrUserNotFound) {
				t.Errorf("UpdateUser of an unknown user: err = %v, want ErrUserNotFound", err)
			}

			if err := store.UpdateUser(ctx, ada.ID, change("h1", "h2", "Ada"), endSessions); err != nil {
				t.Fatalf("UpdateUser with the stored hash expected: %v", err)
			}
			if u, err := store.GetUser(ctx, ada.ID); err != nil || u.PasswordHash != "h2" || u.DisplayName != "Ada" {
				t.Errorf("after UpdateUser: %+v, %v; want hash h2 and name Ada", u, err)
			}
			if _, err := store.GetSession(ctx, "s"); !errors.Is(err, repository.ErrSessionNotFound) {
				t.Errorf("after UpdateUser ending sessions: GetSession err = %v, want ErrSessionNotFound", err)
			}

			// The last-owner guard still reports as itself with a matching hash.
			disable := true
			hash := "h2"
			if err := store.UpdateUser(ctx, ada.ID, repository.UserChange{Disabled: &disable, ExpectPasswordHash: &hash}, repository.Revocation{}); !errors.Is(err, repository.ErrLastOwner) {
				t.Errorf("disabling the last owner with the stored hash expected: err = %v, want ErrLastOwner", err)
			}
		})
	}
}
