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

// Life event errors.
var (
	ErrLifeEventNotFound     = errors.New("life event not found")
	ErrLifeEventHasCitations = errors.New("life event has citations and cannot be deleted")
	ErrLifeEventHasEvidence  = errors.New("life event has evidence analyses, conflicts or proof summaries and cannot be deleted")
	// ErrLifeEventHasAssociations rejects deleting a life event an
	// association sits under (#1981).
	ErrLifeEventHasAssociations = errors.New("life event has associations and cannot be deleted")
)

// LifeEventCitedError names the citation that blocks deleting a life event,
// so the refusal can point to it (#1949). It unwraps to
// ErrLifeEventHasCitations.
type LifeEventCitedError struct {
	CitationID  uuid.UUID
	SourceID    uuid.UUID
	SourceTitle string
}

func (e *LifeEventCitedError) Error() string {
	if e.SourceTitle == "" {
		return fmt.Sprintf("%v: cited (citation %s)", ErrLifeEventHasCitations, e.CitationID)
	}
	return fmt.Sprintf("%v: cited from source %q (citation %s)", ErrLifeEventHasCitations, e.SourceTitle, e.CitationID)
}

func (e *LifeEventCitedError) Unwrap() error { return ErrLifeEventHasCitations }

// lifeEventStreamType is the stream type of a life event, as GEDCOM import
// gives it.
const lifeEventStreamType = "event"

// CreateLifeEventInput contains the data for creating a life event (#1360).
// Exactly one of PersonID and FamilyID names its owner.
type CreateLifeEventInput struct {
	PersonID    *uuid.UUID
	FamilyID    *uuid.UUID
	FactType    domain.FactType
	TypeDetail  string
	Date        string // as entered; see normalizeDateInput
	Place       string
	Description string
	Cause       string
	Age         string
	Notes       string
	// The place's coordinate pair in GEDCOM form, given together.
	PlaceLatitude  *string
	PlaceLongitude *string
}

// CreateLifeEventResult contains the result of creating a life event.
type CreateLifeEventResult struct {
	ID      uuid.UUID
	Version int64
}

// CreateLifeEvent creates a life event for a person or a family on the
// handler's branch scope. The fact type must be one its owner's life events
// can be entered as (domain.PersonLifeEventFactTypes,
// domain.FamilyLifeEventFactTypes).
func (h *Handler) CreateLifeEvent(ctx context.Context, input CreateLifeEventInput) (*CreateLifeEventResult, error) {
	if (input.PersonID == nil) == (input.FamilyID == nil) {
		return nil, fmt.Errorf("%w: owner: exactly one of person_id and family_id must be set", ErrInvalidInput)
	}

	var event *domain.LifeEvent
	if input.PersonID != nil {
		person, err := h.readStore.GetPerson(ctx, h.branchID, *input.PersonID)
		if err != nil {
			return nil, fmt.Errorf("getting person: %w", err)
		}
		if person == nil {
			return nil, ErrPersonNotFound
		}
		event = domain.NewLifeEvent(*input.PersonID, input.FactType)
	} else {
		family, err := h.readStore.GetFamily(ctx, h.branchID, *input.FamilyID)
		if err != nil {
			return nil, fmt.Errorf("getting family: %w", err)
		}
		if family == nil {
			return nil, ErrFamilyNotFound
		}
		event = domain.NewFamilyLifeEvent(*input.FamilyID, input.FactType)
	}
	if err := checkLifeEventFactType(event.IsPersonEvent(), input.FactType); err != nil {
		return nil, err
	}

	date, err := normalizeDateInput("date", input.Date)
	if err != nil {
		return nil, err
	}
	event.SetDate(date)
	event.Place = input.Place
	event.Description = input.Description
	event.Cause = input.Cause
	event.Age = input.Age
	if err := event.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	coordinates, err := CoordinatesPatch{Latitude: SetPtr(input.PlaceLatitude), Longitude: SetPtr(input.PlaceLongitude)}.
		validate(lifeEventPlaceNames, input.Place)
	if err != nil {
		return nil, err
	}

	// Coordinates, notes and TYPE are not LifeEvent fields; the importer sets
	// them on the created event the same way.
	created := domain.NewLifeEventCreatedFromModel(event)
	if lat, ok := coordinates.Latitude.Value(); ok {
		long, _ := coordinates.Longitude.Value()
		created.PlaceLat, created.PlaceLong = &lat, &long
	}
	created.Notes = input.Notes
	created.TypeDetail = input.TypeDetail

	version, err := h.execute(ctx, event.ID.String(), lifeEventStreamType, []domain.Event{created}, -1)
	if err != nil {
		return nil, fmt.Errorf("executing create life event command: %w", err)
	}
	return &CreateLifeEventResult{ID: event.ID, Version: version}, nil
}

