package command

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// citationOutcome is what the replay of one stream leaves a citation citing.
type citationOutcome struct {
	// deleted is true when the stream ends with CitationDeleted.
	deleted bool
	// repointed is true when the stream sets the citation's source (a create,
	// or an update carrying source_id); sourceID is then the last one set.
	repointed bool
	sourceID  uuid.UUID
}

// citationOutcomeOf folds a stream's citation events into the source the
// citation ends up citing. Events that are not citation events are ignored.
func citationOutcomeOf(group streamGroup) (citationOutcome, error) {
	var out citationOutcome
	for i := range group.events {
		evt := group.events[i]
		if evt.EventType == "CitationDeleted" {
			out.deleted = true
			continue
		}
		sourceID, sets, err := citedSource(evt)
		if err != nil {
			return out, err
		}
		if !sets {
			continue
		}
		if domain.CreatedEventType(evt.EventType) == "CitationCreated" {
			out = citationOutcome{}
		}
		out.repointed, out.sourceID = true, sourceID
	}
	return out, nil
}

// citedSource returns the source one citation event makes the citation cite:
// a CitationCreated's or CitationRestored's source, or the source_id a CitationUpdated sets. sets is
// false for any other event, and for an update that leaves the source alone.
func citedSource(evt repository.StoredEvent) (sourceID uuid.UUID, sets bool, err error) {
	switch domain.CreatedEventType(evt.EventType) {
	case "CitationCreated":
		var payload struct {
			SourceID uuid.UUID `json:"source_id"`
		}
		if err := json.Unmarshal(evt.Data, &payload); err != nil {
			return uuid.Nil, false, fmt.Errorf("decoding citation create on stream %s: %w", evt.StreamID, err)
		}
		return payload.SourceID, true, nil
	case "CitationUpdated":
		var payload struct {
			Changes map[string]any `json:"changes"`
		}
		if err := json.Unmarshal(evt.Data, &payload); err != nil {
			return uuid.Nil, false, fmt.Errorf("decoding citation update on stream %s: %w", evt.StreamID, err)
		}
		raw, ok := payload.Changes["source_id"].(string)
		if !ok {
			return uuid.Nil, false, nil
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			return uuid.Nil, false, fmt.Errorf("decoding citation update on stream %s: source_id %q: %w", evt.StreamID, raw, err)
		}
		return id, true, nil
	}
	return uuid.Nil, false, nil
}

// orderEvidenceForReplay reorders the replay's stream groups so that citation
// replay never runs against a source in the wrong state (#758).
//
// The replay is one Append per stream, so a citation stream's events all land
// before or all land after a source stream's. The projection resolves a
// citation's source on main at the moment the citation event lands: to bump
// that source's citation_count and denormalize its title. The branch's own
// first-touch order gets both halves of that wrong:
//
//   - A citation re-pointed (or created) at a source the branch created after
//     first touching the citation would replay before that source exists on
//     main — the citation moves but keeps the old title, and the new source's
//     count is never bumped.
//
//   - A source the branch deletes after re-pointing main's citation away from
//     it, but touched before that citation, would replay first — and the
//     store's source→citation cascade would delete main's citation before its
//     re-point lands.
//
// So: every source stream that survives the replay goes first (the citations
// can then find it), every source stream that ends deleted goes last (by then
// every citation has left it, which checkSourceDeleteOrphansNothing and the
// branch's ErrSourceHasCitations guard ensure), and all other streams keep
// their relative first-touch order in between. Sources do not reference any
// other replayed aggregate, so moving them cannot break another ordering.
//
// Media gets the same treatment for its person and family owners (#759): a
// media upload whose owner's stream deletes that owner is moved to just
// before the owner's stream (see moveMediaBeforeOwnerDelete), so the upload
// lands before the delete that cascades it away — as it did on the branch.
//
// A person merge (#834) goes after every stream that mentions a person it
// merges away (see orderPersonMergesForReplay), so the merge re-links on main
// what the branch had re-linked.
func orderEvidenceForReplay(groups []streamGroup) ([]streamGroup, error) {
	ordered := make([]streamGroup, 0, len(groups))
	var middle, last []streamGroup
	for _, group := range groups {
		switch {
		case !isSourceStream(group.streamType):
			middle = append(middle, group)
		case groupDeletesSource(group):
			last = append(last, group)
		default:
			ordered = append(ordered, group)
		}
	}
	middle, err := moveMediaBeforeOwnerDelete(middle)
	if err != nil {
		return nil, err
	}
	// Person merges (#834) go after every stream that mentions a person they
	// merge away. A source stream never names a person, so this cannot need
	// to cross the source groups on either side.
	middle, err = orderPersonMergesForReplay(middle)
	if err != nil {
		return nil, err
	}
	ordered = append(ordered, middle...)
	return append(ordered, last...), nil
}

