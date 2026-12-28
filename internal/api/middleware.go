package api

import (
	"errors"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// APIError represents a standardized API error response.
type APIError struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

// Error codes.
const (
	CodeBadRequest = "BAD_REQUEST"
	CodeNotFound   = "NOT_FOUND"
	CodeConflict   = "CONFLICT"
	// CodeVersionConflict marks a 409 for a stale version: the record changed
	// since the client read it. Every other 409 refusal keeps CodeConflict
	// unless its operation documents its own code.
	CodeVersionConflict = "VERSION_CONFLICT"
	CodeInternalError   = "INTERNAL_ERROR"
	CodeValidation      = "VALIDATION_ERROR"
	// CodeNoteInUse marks a 409 refusing to delete a note that records still
	// point to (#1376).
	CodeNoteInUse = "NOTE_IN_USE"
	// CodeMediaLibraryTimeout marks a 503 for a media library that did not
	// answer in time, so whether an item is an image is not known (#2261).
	CodeMediaLibraryTimeout = "MEDIA_LIBRARY_TIMEOUT"
)

// customErrorHandler handles errors and returns consistent JSON responses.
func customErrorHandler(err error, c echo.Context) {
	if c.Response().Committed {
		return
	}

	code, apiErr, ok := mapKnownAPIError(err)
	if !ok {
		var he *echo.HTTPError
		if errors.As(err, &he) {
			code = he.Code
			msg, isStr := he.Message.(string)
			if !isStr {
				msg = http.StatusText(code)
			}
			apiErr = APIError{
				Code:    httpStatusToCode(code),
				Message: msg,
			}
		} else {
			code = http.StatusInternalServerError
			apiErr = APIError{
				Code:    CodeInternalError,
				Message: "An unexpected error occurred",
			}
			c.Logger().Error(err)
		}
	}

	_ = c.JSON(code, apiErr)
}

func mapKnownAPIError(err error) (int, APIError, bool) {
	if msg, ok := notFoundErrorMessage(err); ok {
		return http.StatusNotFound, APIError{Code: CodeNotFound, Message: msg}, true
	}
	if code, apiErr, ok := conflictAPIError(err); ok {
		return code, apiErr, true
	}
	switch {
	case errors.Is(err, command.ErrMediaLibraryTimeout):
		return http.StatusServiceUnavailable, APIError{
			Code:    CodeMediaLibraryTimeout,
			Message: "The media library did not answer in time, so the file could not be checked. Nothing was changed; please try again.",
		}, true
	case errors.Is(err, http.ErrNotMultipart), errors.Is(err, http.ErrMissingBoundary):
		// The generated adapter of a multipart route fails with these
		// before the handler runs.
		return http.StatusBadRequest, APIError{
			Code:    CodeBadRequest,
			Message: "Request must be multipart/form-data with a boundary",
		}, true
	case errors.Is(err, command.ErrChildNotInFamily):
		return http.StatusBadRequest, APIError{
			Code:    CodeBadRequest,
			Message: "Child is not in this family",
		}, true
	case errors.Is(err, command.ErrInvalidFamilyInput):
		return http.StatusBadRequest, APIError{
			Code:    CodeValidation,
			Message: err.Error(),
		}, true
	case errors.Is(err, command.ErrInvalidInput):
		return http.StatusBadRequest, APIError{
			Code:    CodeValidation,
			Message: err.Error(),
			Details: invalidInputDetails(err),
		}, true
	default:
		return 0, APIError{}, false
	}
}

func notFoundErrorMessage(err error) (string, bool) {
	switch {
	case errors.Is(err, command.ErrPersonNotFound):
		return "Person not found", true
	case errors.Is(err, command.ErrNameNotFound):
		// Also covers a name id that belongs to another person.
		return "Name not found", true
	case errors.Is(err, query.ErrNotFound):
		return "Resource not found", true
	case errors.Is(err, command.ErrFamilyNotFound):
		return "Family not found", true
	case errors.Is(err, command.ErrSourceNotFound):
		return "Source not found", true
	case errors.Is(err, command.ErrCitationNotFound):
		return "Citation not found", true
	default:
		return "", false
	}
}

func conflictAPIError(err error) (int, APIError, bool) {
	if errors.Is(err, repository.ErrConcurrencyConflict) {
		return http.StatusConflict, APIError{
			Code:    CodeVersionConflict,
			Message: "Resource was modified by another request. Please reload and try again.",
		}, true
	}
	var msg string
	switch {
	case errors.Is(err, command.ErrPersonHasFamilies):
		msg = "Person is linked to families and cannot be deleted"
	case errors.Is(err, command.ErrAssociationHasCitations):
		msg = "Person is named in an association that has citations and cannot be deleted"
	case errors.Is(err, command.ErrFamilyHasChildren):
		msg = "Family has children and cannot be deleted"
	case errors.Is(err, command.ErrChildAlreadyLinked):
		msg = "Child is already linked to a family"
	case errors.Is(err, command.ErrParentSlotsFull):
		msg = "Both parent slots are already filled for this family"
	case errors.Is(err, command.ErrTargetHasParentFamily):
		msg = "Target person already has a parent family; omit shared_parent"
	case errors.Is(err, command.ErrCircularAncestry):
		msg = "Circular ancestry detected - this would create an impossible family tree"
	case errors.Is(err, command.ErrAncestryProjectionStale):
		msg = "Ancestry projection is out of sync with the event log; run rebuild before modifying ancestry"
	case errors.Is(err, command.ErrSourceHasCitations):
		msg = "Source has citations and cannot be deleted"
	default:
		return 0, APIError{}, false
	}
	return http.StatusConflict, APIError{Code: CodeConflict, Message: msg}, true
}

// invalidInputDetails names the field of a rejected date (invalidDateDetails)
// or place coordinate (#1604), or is nil for any other error.
func invalidInputDetails(err error) map[string]any {
	if details := invalidDateDetails(err); details != nil {
		return details
	}
	var coordErr *command.InvalidCoordinateError
	if errors.As(err, &coordErr) {
		return map[string]any{"field": coordErr.Field}
	}
	return nil
}

// invalidDateDetails describes a rejected date for the client, or is nil for
// any other error: the field, and whether the text can't be read as a date at
// all, in which case it can be kept as a date phrase instead (#978).
func invalidDateDetails(err error) map[string]any {
	var dateErr *command.InvalidDateError
	var reason *domain.DateInputError
	if !errors.As(err, &dateErr) || !errors.As(err, &reason) {
		return nil
	}
	return map[string]any{"field": dateErr.Field, "unreadable": reason.Unreadable}
}

// optionalDetails adapts details to the generated Error type, omitting nil.
func optionalDetails(details map[string]any) *map[string]any { //nolint:gocritic // matches generated API type
	if details == nil {
		return nil
	}
	return &details
}

// httpStatusToCode converts HTTP status to error code.
func httpStatusToCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return CodeBadRequest
	case http.StatusNotFound:
		return CodeNotFound
	case http.StatusConflict:
		return CodeConflict
	default:
		return CodeInternalError
	}
}

// NewAPIError creates a new API error with the given code and message.
func NewAPIError(code, message string) *APIError {
	return &APIError{
		Code:    code,
		Message: message,
	}
}

// WithDetails adds details to the error.
func (e *APIError) WithDetails(details map[string]any) *APIError {
	e.Details = details
	return e
}
