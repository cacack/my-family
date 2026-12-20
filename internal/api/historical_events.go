package api

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/historicalevent"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// historicalEventNotFound is the 404 body for a historical event.
var historicalEventNotFound = NotFoundJSONResponse{Code: "not_found", Message: "Historical event not found"}

// ListHistoricalEvents implements StrictServerInterface.
func (ss *StrictServer) ListHistoricalEvents(ctx context.Context, request ListHistoricalEventsRequestObject) (ListHistoricalEventsResponseObject, error) {
	from, to := math.MinInt, math.MaxInt
	if request.Params.From != nil {
		from = *request.Params.From
	}
	if request.Params.To != nil {
		to = *request.Params.To
	}
	if to < from {
		return ListHistoricalEvents400JSONResponse{BadRequestJSONResponse{Code: CodeValidation, Message: "to must not be before from"}}, nil
	}
	list, err := query.ListHistoricalEvents(ctx, ss.server.readStore, from, to)
	if err != nil {
		return nil, err
	}
	items := convertHistoricalEvents(list.Bundled, list.User)
	for i := range items {
		if list.Hidden[items[i].Id] {
			hidden := true
			items[i].Hidden = &hidden
		}
	}
	return ListHistoricalEvents200JSONResponse{Items: items, Total: len(items)}, nil
}

// GetPersonHistoricalEvents implements StrictServerInterface.
func (ss *StrictServer) GetPersonHistoricalEvents(ctx context.Context, request GetPersonHistoricalEventsRequestObject) (GetPersonHistoricalEventsResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	result, err := ss.server.personService.HistoricalEvents(ctx, branchScopeID(branch), request.Id, time.Now())
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetPersonHistoricalEvents404JSONResponse{NotFoundJSONResponse{Code: "not_found", Message: "Person not found"}}, nil
		}
		return nil, err
	}
	items := convertHistoricalEvents(result.Events, result.User)
	resp := GetPersonHistoricalEvents200JSONResponse{Items: items, Total: len(items)}
	if result.NoLifetime != "" {
		reason := PersonHistoricalEventsNoLifetimeReason(result.NoLifetime)
		resp.NoLifetimeReason = &reason
	} else {
		resp.Lifetime = &HistoricalLifetime{FromYear: result.Lifetime.From, ToYear: result.Lifetime.To}
	}
	return resp, nil
}

// CreateHistoricalEvent implements StrictServerInterface.
func (ss *StrictServer) CreateHistoricalEvent(ctx context.Context, request CreateHistoricalEventRequestObject) (CreateHistoricalEventResponseObject, error) {
	body := request.Body
	result, err := ss.server.commandHandler.CreateHistoricalEvent(ctx, command.CreateHistoricalEventInput{
		Name:      body.Name,
		StartYear: body.StartYear,
		EndYear:   body.EndYear,
		Category:  domain.HistoricalEventCategory(body.Category),
		Countries: derefSlice(body.Countries),
		Citations: derefSlice(body.Citations),
	})
	if err != nil {
		if errors.Is(err, command.ErrInvalidInput) {
			return CreateHistoricalEvent400JSONResponse{BadRequestJSONResponse{Code: CodeValidation, Message: err.Error()}}, nil
		}
		return nil, err
	}
	event, err := ss.server.readStore.GetHistoricalEvent(ctx, result.ID)
	if err != nil || event == nil {
		return nil, cmp.Or(err, errors.New("created historical event not found"))
	}
	return CreateHistoricalEvent201JSONResponse(convertUserHistoricalEvent(*event)), nil
}