// UpdateLifeEventInput contains the data for updating a life event. Its owner
// and fact type do not change.
type UpdateLifeEventInput struct {
	ID          uuid.UUID
	TypeDetail  Patch[string]
	Date        Patch[string]
	Place       Patch[string]
	Description Patch[string]
	Cause       Patch[string]
	Age         Patch[string]
	Notes       Patch[string]
	// The place's coordinate pair, set or cleared together. A pair left out
	// beside a place this update clears is cleared with it.
	PlaceLatitude  Patch[string]
	PlaceLongitude Patch[string]
	Version        int64 // Required for optimistic locking
}

// UpdateLifeEventResult contains the result of updating a life event.
type UpdateLifeEventResult struct {
	Version int64
}

// UpdateLifeEvent updates a life event on the handler's branch scope,
// recording only the fields that change.
func (h *Handler) UpdateLifeEvent(ctx context.Context, input UpdateLifeEventInput) (*UpdateLifeEventResult, error) {
	current, err := h.editableLifeEvent(ctx, input.ID, input.Version)
	if err != nil {
		return nil, err
	}

	changes := make(map[string]any)
	// test holds only the fields this update changes, so a stored value that
	// predates validation (an imported over-long place) cannot block an edit
	// to an unrelated field.
	test := domain.LifeEvent{ID: current.ID, FactType: current.FactType}
	test.PersonID, test.FamilyID = lifeEventOwner(current)

	date, dateChanged, err := changedDate("date", input.Date, current.DateRaw)
	if err != nil {
		return nil, err
	}
	if dateChanged {
		changes["date"] = date
		test.SetDate(date)
	}
	typeDetail, notes := current.TypeDetail, current.Notes
	recordChange(changes, "type_detail", input.TypeDetail, &typeDetail)
	recordChange(changes, "notes", keepSeparateNotes(input.Notes, current.Notes), &notes)
	place, description, cause, age := current.Place, current.Description, current.Cause, current.Age
	recordChange(changes, "place", input.Place, &place)
	recordChange(changes, "description", input.Description, &description)
	recordChange(changes, "cause", input.Cause, &cause)
	recordChange(changes, "age", input.Age, &age)
	if _, ok := changes["place"]; ok {
		test.Place = place
	}
	if _, ok := changes["description"]; ok {
		test.Description = description
	}
	if err := test.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	pair := CoordinatesPatch{Latitude: input.PlaceLatitude, Longitude: input.PlaceLongitude}
	if err := recordPlaceCoordinates(changes, lifeEventPlaceNames, current.Place, place, pair,
		placeCoordinates{Lat: current.PlaceLat, Long: current.PlaceLong}); err != nil {
		return nil, err
	}

	if len(changes) == 0 {
		return &UpdateLifeEventResult{Version: current.Version}, nil
	}

	event := domain.NewLifeEventUpdated(input.ID, changes)
	version, err := h.execute(ctx, input.ID.String(), lifeEventStreamType, []domain.Event{event}, input.Version)
	if err != nil {
		return nil, fmt.Errorf("executing update life event command: %w", err)
	}
	return &UpdateLifeEventResult{Version: version}, nil
}

