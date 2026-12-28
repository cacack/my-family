package command

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// revertAction is what a revert writes for one record.
type revertAction int

const (
	actNothing revertAction = iota
	actDelete
	actRestore
	actUpdate
)

// revertItem is one record the merge changed, judged against main as it is
// now (ADR-019 §4).
type revertItem struct {
	*mergedRecord

	// now is the record on main, nil when it is gone.
	now    recordState
	action revertAction
	// undo are the fields to put back to what they were, for an update.
	undo []string

	conflict *RevertConflict
	// contested are the fields of a changed conflict.
	contested []string
	// attached are the records on main that go with this one.
	attached []recordKey
	// addedTo is RevertRecord.AddedTo, set by judgeAddedTo from refs, what the
	// merge made the record refer to as belonging to it.
	addedTo []uuid.UUID
	refs    []recordRef
	// rivals are the owner's other profile photos, which this one would replace.
	rivals []uuid.UUID
	// state is RevertConflict.State, set by decide.
	state string
	// decided is set by a decision that still holds, and keep by one to leave
	// the record as it is.
	decided, keep bool

	outcome RevertOutcome
	reason  string
}

// revertPlan is what a revert would do. It is built once, from the end of a
// replay of main, and its writes are projected onto that replay as they are
// planned, so the outcome checked is the outcome the revert leaves.
type revertPlan struct {
	h     *Handler
	main  *mainReplay
	items []*revertItem
	byKey map[recordKey]*revertItem
	// names are the ids of every name main has had.
	names map[uuid.UUID]bool
	// updated are the persons a PersonUpdated of the merge changed.
	updated map[uuid.UUID]bool
	// primaries are the names that have been each person's primary one.
	primaries map[uuid.UUID][]primaryName
	// survivors maps each person merged away on main to who they are now.
	survivors map[string]string
	reason    string

	// removed maps every record the revert removes from main to the item whose
	// undoing removes it.
	removed map[recordKey]*revertItem

	projector *repository.Projector
	writes    []streamWrite
	writeOf   map[uuid.UUID]int

	blockers []RevertBlocker
}

func (h *Handler) newRevertPlan(ctx context.Context, main *mainReplay, t *mergeTracker) (*revertPlan, error) {
	p := &revertPlan{
		h: h, main: main, byKey: map[recordKey]*revertItem{}, names: t.names, updated: t.updated, primaries: t.primaries,
		survivors: map[string]string{}, reason: "Merge reverted",
		removed: map[recordKey]*revertItem{}, projector: repository.NewProjector(main.ReadModelStore, nil),
		writeOf: map[uuid.UUID]int{},
	}
	for merged := range main.merges {
		survivor := merged
		for hops := 0; hops <= len(main.merges); hops++ {
			next, ok := main.merges[survivor]
			if !ok {
				break
			}
			survivor = next
		}
		p.survivors[merged.String()] = survivor.String()
	}
	for _, key := range t.order {
		item, err := p.judge(ctx, t.records[key])
		if err != nil {
			return nil, err
		}
		if item != nil {
			p.items = append(p.items, item)
			p.byKey[key] = item
		}
	}
	slices.SortStableFunc(p.items, func(a, b *revertItem) int {
		return cmp.Compare(slices.Index(revertOrder, a.kind), slices.Index(revertOrder, b.kind))
	})
	for _, item := range p.items {
		if err := p.judgeAttached(ctx, item); err != nil {
			return nil, err
		}
		if err := p.judgeProfilePhoto(ctx, item); err != nil {
			return nil, err
		}
		p.judgeAddedTo(item)
	}
	return p, nil
}

// judge compares what the merge did to a record with the record as it is now.
// It returns nil when the merge had no net effect on it.
func (p *revertPlan) judge(ctx context.Context, rec *mergedRecord) (*revertItem, error) {
	if !rec.existedBefore && !rec.existsAfter {
		return nil, nil
	}
	now, err := readState(ctx, p.main, rec.recordKey)
	if err != nil {
		return nil, err
	}
	refs, err := p.refsAdded(rec)
	if err != nil {
		return nil, err
	}
	rec.before, rec.after, rec.atDelete = p.followed(rec.kind, rec.before), p.followed(rec.kind, rec.after), p.followed(rec.kind, rec.atDelete)
	rec.cascaded = p.followedFields(rec.kind, rec.cascaded)
	item := &revertItem{mergedRecord: rec, now: now, refs: refs}

	switch {
	case !rec.existsAfter:
		p.judgeDeleted(item)
	case now == nil && rec.kind == kindPerson && p.survivors[rec.id.String()] != "" && (!rec.existedBefore || p.hasNetChange(rec)):
		item.conflict = &RevertConflict{Reason: RevertConflictMergedAway, SupportedResolutions: []RevertResolution{RevertKeep}}
		item.outcome, item.reason = RevertKept, "It has since been merged into another person."
	case now == nil:
		item.outcome, item.reason = RevertAlreadyUndone, "It has been deleted since."
		if rec.existedBefore && !p.hasNetChange(rec) {
			return nil, nil
		}
	case !rec.existedBefore:
		item.action, item.outcome = actDelete, RevertDeleted
		changed := changedFields(rec.after, now)
		delete(changed, "group_id") // a copy linked elsewhere keeps the file (deleteRecords)
		item.contested = slices.Sorted(maps.Keys(changed))
	default:
		if !p.hasNetChange(rec) {
			return nil, nil
		}
		p.judgeUpdated(item)
	}
	if len(item.contested) > 0 {
		item.conflict = &RevertConflict{Reason: RevertConflictChanged, SupportedResolutions: revertOrKeep()}
	}
	return item, nil
}

