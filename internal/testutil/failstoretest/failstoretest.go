// Package failstoretest provides an event store that fails its Nth append,
// for failure-injection tests (#1957): a command that fails partway must
// leave nothing behind.
package failstoretest

import (
	"context"
	"errors"
	"sync"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// ErrInjected is the error the armed append returns.
var ErrInjected = errors.New("failstoretest: injected append failure")

// Store wraps an EventStore and fails the Nth append after FailAt(n). Every
// Append or AppendStreams call is one append (one transaction), so a command
// that writes several streams in one AppendStreams call counts once. The
// failing append reaches the wrapped store not at all.
type Store struct {
	repository.EventStore

	mu      sync.Mutex
	failAt  int
	calls   int
	fired   bool
	written [][]repository.StreamAppend
}

// New wraps inner. The store does not fail until FailAt arms it.
func New(inner repository.EventStore) *Store {
	return &Store{EventStore: inner}
}

// FailAt arms the store to fail the nth append from now (n >= 1), and clears
// the count, the fired flag and the record of what was written. n = 0
// disarms it.
func (s *Store) FailAt(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failAt, s.calls, s.fired, s.written = n, 0, false, nil
}

// Fired reports whether the armed append was reached.
func (s *Store) Fired() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fired
}

// Calls returns the appends made since FailAt, the failed one included.
func (s *Store) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// Written returns the appends since FailAt that reached the wrapped store,
// one entry per call, in call order. Each was stored unless the wrapped
// store refused it.
func (s *Store) Written() [][]repository.StreamAppend {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]repository.StreamAppend(nil), s.written...)
}

// intercept counts one append and reports whether it is the armed one.
func (s *Store) intercept(appends []repository.StreamAppend) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.failAt > 0 && s.calls == s.failAt {
		s.fired = true
		return ErrInjected
	}
	s.written = append(s.written, appends)
	return nil
}

// Append fails if it is the armed append, else delegates.
func (s *Store) Append(ctx context.Context, streamID uuid.UUID, streamType string, events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	if err := s.intercept([]repository.StreamAppend{{
		StreamID: streamID, StreamType: streamType, Events: events, ExpectedVersion: expectedVersion, Scope: scope,
	}}); err != nil {
		return err
	}
	return s.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

// AppendStreams fails if it is the armed append, else delegates.
func (s *Store) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	if err := s.intercept(appends); err != nil {
		return err
	}
	return s.EventStore.AppendStreams(ctx, appends, opts...)
}