// moveMediaBeforeOwnerDelete moves each media stream that uploads an item to
// a person or family whose own stream (also in groups) deletes it to just
// before that owner stream, keeping every other stream's relative order.
//
// First-touch order can put the owner first: a branch that creates (or edits)
// a person, uploads a photo of them, then deletes them touches the person
// before the photo, so the person's delete would replay before the upload and
// the upload would land on a person main no longer has — the media-owner rule
// refuses that. On the branch the delete came after the upload and cascaded
// it, so replaying the upload first reproduces the branch's result. A media
// stream references nothing but its owner, so moving it earlier cannot break
// another ordering; and an owner that is merged away rather than deleted
// (PersonMerged lands on the survivor's stream) is not moved around.
func moveMediaBeforeOwnerDelete(groups []streamGroup) ([]streamGroup, error) {
	pos := make(map[uuid.UUID]int, len(groups))
	for i, group := range groups {
		pos[group.streamID] = i
	}
	// before[i] lists the media streams to emit just ahead of groups[i].
	before := map[int][]int{}
	moved := map[int]bool{}
	for i, group := range groups {
		if !isMediaStream(group.streamType) {
			continue
		}
		entityType, ownerID, ok, err := mediaUploadOf(group)
		if err != nil {
			return nil, err
		}
		if !ok || (entityType != "person" && entityType != "family") {
			continue
		}
		ownerPos, replayed := pos[ownerID]
		if !replayed || ownerPos > i || !groupDeletes(groups[ownerPos], mediaOwnerDeleteEvents[entityType]) {
			continue
		}
		before[ownerPos] = append(before[ownerPos], i)
		moved[i] = true
	}
	if len(moved) == 0 {
		return groups, nil
	}
	ordered := make([]streamGroup, 0, len(groups))
	for i, group := range groups {
		for _, m := range before[i] {
			ordered = append(ordered, groups[m])
		}
		if !moved[i] {
			ordered = append(ordered, group)
		}
	}
	return ordered, nil
}

// isSourceStream reports whether a stream type is a source's. Source streams
// are written as both "Source" (commands) and "source" (GEDCOM import).
func isSourceStream(streamType string) bool {
	return strings.EqualFold(streamType, "source")
}

// isCitationStream reports whether a stream type is a citation's ("Citation"
// from commands, "citation" from GEDCOM import).
func isCitationStream(streamType string) bool {
	return strings.EqualFold(streamType, "citation")
}

// isNoteStream reports whether a stream type is a note's ("Note" from
// commands, "note" from GEDCOM import).
func isNoteStream(streamType string) bool {
	return strings.EqualFold(streamType, "note")
}

// groupDeletesSource reports whether a stream's replay deletes its source.
func groupDeletesSource(group streamGroup) bool {
	return groupDeletes(group, "SourceDeleted")
}

// createsSource reports whether a replay group leaves its source in existence
// on main by itself: a source stream that creates the source and does not end
// by deleting it.
func createsSource(group streamGroup) bool {
	if !isSourceStream(group.streamType) || groupDeletesSource(group) {
		return false
	}
	for i := range group.events {
		if group.events[i].EventType == "SourceCreated" {
			return true
		}
	}
	return false
}

