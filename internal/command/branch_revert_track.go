package command

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// mergedRecord is what one merge did to one record, field by field: what each
// field it set held just before the merge first set it and just after it last
// did. An edit main made in between, while the merge was interrupted, is
// neither.
type mergedRecord struct {
	recordKey

	// existedBefore and existsAfter say whether the record was there before the
	// merge's first event that affected it, and after its last.
	existedBefore, existsAfter bool
	// before and after are the fields the merge set.
	before, after recordState
	// cascaded are the fields only the delete of another record changed: the
	// person a photo tag named, the child link of a deleted person.
	cascaded map[string]bool

	// atDelete is the record just before the merge deleted it, and file the
	// reference to the file a media item showed then (mainReplay).
	atDelete recordState
	file     []byte
	// ownDelete is set when the merge deleted the record itself, not only what
	// it belongs to.
	ownDelete bool
	// lastVersion is the version of the merge's last event on the record's
	// stream, 0 when it wrote none.
	lastVersion int64
}

// refusedEvent is a replayed event that nothing undoes.
type refusedEvent struct {
	key    recordKey
	reason string
}

// mergeTracker follows a merge's events through a replay of main and collects
// what they did (mergedRecord).
type mergeTracker struct {
	claimID uuid.UUID
	// claimedAt is the log's head when the merge was claimed.
	claimedAt int64
	// originals are the payload ids of the branch's own events, which a replay
	// has always kept: how a merge from before provenance (#832) is known.
	originals map[uuid.UUID]bool

	records map[recordKey]*mergedRecord
	// order holds the records in the order the merge first affected them.
	order   []recordKey
	refused []refusedEvent
	// updated are the persons a PersonUpdated of the merge changed.
	updated map[uuid.UUID]bool
	// names are the ids of every name main has had.
	names map[uuid.UUID]bool
	// primaries are the names that have been a person's primary one, by person,
	// the latest last.
	primaries map[uuid.UUID][]primaryName
}

// primaryName is a name that became its person's primary one, and the given
// name and surname the person had until then.
type primaryName struct {
	id                           uuid.UUID
	earlierGiven, earlierSurname string
}

func newMergeTracker(claim domain.BranchMerged, originals map[uuid.UUID]bool) *mergeTracker {
	return &mergeTracker{
		claimID: claim.ID, claimedAt: claim.MergedAtPosition, originals: originals,
		records: map[recordKey]*mergedRecord{}, updated: map[uuid.UUID]bool{}, names: map[uuid.UUID]bool{},
		primaries: map[uuid.UUID][]primaryName{},
	}
}

// owns reports whether the merge wrote the mainline event (ADR-019 §3).
func (t *mergeTracker) owns(evt *repository.StoredEvent) bool {
	if evt.Position <= t.claimedAt {
		return false
	}
	// Metadata that does not decode says nothing, so the payload id decides, as
	// it does for an event stored before provenance.
	if meta, err := evt.DecodeMetadata(); err == nil && meta.MergedFromBranch != nil {
		return meta.MergedFromBranch.ClaimID == t.claimID
	}
	id, ok := query.PayloadID(evt)
	return ok && t.originals[id]
}

// through is the replay's hook.
func (t *mergeTracker) through(ctx context.Context) replayHook {
	return func(r *mainReplay, evt *repository.StoredEvent, event domain.Event, project func() error) error {
		switch e := event.(type) {
		case domain.NameAdded:
			t.names[e.NameID] = true
			if err := t.notePrimary(ctx, r, e.PersonID, e.NameID, e.IsPrimary); err != nil {
				return err
			}
		case domain.NameUpdated:
			if err := t.notePrimary(ctx, r, e.PersonID, e.NameID, e.IsPrimary); err != nil {
				return err
			}
		case domain.PersonRestored:
			for _, n := range e.Names {
				t.names[n.NameID] = true
				if err := t.notePrimary(ctx, r, e.PersonID, n.NameID, n.IsPrimary); err != nil {
					return err
				}
			}
		}
		if !t.owns(evt) {
			return project()
		}
		inverse, ok := mergeInverses[evt.EventType]
		if !ok {
			return fmt.Errorf("the merge replayed a %s, which has no inverse", evt.EventType)
		}
		key := recordKey{inverse.kind, evt.StreamID}
		if inverse.refusal != "" {
			reason, err := refusalOf(ctx, r, inverse, event)
			if err != nil {
				return err
			}
			t.refused = append(t.refused, refusedEvent{key: key, reason: reason})
			return project()
		}
		if evt.EventType == "PersonUpdated" {
			t.updated[evt.StreamID] = true
		}
		return t.track(ctx, r, key, evt, project)
	}
}

