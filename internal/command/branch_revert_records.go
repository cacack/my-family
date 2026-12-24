package command

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// How a merge revert reads, compares and rewrites records of every kind
// (ADR-019 §1, §4). A record's state is the payload of the event that would
// restore it, as fields by name: that payload holds everything a read model
// keeps, and its field names are the change keys of the kind's *Updated event.

// recordKind is a kind of record a merge can change, in the entity-type
// vocabulary of the change history.
type recordKind string

const (
	kindPerson           recordKind = "person"
	kindSource           recordKind = "source"
	kindFamily           recordKind = "family"
	kindLifeEvent        recordKind = "life_event"
	kindAttribute        recordKind = "attribute"
	kindCitation         recordKind = "citation"
	kindAssociation      recordKind = "association"
	kindNote             recordKind = "note"
	kindMedia            recordKind = "media"
	kindMediaTag         recordKind = "media_tag"
	kindEvidenceAnalysis recordKind = "evidence_analysis"
	kindEvidenceConflict recordKind = "evidence_conflict"
	kindResearchLog      recordKind = "research_log"
	kindProofSummary     recordKind = "proof_summary"
	kindDuplicatePair    recordKind = "duplicate_pair"

	// Records a merge cannot change but one it did may refer to.
	kindName       recordKind = "name"
	kindRepository recordKind = "repository"
)

// revertOrder is the order records are restored in, owners first, and the
// reverse of the order they are deleted in (ADR-019 §1 "Order").
var revertOrder = []recordKind{
	kindPerson, kindSource, kindFamily, kindLifeEvent, kindAttribute, kindCitation, kindAssociation,
	kindNote, kindMedia, kindMediaTag, kindEvidenceAnalysis, kindEvidenceConflict, kindResearchLog,
	kindProofSummary, kindDuplicatePair,
}

// recordKey names one record: its kind and its stream.
type recordKey struct {
	kind recordKind
	id   uuid.UUID
}

// recordState is a record's fields by name, less the empty ones, or nil for a
// record that is not there. A date is its raw text. A person's names are
// fields of their own ("names[<name id>]"), as are a family's child links
// ("children[<person id>]"), and a media item's places are one
// (domain.MediaPlacesChange).
type recordState map[string]any

const (
	nameField  = "names["
	childField = "children["
)

func nameFieldOf(id string) string  { return nameField + id + "]" }
func childFieldOf(id string) string { return childField + id + "]" }

// fieldID returns the id in a name or child-link field's key.
func fieldID(field, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(field, prefix)
	return strings.TrimSuffix(rest, "]"), ok
}

// dateFields are the fields of a payload that hold a date, which a change
// holds as its raw text.
var dateFields = []string{"birth_date", "death_date", "marriage_date", "publish_date", "date"}

// recordSpec is what a revert needs to know of a record kind.
type recordSpec struct {
	// read returns the event that would restore the record as store has it, or
	// nil when it is not there.
	read func(ctx context.Context, store repository.ReadModelStore, id uuid.UUID) (domain.Event, error)
	// decode turns a state's payload back into that event.
	decode func(payload []byte) (domain.Event, error)
	// updated returns the event that sets changes, whose keys are fields.
	updated func(id uuid.UUID, changes map[string]any) domain.Event
	fields  []string
	// deleted returns the event that deletes the record as it is now.
	deleted func(id uuid.UUID, now recordState, reason string) domain.Event
}

func decodeAs[T domain.Event](payload []byte) (domain.Event, error) {
	var event T
	err := json.Unmarshal(payload, &event)
	return event, err
}

// deletedBy adapts a *Deleted constructor, which needs only the id.
func deletedBy[T domain.Event](newEvent func(uuid.UUID, string) T) func(uuid.UUID, recordState, string) domain.Event {
	return func(id uuid.UUID, _ recordState, reason string) domain.Event { return newEvent(id, reason) }
}

// updatedBy adapts an *Updated constructor.
func updatedBy[T domain.Event](newEvent func(uuid.UUID, map[string]any) T) func(uuid.UUID, map[string]any) domain.Event {
	return func(id uuid.UUID, changes map[string]any) domain.Event { return newEvent(id, changes) }
}

