// Package api provides the HTTP API server for the genealogy application.
package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/url"
	"strings"
	"time"
	"unicode"

	gcgedcom "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"
	"github.com/oapi-codegen/nullable"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/cacack/my-family/internal/citation"
	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/exporter"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// StrictServer wraps the Server and implements StrictServerInterface for type-safe API handlers.
type StrictServer struct {
	server *Server
}

// Compile-time check that StrictServer implements StrictServerInterface.
var _ StrictServerInterface = (*StrictServer)(nil)

// NewStrictServer creates a new StrictServer wrapping the given Server.
func NewStrictServer(server *Server) *StrictServer {
	return &StrictServer{server: server}
}

// GetHealth implements StrictServerInterface.
func (ss *StrictServer) GetHealth(_ context.Context, _ GetHealthRequestObject) (GetHealthResponseObject, error) {
	return GetHealth200JSONResponse{Status: "ok"}, nil
}

// validEnumParam reports whether an optional enum query parameter holds a
// value the spec allows. A nil pointer (parameter omitted) is valid.
func validEnumParam[T interface{ Valid() bool }](p *T) bool {
	return p == nil || (*p).Valid()
}

// ============================================================================
// Ahnentafel endpoints
// ============================================================================

// GetAhnentafel implements StrictServerInterface.
func (ss *StrictServer) GetAhnentafel(ctx context.Context, request GetAhnentafelRequestObject) (GetAhnentafelResponseObject, error) {
	// Validate format enum if provided
	if request.Params.Format != nil {
		switch *request.Params.Format {
		case GetAhnentafelParamsFormatJson, GetAhnentafelParamsFormatText:
			// Valid formats
		default:
			return GetAhnentafel400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_format",
				Message: "Invalid format: must be 'json' or 'text'",
			}}, nil
		}
	}

	maxGen := 5
	if request.Params.Generations != nil {
		maxGen = min(*request.Params.Generations, 10)
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	if found, err := ss.chartRootFound(ctx, branch, request.Id); err != nil {
		return nil, err
	} else if !found {
		return GetAhnentafel404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Person not found",
		}}, nil
	}

	result, err := ss.server.ahnentafelService.GetAhnentafel(ctx, query.GetAhnentafelInput{
		PersonID:       request.Id,
		MaxGenerations: maxGen,
		BranchID:       branchScopeID(branch),
	})
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetAhnentafel404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	// Find subject (entry number 1)
	var subject AhnentafelSubject
	for _, entry := range result.Entries {
		if entry.Number == 1 {
			subject = AhnentafelSubject{
				Id:        entry.ID,
				GivenName: entry.GivenName,
				Surname:   entry.Surname,
			}
			break
		}
	}

	// Check format - if text, return text response
	if request.Params.Format != nil && *request.Params.Format == GetAhnentafelParamsFormatText {
		var sb strings.Builder
		sb.WriteString("AHNENTAFEL REPORT\n")
		sb.WriteString("=================\n")
		fmt.Fprintf(&sb, "Subject: %s %s\n\n", subject.GivenName, subject.Surname)

		for _, entry := range result.Entries {
			fmt.Fprintf(&sb, "%d. %s %s", entry.Number, entry.GivenName, entry.Surname)
			if relationLabel := getRelationLabel(entry.Number); relationLabel != "" {
				fmt.Fprintf(&sb, " (%s)", relationLabel)
			}
			for _, mark := range ahnentafelTextMarks(entry) {
				fmt.Fprintf(&sb, " (%s)", mark)
			}
			sb.WriteString("\n")

			var birthDateStr, deathDateStr string
			if entry.BirthDate != nil {
				birthDateStr = entry.BirthDate.String()
			}
			if entry.DeathDate != nil {
				deathDateStr = entry.DeathDate.String()
			}
			fmt.Fprintf(&sb, "   b. %s\n", formatEventLineStr(birthDateStr, entry.BirthPlace))
			fmt.Fprintf(&sb, "   d. %s\n\n", formatEventLineStr(deathDateStr, entry.DeathPlace))
		}

		fmt.Fprintf(&sb, "Generated: %s\n", time.Now().Format("2006-01-02"))
		fmt.Fprintf(&sb, "Total ancestors: %d\n", result.KnownAncestors)
		fmt.Fprintf(&sb, "Generations: %d\n", result.MaxGeneration)

		return GetAhnentafel200TextResponse(sb.String()), nil
	}

	// JSON format
	entries := make([]AhnentafelEntry, len(result.Entries))
	knownCount := 0
	for i, entry := range result.Entries {
		entries[i] = convertQueryAhnentafelEntryToGenerated(entry)
		if entry.ID != uuid.Nil {
			knownCount++
		}
	}

	totalCount := 1<<(result.MaxGeneration+1) - 1
	return GetAhnentafel200JSONResponse{
		Subject:     subject,
		Entries:     entries,
		Generations: result.MaxGeneration,
		// Every Ahnentafel slot in those generations, known or not
		TotalCount:     totalCount,
		KnownCount:     knownCount,
		AncestorSlots:  totalCount - 1,
		KnownAncestors: result.KnownAncestors,
	}, nil
}

// ahnentafelTextMarks returns the privacy marks of an entry's name line in
// the text report, matching the page's badges (ADR-008): a placeholder
// carries only "details hidden", since its other marks describe nothing the
// reader may see; otherwise "living" and "private", living first.
func ahnentafelTextMarks(entry query.AhnentafelEntry) []string {
	if entry.Redacted {
		return []string{"details hidden"}
	}
	var marks []string
	if entry.Living {
		marks = append(marks, "living")
	}
	if entry.Private {
		marks = append(marks, "private")
	}
	return marks
}

// formatEventLineStr formats a date and place for text output.
func formatEventLineStr(date string, place *string) string {
	dateStr := "-"
	if date != "" {
		dateStr = date
	}
	if place != nil && *place != "" {
		return fmt.Sprintf("%s, %s", dateStr, *place)
	}
	return dateStr
}

// ============================================================================
// Browse endpoints
// ============================================================================

// BrowsePlaces implements StrictServerInterface.
func (ss *StrictServer) BrowsePlaces(ctx context.Context, request BrowsePlacesRequestObject) (BrowsePlacesResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	parent := uuid.Nil
	if request.Params.Parent != nil {
		parent = *request.Params.Parent
	}

	result, err := ss.server.browseService.GetPlaceHierarchy(ctx, query.GetPlaceHierarchyInput{
		Parent:   parent,
		BranchID: branchScopeID(branch),
	})
	if err != nil {
		return nil, err
	}

	response := PlaceIndexResponse{
		Items: convertPlaceEntriesToGenerated(result.Items),
		Total: result.Total,
	}
	if len(result.Breadcrumb) > 0 {
		breadcrumb := convertPlaceEntriesToGenerated(result.Breadcrumb)
		response.Breadcrumb = &breadcrumb
	}
	return BrowsePlaces200JSONResponse(response), nil
}

// convertPlaceEntriesToGenerated converts place browser entries.
func convertPlaceEntriesToGenerated(entries []query.PlaceEntry) []PlaceEntry {
	items := make([]PlaceEntry, len(entries))
	for i, e := range entries {
		items[i] = PlaceEntry{Id: e.ID, Name: e.Name, FullName: e.FullName, Label: strPtr(e.Label), Count: e.Count, HasChildren: e.HasChildren}
	}
	return items
}

// GetPersonsByPlace implements StrictServerInterface.
func (ss *StrictServer) GetPersonsByPlace(ctx context.Context, request GetPersonsByPlaceRequestObject) (GetPersonsByPlaceResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.browseService.GetPersonsByPlace(ctx, query.GetPersonsByPlaceInput{
		Place:    request.Id,
		Limit:    limit,
		Offset:   offset,
		BranchID: branchScopeID(branch),
	})
	if err != nil {
		return nil, err
	}

	items := make([]Person, len(result.Items))
	for i, p := range result.Items {
		items[i] = convertQueryPersonToGenerated(p)
	}

	slots := photoSlots{}
	slots.addPeople(items)
	if err := ss.profilePhotoIDs(ctx, branchScopeID(branch), slots); err != nil {
		return nil, err
	}

	limitVal := result.Limit
	offsetVal := result.Offset
	return GetPersonsByPlace200JSONResponse{
		Items:  items,
		Total:  result.Total,
		Limit:  &limitVal,
		Offset: &offsetVal,
	}, nil
}

// BrowseSurnames implements StrictServerInterface.
func (ss *StrictServer) BrowseSurnames(ctx context.Context, request BrowseSurnamesRequestObject) (BrowseSurnamesResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	letter := ""
	if request.Params.Letter != nil {
		letter = *request.Params.Letter
	}

	result, err := ss.server.browseService.GetSurnameIndex(ctx, query.GetSurnameIndexInput{
		Letter:   letter,
		BranchID: branchScopeID(branch),
	})
	if err != nil {
		return nil, err
	}

	response := SurnameIndexResponse{
		Items: make([]SurnameEntry, len(result.Items)),
		Total: result.Total,
	}

	for i, item := range result.Items {
		response.Items[i] = SurnameEntry{
			Surname: item.Surname,
			Count:   item.Count,
		}
	}

	if result.LetterCounts != nil {
		letterCounts := make([]LetterCount, len(result.LetterCounts))
		for i, lc := range result.LetterCounts {
			letterCounts[i] = LetterCount{
				Letter: lc.Letter,
				Count:  lc.Count,
			}
		}
		response.LetterCounts = &letterCounts
	}

	return BrowseSurnames200JSONResponse(response), nil
}

// GetPersonsBySurname implements StrictServerInterface.
func (ss *StrictServer) GetPersonsBySurname(ctx context.Context, request GetPersonsBySurnameRequestObject) (GetPersonsBySurnameResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	surname, err := url.PathUnescape(request.Surname)
	if err != nil {
		// Since there's no 400 response defined, return a generic error
		return nil, err
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.browseService.GetPersonsBySurname(ctx, query.GetPersonsBySurnameInput{
		Surname:  surname,
		Limit:    limit,
		Offset:   offset,
		BranchID: branchScopeID(branch),
	})
	if err != nil {
		return nil, err
	}

	items := make([]Person, len(result.Items))
	for i, p := range result.Items {
		items[i] = convertQueryPersonToGenerated(p)
	}

	slots := photoSlots{}
	slots.addPeople(items)
	if err := ss.profilePhotoIDs(ctx, branchScopeID(branch), slots); err != nil {
		return nil, err
	}

	limitVal := result.Limit
	offsetVal := result.Offset
	return GetPersonsBySurname200JSONResponse{
		Items:  items,
		Total:  result.Total,
		Limit:  &limitVal,
		Offset: &offsetVal,
	}, nil
}

// BrowseCemeteries implements StrictServerInterface.
func (ss *StrictServer) BrowseCemeteries(ctx context.Context, request BrowseCemeteriesRequestObject) (BrowseCemeteriesResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	result, err := ss.server.browseService.GetCemeteryIndex(ctx, branchScopeID(branch))
	if err != nil {
		return nil, err
	}

	response := CemeteryIndexResponse{
		Items: make([]CemeteryEntry, len(result.Items)),
		Total: result.Total,
	}

	for i, item := range result.Items {
		response.Items[i] = CemeteryEntry{
			Place: item.Place,
			Count: item.Count,
		}
	}

	return BrowseCemeteries200JSONResponse(response), nil
}

// GetPersonsByCemetery implements StrictServerInterface.
func (ss *StrictServer) GetPersonsByCemetery(ctx context.Context, request GetPersonsByCemeteryRequestObject) (GetPersonsByCemeteryResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	place, err := url.PathUnescape(request.Place)
	if err != nil {
		return nil, err
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.browseService.GetPersonsByCemetery(ctx, query.GetPersonsByCemeteryInput{
		Place:    place,
		Limit:    limit,
		Offset:   offset,
		BranchID: branchScopeID(branch),
	})
	if err != nil {
		return nil, err
	}

	items := make([]Person, len(result.Items))
	for i, p := range result.Items {
		items[i] = convertQueryPersonToGenerated(p)
	}

	slots := photoSlots{}
	slots.addPeople(items)
	if err := ss.profilePhotoIDs(ctx, branchScopeID(branch), slots); err != nil {
		return nil, err
	}

	limitVal := result.Limit
	offsetVal := result.Offset
	return GetPersonsByCemetery200JSONResponse{
		Items:  items,
		Total:  result.Total,
		Limit:  &limitVal,
		Offset: &offsetVal,
	}, nil
}

// ListPlaces implements StrictServerInterface.
func (ss *StrictServer) ListPlaces(ctx context.Context, request ListPlacesRequestObject) (ListPlacesResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	limit, offset := 20, 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	places, total, err := ss.server.browseService.ListPlaces(ctx, branchScopeID(branch), limit, offset)
	if err != nil {
		return nil, err
	}
	items := make([]Place, len(places))
	for i, p := range places {
		items[i] = convertReadModelPlaceToGenerated(p)
	}
	return ListPlaces200JSONResponse{Items: items, Total: total, Limit: &limit, Offset: &offset}, nil
}

// ListUnmappedPlaces implements StrictServerInterface.
func (ss *StrictServer) ListUnmappedPlaces(ctx context.Context, request ListUnmappedPlacesRequestObject) (ListUnmappedPlacesResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	places, err := ss.server.browseService.ListUnmappedPlaces(ctx, branchScopeID(branch))
	if err != nil {
		return nil, err
	}
	items := make([]UnmappedPlace, len(places))
	for i, p := range places {
		suggestions := make([]CoordinateSuggestion, len(p.Suggestions))
		for j, c := range p.Suggestions {
			suggestions[j] = CoordinateSuggestion{Latitude: c.Latitude, Longitude: c.Longitude, Count: c.Count}
		}
		items[i] = UnmappedPlace{Id: p.ID, Key: p.Key, Name: p.Name, Spelling: p.Spelling, Count: p.Count, Version: p.Version, Suggestions: suggestions}
	}
	return ListUnmappedPlaces200JSONResponse{Items: items, Total: len(items)}, nil
}

// ListPlaceSuggestions implements StrictServerInterface. Aliases and
// dismissals are main-only, so it reads the mainline.
func (ss *StrictServer) ListPlaceSuggestions(ctx context.Context, _ ListPlaceSuggestionsRequestObject) (ListPlaceSuggestionsResponseObject, error) {
	suggestions, err := ss.server.browseService.ListPlaceSuggestions(ctx)
	if err != nil {
		return nil, err
	}
	side := func(p repository.PlaceReadModel) SuggestedPlace {
		return SuggestedPlace{Id: p.ID, Key: p.Key, Name: p.Name, Count: p.Count, Version: p.Version}
	}
	items := make([]PlaceSuggestion, len(suggestions))
	for i, s := range suggestions {
		reasons := make([]PlaceSuggestionReasons, len(s.Reasons))
		for j, r := range s.Reasons {
			reasons[j] = PlaceSuggestionReasons(r)
		}
		items[i] = PlaceSuggestion{Place: side(s.Place), Target: side(s.Target), Reasons: reasons, Count: s.Count}
	}
	return ListPlaceSuggestions200JSONResponse{Items: items, Total: len(items)}, nil
}

// DismissPlaceSuggestion implements StrictServerInterface. Like AliasPlace,
// it writes the mainline.
func (ss *StrictServer) DismissPlaceSuggestion(ctx context.Context, request DismissPlaceSuggestionRequestObject) (DismissPlaceSuggestionResponseObject, error) {
	err := ss.server.commandHandler.DismissPlaceSuggestion(ctx, command.DismissPlaceSuggestionInput{ID: request.Id, OtherID: request.Body.OtherId})
	if errors.Is(err, command.ErrPlaceNotFound) {
		return DismissPlaceSuggestion404JSONResponse{NotFoundJSONResponse{Code: "not_found", Message: "Place not found"}}, nil
	}
	if errors.Is(err, repository.ErrConcurrencyConflict) {
		return DismissPlaceSuggestion409JSONResponse{ConflictJSONResponse{Code: CodeVersionConflict, Message: "Version conflict"}}, nil
	}
	if err != nil {
		return nil, err
	}
	return DismissPlaceSuggestion204Response{}, nil
}

// GetPlace implements StrictServerInterface.
func (ss *StrictServer) GetPlace(ctx context.Context, request GetPlaceRequestObject) (GetPlaceResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	place, err := ss.server.browseService.GetPlace(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if place == nil {
		return GetPlace404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Place not found",
		}}, nil
	}
	return GetPlace200JSONResponse(convertReadModelPlaceToGenerated(*place)), nil
}

// UpdatePlace implements StrictServerInterface. Place facts are main-only
// (PL-005), so it writes and re-reads the mainline.
func (ss *StrictServer) UpdatePlace(ctx context.Context, request UpdatePlaceRequestObject) (UpdatePlaceResponseObject, error) {
	_, err := ss.server.commandHandler.UpdatePlace(ctx, command.UpdatePlaceInput{
		ID:      request.Id,
		Version: request.Body.Version,
		Name:    patchOf(request.Body.Name),
		Coordinates: command.CoordinatesPatch{
			Latitude:  patchOf(request.Body.Latitude),
			Longitude: patchOf(request.Body.Longitude),
			Origin:    coordinateOriginFromGenerated(request.Body.CoordinatesOrigin),
		},
		Parent: patchOf(request.Body.ParentId),
	})
	if err != nil {
		if errors.Is(err, command.ErrPlaceNotFound) {
			return UpdatePlace404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Place not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return UpdatePlace409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict",
			}}, nil
		}
		return nil, err
	}

	place, err := ss.server.browseService.GetPlace(ctx, domain.MainBranchID, request.Id)
	if err != nil {
		return nil, err
	}
	if place == nil {
		return UpdatePlace404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Place not found",
		}}, nil
	}
	return UpdatePlace200JSONResponse(convertReadModelPlaceToGenerated(*place)), nil
}

// AliasPlace implements StrictServerInterface. Place aliases are main-only
// (PL-005), so it writes and re-reads the mainline.
func (ss *StrictServer) AliasPlace(ctx context.Context, request AliasPlaceRequestObject) (AliasPlaceResponseObject, error) {
	_, err := ss.server.commandHandler.AliasPlace(ctx, command.AliasPlaceInput{
		ID: request.Id, TargetID: request.Body.TargetId, Version: request.Body.Version,
	})
	if errors.Is(err, command.ErrPlaceNotFound) {
		return AliasPlace404JSONResponse{NotFoundJSONResponse{Code: "not_found", Message: "Place not found"}}, nil
	}
	if errors.Is(err, repository.ErrConcurrencyConflict) {
		return AliasPlace409JSONResponse{ConflictJSONResponse{Code: CodeVersionConflict, Message: "Version conflict"}}, nil
	}
	if err != nil {
		return nil, err
	}
	place, err := ss.server.browseService.GetPlace(ctx, domain.MainBranchID, request.Id)
	if err != nil {
		return nil, err
	}
	if place == nil {
		return AliasPlace404JSONResponse{NotFoundJSONResponse{Code: "not_found", Message: "Place not found"}}, nil
	}
	return AliasPlace200JSONResponse(convertReadModelPlaceToGenerated(*place)), nil
}

// UnaliasPlace implements StrictServerInterface. Like AliasPlace, it writes
// and re-reads the mainline.
func (ss *StrictServer) UnaliasPlace(ctx context.Context, request UnaliasPlaceRequestObject) (UnaliasPlaceResponseObject, error) {
	_, err := ss.server.commandHandler.UnaliasPlace(ctx, command.UnaliasPlaceInput{ID: request.Id, Version: request.Params.Version})
	if errors.Is(err, command.ErrPlaceNotFound) {
		return UnaliasPlace404JSONResponse{NotFoundJSONResponse{Code: "not_found", Message: "Place not found"}}, nil
	}
	if errors.Is(err, repository.ErrConcurrencyConflict) {
		return UnaliasPlace409JSONResponse{ConflictJSONResponse{Code: CodeVersionConflict, Message: "Version conflict"}}, nil
	}
	if err != nil {
		return nil, err
	}
	place, err := ss.server.browseService.GetPlace(ctx, domain.MainBranchID, request.Id)
	if err != nil {
		return nil, err
	}
	if place == nil {
		return UnaliasPlace404JSONResponse{NotFoundJSONResponse{Code: "not_found", Message: "Place not found"}}, nil
	}
	return UnaliasPlace200JSONResponse(convertReadModelPlaceToGenerated(*place)), nil
}

// convertReadModelPlaceToGenerated converts a place to its API form.
func convertReadModelPlaceToGenerated(p repository.PlaceReadModel) Place {
	place := Place{
		Id: p.ID, Key: p.Key, Name: p.Name, Count: p.Count, Version: p.Version,
		Latitude: p.Latitude, Longitude: p.Longitude,
		CoordinatesOrigin: coordinateOriginToGenerated(domain.EffectiveCoordinateOrigin(p.Latitude, p.Longitude, p.Origin)),
		ResolvesTo:        p.ResolvesTo,
		ParentId:          p.ParentID,
	}
	if len(p.Aliases) > 0 {
		aliases := make([]PlaceAliasEntry, len(p.Aliases))
		for i, a := range p.Aliases {
			aliases[i] = PlaceAliasEntry{Id: a.ID, Key: a.Key, Name: a.Name}
		}
		place.Aliases = &aliases
	}
	return place
}

// resolvedPlaceToGenerated converts a resolved place to its API form.
func resolvedPlaceToGenerated(p *query.ResolvedPlace) *ResolvedPlace {
	if p == nil {
		return nil
	}
	return &ResolvedPlace{
		Id: p.ID, Name: nonEmptyString(&p.Name),
		Latitude: p.Latitude, Longitude: p.Longitude,
		CoordinatesOrigin: coordinateOriginToGenerated(p.Origin),
	}
}

// GetMapLocations implements StrictServerInterface.
func (ss *StrictServer) GetMapLocations(ctx context.Context, request GetMapLocationsRequestObject) (GetMapLocationsResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	result, err := ss.server.browseService.GetMapLocations(ctx, branchScopeID(branch))
	if err != nil {
		return nil, err
	}

	response := MapLocationsResponse{
		Items: make([]MapLocation, len(result.Items)),
		Total: result.Total,
	}

	for i, item := range result.Items {
		personIDs := make([]openapi_types.UUID, len(item.Persons))
		persons := make([]PersonSummary, len(item.Persons))
		for j, p := range item.Persons {
			personIDs[j] = p.ID
			persons[j] = PersonSummary{
				Id: p.ID, GivenName: p.GivenName, Surname: p.Surname,
				Living: &p.Living, Private: privateFlag(p.Private),
			}
		}
		response.Items[i] = MapLocation{
			PlaceId:   item.PlaceID,
			Place:     item.Place,
			Latitude:  item.Latitude,
			Longitude: item.Longitude,
			EventType: MapLocationEventType(item.EventType),
			Count:     item.Count,
			PersonIds: personIDs,
			Persons:   persons,
			Origins:   coordinateSourcesToGenerated(item.Origins),
		}
	}

	return GetMapLocations200JSONResponse(response), nil
}

// GetBrickWalls implements StrictServerInterface.
func (ss *StrictServer) GetBrickWalls(ctx context.Context, request GetBrickWallsRequestObject) (GetBrickWallsResponseObject, error) {
	includeResolved := false
	if request.Params.IncludeResolved != nil {
		includeResolved = *request.Params.IncludeResolved
	}

	result, err := ss.server.browseService.GetBrickWalls(ctx, includeResolved)
	if err != nil {
		return nil, err
	}

	apiItems := make([]BrickWallEntry, len(result.Items))
	for i, item := range result.Items {
		apiItems[i] = BrickWallEntry{
			PersonId:   item.PersonID,
			PersonName: item.PersonName,
			Note:       item.Note,
			Since:      item.Since,
			ResolvedAt: item.ResolvedAt,
		}
	}

	return GetBrickWalls200JSONResponse(BrickWallsResponse{
		Items:         apiItems,
		ActiveCount:   result.ActiveCount,
		ResolvedCount: result.ResolvedCount,
	}), nil
}

// SetPersonBrickWall implements StrictServerInterface.
func (ss *StrictServer) SetPersonBrickWall(ctx context.Context, request SetPersonBrickWallRequestObject) (SetPersonBrickWallResponseObject, error) {
	if err := ss.server.commandHandler.SetBrickWall(ctx, request.Id, request.Body.Note); err != nil {
		if errors.Is(err, command.ErrPersonNotFound) {
			return SetPersonBrickWall404JSONResponse{NotFoundJSONResponse{Message: "person not found"}}, nil
		}
		return nil, err
	}

	return SetPersonBrickWall204Response{}, nil
}

// ResolvePersonBrickWall implements StrictServerInterface.
func (ss *StrictServer) ResolvePersonBrickWall(ctx context.Context, request ResolvePersonBrickWallRequestObject) (ResolvePersonBrickWallResponseObject, error) {
	if err := ss.server.commandHandler.ResolveBrickWall(ctx, request.Id); err != nil {
		if errors.Is(err, command.ErrPersonNotFound) {
			return ResolvePersonBrickWall404JSONResponse{NotFoundJSONResponse{Message: "person not found"}}, nil
		}
		return nil, err
	}

	return ResolvePersonBrickWall204Response{}, nil
}

// ============================================================================
// Citation endpoints
// ============================================================================

// CreateCitation implements StrictServerInterface.
func (ss *StrictServer) CreateCitation(ctx context.Context, request CreateCitationRequestObject) (CreateCitationResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.CreateCitationInput{
		SourceID:    request.Body.SourceId,
		FactType:    string(request.Body.FactType),
		FactOwnerID: request.Body.FactOwnerId,
		FactID:      request.Body.FactId,
	}

	if request.Body.Page != nil {
		input.Page = *request.Body.Page
	}
	if request.Body.Volume != nil {
		input.Volume = *request.Body.Volume
	}
	if request.Body.SourceQuality != nil {
		input.SourceQuality = string(*request.Body.SourceQuality)
	}
	if request.Body.InformantType != nil {
		input.InformantType = string(*request.Body.InformantType)
	}
	if request.Body.EvidenceType != nil {
		input.EvidenceType = string(*request.Body.EvidenceType)
	}
	if request.Body.QuotedText != nil {
		input.QuotedText = *request.Body.QuotedText
	}
	if request.Body.EntryDate != nil {
		input.EntryDate = *request.Body.EntryDate
	}
	input.Analysis = notesInput(request.Body.Analysis)
	if request.Body.TemplateId != nil {
		input.TemplateID = *request.Body.TemplateId
	}
	if request.Body.Fields != nil {
		input.Fields = *request.Body.Fields
	}
	if request.Body.GedcomXref != nil {
		input.GedcomXref = *request.Body.GedcomXref
	}
	input.Private = request.Body.Private != nil && *request.Body.Private

	result, err := ss.branchWriter(branch).CreateCitation(ctx, input)
	if err != nil {
		return nil, err
	}

	cit, err := ss.server.sourceService.GetCitation(ctx, branchScopeID(branch), result.ID)
	if err != nil {
		return nil, err
	}

	return CreateCitation201JSONResponse(convertQueryCitationToGenerated(*cit)), nil
}

// GetCitation implements StrictServerInterface.
func (ss *StrictServer) GetCitation(ctx context.Context, request GetCitationRequestObject) (GetCitationResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	cit, err := ss.server.sourceService.GetCitation(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetCitation404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Citation not found",
			}}, nil
		}
		return nil, err
	}

	return GetCitation200JSONResponse(convertQueryCitationToGenerated(*cit)), nil
}

// UpdateCitation implements StrictServerInterface.
func (ss *StrictServer) UpdateCitation(ctx context.Context, request UpdateCitationRequestObject) (UpdateCitationResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.UpdateCitationInput{
		ID:            request.Id,
		Page:          patchOf(request.Body.Page),
		Volume:        patchOf(request.Body.Volume),
		SourceQuality: patchString(request.Body.SourceQuality),
		InformantType: patchString(request.Body.InformantType),
		EvidenceType:  patchString(request.Body.EvidenceType),
		QuotedText:    patchOf(request.Body.QuotedText),
		EntryDate:     patchOf(request.Body.EntryDate),
		Analysis:      notesPatch(request.Body.Analysis),
		TemplateID:    patchOf(request.Body.TemplateId),
		Fields:        patchOf(request.Body.Fields),
		Private:       request.Body.Private,
		Version:       request.Body.Version,
	}

	_, err = ss.branchWriter(branch).UpdateCitation(ctx, input)
	if err != nil {
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return UpdateCitation409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - entity was modified",
			}}, nil
		}
		if errors.Is(err, query.ErrNotFound) {
			return UpdateCitation404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Citation not found",
			}}, nil
		}
		return nil, err
	}

	cit, err := ss.server.sourceService.GetCitation(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}

	return UpdateCitation200JSONResponse(convertQueryCitationToGenerated(*cit)), nil
}

// DeleteCitation implements StrictServerInterface.
func (ss *StrictServer) DeleteCitation(ctx context.Context, request DeleteCitationRequestObject) (DeleteCitationResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	err = ss.branchWriter(branch).DeleteCitation(ctx, request.Id, request.Params.Version, "")
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return DeleteCitation404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Citation not found",
			}}, nil
		}
		return nil, err
	}

	return DeleteCitation204Response{}, nil
}

// ListCitationTemplates implements StrictServerInterface.
func (ss *StrictServer) ListCitationTemplates(ctx context.Context, request ListCitationTemplatesRequestObject) (ListCitationTemplatesResponseObject, error) {
	var templates []citation.Template
	if request.Params.SourceType != nil && *request.Params.SourceType != "" {
		templates = citation.TemplatesForSourceType(domain.SourceType(*request.Params.SourceType))
	} else {
		templates = citation.ListTemplates()
	}

	result := CitationTemplateList{
		Templates: make([]CitationTemplate, 0, len(templates)),
	}
	for _, t := range templates {
		result.Templates = append(result.Templates, convertCitationTemplate(t))
	}

	return ListCitationTemplates200JSONResponse(result), nil
}

// GetCitationTemplate implements StrictServerInterface.
func (ss *StrictServer) GetCitationTemplate(ctx context.Context, request GetCitationTemplateRequestObject) (GetCitationTemplateResponseObject, error) {
	tmpl := citation.GetTemplate(request.Id)
	if tmpl == nil {
		return GetCitationTemplate404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Citation template not found",
		}}, nil
	}

	return GetCitationTemplate200JSONResponse(convertCitationTemplate(*tmpl)), nil
}

