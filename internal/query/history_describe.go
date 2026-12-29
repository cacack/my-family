package query

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Describing a batch of change entries (#827, #739).
//
// A change entry needs three things its own event does not carry: a display
// name for the entity, the values an update REPLACED (old_value), and for a
// sub-record (a life event, a citation, a media item) the entity whose page
// shows it. All three come from the same place — the state of the entity's
// stream just before (and after) the event — so a batch is described in one
// pass:
//
//  1. The streams the batch touches are read with ONE set-based event-store
//     read on main (ReadStreamsForBranch) and, on a branch, one more for the
//     branch's own events — never one read per entry.
//  2. Each stream's events, filtered to what the scope actually sees
//     (branchVisibleStreamEvents), are folded in position order. Every
//     batched event's field changes are taken against the state folded so
//     far, which is exactly the prior value; the final fold is the entity's
//     current state in the scope, which names it.
//  3. Person/family/source/citation names still come from the read model in
//     one batched lookup per type (resolveEntityNamesOn), including the
//     people an association, a family or a child link refers to.
//  4. A referred-to person the read model no longer holds (deleted since) is
//     named from their own folded stream, read for all such people with one
//     more set-based read per side (foldRelatedPeople).
//
// The read-model query count therefore stays bounded by the number of entity
// types, and the event-store read count by four, whatever the batch size.

// maxHistoryStateEvents caps each event-store read that rebuilds the state of
// a batch's streams. A batch whose streams hold more events than this still
// renders: entries past the last event read simply carry no old_value, never
// a wrong one. A variable only so tests can reach the cap cheaply.
var maxHistoryStateEvents = 20000

// noteExcerptLength is how many characters of free text (a note, a
// conclusion, a search description) a display name keeps.
const noteExcerptLength = 60

// streamState is the folded state of one stream as a scope sees it.
type streamState struct {
	// fields are the entity's current field values, keyed by the JSON field
	// names of its Created event (which its Updated events' change keys share),
	// dates collapsed to their raw text.
	fields map[string]any
	// names are a person's name variants by name id (NameAdded/NameUpdated).
	names map[string]map[string]any
	// created reports that the entity's creation event was folded, so its
	// fields describe the whole entity rather than a few updated ones.
	created bool
	// mergedName is the display name of a person PersonMerged folded into
	// this one, from the event's snapshot.
	mergedName string
	// entityType is the type the stream's folded events say it is, so an id
	// that may name several types is labeled only as the one it is.
	entityType string
}

func newStreamState() *streamState {
	return &streamState{fields: map[string]any{}, names: map[string]map[string]any{}}
}

func (st *streamState) str(field string) string {
	if st == nil {
		return ""
	}
	if v, ok := st.fields[field].(string); ok {
		return v
	}
	return ""
}

func (st *streamState) id(field string) (uuid.UUID, bool) {
	id, err := uuid.Parse(st.str(field))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

// historyDescription is everything describeEvents resolved for a batch.
type historyDescription struct {
	names   *entityNames
	states  map[uuid.UUID]*streamState
	changes map[uuid.UUID]map[string]FieldChange // by event id
	// placeholderUnresolved names a person the read model does not hold
	// (deleted since) as the placeholder rather than from their folded
	// stream: a record that does not resolve is protected (ADR-008 §3).
	// Set from the service's changeRedactor.
	placeholderUnresolved bool
	// hidden are the records a merge conflict's values refer to that the
	// principal may not see (redaction.hiddenReferences).
	hidden map[uuid.UUID]bool
}

// describeEvents resolves names, field changes and owners for a batch of
// events as branchID sees them. See the comment at the top of this file.
func (s *HistoryService) describeEvents(ctx context.Context, branchID domain.BranchID, events []repository.StoredEvent) (*historyDescription, error) {
	streams, reliableUpTo, err := s.readBatchStreams(ctx, branchID, events)
	if err != nil {
		return nil, err
	}

	batch := make(map[uuid.UUID]bool, len(events))
	for i := range events {
		batch[events[i].ID] = true
	}

	desc := &historyDescription{
		states:                make(map[uuid.UUID]*streamState, len(streams)),
		changes:               make(map[uuid.UUID]map[string]FieldChange),
		placeholderUnresolved: s.redactor.placeholderUnresolved(ctx),
	}
	for streamID, streamEvents := range streams {
		state := newStreamState()
		for i := range streamEvents {
			evt := &streamEvents[i]
			if batch[evt.ID] {
				desc.changes[evt.ID] = fieldChanges(evt, state, evt.Position <= reliableUpTo)
			}
			state.apply(evt)
		}
		desc.states[streamID] = state
	}

	refs := newEntityRefs()
	for i := range events {
		class, ok := classifyHistoryEvent(events[i].EventType)
		if !ok || class.Excluded() {
			continue
		}
		refs.addEvent(class.EntityType, events[i].StreamID, &events[i])
		desc.registerRelated(refs, class.EntityType, events[i].StreamID)
	}
	if desc.names, err = s.resolveEntityNamesOn(ctx, branchID, refs); err != nil {
		return nil, err
	}
	if err := s.foldRelatedPeople(ctx, branchID, desc, refs); err != nil {
		return nil, err
	}
	return desc, nil
}

// readBatchStreams reads every event of the streams the batch touches, as
// branchID sees them, grouped by stream and ordered by position. The batch's
// own events are always included, so a batch still describes itself when the
// store read comes back short. reliableUpTo is the position up to which the
// reads are complete: a read that hit its cap may be missing later events.
func (s *HistoryService) readBatchStreams(ctx context.Context, branchID domain.BranchID, events []repository.StoredEvent) (map[uuid.UUID][]repository.StoredEvent, int64, error) {
	var streamIDs []uuid.UUID
	seen := make(map[uuid.UUID]bool)
	for i := range events {
		if !seen[events[i].StreamID] {
			seen[events[i].StreamID] = true
			streamIDs = append(streamIDs, events[i].StreamID)
		}
	}
	return s.readStreams(ctx, branchID, streamIDs, events)
}

// readStreams reads every event of streamIDs as branchID sees them — one
// set-based read on main and, on a branch, one more for the branch's own
// events — plus the given extra events, grouped by stream and filtered to
// what the scope sees. See readBatchStreams for reliableUpTo.
func (s *HistoryService) readStreams(ctx context.Context, branchID domain.BranchID, streamIDs []uuid.UUID, extra []repository.StoredEvent) (map[uuid.UUID][]repository.StoredEvent, int64, error) {
	if len(streamIDs) == 0 {
		return nil, math.MaxInt64, nil
	}

	reliableUpTo := int64(math.MaxInt64)
	read := func(scope domain.BranchID) ([]repository.StoredEvent, error) {
		got, err := s.eventStore.ReadStreamsForBranch(ctx, streamIDs, scope, 0, maxHistoryStateEvents)
		if err != nil {
			return nil, fmt.Errorf("read stream state: %w", err)
		}
		if len(got) >= maxHistoryStateEvents {
			reliableUpTo = min(reliableUpTo, got[len(got)-1].Position)
		}
		return got, nil
	}
	all, err := read(domain.MainBranchID)
	if err != nil {
		return nil, 0, err
	}
	if !branchID.IsMain() {
		own, err := read(branchID)
		if err != nil {
			return nil, 0, err
		}
		all = append(all, own...)
	}

	byID := make(map[uuid.UUID]bool, len(all))
	for i := range all {
		byID[all[i].ID] = true
	}
	for i := range extra {
		if !byID[extra[i].ID] {
			byID[extra[i].ID] = true
			all = append(all, extra[i])
		}
	}

	grouped := make(map[uuid.UUID][]repository.StoredEvent, len(streamIDs))
	for i := range all {
		grouped[all[i].StreamID] = append(grouped[all[i].StreamID], all[i])
	}
	for streamID, streamEvents := range grouped {
		grouped[streamID] = branchVisibleStreamEvents(streamEvents, branchID)
	}
	return grouped, reliableUpTo, nil
}

// foldRelatedPeople folds the streams of the people the batch's names refer
// to (a family's partners, an association's people, a linked child) that
// neither the read model nor the batch's own streams can name — people who
// have since been deleted. It is one more set-based read per side, and only
// when such a person exists, so the event-store read count stays bounded.
func (s *HistoryService) foldRelatedPeople(ctx context.Context, branchID domain.BranchID, d *historyDescription, refs entityRefs) error {
	var missing []uuid.UUID
	for _, id := range refs.ids(entityTypePerson) {
		if d.names.persons[id] == nil && d.states[id] == nil {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i].String() < missing[j].String() })
	return s.foldStreams(ctx, branchID, d, missing)
}

// foldStreams folds each of streamIDs, as branchID sees them, into d.states
// with one set-based read. No ids, no read.
func (s *HistoryService) foldStreams(ctx context.Context, branchID domain.BranchID, d *historyDescription, streamIDs []uuid.UUID) error {
	if len(streamIDs) == 0 {
		return nil
	}
	streams, _, err := s.readStreams(ctx, branchID, streamIDs, nil)
	if err != nil {
		return err
	}
	for streamID, streamEvents := range streams {
		state := newStreamState()
		for i := range streamEvents {
			state.apply(&streamEvents[i])
		}
		d.states[streamID] = state
	}
	return nil
}

// registerRelated registers the other entities a sub-record's display name
// refers to, so the single batched read-model lookup covers them.
func (d *historyDescription) registerRelated(refs entityRefs, entityType string, streamID uuid.UUID) {
	state := d.states[streamID]
	if state == nil {
		return
	}
	switch entityType {
	case entityTypeAssociation:
		for _, field := range []string{"person_id", "associate_id"} {
			if id, ok := state.id(field); ok {
				refs.add(entityTypePerson, id)
			}
		}
	case entityTypeMediaTag:
		if id, ok := state.id("person_id"); ok {
			refs.add(entityTypePerson, id)
		}
	case entityTypeCitation:
		if id, ok := state.id("source_id"); ok {
			refs.add(entityTypeSource, id)
		}
	case entityTypeFamily:
		for _, field := range []string{"partner1_id", "partner2_id"} {
			if id, ok := state.id(field); ok {
				refs.add(entityTypePerson, id)
			}
		}
	case entityTypeDuplicatePair:
		for _, field := range []string{"person1_id", "person2_id"} {
			if id, ok := state.id(field); ok {
				refs.add(entityTypePerson, id)
			}
		}
	}
}

// eventFields decodes an event's payload into a generic field map with the
// envelope and file content fields (bytes and hashes, ADR-020 §2) dropped and dates collapsed to their raw text.
func eventFields(evt *repository.StoredEvent) map[string]any {
	var fields map[string]any
	if err := json.Unmarshal(evt.Data, &fields); err != nil || fields == nil {
		return map[string]any{}
	}
	for _, key := range []string{"id", "timestamp", "file_data", "thumbnail_data", "content_hash", "thumbnail_hash"} {
		delete(fields, key)
	}
	for key, value := range fields {
		fields[key] = normalizeFieldValue(value)
	}
	return fields
}

// normalizeFieldValue collapses a GenDate (an object with a "raw" text) to
// that text, the form an update's change map carries dates in.
func normalizeFieldValue(value any) any {
	if m, ok := value.(map[string]any); ok {
		if raw, ok := m["raw"].(string); ok {
			return raw
		}
	}
	return value
}

// apply folds one event into the state.
func (st *streamState) apply(evt *repository.StoredEvent) {
	if st.applyUnclassified(evt) {
		return
	}

	class, ok := classifyHistoryEvent(evt.EventType)
	if !ok || class.Excluded() {
		return
	}
	st.entityType = class.EntityType
	switch class.Action {
	case actionCreated:
		st.fields = eventFields(evt)
		st.created = true
	case actionRestored:
		st.applyRestored(eventFields(evt))
	case actionUpdated:
		st.applyChanges(eventFields(evt))
	}
}

// applyRestored replaces the state with the restored record's, whole in the
// event: its created event's fields, and a person's names (ADR-019 §2).
func (st *streamState) applyRestored(fields map[string]any) {
	names, _ := fields["names"].([]any)
	delete(fields, "names")
	st.fields = fields
	st.created = true
	st.names = make(map[string]map[string]any, len(names))
	for _, n := range names {
		if name, ok := n.(map[string]any); ok {
			if nameID, ok := name["name_id"].(string); ok {
				st.names[nameID] = name
			}
		}
	}
}

// applyChanges folds an update event's changes map into the state.
func (st *streamState) applyChanges(fields map[string]any) {
	if changes, ok := fields["changes"].(map[string]any); ok {
		for key, value := range changes {
			st.fields[placeChangeKey(key, value)] = normalizeFieldValue(value)
		}
	}
}

// applyUnclassified folds the events whose effect on the state is not a plain
// create or update: names, merges, restores and conflict resolutions, and the
// child links that leave it unchanged. It reports whether evt was one of them.
func (st *streamState) applyUnclassified(evt *repository.StoredEvent) bool {
	switch evt.EventType {
	case "NameAdded", "NameUpdated":
		fields := eventFields(evt)
		if nameID, ok := fields["name_id"].(string); ok {
			st.names[nameID] = fields
		}
	case "NameRemoved":
		fields := eventFields(evt)
		if nameID, ok := fields["name_id"].(string); ok {
			delete(st.names, nameID)
		}
	case "ChildLinkedToFamily", "ChildUnlinkedFromFamily":
	case "PersonMerged":
		st.applyPersonMerged(eventFields(evt))
	case "DuplicateRestored":
		// It names the pair it restores, so the pair is named even when the
		// dismissal it undoes was not folded (#1036).
		if !st.created {
			st.fields = eventFields(evt)
		}
	case "EvidenceConflictResolved":
		fields := eventFields(evt)
		for _, key := range []string{"resolution", "status"} {
			if value, ok := fields[key]; ok {
				st.fields[key] = value
			}
		}
	case "PlaceUpdated":
		// Every place event carries the text beside the place's key, which
		// names the place until a display name is set (ADR-009 §2).
		st.entityType = entityTypePlace
		fields := eventFields(evt)
		st.fields["text"] = fields["text"]
		st.applyChanges(fields)
	case "PlaceAliased", "PlaceUnaliased":
		st.entityType = entityTypePlace
		fields := eventFields(evt)
		st.fields["text"] = fields["text"]
		st.fields[placeAliasField] = fields["target_text"]
	case "PlaceSuggestionDismissed":
		st.entityType = entityTypePlace
		st.fields["text"] = eventFields(evt)["text"]
	case "BundledHistoricalEventHidden", "BundledHistoricalEventShown":
		// They carry the bundled event's name, which names the stream.
		st.entityType = entityTypeHistoricalEvent
		st.fields["name"] = eventFields(evt)["name"]
		st.fields[historicalEventHiddenField] = evt.EventType == "BundledHistoricalEventHidden"
	case "MediaContentAttached":
		st.entityType = entityTypeMedia
		fields := eventFields(evt)
		for _, key := range mediaContentFields {
			if value, ok := fields[key]; ok {
				st.fields[key] = value
			}
		}
	default:
		return false
	}
	return true
}

// applyPersonMerged folds a PersonMerged event's resolved fields and the
// merged-away person's name into the survivor's state.
func (st *streamState) applyPersonMerged(fields map[string]any) {
	if resolved, ok := fields["resolved_fields"].(map[string]any); ok {
		for key, value := range resolved {
			st.fields[key] = normalizeFieldValue(value)
		}
	}
	if snapshot, ok := fields["merged_person_snapshot"].(map[string]any); ok {
		st.mergedName = mergedPersonName(snapshot)
	}
}

// fieldChanges returns the field-level changes evt makes to prior, the state
// folded from every earlier event of its stream. withOld is false when that
// fold may be incomplete (see readBatchStreams), in which case no old value is
// reported rather than a possibly wrong one. Created and deleted events carry
// no field changes.
func fieldChanges(evt *repository.StoredEvent, prior *streamState, withOld bool) map[string]FieldChange {
	if special, ok := specialFieldChanges[evt.EventType]; ok {
		return special(eventFields(evt), prior, withOld)
	}
	class, ok := classifyHistoryEvent(evt.EventType)
	if !ok || class.Action != actionUpdated {
		return nil
	}
	changesMap, ok := eventFields(evt)["changes"].(map[string]any)
	if !ok {
		return nil
	}
	changes := make(map[string]FieldChange, len(changesMap))
	for key, value := range changesMap {
		if change, ok := placeChanges[key]; ok {
			changes[placesField] = change
			continue
		}
		if key == domain.MediaPlacesChange {
			// A merge revert's return to the places before the merge (#842).
			changes[placesField] = FieldChange{OldValue: "The places a merge gave it", NewValue: *describePlaces(normalizeFieldValue(value))}
			continue
		}
		changes[key] = FieldChange{OldValue: oldValue(prior.fields[key], withOld), NewValue: normalizeFieldValue(value)}
	}
	return changes
}

// placeChanges describes each MediaUpdated change that moves or adds a
// media item's places rather than setting a field of it as a place change,
// not its raw value: a life event delete's move of the places under the event
// onto the owner's record (domain.MediaUnplaceFactChange, #1945), and a person
// merge's carrying of a dropped item's places to the item it keeps
// (domain.MediaAddPlacesChange, #2048).
var placeChanges = map[string]FieldChange{
	domain.MediaUnplaceFactChange: {OldValue: "Under a deleted life event", NewValue: "Its owner's record"},
	domain.MediaAddPlacesChange:   {OldValue: "Its own places", NewValue: "Also a merged copy's places"},
}

// placesField is the field a place change (placeChanges) shows as.
const placesField = "places"

// placeChangeKey keys a place change (placeChanges) by its value, so each one
// is a field of its own in a folded state and in a merge's edited fields:
// each applies to the places as they stand, so two never disagree. Any other
// key is returned as it is.
func placeChangeKey(key string, value any) string {
	if _, ok := placeChanges[key]; !ok {
		return key
	}
	return key + ":" + fmt.Sprint(value)
}

// placeChangeOf returns the place change a key from placeChangeKey names.
func placeChangeOf(field string) (FieldChange, bool) {
	key, _, found := strings.Cut(field, ":")
	if !found {
		return FieldChange{}, false
	}
	change, ok := placeChanges[key]
	return change, ok
}

// oldValue reports value as a change's old value only when the fold that
// produced it is complete.
func oldValue(value any, withOld bool) any {
	if !withOld {
		return nil
	}
	return value
}

// specialFieldChanges derives the changes of the events that carry no
// "changes" map: they are described from their payload against the prior state.
var specialFieldChanges = map[string]func(fields map[string]any, prior *streamState, withOld bool) map[string]FieldChange{
	"NameAdded":                nameAddedChanges,
	"NameUpdated":              nameUpdatedChanges,
	"NameRemoved":              nameRemovedChanges,
	"PersonMerged":             personMergedChanges,
	"EvidenceConflictResolved": conflictResolvedChanges,
	"MediaContentAttached":     mediaContentAttachedChanges,
	"BrickWallSet":             brickWallSetChanges,
	"BrickWallResolved":        brickWallResolvedChanges,
	"PlaceAliased":             placeAliasedChanges,
	"PlaceUnaliased":           placeUnaliasedChanges,
	"PlaceSuggestionDismissed": placeSuggestionDismissedChanges,
	"BundledHistoricalEventHidden": func(_ map[string]any, prior *streamState, withOld bool) map[string]FieldChange {
		return historicalEventHiddenChanges(true, prior, withOld)
	},
	"BundledHistoricalEventShown": func(_ map[string]any, prior *streamState, withOld bool) map[string]FieldChange {
		return historicalEventHiddenChanges(false, prior, withOld)
	},
}

// historicalEventHiddenField is the change of hiding or showing a bundled
// historical event (#1893): whether it is hidden for the tree.
const historicalEventHiddenField = "hidden"

// historicalEventHiddenChanges reports a bundled historical event hidden or
// shown; before its first hide, it was shown.
func historicalEventHiddenChanges(hidden bool, prior *streamState, withOld bool) map[string]FieldChange {
	was, ok := prior.fields[historicalEventHiddenField].(bool)
	if !ok {
		was = false
	}
	return map[string]FieldChange{historicalEventHiddenField: {OldValue: oldValue(was, withOld), NewValue: hidden}}
}

// placeAliasField is the change of a place alias event (ADR-009 §3): the
// recorded spelling of the place the absorbed place resolves to.
const placeAliasField = "alias_of"

// placeDistinctField is the change of a PlaceSuggestionDismissed (#1741):
// the recorded spelling of the place an editor said this one is not.
const placeDistinctField = "not_same_as"

// placeSuggestionDismissedChanges reports the place a dismissal names.
func placeSuggestionDismissedChanges(fields map[string]any, _ *streamState, _ bool) map[string]FieldChange {
	return map[string]FieldChange{placeDistinctField: {NewValue: fields["other_text"]}}
}

// placeAliasedChanges reports the place an alias joins a place to.
func placeAliasedChanges(fields map[string]any, prior *streamState, withOld bool) map[string]FieldChange {
	return map[string]FieldChange{placeAliasField: {OldValue: oldValue(prior.fields[placeAliasField], withOld), NewValue: fields["target_text"]}}
}

// placeUnaliasedChanges reports the place an unalias separates a place from,
// when the fold that names it is complete.
func placeUnaliasedChanges(_ map[string]any, prior *streamState, withOld bool) map[string]FieldChange {
	return map[string]FieldChange{placeAliasField: {OldValue: oldValue(prior.fields[placeAliasField], withOld)}}
}

// brickWallSetChanges reports the note of a brick wall set (#802).
func brickWallSetChanges(fields map[string]any, _ *streamState, _ bool) map[string]FieldChange {
	return map[string]FieldChange{"brick_wall_note": {NewValue: fields["note"]}}
}

// brickWallResolvedChanges reports when a brick wall was broken through (#802).
func brickWallResolvedChanges(fields map[string]any, _ *streamState, _ bool) map[string]FieldChange {
	return map[string]FieldChange{"brick_wall_resolved_at": {NewValue: fields["resolved_at"]}}
}

func nameAddedChanges(fields map[string]any, _ *streamState, _ bool) map[string]FieldChange {
	changes := map[string]FieldChange{"name": {NewValue: formatPersonNameFields(fields)}}
	if nameType, ok := fields["name_type"].(string); ok && nameType != "" {
		changes["name_type"] = FieldChange{NewValue: nameType}
	}
	if phrase, ok := fields["name_type_phrase"].(string); ok && phrase != "" {
		changes["name_type_phrase"] = FieldChange{NewValue: phrase}
	}
	return changes
}

func nameUpdatedChanges(fields map[string]any, prior *streamState, withOld bool) map[string]FieldChange {
	nameID, _ := fields["name_id"].(string)
	before := prior.names[nameID]
	newName := formatPersonNameFields(fields)
	if before == nil || !withOld {
		// The variant's earlier state is not in hand: report the name as it
		// now reads, without inventing what it replaced.
		return map[string]FieldChange{"name": {NewValue: newName}}
	}
	changes := map[string]FieldChange{}
	if oldName := formatPersonNameFields(before); oldName != newName {
		changes["name"] = FieldChange{OldValue: emptyToNil(oldName), NewValue: newName}
	}
	for _, key := range []string{"name_type", "name_type_phrase", "is_primary", "notes"} {
		if !reflect.DeepEqual(before[key], fields[key]) {
			changes[key] = FieldChange{OldValue: before[key], NewValue: fields[key]}
		}
	}
	return changes
}

func nameRemovedChanges(fields map[string]any, prior *streamState, withOld bool) map[string]FieldChange {
	nameID, _ := fields["name_id"].(string)
	if before := prior.names[nameID]; before != nil && withOld {
		return map[string]FieldChange{"name": {OldValue: formatPersonNameFields(before)}}
	}
	return nil
}

func personMergedChanges(fields map[string]any, prior *streamState, withOld bool) map[string]FieldChange {
	changes := map[string]FieldChange{}
	if snapshot, ok := fields["merged_person_snapshot"].(map[string]any); ok {
		if name := mergedPersonName(snapshot); name != "" {
			changes["merged_person"] = FieldChange{NewValue: name}
		}
	}
	resolved, _ := fields["resolved_fields"].(map[string]any)
	for key, value := range resolved {
		value = normalizeFieldValue(value)
		if withOld && reflect.DeepEqual(prior.fields[key], value) {
			continue
		}
		changes[key] = FieldChange{OldValue: oldValue(prior.fields[key], withOld), NewValue: value}
	}
	return changes
}

// mediaContentFields are the fields of a media item a MediaContentAttached
// sets; its bytes are dropped by eventFields.
var mediaContentFields = []string{"mime_type", "filename", "file_size"}

// mediaContentAttachedChanges reports the file a reference-only media item
// was given (#1504).
func mediaContentAttachedChanges(fields map[string]any, prior *streamState, withOld bool) map[string]FieldChange {
	changes := map[string]FieldChange{}
	for _, key := range mediaContentFields {
		if value, ok := fields[key]; ok {
			changes[key] = FieldChange{OldValue: oldValue(prior.fields[key], withOld), NewValue: value}
		}
	}
	return changes
}

func conflictResolvedChanges(fields map[string]any, prior *streamState, withOld bool) map[string]FieldChange {
	changes := map[string]FieldChange{}
	for _, key := range []string{"resolution", "status"} {
		if value, ok := fields[key]; ok {
			changes[key] = FieldChange{OldValue: oldValue(prior.fields[key], withOld), NewValue: value}
		}
	}
	return changes
}

func emptyToNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// formatPersonNameFields renders a name variant ("Dr. John 'Jack' van Smith
// Jr.") from NameAdded/NameUpdated fields.
func formatPersonNameFields(fields map[string]any) string {
	if fields == nil {
		return ""
	}
	get := func(key string) string {
		v, _ := fields[key].(string)
		return strings.TrimSpace(v)
	}
	parts := []string{get("name_prefix"), get("given_name")}
	if nick := get("nickname"); nick != "" {
		parts = append(parts, `"`+nick+`"`)
	}
	parts = append(parts, get("surname_prefix"), get("surname"), get("name_suffix"))
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " ")
}