// restoredRow reads a row and turns it into its restore event.
func restoredRow[T any, E domain.Event](
	get func(repository.ReadModelStore, context.Context, domain.BranchID, uuid.UUID) (*T, error),
	event func(*T) (E, error),
) func(context.Context, repository.ReadModelStore, uuid.UUID) (domain.Event, error) {
	return func(ctx context.Context, store repository.ReadModelStore, id uuid.UUID) (domain.Event, error) {
		row, err := get(store, ctx, domain.MainBranchID, id)
		if err != nil || row == nil {
			return nil, err
		}
		return event(row)
	}
}

// infallible adapts a row's restore event that cannot fail.
func infallible[T any, E domain.Event](event func(*T) E) func(*T) (E, error) {
	return func(row *T) (E, error) { return event(row), nil }
}

// recordSpecs describes every kind of record a merge can change. fields are
// the change keys the kind's *Updated projection takes; a merge sets no other,
// but for a media item's group_id, which a revert leaves (#1868).
var recordSpecs = map[recordKind]recordSpec{
	kindPerson: {
		read: readPersonRecord, decode: decodeAs[domain.PersonRestored],
		updated: updatedBy(domain.NewPersonUpdated), deleted: deletedBy(domain.NewPersonDeleted),
		fields: []string{
			"given_name", "surname", "gender", "birth_date", "birth_place", "birth_place_lat", "birth_place_long", "birth_place_origin",
			"death_date", "death_place", "death_place_lat", "death_place_long", "death_place_origin",
			"notes", "birth_notes", "death_notes", "research_status", "restriction", "living_override",
		},
	},
	kindFamily: {
		read: readFamilyRecord, decode: decodeAs[domain.FamilyRestored],
		updated: updatedBy(domain.NewFamilyUpdated), deleted: deletedBy(domain.NewFamilyDeleted),
		fields: []string{
			"partner1_id", "partner2_id", "relationship_type", "marriage_date", "marriage_place",
			"marriage_place_lat", "marriage_place_long", "marriage_place_origin", "restriction",
		},
	},
	kindSource: {
		read: readSourceRecord, decode: decodeAs[domain.SourceRestored],
		updated: updatedBy(domain.NewSourceUpdated), deleted: deletedBy(domain.NewSourceDeleted),
		fields: []string{
			"source_type", "title", "author", "publisher", "publish_date", "url", "repository_id", "repository_name",
			"collection_name", "call_number", "notes", "restriction",
		},
	},
	kindCitation: {
		read: readCitationRecord, decode: decodeAs[domain.CitationRestored],
		updated: updatedBy(domain.NewCitationUpdated), deleted: deletedBy(domain.NewCitationDeleted),
		fields: []string{
			"source_id", "fact_type", "fact_owner_id", "fact_id", "page", "volume", "source_quality", "informant_type",
			"evidence_type", "quoted_text", "entry_date", "analysis", "template_id", "fields", "restriction",
		},
	},
	kindNote: {
		read: restoredRow(repository.ReadModelStore.GetNote, infallible(restoredNote)), decode: decodeAs[domain.NoteRestored],
		updated: updatedBy(domain.NewNoteUpdated), deleted: deletedBy(domain.NewNoteDeleted),
		fields: []string{"text", "restriction"},
	},
	kindMedia: {
		read: readMediaRecord, decode: decodeAs[domain.MediaRestored],
		updated: updatedBy(domain.NewMediaUpdated), deleted: deletedBy(domain.NewMediaDeleted),
		fields: []string{
			"title", "description", "media_type", "crop_left", "crop_top", "crop_width", "crop_height",
			"files", "format", "translations", "restriction", "profile_photo", domain.MediaPlacesChange,
		},
	},
	kindMediaTag: {
		read: restoredRow(repository.ReadModelStore.GetMediaTag, infallible(func(t *repository.MediaTagReadModel) domain.MediaTagRestored {
			return restoredTag(t, t.PersonID)
		})),
		decode:  decodeAs[domain.MediaTagRestored],
		updated: updatedBy(domain.NewMediaTagUpdated), deleted: deletedBy(domain.NewMediaTagDeleted),
		fields: []string{"person_id", "left", "top", "width", "height"},
	},
	kindLifeEvent: {
		read: restoredRow(repository.ReadModelStore.GetEvent, infallible(restoredLifeEvent)), decode: decodeAs[domain.LifeEventRestored],
		updated: updatedBy(domain.NewLifeEventUpdated), deleted: deletedBy(domain.NewLifeEventDeleted),
		fields: []string{
			"fact_type", "date", "place", "address", "description", "cause", "age", "is_negated", "type_detail", "notes",
			"place_lat", "place_long",
		},
	},
	kindAttribute: {
		read: restoredRow(repository.ReadModelStore.GetAttribute, infallible(restoredAttribute)), decode: decodeAs[domain.AttributeRestored],
		updated: updatedBy(domain.NewAttributeUpdated), deleted: deletedBy(domain.NewAttributeDeleted),
		fields: []string{"fact_type", "value", "date", "place"},
	},
	kindAssociation: {
		read: restoredRow(repository.ReadModelStore.GetAssociation, infallible(restoredAssociation)), decode: decodeAs[domain.AssociationRestored],
		updated: updatedBy(domain.NewAssociationUpdated), deleted: deletedBy(domain.NewAssociationDeleted),
		fields: []string{"role", "phrase", "notes", "note_ids"},
	},
	kindEvidenceAnalysis: {
		read: restoredRow(repository.ReadModelStore.GetEvidenceAnalysis, restoredAnalysis), decode: decodeAs[domain.EvidenceAnalysisRestored],
		updated: updatedBy(domain.NewEvidenceAnalysisUpdated), deleted: deletedBy(domain.NewEvidenceAnalysisDeleted),
		fields: []string{"fact_type", "subject_id", "fact_id", "citation_ids", "conclusion", "research_status", "notes"},
	},
	kindEvidenceConflict: {
		read: restoredRow(repository.ReadModelStore.GetEvidenceConflict, restoredConflict), decode: decodeAs[domain.EvidenceConflictRestored],
		// Its two fields are set together, by an event of their own.
		updated: func(id uuid.UUID, changes map[string]any) domain.Event {
			resolution, _ := changes["resolution"].(string)
			status, _ := changes["status"].(string)
			return domain.NewEvidenceConflictResolved(id, resolution, domain.ConflictStatus(status))
		},
		deleted: deletedBy(domain.NewEvidenceConflictDeleted),
		fields:  []string{"resolution", "status"},
	},
	kindResearchLog: {
		read: restoredRow(repository.ReadModelStore.GetResearchLog, infallible(restoredResearchLog)), decode: decodeAs[domain.ResearchLogRestored],
		updated: updatedBy(domain.NewResearchLogUpdated), deleted: deletedBy(domain.NewResearchLogDeleted),
		fields: []string{"subject_id", "subject_type", "repository", "search_description", "outcome", "notes", "search_date"},
	},
	kindProofSummary: {
		read: restoredRow(repository.ReadModelStore.GetProofSummary, restoredProofSummary), decode: decodeAs[domain.ProofSummaryRestored],
		updated: updatedBy(domain.NewProofSummaryUpdated), deleted: deletedBy(domain.NewProofSummaryDeleted),
		fields: []string{"fact_type", "subject_id", "fact_id", "conclusion", "argument", "analysis_ids", "research_status"},
	},
	// A pair is there while it is marked not a duplicate (#1036).
	kindDuplicatePair: {
		read: restoredRow(repository.ReadModelStore.GetDuplicateDismissal, infallible(dismissedPair)), decode: decodeAs[domain.DuplicateDismissed],
		// Set by dismissing the pair anew, as a branch does that restored it.
		fields: []string{"reason"},
		deleted: func(id uuid.UUID, now recordState, _ string) domain.Event {
			person := func(field string) uuid.UUID {
				raw, _ := now[field].(string)
				parsed, _ := uuid.Parse(raw)
				return parsed
			}
			return domain.DuplicateRestored{BaseEvent: domain.NewBaseEvent(), PairID: id, Person1ID: person("person1_id"), Person2ID: person("person2_id")}
		},
	},
}