// PreviewCitationTemplate implements StrictServerInterface.
func (ss *StrictServer) PreviewCitationTemplate(ctx context.Context, request PreviewCitationTemplateRequestObject) (PreviewCitationTemplateResponseObject, error) {
	tmpl := citation.GetTemplate(request.Id)
	if tmpl == nil {
		return PreviewCitationTemplate404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Citation template not found",
		}}, nil
	}

	fields := request.Body.Fields

	full, err := citation.FormatFull(tmpl, fields)
	if err != nil {
		return PreviewCitationTemplate400JSONResponse{BadRequestJSONResponse{
			Code:    "format_error",
			Message: fmt.Sprintf("Failed to format full citation: %v", err),
		}}, nil
	}
	short, err := citation.FormatShort(tmpl, fields)
	if err != nil {
		return PreviewCitationTemplate400JSONResponse{BadRequestJSONResponse{
			Code:    "format_error",
			Message: fmt.Sprintf("Failed to format short citation: %v", err),
		}}, nil
	}

	issues := citation.ValidateFields(tmpl, fields)
	var apiIssues *[]CitationValidationIssue
	if len(issues) > 0 {
		converted := make([]CitationValidationIssue, len(issues))
		for i, issue := range issues {
			converted[i] = CitationValidationIssue{
				Field:   issue.Field,
				Message: issue.Message,
				Level:   CitationValidationIssueLevel(issue.Level),
			}
		}
		apiIssues = &converted
	}

	return PreviewCitationTemplate200JSONResponse(FormattedCitation{
		Full:             full,
		Short:            short,
		ValidationIssues: apiIssues,
	}), nil
}

// FormatCitation implements StrictServerInterface.
func (ss *StrictServer) FormatCitation(ctx context.Context, request FormatCitationRequestObject) (FormatCitationResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	cit, err := ss.server.sourceService.GetCitation(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return FormatCitation404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Citation not found",
			}}, nil
		}
		return nil, err
	}

	var templateID string
	if cit.TemplateID != nil {
		templateID = *cit.TemplateID
	}

	if templateID == "" {
		return FormatCitation200JSONResponse(FormattedCitation{
			Full:  "",
			Short: "",
		}), nil
	}

	tmpl := citation.GetTemplate(templateID)
	if tmpl == nil {
		return FormatCitation200JSONResponse(FormattedCitation{
			Full:  "",
			Short: "",
		}), nil
	}

	fields := cit.Fields

	full, _ := citation.FormatFull(tmpl, fields)
	short, _ := citation.FormatShort(tmpl, fields)

	issues := citation.ValidateFields(tmpl, fields)
	var apiIssues *[]CitationValidationIssue
	if len(issues) > 0 {
		converted := make([]CitationValidationIssue, len(issues))
		for i, issue := range issues {
			converted[i] = CitationValidationIssue{
				Field:   issue.Field,
				Message: issue.Message,
				Level:   CitationValidationIssueLevel(issue.Level),
			}
		}
		apiIssues = &converted
	}

	return FormatCitation200JSONResponse(FormattedCitation{
		Full:             full,
		Short:            short,
		ValidationIssues: apiIssues,
	}), nil
}

// convertCitationTemplate converts a citation.Template to the generated API type.
func convertCitationTemplate(t citation.Template) CitationTemplate {
	fields := make([]CitationTemplateField, len(t.Fields))
	for i, f := range t.Fields {
		fields[i] = CitationTemplateField{
			Key:      f.Key,
			Label:    f.Label,
			HelpText: strPtr(f.HelpText),
			Required: f.Required,
		}
	}

	sourceTypes := make([]SourceType, len(t.SourceTypes))
	for i, st := range t.SourceTypes {
		sourceTypes[i] = SourceType(st)
	}

	return CitationTemplate{
		Id:          t.ID,
		Name:        t.Name,
		Category:    t.Category,
		Description: strPtr(t.Description),
		SourceTypes: sourceTypes,
		Fields:      fields,
	}
}

// GetCitationRestorePoints implements StrictServerInterface.
//
// Restore points are mainline-only (ADR-005): a ?branch= scope is refused with
// 409 rollback_mainline_only.
func (ss *StrictServer) GetCitationRestorePoints(ctx context.Context, request GetCitationRestorePointsRequestObject) (GetCitationRestorePointsResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	if branch != nil {
		return GetCitationRestorePoints409JSONResponse(errRollbackMainlineOnly), nil
	}

	_, err = ss.server.sourceService.GetCitation(ctx, domain.MainBranchID, request.Id)
	if errors.Is(err, query.ErrNotFound) {
		shown, shownErr := ss.server.rollbackService.ShownDeleted(ctx, "Citation", request.Id)
		if shown || shownErr != nil {
			err = shownErr
		}
	}
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetCitationRestorePoints404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Citation not found",
			}}, nil
		}
		return nil, err
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.rollbackService.GetRestorePoints(ctx, "Citation", request.Id, limit, offset)
	if err != nil {
		if errors.Is(err, query.ErrNoEvents) {
			return GetCitationRestorePoints404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "No history found for this entity",
			}}, nil
		}
		return nil, err
	}

	return GetCitationRestorePoints200JSONResponse(convertRestorePointsResult(result)), nil
}

// RollbackCitation implements StrictServerInterface.
//
// Rollback is mainline-only (ADR-005). A ?branch= scope reaches the
// branch-scoped command handler, which refuses with
// command.ErrRollbackNotBranchScoped before reading or writing anything; that
// maps to 409 rollback_mainline_only. The mainline pre-checks are skipped on a
// branch so the refusal is what the client sees, even for an entity that
// exists only on the branch.
func (ss *StrictServer) RollbackCitation(ctx context.Context, request RollbackCitationRequestObject) (RollbackCitationResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	if branch == nil && request.Body.TargetVersion < 1 {
		return RollbackCitation400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "target_version must be a positive integer",
		}}, nil
	}

	result, err := ss.branchWriter(branch).RollbackCitation(ctx, request.Id, request.Body.TargetVersion)
	if err != nil {
		return handleRollbackErrorStrict[RollbackCitationResponseObject](err,
			func(e Error) RollbackCitationResponseObject {
				return RollbackCitation400JSONResponse{BadRequestJSONResponse(e)}
			},
			func(e Error) RollbackCitationResponseObject {
				return RollbackCitation404JSONResponse{NotFoundJSONResponse(e)}
			},
			func(e Error) RollbackCitationResponseObject { return RollbackCitation409JSONResponse(e) },
		)
	}

	return RollbackCitation200JSONResponse(convertRollbackResult(result, "Citation rolled back successfully")), nil
}

// ============================================================================
// Export endpoints
// ============================================================================

// entityCSV resolves the format and fields query parameters shared by the
// entity export endpoints. It returns a CSV body when format=csv, a bad-request
// error for an unknown format or field, and neither when the caller should
// respond with its JSON form.
func (ss *StrictServer) entityCSV(ctx context.Context, entity exporter.EntityType, format *ExportFormat, fields *ExportFields) (*bytes.Buffer, *Error, error) {
	if format == nil || *format == ExportFormatJson {
		return nil, nil, nil
	}
	if *format != ExportFormatCsv {
		return nil, &Error{Code: "invalid_format", Message: "Invalid format: must be 'json' or 'csv'"}, nil
	}

	var fieldList []string
	if fields != nil {
		fieldList = *fields
	}

	var body bytes.Buffer
	_, err := exporter.NewDataExporter(ss.server.readStore).Export(ctx, &body, exporter.ExportOptions{
		Format:     exporter.FormatCSV,
		EntityType: entity,
		Fields:     fieldList,
	})
	if errors.Is(err, exporter.ErrInvalidFields) {
		return nil, &Error{Code: "invalid_fields", Message: err.Error()}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return &body, nil, nil
}

// ExportFamilies implements StrictServerInterface.
func (ss *StrictServer) ExportFamilies(ctx context.Context, request ExportFamiliesRequestObject) (ExportFamiliesResponseObject, error) {
	csvBody, badReq, err := ss.entityCSV(ctx, exporter.EntityTypeFamilies, request.Params.Format, request.Params.Fields)
	switch {
	case err != nil:
		return nil, err
	case badReq != nil:
		return ExportFamilies400JSONResponse{BadRequestJSONResponse(*badReq)}, nil
	case csvBody != nil:
		return ExportFamilies200TextcsvResponse{Body: csvBody, ContentLength: int64(csvBody.Len())}, nil
	}

	readModels, err := repository.ListAll(ctx, 1000, ss.server.readStore.ListFamilies)
	if err != nil {
		return nil, err
	}

	families := make([]Family, len(readModels))
	for i, rm := range readModels {
		families[i] = convertReadModelFamilyToGenerated(rm)
	}

	total := len(families)
	return ExportFamilies200JSONResponse{
		Families: &families,
		Total:    &total,
	}, nil
}

// ExportPersons implements StrictServerInterface.
func (ss *StrictServer) ExportPersons(ctx context.Context, request ExportPersonsRequestObject) (ExportPersonsResponseObject, error) {
	csvBody, badReq, err := ss.entityCSV(ctx, exporter.EntityTypePersons, request.Params.Format, request.Params.Fields)
	switch {
	case err != nil:
		return nil, err
	case badReq != nil:
		return ExportPersons400JSONResponse{BadRequestJSONResponse(*badReq)}, nil
	case csvBody != nil:
		return ExportPersons200TextcsvResponse{Body: csvBody, ContentLength: int64(csvBody.Len())}, nil
	}

	readModels, err := repository.ListAll(ctx, 1000, ss.server.readStore.ListPersons)
	if err != nil {
		return nil, err
	}

	persons := make([]Person, len(readModels))
	cutoff := repository.TreeSettingsFrom(ctx).LivingCutoff(time.Now())
	for i, rm := range readModels {
		persons[i] = convertReadModelPersonToGenerated(rm, cutoff)
	}

	total := len(persons)
	return ExportPersons200JSONResponse{
		Persons: &persons,
		Total:   &total,
	}, nil
}

// ExportTree implements StrictServerInterface.
func (ss *StrictServer) ExportTree(ctx context.Context, _ ExportTreeRequestObject) (ExportTreeResponseObject, error) {
	personModels, err := repository.ListAll(ctx, 1000, ss.server.readStore.ListPersons)
	if err != nil {
		return nil, err
	}

	familyModels, err := repository.ListAll(ctx, 1000, ss.server.readStore.ListFamilies)
	if err != nil {
		return nil, err
	}

	// A partner the principal may not see is left out of the person list
	// but keeps the family's slot as a placeholder marked redacted, as in
	// the GEDCOM export (ADR-008 §3, #1528). The file lists no children.
	personModels, err = repository.WithFamilyMembers(ctx, ss.server.readStore, personModels, familyModels, nil)
	if err != nil {
		return nil, err
	}

	persons := make([]Person, len(personModels))
	cutoff := repository.TreeSettingsFrom(ctx).LivingCutoff(time.Now())
	for i, rm := range personModels {
		persons[i] = convertReadModelPersonToGenerated(rm, cutoff)
	}

	families := make([]Family, len(familyModels))
	for i, rm := range familyModels {
		families[i] = convertReadModelFamilyToGenerated(rm)
	}

	resp := ExportTree200JSONResponse{
		Persons:  &persons,
		Families: &families,
	}
	// The tree's own historical events and hidden marks are its data too
	// (ETHOS: everything comes out, #1893); the bundled set is not. Each is
	// left out when there is none.
	userEvents, err := ss.server.readStore.ListHistoricalEvents(ctx)
	if err != nil {
		return nil, err
	}
	if len(userEvents) > 0 {
		historicalEvents := convertHistoricalEvents(nil, userEvents)
		resp.HistoricalEvents = &historicalEvents
	}
	hidden, err := ss.server.readStore.ListHiddenHistoricalEvents(ctx)
	if err != nil {
		return nil, err
	}
	if len(hidden) > 0 {
		resp.HiddenHistoricalEvents = &hidden
	}
	return resp, nil
}

// GetExportEstimate implements StrictServerInterface.
func (ss *StrictServer) GetExportEstimate(ctx context.Context, _ GetExportEstimateRequestObject) (GetExportEstimateResponseObject, error) {
	estimate, err := ss.server.exportService.GetEstimate(ctx)
	if err != nil {
		return nil, err
	}

	notExported, err := ss.historicalEventsNotExported(ctx)
	if err != nil {
		return nil, err
	}

	return GetExportEstimate200JSONResponse{
		PersonCount:                 estimate.PersonCount,
		FamilyCount:                 estimate.FamilyCount,
		SourceCount:                 estimate.SourceCount,
		CitationCount:               estimate.CitationCount,
		EventCount:                  estimate.EventCount,
		NoteCount:                   estimate.NoteCount,
		TotalRecords:                estimate.TotalRecords,
		EstimatedBytes:              estimate.EstimatedBytes,
		IsLargeExport:               estimate.IsLargeExport,
		HistoricalEventsNotExported: notExported,
	}, nil
}

// ExportSources implements StrictServerInterface.
func (ss *StrictServer) ExportSources(ctx context.Context, request ExportSourcesRequestObject) (ExportSourcesResponseObject, error) {
	csvBody, badReq, err := ss.entityCSV(ctx, exporter.EntityTypeSources, request.Params.Format, request.Params.Fields)
	switch {
	case err != nil:
		return nil, err
	case badReq != nil:
		return ExportSources400JSONResponse{BadRequestJSONResponse(*badReq)}, nil
	case csvBody != nil:
		return ExportSources200TextcsvResponse{Body: csvBody, ContentLength: int64(csvBody.Len())}, nil
	}

	readModels, err := repository.ListAll(ctx, 1000, ss.server.readStore.ListSources)
	if err != nil {
		return nil, err
	}

	sources := make([]Source, len(readModels))
	for i, rm := range readModels {
		sources[i] = convertReadModelSourceToGenerated(rm)
	}

	total := len(sources)
	return ExportSources200JSONResponse{
		Sources: &sources,
		Total:   &total,
	}, nil
}

// ExportCitations implements StrictServerInterface.
func (ss *StrictServer) ExportCitations(ctx context.Context, request ExportCitationsRequestObject) (ExportCitationsResponseObject, error) {
	csvBody, badReq, err := ss.entityCSV(ctx, exporter.EntityTypeCitations, request.Params.Format, request.Params.Fields)
	switch {
	case err != nil:
		return nil, err
	case badReq != nil:
		return ExportCitations400JSONResponse{BadRequestJSONResponse(*badReq)}, nil
	case csvBody != nil:
		return ExportCitations200TextcsvResponse{Body: csvBody, ContentLength: int64(csvBody.Len())}, nil
	}

	readModels, err := repository.ListAll(ctx, 1000, ss.server.readStore.ListCitations)
	if err != nil {
		return nil, err
	}

	citations := make([]Citation, len(readModels))
	for i, rm := range readModels {
		citations[i] = convertReadModelCitationToGenerated(rm)
	}

	total := len(citations)
	return ExportCitations200JSONResponse{
		Citations: &citations,
		Total:     &total,
	}, nil
}

// ExportEvents implements StrictServerInterface.
func (ss *StrictServer) ExportEvents(ctx context.Context, request ExportEventsRequestObject) (ExportEventsResponseObject, error) {
	csvBody, badReq, err := ss.entityCSV(ctx, exporter.EntityTypeEvents, request.Params.Format, request.Params.Fields)
	switch {
	case err != nil:
		return nil, err
	case badReq != nil:
		return ExportEvents400JSONResponse{BadRequestJSONResponse(*badReq)}, nil
	case csvBody != nil:
		return ExportEvents200TextcsvResponse{Body: csvBody, ContentLength: int64(csvBody.Len())}, nil
	}

	events, err := repository.ListAll(ctx, 1000, ss.server.readStore.ListEvents)
	if err != nil {
		return nil, err
	}

	places, err := query.NewPlaceResolver(ctx, ss.server.readStore, domain.MainBranchID)
	if err != nil {
		return nil, err
	}
	exportEvents := make([]EventExport, len(events))
	for i, e := range events {
		exportEvents[i] = convertEventToExport(e)
		exportEvents[i].PlaceResolved = resolvedPlaceToGenerated(places.Resolve(&e.Place))
	}

	total := len(exportEvents)
	return ExportEvents200JSONResponse{
		Events: exportEvents,
		Total:  total,
	}, nil
}

// ExportAttributes implements StrictServerInterface.
func (ss *StrictServer) ExportAttributes(ctx context.Context, request ExportAttributesRequestObject) (ExportAttributesResponseObject, error) {
	csvBody, badReq, err := ss.entityCSV(ctx, exporter.EntityTypeAttributes, request.Params.Format, request.Params.Fields)
	switch {
	case err != nil:
		return nil, err
	case badReq != nil:
		return ExportAttributes400JSONResponse{BadRequestJSONResponse(*badReq)}, nil
	case csvBody != nil:
		return ExportAttributes200TextcsvResponse{Body: csvBody, ContentLength: int64(csvBody.Len())}, nil
	}

	attributes, err := repository.ListAll(ctx, 1000, ss.server.readStore.ListAttributes)
	if err != nil {
		return nil, err
	}

	places, err := query.NewPlaceResolver(ctx, ss.server.readStore, domain.MainBranchID)
	if err != nil {
		return nil, err
	}
	exportAttrs := make([]AttributeExport, len(attributes))
	for i, a := range attributes {
		exportAttrs[i] = convertAttributeToExport(a)
		exportAttrs[i].PlaceResolved = resolvedPlaceToGenerated(places.Resolve(&a.Place))
	}

	total := len(exportAttrs)
	return ExportAttributes200JSONResponse{
		Attributes: exportAttrs,
		Total:      total,
	}, nil
}

// convertEventToExport converts an EventReadModel to EventExport.
func convertEventToExport(e repository.EventReadModel) EventExport {
	event := EventExport{
		Id:        e.ID,
		OwnerType: e.OwnerType,
		OwnerId:   e.OwnerID,
		FactType:  FactType(e.FactType),
	}

	if e.TypeDetail != "" {
		event.TypeDetail = &e.TypeDetail
	}
	if e.DateRaw != "" {
		event.Date = &e.DateRaw
	}
	if e.Place != "" {
		event.Place = &e.Place
	}
	event.PlaceLatitude = omitIfNil(nonEmptyString(e.PlaceLat))
	event.PlaceLongitude = omitIfNil(nonEmptyString(e.PlaceLong))
	if e.Description != "" {
		event.Description = &e.Description
	}
	if e.Cause != "" {
		event.Cause = &e.Cause
	}
	if e.Age != "" {
		event.Age = &e.Age
	}
	if e.ResearchStatus != "" {
		rs := ResearchStatus(e.ResearchStatus)
		event.ResearchStatus = &rs
	}
	if e.IsNegated {
		event.IsNegated = &e.IsNegated
	}
	event.Version = &e.Version
	event.CreatedAt = &e.CreatedAt

	return event
}

// lifeEventList converts life event read models to a LifeEventList, keeping
// their order and resolving each event's place on branchID as the export does.
// Items is never nil, so none is sent as [].
func (ss *StrictServer) lifeEventList(ctx context.Context, branchID domain.BranchID, events []repository.EventReadModel) (LifeEventList, error) {
	places, err := query.NewPlaceResolver(ctx, ss.server.readStore, branchID)
	if err != nil {
		return LifeEventList{}, err
	}
	items := make([]LifeEvent, len(events))
	for i, e := range events {
		items[i] = convertLifeEvent(e)
		items[i].PlaceResolved = resolvedPlaceToGenerated(places.Resolve(&e.Place))
	}
	return LifeEventList{Items: items, Total: len(items)}, nil
}

// convertLifeEvent converts an EventReadModel to a LifeEvent, parsing the
// stored GEDCOM date into a GenDate.
func convertLifeEvent(e repository.EventReadModel) LifeEvent {
	event := LifeEvent{
		Id:             e.ID,
		OwnerType:      e.OwnerType,
		OwnerId:        e.OwnerID,
		FactType:       FactType(e.FactType),
		TypeDetail:     nonEmptyString(&e.TypeDetail),
		Place:          nonEmptyString(&e.Place),
		PlaceLatitude:  nonEmptyString(e.PlaceLat),
		PlaceLongitude: nonEmptyString(e.PlaceLong),
		Description:    nonEmptyString(&e.Description),
		Cause:          nonEmptyString(&e.Cause),
		Age:            nonEmptyString(&e.Age),
		Notes:          notesText(e.Notes),
		Address:        convertDomainAddressToGenerated(e.Address),
		IsNegated:      e.IsNegated,
		Version:        e.Version,
	}
	if e.HoldsRecordDetail {
		event.HoldsRecordDetail = &e.HoldsRecordDetail
	}
	if e.DateRaw != "" {
		gd := domain.ParseGenDate(e.DateRaw)
		event.Date = convertDomainGenDateToGenerated(&gd)
	}
	if e.ResearchStatus != "" {
		rs := ResearchStatus(e.ResearchStatus)
		event.ResearchStatus = &rs
	}
	return event
}

// convertAttributeToExport converts an AttributeReadModel to AttributeExport.
func convertAttributeToExport(a repository.AttributeReadModel) AttributeExport {
	attr := AttributeExport{
		Id:       a.ID,
		PersonId: a.PersonID,
		FactType: FactType(a.FactType),
		Value:    a.Value,
	}

	if a.DateRaw != "" {
		attr.Date = &a.DateRaw
	}
	if a.Place != "" {
		attr.Place = &a.Place
	}
	attr.PlaceLatitude = omitIfNil(nonEmptyString(a.PlaceLat))
	attr.PlaceLongitude = omitIfNil(nonEmptyString(a.PlaceLong))
	attr.Version = &a.Version
	attr.CreatedAt = &a.CreatedAt

	return attr
}

// ============================================================================
// Family endpoints
// ============================================================================

// ListFamilies implements StrictServerInterface.
func (ss *StrictServer) ListFamilies(ctx context.Context, request ListFamiliesRequestObject) (ListFamiliesResponseObject, error) {
	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	result, err := ss.server.familyService.ListFamilies(ctx, query.ListFamiliesInput{
		Limit:    limit,
		Offset:   offset,
		BranchID: branchScopeID(branch),
	})
	if err != nil {
		return nil, err
	}

	items := make([]FamilyDetail, len(result.Items))
	for i, f := range result.Items {
		items[i] = convertQueryFamilyToFamilyDetail(f)
	}

	limitVal := result.Limit
	offsetVal := result.Offset
	return ListFamilies200JSONResponse{
		Items:  items,
		Total:  result.Total,
		Limit:  &limitVal,
		Offset: &offsetVal,
	}, nil
}

// CreateFamily implements StrictServerInterface.
func (ss *StrictServer) CreateFamily(ctx context.Context, request CreateFamilyRequestObject) (CreateFamilyResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.CreateFamilyInput{}

	if request.Body.Partner1Id != nil {
		id := *request.Body.Partner1Id
		input.Partner1ID = &id
	}
	if request.Body.Partner2Id != nil {
		id := *request.Body.Partner2Id
		input.Partner2ID = &id
	}
	if request.Body.RelationshipType != nil {
		input.RelationshipType = string(*request.Body.RelationshipType)
	}
	if request.Body.MarriageDate != nil {
		input.MarriageDate = *request.Body.MarriageDate
	}
	if request.Body.MarriagePlace != nil {
		input.MarriagePlace = *request.Body.MarriagePlace
	}
	input.MarriagePlaceCoordinates = command.CoordinatesPatch{
		Latitude:  command.SetPtr(request.Body.MarriagePlaceLatitude),
		Longitude: command.SetPtr(request.Body.MarriagePlaceLongitude),
		Origin:    coordinateOriginFromGenerated(request.Body.MarriagePlaceCoordinatesOrigin),
	}
	input.Private = request.Body.Private != nil && *request.Body.Private

	result, err := ss.branchWriter(branch).CreateFamily(ctx, input)
	if err != nil {
		return nil, err
	}

	family, err := ss.server.familyService.GetFamily(ctx, branchScopeID(branch), result.ID)
	if err != nil {
		return nil, err
	}

	return CreateFamily201JSONResponse(convertQueryFamilyToGenerated(family.Family)), nil
}

// GetFamily implements StrictServerInterface.
func (ss *StrictServer) GetFamily(ctx context.Context, request GetFamilyRequestObject) (GetFamilyResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	family, err := ss.server.familyService.GetFamily(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetFamily404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Family not found",
			}}, nil
		}
		return nil, err
	}

	detail := convertQueryFamilyDetailToGenerated(*family)
	slots := photoSlots{}
	slots.addFamily(&detail)
	if err := ss.profilePhotoIDs(ctx, branchScopeID(branch), slots); err != nil {
		return nil, err
	}
	return GetFamily200JSONResponse(detail), nil
}

// UpdateFamily implements StrictServerInterface.
func (ss *StrictServer) UpdateFamily(ctx context.Context, request UpdateFamilyRequestObject) (UpdateFamilyResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	partner1, err := partnerPatch("partner1_id", request.Body.Partner1Id, request.Body.ClearPartner1)
	if err != nil {
		return nil, err
	}
	partner2, err := partnerPatch("partner2_id", request.Body.Partner2Id, request.Body.ClearPartner2)
	if err != nil {
		return nil, err
	}
	input := command.UpdateFamilyInput{
		ID:               request.Id,
		Partner1ID:       partner1,
		Partner2ID:       partner2,
		RelationshipType: patchString(request.Body.RelationshipType),
		MarriageDate:     patchString(request.Body.MarriageDate),
		MarriagePlace:    patchOf(request.Body.MarriagePlace),
		Private:          request.Body.Private,
		Version:          request.Body.Version,
		MarriagePlaceCoordinates: command.CoordinatesPatch{
			Latitude:  patchOf(request.Body.MarriagePlaceLatitude),
			Longitude: patchOf(request.Body.MarriagePlaceLongitude),
			Origin:    coordinateOriginFromGenerated(request.Body.MarriagePlaceCoordinatesOrigin),
		},
	}

	_, err = ss.branchWriter(branch).UpdateFamily(ctx, input)
	if err != nil {
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return UpdateFamily409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - entity was modified",
			}}, nil
		}
		if errors.Is(err, query.ErrNotFound) {
			return UpdateFamily404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Family not found",
			}}, nil
		}
		return nil, err
	}

	family, err := ss.server.familyService.GetFamily(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}

	return UpdateFamily200JSONResponse(convertQueryFamilyToGenerated(family.Family)), nil
}

// partnerPatch reads a FamilyUpdate partner slot: the id field (null clears
// the slot) and its deprecated clear_partner flag, which also clears it and
// cannot be combined with an id value.
func partnerPatch(field string, id nullable.Nullable[openapi_types.UUID], clearFlag *bool) (command.Patch[uuid.UUID], error) {
	patch := patchOf(id)
	if clearFlag == nil || !*clearFlag {
		return patch, nil
	}
	if _, set := patch.Value(); set {
		return patch, fmt.Errorf("%w: %s cannot be set and cleared in one update", command.ErrInvalidFamilyInput, field)
	}
	return command.Clear[uuid.UUID](), nil
}

// DeleteFamily implements StrictServerInterface.
func (ss *StrictServer) DeleteFamily(ctx context.Context, request DeleteFamilyRequestObject) (DeleteFamilyResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	// Get current version since DELETE doesn't accept version parameter per OpenAPI spec
	family, err := ss.server.familyService.GetFamily(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return DeleteFamily404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Family not found",
			}}, nil
		}
		return nil, err
	}

	err = ss.branchWriter(branch).DeleteFamily(ctx, command.DeleteFamilyInput{
		ID:      request.Id,
		Version: family.Version,
	})
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return DeleteFamily404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Family not found",
			}}, nil
		}
		return nil, err
	}

	return DeleteFamily204Response{}, nil
}

// AddChildToFamily implements StrictServerInterface.
func (ss *StrictServer) AddChildToFamily(ctx context.Context, request AddChildToFamilyRequestObject) (AddChildToFamilyResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.LinkChildInput{
		FamilyID: request.Id,
		ChildID:  request.Body.PersonId,
	}
	if request.Body.RelationshipType != nil {
		input.RelationType = string(*request.Body.RelationshipType)
	}

	_, err = ss.branchWriter(branch).LinkChild(ctx, input)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return AddChildToFamily404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Family or person not found",
			}}, nil
		}
		return nil, err
	}

	// Return the linked child info
	relType := ChildRelationType(domain.ChildBiological)
	if request.Body.RelationshipType != nil {
		relType = *request.Body.RelationshipType
	}

	return AddChildToFamily201JSONResponse(FamilyChild{
		PersonId:         request.Body.PersonId,
		RelationshipType: relType,
	}), nil
}

// RemoveChildFromFamily implements StrictServerInterface.
func (ss *StrictServer) RemoveChildFromFamily(ctx context.Context, request RemoveChildFromFamilyRequestObject) (RemoveChildFromFamilyResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	err = ss.branchWriter(branch).UnlinkChild(ctx, command.UnlinkChildInput{
		FamilyID: request.Id,
		ChildID:  request.PersonId,
	})
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return RemoveChildFromFamily404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Family or child not found",
			}}, nil
		}
		return nil, err
	}

	return RemoveChildFromFamily204Response{}, nil
}

// GetFamilyGroupSheet implements StrictServerInterface.
func (ss *StrictServer) GetFamilyGroupSheet(ctx context.Context, request GetFamilyGroupSheetRequestObject) (GetFamilyGroupSheetResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	gs, err := ss.server.familyService.GetGroupSheet(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetFamilyGroupSheet404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Family not found",
			}}, nil
		}
		return nil, err
	}

	return GetFamilyGroupSheet200JSONResponse(convertQueryGroupSheetToGenerated(gs)), nil
}

// GetFamilyHistory implements StrictServerInterface.
//
// With ?branch= the family is resolved through the branch overlay, so a family
// created on the branch has a history there (#823), and the history is the
// branch's view of the stream (#824, HistoryService.GetEntityHistoryOn).
func (ss *StrictServer) GetFamilyHistory(ctx context.Context, request GetFamilyHistoryRequestObject) (GetFamilyHistoryResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	// A family whose own facts are hidden is not found here, as on its page;
	// the history service redacts the entries of one that is shown.
	hidden, err := ss.server.familyEventLogHidden(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if hidden {
		return GetFamilyHistory404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Family not found",
		}}, nil
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.historyService.GetEntityHistoryOn(ctx, branchScopeID(branch), "family", request.Id, limit, offset)
	if err != nil {
		return nil, err
	}

	return GetFamilyHistory200JSONResponse(convertHistoryResult(result)), nil
}

// GetFamilyRestorePoints implements StrictServerInterface.
//
// Restore points are mainline-only (ADR-005): a ?branch= scope is refused with
// 409 rollback_mainline_only.
func (ss *StrictServer) GetFamilyRestorePoints(ctx context.Context, request GetFamilyRestorePointsRequestObject) (GetFamilyRestorePointsResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	if branch != nil {
		return GetFamilyRestorePoints409JSONResponse(errRollbackMainlineOnly), nil
	}

	// A family whose own facts are hidden is not found here, as on its page.
	hidden, err := ss.server.familyEventLogHidden(ctx, domain.MainBranchID, request.Id)
	if err != nil {
		return nil, err
	}
	if hidden {
		shown, err := ss.server.rollbackService.ShownDeleted(ctx, "Family", request.Id)
		if err != nil {
			return nil, err
		}
		if !shown {
			return GetFamilyRestorePoints404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Family not found",
			}}, nil
		}
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.rollbackService.GetRestorePoints(ctx, "Family", request.Id, limit, offset)
	if err != nil {
		if errors.Is(err, query.ErrNoEvents) {
			return GetFamilyRestorePoints404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "No history found for this entity",
			}}, nil
		}
		return nil, err
	}

	return GetFamilyRestorePoints200JSONResponse(convertRestorePointsResult(result)), nil
}

