package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

const (
	// mediaTagSelectCols is scanMediaTag's column order (unaliased).
	mediaTagSelectCols = `id, media_id, person_id, box_left, box_top, box_width, box_height, version, created_at, updated_at`

	// mediaTagOrder is the order both tag lists return (ADR-015).
	mediaTagOrder = `created_at ASC, id ASC`

	// Per-photo and per-person filters for media_tags; each binds one id.
	mediaTagMediaFilter  = `media_id = ?`
	mediaTagPersonFilter = `person_id = ?`

	// mediaTagTimeLayout is fixed width in UTC, so the text orders like the
	// time itself, to the nanosecond the memory store orders by.
	mediaTagTimeLayout = "2006-01-02T15:04:05.000000000Z"
)

// scanMediaTag scans one media_tags row selected as mediaTagSelectCols.
func scanMediaTag(row rowScanner) (*repository.MediaTagReadModel, error) {
	var t repository.MediaTagReadModel
	var idStr, mediaStr, createdStr, updatedStr string
	var personID sql.NullString
	var width, height sql.NullInt64
	err := row.Scan(&idStr, &mediaStr, &personID, &t.Left, &t.Top, &width, &height, &t.Version, &createdStr, &updatedStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan media_tag: %w", err)
	}
	if t.ID, t.MediaID, err = parseGPSIDs("media_tag", idStr, mediaStr); err != nil {
		return nil, err
	}
	if t.PersonID, err = parseNullUUID(personID); err != nil {
		return nil, fmt.Errorf("parse media_tag person_id: %w", err)
	}
	if t.CreatedAt, t.UpdatedAt, err = parseGPSTimes("media_tag", createdStr, updatedStr); err != nil {
		return nil, err
	}
	t.Width, t.Height = nullIntPtr(width), nullIntPtr(height)
	return &t, nil
}

// GetMediaTag retrieves a photo tag by ID within the branch overlay (ADR-015).
func (s *ReadModelStore) GetMediaTag(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaTagReadModel, error) {
	// #nosec G202 -- the query is built by factGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, factGetQuery("media_tags", mediaTagSelectCols), factGetArgs(branchID, id)...)
	return scanMediaTag(row)
}

// ListMediaTagsForMedia returns the tags visible on branchID on a photo.
func (s *ReadModelStore) ListMediaTagsForMedia(ctx context.Context, branchID domain.BranchID, mediaID uuid.UUID) ([]repository.MediaTagReadModel, error) {
	return s.listMediaTags(ctx, branchID, mediaTagMediaFilter, mediaID)
}

// ListMediaTagsForPerson returns the tags visible on branchID naming a person.
func (s *ReadModelStore) ListMediaTagsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.MediaTagReadModel, error) {
	return s.listMediaTags(ctx, branchID, mediaTagPersonFilter, personID)
}

// listMediaTags returns the tags visible on branchID that filter, a package
// constant binding id once, selects.
func (s *ReadModelStore) listMediaTags(ctx context.Context, branchID domain.BranchID, filter string, id uuid.UUID) ([]repository.MediaTagReadModel, error) {
	sub, args := factOverlaySubquery("media_tags", filter, []any{id.String()}, branchID)
	// #nosec G202 -- sub is built from package constants; every value is a bound ? placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `SELECT `+mediaTagSelectCols+` FROM `+sub+` t ORDER BY `+mediaTagOrder, args...)
	if err != nil {
		return nil, fmt.Errorf("query media_tags: %w", err)
	}
	defer rows.Close()
	var tags []repository.MediaTagReadModel
	for rows.Next() {
		tag, err := scanMediaTag(rows)
		if err != nil {
			return nil, err
		}
		tags = append(tags, *tag)
	}
	return tags, rows.Err()
}

// SaveMediaTag saves or updates a photo tag on the given branch (ADR-015). A
// save always clears any prior tombstone.
func (s *ReadModelStore) SaveMediaTag(ctx context.Context, branchID domain.BranchID, tag *repository.MediaTagReadModel) error {
	if err := s.guardBranchWrite(branchID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO media_tags (id, branch_id, media_id, person_id, box_left, box_top, box_width, box_height,
		                        version, created_at, updated_at, deleted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			media_id = excluded.media_id,
			person_id = excluded.person_id,
			box_left = excluded.box_left,
			box_top = excluded.box_top,
			box_width = excluded.box_width,
			box_height = excluded.box_height,
			version = excluded.version,
			created_at = excluded.created_at,
			updated_at = excluded.updated_at,
			deleted = 0
	`, tag.ID.String(), branchID.String(), tag.MediaID.String(), nullableUUID(tag.PersonID), tag.Left, tag.Top,
		nullableInt(tag.Width), nullableInt(tag.Height), tag.Version,
		formatMediaTagTime(tag.CreatedAt), formatMediaTagTime(tag.UpdatedAt))
	if err != nil {
		return fmt.Errorf("save media_tag: %w", err)
	}
	return nil
}

// DeleteMediaTag removes a photo tag (ADR-005): a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteMediaTag(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := s.deleteFactRow(ctx, "media_tags", mediaTagSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete media_tag: %w", err)
	}
	return nil
}

// formatMediaTagTime writes t in mediaTagTimeLayout.
func formatMediaTagTime(t time.Time) string {
	return t.UTC().Format(mediaTagTimeLayout)
}