// DeleteLifeEvent deletes a life event on the handler's branch scope.
//
// A birth, death or marriage row (a negative assertion such as NO BIRT, or a
// competing birth or death) can be deleted too, so an editor can remove an
// imported assertion that turns out to be wrong (#1951); the row holding the
// record's own detail (holdsRecordDetail) is refused with ErrInvalidInput, as
// it is changed on the record.
//
// A life event is refused when something names it by its fact_id, so no
// fact_id is left naming a deleted event: a citation with a
// LifeEventCitedError naming the first such citation, an evidence analysis,
// evidence conflict or proof summary with ErrLifeEventHasEvidence, and an
// association sitting under it with ErrLifeEventHasAssociations. One naming
// its fact type as a whole, with no fact_id, does not block it. A media item
// placed under the event is moved onto its owner's record in the same write
// (lifeEventMediaWrites, #1945), where a GEDCOM export already wrote its link.
func (h *Handler) DeleteLifeEvent(ctx context.Context, id uuid.UUID, version int64, reason string) error {
	current, err := h.lifeEventAt(ctx, id, version)
	if err != nil {
		return err
	}
	holds, err := h.holdsRecordDetail(ctx, current)
	if err != nil {
		return err
	}
	if holds {
		return fmt.Errorf("%w: the %s row holding its %s's record detail is changed on that record, not deleted as a life event", ErrInvalidInput, current.FactType, current.OwnerType)
	}

	citations, err := h.readStore.GetCitationsForFactInstance(ctx, h.branchID, current.FactType, current.OwnerID, id)
	if err != nil {
		return fmt.Errorf("getting citations for life event: %w", err)
	}
	for _, c := range citations {
		if c.FactID != nil && *c.FactID == id {
			return &LifeEventCitedError{CitationID: c.ID, SourceID: c.SourceID, SourceTitle: c.SourceTitle}
		}
	}
	if err := h.checkNoLifeEventEvidence(ctx, current, id); err != nil {
		return err
	}
	if err := h.checkNoLifeEventAssociations(ctx, current, id); err != nil {
		return err
	}

	mediaWrites, err := h.lifeEventMediaWrites(ctx, current, id)
	if err != nil {
		return err
	}
	write := streamWrite{
		streamID: id, streamType: lifeEventStreamType,
		events: []domain.Event{domain.NewLifeEventDeleted(id, reason)}, expectedVersion: version,
	}
	if _, err := h.executeStreams(ctx, append([]streamWrite{write}, mediaWrites...)...); err != nil {
		return fmt.Errorf("executing delete life event command: %w", err)
	}
	return nil
}

// lifeEventMediaWrites returns the writes that move each of the life event's
// owner's media items placed under the event id onto the owner's record
// (#1945): a MediaUpdated domain.MediaUnplaceFactChange naming the event, which
// the projection applies to the item's places as they stand then
// (domain.WithoutFactPlace), so a branch merge replays it onto main's places
// rather than restoring the branch's copy of them, and only once the event is
// gone there; a merge moves any item it leaves under the event
// (unplaceMergedLifeEventMedia, #2067). The item is kept; only the event it
// sat under goes.
func (h *Handler) lifeEventMediaWrites(ctx context.Context, current *repository.EventReadModel, id uuid.UUID) ([]streamWrite, error) {
	items, err := repository.ListAllOn(ctx, h.branchID, 500, func(ctx context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
		return h.readStore.ListMediaForEntity(ctx, current.OwnerType, current.OwnerID, opts)
	})
	if err != nil {
		return nil, fmt.Errorf("listing media of %s %s: %w", current.OwnerType, current.OwnerID, err)
	}
	var writes []streamWrite
	for _, item := range items {
		if _, moved := domain.WithoutFactPlace(item.Places(), id); !moved {
			continue
		}
		writes = append(writes, streamWrite{
			streamID: item.ID, streamType: "Media",
			events:          []domain.Event{domain.NewMediaUpdated(item.ID, map[string]any{domain.MediaUnplaceFactChange: id.String()})},
			expectedVersion: item.Version,
		})
	}
	return writes, nil
}

// checkNoLifeEventAssociations refuses a life event one of its owner's
// associations sits under, which export could no longer place (#1981).
func (h *Handler) checkNoLifeEventAssociations(ctx context.Context, current *repository.EventReadModel, id uuid.UUID) error {
	var associations []repository.AssociationReadModel
	var err error
	if current.OwnerType == "family" {
		associations, err = h.readStore.ListAssociationsForFamily(ctx, h.branchID, current.OwnerID)
	} else {
		associations, err = h.readStore.ListAssociationsForPerson(ctx, h.branchID, current.OwnerID)
	}
	if err != nil {
		return fmt.Errorf("getting associations for life event: %w", err)
	}
	for _, a := range associations {
		if a.FactID != nil && *a.FactID == id {
			return ErrLifeEventHasAssociations
		}
	}
	return nil
}

// checkNoLifeEventEvidence refuses with ErrLifeEventHasEvidence when an
// evidence analysis, evidence conflict or proof summary names the life event
// id by its fact_id.
func (h *Handler) checkNoLifeEventEvidence(ctx context.Context, current *repository.EventReadModel, id uuid.UUID) error {
	names := func(factID *uuid.UUID) bool { return factID != nil && *factID == id }
	analyses, err := h.readStore.GetAnalysesForFact(ctx, h.branchID, current.FactType, current.OwnerID)
	if err != nil {
		return fmt.Errorf("getting evidence analyses for life event: %w", err)
	}
	for _, a := range analyses {
		if names(a.FactID) {
			return ErrLifeEventHasEvidence
		}
	}
	conflicts, err := h.readStore.GetConflictsForSubject(ctx, h.branchID, current.OwnerID)
	if err != nil {
		return fmt.Errorf("getting evidence conflicts for life event: %w", err)
	}
	for _, c := range conflicts {
		if names(c.FactID) {
			return ErrLifeEventHasEvidence
		}
	}
	summaries, err := h.readStore.GetProofSummariesForFact(ctx, h.branchID, current.FactType, current.OwnerID)
	if err != nil {
		return fmt.Errorf("getting proof summaries for life event: %w", err)
	}
	for _, s := range summaries {
		if names(s.FactID) {
			return ErrLifeEventHasEvidence
		}
	}
	return nil
}

