package sqlite

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/geocode"
	"github.com/cacack/my-family/internal/repository"
)

// maxHeldWrites bounds the writes an importLock holds during one tree
// transaction, so a flood of failed sign-ins cannot grow them without limit.
const maxHeldWrites = 10_000

// importLock lets the writes made beside the tree give way to a tree
// transaction (ADR-018 §3). SQLite takes one writer at a time and a tree
// transaction holds the write lock from its BEGIN IMMEDIATE to its end, so a
// write on the server's connection meanwhile would wait out the busy timeout
// on that one connection, stalling every request, and then fail. While a tree
// transaction runs, or waits for the writes already running to finish, the
// stores a TreeTransactor guards answer at once instead:
//
//   - a write a request asked for is refused with
//     repository.ErrImportStoring;
//   - housekeeping that a later request redoes is skipped: session and API
//     token touches, the prune of expired rows and the geocode cache's saves;
//   - auth audit entries and sign-outs are held in memory and written once
//     the transaction ends, whether it commits or rolls back. A held
//     sign-out's session is already gone to GetSession, and stays gone to it
//     should its held write fail.
type importLock struct {
	// tx admits one tree transaction at a time, from begin to end.
	tx sync.Mutex
	// writes is held shared by each guarded write that runs, and
	// exclusively by a tree transaction, which so waits for them.
	writes sync.RWMutex

	mu      sync.Mutex
	storing bool
	held    []heldWrite
	// signOuts are the sessions a held sign-out removes, kept past end for
	// one whose write failed, so a sign-out answered as done stays done.
	signOuts map[string]bool
}

// heldWrite is a write held until the tree transaction ends; signOut, when
// not "", is the session it removes.
type heldWrite struct {
	write   func(context.Context) error
	signOut string
}

// begin marks a tree transaction as storing, so guarded writes stop
// starting, and waits for those already running.
func (l *importLock) begin() {
	l.tx.Lock()
	l.mu.Lock()
	l.storing = true
	l.mu.Unlock()
	l.writes.Lock()
}

// end runs the held writes, the ones held while it runs included, and then
// lets guarded writes run again. A sign-out whose write failed keeps its
// session hidden from GetSession.
func (l *importLock) end() {
	defer l.tx.Unlock()
	l.writes.Unlock()
	ctx := context.Background()
	var signedOut []string
	for {
		l.mu.Lock()
		for _, tokenHash := range signedOut {
			delete(l.signOuts, tokenHash)
		}
		held := l.held
		l.held = nil
		if len(held) == 0 {
			l.storing = false
			l.mu.Unlock()
			return
		}
		l.mu.Unlock()
		signedOut = signedOut[:0]
		for _, h := range held {
			if err := h.write(ctx); err != nil {
				slog.Error("sqlite: a write held during an import failed", "error", err, "sign_out", h.signOut != "")
				continue
			}
			if h.signOut != "" {
				signedOut = append(signedOut, h.signOut)
			}
		}
	}
}

// start reports whether a guarded write may run now. When it may, the caller
// runs it and then calls done.
func (l *importLock) start() (done func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.storing {
		return nil, false
	}
	l.writes.RLock()
	return l.writes.RUnlock, true
}

// write runs fn, or refuses it with repository.ErrImportStoring.
func (l *importLock) write(fn func() error) error {
	done, ok := l.start()
	if !ok {
		return repository.ErrImportStoring
	}
	defer done()
	return fn()
}

// skippable runs fn, or skips it and returns nil.
func (l *importLock) skippable(fn func() error) error {
	done, ok := l.start()
	if !ok {
		return nil
	}
	defer done()
	return fn()
}