// UpdateHistoricalEvent implements StrictServerInterface.
func (ss *StrictServer) UpdateHistoricalEvent(ctx context.Context, request UpdateHistoricalEventRequestObject) (UpdateHistoricalEventResponseObject, error) {
	body := request.Body
	input := command.UpdateHistoricalEventInput{
		ID:        request.Id,
		Name:      body.Name,
		StartYear: body.StartYear,
		EndYear:   patchOf(body.EndYear),
		Countries: patchOf(body.Countries),
		Citations: patchOf(body.Citations),
		Version:   body.Version,
	}
	if body.Category != nil {
		category := domain.HistoricalEventCategory(*body.Category)
		input.Category = &category
	}
	if _, err := ss.server.commandHandler.UpdateHistoricalEvent(ctx, input); err != nil {
		switch {
		case errors.Is(err, command.ErrHistoricalEventNotFound):
			return UpdateHistoricalEvent404JSONResponse{historicalEventNotFound}, nil
		case errors.Is(err, repository.ErrConcurrencyConflict):
			return UpdateHistoricalEvent409JSONResponse{ConflictJSONResponse{Code: CodeVersionConflict, Message: "Version conflict"}}, nil
		case errors.Is(err, command.ErrInvalidInput):
			return UpdateHistoricalEvent400JSONResponse{BadRequestJSONResponse{Code: CodeValidation, Message: err.Error()}}, nil
		}
		return nil, err
	}
	event, err := ss.server.readStore.GetHistoricalEvent(ctx, request.Id)
	if err != nil || event == nil {
		return nil, cmp.Or(err, errors.New("updated historical event not found"))
	}
	return UpdateHistoricalEvent200JSONResponse(convertUserHistoricalEvent(*event)), nil
}

// DeleteHistoricalEvent implements StrictServerInterface.
func (ss *StrictServer) DeleteHistoricalEvent(ctx context.Context, request DeleteHistoricalEventRequestObject) (DeleteHistoricalEventResponseObject, error) {
	if err := ss.server.commandHandler.DeleteHistoricalEvent(ctx, request.Id, request.Params.Version); err != nil {
		switch {
		case errors.Is(err, command.ErrHistoricalEventNotFound):
			return DeleteHistoricalEvent404JSONResponse{historicalEventNotFound}, nil
		case errors.Is(err, repository.ErrConcurrencyConflict):
			return DeleteHistoricalEvent409JSONResponse{ConflictJSONResponse{Code: CodeVersionConflict, Message: "Version conflict"}}, nil
		}
		return nil, err
	}
	return DeleteHistoricalEvent204Response{}, nil
}

// HideBundledHistoricalEvent implements StrictServerInterface.
func (ss *StrictServer) HideBundledHistoricalEvent(ctx context.Context, request HideBundledHistoricalEventRequestObject) (HideBundledHistoricalEventResponseObject, error) {
	if err := ss.server.commandHandler.SetBundledHistoricalEventHidden(ctx, request.EventId, true); err != nil {
		if errors.Is(err, command.ErrHistoricalEventNotFound) {
			return HideBundledHistoricalEvent404JSONResponse{historicalEventNotFound}, nil
		}
		return nil, err
	}
	return HideBundledHistoricalEvent204Response{}, nil
}

// ShowBundledHistoricalEvent implements StrictServerInterface.
func (ss *StrictServer) ShowBundledHistoricalEvent(ctx context.Context, request ShowBundledHistoricalEventRequestObject) (ShowBundledHistoricalEventResponseObject, error) {
	if err := ss.server.commandHandler.SetBundledHistoricalEventHidden(ctx, request.EventId, false); err != nil {
		if errors.Is(err, command.ErrHistoricalEventNotFound) {
			return ShowBundledHistoricalEvent404JSONResponse{historicalEventNotFound}, nil
		}
		return nil, err
	}
	return ShowBundledHistoricalEvent204Response{}, nil
}

