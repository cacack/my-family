package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

const (
	// mediaTagSelectCols is scanMediaTag's column order (unaliased).
	mediaTagSelectCols = `id, media_id, person_id, box_left, box_top, box_width, box_height, version, created_at, updated_at`

	// mediaTagOrder is the order both tag lists return (ADR-015).
	mediaTagOrder = `created_at ASC, id ASC`

	// Per-photo and per-person filters for media_tags; each binds one id at
	// the placeholder number it is formatted with.
	mediaTagMediaFilter  = `media_id = $%d`
	mediaTagPersonFilter = `person_id = $%d`
)

// scanMediaTag scans one media_tags row selected as mediaTagSelectCols.
func scanMediaTag(row rowScanner) (*repository.MediaTagReadModel, error) {
	var t repository.MediaTagReadModel
	var personID uuid.NullUUID
	var width, height sql.NullInt64
	err := row.Scan(&t.ID, &t.MediaID, &personID, &t.Left, &t.Top, &width, &height, &t.Version, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan media_tag: %w", err)
	}
	t.PersonID = nullUUIDPtr(personID)
	t.Width, t.Height = nullIntPtr(width), nullIntPtr(height)
	return &t, nil
}

// GetMediaTag retrieves a photo tag by ID within the branch overlay (ADR-015).
func (s *ReadModelStore) GetMediaTag(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaTagReadModel, error) {
	// #nosec G202 -- the query is built by overlayGetQuery from package constants; every value is a bound placeholder
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	row := s.db.QueryRowContext(ctx, overlayGetQuery("media_tags", mediaTagSelectCols),
		id, branchID.UUID(), domain.MainBranchID.UUID())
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
	args, n := overlayArgs(branchID)
	src := overlaySrc("media_tags", mediaTagSelectCols, fmt.Sprintf(filter, n), branchID)
	// #nosec G202 -- src is built from package constants carrying only $-placeholders
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, `SELECT `+mediaTagSelectCols+` FROM `+src+` t ORDER BY `+mediaTagOrder,
		append(args, id)...)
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
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO media_tags (id, branch_id, media_id, person_id, box_left, box_top, box_width, box_height,
		                        version, created_at, updated_at, deleted)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, FALSE)
		ON CONFLICT (id, branch_id) DO UPDATE SET
			media_id = EXCLUDED.media_id,
			person_id = EXCLUDED.person_id,
			box_left = EXCLUDED.box_left,
			box_top = EXCLUDED.box_top,
			box_width = EXCLUDED.box_width,
			box_height = EXCLUDED.box_height,
			version = EXCLUDED.version,
			created_at = EXCLUDED.created_at,
			updated_at = EXCLUDED.updated_at,
			deleted = FALSE
	`, tag.ID, branchID.UUID(), tag.MediaID, nullableUUID(tag.PersonID), tag.Left, tag.Top,
		nullableInt(tag.Width), nullableInt(tag.Height), tag.Version, tag.CreatedAt, tag.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save media_tag: %w", err)
	}
	return nil
}

// DeleteMediaTag removes a photo tag (ADR-005): a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteMediaTag(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	if err := deleteOverlayRow(ctx, s.db, "media_tags", mediaTagSelectCols, branchID, id); err != nil {
		return fmt.Errorf("delete media_tag: %w", err)
	}
	return nil
}
