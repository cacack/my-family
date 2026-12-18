package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"

	"github.com/cacack/my-family/internal/repository"
)

// hashGate replaces the process-wide hashing cap for one test: slots slots,
// a short wait, and an argon2id that holds its slot until release is called.
type hashGate struct {
	inFlight, maxInFlight, runs atomic.Int32
	entered                     chan struct{}
	release                     func()
}

func capHashing(t *testing.T, slots int) *hashGate {
	t.Helper()
	g := &hashGate{entered: make(chan struct{}, 64)}
	open := make(chan struct{})
	g.release = sync.OnceFunc(func() { close(open) })
	oldSlots, oldWait, oldArgon2id := hashSlots, slotWait, argon2id
	hashSlots, slotWait = make(chan struct{}, slots), 50*time.Millisecond
	argon2id = func(password, salt []byte, passes, memory uint32, threads uint8, keyLen uint32) []byte {
		g.runs.Add(1)
		n := g.inFlight.Add(1)
		for {
			if m := g.maxInFlight.Load(); n <= m || g.maxInFlight.CompareAndSwap(m, n) {
				break
			}
		}
		g.entered <- struct{}{}
		<-open
		defer g.inFlight.Add(-1)
		return argon2.IDKey(password, salt, passes, memory, threads, keyLen)
	}
	t.Cleanup(func() {
		g.release()
		hashSlots, slotWait, argon2id = oldSlots, oldWait, oldArgon2id
	})
	return g
}

func TestHashCap_RefusesSignInsBeyondTheCap(t *testing.T) {
	svc, store, _ := newTestService(t)
	ctx := context.Background()
	hash, err := HashPassword(context.Background(), testPassword)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	const slots, attempts = 2, 5
	for i := range attempts {
		user := &repository.User{ID: uuid.New(), Username: fmt.Sprintf("user%d", i), DisplayName: "U", PasswordHash: hash}
		if err := store.CreateUser(ctx, user, repository.DefaultTreeID, repository.RoleViewer); err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
	}

	svc.dummyPasswordHash() // made outside the cap, before it is shrunk
	gate := capHashing(t, slots)
	results := make(chan error, attempts)
	for i := range attempts {
		go func() {
			_, _, err := svc.SignIn(ctx, fmt.Sprintf("user%d", i), testPassword, fmt.Sprintf("192.0.2.%d", i))
			results <- err
		}()
	}
	// The excess give up while the first slots are still held.
	for range attempts - slots {
		if err := <-results; !errors.Is(err, ErrBusy) {
			t.Fatalf("an excess sign-in: err = %v, want ErrBusy", err)
		}
	}
	gate.release()
	for range slots {
		if err := <-results; err != nil {
			t.Errorf("a sign-in holding a slot: err = %v, want nil", err)
		}
	}
	if got := gate.maxInFlight.Load(); got != slots {
		t.Errorf("at most %d verified at once, want %d", got, slots)
	}
	if got := gate.runs.Load(); got != slots {
		t.Errorf("argon2id ran %d times, want %d: a refused sign-in must not hash", got, slots)
	}

	// A refusal for being busy is not a failed attempt: the client and name
	// are not locked out by it.
	capHashing(t, 0)
	for range maxFailuresPerName + 1 {
		if _, _, err := svc.SignIn(ctx, "user0", testPassword, "192.0.2.0"); !errors.Is(err, ErrBusy) {
			t.Fatalf("SignIn with no slots: err = %v, want ErrBusy", err)
		}
	}
	capHashing(t, slots).release()
	if _, _, err := svc.SignIn(ctx, "user0", testPassword, "192.0.2.0"); err != nil {
		t.Errorf("SignIn after busy refusals: err = %v, want nil", err)
	}
}

