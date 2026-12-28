// Package command provides CQRS command handlers for the genealogy application.
package command

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// Rollback-related errors.
var (
	ErrRollbackInvalidVersion = errors.New("invalid rollback version: must be positive and less than current version")
	ErrRollbackDeletedEntity  = errors.New("cannot rollback a deleted entity")
	ErrRollbackNoChanges      = errors.New("rollback to current version is a no-op")

	// ErrRollbackNotBranchScoped is returned when a Rollback* command runs on a
	// branch-scoped handler. Rollback reads the current version and the deleted
	// check from main but appends through execute on the handler's scope, so on a
	// branch the expected version comes from main's counter while the append is
	// checked against the branch's independent one. Rolling back within a branch
	// is out of scope for issue #670, so refuse instead of mixing the two scopes.
	// ADR-005 records rollback as mainline-only (#824): the API routes a
	// ?branch= rollback to the branch-scoped handler so this refusal fires, and
	// answers it with 409 rollback_mainline_only.
	ErrRollbackNotBranchScoped = errors.New("rollback is not supported on a branch-scoped handler")
)

// Branch-scope errors.
var (
	// ErrEventTypeNotBranchAware is returned when a branch-scoped handler is
	// asked to emit an event the projector would write main-only. Failing here
	// is deliberate: the alternative is a branch edit silently landing on main.
	ErrEventTypeNotBranchAware = errors.New("event type is not branch-aware")
)

// branchAwareEventTypes is the set of event types whose Projector handlers
// thread the branch scope into their read-model *writes*. It is derived from
// internal/repository/projection.go, not from entity names: an event belongs
// here only when every store call its handler makes is branch-keyed (the
// copy-on-write overlay #669 added for persons, person names, families, family
// children and pedigree edges, #757 extended to life events, attributes and
// associations, #758 to sources, citations and notes, #759 to media
// metadata, and #760 to the GPS artifacts: evidence analyses, evidence
// conflicts, research logs and proof summaries).
//
// Deliberately excluded despite their handler taking a branchID:
//   - LDSOrdinanceCreated — PERMANENT. LDS ordinances are deliberately never
//     branch-scoped, so this entry is not waiting on anything.
//     See docs/adr/005-research-branch-data-model.md, "Entities that stay
//     main-only"; admitting it would contradict that decision.
//
// Issue #676 (branch fan-out) grew this set as the projections and read-model
// tables became branch-aware, and #834 added the last command it refused
// (MergePersons). The exclusion above is permanent. This lives
// next to the guard that uses it so its coupling to the projector stays visible.
var branchAwareEventTypes = map[string]struct{}{
	"PersonCreated":           {},
	"PersonUpdated":           {},
	"PersonDeleted":           {},
	"FamilyCreated":           {},
	"FamilyUpdated":           {},
	"FamilyDeleted":           {},
	"ChildLinkedToFamily":     {},
	"ChildUnlinkedFromFamily": {},
	"NameAdded":               {},
	"NameUpdated":             {},
	"NameRemoved":             {},
	// Person/family facts (#757).
	"LifeEventCreated":   {},
	"LifeEventUpdated":   {},
	"LifeEventDeleted":   {},
	"AttributeCreated":   {},
	"AttributeUpdated":   {},
	"AttributeDeleted":   {},
	"AssociationCreated": {},
	"AssociationUpdated": {},
	"AssociationDeleted": {},
	// Evidence (#758). CitationCreated/Updated/Deleted also rewrite the source's
	// citation count and denormalized title, both resolved on the same branch.
	"SourceCreated":   {},
	"SourceUpdated":   {},
	"SourceDeleted":   {},
	"CitationCreated": {},
	"CitationUpdated": {},
	"CitationDeleted": {},
	"NoteCreated":     {},
	"NoteUpdated":     {},
	"NoteDeleted":     {},
	// Media metadata (#759). The bytes stay shared: MediaUpdated never carries
	// any, and a branch shadow row of a mainline item stores none (the blob rule
	// on repository.ReadModelStore). MediaCreated on a branch is a new id whose
	// origin row is the branch's own.
	"MediaCreated": {},
	"MediaUpdated": {},
	"MediaDeleted": {},
	// Photo tags (ADR-015 §2): each tag is its own aggregate and its
	// projection writes only branch-keyed media_tags rows, resolving its photo
	// and person on the same branch.
	"MediaTagCreated": {},
	"MediaTagUpdated": {},
	"MediaTagDeleted": {},
	// GPS artifacts (#760). Each artifact is its own aggregate. An evidence
	// conflict here is the genealogical finding (two analyses disagree), which
	// CreateEvidenceAnalysis/UpdateEvidenceAnalysis record on the handler's
	// branch — not an ADR-005 merge conflict.
	"EvidenceAnalysisCreated":  {},
	"EvidenceAnalysisUpdated":  {},
	"EvidenceAnalysisDeleted":  {},
	"EvidenceConflictDetected": {},
	"EvidenceConflictResolved": {},
	"ResearchLogCreated":       {},
	"ResearchLogUpdated":       {},
	"ResearchLogDeleted":       {},
	"ProofSummaryCreated":      {},
	"ProofSummaryUpdated":      {},
	"ProofSummaryDeleted":      {},
	// Person merge (#834). Every read and write its projection makes is on the
	// handler's branch (#757-#760 scoped the steps one entity at a time). A
	// branch merge replays it after every stream that mentions the merged
	// person (orderPersonMergesForReplay), the conflict classifier compares
	// it against main's edits of both persons (query.classifyConflicts), and
	// the dangling-reference checks treat its survivor as a person it
	// references and follow the branch's merge chains.
	"PersonMerged": {},
	// Duplicate dismissals (#1036): each pair is its own aggregate and its
	// projection writes only the pair's branch-keyed duplicate_dismissals row.
	// A branch merge replays them like any other branch event; they reference
	// persons only as the pair they describe, so a dangling pair is harmless
	// (it never matches a detected duplicate) and is not a merge blocker.
	"DuplicateDismissed": {},
	"DuplicateRestored":  {},
}