// writeOrHold runs write now, or holds it to run once the tree transaction
// ends; signOut, when not "", is the session a held write removes. It refuses
// with repository.ErrImportStoring when it already holds maxHeldWrites.
func (l *importLock) writeOrHold(ctx context.Context, write func(context.Context) error, signOut string) error {
	l.mu.Lock()
	if l.storing {
		defer l.mu.Unlock()
		if len(l.held) >= maxHeldWrites {
			return repository.ErrImportStoring
		}
		l.held = append(l.held, heldWrite{write: write, signOut: signOut})
		if signOut != "" {
			if l.signOuts == nil {
				l.signOuts = make(map[string]bool)
			}
			l.signOuts[signOut] = true
		}
		return nil
	}
	l.writes.RLock()
	l.mu.Unlock()
	defer l.writes.RUnlock()
	return write(ctx)
}

// signedOut reports whether a held sign-out removes the session tokenHash.
func (l *importLock) signedOut(tokenHash string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.signOuts[tokenHash]
}

// GuardAccounts returns accounts, a store on t's database file, made to give
// way to t's transactions as importLock describes. Every write method of
// repository.AccountStore is guarded here; its reads pass through.
// TestGuardedAccounts_GuardsEveryWrite fails on a write method left unguarded.
func (t *TreeTransactor) GuardAccounts(accounts repository.AccountStore) repository.AccountStore {
	return &guardedAccounts{AccountStore: accounts, lock: &t.lock}
}

// GuardGeocodeCache returns cache, a store on t's database file, whose saves
// and deletes are skipped while t's transaction runs: an answer not cached is
// asked of the geocoder again later.
func (t *TreeTransactor) GuardGeocodeCache(cache geocode.Store) geocode.Store {
	return &guardedGeocodeCache{Store: cache, lock: &t.lock}
}

type guardedAccounts struct {
	repository.AccountStore
	lock *importLock
}

func (g *guardedAccounts) SaveTreeSettings(ctx context.Context, treeID uuid.UUID, settings repository.TreeSettings) error {
	return g.lock.write(func() error { return g.AccountStore.SaveTreeSettings(ctx, treeID, settings) })
}

func (g *guardedAccounts) CreateUser(ctx context.Context, user *repository.User, treeID uuid.UUID, role repository.Role) error {
	return g.lock.write(func() error { return g.AccountStore.CreateUser(ctx, user, treeID, role) })
}

func (g *guardedAccounts) CreateSession(ctx context.Context, session *repository.Session) error {
	return g.lock.write(func() error { return g.AccountStore.CreateSession(ctx, session) })
}

// GetSession does not return a session a held sign-out removes.
func (g *guardedAccounts) GetSession(ctx context.Context, tokenHash string) (*repository.Session, error) {
	if g.lock.signedOut(tokenHash) {
		return nil, repository.ErrSessionNotFound
	}
	return g.AccountStore.GetSession(ctx, tokenHash)
}

func (g *guardedAccounts) TouchSession(ctx context.Context, tokenHash string, lastSeen time.Time) error {
	return g.lock.skippable(func() error { return g.AccountStore.TouchSession(ctx, tokenHash, lastSeen) })
}

// DeleteSession removes the session at once, or holds its removal.
func (g *guardedAccounts) DeleteSession(ctx context.Context, tokenHash string) error {
	return g.lock.writeOrHold(ctx, func(ctx context.Context) error {
		return g.AccountStore.DeleteSession(ctx, tokenHash)
	}, tokenHash)
}

func (g *guardedAccounts) DeleteExpiredSessions(ctx context.Context, idleBefore, createdBefore time.Time) (n int, err error) {
	err = g.lock.skippable(func() error {
		n, err = g.AccountStore.DeleteExpiredSessions(ctx, idleBefore, createdBefore)
		return err
	})
	return n, err
}

func (g *guardedAccounts) CreateAPIToken(ctx context.Context, token *repository.APIToken, sessionHash string, limit int) error {
	return g.lock.write(func() error { return g.AccountStore.CreateAPIToken(ctx, token, sessionHash, limit) })
}

func (g *guardedAccounts) TouchAPIToken(ctx context.Context, tokenHash string, lastUsed time.Time) error {
	return g.lock.skippable(func() error { return g.AccountStore.TouchAPIToken(ctx, tokenHash, lastUsed) })
}

