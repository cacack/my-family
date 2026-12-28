// Package repository provides data access interfaces and implementations.
package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// Common errors for event store operations.
var (
	ErrStreamNotFound      = errors.New("stream not found")
	ErrConcurrencyConflict = errors.New("concurrency conflict: expected version mismatch")
	ErrEventNotFound       = errors.New("event not found")
)

// AppendScope is the branch scope of an append (ADR-005). It collapses the
// branch-related arguments into one value so Append's positional list stays
// readable as branching grows.
//
// BranchID names the branch the appended events belong to.
//
// A branch's FIRST write to an aggregate that already exists on main seeds the
// branch's version line from the version the branch's READ shows for that
// aggregate, so the branch continues the aggregate's numbering instead of
// restarting at 1 and the expected version a branch append accepts is exactly
// the version a branch read displayed (#844). Until the branch appends to an
// aggregate's stream, the read model serves one of two rows for it:
//
//   - main's CURRENT row, through the live copy-on-write overlay (ADR-005 §The
//     model). This is the usual case, and the seed is main's current stream
//     version, which the store reads inside the append itself. It is not main's
//     version as of the branch's fork point: seeding from the fork point made
//     every aggregate main edited after the fork uneditable from the branch.
//   - the branch's OWN shadow row, written by the projection of an event on
//     ANOTHER stream (a cross-stream shadow: a branch citation bumps its source's
//     citation count by saving a branch copy of the source row). That copy keeps
//     the version the source had when it was copied, and it keeps shadowing main
//     after main edits the source again. Only the read model knows it exists, so
//     the caller reports its version in OverlayVersion.
//
// OverlayVersion is therefore the version of the branch's cross-stream shadow
// row for the stream, or 0 when the branch reads the stream from main. It is
// consulted only for the branch's first append to the stream (see
// BranchSeedVersion); once the branch has appended, its own version line
// governs. Main's post-fork events still sit after the branch's base position,
// so the merge compare classifies them as main changes exactly as before.
// Nothing in the append depends on the fork point, so the scope carries none.
//
// The ZERO VALUE IS MainScope, and deliberately so: domain.MainBranchID is the
// zero UUID (ADR-005 §Sub-decision 3), so a forgotten scope argument falls back
// to the mainline rather than to an arbitrary branch. Code that must be
// branch-scoped therefore fails loudly (writes land on main) instead of
// silently corrupting some other branch's overlay.
type AppendScope struct {
	BranchID       domain.BranchID
	OverlayVersion int64
}

// ErrInvalidOverlayVersion is returned by a branch's first append to a stream
// when the scope's OverlayVersion names a version main's stream never reached.
// A cross-stream shadow row copies a row main served, so its version can never
// be ahead of main's; one that is signals a caller bug, not a stale client.
var ErrInvalidOverlayVersion = errors.New("overlay version is ahead of the stream's main version")

// BranchSeedVersion is the version a branch's FIRST append to a stream continues
// from, given main's current version of that stream (0 when main has none). It
// is the one seeding rule every EventStore backend applies (DB-001), so the
// backends differ only in how they read mainVersion: the branch's cross-stream
// shadow row version when scope reports one, otherwise main's current version —
// in both cases the version the branch's read shows (see AppendScope).
func BranchSeedVersion(mainVersion int64, scope AppendScope) (int64, error) {
	if scope.OverlayVersion <= 0 {
		return mainVersion, nil
	}
	if scope.OverlayVersion > mainVersion {
		return 0, fmt.Errorf("%w: overlay version %d, main version %d", ErrInvalidOverlayVersion, scope.OverlayVersion, mainVersion)
	}
	return scope.OverlayVersion, nil
}

// MainScope is the mainline append scope: the reserved main branch. Every
// non-branch call site passes this. Struct values can't be const, so this is a
// var — treat it as immutable. It is spelled out rather than left implicit even
// though AppendScope{} equals it (see the type's doc comment), because an
// explicit MainScope at a call site states intent.
var MainScope = AppendScope{BranchID: domain.MainBranchID}

