// Package postgres provides PostgreSQL implementations of repository interfaces.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// EventStore is a PostgreSQL implementation of repository.EventStore.
type EventStore struct {
	db repository.DBTX
	mu sync.Mutex // serialize writes for consistency
}

// ErrReadModelEventsTable is returned by NewEventStore when the database's `events`
// table is the read model's pre-#733 life-fact table (it carries owner_type) rather
// than the event log. Nothing has been mutated when it is returned: the event store
// must not rename or migrate a table it does not own.
//
// The remedy is ordering, not repair. Since #733 constructing the read model store
// either completes the events -> life_events rename or fails loudly (see
// ErrConflictingEventsTables and ReadModelStore.renameLegacyEventsTable), so once
// NewReadModelStore has returned nil the name is free and reopening the event store
// succeeds. The advice below is therefore sound, not a hope.
var ErrReadModelEventsTable = errors.New(
	`the "events" table in this database belongs to the read model (pre-#733 schema), not the event log; ` +
		`open the read model store first so it renames itself to "life_events", then reopen the event store (see issue #733)`)

// NewEventStore creates a new PostgreSQL event store, first bringing the store
// schema up to date (ADR-011): the event log's tables are migrated, not created
// here.
//
// It can fail at construction. On a pre-#733 database — one whose `events` table is
// still the read model's life-fact table — it returns ErrReadModelEventsTable without
// touching the schema. Construct the read model store FIRST on such a database
// (NewReadModelStore renames its table to `life_events`), then call this. On a fresh
// or already-migrated database the construction order does not matter.
func NewEventStore(db *sql.DB) (*EventStore, error) {
	if err := migrateStoreSchema(db); err != nil {
		return nil, fmt.Errorf("migrate store schema: %w", err)
	}
	return &EventStore{db: db}, nil
}

// Append adds events to a stream with optimistic concurrency control.
func (s *EventStore) Append(ctx context.Context, streamID uuid.UUID, streamType string, events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	return s.AppendStreams(ctx, []repository.StreamAppend{{
		StreamID: streamID, StreamType: streamType, Events: events, ExpectedVersion: expectedVersion, Scope: scope,
	}})
}

