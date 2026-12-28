// Package query provides CQRS query services for the genealogy application.
package query

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// ErrInvalidVersion is returned when the target version is invalid.
var ErrInvalidVersion = errors.New("invalid version: must be positive and not exceed current version")

// ErrEntityDeleted is returned when trying to rollback a deleted entity.
var ErrEntityDeleted = errors.New("entity has been deleted")

// ErrNoEvents is returned when no events exist for an entity.
var ErrNoEvents = errors.New("no events found for entity")

// RollbackService provides query operations for rollback functionality.
type RollbackService struct {
	eventStore repository.EventStore
	readStore  repository.ReadModelStore
	redactor   changeRedactor
}

// NewRollbackService creates a new rollback query service. Its restore points
// are redacted for the principal on the context only when readStore is the
// privacy decorator itself (see NewHistoryService).
func NewRollbackService(eventStore repository.EventStore, readStore repository.ReadModelStore) *RollbackService {
	return &RollbackService{
		eventStore: eventStore,
		readStore:  readStore,
		redactor:   redactorFor(readStore),
	}
}

// RestorePoint represents a point in time to which an entity can be restored.
type RestorePoint struct {
	Version      int64     `json:"version"`
	Timestamp    time.Time `json:"timestamp"`
	Action       string    `json:"action"` // "created", "updated", "deleted", "linked", "unlinked", "merged", "restored"
	Summary      string    `json:"summary"`
	IsCurrent    bool      `json:"is_current"`
	IsRestorable bool      `json:"is_restorable"` // false for deleted or current version, or when a restore would be refused
}

// RestorePointsResult contains paginated restore points.
type RestorePointsResult struct {
	RestorePoints []RestorePoint `json:"restore_points"`
	TotalCount    int            `json:"total_count"`
	HasMore       bool           `json:"has_more"`
	Limit         int            `json:"limit"`
	Offset        int            `json:"offset"`
}

// EntityState represents the reconstructed state of an entity at a specific version.
type EntityState struct {
	EntityType string         `json:"entity_type"`
	EntityID   uuid.UUID      `json:"entity_id"`
	Version    int64          `json:"version"`
	IsDeleted  bool           `json:"is_deleted"`
	State      map[string]any `json:"state"`
}

// RollbackChanges represents the changes needed to rollback an entity.
type RollbackChanges struct {
	EntityType     string         `json:"entity_type"`
	EntityID       uuid.UUID      `json:"entity_id"`
	CurrentVersion int64          `json:"current_version"`
	TargetVersion  int64          `json:"target_version"`
	Changes        map[string]any `json:"changes"`       // field -> value to restore
	IsRecreation   bool           `json:"is_recreation"` // true if rolling back from deleted state
}

// GetRestorePoints returns a paginated list of restore points for an entity.
func (s *RollbackService) GetRestorePoints(ctx context.Context, entityType string, entityID uuid.UUID, limit, offset int) (*RestorePointsResult, error) {
	// Validate inputs
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	// A rollback is mainline-only, so only main's events are restore points.
	events, err := ReadMainStream(ctx, s.eventStore, entityID)
	if err != nil {
		return nil, err
	}

	totalCount := len(events)
	currentVersion := events[len(events)-1].Version
	// A deleted entity's restore points are the versions before its delete,
	// where a rollback restores it (IsRestorableDelete).
	restorable := !s.isDeletedEvent(events[len(events)-1].EventType)
	if !restorable {
		if restorable, err = IsRestorableDelete(events[len(events)-1]); err != nil {
			return nil, err
		}
		if restorable && entityType == "Media" {
			if restorable, err = s.mediaRestorable(ctx, events); err != nil {
				return nil, err
			}
		}
	}

	// Build restore points (newest first for display)
	allPoints := make([]RestorePoint, 0, len(events))
	for i := len(events) - 1; i >= 0; i-- {
		evt := events[i]
		action := s.eventTypeToAction(evt.EventType)
		summary := s.buildChangeSummary(evt)

		point := RestorePoint{
			Version:      evt.Version,
			Timestamp:    evt.Timestamp,
			Action:       action,
			Summary:      summary,
			IsCurrent:    evt.Version == currentVersion,
			IsRestorable: evt.Version != currentVersion && restorable && !s.isDeletedEvent(evt.EventType),
		}
		allPoints = append(allPoints, point)
	}

	// Apply pagination
	start := offset
	if start >= len(allPoints) {
		return s.redactor.restorePoints(ctx, historyEntityType(entityType), entityID, &RestorePointsResult{
			RestorePoints: []RestorePoint{},
			TotalCount:    totalCount,
			HasMore:       false,
			Limit:         limit,
			Offset:        offset,
		})
	}

	end := start + limit
	if end > len(allPoints) {
		end = len(allPoints)
	}

	// The entity types are stream types here ("Person"), the history's
	// vocabulary in the redactor (historyEntityType).
	return s.redactor.restorePoints(ctx, historyEntityType(entityType), entityID, &RestorePointsResult{
		RestorePoints: allPoints[start:end],
		TotalCount:    totalCount,
		HasMore:       end < len(allPoints),
		Limit:         limit,
		Offset:        offset,
	})
}