// StreamAppend is one stream's share of a multi-stream append (ADR-014): the
// arguments Append takes for a single stream.
type StreamAppend struct {
	StreamID        uuid.UUID
	StreamType      string
	Events          []domain.Event
	ExpectedVersion int64
	Scope           AppendScope
}

// ErrDuplicateStreamAppend is returned by AppendStreams when two entries name
// the same stream on the same branch. Each entry's expected version is checked
// against the stream as it stood before the call, so a second entry for the
// same stream has no well-defined check; the caller puts all of a stream's
// events in one entry instead.
var ErrDuplicateStreamAppend = errors.New("multi-stream append names the same stream twice")

// ErrMainMoved is returned by an AppendStreams call made with ExpectMainHead
// when main holds an event the expected head does not cover. Nothing is
// stored.
var ErrMainMoved = errors.New("main has changed since the append was planned")

// MainHead is how far a read of the whole of main's log got.
type MainHead struct {
	// Position is that of the last event, or 0 for none.
	Position int64
	// Events is how many events there are up to it. PostgreSQL gives an event
	// its position before its transaction commits, so an event may appear
	// below a position already read; only the count shows it.
	Events int64
}

// AppendOptions are the optional checks of an AppendStreams call.
type AppendOptions struct {
	// ExpectedMainHead, when set, is where main must stand.
	ExpectedMainHead *MainHead
}

// AppendOption sets one optional check of an AppendStreams call.
type AppendOption func(*AppendOptions)

// ExpectMainHead makes an append fail with ErrMainMoved unless main, all its
// streams together, holds just the events that head covers. It is for a write planned from the whole of main's log, such as a restore
// (ADR-019 §2): the check and the write are one step, so no append, from this
// process or another, comes between them. Events on other branches do not
// count.
func ExpectMainHead(head MainHead) AppendOption {
	return func(o *AppendOptions) { o.ExpectedMainHead = &head }
}

