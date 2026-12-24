package command

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// Reverting a merge (#842, ADR-019): appending to main the events that undo
// what a merge replayed, all or nothing, with a record of it on the branch.

// Merge revert errors. Every one of them means nothing was written.
var (
	// ErrMergeIncomplete is returned for a merge a resume still has work to do
	// for: undoing half of it while the rest may still land would exclude
	// neither.
	ErrMergeIncomplete = errors.New("the merge is not finished: resume it before reverting it")
	// ErrMergeAlreadyReverted is returned by a second revert, and by a resume,
	// of a merge that was reverted. A merge is reverted at most once.
	ErrMergeAlreadyReverted = errors.New("the merge has already been reverted")
	// ErrMergeNothingToRevert is returned when a revert would change nothing.
	ErrMergeNothingToRevert = errors.New("the merge has nothing left to revert")
	// ErrMergeRevertUnsupported is returned for a merge that replayed an event
	// nothing undoes (mergeInverses); RevertPlan.Refused lists them.
	ErrMergeRevertUnsupported = errors.New("the merge holds a change that can't be undone")
	// ErrMergeRevertConflicts is returned when main has changed what the merge
	// did and a record has no decision; RevertPlan.Conflicts lists them.
	ErrMergeRevertConflicts = errors.New("records the merge changed have been changed since and need a decision")
	// ErrMergeRevertBlocked is returned when undoing the merge would leave main
	// inconsistent; RevertPlan.Blockers says how.
	ErrMergeRevertBlocked = errors.New("reverting the merge would leave the tree inconsistent")
	// ErrMergeRevertStale is returned when main was written to while the revert
	// was planned.
	ErrMergeRevertStale = errors.New("the tree has changed since the revert was planned")
	// ErrRevertReasonTooLong is returned for a reason over
	// MaxRevertReasonLength characters.
	ErrRevertReasonTooLong = errors.New("the reason for a revert must be 1000 characters or less")
)

// MaxRevertReasonLength is how long a revert's reason can be, in characters,
// as a merge's note.
const MaxRevertReasonLength = 1000

// RevertResolution is a decision about one record a merge changed.
type RevertResolution string

const (
	// RevertRevert undoes what the merge did to the record, whatever main has
	// done to it since.
	RevertRevert RevertResolution = "revert"
	// RevertKeep leaves the record as it is now, all of it.
	RevertKeep RevertResolution = "keep"
)

// RevertOutcome is what a revert does with a record the merge changed.
type RevertOutcome string

const (
	RevertDeleted       RevertOutcome = "deleted"
	RevertRestored      RevertOutcome = "restored"
	RevertChanged       RevertOutcome = "changed"
	RevertKept          RevertOutcome = "kept"
	RevertAlreadyUndone RevertOutcome = "already_undone"
	RevertStayingGone   RevertOutcome = "staying_gone"
)

// RevertRecord is one record the merge changed.
type RevertRecord struct {
	StreamID   uuid.UUID
	EntityType string
	EntityName string
	Outcome    RevertOutcome
	// Reason says why nothing is done, when nothing is.
	Reason string
	// AddedTo are the records of the plan that the merge, which created this
	// one, added it to. Keeping one of them does not keep this one.
	AddedTo []uuid.UUID
}

// RevertConflictReason says why a record needs a decision.
type RevertConflictReason string

const (
	// RevertConflictChanged: a value the merge set has been changed since, or
	// the record was sent with a state and nothing conflicts with it any more.
	RevertConflictChanged RevertConflictReason = "changed"
	// RevertConflictAttached: the merge created the record, and others have
	// been attached to it since, which would go with it.
	RevertConflictAttached RevertConflictReason = "attached"
	// RevertConflictMergedAway: the person has been merged into another since.
	RevertConflictMergedAway RevertConflictReason = "merged_away"
)

// RevertConflict is a record main has changed since the merge.
type RevertConflict struct {
	StreamID   uuid.UUID
	EntityType string
	EntityName string
	Reason     RevertConflictReason
	Detail     string
	// SupportedResolutions are the decisions the record accepts.
	SupportedResolutions []RevertResolution
	// Fields are the values that differ, for a changed record: before the
	// merge, after it and now.
	Fields []query.RevertFieldValues
	// Attached are the records that would be deleted with this one, or, for a
	// tag on someone else's photo, no longer name it.
	Attached []AttachedRecord
	// State identifies the record as it is now and what is attached to it. A
	// decision sent with it is asked for again once they have changed.
	State string
}