// ShownDeleted reports whether main has deleted the entity of the given stream
// type and the principal on the context may see its restore points, so a
// caller that does not find the entity can offer them.
func (s *RollbackService) ShownDeleted(ctx context.Context, entityType string, entityID uuid.UUID) (bool, error) {
	events, err := ReadMainStream(ctx, s.eventStore, entityID)
	if errors.Is(err, ErrNoEvents) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if events[len(events)-1].EventType != entityType+"Deleted" {
		return false, nil
	}
	points, err := s.GetRestorePoints(ctx, entityType, entityID, 1, 0)
	if err != nil {
		return false, err
	}
	return points.TotalCount > 0, nil
}

// historyEntityType is the history's entity type for a rollback's stream
// type: "Person" is "person", "HistoricalEvent" is "historical_event".
func historyEntityType(streamType string) string {
	if streamType == "HistoricalEvent" {
		return entityTypeHistoricalEvent
	}
	return strings.ToLower(streamType)
}

// ReadMainStream returns a stream's main events in version order, or
// ErrNoEvents when main has none. ReadStream interleaves every branch's.
func ReadMainStream(ctx context.Context, store repository.EventStore, streamID uuid.UUID) ([]repository.StoredEvent, error) {
	events, err := store.ReadStream(ctx, streamID)
	if err != nil && !errors.Is(err, repository.ErrStreamNotFound) {
		return nil, fmt.Errorf("reading event stream: %w", err)
	}
	var main []repository.StoredEvent
	for _, e := range events {
		if e.BranchID.IsMain() {
			main = append(main, e)
		}
	}
	if len(main) == 0 {
		return nil, ErrNoEvents
	}
	slices.SortFunc(main, func(a, b repository.StoredEvent) int { return cmp.Compare(a.Version, b.Version) })
	return main, nil
}

// GetStateAtVersion reconstructs the entity state at a specific version.
func (s *RollbackService) GetStateAtVersion(ctx context.Context, entityType string, entityID uuid.UUID, version int64) (*EntityState, error) {
	if version < 1 {
		return nil, ErrInvalidVersion
	}

	// A rollback is mainline-only, so only main's events count.
	events, err := ReadMainStream(ctx, s.eventStore, entityID)
	if err != nil {
		return nil, err
	}

	// Validate version
	maxVersion := events[len(events)-1].Version
	if version > maxVersion {
		return nil, ErrInvalidVersion
	}

	// Replay events up to target version
	state := make(map[string]any)
	var isDeleted bool

	for _, evt := range events {
		if evt.Version > version {
			break
		}

		isDeleted, err = s.applyEventToState(evt, state)
		if err != nil {
			return nil, fmt.Errorf("applying event: %w", err)
		}
	}

	return &EntityState{
		EntityType: entityType,
		EntityID:   entityID,
		Version:    version,
		IsDeleted:  isDeleted,
		State:      state,
	}, nil
}

// ComputeRollbackChanges computes the changes needed to rollback from current to target version.
func (s *RollbackService) ComputeRollbackChanges(ctx context.Context, entityType string, entityID uuid.UUID, targetVersion int64) (*RollbackChanges, error) {
	if targetVersion < 1 {
		return nil, ErrInvalidVersion
	}

	// A rollback is mainline-only, so only main's events count.
	events, err := ReadMainStream(ctx, s.eventStore, entityID)
	if err != nil {
		return nil, err
	}

	// Validate target version
	currentVersion := events[len(events)-1].Version
	if targetVersion > currentVersion {
		return nil, ErrInvalidVersion
	}
	if targetVersion == currentVersion {
		// Nothing to rollback
		return &RollbackChanges{
			EntityType:     entityType,
			EntityID:       entityID,
			CurrentVersion: currentVersion,
			TargetVersion:  targetVersion,
			Changes:        make(map[string]any),
		}, nil
	}

	// Check if current state is deleted
	isCurrentlyDeleted := s.isDeletedEvent(events[len(events)-1].EventType)

	// Get target state
	targetState, err := s.GetStateAtVersion(ctx, entityType, entityID, targetVersion)
	if err != nil {
		return nil, fmt.Errorf("getting target state: %w", err)
	}

	// Get current state
	currentState, err := s.GetStateAtVersion(ctx, entityType, entityID, currentVersion)
	if err != nil {
		return nil, fmt.Errorf("getting current state: %w", err)
	}

	if err := keepMergedNotes(events, targetVersion, targetState.State); err != nil {
		return nil, err
	}

	// Compute diff: what values from target state differ from current state
	changes := s.computeStateDiff(currentState.State, targetState.State)
	// A media item's owner is not rolled back: a restore gives it to the
	// person its merge left (#2077), and no update changes it. Nor are the
	// fields describing its file, which a rollback keeps (#1771): a restore
	// logs those of a file attached since the target.
	if entityType == "Media" {
		delete(changes, "entity_type")
		delete(changes, "entity_id")
		for _, field := range mediaContentFields {
			delete(changes, field)
		}
	}
	if err := keepBackfilledCoordinates(events, targetVersion, changes); err != nil {
		return nil, err
	}
	if mergedSince(events, targetVersion) {
		keepPrivacyMarks(changes, currentState.State, targetState.State)
	}

	return &RollbackChanges{
		EntityType:     entityType,
		EntityID:       entityID,
		CurrentVersion: currentVersion,
		TargetVersion:  targetVersion,
		Changes:        changes,
		IsRecreation:   isCurrentlyDeleted && !targetState.IsDeleted,
	}, nil
}