// GetHistoricalEventRestorePoints implements StrictServerInterface.
func (ss *StrictServer) GetHistoricalEventRestorePoints(ctx context.Context, request GetHistoricalEventRestorePointsRequestObject) (GetHistoricalEventRestorePointsResponseObject, error) {
	// The restore points are read by stream ID alone, and a historical
	// event's history is public: an ID that is not a user event, such as a
	// protected person's, must not reach them.
	event, err := ss.server.readStore.GetHistoricalEvent(ctx, request.Id)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return GetHistoricalEventRestorePoints404JSONResponse{historicalEventNotFound}, nil
	}
	limit, offset := 20, 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}
	result, err := ss.server.rollbackService.GetRestorePoints(ctx, "HistoricalEvent", request.Id, limit, offset)
	if err != nil {
		if errors.Is(err, query.ErrNoEvents) {
			return GetHistoricalEventRestorePoints404JSONResponse{historicalEventNotFound}, nil
		}
		return nil, err
	}
	return GetHistoricalEventRestorePoints200JSONResponse(convertRestorePointsResult(result)), nil
}

// RollbackHistoricalEvent implements StrictServerInterface.
func (ss *StrictServer) RollbackHistoricalEvent(ctx context.Context, request RollbackHistoricalEventRequestObject) (RollbackHistoricalEventResponseObject, error) {
	result, err := ss.server.commandHandler.RollbackHistoricalEvent(ctx, request.Id, request.Body.TargetVersion)
	if err != nil {
		return handleRollbackErrorStrict[RollbackHistoricalEventResponseObject](err,
			func(e Error) RollbackHistoricalEventResponseObject {
				return RollbackHistoricalEvent400JSONResponse{BadRequestJSONResponse(e)}
			},
			func(e Error) RollbackHistoricalEventResponseObject {
				return RollbackHistoricalEvent404JSONResponse{NotFoundJSONResponse(e)}
			},
			func(e Error) RollbackHistoricalEventResponseObject { return RollbackHistoricalEvent409JSONResponse(e) },
		)
	}
	return RollbackHistoricalEvent200JSONResponse(convertRollbackResult(result, "Historical event rolled back successfully")), nil
}

// convertHistoricalEvents converts bundled and user-entered events to the
// one API shape (ADR-012 §2), ordered by start year, then last year, then id.
func convertHistoricalEvents(bundled []historicalevent.Event, user []repository.HistoricalEventReadModel) []HistoricalEvent {
	out := make([]HistoricalEvent, 0, len(bundled)+len(user))
	for _, e := range bundled {
		sourceURL := e.SourceURL()
		event := HistoricalEvent{
			Id:        e.ID,
			Origin:    HistoricalEventOriginBundled,
			Name:      e.Name,
			StartYear: e.StartYear,
			EndYear:   e.EndYear,
			Category:  HistoricalEventCategory(e.Category),
			SourceUrl: &sourceURL,
		}
		if names := e.CountryNames(); len(names) > 0 {
			event.Countries = &names
		}
		out = append(out, event)
	}
	for _, e := range user {
		out = append(out, convertUserHistoricalEvent(e))
	}
	slices.SortStableFunc(out, func(a, b HistoricalEvent) int {
		return cmp.Or(
			cmp.Compare(a.StartYear, b.StartYear),
			cmp.Compare(lastYear(a), lastYear(b)),
			strings.Compare(a.Id, b.Id),
		)
	})
	return out
}

// lastYear is e's end year, or its start year for a single year.
func lastYear(e HistoricalEvent) int {
	if e.EndYear != nil {
		return *e.EndYear
	}
	return e.StartYear
}

// convertUserHistoricalEvent converts a user-entered event to the API shape.
func convertUserHistoricalEvent(e repository.HistoricalEventReadModel) HistoricalEvent {
	version := e.Version
	out := HistoricalEvent{
		Id:        e.ID.String(),
		Origin:    HistoricalEventOriginUser,
		Name:      e.Name,
		StartYear: e.StartYear,
		EndYear:   e.EndYear,
		Category:  HistoricalEventCategory(e.Category),
		Version:   &version,
	}
	if len(e.Countries) > 0 {
		out.Countries = &e.Countries
	}
	if len(e.Citations) > 0 {
		out.Citations = &e.Citations
	}
	return out
}

// derefSlice returns the slice p points to, or nil.
func derefSlice[T any](p *[]T) []T {
	if p == nil {
		return nil
	}
	return *p
}
