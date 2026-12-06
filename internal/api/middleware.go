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
)

// customErrorHandler handles errors and returns consistent JSON responses.
func customErrorHandler(err error, c echo.Context) {
	if c.Response().Committed {
		return
	}

	var apiErr APIError
	code := http.StatusInternalServerError

	switch {
	case errors.Is(err, command.ErrPersonNotFound):
		code = http.StatusNotFound
		apiErr = APIError{
			Code:    CodeNotFound,
			Message: "Person not found",
		}
	case errors.Is(err, command.ErrNameNotFound):
		// Also covers a name id that belongs to another person.
		code = http.StatusNotFound
		apiErr = APIError{
			Code:    CodeNotFound,
			Message: "Name not found",
		}
	case errors.Is(err, query.ErrNotFound):
		code = http.StatusNotFound
		apiErr = APIError{
			Code:    CodeNotFound,
			Message: "Resource not found",
		}
	case errors.Is(err, repository.ErrConcurrencyConflict):
		code = http.StatusConflict
		apiErr = APIError{
			Code:    CodeVersionConflict,
			Message: "Resource was modified by another request. Please reload and try again.",
		}
	case errors.Is(err, command.ErrPersonHasFamilies):
		code = http.StatusConflict
		apiErr = APIError{
			Code:    CodeConflict,
			Message: "Person is linked to families and cannot be deleted",
		}
	case errors.Is(err, command.ErrAssociationHasCitations):
		code = http.StatusConflict
		apiErr = APIError{
			Code:    CodeConflict,
			Message: "Person is named in an association that has citations and cannot be deleted",
		}
	case errors.Is(err, command.ErrFamilyNotFound):
		code = http.StatusNotFound
		apiErr = APIError{
			Code:    CodeNotFound,
			Message: "Family not found",
		}
	case errors.Is(err, command.ErrFamilyHasChildren):
		code = http.StatusConflict
		apiErr = APIError{
			Code:    CodeConflict,
			Message: "Family has children and cannot be deleted",
		}
	case errors.Is(err, command.ErrChildAlreadyLinked):
		code = http.StatusConflict
		apiErr = APIError{
			Code:    CodeConflict,
			Message: "Child is already linked to a family",
		}
	case errors.Is(err, command.ErrParentSlotsFull):
		code = http.StatusConflict
		apiErr = APIError{
			Code:    CodeConflict,
			Message: "Both parent slots are already filled for this family",
		}
	case errors.Is(err, command.ErrChildNotInFamily):
		code = http.StatusBadRequest
		apiErr = APIError{
			Code:    CodeBadRequest,
			Message: "Child is not in this family",
		}
	case errors.Is(err, command.ErrCircularAncestry):
		code = http.StatusConflict
		apiErr = APIError{
			Code:    CodeConflict,
			Message: "Circular ancestry detected - this would create an impossible family tree",
		}
	case errors.Is(err, command.ErrSourceNotFound):
		code = http.StatusNotFound
		apiErr = APIError{
			Code:    CodeNotFound,
			Message: "Source not found",
		}
	case errors.Is(err, command.ErrSourceHasCitations):
		code = http.StatusConflict
		apiErr = APIError{
			Code:    CodeConflict,
			Message: "Source has citations and cannot be deleted",
		}
	case errors.Is(err, command.ErrCitationNotFound):
		code = http.StatusNotFound
		apiErr = APIError{
			Code:    CodeNotFound,
			Message: "Citation not found",
		}
	case errors.Is(err, command.ErrInvalidFamilyInput):
		code = http.StatusBadRequest
		apiErr = APIError{
			Code:    CodeValidation,
			Message: err.Error(),
		}
	case errors.Is(err, command.ErrInvalidInput):
		code = http.StatusBadRequest
		apiErr = APIError{
			Code:    CodeValidation,
			Message: err.Error(),
			Details: invalidInputDetails(err),
		}
	default:
		// Check if it's an Echo HTTP error
		var he *echo.HTTPError
		if errors.As(err, &he) {
			code = he.Code
			if msg, ok := he.Message.(string); ok {
				apiErr = APIError{
					Code:    httpStatusToCode(code),
					Message: msg,
				}
			} else {
				apiErr = APIError{
					Code:    httpStatusToCode(code),
					Message: http.StatusText(code),
				}
			}
		} else {
			// Unknown error - return generic internal error
			apiErr = APIError{
				Code:    CodeInternalError,
				Message: "An unexpected error occurred",
			}
			// Log the actual error for debugging
			c.Logger().Error(err)
		}
	}

	_ = c.JSON(code, apiErr)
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