// keepBackfilledCoordinates stops a rollback to before an entity's backfill
// from clearing the coordinates it logged. They came from an import before
// #1225 and were already in the record at the target, only not in its log.
func keepBackfilledCoordinates(events []repository.StoredEvent, targetVersion int64, changes map[string]any) error {
	for _, evt := range events {
		if evt.EventType != "ImportedValuesBackfilled" {
			continue
		}
		if evt.Version <= targetVersion {
			return nil
		}
		decoded, err := evt.DecodeEvent()
		if err != nil {
			return fmt.Errorf("decoding backfill: %w", err)
		}
		backfilled := map[string]any{}
		if e, ok := decoded.(domain.ImportedValuesBackfilled); ok && e.EntityType == domain.BackfillPerson {
			setCoordinateState(backfilled, "birth_place", e.BirthPlaceLat, e.BirthPlaceLong)
			setCoordinateState(backfilled, "death_place", e.DeathPlaceLat, e.DeathPlaceLong)
		}
		for key := range backfilled {
			if v, ok := changes[key]; !ok || v != nil {
				continue
			}
			delete(changes, key)
			// A kept pair keeps its origin too, or it would read as imported.
			if prefix, isLat := strings.CutSuffix(key, "_lat"); isLat {
				if v, ok := changes[prefix+"_origin"]; ok && v == nil {
					delete(changes, prefix+"_origin")
				}
			}
		}
		return nil
	}
	return nil
}

// addMergedNotes adds a merge's birth and death notes to the survivor's, as
// the projection does: they are not resolved fields, so neither is lost (#1250),
// and each stays a note of its own (#1941).
func addMergedNotes(state map[string]any, e domain.PersonMerged) {
	for _, field := range []string{"birth_notes", "death_notes"} {
		merged, _ := e.MergedPersonSnapshot[field].(string)
		if merged == "" {
			continue
		}
		state[field] = domain.JoinNotes(stateString(state, field), merged)
	}
}

// keepMergedNotes stops a rollback to before a person merge from dropping the
// notes the merge added. The rollback does not undo the merge's transfers, so
// the target keeps them, as it keeps the privacy marks (keepPrivacyMarks).
func keepMergedNotes(events []repository.StoredEvent, targetVersion int64, target map[string]any) error {
	for _, evt := range events {
		if evt.Version <= targetVersion || evt.EventType != "PersonMerged" {
			continue
		}
		decoded, err := evt.DecodeEvent()
		if err != nil {
			return fmt.Errorf("decoding merge: %w", err)
		}
		if e, ok := decoded.(domain.PersonMerged); ok {
			addMergedNotes(target, e)
		}
	}
	return nil
}

// mergedSince reports whether a person merge comes after the target version.
func mergedSince(events []repository.StoredEvent, targetVersion int64) bool {
	for _, evt := range events {
		if evt.Version > targetVersion && evt.EventType == "PersonMerged" {
			return true
		}
	}
	return false
}

// keepPrivacyMarks stops a rollback across a person merge from lowering the
// privacy marks. The rollback does not undo the merge's transfers, so the
// survivor still holds what the merged person's record protected; it keeps
// the more protective of the current and target marks, as the merge did
// (ADR-008).
func keepPrivacyMarks(changes, current, target map[string]any) {
	currentRestriction := domain.Restriction(stateString(current, "restriction"))
	targetRestriction := domain.Restriction(stateString(target, "restriction"))
	if currentRestriction.IsPrivate() && !targetRestriction.IsPrivate() {
		if currentRestriction.WithPrivate(false) == targetRestriction {
			delete(changes, "restriction")
		} else {
			changes["restriction"] = string(targetRestriction.WithPrivate(true))
		}
	}

	currentOverride := domain.LivingOverride(stateString(current, "living_override"))
	targetOverride := domain.LivingOverride(stateString(target, "living_override"))
	if targetOverride.Protection() < currentOverride.Protection() {
		delete(changes, "living_override")
	}
}

