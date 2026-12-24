// Package query provides CQRS query services for the genealogy application.
package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// maxComparisonEvents caps how many raw events any one side of a diff reads —
// snapshot-vs-snapshot (CompareSnapshots) and branch-vs-main (CompareBranch)
// alike. It lives here, next to the transform both diffs feed, so the two
// cannot be tuned independently and silently disagree.
const maxComparisonEvents = 1000

// HistoryService provides query operations for change history and audit trails.
type HistoryService struct {
	eventStore repository.EventStore
	readStore  repository.ReadModelStore
	// branchStore names the branches in lifecycle entries (#832). Optional:
	// without it a branch is named only by its BranchCreated event.
	branchStore repository.BranchStore
	// userNames names who made each change (ADR-007). Optional: without it
	// an entry carries only the user ID.
	userNames UserNames
	// redactor is the event-output choke point (ADR-008 §5b), shared by the
	// services that describe events through this one.
	redactor changeRedactor
}

// NewHistoryService creates a new history query service. It redacts what it
// returns for the principal on the context (ADR-008 §5b) only when readStore
// is the privacy decorator itself (*PrivacyStore, not a wrapper around it);
// any other store, as the command handlers pass, returns the log unredacted.
func NewHistoryService(eventStore repository.EventStore, readStore repository.ReadModelStore) *HistoryService {
	return &HistoryService{
		eventStore: eventStore,
		readStore:  readStore,
		redactor:   redactorFor(readStore),
	}
}

// UseBranchStore lets the service name research branches in the history's
// branch lifecycle entries (#832).
func (s *HistoryService) UseBranchStore(store repository.BranchStore) {
	s.branchStore = store
}

// ChangeEntry represents a user-friendly change record in the system's history.
type ChangeEntry struct {
	ID         uuid.UUID              `json:"id"`
	Timestamp  time.Time              `json:"timestamp"`
	EntityType string                 `json:"entity_type"` // see historyEventCatalog for the vocabulary
	EntityID   uuid.UUID              `json:"entity_id"`
	EntityName string                 `json:"entity_name"` // e.g., "John Smith", "Birth, 1 JAN 1850"
	Action     string                 `json:"action"`      // "created", "updated", "deleted", "merged"
	Changes    map[string]FieldChange `json:"changes,omitempty"`
	UserID     *string                `json:"user_id,omitempty"`
	// UserName is the display name of the user UserID names, when that user
	// still exists and the service can look it up (UseUserNames).
	UserName *string `json:"user_name,omitempty"`
	// ParentEntityType and ParentEntityID name the entity whose page presents
	// a sub-record that has no page of its own: a life event's or LDS
	// ordinance's person or family, an attribute's or association's person, a
	// citation's source, a media item's owner. Empty otherwise.
	ParentEntityType string     `json:"parent_entity_type,omitempty"`
	ParentEntityID   *uuid.UUID `json:"parent_entity_id,omitempty"`
	// Origin is set only by branch-scoped entity history (GetEntityHistoryOn
	// with a non-main branch): ChangeOriginBranch for the branch's own events,
	// ChangeOriginMain for the mainline events its view inherits. Empty
	// everywhere else.
	Origin string `json:"origin,omitempty"`
	// MergedFrom is set on a mainline change a merge replayed from a research
	// branch (#832): the branch, the merge note and when the change was
	// originally made there. Timestamp is when it reached the mainline.
	MergedFrom *MergeOrigin `json:"merged_from,omitempty"`
}

// MergeOrigin says which merge brought a change onto the mainline (#832).
type MergeOrigin struct {
	BranchID   uuid.UUID `json:"branch_id"`
	BranchName string    `json:"branch_name"`
	Note       string    `json:"note,omitempty"`
	MergedAt   time.Time `json:"merged_at"`
	// OriginalTimestamp is when the change was made on the branch — the
	// replayed payload's own timestamp. Zero when the payload has none.
	OriginalTimestamp time.Time `json:"original_timestamp"`
}

// Origins of a branch-scoped history entry (ChangeEntry.Origin).
const (
	ChangeOriginMain   = "main"
	ChangeOriginBranch = "branch"
)

// FieldChange represents before/after values for a field update.
type FieldChange struct {
	OldValue any `json:"old_value,omitempty"`
	NewValue any `json:"new_value,omitempty"`
}

