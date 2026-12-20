package command

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/historicalevent"
	"github.com/cacack/my-family/internal/repository"
)

// Historical-event errors (#1893).
var (
	ErrHistoricalEventNotFound = errors.New("historical event not found")
)

// historicalEventStreamType is the stream type of user-entered historical
// events and of the streams that record a bundled one hidden.
const historicalEventStreamType = "HistoricalEvent"

// CreateHistoricalEventInput is a historical event a user enters (#1893).
type CreateHistoricalEventInput struct {
	Name      string
	StartYear int
	EndYear   *int
	Category  domain.HistoricalEventCategory
	Countries []string
	Citations []string
}

// CreateHistoricalEventResult is the created event's ID and version.
type CreateHistoricalEventResult struct {
	ID      uuid.UUID
	Version int64
}

// CreateHistoricalEvent creates a user-entered historical event. Main-only.
func (h *Handler) CreateHistoricalEvent(ctx context.Context, input CreateHistoricalEventInput) (*CreateHistoricalEventResult, error) {
	event := domain.NewHistoricalEvent(strings.TrimSpace(input.Name), input.StartYear, input.Category)
	event.EndYear = input.EndYear
	event.Countries = trimAll(input.Countries)
	event.Citations = trimAll(input.Citations)
	if err := event.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	version, err := h.execute(ctx, event.ID.String(), historicalEventStreamType, []domain.Event{domain.NewHistoricalEventCreated(event)}, -1)
	if err != nil {
		return nil, fmt.Errorf("executing create historical event command: %w", err)
	}
	return &CreateHistoricalEventResult{ID: event.ID, Version: version}, nil
}

// UpdateHistoricalEventInput changes a user-entered historical event. A nil
// required field, or an omitted Patch, leaves it unchanged; clearing EndYear
// makes it a single year.
type UpdateHistoricalEventInput struct {
	ID        uuid.UUID
	Name      *string
	StartYear *int
	EndYear   Patch[int]
	Category  *domain.HistoricalEventCategory
	Countries Patch[[]string]
	Citations Patch[[]string]
	Version   int64
}

// UpdateHistoricalEventResult is the event's version after the update.
type UpdateHistoricalEventResult struct {
	Version int64
}

// UpdateHistoricalEvent updates a user-entered historical event, validating
// the event as it will be. Only the fields that change are recorded.
func (h *Handler) UpdateHistoricalEvent(ctx context.Context, input UpdateHistoricalEventInput) (*UpdateHistoricalEventResult, error) {
	current, err := h.currentHistoricalEvent(ctx, input.ID, input.Version)
	if err != nil {
		return nil, err
	}
	next := domain.HistoricalEvent{
		ID: current.ID, Name: current.Name, StartYear: current.StartYear, EndYear: current.EndYear,
		Category: current.Category, Countries: current.Countries, Citations: current.Citations,
	}
	changes := make(map[string]any)
	if input.Name != nil && strings.TrimSpace(*input.Name) != current.Name {
		next.Name = strings.TrimSpace(*input.Name)
		changes["name"] = next.Name
	}
	if input.StartYear != nil && *input.StartYear != current.StartYear {
		next.StartYear = *input.StartYear
		changes["start_year"] = next.StartYear
	}
	recordOptionalChange(changes, "end_year", input.EndYear, current.EndYear)
	if _, ok := changes["end_year"]; ok {
		next.EndYear = nil
		if end, ok := input.EndYear.Value(); ok {
			next.EndYear = &end
		}
	}
	if input.Category != nil && *input.Category != current.Category {
		next.Category = *input.Category
		changes["category"] = string(next.Category)
	}
	recordListChange(changes, "countries", trimPatch(input.Countries), current.Countries)
	if v, ok := changes["countries"].([]string); ok {
		next.Countries = v
	}
	recordListChange(changes, "citations", trimPatch(input.Citations), current.Citations)
	if v, ok := changes["citations"].([]string); ok {
		next.Citations = v
	}
	if len(changes) == 0 {
		return &UpdateHistoricalEventResult{Version: current.Version}, nil
	}
	if err := next.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	version, err := h.execute(ctx, input.ID.String(), historicalEventStreamType, []domain.Event{domain.NewHistoricalEventUpdated(input.ID, changes)}, input.Version)
	if err != nil {
		return nil, fmt.Errorf("executing update historical event command: %w", err)
	}
	return &UpdateHistoricalEventResult{Version: version}, nil
}

