package command

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Merge-related errors.
var (
	ErrSamePersonMerge     = errors.New("cannot merge a person with themselves")
	ErrCircularMerge       = errors.New("cannot merge: persons have an ancestor-descendant relationship")
	ErrChildFamilyConflict = errors.New("cannot merge: both persons are children in different families")
)

// MergePersonsInput contains the data for merging two persons.
type MergePersonsInput struct {
	SurvivorID      uuid.UUID
	MergedID        uuid.UUID
	SurvivorVersion int64
	MergedVersion   int64
	FieldResolution map[string]string // field -> "survivor" or "merged"
}

// MergeSummary contains statistics about the merge operation.
type MergeSummary struct {
	MergedPersonName     string
	FieldsUpdated        []string
	FamiliesUpdated      int
	CitationsTransferred int
	NamesTransferred     int
	EventsTransferred    int
	MediaTransferred     int
	// DroppedChildLinkValues are what the two people's links to families both
	// are children of said that the survivor's links no longer say.
	DroppedChildLinkValues []DroppedChildLinkValue
}

// DroppedChildLinkValue is a value of either person's link to a family that a
// merge dropped for the other's.
type DroppedChildLinkValue struct {
	FamilyID   uuid.UUID
	FamilyName string // its partners, empty when it has none
	repository.DroppedChildLinkValue
}

// MergePersonsResult contains the result of merging two persons.
type MergePersonsResult struct {
	SurvivorID uuid.UUID
	Version    int64
	Summary    MergeSummary
}

// MergePersons merges two person records, consolidating data from the merged person
// into the survivor. The merged person is deleted after the merge.
//
// It honors the handler's branch scope (#834): every read below — the version
// check, the ancestry and child-family guards, and the ids the event records —
// is made through the handler's overlay, and execute appends and projects the
// PersonMerged on the same scope, so a merge on a branch leaves main untouched
// until the branch itself is merged (see branchAwareEventTypes).
func (h *Handler) MergePersons(ctx context.Context, input MergePersonsInput) (*MergePersonsResult, error) {
	// 1. Validate not same person
	if input.SurvivorID == input.MergedID {
		return nil, ErrSamePersonMerge
	}

	// 2. Fetch and validate both persons exist with version check
	survivor, merged, err := h.validateMergePersons(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("validating merge persons: %w", err)
	}

	// 3. Check for circular ancestry and child-family conflicts
	if err := h.validateMergeRelationships(ctx, input.SurvivorID, input.MergedID); err != nil {
		return nil, fmt.Errorf("validating merge relationships: %w", err)
	}

	// Read before the merge, whose projection deletes the merged person's links.
	droppedLinkValues, familyChecks, err := h.droppedChildLinkValues(ctx, input.SurvivorID, input.MergedID)
	if err != nil {
		return nil, fmt.Errorf("comparing child links: %w", err)
	}

	// 4. Build merge event and execute
	event, fieldsUpdated, err := h.buildMergeEvent(ctx, input, survivor, merged)
	if err != nil {
		return nil, fmt.Errorf("building merge event: %w", err)
	}

	// The merged person's items of a media group the survivor has an item of
	// are dropped, not transferred (#2044).
	mediaWrites, dropped, err := h.mergeMediaGroupWrites(ctx, input.SurvivorID, input.MergedID)
	if err != nil {
		return nil, fmt.Errorf("building merge media writes: %w", err)
	}
	event.TransferredMediaIDs = slices.DeleteFunc(event.TransferredMediaIDs, func(id uuid.UUID) bool { return dropped[id] })

	// 5. Execute command (append + project)
	writes := []streamWrite{{
		streamID: input.SurvivorID, streamType: "Person",
		events: []domain.Event{event}, expectedVersion: input.SurvivorVersion,
	}}
	writes = joinWrites(writes, mediaWrites)
	writes = joinWrites(writes, familyChecks)
	versions, err := h.executeStreams(ctx, writes...)
	if err != nil {
		return nil, fmt.Errorf("executing merge persons command: %w", err)
	}
	version := versions[0]

	// 6. Build summary
	summary := MergeSummary{
		MergedPersonName:     merged.FullName,
		FieldsUpdated:        fieldsUpdated,
		FamiliesUpdated:      len(event.AffectedFamilyIDs),
		CitationsTransferred: len(event.AffectedCitationIDs),
		NamesTransferred:     len(event.TransferredNameIDs),
		EventsTransferred:    len(event.TransferredEventIDs),
		MediaTransferred:     len(event.TransferredMediaIDs),

		DroppedChildLinkValues: droppedLinkValues,
	}

	return &MergePersonsResult{
		SurvivorID: input.SurvivorID,
		Version:    version,
		Summary:    summary,
	}, nil
}