// stateString returns a state field as a string, or "" when it is unset.
func stateString(state map[string]any, field string) string {
	s, _ := state[field].(string)
	return s
}

// setRestrictionState records a created record's restriction in the rollback
// state, so rolling back to it restores a private flag set at import.
func setRestrictionState(state map[string]any, r domain.Restriction) {
	if r != "" {
		state["restriction"] = string(r)
	}
}

// applyEventToState applies a single event to the state map and returns whether the entity is deleted.
func (s *RollbackService) applyEventToState(evt repository.StoredEvent, state map[string]any) (bool, error) {
	domainEvent, err := evt.DecodeEvent()
	if err != nil {
		return false, err
	}

	// A restore brings the record back as it stood before its delete, which
	// its created event's fields describe whole.
	if restored, ok := domainEvent.(domain.RestoredEvent); ok {
		clear(state)
		if family, ok := domainEvent.(domain.FamilyRestored); ok && len(family.Children) > 0 {
			children := make([]string, len(family.Children))
			for i, c := range family.Children {
				children[i] = c.PersonID.String()
			}
			state["children"] = children
		}
		domainEvent = restored.Created()
	}

	switch e := domainEvent.(type) {
	// Person events
	case domain.PersonCreated:
		state["id"] = e.PersonID.String()
		state["given_name"] = e.GivenName
		state["surname"] = e.Surname
		if e.Gender != "" {
			state["gender"] = string(e.Gender)
		}
		if e.BirthDate != nil {
			state["birth_date"] = e.BirthDate.String()
		}
		if e.BirthPlace != "" {
			state["birth_place"] = e.BirthPlace
		}
		if e.DeathDate != nil {
			state["death_date"] = e.DeathDate.String()
		}
		if e.DeathPlace != "" {
			state["death_place"] = e.DeathPlace
		}
		setCoordinateState(state, "birth_place", e.BirthPlaceLat, e.BirthPlaceLong)
		setCoordinateState(state, "death_place", e.DeathPlaceLat, e.DeathPlaceLong)
		setOriginState(state, "birth_place", e.BirthPlaceOrigin)
		setOriginState(state, "death_place", e.DeathPlaceOrigin)
		if e.Notes != "" {
			state["notes"] = e.Notes
		}
		// Imported, then editable (#1718), so a rollback restores them.
		if e.BirthNotes != "" {
			state["birth_notes"] = e.BirthNotes
		}
		if e.DeathNotes != "" {
			state["death_notes"] = e.DeathNotes
		}
		setRestrictionState(state, e.Restriction)
		if e.LivingOverride != "" {
			state["living_override"] = string(e.LivingOverride)
		}
		if e.ResearchStatus != "" {
			state["research_status"] = string(e.ResearchStatus)
		}
		return false, nil

	case domain.PersonUpdated:
		for field, value := range e.Changes {
			if value == nil {
				delete(state, field)
			} else {
				state[field] = normalizeValue(value)
			}
		}
		return false, nil

	case domain.PersonDeleted:
		// Mark as deleted but preserve state for potential restore
		return true, nil

	// A merge is on the survivor's stream and sets the fields it resolved,
	// the privacy marks among them, as an update would; nil clears a field,
	// as a coordinate pair the merge took empty from the merged person (#1799).
	case domain.PersonMerged:
		for field, value := range e.ResolvedFields {
			if value == nil {
				delete(state, field)
			} else {
				state[field] = normalizeValue(value)
			}
		}
		addMergedNotes(state, e)
		return false, nil

	// A primary name sets the person's given name and surname, as the
	// projection does (docs/CONVENTIONS.md "Person Name and Primary Name").
	case domain.NameAdded:
		if e.IsPrimary {
			state["given_name"] = e.GivenName
			state["surname"] = e.Surname
		}
		return false, nil

	case domain.NameUpdated:
		if e.IsPrimary {
			state["given_name"] = e.GivenName
			state["surname"] = e.Surname
		}
		return false, nil

	// Family events
	case domain.FamilyCreated:
		state["id"] = e.FamilyID.String()
		setRestrictionState(state, e.Restriction)
		if e.Partner1ID != nil {
			state["partner1_id"] = e.Partner1ID.String()
		}
		if e.Partner2ID != nil {
			state["partner2_id"] = e.Partner2ID.String()
		}
		if e.RelationshipType != "" {
			state["relationship_type"] = string(e.RelationshipType)
		}
		if e.MarriageDate != nil {
			state["marriage_date"] = e.MarriageDate.String()
		}
		if e.MarriagePlace != "" {
			state["marriage_place"] = e.MarriagePlace
		}
		setCoordinateState(state, "marriage_place", e.MarriagePlaceLat, e.MarriagePlaceLong)
		setOriginState(state, "marriage_place", e.MarriagePlaceOrigin)
		return false, nil

	case domain.FamilyUpdated:
		for field, value := range e.Changes {
			if value == nil {
				delete(state, field)
			} else {
				state[field] = normalizeValue(value)
			}
		}
		return false, nil

	case domain.FamilyDeleted:
		return true, nil

	case domain.ChildLinkedToFamily:
		// Track children as a list
		children, ok := state["children"].([]string)
		if !ok {
			children = []string{}
		}
		children = append(children, e.PersonID.String())
		state["children"] = children
		return false, nil

	case domain.ChildUnlinkedFromFamily:
		children, ok := state["children"].([]string)
		if ok {
			newChildren := make([]string, 0, len(children))
			for _, c := range children {
				if c != e.PersonID.String() {
					newChildren = append(newChildren, c)
				}
			}
			state["children"] = newChildren
		}
		return false, nil

	// Source events
	case domain.SourceCreated:
		state["id"] = e.SourceID.String()
		setRestrictionState(state, e.Restriction)
		state["title"] = e.Title
		if e.SourceType != "" {
			state["source_type"] = string(e.SourceType)
		}
		if e.Author != "" {
			state["author"] = e.Author
		}
		if e.Publisher != "" {
			state["publisher"] = e.Publisher
		}
		if e.PublishDate != nil {
			state["publish_date"] = e.PublishDate.String()
		}
		if e.URL != "" {
			state["url"] = e.URL
		}
		if e.RepositoryName != "" {
			state["repository_name"] = e.RepositoryName
		}
		if e.CollectionName != "" {
			state["collection_name"] = e.CollectionName
		}
		if e.CallNumber != "" {
			state["call_number"] = e.CallNumber
		}
		if e.Notes != "" {
			state["notes"] = e.Notes
		}
		return false, nil

	case domain.SourceUpdated:
		for field, value := range e.Changes {
			if value == nil {
				delete(state, field)
			} else {
				state[field] = normalizeValue(value)
			}
		}
		return false, nil

	case domain.SourceDeleted:
		return true, nil

	// A repository is not rolled back, but a refusal names one that is gone.
	case domain.RepositoryCreated:
		state["name"] = e.Name
		return false, nil

	case domain.RepositoryUpdated:
		for field, value := range e.Changes {
			if value == nil {
				delete(state, field)
			} else {
				state[field] = normalizeValue(value)
			}
		}
		return false, nil

	case domain.RepositoryDeleted:
		return true, nil

	// Historical event events (#1893)
	case domain.HistoricalEventCreated:
		state["name"] = e.Name
		state["start_year"] = e.StartYear
		if e.EndYear != nil {
			state["end_year"] = *e.EndYear
		}
		state["category"] = string(e.Category)
		if len(e.Countries) > 0 {
			state["countries"] = e.Countries
		}
		if len(e.Citations) > 0 {
			state["citations"] = e.Citations
		}
		return false, nil

	case domain.HistoricalEventUpdated:
		for field, value := range e.Changes {
			if value == nil {
				delete(state, field)
			} else {
				state[field] = normalizeValue(value)
			}
		}
		return false, nil

	case domain.HistoricalEventDeleted:
		return true, nil

	// Citation events
	case domain.CitationCreated:
		state["id"] = e.CitationID.String()
		setRestrictionState(state, e.Restriction)
		state["source_id"] = e.SourceID.String()
		state["fact_type"] = string(e.FactType)
		state["fact_owner_id"] = e.FactOwnerID.String()
		if e.FactID != nil {
			state["fact_id"] = e.FactID.String()
		}
		if e.Page != "" {
			state["page"] = e.Page
		}
		if e.Volume != "" {
			state["volume"] = e.Volume
		}
		if e.SourceQuality != "" {
			state["source_quality"] = string(e.SourceQuality)
		}
		if e.InformantType != "" {
			state["informant_type"] = string(e.InformantType)
		}
		if e.EvidenceType != "" {
			state["evidence_type"] = string(e.EvidenceType)
		}
		if e.QuotedText != "" {
			state["quoted_text"] = e.QuotedText
		}
		if e.EntryDate != "" {
			state["entry_date"] = e.EntryDate
		}
		if e.Analysis != "" {
			state["analysis"] = e.Analysis
		}
		if e.TemplateID != "" {
			state["template_id"] = e.TemplateID
		}
		if len(e.Fields) > 0 {
			state["fields"] = e.Fields
		}
		return false, nil

	case domain.CitationUpdated:
		for field, value := range e.Changes {
			if value == nil {
				delete(state, field)
			} else {
				state[field] = normalizeValue(value)
			}
		}
		return false, nil

	case domain.CitationDeleted:
		return true, nil

	// Media events
	case domain.MediaCreated:
		setMediaCreatedState(state, e)
		return false, nil

	case domain.MediaUpdated:
		for field, value := range e.Changes {
			// The group a link starts is not rolled back (#1868): the copies
			// in it stay linked to the item. Nor is a life event delete's move
			// of the item's places onto the owner's record (#1945): it follows
			// the delete of an event on another stream, which rolling the item
			// back does not undo, so it is not the item's to reverse. Nor are
			// the places a person merge gave it from the copy it dropped
			// (#2048): that copy is gone, so taking them off would lose them.
			// Nor are the places a merge revert put back (#842), which no
			// rollback has a change for.
			if field == "group_id" || field == domain.MediaUnplaceFactChange || field == domain.MediaAddPlacesChange || field == domain.MediaPlacesChange {
				continue
			}
			if value == nil {
				delete(state, field)
			} else {
				state[field] = normalizeValue(value)
			}
		}
		return false, nil

	// A backfill logs a person's imported coordinates, which an update may
	// since have changed (#1604).
	case domain.ImportedValuesBackfilled:
		if e.EntityType == domain.BackfillPerson {
			setCoordinateState(state, "birth_place", e.BirthPlaceLat, e.BirthPlaceLong)
			setCoordinateState(state, "death_place", e.DeathPlaceLat, e.DeathPlaceLong)
		}
		return false, nil

	case domain.MediaContentAttached:
		// A rollback keeps an attached file, with its type, filename and size:
		// no command removes content (#1771).
		return false, nil

	case domain.MediaThumbnailRegenerated:
		// The thumbnail is no field: a rollback keeps the new one (#2029).
		return false, nil

	case domain.MediaDeleted:
		return true, nil

	default:
		// Unknown event type, skip
		return false, nil
	}
}