// BranchAwareEventTypes returns the event types a branch-scoped handler may
// emit, sorted. It is the allowlist execute enforces: a command whose events
// are all in this set honors the branch scope, any other command fails with
// ErrEventTypeNotBranchAware. Exported so callers can discover the branch-aware
// surface — and tests can detect drift from internal/repository/projection.go —
// without reading the unexported map.
func BranchAwareEventTypes() []string {
	types := make([]string, 0, len(branchAwareEventTypes))
	for eventType := range branchAwareEventTypes {
		types = append(types, eventType)
	}
	sort.Strings(types)
	return types
}

// RollbackResult contains the result of a rollback operation.
type RollbackResult struct {
	EntityID   uuid.UUID      `json:"entity_id"`
	EntityType string         `json:"entity_type"`
	NewVersion int64          `json:"new_version"`
	Changes    map[string]any `json:"changes"`
	// NotRestored lists what a restore of a deleted record left out.
	NotRestored []NotRestored `json:"not_restored,omitempty"`
}

// Handler processes commands and returns resulting domain events.
//
// A Handler carries a branch scope (ADR-005). Its zero value is the mainline:
// branchID is domain.MainBranchID, which is exactly repository.MainScope, so a
// handler built by any constructor behaves as it did before branches existed. WithBranch returns a scoped copy.
type Handler struct {
	// eventStore is always an attributingEventStore (#1407): every constructor
	// wraps the store it is given, so every append a command makes records the
	// context's actor (invariant ES-009).
	eventStore  repository.EventStore
	readStore   repository.ReadModelStore
	branchStore repository.BranchStore

	// snapshots is the snapshot registry. It serves two roles: the snapshot
	// commands' registry (issue #624), and the event log's head reader, which is
	// where CreateBranch gets a new branch's base position. Both are the same
	// store in production, and snapshots and branch base points are the same
	// primitive anyway — a named pointer to a global Position (ADR-005).
	snapshots repository.SnapshotStore

	projector       *repository.Projector
	rollbackService *query.RollbackService

	// branchService is built internally, like rollbackService, so MergeBranch
	// can reuse the query layer's merge plan (the same one CompareBranch shows
	// a reviewer) without any constructor gaining an argument.
	branchService *query.BranchService

	// mergeStates remembers finished merges for MergeCompleteness (#830).
	// Nil disables the memo.
	mergeStates *mergeStateCache

	// ancestryLocks serializes ancestry checks and writes per branch so
	// concurrent additions targeting different people cannot pass isAncestor
	// together and persist a cycle. Held by pointer so WithBranch copies share it.
	ancestryLocks *branchLockMap

	// restores lets one restore of a deleted record run at a time (#1613). It
	// is a channel, so WithBranch copies share it.
	restores restoreGate

	// Branch scope applied to every append and projection made through execute.
	branchID domain.BranchID

	// transactor runs an import's store step in one transaction (ADR-018).
	// Nil runs it on the handler's own stores with no rollback, as the
	// in-memory transactor does.
	transactor repository.TreeTransactor

	// mediaFiles stores the files new events carry (WithMediaFiles). Nil
	// leaves their bytes in the events.
	mediaFiles MediaFiles

	// mediaLibrary finds the files imported items show (WithMediaLibrary). Nil
	// leaves each item judged by its own type.
	mediaLibrary MediaLibrary
}

type branchLockMap struct {
	mu     sync.Mutex
	mainRW sync.RWMutex
	locks  map[domain.BranchID]*sync.Mutex
	stale  map[domain.BranchID]bool
}

func newBranchLockMap() *branchLockMap {
	return &branchLockMap{
		locks: make(map[domain.BranchID]*sync.Mutex),
		stale: make(map[domain.BranchID]bool),
	}
}

func (m *branchLockMap) branchMutex(branchID domain.BranchID) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	branchMu, ok := m.locks[branchID]
	if !ok {
		branchMu = &sync.Mutex{}
		m.locks[branchID] = branchMu
	}
	return branchMu
}