// RollbackFamily implements StrictServerInterface.
//
// Rollback is mainline-only (ADR-005). A ?branch= scope reaches the
// branch-scoped command handler, which refuses with
// command.ErrRollbackNotBranchScoped before reading or writing anything; that
// maps to 409 rollback_mainline_only. The mainline pre-checks are skipped on a
// branch so the refusal is what the client sees, even for an entity that
// exists only on the branch.
func (ss *StrictServer) RollbackFamily(ctx context.Context, request RollbackFamilyRequestObject) (RollbackFamilyResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	if branch == nil && request.Body.TargetVersion < 1 {
		return RollbackFamily400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "target_version must be a positive integer",
		}}, nil
	}

	result, err := ss.branchWriter(branch).RollbackFamily(ctx, request.Id, request.Body.TargetVersion)
	if err != nil {
		return handleRollbackErrorStrict[RollbackFamilyResponseObject](err,
			func(e Error) RollbackFamilyResponseObject {
				return RollbackFamily400JSONResponse{BadRequestJSONResponse(e)}
			},
			func(e Error) RollbackFamilyResponseObject {
				return RollbackFamily404JSONResponse{NotFoundJSONResponse(e)}
			},
			func(e Error) RollbackFamilyResponseObject { return RollbackFamily409JSONResponse(e) },
		)
	}

	return RollbackFamily200JSONResponse(convertRollbackResult(result, "Family rolled back successfully")), nil
}

// ============================================================================
// GEDCOM endpoints
// ============================================================================

// ExportGedcom implements StrictServerInterface.
func (ss *StrictServer) ExportGedcom(ctx context.Context, request ExportGedcomRequestObject) (ExportGedcomResponseObject, error) {
	// Resolve the optional target version. When omitted, the exporter defaults
	// to 5.5 and auto-upgrades to 7.0 if the data requires it.
	var targetVersion gcgedcom.Version
	if request.Params.Version != nil {
		targetVersion = gcgedcom.Version(*request.Params.Version)
		if !targetVersion.IsValid() {
			return ExportGedcom400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_version",
				Message: "Invalid version: must be one of '5.5', '5.5.1', or '7.0'",
			}}, nil
		}
	}

	gedcomExporter := gedcom.NewExporter(ss.server.readStore)

	var sb strings.Builder
	result, err := gedcomExporter.ExportWithOptions(ctx, &sb, gedcom.ExportOptions{TargetVersion: targetVersion})
	if err != nil {
		return nil, err
	}

	headers := ExportGedcom200ResponseHeaders{
		ContentDisposition: strPtr("attachment; filename=export.ged"),
	}
	if len(result.Warnings) > 0 {
		headers.XExportWarnings = strPtr(exportWarningsHeader(result.Warnings))
	}
	return ExportGedcom200ApplicationxGedcomResponse{
		Body:          strings.NewReader(sb.String()),
		ContentLength: int64(sb.Len()),
		Headers:       headers,
	}, nil
}

// maxExportWarningsHeader bounds X-Export-Warnings: reverse proxies reject
// response headers past a few KB (nginx's default buffer is 4-8KB), and one
// tree can carry a warning per duplicated xref.
const maxExportWarningsHeader = 1024

// exportWarningsHeader joins warnings with "; " for X-Export-Warnings. When
// that exceeds maxExportWarningsHeader it keeps the leading warnings that fit
// and ends with how many were shown and where the full list is.
func exportWarningsHeader(warnings []string) string {
	joined := strings.Join(warnings, "; ")
	if len(joined) <= maxExportWarningsHeader {
		return joined
	}
	truncation := func(shown int) string {
		return fmt.Sprintf("... (%d of %d shown; full list at GET /api/v1/gedcom/export/preview)", shown, len(warnings))
	}
	var sb strings.Builder
	shown := 0
	for _, w := range warnings {
		if sb.Len()+len(w)+len("; ")+len(truncation(shown+1)) > maxExportWarningsHeader {
			break
		}
		sb.WriteString(w + "; ")
		shown++
	}
	sb.WriteString(truncation(shown))
	return sb.String()
}

// PreviewGedcomExport implements StrictServerInterface. It reports whether
// exporting at the requested version would lose data, without producing a file,
// so the UI can warn before a downgraded download (issue #189).
func (ss *StrictServer) PreviewGedcomExport(ctx context.Context, request PreviewGedcomExportRequestObject) (PreviewGedcomExportResponseObject, error) {
	var targetVersion gcgedcom.Version
	if request.Params.Version != nil {
		targetVersion = gcgedcom.Version(*request.Params.Version)
		if !targetVersion.IsValid() {
			return PreviewGedcomExport400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_version",
				Message: "Invalid version: must be one of '5.5', '5.5.1', or '7.0'",
			}}, nil
		}
	}

	result, err := gedcom.NewExporter(ss.server.readStore).PreviewConversion(ctx, targetVersion)
	if err != nil {
		return nil, err
	}

	dataLoss := make([]DataLossItem, len(result.DataLoss))
	for i, d := range result.DataLoss {
		item := DataLossItem{Feature: d.Feature, Reason: d.Reason}
		if len(d.AffectedRecords) > 0 {
			records := d.AffectedRecords
			item.AffectedRecords = &records
		}
		dataLoss[i] = item
	}

	// Note the deliberate rename: ExportResult.Version is the version that would
	// actually be emitted, which is this API's TargetVersion.
	preview := PreviewGedcomExport200JSONResponse{
		SourceVersion: string(result.SourceVersion),
		TargetVersion: string(result.Version),
		HasDataLoss:   len(dataLoss) > 0,
		DataLoss:      dataLoss,
	}
	if len(result.Warnings) > 0 {
		preview.Warnings = &result.Warnings
	}
	notExported, err := ss.historicalEventsNotExported(ctx)
	if err != nil {
		return nil, err
	}
	preview.HistoricalEventsNotExported = notExported
	return preview, nil
}

// historicalEventsNotExported counts the tree's historical events, which
// GEDCOM has no place for (ADR-012, #2105), or returns nil when there are none.
func (ss *StrictServer) historicalEventsNotExported(ctx context.Context) (*HistoricalEventsNotExported, error) {
	userEvents, err := ss.server.readStore.ListHistoricalEvents(ctx)
	if err != nil {
		return nil, err
	}
	hidden, err := ss.server.readStore.ListHiddenHistoricalEvents(ctx)
	if err != nil {
		return nil, err
	}
	if len(userEvents) == 0 && len(hidden) == 0 {
		return nil, nil
	}
	return &HistoricalEventsNotExported{UserEntered: len(userEvents), HiddenBundled: len(hidden)}, nil
}

// ImportGedcom implements StrictServerInterface. It starts an import as
// StartGedcomImport does and waits for it to end; a client that goes away
// does not stop it (#2120).
func (ss *StrictServer) ImportGedcom(ctx context.Context, request ImportGedcomRequestObject) (ImportGedcomResponseObject, error) {
	limit := ss.server.config.GedcomMaxImportSize()
	upload, err := spoolGedcomUpload(request.Body, limit, ss.server.importSpool)
	if body, tooLarge := fileTooLargeBody(err); tooLarge {
		return ImportGedcom413JSONResponse(body), nil
	}
	if body, refused := uploadRefusal(err); refused {
		return ImportGedcom400JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	job, err := ss.server.imports.start(ctx, upload)
	var running *importRunningError
	if errors.As(err, &running) {
		return ImportGedcom409JSONResponse{ImportRunningJSONResponse{Code: importRunning, Message: running.Error()}}, nil
	}
	if err != nil {
		return nil, err
	}

	report, err := ss.server.imports.wait(ctx, job)
	if err != nil {
		// The client went away; the import goes on without it.
		return nil, err
	}
	switch {
	case report.Result != nil:
		return ImportGedcom200JSONResponse(*report.Result), nil
	case report.Error.Code == importIncomplete:
		return ImportGedcom500JSONResponse(*report.Error), nil
	default:
		return ImportGedcom400JSONResponse(*report.Error), nil
	}
}

// importIncomplete is the code of an import that stopped before it finished.
const importIncomplete = "import_incomplete"

// importErrorCode is the code a failed import is reported with:
// import_incomplete when it was stopped partway (#2119) or could not be
// stored, which rolled back what it stored (ADR-018), and bad_request when
// the file was refused.
func importErrorCode(err error) string {
	if errors.Is(err, command.ErrImportCancelled) || errors.Is(err, command.ErrImportNotStored) {
		return importIncomplete
	}
	return "bad_request"
}

// importNotKept is the structures an import did not keep, as the API returns
// them: an empty list when it kept every line, and nil, which omits not_kept,
// when it did not count them (#1942).
func importNotKept(result *command.ImportGedcomResult) *[]ImportNotKept {
	if !result.NotKeptCounted {
		return nil
	}
	out := make([]ImportNotKept, len(result.NotKept))
	for i, n := range result.NotKept {
		out[i] = ImportNotKept{Path: n.Path, Count: n.Count}
	}
	return &out
}

// ============================================================================
// History endpoints
// ============================================================================

// ListHistory implements StrictServerInterface.
func (ss *StrictServer) ListHistory(ctx context.Context, request ListHistoryRequestObject) (ListHistoryResponseObject, error) {
	fromTime := time.Time{}
	toTime := time.Now().Add(24 * time.Hour)

	if request.Params.From != nil {
		fromTime = *request.Params.From
	}
	if request.Params.To != nil {
		toTime = *request.Params.To
	}

	// An unknown entity type must be refused, not read as "no filter": the
	// event-type lookup below answers nil for it, which the store would take
	// to mean every type.
	if !validEnumParam(request.Params.EntityType) {
		return ListHistory400JSONResponse{BadRequestJSONResponse{
			Code:    "invalid_parameter",
			Message: "Invalid entity_type parameter",
		}}, nil
	}
	var eventTypes []string
	if request.Params.EntityType != nil {
		eventTypes = mapEntityTypeToEventTypes(string(*request.Params.EntityType))
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.historyService.GetGlobalHistory(ctx, query.GetGlobalHistoryInput{
		FromTime:   fromTime,
		ToTime:     toTime,
		EventTypes: eventTypes,
		After:      request.Params.After,
		Limit:      limit,
		Offset:     offset,
	})
	// A refused cursor has its own code, so a client can tell it from other
	// bad parameters and start the change log again (ADR-008 §5).
	if errors.Is(err, query.ErrHistoryAfterUnknown) {
		return ListHistory400JSONResponse{BadRequestJSONResponse{
			Code:    "unknown_cursor",
			Message: err.Error(),
		}}, nil
	}
	if errors.Is(err, query.ErrHistoryOffsetRefused) || errors.Is(err, query.ErrHistoryAfterWithOffset) {
		return ListHistory400JSONResponse{BadRequestJSONResponse{
			Code:    "invalid_parameter",
			Message: err.Error(),
		}}, nil
	}
	if err != nil {
		return nil, err
	}

	return ListHistory200JSONResponse(convertGlobalHistoryResult(result)), nil
}

// ============================================================================
// Media endpoints
// ============================================================================

// DeleteMedia implements StrictServerInterface. With ?branch= the item is
// tombstoned on that branch only; the mainline row and its file are untouched
// (#759).
func (ss *StrictServer) DeleteMedia(ctx context.Context, request DeleteMediaRequestObject) (DeleteMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	deleteMedia := ss.branchWriter(branch).DeleteMedia
	if request.Params.Everywhere != nil && *request.Params.Everywhere {
		deleteMedia = ss.branchWriter(branch).DeleteMediaEverywhere
	}
	if err := deleteMedia(ctx, request.Id, request.Params.Version, "user request"); err != nil {
		if isMediaNotFound(err) {
			return DeleteMedia404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Media not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return DeleteMedia409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - entity was modified",
			}}, nil
		}
		return nil, err
	}

	return DeleteMedia204Response{}, nil
}

// isMediaNotFound reports whether err means the media item is absent from the
// requested view: the command layer's ErrMediaNotFound or the query layer's
// ErrNotFound.
func isMediaNotFound(err error) bool {
	return errors.Is(err, command.ErrMediaNotFound) || errors.Is(err, query.ErrNotFound)
}

// GetMedia implements StrictServerInterface. With ?branch= the metadata is read
// from that branch's isolated view (#759).
func (ss *StrictServer) GetMedia(ctx context.Context, request GetMediaRequestObject) (GetMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	media, err := ss.mediaShown(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if media == nil {
		return GetMedia404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Media not found",
		}}, nil
	}

	resp := convertMediaReadModelToGenerated(*media)
	if resp.Files != nil {
		ss.showFileContents(ctx, media, *resp.Files)
	}
	return GetMedia200JSONResponse(resp), nil
}

// GetMediaRestorePoints implements StrictServerInterface.
//
// Restore points are mainline-only (ADR-005): a ?branch= scope is refused with
// 409 rollback_mainline_only.
func (ss *StrictServer) GetMediaRestorePoints(ctx context.Context, request GetMediaRestorePointsRequestObject) (GetMediaRestorePointsResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	if branch != nil {
		return GetMediaRestorePoints409JSONResponse(errRollbackMainlineOnly), nil
	}

	media, err := ss.server.readStore.GetMedia(ctx, domain.MainBranchID, request.Id)
	if err != nil {
		return nil, err
	}
	shown := media != nil
	if !shown {
		if shown, err = ss.server.rollbackService.ShownDeleted(ctx, "Media", request.Id); err != nil {
			return nil, err
		}
	}
	if !shown {
		return GetMediaRestorePoints404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Media not found",
		}}, nil
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.rollbackService.GetRestorePoints(ctx, "Media", request.Id, limit, offset)
	if err != nil {
		if errors.Is(err, query.ErrNoEvents) {
			return GetMediaRestorePoints404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "No history found for this entity",
			}}, nil
		}
		return nil, err
	}

	return GetMediaRestorePoints200JSONResponse(convertRestorePointsResult(result)), nil
}

// RollbackMedia implements StrictServerInterface.
//
// Rollback is mainline-only (ADR-005). A ?branch= scope reaches the
// branch-scoped command handler, which refuses with
// command.ErrRollbackNotBranchScoped before reading or writing anything; that
// maps to 409 rollback_mainline_only. The mainline pre-checks are skipped on a
// branch so the refusal is what the client sees, even for an entity that
// exists only on the branch.
func (ss *StrictServer) RollbackMedia(ctx context.Context, request RollbackMediaRequestObject) (RollbackMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	if branch == nil && request.Body.TargetVersion < 1 {
		return RollbackMedia400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "target_version must be a positive integer",
		}}, nil
	}

	result, err := ss.branchWriter(branch).RollbackMedia(ctx, request.Id, request.Body.TargetVersion)
	if err != nil {
		return handleRollbackErrorStrict[RollbackMediaResponseObject](err,
			func(e Error) RollbackMediaResponseObject {
				return RollbackMedia400JSONResponse{BadRequestJSONResponse(e)}
			},
			func(e Error) RollbackMediaResponseObject {
				return RollbackMedia404JSONResponse{NotFoundJSONResponse(e)}
			},
			func(e Error) RollbackMediaResponseObject { return RollbackMedia409JSONResponse(e) },
		)
	}

	return RollbackMedia200JSONResponse(convertRollbackResult(result, "Media rolled back successfully")), nil
}

// UpdateMedia implements StrictServerInterface. With ?branch= the metadata edit
// lands on that branch only; the file bytes stay shared (#759).
func (ss *StrictServer) UpdateMedia(ctx context.Context, request UpdateMediaRequestObject) (UpdateMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	var mediaType *string
	if request.Body.MediaType != nil {
		mt := string(*request.Body.MediaType)
		mediaType = &mt
	}

	result, err := ss.branchWriter(branch).UpdateMedia(ctx, command.UpdateMediaInput{
		ID:           request.Id,
		Title:        request.Body.Title,
		Description:  patchOf(request.Body.Description),
		MediaType:    mediaType,
		CropLeft:     patchOf(request.Body.CropLeft),
		CropTop:      patchOf(request.Body.CropTop),
		CropWidth:    patchOf(request.Body.CropWidth),
		CropHeight:   patchOf(request.Body.CropHeight),
		Private:      request.Body.Private,
		ProfilePhoto: request.Body.ProfilePhoto,
		Version:      request.Body.Version,
	})
	if err != nil {
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return UpdateMedia409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - entity was modified",
			}}, nil
		}
		if isMediaNotFound(err) {
			return UpdateMedia404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Media not found",
			}}, nil
		}
		return nil, err
	}

	media, err := ss.mediaShown(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if media == nil {
		return UpdateMedia404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Media not found",
		}}, nil
	}
	media.Version = result.Version

	return UpdateMedia200JSONResponse(convertMediaReadModelToGenerated(*media)), nil
}

// DownloadMedia implements StrictServerInterface. With ?branch= the item is
// resolved through that branch's view; the bytes are the shared ones (#759).
func (ss *StrictServer) DownloadMedia(ctx context.Context, request DownloadMediaRequestObject) (DownloadMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	if isLaterFile(request.Params.File) {
		path, found, err := ss.laterFilePath(ctx, branchScopeID(branch), request.Id, *request.Params.File)
		if err != nil {
			return nil, err
		}
		if !found {
			return DownloadMedia404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Media file not found",
			}}, nil
		}
		if response := ss.openLibraryFile(ctx, path); response != nil {
			return response, nil
		}
		return downloadNoContent, nil
	}

	media, err := ss.mediaWithContent(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if media == nil {
		return DownloadMedia404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Media not found",
		}}, nil
	}
	if response := ss.libraryDownload(ctx, media); response != nil {
		return response, nil
	}
	// A GEDCOM-imported item holds file references but no bytes until a file
	// is uploaded (#1477); an empty 200 would read as a broken file. Clients
	// tell these apart by has_content, which the store derives from the same
	// row (MediaReadModel.HasContent, #1732).
	file, size, err := ss.openMediaFile(media)
	if errors.Is(err, mediafiles.ErrMissing) {
		return DownloadMedia404JSONResponse{NotFoundJSONResponse{
			Code:    "file_missing",
			Message: "The file of this media item is missing from the server's media directory",
		}}, nil
	}
	if err != nil {
		return nil, err
	}
	if size == 0 {
		_ = file.Close()
		return downloadNoContent, nil
	}

	return mediaDownload(media.MimeType, file, size), nil
}

// downloadNoContent answers for a file that is neither stored nor in the media
// library.
var downloadNoContent = DownloadMedia404JSONResponse{NotFoundJSONResponse{
	Code:    "no_content",
	Message: "Media has no stored file content",
}}

// mediaDownload is the response that sends file, of size bytes, as mimeType,
// or as application/octet-stream when that is not a type an upload accepts.
// Writing it closes file.
func mediaDownload(mimeType string, file io.ReadCloser, size int64) DownloadMediaResponseObject {
	switch mimeType {
	case "image/jpeg":
		return DownloadMedia200ImagejpegResponse{Body: file, ContentLength: size}
	case "image/png":
		return DownloadMedia200ImagepngResponse{Body: file, ContentLength: size}
	case "image/gif":
		return DownloadMedia200ImagegifResponse{Body: file, ContentLength: size}
	case "image/webp":
		return DownloadMedia200ImagewebpResponse{Body: file, ContentLength: size}
	case "image/tiff":
		return DownloadMedia200ImagetiffResponse{Body: file, ContentLength: size}
	case "application/pdf":
		return DownloadMedia200ApplicationpdfResponse{Body: file, ContentLength: size}
	default:
		return DownloadMedia200ApplicationoctetStreamResponse{Body: file, ContentLength: size}
	}
}

// AttachMediaContent implements StrictServerInterface: it uploads the file of
// a reference-only item in place (#1504). Mainline-only: a ?branch= scope is
// refused with 409 attach_mainline_only before the body is read.
func (ss *StrictServer) AttachMediaContent(ctx context.Context, request AttachMediaContentRequestObject) (AttachMediaContentResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	if branch != nil {
		return AttachMediaContent409JSONResponse(errAttachMainlineOnly), nil
	}
	notFound := AttachMediaContent404JSONResponse{NotFoundJSONResponse{
		Code:    "not_found",
		Message: "Media not found",
	}}
	if request.Body == nil {
		return AttachMediaContent400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "No file uploaded",
		}}, nil
	}
	form, badRequest, err := readMediaParts(request.Body, ss.server.config.MediaMaxFileSize())
	if body, ok := fileTooLargeBody(err); ok {
		return AttachMediaContent413JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	if badRequest != "" {
		return AttachMediaContent400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: badRequest,
		}}, nil
	}

	result, err := ss.server.commandHandler.AttachMediaContent(ctx, command.AttachMediaContentInput{
		ID:       request.Id,
		Filename: form.filename,
		FileData: form.fileData,
	})
	if err != nil {
		switch {
		case isMediaNotFound(err):
			return notFound, nil
		case errors.Is(err, command.ErrMediaHasContent):
			return AttachMediaContent409JSONResponse{
				Code:    "has_content",
				Message: "Media already has stored file content",
			}, nil
		case errors.Is(err, repository.ErrConcurrencyConflict):
			return AttachMediaContent409JSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - entity was modified",
			}, nil
		}
		return nil, err
	}

	media, err := ss.server.readStore.GetMedia(ctx, domain.MainBranchID, request.Id)
	if err != nil {
		return nil, err
	}
	if media == nil {
		return notFound, nil
	}
	media.Version = result.Version

	return AttachMediaContent200JSONResponse(convertMediaReadModelToGenerated(*media)), nil
}

// GetMediaThumbnail implements StrictServerInterface. With ?branch= the item is
// resolved through that branch's view; the bytes are the shared ones (#759).
func (ss *StrictServer) GetMediaThumbnail(ctx context.Context, request GetMediaThumbnailRequestObject) (GetMediaThumbnailResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	var thumbnail []byte
	if isLaterFile(request.Params.File) {
		var path string
		path, _, err = ss.laterFilePath(ctx, branchScopeID(branch), request.Id, *request.Params.File)
		if err == nil && path != "" && ss.server.mediaLibrary != nil {
			thumbnail = ss.server.mediaLibrary.Thumbnail(ctx, path)
		}
	} else {
		thumbnail, err = ss.mediaThumbnail(ctx, branchScopeID(branch), request.Id)
	}
	if err != nil {
		return nil, err
	}
	if len(thumbnail) == 0 {
		return GetMediaThumbnail404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Thumbnail not found",
		}}, nil
	}

	return GetMediaThumbnail200ImagejpegResponse{
		Body: io.NopCloser(bytes.NewReader(thumbnail)),
	}, nil
}

// ============================================================================
// Pedigree endpoint
// ============================================================================

// GetPedigree implements StrictServerInterface.
func (ss *StrictServer) GetPedigree(ctx context.Context, request GetPedigreeRequestObject) (GetPedigreeResponseObject, error) {
	maxGen := 5
	if request.Params.Generations != nil {
		maxGen = *request.Params.Generations
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	if found, err := ss.chartRootFound(ctx, branch, request.Id); err != nil {
		return nil, err
	} else if !found {
		return GetPedigree404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Person not found",
		}}, nil
	}

	result, err := ss.server.pedigreeService.GetPedigree(ctx, query.GetPedigreeInput{
		PersonID:       request.Id,
		MaxGenerations: maxGen,
		BranchID:       branchScopeID(branch),
	})
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetPedigree404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	root := convertQueryPedigreeNodeToGenerated(result.Root)
	slots := photoSlots{}
	slots.addPedigree(&root)
	if err := ss.profilePhotoIDs(ctx, branchScopeID(branch), slots); err != nil {
		return nil, err
	}

	generations := result.MaxGeneration
	totalAncestors := result.TotalAncestors
	maxGeneration := result.MaxGeneration
	return GetPedigree200JSONResponse{
		Root:           root,
		Generations:    &generations,
		TotalAncestors: &totalAncestors,
		MaxGeneration:  &maxGeneration,
	}, nil
}

// ============================================================================
// Descendancy endpoint
// ============================================================================

// GetDescendancy implements StrictServerInterface.
func (ss *StrictServer) GetDescendancy(ctx context.Context, request GetDescendancyRequestObject) (GetDescendancyResponseObject, error) {
	maxGen := 4
	if request.Params.Generations != nil {
		maxGen = *request.Params.Generations
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	if found, err := ss.chartRootFound(ctx, branch, request.Id); err != nil {
		return nil, err
	} else if !found {
		return GetDescendancy404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Person not found",
		}}, nil
	}

	result, err := ss.server.descendancyService.GetDescendancy(ctx, query.GetDescendancyInput{
		PersonID:       request.Id,
		MaxGenerations: maxGen,
		BranchID:       branchScopeID(branch),
	})
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetDescendancy404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	root := convertQueryDescendancyNodeToGenerated(result.Root)
	slots := photoSlots{}
	slots.addDescendancy(&root)
	if err := ss.profilePhotoIDs(ctx, branchScopeID(branch), slots); err != nil {
		return nil, err
	}

	generations := result.MaxGeneration
	totalDescendants := result.TotalDescendants
	maxGeneration := result.MaxGeneration
	return GetDescendancy200JSONResponse{
		Root:             root,
		Generations:      &generations,
		TotalDescendants: &totalDescendants,
		MaxGeneration:    &maxGeneration,
	}, nil
}

// ============================================================================
// Unified Tree endpoint
// ============================================================================

// GetTree implements StrictServerInterface.
func (ss *StrictServer) GetTree(ctx context.Context, request GetTreeRequestObject) (GetTreeResponseObject, error) {
	maxGen := 4
	if request.Params.Generations != nil {
		maxGen = *request.Params.Generations
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	if found, err := ss.chartRootFound(ctx, branch, request.Id); err != nil {
		return nil, err
	} else if !found {
		return GetTree404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Person not found",
		}}, nil
	}

	result, err := ss.server.treeService.GetTree(ctx, query.GetTreeInput{
		PersonID:       request.Id,
		MaxGenerations: maxGen,
		BranchID:       branchScopeID(branch),
	})
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetTree404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	generations := maxGen
	totalAncestors := result.TotalAncestors
	totalDescendants := result.TotalDescendants
	maxAncestorGen := result.MaxAncestorGeneration
	maxDescendantGen := result.MaxDescendantGeneration
	resp := GetTree200JSONResponse{
		Root:                    convertQueryTreeNodeToGenerated(result.Root),
		Generations:             &generations,
		TotalAncestors:          &totalAncestors,
		TotalDescendants:        &totalDescendants,
		MaxAncestorGeneration:   &maxAncestorGen,
		MaxDescendantGeneration: &maxDescendantGen,
	}
	if len(result.Siblings) > 0 {
		siblings := make([]TreeNode, len(result.Siblings))
		for i, sib := range result.Siblings {
			siblings[i] = convertQueryTreeNodeToGenerated(sib)
		}
		resp.Siblings = &siblings
	}
	slots := photoSlots{}
	slots.addTree(&resp.Root)
	if resp.Siblings != nil {
		for i := range *resp.Siblings {
			slots.addTree(&(*resp.Siblings)[i])
		}
	}
	if err := ss.profilePhotoIDs(ctx, branchScopeID(branch), slots); err != nil {
		return nil, err
	}
	return resp, nil
}

// ============================================================================
// Person endpoints
// ============================================================================

// ListPersons implements StrictServerInterface.
func (ss *StrictServer) ListPersons(ctx context.Context, request ListPersonsRequestObject) (ListPersonsResponseObject, error) {
	if !validEnumParam(request.Params.Sort) || !validEnumParam(request.Params.Order) {
		return ListPersons400JSONResponse{BadRequestJSONResponse{
			Code:    "invalid_parameter",
			Message: "Invalid sort or order parameter",
		}}, nil
	}
	limit := 20
	offset := 0
	sort := ""
	order := ""

	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}
	if request.Params.Sort != nil {
		sort = string(*request.Params.Sort)
	}
	if request.Params.Order != nil {
		order = string(*request.Params.Order)
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	input := query.ListPersonsInput{
		Limit:    limit,
		Offset:   offset,
		Sort:     sort,
		Order:    order,
		BranchID: branchScopeID(branch),
	}
	if request.Params.ResearchStatus != nil {
		rs := string(*request.Params.ResearchStatus)
		input.ResearchStatus = &rs
	}

	result, err := ss.server.personService.ListPersons(ctx, input)
	if err != nil {
		return nil, err
	}

	items := make([]Person, len(result.Items))
	for i, p := range result.Items {
		items[i] = convertQueryPersonToGenerated(p)
	}

	slots := photoSlots{}
	slots.addPeople(items)
	if err := ss.profilePhotoIDs(ctx, branchScopeID(branch), slots); err != nil {
		return nil, err
	}

	limitVal := result.Limit
	offsetVal := result.Offset
	return ListPersons200JSONResponse{
		Items:  items,
		Total:  result.Total,
		Limit:  &limitVal,
		Offset: &offsetVal,
	}, nil
}

func personCreateInputFromGenerated(body PersonCreate) command.CreatePersonInput {
	input := command.CreatePersonInput{
		GivenName: stringValue(body.GivenName),
		Surname:   stringValue(body.Surname),
	}
	if body.Gender != nil {
		input.Gender = string(*body.Gender)
	}
	if body.BirthDate != nil {
		input.BirthDate = *body.BirthDate
	}
	if body.BirthPlace != nil {
		input.BirthPlace = *body.BirthPlace
	}
	if body.DeathDate != nil {
		input.DeathDate = *body.DeathDate
	}
	if body.DeathPlace != nil {
		input.DeathPlace = *body.DeathPlace
	}
	input.Notes = notesInput(body.Notes)
	input.BirthNotes = notesInput(body.BirthNotes)
	input.DeathNotes = notesInput(body.DeathNotes)
	if body.ResearchStatus != nil {
		input.ResearchStatus = string(*body.ResearchStatus)
	}
	input.BirthPlaceCoordinates = command.CoordinatesPatch{
		Latitude:  command.SetPtr(body.BirthPlaceLatitude),
		Longitude: command.SetPtr(body.BirthPlaceLongitude),
		Origin:    coordinateOriginFromGenerated(body.BirthPlaceCoordinatesOrigin),
	}
	input.DeathPlaceCoordinates = command.CoordinatesPatch{
		Latitude:  command.SetPtr(body.DeathPlaceLatitude),
		Longitude: command.SetPtr(body.DeathPlaceLongitude),
		Origin:    coordinateOriginFromGenerated(body.DeathPlaceCoordinatesOrigin),
	}
	if body.LivingOverride != nil {
		input.LivingOverride = string(*body.LivingOverride)
	}
	input.Private = body.Private != nil && *body.Private
	return input
}

