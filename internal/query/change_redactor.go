package query

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// changeRedactor is the event-output choke point of ADR-008 §5b. Every query
// service that reads the event log runs what it returns through it before the
// result leaves the query layer: change entries (history, snapshot and branch
// comparisons), merge conflicts and merge records (the merge review), restore
// points, the changed facts of the evidence-coverage warning and the research
// archive. For the principal on the context it
//
//   - drops what is about a record that is protected or private for them, or
//     whose parent record is (a life event's person, a citation's source),
//     and what is about a record that no longer resolves (ADR-008 §3);
//   - names a person who does not resolve as the placeholder, as the read
//     model names a protected one (see historyDescription.placeholderUnresolved);
//   - removes who made each change for an anonymous principal (ADR-008 §4);
//   - masks Social Security numbers in a citation's changed values and merge
//     conflict values for a principal below editor (#1827), as the read
//     model does.
//   - reduces a media item's local file paths to their base names for a
//     reader below editor, as the decorator does (#1678).
//
// It applies the policy through the privacy decorator, so the two choke points
// share one rule. A service that reads through the decorator redacts; one
// wired to the real store (command handlers, the CLI, the merge and rollback
// commands' own reads) does not, since those run for editors and owners, who
// see everything. A principal who sees everything gets results unchanged.
type changeRedactor struct {
	store *PrivacyStore
}

// redactorFor returns the redactor of a service that reads readStore: active
// when readStore is the privacy decorator, else one that changes nothing.
// Wrapping the decorator in another store therefore turns redaction off; the
// server's wiring is pinned by TestPrivacyRedaction_PersonSurfaces, whose
// protected person's history and restore points must come back empty.
func redactorFor(readStore repository.ReadModelStore) changeRedactor {
	store, _ := readStore.(*PrivacyStore)
	return changeRedactor{store: store}
}

// privacy is what the principal on ctx may not see, and whether anything is
// to be redacted for them.
func (r changeRedactor) privacy(ctx context.Context) (repository.Privacy, bool) {
	if r.store == nil {
		return repository.Privacy{}, false
	}
	v := r.store.privacy(ctx)
	return v, !v.SeesAll()
}

// hidesRecords reports whether v hides any tree record, so a record that does
// not resolve is protected too.
func hidesRecords(v repository.Privacy) bool {
	return v.HidePrivate || v.HideLiving
}

// placeholderUnresolved reports whether a person the read model does not
// hold is named as the placeholder for the principal on ctx.
func (r changeRedactor) placeholderUnresolved(ctx context.Context) bool {
	return r.redaction(ctx, nil).placeholdersUnresolved()
}

// shownCheck answers, once per record, whether a principal may see a record
// in every one of scopes (see shown).
type shownCheck struct {
	store  *PrivacyStore
	v      repository.Privacy
	scopes []domain.BranchID
	memo   map[shownKey]bool
}

type shownKey struct {
	entityType string
	id         uuid.UUID
}

func (r changeRedactor) check(v repository.Privacy, scopes []domain.BranchID) *shownCheck {
	return &shownCheck{store: r.store, v: v, scopes: scopes, memo: map[shownKey]bool{}}
}

// shown reports whether the record entityType and id names resolves in at
// least one scope and is shown in each scope it resolves in: a comparison
// treats a record as protected if either side does (ADR-008, Consequences).
func (c *shownCheck) shown(ctx context.Context, entityType string, id uuid.UUID) (bool, error) {
	key := shownKey{entityType, id}
	if shown, ok := c.memo[key]; ok {
		return shown, nil
	}
	found := false
	shown := true
	for _, scope := range c.scopes {
		inScope, shownInScope, err := c.store.recordShown(ctx, c.v, scope, entityType, id)
		if err != nil {
			return false, err
		}
		found = found || inScope
		shown = shown && (!inScope || shownInScope)
	}
	c.memo[key] = found && shown
	return c.memo[key], nil
}