func revertOrKeep() []RevertResolution { return []RevertResolution{RevertRevert, RevertKeep} }

// judgeDeleted decides about a record the merge deleted.
func (p *revertPlan) judgeDeleted(item *revertItem) {
	end, ok := p.main.streams[item.id]
	deletedLast := strings.HasSuffix(end.eventType, "Deleted")
	switch {
	case item.now != nil:
		item.outcome, item.reason = RevertAlreadyUndone, "It has been restored since."
	case !ok:
		// A row no stream of main made cannot be put back on one.
		item.outcome, item.reason = RevertStayingGone, "It has no history of its own."
	case deletedLast && end.version > item.lastVersion:
		item.outcome, item.reason = RevertStayingGone, "It was deleted again afterwards."
	default:
		item.action, item.outcome = actRestore, RevertRestored
	}
}

// revertible reports whether a revert sets field back: the kind's change keys,
// the person's names and the family's child links. The rest a merge cannot
// change, but for a media item's group, which is left (#1868).
func revertible(kind recordKind, field string) bool {
	return slices.Contains(recordSpecs[kind].fields, field) ||
		strings.HasPrefix(field, nameField) || strings.HasPrefix(field, childField)
}

func (p *revertPlan) hasNetChange(rec *mergedRecord) bool {
	for field := range changedFields(rec.before, rec.after) {
		if revertible(rec.kind, field) {
			return true
		}
	}
	return false
}

// judgeUpdated decides about each field of a record the merge edited.
func (p *revertPlan) judgeUpdated(item *revertItem) {
	for _, field := range slices.Sorted(maps.Keys(changedFields(item.before, item.after))) {
		if !revertible(item.kind, field) || !valuesDiffer(item.before, item.now, field) {
			continue
		}
		if valuesDiffer(item.after, item.now, field) {
			if item.cascaded[field] {
				continue // it lost the value with another record, and has a new one
			}
			item.contested = append(item.contested, field)
		}
		item.undo = append(item.undo, field)
	}
	if len(item.undo) == 0 {
		item.outcome, item.reason = RevertAlreadyUndone, "It already holds its earlier values."
		return
	}
	item.action, item.outcome = actUpdate, RevertChanged
}

func valuesDiffer(a, b recordState, field string) bool {
	return changedFields(recordState{field: a[field]}, recordState{field: b[field]})[field]
}

// followed returns state with every person merged away on main since replaced
// by who they were merged into. A dismissed pair keeps its own: its id is
// made from them.
func (p *revertPlan) followed(kind recordKind, state recordState) recordState {
	if state == nil || len(p.survivors) == 0 || kind == kindPerson || kind == kindDuplicatePair {
		return state
	}
	out := make(recordState, len(state))
	for field, value := range state {
		out[p.followedField(field)] = p.followedValue(value)
	}
	return out
}

func (p *revertPlan) followedField(field string) string {
	if id, ok := fieldID(field, childField); ok && p.survivors[id] != "" {
		return childFieldOf(p.survivors[id])
	}
	return field
}

func (p *revertPlan) followedFields(kind recordKind, fields map[string]bool) map[string]bool {
	if kind != kindFamily {
		return fields
	}
	out := make(map[string]bool, len(fields))
	for field, value := range fields {
		out[p.followedField(field)] = value
	}
	return out
}