func dismissedPair(d *repository.DuplicateDismissalReadModel) domain.DuplicateDismissed {
	return domain.DuplicateDismissed{BaseEvent: domain.NewBaseEvent(), PairID: d.ID, Person1ID: d.Person1ID, Person2ID: d.Person2ID, Reason: d.Reason}
}

func readPersonRecord(ctx context.Context, store repository.ReadModelStore, id uuid.UUID) (domain.Event, error) {
	person, err := store.GetPerson(ctx, domain.MainBranchID, id)
	if err != nil || person == nil {
		return nil, err
	}
	names, err := store.GetPersonNames(ctx, domain.MainBranchID, id)
	if err != nil {
		return nil, err
	}
	ids, err := store.GetPersonExternalIDs(ctx, domain.MainBranchID, id)
	if err != nil {
		return nil, err
	}
	return restoredPerson(person, names, externalIDsOf(ids, func(x repository.PersonExternalIDReadModel) (string, string) { return x.Value, x.Type })), nil
}

func readFamilyRecord(ctx context.Context, store repository.ReadModelStore, id uuid.UUID) (domain.Event, error) {
	family, err := store.GetFamily(ctx, domain.MainBranchID, id)
	if err != nil || family == nil {
		return nil, err
	}
	children, err := store.GetFamilyChildren(ctx, domain.MainBranchID, id)
	if err != nil {
		return nil, err
	}
	ids, err := store.GetFamilyExternalIDs(ctx, domain.MainBranchID, id)
	if err != nil {
		return nil, err
	}
	return restoredFamily(family, children, externalIDsOf(ids, func(x repository.FamilyExternalIDReadModel) (string, string) { return x.Value, x.Type })), nil
}

