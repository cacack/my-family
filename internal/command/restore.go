package command

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// Restoring a deleted record (ADR-019 §2, #1613): a rollback of a deleted
// person, family, source or citation brings it back as it stood just before its
// delete, with every record that delete removed, then applies the version asked
// for as any rollback does. One append writes all of it, and writes nothing if
// main has moved since the replay the plan was made from.

// RestoreReferenceError refuses a restore that would leave the record
// referring to one main no longer has. It names what is missing.
type RestoreReferenceError struct {
	// Record is the type of the record being restored ("citation").
	Record string
	// Missing describes the missing record: its type, name and id.
	Missing string
}

func (e *RestoreReferenceError) Error() string {
	return fmt.Sprintf("cannot restore the %s: %s no longer exists", e.Record, e.Missing)
}

// ErrRestorePartnersMerged refuses restoring a family whose two partners have
// since been merged into one person.
var ErrRestorePartnersMerged = errors.New("cannot restore the family: its partners have been merged into one person")

// NotRestored is a record a delete removed that a restore of its owner leaves
// out, because something it depends on is gone too.
type NotRestored struct {
	EntityType string    `json:"entity_type"`
	EntityID   uuid.UUID `json:"entity_id"`
	Reason     string    `json:"reason"`
}

// restoreGate lets one restore replay main's log at a time per server: each
// holds a whole tree in memory.
type restoreGate chan struct{}

func newRestoreGate() restoreGate { return make(restoreGate, 1) }

