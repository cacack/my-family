package query

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Where a merge-record decision was taken (MergeRecordDecision.DecidedAt).
const (
	MergeDecidedAtMerge  = "merge"
	MergeDecidedAtResume = "resume"
)

// MergeRecord is what a merged branch's own stream says about its merge
// (#832): when, why, what was decided and what was left behind. It is read
// from the BranchMerged claim and any BranchMergeResumed records, never
// recomputed from the diff, so it shows the decisions as they were taken.
type MergeRecord struct {
	ClaimID          uuid.UUID `json:"claim_id"`
	MergedAt         time.Time `json:"merged_at"`
	MergedAtPosition int64     `json:"merged_at_position"`
	Note             string    `json:"note,omitempty"`

	// MergedBy is the user ID of who merged the branch, read from the claim's
	// envelope metadata (#1407). Empty for a merge made before accounts
	// existed or in open mode.
	MergedBy string `json:"merged_by,omitempty"`
	// MergedByName is the display name of the user MergedBy names, when that
	// user still exists.
	MergedByName string `json:"merged_by_name,omitempty"`

	// Recorded is false for a claim written before #832, which recorded only
	// its note and replay plan. Its decisions are then derived from that plan:
	// every entity the branch changed that the plan left out was kept as the
	// mainline had it, but whether that was a conflict or an exclusion, and
	// the conflict's kind, were not recorded.
	Recorded bool `json:"recorded"`

	// ReplayedEventCount is how many branch events the merge set out to
	// replay; nil when the claim did not record it.
	ReplayedEventCount *int `json:"replayed_event_count,omitempty"`

	// SkippedStreamIDs are the entities whose branch changes were not
	// replayed, as the plan now stands (a resume can add to them). Never nil.
	SkippedStreamIDs []uuid.UUID `json:"skipped_stream_ids"`
	// skippedTypes are the record types of SkippedStreamIDs, so redaction can
	// ask about each record directly (#1590).
	skippedTypes map[uuid.UUID]string

	// Decisions are the conflict decisions — and any decision a resume took —
	// in the order they were recorded. Exclusions are the entities left
	// behind without a conflict. Never nil.
	Decisions  []MergeRecordDecision  `json:"decisions"`
	Exclusions []MergeRecordExclusion `json:"exclusions"`

	// ResumeCount is how many resumes recorded decisions for this merge.
	ResumeCount int `json:"resume_count"`

	// PreMergeSnapshotID is the mainline snapshot the merge took before it
	// claimed the branch (#833); nil when it took none.
	PreMergeSnapshotID *uuid.UUID `json:"pre_merge_snapshot_id,omitempty"`

	// ReplayedThroughPosition is the log position of the last change the
	// merge (and any resume of it) replayed onto the mainline: with the
	// pre-merge snapshot, the exact range the merge's effect lies in. For a
	// merge that replayed nothing it is the merge's own claim, so the range
	// holds none of the merge's changes. nil when the last replayed change is
	// not known: none carrying this merge's provenance was found, or the scan
	// that looks for them was cut short before it found every one the plan
	// called for (see replayedThroughPosition).
	ReplayedThroughPosition *int64 `json:"replayed_through_position,omitempty"`

	// RevertedAt is when the merge was undone (#842), RevertedBy who did it
	// (empty as MergedBy is), and RevertReason why, when they said. nil for a
	// merge that stands.
	RevertedAt     *time.Time `json:"reverted_at,omitempty"`
	RevertedBy     string     `json:"reverted_by,omitempty"`
	RevertedByName string     `json:"reverted_by_name,omitempty"`
	RevertReason   string     `json:"revert_reason,omitempty"`
}

// MergeRecordDecision is one decision on a merge record.
type MergeRecordDecision struct {
	StreamID   uuid.UUID `json:"stream_id"`
	EntityType string    `json:"entity_type"`
	EntityName string    `json:"entity_name"`
	// Kind is the conflict class, empty when it was not recorded (a resume's
	// decision about a stream that was not a conflict at the merge, or a
	// pre-#832 claim).
	Kind       string   `json:"kind,omitempty"`
	Fields     []string `json:"fields,omitempty"`
	DeletedBy  string   `json:"deleted_by,omitempty"`
	Resolution string   `json:"resolution"`
	Rationale  string   `json:"rationale,omitempty"`
	DecidedAt  string   `json:"decided_at"`
}