// AppendStreams appends to several streams in one transaction, so a failure on
// any entry rolls back every entry (ADR-014).
func (s *EventStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	if err := repository.CheckStreamAppends(appends); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := repository.BeginStoreTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if o := repository.ResolveAppendOptions(opts); o.ExpectedMainHead != nil {
		if err := checkMainHead(ctx, tx, o); err != nil {
			return err
		}
	}
	if err := lockStreams(ctx, tx, appends); err != nil {
		return err
	}

	// Resolve and check every entry's version before writing any, so each
	// check sees its stream as it stood before the call: a branch entry seeds
	// from main's version, which an earlier main entry in the batch must not
	// move (ADR-014).
	versions := make([]int64, len(appends))
	for i, a := range appends {
		v, err := resolveVersion(ctx, tx, a)
		if err != nil {
			return err
		}
		versions[i] = v
	}
	for i, a := range appends {
		if err := writeStream(ctx, tx, a, versions[i]); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// checkMainHead checks an append's expected main head inside tx. It first
// locks the log against appends, as EmptyTree does, so no other connection
// can append between the check and the commit; reads go on.
func checkMainHead(ctx context.Context, tx repository.DBTX, o repository.AppendOptions) error {
	if _, err := tx.ExecContext(ctx, "LOCK TABLE streams, events IN EXCLUSIVE MODE"); err != nil {
		return fmt.Errorf("lock event log: %w", err)
	}
	var head repository.MainHead
	if err := tx.QueryRowContext(ctx,
		"SELECT COALESCE(MAX(position), 0), COUNT(*) FROM events WHERE branch_id = $1", domain.MainBranchID.UUID(),
	).Scan(&head.Position, &head.Events); err != nil {
		return fmt.Errorf("get main head: %w", err)
	}
	return o.CheckMainHead(head)
}

// lockStreams locks the rows of the streams of appends, in id order, when the
// batch names several streams or only checks one. An event's foreign key holds
// its stream's row until its transaction ends, so this waits for an append
// another server has under way, the checks then read the version it left, and
// later appends stay out until the commit. An entry without events needs it, as
// it writes nothing whose unique version would clash; the entries beside it are
// locked too, so that two batches that each write a stream the other checks
// queue up instead of deadlocking (#2047). One entry with events skips it: its
// unique version is enough.
func lockStreams(ctx context.Context, tx repository.DBTX, appends []repository.StreamAppend) error {
	if len(appends) == 0 || (len(appends) == 1 && len(appends[0].Events) > 0) {
		return nil
	}
	ids := make([]string, len(appends))
	for i, a := range appends {
		ids[i] = a.StreamID.String()
	}
	if _, err := tx.ExecContext(ctx,
		"SELECT 1 FROM streams WHERE id = ANY($1::uuid[]) ORDER BY id FOR UPDATE", pq.Array(ids)); err != nil {
		return fmt.Errorf("lock streams: %w", err)
	}
	return nil
}

// resolveVersion returns the version one entry of an AppendStreams call
// continues from, after its optimistic-concurrency check.
func resolveVersion(ctx context.Context, tx repository.DBTX, a repository.StreamAppend) (int64, error) {
	streamID, expectedVersion, scope := a.StreamID, a.ExpectedVersion, a.Scope

	// Get current version for this stream ON THIS BRANCH
	var currentVersion int64
	err := tx.QueryRowContext(ctx,
		"SELECT COALESCE(MAX(version), 0) FROM events WHERE stream_id = $1 AND branch_id = $2",
		streamID, scope.BranchID.UUID(),
	).Scan(&currentVersion)
	if err != nil {
		return 0, fmt.Errorf("get current version: %w", err)
	}

	// A branch's first write to an existing aggregate continues the version line
	// the branch's read shows rather than restarting at 1: main's CURRENT version,
	// or the branch's cross-stream shadow row version when the caller reports one
	// (repository.BranchSeedVersion; ADR-005, #844).
	if currentVersion == 0 && !scope.BranchID.IsMain() {
		err = tx.QueryRowContext(ctx,
			"SELECT COALESCE(MAX(version), 0) FROM events WHERE stream_id = $1 AND branch_id = $2",
			streamID, domain.MainBranchID.UUID(),
		).Scan(&currentVersion)
		if err != nil {
			return 0, fmt.Errorf("seed branch version: %w", err)
		}
		currentVersion, err = repository.BranchSeedVersion(currentVersion, scope)
		if err != nil {
			return 0, err
		}
	}

	// Check optimistic concurrency
	if expectedVersion >= 0 && currentVersion != expectedVersion {
		return 0, repository.ErrConcurrencyConflict
	}
	return currentVersion, nil
}

// writeStream writes one entry of an AppendStreams call inside tx, continuing
// from currentVersion (see resolveVersion).
func writeStream(ctx context.Context, tx repository.DBTX, a repository.StreamAppend, currentVersion int64) error {
	streamID, streamType, events, scope := a.StreamID, a.StreamType, a.Events, a.Scope
	if len(events) == 0 {
		return nil // only checked; a stream without events is not created
	}
	var err error

	// Ensure stream exists. Keyed on currentVersion alone, NOT on
	// expectedVersion == -1: a caller that passes 0 for a first append is making
	// an equivalent claim ("no events yet"), and gating the parent-row insert on
	// the sentinel let such a caller write an event referencing a missing stream
	// and fail the foreign key. ON CONFLICT DO NOTHING keeps this idempotent.
	if currentVersion == 0 {
		_, err = tx.ExecContext(ctx,
			"INSERT INTO streams (id, type) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING",
			streamID, streamType,
		)
		if err != nil {
			return fmt.Errorf("create stream: %w", err)
		}
	}

	// Append events
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO events (stream_id, stream_type, branch_id, version, event_type, data, metadata, timestamp)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`)
	if err != nil {
		return fmt.Errorf("prepare statement: %w", err)
	}
	defer stmt.Close()

	for _, event := range events {
		currentVersion++

		// The payload is the event's own; a stamp's metadata and record time
		// (a merge's provenance, #832) go in their own columns.
		data, metadata, recordedAt, err := domain.EncodeForStore(event)
		if err != nil {
			return fmt.Errorf("marshal event: %w", err)
		}
		var metadataArg any
		if metadata != nil {
			metadataArg = string(metadata)
		}

		_, err = stmt.ExecContext(ctx,
			streamID,
			streamType,
			scope.BranchID.UUID(),
			currentVersion,
			event.EventType(),
			data,
			metadataArg,
			recordedAt,
		)
		if err != nil {
			return fmt.Errorf("insert event: %w", err)
		}
	}

	return nil
}

// ReadStream reads all events for a specific aggregate.
func (s *EventStore) ReadStream(ctx context.Context, streamID uuid.UUID) ([]repository.StoredEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, stream_id, stream_type, branch_id, version, event_type, data, metadata, timestamp, position
		FROM events
		WHERE stream_id = $1
		ORDER BY version ASC
	`, streamID)
	if err != nil {
		return nil, fmt.Errorf("query events: %w", err)
	}
	defer rows.Close()

	return scanEvents(rows)
}

// ReadEvent reads one event by its id (see repository.EventStore).
func (s *EventStore) ReadEvent(ctx context.Context, id uuid.UUID) (*repository.StoredEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, stream_id, stream_type, branch_id, version, event_type, data, metadata, timestamp, position
		FROM events
		WHERE id = $1
	`, id)
	if err != nil {
		return nil, fmt.Errorf("query event: %w", err)
	}
	defer rows.Close()

	events, err := scanEvents(rows)
	if err != nil {
		return nil, err
	}
	if len(events) == 0 {
		return nil, repository.ErrEventNotFound
	}
	return &events[0], nil
}

// ReadAll reads all events from a position for projection rebuilds.
func (s *EventStore) ReadAll(ctx context.Context, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, stream_id, stream_type, branch_id, version, event_type, data, metadata, timestamp, position
		FROM events
		WHERE position > $1
		ORDER BY position ASC
		LIMIT $2
	`, fromPosition, limit)
	if err != nil {
		return nil, fmt.Errorf("query events: %w", err)
	}
	defer rows.Close()

	return scanEvents(rows)
}

