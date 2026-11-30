package geocode_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/cacack/my-family/internal/geocode"
)

// countingProvider answers every name with one candidate and counts the
// requests it gets per name.
type countingProvider struct {
	mu       sync.Mutex
	requests map[string]int
}

func newCountingProvider() *countingProvider {
	return &countingProvider{requests: map[string]int{}}
}

func (p *countingProvider) Search(_ context.Context, query string, _ int) ([]geocode.Candidate, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests[query]++
	return []geocode.Candidate{{DisplayName: query, Latitude: 1, Longitude: 2, Query: query, Provider: "Fake"}}, nil
}

func (p *countingProvider) count(name string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests[name]
}

// memoryStore is a geocode.Store in a map.
type memoryStore struct {
	mu      sync.Mutex
	answers map[string]storedAnswer
	failGet error
	failPut error
}

type storedAnswer struct {
	answer []byte
	at     time.Time
}

func newMemoryStore() *memoryStore { return &memoryStore{answers: map[string]storedAnswer{}} }

func (s *memoryStore) GeocodeAnswer(_ context.Context, key string, since time.Time) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failGet != nil {
		return nil, false, s.failGet
	}
	a, ok := s.answers[key]
	if !ok || a.at.Before(since) {
		return nil, false, nil
	}
	return a.answer, true, nil
}

func (s *memoryStore) SaveGeocodeAnswer(_ context.Context, key string, answer []byte, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failPut != nil {
		return s.failPut
	}
	s.answers[key] = storedAnswer{answer: answer, at: at}
	return nil
}

func (s *memoryStore) DeleteGeocodeAnswersBefore(_ context.Context, before time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, a := range s.answers {
		if a.at.Before(before) {
			delete(s.answers, key)
		}
	}
	return nil
}

func (s *memoryStore) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.answers)
}

func fastLookup(p geocode.Provider, opts ...geocode.Option) *geocode.Lookup {
	return geocode.NewLookup(p, append([]geocode.Option{geocode.WithInterval(time.Nanosecond)}, opts...)...)
}

func name(i int) string { return fmt.Sprintf("Place %d", i) }

// TestLookup_RepeatedRunPastTheCacheBoundSendsNoNameTwice is the #1874
// scenario: a look-up-all run over more names than the in-memory bound N,
// then a second run over the first N. With a Store every answer is retained
// for CacheRetention, so the second run sends nothing.
func TestLookup_RepeatedRunPastTheCacheBoundSendsNoNameTwice(t *testing.T) {
	ctx := context.Background()
	p := newCountingProvider()
	l := fastLookup(p, geocode.WithStore(newMemoryStore()))
	n := geocode.MaxCacheEntries
	for i := range n + 1 {
		if _, err := l.Search(ctx, name(i)); err != nil {
			t.Fatalf("Search(%q): %v", name(i), err)
		}
	}
	for i := range n {
		got, err := l.Search(ctx, name(i))
		if err != nil {
			t.Fatalf("second Search(%q): %v", name(i), err)
		}
		if len(got) != 1 || got[0].DisplayName != name(i) {
			t.Fatalf("second Search(%q) = %+v, want the first answer", name(i), got)
		}
	}
	for i := range n + 1 {
		if c := p.count(name(i)); c != 1 {
			t.Errorf("provider got %q %d times, want 1", name(i), c)
		}
	}
}

// TestLookup_MemoryCacheEvictsLeastRecentlyUsed pins the in-memory cache's
// eviction: a full cache forgets the answer whose last use is oldest.
func TestLookup_MemoryCacheEvictsLeastRecentlyUsed(t *testing.T) {
	ctx := context.Background()
	p := newCountingProvider()
	l := fastLookup(p, geocode.WithCacheEntries(3))
	for _, n := range []string{"A", "B", "C", "A", "D"} { // A is used again, so B is oldest when D arrives
		if _, err := l.Search(ctx, n); err != nil {
			t.Fatalf("Search(%q): %v", n, err)
		}
	}
	for _, n := range []string{"A", "C", "D", "B"} {
		if _, err := l.Search(ctx, n); err != nil {
			t.Fatalf("Search(%q): %v", n, err)
		}
	}
	want := map[string]int{"A": 1, "C": 1, "D": 1, "B": 2}
	for n, c := range want {
		if got := p.count(n); got != c {
			t.Errorf("provider got %q %d times, want %d", n, got, c)
		}
	}
}