func (m *branchLockMap) lock(branchID domain.BranchID) func() {
	if m == nil {
		return func() {}
	}
	branchMu := m.branchMutex(branchID)
	if branchID.IsMain() {
		m.mainRW.Lock()
		branchMu.Lock()
		return func() {
			branchMu.Unlock()
			m.mainRW.Unlock()
		}
	}
	// Coordinate with mainline writes via mainRW.RLock so branch ancestry
	// validation cannot observe pre-commit state while a mainline ancestry
	// write has committed and not yet finished projecting or marking stale.
	m.mainRW.RLock()
	branchMu.Lock()
	return func() {
		branchMu.Unlock()
		m.mainRW.RUnlock()
	}
}

func (m *branchLockMap) markStale(branchID domain.BranchID) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.stale[branchID] = true
	m.mu.Unlock()
}

func (m *branchLockMap) isStale(branchID domain.BranchID) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stale[branchID]
}

func (h *Handler) beginBranchAncestryWrite(ctx context.Context) (func(), error) {
	unlock := h.ancestryLocks.lock(h.branchID)
	if err := h.checkAncestryProjectionCurrent(ctx); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

func (h *Handler) checkAncestryProjectionCurrent(ctx context.Context) error {
	if h.ancestryLocks.isStale(h.branchID) || h.ancestryLocks.isStale(domain.MainBranchID) {
		return ErrAncestryProjectionStale
	}
	if h.readStore == nil {
		return nil
	}
	failures, err := h.readStore.ListProjectionFailures(ctx, math.MaxInt32)
	if err != nil {
		return fmt.Errorf("checking projection failures: %w", err)
	}
	for _, f := range failures {
		if (f.BranchID == h.branchID || f.BranchID == domain.MainBranchID) && isAncestryAffectingEvent(f.EventType) {
			return ErrAncestryProjectionStale
		}
	}
	return nil
}

var ancestryFailureLookupTimeout = 5 * time.Second

func (h *Handler) recordAncestryProjectionStale(ctx context.Context, event domain.Event) {
	if h.readStore != nil {
		lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ancestryFailureLookupTimeout)
		failures, err := h.readStore.ListProjectionFailures(lookupCtx, math.MaxInt32)
		cancel()
		if err == nil {
			for _, f := range failures {
				if f.BranchID == h.branchID && f.StreamID == event.AggregateID() && f.EventType == event.EventType() {
					return
				}
			}
		}
	}
	h.ancestryLocks.markStale(h.branchID)
}

func isAncestryAffectingEvent(eventType string) bool {
	switch eventType {
	case "FamilyCreated", "FamilyUpdated", "FamilyDeleted",
		"ChildLinkedToFamily", "ChildUnlinkedFromFamily",
		"PersonMerged", "PersonDeleted",
		"PersonRestored", "FamilyRestored":
		return true
	default:
		return false
	}
}

// NewHandler creates a new command handler. Its projector has no branch registry
// store, so branch-lifecycle events (if any were emitted) would no-op; production
// callers that need the registry use NewHandlerWithBranchStore instead.
func NewHandler(eventStore repository.EventStore, readStore repository.ReadModelStore) *Handler {
	return NewHandlerWithBranchStore(eventStore, readStore, nil)
}

// NewHandlerWithBranchStore creates a command handler whose projector routes
// branch-lifecycle events into the given branch registry store. branchStore may
// be nil (equivalent to NewHandler). It supplies no snapshot store, so
// CreateBranch and the snapshot commands are unavailable — use
// NewHandlerWithBranches for those.
func NewHandlerWithBranchStore(eventStore repository.EventStore, readStore repository.ReadModelStore, branchStore repository.BranchStore) *Handler {
	return NewHandlerWithBranches(eventStore, readStore, branchStore, nil)
}

// NewHandlerWithBranches creates a command handler wired for the full branch and
// snapshot lifecycle: branchStore is the branch registry (the projector writes it
// and DeleteBranch reads it), and snapshots is the snapshot registry, which also
// reports the event log's current head — that head becomes a new branch's base
// position. Either argument may be nil; the affected commands then return a typed
// error rather than panicking.
func NewHandlerWithBranches(eventStore repository.EventStore, readStore repository.ReadModelStore, branchStore repository.BranchStore, snapshots repository.SnapshotStore) *Handler {
	eventStore = withAttribution(eventStore)
	return &Handler{
		eventStore:      eventStore,
		readStore:       readStore,
		branchStore:     branchStore,
		snapshots:       snapshots,
		projector:       repository.NewProjectorWithSnapshots(readStore, branchStore, snapshots),
		rollbackService: query.NewRollbackService(eventStore, readStore),
		branchService:   query.NewBranchService(branchStore, eventStore, query.NewHistoryService(eventStore, readStore)),
		mergeStates:     newMergeStateCache(),
		ancestryLocks:   newBranchLockMap(),
		restores:        newRestoreGate(),
	}
}

