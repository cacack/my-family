package query

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// What each side of a merge conflict says, in words (#828).
//
// A conflict names the fields the two sides disagree on; a reviewer choosing a
// side needs the values themselves. For every contested field this file
// reports three: the value at the fork (the branch's base position), the value
// the branch now asserts and the value the mainline now asserts, with ids of
// referenced people, families, sources and citations resolved to names.
//
// The work is set-based, whatever the number of conflicts:
//
//   - ONE event-store read of main for every conflicted stream (the base
//     state is main's events up to the base position). The two sides' own
//     events are already in hand — they are the diff the verdict was computed
//     from — so each side is the base plus its own events, folded in memory.
//   - ONE batched read-model lookup per entity type for the referenced names
//     (resolveEntityNamesOn).
//   - ONE more set-based event-store read, only when a value refers to an
//     entity the read model does not name — a type it has no name for (an
//     evidence analysis, a note, a media object) or an entity deleted since —
//     which is then named from its folded stream (foldStreams).

// MergeConflictField is one contested field of a conflict, valued on each side.
// A nil value means the field is not set on that side (or, for delete_edit, the
// side deleted the entity; see MergeConflict.DeletedBy). A nil BaseValue with
// BaseUnknown set means the fork state could not be read, not that the field
// was unset.
type MergeConflictField struct {
	// Field is the raw field key the conflict reports, e.g. "birth_place" or
	// "children[<person-id>]".
	Field string `json:"field"`
	// Label is the field's readable name, e.g. "Birth place" or "Child: Ada
	// Lovelace".
	Label       string  `json:"label"`
	BaseValue   *string `json:"base_value"`
	BranchValue *string `json:"branch_value"`
	MainValue   *string `json:"main_value"`
	// BaseUnknown reports that the fork state could not be read in full (the
	// read hit maxHistoryStateEvents), so BaseValue is unknown rather than unset.
	BaseUnknown bool `json:"base_unknown,omitempty"`
}

// Display values of a child-of-family relationship.
const (
	childLinkedText   = "Linked as a child"
	childUnlinkedText = "Not linked"
)

// conflictState is one side's view of a conflicted stream: the folded fields
// and names (streamState), plus the child links streamState does not track.
type conflictState struct {
	st       *streamState
	children map[uuid.UUID]string
}

func newConflictState() *conflictState {
	return &conflictState{st: newStreamState(), children: map[uuid.UUID]string{}}
}

// clone copies the state so a side can fold its own events on top of the base
// without disturbing it. Inner maps are replaced, never mutated, by apply, so
// a shallow copy of each map is enough.
func (c *conflictState) clone() *conflictState {
	out := newConflictState()
	for k, v := range c.st.fields {
		out.st.fields[k] = v
	}
	for k, v := range c.st.names {
		out.st.names[k] = v
	}
	out.st.created = c.st.created
	for k, v := range c.children {
		out.children[k] = v
	}
	return out
}

func (c *conflictState) apply(evt *repository.StoredEvent) {
	switch evt.EventType {
	case "ChildLinkedToFamily", "ChildUnlinkedFromFamily":
		var link struct {
			PersonID uuid.UUID `json:"person_id"`
		}
		if err := json.Unmarshal(evt.Data, &link); err == nil && link.PersonID != uuid.Nil {
			direction := relationLinked
			if evt.EventType == "ChildUnlinkedFromFamily" {
				direction = relationUnlinked
			}
			c.children[link.PersonID] = direction
		}
		return
	case "FamilyRestored":
		// It carries the links the family has now.
		for id := range c.children {
			c.children[id] = relationUnlinked
		}
		for id := range restoredChildren(evt) {
			c.children[id] = relationLinked
		}
	}
	c.st.apply(evt)
}

// valuedConflict is one conflict's three states and the fields to value.
type valuedConflict struct {
	base, branch, main *conflictState
	fields             []string
}

// hasFieldValues reports whether a conflict kind is valued field by field.
func hasFieldValues(kind MergeConflictKind) bool {
	return kind == ConflictEditEdit || kind == ConflictDeleteEdit
}

