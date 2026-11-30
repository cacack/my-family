package geocode

import (
	"container/list"
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// CacheRetention is how long a Store-backed Lookup serves an answer before it
// asks the provider again (#1874). Places rarely move, so a long retention
// keeps a repeated look-up-all run from re-sending names, as the Nominatim
// usage policy asks of bulk lookups; an answer older than this is not served,
// and is deleted when the next answer is saved.
const CacheRetention = 90 * 24 * time.Hour

// maxCacheEntries bounds the in-memory cache of a Lookup without a Store.
const maxCacheEntries = 1024

// cache keeps the answers a Lookup got, by folded place name.
type cache interface {
	get(ctx context.Context, key string) ([]Candidate, bool, error)
	put(ctx context.Context, key string, candidates []Candidate) error
}

// memoryCache is the cache of a Lookup without a Store. It holds at most max
// answers for the life of the process. When it is full, saving an answer
// evicts the least recently used one: the answer whose last save or hit is
// oldest.
type memoryCache struct {
	mu  sync.Mutex
	max int
	// order holds the entries most recently used first.
	order   *list.List
	entries map[string]*list.Element
}

type memoryEntry struct {
	key        string
	candidates []Candidate
}

func newMemoryCache(maxEntries int) *memoryCache {
	return &memoryCache{max: maxEntries, order: list.New(), entries: make(map[string]*list.Element)}
}

func (c *memoryCache) get(_ context.Context, key string) ([]Candidate, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return nil, false, nil
	}
	c.order.MoveToFront(el)
	return el.Value.(*memoryEntry).candidates, true, nil
}

func (c *memoryCache) put(_ context.Context, key string, candidates []Candidate) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		el.Value.(*memoryEntry).candidates = candidates
		c.order.MoveToFront(el)
		return nil
	}
	c.entries[key] = c.order.PushFront(&memoryEntry{key: key, candidates: candidates})
	if c.order.Len() > c.max {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.entries, oldest.Value.(*memoryEntry).key)
	}
	return nil
}

// Store keeps a Lookup's answers in the database, so they survive a restart
// and are not bounded by memory. An answer is opaque JSON to the store.
type Store interface {
	// GeocodeAnswer returns the answer saved for key at or after since.
	GeocodeAnswer(ctx context.Context, key string, since time.Time) (answer []byte, ok bool, err error)
	// SaveGeocodeAnswer saves answer for key at at, replacing any earlier one.
	SaveGeocodeAnswer(ctx context.Context, key string, answer []byte, at time.Time) error
	// DeleteGeocodeAnswersBefore deletes every answer saved before before.
	DeleteGeocodeAnswersBefore(ctx context.Context, before time.Time) error
}

// storeCache is the cache of a Lookup with a Store. It serves an answer for
// CacheRetention after it was saved.
type storeCache struct {
	store Store
	now   func() time.Time
}

func (c *storeCache) get(ctx context.Context, key string) ([]Candidate, bool, error) {
	answer, ok, err := c.store.GeocodeAnswer(ctx, key, c.now().Add(-CacheRetention))
	if err != nil || !ok {
		return nil, false, err
	}
	var candidates []Candidate
	if err := json.Unmarshal(answer, &candidates); err != nil {
		return nil, false, fmt.Errorf("decode cached geocoder answer: %w", err)
	}
	return candidates, true, nil
}

func (c *storeCache) put(ctx context.Context, key string, candidates []Candidate) error {
	answer, err := json.Marshal(candidates)
	if err != nil {
		return fmt.Errorf("encode geocoder answer: %w", err)
	}
	now := c.now()
	if err := c.store.SaveGeocodeAnswer(ctx, key, answer, now); err != nil {
		return err
	}
	return c.store.DeleteGeocodeAnswersBefore(ctx, now.Add(-CacheRetention))
}