// evidencePlan is what the evidence checks need to know about a replay.
type evidencePlan struct {
	// replayed holds every stream whose branch events are, or will be, on
	// main once the replay is done — for a merge, every stream not resolved
	// to main; for a resume, also the streams already on main.
	replayed map[uuid.UUID]streamGroup

	// removed names the streams whose entity main has removed since the
	// merge was claimed (resume only; see streamsRemovedOnMain). Replaying
	// such a source or media-owner stream restores nothing, so it does not
	// count as one main will have.
	removed map[uuid.UUID]bool

	// order is each stream's position in the replay order
	// (orderEvidenceForReplay), which the media-owner rule needs: an owner the
	// replay deletes must delete it AFTER the upload lands.
	order map[uuid.UUID]int

	// landed names the streams already on main (resume only). A landed
	// stream that deletes a media owner or a GPS subject has already deleted
	// it, whatever its place in the order.
	landed map[uuid.UUID]bool

	// basePosition is the branch's fork point. The GPS subject-delete rule
	// (checkSubjectDeleteOrphansNoGPS) asks whether main wrote an artifact's
	// stream after it.
	basePosition int64

	// mergedInto maps each person a still-to-be-appended PersonMerged merges
	// away to the person it merges them into (#834). A media owner or GPS
	// subject main will not have is fine when the replay merges them into one
	// it will: the merge re-links the item to the survivor, as it did on the
	// branch.
	mergedInto map[uuid.UUID]uuid.UUID

	// mediaMergedInto is mergedInto with the person merges a resume finds
	// already on main as well (#1868). It answers who owns a media item after
	// the merge: a resume re-projects a landed merge whose projection failed
	// before it replays the rest, and that moves the merged person's media to
	// the survivor then, though main's read model does not show it yet.
	mediaMergedInto map[uuid.UUID]uuid.UUID

	// undecided names the streams with a merge conflict the caller has not
	// resolved yet (merge only). The merge will refuse with ErrMergeConflicts
	// until they are, so the GPS edit rule (checkGPSSubjectSurvives) leaves
	// them to the conflict report rather than pre-empt it; once a conflict is
	// decided, the rule applies to its stream like any other — an edit_edit
	// conflict resolved "branch" says nothing about whether main still has
	// the artifact. A resume never has an undecided conflict: a stream it
	// cannot vouch for is made pending instead.
	undecided map[uuid.UUID]bool
}