// NewHandlerWithRollbackService creates a new command handler with a custom rollback service.
// This is primarily useful for testing.
func NewHandlerWithRollbackService(eventStore repository.EventStore, readStore repository.ReadModelStore, rollbackService *query.RollbackService) *Handler {
	eventStore = withAttribution(eventStore)
	return &Handler{
		eventStore:      eventStore,
		readStore:       readStore,
		projector:       repository.NewProjector(readStore, nil),
		rollbackService: rollbackService,
		branchService:   query.NewBranchService(nil, eventStore, query.NewHistoryService(eventStore, readStore)),
		ancestryLocks:   newBranchLockMap(),
		restores:        newRestoreGate(),
	}
}

// WithBranch returns a shallow copy of the handler whose writes land on b
// instead of main (ADR-005). Scoping is a copy rather than a parameter so that
// none of the existing command signatures change, and rather than a
// context.Context value so the scope stays explicit at the call site:
//
//	res, err := handler.WithBranch(b).UpdatePerson(ctx, input)
//
// A nil branch returns the handler unchanged (still mainline).
//
// # What honors the scope
//
// Every command that routes through execute appends and projects on the branch.
// execute additionally rejects, with ErrEventTypeNotBranchAware, any event the
// projector would write main-only, so the branch-aware surface is exactly the
// commands whose events are all in BranchAwareEventTypes: CreatePerson,
// UpdatePerson, DeletePerson, AddName, UpdateName, DeleteName, CreateFamily,
// UpdateFamily, DeleteFamily, LinkChild, UnlinkChild, CreateAssociation,
// UpdateAssociation, DeleteAssociation, CreateSource, UpdateSource,
// DeleteSource, CreateCitation, UpdateCitation, DeleteCitation, CreateNote,
// UpdateNote, DeleteNote, UploadMedia, UpdateMedia, DeleteMedia,
// CreateEvidenceAnalysis, UpdateEvidenceAnalysis, DeleteEvidenceAnalysis,
// ResolveEvidenceConflict, CreateResearchLog, UpdateResearchLog,
// DeleteResearchLog, CreateProofSummary, UpdateProofSummary,
// DeleteProofSummary and MergePersons. (Life events and attributes have no
// commands of their own yet — GEDCOM import writes them, on main — but their
// events are allowlisted so a branch merge or a future command can carry them.)
//
// MergePersons joined that surface in #834. Every other entity command —
// submitters, repositories and LDS ordinances (main-only by decision, ADR-005
// "Entities that stay main-only") — routes through execute too, so on a
// branch it fails loudly rather than writing main.
//
// # What ignores the scope
//
//   - ImportGedcom appends and projects with a hardcoded main scope, so it stays
//     mainline on a branch-scoped handler instead of failing. Importing onto a
//     branch is a stated non-goal of #670; the HTTP import routes expose no
//     ?branch= parameter and refuse a request that carries one (#825).
//   - CreateBranch, DeleteBranch and MergeBranch take their target branch as an
//     argument and derive their own scopes from it, so the handler's scope is
//     irrelevant. MergeBranch derives two: the branch's own scope for the
//     BranchMerged claim, and repository.MainScope for the replay it writes to
//     main on the branch's behalf.
//
// # What is refused
//
// The Rollback* commands return ErrRollbackNotBranchScoped on a branch-scoped
// handler: they derive the expected version and the deleted check from main, so
// honoring the branch only on the append would mix the two scopes.
func (h *Handler) WithBranch(b *domain.Branch) *Handler {
	if b == nil {
		return h
	}
	scoped := *h
	scoped.branchID = domain.BranchID(b.ID)
	return &scoped
}

// WithTreeTransactor returns a shallow copy of the handler whose GEDCOM
// imports store their records in one transaction of t (ADR-018), so that an
// import that fails or is stopped leaves the tree as it was. t must run on
// the handler's own database.
func (h *Handler) WithTreeTransactor(t repository.TreeTransactor) *Handler {
	scoped := *h
	scoped.transactor = t
	return &scoped
}

// savepointFunc runs fn in a savepoint of a tree transaction: when fn fails,
// its writes are undone and the transaction goes on (repository.TreeTx).
type savepointFunc func(ctx context.Context, fn func() error) error

// inTreeTransaction runs store in one transaction of the handler's
// transactor, giving it a copy of h whose stores are bound to the
// transaction and the transaction's savepoints. store's writes commit
// together when it returns nil, and none of them does otherwise. It is the
// one place an import's transaction begins (ADR-018). The copy's projector
// defers the sources' citation counts, which store must flush before it
// returns (repository.Projector.WithDeferredCitationCounts).
//
// Only the copy's eventStore, readStore and projector are bound to the
// transaction; branchStore, snapshots, rollbackService and branchService
// still run on the database, outside it. store must not write through them:
// on SQLite such a write waits for the transaction's write lock until the
// busy timeout fails it, and a read through them does not see the import.
func (h *Handler) inTreeTransaction(ctx context.Context, store func(tx *Handler, savepoint savepointFunc) error) error {
	transactor := h.transactor
	if transactor == nil {
		transactor = memory.NewTreeTransactor(h.eventStore, h.readStore)
	}
	return transactor.InTreeTransaction(ctx, func(tx repository.TreeTx) error {
		bound := *h
		bound.eventStore = withAttribution(tx.Events())
		bound.readStore = tx.ReadModel()
		bound.projector = repository.NewProjectorWithSnapshots(tx.ReadModel(), h.branchStore, h.snapshots).WithDeferredCitationCounts()
		return store(&bound, tx.Savepoint)
	})
}