// prime answers shown for every person and family keys name with two batch
// reads per scope instead of one read per record, so the records callers prime
// (entities, parents, conflict streams, merge decisions) cost the same number
// of reads however many there are (#1521). Keys already answered, records of
// other types, and records not primed (alias place targets, media-tag people)
// are left to shown.
func (c *shownCheck) prime(ctx context.Context, keys []shownKey) error {
	var people, families []uuid.UUID
	pending := map[shownKey]bool{}
	for _, key := range keys {
		if _, ok := c.memo[key]; ok || pending[key] {
			continue
		}
		switch key.entityType {
		case entityTypePerson:
			people = append(people, key.id)
		case entityTypeFamily:
			families = append(families, key.id)
		default:
			continue
		}
		pending[key] = true
	}
	if len(pending) == 0 {
		return nil
	}
	found := make(map[shownKey]bool, len(pending))
	shown := make(map[shownKey]bool, len(pending))
	for key := range pending {
		shown[key] = true
	}
	for _, scope := range c.scopes {
		inScope, err := c.shownIn(ctx, scope, people, families)
		if err != nil {
			return err
		}
		for key := range pending {
			if shownInScope, ok := inScope[key]; ok {
				found[key] = true
				shown[key] = shown[key] && shownInScope
			}
		}
	}
	for key := range pending {
		c.memo[key] = found[key] && shown[key]
	}
	return nil
}

// shownIn reads people and families in scope, two batch reads at most, and
// reports for each that resolves there whether it is shown there. It must
// give the answer recordShown gives one record at a time;
// TestShownCheck_PrimeAgreesWithRecordShown holds the two together.
func (c *shownCheck) shownIn(ctx context.Context, scope domain.BranchID, people, families []uuid.UUID) (map[shownKey]bool, error) {
	var fams []repository.FamilyReadModel
	if len(families) > 0 {
		var err error
		if fams, err = c.store.inner.GetFamiliesByIDs(ctx, scope, families); err != nil {
			return nil, err
		}
	}
	// The families' partners are read with the people, in one batch.
	ids := append(slices.Clone(people), partnerIDs(fams)...)
	vis := make(map[uuid.UUID]repository.Visibility, len(ids))
	out := make(map[shownKey]bool, len(people)+len(fams))
	if len(ids) > 0 {
		persons, err := c.store.inner.GetPersonsByIDs(ctx, scope, ids)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			vis[id] = repository.Hidden
		}
		for i := range persons {
			vis[persons[i].ID] = c.v.Person(&persons[i])
			out[shownKey{entityTypePerson, persons[i].ID}] = vis[persons[i].ID] == repository.Visible
		}
	}
	for _, f := range fams {
		out[shownKey{entityTypeFamily, f.ID}] = familyFactsShown(c.v, f, vis)
	}
	return out, nil
}

// subjectShown is shown for the subject of a GPS record or changed fact: a
// person or a family, or either when subjectType does not say.
func (c *shownCheck) subjectShown(ctx context.Context, subjectType string, id uuid.UUID) (bool, error) {
	if subjectType == entityTypePerson || subjectType == entityTypeFamily {
		return c.shown(ctx, subjectType, id)
	}
	for _, typ := range []string{entityTypePerson, entityTypeFamily} {
		if shown, err := c.shown(ctx, typ, id); err != nil || shown {
			return shown, err
		}
	}
	return false, nil
}