// AttachedRecord is a record main attached to one the merge created.
type AttachedRecord struct {
	StreamID   uuid.UUID
	EntityType string
	EntityName string
}

// RevertBlockerKind says what a revert would leave behind.
type RevertBlockerKind string

const (
	// RevertBlockerStillReferenced: undoing the record removes it, and the
	// referenced record still refers to it.
	RevertBlockerStillReferenced RevertBlockerKind = "still_referenced"
	// RevertBlockerMissingReference: the record would refer to one main no
	// longer has.
	RevertBlockerMissingReference RevertBlockerKind = "missing_reference"
	// RevertBlockerDeletesKept: undoing the record deletes one to be kept.
	RevertBlockerDeletesKept RevertBlockerKind = "deletes_kept"
	// RevertBlockerOwnAncestor: a person would be their own ancestor.
	RevertBlockerOwnAncestor RevertBlockerKind = "own_ancestor"
	// RevertBlockerSplitsPrivate: copies of one photo would be private in one
	// place and not in another (#1676).
	RevertBlockerSplitsPrivate RevertBlockerKind = "splits_private"
)

// RevertBlocker names the two records a revert would leave inconsistent.
type RevertBlocker struct {
	// StreamID is the record the merge changed.
	StreamID   uuid.UUID
	EntityType string
	EntityName string
	// ReferencedID is the other one.
	ReferencedID   uuid.UUID
	ReferencedType string
	ReferencedName string
	Kind           RevertBlockerKind
	// Message says what is wrong, naming both.
	Message string

	action revertAction
}

func (b *RevertBlocker) message() string {
	record, other := describeRecord(b.EntityType, b.EntityName), describeRecord(b.ReferencedType, b.ReferencedName)
	switch b.Kind {
	case RevertBlockerStillReferenced:
		if b.action == actUpdate {
			return fmt.Sprintf("Undoing the changes to %s removes a name that %s refers to.", record, other)
		}
		return fmt.Sprintf("Undoing the merge deletes %s, which %s refers to.", record, other)
	case RevertBlockerMissingReference:
		return fmt.Sprintf("Undoing the merge would make %s refer to %s, which is no longer there.", record, other)
	case RevertBlockerDeletesKept:
		return fmt.Sprintf("Undoing the merge deletes %s, and %s, which you chose to keep, with it.", record, other)
	case RevertBlockerOwnAncestor:
		return fmt.Sprintf("Undoing the merge's changes to %s would make %s their own ancestor.", record, other)
	case RevertBlockerSplitsPrivate:
		return fmt.Sprintf("Undoing the merge would leave %s and %s, copies of one file, with different private marks.", record, other)
	}
	return ""
}

func describeRecord(entityType, name string) string {
	kind := "the " + readableKind(recordKind(entityType))
	if name == "" {
		return kind
	}
	return fmt.Sprintf("%s %q", kind, name)
}

// RefusedRecord is a record holding a replayed event that nothing undoes.
type RefusedRecord struct {
	StreamID   uuid.UUID
	EntityType string
	EntityName string
	Reason     string
}

// RevertPlan is what reverting a merge does, or would do.
type RevertPlan struct {
	// RecordCount is how many records it changes, and CountsByType how many of
	// each kind.
	RecordCount  int
	CountsByType map[string]int
	// Records are all the records the merge changed.
	Records []RevertRecord
	// Conflicts are the records that need a decision, decided or not. An
	// undecided one is planned as if it were to be reverted, where it can be.
	Conflicts []RevertConflict
	Blockers  []RevertBlocker
	// Refused are the records whose changes cannot be undone, and Refusal why
	// the merge as a whole cannot be reverted, one of this file's errors or
	// ErrMergeNotClaimed. A refused merge has no plan, except one with nothing
	// to revert.
	Refused []RefusedRecord
	Refusal error
}

// RevertMergeInput asks RevertMerge to undo a branch's merge.
type RevertMergeInput struct {
	BranchID uuid.UUID
	// Reason is why, recorded with the revert. Optional.
	Reason string
	// Resolutions decides records by stream id. Every conflict needs one; any
	// other record the merge changed may be kept.
	Resolutions map[uuid.UUID]RevertResolution
	// Rationales optionally says why, per record in Resolutions.
	Rationales map[uuid.UUID]string
	// States optionally says what each decision was made against, as the
	// record's RevertConflict.State then. A decision whose record has changed
	// since counts as none, and the record as a conflict (#2254).
	States map[uuid.UUID]string
}