// setMediaCreatedState records the fields an item was created with.
func setMediaCreatedState(state map[string]any, e domain.MediaCreated) {
	state["id"] = e.MediaID.String()
	state["entity_type"] = e.EntityType
	state["entity_id"] = e.EntityID.String()
	state["title"] = e.Title
	if e.Description != "" {
		state["description"] = e.Description
	}
	if e.MimeType != "" {
		state["mime_type"] = e.MimeType
	}
	if e.MediaType != "" {
		state["media_type"] = string(e.MediaType)
	}
	if e.Filename != "" {
		state["filename"] = e.Filename
	}
	if e.FileSize > 0 {
		state["file_size"] = e.FileSize
	}
	if e.GedcomXref != "" {
		state["gedcom_xref"] = e.GedcomXref
	}
	setCropState(state, "crop_left", e.CropLeft)
	setCropState(state, "crop_top", e.CropTop)
	setCropState(state, "crop_width", e.CropWidth)
	setCropState(state, "crop_height", e.CropHeight)
	setRestrictionState(state, e.Restriction)
	if e.ProfilePhoto {
		state["profile_photo"] = true
	}
}

// setCoordinateState records a place's coordinate pair under the change keys
// an update writes (prefix+"_lat", prefix+"_long"), so a rollback restores or
// clears coordinates as it does any other field (#1604).
func setCoordinateState(state map[string]any, prefix string, lat, long *string) {
	for key, v := range map[string]*string{prefix + "_lat": lat, prefix + "_long": long} {
		if v != nil {
			state[key] = *v
		} else {
			delete(state, key)
		}
	}
}