// validateMergePersons fetches and validates both persons exist with correct versions.
func (h *Handler) validateMergePersons(ctx context.Context, input MergePersonsInput) (*repository.PersonReadModel, *repository.PersonReadModel, error) {
	survivor, err := h.readStore.GetPerson(ctx, h.branchID, input.SurvivorID)
	if err != nil {
		return nil, nil, err
	}
	if survivor == nil {
		return nil, nil, fmt.Errorf("%w: survivor not found", ErrPersonNotFound)
	}

	merged, err := h.readStore.GetPerson(ctx, h.branchID, input.MergedID)
	if err != nil {
		return nil, nil, err
	}
	if merged == nil {
		return nil, nil, fmt.Errorf("%w: merged person not found", ErrPersonNotFound)
	}

	// Check versions for optimistic locking
	if survivor.Version != input.SurvivorVersion {
		return nil, nil, repository.ErrConcurrencyConflict
	}
	if merged.Version != input.MergedVersion {
		return nil, nil, repository.ErrConcurrencyConflict
	}

	return survivor, merged, nil
}

// validateMergeRelationships checks for circular ancestry and child-family conflicts.
func (h *Handler) validateMergeRelationships(ctx context.Context, survivorID, mergedID uuid.UUID) error {
	// Circular ancestry check: neither person can be an ancestor of the other
	if isAnc, err := h.isAncestor(ctx, mergedID, survivorID); err != nil {
		return fmt.Errorf("checking circular ancestry: %w", err)
	} else if isAnc {
		return ErrCircularMerge
	}
	if isAnc, err := h.isAncestor(ctx, survivorID, mergedID); err != nil {
		return fmt.Errorf("checking circular ancestry: %w", err)
	} else if isAnc {
		return ErrCircularMerge
	}

	// Child-family conflict check: when both are children, every family the
	// merged person is a child of must be one the survivor is a child of too,
	// or the merge would drop the merged person's parentage. A person can be
	// a child of several families (#1848).
	survivorChildFamilies, err := h.readStore.GetChildFamilies(ctx, h.branchID, survivorID)
	if err != nil {
		return fmt.Errorf("getting survivor child families: %w", err)
	}
	mergedChildFamilies, err := h.readStore.GetChildFamilies(ctx, h.branchID, mergedID)
	if err != nil {
		return fmt.Errorf("getting merged child families: %w", err)
	}
	if len(survivorChildFamilies) > 0 {
		for _, merged := range mergedChildFamilies {
			if !slices.ContainsFunc(survivorChildFamilies, func(f repository.FamilyReadModel) bool { return f.ID == merged.ID }) {
				return ErrChildFamilyConflict
			}
		}
	}

	return nil
}

// droppedChildLinkValues returns what the merge's projection
// (projectPersonMerged) will not keep of the two people's links to families both
// are children of (repository.MergeChildLinks, #2283). The dropped values stay
// in the log, on the child link events they came from.
//
// It also returns a write without events for each of those families, which makes
// the merge's append check that the family is still at the version read here. A
// link changed in between has moved the family's stream, not either person's,
// and would make the report wrong.
func (h *Handler) droppedChildLinkValues(ctx context.Context, survivorID, mergedID uuid.UUID) ([]DroppedChildLinkValue, []streamWrite, error) {
	families, err := h.readStore.GetChildFamilies(ctx, h.branchID, mergedID)
	if err != nil {
		return nil, nil, fmt.Errorf("getting merged child families: %w", err)
	}
	var all []DroppedChildLinkValue
	var checks []streamWrite
	for i := range families {
		children, err := h.readStore.GetFamilyChildren(ctx, h.branchID, families[i].ID)
		if err != nil {
			return nil, nil, fmt.Errorf("getting children of family %s: %w", families[i].ID, err)
		}
		linkOf := func(id uuid.UUID) int {
			return slices.IndexFunc(children, func(c repository.FamilyChildReadModel) bool { return c.PersonID == id })
		}
		survivor, merged := linkOf(survivorID), linkOf(mergedID)
		if survivor < 0 || merged < 0 {
			continue
		}
		checks = append(checks, streamWrite{
			streamID: families[i].ID, streamType: familyStreamType, expectedVersion: families[i].Version,
		})
		_, dropped := repository.MergeChildLinks(children[survivor], children[merged])
		for _, d := range dropped {
			all = append(all, DroppedChildLinkValue{
				FamilyID: families[i].ID, FamilyName: families[i].PartnerNames(), DroppedChildLinkValue: d,
			})
		}
	}
	return all, checks, nil
}