func readSourceRecord(ctx context.Context, store repository.ReadModelStore, id uuid.UUID) (domain.Event, error) {
	source, err := store.GetSource(ctx, domain.MainBranchID, id)
	if err != nil || source == nil {
		return nil, err
	}
	ids, err := store.GetSourceExternalIDs(ctx, domain.MainBranchID, id)
	if err != nil {
		return nil, err
	}
	return restoredSource(source, externalIDsOf(ids, func(x repository.SourceExternalIDReadModel) (string, string) { return x.Value, x.Type })), nil
}

func readCitationRecord(ctx context.Context, store repository.ReadModelStore, id uuid.UUID) (domain.Event, error) {
	citation, err := store.GetCitation(ctx, domain.MainBranchID, id)
	if err != nil || citation == nil {
		return nil, err
	}
	ids, err := store.GetCitationExternalIDs(ctx, domain.MainBranchID, id)
	if err != nil {
		return nil, err
	}
	return restoredCitation(citation, externalIDsOf(ids, func(x repository.CitationExternalIDReadModel) (string, string) { return x.Value, x.Type }))
}

func readMediaRecord(ctx context.Context, store repository.ReadModelStore, id uuid.UUID) (domain.Event, error) {
	item, err := store.GetMedia(ctx, domain.MainBranchID, id)
	if err != nil || item == nil {
		return nil, err
	}
	restored := restoredItem(item, item.EntityID)
	restored.ProfilePhoto = item.ProfilePhoto
	return restored, nil
}

// readState returns the record's state in store, or nil when it is not there.
func readState(ctx context.Context, store repository.ReadModelStore, key recordKey) (recordState, error) {
	event, err := recordSpecs[key.kind].read(ctx, store, key.id)
	if err != nil {
		return nil, fmt.Errorf("reading %s %s: %w", key.kind, key.id, err)
	}
	if event == nil {
		return nil, nil
	}
	return stateOf(key.kind, event)
}