// ResolveAppendOptions applies opts.
func ResolveAppendOptions(opts []AppendOption) AppendOptions {
	var o AppendOptions
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// CheckMainHead returns ErrMainMoved unless head, where main stands as the
// store reads it inside the append, is the expected one. It is the one rule
// every EventStore backend applies (DB-001).
func (o AppendOptions) CheckMainHead(head MainHead) error {
	if o.ExpectedMainHead != nil && head != *o.ExpectedMainHead {
		return fmt.Errorf("%w: expected %d events up to position %d, found %d up to %d", ErrMainMoved,
			o.ExpectedMainHead.Events, o.ExpectedMainHead.Position, head.Events, head.Position)
	}
	return nil
}

// CheckStreamAppends rejects an AppendStreams batch that names a (stream,
// branch) pair twice. It is the one batch rule every EventStore backend
// applies before writing anything (DB-001).
func CheckStreamAppends(appends []StreamAppend) error {
	seen := make(map[[2]uuid.UUID]struct{}, len(appends))
	for _, a := range appends {
		key := [2]uuid.UUID{a.StreamID, a.Scope.BranchID.UUID()}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("%w: %s", ErrDuplicateStreamAppend, a.StreamID)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// EventStore provides append-only storage for domain events.
type EventStore interface {
	// Append adds events to a stream with optimistic concurrency control.
	// Returns ErrConcurrencyConflict if expectedVersion doesn't match the current
	// version OF THAT STREAM ON scope.BranchID. Use expectedVersion=-1 to expect no
	// prior events for the stream on that branch.
	//
	// scope (last param, matching Projector.Project's branch-last convention) tags
	// every appended event with its branch; pass MainScope for the mainline. Versioning is per-(streamID, branch): a
	// branch append never contends with main, and main never contends with a
	// branch. Divergence surfaces at merge time, not at write time (ADR-005).
	Append(ctx context.Context, streamID uuid.UUID, streamType string, events []domain.Event, expectedVersion int64, scope AppendScope) error

	// AppendStreams appends to several streams atomically (ADR-014): every
	// entry is checked and written in one transaction (one lock in memory),
	// so either all of the entries' events are stored or none are. Each entry
	// gets exactly Append's optimistic-concurrency check and branch seeding,
	// against its stream as it stood before the call; a conflict on any entry
	// fails the whole call with ErrConcurrencyConflict. Events take positions
	// in entry order. An entry naming a (stream, branch) pair an earlier entry
	// named fails the call with ErrDuplicateStreamAppend. An entry without
	// events is a check-only guard: it stores nothing, but its stream must be
	// at its expected version (0 for a stream with no events) when the other
	// entries are stored, whichever process appends to it. One exception: on
	// PostgreSQL a stream that has never had an event has no row to lock, so
	// another server can still start it meanwhile. Append is
	// AppendStreams with one entry. ExpectMainHead additionally fails the
	// call with ErrMainMoved when main has moved past a planned head.
	//
	// A wrapper that intercepts writes must override BOTH methods: command
	// handlers write through AppendStreams, while import, merge, branch,
	// snapshot and research-log writes still call Append directly.
	AppendStreams(ctx context.Context, appends []StreamAppend, opts ...AppendOption) error

	// ReadStream reads all events for a specific aggregate, across ALL branches.
	// Branch-scoped writes reuse the same streamID as main (branch is carried on
	// StoredEvent.BranchID, not the stream id), so the returned slice interleaves
	// main and every branch's events for that aggregate. A caller wanting a single
	// branch's view must filter the result on StoredEvent.BranchID.
	ReadStream(ctx context.Context, streamID uuid.UUID) ([]StoredEvent, error)

	// ReadEvent reads one event by its id, on whatever branch it is. It returns
	// ErrEventNotFound when no event has that id.
	ReadEvent(ctx context.Context, id uuid.UUID) (*StoredEvent, error)

	// ReadAll reads all events from a position for projection rebuilds.
	ReadAll(ctx context.Context, fromPosition int64, limit int) ([]StoredEvent, error)

	// ReadBranch reads a single branch's OWN events — those tagged with branchID,
	// which for a non-main branch means the branch's deltas only, not the main
	// events it is layered over. Results have position > fromPosition (exclusive,
	// matching ReadAll), are ordered by position ascending, and are capped at limit.
	// Pass domain.MainBranchID to read the mainline's own events.
	ReadBranch(ctx context.Context, branchID domain.BranchID, fromPosition int64, limit int) ([]StoredEvent, error)

	// ReadBranchTypes is ReadBranch keeping only the events filter selects by
	// type, so a reader of a whole branch can read the events that carry file
	// bytes in smaller pages than the rest.
	ReadBranchTypes(ctx context.Context, branchID domain.BranchID, filter EventTypeFilter, fromPosition int64, limit int) ([]StoredEvent, error)

	// ReadStreamsForBranch reads one branch's events for a SET of streams in a
	// single query — the set-based counterpart to ReadStream, for callers that
	// would otherwise loop it once per aggregate (branch compare, merge conflict
	// detection). Results are restricted to branchID, have position > fromPosition
	// (exclusive, matching ReadAll/ReadBranch), are ordered by position ascending,
	// and are capped at limit. Ordering and the cap are applied by the STORE, so
	// the limit bounds the work and not just the response. An empty streamIDs, or
	// a non-positive limit, yields no events and issues no query.
	ReadStreamsForBranch(ctx context.Context, streamIDs []uuid.UUID, branchID domain.BranchID, fromPosition int64, limit int) ([]StoredEvent, error)

	// CountMainDrift reports, for each scope in ONE set-based query, how far main
	// has moved underneath a branch since it forked (ADR-005 §Consequences: the
	// live overlay means main's later edits show through, so the UI surfaces how
	// much has moved). For each scope it counts main's events with position >
	// scope.BasePosition, and the subset of those on streams the branch itself
	// wrote. Events whose type is in excludeEventTypes are ignored on both sides
	// (research metadata such as BranchCreated is not a genealogy change).
	//
	// Both counts are capped at limit PER SCOPE, applied by the store, so the
	// work is bounded however long main's tail grows; a count equal to limit
	// means "at least limit". The result has one entry per distinct scope
	// BranchID; a branch named twice is answered from its smallest base. An empty scopes, or a non-positive limit, yields an empty map and
	// issues no query.
	CountMainDrift(ctx context.Context, scopes []DriftScope, excludeEventTypes []string, limit int) (map[domain.BranchID]DriftCount, error)

	// GetStreamVersion returns the current version of a stream on a branch —
	// the max version for that (streamID, branchID) pair, or 0 if the branch has
	// no events for the stream. Pass domain.MainBranchID for the mainline.
	GetStreamVersion(ctx context.Context, streamID uuid.UUID, branchID domain.BranchID) (int64, error)

	// ReadByStream returns paginated events for a specific stream (entity) ON ONE
	// BRANCH. Results are ordered by version ascending.
	//
	// The branch filter is applied IN THE STORE, before pagination: HistoryPage
	// carries TotalCount and HasMore, so filtering after the fact would report
	// another branch's events in the totals of this one. Without the filter a
	// branch edit would surface in main's entity history, which is the isolation
	// leak ADR-005 exists to prevent.
	//
	// Parameters:
	//   - streamID: The UUID of the stream to query
	//   - branchID: The branch scope; pass domain.MainBranchID for the mainline
	//   - limit: Maximum number of events to return
	//   - offset: Number of events to skip (for pagination)
	// Returns a HistoryPage with events, total count, and hasMore flag.
	ReadByStream(ctx context.Context, streamID uuid.UUID, branchID domain.BranchID, limit, offset int) (*HistoryPage, error)

	// ReadGlobalHistory returns one page of the global change history, with
	// every filter it needs applied IN THE STORE, before pagination, so the page and
	// its TotalCount/HasMore are computed over the same set of events (#739).
	// See GlobalHistoryQuery for the filters. Results are ordered by timestamp,
	// then position, ascending. The timestamp is the event's record time: its
	// OccurredAt, except for a merge's replayed event, which is recorded at the
	// merge (domain.MergeProvenance), so it sorts and filters by when it
	// reached the mainline.
	ReadGlobalHistory(ctx context.Context, q GlobalHistoryQuery) (*HistoryPage, error)
}

// EventTypeFilter selects events by type: those of Types, or every other
// event when Except is set.
type EventTypeFilter struct {
	Types  []string
	Except bool
}

// Keeps reports whether the filter selects events of eventType.
func (f EventTypeFilter) Keeps(eventType string) bool {
	return slices.Contains(f.Types, eventType) != f.Except
}

// GlobalHistoryQuery filters and paginates ReadGlobalHistory. Every filter is
// evaluated by the store before LIMIT/OFFSET.
type GlobalHistoryQuery struct {
	// FromTime and ToTime bound the event timestamp, inclusive. A zero value
	// leaves that side unbounded.
	FromTime time.Time
	ToTime   time.Time
	// IncludeEventTypes, when non-empty, keeps only these event types.
	IncludeEventTypes []string
	// ExcludeEventTypes drops these event types. Applied after the include
	// list, so a type named in both is dropped.
	ExcludeEventTypes []string
	// BranchID, when non-nil, keeps only that branch's own events. Pass
	// &domain.MainBranchID for the mainline's history (ADR-005). Nil reads
	// every branch.
	BranchID *domain.BranchID
	// AnyBranchEventTypes are kept whatever branch they are on, even when
	// BranchID narrows the rest to one branch: the branch lifecycle events,
	// which live on each branch's own scope but belong in the mainline's
	// history (#832). Ignored when BranchID is nil. The type filters above
	// still apply to them.
	AnyBranchEventTypes []string
	// After, when non-nil, keeps only the events that follow this place in
	// the order (timestamp, then position): a keyset cursor, so a page can
	// resume after an event whatever was skipped before it (ADR-008 §5).
	// TotalCount still counts every event the other filters keep, so it is
	// the size of the whole log being paged, not of what follows the cursor.
	After *HistoryPosition
	// SkipTotal leaves TotalCount zero instead of counting the log, for a
	// caller that has no use for it (a restricted reader's read-on, which
	// reads many pages and gives no total).
	SkipTotal bool
	// Limit caps the page (non-positive yields an empty page); Offset skips.
	Limit  int
	Offset int
}

// HistoryPosition is an event's place in ReadGlobalHistory's order: its
// record timestamp, then its log position. Take both from the StoredEvent the
// store returned, so the timestamp compares exactly as the store orders it.
type HistoryPosition struct {
	Timestamp time.Time
	Position  int64
}

// DriftScope names one branch for EventStore.CountMainDrift: the branch whose
// own writes define "touched" streams, and the main position it forked from.
type DriftScope struct {
	BranchID     domain.BranchID
	BasePosition int64
}

// DriftCount is how far main has moved under one branch; see
// EventStore.CountMainDrift. Each field is capped at the call's limit.
type DriftCount struct {
	// MainChanges is main's event count after the branch's base position.
	MainChanges int
	// MainChangesOnBranchStreams is the subset of MainChanges on streams the
	// branch itself wrote — the main edits that can diverge from the branch.
	MainChangesOnBranchStreams int
}

// StoredEvent represents an event as stored in the event store.
type StoredEvent struct {
	ID         uuid.UUID       `json:"id"`
	StreamID   uuid.UUID       `json:"stream_id"`
	StreamType string          `json:"stream_type"`
	BranchID   domain.BranchID `json:"branch_id"`
	EventType  string          `json:"event_type"`
	Data       json.RawMessage `json:"data"`
	Metadata   json.RawMessage `json:"metadata,omitempty"`
	Version    int64           `json:"version"`
	Position   int64           `json:"position"`
	Timestamp  time.Time       `json:"timestamp"`
}

// PositionOf returns e's place in ReadGlobalHistory's order.
func (e *StoredEvent) PositionOf() HistoryPosition {
	return HistoryPosition{Timestamp: e.Timestamp, Position: e.Position}
}

// HistoryPage represents a paginated result set of events for history queries.
type HistoryPage struct {
	Events     []StoredEvent `json:"events"`
	TotalCount int           `json:"total_count"`
	HasMore    bool          `json:"has_more"`
}

// eventUpcasters upgrade a stored event's JSON from an older shape to the shape
// its Go type decodes today, by event type (#680, ADR-006). Events are
// append-only (ES-002), so an event type that renames, removes or changes the
// meaning of a field keeps its name and gains an upcaster here instead; the
// log is never rewritten. An upcaster gets the data as stored and must return
// it unchanged when it is already in the current shape, since nothing marks
// which shape an event was written in. If two shapes cannot be told apart
// from the data, add a schema version to the event first.
//
// An additive field needs no upcaster: a missing field decodes to its zero
// value, as BranchID does in a SnapshotCreated written before #839.
var eventUpcasters = map[string]func(data json.RawMessage) (json.RawMessage, error){}

// DecodeMetadata decodes the event's envelope metadata. An event stored with
// none decodes to the zero EventMetadata. Every reader of the envelope decodes
// it here; each decides for itself what an error means.
func (e *StoredEvent) DecodeMetadata() (domain.EventMetadata, error) {
	var metadata domain.EventMetadata
	if len(e.Metadata) == 0 {
		return metadata, nil
	}
	if err := json.Unmarshal(e.Metadata, &metadata); err != nil {
		return domain.EventMetadata{}, fmt.Errorf("decoding %s event metadata: %w", e.EventType, err)
	}
	return metadata, nil
}

// DecodeEvent upgrades the stored event data to its current shape
// (eventUpcasters) and decodes it into a domain event.
func (e *StoredEvent) DecodeEvent() (domain.Event, error) {
	data := e.Data
	if upcast, ok := eventUpcasters[e.EventType]; ok {
		var err error
		if data, err = upcast(data); err != nil {
			return nil, fmt.Errorf("upcast %s: %w", e.EventType, err)
		}
	}
	switch e.EventType {
	case "PersonCreated":
		var event domain.PersonCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "PersonUpdated":
		var event domain.PersonUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "PersonDeleted":
		var event domain.PersonDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "FamilyCreated":
		var event domain.FamilyCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "FamilyUpdated":
		var event domain.FamilyUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "ChildLinkedToFamily":
		var event domain.ChildLinkedToFamily
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "ChildUnlinkedFromFamily":
		var event domain.ChildUnlinkedFromFamily
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "FamilyDeleted":
		var event domain.FamilyDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "GedcomImported":
		var event domain.GedcomImported
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "SourceCreated":
		var event domain.SourceCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "SourceUpdated":
		var event domain.SourceUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "SourceDeleted":
		var event domain.SourceDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "CitationCreated":
		var event domain.CitationCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "CitationUpdated":
		var event domain.CitationUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "CitationDeleted":
		var event domain.CitationDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "MediaCreated":
		var event domain.MediaCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "MediaUpdated":
		var event domain.MediaUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "MediaContentAttached":
		var event domain.MediaContentAttached
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "MediaThumbnailRegenerated":
		var event domain.MediaThumbnailRegenerated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "MediaDeleted":
		var event domain.MediaDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "MediaRestored":
		var event domain.MediaRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "PersonRestored":
		var event domain.PersonRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "FamilyRestored":
		var event domain.FamilyRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "SourceRestored":
		var event domain.SourceRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "CitationRestored":
		var event domain.CitationRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "LifeEventRestored":
		var event domain.LifeEventRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "AttributeRestored":
		var event domain.AttributeRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "AssociationRestored":
		var event domain.AssociationRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "NoteRestored":
		var event domain.NoteRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "MediaTagRestored":
		var event domain.MediaTagRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "EvidenceAnalysisRestored":
		var event domain.EvidenceAnalysisRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "EvidenceConflictRestored":
		var event domain.EvidenceConflictRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "ResearchLogRestored":
		var event domain.ResearchLogRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "ProofSummaryRestored":
		var event domain.ProofSummaryRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "MediaTagCreated":
		var event domain.MediaTagCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "MediaTagUpdated":
		var event domain.MediaTagUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "MediaTagDeleted":
		var event domain.MediaTagDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "NameAdded":
		var event domain.NameAdded
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "NameUpdated":
		var event domain.NameUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "NameRemoved":
		var event domain.NameRemoved
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "SnapshotCreated":
		var event domain.SnapshotCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "SnapshotDeleted":
		var event domain.SnapshotDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "BranchCreated":
		var event domain.BranchCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "BranchUpdated":
		var event domain.BranchUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "BranchDeleted":
		var event domain.BranchDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "BranchMerged":
		var event domain.BranchMerged
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "BranchMergeResumed":
		var event domain.BranchMergeResumed
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "BranchMergeReverted":
		var event domain.BranchMergeReverted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "PersonMerged":
		var event domain.PersonMerged
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "NoteCreated":
		var event domain.NoteCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "NoteUpdated":
		var event domain.NoteUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "NoteDeleted":
		var event domain.NoteDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "SubmitterCreated":
		var event domain.SubmitterCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "SubmitterUpdated":
		var event domain.SubmitterUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "SubmitterDeleted":
		var event domain.SubmitterDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "AssociationCreated":
		var event domain.AssociationCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "AssociationUpdated":
		var event domain.AssociationUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "AssociationDeleted":
		var event domain.AssociationDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "LDSOrdinanceCreated":
		var event domain.LDSOrdinanceCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "LDSOrdinanceUpdated":
		var event domain.LDSOrdinanceUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "LDSOrdinanceDeleted":
		var event domain.LDSOrdinanceDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "RepositoryCreated":
		var event domain.RepositoryCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "RepositoryUpdated":
		var event domain.RepositoryUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "RepositoryDeleted":
		var event domain.RepositoryDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "LifeEventCreated":
		var event domain.LifeEventCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "LifeEventUpdated":
		var event domain.LifeEventUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "LifeEventDeleted":
		var event domain.LifeEventDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "AttributeCreated":
		var event domain.AttributeCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "AttributeUpdated":
		var event domain.AttributeUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "AttributeDeleted":
		var event domain.AttributeDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "EvidenceAnalysisCreated":
		var event domain.EvidenceAnalysisCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "EvidenceAnalysisUpdated":
		var event domain.EvidenceAnalysisUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "EvidenceAnalysisDeleted":
		var event domain.EvidenceAnalysisDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "EvidenceConflictDetected":
		var event domain.EvidenceConflictDetected
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "EvidenceConflictResolved":
		var event domain.EvidenceConflictResolved
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "EvidenceConflictDeleted":
		var event domain.EvidenceConflictDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "ResearchLogCreated":
		var event domain.ResearchLogCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "ResearchLogUpdated":
		var event domain.ResearchLogUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "ResearchLogDeleted":
		var event domain.ResearchLogDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "ProofSummaryCreated":
		var event domain.ProofSummaryCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "ProofSummaryUpdated":
		var event domain.ProofSummaryUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "ProofSummaryDeleted":
		var event domain.ProofSummaryDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "DuplicateDismissed":
		var event domain.DuplicateDismissed
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "DuplicateRestored":
		var event domain.DuplicateRestored
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "PlaceUpdated":
		var event domain.PlaceUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "PlaceAliased":
		var event domain.PlaceAliased
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "PlaceUnaliased":
		var event domain.PlaceUnaliased
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "PlaceSuggestionDismissed":
		var event domain.PlaceSuggestionDismissed
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "ImportedValuesBackfilled":
		var event domain.ImportedValuesBackfilled
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "BrickWallSet":
		var event domain.BrickWallSet
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "BrickWallResolved":
		var event domain.BrickWallResolved
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "BrickWallBackfilled":
		var event domain.BrickWallBackfilled
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "HistoricalEventCreated":
		var event domain.HistoricalEventCreated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "HistoricalEventUpdated":
		var event domain.HistoricalEventUpdated
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "HistoricalEventDeleted":
		var event domain.HistoricalEventDeleted
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "BundledHistoricalEventHidden":
		var event domain.BundledHistoricalEventHidden
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	case "BundledHistoricalEventShown":
		var event domain.BundledHistoricalEventShown
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		return event, nil
	default:
		return nil, errors.New("unknown event type: " + e.EventType)
	}
}

// EncodeEvent creates a StoredEvent from a domain event.
func EncodeEvent(streamID uuid.UUID, streamType string, event domain.Event, version, position int64) (StoredEvent, error) {
	data, err := json.Marshal(event)
	if err != nil {
		return StoredEvent{}, err
	}

	return StoredEvent{
		ID:         uuid.New(),
		StreamID:   streamID,
		StreamType: streamType,
		EventType:  event.EventType(),
		Data:       data,
		Version:    version,
		Position:   position,
		Timestamp:  event.OccurredAt(),
	}, nil
}
