package storage

import (
	"bytes"
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cacack/my-family/internal/geocode"
	"github.com/cacack/my-family/internal/testutil/pgtest"
)

// reopenableBackends open a database and can open the same one again, as a
// server restart does.
func reopenableBackends() map[Backend]func(t *testing.T) func(t *testing.T) *Stores {
	return map[Backend]func(t *testing.T) func(t *testing.T) *Stores{
		BackendSQLite: func(t *testing.T) func(t *testing.T) *Stores {
			path := filepath.Join(t.TempDir(), "myfamily.db")
			return func(t *testing.T) *Stores {
				stores, err := OpenSQLite(path, AccessServe)
				if err != nil {
					t.Fatalf("OpenSQLite: %v", err)
				}
				return stores
			}
		},
		BackendPostgres: func(t *testing.T) func(t *testing.T) *Stores {
			url := pgtest.NewDatabase(t)
			return func(t *testing.T) *Stores {
				stores, err := OpenPostgres(url, AccessServe)
				if err != nil {
					t.Fatalf("OpenPostgres: %v", err)
				}
				return stores
			}
		},
	}
}

// countingProvider answers every name with one candidate and counts requests.
type countingProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *countingProvider) Search(_ context.Context, query string, _ int) ([]geocode.Candidate, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return []geocode.Candidate{{DisplayName: query + ", Earth", Latitude: 42.36, Longitude: -71.06, Query: query,
		Provider: "Fake", Attribution: "Fake data"}}, nil
}

// TestGeocodeCache_SurvivesRestart is #1874's restart criterion: a Lookup over
// a reopened database answers a name looked up before the restart without
// asking the provider.
func TestGeocodeCache_SurvivesRestart(t *testing.T) {
	for backend, database := range reopenableBackends() {
		t.Run(string(backend), func(t *testing.T) {
			ctx := context.Background()
			open := database(t)

			first := open(t)
			before := &countingProvider{}
			want, err := geocode.NewLookup(before, geocode.WithStore(first.GeocodeCache)).Search(ctx, "Boston, MA")
			if err != nil {
				t.Fatalf("Search before restart: %v", err)
			}
			if err := first.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}

			second := open(t)
			t.Cleanup(func() { _ = second.Close() })
			after := &countingProvider{}
			got, err := geocode.NewLookup(after, geocode.WithStore(second.GeocodeCache)).Search(ctx, "boston,  ma")
			if err != nil {
				t.Fatalf("Search after restart: %v", err)
			}
			if after.calls != 0 {
				t.Errorf("provider calls after restart = %d, want 0", after.calls)
			}
			if len(got) != 1 || got[0] != want[0] {
				t.Errorf("Search after restart = %+v, want %+v", got, want)
			}
		})
	}
}

func TestGeocodeCacheStore_Contract(t *testing.T) {
	for backend, database := range reopenableBackends() {
		t.Run(string(backend), func(t *testing.T) {
			ctx := context.Background()
			stores := database(t)(t)
			t.Cleanup(func() { _ = stores.Close() })
			store := stores.GeocodeCache
			// Not UTC, to pin that times compare as instants.
			t0 := time.Date(2026, 3, 1, 12, 0, 0, 0, time.FixedZone("EST", -5*3600))
			t1 := t0.Add(time.Hour)

			if _, ok, err := store.GeocodeAnswer(ctx, "boston", t0); err != nil || ok {
				t.Fatalf("GeocodeAnswer before any save = %v, %v; want none", ok, err)
			}
			if err := store.SaveGeocodeAnswer(ctx, "boston", []byte(`[1]`), t0); err != nil {
				t.Fatalf("SaveGeocodeAnswer: %v", err)
			}
			if got, ok, err := store.GeocodeAnswer(ctx, "boston", t0.UTC()); err != nil || !ok || !bytes.Equal(got, []byte(`[1]`)) {
				t.Errorf("GeocodeAnswer since its save = %s, %v, %v; want [1]", got, ok, err)
			}
			if _, ok, err := store.GeocodeAnswer(ctx, "boston", t0.Add(time.Microsecond)); err != nil || ok {
				t.Errorf("GeocodeAnswer since after its save = %v, %v; want none", ok, err)
			}

			if err := store.SaveGeocodeAnswer(ctx, "boston", []byte(`[2]`), t1); err != nil {
				t.Fatalf("SaveGeocodeAnswer again: %v", err)
			}
			if err := store.SaveGeocodeAnswer(ctx, "salem", []byte(`[]`), t0); err != nil {
				t.Fatalf("SaveGeocodeAnswer(salem): %v", err)
			}
			if err := store.DeleteGeocodeAnswersBefore(ctx, t1); err != nil {
				t.Fatalf("DeleteGeocodeAnswersBefore: %v", err)
			}
			if got, ok, err := store.GeocodeAnswer(ctx, "boston", t0); err != nil || !ok || !bytes.Equal(got, []byte(`[2]`)) {
				t.Errorf("GeocodeAnswer after resave = %s, %v, %v; want [2]", got, ok, err)
			}
			if _, ok, err := store.GeocodeAnswer(ctx, "salem", t0); err != nil || ok {
				t.Errorf("GeocodeAnswer(salem) after the delete = %v, %v; want none", ok, err)
			}
		})
	}
}

func TestOpenMemory_HasNoGeocodeCache(t *testing.T) {
	if OpenMemory().GeocodeCache != nil {
		t.Error("in-memory stores have a geocode cache; the Lookup's own memory cache serves")
	}
}