// stateOf returns the state that event, a kind's restore event, carries.
func stateOf(kind recordKind, event domain.Event) (recordState, error) {
	payload, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}
	var state recordState
	if err := json.Unmarshal(payload, &state); err != nil {
		return nil, err
	}
	for _, key := range []string{"id", "timestamp", "file_data", "thumbnail_data", "content_hash", "thumbnail_hash"} {
		delete(state, key)
	}
	for _, field := range dateFields {
		if date, ok := state[field].(map[string]any); ok {
			state[field] = date["raw"]
		}
	}
	switch kind {
	case kindPerson:
		splitList(state, "names", "name_id", nameFieldOf)
	case kindFamily:
		splitList(state, "children", "person_id", childFieldOf)
	case kindMedia:
		first := make(map[string]any)
		for _, field := range []string{"fact_type", "fact_id", "citation_id"} {
			if v, ok := state[field]; ok {
				first[field] = v
				delete(state, field)
			}
		}
		more, _ := state["more_places"].([]any)
		delete(state, "more_places")
		if len(first) > 0 || len(more) > 0 {
			state[domain.MediaPlacesChange] = append([]any{first}, more...)
		}
	}
	maps.DeleteFunc(state, func(_ string, v any) bool { return emptyValue(v) })
	return state, nil
}

// splitList replaces the list in field by a field for each of its items, keyed
// by the item's id.
func splitList(state recordState, field, idField string, key func(string) string) {
	items, _ := state[field].([]any)
	delete(state, field)
	for _, item := range items {
		if fields, ok := item.(map[string]any); ok {
			id, _ := fields[idField].(string)
			state[key(id)] = fields
		}
	}
}

