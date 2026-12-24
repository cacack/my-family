// Package memory provides in-memory implementations of repository interfaces for testing.
package memory

import (
	"context"
	"slices"
	"sort"
	"sync"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// streamBranch keys the version counter by the (stream, branch) pair: versioning
// is per-branch so a branch write never contends with main (ADR-005).
type streamBranch struct {
	streamID uuid.UUID
	branchID domain.BranchID
}

// EventStore is an in-memory implementation of repository.EventStore for testing.
type EventStore struct {
	mu       sync.RWMutex
	events   []repository.StoredEvent
	streams  map[uuid.UUID][]repository.StoredEvent
	versions map[streamBranch]int64
	position int64
}

// NewEventStore creates a new in-memory event store.
func NewEventStore() *EventStore {
	return &EventStore{
		streams:  make(map[uuid.UUID][]repository.StoredEvent),
		versions: make(map[streamBranch]int64),
	}
}

// Append adds events to a stream with optimistic concurrency control.
func (s *EventStore) Append(ctx context.Context, streamID uuid.UUID, streamType string, events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	return s.AppendStreams(ctx, []repository.StreamAppend{{
		StreamID: streamID, StreamType: streamType, Events: events, ExpectedVersion: expectedVersion, Scope: scope,
	}})
}

// AppendStreams appends to several streams under one lock: every entry's
// version is checked and every event encoded before anything is stored, so a
// failure leaves the store untouched (ADR-014).
func (s *EventStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	if err := repository.CheckStreamAppends(appends); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if o := repository.ResolveAppendOptions(opts); o.ExpectedMainHead != nil {
		if err := o.CheckMainHead(s.mainHead()); err != nil {
			return err
		}
	}

	// Check every entry, then stage its events, before storing any of them.
	type staged struct {
		key     streamBranch
		version int64
		events  []repository.StoredEvent
	}
	plan := make([]staged, 0, len(appends))
	position := s.position
	for _, a := range appends {
		key := streamBranch{streamID: a.StreamID, branchID: a.Scope.BranchID}
		currentVersion, err := s.currentVersion(key, a.Scope)
		if err != nil {
			return err
		}

		// Check optimistic concurrency
		if a.ExpectedVersion >= 0 && currentVersion != a.ExpectedVersion {
			return repository.ErrConcurrencyConflict
		}

		entry := staged{key: key}
		for _, event := range a.Events {
			position++
			currentVersion++

			// The payload is the event's own; a stamp's metadata and record time
			// (a merge's provenance, #832) are kept beside it, as the SQL stores do.
			data, metadata, recordedAt, err := domain.EncodeForStore(event)
			if err != nil {
				return err
			}

			entry.events = append(entry.events, repository.StoredEvent{
				ID:         uuid.New(),
				StreamID:   a.StreamID,
				StreamType: a.StreamType,
				BranchID:   a.Scope.BranchID,
				EventType:  event.EventType(),
				Data:       data,
				Metadata:   metadata,
				Version:    currentVersion,
				Position:   position,
				Timestamp:  recordedAt,
			})
		}
		entry.version = currentVersion
		plan = append(plan, entry)
	}

	for _, entry := range plan {
		s.events = append(s.events, entry.events...)
		s.streams[entry.key.streamID] = append(s.streams[entry.key.streamID], entry.events...)
		// Only record a version once the branch actually holds events for the
		// stream — an empty append must not persist a seeded version the SQL
		// backends (which derive it from MAX(version)) would report as 0.
		if len(entry.events) > 0 {
			s.versions[entry.key] = entry.version
		}
	}
	s.position = position

	return nil
}

// mainHead is where main stands. The caller holds s.mu.
func (s *EventStore) mainHead() repository.MainHead {
	var head repository.MainHead
	for i := range s.events {
		if s.events[i].BranchID.IsMain() {
			head.Position = s.events[i].Position
			head.Events++
		}
	}
	return head
}

// currentVersion is the version an append to key checks its expected version
// against. A branch's first write to an existing aggregate continues the
// version line the branch's read shows rather than restarting at 1: main's
// CURRENT version, or the branch's cross-stream shadow row version when the
// caller reports one (repository.BranchSeedVersion; ADR-005, #844). The caller
// holds s.mu.
func (s *EventStore) currentVersion(key streamBranch, scope repository.AppendScope) (int64, error) {
	currentVersion := s.versions[key]
	if currentVersion == 0 && !scope.BranchID.IsMain() {
		return repository.BranchSeedVersion(s.versions[streamBranch{streamID: key.streamID, branchID: domain.MainBranchID}], scope)
	}
	return currentVersion, nil
}

// ReadStream reads all events for a specific aggregate.
func (s *EventStore) ReadStream(ctx context.Context, streamID uuid.UUID) ([]repository.StoredEvent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stream, exists := s.streams[streamID]
	if !exists {
		return nil, nil // Return empty slice, not error, for non-existent streams
	}

	// Return a copy to prevent mutation
	result := make([]repository.StoredEvent, len(stream))
	copy(result, stream)
	return result, nil
}

// ReadEvent reads one event by its id (see repository.EventStore).
func (s *EventStore) ReadEvent(ctx context.Context, id uuid.UUID) (*repository.StoredEvent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for i := range s.events {
		if s.events[i].ID == id {
			event := s.events[i]
			return &event, nil
		}
	}
	return nil, repository.ErrEventNotFound
}

// ReadAll reads all events from a position for projection rebuilds.
func (s *EventStore) ReadAll(ctx context.Context, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var result []repository.StoredEvent
	for _, event := range s.after(fromPosition) {
		result = append(result, event)
		if len(result) >= limit {
			break
		}
	}
	return result, nil
}

// after returns the events past position, which the log holds in position
// order. Callers hold s.mu.
func (s *EventStore) after(position int64) []repository.StoredEvent {
	return s.events[sort.Search(len(s.events), func(i int) bool { return s.events[i].Position > position }):]
}

// ReadBranch reads a single branch's own events from a position.
func (s *EventStore) ReadBranch(ctx context.Context, branchID domain.BranchID, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.branchPage(branchID, fromPosition, limit, func(string) bool { return true }), nil
}

// ReadBranchTypes is ReadBranch keeping only the events filter selects.
func (s *EventStore) ReadBranchTypes(ctx context.Context, branchID domain.BranchID, filter repository.EventTypeFilter, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.branchPage(branchID, fromPosition, limit, filter.Keeps), nil
}

// branchPage returns up to limit of the branch's events past fromPosition
// whose type keep accepts. Callers hold s.mu.
func (s *EventStore) branchPage(branchID domain.BranchID, fromPosition int64, limit int, keep func(eventType string) bool) []repository.StoredEvent {
	var result []repository.StoredEvent
	for _, event := range s.after(fromPosition) {
		if event.BranchID != branchID || !keep(event.EventType) {
			continue
		}
		result = append(result, event)
		if len(result) >= limit {
			break
		}
	}
	return result
}

// ReadStreamsForBranch reads one branch's events for a set of streams.
func (s *EventStore) ReadStreamsForBranch(ctx context.Context, streamIDs []uuid.UUID, branchID domain.BranchID, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	if len(streamIDs) == 0 || limit <= 0 {
		return nil, nil
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	wanted := make(map[uuid.UUID]bool, len(streamIDs))
	for _, id := range streamIDs {
		wanted[id] = true
	}

	// s.events is append-ordered, which is position order, so the scan yields the
	// oldest matching events first and the cap can stop it early — the same
	// "ordered then limited by the store" contract the SQL backends get from
	// ORDER BY ... LIMIT.
	var result []repository.StoredEvent
	for _, event := range s.events {
		if event.BranchID != branchID || event.Position <= fromPosition || !wanted[event.StreamID] {
			continue
		}
		result = append(result, event)
		if len(result) >= limit {
			break
		}
	}
	return result, nil
}

// CountMainDrift counts main's events after each scope's base position, and
// those on streams the scope's branch wrote, each capped at limit.
func (s *EventStore) CountMainDrift(ctx context.Context, scopes []repository.DriftScope, excludeEventTypes []string, limit int) (map[domain.BranchID]repository.DriftCount, error) {
	result := make(map[domain.BranchID]repository.DriftCount, len(scopes))
	if len(scopes) == 0 || limit <= 0 {
		return result, nil
	}

	excluded := make(map[string]bool, len(excludeEventTypes))
	for _, t := range excludeEventTypes {
		excluded[t] = true
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	for branchID, base := range earliestDriftBases(scopes) {
		result[branchID] = s.countDriftLocked(branchID, base, excluded, limit)
	}
	return result, nil
}

// earliestDriftBases maps each scope's branch to its base position. A branch
// named twice is answered once, from its earliest base — the same rule the SQL
// backends apply with MIN(base_position).
func earliestDriftBases(scopes []repository.DriftScope) map[domain.BranchID]int64 {
	bases := make(map[domain.BranchID]int64, len(scopes))
	for _, scope := range scopes {
		if base, seen := bases[scope.BranchID]; !seen || scope.BasePosition < base {
			bases[scope.BranchID] = scope.BasePosition
		}
	}
	return bases
}

// countDriftLocked counts main's events after base, and those on streams
// branchID wrote, each capped at limit. The caller holds s.mu.
func (s *EventStore) countDriftLocked(branchID domain.BranchID, base int64, excluded map[string]bool, limit int) repository.DriftCount {
	touched := make(map[uuid.UUID]bool)
	for _, event := range s.events {
		if event.BranchID == branchID && !excluded[event.EventType] {
			touched[event.StreamID] = true
		}
	}

	var count repository.DriftCount
	for _, event := range s.events {
		if event.BranchID != domain.MainBranchID || event.Position <= base || excluded[event.EventType] {
			continue
		}
		if count.MainChanges < limit {
			count.MainChanges++
		}
		if touched[event.StreamID] && count.MainChangesOnBranchStreams < limit {
			count.MainChangesOnBranchStreams++
		}
		if count.MainChanges >= limit && count.MainChangesOnBranchStreams >= limit {
			break
		}
	}
	return count
}

// GetStreamVersion returns the current version of a stream on a branch.
func (s *EventStore) GetStreamVersion(ctx context.Context, streamID uuid.UUID, branchID domain.BranchID) (int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.versions[streamBranch{streamID: streamID, branchID: branchID}], nil
}

// Reset clears all data (useful for tests).
func (s *EventStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.events = nil
	s.streams = make(map[uuid.UUID][]repository.StoredEvent)
	s.versions = make(map[streamBranch]int64)
	s.position = 0
}

// EventCount returns the total number of events stored.
func (s *EventStore) EventCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.events)
}

// ReadByStream returns paginated events for a specific stream (entity) on one branch.
func (s *EventStore) ReadByStream(ctx context.Context, streamID uuid.UUID, branchID domain.BranchID, limit, offset int) (*repository.HistoryPage, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Filter to the branch BEFORE paginating: TotalCount and HasMore describe the
	// branch's view of the stream, not the whole shared log (ADR-005).
	var stream []repository.StoredEvent
	for _, event := range s.streams[streamID] {
		if event.BranchID == branchID {
			stream = append(stream, event)
		}
	}

	if len(stream) == 0 {
		return &repository.HistoryPage{
			Events:     []repository.StoredEvent{},
			TotalCount: 0,
			HasMore:    false,
		}, nil
	}

	totalCount := len(stream)

	// Apply offset and limit
	start := offset
	if start > totalCount {
		start = totalCount
	}
	end := start + limit
	if end > totalCount {
		end = totalCount
	}

	// Copy the slice to prevent mutation
	result := make([]repository.StoredEvent, end-start)
	copy(result, stream[start:end])

	return &repository.HistoryPage{
		Events:     result,
		TotalCount: totalCount,
		HasMore:    end < totalCount,
	}, nil
}

// ReadGlobalHistory returns one page of the global history with every filter
// applied before pagination (see repository.GlobalHistoryQuery), ordered by
// timestamp then position like the SQL stores.
func (s *EventStore) ReadGlobalHistory(ctx context.Context, q repository.GlobalHistoryQuery) (*repository.HistoryPage, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	include := make(map[string]bool, len(q.IncludeEventTypes))
	for _, t := range q.IncludeEventTypes {
		include[t] = true
	}
	exclude := make(map[string]bool, len(q.ExcludeEventTypes))
	for _, t := range q.ExcludeEventTypes {
		exclude[t] = true
	}

	anyBranch := make(map[string]bool, len(q.AnyBranchEventTypes))
	for _, t := range q.AnyBranchEventTypes {
		anyBranch[t] = true
	}

	filtered := make([]repository.StoredEvent, 0, len(s.events))
	for i := range s.events {
		event := s.events[i]
		if !q.FromTime.IsZero() && event.Timestamp.Before(q.FromTime) {
			continue
		}
		if !q.ToTime.IsZero() && event.Timestamp.After(q.ToTime) {
			continue
		}
		if len(include) > 0 && !include[event.EventType] {
			continue
		}
		if exclude[event.EventType] {
			continue
		}
		if q.BranchID != nil && event.BranchID != *q.BranchID && !anyBranch[event.EventType] {
			continue
		}
		filtered = append(filtered, event)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if !filtered[i].Timestamp.Equal(filtered[j].Timestamp) {
			return filtered[i].Timestamp.Before(filtered[j].Timestamp)
		}
		return filtered[i].Position < filtered[j].Position
	})

	total := 0
	if !q.SkipTotal {
		total = len(filtered)
	}
	if q.After != nil {
		after := *q.After
		filtered = slices.DeleteFunc(filtered, func(e repository.StoredEvent) bool {
			return !historyAfter(e, after)
		})
	}
	start := min(max(q.Offset, 0), len(filtered))
	end := min(start+max(q.Limit, 0), len(filtered))

	return &repository.HistoryPage{
		Events:     append([]repository.StoredEvent{}, filtered[start:end]...),
		TotalCount: total,
		HasMore:    end < len(filtered),
	}, nil
}

// historyAfter reports whether e follows p in ReadGlobalHistory's order.
func historyAfter(e repository.StoredEvent, p repository.HistoryPosition) bool {
	if !e.Timestamp.Equal(p.Timestamp) {
		return e.Timestamp.After(p.Timestamp)
	}
	return e.Position > p.Position
}