// setOriginState records the origin a record was created with under the
// change key an update writes (prefix+"_origin", #1563). None is imported,
// which an update records as a clear, so it removes the key. A backfill does
// not set it: its pair is imported unless an update has since said otherwise.
func setOriginState(state map[string]any, prefix string, origin *domain.CoordinateOrigin) {
	if origin == nil {
		delete(state, prefix+"_origin")
		return
	}
	state[prefix+"_origin"] = origin.ChangeValue()
}

// setCropState records a crop field an imported item was created with (#1584).
func setCropState(state map[string]any, field string, crop *int) {
	if crop != nil {
		state[field] = *crop
	}
}

// normalizeValue converts values to string representation for consistent comparison.
func normalizeValue(v any) any {
	switch val := v.(type) {
	case uuid.UUID:
		return val.String()
	case *uuid.UUID:
		if val == nil {
			return nil
		}
		return val.String()
	case domain.GenDate:
		return val.String()
	case *domain.GenDate:
		if val == nil {
			return nil
		}
		return val.String()
	default:
		return v
	}
}

// computeStateDiff computes differences between current and target state.
// Returns a map of field -> target value for fields that differ.
func (s *RollbackService) computeStateDiff(current, target map[string]any) map[string]any {
	changes := make(map[string]any)

	// Check fields in target that differ from current
	for field, targetValue := range target {
		currentValue, exists := current[field]
		if !exists || !valuesEqual(currentValue, targetValue) {
			changes[field] = targetValue
		}
	}

	// Check fields in current that don't exist in target (need to be removed)
	for field := range current {
		if _, exists := target[field]; !exists {
			changes[field] = nil
		}
	}

	return changes
}

// valuesEqual compares two values for equality.
func valuesEqual(a, b any) bool {
	// Handle nil cases
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	// Convert to strings for comparison
	return fmt.Sprintf("%v", a) == fmt.Sprintf("%v", b)
}