// buildMergeEvent constructs the PersonMerged event with all affected entities.
func (h *Handler) buildMergeEvent(ctx context.Context, input MergePersonsInput, survivor, merged *repository.PersonReadModel) (domain.PersonMerged, []string, error) {
	// Build merged person snapshot for audit trail
	mergedSnapshot := buildPersonSnapshot(merged)

	// Resolve fields based on field resolution strategy
	resolvedFields, fieldsUpdated := resolveFields(survivor, merged, input.FieldResolution)

	// Collect affected entities
	affectedFamilies, err := h.collectAffectedFamilies(ctx, input.MergedID)
	if err != nil {
		return domain.PersonMerged{}, nil, err
	}

	affectedCitations, err := h.collectAffectedCitations(ctx, input.MergedID)
	if err != nil {
		return domain.PersonMerged{}, nil, err
	}

	transferredNames, err := h.collectTransferredNames(ctx, input.MergedID)
	if err != nil {
		return domain.PersonMerged{}, nil, err
	}

	transferredEvents, err := h.collectTransferredEvents(ctx, input.MergedID)
	if err != nil {
		return domain.PersonMerged{}, nil, err
	}

	transferredMedia, err := h.collectTransferredMedia(ctx, input.MergedID)
	if err != nil {
		return domain.PersonMerged{}, nil, err
	}

	event := domain.NewPersonMerged(
		input.SurvivorID,
		input.MergedID,
		mergedSnapshot,
		resolvedFields,
		affectedFamilies,
		affectedCitations,
		transferredNames,
		transferredEvents,
		transferredMedia,
	)
	return event, fieldsUpdated, nil
}

// buildPersonSnapshot creates a map representation of a person for the event audit trail.
func buildPersonSnapshot(p *repository.PersonReadModel) map[string]any {
	snapshot := map[string]any{
		"id":         p.ID.String(),
		"given_name": p.GivenName,
		"surname":    p.Surname,
		"full_name":  p.FullName,
		"version":    p.Version,
	}

	if p.Gender != "" {
		snapshot["gender"] = string(p.Gender)
	}
	if p.BirthDateRaw != "" {
		snapshot["birth_date"] = p.BirthDateRaw
	}
	if p.BirthPlace != "" {
		snapshot["birth_place"] = p.BirthPlace
	}
	if p.DeathDateRaw != "" {
		snapshot["death_date"] = p.DeathDateRaw
	}
	if p.DeathPlace != "" {
		snapshot["death_place"] = p.DeathPlace
	}
	if p.Notes != "" {
		snapshot["notes"] = p.Notes
	}
	if p.ResearchStatus != "" {
		snapshot["research_status"] = string(p.ResearchStatus)
	}
	// The projection adds these to the survivor's notes (#1250).
	if p.BirthNotes != "" {
		snapshot["birth_notes"] = p.BirthNotes
	}
	if p.DeathNotes != "" {
		snapshot["death_notes"] = p.DeathNotes
	}
	// The GEDCOM TYPE under BIRT and DEAT (#1284), kept for the audit trail.
	if p.BirthTypeDetail != "" {
		snapshot["birth_type_detail"] = p.BirthTypeDetail
	}
	if p.DeathTypeDetail != "" {
		snapshot["death_type_detail"] = p.DeathTypeDetail
	}
	// The privacy marks, so the audit trail shows what the merge protected.
	if p.Restriction != "" {
		snapshot["restriction"] = string(p.Restriction)
	}
	if p.LivingOverride != domain.LivingOverrideAuto {
		snapshot["living_override"] = string(p.LivingOverride)
	}

	return snapshot
}