// CreatePerson implements StrictServerInterface.
func (ss *StrictServer) CreatePerson(ctx context.Context, request CreatePersonRequestObject) (CreatePersonResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}
	writer := ss.branchWriter(branch)
	scope := branchScopeID(branch)

	result, err := writer.CreatePerson(ctx, personCreateInputFromGenerated(*request.Body))
	if err != nil {
		return nil, err
	}

	person, err := ss.server.personService.GetPersonCore(ctx, scope, result.ID)
	if err != nil {
		return nil, err
	}

	return CreatePerson201JSONResponse(convertQueryPersonToGenerated(*person)), nil
}

// AddPersonRelative implements StrictServerInterface.
func (ss *StrictServer) AddPersonRelative(ctx context.Context, request AddPersonRelativeRequestObject) (AddPersonRelativeResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}
	scope := branchScopeID(branch)

	checkIDs := []uuid.UUID{request.Id}
	if request.Body.ExistingPersonId != nil {
		checkIDs = append(checkIDs, *request.Body.ExistingPersonId)
	}
	for _, id := range checkIDs {
		person, err := ss.server.readStore.GetPerson(ctx, scope, id)
		if err != nil {
			return nil, err
		}
		if !personFound(person) {
			return AddPersonRelative404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
	}

	input := command.AddRelativeInput{
		TargetPersonID:   request.Id,
		Relation:         command.RelativeRelation(request.Body.Relation),
		ExistingPersonID: request.Body.ExistingPersonId,
		FamilyID:         request.Body.FamilyId,
	}
	if request.Body.Person != nil {
		p := personCreateInputFromGenerated(*request.Body.Person)
		input.Person = &p
	}
	if request.Body.SharedParent != nil {
		sp := personCreateInputFromGenerated(*request.Body.SharedParent)
		input.SharedParent = &sp
	}
	if request.Body.RelationshipType != nil {
		input.RelationshipType = string(*request.Body.RelationshipType)
	}
	if request.Body.MarriageDate != nil {
		input.MarriageDate = *request.Body.MarriageDate
	}
	if request.Body.ChildRelationshipType != nil {
		input.ChildRelationType = string(*request.Body.ChildRelationshipType)
	}
	if request.Body.TargetChildRelationshipType != nil {
		input.TargetChildRelationType = string(*request.Body.TargetChildRelationshipType)
	}

	result, err := ss.branchWriter(branch).AddRelative(ctx, input)
	if err != nil {
		if errors.Is(err, command.ErrPersonNotFound) || errors.Is(err, command.ErrFamilyNotFound) {
			return AddPersonRelative404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: err.Error(),
			}}, nil
		}
		return nil, err
	}

	person := query.PersonFromReadModel(ctx, result.Person)

	return AddPersonRelative201JSONResponse{
		Person:         convertQueryPersonToGenerated(person),
		FamilyId:       result.FamilyID,
		SharedParentId: result.SharedParentID,
	}, nil
}

// GetPerson implements StrictServerInterface.
func (ss *StrictServer) GetPerson(ctx context.Context, request GetPersonRequestObject) (GetPersonResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	person, err := ss.server.personService.GetPerson(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetPerson404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	detail := convertQueryPersonDetailToGenerated(person)
	slots := photoSlots{}
	slots.add(detail.Id, detail.Redacted, &detail.ProfilePhotoId)
	if err := ss.profilePhotoIDs(ctx, branchScopeID(branch), slots); err != nil {
		return nil, err
	}
	return GetPerson200JSONResponse(detail), nil
}

// UpdatePerson implements StrictServerInterface.
func (ss *StrictServer) UpdatePerson(ctx context.Context, request UpdatePersonRequestObject) (UpdatePersonResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.UpdatePersonInput{
		ID:      request.Id,
		Version: request.Body.Version,
	}

	if request.Body.GivenName != nil {
		input.GivenName = request.Body.GivenName
	}
	input.Surname = patchOf(request.Body.Surname)
	input.Gender = patchString(request.Body.Gender)
	input.BirthDate = patchOf(request.Body.BirthDate)
	input.BirthPlace = patchOf(request.Body.BirthPlace)
	input.DeathDate = patchOf(request.Body.DeathDate)
	input.DeathPlace = patchOf(request.Body.DeathPlace)
	input.BirthPlaceCoordinates = command.CoordinatesPatch{
		Latitude:  patchOf(request.Body.BirthPlaceLatitude),
		Longitude: patchOf(request.Body.BirthPlaceLongitude),
		Origin:    coordinateOriginFromGenerated(request.Body.BirthPlaceCoordinatesOrigin),
	}
	input.DeathPlaceCoordinates = command.CoordinatesPatch{
		Latitude:  patchOf(request.Body.DeathPlaceLatitude),
		Longitude: patchOf(request.Body.DeathPlaceLongitude),
		Origin:    coordinateOriginFromGenerated(request.Body.DeathPlaceCoordinatesOrigin),
	}
	input.Notes = notesPatch(request.Body.Notes)
	input.BirthNotes = notesPatch(request.Body.BirthNotes)
	input.DeathNotes = notesPatch(request.Body.DeathNotes)
	input.ResearchStatus = patchString(request.Body.ResearchStatus)
	input.LivingOverride = patchString(request.Body.LivingOverride)
	input.Private = request.Body.Private

	_, err = ss.branchWriter(branch).UpdatePerson(ctx, input)
	if err != nil {
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return UpdatePerson409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - entity was modified",
			}}, nil
		}
		if errors.Is(err, query.ErrNotFound) {
			return UpdatePerson404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	person, err := ss.server.personService.GetPersonCore(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}

	return UpdatePerson200JSONResponse(convertQueryPersonToGenerated(*person)), nil
}

// DeletePerson implements StrictServerInterface.
func (ss *StrictServer) DeletePerson(ctx context.Context, request DeletePersonRequestObject) (DeletePersonResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	// Get current version since DELETE doesn't accept version parameter per OpenAPI spec
	person, err := ss.server.personService.GetPersonCore(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return DeletePerson404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	err = ss.branchWriter(branch).DeletePerson(ctx, command.DeletePersonInput{
		ID:      request.Id,
		Version: person.Version,
	})
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return DeletePerson404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	return DeletePerson204Response{}, nil
}

// GetCitationsForPerson implements StrictServerInterface.
func (ss *StrictServer) GetCitationsForPerson(ctx context.Context, request GetCitationsForPersonRequestObject) (GetCitationsForPersonResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	citations, err := ss.server.sourceService.GetCitationsForPerson(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetCitationsForPerson404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	items := make([]Citation, len(citations))
	for i, c := range citations {
		items[i] = convertQueryCitationToGenerated(c)
	}

	return GetCitationsForPerson200JSONResponse{
		Citations: items,
		Total:     len(items),
	}, nil
}

// GetPersonHistory implements StrictServerInterface.
//
// With ?branch= the person is resolved through the branch overlay, so a person
// created on the branch has a history there (#823), and the history is the
// branch's view of the stream (#824, HistoryService.GetEntityHistoryOn).
func (ss *StrictServer) GetPersonHistory(ctx context.Context, request GetPersonHistoryRequestObject) (GetPersonHistoryResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	person, err := ss.server.readStore.GetPerson(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if !personFound(person) {
		return GetPersonHistory404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Person not found",
		}}, nil
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.historyService.GetEntityHistoryOn(ctx, branchScopeID(branch), "person", request.Id, limit, offset)
	if err != nil {
		return nil, err
	}

	return GetPersonHistory200JSONResponse(convertHistoryResult(result)), nil
}

// ListPersonMedia implements StrictServerInterface.
func (ss *StrictServer) ListPersonMedia(ctx context.Context, request ListPersonMediaRequestObject) (ListPersonMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	person, err := ss.server.readStore.GetPerson(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if !personFound(person) {
		return ListPersonMedia404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Person not found",
		}}, nil
	}

	list, err := ss.listPersonMedia(ctx, branch, request.Id, request.Params.Limit, request.Params.Offset)
	if err != nil {
		return nil, err
	}
	return ListPersonMedia200JSONResponse(list), nil
}

// ListFamilyMedia implements StrictServerInterface. A private family is not
// found; a family with a protected partner lists nothing (ADR-008 §3).
func (ss *StrictServer) ListFamilyMedia(ctx context.Context, request ListFamilyMediaRequestObject) (ListFamilyMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	family, err := ss.server.readStore.GetFamily(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if family == nil {
		return ListFamilyMedia404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Family not found",
		}}, nil
	}

	list, err := ss.listOwnerMedia(ctx, branch, "family", request.Id, request.Params.Limit, request.Params.Offset)
	if err != nil {
		return nil, err
	}
	return ListFamilyMedia200JSONResponse(list), nil
}

// ListSourceMedia implements StrictServerInterface. A source the principal
// may not see is not found (ADR-008 §3).
func (ss *StrictServer) ListSourceMedia(ctx context.Context, request ListSourceMediaRequestObject) (ListSourceMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	source, err := ss.server.readStore.GetSource(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return ListSourceMedia404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Source not found",
		}}, nil
	}

	list, err := ss.listOwnerMedia(ctx, branch, "source", request.Id, request.Params.Limit, request.Params.Offset)
	if err != nil {
		return nil, err
	}
	return ListSourceMedia200JSONResponse(list), nil
}

// listOwnerMedia lists one page of the media the owner ownerType/id holds in
// the branch's view, newest first. The caller has found the owner.
func (ss *StrictServer) listOwnerMedia(ctx context.Context, branch *domain.Branch, ownerType string, id uuid.UUID, limitParam, offsetParam *int) (MediaList, error) {
	limit := 20
	offset := 0
	if limitParam != nil {
		limit = *limitParam
	}
	if offsetParam != nil {
		offset = *offsetParam
	}

	items, total, err := ss.server.readStore.ListMediaForEntity(ctx, ownerType, id, repository.ListOptions{
		Limit:    limit,
		Offset:   offset,
		BranchID: branchScopeID(branch),
	})
	if err != nil {
		return MediaList{}, err
	}
	if err := ss.showMediaContent(ctx, branchScopeID(branch), items); err != nil {
		return MediaList{}, err
	}

	mediaItems := make([]Media, len(items))
	for i, m := range items {
		mediaItems[i] = convertMediaReadModelToGenerated(m)
	}
	return MediaList{Items: mediaItems, Total: total}, nil
}

// UploadPersonMedia implements StrictServerInterface.
func (ss *StrictServer) UploadPersonMedia(ctx context.Context, request UploadPersonMediaRequestObject) (UploadPersonMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	person, err := ss.server.readStore.GetPerson(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if person == nil {
		return UploadPersonMedia404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Person not found",
		}}, nil
	}

	media, badRequest, err := ss.uploadOwnerMedia(ctx, branch, "person", request.Id, request.Body)
	if body, ok := fileTooLargeBody(err); ok {
		return UploadPersonMedia413JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	if badRequest != "" {
		return UploadPersonMedia400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: badRequest,
		}}, nil
	}
	return UploadPersonMedia201JSONResponse(media), nil
}

// UploadFamilyMedia implements StrictServerInterface (#1538).
func (ss *StrictServer) UploadFamilyMedia(ctx context.Context, request UploadFamilyMediaRequestObject) (UploadFamilyMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	family, err := ss.server.readStore.GetFamily(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if family == nil {
		return UploadFamilyMedia404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Family not found",
		}}, nil
	}

	media, badRequest, err := ss.uploadOwnerMedia(ctx, branch, "family", request.Id, request.Body)
	if body, ok := fileTooLargeBody(err); ok {
		return UploadFamilyMedia413JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	if badRequest != "" {
		return UploadFamilyMedia400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: badRequest,
		}}, nil
	}
	return UploadFamilyMedia201JSONResponse(media), nil
}

// UploadSourceMedia implements StrictServerInterface (#1538).
func (ss *StrictServer) UploadSourceMedia(ctx context.Context, request UploadSourceMediaRequestObject) (UploadSourceMediaResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	source, err := ss.server.readStore.GetSource(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return UploadSourceMedia404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Source not found",
		}}, nil
	}

	media, badRequest, err := ss.uploadOwnerMedia(ctx, branch, "source", request.Id, request.Body)
	if body, ok := fileTooLargeBody(err); ok {
		return UploadSourceMedia413JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	if badRequest != "" {
		return UploadSourceMedia400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: badRequest,
		}}, nil
	}
	return UploadSourceMedia201JSONResponse(media), nil
}

// uploadOwnerMedia creates a media item for the owner ownerType/id from an
// upload body, in the branch's view, and returns it. The caller has found the
// owner. It returns a non-empty badRequest message for a malformed upload, and
// a *fileTooLargeError for a file over the server's limit.
func (ss *StrictServer) uploadOwnerMedia(ctx context.Context, branch *domain.Branch, ownerType string, id uuid.UUID, body *multipart.Reader) (Media, string, error) {
	if body == nil {
		return Media{}, "No file uploaded", nil
	}

	form, badRequest, err := readMediaUploadForm(body, ss.server.config.MediaMaxFileSize())
	if err != nil || badRequest != "" {
		return Media{}, badRequest, err
	}

	result, err := ss.branchWriter(branch).UploadMedia(ctx, command.UploadMediaInput{
		EntityType:   ownerType,
		EntityID:     id,
		Title:        form.title,
		Description:  form.description,
		MediaType:    form.mediaType,
		Filename:     form.filename,
		FileData:     form.fileData,
		Private:      form.private,
		ProfilePhoto: form.profilePhoto,
	})
	if err != nil {
		return Media{}, "", err
	}

	media, err := ss.server.readStore.GetMedia(ctx, branchScopeID(branch), result.ID)
	if err != nil {
		return Media{}, "", err
	}
	if media == nil {
		return Media{}, "", errors.New("failed to retrieve created media")
	}
	return convertMediaReadModelToGenerated(*media), "", nil
}

// maxMediaFormFieldSize caps each text part of a media upload (title,
// description, media_type), so a client cannot make the handler buffer an
// unbounded field.
const maxMediaFormFieldSize = 64 << 10

// fileTooLargeError is a media upload or GEDCOM import whose file is over the
// server's limit, in bytes, which is a whole number of megabytes.
type fileTooLargeError struct{ limit int64 }

func (e *fileTooLargeError) Error() string {
	return fmt.Sprintf("File too large (max %d MB)", e.limit>>20)
}

// fileTooLargeBody returns the 413 body for err when it is a
// *fileTooLargeError.
func fileTooLargeBody(err error) (Error, bool) {
	var tooLarge *fileTooLargeError
	if !errors.As(err, &tooLarge) {
		return Error{}, false
	}
	return Error{Code: "file_too_large", Message: tooLarge.Error()}, true
}

// mediaUploadForm is a parsed media upload body.
type mediaUploadForm struct {
	title, description, mediaType string
	filename                      string
	fileData                      []byte
	private, profilePhoto         bool
}

// readMediaUploadForm reads a media upload (readMediaParts) and also refuses
// one with no title, which the spec requires of a new item.
func readMediaUploadForm(body *multipart.Reader, maxFileSize int64) (form mediaUploadForm, badRequest string, err error) {
	form, badRequest, err = readMediaParts(body, maxFileSize)
	if err != nil || badRequest != "" {
		return form, badRequest, err
	}
	if form.title == "" {
		return form, "title is required", nil
	}
	return form, "", nil
}

// readMediaParts reads every part of a media upload by its form name, in
// whatever order the client sent them (#1000). It returns a non-empty
// badRequest message when the upload is malformed: no file, or a text part over
// its size limit. A file over maxFileSize, the server's MEDIA_MAX_FILE_SIZE_MB
// (#1866), is a *fileTooLargeError.
func readMediaParts(body *multipart.Reader, maxFileSize int64) (form mediaUploadForm, badRequest string, err error) {
	hasFile := false
	for {
		part, err := body.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return form, "Failed to read the upload", nil
		}

		// Read at most one byte past each limit, so an oversized part is refused
		// without first buffering all of it in memory.
		limit := int64(maxMediaFormFieldSize)
		if part.FormName() == "file" {
			limit = maxFileSize
		}
		data, err := io.ReadAll(io.LimitReader(part, limit+1))
		_ = part.Close()
		if err != nil {
			return form, "", err
		}
		if int64(len(data)) > limit {
			if part.FormName() == "file" {
				return form, "", &fileTooLargeError{limit: limit}
			}
			return form, fmt.Sprintf("Field %q is too large", part.FormName()), nil
		}

		switch part.FormName() {
		case "file":
			hasFile = true
			form.filename = part.FileName()
			form.fileData = data
		case "title":
			form.title = strings.TrimSpace(string(data))
		case "description":
			form.description = string(data)
		case "media_type":
			form.mediaType = string(data)
		case "private", "profile_photo":
			// An empty value is a form's unchecked box: false, as when the
			// field is left out. Otherwise only true or false.
			var on bool
			switch strings.TrimSpace(string(data)) {
			case "", "false":
			case "true":
				on = true
			default:
				return form, fmt.Sprintf("Field %q must be true or false", part.FormName()), nil
			}
			if part.FormName() == "private" {
				form.private = on
			} else {
				form.profilePhoto = on
			}
		}
	}

	if !hasFile {
		return form, "No file uploaded", nil
	}
	return form, "", nil
}

// GetPersonNames implements StrictServerInterface.
func (ss *StrictServer) GetPersonNames(ctx context.Context, request GetPersonNamesRequestObject) (GetPersonNamesResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	names, err := ss.server.readStore.GetPersonNames(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}

	items := make([]PersonName, len(names))
	for i, n := range names {
		items[i] = convertPersonNameReadModelToGenerated(n)
	}

	return GetPersonNames200JSONResponse{
		Items: items,
		Total: len(items),
	}, nil
}

// GetPersonLifeEvents implements StrictServerInterface.
func (ss *StrictServer) GetPersonLifeEvents(ctx context.Context, request GetPersonLifeEventsRequestObject) (GetPersonLifeEventsResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	events, err := ss.server.personService.ListLifeEvents(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetPersonLifeEvents404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	list, err := ss.lifeEventList(ctx, branchScopeID(branch), events)
	if err != nil {
		return nil, err
	}
	return GetPersonLifeEvents200JSONResponse(list), nil
}

// GetFamilyLifeEvents implements StrictServerInterface.
func (ss *StrictServer) GetFamilyLifeEvents(ctx context.Context, request GetFamilyLifeEventsRequestObject) (GetFamilyLifeEventsResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	events, err := ss.server.familyService.ListLifeEvents(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetFamilyLifeEvents404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Family not found",
			}}, nil
		}
		return nil, err
	}

	list, err := ss.lifeEventList(ctx, branchScopeID(branch), events)
	if err != nil {
		return nil, err
	}
	return GetFamilyLifeEvents200JSONResponse(list), nil
}

// CreatePersonLifeEvent implements StrictServerInterface.
func (ss *StrictServer) CreatePersonLifeEvent(ctx context.Context, request CreatePersonLifeEventRequestObject) (CreatePersonLifeEventResponseObject, error) {
	event, err := ss.createLifeEvent(ctx, request.Params.Branch, command.CreateLifeEventInput{PersonID: &request.Id}, request.Body)
	if err != nil {
		return nil, err
	}
	return CreatePersonLifeEvent201JSONResponse(event), nil
}

// CreateFamilyLifeEvent implements StrictServerInterface.
func (ss *StrictServer) CreateFamilyLifeEvent(ctx context.Context, request CreateFamilyLifeEventRequestObject) (CreateFamilyLifeEventResponseObject, error) {
	event, err := ss.createLifeEvent(ctx, request.Params.Branch, command.CreateLifeEventInput{FamilyID: &request.Id}, request.Body)
	if err != nil {
		return nil, err
	}
	return CreateFamilyLifeEvent201JSONResponse(event), nil
}

// createLifeEvent creates the life event body describes for input's owner on
// the requested branch scope and returns it as stored. An unknown owner
// (command.ErrPersonNotFound, command.ErrFamilyNotFound) and invalid input
// are left to the error handler, which answers 404 and 400 with the rejected
// field's details.
func (ss *StrictServer) createLifeEvent(ctx context.Context, branchParam *BranchScope, input command.CreateLifeEventInput, body *LifeEventCreate) (LifeEvent, error) {
	branch, err := ss.resolveBranchScope(ctx, branchParam, branchScopeWrite)
	if err != nil {
		return LifeEvent{}, err
	}
	input.FactType = domain.FactType(body.FactType)
	input.TypeDetail = stringValue(body.TypeDetail)
	if body.Date != nil {
		input.Date = *body.Date
	}
	input.Place = stringValue(body.Place)
	input.PlaceLatitude, input.PlaceLongitude = body.PlaceLatitude, body.PlaceLongitude
	input.Description = stringValue(body.Description)
	input.Cause = stringValue(body.Cause)
	input.Age = stringValue(body.Age)
	input.Notes = notesInput(body.Notes)

	result, err := ss.branchWriter(branch).CreateLifeEvent(ctx, input)
	if err != nil {
		return LifeEvent{}, err
	}
	return ss.storedLifeEvent(ctx, branchScopeID(branch), result.ID)
}

// UpdateLifeEvent implements StrictServerInterface.
func (ss *StrictServer) UpdateLifeEvent(ctx context.Context, request UpdateLifeEventRequestObject) (UpdateLifeEventResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}
	body := request.Body
	_, err = ss.branchWriter(branch).UpdateLifeEvent(ctx, command.UpdateLifeEventInput{
		ID:             request.Id,
		TypeDetail:     patchOf(body.TypeDetail),
		Date:           patchString(body.Date),
		Place:          patchOf(body.Place),
		PlaceLatitude:  patchOf(body.PlaceLatitude),
		PlaceLongitude: patchOf(body.PlaceLongitude),
		Description:    patchOf(body.Description),
		Cause:          patchOf(body.Cause),
		Age:            patchOf(body.Age),
		Notes:          notesPatch(body.Notes),
		Version:        body.Version,
	})
	if errors.Is(err, command.ErrLifeEventNotFound) {
		return UpdateLifeEvent404JSONResponse{NotFoundJSONResponse{Code: CodeNotFound, Message: "Life event not found"}}, nil
	}
	if err != nil {
		return nil, err
	}
	event, err := ss.storedLifeEvent(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	return UpdateLifeEvent200JSONResponse(event), nil
}

// lifeEventCitedMessage is the refusal for deleting a cited life event. A
// citation's stored source title can be empty (one projected before its
// source), so the message then names no title.
func lifeEventCitedMessage(sourceTitle string) string {
	if sourceTitle == "" {
		return "Life event is cited from a source and cannot be deleted. Remove or move that citation first."
	}
	return fmt.Sprintf("Life event is cited from the source %q and cannot be deleted. Remove or move that citation first.", sourceTitle)
}

// DeleteLifeEvent implements StrictServerInterface.
func (ss *StrictServer) DeleteLifeEvent(ctx context.Context, request DeleteLifeEventRequestObject) (DeleteLifeEventResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}
	err = ss.branchWriter(branch).DeleteLifeEvent(ctx, request.Id, request.Params.Version, "")
	var cited *command.LifeEventCitedError
	switch {
	case errors.As(err, &cited):
		// Points to the citation that blocks the delete (#1949). It must stay
		// before the ErrLifeEventHasCitations case, which it unwraps to.
		return DeleteLifeEvent409JSONResponse{ConflictJSONResponse{
			Code:    CodeConflict,
			Message: lifeEventCitedMessage(cited.SourceTitle),
			Details: optionalDetails(map[string]any{"citation_id": cited.CitationID.String(), "source_id": cited.SourceID.String()}),
		}}, nil
	case errors.Is(err, command.ErrLifeEventNotFound):
		return DeleteLifeEvent404JSONResponse{NotFoundJSONResponse{Code: CodeNotFound, Message: "Life event not found"}}, nil
	case errors.Is(err, command.ErrLifeEventHasCitations):
		return DeleteLifeEvent409JSONResponse{ConflictJSONResponse{Code: CodeConflict, Message: "Life event has citations and cannot be deleted"}}, nil
	case errors.Is(err, command.ErrLifeEventHasEvidence):
		return DeleteLifeEvent409JSONResponse{ConflictJSONResponse{Code: CodeConflict, Message: "Life event has evidence analyses, conflicts or proof summaries and cannot be deleted"}}, nil
	case errors.Is(err, command.ErrLifeEventHasAssociations):
		return DeleteLifeEvent409JSONResponse{ConflictJSONResponse{Code: CodeConflict, Message: "Life event has associations and cannot be deleted"}}, nil
	case err != nil:
		return nil, err
	}
	return DeleteLifeEvent204Response{}, nil
}

// storedLifeEvent reads back a life event a command just wrote on branchID,
// in the list's response form (lifeEventList).
func (ss *StrictServer) storedLifeEvent(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (LifeEvent, error) {
	e, err := ss.server.readStore.GetEvent(ctx, branchID, id)
	if err != nil {
		return LifeEvent{}, err
	}
	if e == nil {
		return LifeEvent{}, fmt.Errorf("life event %s not found after write", id)
	}
	list, err := ss.lifeEventList(ctx, branchID, []repository.EventReadModel{*e})
	if err != nil {
		return LifeEvent{}, err
	}
	return list.Items[0], nil
}

// AddPersonName implements StrictServerInterface.
func (ss *StrictServer) AddPersonName(ctx context.Context, request AddPersonNameRequestObject) (AddPersonNameResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.AddNameInput{
		PersonID:  request.Id,
		GivenName: request.Body.GivenName,
		Surname:   request.Body.Surname,
	}
	if request.Body.NamePrefix != nil {
		input.NamePrefix = *request.Body.NamePrefix
	}
	if request.Body.NameSuffix != nil {
		input.NameSuffix = *request.Body.NameSuffix
	}
	if request.Body.SurnamePrefix != nil {
		input.SurnamePrefix = *request.Body.SurnamePrefix
	}
	if request.Body.Nickname != nil {
		input.Nickname = *request.Body.Nickname
	}
	// NameType is required (not a pointer) per OpenAPI spec
	input.NameType = string(request.Body.NameType)
	if request.Body.NameTypePhrase != nil {
		input.NameTypePhrase = *request.Body.NameTypePhrase
	}
	if request.Body.IsPrimary != nil {
		input.IsPrimary = *request.Body.IsPrimary
	}
	input.Notes = notesInput(request.Body.Notes)

	result, err := ss.branchWriter(branch).AddName(ctx, input)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return AddPersonName404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	name, err := ss.server.readStore.GetPersonName(ctx, branchScopeID(branch), result.ID)
	if err != nil {
		return nil, err
	}

	return AddPersonName201JSONResponse(convertPersonNameReadModelToGenerated(*name)), nil
}

// UpdatePersonName implements StrictServerInterface.
func (ss *StrictServer) UpdatePersonName(ctx context.Context, request UpdatePersonNameRequestObject) (UpdatePersonNameResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	var nameType *string
	if request.Body.NameType != nil {
		nt := string(*request.Body.NameType)
		nameType = &nt
	}

	input := command.UpdateNameInput{
		PersonID:       request.Id,
		NameID:         request.NameId,
		GivenName:      request.Body.GivenName,
		Surname:        request.Body.Surname,
		NamePrefix:     patchOf(request.Body.NamePrefix),
		NameSuffix:     patchOf(request.Body.NameSuffix),
		SurnamePrefix:  patchOf(request.Body.SurnamePrefix),
		Nickname:       patchOf(request.Body.Nickname),
		NameType:       nameType,
		NameTypePhrase: patchOf(request.Body.NameTypePhrase),
		IsPrimary:      request.Body.IsPrimary,
		Notes:          notesPatch(request.Body.Notes),
	}

	_, err = ss.branchWriter(branch).UpdateName(ctx, input)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return UpdatePersonName404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person or name not found",
			}}, nil
		}
		return nil, err
	}

	name, err := ss.server.readStore.GetPersonName(ctx, branchScopeID(branch), request.NameId)
	if err != nil {
		return nil, err
	}

	return UpdatePersonName200JSONResponse(convertPersonNameReadModelToGenerated(*name)), nil
}

// DeletePersonName implements StrictServerInterface.
func (ss *StrictServer) DeletePersonName(ctx context.Context, request DeletePersonNameRequestObject) (DeletePersonNameResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	err = ss.branchWriter(branch).DeleteName(ctx, command.DeleteNameInput{
		PersonID: request.Id,
		NameID:   request.NameId,
	})
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return DeletePersonName404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person or name not found",
			}}, nil
		}
		if errors.Is(err, command.ErrCannotDeleteLast) {
			return DeletePersonName409JSONResponse{
				Code:    CodeConflict,
				Message: "A person must keep at least one name, so the only name cannot be deleted",
			}, nil
		}
		if errors.Is(err, command.ErrCannotDeletePrimary) {
			return DeletePersonName409JSONResponse{
				Code:    CodeConflict,
				Message: "The primary name cannot be deleted; make another name primary first",
			}, nil
		}
		return nil, err
	}

	return DeletePersonName204Response{}, nil
}

// GetPersonRestorePoints implements StrictServerInterface.
//
// Restore points are mainline-only (ADR-005): a ?branch= scope is refused with
// 409 rollback_mainline_only.
func (ss *StrictServer) GetPersonRestorePoints(ctx context.Context, request GetPersonRestorePointsRequestObject) (GetPersonRestorePointsResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	if branch != nil {
		return GetPersonRestorePoints409JSONResponse(errRollbackMainlineOnly), nil
	}

	person, err := ss.server.readStore.GetPerson(ctx, domain.MainBranchID, request.Id)
	if err != nil {
		return nil, err
	}
	if !personFound(person) {
		shown, err := ss.server.rollbackService.ShownDeleted(ctx, "Person", request.Id)
		if err != nil {
			return nil, err
		}
		if !shown {
			return GetPersonRestorePoints404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.rollbackService.GetRestorePoints(ctx, "Person", request.Id, limit, offset)
	if err != nil {
		if errors.Is(err, query.ErrNoEvents) {
			return GetPersonRestorePoints404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "No history found for this entity",
			}}, nil
		}
		return nil, err
	}

	return GetPersonRestorePoints200JSONResponse(convertRestorePointsResult(result)), nil
}