// lifeEventAt returns the life event id on the handler's branch scope at
// version, or ErrLifeEventNotFound or repository.ErrConcurrencyConflict. It
// does not check that the event can be changed as a life event; a write that
// changes it reads it through editableLifeEvent, which does.
func (h *Handler) lifeEventAt(ctx context.Context, id uuid.UUID, version int64) (*repository.EventReadModel, error) {
	current, err := h.readStore.GetEvent(ctx, h.branchID, id)
	if err != nil {
		return nil, fmt.Errorf("getting life event: %w", err)
	}
	if current == nil {
		return nil, ErrLifeEventNotFound
	}
	if current.Version != version {
		return nil, repository.ErrConcurrencyConflict
	}
	return current, nil
}

// editableLifeEvent returns the life event id at version (lifeEventAt) when
// it can be changed as a life event. A birth, death or marriage row cannot
// (checkLifeEventFactType's ErrInvalidInput, wrapped): the one holding its
// record's own detail is changed on that record, and any other can only be
// deleted (DeleteLifeEvent).
func (h *Handler) editableLifeEvent(ctx context.Context, id uuid.UUID, version int64) (*repository.EventReadModel, error) {
	current, err := h.lifeEventAt(ctx, id, version)
	if err != nil {
		return nil, err
	}
	checkErr := checkLifeEventFactType(current.OwnerType == "person", current.FactType)
	if checkErr == nil {
		return current, nil
	}
	holds, err := h.holdsRecordDetail(ctx, current)
	if err != nil {
		return nil, err
	}
	if holds {
		return nil, fmt.Errorf("%w: the %s row holding its %s's record detail is changed on that record, not as a life event", checkErr, current.FactType, current.OwnerType)
	}
	return nil, fmt.Errorf("%w: a %s row cannot be edited as a life event, only deleted", checkErr, current.FactType)
}

// holdsRecordDetail reports whether current holds the detail of its owner's
// record birth, death or marriage: it is marked so, or it is the death row an
// import made before #1721 left unmarked (repository.MarkLegacyDeathDetail,
// #2063), which is found among the person's life events.
func (h *Handler) holdsRecordDetail(ctx context.Context, current *repository.EventReadModel) (bool, error) {
	if current.HoldsRecordDetail || current.OwnerType != "person" || current.FactType != domain.FactPersonDeath {
		return current.HoldsRecordDetail, nil
	}
	person, err := h.readStore.GetPerson(ctx, h.branchID, current.OwnerID)
	if err != nil {
		return false, fmt.Errorf("getting person of life event: %w", err)
	}
	events, err := h.readStore.ListEventsForPerson(ctx, h.branchID, current.OwnerID)
	if err != nil {
		return false, fmt.Errorf("listing life events of person: %w", err)
	}
	repository.MarkLegacyDeathDetail(person, events)
	i := slices.IndexFunc(events, func(e repository.EventReadModel) bool { return e.ID == current.ID })
	return i >= 0 && events[i].HoldsRecordDetail, nil
}

// checkLifeEventFactType refuses a fact type a person's (or else a family's)
// life event cannot be entered as.
func checkLifeEventFactType(person bool, factType domain.FactType) error {
	accepted, owner := domain.FamilyLifeEventFactTypes(), "family"
	if person {
		accepted, owner = domain.PersonLifeEventFactTypes(), "person"
	}
	if !slices.Contains(accepted, factType) {
		return fmt.Errorf("%w: fact_type: %q is not a %s life event type", ErrInvalidInput, factType, owner)
	}
	return nil
}

// lifeEventOwner returns a stored life event's owner as the person and family
// IDs of a domain.LifeEvent.
func lifeEventOwner(e *repository.EventReadModel) (personID, familyID *uuid.UUID) {
	owner := e.OwnerID
	if e.OwnerType == "person" {
		return &owner, nil
	}
	return nil, &owner
}