func TestLookup_StoreRetention(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	p := newCountingProvider()
	store := newMemoryStore()
	l := fastLookup(p, geocode.WithStore(store), geocode.WithClock(clock))
	if _, err := l.Search(ctx, "A"); err != nil {
		t.Fatalf("Search(A): %v", err)
	}

	now = now.Add(geocode.CacheRetention)
	if _, err := l.Search(ctx, "a"); err != nil {
		t.Fatalf("Search(a) at the end of retention: %v", err)
	}
	if c := p.count("A"); c != 1 {
		t.Errorf("provider got A %d times within retention, want 1", c)
	}

	now = now.Add(time.Nanosecond)
	if _, err := l.Search(ctx, "B"); err != nil {
		t.Fatalf("Search(B): %v", err)
	}
	// Saving B deleted A's answer, now past retention.
	if store.len() != 1 {
		t.Errorf("store holds %d answers, want 1 once A expired", store.len())
	}
	if _, err := l.Search(ctx, "A"); err != nil {
		t.Fatalf("Search(A) after retention: %v", err)
	}
	if c := p.count("A"); c != 2 {
		t.Errorf("provider got A %d times, want 2 once its answer expired", c)
	}
}

func TestLookup_StoreKeepsEmptyAnswer(t *testing.T) {
	ctx := context.Background()
	p := &emptyProvider{}
	l := fastLookup(p, geocode.WithStore(newMemoryStore()))
	for range 2 {
		got, err := l.Search(ctx, "Nowhere")
		if err != nil || len(got) != 0 {
			t.Fatalf("Search = %v, %v; want no candidates", got, err)
		}
	}
	if p.calls != 1 {
		t.Errorf("provider calls = %d, want 1", p.calls)
	}
}

type emptyProvider struct{ calls int }

func (p *emptyProvider) Search(context.Context, string, int) ([]geocode.Candidate, error) {
	p.calls++
	return []geocode.Candidate{}, nil
}

// TestLookup_StoreErrors checks the cache is best-effort: a store that fails
// or holds an unreadable answer degrades to a provider lookup, never to a
// failed Search.
func TestLookup_StoreErrors(t *testing.T) {
	boom := errors.New("boom")
	ctx := context.Background()

	t.Run("read", func(t *testing.T) {
		p := newCountingProvider()
		store := newMemoryStore()
		store.failGet = boom
		got, err := fastLookup(p, geocode.WithStore(store)).Search(ctx, "A")
		if err != nil || len(got) != 1 {
			t.Fatalf("Search = %v, %v; want one candidate", got, err)
		}
		if p.count("A") != 1 {
			t.Errorf("provider requests = %d, want 1", p.count("A"))
		}
	})
	t.Run("write", func(t *testing.T) {
		p := newCountingProvider()
		store := newMemoryStore()
		store.failPut = boom
		got, err := fastLookup(p, geocode.WithStore(store)).Search(ctx, "A")
		if err != nil || len(got) != 1 {
			t.Fatalf("Search = %v, %v; want one candidate", got, err)
		}
	})
	t.Run("corrupt answer", func(t *testing.T) {
		p := newCountingProvider()
		store := newMemoryStore()
		store.answers["a"] = storedAnswer{answer: []byte("not json"), at: time.Now()}
		lookup := fastLookup(p, geocode.WithStore(store))
		for i := 0; i < 2; i++ {
			if got, err := lookup.Search(ctx, "A"); err != nil || len(got) != 1 {
				t.Fatalf("Search %d = %v, %v; want one candidate", i, got, err)
			}
		}
		// The provider's answer replaced the unreadable one.
		if p.count("A") != 1 {
			t.Errorf("provider requests = %d, want 1", p.count("A"))
		}
	})
}