// RollbackPerson implements StrictServerInterface.
//
// Rollback is mainline-only (ADR-005). A ?branch= scope reaches the
// branch-scoped command handler, which refuses with
// command.ErrRollbackNotBranchScoped before reading or writing anything; that
// maps to 409 rollback_mainline_only. The mainline pre-checks are skipped on a
// branch so the refusal is what the client sees, even for an entity that
// exists only on the branch.
func (ss *StrictServer) RollbackPerson(ctx context.Context, request RollbackPersonRequestObject) (RollbackPersonResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	if branch == nil && request.Body.TargetVersion < 1 {
		return RollbackPerson400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "target_version must be a positive integer",
		}}, nil
	}

	result, err := ss.branchWriter(branch).RollbackPerson(ctx, request.Id, request.Body.TargetVersion)
	if err != nil {
		return handleRollbackErrorStrict[RollbackPersonResponseObject](err,
			func(e Error) RollbackPersonResponseObject {
				return RollbackPerson400JSONResponse{BadRequestJSONResponse(e)}
			},
			func(e Error) RollbackPersonResponseObject {
				return RollbackPerson404JSONResponse{NotFoundJSONResponse(e)}
			},
			func(e Error) RollbackPersonResponseObject { return RollbackPerson409JSONResponse(e) },
		)
	}

	return RollbackPerson200JSONResponse(convertRollbackResult(result, "Person rolled back successfully")), nil
}

// ============================================================================
// Quality endpoints
// ============================================================================

// GetQualityOverview implements StrictServerInterface.
func (ss *StrictServer) GetQualityOverview(ctx context.Context, request GetQualityOverviewRequestObject) (GetQualityOverviewResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	result, err := ss.server.qualityService.GetQualityOverviewOn(ctx, branchScopeID(branch))
	if err != nil {
		return nil, err
	}

	topIssues := make([]QualityIssue, len(result.TopIssues))
	for i, issue := range result.TopIssues {
		topIssues[i] = QualityIssue{
			Issue: issue.Issue,
			Count: issue.Count,
		}
	}

	lowestScoring := make([]PersonScore, len(result.LowestScoring))
	for i, p := range result.LowestScoring {
		lowestScoring[i] = PersonScore{
			PersonId:          p.PersonID,
			GivenName:         p.GivenName,
			Surname:           p.Surname,
			CompletenessScore: float32(p.CompletenessScore),
			Issues:            p.Issues,
		}
	}

	rs := result.ResearchStatusCounts
	return GetQualityOverview200JSONResponse{
		TotalPersons:        result.TotalPersons,
		AverageCompleteness: float32(result.AverageCompleteness),
		RecordsWithIssues:   result.RecordsWithIssues,
		TopIssues:           topIssues,
		ResearchStatusCounts: ResearchStatusCounts{
			Certain:  rs.Certain,
			Probable: rs.Probable,
			Possible: rs.Possible,
			Unknown:  rs.Unknown,
			Unset:    rs.Unset,
		},
		LowestScoring: lowestScoring,
	}, nil
}

// GetPersonQuality implements StrictServerInterface.
func (ss *StrictServer) GetPersonQuality(ctx context.Context, request GetPersonQualityRequestObject) (GetPersonQualityResponseObject, error) {
	result, err := ss.server.qualityService.GetPersonQuality(ctx, request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetPersonQuality404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	issues := result.Issues
	if issues == nil {
		issues = []string{}
	}
	suggestions := result.Suggestions
	if suggestions == nil {
		suggestions = []string{}
	}

	return GetPersonQuality200JSONResponse{
		PersonId:          result.PersonID,
		CompletenessScore: float32(result.CompletenessScore),
		Issues:            issues,
		Suggestions:       suggestions,
	}, nil
}

// GetDiscoveryFeed implements StrictServerInterface.
func (ss *StrictServer) GetDiscoveryFeed(ctx context.Context, request GetDiscoveryFeedRequestObject) (GetDiscoveryFeedResponseObject, error) {
	limit := 20
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}

	result, err := ss.server.qualityService.GetDiscoveryFeed(ctx, limit)
	if err != nil {
		return nil, err
	}

	apiItems := make([]DiscoverySuggestion, len(result.Items))
	for i, item := range result.Items {
		apiItems[i] = DiscoverySuggestion{
			Type:        DiscoverySuggestionType(item.Type),
			Title:       item.Title,
			Description: item.Description,
			ActionUrl:   item.ActionURL,
			Priority:    item.Priority,
		}
		if item.PersonID != "" {
			id, parseErr := uuid.Parse(item.PersonID)
			if parseErr == nil {
				apiItems[i].PersonId = &id
			}
		}
		if item.PersonName != "" {
			name := item.PersonName
			apiItems[i].PersonName = &name
		}
	}

	return GetDiscoveryFeed200JSONResponse{
		Items: apiItems,
		Total: result.Total,
	}, nil
}

// GetQualityReport implements StrictServerInterface.
func (ss *StrictServer) GetQualityReport(ctx context.Context, request GetQualityReportRequestObject) (GetQualityReportResponseObject, error) {
	result, err := ss.server.validationService.GetQualityReport(ctx)
	if err != nil {
		return nil, err
	}

	// Map domain type to API type
	topIssues := make([]QualityReportIssue, len(result.TopIssues))
	for i, issue := range result.TopIssues {
		topIssues[i] = QualityReportIssue{
			Code:  issue.Code,
			Count: issue.Count,
		}
	}

	return GetQualityReport200JSONResponse{
		TotalIndividuals:  result.TotalIndividuals,
		TotalFamilies:     result.TotalFamilies,
		TotalSources:      result.TotalSources,
		BirthDateCoverage: float32(result.BirthDateCoverage),
		DeathDateCoverage: float32(result.DeathDateCoverage),
		SourceCoverage:    float32(result.SourceCoverage),
		ErrorCount:        result.ErrorCount,
		WarningCount:      result.WarningCount,
		InfoCount:         result.InfoCount,
		TopIssues:         topIssues,
	}, nil
}

// maxSkipRules is the maxItems openapi.yaml documents for skip_rules.
const maxSkipRules = 50

// GetValidationIssues implements StrictServerInterface.
func (ss *StrictServer) GetValidationIssues(ctx context.Context, request GetValidationIssuesRequestObject) (GetValidationIssuesResponseObject, error) {
	// Extract severity filter from params (optional)
	var severityFilter string
	if request.Params.Severity != nil {
		severityFilter = string(*request.Params.Severity)
	}

	var skipRules []string
	if request.Params.SkipRules != nil {
		skipRules = *request.Params.SkipRules
	}
	if len(skipRules) > maxSkipRules {
		return GetValidationIssues400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: fmt.Sprintf("skip_rules takes at most %d codes", maxSkipRules),
		}}, nil
	}

	// Extract limit/offset with defaults matching the OpenAPI spec.
	limit := 100
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	page, err := ss.server.validationService.GetValidationIssues(ctx, severityFilter, limit, offset, skipRules...)
	if err != nil {
		return nil, err
	}

	// Map to API types
	issues := make([]ValidationIssue, len(page.Issues))
	for i, r := range page.Issues {
		issues[i] = ValidationIssue{
			Severity:        ValidationIssueSeverity(r.Severity),
			Code:            r.Code,
			Message:         r.Message,
			RecordId:        r.RecordID,
			RelatedRecordId: r.RelatedRecordID,
		}
		if r.RecordType != "" {
			recordType := ValidationIssueRecordType(r.RecordType)
			issues[i].RecordType = &recordType
			issues[i].RecordName = &r.RecordName
		}
		if r.RelatedRecordType != "" {
			relatedType := ValidationIssueRelatedRecordType(r.RelatedRecordType)
			issues[i].RelatedRecordType = &relatedType
			issues[i].RelatedRecordName = &r.RelatedRecordName
		}
	}

	return GetValidationIssues200JSONResponse{
		Issues:       issues,
		Total:        page.Total,
		ErrorCount:   page.ErrorCount,
		WarningCount: page.WarningCount,
		InfoCount:    page.InfoCount,
	}, nil
}

// GetPersonsDuplicates implements StrictServerInterface.
func (ss *StrictServer) GetPersonsDuplicates(ctx context.Context, request GetPersonsDuplicatesRequestObject) (GetPersonsDuplicatesResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	// Extract limit/offset from params with defaults
	limit := 100
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	results, total, err := ss.server.validationService.FindDuplicatesOn(ctx, branchScopeID(branch), limit, offset)
	if err != nil {
		return nil, err
	}

	// Map to API types
	duplicates := make([]DuplicatePair, len(results))
	for i, r := range results {
		duplicates[i] = DuplicatePair{
			Person1Id:    r.Person1ID,
			Person1Name:  r.Person1Name,
			Person2Id:    r.Person2ID,
			Person2Name:  r.Person2Name,
			Confidence:   float32(r.Confidence),
			MatchReasons: r.MatchReasons,
		}
	}

	return GetPersonsDuplicates200JSONResponse{
		Duplicates: duplicates,
		Total:      total,
	}, nil
}

// MergePersons implements StrictServerInterface.
func (ss *StrictServer) MergePersons(ctx context.Context, request MergePersonsRequestObject) (MergePersonsResponseObject, error) {
	// A branch-scoped merge (#834) reads both persons and lands on the branch
	// only; main is untouched until the branch merges.
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	// Build field resolution map
	var fieldResolution map[string]string
	if request.Body.FieldResolution != nil {
		fieldResolution = make(map[string]string)
		for k, v := range *request.Body.FieldResolution {
			fieldResolution[k] = string(v)
		}
	}

	// Call command handler
	result, err := ss.branchWriter(branch).MergePersons(ctx, command.MergePersonsInput{
		SurvivorID:      request.Body.SurvivorId,
		MergedID:        request.Body.MergedId,
		SurvivorVersion: request.Body.SurvivorVersion,
		MergedVersion:   request.Body.MergedVersion,
		FieldResolution: fieldResolution,
	})
	if err != nil {
		if errors.Is(err, command.ErrSamePersonMerge) {
			return MergePersons400JSONResponse{BadRequestJSONResponse{
				Code:    "bad_request",
				Message: "Cannot merge a person with themselves",
			}}, nil
		}
		if errors.Is(err, command.ErrPersonNotFound) {
			return MergePersons404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: err.Error(),
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return MergePersons409JSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - one or both persons, or a family they are children of, were modified",
			}, nil
		}
		if errors.Is(err, command.ErrCircularMerge) {
			return MergePersons409JSONResponse{
				Code:    CodeConflict,
				Message: "Cannot merge: persons have an ancestor-descendant relationship",
			}, nil
		}
		if errors.Is(err, command.ErrChildFamilyConflict) {
			return MergePersons409JSONResponse{
				Code:    CodeConflict,
				Message: "Cannot merge: both persons are children in different families",
			}, nil
		}
		return nil, err
	}
	ss.followHomePersonMerge(ctx, branch, request.Body.MergedId, result.SurvivorID)

	// Get updated survivor person, as the scope the merge was made on sees it.
	person, err := ss.server.personService.GetPersonCore(ctx, branchScopeID(branch), result.SurvivorID)
	if err != nil {
		return nil, err
	}

	return MergePersons200JSONResponse{
		Person:       convertQueryPersonToGenerated(*person),
		MergeSummary: convertMergeSummary(result.Summary),
	}, nil
}

// convertMergeSummary converts a person merge's summary to its API form.
func convertMergeSummary(s command.MergeSummary) MergeSummary {
	dropped := make([]DroppedChildLinkValue, len(s.DroppedChildLinkValues))
	for i, d := range s.DroppedChildLinkValues {
		from := DroppedChildLinkValueDroppedFromMerged
		if d.FromSurvivor {
			from = DroppedChildLinkValueDroppedFromSurvivor
		}
		dropped[i] = DroppedChildLinkValue{
			FamilyId:    d.FamilyID,
			FamilyName:  strPtr(d.FamilyName),
			Field:       DroppedChildLinkValueField(d.Field),
			Value:       domain.NotesText(d.Value),
			KeptValue:   domain.NotesText(d.Kept),
			DroppedFrom: from,
		}
	}
	return MergeSummary{
		MergedPersonName:       s.MergedPersonName,
		FieldsUpdated:          append([]string{}, s.FieldsUpdated...), // [] rather than null when none
		FamiliesUpdated:        s.FamiliesUpdated,
		CitationsTransferred:   s.CitationsTransferred,
		NamesTransferred:       s.NamesTransferred,
		EventsTransferred:      s.EventsTransferred,
		MediaTransferred:       s.MediaTransferred,
		DroppedChildLinkValues: dropped,
	}
}

// DismissDuplicate implements StrictServerInterface.
func (ss *StrictServer) DismissDuplicate(ctx context.Context, request DismissDuplicateRequestObject) (DismissDuplicateResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}
	input := command.DismissDuplicateInput{Person1ID: request.Person1Id, Person2ID: request.Person2Id}
	if request.Body != nil && request.Body.Reason != nil {
		input.Reason = *request.Body.Reason
	}
	err = ss.branchWriter(branch).DismissDuplicate(ctx, input)
	switch {
	case err == nil:
		return DismissDuplicate204Response{}, nil
	case errors.Is(err, command.ErrInvalidInput):
		return DismissDuplicate400JSONResponse{BadRequestJSONResponse{Code: "bad_request", Message: err.Error()}}, nil
	case errors.Is(err, command.ErrPersonNotFound):
		return DismissDuplicate404JSONResponse{NotFoundJSONResponse{Code: "not_found", Message: err.Error()}}, nil
	default:
		return nil, err
	}
}

// RestoreDuplicate implements StrictServerInterface: it undoes a dismissal
// (#1036).
func (ss *StrictServer) RestoreDuplicate(ctx context.Context, request RestoreDuplicateRequestObject) (RestoreDuplicateResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}
	err = ss.branchWriter(branch).RestoreDuplicate(ctx, request.Person1Id, request.Person2Id)
	switch {
	case err == nil:
		return RestoreDuplicate204Response{}, nil
	case errors.Is(err, command.ErrInvalidInput):
		return RestoreDuplicate400JSONResponse{BadRequestJSONResponse{Code: "bad_request", Message: err.Error()}}, nil
	case errors.Is(err, command.ErrDuplicateNotDismissed):
		return RestoreDuplicate404JSONResponse{NotFoundJSONResponse{Code: "not_found", Message: "Duplicate pair is not dismissed"}}, nil
	default:
		return nil, err
	}
}

// ListDismissedDuplicates implements StrictServerInterface: the pairs marked
// not a duplicate in the scope's view (#1036).
func (ss *StrictServer) ListDismissedDuplicates(ctx context.Context, request ListDismissedDuplicatesRequestObject) (ListDismissedDuplicatesResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	limit, offset := 100, 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	page, err := ss.server.validationService.ListDismissedDuplicatesOn(ctx, branchScopeID(branch), limit, offset)
	if err != nil {
		return nil, err
	}
	dismissals := make([]DismissedDuplicate, len(page.Items))
	for i, d := range page.Items {
		dismissals[i] = DismissedDuplicate{
			Person1Id:   d.Person1ID,
			Person1Name: d.Person1Name,
			Person2Id:   d.Person2ID,
			Person2Name: d.Person2Name,
			DismissedAt: d.DismissedAt,
		}
		if d.Reason != "" {
			reason := d.Reason
			dismissals[i].Reason = &reason
		}
	}
	return ListDismissedDuplicates200JSONResponse{Dismissals: dismissals, Total: page.Total}, nil
}

// BatchMergePersons implements StrictServerInterface.
func (ss *StrictServer) BatchMergePersons(ctx context.Context, request BatchMergePersonsRequestObject) (BatchMergePersonsResponseObject, error) {
	if len(request.Body.Merges) == 0 {
		return BatchMergePersons400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "At least one merge operation is required",
		}}, nil
	}

	if len(request.Body.Merges) > 100 {
		return BatchMergePersons400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "Maximum 100 merge operations per batch",
		}}, nil
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}
	writer := ss.branchWriter(branch)

	results := make([]BatchMergeResult, len(request.Body.Merges))
	successful := 0
	failed := 0

	for i, mergeReq := range request.Body.Merges {
		// Build field resolution map
		var fieldResolution map[string]string
		if mergeReq.FieldResolution != nil {
			fieldResolution = make(map[string]string)
			for k, v := range *mergeReq.FieldResolution {
				fieldResolution[k] = string(v)
			}
		}

		// Attempt the merge
		result, err := writer.MergePersons(ctx, command.MergePersonsInput{
			SurvivorID:      mergeReq.SurvivorId,
			MergedID:        mergeReq.MergedId,
			SurvivorVersion: mergeReq.SurvivorVersion,
			MergedVersion:   mergeReq.MergedVersion,
			FieldResolution: fieldResolution,
		})

		results[i] = BatchMergeResult{
			SurvivorId: mergeReq.SurvivorId,
			MergedId:   mergeReq.MergedId,
		}

		if err != nil {
			failed++
			results[i].Success = false
			errMsg := err.Error()
			results[i].Error = &errMsg
		} else {
			successful++
			results[i].Success = true
			ss.followHomePersonMerge(ctx, branch, mergeReq.MergedId, result.SurvivorID)
			summary := convertMergeSummary(result.Summary)
			results[i].MergeSummary = &summary
		}
	}

	return BatchMergePersons200JSONResponse{
		Total:      len(request.Body.Merges),
		Successful: successful,
		Failed:     failed,
		Results:    results,
	}, nil
}

// BatchDismissDuplicates implements StrictServerInterface.
func (ss *StrictServer) BatchDismissDuplicates(ctx context.Context, request BatchDismissDuplicatesRequestObject) (BatchDismissDuplicatesResponseObject, error) {
	if len(request.Body.Dismissals) == 0 {
		return BatchDismissDuplicates400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "At least one dismissal is required",
		}}, nil
	}

	if len(request.Body.Dismissals) > 100 {
		return BatchDismissDuplicates400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "Maximum 100 dismissals per batch",
		}}, nil
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}
	writer := ss.branchWriter(branch)

	results := make([]BatchDismissResult, len(request.Body.Dismissals))
	successful := 0
	failed := 0

	for i, dismissal := range request.Body.Dismissals {
		results[i] = BatchDismissResult{
			Person1Id: dismissal.Person1Id,
			Person2Id: dismissal.Person2Id,
		}
		input := command.DismissDuplicateInput{Person1ID: dismissal.Person1Id, Person2ID: dismissal.Person2Id}
		if dismissal.Reason != nil {
			input.Reason = *dismissal.Reason
		}
		if err := writer.DismissDuplicate(ctx, input); err != nil {
			failed++
			errMsg := err.Error()
			results[i].Error = &errMsg
			continue
		}
		successful++
		results[i].Success = true
	}

	return BatchDismissDuplicates200JSONResponse{
		Total:      len(request.Body.Dismissals),
		Successful: successful,
		Failed:     failed,
		Results:    results,
	}, nil
}

// ============================================================================
// Search endpoint
// ============================================================================

// dateFromParam extracts a *time.Time from an openapi_types.Date pointer.
func dateFromParam(d *openapi_types.Date) *time.Time {
	if d == nil {
		return nil
	}
	t := d.Time
	return &t
}

// stringFromParam extracts a string from a string pointer, defaulting to "".
func stringFromParam(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// searchTextParamsError validates the free-text search parameters and returns a
// client-facing message, or "" when they are acceptable. Control characters are
// rejected: NUL cannot be stored in a PostgreSQL text parameter, so it would
// otherwise surface as a 500 (issue #762).
func searchTextParamsError(q, birthPlace, deathPlace string) string {
	if q != "" && len(q) < 2 {
		return "Search query must be at least 2 characters"
	}
	for _, v := range []string{q, birthPlace, deathPlace} {
		if strings.ContainsFunc(v, unicode.IsControl) {
			return "Search parameters must not contain control characters"
		}
	}
	return ""
}

// searchPersonsBadRequest is the 400 answer SearchPersons gives for msg.
func searchPersonsBadRequest(code, msg string) *SearchPersons400JSONResponse {
	return &SearchPersons400JSONResponse{BadRequestJSONResponse{Code: code, Message: msg}}
}

// searchPersonsInput validates the search parameters and builds the service
// input from them (on the mainline; the caller sets the scope). A non-nil
// response is the 400 to return instead. Split out of SearchPersons to keep its
// complexity down (#764).
func searchPersonsInput(params SearchPersonsParams) (query.SearchPersonsInput, *SearchPersons400JSONResponse) {
	if !validEnumParam(params.Sort) || !validEnumParam(params.Order) {
		return query.SearchPersonsInput{}, searchPersonsBadRequest("invalid_parameter", "Invalid sort or order parameter")
	}

	input := query.SearchPersonsInput{
		Query:         stringFromParam(params.Q),
		Fuzzy:         params.Fuzzy != nil && *params.Fuzzy,
		Soundex:       params.Soundex != nil && *params.Soundex,
		BirthDateFrom: dateFromParam(params.BirthDateFrom),
		BirthDateTo:   dateFromParam(params.BirthDateTo),
		DeathDateFrom: dateFromParam(params.DeathDateFrom),
		DeathDateTo:   dateFromParam(params.DeathDateTo),
		BirthPlace:    stringFromParam(params.BirthPlace),
		DeathPlace:    stringFromParam(params.DeathPlace),
		Limit:         20,
	}

	// Validate: at least one search criterion must be provided
	hasQuery := input.Query != ""
	hasDateRange := input.BirthDateFrom != nil || input.BirthDateTo != nil || input.DeathDateFrom != nil || input.DeathDateTo != nil
	hasPlace := input.BirthPlace != "" || input.DeathPlace != ""
	if !hasQuery && !hasDateRange && !hasPlace {
		return query.SearchPersonsInput{}, searchPersonsBadRequest("bad_request",
			"At least one search criterion is required: query, date range, or place")
	}

	if msg := searchTextParamsError(input.Query, input.BirthPlace, input.DeathPlace); msg != "" {
		return query.SearchPersonsInput{}, searchPersonsBadRequest("bad_request", msg)
	}

	if params.Sort != nil {
		input.Sort = string(*params.Sort)
	}
	if params.Order != nil {
		input.Order = string(*params.Order)
	}
	if params.Limit != nil {
		input.Limit = *params.Limit
	}
	if params.Offset != nil {
		input.Offset = *params.Offset
	}
	return input, nil
}

// convertSearchResults converts the service's search hits to the API shape.
func convertSearchResults(results []query.SearchResult) []SearchResult {
	items := make([]SearchResult, len(results))
	for i, r := range results {
		score := float32(r.Score)
		items[i] = SearchResult{
			Id:        r.ID,
			GivenName: r.GivenName,
			Surname:   r.Surname,
			Living:    &r.Living,
			Private:   privateFlag(r.Private),
			Score:     &score,
		}
		if r.Gender != nil {
			g := Gender(*r.Gender)
			items[i].Gender = &g
		}
		if r.BirthDate != nil {
			items[i].BirthDate = convertDomainGenDateToGenerated(r.BirthDate)
		}
		if r.DeathDate != nil {
			items[i].DeathDate = convertDomainGenDateToGenerated(r.DeathDate)
		}
	}
	return items
}

// SearchPersons implements StrictServerInterface.
//
// With ?branch= the search runs over the branch's resolved view (#829): a
// person created on the branch is found and a branch-deleted one is not.
func (ss *StrictServer) SearchPersons(ctx context.Context, request SearchPersonsRequestObject) (SearchPersonsResponseObject, error) {
	input, badRequest := searchPersonsInput(request.Params)
	if badRequest != nil {
		return *badRequest, nil
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	input.BranchID = branchScopeID(branch)

	result, err := ss.server.personService.SearchPersons(ctx, input)
	if err != nil {
		return nil, err
	}

	items := convertSearchResults(result.Items)
	slots := photoSlots{}
	for i := range items {
		slots.add(items[i].Id, nil, &items[i].ProfilePhotoId)
	}
	if err := ss.profilePhotoIDs(ctx, input.BranchID, slots); err != nil {
		return nil, err
	}

	resultQuery := result.Query
	return SearchPersons200JSONResponse{
		Items: items,
		Total: result.Total,
		Query: &resultQuery,
	}, nil
}

// ============================================================================
// Source endpoints
// ============================================================================

// ListSources implements StrictServerInterface.
func (ss *StrictServer) ListSources(ctx context.Context, request ListSourcesRequestObject) (ListSourcesResponseObject, error) {
	if !validEnumParam(request.Params.Sort) || !validEnumParam(request.Params.Order) {
		return ListSources400JSONResponse{BadRequestJSONResponse{
			Code:    "invalid_parameter",
			Message: "Invalid sort or order parameter",
		}}, nil
	}
	limit := 20
	offset := 0
	sortBy := ""
	sortOrder := ""

	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}
	if request.Params.Sort != nil {
		sortBy = string(*request.Params.Sort)
	}
	if request.Params.Order != nil {
		sortOrder = string(*request.Params.Order)
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	listInput := query.ListSourcesInput{
		Limit:     limit,
		Offset:    offset,
		SortBy:    sortBy,
		SortOrder: sortOrder,
		BranchID:  branchScopeID(branch),
	}
	if request.Params.Q != nil {
		listInput.Query = *request.Params.Q
	}
	result, err := ss.server.sourceService.ListSources(ctx, listInput)
	if err != nil {
		return nil, err
	}

	items := make([]Source, len(result.Sources))
	for i, s := range result.Sources {
		items[i] = convertQuerySourceToGenerated(s)
	}

	limitVal := result.Limit
	offsetVal := result.Offset
	return ListSources200JSONResponse{
		Sources: items,
		Total:   result.Total,
		Limit:   &limitVal,
		Offset:  &offsetVal,
	}, nil
}

// CreateSource implements StrictServerInterface.
func (ss *StrictServer) CreateSource(ctx context.Context, request CreateSourceRequestObject) (CreateSourceResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.CreateSourceInput{
		SourceType: string(request.Body.SourceType),
		Title:      request.Body.Title,
	}

	if request.Body.Author != nil {
		input.Author = *request.Body.Author
	}
	if request.Body.Publisher != nil {
		input.Publisher = *request.Body.Publisher
	}
	if request.Body.PublishDate != nil {
		input.PublishDate = *request.Body.PublishDate
	}
	if request.Body.Url != nil {
		input.URL = *request.Body.Url
	}
	if request.Body.RepositoryName != nil {
		input.RepositoryName = *request.Body.RepositoryName
	}
	if request.Body.CollectionName != nil {
		input.CollectionName = *request.Body.CollectionName
	}
	if request.Body.CallNumber != nil {
		input.CallNumber = *request.Body.CallNumber
	}
	input.Notes = notesInput(request.Body.Notes)
	input.Private = request.Body.Private != nil && *request.Body.Private

	result, err := ss.branchWriter(branch).CreateSource(ctx, input)
	if err != nil {
		return nil, err
	}

	source, err := ss.server.sourceService.GetSource(ctx, branchScopeID(branch), result.ID)
	if err != nil {
		return nil, err
	}

	return CreateSource201JSONResponse(convertQuerySourceDetailToGenerated(*source)), nil
}

// SearchSources implements StrictServerInterface.
func (ss *StrictServer) SearchSources(ctx context.Context, request SearchSourcesRequestObject) (SearchSourcesResponseObject, error) {
	if len(request.Params.Q) < 2 {
		return SearchSources400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "Search query must be at least 2 characters",
		}}, nil
	}

	limit := 20
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	sources, err := ss.server.sourceService.SearchSources(ctx, branchScopeID(branch), request.Params.Q, limit)
	if err != nil {
		return nil, err
	}

	items := make([]Source, len(sources))
	for i, s := range sources {
		items[i] = convertQuerySourceToGenerated(s)
	}

	return SearchSources200JSONResponse{
		Query:   request.Params.Q,
		Sources: items,
		Total:   len(items),
	}, nil
}

// GetSource implements StrictServerInterface.
func (ss *StrictServer) GetSource(ctx context.Context, request GetSourceRequestObject) (GetSourceResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	source, err := ss.server.sourceService.GetSource(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetSource404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Source not found",
			}}, nil
		}
		return nil, err
	}

	return GetSource200JSONResponse(convertQuerySourceDetailToGenerated(*source)), nil
}

// UpdateSource implements StrictServerInterface.
func (ss *StrictServer) UpdateSource(ctx context.Context, request UpdateSourceRequestObject) (UpdateSourceResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.UpdateSourceInput{
		ID:      request.Id,
		Version: request.Body.Version,
	}

	if request.Body.SourceType != nil {
		input.SourceType = (*string)(request.Body.SourceType)
	}
	if request.Body.Title != nil {
		input.Title = request.Body.Title
	}
	input.Author = patchOf(request.Body.Author)
	input.Publisher = patchOf(request.Body.Publisher)
	input.PublishDate = patchOf(request.Body.PublishDate)
	input.URL = patchOf(request.Body.Url)
	input.RepositoryName = patchOf(request.Body.RepositoryName)
	input.CollectionName = patchOf(request.Body.CollectionName)
	input.CallNumber = patchOf(request.Body.CallNumber)
	input.Notes = notesPatch(request.Body.Notes)
	input.Private = request.Body.Private

	_, err = ss.branchWriter(branch).UpdateSource(ctx, input)
	if err != nil {
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return UpdateSource409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - entity was modified",
			}}, nil
		}
		if errors.Is(err, query.ErrNotFound) {
			return UpdateSource404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Source not found",
			}}, nil
		}
		return nil, err
	}

	source, err := ss.server.sourceService.GetSource(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}

	return UpdateSource200JSONResponse(convertQuerySourceToGenerated(source.Source)), nil
}

// DeleteSource implements StrictServerInterface.
func (ss *StrictServer) DeleteSource(ctx context.Context, request DeleteSourceRequestObject) (DeleteSourceResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	err = ss.branchWriter(branch).DeleteSource(ctx, request.Id, request.Params.Version, "")
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return DeleteSource404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Source not found",
			}}, nil
		}
		return nil, err
	}

	return DeleteSource204Response{}, nil
}

// GetCitationsForSource implements StrictServerInterface.
func (ss *StrictServer) GetCitationsForSource(ctx context.Context, request GetCitationsForSourceRequestObject) (GetCitationsForSourceResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	source, err := ss.server.sourceService.GetSource(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetCitationsForSource404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Source not found",
			}}, nil
		}
		return nil, err
	}

	items := make([]Citation, len(source.Citations))
	for i, c := range source.Citations {
		items[i] = convertQueryCitationToGenerated(c)
	}

	return GetCitationsForSource200JSONResponse{
		Citations: items,
		Total:     len(items),
	}, nil
}

// GetSourceHistory implements StrictServerInterface.
func (ss *StrictServer) GetSourceHistory(ctx context.Context, request GetSourceHistoryRequestObject) (GetSourceHistoryResponseObject, error) {
	_, err := ss.server.sourceService.GetSource(ctx, domain.MainBranchID, request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetSourceHistory404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Source not found",
			}}, nil
		}
		return nil, err
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.historyService.GetEntityHistory(ctx, "source", request.Id, limit, offset)
	if err != nil {
		return nil, err
	}

	return GetSourceHistory200JSONResponse(convertHistoryResult(result)), nil
}