// eventTypeToAction maps event types to user-friendly action names.
func (s *RollbackService) eventTypeToAction(eventType string) string {
	switch eventType {
	case "PersonCreated", "FamilyCreated", "SourceCreated", "CitationCreated", "MediaCreated", "HistoricalEventCreated":
		return "created"
	case "PersonUpdated", "FamilyUpdated", "SourceUpdated", "CitationUpdated", "MediaUpdated", "MediaContentAttached", "MediaThumbnailRegenerated", "HistoricalEventUpdated",
		"NameAdded", "NameUpdated", "NameRemoved",
		"BrickWallSet", "BrickWallResolved", "BrickWallBackfilled", "ImportedValuesBackfilled":
		return "updated"
	case "PersonDeleted", "FamilyDeleted", "SourceDeleted", "CitationDeleted", "MediaDeleted", "HistoricalEventDeleted":
		return "deleted"
	case "ChildLinkedToFamily":
		return "linked"
	case "ChildUnlinkedFromFamily":
		return "unlinked"
	case "PersonMerged":
		return actionMerged
	case "PersonRestored", "FamilyRestored", "SourceRestored", "CitationRestored", "MediaRestored":
		return actionRestored
	default:
		return "unknown"
	}
}

// IsRestorableDelete reports whether evt is a delete a rollback can undo: that
// of a person, family, source or citation (#1613), or the MediaDeleted of an
// item a person merge dropped (#2077).
func IsRestorableDelete(evt repository.StoredEvent) (bool, error) {
	switch evt.EventType {
	case "PersonDeleted", "FamilyDeleted", "SourceDeleted", "CitationDeleted":
		return true, nil
	case "MediaDeleted":
	default:
		return false, nil
	}
	decoded, err := evt.DecodeEvent()
	if err != nil {
		return false, fmt.Errorf("decoding delete: %w", err)
	}
	deleted, ok := decoded.(domain.MediaDeleted)
	return ok && deleted.Reason == domain.MediaMergeDeleteReason, nil
}

// mediaRestorable reports whether main still has what restoring a media item
// a person merge dropped needs: the person its owner is now, and an item of
// its group, which holds its file. events are the item's own. A rollback
// checks both again, against the log (command.ErrRestoreOwnerMissing,
// command.ErrRestoreGroupGone).
func (s *RollbackService) mediaRestorable(ctx context.Context, events []repository.StoredEvent) (bool, error) {
	var item domain.MediaCreated
	for _, evt := range events {
		decoded, err := evt.DecodeEvent()
		if err != nil {
			return false, fmt.Errorf("decoding %s: %w", evt.EventType, err)
		}
		switch e := decoded.(type) {
		case domain.MediaCreated:
			item = e
		case domain.MediaRestored:
			item = e.MediaCreated
		case domain.MediaUpdated:
			// Linking an item that had no group starts one (#1868).
			if value, ok := e.Changes["group_id"].(string); ok {
				group, err := uuid.Parse(value)
				if err != nil {
					return false, fmt.Errorf("reading group of media %s: %w", e.MediaID, err)
				}
				item.GroupID = &group
			}
		}
	}
	if item.EntityType != "person" || item.GroupID == nil {
		return false, nil
	}
	group, err := s.readStore.ListMediaInGroup(ctx, domain.MainBranchID, *item.GroupID)
	if err != nil {
		return false, fmt.Errorf("listing media group: %w", err)
	}
	if len(group) == 0 {
		return false, nil
	}
	merges, err := MergedInto(ctx, s.eventStore)
	if err != nil {
		return false, err
	}
	owner, err := LivePerson(ctx, s.readStore, merges, &item.EntityID)
	return owner != nil, err
}

// isDeletedEvent checks if an event type represents deletion.
func (s *RollbackService) isDeletedEvent(eventType string) bool {
	return strings.HasSuffix(eventType, "Deleted")
}