// recordShown reports whether the record entityType and id names resolves in
// branchID (found) and whether v may see it there (shown): a person in full,
// a family with its own facts (no protected partner), and any other record
// as the privacy decorator returns it. A record type the history does not
// know is never shown.
func (s *PrivacyStore) recordShown(ctx context.Context, v repository.Privacy, branchID domain.BranchID, entityType string, id uuid.UUID) (found, shown bool, err error) {
	switch entityType {
	case entityTypeBranch:
		// A branch is not tree data.
		return true, true, nil
	case entityTypeHistoricalEvent:
		// Historical events are public, bundled or user-entered (#1893), and
		// a hidden bundled one has no record to look up.
		return true, true, nil
	case entityTypePerson:
		p, err := s.inner.GetPerson(ctx, branchID, id)
		if err != nil || p == nil {
			return false, false, err
		}
		return true, v.Person(p) == repository.Visible, nil
	case entityTypeFamily:
		f, err := s.inner.GetFamily(ctx, branchID, id)
		if err != nil || f == nil {
			return false, false, err
		}
		shown, err := s.familyShown(ctx, v, branchID, id)
		return true, shown, err
	case entityTypeMediaTag:
		tag, err := s.inner.GetMediaTag(ctx, branchID, id)
		if err != nil || tag == nil {
			return false, false, err
		}
		shown, err := s.mediaTagShown(ctx, v, branchID, tag)
		return true, shown, err
	}
	get, ok := recordGetters[entityType]
	if !ok {
		return false, false, nil
	}
	if found, err = get(ctx, s.inner, branchID, id); err != nil || !found {
		return false, false, err
	}
	shown, err = get(ctx, s, branchID, id)
	return true, shown, err
}

// mediaTagShown reports whether v may see a photo tag's history: its photo
// is shown and its person, if any, is shown in full. The decorator's tag
// read keeps a placeholder's ID and clears a hidden person's, which would
// show a hidden person's tag as an unknown face, so the person is checked
// here instead.
func (s *PrivacyStore) mediaTagShown(ctx context.Context, v repository.Privacy, branchID domain.BranchID, tag *repository.MediaTagReadModel) (bool, error) {
	if m, err := s.GetMedia(ctx, branchID, tag.MediaID); err != nil || m == nil {
		return false, err
	}
	if tag.PersonID == nil {
		return true, nil
	}
	return s.ownerShown(ctx, v, branchID, "person", *tag.PersonID)
}

// recordGetters report whether a store returns the record of each history
// entity type other than people, families and branches. Read through the
// real store they say whether the record exists; through the decorator,
// whether the principal may see it.
var recordGetters = map[string]func(context.Context, repository.ReadModelStore, domain.BranchID, uuid.UUID) (bool, error){
	entityTypeSource: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetSource(ctx, b, id))
	},
	entityTypeCitation: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetCitation(ctx, b, id))
	},
	entityTypeMedia: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetMedia(ctx, b, id))
	},
	entityTypeNote: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetNote(ctx, b, id))
	},
	entityTypeSubmitter: func(ctx context.Context, s repository.ReadModelStore, _ domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetSubmitter(ctx, id))
	},
	entityTypeRepository: func(ctx context.Context, s repository.ReadModelStore, _ domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetRepository(ctx, id))
	},
	entityTypeAssociation: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetAssociation(ctx, b, id))
	},
	entityTypeLifeEvent: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetEvent(ctx, b, id))
	},
	entityTypeAttribute: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetAttribute(ctx, b, id))
	},
	entityTypeLDSOrdinance: func(ctx context.Context, s repository.ReadModelStore, _ domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetLDSOrdinance(ctx, id))
	},
	entityTypeEvidenceAnalysis: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetEvidenceAnalysis(ctx, b, id))
	},
	entityTypeEvidenceConflict: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetEvidenceConflict(ctx, b, id))
	},
	entityTypeResearchLog: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetResearchLog(ctx, b, id))
	},
	entityTypeProofSummary: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetProofSummary(ctx, b, id))
	},
	entityTypeDuplicatePair: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		return returned(s.GetDuplicateDismissal(ctx, b, id))
	},
	// A place resolves while a record names it or a fact about it is stated,
	// and is shown when a record the principal may see names it (ADR-009
	// §10, PL-006): ListPlaces holds exactly those for each store.
	entityTypePlace: func(ctx context.Context, s repository.ReadModelStore, b domain.BranchID, id uuid.UUID) (bool, error) {
		places, err := s.ListPlaces(ctx, b, repository.Privacy{})
		if err != nil {
			return false, err
		}
		return slices.ContainsFunc(places, func(p repository.PlaceReadModel) bool { return p.ID == id }), nil
	},
}