// GetSourceRestorePoints implements StrictServerInterface.
//
// Restore points are mainline-only (ADR-005): a ?branch= scope is refused with
// 409 rollback_mainline_only.
func (ss *StrictServer) GetSourceRestorePoints(ctx context.Context, request GetSourceRestorePointsRequestObject) (GetSourceRestorePointsResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	if branch != nil {
		return GetSourceRestorePoints409JSONResponse(errRollbackMainlineOnly), nil
	}

	_, err = ss.server.sourceService.GetSource(ctx, domain.MainBranchID, request.Id)
	if errors.Is(err, query.ErrNotFound) {
		shown, shownErr := ss.server.rollbackService.ShownDeleted(ctx, "Source", request.Id)
		if shown || shownErr != nil {
			err = shownErr
		}
	}
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetSourceRestorePoints404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Source not found",
			}}, nil
		}
		return nil, err
	}

	limit := 20
	offset := 0
	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}

	result, err := ss.server.rollbackService.GetRestorePoints(ctx, "Source", request.Id, limit, offset)
	if err != nil {
		if errors.Is(err, query.ErrNoEvents) {
			return GetSourceRestorePoints404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "No history found for this entity",
			}}, nil
		}
		return nil, err
	}

	return GetSourceRestorePoints200JSONResponse(convertRestorePointsResult(result)), nil
}

// RollbackSource implements StrictServerInterface.
//
// Rollback is mainline-only (ADR-005). A ?branch= scope reaches the
// branch-scoped command handler, which refuses with
// command.ErrRollbackNotBranchScoped before reading or writing anything; that
// maps to 409 rollback_mainline_only. The mainline pre-checks are skipped on a
// branch so the refusal is what the client sees, even for an entity that
// exists only on the branch.
func (ss *StrictServer) RollbackSource(ctx context.Context, request RollbackSourceRequestObject) (RollbackSourceResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	if branch == nil && request.Body.TargetVersion < 1 {
		return RollbackSource400JSONResponse{BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "target_version must be a positive integer",
		}}, nil
	}

	result, err := ss.branchWriter(branch).RollbackSource(ctx, request.Id, request.Body.TargetVersion)
	if err != nil {
		return handleRollbackErrorStrict[RollbackSourceResponseObject](err,
			func(e Error) RollbackSourceResponseObject {
				return RollbackSource400JSONResponse{BadRequestJSONResponse(e)}
			},
			func(e Error) RollbackSourceResponseObject {
				return RollbackSource404JSONResponse{NotFoundJSONResponse(e)}
			},
			func(e Error) RollbackSourceResponseObject { return RollbackSource409JSONResponse(e) },
		)
	}

	return RollbackSource200JSONResponse(convertRollbackResult(result, "Source rolled back successfully")), nil
}

// ============================================================================
// Statistics endpoint
// ============================================================================

// GetStatistics implements StrictServerInterface.
func (ss *StrictServer) GetStatistics(ctx context.Context, request GetStatisticsRequestObject) (GetStatisticsResponseObject, error) {
	result, err := ss.server.qualityService.GetStatistics(ctx)
	if err != nil {
		return nil, err
	}

	topSurnames := make([]SurnameCount, len(result.TopSurnames))
	for i, s := range result.TopSurnames {
		topSurnames[i] = SurnameCount{
			Surname: s.Surname,
			Count:   s.Count,
		}
	}

	dateRange := DateRange{
		EarliestBirth: result.DateRange.EarliestBirth,
		LatestBirth:   result.DateRange.LatestBirth,
	}

	return GetStatistics200JSONResponse{
		TotalPersons:  result.TotalPersons,
		TotalFamilies: result.TotalFamilies,
		TopSurnames:   topSurnames,
		DateRange:     dateRange,
		GenderDistribution: GenderDistribution{
			Male:    result.GenderDistribution.Male,
			Female:  result.GenderDistribution.Female,
			Unknown: result.GenderDistribution.Unknown,
		},
	}, nil
}

// ============================================================================
// Conversion helpers
// ============================================================================

// errAttachMainlineOnly is the 409 body for an attach request that carries a
// ?branch= scope. Attaching writes the bytes onto main's row, the item's origin
// row (ADR-005, #1504), so honoring a branch would write to main.
var errAttachMainlineOnly = Error{
	Code:    "attach_mainline_only",
	Message: "Attaching a file is mainline-only; switch to the mainline to attach it",
}

// errRollbackMainlineOnly is the 409 body for a rollback or restore-point
// request that carries a ?branch= scope. Rollback stays mainline-only
// (ADR-005, #824): its version and deleted checks read the mainline, so
// honoring a branch only on the append would mix scopes, and restoring on a
// branch would otherwise write to main.
var errRollbackMainlineOnly = Error{
	Code:    "rollback_mainline_only",
	Message: "Rollback and restore points are mainline-only; switch to the mainline to restore a previous version",
}

// sentence capitalizes an error text's first letter, for a message.
func sentence(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// handleRollbackErrorStrict handles rollback errors and returns appropriate response types.
func handleRollbackErrorStrict[T any](err error, badReq func(Error) T, notFound func(Error) T, conflict func(Error) T) (T, error) {
	var missing *command.RestoreReferenceError
	var merged *command.MergedAwayError
	switch {
	case errors.Is(err, command.ErrRollbackNotBranchScoped):
		return conflict(errRollbackMainlineOnly), nil
	case errors.Is(err, command.ErrRollbackInvalidVersion):
		return badReq(Error{Code: "bad_request", Message: "Invalid target version: must be positive and less than current version"}), nil
	case errors.Is(err, repository.ErrMainMoved):
		return conflict(Error{Code: CodeVersionConflict, Message: "The tree changed while the record was being restored. Nothing was changed; please try again."}), nil
	case errors.As(err, &missing):
		return conflict(Error{Code: CodeConflict, Message: sentence(missing.Error())}), nil
	case errors.Is(err, command.ErrRestorePartnersMerged):
		return conflict(Error{Code: CodeConflict, Message: sentence(command.ErrRestorePartnersMerged.Error())}), nil
	case errors.Is(err, command.ErrRestoreOwnerMissing):
		return conflict(Error{Code: CodeConflict, Message: sentence(command.ErrRestoreOwnerMissing.Error())}), nil
	case errors.Is(err, command.ErrRestoreGroupGone):
		return conflict(Error{Code: CodeConflict, Message: sentence(command.ErrRestoreGroupGone.Error())}), nil
	case errors.As(err, &merged):
		return conflict(Error{Code: CodeConflict, Message: sentence(merged.Error())}), nil
	case errors.Is(err, command.ErrRollbackDeletedMedia):
		return conflict(Error{Code: CodeConflict, Message: "This media item was deleted and cannot be restored; only one removed by merging two people can be"}), nil
	case errors.Is(err, command.ErrRollbackDeletedEntity):
		return conflict(Error{Code: CodeConflict, Message: "This record went with another one, which was deleted; restore that record instead"}), nil
	case errors.Is(err, command.ErrRollbackNoChanges):
		return badReq(Error{Code: "bad_request", Message: "Target version matches current version, no rollback needed"}), nil
	case errors.Is(err, query.ErrNoEvents):
		return notFound(Error{Code: "not_found", Message: "No history found for this entity"}), nil
	case errors.Is(err, query.ErrInvalidVersion):
		return badReq(Error{Code: "bad_request", Message: "Invalid version specified"}), nil
	default:
		if _, apiErr, ok := conflictAPIError(err); ok {
			return conflict(Error{Code: apiErr.Code, Message: apiErr.Message}), nil
		}
		var zero T
		return zero, err
	}
}

// convertQueryPersonToGenerated converts a query.Person to the generated Person type.
func convertQueryPersonToGenerated(p query.Person) Person {
	resp := Person{
		Id:        p.ID,
		GivenName: p.GivenName,
		Surname:   p.Surname,
		Version:   p.Version,
	}

	if p.Gender != nil {
		g := Gender(*p.Gender)
		resp.Gender = &g
	}
	if p.BirthDate != nil {
		resp.BirthDate = convertDomainGenDateToGenerated(p.BirthDate)
	}
	if p.BirthPlace != nil {
		resp.BirthPlace = p.BirthPlace
	}
	if p.DeathDate != nil {
		resp.DeathDate = convertDomainGenDateToGenerated(p.DeathDate)
	}
	if p.DeathPlace != nil {
		resp.DeathPlace = p.DeathPlace
	}
	resp.BirthPlaceLatitude = omitIfNil(p.BirthPlaceLat)
	resp.BirthPlaceLongitude = omitIfNil(p.BirthPlaceLong)
	resp.DeathPlaceLatitude = omitIfNil(p.DeathPlaceLat)
	resp.DeathPlaceLongitude = omitIfNil(p.DeathPlaceLong)
	resp.BirthPlaceCoordinatesOrigin = coordinateOriginToGenerated(p.BirthPlaceOrigin)
	resp.DeathPlaceCoordinatesOrigin = coordinateOriginToGenerated(p.DeathPlaceOrigin)
	resp.BirthPlaceResolved = resolvedPlaceToGenerated(p.BirthPlaceResolved)
	resp.DeathPlaceResolved = resolvedPlaceToGenerated(p.DeathPlaceResolved)
	resp.Notes, resp.NoteItems = notesFields(stringValue(p.Notes))
	resp.BirthNotes = notesText(stringValue(p.BirthNotes))
	resp.DeathNotes = notesText(stringValue(p.DeathNotes))
	if p.ResearchStatus != nil {
		rs := ResearchStatus(*p.ResearchStatus)
		resp.ResearchStatus = &rs
	}
	if p.BrickWallNote != nil {
		resp.BrickWallNote = omitIfNil(p.BrickWallNote)
	}
	if p.BrickWallSince != nil {
		resp.BrickWallSince = omitIfNil(p.BrickWallSince)
	}
	if p.BrickWallResolvedAt != nil {
		resp.BrickWallResolvedAt = omitIfNil(p.BrickWallResolvedAt)
	}
	resp.Living, resp.LivingOverride = livingFields(p.Living, domain.LivingOverride(p.LivingOverride), p.Redacted)
	resp.Private = privateFlag(p.Private)
	resp.Redacted = redactedFlag(p.Redacted)

	return resp
}

// convertQueryPersonDetailToGenerated converts a query.PersonDetail to the generated PersonDetail type.
func convertQueryPersonDetailToGenerated(pd *query.PersonDetail) PersonDetail {
	resp := PersonDetail{
		Id:        pd.ID,
		GivenName: pd.GivenName,
		Surname:   pd.Surname,
		Version:   pd.Version,
	}

	if pd.Gender != nil {
		g := Gender(*pd.Gender)
		resp.Gender = &g
	}
	if pd.BirthDate != nil {
		resp.BirthDate = convertDomainGenDateToGenerated(pd.BirthDate)
	}
	if pd.BirthPlace != nil {
		resp.BirthPlace = pd.BirthPlace
	}
	if pd.DeathDate != nil {
		resp.DeathDate = convertDomainGenDateToGenerated(pd.DeathDate)
	}
	if pd.DeathPlace != nil {
		resp.DeathPlace = pd.DeathPlace
	}
	resp.BirthPlaceLatitude = omitIfNil(pd.BirthPlaceLat)
	resp.BirthPlaceLongitude = omitIfNil(pd.BirthPlaceLong)
	resp.DeathPlaceLatitude = omitIfNil(pd.DeathPlaceLat)
	resp.DeathPlaceLongitude = omitIfNil(pd.DeathPlaceLong)
	resp.BirthPlaceCoordinatesOrigin = coordinateOriginToGenerated(pd.BirthPlaceOrigin)
	resp.DeathPlaceCoordinatesOrigin = coordinateOriginToGenerated(pd.DeathPlaceOrigin)
	resp.BirthPlaceResolved = resolvedPlaceToGenerated(pd.BirthPlaceResolved)
	resp.DeathPlaceResolved = resolvedPlaceToGenerated(pd.DeathPlaceResolved)
	resp.Notes, resp.NoteItems = notesFields(stringValue(pd.Notes))
	resp.BirthNotes = notesText(stringValue(pd.BirthNotes))
	resp.DeathNotes = notesText(stringValue(pd.DeathNotes))
	if pd.ResearchStatus != nil {
		rs := ResearchStatus(*pd.ResearchStatus)
		resp.ResearchStatus = &rs
	}
	if pd.BrickWallNote != nil {
		resp.BrickWallNote = omitIfNil(pd.BrickWallNote)
	}
	if pd.BrickWallSince != nil {
		resp.BrickWallSince = omitIfNil(pd.BrickWallSince)
	}
	if pd.BrickWallResolvedAt != nil {
		resp.BrickWallResolvedAt = omitIfNil(pd.BrickWallResolvedAt)
	}
	resp.Living, resp.LivingOverride = livingFields(pd.Living, domain.LivingOverride(pd.LivingOverride), pd.Redacted)
	resp.Private = privateFlag(pd.Private)
	resp.Redacted = redactedFlag(pd.Redacted)

	if len(pd.Names) > 0 {
		names := make([]PersonName, len(pd.Names))
		for i, n := range pd.Names {
			names[i] = convertQueryPersonNameToGenerated(n)
		}
		resp.Names = &names
	}

	if len(pd.FamiliesAsPartner) > 0 {
		families := make([]FamilySummary, len(pd.FamiliesAsPartner))
		for i, f := range pd.FamiliesAsPartner {
			families[i] = FamilySummary{
				Id:               f.ID,
				Partner1Name:     f.Partner1Name,
				Partner2Name:     f.Partner2Name,
				RelationshipType: (*RelationType)(f.RelationshipType),
			}
		}
		resp.FamiliesAsPartner = &families
	}

	if pd.FamilyAsChild != nil {
		fac := FamilySummary{
			Id:                    pd.FamilyAsChild.ID,
			Partner1Name:          pd.FamilyAsChild.Partner1Name,
			Partner2Name:          pd.FamilyAsChild.Partner2Name,
			RelationshipType:      (*RelationType)(pd.FamilyAsChild.RelationshipType),
			ChildRelationshipType: (*ChildRelationType)(pd.FamilyAsChild.ChildRelationshipType),
			PedigreePhrase:        pd.FamilyAsChild.PedigreePhrase,
		}
		resp.FamilyAsChild = &fac
	}

	resp.ExternalIds = convertExternalIDsToLinks(pd.ExternalIDs)
	resp.ReferenceNumbers, resp.Uids = convertRecordIdentifiers(pd.ReferenceNumbers, pd.UIDs)

	return resp
}

// convertExternalIDsToLinks resolves each external identifier's display label
// and (when the system is recognized) a browsable URL server-side, so the UI
// needs no mapping logic. Returns nil when there are no identifiers.
func convertExternalIDsToLinks(externalIDs []domain.ExternalIdentifier) *[]ExternalLink {
	if len(externalIDs) == 0 {
		return nil
	}
	links := make([]ExternalLink, len(externalIDs))
	for i, ext := range externalIDs {
		link := ExternalLink{
			Value: ext.Value,
			Type:  ext.Type,
			Label: ext.Label(),
		}
		if linkURL, ok := ext.URL(); ok {
			link.Url = &linkURL
		}
		links[i] = link
	}
	return &links
}

// convertRecordIdentifiers converts a record's REFNs and UIDs (#1856) for a
// response, each nil when the record has none.
func convertRecordIdentifiers(refns []domain.ReferenceNumber, uids []string) (*[]ReferenceNumber, *[]string) {
	var refs *[]ReferenceNumber
	if len(refns) > 0 {
		out := make([]ReferenceNumber, len(refns))
		for i, r := range refns {
			out[i] = ReferenceNumber{Value: r.Value}
			if r.Type != "" {
				out[i].Type = &r.Type
			}
		}
		refs = &out
	}
	if len(uids) == 0 {
		return refs, nil
	}
	return refs, &uids
}

// optionalNameType returns nil for an untyped name, so name_type is omitted
// rather than sent empty (#1121).
func optionalNameType(t string) *NameType {
	if t == "" {
		return nil
	}
	nt := NameType(t)
	return &nt
}

// convertQueryPersonNameToGenerated converts a query.PersonName to the generated PersonName type.
func convertQueryPersonNameToGenerated(n query.PersonName) PersonName {
	return PersonName{
		Id:             n.ID,
		PersonId:       n.PersonID,
		GivenName:      n.GivenName,
		Surname:        n.Surname,
		FullName:       n.FullName,
		NamePrefix:     &n.NamePrefix,
		NameSuffix:     &n.NameSuffix,
		SurnamePrefix:  &n.SurnamePrefix,
		Nickname:       &n.Nickname,
		NameType:       optionalNameType(n.NameType),
		NameTypePhrase: strPtr(n.NameTypePhrase),
		IsPrimary:      n.IsPrimary,
		Notes:          nameNotesText(n.Notes),
		NoteItems:      noteItems(n.Notes),
	}
}

// convertPersonNameReadModelToGenerated converts a repository.PersonNameReadModel to the generated PersonName type.
func convertPersonNameReadModelToGenerated(n repository.PersonNameReadModel) PersonName {
	return PersonName{
		Id:             n.ID,
		PersonId:       n.PersonID,
		GivenName:      n.GivenName,
		Surname:        n.Surname,
		FullName:       n.FullName,
		NamePrefix:     &n.NamePrefix,
		NameSuffix:     &n.NameSuffix,
		SurnamePrefix:  &n.SurnamePrefix,
		Nickname:       &n.Nickname,
		NameType:       optionalNameType(string(n.NameType)),
		NameTypePhrase: strPtr(n.NameTypePhrase),
		IsPrimary:      n.IsPrimary,
		Notes:          nameNotesText(n.Notes),
		NoteItems:      noteItems(n.Notes),
	}
}

// convertQueryFamilyToGenerated converts a query.Family to the generated Family type.
func convertQueryFamilyToGenerated(f query.Family) Family {
	resp := Family{
		Id:      f.ID,
		Private: privateFlag(f.Private),
		Version: f.Version,
	}

	if f.Partner1ID != nil {
		id := *f.Partner1ID
		resp.Partner1Id = &id
	}
	if f.Partner2ID != nil {
		id := *f.Partner2ID
		resp.Partner2Id = &id
	}
	if f.RelationshipType != nil {
		rt := RelationType(*f.RelationshipType)
		resp.RelationshipType = &rt
	}
	if f.MarriageDate != nil {
		resp.MarriageDate = convertDomainGenDateToGenerated(f.MarriageDate)
	}
	if f.MarriagePlace != nil {
		resp.MarriagePlace = f.MarriagePlace
	}
	resp.MarriagePlaceLatitude = omitIfNil(f.MarriagePlaceLat)
	resp.MarriagePlaceLongitude = omitIfNil(f.MarriagePlaceLong)
	resp.MarriagePlaceCoordinatesOrigin = coordinateOriginToGenerated(f.MarriagePlaceOrigin)
	resp.MarriagePlaceResolved = resolvedPlaceToGenerated(f.MarriagePlaceResolved)
	resp.MarriageTypeDetail = f.MarriageTypeDetail
	resp.MarriageNotes, resp.MarriageNoteItems = notesFields(stringValue(f.MarriageNotes))
	resp.Notes, resp.NoteItems = notesFields(stringValue(f.Notes))

	return resp
}

// personSummary builds a PersonSummary for a family partner or child.
func personSummary(id uuid.UUID, given, surname string, gender *string, marks query.PersonMarks) *PersonSummary {
	s := &PersonSummary{
		Id:        id,
		GivenName: given,
		Surname:   surname,
		Living:    livingFlag(marks.Living, marks.Redacted),
		Private:   privateFlag(marks.Private),
		Redacted:  redactedFlag(marks.Redacted),
	}
	if gender != nil {
		g := Gender(*gender)
		s.Gender = &g
	}
	return s
}

// convertQueryFamilyDetailToGenerated converts a query.FamilyDetail to the generated FamilyDetail type.
func convertQueryFamilyDetailToGenerated(fd query.FamilyDetail) FamilyDetail {
	resp := FamilyDetail{
		Id:      fd.ID,
		Private: privateFlag(fd.Private),
		Version: fd.Version,
	}

	if fd.Partner1ID != nil {
		id := *fd.Partner1ID
		resp.Partner1Id = &id
	}
	if fd.Partner2ID != nil {
		id := *fd.Partner2ID
		resp.Partner2Id = &id
	}
	if fd.RelationshipType != nil {
		rt := RelationType(*fd.RelationshipType)
		resp.RelationshipType = &rt
	}
	if fd.MarriageDate != nil {
		resp.MarriageDate = convertDomainGenDateToGenerated(fd.MarriageDate)
	}
	if fd.MarriagePlace != nil {
		resp.MarriagePlace = fd.MarriagePlace
	}
	resp.MarriagePlaceLatitude = omitIfNil(fd.MarriagePlaceLat)
	resp.MarriagePlaceLongitude = omitIfNil(fd.MarriagePlaceLong)
	resp.MarriagePlaceCoordinatesOrigin = coordinateOriginToGenerated(fd.MarriagePlaceOrigin)
	resp.MarriagePlaceResolved = resolvedPlaceToGenerated(fd.MarriagePlaceResolved)
	resp.MarriageTypeDetail = fd.MarriageTypeDetail
	resp.MarriageNotes, resp.MarriageNoteItems = notesFields(stringValue(fd.MarriageNotes))
	resp.Notes, resp.NoteItems = notesFields(stringValue(fd.Notes))

	// Emit the partner summary whenever the partner ID is set so callers can
	// always pair partner1_id with a partner1 object. Either name part may be
	// nil for legacy or unprojected data; missing parts render as empty
	// strings rather than dropping the whole summary.
	if fd.Partner1ID != nil {
		resp.Partner1 = personSummary(*fd.Partner1ID, stringValue(fd.Partner1GivenName), stringValue(fd.Partner1Surname), fd.Partner1Gender, fd.Partner1Marks)
	}
	if fd.Partner2ID != nil {
		resp.Partner2 = personSummary(*fd.Partner2ID, stringValue(fd.Partner2GivenName), stringValue(fd.Partner2Surname), fd.Partner2Gender, fd.Partner2Marks)
	}

	if len(fd.Children) > 0 {
		children := make([]FamilyChild, len(fd.Children))
		for i, c := range fd.Children {
			children[i] = FamilyChild{
				PersonId:         c.ID,
				RelationshipType: ChildRelationType(c.RelationshipType),
				PedigreePhrase:   strPtr(c.PedigreePhrase),
				Notes:            notesText(c.Notes),
				Person:           personSummary(c.ID, c.GivenName, c.Surname, c.Gender, c.PersonMarks),
			}
		}
		resp.Children = &children
	}

	resp.ExternalIds = convertExternalIDsToLinks(fd.ExternalIDs)
	resp.ReferenceNumbers, resp.Uids = convertRecordIdentifiers(fd.ReferenceNumbers, fd.UIDs)

	return resp
}

// convertQueryFamilyToFamilyDetail converts a query.Family to the generated FamilyDetail type.
// This is a simpler conversion when we don't have full FamilyDetail data.
func convertQueryFamilyToFamilyDetail(f query.Family) FamilyDetail {
	resp := FamilyDetail{
		Id:      f.ID,
		Private: privateFlag(f.Private),
		Version: f.Version,
	}

	if f.Partner1ID != nil {
		id := *f.Partner1ID
		resp.Partner1Id = &id
	}
	if f.Partner2ID != nil {
		id := *f.Partner2ID
		resp.Partner2Id = &id
	}
	if f.RelationshipType != nil {
		rt := RelationType(*f.RelationshipType)
		resp.RelationshipType = &rt
	}
	if f.MarriageDate != nil {
		resp.MarriageDate = convertDomainGenDateToGenerated(f.MarriageDate)
	}
	if f.MarriagePlace != nil {
		resp.MarriagePlace = f.MarriagePlace
	}
	resp.MarriagePlaceLatitude = omitIfNil(f.MarriagePlaceLat)
	resp.MarriagePlaceLongitude = omitIfNil(f.MarriagePlaceLong)
	resp.MarriagePlaceCoordinatesOrigin = coordinateOriginToGenerated(f.MarriagePlaceOrigin)
	resp.MarriagePlaceResolved = resolvedPlaceToGenerated(f.MarriagePlaceResolved)
	resp.MarriageTypeDetail = f.MarriageTypeDetail
	resp.MarriageNotes, resp.MarriageNoteItems = notesFields(stringValue(f.MarriageNotes))
	resp.Notes, resp.NoteItems = notesFields(stringValue(f.Notes))

	if f.Partner1ID != nil {
		resp.Partner1 = personSummary(*f.Partner1ID, stringValue(f.Partner1GivenName), stringValue(f.Partner1Surname), nil, f.Partner1Marks)
	}
	if f.Partner2ID != nil {
		resp.Partner2 = personSummary(*f.Partner2ID, stringValue(f.Partner2GivenName), stringValue(f.Partner2Surname), nil, f.Partner2Marks)
	}

	return resp
}

// stringValue dereferences a string pointer, treating nil as the empty string.
// Used when converting query-layer `*string` fields into the API's required
// string fields, where a nil pointer represents "absent in the read model".
func stringValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// convertQueryGroupSheetToGenerated converts a query.GroupSheet to the generated FamilyGroupSheet type.
func convertQueryGroupSheetToGenerated(gs *query.GroupSheet) FamilyGroupSheet {
	resp := FamilyGroupSheet{
		Id: gs.ID,
	}

	if gs.Husband != nil {
		resp.Husband = convertQueryGroupSheetPersonToGenerated(gs.Husband)
	}
	if gs.Wife != nil {
		resp.Wife = convertQueryGroupSheetPersonToGenerated(gs.Wife)
	}
	if gs.Marriage != nil {
		resp.Marriage = convertQueryGroupSheetEventToGenerated(gs.Marriage)
	}
	if len(gs.Children) > 0 {
		children := make([]GroupSheetChild, len(gs.Children))
		for i, c := range gs.Children {
			children[i] = convertQueryGroupSheetChildToGenerated(&c)
		}
		resp.Children = &children
	}

	return resp
}

// convertQueryGroupSheetPersonToGenerated converts a query.GroupSheetPerson to the generated GroupSheetPerson type.
func convertQueryGroupSheetPersonToGenerated(p *query.GroupSheetPerson) *GroupSheetPerson {
	if p == nil {
		return nil
	}
	resp := &GroupSheetPerson{
		Id:        p.ID,
		GivenName: p.GivenName,
		Surname:   p.Surname,
		Living:    livingFlag(p.Living, p.Redacted),
		Private:   privateFlag(p.Private),
		Redacted:  redactedFlag(p.Redacted),
	}

	if p.Gender != "" {
		g := Gender(p.Gender)
		resp.Gender = &g
	}
	if p.Birth != nil {
		resp.Birth = convertQueryGroupSheetEventToGenerated(p.Birth)
	}
	if p.Death != nil {
		resp.Death = convertQueryGroupSheetEventToGenerated(p.Death)
	}
	if p.FatherID != nil {
		id := *p.FatherID
		resp.FatherId = &id
		resp.FatherName = &p.FatherName
		resp.FatherMarks = personMarks(p.FatherMarks)
	}
	if p.MotherID != nil {
		id := *p.MotherID
		resp.MotherId = &id
		resp.MotherName = &p.MotherName
		resp.MotherMarks = personMarks(p.MotherMarks)
	}

	return resp
}

// convertQueryGroupSheetEventToGenerated converts a query.GroupSheetEvent to the generated GroupSheetEvent type.
func convertQueryGroupSheetEventToGenerated(e *query.GroupSheetEvent) *GroupSheetEvent {
	if e == nil {
		return nil
	}
	resp := &GroupSheetEvent{}
	if e.Date != "" {
		resp.Date = &e.Date
	}
	if e.Place != "" {
		resp.Place = &e.Place
	}
	if e.IsNegated {
		resp.IsNegated = &e.IsNegated
	}
	return resp
}

// convertQueryGroupSheetChildToGenerated converts a query.GroupSheetChild to the generated GroupSheetChild type.
func convertQueryGroupSheetChildToGenerated(c *query.GroupSheetChild) GroupSheetChild {
	resp := GroupSheetChild{
		Id:        c.ID,
		GivenName: c.GivenName,
		Surname:   c.Surname,
		Living:    livingFlag(c.Living, c.Redacted),
		Private:   privateFlag(c.Private),
		Redacted:  redactedFlag(c.Redacted),
	}

	if c.Gender != "" {
		g := Gender(c.Gender)
		resp.Gender = &g
	}
	if c.RelationshipType != "" {
		rt := ChildRelationType(c.RelationshipType)
		resp.RelationshipType = &rt
	}
	if c.Sequence != nil {
		resp.Sequence = c.Sequence
	}
	if c.Birth != nil {
		resp.Birth = convertQueryGroupSheetEventToGenerated(c.Birth)
	}
	if c.Death != nil {
		resp.Death = convertQueryGroupSheetEventToGenerated(c.Death)
	}
	if c.SpouseID != nil {
		id := *c.SpouseID
		resp.SpouseId = &id
		resp.SpouseName = &c.SpouseName
		resp.SpouseMarks = personMarks(c.SpouseMarks)
	}

	return resp
}

// convertQuerySourceToGenerated converts a query.Source to the generated Source type.
func convertQuerySourceToGenerated(s query.Source) Source {
	resp := Source{
		Id:             s.ID,
		SourceType:     SourceType(s.SourceType),
		Title:          s.Title,
		Author:         s.Author,
		Publisher:      s.Publisher,
		PublishDate:    s.PublishDate,
		Url:            s.URL,
		RepositoryName: s.RepositoryName,
		CollectionName: s.CollectionName,
		CallNumber:     s.CallNumber,
		Private:        privateFlag(s.Private),
		CitationCount:  s.CitationCount,
		Version:        s.Version,
	}
	resp.Notes, resp.NoteItems = notesFields(stringValue(s.Notes))
	return resp
}

// convertQuerySourceDetailToGenerated converts a query.SourceDetail to the generated SourceDetail type.
func convertQuerySourceDetailToGenerated(sd query.SourceDetail) SourceDetail {
	resp := SourceDetail{
		Id:             sd.ID,
		SourceType:     SourceType(sd.SourceType),
		Title:          sd.Title,
		Author:         sd.Author,
		Publisher:      sd.Publisher,
		PublishDate:    sd.PublishDate,
		Url:            sd.URL,
		RepositoryName: sd.RepositoryName,
		CollectionName: sd.CollectionName,
		CallNumber:     sd.CallNumber,
		Private:        privateFlag(sd.Private),
		CitationCount:  sd.CitationCount,
		Version:        sd.Version,
	}
	resp.Notes, resp.NoteItems = notesFields(stringValue(sd.Notes))

	if len(sd.Citations) > 0 {
		citations := make([]Citation, len(sd.Citations))
		for i, c := range sd.Citations {
			citations[i] = convertQueryCitationToGenerated(c)
		}
		resp.Citations = &citations
	}

	resp.ExternalIds = convertExternalIDsToLinks(sd.ExternalIDs)

	return resp
}

// convertQueryCitationToGenerated converts a query.Citation to the generated Citation type.
func convertQueryCitationToGenerated(c query.Citation) Citation {
	return Citation{
		Id:            c.ID,
		SourceId:      c.SourceID,
		SourceTitle:   c.SourceTitle,
		FactType:      FactType(c.FactType),
		FactOwnerId:   c.FactOwnerID,
		FactId:        c.FactID,
		Page:          c.Page,
		Volume:        c.Volume,
		SourceQuality: (*SourceQuality)(c.SourceQuality),
		InformantType: (*InformantType)(c.InformantType),
		EvidenceType:  (*EvidenceType)(c.EvidenceType),
		QuotedText:    c.QuotedText,
		EntryDate:     c.EntryDate,
		Analysis:      notesText(stringValue(c.Analysis)),
		TemplateId:    c.TemplateID,
		Fields:        fieldsToPtr(c.Fields),
		GedcomXref:    c.GedcomXref,
		Private:       privateFlag(c.Private),
		Version:       c.Version,
	}
}

// fieldsToPtr converts a map to a pointer, returning nil for empty maps.
// The pointer-to-map return type matches the oapi-codegen generated schema.
func fieldsToPtr(m map[string]string) *map[string]string { //nolint:gocritic // matches generated API type
	if len(m) == 0 {
		return nil
	}
	return &m
}

// strPtr returns a pointer to s, or nil if s is empty.
func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// convertQueryPedigreeNodeToGenerated converts a query.PedigreeNode to the generated PedigreeNode type.
func convertQueryPedigreeNodeToGenerated(node *query.PedigreeNode) PedigreeNode {
	if node == nil {
		return PedigreeNode{}
	}
	gen := node.Generation
	resp := PedigreeNode{
		Id:         node.ID,
		Generation: &gen,
		Living:     livingFlag(node.Living, node.Redacted),
		Private:    privateFlag(node.Private),
		Redacted:   redactedFlag(node.Redacted),
	}

	if node.GivenName != "" {
		resp.GivenName = &node.GivenName
	}
	if node.Surname != "" {
		resp.Surname = &node.Surname
	}
	if node.Gender != "" {
		g := Gender(node.Gender)
		resp.Gender = &g
	}
	if node.BirthDate != nil {
		resp.BirthDate = convertDomainGenDateToGenerated(node.BirthDate)
	}
	if node.DeathDate != nil {
		resp.DeathDate = convertDomainGenDateToGenerated(node.DeathDate)
	}
	if node.Father != nil {
		f := convertQueryPedigreeNodeToGenerated(node.Father)
		resp.Father = &f
	}
	if node.Mother != nil {
		m := convertQueryPedigreeNodeToGenerated(node.Mother)
		resp.Mother = &m
	}

	return resp
}

// convertQueryDescendancyNodeToGenerated converts a query.DescendancyNode to the generated DescendancyNode type.
func convertQueryDescendancyNodeToGenerated(node *query.DescendancyNode) DescendancyNode {
	if node == nil {
		return DescendancyNode{}
	}
	gen := node.Generation
	resp := DescendancyNode{
		Id:         node.ID,
		Generation: &gen,
		FamilyId:   node.FamilyID,
		Living:     livingFlag(node.Living, node.Redacted),
		Private:    privateFlag(node.Private),
		Redacted:   redactedFlag(node.Redacted),
	}

	if node.GivenName != "" {
		resp.GivenName = &node.GivenName
	}
	if node.Surname != "" {
		resp.Surname = &node.Surname
	}
	if node.Gender != "" {
		g := Gender(node.Gender)
		resp.Gender = &g
	}
	if node.BirthDate != nil {
		resp.BirthDate = convertDomainGenDateToGenerated(node.BirthDate)
	}
	if node.DeathDate != nil {
		resp.DeathDate = convertDomainGenDateToGenerated(node.DeathDate)
	}
	if len(node.Spouses) > 0 {
		spouses := make([]SpouseInfo, len(node.Spouses))
		for i, s := range node.Spouses {
			spouses[i] = convertQuerySpouseInfoToGenerated(s)
		}
		resp.Spouses = &spouses
	}
	if len(node.Children) > 0 {
		children := make([]DescendancyNode, len(node.Children))
		for i, c := range node.Children {
			children[i] = convertQueryDescendancyNodeToGenerated(c)
		}
		resp.Children = &children
	}

	return resp
}

// convertQuerySpouseInfoToGenerated converts a query.SpouseInfo to the generated SpouseInfo type.
func convertQuerySpouseInfoToGenerated(s query.SpouseInfo) SpouseInfo {
	out := SpouseInfo{
		Id:            s.ID,
		FamilyId:      s.FamilyID,
		Name:          s.Name,
		ChildFamilyId: s.ChildFamilyID,
		Living:        livingFlag(s.Living, s.Redacted),
		Private:       privateFlag(s.Private),
		Redacted:      redactedFlag(s.Redacted),
	}
	if s.GivenName != "" {
		given := s.GivenName
		out.GivenName = &given
	}
	if s.Surname != "" {
		surname := s.Surname
		out.Surname = &surname
	}
	if s.Gender != "" {
		g := Gender(s.Gender)
		out.Gender = &g
	}
	if s.HasFather {
		hasFather := true
		out.HasFather = &hasFather
	}
	if s.HasMother {
		hasMother := true
		out.HasMother = &hasMother
	}
	if s.MarriageDate != nil {
		out.MarriageDate = convertDomainGenDateToGenerated(s.MarriageDate)
	}
	return out
}

// convertQueryTreeNodeToGenerated converts a query.TreeNode to the generated TreeNode type.
func convertQueryTreeNodeToGenerated(node *query.TreeNode) TreeNode {
	if node == nil {
		return TreeNode{}
	}
	gen := node.Generation
	resp := TreeNode{
		Id:            node.ID,
		Generation:    &gen,
		ChildFamilyId: node.ChildFamilyID,
		FamilyId:      node.FamilyID,
		Living:        livingFlag(node.Living, node.Redacted),
		Private:       privateFlag(node.Private),
		Redacted:      redactedFlag(node.Redacted),
	}
	if node.HasFather {
		hasFather := true
		resp.HasFather = &hasFather
	}
	if node.HasMother {
		hasMother := true
		resp.HasMother = &hasMother
	}
	if node.GivenName != "" {
		resp.GivenName = &node.GivenName
	}
	if node.Surname != "" {
		resp.Surname = &node.Surname
	}
	if node.Gender != "" {
		g := Gender(node.Gender)
		resp.Gender = &g
	}
	if node.BirthDate != nil {
		resp.BirthDate = convertDomainGenDateToGenerated(node.BirthDate)
	}
	if node.BirthPlace != nil && *node.BirthPlace != "" {
		resp.BirthPlace = node.BirthPlace
	}
	if node.DeathDate != nil {
		resp.DeathDate = convertDomainGenDateToGenerated(node.DeathDate)
	}
	if node.DeathPlace != nil && *node.DeathPlace != "" {
		resp.DeathPlace = node.DeathPlace
	}
	if node.Father != nil {
		f := convertQueryTreeNodeToGenerated(node.Father)
		resp.Father = &f
	}
	if node.Mother != nil {
		m := convertQueryTreeNodeToGenerated(node.Mother)
		resp.Mother = &m
	}
	if len(node.Spouses) > 0 {
		spouses := make([]SpouseInfo, len(node.Spouses))
		for i, s := range node.Spouses {
			spouses[i] = convertQuerySpouseInfoToGenerated(s)
		}
		resp.Spouses = &spouses
	}
	if len(node.Children) > 0 {
		children := make([]TreeNode, len(node.Children))
		for i, c := range node.Children {
			children[i] = convertQueryTreeNodeToGenerated(c)
		}
		resp.Children = &children
	}

	return resp
}

// convertHistoryResult converts a query.ChangeHistoryResult to the generated ChangeHistoryResponse type.
func convertHistoryResult(result *query.ChangeHistoryResult) ChangeHistoryResponse {
	return ChangeHistoryResponse{
		Items:   convertChangeEntries(result.Entries),
		Total:   result.TotalCount,
		Limit:   result.Limit,
		Offset:  result.Offset,
		HasMore: result.HasMore,
	}
}

// convertGlobalHistoryResult converts a page of the global change log, which
// carries no total for a reader who may not see every record (ADR-008 §5).
func convertGlobalHistoryResult(result *query.ChangeHistoryResult) GlobalChangeHistoryResponse {
	resp := GlobalChangeHistoryResponse{
		Items:   convertChangeEntries(result.Entries),
		Limit:   result.Limit,
		Offset:  result.Offset,
		HasMore: result.HasMore,
	}
	if !result.TotalWithheld {
		total := result.TotalCount
		resp.Total = &total
	}
	return resp
}

func convertChangeEntries(entries []query.ChangeEntry) []ChangeEntry {
	items := make([]ChangeEntry, len(entries))
	for i, entry := range entries {
		items[i] = convertQueryChangeEntryToGenerated(entry)
	}
	return items
}

// convertRestorePointsResult converts a query.RestorePointsResult to the generated RestorePointsResponse type.
func convertRestorePointsResult(result *query.RestorePointsResult) RestorePointsResponse {
	resp := RestorePointsResponse{
		Items:   make([]RestorePoint, len(result.RestorePoints)),
		Total:   result.TotalCount,
		HasMore: result.HasMore,
	}

	for i, rp := range result.RestorePoints {
		resp.Items[i] = RestorePoint{
			Version:      rp.Version,
			Timestamp:    rp.Timestamp,
			Action:       RestorePointAction(rp.Action),
			Summary:      rp.Summary,
			IsRestorable: rp.IsRestorable,
		}
	}

	return resp
}

// convertRollbackResult converts a command.RollbackResult to the generated RollbackResponse type.
func convertRollbackResult(result *command.RollbackResult, message string) RollbackResponse {
	var notRestored *[]NotRestored
	if len(result.NotRestored) > 0 {
		left := make([]NotRestored, len(result.NotRestored))
		for i, r := range result.NotRestored {
			left[i] = NotRestored{EntityType: r.EntityType, EntityId: r.EntityID, Reason: r.Reason}
		}
		notRestored = &left
	}
	return RollbackResponse{
		EntityId:   result.EntityID,
		EntityType: RollbackResponseEntityType(result.EntityType),
		NewVersion: result.NewVersion,
		Changes:    changedValues(result.Changes),
		Message:    message,

		NotRestored: notRestored,
	}
}

// convertMediaReadModelToGenerated converts a repository.MediaReadModel to the generated Media type.
func convertMediaReadModelToGenerated(m repository.MediaReadModel) Media {
	hasThumbnail := m.HasThumbnail
	resp := Media{
		Id:           m.ID,
		EntityType:   MediaEntityType(m.EntityType),
		EntityId:     m.EntityID,
		Title:        m.Title,
		MimeType:     m.MimeType,
		Filename:     m.Filename,
		FileSize:     m.FileSize,
		HasContent:   m.HasContent,
		HasThumbnail: &hasThumbnail,
		Private:      privateFlag(m.Restriction.IsPrivate()),
		Version:      m.Version,
		CreatedAt:    m.CreatedAt,
	}

	if m.FromLibrary {
		resp.FromLibrary = &m.FromLibrary
	}
	if m.ProfilePhoto {
		resp.ProfilePhoto = &m.ProfilePhoto
	}
	if m.Description != "" {
		resp.Description = &m.Description
	}
	if m.MediaType != "" {
		mt := MediaType(m.MediaType)
		resp.MediaType = &mt
	}
	if m.CropLeft != nil {
		resp.CropLeft = m.CropLeft
	}
	if m.CropTop != nil {
		resp.CropTop = m.CropTop
	}
	if m.CropWidth != nil {
		resp.CropWidth = m.CropWidth
	}
	if m.CropHeight != nil {
		resp.CropHeight = m.CropHeight
	}
	if !m.UpdatedAt.IsZero() {
		resp.UpdatedAt = &m.UpdatedAt
	}
	if len(m.Files) > 0 {
		files := convertMediaFilesToGenerated(m.Files)
		resp.Files = &files
	}
	resp.Format = strPtr(m.Format)
	if len(m.Translations) > 0 {
		translations := m.Translations
		resp.Translations = &translations
	}
	if len(m.MorePlaces) > 0 {
		places := make([]MediaPlace, len(m.MorePlaces))
		for i, p := range m.MorePlaces {
			places[i] = MediaPlace{FactId: p.FactID, CitationId: p.CitationID}
			if p.FactType != "" {
				ft := FactType(p.FactType)
				places[i].FactType = &ft
			}
		}
		resp.MorePlaces = &places
	}
	resp.ExternalIds = convertExternalIDsToLinks(m.ExternalIDs)
	if m.DateRaw != "" {
		date := domain.ParseGenDate(m.DateRaw)
		resp.Date = convertDomainGenDateToGenerated(&date)
	}

	return resp
}

// convertMediaFilesToGenerated converts a media item's GEDCOM file references
// (FILE), which name where an imported item's content lives (#1477).
func convertMediaFilesToGenerated(files []domain.MediaFile) []MediaFile {
	out := make([]MediaFile, len(files))
	for i, f := range files {
		out[i] = MediaFile{
			Path:        strPtr(f.Path),
			Format:      strPtr(f.Format),
			MediaType:   strPtr(f.MediaType),
			MediaPhrase: strPtr(f.MediaPhrase),
			Title:       strPtr(f.Title),
		}
		if f.DeclaredSize > 0 {
			out[i].DeclaredSize = &f.DeclaredSize
		}
		if f.DeclaredWidth > 0 {
			out[i].DeclaredWidth = &f.DeclaredWidth
		}
		if f.DeclaredHeight > 0 {
			out[i].DeclaredHeight = &f.DeclaredHeight
		}
		if len(f.Translations) > 0 {
			translations := make([]MediaTranslation, len(f.Translations))
			for j, t := range f.Translations {
				translations[j] = MediaTranslation{Path: strPtr(t.Path), Format: strPtr(t.Format)}
			}
			out[i].Translations = &translations
		}
	}
	return out
}

// ============================================================================
// Relationship endpoint
// ============================================================================

// GetRelationship implements StrictServerInterface.
func (ss *StrictServer) GetRelationship(ctx context.Context, request GetRelationshipRequestObject) (GetRelationshipResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	result, err := ss.server.relationshipService.GetRelationship(ctx, branchScopeID(branch), request.PersonId1, request.PersonId2)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetRelationship404JSONResponse{
				Code:    "not_found",
				Message: "One or both persons not found",
			}, nil
		}
		return nil, err
	}

	// Convert domain types to API types
	personA := convertQueryPersonToGenerated(*result.PersonA)
	personB := convertQueryPersonToGenerated(*result.PersonB)
	slots := photoSlots{}
	slots.add(personA.Id, personA.Redacted, &personA.ProfilePhotoId)
	slots.add(personB.Id, personB.Redacted, &personB.ProfilePhotoId)
	if err := ss.profilePhotoIDs(ctx, branchScopeID(branch), slots); err != nil {
		return nil, err
	}

	paths := make([]RelationshipPath, len(result.Paths))
	for i, p := range result.Paths {
		pathFromA := make([]RelationshipPathNode, len(p.PathFromA))
		for j, node := range p.PathFromA {
			pathFromA[j] = relationshipPathNode(node)
		}
		pathFromB := make([]RelationshipPathNode, len(p.PathFromB))
		for j, node := range p.PathFromB {
			pathFromB[j] = relationshipPathNode(node)
		}

		name := p.Name
		genDistA := p.GenerationDistanceA
		genDistB := p.GenerationDistanceB

		paths[i] = RelationshipPath{
			Name:                &name,
			PathFromA:           &pathFromA,
			PathFromB:           &pathFromB,
			GenerationDistanceA: &genDistA,
			GenerationDistanceB: &genDistB,
		}

		if p.CommonAncestor != nil {
			commonAncestorID := p.CommonAncestor.ID
			paths[i].CommonAncestorId = &commonAncestorID
		}
	}

	isRelated := result.IsRelated
	summary := result.Summary

	return GetRelationship200JSONResponse{
		PersonA:   &personA,
		PersonB:   &personB,
		Paths:     &paths,
		IsRelated: &isRelated,
		Summary:   &summary,
	}, nil
}