// buildChangeSummary creates a human-readable summary of what changed in an event.
func (s *RollbackService) buildChangeSummary(evt repository.StoredEvent) string {
	domainEvent, err := evt.DecodeEvent()
	if err != nil {
		return "unknown change"
	}

	switch e := domainEvent.(type) {
	case domain.RestoredEvent:
		return "restored"
	case domain.PersonCreated, domain.PersonUpdated, domain.PersonDeleted, domain.PersonMerged,
		domain.NameAdded, domain.NameUpdated, domain.NameRemoved,
		domain.BrickWallSet, domain.BrickWallResolved, domain.BrickWallBackfilled:
		return s.personChangeSummary(evt, domainEvent)
	case domain.ImportedValuesBackfilled:
		return "recorded values from an earlier import"

	case domain.FamilyCreated:
		return "created family"
	case domain.FamilyUpdated:
		return s.summarizeChanges("updated", e.Changes)
	case domain.FamilyDeleted:
		return "deleted"
	case domain.ChildLinkedToFamily:
		return fmt.Sprintf("linked child %s", e.PersonID.String()[:8])
	case domain.ChildUnlinkedFromFamily:
		return fmt.Sprintf("unlinked child %s", e.PersonID.String()[:8])

	case domain.SourceCreated:
		return fmt.Sprintf("created source: %s", truncate(e.Title, 40))
	case domain.SourceUpdated:
		return s.summarizeChanges("updated", e.Changes)
	case domain.SourceDeleted:
		return "deleted"

	case domain.HistoricalEventCreated:
		return fmt.Sprintf("created historical event: %s", truncate(e.Name, 40))
	case domain.HistoricalEventUpdated:
		return s.summarizeChanges("updated", e.Changes)
	case domain.HistoricalEventDeleted:
		return "deleted"

	case domain.CitationCreated:
		return fmt.Sprintf("created citation for %s", e.FactType)
	case domain.CitationUpdated:
		return s.summarizeChanges("updated", e.Changes)
	case domain.CitationDeleted:
		return "deleted"

	case domain.MediaCreated, domain.MediaUpdated, domain.MediaContentAttached, domain.MediaThumbnailRegenerated, domain.MediaDeleted:
		return s.mediaChangeSummary(domainEvent)

	default:
		return "unknown change"
	}
}

// mediaChangeSummary is buildChangeSummary for the events of a media item.
func (s *RollbackService) mediaChangeSummary(domainEvent domain.Event) string {
	switch e := domainEvent.(type) {
	case domain.MediaCreated:
		if name := cmp.Or(e.Title, e.Filename); name != "" {
			return fmt.Sprintf("added media: %s", truncate(name, 40))
		}
		return "added media"
	case domain.MediaUpdated:
		fields := make(map[string]any, len(e.Changes))
		for field, value := range e.Changes {
			switch field {
			case "group_id":
				// A link, a restore or an owner's delete records the group, no
				// field of the item's.
			case domain.MediaUnplaceFactChange, domain.MediaAddPlacesChange, domain.MediaPlacesChange:
				fields["places"] = value
			default:
				fields[field] = value
			}
		}
		if len(fields) == 0 {
			return "updated linked copies"
		}
		return s.summarizeChanges("updated", fields)
	case domain.MediaContentAttached:
		return "attached a file"
	case domain.MediaThumbnailRegenerated:
		return "regenerated the thumbnail"
	case domain.MediaDeleted:
		if e.Reason == domain.MediaMergeDeleteReason {
			return "removed by merging two people"
		}
		return "deleted"
	default:
		return "unknown change"
	}
}

// personChangeSummary is buildChangeSummary for the events only a person's
// stream holds. domainEvent is evt decoded.
func (s *RollbackService) personChangeSummary(evt repository.StoredEvent, domainEvent domain.Event) string {
	switch e := domainEvent.(type) {
	case domain.PersonCreated:
		return fmt.Sprintf("created %s %s", e.GivenName, e.Surname)
	case domain.PersonUpdated:
		return s.summarizeChanges("updated", e.Changes)
	case domain.PersonDeleted:
		if e.Reason != "" {
			return fmt.Sprintf("deleted: %s", e.Reason)
		}
		return "deleted"
	case domain.PersonMerged:
		return mergeSummary(mergedPersonName(e.MergedPersonSnapshot))
	case domain.NameAdded:
		return nameSummary("added", evt)
	case domain.NameUpdated:
		return nameSummary("updated", evt)
	case domain.NameRemoved:
		return "removed a name"
	// A brick wall's note is free text, so the summary leaves it out.
	case domain.BrickWallSet:
		return "marked as a brick wall"
	case domain.BrickWallResolved:
		return "resolved the brick wall"
	case domain.BrickWallBackfilled:
		return "recorded an earlier brick wall"
	default:
		return "unknown change"
	}
}

// mergeSummary summarizes a person merge on the survivor by the name of the
// person merged in.
func mergeSummary(name string) string {
	if name == "" {
		return "merged with another person"
	}
	return "merged with " + name
}

// nameSummary summarizes a NameAdded or NameUpdated by the name it carries.
func nameSummary(action string, evt repository.StoredEvent) string {
	if name := formatPersonNameFields(eventFields(&evt)); name != "" {
		return fmt.Sprintf("%s name %s", action, name)
	}
	return action + " a name"
}

// summarizeChanges creates a summary of field changes.
func (s *RollbackService) summarizeChanges(action string, changes map[string]any) string {
	if len(changes) == 0 {
		return action
	}

	fields := make([]string, 0, len(changes))
	for field := range changes {
		fields = append(fields, field)
	}
	sort.Strings(fields)

	if len(fields) <= 3 {
		return fmt.Sprintf("%s %s", action, strings.Join(fields, ", "))
	}
	return fmt.Sprintf("%s %s and %d more", action, strings.Join(fields[:3], ", "), len(fields)-3)
}

// truncate shortens a string to maxLen characters, cutting at a character.
func truncate(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen-3]) + "..."
}