// appendScope is the handler's branch scope in event-store form. For an
// unscoped handler this equals repository.MainScope.
func (h *Handler) appendScope() repository.AppendScope {
	return repository.AppendScope{BranchID: h.branchID}
}

// project applies one already-appended event to the read model. A failure is
// reported (logged, and recorded as a projection-failure marker) before it is
// returned, because the event is in the log either way and the read model now
// lags it (#845). Every projection a command makes after an append goes
// through here.
func (h *Handler) project(ctx context.Context, event domain.Event, version int64, branchID domain.BranchID) error {
	err := h.projector.Project(ctx, event, version, branchID)
	if err != nil {
		repository.ReportProjectionFailure(ctx, h.readStore, event, version, branchID, err)
	}
	return err
}

// execute appends one stream's events, projects them, and returns the
// stream's new version. It is executeStreams for a single stream.
func (h *Handler) execute(ctx context.Context, streamID string, streamType string, events []domain.Event, expectedVersion int64) (int64, error) {
	id, err := parseUUID(streamID)
	if err != nil {
		return 0, err
	}
	versions, err := h.executeStreams(ctx, streamWrite{streamID: id, streamType: streamType, events: events, expectedVersion: expectedVersion})
	if err != nil {
		return 0, err
	}
	return versions[0], nil
}

// streamWrite is one stream's share of a command's events: execute's
// arguments for that stream. One without events is check-only (ADR-014): it
// stores nothing, and only fails the command when the stream is not at
// expectedVersion. A command adds one for each stream it relies on but does
// not write.
type streamWrite struct {
	streamID        uuid.UUID
	streamType      string
	events          []domain.Event
	expectedVersion int64
}

// executeStreams is the one write path of every command (ADR-014). It appends
// every write in one event-store transaction, so a command's events are stored
// all together or not at all, even across streams; then, only after that
// commit, it projects them in order. It returns each write's new stream
// version, in the order given. A command that writes more than one stream
// passes all of its writes in ONE call: two calls are two transactions, and a
// failure in the second leaves the first stored.
//
// The commands that write more than one stream (ADR-014 records why each is
// handled so):
//   - one call: UpdateMedia and RollbackMedia (the item and its media group's
//     private marks and the owner's other profile photo mark), UploadMedia
//     (a new profile photo and the owner's other mark), LinkMedia (the copy
//     and the group recorded on the item), DeleteMediaEverywhere (the item
//     and its group's copies), DeleteMedia, DeletePerson, DeleteFamily and
//     DeleteSource (the delete and the files it hands on to the copies of the
//     media it removes, #1868), CreateEvidenceAnalysis
//     and UpdateEvidenceAnalysis (the analysis and any new evidence conflict
//     it causes), and a rollback that restores a deleted record (the record,
//     every record its delete removed and the links it took, #1613), and
//     RevertMerge (the record of the revert and every event that undoes the
//     merge, #842), which appends on two scopes and so calls AppendStreams
//     itself.
//   - one call per stream, by design: PromoteBranchResearchLogs (each log is
//     an independent promotion), RegenerateSidewaysThumbnails (each photo's
//     thumbnail stands alone, and a rerun does the rest, #2029), ImportGedcom (a bulk import whose store step
//     is one tree transaction, a savepoint per record, so it is all or
//     nothing: a record that fails is rolled back alone and reported, and an
//     import that fails or is stopped leaves the tree as it was, ADR-018), and
//     MergeBranch/ResumeMerge (a claimed replay that ResumeMerge finishes
//     after a failure). ImportGedcom, MergeBranch and ResumeMerge append
//     through the event store directly, not through here, as do the
//     single-stream branch and snapshot commands.
func (h *Handler) executeStreams(ctx context.Context, writes ...streamWrite) ([]int64, error) {
	return h.executeStreamsWith(ctx, nil, writes...)
}

// executeStreamsWith is executeStreams with options for the append, such as
// the main head a plan was made at (repository.ExpectMainHead).
func (h *Handler) executeStreamsWith(ctx context.Context, opts []repository.AppendOption, writes ...streamWrite) ([]int64, error) {
	appends := make([]repository.StreamAppend, len(writes))
	for i, w := range writes {
		a, err := h.prepareAppend(ctx, w)
		if err != nil {
			return nil, err
		}
		appends[i] = a
	}

	// A file is stored before the event that refers to it (ADR-020 §1).
	release, err := h.storeEventFiles(ctx, appends)
	if err != nil {
		return nil, err
	}
	defer release()

	if err := h.eventStore.AppendStreams(ctx, appends, opts...); err != nil {
		return nil, err
	}

	// Project events to read model (synchronous for MVP)
	versions := make([]int64, len(appends))
	for i, a := range appends {
		newVersion := a.ExpectedVersion
		if newVersion < 0 {
			newVersion = 0
		}
		for _, event := range a.Events {
			newVersion++
			// The event is already appended, so a projection failure does not fail
			// the command: h.project has logged it and recorded a marker, and
			// `myfamily rebuild` brings the read model back in line (#845). If an
			// ancestry-affecting event fails to project, subsequent ancestry writes
			// on this branch are blocked until rebuild repairs the projection.
			if err := h.project(ctx, event, newVersion, h.branchID); err != nil {
				if isAncestryAffectingEvent(event.EventType()) {
					h.recordAncestryProjectionStale(ctx, event)
				}
			}
		}
		versions[i] = newVersion
	}
	return versions, nil
}