// resolveFields determines which values to use for each field based on the resolution strategy.
// Returns the resolved fields map and a list of field names that were updated from merged person.
func resolveFields(survivor, merged *repository.PersonReadModel, resolution map[string]string) (map[string]any, []string) {
	resolved := make(map[string]any)
	var fieldsUpdated []string

	// Default is "survivor" wins unless explicitly set to "merged"
	fields := []struct {
		name          string
		survivorValue string
		mergedValue   string
	}{
		{"given_name", survivor.GivenName, merged.GivenName},
		{"surname", survivor.Surname, merged.Surname},
		{"gender", string(survivor.Gender), string(merged.Gender)},
		{"birth_date", survivor.BirthDateRaw, merged.BirthDateRaw},
		{"birth_place", survivor.BirthPlace, merged.BirthPlace},
		{"death_date", survivor.DeathDateRaw, merged.DeathDateRaw},
		{"death_place", survivor.DeathPlace, merged.DeathPlace},
		{"notes", survivor.Notes, merged.Notes},
		{"research_status", string(survivor.ResearchStatus), string(merged.ResearchStatus)},
	}

	for _, field := range fields {
		source := "survivor"
		if resolution != nil {
			if s, ok := resolution[field.name]; ok {
				source = s
			}
		}

		// Use merged value if:
		// 1. Explicitly requested via field_resolution
		// 2. OR survivor value is empty and merged has a value
		useMerged := source == "merged" || (field.survivorValue == "" && field.mergedValue != "")

		if useMerged && field.mergedValue != "" && field.mergedValue != field.survivorValue {
			resolved[field.name] = field.mergedValue
			fieldsUpdated = append(fieldsUpdated, field.name)
		}
	}

	// The birth and death TYPE is not resolvable on its own: it follows the
	// event it describes. When the birth date or birth place resolves to the
	// merged person, the survivor takes the merged person's birth TYPE too,
	// even an empty one, so the TYPE always describes a date or place from the
	// same person (#1352). Death works the same way. When both the date and
	// place stay the survivor's, so does the TYPE.
	typeDetails := []struct {
		name          string
		eventFields   [2]string
		survivorValue string
		mergedValue   string
	}{
		{"birth_type_detail", [2]string{"birth_date", "birth_place"}, survivor.BirthTypeDetail, merged.BirthTypeDetail},
		{"death_type_detail", [2]string{"death_date", "death_place"}, survivor.DeathTypeDetail, merged.DeathTypeDetail},
	}
	for _, td := range typeDetails {
		_, dateFromMerged := resolved[td.eventFields[0]]
		_, placeFromMerged := resolved[td.eventFields[1]]
		if (dateFromMerged || placeFromMerged) && td.mergedValue != td.survivorValue {
			resolved[td.name] = td.mergedValue
			fieldsUpdated = append(fieldsUpdated, td.name)
		}
	}

	fieldsUpdated = append(fieldsUpdated, resolveCoordinates(resolved, survivor, merged)...)

	// The privacy marks are not resolvable either: the survivor keeps the more
	// protective of the two, so a merge never exposes what either person's
	// record protected (ADR-008). It is private when either is, and its living
	// override is living over auto over deceased.
	if merged.Restriction.IsPrivate() && !survivor.Restriction.IsPrivate() {
		resolved["restriction"] = string(survivor.Restriction.WithPrivate(true))
		fieldsUpdated = append(fieldsUpdated, "restriction")
	}
	if merged.LivingOverride.Protection() > survivor.LivingOverride.Protection() {
		resolved["living_override"] = string(merged.LivingOverride)
		fieldsUpdated = append(fieldsUpdated, "living_override")
	}

	return resolved, fieldsUpdated
}

