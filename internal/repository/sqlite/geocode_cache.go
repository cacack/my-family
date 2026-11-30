package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/cacack/my-family/internal/geocode"
)

// Compile-time assertion that GeocodeCacheStore satisfies the interface.
var _ geocode.Store = (*GeocodeCacheStore)(nil)

// GeocodeCacheStore is a SQLite implementation of geocode.Store: one row of
// geocode_cache per place name looked up (#1874). It is neither event log nor
// read model, so a `myfamily rebuild` and Empty tree leave it in place, and a
// backup leaves it out.
type GeocodeCacheStore struct {
	db *sql.DB
}

// NewGeocodeCacheStore returns the store, first bringing the store schema,
// which owns geocode_cache, up to date (ADR-011). It fails as NewSettingsStore
// does.
func NewGeocodeCacheStore(db *sql.DB) (*GeocodeCacheStore, error) {
	if err := migrateStoreSchema(db); err != nil {
		return nil, fmt.Errorf("migrate store schema: %w", err)
	}
	return &GeocodeCacheStore{db: db}, nil
}

const (
	selectGeocodeAnswerSQL = `SELECT answer FROM geocode_cache WHERE query_key = ? AND stored_at >= ?`
	saveGeocodeAnswerSQL   = `INSERT INTO geocode_cache (query_key, answer, stored_at) VALUES (?, ?, ?)
		ON CONFLICT (query_key) DO UPDATE SET answer = excluded.answer, stored_at = excluded.stored_at`
	deleteOldGeocodeAnswersSQL = `DELETE FROM geocode_cache WHERE stored_at < ?`
)

// GeocodeAnswer returns the answer saved for key at or after since.
func (s *GeocodeCacheStore) GeocodeAnswer(ctx context.Context, key string, since time.Time) ([]byte, bool, error) {
	var answer string
	err := s.db.QueryRowContext(ctx, selectGeocodeAnswerSQL, key, sessionTime(since)).Scan(&answer)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read geocode answer: %w", err)
	}
	return []byte(answer), true, nil
}

// SaveGeocodeAnswer saves answer for key at at, replacing any earlier one.
func (s *GeocodeCacheStore) SaveGeocodeAnswer(ctx context.Context, key string, answer []byte, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, saveGeocodeAnswerSQL, key, string(answer), sessionTime(at)); err != nil {
		return fmt.Errorf("save geocode answer: %w", err)
	}
	return nil
}

// DeleteGeocodeAnswersBefore deletes every answer saved before before.
func (s *GeocodeCacheStore) DeleteGeocodeAnswersBefore(ctx context.Context, before time.Time) error {
	if _, err := s.db.ExecContext(ctx, deleteOldGeocodeAnswersSQL, sessionTime(before)); err != nil {
		return fmt.Errorf("delete old geocode answers: %w", err)
	}
	return nil
}