func (g restoreGate) enter(ctx context.Context) (leave func(), err error) {
	select {
	case g <- struct{}{}:
		// select picks at random when the request has ended too.
		if err := ctx.Err(); err != nil {
			<-g
			return nil, err
		}
		return func() { <-g }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// restorableDelete returns the delete that ends the entity's main stream if a
// rollback to targetVersion restores the entity, or nil if the stream does not
// end in such a delete.
func (h *Handler) restorableDelete(ctx context.Context, entityType string, entityID uuid.UUID, targetVersion int64) (*repository.StoredEvent, error) {
	if !h.branchID.IsMain() {
		return nil, ErrRollbackNotBranchScoped
	}
	if targetVersion < 1 {
		return nil, ErrRollbackInvalidVersion
	}
	events, err := h.mainStream(ctx, entityID)
	if err != nil {
		return nil, err
	}
	last := events[len(events)-1]
	restorable, err := query.IsRestorableDelete(last)
	if err != nil || !restorable {
		return nil, err
	}
	if last.EventType != entityType+"Deleted" {
		return nil, query.ErrNoEvents // another type's id
	}
	if targetVersion >= last.Version {
		return nil, ErrRollbackInvalidVersion
	}
	return &last, nil
}

// restoreDeleted brings back the entity that deleted removed and rolls it back
// to targetVersion.
func (h *Handler) restoreDeleted(ctx context.Context, entityType string, deleted *repository.StoredEvent, targetVersion int64) (*RollbackResult, error) {
	entityID := deleted.StreamID
	changes, err := h.rollbackService.ComputeRollbackChanges(ctx, entityType, entityID, targetVersion)
	if err != nil {
		return nil, fmt.Errorf("computing rollback changes: %w", err)
	}
	if !changes.IsRecreation {
		return nil, ErrRollbackInvalidVersion // the version is itself a delete
	}
	// Its children come back as they were just before the delete.
	delete(changes.Changes, "children")

	leave, err := h.restores.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer leave()

	var removed *removedRecords
	replay, err := h.replayMain(ctx, deleted.Position, func(r *mainReplay, project func() error) error {
		before, err := recordsUnder(ctx, r, entityType, entityID)
		if err != nil {
			return err
		}
		if err := project(); err != nil {
			return err
		}
		removed, err = before.removedFrom(ctx, r)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("replaying the log: %w", err)
	}
	if removed == nil {
		return nil, fmt.Errorf("replaying the log: %w", repository.ErrMainMoved)
	}

	plan := &restorePlan{h: h, main: replay, removed: removed, entityType: entityType, entityID: entityID, changes: changes.Changes, groupFiles: map[uuid.UUID]bool{}}
	if err := plan.build(ctx); err != nil {
		return nil, err
	}

	// Ancestry checks elsewhere must not run between this append and its
	// projection.
	if entityType == "Person" || entityType == "Family" {
		unlock, err := h.beginBranchAncestryWrite(ctx)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	versions, err := h.executeStreamsWith(ctx, []repository.AppendOption{repository.ExpectMainHead(replay.head)}, plan.writes...)
	if err != nil {
		return nil, fmt.Errorf("executing restore: %w", err)
	}
	return &RollbackResult{
		EntityID: entityID, EntityType: entityType, NewVersion: versions[0],
		Changes: changes.Changes, NotRestored: plan.notRestored,
	}, nil
}

// removedRecords are the records a delete removes, as they stood just before
// it, and the links it takes from the records that stay.
type removedRecords struct {
	// owner is the restore event of the deleted record itself.
	owner domain.Event

	citations    []removedCitation
	lifeEvents   []repository.EventReadModel
	attributes   []repository.AttributeReadModel
	associations []repository.AssociationReadModel
	media        []removedMedia
	analyses     []repository.EvidenceAnalysisReadModel
	conflicts    []repository.EvidenceConflictReadModel
	researchLogs []repository.ResearchLogReadModel
	proofs       []repository.ProofSummaryReadModel

	// tagged are the tags on other records' photos that named the person.
	tagged []repository.MediaTagReadModel
	// childLinks are the families the person was a child of.
	childLinks []repository.FamilyChildReadModel
}

type removedCitation struct {
	repository.CitationReadModel
	externalIDs []domain.ExternalIdentifier
}

// removedMedia is a media item with its tags and the reference to its group's
// file (mainReplay), which another item of the group may have stored.
type removedMedia struct {
	repository.MediaReadModel
	fileRef []byte
	tags    []repository.MediaTagReadModel
}

// recordsUnder reads the entity and every record that may go with it.
func recordsUnder(ctx context.Context, r *mainReplay, entityType string, id uuid.UUID) (*removedRecords, error) {
	out := &removedRecords{}
	var err error
	switch entityType {
	case "Person":
		err = out.readPerson(ctx, r, id)
	case "Family":
		err = out.readFamily(ctx, r, id)
	case "Source":
		err = out.readSource(ctx, r, id)
	case "Citation":
		var c *repository.CitationReadModel
		if c, err = r.GetCitation(ctx, domain.MainBranchID, id); err == nil && c != nil {
			var removed removedCitation
			if removed, err = readCitation(ctx, r, *c); err == nil {
				out.owner, err = restoredCitation(&removed.CitationReadModel, removed.externalIDs)
			}
		}
	default:
		return nil, errors.New("unsupported entity type for restore: " + entityType)
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s %s before its delete: %w", strings.ToLower(entityType), id, err)
	}
	if out.owner == nil {
		return nil, fmt.Errorf("rebuilding %s %s before its delete: %w", strings.ToLower(entityType), id, query.ErrNoEvents)
	}
	return out, nil
}

func (out *removedRecords) readPerson(ctx context.Context, r *mainReplay, id uuid.UUID) error {
	main := domain.MainBranchID
	person, err := r.GetPerson(ctx, main, id)
	if err != nil || person == nil {
		return err
	}
	names, err := r.GetPersonNames(ctx, main, id)
	if err != nil {
		return err
	}
	ids, err := r.GetPersonExternalIDs(ctx, main, id)
	if err != nil {
		return err
	}
	out.owner = restoredPerson(person, names, externalIDsOf(ids, func(x repository.PersonExternalIDReadModel) (string, string) { return x.Value, x.Type }))

	if out.lifeEvents, err = r.ListEventsForPerson(ctx, main, id); err != nil {
		return err
	}
	if out.attributes, err = r.ListAttributesForPerson(ctx, main, id); err != nil {
		return err
	}
	if out.associations, err = r.ListAssociationsForPerson(ctx, main, id); err != nil {
		return err
	}
	if out.tagged, err = r.ListMediaTagsForPerson(ctx, main, id); err != nil {
		return err
	}
	families, err := r.GetChildFamilies(ctx, main, id)
	if err != nil {
		return err
	}
	for i := range families {
		children, err := r.GetFamilyChildren(ctx, main, families[i].ID)
		if err != nil {
			return err
		}
		for _, c := range children {
			if c.PersonID == id {
				out.childLinks = append(out.childLinks, c)
			}
		}
	}
	return out.readOwned(ctx, r, "person", id)
}

func (out *removedRecords) readFamily(ctx context.Context, r *mainReplay, id uuid.UUID) error {
	main := domain.MainBranchID
	family, err := r.GetFamily(ctx, main, id)
	if err != nil || family == nil {
		return err
	}
	children, err := r.GetFamilyChildren(ctx, main, id)
	if err != nil {
		return err
	}
	ids, err := r.GetFamilyExternalIDs(ctx, main, id)
	if err != nil {
		return err
	}
	out.owner = restoredFamily(family, children, externalIDsOf(ids, func(x repository.FamilyExternalIDReadModel) (string, string) { return x.Value, x.Type }))

	if out.lifeEvents, err = r.ListEventsForFamily(ctx, main, id); err != nil {
		return err
	}
	if out.associations, err = r.ListAssociationsForFamily(ctx, main, id); err != nil {
		return err
	}
	return out.readOwned(ctx, r, "family", id)
}

func (out *removedRecords) readSource(ctx context.Context, r *mainReplay, id uuid.UUID) error {
	main := domain.MainBranchID
	source, err := r.GetSource(ctx, main, id)
	if err != nil || source == nil {
		return err
	}
	ids, err := r.GetSourceExternalIDs(ctx, main, id)
	if err != nil {
		return err
	}
	out.owner = restoredSource(source, externalIDsOf(ids, func(x repository.SourceExternalIDReadModel) (string, string) { return x.Value, x.Type }))

	citations, err := r.GetCitationsForSource(ctx, main, id)
	if err != nil {
		return err
	}
	for _, c := range citations {
		removed, err := readCitation(ctx, r, c)
		if err != nil {
			return err
		}
		out.citations = append(out.citations, removed)
	}
	return out.readOwned(ctx, r, "source", id)
}

func readCitation(ctx context.Context, r *mainReplay, c repository.CitationReadModel) (removedCitation, error) {
	ids, err := r.GetCitationExternalIDs(ctx, domain.MainBranchID, c.ID)
	if err != nil {
		return removedCitation{}, err
	}
	return removedCitation{CitationReadModel: c, externalIDs: externalIDsOf(ids, func(x repository.CitationExternalIDReadModel) (string, string) { return x.Value, x.Type })}, nil
}

// readOwned reads the media attached to a record and the research about it.
func (out *removedRecords) readOwned(ctx context.Context, r *mainReplay, ownerType string, id uuid.UUID) error {
	main := domain.MainBranchID
	items, _, err := r.ListMediaForEntity(ctx, ownerType, id, repository.ListOptions{})
	if err != nil {
		return err
	}
	slices.Reverse(items) // oldest first, as they were added
	for _, item := range items {
		removed := removedMedia{MediaReadModel: item}
		if removed.fileRef, err = r.groupFileRef(ctx, &item); err != nil {
			return err
		}
		if removed.tags, err = r.ListMediaTagsForMedia(ctx, main, item.ID); err != nil {
			return err
		}
		out.media = append(out.media, removed)
	}
	if out.analyses, err = r.GetAnalysesBySubject(ctx, main, id); err != nil {
		return err
	}
	if out.conflicts, err = r.GetConflictsForSubject(ctx, main, id); err != nil {
		return err
	}
	if out.researchLogs, err = r.GetResearchLogsForSubject(ctx, main, id); err != nil {
		return err
	}
	out.proofs, err = r.GetProofSummariesBySubject(ctx, main, id)
	return err
}

// groupFileRef returns the reference to the file item shows, its own or its
// media group's.
func (r *mainReplay) groupFileRef(ctx context.Context, item *repository.MediaReadModel) ([]byte, error) {
	own, err := r.GetMediaWithData(ctx, domain.MainBranchID, item.ID)
	if err != nil {
		return nil, err
	}
	if own != nil && len(own.FileData) > 0 {
		return own.FileData, nil
	}
	if item.GroupID == nil {
		return nil, nil
	}
	group, err := r.ListMediaInGroup(ctx, domain.MainBranchID, *item.GroupID)
	if err != nil {
		return nil, err
	}
	for i := range group {
		if group[i].HasContent {
			holder, err := r.GetMediaWithData(ctx, domain.MainBranchID, group[i].ID)
			if err != nil {
				return nil, err
			}
			return holder.FileData, nil
		}
	}
	return nil, nil
}

// removedFrom keeps the records the delete, now replayed, did remove.
func (out *removedRecords) removedFrom(ctx context.Context, r *mainReplay) (*removedRecords, error) {
	var err error
	if out.citations, err = keepGone(out.citations, func(c removedCitation) (bool, error) {
		return gone(r.GetCitation(ctx, domain.MainBranchID, c.ID))
	}); err != nil {
		return nil, err
	}
	if out.lifeEvents, err = keepGone(out.lifeEvents, func(e repository.EventReadModel) (bool, error) {
		return gone(r.GetEvent(ctx, domain.MainBranchID, e.ID))
	}); err != nil {
		return nil, err
	}
	if out.attributes, err = keepGone(out.attributes, func(a repository.AttributeReadModel) (bool, error) {
		return gone(r.GetAttribute(ctx, domain.MainBranchID, a.ID))
	}); err != nil {
		return nil, err
	}
	if out.associations, err = keepGone(out.associations, func(a repository.AssociationReadModel) (bool, error) {
		return gone(r.GetAssociation(ctx, domain.MainBranchID, a.ID))
	}); err != nil {
		return nil, err
	}
	if out.media, err = keepGone(out.media, func(m removedMedia) (bool, error) {
		return gone(r.GetMedia(ctx, domain.MainBranchID, m.ID))
	}); err != nil {
		return nil, err
	}
	if out.analyses, err = keepGone(out.analyses, func(a repository.EvidenceAnalysisReadModel) (bool, error) {
		return gone(r.GetEvidenceAnalysis(ctx, domain.MainBranchID, a.ID))
	}); err != nil {
		return nil, err
	}
	if out.conflicts, err = keepGone(out.conflicts, func(c repository.EvidenceConflictReadModel) (bool, error) {
		return gone(r.GetEvidenceConflict(ctx, domain.MainBranchID, c.ID))
	}); err != nil {
		return nil, err
	}
	if out.researchLogs, err = keepGone(out.researchLogs, func(l repository.ResearchLogReadModel) (bool, error) {
		return gone(r.GetResearchLog(ctx, domain.MainBranchID, l.ID))
	}); err != nil {
		return nil, err
	}
	if out.proofs, err = keepGone(out.proofs, func(p repository.ProofSummaryReadModel) (bool, error) {
		return gone(r.GetProofSummary(ctx, domain.MainBranchID, p.ID))
	}); err != nil {
		return nil, err
	}
	// A tag that went with its photo comes back with it; the rest lost only
	// their person.
	if out.tagged, err = keepGone(out.tagged, func(t repository.MediaTagReadModel) (bool, error) {
		tag, err := r.GetMediaTag(ctx, domain.MainBranchID, t.ID)
		return tag != nil && tag.PersonID == nil, err
	}); err != nil {
		return nil, err
	}
	return out, nil
}

// gone reports whether a read found no row.
func gone[T any](row *T, err error) (bool, error) { return row == nil, err }

// keepGone keeps the rows isGone reports.
func keepGone[T any](rows []T, isGone func(T) (bool, error)) ([]T, error) {
	var kept []T
	for _, row := range rows {
		is, err := isGone(row)
		if err != nil {
			return nil, err
		}
		if is {
			kept = append(kept, row)
		}
	}
	return kept, nil
}

// restorePlan turns what a delete removed into the writes that bring it back,
// checked against main as the end of the replay has it.
type restorePlan struct {
	h          *Handler
	main       *mainReplay
	removed    *removedRecords
	entityType string
	entityID   uuid.UUID
	// changes are the rolled-back fields, applied after the restore.
	changes map[string]any

	// groupFiles are the media groups one of the restored items stores the
	// file of.
	groupFiles map[uuid.UUID]bool

	writes      []streamWrite
	notRestored []NotRestored
}

// build plans the writes in the order their projections need: a record after
// those it refers to.
func (p *restorePlan) build(ctx context.Context) error {
	if err := p.restoreOwner(ctx); err != nil {
		return err
	}
	for i := range p.removed.lifeEvents {
		p.restore("life_event", p.removed.lifeEvents[i].ID, restoredLifeEvent(&p.removed.lifeEvents[i]))
	}
	for i := range p.removed.attributes {
		p.restore("attribute", p.removed.attributes[i].ID, restoredAttribute(&p.removed.attributes[i]))
	}
	for i := range p.removed.citations {
		if err := p.restoreCitation(ctx, &p.removed.citations[i]); err != nil {
			return err
		}
	}
	for i := range p.removed.associations {
		if err := p.restoreAssociation(ctx, &p.removed.associations[i]); err != nil {
			return err
		}
	}
	if err := p.restoreMedia(ctx); err != nil {
		return err
	}
	if err := p.restoreResearch(); err != nil {
		return err
	}
	if err := p.nameTaggedAgain(ctx); err != nil {
		return err
	}
	return p.linkChildAgain(ctx)
}

// restore adds a removed record's restore event to the plan, unless main has
// deleted the record on its own since. It reports whether it did.
func (p *restorePlan) restore(entityType string, id uuid.UUID, event domain.Event) bool {
	end, ok := p.main.streams[id]
	if !ok {
		// A row no stream of main made cannot be put back on one.
		p.leaveOut(entityType, id, "it has no history of its own")
		return false
	}
	if strings.HasSuffix(end.eventType, "Deleted") {
		p.leaveOut(entityType, id, "it was deleted on its own afterwards")
		return false
	}
	p.append(id, event)
	return true
}

// append adds events to the stream main has for id.
func (p *restorePlan) append(id uuid.UUID, events ...domain.Event) {
	end := p.main.streams[id]
	p.writes = append(p.writes, streamWrite{streamID: id, streamType: end.streamType, events: events, expectedVersion: end.version})
}

func (p *restorePlan) leaveOut(entityType string, id uuid.UUID, reason string) {
	p.notRestored = append(p.notRestored, NotRestored{EntityType: entityType, EntityID: id, Reason: reason})
}

// person returns the person on main id names now, the one being restored
// included, or nil when they are gone.
func (p *restorePlan) person(ctx context.Context, id uuid.UUID) (*uuid.UUID, error) {
	if p.entityType == "Person" && id == p.entityID {
		return &id, nil
	}
	return p.main.livePerson(ctx, id)
}

// missing returns the refusal naming a record main no longer has. kind is its
// entity type.
func (p *restorePlan) missing(ctx context.Context, kind string, id uuid.UUID) error {
	described := kind + " " + id.String()
	if end, ok := p.main.streams[id]; ok {
		state, err := p.h.rollbackService.GetStateAtVersion(ctx, kind, id, end.version)
		if err != nil {
			return fmt.Errorf("naming missing %s %s: %w", kind, id, err)
		}
		given, _ := state.State["given_name"].(string)
		surname, _ := state.State["surname"].(string)
		name := domain.JoinFullName(given, surname)
		if title, _ := state.State["title"].(string); title != "" {
			name = title
		}
		if name != "" {
			described = fmt.Sprintf("%s %q (%s)", kind, name, id)
		}
	}
	return &RestoreReferenceError{Record: strings.ToLower(p.entityType), Missing: described}
}

// restoreOwner plans the deleted record itself, with its references followed
// through person merges and refused if main no longer has them, and the update
// that takes it to the version asked for.
func (p *restorePlan) restoreOwner(ctx context.Context) error {
	owner := p.removed.owner
	var err error
	switch e := owner.(type) {
	case domain.FamilyRestored:
		owner, err = p.resolveFamily(ctx, e)
	case domain.SourceRestored:
		err = p.checkRepository(ctx, e.RepositoryID)
	case domain.CitationRestored:
		err = p.resolveCitation(ctx, &e.CitationCreated)
		owner = e
	}
	if err != nil {
		return err
	}
	events := []domain.Event{owner}
	if len(p.changes) > 0 {
		update, err := compensatingEvent(p.entityType, p.entityID, p.changes)
		if err != nil {
			return err
		}
		events = append(events, update)
	}
	p.append(p.entityID, events...)
	return nil
}

func (p *restorePlan) checkRepository(ctx context.Context, id *uuid.UUID) error {
	if id == nil {
		return nil
	}
	repo, err := p.main.GetRepository(ctx, *id)
	if err != nil {
		return err
	}
	if repo == nil {
		return p.missing(ctx, "repository", *id)
	}
	return nil
}

// resolveFamily returns the family with its partners and children as main has
// them now, and does the same to the partners of the version asked for.
func (p *restorePlan) resolveFamily(ctx context.Context, e domain.FamilyRestored) (domain.FamilyRestored, error) {
	var err error
	if e.Partner1ID, err = p.referred(ctx, e.Partner1ID); err != nil {
		return e, err
	}
	if e.Partner2ID, err = p.referred(ctx, e.Partner2ID); err != nil {
		return e, err
	}
	var children []domain.RestoredChild
	for _, c := range e.Children {
		child, err := p.referred(ctx, &c.PersonID)
		if err != nil {
			return e, err
		}
		c.PersonID = *child
		if !slices.ContainsFunc(children, func(o domain.RestoredChild) bool { return o.PersonID == c.PersonID }) {
			children = append(children, c)
		}
	}
	e.Children = children

	partner1, err := p.partnerAsked(ctx, "partner1_id", e.Partner1ID)
	if err != nil {
		return e, err
	}
	partner2, err := p.partnerAsked(ctx, "partner2_id", e.Partner2ID)
	if err != nil {
		return e, err
	}
	if partner1 != nil && partner2 != nil && *partner1 == *partner2 {
		return e, ErrRestorePartnersMerged
	}
	for _, partner := range []*uuid.UUID{e.Partner1ID, e.Partner2ID, partner1, partner2} {
		for _, c := range children {
			if circular, err := p.isAncestor(ctx, c.PersonID, partner); err != nil {
				return e, err
			} else if circular {
				return e, ErrCircularAncestry
			}
		}
	}
	return e, nil
}

// referred returns the person on main that id, a reference of the record being
// restored, names now, or refuses the restore when they are gone.
func (p *restorePlan) referred(ctx context.Context, id *uuid.UUID) (*uuid.UUID, error) {
	if id == nil {
		return nil, nil
	}
	person, err := p.person(ctx, *id)
	if err == nil && person == nil {
		err = p.missing(ctx, "person", *id)
	}
	return person, err
}

// partnerAsked returns the partner the version asked for has in field, current
// if it changes none, and points the change at the person main has now.
func (p *restorePlan) partnerAsked(ctx context.Context, field string, current *uuid.UUID) (*uuid.UUID, error) {
	value, ok := p.changes[field]
	if !ok {
		return current, nil
	}
	raw, _ := value.(string)
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid %s in rollback changes: %w", ErrInvalidFamilyInput, field, err)
	}
	partner, err := p.referred(ctx, &id)
	if err != nil {
		return nil, err
	}
	p.changes[field] = partner.String()
	return partner, nil
}

// isAncestor reports whether ancestor is person or an ancestor of theirs on
// main, before anything the plan restores.
func (p *restorePlan) isAncestor(ctx context.Context, ancestor uuid.UUID, person *uuid.UUID) (bool, error) {
	if person == nil {
		return false, nil
	}
	replayed := *p.h
	replayed.readStore = p.main.ReadModelStore
	is, err := replayed.isAncestor(ctx, ancestor, *person)
	if err != nil {
		return false, fmt.Errorf("checking circular ancestry: %w", err)
	}
	return is, nil
}

// resolveCitation points a citation at the source, owner and fact main has now,
// and checks the ones the version asked for sets.
func (p *restorePlan) resolveCitation(ctx context.Context, c *domain.CitationCreated) error {
	if err := p.resolveCited(ctx, c); err != nil {
		return err
	}
	target := *c
	for field, set := range map[string]func(id uuid.UUID){
		"source_id":     func(id uuid.UUID) { target.SourceID = id },
		"fact_owner_id": func(id uuid.UUID) { target.FactOwnerID = id },
		"fact_id":       func(id uuid.UUID) { target.FactID = &id },
	} {
		value, ok := p.changes[field]
		if !ok {
			continue
		}
		raw, _ := value.(string)
		if raw == "" {
			target.FactID = nil // the only one of them a citation may lack
			continue
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			return fmt.Errorf("%w: invalid %s in rollback changes: %w", ErrInvalidInput, field, err)
		}
		set(id)
	}
	if err := p.resolveCited(ctx, &target); err != nil {
		return err
	}
	if _, ok := p.changes["source_id"]; ok {
		p.changes["source_id"] = target.SourceID.String()
	}
	if _, ok := p.changes["fact_owner_id"]; ok {
		p.changes["fact_owner_id"] = target.FactOwnerID.String()
	}
	if _, ok := p.changes["fact_id"]; ok && target.FactID != nil {
		p.changes["fact_id"] = target.FactID.String()
	}
	return nil
}

// resolveCited follows a citation's owner and fact through person merges, and
// refuses one whose source, owner or fact main no longer has.
func (p *restorePlan) resolveCited(ctx context.Context, c *domain.CitationCreated) error {
	main := domain.MainBranchID
	if !p.isRestored("Source", c.SourceID) {
		source, err := p.main.GetSource(ctx, main, c.SourceID)
		if err != nil {
			return err
		}
		if source == nil {
			return p.missing(ctx, "source", c.SourceID)
		}
	}

	owner := c.FactOwnerID
	person, err := p.person(ctx, owner)
	if err != nil {
		return err
	}
	if person != nil {
		c.FactOwnerID = *person
	} else {
		family, err := p.main.GetFamily(ctx, main, owner)
		if err != nil {
			return err
		}
		// A command does not check that a citation's owner exists, so one main
		// never had is left as it was.
		if end, had := p.main.streams[owner]; family == nil && had {
			kind := "person"
			if strings.EqualFold(end.streamType, "family") {
				kind = "family"
			}
			return p.missing(ctx, kind, owner)
		}
	}

	if c.FactID == nil {
		return nil
	}
	// A fact held on the owner's own record (#1319) is the owner.
	self := *c.FactID == c.FactOwnerID
	if !self {
		if person, err = p.person(ctx, *c.FactID); err != nil {
			return err
		}
		self = person != nil && *person == c.FactOwnerID
	}
	if self {
		fact := c.FactOwnerID
		c.FactID = &fact
		return nil
	}
	exists, err := p.factExists(ctx, *c.FactID)
	if err != nil {
		return err
	}
	if !exists {
		return p.missing(ctx, "fact", *c.FactID)
	}
	return nil
}

func (p *restorePlan) isRestored(entityType string, id uuid.UUID) bool {
	return p.entityType == entityType && p.entityID == id
}

// factExists reports whether main has the life event, attribute, name or
// association a citation cites.
func (p *restorePlan) factExists(ctx context.Context, id uuid.UUID) (bool, error) {
	main := domain.MainBranchID
	for _, isGone := range []func() (bool, error){
		func() (bool, error) { return gone(p.main.GetEvent(ctx, main, id)) },
		func() (bool, error) { return gone(p.main.GetAttribute(ctx, main, id)) },
		func() (bool, error) { return gone(p.main.GetPersonName(ctx, main, id)) },
		func() (bool, error) { return gone(p.main.GetAssociation(ctx, main, id)) },
	} {
		if none, err := isGone(); err != nil || !none {
			return !none, err
		}
	}
	return false, nil
}

// restoreCitation plans a citation that went with its source, or leaves it
// out when what it documents is gone since.
func (p *restorePlan) restoreCitation(ctx context.Context, c *removedCitation) error {
	restored, err := restoredCitation(&c.CitationReadModel, c.externalIDs)
	if err != nil {
		return err
	}
	err = p.resolveCited(ctx, &restored.CitationCreated)
	var missing *RestoreReferenceError
	if errors.As(err, &missing) {
		p.leaveOut("citation", c.ID, missing.Missing+" no longer exists")
		return nil
	}
	if err != nil {
		return err
	}
	p.restore("citation", c.ID, restored)
	return nil
}

// restoreAssociation plans an association, or leaves it out when the other
// person is gone since: their delete would have removed it.
func (p *restorePlan) restoreAssociation(ctx context.Context, a *repository.AssociationReadModel) error {
	associate, err := p.person(ctx, a.AssociateID)
	if err != nil {
		return err
	}
	owner := &a.PersonID
	if a.FamilyID == nil {
		if owner, err = p.person(ctx, a.PersonID); err != nil {
			return err
		}
	} else if !p.isRestored("Family", *a.FamilyID) {
		// A family's association that went with its associate.
		family, err := p.main.GetFamily(ctx, domain.MainBranchID, *a.FamilyID)
		if err != nil {
			return err
		}
		if family == nil {
			p.leaveOut("association", a.ID, fmt.Sprintf("family %s no longer exists", *a.FamilyID))
			return nil
		}
	}
	switch {
	case associate == nil || owner == nil:
		p.leaveOut("association", a.ID, "the other person no longer exists")
		return nil
	case *associate == *owner:
		p.leaveOut("association", a.ID, "its two people have been merged into one")
		return nil
	}
	a.PersonID, a.AssociateID = *owner, *associate
	p.restore("association", a.ID, restoredAssociation(a))
	return nil
}

// restoreMedia plans the media the delete removed, each with its group's
// current title, description and private mark, and its tags.
func (p *restorePlan) restoreMedia(ctx context.Context) error {
	var back []*removedMedia
	for i := range p.removed.media {
		m := &p.removed.media[i]
		stored := false
		if m.GroupID != nil {
			group, err := p.main.ListMediaInGroup(ctx, domain.MainBranchID, *m.GroupID)
			if err != nil {
				return fmt.Errorf("listing media group: %w", err)
			}
			if len(group) > 0 {
				m.Title, m.Description, m.Restriction = group[0].Title, group[0].Description, group[0].Restriction
			}
			stored = p.groupFiles[*m.GroupID] ||
				slices.ContainsFunc(group, func(o repository.MediaReadModel) bool { return o.HasContent })
		}
		restored := restoredItem(&m.MediaReadModel, m.EntityID)
		// Its owner comes back with it, so no other item can have become
		// their profile photo.
		restored.ProfilePhoto = m.ProfilePhoto
		carries := !stored && len(m.fileRef) > 0
		if carries {
			file, thumbnail, err := p.h.readFile(ctx, m.fileRef)
			if err != nil {
				return err
			}
			restored = restored.WithFile(file, thumbnail)
		}
		if !p.restore("media", m.ID, restored) {
			continue
		}
		back = append(back, m)
		if carries && m.GroupID != nil {
			p.groupFiles[*m.GroupID] = true
		}
	}
	// Tags after every photo, as each names one.
	for _, m := range back {
		for j := range m.tags {
			tag := &m.tags[j]
			var person *uuid.UUID // an unknown face, as when its person is deleted
			if tag.PersonID != nil {
				var err error
				if person, err = p.person(ctx, *tag.PersonID); err != nil {
					return err
				}
			}
			p.restore("media_tag", tag.ID, restoredTag(tag, person))
		}
	}
	return nil
}

// restoreResearch plans the GPS artifacts about the record.
func (p *restorePlan) restoreResearch() error {
	for i := range p.removed.analyses {
		restored, err := restoredAnalysis(&p.removed.analyses[i])
		if err != nil {
			return err
		}
		p.restore("evidence_analysis", restored.AnalysisID, restored)
	}
	for i := range p.removed.conflicts {
		restored, err := restoredConflict(&p.removed.conflicts[i])
		if err != nil {
			return err
		}
		p.restore("evidence_conflict", restored.ConflictID, restored)
	}
	for i := range p.removed.researchLogs {
		p.restore("research_log", p.removed.researchLogs[i].ID, restoredResearchLog(&p.removed.researchLogs[i]))
	}
	for i := range p.removed.proofs {
		restored, err := restoredProofSummary(&p.removed.proofs[i])
		if err != nil {
			return err
		}
		p.restore("proof_summary", restored.SummaryID, restored)
	}
	return nil
}

// nameTaggedAgain plans naming the person on the tags their delete made
// unknown faces, if they still name no one.
func (p *restorePlan) nameTaggedAgain(ctx context.Context) error {
	for _, t := range p.removed.tagged {
		tag, err := p.main.GetMediaTag(ctx, domain.MainBranchID, t.ID)
		if err != nil {
			return err
		}
		if tag != nil && tag.PersonID == nil {
			p.append(t.ID, domain.NewMediaTagUpdated(t.ID, map[string]any{"person_id": p.entityID.String()}))
		}
	}
	return nil
}

// linkChildAgain plans linking the person again to the families they were a
// child of, or leaves a link out when main no longer allows it.
func (p *restorePlan) linkChildAgain(ctx context.Context) error {
	for _, link := range p.removed.childLinks {
		family, err := p.main.GetFamily(ctx, domain.MainBranchID, link.FamilyID)
		if err != nil {
			return err
		}
		if family == nil {
			p.leaveOut("family", link.FamilyID, "the person was a child of it and it no longer exists")
			continue
		}
		circular := false
		for _, partner := range []*uuid.UUID{family.Partner1ID, family.Partner2ID} {
			is, err := p.isAncestor(ctx, p.entityID, partner)
			if err != nil {
				return err
			}
			circular = circular || is
		}
		if circular {
			p.leaveOut("family", link.FamilyID, "the person was a child of it and is now an ancestor of its partners")
			continue
		}
		p.append(link.FamilyID, domain.ChildLinkedToFamily{
			BaseEvent: domain.NewBaseEvent(), FamilyID: link.FamilyID, PersonID: p.entityID,
			RelationshipType: link.RelationshipType, Sequence: link.Sequence,
			PedigreePhrase: link.PedigreePhrase, Notes: link.Notes, GedcomExtensions: link.GedcomExtensions,
		})
	}
	return nil
}