// resolveCoordinates records in resolved the coordinate pairs that follow a
// place resolved to the merged person, and returns their keys. A pair is not
// resolvable on its own: it follows the place it locates. When the birth (or
// death) place resolves to the merged person, the survivor takes the merged
// person's pair and its origin too, even an empty pair, which records a
// clear (nil), so a map pin never sits beside another person's place name
// (#1799). The pair is recorded whole, as an update records it (recordPair).
// When the place stays the survivor's, so does its pair.
func resolveCoordinates(resolved map[string]any, survivor, merged *repository.PersonReadModel) []string {
	var updated []string
	pairs := []struct {
		place            string
		survivor, merged placeCoordinates
	}{
		{"birth_place",
			placeCoordinates{survivor.BirthPlaceLat, survivor.BirthPlaceLong, survivor.BirthPlaceOrigin},
			placeCoordinates{merged.BirthPlaceLat, merged.BirthPlaceLong, merged.BirthPlaceOrigin}},
		{"death_place",
			placeCoordinates{survivor.DeathPlaceLat, survivor.DeathPlaceLong, survivor.DeathPlaceOrigin},
			placeCoordinates{merged.DeathPlaceLat, merged.DeathPlaceLong, merged.DeathPlaceOrigin}},
	}
	for _, pc := range pairs {
		if _, fromMerged := resolved[pc.place]; !fromMerged || pc.merged.equal(pc.survivor) {
			continue
		}
		n := eventPlaceNames(pc.place)
		resolved[n.latKey], resolved[n.longKey], resolved[n.originKey] = nil, nil, nil
		if pc.merged.Lat != nil && *pc.merged.Lat != "" && pc.merged.Long != nil && *pc.merged.Long != "" {
			resolved[n.latKey], resolved[n.longKey] = *pc.merged.Lat, *pc.merged.Long
			if pc.merged.Origin != nil {
				resolved[n.originKey] = pc.merged.Origin.ChangeValue()
			}
		}
		updated = append(updated, n.latKey, n.longKey)
	}
	return updated
}

// collectAffectedFamilies returns IDs of families where merged person is a partner.
func (h *Handler) collectAffectedFamilies(ctx context.Context, mergedID uuid.UUID) ([]uuid.UUID, error) {
	families, err := h.readStore.GetFamiliesForPerson(ctx, h.branchID, mergedID)
	if err != nil {
		return nil, fmt.Errorf("getting families for person: %w", err)
	}

	ids := make([]uuid.UUID, len(families))
	for i, f := range families {
		ids[i] = f.ID
	}
	return ids, nil
}

// collectAffectedCitations returns IDs of citations linked to merged person.
func (h *Handler) collectAffectedCitations(ctx context.Context, mergedID uuid.UUID) ([]uuid.UUID, error) {
	citations, err := h.readStore.GetCitationsForPerson(ctx, h.branchID, mergedID)
	if err != nil {
		return nil, fmt.Errorf("getting citations for person: %w", err)
	}

	ids := make([]uuid.UUID, len(citations))
	for i, c := range citations {
		ids[i] = c.ID
	}
	return ids, nil
}

// collectTransferredNames returns IDs of alternate names from merged person.
func (h *Handler) collectTransferredNames(ctx context.Context, mergedID uuid.UUID) ([]uuid.UUID, error) {
	names, err := h.readStore.GetPersonNames(ctx, h.branchID, mergedID)
	if err != nil {
		return nil, fmt.Errorf("getting person names: %w", err)
	}

	ids := make([]uuid.UUID, len(names))
	for i, n := range names {
		ids[i] = n.ID
	}
	return ids, nil
}

// collectTransferredEvents returns IDs of life events from merged person.
func (h *Handler) collectTransferredEvents(ctx context.Context, mergedID uuid.UUID) ([]uuid.UUID, error) {
	events, err := h.readStore.ListEventsForPerson(ctx, h.branchID, mergedID)
	if err != nil {
		return nil, fmt.Errorf("listing events for person: %w", err)
	}

	ids := make([]uuid.UUID, len(events))
	for i, e := range events {
		ids[i] = e.ID
	}
	return ids, nil
}

// collectTransferredMedia returns IDs of media from merged person.
func (h *Handler) collectTransferredMedia(ctx context.Context, mergedID uuid.UUID) ([]uuid.UUID, error) {
	media, _, err := h.readStore.ListMediaForEntity(ctx, "person", mergedID, repository.ListOptions{Limit: 10000, BranchID: h.branchID})
	if err != nil {
		return nil, fmt.Errorf("listing media for person: %w", err)
	}

	ids := make([]uuid.UUID, len(media))
	for i, m := range media {
		ids[i] = m.ID
	}
	return ids, nil
}