// RevertMergeResult is what a revert did, or alongside an error, the plan that
// was refused.
type RevertMergeResult struct {
	Branch     *domain.Branch
	RevertedAt time.Time
	Plan       *RevertPlan
}

// PrecheckRevertInput asks what a revert would do.
type PrecheckRevertInput struct {
	BranchID    uuid.UUID
	Resolutions map[uuid.UUID]RevertResolution
	Rationales  map[uuid.UUID]string
	States      map[uuid.UUID]string
}

// PrecheckRevert returns what RevertMerge would do with the same decisions,
// and writes nothing. A merge that cannot be reverted is a plan with a
// Refusal, not an error.
func (h *Handler) PrecheckRevert(ctx context.Context, input PrecheckRevertInput) (*RevertPlan, error) {
	r, err := h.beginRevert(ctx, input)
	if err != nil {
		return nil, err
	}
	if r.view.Refusal == nil && r.view.RecordCount == 0 && !r.plan.undecided() {
		r.view.Refusal = ErrMergeNothingToRevert
	}
	return r.view, nil
}

// RevertMerge undoes a merge (ADR-019). For each record the merge changed it
// appends to main the event for the merge's net effect: a deleted one is
// restored, a created one deleted, an edited one given its earlier values. It
// rewrites nothing (ES-002).
//
// The record of the revert (domain.BranchMergeReverted, on the branch's own
// stream) and every compensating event go in one append, which also requires
// that main has not moved since it was read, so a revert happens whole or not
// at all and never takes along a record attached meanwhile.
//
// What main has changed since is judged by value and never overwritten without
// a decision (ErrMergeRevertConflicts), nor on one made against an earlier
// state of the record (RevertMergeInput.States), and an outcome that would leave main
// inconsistent is refused (ErrMergeRevertBlocked). On both, and on
// ErrMergeRevertUnsupported, the result carries the plan.
func (h *Handler) RevertMerge(ctx context.Context, input RevertMergeInput) (*RevertMergeResult, error) {
	reason := strings.TrimSpace(input.Reason)
	if utf8.RuneCountInString(reason) > MaxRevertReasonLength {
		return nil, ErrRevertReasonTooLong
	}
	r, err := h.beginRevert(ctx, PrecheckRevertInput{
		BranchID: input.BranchID, Resolutions: input.Resolutions, Rationales: input.Rationales, States: input.States,
	})
	if err != nil {
		return nil, err
	}
	refused := &RevertMergeResult{Branch: r.branch, Plan: r.view}
	switch {
	case r.view.Refusal != nil:
		return refused, r.view.Refusal
	case r.plan.undecided():
		return refused, ErrMergeRevertConflicts
	case len(r.view.Blockers) > 0:
		return refused, ErrMergeRevertBlocked
	case r.view.RecordCount == 0:
		return refused, ErrMergeNothingToRevert
	}

	record := r.recordEvent(reason, input.Resolutions)
	if err := h.appendRevert(ctx, r, record); err != nil {
		return nil, err
	}
	branch, err := h.branchStore.Get(ctx, r.branch.ID)
	if err != nil {
		return nil, fmt.Errorf("re-reading reverted branch: %w", err)
	}
	return &RevertMergeResult{Branch: branch, RevertedAt: record.OccurredAt(), Plan: r.view}, nil
}

// mergeRevert is one request's plan to revert a merge.
type mergeRevert struct {
	branch *domain.Branch
	record mergeRecord
	// plan is nil when the merge is refused before one is made.
	plan       *revertPlan
	view       *RevertPlan
	rationales map[uuid.UUID]string
}

// recordEvent returns the event that records the revert.
func (r *mergeRevert) recordEvent(reason string, resolutions map[uuid.UUID]RevertResolution) domain.BranchMergeReverted {
	decided := make(map[uuid.UUID]string, len(resolutions))
	for id, resolution := range resolutions {
		decided[id] = string(resolution)
	}
	var undone []uuid.UUID
	for _, item := range r.plan.items {
		if item.outcome == RevertAlreadyUndone {
			undone = append(undone, item.id)
		}
	}
	return domain.NewBranchMergeReverted(r.branch.ID, r.record.claim.ID, reason, decided, r.rationales, undone, r.view.RecordCount)
}

