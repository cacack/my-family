package api

import (
	"context"
	"errors"
	"time"

	"github.com/cacack/my-family/internal/historicalevent"
	"github.com/cacack/my-family/internal/query"
)

// ListHistoricalEvents implements StrictServerInterface.
func (ss *StrictServer) ListHistoricalEvents(_ context.Context, request ListHistoricalEventsRequestObject) (ListHistoricalEventsResponseObject, error) {
	if request.Params.To < request.Params.From {
		return ListHistoricalEvents400JSONResponse{BadRequestJSONResponse{Code: CodeValidation, Message: "to must not be before from"}}, nil
	}
	set, err := historicalevent.Bundled()
	if err != nil {
		return nil, err
	}
	items := convertHistoricalEvents(set.Between(request.Params.From, request.Params.To))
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
	items := convertHistoricalEvents(result.Events)
	resp := GetPersonHistoricalEvents200JSONResponse{Items: items, Total: len(items)}
	if result.NoLifetime != "" {
		reason := PersonHistoricalEventsNoLifetimeReason(result.NoLifetime)
		resp.NoLifetimeReason = &reason
	} else {
		resp.Lifetime = &HistoricalLifetime{FromYear: result.Lifetime.From, ToYear: result.Lifetime.To}
	}
	return resp, nil
}

// convertHistoricalEvents converts bundled events to the API shape, which
// admits user-entered events later (ADR-012 §2).
func convertHistoricalEvents(events []historicalevent.Event) []HistoricalEvent {
	out := make([]HistoricalEvent, len(events))
	for i, e := range events {
		out[i] = HistoricalEvent{
			Id:        e.ID,
			Origin:    HistoricalEventOriginBundled,
			Name:      e.Name,
			StartYear: e.StartYear,
			EndYear:   e.EndYear,
			Category:  HistoricalEventCategory(e.Category),
			SourceUrl: e.SourceURL(),
		}
	}
	return out
}