// ============================================================================
// Note endpoints
// ============================================================================

// ListNotes implements StrictServerInterface.
func (ss *StrictServer) ListNotes(ctx context.Context, request ListNotesRequestObject) (ListNotesResponseObject, error) {
	if !validEnumParam(request.Params.Order) {
		return ListNotes400JSONResponse{BadRequestJSONResponse{
			Code:    "invalid_parameter",
			Message: "Invalid sort or order parameter",
		}}, nil
	}
	limit := 20
	offset := 0
	order := "desc"

	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}
	if request.Params.Order != nil {
		order = string(*request.Params.Order)
	}

	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	result, err := ss.server.noteService.ListNotes(ctx, query.ListNotesInput{
		Limit:     limit,
		Offset:    offset,
		SortOrder: order,
		BranchID:  branchScopeID(branch),
	})
	if err != nil {
		return nil, err
	}

	notes := make([]Note, len(result.Notes))
	for i, n := range result.Notes {
		notes[i] = convertQueryNoteToGenerated(n)
	}

	limitVal := result.Limit
	offsetVal := result.Offset
	return ListNotes200JSONResponse{
		Notes:  notes,
		Total:  result.Total,
		Limit:  &limitVal,
		Offset: &offsetVal,
	}, nil
}

// CreateNote implements StrictServerInterface.
func (ss *StrictServer) CreateNote(ctx context.Context, request CreateNoteRequestObject) (CreateNoteResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.CreateNoteInput{
		Text: request.Body.Text,
	}
	if request.Body.GedcomXref != nil {
		input.GedcomXref = *request.Body.GedcomXref
	}
	input.Private = request.Body.Private != nil && *request.Body.Private

	result, err := ss.branchWriter(branch).CreateNote(ctx, input)
	if err != nil {
		if errors.Is(err, command.ErrInvalidInput) {
			return CreateNote400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_input",
				Message: err.Error(),
			}}, nil
		}
		return nil, err
	}

	// Fetch the created note
	note, err := ss.server.noteService.GetNote(ctx, branchScopeID(branch), result.ID)
	if err != nil {
		return nil, err
	}

	return CreateNote201JSONResponse(convertQueryNoteToGenerated(*note)), nil
}

// GetNote implements StrictServerInterface.
func (ss *StrictServer) GetNote(ctx context.Context, request GetNoteRequestObject) (GetNoteResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	note, err := ss.server.noteService.GetNote(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetNote404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Note not found",
			}}, nil
		}
		return nil, err
	}

	return GetNote200JSONResponse(convertQueryNoteToGenerated(*note)), nil
}

// UpdateNote implements StrictServerInterface.
func (ss *StrictServer) UpdateNote(ctx context.Context, request UpdateNoteRequestObject) (UpdateNoteResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.UpdateNoteInput{
		ID:      request.Id,
		Private: request.Body.Private,
		Version: request.Body.Version,
	}
	if request.Body.Text != nil {
		input.Text = request.Body.Text
	}

	_, err = ss.branchWriter(branch).UpdateNote(ctx, input)
	if err != nil {
		if errors.Is(err, command.ErrNoteNotFound) {
			return UpdateNote404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Note not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return UpdateNote409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict",
			}}, nil
		}
		if errors.Is(err, command.ErrInvalidInput) {
			return UpdateNote400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_input",
				Message: err.Error(),
			}}, nil
		}
		return nil, err
	}

	// Fetch the updated note
	note, err := ss.server.noteService.GetNote(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}

	return UpdateNote200JSONResponse(convertQueryNoteToGenerated(*note)), nil
}

// DeleteNote implements StrictServerInterface.
func (ss *StrictServer) DeleteNote(ctx context.Context, request DeleteNoteRequestObject) (DeleteNoteResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	err = ss.branchWriter(branch).DeleteNote(ctx, request.Id, request.Params.Version, "")
	if err != nil {
		if errors.Is(err, command.ErrNoteNotFound) {
			return DeleteNote404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Note not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return DeleteNote409JSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict",
			}, nil
		}
		var inUse *command.NoteInUseError
		if errors.As(err, &inUse) {
			return DeleteNote409JSONResponse{
				Code:    CodeNoteInUse,
				Message: "Note is referenced by other records and cannot be deleted",
				Details: optionalDetails(map[string]any{"references": noteReferencesDetail(inUse.References)}),
			}, nil
		}
		return nil, err
	}

	return DeleteNote204Response{}, nil
}

// noteReferencesDetail lists the records that point to a note as the
// {type, id} objects a NOTE_IN_USE body carries.
func noteReferencesDetail(refs []gedcom.NoteReference) []map[string]string {
	out := make([]map[string]string, len(refs))
	for i, r := range refs {
		out[i] = map[string]string{"type": r.Type, "id": r.ID.String()}
	}
	return out
}

// convertQueryNoteToGenerated converts a query.Note to the generated Note type.
func convertQueryNoteToGenerated(n query.Note) Note {
	resp := Note{
		Id:        n.ID,
		Text:      n.Text,
		Private:   privateFlag(n.Private),
		Version:   n.Version,
		UpdatedAt: &n.UpdatedAt,
	}

	if n.GedcomXref != nil {
		resp.GedcomXref = n.GedcomXref
	}

	// GEDCOM 7.0 shared note (SNOTE) metadata.
	if n.MIME != "" {
		resp.Mime = &n.MIME
	}
	if n.Language != "" {
		resp.Language = &n.Language
	}
	if len(n.Translations) > 0 {
		translations := make([]NoteTranslation, len(n.Translations))
		for i, t := range n.Translations {
			translations[i] = NoteTranslation{Text: t.Text}
			if t.MIME != "" {
				translations[i].Mime = &t.MIME
			}
			if t.Language != "" {
				translations[i].Language = &t.Language
			}
		}
		resp.Translations = &translations
	}

	return resp
}

// ============================================================================
// Submitter endpoints
// ============================================================================

// ListSubmitters implements StrictServerInterface.
func (ss *StrictServer) ListSubmitters(ctx context.Context, request ListSubmittersRequestObject) (ListSubmittersResponseObject, error) {
	if !validEnumParam(request.Params.Sort) || !validEnumParam(request.Params.Order) {
		return ListSubmitters400JSONResponse{BadRequestJSONResponse{
			Code:    "invalid_parameter",
			Message: "Invalid sort or order parameter",
		}}, nil
	}
	limit := 20
	offset := 0
	sort := "updated_at"
	order := "desc"

	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}
	if request.Params.Sort != nil {
		sort = string(*request.Params.Sort)
	}
	if request.Params.Order != nil {
		order = string(*request.Params.Order)
	}

	result, err := ss.server.submitterService.ListSubmitters(ctx, query.ListSubmittersInput{
		Limit:     limit,
		Offset:    offset,
		Sort:      sort,
		SortOrder: order,
	})
	if err != nil {
		return nil, err
	}

	submitters := make([]Submitter, len(result.Submitters))
	for i, s := range result.Submitters {
		submitters[i] = convertQuerySubmitterToGenerated(s)
	}

	limitVal := result.Limit
	offsetVal := result.Offset
	return ListSubmitters200JSONResponse{
		Submitters: submitters,
		Total:      result.Total,
		Limit:      &limitVal,
		Offset:     &offsetVal,
	}, nil
}

// CreateSubmitter implements StrictServerInterface.
func (ss *StrictServer) CreateSubmitter(ctx context.Context, request CreateSubmitterRequestObject) (CreateSubmitterResponseObject, error) {
	input := command.CreateSubmitterInput{
		Name: request.Body.Name,
	}
	if request.Body.Address != nil {
		input.Address = convertGeneratedAddressToDomain(request.Body.Address)
	}
	if request.Body.Phone != nil {
		input.Phone = *request.Body.Phone
	}
	if request.Body.Email != nil {
		input.Email = *request.Body.Email
	}
	if request.Body.Language != nil {
		input.Language = *request.Body.Language
	}
	if request.Body.MediaId != nil {
		id := *request.Body.MediaId
		input.MediaID = &id
	}
	if request.Body.GedcomXref != nil {
		input.GedcomXref = *request.Body.GedcomXref
	}

	result, err := ss.server.commandHandler.CreateSubmitter(ctx, input)
	if err != nil {
		if errors.Is(err, command.ErrInvalidInput) {
			return CreateSubmitter400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_input",
				Message: err.Error(),
			}}, nil
		}
		return nil, err
	}

	// Fetch the created submitter
	submitter, err := ss.server.submitterService.GetSubmitter(ctx, result.ID)
	if err != nil {
		return nil, err
	}

	return CreateSubmitter201JSONResponse(convertQuerySubmitterToGenerated(*submitter)), nil
}

// GetSubmitter implements StrictServerInterface.
func (ss *StrictServer) GetSubmitter(ctx context.Context, request GetSubmitterRequestObject) (GetSubmitterResponseObject, error) {
	submitter, err := ss.server.submitterService.GetSubmitter(ctx, request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetSubmitter404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Submitter not found",
			}}, nil
		}
		return nil, err
	}

	return GetSubmitter200JSONResponse(convertQuerySubmitterToGenerated(*submitter)), nil
}

// UpdateSubmitter implements StrictServerInterface.
func (ss *StrictServer) UpdateSubmitter(ctx context.Context, request UpdateSubmitterRequestObject) (UpdateSubmitterResponseObject, error) {
	input := command.UpdateSubmitterInput{
		ID:      request.Id,
		Version: request.Body.Version,
	}
	if request.Body.Name != nil {
		input.Name = request.Body.Name
	}
	input.Address = addressPatch(request.Body.Address)
	input.Phone = patchOf(request.Body.Phone)
	input.Email = patchOf(request.Body.Email)
	input.Language = patchOf(request.Body.Language)
	input.MediaID = patchOf(request.Body.MediaId)

	result, err := ss.server.commandHandler.UpdateSubmitter(ctx, input)
	if err != nil {
		if errors.Is(err, command.ErrSubmitterNotFound) {
			return UpdateSubmitter404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Submitter not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return UpdateSubmitter409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict",
			}}, nil
		}
		if errors.Is(err, command.ErrInvalidInput) {
			return UpdateSubmitter400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_input",
				Message: err.Error(),
			}}, nil
		}
		return nil, err
	}

	// Fetch the updated submitter
	submitter, err := ss.server.submitterService.GetSubmitter(ctx, request.Id)
	if err != nil {
		return nil, err
	}

	_ = result // Used for version check above
	return UpdateSubmitter200JSONResponse(convertQuerySubmitterToGenerated(*submitter)), nil
}

// DeleteSubmitter implements StrictServerInterface.
func (ss *StrictServer) DeleteSubmitter(ctx context.Context, request DeleteSubmitterRequestObject) (DeleteSubmitterResponseObject, error) {
	err := ss.server.commandHandler.DeleteSubmitter(ctx, request.Id, request.Params.Version, "")
	if err != nil {
		if errors.Is(err, command.ErrSubmitterNotFound) {
			return DeleteSubmitter404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Submitter not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return DeleteSubmitter409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict",
			}}, nil
		}
		return nil, err
	}

	return DeleteSubmitter204Response{}, nil
}

// convertQuerySubmitterToGenerated converts a query.Submitter to the generated Submitter type.
func convertQuerySubmitterToGenerated(s query.Submitter) Submitter {
	resp := Submitter{
		Id:        s.ID,
		Name:      s.Name,
		Version:   s.Version,
		UpdatedAt: &s.UpdatedAt,
	}

	if s.Address != nil {
		resp.Address = convertDomainAddressToGenerated(s.Address)
	}
	if len(s.Phone) > 0 {
		resp.Phone = &s.Phone
	}
	if len(s.Email) > 0 {
		resp.Email = &s.Email
	}
	if s.Language != nil {
		resp.Language = s.Language
	}
	if s.MediaID != nil {
		mediaID := *s.MediaID
		resp.MediaId = &mediaID
	}
	if s.GedcomXref != nil {
		resp.GedcomXref = s.GedcomXref
	}

	return resp
}

// convertDomainAddressToGenerated converts a domain.Address to the generated Address type.
func convertDomainAddressToGenerated(a *domain.Address) *Address {
	if a == nil {
		return nil
	}
	return &Address{
		Line1:        &a.Line1,
		Line2:        &a.Line2,
		Line3:        &a.Line3,
		City:         &a.City,
		State:        &a.State,
		PostalCode:   &a.PostalCode,
		Country:      &a.Country,
		Phone:        &a.Phone,
		Email:        &a.Email,
		Fax:          &a.Fax,
		Website:      &a.Website,
		MorePhones:   optionalStrings(a.MorePhones),
		MoreEmails:   optionalStrings(a.MoreEmails),
		MoreFaxes:    optionalStrings(a.MoreFaxes),
		MoreWebsites: optionalStrings(a.MoreWebsites),
	}
}

// optionalStrings returns a pointer to values, or nil when there are none.
func optionalStrings(values []string) *[]string {
	if len(values) == 0 {
		return nil
	}
	return &values
}

// Repository endpoints
// ---------------------

// ListRepositories implements StrictServerInterface.
func (ss *StrictServer) ListRepositories(ctx context.Context, request ListRepositoriesRequestObject) (ListRepositoriesResponseObject, error) {
	if !validEnumParam(request.Params.Sort) || !validEnumParam(request.Params.Order) {
		return ListRepositories400JSONResponse{BadRequestJSONResponse{
			Code:    "invalid_parameter",
			Message: "Invalid sort or order parameter",
		}}, nil
	}
	limit := 20
	offset := 0
	sort := "updated_at"
	order := "desc"

	if request.Params.Limit != nil {
		limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		offset = *request.Params.Offset
	}
	if request.Params.Sort != nil {
		sort = string(*request.Params.Sort)
	}
	if request.Params.Order != nil {
		order = string(*request.Params.Order)
	}

	result, err := ss.server.repositoryService.ListRepositories(ctx, query.ListRepositoriesInput{
		Limit:     limit,
		Offset:    offset,
		Sort:      sort,
		SortOrder: order,
	})
	if err != nil {
		return nil, err
	}

	repositories := make([]Repository, len(result.Repositories))
	for i, r := range result.Repositories {
		repositories[i] = convertQueryRepositoryToGenerated(r)
	}

	limitVal := result.Limit
	offsetVal := result.Offset
	return ListRepositories200JSONResponse{
		Repositories: repositories,
		Total:        result.Total,
		Limit:        &limitVal,
		Offset:       &offsetVal,
	}, nil
}

