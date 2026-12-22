package sqlite_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/geocode"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/sqlite"
)

// guardedStores are the account and geocode-cache stores of a new database
// file, guarded by its tree transactor as storage.OpenSQLite guards them.
type guardedStores struct {
	accounts   repository.AccountStore
	geocode    geocode.Store
	transactor *sqlite.TreeTransactor
}

func openGuarded(t *testing.T, wrap func(repository.AccountStore) repository.AccountStore) guardedStores {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tree.db")
	db, err := sqlite.OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	read, err := sqlite.NewReadModelStore(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.NewEventStore(db); err != nil {
		t.Fatal(err)
	}
	accounts, err := sqlite.NewAccountStore(db)
	if err != nil {
		t.Fatal(err)
	}
	cache, err := sqlite.NewGeocodeCacheStore(db)
	if err != nil {
		t.Fatal(err)
	}
	transactor := sqlite.NewTreeTransactor(path, read)
	var inner repository.AccountStore = accounts
	if wrap != nil {
		inner = wrap(accounts)
	}
	return guardedStores{accounts: transactor.GuardAccounts(inner), geocode: transactor.GuardGeocodeCache(cache), transactor: transactor}
}

// during runs fn inside a tree transaction of s, which then ends with end's
// result: nil commits it, an error rolls it back.
func (s guardedStores) during(t *testing.T, end error, fn func()) {
	t.Helper()
	err := s.transactor.InTreeTransaction(context.Background(), func(repository.TreeTx) error {
		fn()
		return end
	})
	if !errors.Is(err, end) {
		t.Fatalf("InTreeTransaction = %v, want %v", err, end)
	}
}

// TestGuardedAccounts_DuringTreeTransaction: while a tree transaction holds
// the database's write lock, every write to the guarded account store
// answers at once: refused with ErrImportStoring, skipped, or held and
// written once the transaction ends, committed or rolled back (#2196).
func TestGuardedAccounts_DuringTreeTransaction(t *testing.T) {
	for _, outcome := range []struct {
		name string
		end  error
	}{{"commit", nil}, {"rollback", errors.New("the import failed")}} {
		t.Run(outcome.name, func(t *testing.T) {
			s := openGuarded(t, nil)
			ctx := context.Background()
			now := time.Now().UTC().Truncate(time.Second)
			user := &repository.User{ID: uuid.New(), Username: "ada", DisplayName: "Ada", PasswordHash: "x", CreatedAt: now}
			if err := s.accounts.CreateUser(ctx, user, repository.DefaultTreeID, repository.RoleOwner); err != nil {
				t.Fatal(err)
			}
			if err := s.accounts.CreateSession(ctx, &repository.Session{TokenHash: "kept", UserID: user.ID, CreatedAt: now, LastSeenAt: now}); err != nil {
				t.Fatal(err)
			}
			if err := s.accounts.CreateSession(ctx, &repository.Session{TokenHash: "out", UserID: user.ID, CreatedAt: now, LastSeenAt: now}); err != nil {
				t.Fatal(err)
			}
			later := now.Add(time.Hour)
			refused := map[string]func() error{
				"SaveTreeSettings": func() error {
					return s.accounts.SaveTreeSettings(ctx, repository.DefaultTreeID, repository.DefaultTreeSettings())
				},
				"CreateUser": func() error {
					return s.accounts.CreateUser(ctx, &repository.User{ID: uuid.New(), Username: "bob", DisplayName: "Bob", PasswordHash: "x"}, repository.DefaultTreeID, repository.RoleViewer)
				},
				"CreateSession": func() error {
					return s.accounts.CreateSession(ctx, &repository.Session{TokenHash: "new", UserID: user.ID, CreatedAt: now, LastSeenAt: now})
				},
				"CreateAPIToken": func() error {
					return s.accounts.CreateAPIToken(ctx, &repository.APIToken{ID: uuid.New(), TokenHash: "t", UserID: user.ID, Name: "n", CreatedAt: now}, "kept", 10)
				},
				"DeleteAPIToken": func() error { _, err := s.accounts.DeleteAPIToken(ctx, user.ID, uuid.New()); return err },
				"SetMemberRole": func() error {
					return s.accounts.SetMemberRole(ctx, repository.DefaultTreeID, user.ID, repository.RoleOwner, repository.Revocation{})
				},
				"UpdateUser": func() error {
					name := "Ada King"
					return s.accounts.UpdateUser(ctx, user.ID, repository.UserChange{DisplayName: &name}, repository.Revocation{})
				},
				"CreateInvite": func() error {
					return s.accounts.CreateInvite(ctx, &repository.Invite{TokenHash: "i", TreeID: repository.DefaultTreeID, Role: repository.RoleViewer, CreatedBy: user.ID, CreatedAt: now, ExpiresAt: later})
				},
				"AcceptInvite": func() error {
					_, err := s.accounts.AcceptInvite(ctx, "i", now, &repository.User{ID: uuid.New(), Username: "cal", DisplayName: "Cal", PasswordHash: "x"})
					return err
				},
				"RevokeInvite": func() error { _, err := s.accounts.RevokeInvite(ctx, "i", now); return err },
				"CreatePasswordReset": func() error {
					return s.accounts.CreatePasswordReset(ctx, &repository.PasswordReset{TokenHash: "r", UserID: user.ID, CreatedBy: user.ID, CreatedAt: now, ExpiresAt: later})
				},
				"UsePasswordReset":    func() error { _, _, err := s.accounts.UsePasswordReset(ctx, "r", now, "y"); return err },
				"RevokePasswordReset": func() error { _, err := s.accounts.RevokePasswordReset(ctx, "r", now); return err },
			}
			skipped := map[string]func() error{
				"TouchSession":  func() error { return s.accounts.TouchSession(ctx, "kept", later) },
				"TouchAPIToken": func() error { return s.accounts.TouchAPIToken(ctx, "none", later) },
				"DeleteExpiredSessions": func() error {
					_, err := s.accounts.DeleteExpiredSessions(ctx, later.Add(time.Hour), later.Add(time.Hour))
					return err
				},
				"DeleteExpiredLinks":    func() error { _, err := s.accounts.DeleteExpiredLinks(ctx, later); return err },
				"DeleteAuthAuditBefore": func() error { _, err := s.accounts.DeleteAuthAuditBefore(ctx, later); return err },
				"SaveGeocodeAnswer":     func() error { return s.geocode.SaveGeocodeAnswer(ctx, "boston", []byte(`[]`), now) },
				"DeleteGeocodeAnswersBefore": func() error {
					return s.geocode.DeleteGeocodeAnswersBefore(ctx, later)
				},
			}

			s.during(t, outcome.end, func() {
				for name, write := range refused {
					start := time.Now()
					if err := write(); !errors.Is(err, repository.ErrImportStoring) {
						t.Errorf("%s = %v, want ErrImportStoring", name, err)
					}
					if took := time.Since(start); took > time.Second {
						t.Errorf("%s took %v, want at once", name, took)
					}
				}
				for name, write := range skipped {
					start := time.Now()
					if err := write(); err != nil {
						t.Errorf("%s = %v, want it skipped", name, err)
					}
					if took := time.Since(start); took > time.Second {
						t.Errorf("%s took %v, want at once", name, took)
					}
				}
				if err := s.accounts.AppendAuthAudit(ctx, &repository.AuthAuditEntry{At: now, Action: repository.AuthActionSignInFailed, Username: "ada"}); err != nil {
					t.Errorf("AppendAuthAudit = %v, want it held", err)
				}
				if err := s.accounts.DeleteSession(ctx, "out"); err != nil {
					t.Errorf("DeleteSession = %v, want it held", err)
				}
				if _, err := s.accounts.GetSession(ctx, "out"); !errors.Is(err, repository.ErrSessionNotFound) {
					t.Errorf("GetSession of the session signed out = %v, want ErrSessionNotFound", err)
				}
				if _, err := s.accounts.GetSession(ctx, "kept"); err != nil {
					t.Errorf("GetSession of another session = %v", err)
				}
			})

			entries, err := s.accounts.ListAuthAudit(ctx, 10, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Action != repository.AuthActionSignInFailed || !entries[0].At.Equal(now) {
				t.Errorf("audit log after the transaction = %+v, want the held failed sign-in at %v", entries, now)
			}
			if _, err := s.accounts.GetSession(ctx, "out"); !errors.Is(err, repository.ErrSessionNotFound) {
				t.Errorf("GetSession of the session signed out, after = %v, want ErrSessionNotFound", err)
			}
			if session, err := s.accounts.GetSession(ctx, "kept"); err != nil || !session.LastSeenAt.Equal(now) {
				t.Errorf("GetSession of the kept session = %+v, %v; want its touch skipped", session, err)
			}
			if _, ok, err := s.geocode.GeocodeAnswer(ctx, "boston", now.Add(-time.Hour)); ok || err != nil {
				t.Errorf("geocode answer saved during the transaction = %v, %v; want it skipped", ok, err)
			}
			// Each write runs again once the transaction ended. They run in no
			// set order, so a store error such as a session already removed
			// is no failure here.
			for _, writes := range []map[string]func() error{refused, skipped} {
				for name, write := range writes {
					if err := write(); errors.Is(err, repository.ErrImportStoring) {
						t.Errorf("%s after the transaction = %v", name, err)
					}
				}
			}
			if err := s.accounts.DeleteSession(ctx, "kept"); err != nil {
				t.Errorf("DeleteSession after the transaction = %v", err)
			}
			if _, err := s.accounts.GetSession(ctx, "kept"); !errors.Is(err, repository.ErrSessionNotFound) {
				t.Errorf("GetSession after DeleteSession = %v, want ErrSessionNotFound", err)
			}
		})
	}
}

// TestGuardedAccounts_HoldsAtMostMaxHeldWrites: once a tree transaction holds
// maxHeldWrites audit entries, the next is refused rather than held.
func TestGuardedAccounts_HoldsAtMostMaxHeldWrites(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 10,000 audit entries")
	}
	s := openGuarded(t, nil)
	ctx := context.Background()
	s.during(t, nil, func() {
		for i := range sqlite.MaxHeldWrites {
			if err := s.accounts.AppendAuthAudit(ctx, &repository.AuthAuditEntry{At: time.Now(), Action: repository.AuthActionSignInFailed}); err != nil {
				t.Fatalf("AppendAuthAudit %d = %v, want it held", i, err)
			}
		}
		if err := s.accounts.AppendAuthAudit(ctx, &repository.AuthAuditEntry{At: time.Now(), Action: repository.AuthActionSignInFailed}); !errors.Is(err, repository.ErrImportStoring) {
			t.Errorf("AppendAuthAudit past the limit = %v, want ErrImportStoring", err)
		}
	})
	if n, err := s.accounts.DeleteAuthAuditBefore(ctx, time.Now().Add(time.Hour)); err != nil || n != sqlite.MaxHeldWrites {
		t.Errorf("audit entries written after the transaction = %d, %v; want %d", n, err, sqlite.MaxHeldWrites)
	}
}

// failingSignOuts is an account store whose DeleteSession fails.
type failingSignOuts struct{ repository.AccountStore }

func (failingSignOuts) DeleteSession(context.Context, string) error {
	return errors.New("database is locked")
}

// TestGuardedAccounts_FailedHeldSignOutStaysSignedOut: a sign-out held during
// a tree transaction whose write then fails keeps its session from
// authenticating, since the caller was told it was signed out.
func TestGuardedAccounts_FailedHeldSignOutStaysSignedOut(t *testing.T) {
	s := openGuarded(t, func(inner repository.AccountStore) repository.AccountStore { return failingSignOuts{inner} })
	ctx := context.Background()
	now := time.Now().UTC()
	user := &repository.User{ID: uuid.New(), Username: "ada", DisplayName: "Ada", PasswordHash: "x", CreatedAt: now}
	if err := s.accounts.CreateUser(ctx, user, repository.DefaultTreeID, repository.RoleOwner); err != nil {
		t.Fatal(err)
	}
	for _, hash := range []string{"out", "kept"} {
		if err := s.accounts.CreateSession(ctx, &repository.Session{TokenHash: hash, UserID: user.ID, CreatedAt: now, LastSeenAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	s.during(t, nil, func() {
		if err := s.accounts.DeleteSession(ctx, "out"); err != nil {
			t.Errorf("DeleteSession = %v, want it held", err)
		}
	})
	if _, err := s.accounts.GetSession(ctx, "out"); !errors.Is(err, repository.ErrSessionNotFound) {
		t.Errorf("GetSession of the session whose held sign-out failed = %v, want ErrSessionNotFound", err)
	}
	if _, err := s.accounts.GetSession(ctx, "kept"); err != nil {
		t.Errorf("GetSession of another session = %v", err)
	}
}

// blockingInvites is an account store whose CreateInvite waits for release.
type blockingInvites struct {
	repository.AccountStore
	started, release chan struct{}
}

func (b *blockingInvites) CreateInvite(ctx context.Context, invite *repository.Invite) error {
	close(b.started)
	<-b.release
	return b.AccountStore.CreateInvite(ctx, invite)
}

// TestTreeTransactor_WaitsForGuardedWrites: a tree transaction begins only
// once the guarded writes already running have finished, so none of them
// waits for its write lock.
func TestTreeTransactor_WaitsForGuardedWrites(t *testing.T) {
	blocking := &blockingInvites{started: make(chan struct{}), release: make(chan struct{})}
	s := openGuarded(t, func(inner repository.AccountStore) repository.AccountStore {
		blocking.AccountStore = inner
		return blocking
	})
	ctx := context.Background()
	user := &repository.User{ID: uuid.New(), Username: "ada", DisplayName: "Ada", PasswordHash: "x"}
	if err := s.accounts.CreateUser(ctx, user, repository.DefaultTreeID, repository.RoleOwner); err != nil {
		t.Fatal(err)
	}
	invited := make(chan error)
	go func() {
		invited <- s.accounts.CreateInvite(ctx, &repository.Invite{TokenHash: "i", TreeID: repository.DefaultTreeID,
			Role: repository.RoleViewer, CreatedBy: user.ID, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)})
	}()
	<-blocking.started
	began := make(chan struct{})
	done := make(chan error)
	go func() {
		done <- s.transactor.InTreeTransaction(ctx, func(repository.TreeTx) error {
			close(began)
			return nil
		})
	}()
	select {
	case <-began:
		t.Fatal("the tree transaction began while a guarded write ran")
	case <-time.After(50 * time.Millisecond):
	}
	close(blocking.release)
	if err := <-invited; err != nil {
		t.Errorf("CreateInvite = %v", err)
	}
	if err := <-done; err != nil {
		t.Errorf("InTreeTransaction = %v", err)
	}
}