// ReadBranch reads a single branch's own events from a position.
func (s *EventStore) ReadBranch(ctx context.Context, branchID domain.BranchID, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, stream_id, stream_type, branch_id, version, event_type, data, metadata, timestamp, position
		FROM events
		WHERE branch_id = $1 AND position > $2
		ORDER BY position ASC
		LIMIT $3
	`, branchID.UUID(), fromPosition, limit)
	if err != nil {
		return nil, fmt.Errorf("query branch events: %w", err)
	}
	defer rows.Close()

	return scanEvents(rows)
}

// ReadBranchTypes is ReadBranch keeping only the events filter selects.
func (s *EventStore) ReadBranchTypes(ctx context.Context, branchID domain.BranchID, filter repository.EventTypeFilter, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, stream_id, stream_type, branch_id, version, event_type, data, metadata, timestamp, position
		FROM events
		WHERE branch_id = $1 AND position > $2 AND (event_type = ANY($3)) <> $4
		ORDER BY position ASC
		LIMIT $5
	`, branchID.UUID(), fromPosition, pq.Array(filter.Types), filter.Except, limit)
	if err != nil {
		return nil, fmt.Errorf("query branch events by type: %w", err)
	}
	defer rows.Close()

	return scanEvents(rows)
}

// ReadStreamsForBranch reads one branch's events for a set of streams.
//
// The whole set goes in one statement via = ANY(...), and ORDER BY / LIMIT are
// pushed into SQL so the cap bounds the database's work, not just the returned
// slice. Served by idx_events_stream_branch.
func (s *EventStore) ReadStreamsForBranch(ctx context.Context, streamIDs []uuid.UUID, branchID domain.BranchID, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	if len(streamIDs) == 0 || limit <= 0 {
		return nil, nil
	}

	ids := make([]string, len(streamIDs))
	for i, id := range streamIDs {
		ids[i] = id.String()
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, stream_id, stream_type, branch_id, version, event_type, data, metadata, timestamp, position
		FROM events
		WHERE stream_id = ANY($1::uuid[]) AND branch_id = $2 AND position > $3
		ORDER BY position ASC
		LIMIT $4
	`, pq.Array(ids), branchID.UUID(), fromPosition, limit)
	if err != nil {
		return nil, fmt.Errorf("query streams for branch: %w", err)
	}
	defer rows.Close()

	return scanEvents(rows)
}

// countMainDriftSQL counts, per requested (branch, base position), main's
// events after the base and the subset on streams the branch wrote. Each count
// is a scalar subquery over a LIMITed derived table, so the cap bounds the
// scan per branch however long main's tail is. Every requested branch is
// answered by this one statement: the scopes arrive as parallel arrays.
const countMainDriftSQL = `
	WITH scopes AS (
		SELECT branch_id, MIN(base_position) AS base_position
		FROM unnest($1::uuid[], $2::bigint[]) AS s(branch_id, base_position)
		GROUP BY branch_id
	)
	SELECT s.branch_id,
		(SELECT COUNT(*) FROM (
			SELECT 1 FROM events m
			WHERE m.branch_id = $3 AND m.position > s.base_position
				AND m.event_type <> ALL($4::text[])
			LIMIT $5
		) AS main_tail) AS main_changes,
		(SELECT COUNT(*) FROM (
			SELECT 1 FROM events m
			WHERE m.branch_id = $3 AND m.position > s.base_position
				AND m.event_type <> ALL($4::text[])
				AND m.stream_id IN (
					SELECT b.stream_id FROM events b
					WHERE b.branch_id = s.branch_id AND b.event_type <> ALL($4::text[])
				)
			LIMIT $5
		) AS touched_tail) AS main_changes_on_branch_streams
	FROM scopes s
`

// CountMainDrift reports how far main has moved under each branch, in one
// statement for the whole set. See repository.EventStore.CountMainDrift.
func (s *EventStore) CountMainDrift(ctx context.Context, scopes []repository.DriftScope, excludeEventTypes []string, limit int) (map[domain.BranchID]repository.DriftCount, error) {
	result := make(map[domain.BranchID]repository.DriftCount, len(scopes))
	if len(scopes) == 0 || limit <= 0 {
		return result, nil
	}

	branchIDs := make([]string, len(scopes))
	bases := make([]int64, len(scopes))
	for i, scope := range scopes {
		branchIDs[i] = scope.BranchID.String()
		bases[i] = scope.BasePosition
	}
	excluded := excludeEventTypes
	if excluded == nil {
		excluded = []string{}
	}

	rows, err := s.db.QueryContext(ctx, countMainDriftSQL,
		pq.Array(branchIDs), pq.Array(bases), domain.MainBranchID.UUID(), pq.Array(excluded), limit)
	if err != nil {
		return nil, fmt.Errorf("count main drift: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			branchID uuid.UUID
			count    repository.DriftCount
		)
		if err := rows.Scan(&branchID, &count.MainChanges, &count.MainChangesOnBranchStreams); err != nil {
			return nil, fmt.Errorf("scan main drift: %w", err)
		}
		result[domain.BranchID(branchID)] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate main drift: %w", err)
	}
	return result, nil
}

// GetStreamVersion returns the current version of a stream on a branch.
func (s *EventStore) GetStreamVersion(ctx context.Context, streamID uuid.UUID, branchID domain.BranchID) (int64, error) {
	var version int64
	err := s.db.QueryRowContext(ctx,
		"SELECT COALESCE(MAX(version), 0) FROM events WHERE stream_id = $1 AND branch_id = $2",
		streamID, branchID.UUID(),
	).Scan(&version)
	if err != nil {
		return 0, fmt.Errorf("get stream version: %w", err)
	}
	return version, nil
}

// scanEvents scans rows into StoredEvent slice.
func scanEvents(rows *sql.Rows) ([]repository.StoredEvent, error) {
	var events []repository.StoredEvent
	for rows.Next() {
		var (
			id, streamID, branchID uuid.UUID
			streamType, eventType  string
			version, position      int64
			data                   []byte
			metadata               sql.NullString
			timestamp              time.Time
		)
		err := rows.Scan(&id, &streamID, &streamType, &branchID, &version, &eventType, &data, &metadata, &timestamp, &position)
		if err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}

		event := repository.StoredEvent{
			ID:         id,
			StreamID:   streamID,
			StreamType: streamType,
			BranchID:   domain.BranchID(branchID),
			EventType:  eventType,
			Data:       json.RawMessage(data),
			Version:    version,
			Position:   position,
			Timestamp:  timestamp,
		}

		if metadata.Valid {
			event.Metadata = json.RawMessage(metadata.String)
		}

		events = append(events, event)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate events: %w", err)
	}

	return events, nil
}

// ReadByStream returns paginated events for a specific stream (entity) on one branch.
func (s *EventStore) ReadByStream(ctx context.Context, streamID uuid.UUID, branchID domain.BranchID, limit, offset int) (*repository.HistoryPage, error) {
	// The branch predicate sits inside the same statement as COUNT(*) OVER() so
	// the total counts only this branch's events (ADR-005).
	query := `
		SELECT
			id, stream_id, stream_type, branch_id, version, event_type, data, metadata, timestamp, position,
			COUNT(*) OVER() as total_count
		FROM events
		WHERE stream_id = $1 AND branch_id = $2
		ORDER BY version ASC
		LIMIT $3 OFFSET $4
	`

	rows, err := s.db.QueryContext(ctx, query, streamID, branchID.UUID(), limit, offset)
	if err != nil {
		return nil, fmt.Errorf("query events by stream: %w", err)
	}
	defer rows.Close()

	return scanHistoryPage(rows, limit, offset)
}

// Fixed WHERE-clause fragments for ReadGlobalHistory. Each carries only a %d
// for its $-placeholder number; every value is a bind parameter.
const (
	globalHistoryFromTime = "timestamp >= $%d"
	globalHistoryToTime   = "timestamp <= $%d"
	globalHistoryInclude  = "event_type = ANY($%d)"
	globalHistoryExclude  = "NOT (event_type = ANY($%d))"
	globalHistoryBranch   = "branch_id = $%d"
	// globalHistoryBranchOr keeps the branch's events and, from any branch,
	// the types in the array (GlobalHistoryQuery.AnyBranchEventTypes).
	globalHistoryBranchOr = "(branch_id = $%d OR event_type = ANY($%d))"
	// globalHistoryAfter is the keyset cursor (GlobalHistoryQuery.After),
	// compared as a row value in the order's own columns. It narrows the
	// page only, not the count.
	globalHistoryAfter = "(timestamp, position) > ($%d, $%d)"
)

// ReadGlobalHistory returns one page of the global history with every filter
// applied before pagination (see repository.GlobalHistoryQuery). The total is
// counted by its own query rather than a window function, so a page past the
// end still reports the real total instead of zero.
func (s *EventStore) ReadGlobalHistory(ctx context.Context, q repository.GlobalHistoryQuery) (*repository.HistoryPage, error) {
	var where []string
	var args []any
	add := func(fragment string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(fragment, len(args)))
	}
	if !q.FromTime.IsZero() {
		add(globalHistoryFromTime, q.FromTime)
	}
	if !q.ToTime.IsZero() {
		add(globalHistoryToTime, q.ToTime)
	}
	if len(q.IncludeEventTypes) > 0 {
		add(globalHistoryInclude, pq.Array(q.IncludeEventTypes))
	}
	if len(q.ExcludeEventTypes) > 0 {
		add(globalHistoryExclude, pq.Array(q.ExcludeEventTypes))
	}
	switch {
	case q.BranchID != nil && len(q.AnyBranchEventTypes) > 0:
		args = append(args, q.BranchID.UUID(), pq.Array(q.AnyBranchEventTypes))
		where = append(where, fmt.Sprintf(globalHistoryBranchOr, len(args)-1, len(args)))
	case q.BranchID != nil:
		add(globalHistoryBranch, q.BranchID.UUID())
	}
	whereOf := func(conditions []string) string {
		if len(conditions) == 0 {
			return ""
		}
		return " WHERE " + strings.Join(conditions, " AND ")
	}

	var total int
	if !q.SkipTotal {
		// #nosec G202 -- the WHERE clause is joined from the package constants above, carrying only $-placeholders
		// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
		if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM events"+whereOf(where), args...).Scan(&total); err != nil {
			return nil, fmt.Errorf("count global history: %w", err)
		}
	}

	pageArgs := slices.Clone(args)
	if q.After != nil {
		pageArgs = append(pageArgs, q.After.Timestamp, q.After.Position)
		where = append(where, fmt.Sprintf(globalHistoryAfter, len(pageArgs)-1, len(pageArgs)))
	}
	whereClause := whereOf(where)

	// One row past the page tells whether more follow: with a cursor the
	// total no longer says where the page sits.
	limit := max(q.Limit, 0)
	offset := max(q.Offset, 0)
	pageArgs = append(pageArgs, limit+1, offset)
	// #nosec G201 G202 -- whereClause is joined from the package constants above; limit and offset are bind parameters
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	pageQuery := "SELECT id, stream_id, stream_type, branch_id, version, event_type, data, metadata, timestamp, position FROM events" +
		whereClause + fmt.Sprintf(" ORDER BY timestamp ASC, position ASC LIMIT $%d OFFSET $%d", len(pageArgs)-1, len(pageArgs))
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := s.db.QueryContext(ctx, pageQuery, pageArgs...)
	if err != nil {
		return nil, fmt.Errorf("query global history: %w", err)
	}
	defer rows.Close()

	events, err := scanEvents(rows)
	if err != nil {
		return nil, err
	}
	hasMore := len(events) > limit
	events = events[:min(len(events), limit)]
	if events == nil {
		events = []repository.StoredEvent{}
	}
	return &repository.HistoryPage{
		Events:     events,
		TotalCount: total,
		HasMore:    hasMore,
	}, nil
}

// scanHistoryPage scans rows into a HistoryPage with pagination info.
func scanHistoryPage(rows *sql.Rows, limit, offset int) (*repository.HistoryPage, error) {
	var events []repository.StoredEvent
	var totalCount int

	for rows.Next() {
		var (
			id, streamID, branchID uuid.UUID
			streamType, eventType  string
			version, position      int64
			data                   []byte
			metadata               sql.NullString
			timestamp              time.Time
		)
		err := rows.Scan(&id, &streamID, &streamType, &branchID, &version, &eventType, &data, &metadata, &timestamp, &position, &totalCount)
		if err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}

		event := repository.StoredEvent{
			ID:         id,
			StreamID:   streamID,
			StreamType: streamType,
			BranchID:   domain.BranchID(branchID),
			EventType:  eventType,
			Data:       json.RawMessage(data),
			Version:    version,
			Position:   position,
			Timestamp:  timestamp,
		}

		if metadata.Valid {
			event.Metadata = json.RawMessage(metadata.String)
		}

		events = append(events, event)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate events: %w", err)
	}

	// Return empty page if no results
	if events == nil {
		events = []repository.StoredEvent{}
		totalCount = 0
	}

	hasMore := offset+len(events) < totalCount

	return &repository.HistoryPage{
		Events:     events,
		TotalCount: totalCount,
		HasMore:    hasMore,
	}, nil
}

// Close closes the database connection. A store bound to a tree
// transaction has none of its own, and closes nothing.
func (s *EventStore) Close() error {
	if db, ok := s.db.(*sql.DB); ok {
		return db.Close()
	}
	return nil
}