func TestHashCap_SharedAcrossEndpoints(t *testing.T) {
	m := newManaged(t)
	ctx := context.Background()
	grace, _ := m.invite(t, "grace", repository.RoleViewer)
	reset, err := m.svc.IssuePasswordReset(ctx, m.by, grace.ID)
	if err != nil {
		t.Fatalf("IssuePasswordReset: %v", err)
	}
	link, err := m.svc.CreateInvite(ctx, m.by, repository.RoleViewer)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}

	m.svc.dummyPasswordHash()
	gate := capHashing(t, 1)
	accepted := make(chan error, 1)
	go func() {
		_, _, _, err := m.svc.AcceptInvite(ctx, link.Token, "hopper", "Hopper", testPassword, "")
		accepted <- err
	}()
	<-gate.entered // invite accept holds the only slot

	if _, _, err := m.svc.SignIn(ctx, "ada", testPassword, "192.0.2.8"); !errors.Is(err, ErrBusy) {
		t.Errorf("SignIn while invite accept hashes: err = %v, want ErrBusy", err)
	}
	if err := m.svc.ResetPassword(ctx, reset.Token, "a brand new password", "192.0.2.8"); !errors.Is(err, ErrBusy) {
		t.Errorf("ResetPassword while invite accept hashes: err = %v, want ErrBusy", err)
	}
	newPassword := "another new password"
	if _, err := m.svc.UpdateAccount(ctx, m.by, "", AccountChange{CurrentPassword: testPassword, NewPassword: &newPassword}); !errors.Is(err, ErrBusy) {
		t.Errorf("UpdateAccount while invite accept hashes: err = %v, want ErrBusy", err)
	}

	gate.release()
	if err := <-accepted; err != nil {
		t.Errorf("AcceptInvite holding the slot: err = %v, want nil", err)
	}
	if got := gate.runs.Load(); got != 1 {
		t.Errorf("argon2id ran %d times, want 1: refused calls must not hash", got)
	}
	// The refused reset link is still usable.
	if err := m.svc.ResetPassword(ctx, reset.Token, "a brand new password", "192.0.2.8"); err != nil {
		t.Errorf("ResetPassword once a slot is free: err = %v, want nil", err)
	}
}

func TestHashCap_SetupRefusedWhenBusy(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	token, err := svc.SetupToken(ctx)
	if err != nil {
		t.Fatalf("SetupToken: %v", err)
	}
	capHashing(t, 0)
	if _, _, err := svc.CompleteSetup(ctx, token, "ada", "Ada", testPassword, "192.0.2.1"); !errors.Is(err, ErrBusy) {
		t.Fatalf("CompleteSetup with no slots: err = %v, want ErrBusy", err)
	}
	capHashing(t, 1).release()
	if _, _, err := svc.CompleteSetup(ctx, token, "ada", "Ada", testPassword, "192.0.2.1"); err != nil {
		t.Errorf("CompleteSetup once a slot is free: err = %v, want nil", err)
	}
}