// MergeRecordExclusion is one entity a merge left behind.
type MergeRecordExclusion struct {
	StreamID   uuid.UUID `json:"stream_id"`
	EntityType string    `json:"entity_type"`
	EntityName string    `json:"entity_name"`
	Rationale  string    `json:"rationale,omitempty"`
}

// mergeMarkers is a branch's merge claim, its resume records in the order they
// were appended, and the record of its revert.
type mergeMarkers struct {
	claim domain.BranchMerged
	// claimPosition is the claim's own log position: after the pre-merge
	// snapshot and before the first replayed change.
	claimPosition int64
	// claimedBy is the user ID the claim's envelope metadata records.
	claimedBy string
	resumes   []domain.BranchMergeResumed
	// reverted records the merge's revert (#842), nil when it stands, and
	// revertedBy the user ID its envelope metadata names.
	reverted   *domain.BranchMergeReverted
	revertedBy string
}

// replayPlan is the replay plan as it now stands: the latest resume's, or
// the claim's. nil for a claim that recorded no plan (before #685).
func (m *mergeMarkers) replayPlan() map[uuid.UUID]int64 {
	if n := len(m.resumes); n > 0 {
		return m.resumes[n-1].ReplayStreamVersions
	}
	return m.claim.ReplayStreamVersions
}

// readMergeMarkers reads a branch's own stream for its merge claim, resume and
// revert records. ok is false when the branch was never claimed. The stream holds
// only the branch's lifecycle events, so the read is small.
func (s *BranchService) readMergeMarkers(ctx context.Context, branchID uuid.UUID) (mergeMarkers, bool, error) {
	stored, err := s.eventStore.ReadStream(ctx, branchID)
	if err != nil {
		return mergeMarkers{}, false, fmt.Errorf("read branch stream: %w", err)
	}
	own := make([]repository.StoredEvent, 0, len(stored))
	for i := range stored {
		if stored[i].BranchID == domain.BranchID(branchID) {
			own = append(own, stored[i])
		}
	}
	sort.Slice(own, func(i, j int) bool { return own[i].Version < own[j].Version })

	var (
		markers mergeMarkers
		claimed bool
	)
	for i := range own {
		switch own[i].EventType {
		case "BranchMerged":
			if claimed {
				continue // the claim is a compare-and-set: the first one is it
			}
			if err := json.Unmarshal(own[i].Data, &markers.claim); err != nil {
				return mergeMarkers{}, false, fmt.Errorf("decode merge claim: %w", err)
			}
			markers.claimPosition = own[i].Position
			markers.claimedBy = decodeEventMetadata(&own[i]).UserID
			claimed = true
		case "BranchMergeResumed":
			var resumed domain.BranchMergeResumed
			if err := json.Unmarshal(own[i].Data, &resumed); err != nil {
				return mergeMarkers{}, false, fmt.Errorf("decode merge resume record: %w", err)
			}
			markers.resumes = append(markers.resumes, resumed)
		case "BranchMergeReverted":
			markers.reverted = &domain.BranchMergeReverted{}
			if err := json.Unmarshal(own[i].Data, markers.reverted); err != nil {
				return mergeMarkers{}, false, fmt.Errorf("decode merge revert record: %w", err)
			}
			markers.revertedBy = decodeEventMetadata(&own[i]).UserID
		}
	}
	return markers, claimed, nil
}