// prepareAppend turns one write into the event-store entry executeStreams
// appends: it refuses events the handler's branch cannot carry, canonicalizes
// the events, and fills in the branch scope.
func (h *Handler) prepareAppend(ctx context.Context, w streamWrite) (repository.StreamAppend, error) {
	// On a branch, refuse events the projector would write main-only: appending
	// them would tag the event with the branch but land the projection on main.
	if !h.branchID.IsMain() {
		for _, event := range w.events {
			if _, ok := branchAwareEventTypes[event.EventType()]; !ok {
				return repository.StreamAppend{}, fmt.Errorf("%w: %s", ErrEventTypeNotBranchAware, event.EventType())
			}
		}
	}

	// Give every changes map the shape it will have once decoded from the log,
	// so the synchronous projection sees exactly what a replay or merge will
	// see (issue #848). A copy, so the caller's slice is left untouched.
	canonical := make([]domain.Event, len(w.events))
	for i, event := range w.events {
		c, err := repository.CanonicalizeChanges(event)
		if err != nil {
			return repository.StreamAppend{}, err
		}
		canonical[i] = c
	}

	// Append on the handler's branch scope. A branch append that checks a
	// version also reports the branch's cross-stream shadow row version, if
	// any, so a first branch write expects exactly the version the branch's
	// read showed (#844; see repository.AppendScope).
	scope := h.appendScope()
	if !h.branchID.IsMain() && w.expectedVersion >= 0 {
		overlay, err := h.branchOverlayVersion(ctx, w.streamType, w.streamID)
		if err != nil {
			return repository.StreamAppend{}, err
		}
		scope.OverlayVersion = overlay
	}

	return repository.StreamAppend{
		StreamID:        w.streamID,
		StreamType:      w.streamType,
		Events:          canonical,
		ExpectedVersion: w.expectedVersion,
		Scope:           scope,
	}, nil
}

// RollbackPerson rolls back a person to a specific version.
// It computes the changes needed and generates a compensating PersonUpdated event.
// A deleted person comes back first (restoreDeleted), as in every Rollback*.
func (h *Handler) RollbackPerson(ctx context.Context, personID uuid.UUID, targetVersion int64) (*RollbackResult, error) {
	if deleted, err := h.restorableDelete(ctx, "Person", personID, targetVersion); err != nil {
		return nil, err
	} else if deleted != nil {
		return h.restoreDeleted(ctx, "Person", deleted, targetVersion)
	}
	return h.rollbackEntity(ctx, "Person", personID, targetVersion, func(id uuid.UUID) (bool, error) {
		person, err := h.readStore.GetPerson(ctx, domain.MainBranchID, id)
		if err != nil {
			return false, err
		}
		return person == nil, nil
	}, nil)
}