// mergeMediaGroupWrites returns the writes that leave the survivor of a person
// merge one item per media group (#2044), and the items they drop. Since
// #1868 one file can be linked to several people, each with an item of one
// group; moving the merged person's item of a group the survivor already has
// would show the survivor the same file twice. Such an item is deleted
// (MediaDeleted) instead, the survivor's own item kept, in the merge's
// transaction. The kept item takes what the dropped one held that it lacks
// (carryWrites): its places and the tags on it (#2048). A dropped item that
// stores the file hands it on to the group's remaining items
// (mediaHandoffWrites), so every copy still shows it. When the dropped item
// is the merged person's shown profile photo and the survivor has none, the
// survivor's item of its group takes the mark, as the projection would have
// given them the moved item's (#1871).
//
// An item with a crop or media type of its own is moved as before, not
// dropped: those are each item's own and cannot be combined. On a branch, a
// merged person's item whose file main stores cannot be dropped
// (branchCannotDrop), so the survivor's item is dropped for it instead,
// unless that one is the survivor's profile photo; both are then kept.
//
// The kept item carries no write unless it takes something, so a delete of
// it, or a new link to either person, that lands between these reads and the
// merge's append is not caught; nor is an edit of a dropped item's tag, which
// is on the tag's own stream. An accepted narrow race, whose worst case is a
// duplicate item, a survivor left without the group's photo, or a carried tag
// without that edit.
func (h *Handler) mergeMediaGroupWrites(ctx context.Context, survivorID, mergedID uuid.UUID) ([]streamWrite, map[uuid.UUID]bool, error) {
	list := func(owner uuid.UUID) ([]repository.MediaReadModel, error) {
		return repository.ListAllOn(ctx, h.branchID, mediaPageSize, func(ctx context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
			return h.readStore.ListMediaForEntity(ctx, "person", owner, opts)
		})
	}
	survivorItems, err := list(survivorID)
	if err != nil {
		return nil, nil, fmt.Errorf("listing media of survivor %s: %w", survivorID, err)
	}
	kept := make(map[uuid.UUID]repository.MediaReadModel) // the item the survivor keeps of each group
	for _, m := range survivorItems {
		if m.GroupID == nil {
			continue
		}
		if _, seen := kept[*m.GroupID]; !seen {
			kept[*m.GroupID] = m
		}
	}
	if len(kept) == 0 {
		return nil, nil, nil
	}
	mergedItems, err := list(mergedID)
	if err != nil {
		return nil, nil, fmt.Errorf("listing media of merged person %s: %w", mergedID, err)
	}

	merge := personMergeIDs{survivor: survivorID, merged: mergedID}
	carried := make(map[uuid.UUID]*mergeCarry) // what each kept item takes in this merge
	var writes []streamWrite
	var removing []repository.MediaReadModel
	dropped := make(map[uuid.UUID]bool)
	for _, m := range mergedItems {
		if m.GroupID == nil {
			continue
		}
		heir, ok := kept[*m.GroupID]
		if !ok {
			continue
		}
		drop, keep, ok, err := h.mergedGroupPair(ctx, m, heir)
		if err != nil {
			return nil, nil, err
		}
		// A merged person can have two items of a group (an earlier merge
		// kept both for their crops). An item that already takes the other's
		// places and tags is kept, or they would go with it.
		if !ok || carried[drop.ID] != nil {
			continue
		}
		kept[*m.GroupID] = keep
		if carried[keep.ID] == nil {
			carried[keep.ID] = &mergeCarry{}
		}
		carry, err := h.carryWrites(ctx, drop, keep, merge, carried[keep.ID])
		if err != nil {
			return nil, nil, err
		}
		removing = append(removing, drop)
		dropped[drop.ID] = true
		writes = append(writes, streamWrite{
			streamID: drop.ID, streamType: "Media",
			events:          []domain.Event{domain.NewMediaDeleted(drop.ID, domain.MediaMergeDeleteReason)},
			expectedVersion: drop.Version,
		})
		for _, w := range carry {
			writes = addStreamEvents(writes, w)
		}
	}
	if len(removing) == 0 {
		return nil, nil, nil
	}
	handoff, err := h.mediaHandoffWrites(ctx, removing)
	if err != nil {
		return nil, nil, err
	}
	writes = joinWrites(writes, handoff)

	if writes, err = h.mergedPhotoWrites(ctx, survivorID, mergedID, kept, dropped, writes); err != nil {
		return nil, nil, err
	}
	return writes, dropped, nil
}