// aliasTargetShown reports whether the place a place alias entry, or a
// dismissed place suggestion (#1741), names beside its own place is shown too
// (ADR-009 §10, PL-006): the change holds that place's recorded spelling,
// whose key is the place's key. An entry with neither change is shown.
func aliasTargetShown(ctx context.Context, check *shownCheck, entry ChangeEntry) (bool, error) {
	if entry.EntityType != entityTypePlace {
		return true, nil
	}
	for _, field := range []string{placeAliasField, placeDistinctField} {
		change, ok := entry.Changes[field]
		if !ok {
			continue
		}
		for _, value := range []any{change.OldValue, change.NewValue} {
			text, ok := value.(string)
			if !ok || repository.PlaceKey(text) == "" {
				continue
			}
			if shown, err := check.shown(ctx, entityTypePlace, repository.PlaceID(repository.PlaceKey(text))); err != nil || !shown {
				return false, err
			}
		}
	}
	return true, nil
}

// mediaTagPersonField is the change of a photo tag that names its person.
const mediaTagPersonField = "person_id"

// tagPeopleShown reports whether every person a photo tag entry's person
// change names, before and after, is shown: an entry shown through the
// tag's current person must not name a protected earlier one. An entry of
// another type, or with no person change, is shown.
func tagPeopleShown(ctx context.Context, check *shownCheck, entry ChangeEntry) (bool, error) {
	if entry.EntityType != entityTypeMediaTag {
		return true, nil
	}
	change, ok := entry.Changes[mediaTagPersonField]
	if !ok {
		return true, nil
	}
	for _, value := range []any{change.OldValue, change.NewValue} {
		text, ok := value.(string)
		if !ok {
			continue
		}
		id, err := uuid.Parse(text)
		if err != nil {
			return false, nil
		}
		if shown, err := check.shown(ctx, entityTypePerson, id); err != nil || !shown {
			return false, err
		}
	}
	return true, nil
}

func returned[T any](row *T, err error) (bool, error) {
	return row != nil, err
}

// mergedPersonField is the change of a person merge that names the person
// merged away, who no longer resolves.
const mergedPersonField = "merged_person"

// mediaFilesField is the change of a media item that holds its file
// references, local paths among them.
const mediaFilesField = "files"