// collectEvidenceBlockers is the evidence and media half of
// validateNoDanglingReferences (#758, #759). A citation lives on its own
// stream and names a source on another, and a media item names its owner on
// another, so per-aggregate resolutions and per-aggregate conflict detection
// all miss four shapes:
//
//   - A replayed citation that ends up citing a source main will not have —
//     deleted on main after the fork, or excluded by a "main" resolution. The
//     projection saves such a citation anyway, with a blank source title, so
//     main would gain an orphaned citation.
//
//   - A replayed SourceDeleted while main still has citations of that source
//     that the replay does not delete or re-point — typically one main added
//     after the fork, which the branch never saw when its own delete guard
//     (ErrSourceHasCitations) ran. The store's source→citation cascade would
//     delete those citations on main with no CitationDeleted event and no
//     conflict shown.
//
//   - A replayed media upload whose owner (person, family or source) will not
//     exist on main when the upload lands (#759) — deleted on main after the
//     fork, excluded by a "main" resolution, or deleted by the branch itself in
//     a stream that still replays first (a person or family owner's delete
//     does not: moveMediaBeforeOwnerDelete puts the upload ahead of it). The
//     projection saves the media row without
//     checking its owner, so main would gain an orphaned media item.
//
//   - A replayed PersonDeleted, FamilyDeleted or SourceDeleted while main has a
//     media item of that owner it wrote to after the branch's delete (#759) —
//     typically an upload the branch never saw. The store's owner→media
//     cascade would delete it from main with no MediaDeleted event and no
//     conflict shown (checkOwnerDeleteOrphansNoMedia).
//
//   - A replayed GPS artifact (evidence analysis, evidence conflict, research
//     log or proof summary; #760) whose final subject — the person or family it
//     is about — will not exist on main when it lands, by the same rule as the
//     media owner. The projection saves the artifact without checking its
//     subject, so main would gain research about nothing.
//
//   - A replayed edit of a GPS artifact main no longer has. Main's
//     DeletePerson/DeleteFamily cascade removes a subject's artifacts with no
//     event on their streams, so per-stream conflict detection sees nothing,
//     and the replayed update lands on a missing row as a silent no-op: the
//     branch's research would be dropped with no conflict shown.
//
//   - A replayed PersonDeleted/FamilyDeleted while main has GPS artifacts about
//     that subject the branch never saw — added or changed on main after the
//     fork — and the replay does not itself delete or re-point first. The
//     store's cascade would delete them from main with no event and no
//     conflict shown (the GPS counterpart of checkSourceDeleteOrphansNothing).
//
//   - A replayed private-mark change on some items of a media group and not
//     the others (#1676; collectMediaGroupBlockers).
//
//   - A replayed delete of the item that stores a media group's file, or of
//     its owner, while linked copies stay on main (#1868;
//     collectMediaFileBlockers).
//
//   - A replayed person-merge drop of a media item while the places that merge
//     carried to the group's kept item will not land on main (#2079;
//     collectCarriedPlaceBlockers).
//
// All are refused before the claim, like the dangling child link; every
// breach is collected into list rather than stopping at the first (#831).
// ResumeMerge applies the same rules through checkEvidence (see
// danglingAutoPlannedStreams and validateResumeReferences), and the
// media-group rule through validateResumeEvidence.
func (h *Handler) collectEvidenceBlockers(ctx context.Context, mergePlan *query.MergePlan, groups []streamGroup, resolutions map[uuid.UUID]MergeResolution, list *blockerList) error {
	plan := evidencePlan{
		replayed:     make(map[uuid.UUID]streamGroup, len(groups)),
		order:        replayOrder(groups),
		basePosition: mergePlan.Branch.BasePosition,
		undecided:    make(map[uuid.UUID]bool, len(mergePlan.Conflicts)),
	}
	for _, group := range groups {
		if resolutions[group.streamID] != ResolveMain {
			plan.replayed[group.streamID] = group
		}
	}
	mergedInto, err := pendingPersonMerges(plan.replayed, nil)
	if err != nil {
		return err
	}
	plan.mergedInto, plan.mediaMergedInto = mergedInto, mergedInto

	// A stream with an undecided merge conflict is the conflict machinery's to
	// report first: a main-side delete of a GPS artifact is an edit-vs-delete
	// conflict whose only supported resolution skips the branch's stream, so
	// it must not be pre-empted here by a dangling-reference refusal. A
	// decided conflict gets no such pass: "main" leaves the stream out of
	// the replay, and "branch" replays it, so the rules must hold.
	for _, conflict := range mergePlan.Conflicts {
		if _, decided := resolutions[conflict.StreamID]; !decided {
			plan.undecided[conflict.StreamID] = true
		}
	}

	for _, group := range groups {
		if _, ok := plan.replayed[group.streamID]; !ok {
			continue
		}
		if err := h.checkEvidence(ctx, group, plan, list); err != nil {
			return err
		}
	}
	return h.collectMediaGroupBlockers(ctx, plan, groups, domain.BranchID(mergePlan.Branch.ID), list)
}

// replayOrder maps each stream to its position in the replay order.
func replayOrder(groups []streamGroup) map[uuid.UUID]int {
	order := make(map[uuid.UUID]int, len(groups))
	for i, group := range groups {
		order[group.streamID] = i
	}
	return order
}

