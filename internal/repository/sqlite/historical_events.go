package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
)

// historicalEventColumns are the columns scanHistoricalEvent reads, in order.
const historicalEventColumns = `id, name, start_year, end_year, category, countries, citations, version, updated_at`

// scanHistoricalEvent reads one row of historical_events.
func scanHistoricalEvent(row interface{ Scan(...any) error }) (*repository.HistoricalEventReadModel, error) {
	var e repository.HistoricalEventReadModel
	var id, updatedAt string
	var endYear sql.NullInt64
	var countries, citations []byte
	if err := row.Scan(&id, &e.Name, &e.StartYear, &endYear, &e.Category, &countries, &citations, &e.Version, &updatedAt); err != nil {
		return nil, err
	}
	e.ID, _ = uuid.Parse(id)
	if endYear.Valid {
		end := int(endYear.Int64)
		e.EndYear = &end
	}
	e.Countries = repository.UnmarshalStrings(countries, "historical_events", "countries", e.ID)
	e.Citations = repository.UnmarshalStrings(citations, "historical_events", "citations", e.ID)
	if t, err := parseTimestamp(updatedAt); err == nil {
		e.UpdatedAt = t
	}
	return &e, nil
}

// GetHistoricalEvent returns the user-entered historical event with id, or nil.
func (s *ReadModelStore) GetHistoricalEvent(ctx context.Context, id uuid.UUID) (*repository.HistoricalEventReadModel, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+historicalEventColumns+` FROM historical_events WHERE id = ?`, id.String())
	e, err := scanHistoricalEvent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan historical event: %w", err)
	}
	return e, nil
}

// ListHistoricalEvents returns every user-entered historical event, by start
// year, last year and ID (repository.SortHistoricalEvents).
func (s *ReadModelStore) ListHistoricalEvents(ctx context.Context) ([]repository.HistoricalEventReadModel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+historicalEventColumns+` FROM historical_events
		ORDER BY start_year, COALESCE(end_year, start_year), id`)
	if err != nil {
		return nil, fmt.Errorf("query historical events: %w", err)
	}
	defer rows.Close()
	out := []repository.HistoricalEventReadModel{}
	for rows.Next() {
		e, err := scanHistoricalEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("scan historical event: %w", err)
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// SaveHistoricalEvent saves or replaces a user-entered historical event.
func (s *ReadModelStore) SaveHistoricalEvent(ctx context.Context, e *repository.HistoricalEventReadModel) error {
	var endYear sql.NullInt64
	if e.EndYear != nil {
		endYear = sql.NullInt64{Int64: int64(*e.EndYear), Valid: true}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO historical_events (`+historicalEventColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			name = excluded.name,
			start_year = excluded.start_year,
			end_year = excluded.end_year,
			category = excluded.category,
			countries = excluded.countries,
			citations = excluded.citations,
			version = excluded.version,
			updated_at = excluded.updated_at
	`, e.ID.String(), e.Name, e.StartYear, endYear, string(e.Category),
		nullableString(repository.MarshalJSONList(e.Countries)), nullableString(repository.MarshalJSONList(e.Citations)),
		e.Version, formatTimestamp(e.UpdatedAt))
	if err != nil {
		return fmt.Errorf("save historical event: %w", err)
	}
	return nil
}

// DeleteHistoricalEvent deletes a user-entered historical event.
func (s *ReadModelStore) DeleteHistoricalEvent(ctx context.Context, id uuid.UUID) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM historical_events WHERE id = ?`, id.String()); err != nil {
		return fmt.Errorf("delete historical event: %w", err)
	}
	return nil
}

// ListHiddenHistoricalEvents returns the IDs of the hidden bundled events, in
// ID order.
func (s *ReadModelStore) ListHiddenHistoricalEvents(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT event_id FROM hidden_historical_events ORDER BY event_id`)
	if err != nil {
		return nil, fmt.Errorf("query hidden historical events: %w", err)
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan hidden historical event: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// SetHistoricalEventHidden hides or shows the bundled event with id.
func (s *ReadModelStore) SetHistoricalEventHidden(ctx context.Context, id string, hidden bool) error {
	query := `DELETE FROM hidden_historical_events WHERE event_id = ?`
	if hidden {
		query = `INSERT INTO hidden_historical_events (event_id) VALUES (?) ON CONFLICT (event_id) DO NOTHING`
	}
	if _, err := s.db.ExecContext(ctx, query, id); err != nil {
		return fmt.Errorf("set historical event hidden: %w", err)
	}
	return nil
}