// publicFilesValue is a media item's files change value, decoded from the
// event payload, as v may see it (repository.Privacy.MediaFiles). A value
// that does not decode as file references is dropped, so a path cannot slip
// through unreduced.
func publicFilesValue(v repository.Privacy, value any) any {
	if value == nil {
		return nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var files []domain.MediaFile
	if err := json.Unmarshal(data, &files); err != nil {
		return nil
	}
	return v.MediaFiles(files)
}

// redaction redacts several outputs for the principal on ctx in the same
// scopes through one shownCheck, so a record they share is read once: a
// branch comparison's changes on each side, its conflicts and its merge
// record (#1521).
type redaction struct {
	v      repository.Privacy
	active bool
	check  *shownCheck
}

// redaction starts a redaction for the principal on ctx in scopes. Use one
// for every output of a request, not the one-shot wrappers below, so they
// share its memo.
func (r changeRedactor) redaction(ctx context.Context, scopes []domain.BranchID) redaction {
	v, active := r.privacy(ctx)
	return redaction{v: v, active: active, check: r.check(v, scopes)}
}

// placeholdersUnresolved is changeRedactor.placeholderUnresolved for the
// redaction's principal.
func (x redaction) placeholdersUnresolved() bool {
	return x.active && hidesRecords(x.v)
}

// hiddenReferences returns the ids, of those refs maps to the entity types each
// may name, that name a record the principal may not see, or none that
// resolves. An id that may only name a person or family is never among them: a
// protected person is named as the placeholder instead.
func (x redaction) hiddenReferences(ctx context.Context, refs map[uuid.UUID][]string) (map[uuid.UUID]bool, error) {
	if !x.placeholdersUnresolved() {
		return nil, nil
	}
	hidden := map[uuid.UUID]bool{}
	for id, types := range refs {
		isHidden, err := x.referenceHidden(ctx, id, types)
		if err != nil {
			return nil, err
		}
		if isHidden {
			hidden[id] = true
		}
	}
	return hidden, nil
}

// referenceHidden is hiddenReferences for one id.
func (x redaction) referenceHidden(ctx context.Context, id uuid.UUID, types []string) (bool, error) {
	people, others := 0, 0
	for _, entityType := range types {
		if entityType == entityTypePerson || entityType == entityTypeFamily {
			people++
			continue
		}
		others++
		if shown, err := x.check.shown(ctx, entityType, id); err != nil || shown {
			return false, err
		}
	}
	if others == 0 {
		return false, nil
	}
	if people == 0 {
		return true, nil
	}
	// A fact_id may name a record's own birth, death or marriage by the
	// owner's id.
	for _, scope := range x.check.scopes {
		for _, entityType := range []string{entityTypePerson, entityTypeFamily} {
			if found, _, err := x.check.store.recordShown(ctx, x.v, scope, entityType, id); err != nil || found {
				return false, err
			}
		}
	}
	return true, nil
}

// entries redacts change entries as scopes see them (see changeRedactor).
func (r changeRedactor) entries(ctx context.Context, scopes []domain.BranchID, entries []ChangeEntry) ([]ChangeEntry, error) {
	return r.redaction(ctx, scopes).entries(ctx, entries)
}

// entryKeys are the records change entries are about and their parents.
func entryKeys(entries []ChangeEntry) []shownKey {
	keys := make([]shownKey, 0, 2*len(entries))
	for _, entry := range entries {
		keys = append(keys, shownKey{entry.EntityType, entry.EntityID})
		if entry.ParentEntityID != nil {
			keys = append(keys, shownKey{entry.ParentEntityType, *entry.ParentEntityID})
		}
	}
	return keys
}

// entryShown reports whether a change entry's record, its parent, and the
// places and people its changes name are shown.
func entryShown(ctx context.Context, check *shownCheck, entry ChangeEntry) (bool, error) {
	shown, err := check.shown(ctx, entry.EntityType, entry.EntityID)
	if err == nil && shown && entry.ParentEntityID != nil {
		shown, err = check.shown(ctx, entry.ParentEntityType, *entry.ParentEntityID)
	}
	if err == nil && shown {
		shown, err = aliasTargetShown(ctx, check, entry)
	}
	if err == nil && shown {
		shown, err = tagPeopleShown(ctx, check, entry)
	}
	return shown, err
}

// entries redacts change entries (see changeRedactor).
func (x redaction) entries(ctx context.Context, entries []ChangeEntry) ([]ChangeEntry, error) {
	if !x.active {
		return entries, nil
	}
	v, check := x.v, x.check
	if hidesRecords(v) {
		if err := check.prime(ctx, entryKeys(entries)); err != nil {
			return nil, err
		}
	}
	out := make([]ChangeEntry, 0, len(entries))
	for _, entry := range entries {
		if v.HideAttribution {
			entry.UserID, entry.UserName = nil, nil
		}
		if hidesRecords(v) {
			shown, err := entryShown(ctx, check, entry)
			if err != nil {
				return nil, err
			}
			if !shown {
				continue
			}
			if _, ok := entry.Changes[mergedPersonField]; ok {
				entry.Changes = maps.Clone(entry.Changes)
				entry.Changes[mergedPersonField] = FieldChange{NewValue: repository.PlaceholderGivenName}
			}
		}
		if v.MaskSSNs && entry.EntityType == entityTypeCitation {
			entry.Changes = maskChangeSSNs(entry.Changes)
		}
		if change, ok := entry.Changes[mediaFilesField]; ok && v.HideLocalPaths && entry.EntityType == entityTypeMedia {
			entry.Changes = maps.Clone(entry.Changes)
			entry.Changes[mediaFilesField] = FieldChange{OldValue: publicFilesValue(v, change.OldValue), NewValue: publicFilesValue(v, change.NewValue)}
		}
		out = append(out, entry)
	}
	return out, nil
}

// history redacts a page of change entries. Entries dropped from the page
// leave its total as the store counted it: the redactor works on finished
// entries and cannot exclude rows from a paged read (ADR-008 §5).
func (r changeRedactor) history(ctx context.Context, scopes []domain.BranchID, result *ChangeHistoryResult) (*ChangeHistoryResult, error) {
	entries, err := r.entries(ctx, scopes, result.Entries)
	if err != nil {
		return nil, err
	}
	result.Entries = entries
	return result, nil
}

// entityHistory redacts one record's history: none at all, total included,
// when the principal may not see the record, else its entries (history).
func (r changeRedactor) entityHistory(ctx context.Context, scopes []domain.BranchID, entityType string, entityID uuid.UUID, result *ChangeHistoryResult) (*ChangeHistoryResult, error) {
	if v, active := r.privacy(ctx); active && hidesRecords(v) {
		shown, err := r.check(v, scopes).shown(ctx, entityType, entityID)
		if err != nil {
			return nil, err
		}
		if !shown {
			return &ChangeHistoryResult{Entries: []ChangeEntry{}, Limit: result.Limit, Offset: result.Offset}, nil
		}
	}
	return r.history(ctx, scopes, result)
}

// conflicts drops the merge conflicts about records the principal may not
// see, masks Social Security numbers in a citation's conflict values and
// reduces the local file paths in a media item's to their base names. Hidden
// records a value lists were left out when it was described
// (hiddenReferences).
func (r changeRedactor) conflicts(ctx context.Context, scopes []domain.BranchID, conflicts []MergeConflict) ([]MergeConflict, error) {
	return r.redaction(ctx, scopes).conflicts(ctx, conflicts)
}

// conflicts redacts merge conflicts (see changeRedactor.conflicts).
func (x redaction) conflicts(ctx context.Context, conflicts []MergeConflict) ([]MergeConflict, error) {
	if !x.active {
		return conflicts, nil
	}
	v, check := x.v, x.check
	if hidesRecords(v) {
		keys := make([]shownKey, len(conflicts))
		for i, c := range conflicts {
			keys[i] = shownKey{c.EntityType, c.StreamID}
		}
		if err := check.prime(ctx, keys); err != nil {
			return nil, err
		}
	}
	out := make([]MergeConflict, 0, len(conflicts))
	for _, c := range conflicts {
		if hidesRecords(v) {
			shown, err := check.shown(ctx, c.EntityType, c.StreamID)
			if err != nil {
				return nil, err
			}
			if !shown {
				continue
			}
		}
		if v.MaskSSNs && c.EntityType == entityTypeCitation {
			c.FieldValues = maskConflictSSNs(c.FieldValues)
		}
		if v.HideLocalPaths && c.EntityType == entityTypeMedia {
			c.FieldValues = publicConflictFiles(v, c.FieldValues)
		}
		out = append(out, c)
	}
	return out, nil
}

// maskChangeSSNs returns changes with the Social Security numbers in their
// values masked (domain.MaskSocialSecurityNumbers).
func maskChangeSSNs(changes map[string]FieldChange) map[string]FieldChange {
	if changes == nil {
		return nil
	}
	out := make(map[string]FieldChange, len(changes))
	for field, change := range changes {
		out[field] = FieldChange{OldValue: domain.MaskSocialSecurityNumbersInValue(change.OldValue), NewValue: domain.MaskSocialSecurityNumbersInValue(change.NewValue)}
	}
	return out
}

// maskConflictSSNs returns fields with the Social Security numbers in their
// values masked (domain.MaskSocialSecurityNumbers).
func maskConflictSSNs(fields []MergeConflictField) []MergeConflictField {
	if fields == nil {
		return nil
	}
	mask := func(s *string) *string {
		if s == nil {
			return nil
		}
		masked := domain.MaskSocialSecurityNumbersInJSON(*s)
		return &masked
	}
	out := make([]MergeConflictField, len(fields))
	for i, f := range fields {
		f.BaseValue, f.BranchValue, f.MainValue = mask(f.BaseValue), mask(f.BranchValue), mask(f.MainValue)
		out[i] = f
	}
	return out
}

// publicConflictFiles returns a media item's conflict fields with its file
// references as v may see them. Their values are JSON text
// (formatConflictScalar); like publicFilesValue, one that does not decode is
// dropped.
func publicConflictFiles(v repository.Privacy, fields []MergeConflictField) []MergeConflictField {
	public := func(s *string) *string {
		if s == nil {
			return nil
		}
		value := publicFilesValue(v, json.RawMessage(*s))
		if value == nil {
			return nil
		}
		return formatConflictScalar(value)
	}
	out := slices.Clone(fields)
	for i, f := range out {
		if f.Field == mediaFilesField {
			out[i].BaseValue, out[i].BranchValue, out[i].MainValue = public(f.BaseValue), public(f.BranchValue), public(f.MainValue)
		}
	}
	return out
}

// mergeRecord drops the decisions, exclusions and skipped streams about
// records the principal may not see, and who merged the branch and reverted the
// merge from an anonymous principal. A skipped stream is checked by its own record, not by
// whether the comparison's capped change list shows it (#1590).
func (r changeRedactor) mergeRecord(ctx context.Context, scopes []domain.BranchID, record *MergeRecord) error {
	return r.redaction(ctx, scopes).mergeRecord(ctx, record)
}

// mergeRecord redacts a merge record (see changeRedactor.mergeRecord).
func (x redaction) mergeRecord(ctx context.Context, record *MergeRecord) error {
	v, check := x.v, x.check
	if !x.active || record == nil {
		return nil
	}
	if v.HideAttribution {
		record.MergedBy, record.MergedByName = "", ""
		record.RevertedBy, record.RevertedByName = "", ""
	}
	if !hidesRecords(v) {
		return nil
	}
	keys := make([]shownKey, 0, len(record.Decisions)+len(record.Exclusions)+len(record.SkippedStreamIDs))
	for _, d := range record.Decisions {
		keys = append(keys, shownKey{d.EntityType, d.StreamID})
	}
	for _, e := range record.Exclusions {
		keys = append(keys, shownKey{e.EntityType, e.StreamID})
	}
	for _, id := range record.SkippedStreamIDs {
		keys = append(keys, shownKey{record.skippedTypes[id], id})
	}
	if err := check.prime(ctx, keys); err != nil {
		return err
	}
	decisions := make([]MergeRecordDecision, 0, len(record.Decisions))
	for _, d := range record.Decisions {
		shown, err := check.shown(ctx, d.EntityType, d.StreamID)
		if err != nil {
			return err
		}
		if shown {
			decisions = append(decisions, d)
		}
	}
	exclusions := make([]MergeRecordExclusion, 0, len(record.Exclusions))
	for _, e := range record.Exclusions {
		shown, err := check.shown(ctx, e.EntityType, e.StreamID)
		if err != nil {
			return err
		}
		if shown {
			exclusions = append(exclusions, e)
		}
	}
	skipped := make([]uuid.UUID, 0, len(record.SkippedStreamIDs))
	for _, id := range record.SkippedStreamIDs {
		shown, err := check.shown(ctx, record.skippedTypes[id], id)
		if err != nil {
			return err
		}
		if shown {
			skipped = append(skipped, id)
		}
	}
	record.Decisions, record.Exclusions, record.SkippedStreamIDs = decisions, exclusions, skipped
	return nil
}

// streams keeps the stream IDs (a comparison's overlap hint) that one of
// shown, the redacted change entries, is about:
// a bare ID still says the record changed. Nothing is dropped for a
// principal who sees every record.
func (r changeRedactor) streams(ctx context.Context, ids []uuid.UUID, shown ...[]ChangeEntry) []uuid.UUID {
	if v, active := r.privacy(ctx); !active || !hidesRecords(v) || ids == nil {
		return ids
	}
	kept := map[uuid.UUID]bool{}
	for _, entries := range shown {
		for i := range entries {
			kept[entries[i].EntityID] = true
		}
	}
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if kept[id] {
			out = append(out, id)
		}
	}
	return out
}