// checkEvidence applies the evidence rules — the two citation/source rules
// (#758), the two media-owner rules (#759) and the three GPS artifact rules
// (#760) — to one stream the replay will append. Every breach is added to
// list as a blocker; an error is a failure to check.
func (h *Handler) checkEvidence(ctx context.Context, group streamGroup, plan evidencePlan, list *blockerList) error {
	if err := h.checkCitationSourceSurvives(ctx, group, plan, list); err != nil {
		return err
	}
	if err := h.checkSourceDeleteOrphansNothing(ctx, group, plan.replayed, list); err != nil {
		return err
	}
	if err := h.checkOwnerDeleteOrphansNoMedia(ctx, group, plan, list); err != nil {
		return err
	}
	if err := h.checkMediaOwnerSurvives(ctx, group, plan, list); err != nil {
		return err
	}
	if err := h.checkGPSSubjectSurvives(ctx, group, plan, list); err != nil {
		return err
	}
	if err := h.checkTagPhotoSurvives(ctx, group, plan, list); err != nil {
		return err
	}
	return h.checkSubjectDeleteOrphansNoGPS(ctx, group, plan, list)
}

// mediaOwnerDeleteEvents maps a media owner's entity type to the event that
// deletes that owner (and, through the store's cascade, its media).
var mediaOwnerDeleteEvents = map[string]string{
	"person": "PersonDeleted",
	"family": "FamilyDeleted",
	"source": "SourceDeleted",
}

// isMediaStream reports whether a stream type is a media item's ("Media" from
// commands, "media" from GEDCOM import).
func isMediaStream(streamType string) bool {
	return strings.EqualFold(streamType, "media")
}

// mediaUploadOf reports the owner a media stream's replay uploads the item to.
// ok is false when the stream creates nothing (a metadata edit of an existing
// item, whose owner is main's business) or ends by deleting the item.
func mediaUploadOf(group streamGroup) (entityType string, entityID uuid.UUID, ok bool, err error) {
	for _, evt := range group.events {
		switch evt.EventType {
		case "MediaCreated":
			entityType, entityID, err = mediaOwnerOf(evt)
			if err != nil {
				return "", uuid.Nil, false, err
			}
			ok = true
		case "MediaDeleted":
			ok = false
		}
	}
	return entityType, entityID, ok, nil
}

// mediaOwnerOf decodes the owner a MediaCreated attaches its item to.
func mediaOwnerOf(evt repository.StoredEvent) (entityType string, entityID uuid.UUID, err error) {
	var payload struct {
		EntityType string    `json:"entity_type"`
		EntityID   uuid.UUID `json:"entity_id"`
	}
	if err := json.Unmarshal(evt.Data, &payload); err != nil {
		return "", uuid.Nil, fmt.Errorf("decoding media create on stream %s: %w", evt.StreamID, err)
	}
	return payload.EntityType, payload.EntityID, nil
}

// groupDeletes reports whether a stream's replay contains the given event type.
func groupDeletes(group streamGroup, eventType string) bool {
	for _, evt := range group.events {
		if evt.EventType == eventType {
			return true
		}
	}
	return false
}

// checkMediaOwnerSurvives refuses a replayed media upload whose owner will not
// exist on main when the upload lands. An owner the replay itself deletes is
// fine only when its stream replays AFTER the media stream: the owner's delete
// then cascades the item on main exactly as it did on the branch. Replayed the
// other way round — or, on a resume, already landed on main — the upload would
// land on an owner that is already gone. On a resume an owner main removed
// since the claim is gone whatever its replayed stream holds.
func (h *Handler) checkMediaOwnerSurvives(ctx context.Context, group streamGroup, plan evidencePlan, list *blockerList) error {
	entityType, entityID, ok, err := mediaUploadOf(group)
	if err != nil || !ok {
		return err
	}
	deleteEvent, known := mediaOwnerDeleteEvents[entityType]
	if !known {
		list.add(streamBlocker(group, BlockerMissingMediaOwner, entityID, entityType,
			"the branch's media %s is attached to an unknown entity type %q", group.streamID, entityType))
		return nil
	}
	survives, err := h.mediaOwnerSurvives(ctx, group, entityType, entityID, deleteEvent, plan)
	if err != nil || survives {
		return err
	}
	// A person owner the replay merges into another (#834) is re-linked by
	// that merge, which replays after this upload (orderPersonMergesForReplay):
	// the item ends up on the survivor, as it did on the branch.
	if survivor, merged := finalMergeSurvivor(entityID, plan.mergedInto); merged && entityType == "person" {
		survives, err = h.mediaOwnerSurvives(ctx, group, entityType, survivor, deleteEvent, plan)
		if err != nil || survives {
			return err
		}
	}
	list.add(streamBlocker(group, BlockerMissingMediaOwner, entityID, entityType,
		"the branch's media %s is attached to %s %s, but that %s will not exist on main when the media lands "+
			"(deleted there, excluded by a \"main\" resolution, or deleted earlier in the replay)",
		group.streamID, entityType, entityID, entityType))
	return nil
}