// mergedGroupPair picks which of the merged person's item m and the
// survivor's item heir of its group a merge drops, and which it keeps, or
// reports !ok when it keeps both (mergeMediaGroupWrites).
func (h *Handler) mergedGroupPair(ctx context.Context, m, heir repository.MediaReadModel) (drop, keep repository.MediaReadModel, ok bool, err error) {
	// The crop and media type are each item's own: UpdateMedia gives only
	// the title, description and private mark to the group.
	if m.MediaType != heir.MediaType || !sameCrop(m, heir) {
		return drop, keep, false, nil
	}
	cannot, err := h.branchCannotDrop(ctx, m.ID)
	if err != nil {
		return drop, keep, false, err
	}
	if !cannot {
		return m, heir, true, nil
	}
	// On a branch, main's item storing the file stays and the survivor's
	// copy goes, unless that copy is their profile photo (#2048).
	if heir.ProfilePhoto {
		return drop, keep, false, nil
	}
	if cannot, err = h.branchCannotDrop(ctx, heir.ID); err != nil || cannot {
		return drop, keep, false, err
	}
	return heir, m, true, nil
}

// personMergeIDs names the two people of a person merge.
type personMergeIDs struct{ survivor, merged uuid.UUID }

// person returns the person id names once the merge is projected: the
// survivor for the merged person, as the projection relinks them.
func (p personMergeIDs) person(id *uuid.UUID) *uuid.UUID {
	if id != nil && *id == p.merged {
		return &p.survivor
	}
	return id
}

// place returns place as the merge's projection leaves it: a link under the
// merged person's own birth or death is under the survivor's (mergedOwnFact).
func (p personMergeIDs) place(place domain.MediaPlace) domain.MediaPlace {
	place.FactID = p.person(place.FactID)
	return place
}

// mergeCarry is what a person merge already gives one kept item, so a second
// item dropped into it is compared against that as well as what it holds.
type mergeCarry struct {
	places []domain.MediaPlace
	tags   []domain.MediaTag
}

// carryWrites returns the writes that give keep, the item a person merge
// keeps of a media group, what drop, the one it deletes, held that keep lacks
// (#2048), compared as the merge's projection leaves them: drop's places, as
// more places (domain.MediaAddPlacesChange), and the tags on drop, created
// anew on keep, except one naming a person keep has a tag of, or an unknown
// face whose box keep has. Drop's own tags go with it (projectMediaDeleted).
// What keep takes from earlier drops in this merge (pending) counts as held,
// and what it takes from drop is added to pending.
func (h *Handler) carryWrites(ctx context.Context, drop, keep repository.MediaReadModel, merge personMergeIDs, pending *mergeCarry) ([]streamWrite, error) {
	var writes []streamWrite
	keepPlaces := make([]domain.MediaPlace, 0, len(keep.MorePlaces)+1+len(pending.places))
	for _, place := range keep.Places() {
		keepPlaces = append(keepPlaces, merge.place(place))
	}
	keepPlaces = append(keepPlaces, pending.places...)
	var places []domain.MediaPlace
	for _, place := range drop.Places() {
		place = merge.place(place)
		if !slices.ContainsFunc(keepPlaces, place.Equal) && !slices.ContainsFunc(places, place.Equal) {
			places = append(places, place)
		}
	}
	pending.places = append(pending.places, places...)
	if len(places) > 0 {
		writes = append(writes, streamWrite{
			streamID: keep.ID, streamType: "Media",
			events:          []domain.Event{domain.NewMediaUpdated(keep.ID, map[string]any{domain.MediaAddPlacesChange: places})},
			expectedVersion: keep.Version,
		})
	}

	keepTags, err := h.readStore.ListMediaTagsForMedia(ctx, h.branchID, keep.ID)
	if err != nil {
		return nil, fmt.Errorf("listing tags of media %s: %w", keep.ID, err)
	}
	dropTags, err := h.readStore.ListMediaTagsForMedia(ctx, h.branchID, drop.ID)
	if err != nil {
		return nil, fmt.Errorf("listing tags of media %s: %w", drop.ID, err)
	}
	have := make([]domain.MediaTag, 0, len(keepTags)+len(pending.tags)+len(dropTags))
	have = append(have, pending.tags...)
	for _, t := range keepTags {
		have = append(have, domain.MediaTag{PersonID: merge.person(t.PersonID), Left: t.Left, Top: t.Top, Width: t.Width, Height: t.Height})
	}
	for _, t := range dropTags {
		tag := domain.NewMediaTag(keep.ID, merge.person(t.PersonID), t.Left, t.Top, t.Width, t.Height)
		if slices.ContainsFunc(have, tag.SameAs) {
			continue
		}
		have = append(have, *tag)
		pending.tags = append(pending.tags, *tag)
		writes = append(writes, streamWrite{
			streamID: tag.ID, streamType: mediaTagStream,
			events: []domain.Event{domain.NewMediaTagCreated(tag)}, expectedVersion: -1,
		})
	}
	return writes, nil
}