// restorePoints empties the restore points of a record the principal may not
// see on the mainline, where restore points live (ADR-005). On a record they
// may see, it names a person merged in as the placeholder, as entries does.
func (r changeRedactor) restorePoints(ctx context.Context, entityType string, entityID uuid.UUID, result *RestorePointsResult) (*RestorePointsResult, error) {
	v, active := r.privacy(ctx)
	if !active || !hidesRecords(v) {
		return result, nil
	}
	shown, err := r.check(v, []domain.BranchID{domain.MainBranchID}).shown(ctx, entityType, entityID)
	if err != nil {
		return nil, err
	}
	if !shown {
		return &RestorePointsResult{RestorePoints: []RestorePoint{}, Limit: result.Limit, Offset: result.Offset}, nil
	}
	redacted := *result
	redacted.RestorePoints = slices.Clone(result.RestorePoints)
	for i := range redacted.RestorePoints {
		if point := &redacted.RestorePoints[i]; point.Action == actionMerged {
			point.Summary = mergeSummary(repository.PlaceholderGivenName)
		}
	}
	return &redacted, nil
}

// changedFacts drops the changed facts whose subject the principal may not see.
func (r changeRedactor) changedFacts(ctx context.Context, scopes []domain.BranchID, facts []ChangedFact) ([]ChangedFact, error) {
	v, active := r.privacy(ctx)
	if !active || !hidesRecords(v) {
		return facts, nil
	}
	check := r.check(v, scopes)
	out := make([]ChangedFact, 0, len(facts))
	for _, f := range facts {
		shown, err := check.subjectShown(ctx, f.SubjectType, f.SubjectID)
		if err != nil {
			return nil, err
		}
		if shown {
			out = append(out, f)
		}
	}
	return out, nil
}