// mergedPersonName is the display name recorded in a PersonMerged snapshot.
func mergedPersonName(snapshot map[string]any) string {
	if full, ok := snapshot["full_name"].(string); ok && strings.TrimSpace(full) != "" {
		return strings.TrimSpace(full)
	}
	given, _ := snapshot["given_name"].(string)
	surname, _ := snapshot["surname"].(string)
	return domain.JoinFullName(given, surname)
}

// excerpt shortens free text to a one-line display name.
func excerpt(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= noteExcerptLength {
		return text
	}
	runes := []rune(text)
	return strings.TrimSpace(string(runes[:noteExcerptLength])) + "…"
}

// factLabel renders a fact type ("person_birth") as "Birth".
func factLabel(factType string) string {
	switch domain.FactType(factType) {
	case domain.FactPersonGeneral:
		return "Person as a Whole"
	case domain.FactFamilyGeneral:
		return "Family as a Whole"
	}
	factType = strings.TrimPrefix(strings.TrimPrefix(factType, "person_"), "family_")
	words := strings.Fields(strings.ReplaceAll(strings.ToLower(factType), "_", " "))
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// joinLabel joins the non-empty parts with sep.
func joinLabel(sep string, parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}

// name returns the display name of the entity a change entry is about: the
// read-model name where the read model holds the entity (person, family,
// source, citation), otherwise a label built from its folded stream, falling
// back to the event payload and finally the id (entityNames.name).
func (d *historyDescription) name(entityType string, entityID uuid.UUID, evt *repository.StoredEvent) string {
	if label := d.stateLabel(entityType, entityID); label != "" {
		return label
	}
	return d.names.name(entityType, entityID, evt)
}

// stateLabel labels an entity from its folded stream, or returns "" when the
// read model names it (or nothing in the stream does).
func (d *historyDescription) stateLabel(entityType string, entityID uuid.UUID) string {
	state := d.states[entityID]
	switch entityType {
	case entityTypePerson:
		if d.names.persons[entityID] == nil {
			return d.unresolvedPerson(state)
		}
	case entityTypeFamily:
		if d.names.families[entityID] == nil {
			return d.familyFromState(state)
		}
	case entityTypeSource:
		if d.names.sources[entityID] == nil {
			return state.str("title")
		}
	case entityTypeCitation:
		if d.names.citations[entityID] == nil && state != nil {
			return joinLabel(" ", d.sourceTitle(state), parenthesize(factLabel(state.str("fact_type"))))
		}
	case entityTypeAssociation:
		return d.associationName(state)
	case entityTypeMediaTag:
		return d.mediaTagName(state)
	case entityTypeDuplicatePair:
		return d.duplicatePairName(state)
	default:
		if state != nil && state.entityType != "" && state.entityType != entityType {
			return ""
		}
		if label, ok := stateLabels[entityType]; ok {
			return label(state)
		}
	}
	return ""
}

// stateLabels build the display name of the entity types the read model does
// not name, from their folded fields.
var stateLabels = map[string]func(*streamState) string{
	entityTypeMedia: func(st *streamState) string {
		if title := st.str("title"); title != "" {
			return title
		}
		return st.str("filename")
	},
	entityTypeNote:            func(st *streamState) string { return excerpt(st.str("text")) },
	entityTypeSubmitter:       func(st *streamState) string { return st.str("name") },
	entityTypeRepository:      func(st *streamState) string { return st.str("name") },
	entityTypeHistoricalEvent: func(st *streamState) string { return st.str("name") },
	// A place is named by its display name, or else the text its events
	// carry beside its key (ADR-009, Consequences).
	entityTypePlace: func(st *streamState) string {
		if name := st.str("name"); name != "" {
			return name
		}
		return st.str("text")
	},
	entityTypeLifeEvent: func(st *streamState) string {
		return joinLabel(", ", factLabel(st.str("fact_type")), st.str("date"), st.str("place"))
	},
	entityTypeAttribute: func(st *streamState) string {
		return joinLabel(", ", joinLabel(": ", factLabel(st.str("fact_type")), st.str("value")), st.str("date"))
	},
	entityTypeLDSOrdinance: func(st *streamState) string {
		return joinLabel(", ", st.str("type"), st.str("date"), st.str("temple"))
	},
	entityTypeEvidenceAnalysis: factAndText("conclusion"),
	entityTypeProofSummary:     factAndText("conclusion"),
	entityTypeEvidenceConflict: factAndText("description"),
	entityTypeResearchLog: func(st *streamState) string {
		return joinLabel(" ", excerpt(st.str("search_description")), parenthesize(st.str("repository")))
	},
}

// factAndText labels a GPS artifact "Fact: <excerpt of field>".
func factAndText(field string) func(*streamState) string {
	return func(st *streamState) string {
		return joinLabel(": ", factLabel(st.str("fact_type")), excerpt(st.str(field)))
	}
}

func parenthesize(s string) string {
	if s == "" {
		return ""
	}
	return "(" + s + ")"
}

// personFromState names a person the read model does not hold from its
// folded stream: its own name fields, else its primary name variant.
func (d *historyDescription) personFromState(state *streamState) string {
	if state == nil || !state.created {
		// A few updated fields ("surname: Lovelace") are not a name.
		return ""
	}
	if name := domain.JoinFullName(state.str("given_name"), state.str("surname")); name != "" {
		return name
	}
	keys := make([]string, 0, len(state.names))
	for key := range state.names {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if primary, _ := state.names[key]["is_primary"].(bool); primary {
			return formatPersonNameFields(state.names[key])
		}
	}
	return ""
}

// personLabel names a person another entry refers to (a partner, an
// associate, a linked child): the read-model name, else the name folded from
// the person's own stream — a person deleted since is still named, unless
// placeholderUnresolved — else the id.
func (d *historyDescription) personLabel(id uuid.UUID) string {
	if person := d.names.persons[id]; person != nil {
		return person.FullName
	}
	if name := d.unresolvedPerson(d.states[id]); name != "" {
		return name
	}
	return id.String()
}

// unresolvedPerson names a person the read model does not hold: the
// placeholder when placeholderUnresolved is set, else from their folded
// stream (personFromState).
func (d *historyDescription) unresolvedPerson(state *streamState) string {
	if d.placeholderUnresolved {
		return repository.PlaceholderGivenName
	}
	return d.personFromState(state)
}

func (d *historyDescription) familyFromState(state *streamState) string {
	if state == nil {
		return ""
	}
	var partners []string
	for _, field := range []string{"partner1_id", "partner2_id"} {
		if id, ok := state.id(field); ok {
			partners = append(partners, d.personLabel(id))
		}
	}
	return strings.Join(partners, " & ")
}

func (d *historyDescription) sourceTitle(state *streamState) string {
	id, ok := state.id("source_id")
	if !ok {
		return ""
	}
	if title := d.names.sourceName(id, nil); title != id.String() {
		return title
	}
	if src := d.states[id]; src != nil {
		return src.str("title")
	}
	return ""
}

func (d *historyDescription) associationName(state *streamState) string {
	if state == nil {
		return ""
	}
	var people []string
	for _, field := range []string{"person_id", "associate_id"} {
		if id, ok := state.id(field); ok {
			people = append(people, d.personLabel(id))
		}
	}
	if _, ok := state.id("associate_id"); !ok {
		// An associate with no record is named by the phrase (#2121).
		if phrase := state.str("phrase"); phrase != "" {
			people = append(people, phrase)
		}
	}
	return joinLabel(": ", state.str("role"), strings.Join(people, " and "))
}

// mediaTagName names a photo tag by the person in its box, or as an unknown
// face (ADR-015).
func (d *historyDescription) mediaTagName(state *streamState) string {
	if state == nil {
		return ""
	}
	if id, ok := state.id("person_id"); ok {
		return "Photo tag: " + d.personLabel(id)
	}
	return "Photo tag: unknown face"
}

// duplicatePairName names a dismissed duplicate pair by its two people.
func (d *historyDescription) duplicatePairName(state *streamState) string {
	if state == nil {
		return ""
	}
	var people []string
	for _, field := range []string{"person1_id", "person2_id"} {
		if id, ok := state.id(field); ok {
			people = append(people, d.personLabel(id))
		}
	}
	return strings.Join(people, " and ")
}

// parent returns the entity whose page presents a sub-record — a life
// event's person or family, a citation's source, a media item's owner — so a
// change entry can link to it. ok is false for entities that have a page of
// their own or none at all.
func (d *historyDescription) parent(entityType string, entityID uuid.UUID) (parentType string, parentID uuid.UUID, ok bool) {
	state := d.states[entityID]
	if state == nil {
		return "", uuid.Nil, false
	}
	switch entityType {
	case entityTypeLifeEvent, entityTypeLDSOrdinance:
		if id, ok := state.id("person_id"); ok {
			return entityTypePerson, id, true
		}
		if id, ok := state.id("family_id"); ok {
			return entityTypeFamily, id, true
		}
	case entityTypeAttribute, entityTypeAssociation:
		if id, ok := state.id("person_id"); ok {
			return entityTypePerson, id, true
		}
		if id, ok := state.id("family_id"); ok {
			return entityTypeFamily, id, true // a family's association (#1981)
		}
	case entityTypeCitation:
		if id, ok := state.id("source_id"); ok {
			return entityTypeSource, id, true
		}
	case entityTypeMediaTag:
		// The tagged person's page shows the photos they are in; an
		// unknown face has no page to link to.
		if id, ok := state.id("person_id"); ok {
			return entityTypePerson, id, true
		}
	case entityTypeMedia:
		owner := strings.ToLower(state.str("entity_type"))
		if id, ok := state.id("entity_id"); ok {
			switch owner {
			case entityTypePerson, entityTypeFamily, entityTypeSource:
				return owner, id, true
			}
		}
	}
	return "", uuid.Nil, false
}