// CreateRepository implements StrictServerInterface.
func (ss *StrictServer) CreateRepository(ctx context.Context, request CreateRepositoryRequestObject) (CreateRepositoryResponseObject, error) {
	input := command.CreateRepositoryInput{
		Name: request.Body.Name,
	}
	if request.Body.Address != nil {
		input.Address = convertGeneratedAddressToDomain(request.Body.Address)
	}
	input.Notes = notesInput(request.Body.Notes)
	if request.Body.GedcomXref != nil {
		input.GedcomXref = *request.Body.GedcomXref
	}

	result, err := ss.server.commandHandler.CreateRepository(ctx, input)
	if err != nil {
		if errors.Is(err, command.ErrInvalidInput) {
			return CreateRepository400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_input",
				Message: err.Error(),
			}}, nil
		}
		return nil, err
	}

	// Fetch the created repository
	repo, err := ss.server.repositoryService.GetRepository(ctx, result.ID)
	if err != nil {
		return nil, err
	}

	return CreateRepository201JSONResponse(convertQueryRepositoryToGenerated(repo.Repository)), nil
}

// GetRepository implements StrictServerInterface.
func (ss *StrictServer) GetRepository(ctx context.Context, request GetRepositoryRequestObject) (GetRepositoryResponseObject, error) {
	repo, err := ss.server.repositoryService.GetRepository(ctx, request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetRepository404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Repository not found",
			}}, nil
		}
		return nil, err
	}

	return GetRepository200JSONResponse(convertQueryRepositoryDetailToGenerated(*repo)), nil
}

// UpdateRepository implements StrictServerInterface.
func (ss *StrictServer) UpdateRepository(ctx context.Context, request UpdateRepositoryRequestObject) (UpdateRepositoryResponseObject, error) {
	input := command.UpdateRepositoryInput{
		ID:      request.Id,
		Version: request.Body.Version,
	}
	if request.Body.Name != nil {
		input.Name = request.Body.Name
	}
	input.Address = addressPatch(request.Body.Address)
	input.Notes = notesPatch(request.Body.Notes)
	input.GedcomXref = patchOf(request.Body.GedcomXref)

	_, err := ss.server.commandHandler.UpdateRepository(ctx, input)
	if err != nil {
		if errors.Is(err, command.ErrRepositoryNotFound) {
			return UpdateRepository404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Repository not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return UpdateRepository409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict",
			}}, nil
		}
		if errors.Is(err, command.ErrInvalidInput) {
			return UpdateRepository400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_input",
				Message: err.Error(),
			}}, nil
		}
		return nil, err
	}

	// Fetch the updated repository
	repo, err := ss.server.repositoryService.GetRepository(ctx, request.Id)
	if err != nil {
		return nil, err
	}

	return UpdateRepository200JSONResponse(convertQueryRepositoryToGenerated(repo.Repository)), nil
}

// DeleteRepository implements StrictServerInterface.
func (ss *StrictServer) DeleteRepository(ctx context.Context, request DeleteRepositoryRequestObject) (DeleteRepositoryResponseObject, error) {
	err := ss.server.commandHandler.DeleteRepository(ctx, request.Id, request.Params.Version, "")
	if err != nil {
		if errors.Is(err, command.ErrRepositoryNotFound) {
			return DeleteRepository404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Repository not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return DeleteRepository409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict",
			}}, nil
		}
		return nil, err
	}

	return DeleteRepository204Response{}, nil
}

// convertQueryRepositoryToGenerated converts a query.Repository to the generated Repository type.
func convertQueryRepositoryToGenerated(r query.Repository) Repository {
	resp := Repository{
		Id:        r.ID,
		Name:      r.Name,
		Version:   r.Version,
		UpdatedAt: &r.UpdatedAt,
	}

	if r.Address != nil {
		resp.Address = convertDomainAddressToGenerated(r.Address)
	}
	resp.Notes = notesText(stringValue(r.Notes))
	if r.GedcomXref != nil {
		resp.GedcomXref = r.GedcomXref
	}

	return resp
}

// convertQueryRepositoryDetailToGenerated converts a query.RepositoryDetail to the generated RepositoryDetail type.
func convertQueryRepositoryDetailToGenerated(rd query.RepositoryDetail) RepositoryDetail {
	repo := convertQueryRepositoryToGenerated(rd.Repository)
	return RepositoryDetail{
		Id:          repo.Id,
		Name:        repo.Name,
		Address:     repo.Address,
		Notes:       repo.Notes,
		GedcomXref:  repo.GedcomXref,
		Version:     repo.Version,
		UpdatedAt:   repo.UpdatedAt,
		ExternalIds: convertExternalIDsToLinks(rd.ExternalIDs),
	}
}

// Association endpoints
// ---------------------

// ListAssociations implements StrictServerInterface.
func (ss *StrictServer) ListAssociations(ctx context.Context, request ListAssociationsRequestObject) (ListAssociationsResponseObject, error) {
	if !validEnumParam(request.Params.Sort) || !validEnumParam(request.Params.Order) {
		return ListAssociations400JSONResponse{BadRequestJSONResponse{
			Code:    "invalid_parameter",
			Message: "Invalid sort or order parameter",
		}}, nil
	}
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}
	opts := repository.ListOptions{
		Limit:    20,
		Offset:   0,
		BranchID: branchScopeID(branch),
	}
	if request.Params.Limit != nil {
		opts.Limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		opts.Offset = *request.Params.Offset
	}
	if request.Params.Sort != nil {
		opts.Sort = string(*request.Params.Sort)
	}
	if request.Params.Order != nil {
		opts.Order = string(*request.Params.Order)
	}

	associations, total, err := ss.server.associationService.ListAssociations(ctx, opts)
	if err != nil {
		return nil, err
	}

	items := make([]Association, len(associations))
	for i, a := range associations {
		items[i] = convertReadModelAssociationToGenerated(a)
	}

	return ListAssociations200JSONResponse{
		Associations: items,
		Total:        total,
		Limit:        &opts.Limit,
		Offset:       &opts.Offset,
	}, nil
}

// CreateAssociation implements StrictServerInterface.
func (ss *StrictServer) CreateAssociation(ctx context.Context, request CreateAssociationRequestObject) (CreateAssociationResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.CreateAssociationInput{
		PersonID:    request.Body.PersonId,
		AssociateID: request.Body.AssociateId,
		Role:        request.Body.Role,
	}

	if request.Body.Phrase != nil {
		input.Phrase = *request.Body.Phrase
	}
	input.Notes = notesInput(request.Body.Notes)
	if request.Body.NoteIds != nil {
		input.NoteIDs = make([]uuid.UUID, len(*request.Body.NoteIds))
		copy(input.NoteIDs, *request.Body.NoteIds)
	}

	result, err := ss.branchWriter(branch).CreateAssociation(ctx, input)
	if err != nil {
		if errors.Is(err, command.ErrInvalidInput) {
			return CreateAssociation400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_input",
				Message: err.Error(),
			}}, nil
		}
		return nil, err
	}

	association, err := ss.server.associationService.GetAssociation(ctx, branchScopeID(branch), result.ID)
	if err != nil {
		return nil, err
	}
	if association == nil {
		return nil, errors.New("failed to retrieve created association")
	}

	return CreateAssociation201JSONResponse(convertReadModelAssociationToGenerated(*association)), nil
}

// GetAssociation implements StrictServerInterface.
func (ss *StrictServer) GetAssociation(ctx context.Context, request GetAssociationRequestObject) (GetAssociationResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	association, err := ss.server.associationService.GetAssociation(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if association == nil {
		return GetAssociation404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Association not found",
		}}, nil
	}

	return GetAssociation200JSONResponse(convertReadModelAssociationToGenerated(*association)), nil
}

// UpdateAssociation implements StrictServerInterface.
func (ss *StrictServer) UpdateAssociation(ctx context.Context, request UpdateAssociationRequestObject) (UpdateAssociationResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	input := command.UpdateAssociationInput{
		ID:      request.Id,
		Version: request.Body.Version,
	}

	if request.Body.Role != nil {
		input.Role = request.Body.Role
	}
	input.Phrase = patchOf(request.Body.Phrase)
	input.Notes = notesPatch(request.Body.Notes)
	input.NoteIDs = patchOf(request.Body.NoteIds)

	_, err = ss.branchWriter(branch).UpdateAssociation(ctx, input)
	if err != nil {
		if errors.Is(err, command.ErrAssociationNotFound) {
			return UpdateAssociation404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Association not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return UpdateAssociation409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - association was modified by another request",
			}}, nil
		}
		if errors.Is(err, command.ErrInvalidInput) {
			return UpdateAssociation400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_input",
				Message: err.Error(),
			}}, nil
		}
		return nil, err
	}

	association, err := ss.server.associationService.GetAssociation(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if association == nil {
		return nil, errors.New("failed to retrieve updated association")
	}

	return UpdateAssociation200JSONResponse(convertReadModelAssociationToGenerated(*association)), nil
}

// DeleteAssociation implements StrictServerInterface.
func (ss *StrictServer) DeleteAssociation(ctx context.Context, request DeleteAssociationRequestObject) (DeleteAssociationResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeWrite)
	if err != nil {
		return nil, err
	}

	err = ss.branchWriter(branch).DeleteAssociation(ctx, request.Id, request.Params.Version, "")
	if err != nil {
		if errors.Is(err, command.ErrAssociationNotFound) {
			return DeleteAssociation404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Association not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return DeleteAssociation409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - association was modified by another request",
			}}, nil
		}
		if errors.Is(err, command.ErrAssociationHasCitations) {
			return DeleteAssociation409JSONResponse{ConflictJSONResponse{
				Code:    CodeConflict,
				Message: "Association has citations and cannot be deleted",
			}}, nil
		}
		return nil, err
	}

	return DeleteAssociation204Response{}, nil
}

// ListAssociationsForPerson implements StrictServerInterface.
func (ss *StrictServer) ListAssociationsForPerson(ctx context.Context, request ListAssociationsForPersonRequestObject) (ListAssociationsForPersonResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	// First check the person exists on the requested scope. A store error is
	// surfaced, not reported as a missing person.
	person, err := ss.server.readStore.GetPerson(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if !personFound(person) {
		return ListAssociationsForPerson404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Person not found",
		}}, nil
	}

	associations, err := ss.server.associationService.ListAssociationsForPerson(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}

	items := make([]Association, len(associations))
	for i, a := range associations {
		items[i] = convertReadModelAssociationToGenerated(a)
	}

	return ListAssociationsForPerson200JSONResponse(items), nil
}

// ListAssociationsForFamily implements StrictServerInterface: the
// associations on the family's record (#2330) and under its events (#1981).
func (ss *StrictServer) ListAssociationsForFamily(ctx context.Context, request ListAssociationsForFamilyRequestObject) (ListAssociationsForFamilyResponseObject, error) {
	branch, err := ss.resolveBranchScope(ctx, request.Params.Branch, branchScopeRead)
	if err != nil {
		return nil, err
	}

	family, err := ss.server.readStore.GetFamily(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}
	if family == nil {
		return ListAssociationsForFamily404JSONResponse{NotFoundJSONResponse{
			Code:    "not_found",
			Message: "Family not found",
		}}, nil
	}

	associations, err := ss.server.associationService.ListAssociationsForFamily(ctx, branchScopeID(branch), request.Id)
	if err != nil {
		return nil, err
	}

	items := make([]Association, len(associations))
	for i, a := range associations {
		items[i] = convertReadModelAssociationToGenerated(a)
	}
	return ListAssociationsForFamily200JSONResponse(items), nil
}

// convertReadModelAssociationToGenerated converts a repository.AssociationReadModel to the generated Association type.
func convertReadModelAssociationToGenerated(a repository.AssociationReadModel) Association {
	resp := Association{
		Id:        a.ID,
		FamilyId:  a.FamilyID,
		FactId:    a.FactID,
		Role:      a.Role,
		Version:   a.Version,
		UpdatedAt: &a.UpdatedAt,
	}
	if a.PersonID != uuid.Nil {
		resp.PersonId = &a.PersonID
	}
	if a.AssociateID != uuid.Nil {
		resp.AssociateId = &a.AssociateID
	}
	if a.FactType != "" {
		factType := FactType(a.FactType)
		resp.FactType = &factType
	}

	if a.PersonName != "" {
		resp.PersonName = &a.PersonName
	}
	if a.AssociateName != "" {
		resp.AssociateName = &a.AssociateName
	}
	if a.Phrase != "" {
		resp.Phrase = &a.Phrase
	}
	if a.Notes != "" {
		resp.Notes = &a.Notes
	}
	if len(a.NoteIDs) > 0 {
		noteIDs := make([]openapi_types.UUID, len(a.NoteIDs))
		copy(noteIDs, a.NoteIDs)
		resp.NoteIds = &noteIDs
	}
	if a.GedcomXref != "" {
		resp.GedcomXref = &a.GedcomXref
	}

	return resp
}

// convertGeneratedAddressToDomain converts a generated Address to domain.Address.
// addressPatch is patchOf for an address field of an update request.
func addressPatch(n nullable.Nullable[Address]) command.Patch[domain.Address] {
	return patchMap(n, func(a Address) domain.Address { return *convertGeneratedAddressToDomain(&a) })
}

func convertGeneratedAddressToDomain(a *Address) *domain.Address {
	if a == nil {
		return nil
	}
	addr := &domain.Address{}
	if a.Line1 != nil {
		addr.Line1 = *a.Line1
	}
	if a.Line2 != nil {
		addr.Line2 = *a.Line2
	}
	if a.Line3 != nil {
		addr.Line3 = *a.Line3
	}
	if a.City != nil {
		addr.City = *a.City
	}
	if a.State != nil {
		addr.State = *a.State
	}
	if a.PostalCode != nil {
		addr.PostalCode = *a.PostalCode
	}
	if a.Country != nil {
		addr.Country = *a.Country
	}
	if a.Phone != nil {
		addr.Phone = *a.Phone
	}
	if a.Email != nil {
		addr.Email = *a.Email
	}
	if a.Fax != nil {
		addr.Fax = *a.Fax
	}
	if a.Website != nil {
		addr.Website = *a.Website
	}
	if a.MorePhones != nil {
		addr.MorePhones = *a.MorePhones
	}
	if a.MoreEmails != nil {
		addr.MoreEmails = *a.MoreEmails
	}
	if a.MoreFaxes != nil {
		addr.MoreFaxes = *a.MoreFaxes
	}
	if a.MoreWebsites != nil {
		addr.MoreWebsites = *a.MoreWebsites
	}
	return addr
}

// ============================================================================
// LDS Ordinance endpoints
// ============================================================================

// ListLDSOrdinances implements StrictServerInterface.
func (ss *StrictServer) ListLDSOrdinances(ctx context.Context, request ListLDSOrdinancesRequestObject) (ListLDSOrdinancesResponseObject, error) {
	if !validEnumParam(request.Params.Sort) || !validEnumParam(request.Params.Order) {
		return ListLDSOrdinances400JSONResponse{BadRequestJSONResponse{
			Code:    "invalid_parameter",
			Message: "Invalid sort or order parameter",
		}}, nil
	}
	input := query.ListLDSOrdinancesInput{
		Limit:  20,
		Offset: 0,
	}
	if request.Params.Limit != nil {
		input.Limit = *request.Params.Limit
	}
	if request.Params.Offset != nil {
		input.Offset = *request.Params.Offset
	}
	if request.Params.Sort != nil {
		input.Sort = string(*request.Params.Sort)
	}
	if request.Params.Order != nil {
		input.SortOrder = string(*request.Params.Order)
	}

	result, err := ss.server.ldsOrdinanceService.ListLDSOrdinances(ctx, input)
	if err != nil {
		return nil, err
	}

	items := make([]LDSOrdinance, len(result.LDSOrdinances))
	for i, o := range result.LDSOrdinances {
		items[i] = convertQueryLDSOrdinanceToGenerated(o)
	}

	return ListLDSOrdinances200JSONResponse{
		LdsOrdinances: items,
		Total:         result.Total,
		Limit:         &result.Limit,
		Offset:        &result.Offset,
	}, nil
}

// CreateLDSOrdinance implements StrictServerInterface.
func (ss *StrictServer) CreateLDSOrdinance(ctx context.Context, request CreateLDSOrdinanceRequestObject) (CreateLDSOrdinanceResponseObject, error) {
	input := command.CreateLDSOrdinanceInput{
		Type: domain.LDSOrdinanceType(request.Body.Type),
	}

	if request.Body.PersonId != nil {
		id := *request.Body.PersonId
		input.PersonID = &id
	}
	if request.Body.FamilyId != nil {
		id := *request.Body.FamilyId
		input.FamilyID = &id
	}
	if request.Body.Date != nil {
		input.Date = *request.Body.Date
	}
	if request.Body.Place != nil {
		input.Place = *request.Body.Place
	}
	if request.Body.Temple != nil {
		input.Temple = *request.Body.Temple
	}
	if request.Body.Status != nil {
		input.Status = string(*request.Body.Status)
	}

	result, err := ss.server.commandHandler.CreateLDSOrdinance(ctx, input)
	if err != nil {
		if errors.Is(err, command.ErrInvalidInput) {
			return CreateLDSOrdinance400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_input",
				Message: err.Error(),
				Details: optionalDetails(invalidDateDetails(err)),
			}}, nil
		}
		return nil, err
	}

	ordinance, err := ss.server.ldsOrdinanceService.GetLDSOrdinance(ctx, result.ID)
	if err != nil {
		return nil, err
	}

	return CreateLDSOrdinance201JSONResponse(convertQueryLDSOrdinanceToGenerated(*ordinance)), nil
}

// GetLDSOrdinance implements StrictServerInterface.
func (ss *StrictServer) GetLDSOrdinance(ctx context.Context, request GetLDSOrdinanceRequestObject) (GetLDSOrdinanceResponseObject, error) {
	ordinance, err := ss.server.ldsOrdinanceService.GetLDSOrdinance(ctx, request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return GetLDSOrdinance404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "LDS ordinance not found",
			}}, nil
		}
		return nil, err
	}

	return GetLDSOrdinance200JSONResponse(convertQueryLDSOrdinanceToGenerated(*ordinance)), nil
}

// UpdateLDSOrdinance implements StrictServerInterface.
func (ss *StrictServer) UpdateLDSOrdinance(ctx context.Context, request UpdateLDSOrdinanceRequestObject) (UpdateLDSOrdinanceResponseObject, error) {
	input := command.UpdateLDSOrdinanceInput{
		ID:      request.Id,
		Version: request.Body.Version,
	}

	input.Date = patchOf(request.Body.Date)
	input.Place = patchOf(request.Body.Place)
	input.Temple = patchOf(request.Body.Temple)
	input.Status = patchString(request.Body.Status)

	_, err := ss.server.commandHandler.UpdateLDSOrdinance(ctx, input)
	if err != nil {
		if errors.Is(err, command.ErrLDSOrdinanceNotFound) {
			return UpdateLDSOrdinance404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "LDS ordinance not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return UpdateLDSOrdinance409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - LDS ordinance was modified by another request",
			}}, nil
		}
		if errors.Is(err, command.ErrInvalidInput) {
			return UpdateLDSOrdinance400JSONResponse{BadRequestJSONResponse{
				Code:    "invalid_input",
				Message: err.Error(),
				Details: optionalDetails(invalidDateDetails(err)),
			}}, nil
		}
		return nil, err
	}

	ordinance, err := ss.server.ldsOrdinanceService.GetLDSOrdinance(ctx, request.Id)
	if err != nil {
		return nil, err
	}

	return UpdateLDSOrdinance200JSONResponse(convertQueryLDSOrdinanceToGenerated(*ordinance)), nil
}

// DeleteLDSOrdinance implements StrictServerInterface.
func (ss *StrictServer) DeleteLDSOrdinance(ctx context.Context, request DeleteLDSOrdinanceRequestObject) (DeleteLDSOrdinanceResponseObject, error) {
	err := ss.server.commandHandler.DeleteLDSOrdinance(ctx, request.Id, request.Params.Version, "")
	if err != nil {
		if errors.Is(err, command.ErrLDSOrdinanceNotFound) {
			return DeleteLDSOrdinance404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "LDS ordinance not found",
			}}, nil
		}
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return DeleteLDSOrdinance409JSONResponse{ConflictJSONResponse{
				Code:    CodeVersionConflict,
				Message: "Version conflict - LDS ordinance was modified by another request",
			}}, nil
		}
		return nil, err
	}

	return DeleteLDSOrdinance204Response{}, nil
}

// ListLDSOrdinancesForPerson implements StrictServerInterface.
func (ss *StrictServer) ListLDSOrdinancesForPerson(ctx context.Context, request ListLDSOrdinancesForPersonRequestObject) (ListLDSOrdinancesForPersonResponseObject, error) {
	ordinances, err := ss.server.ldsOrdinanceService.ListLDSOrdinancesForPerson(ctx, request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return ListLDSOrdinancesForPerson404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Person not found",
			}}, nil
		}
		return nil, err
	}

	items := make([]LDSOrdinance, len(ordinances))
	for i, o := range ordinances {
		items[i] = convertQueryLDSOrdinanceToGenerated(o)
	}

	return ListLDSOrdinancesForPerson200JSONResponse(items), nil
}

// ListLDSOrdinancesForFamily implements StrictServerInterface.
func (ss *StrictServer) ListLDSOrdinancesForFamily(ctx context.Context, request ListLDSOrdinancesForFamilyRequestObject) (ListLDSOrdinancesForFamilyResponseObject, error) {
	ordinances, err := ss.server.ldsOrdinanceService.ListLDSOrdinancesForFamily(ctx, request.Id)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			return ListLDSOrdinancesForFamily404JSONResponse{NotFoundJSONResponse{
				Code:    "not_found",
				Message: "Family not found",
			}}, nil
		}
		return nil, err
	}

	items := make([]LDSOrdinance, len(ordinances))
	for i, o := range ordinances {
		items[i] = convertQueryLDSOrdinanceToGenerated(o)
	}

	return ListLDSOrdinancesForFamily200JSONResponse(items), nil
}

// convertQueryLDSOrdinanceToGenerated converts a query.LDSOrdinance to the generated LDSOrdinance type.
func convertQueryLDSOrdinanceToGenerated(o query.LDSOrdinance) LDSOrdinance {
	resp := LDSOrdinance{
		Id:        o.ID,
		Type:      LDSOrdinanceType(o.Type),
		TypeLabel: o.TypeLabel,
		Version:   o.Version,
		UpdatedAt: o.UpdatedAt,
	}

	if o.PersonID != nil {
		pid := *o.PersonID
		resp.PersonId = &pid
	}
	if o.PersonName != "" {
		resp.PersonName = &o.PersonName
	}
	if o.FamilyID != nil {
		fid := *o.FamilyID
		resp.FamilyId = &fid
	}
	if o.Date != nil {
		resp.Date = convertDomainGenDateToGenerated(o.Date)
	}
	if o.Place != "" {
		resp.Place = &o.Place
	}
	if o.Temple != "" {
		resp.Temple = &o.Temple
	}
	if o.Status != "" {
		status := LDSOrdinanceStatus(o.Status)
		resp.Status = &status
	}
	resp.Notes = notesText(o.Notes)

	return resp
}

// convertReadModelPersonToGenerated converts a repository.PersonReadModel to
// the generated Person type, judging the living rule against cutoff.
func convertReadModelPersonToGenerated(rm repository.PersonReadModel, cutoff time.Time) Person {
	resp := Person{
		Id:        rm.ID,
		GivenName: rm.GivenName,
		Surname:   rm.Surname,
		Version:   rm.Version,
	}
	if rm.Gender != "" {
		g := Gender(rm.Gender)
		resp.Gender = &g
	}
	if rm.BirthDateRaw != "" {
		gd := domain.ParseGenDate(rm.BirthDateRaw)
		resp.BirthDate = convertDomainGenDateToGenerated(&gd)
	}
	if rm.BirthPlace != "" {
		resp.BirthPlace = &rm.BirthPlace
	}
	if rm.DeathDateRaw != "" {
		gd := domain.ParseGenDate(rm.DeathDateRaw)
		resp.DeathDate = convertDomainGenDateToGenerated(&gd)
	}
	if rm.DeathPlace != "" {
		resp.DeathPlace = &rm.DeathPlace
	}
	resp.BirthPlaceLatitude = omitIfNil(nonEmptyString(rm.BirthPlaceLat))
	resp.BirthPlaceLongitude = omitIfNil(nonEmptyString(rm.BirthPlaceLong))
	resp.DeathPlaceLatitude = omitIfNil(nonEmptyString(rm.DeathPlaceLat))
	resp.DeathPlaceLongitude = omitIfNil(nonEmptyString(rm.DeathPlaceLong))
	resp.BirthPlaceCoordinatesOrigin = coordinateOriginToGenerated(domain.EffectiveCoordinateOrigin(rm.BirthPlaceLat, rm.BirthPlaceLong, rm.BirthPlaceOrigin))
	resp.DeathPlaceCoordinatesOrigin = coordinateOriginToGenerated(domain.EffectiveCoordinateOrigin(rm.DeathPlaceLat, rm.DeathPlaceLong, rm.DeathPlaceOrigin))
	resp.Notes, resp.NoteItems = notesFields(rm.Notes)
	resp.BirthNotes = notesText(rm.BirthNotes)
	resp.DeathNotes = notesText(rm.DeathNotes)
	if rm.ResearchStatus != "" {
		rs := ResearchStatus(rm.ResearchStatus)
		resp.ResearchStatus = &rs
	}
	redacted := rm.Visibility != repository.Visible
	resp.Living, resp.LivingOverride = livingFields(rm.LivingFacts().IsLiving(cutoff), rm.LivingOverride, redacted)
	resp.Private = privateFlag(rm.Restriction.IsPrivate())
	resp.Redacted = redactedFlag(redacted)
	return resp
}

// convertReadModelFamilyToGenerated converts a repository.FamilyReadModel to the generated Family type.
func convertReadModelFamilyToGenerated(rm repository.FamilyReadModel) Family {
	resp := Family{
		Id:      rm.ID,
		Private: privateFlag(rm.Restriction.IsPrivate()),
		Version: rm.Version,
	}
	if rm.Partner1ID != nil {
		resp.Partner1Id = rm.Partner1ID
	}
	if rm.Partner2ID != nil {
		resp.Partner2Id = rm.Partner2ID
	}
	if rm.RelationshipType != "" {
		rt := RelationType(rm.RelationshipType)
		resp.RelationshipType = &rt
	}
	if rm.MarriageDateRaw != "" {
		gd := domain.ParseGenDate(rm.MarriageDateRaw)
		resp.MarriageDate = convertDomainGenDateToGenerated(&gd)
	}
	if rm.MarriagePlace != "" {
		resp.MarriagePlace = &rm.MarriagePlace
	}
	resp.MarriagePlaceLatitude = omitIfNil(nonEmptyString(rm.MarriagePlaceLat))
	resp.MarriagePlaceLongitude = omitIfNil(nonEmptyString(rm.MarriagePlaceLong))
	resp.MarriagePlaceCoordinatesOrigin = coordinateOriginToGenerated(domain.EffectiveCoordinateOrigin(rm.MarriagePlaceLat, rm.MarriagePlaceLong, rm.MarriagePlaceOrigin))
	if rm.MarriageTypeDetail != "" {
		resp.MarriageTypeDetail = &rm.MarriageTypeDetail
	}
	resp.MarriageNotes, resp.MarriageNoteItems = notesFields(rm.MarriageNotes)
	resp.Notes, resp.NoteItems = notesFields(rm.Notes)
	return resp
}

// nonEmptyString returns nil for an unset or empty optional read-model string,
// so the field is omitted from the response.
func nonEmptyString(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// convertReadModelSourceToGenerated converts a repository.SourceReadModel to the generated Source type.
func convertReadModelSourceToGenerated(rm repository.SourceReadModel) Source {
	resp := Source{
		Id:            rm.ID,
		Title:         rm.Title,
		SourceType:    SourceType(rm.SourceType),
		Private:       privateFlag(rm.Restriction.IsPrivate()),
		Version:       rm.Version,
		CitationCount: rm.CitationCount,
	}
	if rm.Author != "" {
		resp.Author = &rm.Author
	}
	if rm.Publisher != "" {
		resp.Publisher = &rm.Publisher
	}
	if rm.URL != "" {
		resp.Url = &rm.URL
	}
	resp.Notes, resp.NoteItems = notesFields(rm.Notes)
	return resp
}

func convertReadModelCitationToGenerated(rm repository.CitationReadModel) Citation {
	resp := Citation{
		Id:          rm.ID,
		SourceId:    rm.SourceID,
		SourceTitle: rm.SourceTitle,
		FactType:    FactType(rm.FactType),
		FactOwnerId: rm.FactOwnerID,
		FactId:      rm.FactID,
		Private:     privateFlag(rm.Restriction.IsPrivate()),
		Version:     rm.Version,
	}
	if rm.Page != "" {
		resp.Page = &rm.Page
	}
	if rm.Volume != "" {
		resp.Volume = &rm.Volume
	}
	if string(rm.SourceQuality) != "" {
		sq := SourceQuality(rm.SourceQuality)
		resp.SourceQuality = &sq
	}
	if string(rm.InformantType) != "" {
		it := InformantType(rm.InformantType)
		resp.InformantType = &it
	}
	if string(rm.EvidenceType) != "" {
		et := EvidenceType(rm.EvidenceType)
		resp.EvidenceType = &et
	}
	if rm.QuotedText != "" {
		resp.QuotedText = &rm.QuotedText
	}
	if rm.EntryDate != "" {
		resp.EntryDate = &rm.EntryDate
	}
	resp.Analysis = notesText(rm.Analysis)
	if rm.TemplateID != "" {
		resp.TemplateId = &rm.TemplateID
	}
	if rm.GedcomXref != "" {
		resp.GedcomXref = &rm.GedcomXref
	}
	return resp
}

// coordinateOriginToGenerated converts a coordinate pair's origin (#1563) to
// the API type, or nil for none.
func coordinateOriginToGenerated(origin *domain.CoordinateOrigin) *CoordinateOrigin {
	if origin == nil {
		return nil
	}
	resp := CoordinateOrigin{Source: CoordinateSource(origin.Source)}
	if origin.Provider != "" {
		resp.Provider = &origin.Provider
	}
	if origin.Precision != "" {
		precision := MatchPrecision(origin.Precision)
		resp.Precision = &precision
	}
	return &resp
}

// coordinateOriginFromGenerated converts a stated origin to the domain type,
// or nil when none was stated; the command validates it.
func coordinateOriginFromGenerated(origin *CoordinateOrigin) *domain.CoordinateOrigin {
	if origin == nil {
		return nil
	}
	o := domain.CoordinateOrigin{Source: domain.CoordinateSource(origin.Source)}
	if origin.Provider != nil {
		o.Provider = *origin.Provider
	}
	if origin.Precision != nil {
		o.Precision = domain.MatchPrecision(*origin.Precision)
	}
	return &o
}

// coordinateSourcesToGenerated converts a map location's origins, always
// as a list.
func coordinateSourcesToGenerated(sources []domain.CoordinateSource) []CoordinateSource {
	resp := make([]CoordinateSource, len(sources))
	for i, source := range sources {
		resp[i] = CoordinateSource(source)
	}
	return resp
}
