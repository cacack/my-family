package storage

import (
	"context"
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