// beginRevert reads the merge and plans its revert. A merge that cannot be
// reverted at all is a view with a Refusal.
func (h *Handler) beginRevert(ctx context.Context, input PrecheckRevertInput) (*mergeRevert, error) {
	if h.branchStore == nil {
		return nil, ErrBranchStoreRequired
	}
	for what, given := range map[string]map[uuid.UUID]string{"rationale": input.Rationales, "state": input.States} {
		for id := range given {
			if _, ok := input.Resolutions[id]; !ok {
				return nil, fmt.Errorf("%w: a %s was given for record %s, which has no resolution", ErrUnknownResolution, what, id)
			}
		}
	}
	branch, err := h.branchStore.Get(ctx, input.BranchID)
	if err != nil {
		return nil, err // includes repository.ErrBranchNotFound
	}
	r := &mergeRevert{branch: branch}
	if r.rationales, err = domain.NormalizeResolutionRationales(input.Rationales); err != nil {
		return nil, err
	}

	refusal, err := h.revertRefusal(ctx, r)
	if err != nil {
		return nil, err
	}
	if refusal != nil {
		r.view = refusedPlan(refusal)
		return r, nil
	}

	leave, err := h.restores.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()
	originals, err := h.branchEventIDs(ctx, branch.ID)
	if err != nil {
		return nil, err
	}
	tracker := newMergeTracker(r.record.claim, originals)
	main, err := h.replayMainThrough(ctx, tracker.through(ctx))
	if errors.Is(err, repository.ErrMainMoved) {
		return nil, fmt.Errorf("%w: %w", ErrMergeRevertStale, err)
	}
	if err != nil {
		return nil, fmt.Errorf("replaying the log: %w", err)
	}
	if len(tracker.refused) > 0 {
		r.view = refusedPlan(ErrMergeRevertUnsupported)
		r.view.Refused, err = h.nameRefused(ctx, tracker.refused)
		return r, err
	}

	if r.plan, err = h.newRevertPlan(ctx, main, tracker); err != nil {
		return nil, err
	}
	if err := r.plan.decide(ctx, input.Resolutions, input.States); err != nil {
		return nil, err
	}
	if err := r.plan.build(ctx); err != nil {
		return nil, err
	}
	r.view, err = r.plan.result(ctx)
	return r, err
}

func refusedPlan(refusal error) *RevertPlan {
	return &RevertPlan{
		CountsByType: map[string]int{}, Records: []RevertRecord{}, Conflicts: []RevertConflict{}, Blockers: []RevertBlocker{},
		Refusal: refusal,
	}
}

// revertRefusal reads the merge's record and returns why the merge cannot be
// reverted whatever it did, or nil.
func (h *Handler) revertRefusal(ctx context.Context, r *mergeRevert) (refusal, err error) {
	r.record, _, err = h.readMergeRecord(ctx, r.branch)
	switch {
	case errors.Is(err, ErrMergeNotClaimed):
		return ErrMergeNotClaimed, nil
	case err != nil:
		return nil, err
	case r.record.reverted:
		return ErrMergeAlreadyReverted, nil
	case r.branch.Status != domain.BranchStatusMerged:
		// Claimed, and the registry never told: a resume repairs that.
		return ErrMergeIncomplete, nil
	}
	completeness, err := h.MergeCompleteness(ctx, r.branch)
	if err != nil {
		return nil, fmt.Errorf("checking that the merge is finished: %w", err)
	}
	if completeness.State != MergeStateComplete {
		return ErrMergeIncomplete, nil
	}
	return nil, nil
}

// branchEventIDs returns the payload ids of the branch's own events.
func (h *Handler) branchEventIDs(ctx context.Context, branchID uuid.UUID) (map[uuid.UUID]bool, error) {
	ids := map[uuid.UUID]bool{}
	for after := int64(0); ; {
		page, err := h.eventStore.ReadBranch(ctx, domain.BranchID(branchID), after, restorePageSize)
		if err != nil {
			return nil, fmt.Errorf("reading the branch's events: %w", err)
		}
		if len(page) == 0 {
			return ids, nil
		}
		for i := range page {
			if id, ok := query.PayloadID(&page[i]); ok {
				ids[id] = true
			}
		}
		after = page[len(page)-1].Position
	}
}