// joinList is the inverse of splitList.
func joinList(payload map[string]any, field, prefix string) {
	var keys []string
	for key := range payload {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	items := make([]any, 0, len(keys))
	for _, key := range keys {
		items = append(items, payload[key])
		delete(payload, key)
	}
	payload[field] = items
}

// emptyValue reports whether v is what an unset field holds. Zero is a value:
// a crop or a tag may start at the edge.
func emptyValue(v any) bool {
	switch value := v.(type) {
	case nil:
		return true
	case string:
		return value == ""
	case bool:
		return !value
	case []any:
		return len(value) == 0
	case map[string]any:
		return len(value) == 0
	}
	return false
}

// restoreEvent returns the event that brings a record of kind back as state,
// the inverse of stateOf, as a new event.
func restoreEvent(kind recordKind, state recordState) (domain.Event, error) {
	payload := maps.Clone(map[string]any(state))
	switch kind {
	case kindPerson:
		joinList(payload, "names", nameField)
	case kindFamily:
		joinList(payload, "children", childField)
	case kindMedia:
		if places, ok := payload[domain.MediaPlacesChange].([]any); ok && len(places) > 0 {
			if first, ok := places[0].(map[string]any); ok {
				maps.Copy(payload, first)
			}
			payload["more_places"] = places[1:]
		}
		delete(payload, domain.MediaPlacesChange)
	}
	for _, field := range dateFields {
		if raw, ok := payload[field].(string); ok {
			payload[field] = domain.ParseGenDate(raw)
		}
	}
	return newEventOf(payload, recordSpecs[kind].decode)
}

// newEventOf decodes payload as a new event, with its own id and time.
func newEventOf(payload map[string]any, decode func([]byte) (domain.Event, error)) (domain.Event, error) {
	payload = maps.Clone(payload)
	payload["id"], payload["timestamp"] = uuid.New(), time.Now().UTC()
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return decode(encoded)
}

// recordRef is one reference a record makes to another. The record it names is
// one of kinds.
type recordRef struct {
	field string
	kinds []recordKind
	id    uuid.UUID
}

var (
	personKinds  = []recordKind{kindPerson}
	subjectKinds = []recordKind{kindPerson, kindFamily}
	// factKinds are what a fact id can name: a birth, death or marriage held
	// on the owner's record is named by the owner's id (#1319).
	factKinds = []recordKind{kindLifeEvent, kindAttribute, kindName, kindAssociation, kindPerson, kindFamily}
)

// refsOf returns what the record event would restore refers to.
func refsOf(event domain.Event) []recordRef {
	var refs []recordRef
	add := func(field string, kinds []recordKind, ids ...*uuid.UUID) {
		for _, id := range ids {
			if id != nil && *id != uuid.Nil {
				refs = append(refs, recordRef{field: field, kinds: kinds, id: *id})
			}
		}
	}
	addAll := func(field string, kind recordKind, ids []uuid.UUID) {
		for i := range ids {
			add(field, []recordKind{kind}, &ids[i])
		}
	}
	switch e := event.(type) {
	case domain.FamilyRestored:
		add("partner1_id", personKinds, e.Partner1ID)
		add("partner2_id", personKinds, e.Partner2ID)
		for i := range e.Children {
			add(childFieldOf(e.Children[i].PersonID.String()), personKinds, &e.Children[i].PersonID)
		}
	case domain.SourceRestored:
		add("repository_id", []recordKind{kindRepository}, e.RepositoryID)
	case domain.CitationRestored:
		add("source_id", []recordKind{kindSource}, &e.SourceID)
		add("fact_owner_id", subjectKinds, &e.FactOwnerID)
		add("fact_id", factKinds, e.FactID)
	case domain.LifeEventRestored:
		add("person_id", personKinds, e.PersonID)
		add("family_id", []recordKind{kindFamily}, e.FamilyID)
	case domain.AttributeRestored:
		add("person_id", personKinds, &e.PersonID)
	case domain.AssociationRestored:
		if e.FamilyID != nil {
			add("family_id", []recordKind{kindFamily}, e.FamilyID)
		} else {
			add("person_id", personKinds, &e.PersonID)
		}
		add("associate_id", personKinds, &e.AssociateID)
		add("fact_id", factKinds, e.FactID)
		addAll("note_ids", kindNote, e.NoteIDs)
	case domain.MediaRestored:
		add("entity_id", []recordKind{recordKind(e.EntityType)}, &e.EntityID)
		first := domain.MediaPlace{FactType: e.FactType, FactID: e.FactID, CitationID: e.CitationID}
		for _, place := range domain.MediaPlaces(first, e.MorePlaces) {
			add(domain.MediaPlacesChange, factKinds, place.FactID)
			add(domain.MediaPlacesChange, []recordKind{kindCitation}, place.CitationID)
		}
	case domain.MediaTagRestored:
		add("media_id", []recordKind{kindMedia}, &e.MediaID)
		add("person_id", personKinds, e.PersonID)
	case domain.EvidenceAnalysisRestored:
		add("subject_id", subjectKinds, &e.SubjectID)
		add("fact_id", factKinds, e.FactID)
		addAll("citation_ids", kindCitation, e.CitationIDs)
	case domain.EvidenceConflictRestored:
		add("subject_id", subjectKinds, &e.SubjectID)
		add("fact_id", factKinds, e.FactID)
		addAll("analysis_ids", kindEvidenceAnalysis, e.AnalysisIDs)
	case domain.ResearchLogRestored:
		add("subject_id", subjectKinds, &e.SubjectID)
	case domain.ProofSummaryRestored:
		add("subject_id", subjectKinds, &e.SubjectID)
		add("fact_id", factKinds, e.FactID)
		addAll("analysis_ids", kindEvidenceAnalysis, e.AnalysisIDs)
	}
	return refs
}

// isPresent reports whether store has the record.
func isPresent(ctx context.Context, store repository.ReadModelStore, kind recordKind, id uuid.UUID) (bool, error) {
	main := domain.MainBranchID
	var none bool
	var err error
	switch kind {
	case kindPerson:
		none, err = gone(store.GetPerson(ctx, main, id))
	case kindFamily:
		none, err = gone(store.GetFamily(ctx, main, id))
	case kindSource:
		none, err = gone(store.GetSource(ctx, main, id))
	case kindCitation:
		none, err = gone(store.GetCitation(ctx, main, id))
	case kindName:
		none, err = gone(store.GetPersonName(ctx, main, id))
	case kindRepository:
		none, err = gone(store.GetRepository(ctx, id))
	default:
		spec, ok := recordSpecs[kind]
		if !ok {
			return false, fmt.Errorf("unknown record kind %q", kind)
		}
		var event domain.Event
		event, err = spec.read(ctx, store, id)
		none = event == nil
	}
	if err != nil {
		return false, fmt.Errorf("reading %s %s: %w", kind, id, err)
	}
	return !none, nil
}