func (p *revertPlan) followedValue(value any) any {
	switch v := value.(type) {
	case string:
		if survivor := p.survivors[v]; survivor != "" {
			return survivor
		}
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = p.followedValue(v[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for key := range v {
			out[key] = p.followedValue(v[key])
		}
		return out
	}
	return value
}

// judgeAttached makes a conflict of a record the merge created that has had
// records attached since: undoing it takes them with it.
func (p *revertPlan) judgeAttached(ctx context.Context, item *revertItem) error {
	if item.action != actDelete {
		return nil
	}
	keys, err := keysUnder(ctx, p.main, item.recordKey)
	if err != nil {
		return err
	}
	for _, key := range keys {
		// A family that links the person is not theirs to take: a blocker.
		if key.kind == kindFamily || !p.attachedSince(item, key) {
			continue
		}
		item.attached = append(item.attached, key)
	}
	if item.kind == kindPerson {
		for merged, survivor := range p.main.merges {
			if survivor == item.id {
				item.attached = append(item.attached, recordKey{kindPerson, merged})
			}
		}
	}
	if len(item.attached) > 0 && item.conflict == nil {
		item.conflict = &RevertConflict{Reason: RevertConflictAttached, SupportedResolutions: revertOrKeep()}
	}
	return nil
}

// belongingFields are the references that make a record part of another, which
// is not all of them: an analysis uses citations, and a family names persons,
// without being something added to them.
var belongingFields = map[recordKind][]string{
	kindLifeEvent:        {"person_id", "family_id"},
	kindAttribute:        {"person_id"},
	kindCitation:         {"source_id", "fact_owner_id", "fact_id"},
	kindAssociation:      {"person_id", "family_id", "associate_id", "fact_id"},
	kindMedia:            {"entity_id", domain.MediaPlacesChange},
	kindMediaTag:         {"media_id", "person_id"},
	kindEvidenceAnalysis: {"subject_id", "fact_id"},
	kindEvidenceConflict: {"subject_id", "fact_id"},
	kindResearchLog:      {"subject_id"},
	kindProofSummary:     {"subject_id", "fact_id"},
	kindDuplicatePair:    {"person1_id", "person2_id"},
}

// belongingRefs returns the references among belongingFields that event makes.
func belongingRefs(kind recordKind, event domain.Event) []recordRef {
	refs := refsOf(event)
	if pair, ok := event.(domain.DuplicateDismissed); ok {
		// Not in refsOf, whose references must exist: a dismissal outlives
		// its persons.
		refs = []recordRef{
			{field: "person1_id", kinds: personKinds, id: pair.Person1ID},
			{field: "person2_id", kinds: personKinds, id: pair.Person2ID},
		}
	}
	return slices.DeleteFunc(refs, func(ref recordRef) bool {
		return !slices.Contains(belongingFields[kind], ref.field)
	})
}

// refsAdded returns what a record the merge created was made part of, for a
// person merged away since both them and who they are now, but for a dismissed
// pair, which keeps its own. It reads rec before judge has followed those
// merges.
func (p *revertPlan) refsAdded(rec *mergedRecord) ([]recordRef, error) {
	if rec.existedBefore || !rec.existsAfter || belongingFields[rec.kind] == nil {
		return nil, nil
	}
	var refs []recordRef
	for _, state := range []recordState{rec.after, p.followed(rec.kind, rec.after)} {
		event, err := restoreEvent(rec.kind, state)
		if err != nil {
			return nil, fmt.Errorf("reading what %s %s belongs to: %w", rec.kind, rec.id, err)
		}
		refs = append(refs, belongingRefs(rec.kind, event)...)
	}
	return refs, nil
}

// judgeAddedTo finds the records of the plan that the merge added item to.
// Each is decided on its own (ADR-019 §4), so a caller that keeps one of them
// has to be told that item still goes.
func (p *revertPlan) judgeAddedTo(item *revertItem) {
	if item.now == nil {
		return
	}
	for _, ref := range item.refs {
		for _, kind := range ref.kinds {
			if p.byKey[recordKey{kind, ref.id}] != nil && !slices.Contains(item.addedTo, ref.id) {
				item.addedTo = append(item.addedTo, ref.id)
			}
		}
	}
}

// attachedSince reports whether key, which goes with item, is main's own: not
// made by the merge, nor put there by it.
func (p *revertPlan) attachedSince(item *revertItem, key recordKey) bool {
	other := p.byKey[key]
	if other == nil {
		return true
	}
	if other.action == actDelete {
		return false
	}
	for _, field := range other.undo {
		if raw, _ := other.now[field].(string); raw == item.id.String() {
			return false // undoing moves it back
		}
	}
	return true
}

// judgeProfilePhoto makes a conflict of an item that would be its owner's
// profile photo again when they have chosen another one since, or adds that to
// the conflict it already is.
func (p *revertPlan) judgeProfilePhoto(ctx context.Context, item *revertItem) error {
	if !item.marksProfilePhoto() {
		return nil
	}
	others, err := p.otherProfilePhotos(ctx, item)
	if err != nil {
		return err
	}
	for _, id := range others {
		if other := p.byKey[recordKey{kindMedia, id}]; other != nil && (other.action == actDelete || slices.Contains(other.undo, "profile_photo")) {
			continue // the merge chose it
		}
		if item.conflict == nil {
			item.conflict = &RevertConflict{Reason: RevertConflictChanged, SupportedResolutions: revertOrKeep()}
		}
		item.conflict.Detail = "Another photo has been chosen as the profile photo since."
		item.contested = append(item.contested, "profile_photo")
		item.rivals = others
		return nil
	}
	return nil
}

// marksProfilePhoto reports whether undoing the merge makes the item its
// owner's profile photo.
func (item *revertItem) marksProfilePhoto() bool {
	if item.kind != kindMedia {
		return false
	}
	switch item.action {
	case actUpdate:
		mark, _ := item.before["profile_photo"].(bool)
		return mark && slices.Contains(item.undo, "profile_photo")
	case actRestore:
		mark, _ := item.toRestore()["profile_photo"].(bool)
		return mark
	}
	return false
}

// otherProfilePhotos returns the other items main marks as the profile photo
// of the item's owner.
func (p *revertPlan) otherProfilePhotos(ctx context.Context, item *revertItem) ([]uuid.UUID, error) {
	state := item.now
	if state == nil {
		state = item.toRestore()
	}
	raw, _ := state["entity_id"].(string)
	owner, err := uuid.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("owner of media %s: %w", item.id, err)
	}
	ownerType, _ := state["entity_type"].(string)
	media, _, err := p.main.ListMediaForEntity(ctx, ownerType, owner, repository.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("listing media of %s %s: %w", ownerType, owner, err)
	}
	var others []uuid.UUID
	for i := range media {
		if media[i].ProfilePhoto && media[i].ID != item.id {
			others = append(others, media[i].ID)
		}
	}
	return others, nil
}

// decide applies the caller's decisions. It refuses one for a record the merge
// did not change, or that the record's conflict does not support. One made
// against a state (states) the record is no longer in is not applied: the
// record is a conflict with no decision. One sent with any state is a conflict,
// so that a caller asked again keeps seeing the record it decided.
func (p *revertPlan) decide(ctx context.Context, resolutions map[uuid.UUID]RevertResolution, states map[uuid.UUID]string) error {
	byID := make(map[uuid.UUID]*revertItem, len(p.items))
	for _, item := range p.items {
		byID[item.id] = item
		if _, sent := states[item.id]; !sent && item.conflict == nil {
			continue
		}
		var err error
		if item.state, err = p.stateToken(ctx, item); err != nil {
			return err
		}
	}
	for _, id := range slices.SortedFunc(maps.Keys(resolutions), compareIDs) {
		resolution, item := resolutions[id], byID[id]
		state, sent := states[id]
		if item != nil && sent && item.conflict == nil {
			item.askAgain()
		}
		switch {
		case resolution != RevertRevert && resolution != RevertKeep:
			return fmt.Errorf("%w: %q for record %s; use %q or %q", ErrUnknownResolution, resolution, id, RevertRevert, RevertKeep)
		case item == nil:
			return fmt.Errorf("%w: the merge did not change record %s", ErrUnknownResolution, id)
		case sent && state != item.state:
			continue
		case item.conflict != nil && !slices.Contains(item.conflict.SupportedResolutions, resolution):
			return fmt.Errorf("%w: record %s can only be kept", ErrUnsupportedResolution, id)
		case resolution == RevertKeep && item.action != actNothing:
			item.keep, item.action = true, actNothing
			item.outcome, item.reason = RevertKept, ""
		}
		item.decided = true
	}
	return nil
}

// stateToken identifies everything on main a decision about the item is about:
// the record, and the records undoing it would remove or replace. It is read
// from the replay before the plan writes to it.
func (p *revertPlan) stateToken(ctx context.Context, item *revertItem) (string, error) {
	attached := make(map[string]recordState, len(item.attached))
	for _, key := range item.attached {
		state, err := readState(ctx, p.main, key)
		if err != nil {
			return "", err
		}
		attached[string(key.kind)+" "+key.id.String()] = state
	}
	rivals := slices.SortedFunc(slices.Values(item.rivals), compareIDs)
	payload, err := json.Marshal([]any{item.now, p.survivors[item.id.String()], attached, rivals})
	if err != nil {
		return "", fmt.Errorf("encoding the state of %s %s: %w", item.kind, item.id, err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(payload)), nil
}

// askAgain makes a conflict of a record that was one when it was decided, and
// that nothing conflicts with any more.
func (item *revertItem) askAgain() {
	item.conflict = &RevertConflict{
		Reason: RevertConflictChanged, SupportedResolutions: revertOrKeep(),
		Detail: "This, or something linked to it, has changed since you first decided. Undoing it no longer affects anything done after the merge.",
	}
	item.contested = slices.Clone(item.undo)
	if item.action == actNothing {
		item.conflict.SupportedResolutions, item.conflict.Detail = []RevertResolution{RevertKeep}, item.reason
	}
}

func compareIDs(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) }

// undecided reports whether a conflict still needs a decision.
func (p *revertPlan) undecided() bool {
	return slices.ContainsFunc(p.items, func(item *revertItem) bool { return item.conflict != nil && !item.decided })
}

// build plans the writes, in ADR-019 §1's order, and checks what they leave.
func (p *revertPlan) build(ctx context.Context) error {
	if err := p.settleCascade(ctx); err != nil {
		return err
	}
	if err := p.findRemoved(ctx); err != nil {
		return err
	}
	for _, step := range []func(context.Context) error{p.restoreRecords, p.updateRecords, p.deleteRecords, p.check} {
		if err := step(ctx); err != nil {
			return err
		}
	}
	return nil
}

// willBeThere reports whether main has the record once the merge is undone.
func (p *revertPlan) willBeThere(ctx context.Context, kinds []recordKind, id uuid.UUID) (bool, error) {
	for _, kind := range kinds {
		if item := p.byKey[recordKey{kind, id}]; item != nil {
			switch item.action {
			case actRestore:
				return true, nil
			case actDelete:
				return false, nil
			}
		}
		if there, err := isPresent(ctx, p.main, kind, id); err != nil || there {
			return there, err
		}
		if kind == kindName && p.nameWillBeBack(id) {
			return true, nil
		}
	}
	return false, nil
}

// nameWillBeBack reports whether undoing the merge brings the name back.
func (p *revertPlan) nameWillBeBack(id uuid.UUID) bool {
	field := nameFieldOf(id.String())
	return slices.ContainsFunc(p.items, func(item *revertItem) bool {
		return (item.action == actUpdate && slices.Contains(item.undo, field) && item.before[field] != nil) ||
			(item.action == actRestore && item.toRestore()[field] != nil)
	})
}

// settleCascade leaves gone what a delete of the merge took with it when
// something else it depends on is gone since, as that later delete would have
// removed it; and leaves alone the tags and families that would name such a
// record again (ADR-019 §2 "The cascade").
func (p *revertPlan) settleCascade(ctx context.Context) error {
	for _, item := range p.items {
		switch {
		case item.action == actRestore && !item.ownDelete:
			missing, err := p.missingRef(ctx, item)
			if err != nil {
				return err
			}
			if missing != nil {
				item.action, item.outcome = actNothing, RevertStayingGone
				item.reason = fmt.Sprintf("The %s it depends on is not there.", readableKind(missing.kinds[0]))
			}
		case item.action == actUpdate:
			if err := p.settleFields(ctx, item); err != nil {
				return err
			}
		}
		if err := p.settleProfilePhoto(ctx, item); err != nil {
			return err
		}
	}
	return nil
}

// missingRef returns a reference of the record to be restored that main will
// not have. A tag whose person is gone is still an unknown face.
func (p *revertPlan) missingRef(ctx context.Context, item *revertItem) (*recordRef, error) {
	event, err := restoreEvent(item.kind, item.toRestore())
	if err != nil {
		return nil, fmt.Errorf("rebuilding %s %s: %w", item.kind, item.id, err)
	}
	for _, ref := range refsOf(event) {
		if !p.wasOnMain(ref) {
			continue
		}
		there, err := p.willBeThere(ctx, ref.kinds, ref.id)
		if err != nil {
			return nil, err
		}
		switch {
		case there:
		case item.kind == kindMediaTag && ref.field == "person_id":
			item.before["person_id"] = nil
		case ref.field == domain.MediaPlacesChange && !slices.Contains(ref.kinds, kindCitation):
			// A place under a fact that is gone moves onto the owner's record.
		default:
			return &ref, nil
		}
	}
	return nil, nil
}

// wasOnMain reports whether main ever had the record: a command does not check
// that every id it is given exists, so one main never had is left as it was.
func (p *revertPlan) wasOnMain(ref recordRef) bool {
	_, ok := p.main.streams[ref.id]
	return ok || p.names[ref.id]
}

// settleFields drops from an update the fields only a cascade changed when the
// person they would name again will not be there.
func (p *revertPlan) settleFields(ctx context.Context, item *revertItem) error {
	var kept []string
	for _, field := range item.undo {
		if item.cascaded[field] {
			raw, _ := item.before[field].(string)
			if id, ok := fieldID(field, childField); ok {
				raw = id
			}
			if id, err := uuid.Parse(raw); err == nil {
				there, err := p.willBeThere(ctx, personKinds, id)
				if err != nil {
					return err
				}
				if !there {
					continue
				}
			}
		}
		kept = append(kept, field)
	}
	if len(kept) == 0 {
		item.action, item.outcome, item.reason = actNothing, RevertKept, "The person it named is not there."
	}
	item.undo = kept
	return nil
}

// findRemoved collects every record that undoing the merge removes from main.
func (p *revertPlan) findRemoved(ctx context.Context) error {
	for _, item := range p.items {
		switch item.action {
		case actDelete:
			p.removed[item.recordKey] = item
			for field := range item.now {
				p.removeName(item, field)
			}
			keys, err := keysUnder(ctx, p.main, item.recordKey)
			if err != nil {
				return err
			}
			for _, key := range keys {
				if key.kind == kindFamily {
					// The delete would drop the child link without a word.
					if !p.unlinks(key, item.id) {
						p.block(item, RevertBlockerStillReferenced, kindFamily, key.id)
					}
					continue
				}
				if _, ok := p.removed[key]; !ok {
					p.removed[key] = item
				}
			}
		case actUpdate:
			for _, field := range item.undo {
				if item.before[field] == nil {
					p.removeName(item, field)
				}
			}
		}
	}
	return nil
}

// unlinks reports whether undoing the merge takes the child out of the family,
// or the family away.
func (p *revertPlan) unlinks(family recordKey, child uuid.UUID) bool {
	item := p.byKey[family]
	return item != nil && (item.action == actDelete ||
		item.action == actUpdate && slices.Contains(item.undo, childFieldOf(child.String())))
}

func (p *revertPlan) removeName(item *revertItem, field string) {
	if raw, ok := fieldID(field, nameField); ok {
		if id, err := uuid.Parse(raw); err == nil {
			p.removed[recordKey{kindName, id}] = item
		}
	}
}

// add appends events to the stream main has for id and projects them onto the
// replay.
func (p *revertPlan) add(ctx context.Context, id uuid.UUID, events ...domain.Event) error {
	at, ok := p.writeOf[id]
	if !ok {
		end, ok := p.main.streams[id]
		if !ok {
			return fmt.Errorf("main has no stream %s", id)
		}
		at = len(p.writes)
		p.writeOf[id] = at
		p.writes = append(p.writes, streamWrite{streamID: id, streamType: end.streamType, expectedVersion: end.version})
	}
	w := &p.writes[at]
	for _, event := range events {
		event, err := repository.CanonicalizeChanges(event)
		if err != nil {
			return err
		}
		w.events = append(w.events, event)
		if err := p.projector.Project(ctx, event, w.expectedVersion+int64(len(w.events)), domain.MainBranchID); err != nil {
			return fmt.Errorf("planning %s on %s: %w", event.EventType(), id, err)
		}
	}
	return nil
}

func (p *revertPlan) restoreRecords(ctx context.Context) error {
	for _, item := range p.items {
		if item.action != actRestore {
			continue
		}
		event, err := restoreEvent(item.kind, item.toRestore())
		if err != nil {
			return fmt.Errorf("restoring %s %s: %w", item.kind, item.id, err)
		}
		if media, ok := event.(domain.MediaRestored); ok {
			if event, err = p.withGroup(ctx, item, media); err != nil {
				return err
			}
		}
		if err := p.add(ctx, item.id, event); err != nil {
			return err
		}
	}
	return nil
}

// withGroup returns a restored item with its media group's title, description
// and private mark as the revert leaves them, the file when no item left in
// the group stores it.
func (p *revertPlan) withGroup(ctx context.Context, item *revertItem, media domain.MediaRestored) (domain.Event, error) {
	stored := false
	if media.GroupID != nil {
		group, err := p.main.ListMediaInGroup(ctx, domain.MainBranchID, *media.GroupID)
		if err != nil {
			return nil, fmt.Errorf("listing media group: %w", err)
		}
		taken := false
		for i := range group {
			key := recordKey{kindMedia, group[i].ID}
			if p.removed[key] != nil {
				continue
			}
			stored = stored || group[i].HasContent
			if taken {
				continue
			}
			taken = true
			media.Title, media.Description, media.Restriction = group[i].Title, group[i].Description, group[i].Restriction
			if other := p.byKey[key]; other != nil && other.action == actUpdate {
				for field, set := range map[string]func(string){
					"title":       func(s string) { media.Title = s },
					"description": func(s string) { media.Description = s },
					"restriction": func(s string) { media.Restriction = domain.Restriction(s) },
				} {
					if slices.Contains(other.undo, field) {
						earlier, _ := other.before[field].(string)
						set(earlier)
					}
				}
			}
		}
	}
	if !stored && len(item.file) > 0 {
		// withFiles follows Data alone, and replaces the whole file.
		media = media.WithFile(domain.EventFile{Data: item.file, Thumbnail: item.file, Size: media.FileSize})
	}
	if media.ProfilePhoto {
		if err := p.takeProfilePhoto(ctx, item); err != nil {
			return nil, err
		}
	}
	return media, nil
}

// settleProfilePhoto gives up an item's mark as the profile photo when the
// caller keeps the photo that has it.
func (p *revertPlan) settleProfilePhoto(ctx context.Context, item *revertItem) error {
	if !item.marksProfilePhoto() {
		return nil
	}
	others, err := p.otherProfilePhotos(ctx, item)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(others, func(id uuid.UUID) bool {
		other := p.byKey[recordKey{kindMedia, id}]
		return other != nil && other.keep
	}) {
		return nil
	}
	if item.action == actRestore {
		item.before["profile_photo"] = nil
		return nil
	}
	item.undo = slices.DeleteFunc(item.undo, func(f string) bool { return f == "profile_photo" })
	if len(item.undo) == 0 {
		item.action, item.outcome, item.reason = actNothing, RevertKept, "The profile photo is kept as it is."
	}
	return nil
}

// takeProfilePhoto clears the owner's other profile photo mark for item to
// have it.
func (p *revertPlan) takeProfilePhoto(ctx context.Context, item *revertItem) error {
	others, err := p.otherProfilePhotos(ctx, item)
	if err != nil {
		return err
	}
	for _, id := range others {
		if p.removed[recordKey{kindMedia, id}] != nil {
			continue
		}
		if other := p.byKey[recordKey{kindMedia, id}]; other != nil && other.action == actUpdate && slices.Contains(other.undo, "profile_photo") {
			continue
		}
		if err := p.add(ctx, id, domain.NewMediaUpdated(id, map[string]any{"profile_photo": nil})); err != nil {
			return err
		}
	}
	return nil
}

func (p *revertPlan) updateRecords(ctx context.Context) error {
	for _, item := range p.items {
		if item.action != actUpdate {
			continue
		}
		events, err := p.updateEvents(ctx, item)
		if err != nil {
			return fmt.Errorf("undoing the changes of %s %s: %w", item.kind, item.id, err)
		}
		if err := p.add(ctx, item.id, events...); err != nil {
			return err
		}
	}
	return nil
}

// updateEvents returns the events that put an item's undone fields back.
func (p *revertPlan) updateEvents(ctx context.Context, item *revertItem) ([]domain.Event, error) {
	changes := map[string]any{}
	var names, children []string
	for _, field := range item.undo {
		switch {
		case strings.HasPrefix(field, nameField):
			names = append(names, field)
		case strings.HasPrefix(field, childField):
			children = append(children, field)
		default:
			changes[field] = item.before[field]
		}
	}
	switch {
	case item.kind == kindDuplicatePair:
		event, err := restoreEvent(item.kind, item.withUndone())
		return []domain.Event{event}, err
	case item.kind == kindEvidenceConflict:
		state := item.withUndone()
		return []domain.Event{recordSpecs[item.kind].updated(item.id, state)}, nil
	case changes["profile_photo"] == true:
		if err := p.takeProfilePhoto(ctx, item); err != nil {
			return nil, err
		}
	}

	nameEvents, err := p.nameEvents(item, names, changes)
	if err != nil {
		return nil, err
	}
	var events []domain.Event
	if len(changes) > 0 {
		events = append(events, recordSpecs[item.kind].updated(item.id, changes))
	}
	events = append(events, nameEvents...)
	for _, field := range children {
		event, err := childEvent(item, field)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}

// withUndone is the item as it is now with its undone fields put back.
func (item *revertItem) withUndone() recordState {
	state := maps.Clone(item.now)
	for _, field := range item.undo {
		if value := item.before[field]; value != nil {
			state[field] = value
		} else {
			delete(state, field)
		}
	}
	return state
}

// childEvent links a child again with the link it had, or unlinks one the
// merge linked.
func childEvent(item *revertItem, field string) (domain.Event, error) {
	raw, _ := fieldID(field, childField)
	child, err := uuid.Parse(raw)
	if err != nil {
		return nil, err
	}
	link, ok := item.before[field].(map[string]any)
	if !ok {
		return domain.NewChildUnlinkedFromFamily(item.id, child), nil
	}
	payload := maps.Clone(link)
	payload["family_id"] = item.id
	return newEventOf(payload, decodeAs[domain.ChildLinkedToFamily])
}

// nameEvents returns the events that put a person's names back, those that
// remove one last, once another is primary. The given name and surname in
// changes go when only the primary name's own event changed them.
func (p *revertPlan) nameEvents(item *revertItem, fields []string, changes map[string]any) ([]domain.Event, error) {
	var updates, primary, removals []domain.Event
	promoted := p.promotedName(item, fields, changes)
	event := func(name any, primaryMark bool, add bool) (domain.Event, error) {
		payload := maps.Clone(name.(map[string]any))
		payload["person_id"], payload["is_primary"] = item.id, primaryMark
		if add {
			return newEventOf(payload, decodeAs[domain.NameAdded])
		}
		return newEventOf(payload, decodeAs[domain.NameUpdated])
	}
	for _, field := range fields {
		name := item.before[field]
		if name == nil {
			raw, _ := fieldID(field, nameField)
			id, err := uuid.Parse(raw)
			if err != nil {
				return nil, err
			}
			removals = append(removals, domain.NewNameRemoved(item.id, id))
			continue
		}
		mark := isPrimary(name) || field == promoted
		restored, err := event(name, mark, item.now[field] == nil)
		if err != nil {
			return nil, err
		}
		if mark {
			primary = append(primary, restored)
		} else {
			updates = append(updates, restored)
		}
	}
	if promoted != "" && !slices.Contains(fields, promoted) {
		again, err := event(item.now[promoted], true, false)
		if err != nil {
			return nil, err
		}
		primary = append(primary, again)
	}
	if len(primary) > 0 {
		if !p.updated[item.id] {
			delete(changes, "given_name")
			delete(changes, "surname")
		}
		// A name main has made primary since steps down for the one put back.
		for _, field := range slices.Sorted(maps.Keys(item.now)) {
			if strings.HasPrefix(field, nameField) && isPrimary(item.now[field]) && !slices.Contains(fields, field) {
				demoted, err := event(item.now[field], false, false)
				if err != nil {
					return nil, err
				}
				updates = append(updates, demoted)
			}
		}
	}
	return slices.Concat(updates, primary, removals), nil
}

// isPrimary reports whether a name field's value is a primary name.
func isPrimary(name any) bool {
	fields, _ := name.(map[string]any)
	mark, _ := fields["is_primary"].(bool)
	return mark
}

// promotedName returns the field of the name to make primary when undoing
// fields takes the mark from the one that has it and gives it to no other: a
// name of the merge's that main made primary since. It is the last name left
// that was primary before, else the one that is. With neither left, changes
// takes back the given name and surname the person had before the merge's names.
func (p *revertPlan) promotedName(item *revertItem, fields []string, changes map[string]any) string {
	left := map[string]bool{}
	var current string
	for field, name := range item.now {
		if !strings.HasPrefix(field, nameField) {
			continue
		}
		left[field] = true
		if isPrimary(name) {
			current = field
		}
	}
	if !slices.Contains(fields, current) {
		return ""
	}
	for _, field := range fields {
		if isPrimary(item.before[field]) {
			return ""
		}
		left[field] = item.before[field] != nil
	}
	had := p.primaries[item.id]
	for _, name := range slices.Backward(had) {
		if field := nameFieldOf(name.id.String()); field != current && left[field] {
			return field
		}
	}
	if left[current] {
		return current
	}
	var earlier *primaryName
	for _, name := range slices.Backward(had) {
		if stays, undone := left[nameFieldOf(name.id.String())]; stays || !undone {
			break
		}
		earlier = &name
	}
	if earlier != nil {
		for field, value := range map[string]string{"given_name": earlier.earlierGiven, "surname": earlier.earlierSurname} {
			if _, set := changes[field]; !set && item.now[field] != value {
				changes[field] = value
			}
		}
	}
	return ""
}

func (p *revertPlan) deleteRecords(ctx context.Context) error {
	// The files go to the copies left before the items that store them do.
	var removing []repository.MediaReadModel
	for key := range p.removed {
		if key.kind != kindMedia {
			continue
		}
		media, err := p.main.GetMedia(ctx, domain.MainBranchID, key.id)
		if err != nil {
			return err
		}
		if media != nil {
			removing = append(removing, *media)
		}
	}
	slices.SortFunc(removing, func(a, b repository.MediaReadModel) int { return compareIDs(a.ID, b.ID) })
	replayed := *p.h
	replayed.readStore, replayed.branchID = p.main.ReadModelStore, domain.MainBranchID
	handoffs, err := replayed.mediaHandoffWrites(ctx, removing)
	if err != nil {
		return err
	}
	for _, w := range handoffs {
		if err := p.add(ctx, w.streamID, w.events...); err != nil {
			return err
		}
	}
	for _, item := range slices.Backward(p.items) {
		if item.action != actDelete {
			continue
		}
		if err := p.add(ctx, item.id, recordSpecs[item.kind].deleted(item.id, item.now, p.reason)); err != nil {
			return err
		}
	}
	return nil
}

// withFiles returns the plan's writes with every file they carry read from the
// log, in place of the reference a replay holds.
func (p *revertPlan) withFiles(ctx context.Context) ([]streamWrite, error) {
	writes := slices.Clone(p.writes)
	for i := range writes {
		writes[i].events = slices.Clone(writes[i].events)
		for j, event := range writes[i].events {
			ref, _ := domain.EventFileOf(event)
			if len(ref.Data) == 0 {
				continue
			}
			file, err := p.main.readFile(ctx, p.h, ref.Data)
			if err != nil {
				return nil, err
			}
			writes[i].events[j] = domain.WithEventFile(event, file)
		}
	}
	return writes, nil
}

// changedCount is how many records the plan changes, by kind and in all.
func (p *revertPlan) changedCount() (map[string]int, int) {
	counts, total := map[string]int{}, 0
	for _, item := range p.items {
		if item.action != actNothing {
			counts[string(item.kind)]++
			total++
		}
	}
	return counts, total
}

// result turns the plan into what the caller sees, with every record named.
func (p *revertPlan) result(ctx context.Context) (*RevertPlan, error) {
	names := &revertNames{h: p.h, survivors: p.survivors}
	for _, item := range p.items {
		names.want(item.recordKey)
		for _, key := range item.attached {
			names.want(key)
		}
		if survivor, err := uuid.Parse(p.survivors[item.id.String()]); err == nil && item.kind == kindPerson {
			names.want(recordKey{kindPerson, survivor})
		}
	}
	for _, b := range p.blockers {
		names.want(recordKey{recordKind(b.EntityType), b.StreamID})
		names.want(recordKey{recordKind(b.ReferencedType), b.ReferencedID})
	}
	if err := names.read(ctx); err != nil {
		return nil, err
	}

	out := &RevertPlan{Records: []RevertRecord{}, Conflicts: []RevertConflict{}, Blockers: []RevertBlocker{}}
	out.CountsByType, out.RecordCount = p.changedCount()
	var states []query.StatesToDescribe
	for _, item := range p.items {
		out.Records = append(out.Records, RevertRecord{
			StreamID: item.id, EntityType: string(item.kind), EntityName: names.of(item.recordKey),
			Outcome: item.outcome, Reason: item.reason, AddedTo: item.addedTo,
		})
		if item.conflict == nil {
			continue
		}
		c := *item.conflict
		c.StreamID, c.EntityType, c.EntityName, c.State = item.id, string(item.kind), names.of(item.recordKey), item.state
		for _, key := range item.attached {
			c.Attached = append(c.Attached, AttachedRecord{StreamID: key.id, EntityType: string(key.kind), EntityName: names.of(key)})
		}
		if c.Reason == RevertConflictMergedAway {
			survivor, _ := uuid.Parse(p.survivors[item.id.String()])
			c.Detail = fmt.Sprintf("This person has since been merged into %s.", orUnnamed(names.of(recordKey{kindPerson, survivor})))
		}
		out.Conflicts = append(out.Conflicts, c)
		states = append(states, query.StatesToDescribe{
			Fields: item.shownFields(), Before: item.shownBefore(), After: item.after, Now: item.now,
		})
	}
	described, err := p.h.branchService.DescribeStates(ctx, states)
	if err != nil {
		return nil, fmt.Errorf("describing conflicting values: %w", err)
	}
	for i := range out.Conflicts {
		out.Conflicts[i].Fields = described[i]
	}
	for _, b := range p.blockers {
		b.EntityName = names.of(recordKey{recordKind(b.EntityType), b.StreamID})
		b.ReferencedName = names.of(recordKey{recordKind(b.ReferencedType), b.ReferencedID})
		b.Message = b.message()
		out.Blockers = append(out.Blockers, b)
	}
	return out, nil
}

// shownFields are the contested fields as a conflict lists them: a name says
// all of itself, so the person's given name and surname are not listed too.
func (item *revertItem) shownFields() []string {
	if !slices.ContainsFunc(item.contested, func(f string) bool { return strings.HasPrefix(f, nameField) }) {
		return item.contested
	}
	return slices.DeleteFunc(slices.Clone(item.contested), func(f string) bool { return f == "given_name" || f == "surname" })
}

func (item *revertItem) shownBefore() recordState {
	if item.existsAfter {
		return item.before
	}
	return item.toRestore()
}

func orUnnamed(name string) string {
	if name == "" {
		return "another person"
	}
	return name
}

// revertNames names records in one batched read.
type revertNames struct {
	h         *Handler
	survivors map[string]string
	refs      []query.EntityRef
	names     map[query.EntityRef]string
}

func (n *revertNames) want(key recordKey) {
	n.refs = append(n.refs, query.EntityRef{EntityType: string(key.kind), ID: key.id})
}

func (n *revertNames) read(ctx context.Context) error {
	var err error
	if n.names, err = n.h.branchService.NameEntities(ctx, domain.MainBranchID, n.refs); err != nil {
		return fmt.Errorf("naming records: %w", err)
	}
	return nil
}

func (n *revertNames) of(key recordKey) string {
	return n.names[query.EntityRef{EntityType: string(key.kind), ID: key.id}]
}

// readableKind is a record kind in words.
func readableKind(kind recordKind) string { return strings.ReplaceAll(string(kind), "_", " ") }