// notePrimary records that a name is about to become its person's primary one.
func (t *mergeTracker) notePrimary(ctx context.Context, r *mainReplay, person, name uuid.UUID, primary bool) error {
	if !primary {
		return nil
	}
	if stored, err := r.GetPersonName(ctx, domain.MainBranchID, name); err != nil {
		return err
	} else if stored != nil && stored.IsPrimary {
		return nil // it already is
	}
	became := primaryName{id: name}
	if row, err := r.GetPerson(ctx, domain.MainBranchID, person); err != nil {
		return err
	} else if row != nil {
		became.earlierGiven, became.earlierSurname = row.GivenName, row.Surname
	}
	t.primaries[person] = append(t.primaries[person], became)
	return nil
}

// refusalOf fills in the refusal with the names of the persons merged.
func refusalOf(ctx context.Context, r *mainReplay, inverse mergeInverse, event domain.Event) (string, error) {
	merged, ok := event.(domain.PersonMerged)
	if !ok {
		return inverse.refusal, nil
	}
	name := func(id uuid.UUID) (string, error) {
		person, err := r.GetPerson(ctx, domain.MainBranchID, id)
		if err != nil {
			return "", err
		}
		if person == nil || person.FullName == "" {
			return "an unnamed person", nil
		}
		return person.FullName, nil
	}
	from, err := name(merged.MergedID)
	if err != nil {
		return "", err
	}
	into, err := name(merged.SurvivorID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(inverse.refusal, from, into), nil
}

// track projects the merge's event and folds what it did to its own record and
// to those its delete cascades to.
func (t *mergeTracker) track(ctx context.Context, r *mainReplay, own recordKey, evt *repository.StoredEvent, project func() error) error {
	keys := []recordKey{own}
	if strings.HasSuffix(evt.EventType, "Deleted") {
		under, err := keysUnder(ctx, r, own)
		if err != nil {
			return err
		}
		keys = append(keys, under...)
	}
	before := make([]recordState, len(keys))
	files := make([][]byte, len(keys))
	for i, key := range keys {
		var err error
		if before[i], err = readState(ctx, r, key); err != nil {
			return err
		}
		if len(keys) > 1 || evt.EventType == "MediaDeleted" {
			if files[i], err = r.fileRefOf(ctx, key); err != nil {
				return err
			}
		}
	}
	if err := project(); err != nil {
		return err
	}
	for i, key := range keys {
		after, err := readState(ctx, r, key)
		if err != nil {
			return err
		}
		t.fold(key, before[i], after, files[i], i > 0)
		if i == 0 {
			rec := t.records[key]
			rec.lastVersion = evt.Version
			// The replay goes stream by stream, so what the record belongs to
			// may have taken its row already.
			rec.ownDelete = rec.ownDelete || strings.HasSuffix(evt.EventType, "Deleted")
		}
	}
	return nil
}

// fold adds one event's effect on a record. cascade is set when the event is
// the delete of another record.
func (t *mergeTracker) fold(key recordKey, before, after recordState, file []byte, cascade bool) {
	rec := t.records[key]
	if rec == nil {
		rec = &mergedRecord{
			recordKey: key, existedBefore: before != nil,
			before: recordState{}, after: recordState{}, cascaded: map[string]bool{},
		}
		t.records[key] = rec
		t.order = append(t.order, key)
	}
	if before == nil && after != nil && rec.atDelete != nil {
		// The merge deleted it and makes it again: a pair dismissed anew. The
		// fields differ from what the delete took.
		before = rec.atDelete
	}
	rec.existsAfter = after != nil
	if after == nil {
		if before != nil {
			rec.atDelete, rec.file = before, file
		}
		return
	}
	for field := range changedFields(before, after) {
		if _, set := rec.after[field]; !set {
			rec.before[field] = before[field]
			rec.cascaded[field] = cascade
		} else if !cascade {
			rec.cascaded[field] = false
		}
		rec.after[field] = after[field]
	}
}

// changedFields returns the fields in which a and b differ.
func changedFields(a, b recordState) map[string]bool {
	changed := map[string]bool{}
	for field := range a {
		if !reflect.DeepEqual(a[field], b[field]) {
			changed[field] = true
		}
	}
	for field := range b {
		if !reflect.DeepEqual(a[field], b[field]) {
			changed[field] = true
		}
	}
	return changed
}

// toRestore is the record as it stood before the merge: as it was just before
// its delete, with the fields the merge had set put back.
func (rec *mergedRecord) toRestore() recordState {
	state := maps.Clone(rec.atDelete)
	for field, value := range rec.before {
		if value == nil {
			delete(state, field)
		} else {
			state[field] = value
		}
	}
	return state
}

// keysUnder returns the records that a delete of key, still there, removes
// with it or takes something from: what it owns, the tags on its media, the
// tags naming the person and the families they are a child of.
func keysUnder(ctx context.Context, r *mainReplay, key recordKey) ([]recordKey, error) {
	present, err := isPresent(ctx, r, key.kind, key.id)
	if err != nil || !present {
		return nil, err
	}
	entityTypes := map[recordKind]string{kindPerson: "Person", kindFamily: "Family", kindSource: "Source"}
	if key.kind == kindMedia {
		tags, err := r.ListMediaTagsForMedia(ctx, domain.MainBranchID, key.id)
		return keysOf(kindMediaTag, tags, func(t *repository.MediaTagReadModel) uuid.UUID { return t.ID }), err
	}
	if entityTypes[key.kind] == "" {
		return nil, nil
	}
	under, err := recordsUnder(ctx, r, entityTypes[key.kind], key.id)
	if err != nil {
		return nil, err
	}
	keys := slices.Concat(
		keysOf(kindLifeEvent, under.lifeEvents, func(e *repository.EventReadModel) uuid.UUID { return e.ID }),
		keysOf(kindAttribute, under.attributes, func(a *repository.AttributeReadModel) uuid.UUID { return a.ID }),
		keysOf(kindCitation, under.citations, func(c *removedCitation) uuid.UUID { return c.ID }),
		keysOf(kindAssociation, under.associations, func(a *repository.AssociationReadModel) uuid.UUID { return a.ID }),
	)
	tags := keysOf(kindMediaTag, under.tagged, func(t *repository.MediaTagReadModel) uuid.UUID { return t.ID })
	for i := range under.media {
		keys = append(keys, recordKey{kindMedia, under.media[i].ID})
		for _, tag := range under.media[i].tags {
			if tagKey := (recordKey{kindMediaTag, tag.ID}); !slices.Contains(tags, tagKey) {
				keys = append(keys, tagKey)
			}
		}
	}
	return slices.Concat(keys, tags,
		keysOf(kindEvidenceAnalysis, under.analyses, func(a *repository.EvidenceAnalysisReadModel) uuid.UUID { return a.ID }),
		keysOf(kindEvidenceConflict, under.conflicts, func(c *repository.EvidenceConflictReadModel) uuid.UUID { return c.ID }),
		keysOf(kindResearchLog, under.researchLogs, func(l *repository.ResearchLogReadModel) uuid.UUID { return l.ID }),
		keysOf(kindProofSummary, under.proofs, func(p *repository.ProofSummaryReadModel) uuid.UUID { return p.ID }),
		keysOf(kindFamily, under.childLinks, func(c *repository.FamilyChildReadModel) uuid.UUID { return c.FamilyID }),
	), nil
}

// keysOf returns the key of every row.
func keysOf[T any](kind recordKind, rows []T, id func(*T) uuid.UUID) []recordKey {
	keys := make([]recordKey, len(rows))
	for i := range rows {
		keys[i] = recordKey{kind, id(&rows[i])}
	}
	return keys
}

// fileRefOf returns the reference to the file a media item shows, or none for
// any other record.
func (r *mainReplay) fileRefOf(ctx context.Context, key recordKey) ([]byte, error) {
	if key.kind != kindMedia {
		return nil, nil
	}
	item, err := r.GetMedia(ctx, domain.MainBranchID, key.id)
	if err != nil || item == nil {
		return nil, err
	}
	return r.groupFileRef(ctx, item)
}