// DeleteHistoricalEvent deletes a user-entered historical event.
func (h *Handler) DeleteHistoricalEvent(ctx context.Context, id uuid.UUID, version int64) error {
	if _, err := h.currentHistoricalEvent(ctx, id, version); err != nil {
		return err
	}
	if _, err := h.execute(ctx, id.String(), historicalEventStreamType, []domain.Event{domain.NewHistoricalEventDeleted(id, "")}, version); err != nil {
		return fmt.Errorf("executing delete historical event command: %w", err)
	}
	return nil
}

// currentHistoricalEvent returns the event with id when it is at version.
func (h *Handler) currentHistoricalEvent(ctx context.Context, id uuid.UUID, version int64) (*repository.HistoricalEventReadModel, error) {
	current, err := h.readStore.GetHistoricalEvent(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("getting historical event: %w", err)
	}
	if current == nil {
		return nil, ErrHistoricalEventNotFound
	}
	if current.Version != version {
		return nil, repository.ErrConcurrencyConflict
	}
	return current, nil
}

// SetBundledHistoricalEventHidden hides the bundled historical event with ID
// eventID for the tree, or shows it again (#1893). The bundled data is never
// changed. Setting the state it is already in appends nothing. An ID the
// bundled set does not hold is ErrHistoricalEventNotFound.
func (h *Handler) SetBundledHistoricalEventHidden(ctx context.Context, eventID string, hidden bool) error {
	set, err := historicalevent.Bundled()
	if err != nil {
		return err
	}
	bundled, ok := set.Event(eventID)
	if !ok {
		return ErrHistoricalEventNotFound
	}
	// The state and the version come from the stream, not the read model, so
	// a hide whose projection failed is not taken as never written.
	streamID := domain.BundledHistoricalEventStreamID(eventID)
	stored, err := h.eventStore.ReadStream(ctx, streamID)
	if err != nil && !errors.Is(err, repository.ErrStreamNotFound) {
		return fmt.Errorf("reading bundled historical event stream: %w", err)
	}
	isHidden, version := false, int64(-1)
	for _, e := range stored {
		if e.Version > version {
			isHidden, version = e.EventType == domain.BundledHistoricalEventHidden{}.EventType(), e.Version
		}
	}
	if isHidden == hidden {
		return nil
	}
	var event domain.Event = domain.NewBundledHistoricalEventShown(eventID, bundled.Name)
	if hidden {
		event = domain.NewBundledHistoricalEventHidden(eventID, bundled.Name)
	}
	if _, err := h.execute(ctx, streamID.String(), historicalEventStreamType, []domain.Event{event}, version); err != nil {
		return fmt.Errorf("executing set bundled historical event hidden command: %w", err)
	}
	return nil
}

// RollbackHistoricalEvent rolls a user-entered historical event back to a
// version with a compensating HistoricalEventUpdated.
func (h *Handler) RollbackHistoricalEvent(ctx context.Context, id uuid.UUID, targetVersion int64) (*RollbackResult, error) {
	return h.rollbackEntity(ctx, historicalEventStreamType, id, targetVersion, func(id uuid.UUID) (bool, error) {
		event, err := h.readStore.GetHistoricalEvent(ctx, id)
		return event == nil, err
	}, nil)
}

// trimAll returns values with surrounding space trimmed.
func trimAll(values []string) []string {
	if values == nil {
		return nil
	}
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = strings.TrimSpace(v)
	}
	return out
}

// trimPatch is trimAll over a list Patch.
func trimPatch(p Patch[[]string]) Patch[[]string] {
	if v, ok := p.Value(); ok {
		return Set(trimAll(v))
	}
	return p
}