// mediaOwnerSurvives reports whether a media owner will exist on main when the
// media stream lands (see checkMediaOwnerSurvives).
func (h *Handler) mediaOwnerSurvives(ctx context.Context, group streamGroup, entityType string, entityID uuid.UUID, deleteEvent string, plan evidencePlan) (bool, error) {
	if ownerGroup, replaysOwner := plan.replayed[entityID]; replaysOwner {
		deletesLater := groupDeletes(ownerGroup, deleteEvent) &&
			!plan.landed[entityID] && plan.order[entityID] > plan.order[group.streamID]
		return !plan.removed[entityID] && (!groupDeletes(ownerGroup, deleteEvent) || deletesLater), nil
	}
	return h.mediaOwnerOnMain(ctx, entityType, entityID)
}

// mediaOwnerOnMain reports whether main currently has the given media owner.
func (h *Handler) mediaOwnerOnMain(ctx context.Context, entityType string, entityID uuid.UUID) (bool, error) {
	var found bool
	var err error
	switch entityType {
	case "person":
		var p *repository.PersonReadModel
		p, err = h.readStore.GetPerson(ctx, domain.MainBranchID, entityID)
		found = p != nil
	case "family":
		var f *repository.FamilyReadModel
		f, err = h.readStore.GetFamily(ctx, domain.MainBranchID, entityID)
		found = f != nil
	case "source":
		var s *repository.SourceReadModel
		s, err = h.readStore.GetSource(ctx, domain.MainBranchID, entityID)
		found = s != nil
	}
	if err != nil {
		return false, fmt.Errorf("checking %s %s on main: %w", entityType, entityID, err)
	}
	return found, nil
}

// checkCitationSourceSurvives refuses a replayed citation stream whose final
// source will not exist on main once the replay is done. Only the FINAL source
// matters: a citation created on a source and later re-pointed lands on the
// second one, and one the branch deleted cites nothing.
func (h *Handler) checkCitationSourceSurvives(ctx context.Context, group streamGroup, plan evidencePlan, list *blockerList) error {
	outcome, err := citationOutcomeOf(group)
	if err != nil {
		return err
	}
	if outcome.deleted || !outcome.repointed {
		return nil
	}
	survives, err := h.sourceSurvivesReplay(ctx, outcome.sourceID, plan)
	if err != nil || survives {
		return err
	}
	list.add(streamBlocker(group, BlockerMissingSource, outcome.sourceID, "source",
		"the branch's citation %s cites source %s, but that source will not exist on main "+
			"(deleted there, or excluded by a \"main\" resolution)",
		group.streamID, outcome.sourceID))
	return nil
}

// sourceSurvivesReplay reports whether main will have a source once the
// replay is done. A replayed source stream decides it — unless it deletes the
// source, or main has removed the source since the claim; any other source is
// as main's read model has it.
func (h *Handler) sourceSurvivesReplay(ctx context.Context, sourceID uuid.UUID, plan evidencePlan) (bool, error) {
	if sourceGroup, ok := plan.replayed[sourceID]; ok {
		return !groupDeletesSource(sourceGroup) && !plan.removed[sourceID], nil
	}
	source, err := h.readStore.GetSource(ctx, domain.MainBranchID, sourceID)
	if err != nil {
		return false, fmt.Errorf("checking source %s on main: %w", sourceID, err)
	}
	return source != nil, nil
}