// describeConflictValues fills MergeConflict.FieldValues for every edit_edit
// and delete_edit conflict. See the comment at the top of this file.
// A record a value lists that redact hides from the principal is left out of
// it: the value is text, so it cannot be redacted afterwards (ADR-008 §5b).
func (s *BranchService) describeConflictValues(ctx context.Context, diff *branchDiffSources, conflicts []MergeConflict, redact redaction) error {
	var streamIDs []uuid.UUID
	for i := range conflicts {
		if hasFieldValues(conflicts[i].Kind) {
			streamIDs = append(streamIDs, conflicts[i].StreamID)
		}
	}
	if len(streamIDs) == 0 {
		return nil
	}

	mainStreams, reliableUpTo, err := s.historyService.readStreams(ctx, domain.MainBranchID, streamIDs, nil)
	if err != nil {
		return err
	}
	// A capped read may be missing events at or before the fork, in which case
	// the base is unknown and is reported as absent rather than guessed.
	baseKnown := reliableUpTo >= diff.branch.BasePosition

	valued, refs := foldConflictSides(diff, conflicts, mainStreams, baseKnown)

	branchID := domain.BranchID(diff.branch.ID)
	desc := &historyDescription{states: map[uuid.UUID]*streamState{}, placeholderUnresolved: redact.placeholdersUnresolved()}
	if desc.names, err = s.historyService.resolveEntityNamesOn(ctx, branchID, refs.named); err != nil {
		return fmt.Errorf("resolve referenced names: %w", err)
	}
	// Entities the read model does not name — types it has no name for
	// (evidence analyses, notes, media) and entities deleted since — are named
	// from their folded streams: one set-based read for all of them.
	if err := s.historyService.foldStreams(ctx, branchID, desc, refs.unnamedIDs(desc.names)); err != nil {
		return err
	}
	if desc.hidden, err = redact.hiddenReferences(ctx, refs.types); err != nil {
		return fmt.Errorf("check referenced records: %w", err)
	}

	for i := range conflicts {
		if v := valued[conflicts[i].StreamID]; v != nil {
			desc.fillConflictValues(&conflicts[i], v)
		}
	}
	return nil
}

// foldConflictSides builds, in memory, the fork state and each side's state for
// every valued conflict, and registers every entity their values refer to.
func foldConflictSides(
	diff *branchDiffSources,
	conflicts []MergeConflict,
	mainStreams map[uuid.UUID][]repository.StoredEvent,
	baseKnown bool,
) (map[uuid.UUID]*valuedConflict, *conflictRefs) {
	branchByStream := groupEventsByStreamID(diff.branchEvents)
	mainByStream := groupEventsByStreamID(diff.mainEvents)
	branchSides := summarizeStreams(diff.branchEvents)
	mainSides := summarizeStreams(diff.mainEvents)

	valued := make(map[uuid.UUID]*valuedConflict, len(conflicts))
	refs := newConflictRefs()
	for i := range conflicts {
		c := &conflicts[i]
		if !hasFieldValues(c.Kind) {
			continue
		}
		base := newConflictState()
		for j := range mainStreams[c.StreamID] {
			if evt := &mainStreams[c.StreamID][j]; evt.Position <= diff.branch.BasePosition {
				base.apply(evt)
			}
		}
		v := &valuedConflict{
			base:   base,
			branch: foldOnto(base, branchByStream[c.StreamID]),
			main:   foldOnto(base, mainByStream[c.StreamID]),
			fields: c.Fields,
		}
		if !baseKnown {
			v.base = nil
		}
		if c.Kind == ConflictDeleteEdit {
			// The editing side's changes are what the delete would discard.
			editor := branchSides[c.StreamID]
			if c.DeletedBy == resolveBranchValue {
				editor = mainSides[c.StreamID]
			}
			v.fields = editedFields(editor)
		}
		for _, state := range []*conflictState{v.base, v.branch, v.main} {
			registerConflictRefs(refs, state, v.fields)
		}
		valued[c.StreamID] = v
	}
	return valued, refs
}

