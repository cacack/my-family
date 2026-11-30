package geocode

import "time"

// MaxCacheEntries exposes the in-memory cache bound to the external tests.
const MaxCacheEntries = maxCacheEntries

// WithCacheEntries bounds the in-memory cache at n answers instead.
func WithCacheEntries(n int) Option {
	return func(l *Lookup) { l.cache = newMemoryCache(n) }
}

// WithClock makes a Lookup given WithStore earlier read the time from now.
func WithClock(now func() time.Time) Option {
	return func(l *Lookup) { l.cache.(*storeCache).now = now }
}
