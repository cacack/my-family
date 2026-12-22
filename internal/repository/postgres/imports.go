package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
)

// Compile-time assertion that ImportStore satisfies the interface.
var _ repository.ImportStore = (*ImportStore)(nil)

// ImportStore is a PostgreSQL implementation of repository.ImportStore: one row
// of gedcom_imports per import (#2120).
type ImportStore struct {
	db *sql.DB
}

// NewImportStore returns the store, first bringing the store schema, which
// owns gedcom_imports, up to date (ADR-011). It fails as NewSettingsStore
// does.
func NewImportStore(db *sql.DB) (*ImportStore, error) {
	if err := migrateStoreSchema(db); err != nil {
		return nil, fmt.Errorf("migrate store schema: %w", err)
	}
	return &ImportStore{db: db}, nil
}

const (
	saveImportSQL = `INSERT INTO gedcom_imports (id, started_at, report) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET started_at = excluded.started_at, report = excluded.report`
	selectImportSQL       = `SELECT report FROM gedcom_imports WHERE id = $1`
	selectLatestImportSQL = `SELECT report FROM gedcom_imports ORDER BY started_at DESC, id DESC LIMIT 1`
	pruneImportsSQL       = `DELETE FROM gedcom_imports WHERE id NOT IN
		(SELECT id FROM gedcom_imports ORDER BY started_at DESC, id DESC LIMIT $1)`
)

// SaveImport saves the report of the import id, replacing any earlier one.
func (s *ImportStore) SaveImport(ctx context.Context, id uuid.UUID, startedAt time.Time, report []byte) error {
	if _, err := s.db.ExecContext(ctx, saveImportSQL, id.String(), startedAt.UTC(), string(report)); err != nil {
		return fmt.Errorf("save import report: %w", err)
	}
	return nil
}

// Import returns the report saved for the import id.
func (s *ImportStore) Import(ctx context.Context, id uuid.UUID) ([]byte, bool, error) {
	return s.report(ctx, selectImportSQL, id.String())
}

// LatestImport returns the report of the import started last.
func (s *ImportStore) LatestImport(ctx context.Context) ([]byte, bool, error) {
	return s.report(ctx, selectLatestImportSQL)
}

// PruneImports removes every report but those of the keep imports started
// last.
func (s *ImportStore) PruneImports(ctx context.Context, keep int) error {
	if _, err := s.db.ExecContext(ctx, pruneImportsSQL, keep); err != nil {
		return fmt.Errorf("prune import reports: %w", err)
	}
	return nil
}

func (s *ImportStore) report(ctx context.Context, query string, args ...any) ([]byte, bool, error) {
	var report string
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&report)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read import report: %w", err)
	}
	return []byte(report), true, nil
}