// fillConflictValues sets one conflict's FieldValues, and rewrites an
// edit_edit's detail in the readable labels.
func (d *historyDescription) fillConflictValues(c *MergeConflict, v *valuedConflict) {
	c.FieldValues = make([]MergeConflictField, 0, len(v.fields))
	labels := make([]string, 0, len(v.fields))
	for _, field := range v.fields {
		entry := MergeConflictField{
			Field:       field,
			Label:       d.conflictFieldLabel(field),
			BaseValue:   d.conflictValue(v.base, field),
			BranchValue: d.conflictValue(v.branch, field),
			MainValue:   d.conflictValue(v.main, field),
			BaseUnknown: v.base == nil,
		}
		switch c.DeletedBy {
		case resolveBranchValue:
			entry.BranchValue = nil
		case resolveMainValue:
			entry.MainValue = nil
		}
		c.FieldValues = append(c.FieldValues, entry)
		labels = append(labels, entry.Label)
	}
	if c.Kind == ConflictEditEdit && len(labels) > 0 {
		c.Detail = "The branch and main disagree on " + strings.Join(labels, "; ")
	}
}

// foldOnto returns base with events folded on top, leaving base untouched.
func foldOnto(base *conflictState, events []repository.StoredEvent) *conflictState {
	state := base.clone()
	for i := range events {
		state.apply(&events[i])
	}
	return state
}

// groupEventsByStreamID groups events by stream, keeping their order.
func groupEventsByStreamID(events []repository.StoredEvent) map[uuid.UUID][]repository.StoredEvent {
	grouped := make(map[uuid.UUID][]repository.StoredEvent)
	for _, evt := range events {
		grouped[evt.StreamID] = append(grouped[evt.StreamID], evt)
	}
	return grouped
}