// RollbackFamily rolls back a family to a specific version.
// It computes the changes needed and generates a compensating FamilyUpdated event.
func (h *Handler) RollbackFamily(ctx context.Context, familyID uuid.UUID, targetVersion int64) (*RollbackResult, error) {
	// Refuse branch-scoped rollback before locking or reading anything so
	// callers receive ErrRollbackNotBranchScoped regardless of branch state.
	if !h.branchID.IsMain() {
		return nil, ErrRollbackNotBranchScoped
	}

	if deleted, err := h.restorableDelete(ctx, "Family", familyID, targetVersion); err != nil {
		return nil, err
	} else if deleted != nil {
		return h.restoreDeleted(ctx, "Family", deleted, targetVersion)
	}

	unlock, err := h.beginBranchAncestryWrite(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()

	return h.rollbackEntity(ctx, "Family", familyID, targetVersion, func(id uuid.UUID) (bool, error) {
		family, err := h.readStore.GetFamily(ctx, domain.MainBranchID, id)
		if err != nil {
			return false, err
		}
		return family == nil, nil
	}, func(changes map[string]any) ([]streamWrite, error) {
		if err := h.resolveFamilyRollback(ctx, familyID, changes); err != nil {
			return nil, err
		}
		return nil, h.validateFamilyRollbackPartners(ctx, familyID, changes)
	})
}

// resolveFamilyRollback points the partners a rollback of a family sets at the
// people main has now (references).
func (h *Handler) resolveFamilyRollback(ctx context.Context, familyID uuid.UUID, changes map[string]any) error {
	family, err := h.readStore.GetFamily(ctx, domain.MainBranchID, familyID)
	if err != nil {
		return fmt.Errorf("getting family %s: %w", familyID, err)
	}
	if family == nil {
		return repository.ErrConcurrencyConflict // gone since the rollback began
	}
	refs := h.liveReferences("Family", familyID)
	partner1, err := refs.partnerAsked(ctx, changes, "partner1_id", family.Partner1ID)
	if err != nil {
		return err
	}
	partner2, err := refs.partnerAsked(ctx, changes, "partner2_id", family.Partner2ID)
	if err != nil {
		return err
	}
	_, sets1 := changes["partner1_id"]
	_, sets2 := changes["partner2_id"]
	if (sets1 || sets2) && partner1 != nil && partner2 != nil && *partner1 == *partner2 {
		return ErrRestorePartnersMerged
	}
	return nil
}

func (h *Handler) validateFamilyRollbackPartners(ctx context.Context, familyID uuid.UUID, changes map[string]any) error {
	for _, field := range []string{"partner1_id", "partner2_id"} {
		raw, ok := changes[field]
		if !ok || raw == nil {
			continue
		}
		s, ok := raw.(string)
		if !ok || s == "" {
			continue
		}
		partnerID, err := uuid.Parse(s)
		if err != nil {
			return fmt.Errorf("%w: invalid %s in rollback changes: %w", ErrInvalidFamilyInput, field, err)
		}
		if err := h.checkPartnerNotDescendant(ctx, familyID, partnerID); err != nil {
			return err
		}
	}
	return nil
}

// RollbackSource rolls back a source to a specific version.
// It computes the changes needed and generates a compensating SourceUpdated event.
func (h *Handler) RollbackSource(ctx context.Context, sourceID uuid.UUID, targetVersion int64) (*RollbackResult, error) {
	if deleted, err := h.restorableDelete(ctx, "Source", sourceID, targetVersion); err != nil {
		return nil, err
	} else if deleted != nil {
		return h.restoreDeleted(ctx, "Source", deleted, targetVersion)
	}
	return h.rollbackEntity(ctx, "Source", sourceID, targetVersion, func(id uuid.UUID) (bool, error) {
		source, err := h.readStore.GetSource(ctx, domain.MainBranchID, id)
		if err != nil {
			return false, err
		}
		return source == nil, nil
	}, nil)
}

// RollbackCitation rolls back a citation to a specific version.
// It computes the changes needed and generates a compensating CitationUpdated event.
func (h *Handler) RollbackCitation(ctx context.Context, citationID uuid.UUID, targetVersion int64) (*RollbackResult, error) {
	if deleted, err := h.restorableDelete(ctx, "Citation", citationID, targetVersion); err != nil {
		return nil, err
	} else if deleted != nil {
		return h.restoreDeleted(ctx, "Citation", deleted, targetVersion)
	}
	return h.rollbackEntity(ctx, "Citation", citationID, targetVersion, func(id uuid.UUID) (bool, error) {
		citation, err := h.readStore.GetCitation(ctx, domain.MainBranchID, id)
		if err != nil {
			return false, err
		}
		return citation == nil, nil
	}, func(changes map[string]any) ([]streamWrite, error) {
		citation, err := h.readStore.GetCitation(ctx, domain.MainBranchID, citationID)
		if err != nil {
			return nil, fmt.Errorf("getting citation %s: %w", citationID, err)
		}
		if citation == nil {
			return nil, repository.ErrConcurrencyConflict // gone since the rollback began
		}
		refs := h.liveReferences("Citation", citationID)
		return nil, refs.resolveCitationChanges(ctx, domain.CitationCreated{
			SourceID: citation.SourceID, FactOwnerID: citation.FactOwnerID, FactID: citation.FactID,
		}, changes)
	})
}

// compensatingEvent is the update event of entityType that applies a
// rollback's changes.
func compensatingEvent(entityType string, entityID uuid.UUID, changes map[string]any) (domain.Event, error) {
	switch entityType {
	case "Person":
		return domain.NewPersonUpdated(entityID, changes), nil
	case "Family":
		return domain.NewFamilyUpdated(entityID, changes), nil
	case "Source":
		return domain.NewSourceUpdated(entityID, changes), nil
	case "Citation":
		return domain.NewCitationUpdated(entityID, changes), nil
	case "Media":
		return domain.NewMediaUpdated(entityID, changes), nil
	case "HistoricalEvent":
		return domain.NewHistoricalEventUpdated(entityID, changes), nil
	}
	return nil, errors.New("unsupported entity type for rollback: " + entityType)
}

// goneWithoutDelete is the refusal to roll back an entity main no longer has
// though its stream ends in no restorable delete, naming the survivor of a
// merged person and telling a media item deleted itself from one that went
// with its owner.
func (h *Handler) goneWithoutDelete(ctx context.Context, entityType string, entityID uuid.UUID) error {
	events, err := h.mainStream(ctx, entityID)
	if err != nil {
		return err
	}
	if events[0].EventType != entityType+"Created" {
		return query.ErrNoEvents // another type's id
	}
	if entityType == "Media" && events[len(events)-1].EventType == "MediaDeleted" {
		return ErrRollbackDeletedMedia
	}
	if entityType != "Person" {
		return ErrRollbackDeletedEntity
	}
	merges, err := h.mergedInto(ctx)
	if err != nil {
		return err
	}
	if _, merged := merges[entityID]; !merged {
		return ErrRollbackDeletedEntity
	}
	survivor, err := query.LivePerson(ctx, h.readStore, merges, &entityID)
	if err != nil {
		return err
	}
	if survivor == nil {
		return ErrRollbackDeletedEntity
	}
	person, err := h.readStore.GetPerson(ctx, domain.MainBranchID, *survivor)
	if err != nil {
		return fmt.Errorf("getting survivor %s: %w", *survivor, err)
	}
	if person == nil {
		return ErrRollbackDeletedEntity // gone since
	}
	return &MergedAwayError{SurvivorID: *survivor, SurvivorName: person.FullName}
}

// MergedAwayError is the ErrRollbackDeletedEntity of a person merged into
// another, whom it names.
type MergedAwayError struct {
	SurvivorID   uuid.UUID
	SurvivorName string
}

func (e *MergedAwayError) Error() string {
	return fmt.Sprintf("cannot rollback a person merged into %s (%s)", e.SurvivorName, e.SurvivorID)
}

func (e *MergedAwayError) Unwrap() error { return ErrRollbackDeletedEntity }

// rollbackEntity is a generic helper that handles the rollback logic for any entity type.
// The isDeleted function checks if the entity is currently deleted in the read model.
// related, when non-nil, returns writes to other streams the rollback's changes
// call for; they are appended in the same transaction as the rollback (ADR-014).
// It runs before the compensating event is built and may delete a change the
// entity cannot take; a rollback left with no changes is a no-op.
func (h *Handler) rollbackEntity(ctx context.Context, entityType string, entityID uuid.UUID, targetVersion int64, isDeleted func(uuid.UUID) (bool, error), related func(changes map[string]any) ([]streamWrite, error)) (*RollbackResult, error) {
	// Rollback is mainline-only (issue #670): the version and deleted checks below
	// read main while execute would append on the handler's scope, so a
	// branch-scoped rollback would compare a main-derived version against the
	// branch's own counter. Refuse before doing any of that work.
	if !h.branchID.IsMain() {
		return nil, ErrRollbackNotBranchScoped
	}

	// Validate target version is positive
	if targetVersion < 1 {
		return nil, ErrRollbackInvalidVersion
	}

	// Get current version from event store, on main per the guard above.
	currentVersion, err := h.eventStore.GetStreamVersion(ctx, entityID, domain.MainBranchID)
	if err != nil {
		return nil, fmt.Errorf("getting stream version: %w", err)
	}
	// GetStreamVersion reports a stream with no events as version 0, not an
	// error; surface that as "no history" rather than an invalid target version.
	if currentVersion == 0 {
		return nil, query.ErrNoEvents
	}

	// An entity gone with no restorable delete on its stream was merged away or
	// removed with its owner (restoreDeleted handles the rest).
	deleted, err := isDeleted(entityID)
	if err != nil {
		return nil, fmt.Errorf("checking if entity is deleted: %w", err)
	}
	if deleted {
		return nil, h.goneWithoutDelete(ctx, entityType, entityID)
	}

	// Validate target version is less than current version
	if targetVersion >= currentVersion {
		if targetVersion == currentVersion {
			return nil, ErrRollbackNoChanges
		}
		return nil, ErrRollbackInvalidVersion
	}

	target, err := h.rollbackService.GetStateAtVersion(ctx, entityType, entityID, targetVersion)
	if err != nil {
		return nil, fmt.Errorf("getting target state: %w", err)
	}
	if target.IsDeleted {
		return nil, ErrRollbackInvalidVersion // a delete undone since is no state to go back to
	}

	// Compute rollback changes using RollbackService
	changes, err := h.rollbackService.ComputeRollbackChanges(ctx, entityType, entityID, targetVersion)
	if err != nil {
		return nil, fmt.Errorf("computing rollback changes: %w", err)
	}

	var more []streamWrite
	if related != nil && len(changes.Changes) > 0 {
		if more, err = related(changes.Changes); err != nil {
			return nil, err
		}
	}

	// If no changes needed, this is a no-op
	if len(changes.Changes) == 0 {
		return &RollbackResult{
			EntityID:   entityID,
			EntityType: entityType,
			NewVersion: currentVersion,
			Changes:    changes.Changes,
		}, nil
	}

	event, err := compensatingEvent(entityType, entityID, changes.Changes)
	if err != nil {
		return nil, err
	}

	// Append event with optimistic locking, with any related writes.
	writes := append([]streamWrite{{streamID: entityID, streamType: entityType, events: []domain.Event{event}, expectedVersion: currentVersion}}, more...)
	versions, err := h.executeStreams(ctx, writes...)
	if err != nil {
		return nil, fmt.Errorf("executing rollback event: %w", err)
	}
	newVersion := versions[0]

	return &RollbackResult{
		EntityID:   entityID,
		EntityType: entityType,
		NewVersion: newVersion,
		Changes:    changes.Changes,
	}, nil
}