// sameCrop reports whether two media items have the same crop box.
func sameCrop(a, b repository.MediaReadModel) bool {
	same := func(x, y *int) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	return same(a.CropLeft, b.CropLeft) && same(a.CropTop, b.CropTop) &&
		same(a.CropWidth, b.CropWidth) && same(a.CropHeight, b.CropHeight)
}

// addStreamEvents adds w to writes, onto the write already on its stream if
// there is one, so each stream has one write. That write expects the older of
// the two versions: a stream that changed between the reads they come from has
// moved past it, and the command conflicts.
func addStreamEvents(writes []streamWrite, w streamWrite) []streamWrite {
	if i := slices.IndexFunc(writes, func(o streamWrite) bool { return o.streamID == w.streamID }); i >= 0 {
		writes[i].events = append(writes[i].events, w.events...)
		writes[i].expectedVersion = min(writes[i].expectedVersion, w.expectedVersion)
		return writes
	}
	return append(writes, w)
}

// joinWrites adds each of more to writes (addStreamEvents). A check-only write
// of a stream writes already names adds no write: that write checks it.
func joinWrites(writes, more []streamWrite) []streamWrite {
	for _, w := range more {
		writes = addStreamEvents(writes, w)
	}
	return writes
}

// branchCannotDrop reports whether a merge on a branch must keep the item id
// rather than drop it: main's item stores its file. A branch cannot hand a
// file on, and a merge of the branch would refuse to replay the delete of
// main's item storing it (collectMediaFileBlockers). Main can drop any item.
func (h *Handler) branchCannotDrop(ctx context.Context, id uuid.UUID) (bool, error) {
	if h.branchID.IsMain() {
		return false, nil
	}
	onMain, err := h.readStore.GetMedia(ctx, domain.MainBranchID, id)
	if err != nil {
		return false, fmt.Errorf("getting media %s on main: %w", id, err)
	}
	return onMain != nil && onMain.HasContent, nil
}

// mergedPhotoWrites adds to writes the profile photo mark the item kept of a
// group takes when the merge drops the merged person's shown photo of that
// group and the survivor has none. A write already on the item's stream (a
// file handoff) carries the mark, one write per stream. Only the merged
// person's item can be a dropped photo here: a dropped survivor's item
// (mergedGroupPair's branch swap) is never their profile photo, and when the
// survivor has one no mark moves at all.
func (h *Handler) mergedPhotoWrites(ctx context.Context, survivorID, mergedID uuid.UUID, kept map[uuid.UUID]repository.MediaReadModel, dropped map[uuid.UUID]bool, writes []streamWrite) ([]streamWrite, error) {
	photos, err := h.readStore.ListProfilePhotos(ctx, h.branchID, []uuid.UUID{survivorID, mergedID})
	if err != nil {
		return nil, fmt.Errorf("listing profile photos of persons %s and %s: %w", survivorID, mergedID, err)
	}
	if slices.ContainsFunc(photos, func(m repository.MediaReadModel) bool { return m.EntityID == survivorID }) {
		return writes, nil
	}
	for _, photo := range photos {
		if !dropped[photo.ID] {
			continue
		}
		heir := kept[*photo.GroupID] // a dropped item's group has a kept item
		mark := domain.NewMediaUpdated(heir.ID, map[string]any{"profile_photo": true})
		writes = addStreamEvents(writes, streamWrite{streamID: heir.ID, streamType: "Media", events: []domain.Event{mark}, expectedVersion: heir.Version})
	}
	return writes, nil
}