// buildMergeRecord assembles a merged branch's merge record from its markers.
// branchEvents are the branch's own mutation events: the entities it changed,
// which a pre-#832 claim's record is derived from and which the final skipped
// list is read against. Entities the markers do not name are named in one
// batched lookup through the branch's view.
func (s *BranchService) buildMergeRecord(ctx context.Context, branch *domain.Branch, markers mergeMarkers, branchEvents []repository.StoredEvent) (*MergeRecord, error) {
	claim := markers.claim
	record := &MergeRecord{
		ClaimID:            claim.ID,
		MergedAt:           claim.Timestamp,
		MergedAtPosition:   claim.MergedAtPosition,
		Note:               claim.Note,
		MergedBy:           markers.claimedBy,
		Recorded:           claim.HasRecord(),
		ReplayedEventCount: claim.ReplayedEventCount,
		SkippedStreamIDs:   []uuid.UUID{},
		Decisions:          []MergeRecordDecision{},
		Exclusions:         []MergeRecordExclusion{},
		ResumeCount:        len(markers.resumes),
		PreMergeSnapshotID: claim.PreMergeSnapshotID,
	}

	touched := branchStreamIDs(branchEvents)
	typeOf := make(map[uuid.UUID]string, len(touched))
	for i := range branchEvents {
		if _, seen := typeOf[branchEvents[i].StreamID]; !seen {
			typeOf[branchEvents[i].StreamID] = conflictEntityType(&branchEvents[i])
		}
	}

	if record.Recorded {
		for _, d := range claim.Resolutions {
			record.Decisions = append(record.Decisions, MergeRecordDecision{
				StreamID: d.StreamID, EntityType: d.EntityType, EntityName: d.EntityName,
				Kind: d.Kind, Fields: d.Fields, DeletedBy: d.DeletedBy,
				Resolution: d.Resolution, Rationale: d.Rationale, DecidedAt: MergeDecidedAtMerge,
			})
		}
		for _, e := range claim.Exclusions {
			record.Exclusions = append(record.Exclusions, MergeRecordExclusion{
				StreamID: e.StreamID, EntityType: e.EntityType, EntityName: e.EntityName, Rationale: e.Rationale,
			})
		}
	} else if claim.ReplayStreamVersions != nil {
		// A pre-#832 claim: what its plan left out was kept as main had it.
		for _, streamID := range touched {
			if _, replayed := claim.ReplayStreamVersions[streamID]; replayed {
				continue
			}
			record.Exclusions = append(record.Exclusions, MergeRecordExclusion{
				StreamID: streamID, EntityType: typeOf[streamID], Rationale: claim.ResolutionRationales[streamID],
			})
		}
	}

	// A resume's decisions supersede whatever the claim said about the same
	// entity; they are listed as decisions, taken at the resume.
	plan := claim.ReplayStreamVersions
	for _, resumed := range markers.resumes {
		plan = resumed.ReplayStreamVersions
		ids := make([]uuid.UUID, 0, len(resumed.Resolutions))
		for streamID := range resumed.Resolutions {
			ids = append(ids, streamID)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
		for _, streamID := range ids {
			decision := MergeRecordDecision{
				StreamID: streamID, EntityType: typeOf[streamID], Resolution: resumed.Resolutions[streamID],
				Rationale: resumed.Rationales[streamID], DecidedAt: MergeDecidedAtResume,
			}
			record.Decisions, record.Exclusions = supersede(record.Decisions, record.Exclusions, &decision)
			record.Decisions = append(record.Decisions, decision)
		}
	}

	if plan != nil {
		for _, streamID := range touched {
			if _, replayed := plan[streamID]; !replayed {
				record.SkippedStreamIDs = append(record.SkippedStreamIDs, streamID)
			}
		}
	} else if claim.SkippedStreamIDs != nil {
		record.SkippedStreamIDs = append(record.SkippedStreamIDs, claim.SkippedStreamIDs...)
	}
	record.skippedTypes = skippedTypes(record, typeOf)

	if err := s.nameMergeRecord(ctx, branch, record); err != nil {
		return nil, err
	}
	s.addRevert(ctx, record, markers)
	return record, nil
}

// addRevert adds the merge's revert, if any, to its record, and names who
// merged and who reverted it.
func (s *BranchService) addRevert(ctx context.Context, record *MergeRecord, markers mergeMarkers) {
	if markers.reverted != nil {
		record.RevertedAt = &markers.reverted.Timestamp
		record.RevertedBy, record.RevertReason = markers.revertedBy, markers.reverted.Reason
	}
	var users []string
	for _, id := range []string{record.MergedBy, record.RevertedBy} {
		if id != "" {
			users = append(users, id)
		}
	}
	if len(users) > 0 {
		names := s.historyService.displayNames(ctx, users)
		record.MergedByName, record.RevertedByName = names[record.MergedBy], names[record.RevertedBy]
	}
}

// skippedTypes are the record types of record's skipped streams: as the
// branch's events touched them, else as a decision or exclusion names them.
// A stream of no known type is left out, so redaction treats it as protected.
func skippedTypes(record *MergeRecord, typeOf map[uuid.UUID]string) map[uuid.UUID]string {
	named := map[uuid.UUID]string{}
	for _, d := range record.Decisions {
		named[d.StreamID] = d.EntityType
	}
	for _, e := range record.Exclusions {
		named[e.StreamID] = e.EntityType
	}
	types := make(map[uuid.UUID]string, len(record.SkippedStreamIDs))
	for _, id := range record.SkippedStreamIDs {
		if typ := typeOf[id]; typ != "" {
			types[id] = typ
		} else if typ := named[id]; typ != "" {
			types[id] = typ
		}
	}
	return types
}

// supersede drops the claim's entry for decision's stream, carrying over what
// the claim knew about it that the resume record does not (its name, and the
// conflict it was).
func supersede(decisions []MergeRecordDecision, exclusions []MergeRecordExclusion, decision *MergeRecordDecision) ([]MergeRecordDecision, []MergeRecordExclusion) {
	keptDecisions := decisions[:0]
	for _, d := range decisions {
		if d.StreamID != decision.StreamID {
			keptDecisions = append(keptDecisions, d)
			continue
		}
		decision.EntityName, decision.Kind, decision.Fields, decision.DeletedBy = d.EntityName, d.Kind, d.Fields, d.DeletedBy
		if decision.EntityType == "" {
			decision.EntityType = d.EntityType
		}
	}
	keptExclusions := exclusions[:0]
	for _, e := range exclusions {
		if e.StreamID != decision.StreamID {
			keptExclusions = append(keptExclusions, e)
			continue
		}
		decision.EntityName = e.EntityName
		if decision.EntityType == "" {
			decision.EntityType = e.EntityType
		}
	}
	return keptDecisions, keptExclusions
}

// nameMergeRecord names, in one batched lookup, every entry the markers did
// not name (a resume's decisions, a pre-#832 claim's exclusions).
func (s *BranchService) nameMergeRecord(ctx context.Context, branch *domain.Branch, record *MergeRecord) error {
	var refs []EntityRef
	for _, d := range record.Decisions {
		if d.EntityName == "" && d.EntityType != "" {
			refs = append(refs, EntityRef{EntityType: d.EntityType, ID: d.StreamID})
		}
	}
	for _, e := range record.Exclusions {
		if e.EntityName == "" && e.EntityType != "" {
			refs = append(refs, EntityRef{EntityType: e.EntityType, ID: e.StreamID})
		}
	}
	if len(refs) == 0 {
		return nil
	}
	names, err := s.NameEntities(ctx, domain.BranchID(branch.ID), refs)
	if err != nil {
		return fmt.Errorf("name merge record entities: %w", err)
	}
	for i := range record.Decisions {
		if d := &record.Decisions[i]; d.EntityName == "" {
			d.EntityName = names[EntityRef{EntityType: d.EntityType, ID: d.StreamID}]
		}
	}
	for i := range record.Exclusions {
		if e := &record.Exclusions[i]; e.EntityName == "" {
			e.EntityName = names[EntityRef{EntityType: e.EntityType, ID: e.StreamID}]
		}
	}
	return nil
}

// withoutReplayedCopies drops from main's side of a merged branch's diff the
// events that are this branch's own changes replayed by its merge, and those
// that undid them again (#842), and returns how many replays it dropped. Without it, a merged branch's compare lists
// every change twice — once on the branch, once as if main had made it
// independently — and reports every replayed entity as changed on both sides.
//
// A copy is recognised by its merge provenance (#832), or, for a merge
// recorded before provenance was stamped, by its payload id: replay
// re-appends each branch event decoded, so the copy carries the original's
// id (the same test ResumeMerge uses to find what already landed).
func withoutReplayedCopies(branchID uuid.UUID, branchEvents, mainEvents []repository.StoredEvent) ([]repository.StoredEvent, int) {
	originals := make(map[uuid.UUID]bool, len(branchEvents))
	for i := range branchEvents {
		if id, ok := PayloadID(&branchEvents[i]); ok {
			originals[id] = true
		}
	}
	kept := make([]repository.StoredEvent, 0, len(mainEvents))
	dropped := 0
	for i := range mainEvents {
		if isReplayedCopy(branchID, originals, &mainEvents[i]) {
			dropped++
			continue
		}
		if meta, err := mainEvents[i].DecodeMetadata(); err == nil && meta.RevertsMerge != nil && meta.RevertsMerge.BranchID == branchID {
			continue
		}
		kept = append(kept, mainEvents[i])
	}
	return kept, dropped
}

// isReplayedCopy reports whether a main event is branchID's merge replaying
// one of originals.
func isReplayedCopy(branchID uuid.UUID, originals map[uuid.UUID]bool, evt *repository.StoredEvent) bool {
	// Metadata that does not decode says nothing either way, so the
	// payload-id test below decides, as it does for an unstamped copy.
	if meta, err := evt.DecodeMetadata(); err == nil && meta.MergedFromBranch != nil {
		return meta.MergedFromBranch.BranchID == branchID
	}
	id, ok := PayloadID(evt)
	return ok && originals[id]
}

// PayloadID reads the event id from a stored payload (domain.BaseEvent.ID).
func PayloadID(evt *repository.StoredEvent) (uuid.UUID, bool) {
	var payload struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(evt.Data, &payload); err != nil || payload.ID == uuid.Nil {
		return uuid.Nil, false
	}
	return payload.ID, true
}

// replayedThroughPosition returns the log position the merge's effect ends
// at: the last of main's events that the merge claimed by markers replayed.
// ok is false when that position is not known.
//
// mainEvents is main's tail on the branch's streams in ascending order, capped
// at maxComparisonEvents. When the cap was not hit, the last stamped copy in
// it is the last one there is. When it was hit, later mainline edits to the
// same entities may have filled the scan, and the last copy found is still
// the last one there is provided every copy the plan called for was found:
// the plan replays every branch event on the streams it names, so that count
// is known exactly whenever the branch's own scan was complete.
//
// A plan that replays nothing is complete before it starts: the merge
// changed nothing, and its effect ends at its own claim, which sits after the
// pre-merge snapshot and before anything a replay would append — so the range
// from the snapshot to it is empty of the merge's changes.
func replayedThroughPosition(markers *mergeMarkers, diff *branchDiffSources) (position int64, ok bool) {
	expected := -1 // unknown
	if plan := markers.replayPlan(); plan != nil && !diff.branchTruncated {
		expected = 0
		for i := range diff.branchEvents {
			if _, replayed := plan[diff.branchEvents[i].StreamID]; replayed {
				expected++
			}
		}
	}
	if expected == 0 {
		return markers.claimPosition, markers.claimPosition > 0
	}
	last, found, count := lastReplayedPosition(markers.claim.ID, diff.mainEvents)
	if !found {
		return 0, false
	}
	if !diff.mainTruncated || (expected > 0 && count >= expected) {
		return last, true
	}
	return 0, false
}

// lastReplayedPosition returns the log position of the last of mainEvents that
// the merge claimed by claimID replayed, recognised by the merge provenance
// every replayed event is stamped with (#832), and how many such copies it
// found. ok is false when none is found: a merge recorded before provenance
// was stamped, or a replay that has not yet reached the mainline.
func lastReplayedPosition(claimID uuid.UUID, mainEvents []repository.StoredEvent) (position int64, ok bool, count int) {
	for i := range mainEvents {
		meta, err := mainEvents[i].DecodeMetadata()
		if err != nil || meta.MergedFromBranch == nil {
			continue
		}
		if meta.MergedFromBranch.ClaimID == claimID {
			count++
			if mainEvents[i].Position > position {
				position, ok = mainEvents[i].Position, true
			}
		}
	}
	return position, ok, count
}