// checkSourceDeleteOrphansNothing refuses a replayed SourceDeleted while main
// has a citation of that source the replay does not itself delete or re-point
// elsewhere.
func (h *Handler) checkSourceDeleteOrphansNothing(ctx context.Context, group streamGroup, replayed map[uuid.UUID]streamGroup, list *blockerList) error {
	if !groupDeletesSource(group) {
		return nil
	}
	citations, err := h.readStore.GetCitationsForSource(ctx, domain.MainBranchID, group.streamID)
	if err != nil {
		return fmt.Errorf("checking citations of source %s on main: %w", group.streamID, err)
	}
	for _, citation := range citations {
		if citationGroup, ok := replayed[citation.ID]; ok {
			outcome, err := citationOutcomeOf(citationGroup)
			if err != nil {
				return err
			}
			if outcome.deleted || (outcome.repointed && outcome.sourceID != group.streamID) {
				continue
			}
		}
		list.add(streamBlocker(group, BlockerSourceDeleteOrphansCitation, citation.ID, "citation",
			"the branch deletes source %s, but main's citation %s still cites it; "+
				"merging would delete that citation from main with no record",
			group.streamID, citation.ID))
	}
	return nil
}

// mediaPageSize is the page size checkOwnerDeleteOrphansNoMedia lists an
// owner's main media with.
const mediaPageSize = 500

// ownerDeleteOf reports the media-owner entity type a stream's replay deletes
// and the log position at which the branch deleted it. ok is false for a
// stream that deletes no media owner.
func ownerDeleteOf(group streamGroup) (entityType string, deletedAt int64, ok bool) {
	for entity, deleteEvent := range mediaOwnerDeleteEvents {
		if !strings.EqualFold(group.streamType, entity) {
			continue
		}
		for _, evt := range group.events {
			if evt.EventType == deleteEvent {
				return entity, evt.Position, true
			}
		}
	}
	return "", 0, false
}