// archive drops the archived research whose subject the principal may not
// see, and counts only the deletions whose subject they may. The branch's
// overlay may have been purged, so a subject only it held does not resolve
// and is treated as protected (ADR-008 read-surface table).
func (r changeRedactor) archive(ctx context.Context, scopes []domain.BranchID, archive *BranchResearchArchive) error {
	v, active := r.privacy(ctx)
	if !active || !hidesRecords(v) {
		return nil
	}
	check := r.check(v, scopes)
	var err error
	if archive.ResearchLogs, err = keepSubjects(ctx, check, archive.ResearchLogs, func(l *ArchivedResearchLog) (string, uuid.UUID) {
		return l.SubjectType, l.SubjectID
	}); err != nil {
		return err
	}
	if archive.EvidenceAnalyses, err = keepSubjects(ctx, check, archive.EvidenceAnalyses, func(a *ArchivedEvidenceAnalysis) (string, uuid.UUID) {
		return "", a.SubjectID
	}); err != nil {
		return err
	}
	if archive.ProofSummaries, err = keepSubjects(ctx, check, archive.ProofSummaries, func(p *ArchivedProofSummary) (string, uuid.UUID) {
		return "", p.SubjectID
	}); err != nil {
		return err
	}
	if archive.deleted, err = keepSubjects(ctx, check, archive.deleted, func(d *archivedSubject) (string, uuid.UUID) {
		return d.SubjectType, d.SubjectID
	}); err != nil {
		return err
	}
	archive.DeletedCount = len(archive.deleted)
	return nil
}

func keepSubjects[T any](ctx context.Context, check *shownCheck, rows []T, subject func(*T) (string, uuid.UUID)) ([]T, error) {
	out := make([]T, 0, len(rows))
	for i := range rows {
		typ, id := subject(&rows[i])
		shown, err := check.subjectShown(ctx, typ, id)
		if err != nil {
			return nil, err
		}
		if shown {
			out = append(out, rows[i])
		}
	}
	return out, nil
}

// branchScopes are the scopes a branch comparison checks a record in: the
// branch's and the mainline's.
func branchScopes(branchID uuid.UUID) []domain.BranchID {
	return []domain.BranchID{domain.BranchID(branchID), domain.MainBranchID}
}

// redactor is the redactor of the history service the branch service
// describes events through; one that changes nothing without it.
func (s *BranchService) redactor() changeRedactor {
	if s.historyService == nil {
		return changeRedactor{}
	}
	return s.historyService.redactor
}