func TestHashCap_CancelledRequestStopsWaiting(t *testing.T) {
	hash, err := HashPassword(context.Background(), testPassword)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	gate := capHashing(t, 2)
	slotWait = time.Minute // only the cancellation can end the wait
	release := HoldHashSlots()
	defer release()

	ctx, cancel := context.WithCancel(context.Background())
	results := make(chan error, 2)
	go func() {
		_, err := VerifyPassword(ctx, testPassword, hash)
		results <- err
	}()
	go func() {
		_, err := HashPassword(ctx, testPassword)
		results <- err
	}()
	cancel()
	for range 2 {
		select {
		case err := <-results:
			if !errors.Is(err, ErrBusy) || !errors.Is(err, context.Canceled) {
				t.Errorf("a hashing call whose request ended: err = %v, want ErrBusy wrapping context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a hashing call kept waiting for a slot after its request ended")
		}
	}
	if got := gate.runs.Load(); got != 0 {
		t.Errorf("argon2id ran %d times, want 0: a cancelled call must not hash", got)
	}

	release()
	gate.release()
	if _, err := VerifyPassword(context.Background(), testPassword, hash); err != nil {
		t.Errorf("VerifyPassword once the slots are given back: err = %v, want nil", err)
	}
}

func TestRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want time.Duration
	}{
		{ErrBusy, hashSlotWait},
		{fmt.Errorf("%w: %w", ErrBusy, context.Canceled), hashSlotWait},
		{ErrRateLimited, limitWindow},
		{ErrInvalidCredentials, 0},
		{nil, 0},
	} {
		if got := RetryAfter(tc.err); got != tc.want {
			t.Errorf("RetryAfter(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestArgonBounds_CoverCurrentSettings(t *testing.T) {
	if argonMemoryKiB > maxArgonMemoryKiB || argonTime > maxArgonTime || argonThreads > maxArgonThreads {
		t.Errorf("argon2id settings m=%d,t=%d,p=%d exceed bounds m=%d,t=%d,p=%d; hashes written now would not verify",
			argonMemoryKiB, argonTime, argonThreads, maxArgonMemoryKiB, maxArgonTime, maxArgonThreads)
	}
	if argonKeyLen > maxArgonKeyLen || argonSaltLen > maxArgonSaltLen {
		t.Errorf("argon2id key %d and salt %d bytes exceed bounds %d and %d; hashes written now would not verify",
			argonKeyLen, argonSaltLen, maxArgonKeyLen, maxArgonSaltLen)
	}
}

func TestVerifyPassword_RejectsSettingsOutsideBounds(t *testing.T) {
	var runs atomic.Int32
	oldArgon2id := argon2id
	argon2id = func(password, salt []byte, passes, memory uint32, threads uint8, keyLen uint32) []byte {
		runs.Add(1)
		return oldArgon2id(password, salt, passes, memory, threads, keyLen)
	}
	t.Cleanup(func() { argon2id = oldArgon2id })

	salt := b64.EncodeToString(make([]byte, argonSaltLen))
	key := b64.EncodeToString(make([]byte, argonKeyLen))
	tests := []struct {
		name                    string
		memory, passes, threads int
		salt, key               string
	}{
		{"memory", maxArgonMemoryKiB + 1, argonTime, argonThreads, salt, key},
		{"no memory", 0, argonTime, argonThreads, salt, key},
		{"memory below RFC 9106's least", minArgonMemoryKiBPerThread*argonThreads - 1, argonTime, argonThreads, salt, key},
		{"time", argonMemoryKiB, maxArgonTime + 1, argonThreads, salt, key},
		{"threads", argonMemoryKiB, argonTime, maxArgonThreads + 1, salt, key},
		{"salt", argonMemoryKiB, argonTime, argonThreads, b64.EncodeToString(make([]byte, maxArgonSaltLen+1)), key},
		{"key", argonMemoryKiB, argonTime, argonThreads, salt, b64.EncodeToString(make([]byte, maxArgonKeyLen+1))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hash := fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", tt.memory, tt.passes, tt.threads, tt.salt, tt.key)
			before := runs.Load()
			if ok, err := VerifyPassword(context.Background(), "x", hash); !errors.Is(err, errMalformedHash) || ok {
				t.Errorf("VerifyPassword(%q) = %v, %v; want errMalformedHash", hash, ok, err)
			}
			if runs.Load() != before {
				t.Error("argon2id ran for a hash outside the bounds")
			}
		})
	}

	hash, err := HashPassword(context.Background(), testPassword)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if ok, err := VerifyPassword(context.Background(), testPassword, hash); err != nil || !ok {
		t.Errorf("VerifyPassword(HashPassword hash) = %v, %v; want true", ok, err)
	}
}

// A call whose request has already ended does not hash even when a slot is
// free: select picks at random between a free slot and a done context, so
// cappedKey checks again once it holds the slot.
func TestHashCap_CancelledRequestWithAFreeSlot(t *testing.T) {
	gate := capHashing(t, 1)
	gate.release()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 200 {
		if _, err := HashPassword(ctx, testPassword); !errors.Is(err, ErrBusy) || !errors.Is(err, context.Canceled) {
			t.Fatalf("HashPassword with an ended request: err = %v, want ErrBusy wrapping context.Canceled", err)
		}
	}
	if got := gate.runs.Load(); got != 0 {
		t.Errorf("argon2id ran %d times, want 0", got)
	}
}