// ChangeHistoryResult contains paginated change history results.
type ChangeHistoryResult struct {
	Entries    []ChangeEntry `json:"entries"`
	TotalCount int           `json:"total_count"`
	// TotalWithheld is true when the result carries no total: the global
	// change log for a reader who may not see every record (ADR-008 §5).
	// TotalCount is then zero and means nothing.
	TotalWithheld bool `json:"total_withheld,omitempty"`
	HasMore       bool `json:"has_more"`
	Limit         int  `json:"limit"`
	Offset        int  `json:"offset"`
}

// GetGlobalHistoryInput contains options for global history queries.
type GetGlobalHistoryInput struct {
	FromTime   time.Time
	ToTime     time.Time
	EventTypes []string
	// After, when set, is the id of the last entry the reader received:
	// the page starts with the entry after it (ADR-008 §5). nil means no
	// cursor; a pointer to uuid.Nil names no entry and is refused.
	After  *uuid.UUID
	Limit  int
	Offset int
}

// ErrHistoryAfterUnknown is returned by GetGlobalHistory when After does not
// name an entry of the change log the reader may see. An unknown id and one
// the reader may not see are refused alike, so the cursor confirms nothing.
var ErrHistoryAfterUnknown = errors.New("after does not name an entry in the change log")

// ErrHistoryOffsetRefused is returned by GetGlobalHistory for a non-zero
// offset from a reader who may not see every record, whose pages are read on
// and so have no fixed offset.
var ErrHistoryOffsetRefused = errors.New("offset paging is not available to a reader who may not see every record: pass after, the id of the last entry received")

// ErrHistoryAfterWithOffset is returned by GetGlobalHistory when After and a
// non-zero Offset are both given.
var ErrHistoryAfterWithOffset = errors.New("after and offset cannot be combined")

// historyReadOnBatch is how many events GetGlobalHistory reads from the
// store at a time while reading on for a restricted reader.
const historyReadOnBatch = 100

// GetEntityHistory retrieves the change history for a specific entity.
func (s *HistoryService) GetEntityHistory(ctx context.Context, entityType string, entityID uuid.UUID, limit, offset int) (*ChangeHistoryResult, error) {
	// Validate inputs
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	// Read events for this entity's stream. Scoped to main: the mainline audit
	// trail must not interleave any branch's in-progress edits (ADR-005). A
	// branch's view of the stream is GetEntityHistoryOn.
	page, err := s.eventStore.ReadByStream(ctx, entityID, domain.MainBranchID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("reading stream: %w", err)
	}

	// Transform events to change entries
	entries, err := s.transformStoredEvents(ctx, page.Events)
	if err != nil {
		return nil, fmt.Errorf("transforming events: %w", err)
	}

	return s.redactor.entityHistory(ctx, []domain.BranchID{domain.MainBranchID}, entityType, entityID, &ChangeHistoryResult{
		Entries:    entries,
		TotalCount: page.TotalCount,
		HasMore:    page.HasMore,
		Limit:      limit,
		Offset:     offset,
	})
}