func (h *Handler) nameRefused(ctx context.Context, refused []refusedEvent) ([]RefusedRecord, error) {
	names := &revertNames{h: h}
	for _, e := range refused {
		names.want(e.key)
	}
	if err := names.read(ctx); err != nil {
		return nil, err
	}
	out := make([]RefusedRecord, 0, len(refused))
	for _, e := range refused {
		out = append(out, RefusedRecord{StreamID: e.key.id, EntityType: string(e.key.kind), EntityName: names.of(e.key), Reason: e.reason})
	}
	return out, nil
}

// appendRevert appends the revert's record and the plan's writes in one
// transaction, then projects them.
func (h *Handler) appendRevert(ctx context.Context, r *mergeRevert, record domain.BranchMergeReverted) error {
	main := *h
	main.branchID = domain.MainBranchID
	writes, err := r.plan.withFiles(ctx)
	if err != nil {
		return err
	}

	// Ancestry checks elsewhere must not run between this append and its
	// projection.
	if slices.ContainsFunc(writes, func(w streamWrite) bool {
		return slices.ContainsFunc(w.events, func(e domain.Event) bool { return isAncestryAffectingEvent(e.EventType()) })
	}) {
		unlock, err := main.beginBranchAncestryWrite(ctx)
		if err != nil {
			return err
		}
		defer unlock()
	}

	restored := make([]repository.StreamAppend, len(writes))
	for i, w := range writes {
		restored[i] = repository.StreamAppend{
			StreamID: w.streamID, StreamType: w.streamType, Events: w.events,
			ExpectedVersion: w.expectedVersion, Scope: repository.MainScope,
		}
	}
	// This leaves a file's hash in place of its bytes in writes too, whose
	// events it shares, so what is projected is what is appended.
	release, err := h.storeEventFiles(ctx, restored)
	if err != nil {
		return err
	}
	defer release()

	metadata := domain.EventMetadata{
		UserID: domain.ActorFromContext(ctx),
		RevertsMerge: &domain.RevertProvenance{
			BranchID: r.branch.ID, BranchName: r.branch.Name, ClaimID: record.ClaimID,
			RevertID: record.ID, RevertedAt: record.Timestamp, Reason: record.Reason,
		},
	}
	appends := []repository.StreamAppend{{
		StreamID: r.branch.ID, StreamType: branchStreamType, Events: []domain.Event{record},
		ExpectedVersion: r.record.branchVersion, Scope: branchScope(r.branch),
	}}
	for _, a := range restored {
		stamped := make([]domain.Event, len(a.Events))
		for i, event := range a.Events {
			stamped[i] = domain.Stamp(event, metadata, time.Time{})
		}
		a.Events = stamped
		appends = append(appends, a)
	}
	err = h.eventStore.AppendStreams(ctx, appends, repository.ExpectMainHead(r.plan.main.head))
	if errors.Is(err, repository.ErrMainMoved) || errors.Is(err, repository.ErrConcurrencyConflict) {
		return h.lostRevert(ctx, r.branch, err)
	}
	if err != nil {
		return fmt.Errorf("appending the revert: %w", err)
	}

	// The revert is stored: a projection that fails is logged and marked for
	// `myfamily rebuild` by h.project (#845), as in executeStreamsWith.
	_ = h.project(ctx, record, r.record.branchVersion+1, domain.BranchID(r.branch.ID))
	for _, w := range writes {
		for i, event := range w.events {
			if err := main.project(ctx, event, w.expectedVersion+int64(i)+1, domain.MainBranchID); err != nil && isAncestryAffectingEvent(event.EventType()) {
				main.recordAncestryProjectionStale(ctx, event)
			}
		}
	}
	return nil
}

// lostRevert says why an append planned on a tree that has moved was refused:
// another revert of the merge got there first, or something else did.
func (h *Handler) lostRevert(ctx context.Context, branch *domain.Branch, cause error) error {
	record, _, err := h.readMergeRecord(ctx, branch)
	if err != nil {
		return err
	}
	if record.reverted {
		return ErrMergeAlreadyReverted
	}
	return fmt.Errorf("%w: %w", ErrMergeRevertStale, cause)
}