func (g *guardedAccounts) DeleteAPIToken(ctx context.Context, userID, id uuid.UUID) (token *repository.APIToken, err error) {
	err = g.lock.write(func() error {
		token, err = g.AccountStore.DeleteAPIToken(ctx, userID, id)
		return err
	})
	return token, err
}

func (g *guardedAccounts) SetMemberRole(ctx context.Context, treeID, userID uuid.UUID, role repository.Role, revoke repository.Revocation) error {
	return g.lock.write(func() error { return g.AccountStore.SetMemberRole(ctx, treeID, userID, role, revoke) })
}

func (g *guardedAccounts) UpdateUser(ctx context.Context, id uuid.UUID, change repository.UserChange, revoke repository.Revocation) error {
	return g.lock.write(func() error { return g.AccountStore.UpdateUser(ctx, id, change, revoke) })
}

func (g *guardedAccounts) CreateInvite(ctx context.Context, invite *repository.Invite) error {
	return g.lock.write(func() error { return g.AccountStore.CreateInvite(ctx, invite) })
}

func (g *guardedAccounts) AcceptInvite(ctx context.Context, tokenHash string, now time.Time, user *repository.User) (invite *repository.Invite, err error) {
	err = g.lock.write(func() error {
		invite, err = g.AccountStore.AcceptInvite(ctx, tokenHash, now, user)
		return err
	})
	return invite, err
}

func (g *guardedAccounts) RevokeInvite(ctx context.Context, tokenHash string, now time.Time) (invite *repository.Invite, err error) {
	err = g.lock.write(func() error {
		invite, err = g.AccountStore.RevokeInvite(ctx, tokenHash, now)
		return err
	})
	return invite, err
}

func (g *guardedAccounts) DeleteExpiredLinks(ctx context.Context, now time.Time) (n int, err error) {
	err = g.lock.skippable(func() error {
		n, err = g.AccountStore.DeleteExpiredLinks(ctx, now)
		return err
	})
	return n, err
}

func (g *guardedAccounts) CreatePasswordReset(ctx context.Context, reset *repository.PasswordReset) error {
	return g.lock.write(func() error { return g.AccountStore.CreatePasswordReset(ctx, reset) })
}

func (g *guardedAccounts) UsePasswordReset(ctx context.Context, tokenHash string, now time.Time, passwordHash string) (userID uuid.UUID, tokens []repository.APIToken, err error) {
	err = g.lock.write(func() error {
		userID, tokens, err = g.AccountStore.UsePasswordReset(ctx, tokenHash, now, passwordHash)
		return err
	})
	return userID, tokens, err
}

func (g *guardedAccounts) RevokePasswordReset(ctx context.Context, tokenHash string, now time.Time) (reset *repository.PasswordReset, err error) {
	err = g.lock.write(func() error {
		reset, err = g.AccountStore.RevokePasswordReset(ctx, tokenHash, now)
		return err
	})
	return reset, err
}

// AppendAuthAudit appends entry at once, or holds a copy of it.
func (g *guardedAccounts) AppendAuthAudit(ctx context.Context, entry *repository.AuthAuditEntry) error {
	held := *entry
	return g.lock.writeOrHold(ctx, func(ctx context.Context) error {
		return g.AccountStore.AppendAuthAudit(ctx, &held)
	}, "")
}

func (g *guardedAccounts) DeleteAuthAuditBefore(ctx context.Context, before time.Time) (n int, err error) {
	err = g.lock.skippable(func() error {
		n, err = g.AccountStore.DeleteAuthAuditBefore(ctx, before)
		return err
	})
	return n, err
}

type guardedGeocodeCache struct {
	geocode.Store
	lock *importLock
}

func (g *guardedGeocodeCache) SaveGeocodeAnswer(ctx context.Context, key string, answer []byte, at time.Time) error {
	return g.lock.skippable(func() error { return g.Store.SaveGeocodeAnswer(ctx, key, answer, at) })
}

func (g *guardedGeocodeCache) DeleteGeocodeAnswersBefore(ctx context.Context, before time.Time) error {
	return g.lock.skippable(func() error { return g.Store.DeleteGeocodeAnswersBefore(ctx, before) })
}