// checkOwnerDeleteOrphansNoMedia refuses a replayed PersonDeleted,
// FamilyDeleted or SourceDeleted while main has a media item of that owner
// that the branch never saw when it deleted the owner (#759). The store's
// owner→media cascade deletes the owner's media without writing to the media
// streams, so replaying the delete would remove such an item from main with
// no MediaDeleted event and no conflict shown — the media counterpart of
// checkSourceDeleteOrphansNothing.
//
// Unlike a source's citations, an owner's media has no delete guard: the
// branch's own delete cascades every item the branch sees, and the branch
// sees main's items through the overlay, including ones main added after the
// fork. So what the branch accounted for is decided by the log: an item main
// wrote to (uploaded, edited) only BEFORE the branch's delete event was in
// the branch's view and was cascaded there too, and replaying the delete
// reproduces that. An item main wrote to after it — typically an upload the
// branch never saw — is refused. Items whose media stream the replay itself
// carries are the branch's own business and skipped, except on a resume for
// one whose stream already landed: nothing conflict-checks main's writes to a
// landed stream after it landed, so such an item main wrote to after the
// landed replay's own events is refused too. A person main merged
// into the owner after the branch's delete wrote PersonMerged to the owner's
// stream, which the merge's conflict detection (or, on resume, the plan's
// staleness pin) already puts in front of the caller.
//
// The work is one media listing per owner-deleting stream and one set-based,
// limit-one query for the first main event on the listed items' streams after
// the branch's delete, repeated once per offending item so every one is
// reported (#831) — never a read per listed item, and never those items'
// histories (whose MediaCreated events carry the file bytes). Only a resume's landed
// items, which need the landed replay's own events to locate "after landing",
// are read in full, in one set-based read.
func (h *Handler) checkOwnerDeleteOrphansNoMedia(ctx context.Context, group streamGroup, plan evidencePlan, list *blockerList) error {
	entityType, deletedAt, ok := ownerDeleteOf(group)
	if !ok {
		return nil
	}
	var candidates, landedItems []uuid.UUID
	for offset := 0; ; offset += mediaPageSize {
		page, total, err := h.readStore.ListMediaForEntity(ctx, entityType, group.streamID,
			repository.ListOptions{Limit: mediaPageSize, Offset: offset, BranchID: domain.MainBranchID})
		if err != nil {
			return fmt.Errorf("checking media of %s %s on main: %w", entityType, group.streamID, err)
		}
		for i := range page {
			switch _, ours := plan.replayed[page[i].ID]; {
			case !ours:
				candidates = append(candidates, page[i].ID)
			case plan.landed[page[i].ID]:
				landedItems = append(landedItems, page[i].ID)
			}
		}
		if len(page) == 0 || offset+len(page) >= total {
			break
		}
	}
	if len(candidates)+len(landedItems) == 0 {
		return nil
	}
	if len(landedItems) > 0 {
		events, err := h.readMainStreams(ctx, landedItems)
		if err != nil {
			return err
		}
		for _, mediaID := range landedItems {
			later, err := mainWriteAfterLanding(plan.replayed[mediaID], events[mediaID])
			if err != nil {
				return err
			}
			if later != nil {
				list.add(streamBlocker(group, BlockerOwnerDeleteOrphansMedia, mediaID, "media",
					"the branch deletes %s %s, but main changed its media %s (%s at position %d) after the branch's "+
						"own changes to it landed; merging would delete it from main with no record",
					entityType, group.streamID, mediaID, later.EventType, later.Position))
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	// Any main event on a candidate's stream after the branch's delete refuses
	// the merge. Each offending item is found with a limit-one read across the
	// candidates still unreported, which keeps it from materializing the
	// items' histories: a MediaCreated carries the file and thumbnail bytes,
	// and only an offending event's position and type are needed.
	later, err := h.firstMainWritesAfter(ctx, candidates, deletedAt)
	if err != nil {
		return fmt.Errorf("checking main changes to media of %s %s: %w", entityType, group.streamID, err)
	}
	for _, evt := range later {
		list.add(streamBlocker(group, BlockerOwnerDeleteOrphansMedia, evt.StreamID, "media",
			"the branch deletes %s %s, but main's media %s attached to it changed after that delete "+
				"(%s at position %d), so the branch never saw it; merging would delete it from main with no record",
			entityType, group.streamID, evt.StreamID, evt.EventType, evt.Position))
	}
	return nil
}

// mainWriteAfterLanding returns main's first event on a landed stream that
// follows the landed replay's own events (matched by payload event id, which a
// replay preserves), or nil when main has not changed the stream since
// (changesNoRecord events do not count). A
// landed stream none of whose replayed events main's log holds is an error:
// the caller's landed view and the log disagree.
func mainWriteAfterLanding(group streamGroup, mainEvents []repository.StoredEvent) (*repository.StoredEvent, error) {
	ours := make(map[uuid.UUID]bool, len(group.events))
	for i := range group.events {
		id, err := eventPayloadID(group.events[i])
		if err != nil {
			return nil, err
		}
		ours[id] = true
	}
	landedAt := int64(-1)
	for i := range mainEvents {
		id, err := eventPayloadID(mainEvents[i])
		if err != nil {
			return nil, err
		}
		if ours[id] {
			landedAt = mainEvents[i].Position
		}
	}
	if landedAt < 0 {
		return nil, fmt.Errorf("checking landed stream %s: main's log holds none of its replayed events", group.streamID)
	}
	for i := range mainEvents {
		if mainEvents[i].Position > landedAt && !changesNoRecord(mainEvents[i].EventType) {
			return &mainEvents[i], nil
		}
	}
	return nil, nil
}