// editedFields is the sorted set of fields a side changed; nil side, none.
func editedFields(side *streamSide) []string {
	if side == nil {
		return nil
	}
	fields := make([]string, 0, len(side.fields))
	for field := range side.fields {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	return fields
}

// Structural field keys: "children[<person-id>]" and "names[<name-id>]".
const (
	childFieldPrefix = "children["
	nameFieldPrefix  = "names["
)

// bracketID parses the id out of a structural field key with the given prefix.
func bracketID(field, prefix string) (uuid.UUID, bool) {
	if !strings.HasPrefix(field, prefix) || !strings.HasSuffix(field, "]") {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(field[len(prefix) : len(field)-1])
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}

// referenceField describes a field whose value is another entity's id, or a
// list of ids, so the value can be shown as names.
type referenceField struct {
	// types are the entity types the id may name. More than one means the
	// field is polymorphic (a subject or fact owner is a person or a family);
	// typeField, when set, is the sibling field that says which.
	types     []string
	typeField string
	// list reports that the value is an array of ids.
	list bool
	// label overrides the humanized field name ("Citations", not "Citation
	// ids").
	label string
}

var (
	personOrFamily = []string{entityTypePerson, entityTypeFamily}

	// referenceFields covers every id-valued key a branch-aware Updated
	// event's change map carries.
	referenceFields = map[string]referenceField{
		"partner1_id":   {types: []string{entityTypePerson}},
		"partner2_id":   {types: []string{entityTypePerson}},
		"person_id":     {types: []string{entityTypePerson}},
		"associate_id":  {types: []string{entityTypePerson}},
		"family_id":     {types: []string{entityTypeFamily}},
		"source_id":     {types: []string{entityTypeSource}},
		"citation_id":   {types: []string{entityTypeCitation}},
		"media_id":      {types: []string{entityTypeMedia}},
		"subject_id":    {types: personOrFamily, typeField: "subject_type"},
		"fact_owner_id": {types: personOrFamily},
		// A fact_id equal to the owner's ID names the birth, death or marriage
		// held on the owner's record (#1319), so it is named as the owner.
		"fact_id":      {types: []string{entityTypeLifeEvent, entityTypeAttribute, entityTypePerson, entityTypeFamily}},
		"citation_ids": {types: []string{entityTypeCitation}, list: true, label: "Citations"},
		"analysis_ids": {types: []string{entityTypeEvidenceAnalysis}, list: true, label: "Evidence analyses"},
		"note_ids":     {types: []string{entityTypeNote}, list: true, label: "Linked notes"},
	}
)

// hasReadModelName reports whether the read model names an entity type; the
// others are named from their folded streams (stateLabels).
func hasReadModelName(entityType string) bool {
	switch entityType {
	case entityTypePerson, entityTypeFamily, entityTypeSource, entityTypeCitation:
		return true
	}
	return false
}

// referenceIDs parses the ids a reference field's value holds: one id, or an
// array of them. Anything unparseable is skipped.
func referenceIDs(value any) []uuid.UUID {
	parse := func(v any) (uuid.UUID, bool) {
		text, ok := v.(string)
		if !ok {
			return uuid.Nil, false
		}
		id, err := uuid.Parse(text)
		if err != nil || id == uuid.Nil {
			return uuid.Nil, false
		}
		return id, true
	}
	if list, ok := value.([]any); ok {
		ids := make([]uuid.UUID, 0, len(list))
		for _, v := range list {
			if id, ok := parse(v); ok {
				ids = append(ids, id)
			}
		}
		return ids
	}
	if id, ok := parse(value); ok {
		return []uuid.UUID{id}
	}
	return nil
}

// conflictRefs is everything a batch of conflict values refers to: entities
// the read model names (one batched lookup per type) and entities named from
// their own streams (one set-based event-store read).
type conflictRefs struct {
	named   entityRefs
	streams map[uuid.UUID]struct{}
	// types are the entity types each id may name.
	types map[uuid.UUID][]string
}

func newConflictRefs() *conflictRefs {
	return &conflictRefs{named: newEntityRefs(), streams: map[uuid.UUID]struct{}{}, types: map[uuid.UUID][]string{}}
}

func (r *conflictRefs) add(entityType string, id uuid.UUID) {
	if !slices.Contains(r.types[id], entityType) {
		r.types[id] = append(r.types[id], entityType)
	}
	if hasReadModelName(entityType) {
		r.named.add(entityType, id)
		return
	}
	r.streams[id] = struct{}{}
}

// unnamedIDs returns the ids the read model did not name: every stream-named
// id, plus every read-model-named id the lookup did not find (an entity
// deleted since). A polymorphic id is registered under several types; it is
// unnamed only when no type found it. Sorted, so the read is deterministic.
func (r *conflictRefs) unnamedIDs(names *entityNames) []uuid.UUID {
	found := func(id uuid.UUID) bool {
		return names.persons[id] != nil || names.families[id] != nil ||
			names.sources[id] != nil || names.citations[id] != nil
	}
	set := make(map[uuid.UUID]struct{}, len(r.streams))
	for id := range r.streams {
		set[id] = struct{}{}
	}
	for _, ids := range r.named {
		for id := range ids {
			if !found(id) {
				set[id] = struct{}{}
			}
		}
	}
	out := make([]uuid.UUID, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// registerConflictRefs registers every entity a state's contested values (and
// their labels) refer to, so the lookups that name them stay batched.
func registerConflictRefs(refs *conflictRefs, state *conflictState, fields []string) {
	for _, field := range fields {
		if id, ok := bracketID(field, childFieldPrefix); ok {
			refs.add(entityTypePerson, id)
			continue
		}
		if state == nil {
			continue
		}
		ref, ok := referenceFields[field]
		if !ok {
			continue
		}
		types := ref.types
		if hint := state.st.str(ref.typeField); ref.typeField != "" && containsString(types, hint) {
			types = []string{hint}
		}
		for _, id := range referenceIDs(state.st.fields[field]) {
			for _, entityType := range types {
				refs.add(entityType, id)
			}
		}
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// conflictFieldLabel renders a field key readably: "Birth place",
// "Partner 1", "Child: Ada Lovelace", "Name".
func (d *historyDescription) conflictFieldLabel(field string) string {
	if id, ok := bracketID(field, childFieldPrefix); ok {
		return "Child: " + d.personLabel(id)
	}
	if _, ok := bracketID(field, nameFieldPrefix); ok {
		return "Name"
	}
	if _, ok := placeChangeOf(field); ok {
		return humanizeField(placesField)
	}
	if ref, ok := referenceFields[field]; ok && ref.label != "" {
		return ref.label
	}
	if label, ok := coordinateFieldLabels[field]; ok {
		return label
	}
	return humanizeField(field)
}

// coordinateFieldLabels spell out the place coordinate change keys (#1604)
// and their origins (#1563),
// which humanizeField would leave as "Birth place lat".
var coordinateFieldLabels = map[string]string{
	"birth_place_lat":       "Birth place latitude",
	"birth_place_long":      "Birth place longitude",
	"death_place_lat":       "Death place latitude",
	"death_place_long":      "Death place longitude",
	"marriage_place_lat":    "Marriage place latitude",
	"marriage_place_long":   "Marriage place longitude",
	"birth_place_origin":    "Birth place coordinate origin",
	"death_place_origin":    "Death place coordinate origin",
	"marriage_place_origin": "Marriage place coordinate origin",
}

// humanizeField turns a snake_case field key into a sentence-case label,
// dropping an "_id" suffix and separating a trailing number: "partner1_id"
// becomes "Partner 1", "birth_place" becomes "Birth place".
func humanizeField(field string) string {
	var b strings.Builder
	prevLetter := false
	for _, r := range strings.TrimSuffix(field, "_id") {
		switch {
		case r == '_':
			b.WriteRune(' ')
			prevLetter = false
			continue
		case unicode.IsDigit(r) && prevLetter:
			b.WriteRune(' ')
		}
		b.WriteRune(r)
		prevLetter = unicode.IsLetter(r)
	}
	label := strings.TrimSpace(b.String())
	if label == "" {
		return field
	}
	runes := []rune(label)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

// conflictValue renders the value state holds for field, or nil when it holds
// none. A nil state (an unknown base) has no value.
func (d *historyDescription) conflictValue(state *conflictState, field string) *string {
	if state == nil {
		return nil
	}
	if id, ok := bracketID(field, childFieldPrefix); ok {
		if state.children[id] == relationLinked {
			return strPtr(childLinkedText)
		}
		return strPtr(childUnlinkedText)
	}
	if id, ok := bracketID(field, nameFieldPrefix); ok {
		name := formatPersonNameFields(state.st.names[id.String()])
		if name == "" {
			return nil
		}
		return &name
	}
	value, ok := state.st.fields[field]
	if !ok {
		return nil
	}
	if change, ok := placeChangeOf(field); ok {
		return strPtr(change.NewValue.(string))
	}
	if ref, isRef := referenceFields[field]; isRef {
		if label, ok := d.referenceValue(ref, state, value); ok {
			return label
		}
	}
	// A coordinate origin (#1563) reads as words, not its JSON.
	if strings.HasSuffix(field, "_place_origin") {
		if origin, ok := domain.CoordinateOriginFromChange(value); ok && origin != nil {
			return strPtr(origin.String())
		}
	}
	return formatConflictScalar(value)
}

// referenceValue renders a reference field's value as names: one name, or a
// list joined with "; ". ok is false when the value holds no id at all, so the
// caller falls back to the plain rendering; an empty list, or one of hidden
// records only, is no value.
func (d *historyDescription) referenceValue(ref referenceField, state *conflictState, value any) (*string, bool) {
	ids := referenceIDs(value)
	if ref.list {
		if _, isList := value.([]any); !isList {
			return nil, false
		}
		if len(ids) == 0 {
			return nil, true
		}
	} else if len(ids) == 0 {
		return nil, false
	}
	hint := ""
	if ref.typeField != "" {
		hint = state.st.str(ref.typeField)
	}
	labels := make([]string, 0, len(ids))
	for _, id := range ids {
		if !d.hidden[id] {
			labels = append(labels, d.referenceLabel(ref.types, hint, id))
		}
	}
	if len(labels) == 0 {
		return nil, true
	}
	return strPtr(strings.Join(labels, "; ")), true
}

// referenceLabel names a referenced entity of one of types, falling back to
// its id. hint, when it is one of types, says which type the id names; a
// polymorphic id without one is named by the first type that knows it.
func (d *historyDescription) referenceLabel(types []string, hint string, id uuid.UUID) string {
	if containsString(types, hint) {
		types = []string{hint}
	}
	fallback := id.String()
	for _, entityType := range types {
		if label := d.name(entityType, id, nil); label != "" && label != fallback {
			return label
		}
	}
	return fallback
}

// formatConflictScalar renders a folded field value as text: strings as they
// are, but several notes a blank line apart (domain.NotesText, #2284; no other
// text holds a domain.NoteSeparator), booleans as Yes/No, numbers without exponent noise, anything else as
// compact JSON. An empty string is no value.
func formatConflictScalar(value any) *string {
	switch v := value.(type) {
	case nil:
		return nil
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return strPtr(domain.NotesText(v))
	case bool:
		if v {
			return strPtr("Yes")
		}
		return strPtr("No")
	case float64:
		return strPtr(strconv.FormatFloat(v, 'f', -1, 64))
	default:
		encoded, err := json.Marshal(v)
		if err != nil {
			return strPtr(fmt.Sprint(v))
		}
		return strPtr(string(encoded))
	}
}

func strPtr(s string) *string { return &s }