// GetEntityHistoryOn retrieves an entity's change history as branchID sees it.
// On the mainline it is exactly GetEntityHistory.
//
// On a branch it follows the read model's copy-on-write overlay (ADR-005), so
// the history explains the state the branch actually shows:
//
//   - The branch's own events for the stream (Origin "branch").
//   - The mainline events the branch's view inherits (Origin "main"). The
//     overlay is live: until the branch first writes the entity, a branch read
//     falls back to main's current row, and the branch's first write seeds its
//     shadow row from that row. So every mainline event before the branch's
//     first event on the stream is inherited — including mainline edits made
//     after the fork but before that first write — and none after it, since
//     the branch's own row no longer reflects them (they surface in the branch
//     compare and at merge instead). With no branch events on the stream, the
//     whole mainline history is inherited.
//
// Entries are ordered by global position (oldest first) and paginated after
// the branch filter, so TotalCount and HasMore describe this branch's view.
// The stream is read once (ReadStream) and entity names are resolved in one
// batched read-model lookup through the branch's overlay — no per-event query.
func (s *HistoryService) GetEntityHistoryOn(ctx context.Context, branchID domain.BranchID, entityType string, entityID uuid.UUID, limit, offset int) (*ChangeHistoryResult, error) {
	if branchID.IsMain() {
		return s.GetEntityHistory(ctx, entityType, entityID, limit, offset)
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	all, err := s.eventStore.ReadStream(ctx, entityID)
	if err != nil {
		return nil, fmt.Errorf("reading stream: %w", err)
	}
	visible := branchVisibleStreamEvents(all, branchID)

	total := len(visible)
	start := min(offset, total)
	end := min(start+limit, total)
	page := visible[start:end]

	entries, err := s.transformStoredEventsOn(ctx, branchID, page)
	if err != nil {
		return nil, fmt.Errorf("transforming events: %w", err)
	}
	origins := make(map[uuid.UUID]string, len(page))
	for i := range page {
		if page[i].BranchID == branchID {
			origins[page[i].ID] = ChangeOriginBranch
		} else {
			origins[page[i].ID] = ChangeOriginMain
		}
	}
	for i := range entries {
		entries[i].Origin = origins[entries[i].ID]
	}

	return s.redactor.entityHistory(ctx, []domain.BranchID{branchID}, entityType, entityID, &ChangeHistoryResult{
		Entries:    entries,
		TotalCount: total,
		HasMore:    end < total,
		Limit:      limit,
		Offset:     offset,
	})
}

// branchVisibleStreamEvents filters one stream's events (from ReadStream, which
// interleaves every branch) down to those branchID's overlay view is built
// from — see GetEntityHistoryOn — ordered by global position. Other branches'
// events never appear.
func branchVisibleStreamEvents(events []repository.StoredEvent, branchID domain.BranchID) []repository.StoredEvent {
	sorted := make([]repository.StoredEvent, 0, len(events))
	for i := range events {
		if events[i].BranchID == branchID || events[i].BranchID.IsMain() {
			sorted = append(sorted, events[i])
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Position < sorted[j].Position })

	// The branch's first event on the stream is where its copy-on-write row
	// took over from main's.
	var firstBranchPos int64
	branchWrote := false
	for i := range sorted {
		if sorted[i].BranchID == branchID {
			firstBranchPos = sorted[i].Position
			branchWrote = true
			break
		}
	}

	visible := sorted[:0]
	for i := range sorted {
		evt := sorted[i]
		if evt.BranchID == branchID || !branchWrote || evt.Position < firstBranchPos {
			visible = append(visible, evt)
		}
	}
	return visible
}

// GetGlobalHistory retrieves system-wide change history with optional time and type filters.
func (s *HistoryService) GetGlobalHistory(ctx context.Context, input GetGlobalHistoryInput) (*ChangeHistoryResult, error) {
	// Validate inputs
	if input.Limit <= 0 {
		input.Limit = 20
	}
	if input.Limit > 100 {
		input.Limit = 100
	}
	if input.Offset < 0 {
		input.Offset = 0
	}
	if input.After != nil && input.Offset > 0 {
		return nil, ErrHistoryAfterWithOffset
	}

	// Every filter is applied in the store, before pagination, so the page
	// and its total describe the same set (#739): the event types no
	// change-log view shows are excluded there rather than skipped here, and
	// only the mainline's own events are read — a research branch's edits are
	// not part of the mainline's history until a merge replays them (ADR-005).
	q := repository.GlobalHistoryQuery{
		FromTime:          input.FromTime,
		ToTime:            input.ToTime,
		IncludeEventTypes: input.EventTypes,
		ExcludeEventTypes: HistoryExcludedEventTypes(),
		BranchID:          &domain.MainBranchID,
		// A branch's lifecycle is written on its own scope but is part of
		// the mainline's story: when research forked off, and when it came
		// back (#832).
		AnyBranchEventTypes: HistoryBranchLifecycleEventTypes(),
		Limit:               input.Limit,
		Offset:              input.Offset,
	}
	if input.After != nil {
		after, err := s.historyCursor(ctx, *input.After)
		if err != nil {
			return nil, err
		}
		q.After = &after
	}

	// A reader who may not see every record would get short pages and a
	// total that counts what they may not see, so their pages are read on
	// instead (ADR-008 §5).
	if v, active := s.redactor.privacy(ctx); active && hidesRecords(v) {
		if input.Offset > 0 {
			return nil, ErrHistoryOffsetRefused
		}
		return s.readOnGlobalHistory(ctx, q)
	}

	page, err := s.eventStore.ReadGlobalHistory(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("reading global history: %w", err)
	}

	// Transform events to change entries
	entries, err := s.transformStoredEvents(ctx, page.Events)
	if err != nil {
		return nil, fmt.Errorf("transforming events: %w", err)
	}

	return s.redactor.history(ctx, []domain.BranchID{domain.MainBranchID}, &ChangeHistoryResult{
		Entries:    entries,
		TotalCount: page.TotalCount,
		HasMore:    page.HasMore,
		Limit:      input.Limit,
		Offset:     input.Offset,
	})
}

// readOnGlobalHistory serves a page of the global change log to a reader who
// may not see every record (ADR-008 §5): it reads store pages from q's
// cursor and redacts them until it holds q.Limit visible entries and one
// more, or the log ends. The page is then full, HasMore is true exactly when
// another visible entry follows, and no total is given.
func (s *HistoryService) readOnGlobalHistory(ctx context.Context, q repository.GlobalHistoryQuery) (*ChangeHistoryResult, error) {
	limit := q.Limit
	q.Limit = historyReadOnBatch
	q.SkipTotal = true
	shown := make([]ChangeEntry, 0, limit+1)
	for {
		// A reader who sees little may read far into the log; stop when
		// the request is gone.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := s.eventStore.ReadGlobalHistory(ctx, q)
		if err != nil {
			return nil, fmt.Errorf("reading global history: %w", err)
		}
		entries, err := s.transformStoredEvents(ctx, page.Events)
		if err != nil {
			return nil, fmt.Errorf("transforming events: %w", err)
		}
		if entries, err = s.redactor.entries(ctx, []domain.BranchID{domain.MainBranchID}, entries); err != nil {
			return nil, err
		}
		shown = append(shown, entries...)
		if len(shown) > limit || !page.HasMore || len(page.Events) == 0 {
			break
		}
		last := page.Events[len(page.Events)-1].PositionOf()
		q.After = &last
	}
	return &ChangeHistoryResult{
		Entries:       shown[:min(len(shown), limit)],
		TotalWithheld: true,
		HasMore:       len(shown) > limit,
		Limit:         limit,
	}, nil
}

// historyCursor resolves the id of a change-log entry the reader received to
// its place in the store's order. It refuses, with ErrHistoryAfterUnknown,
// an id that names no event, an event the mainline change log does not list,
// and one the reader may not see, alike (ADR-008 §5). The nil UUID names no
// event: a cursor a client sent is never read as "no cursor".
func (s *HistoryService) historyCursor(ctx context.Context, id uuid.UUID) (repository.HistoryPosition, error) {
	if id == uuid.Nil {
		return repository.HistoryPosition{}, ErrHistoryAfterUnknown
	}
	evt, err := s.eventStore.ReadEvent(ctx, id)
	if errors.Is(err, repository.ErrEventNotFound) {
		return repository.HistoryPosition{}, ErrHistoryAfterUnknown
	}
	if err != nil {
		return repository.HistoryPosition{}, fmt.Errorf("reading history cursor: %w", err)
	}
	if !evt.BranchID.IsMain() && !slices.Contains(HistoryBranchLifecycleEventTypes(), evt.EventType) {
		return repository.HistoryPosition{}, ErrHistoryAfterUnknown
	}
	entries, err := s.transformStoredEvents(ctx, []repository.StoredEvent{*evt})
	if err != nil {
		return repository.HistoryPosition{}, fmt.Errorf("transforming history cursor: %w", err)
	}
	if entries, err = s.redactor.entries(ctx, []domain.BranchID{domain.MainBranchID}, entries); err != nil {
		return repository.HistoryPosition{}, err
	}
	if len(entries) == 0 {
		return repository.HistoryPosition{}, ErrHistoryAfterUnknown
	}
	return evt.PositionOf(), nil
}

// transformStoredEvents converts raw StoredEvents to user-friendly ChangeEntries,
// described as the mainline sees them.
//
// Every event is classified by historyEventCatalog: a mapped event becomes one
// entry, an excluded one (a snapshot marker, an import record, a branch
// lifecycle event) none. Names, old values and parent links are resolved for
// the whole batch at once by describeEvents, so the query count does not grow
// with the number of events (#697).
func (s *HistoryService) transformStoredEvents(ctx context.Context, events []repository.StoredEvent) ([]ChangeEntry, error) {
	return s.transformStoredEventsOn(ctx, domain.MainBranchID, events)
}

// transformStoredEventsOn is transformStoredEvents as branchID sees the data:
// names resolve through the branch's overlay (resolveEntityNamesOn) and prior
// values come from the branch's view of each stream (branchVisibleStreamEvents),
// so an entity the branch created or renamed is labelled with its branch name
// and an update shows what it replaced on the branch.
func (s *HistoryService) transformStoredEventsOn(ctx context.Context, branchID domain.BranchID, events []repository.StoredEvent) ([]ChangeEntry, error) {
	shown := make([]repository.StoredEvent, 0, len(events))
	var lifecycle []repository.StoredEvent
	for i := range events {
		class, ok := classifyHistoryEvent(events[i].EventType)
		if !ok {
			// Unreachable for any type the store can decode:
			// TestHistoryCatalog_CoversEveryEventType fails first. Dropped rather
			// than reported as "unknown", which the ChangeEntry contract forbids.
			slog.Warn("history: event type missing from the history catalog", "event_type", events[i].EventType)
			continue
		}
		if class.Excluded() {
			continue
		}
		if class.EntityType == entityTypeBranch {
			// A branch is not genealogy data: it has no read-model row or
			// field state to describe, so it is described on its own.
			lifecycle = append(lifecycle, events[i])
			continue
		}
		shown = append(shown, events[i])
	}
	if len(shown) == 0 && len(lifecycle) == 0 {
		return []ChangeEntry{}, nil
	}

	entries := make([]ChangeEntry, 0, len(shown)+len(lifecycle))
	if len(shown) > 0 {
		genealogy, err := s.genealogyEntries(ctx, branchID, shown)
		if err != nil {
			return nil, err
		}
		entries = append(entries, genealogy...)
	}
	if len(lifecycle) > 0 {
		branches, err := s.branchLifecycleEntries(ctx, lifecycle)
		if err != nil {
			return nil, err
		}
		entries = append(entries, branches...)
		// Back into the order the store returned them in.
		order := make(map[uuid.UUID]int, len(events))
		for i := range events {
			order[events[i].ID] = i
		}
		sort.SliceStable(entries, func(i, j int) bool { return order[entries[i].ID] < order[entries[j].ID] })
	}
	s.nameUsers(ctx, entries)
	return entries, nil
}

// genealogyEntries describes a batch of genealogy events (every mapped type
// but the branch lifecycle) as branchID sees them.
func (s *HistoryService) genealogyEntries(ctx context.Context, branchID domain.BranchID, shown []repository.StoredEvent) ([]ChangeEntry, error) {
	desc, err := s.describeEvents(ctx, branchID, shown)
	if err != nil {
		return nil, err
	}

	entries := make([]ChangeEntry, 0, len(shown))
	for i := range shown {
		evt := &shown[i]
		class, _ := classifyHistoryEvent(evt.EventType)

		entry := ChangeEntry{
			ID:         evt.ID,
			Timestamp:  evt.Timestamp,
			EntityType: class.EntityType,
			EntityID:   evt.StreamID,
			Action:     class.Action,
			EntityName: desc.name(class.EntityType, evt.StreamID, evt),
		}
		if changes := desc.entryChanges(evt); len(changes) > 0 {
			entry.Changes = changes
		}
		if parentType, parentID, ok := desc.parent(class.EntityType, evt.StreamID); ok {
			entry.ParentEntityType = parentType
			entry.ParentEntityID = &parentID
		}

		applyEventMetadata(&entry, evt)
		entries = append(entries, entry)
	}

	return entries, nil
}

// entryChanges returns an entry's field-level changes: the stream-derived
// before/after values, or for a child link/unlink the child it names.
func (d *historyDescription) entryChanges(evt *repository.StoredEvent) map[string]FieldChange {
	switch evt.EventType {
	case "ChildLinkedToFamily", "ChildUnlinkedFromFamily":
		var link struct {
			PersonID uuid.UUID `json:"person_id"`
		}
		if err := json.Unmarshal(evt.Data, &link); err != nil {
			return nil
		}
		verb := "linked"
		if evt.EventType == "ChildUnlinkedFromFamily" {
			verb = "unlinked"
		}
		return map[string]FieldChange{
			"children": {NewValue: fmt.Sprintf("Child %s: %s", verb, d.personLabel(link.PersonID))},
		}
	}
	return d.changes[evt.ID]
}

// decodeEventMetadata decodes a stored event's envelope metadata. Metadata
// that does not decode is logged and read as absent: it annotates what a
// reader reports, it never decides whether the event is shown.
func decodeEventMetadata(evt *repository.StoredEvent) domain.EventMetadata {
	metadata, err := evt.DecodeMetadata()
	if err != nil {
		slog.Warn("history: event metadata does not decode", "event_id", evt.ID, "error", err)
	}
	return metadata
}

// applyEventMetadata copies what an entry reports from its event's envelope
// metadata: the user, and for a merge's replayed event the merge it came with
// (#832).
func applyEventMetadata(entry *ChangeEntry, evt *repository.StoredEvent) {
	metadata := decodeEventMetadata(evt)
	if metadata.UserID != "" {
		entry.UserID = &metadata.UserID
	}
	if prov := metadata.MergedFromBranch; prov != nil {
		var payload struct {
			Timestamp time.Time `json:"timestamp"`
		}
		// A payload without a timestamp leaves the original zero.
		if err := json.Unmarshal(evt.Data, &payload); err != nil {
			slog.Warn("history: replayed payload does not decode", "event_id", evt.ID, "error", err)
		}
		entry.MergedFrom = &MergeOrigin{
			BranchID:          prov.BranchID,
			BranchName:        prov.BranchName,
			Note:              prov.Note,
			MergedAt:          prov.MergedAt,
			OriginalTimestamp: payload.Timestamp,
		}
	}
}

// branchLifecycleEntries describes branch lifecycle events (#832): a branch
// created, merged into the mainline, that merge reverted, or deleted (archived). The branch is
// named from the registry, read once for the whole batch, falling back to the
// name its BranchCreated event recorded. A merge carries its note as a change,
// a revert of one (#842) its reason, and a close (#836) its outcome and reason.
func (s *HistoryService) branchLifecycleEntries(ctx context.Context, events []repository.StoredEvent) ([]ChangeEntry, error) {
	names := make(map[uuid.UUID]string)
	if s.branchStore != nil {
		branches, err := s.branchStore.List(ctx)
		if err != nil {
			return nil, fmt.Errorf("naming branches: %w", err)
		}
		for _, b := range branches {
			names[b.ID] = b.Name
		}
	}

	entries := make([]ChangeEntry, 0, len(events))
	for i := range events {
		evt := &events[i]
		class, _ := classifyHistoryEvent(evt.EventType)
		var payload struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Note        string `json:"note"`
			Outcome     string `json:"outcome"`
			Reason      string `json:"reason"`
		}
		if err := json.Unmarshal(evt.Data, &payload); err != nil {
			return nil, fmt.Errorf("decoding %s %s: %w", evt.EventType, evt.ID, err)
		}
		name := names[evt.StreamID]
		if name == "" {
			name = payload.Name
		}
		entry := ChangeEntry{
			ID:         evt.ID,
			Timestamp:  evt.Timestamp,
			EntityType: class.EntityType,
			EntityID:   evt.StreamID,
			EntityName: name,
			Action:     class.Action,
		}
		switch evt.EventType {
		case "BranchCreated":
			if payload.Description != "" {
				entry.Changes = map[string]FieldChange{"description": {NewValue: payload.Description}}
			}
		case "BranchMerged":
			if payload.Note != "" {
				entry.Changes = map[string]FieldChange{"merge_note": {NewValue: payload.Note}}
			}
		case "BranchMergeReverted":
			if payload.Reason != "" {
				entry.Changes = map[string]FieldChange{"revert_reason": {NewValue: payload.Reason}}
			}
		case "BranchDeleted":
			// A close (#836) records its outcome and reason; a delete
			// written before #836 has neither and carries no changes.
			entry.Changes = branchCloseChanges(payload.Outcome, payload.Reason)
		}
		applyEventMetadata(&entry, evt)
		entries = append(entries, entry)
	}
	return entries, nil
}

// branchCloseChanges returns the changes a BranchDeleted entry carries: the
// close outcome and reason when recorded, nil for a pre-#836 delete.
func branchCloseChanges(outcome, reason string) map[string]FieldChange {
	if outcome == "" && reason == "" {
		return nil
	}
	changes := make(map[string]FieldChange, 2)
	if outcome != "" {
		changes["outcome"] = FieldChange{NewValue: outcome}
	}
	if reason != "" {
		changes["close_reason"] = FieldChange{NewValue: reason}
	}
	return changes
}
