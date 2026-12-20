package domain

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// HistoricalEventCategory is the kind of a historical event (ADR-012 §2),
// bundled or user-entered.
type HistoricalEventCategory string

// The categories a historical event may have.
const (
	HistoricalEventWar       HistoricalEventCategory = "war"
	HistoricalEventEpidemic  HistoricalEventCategory = "epidemic"
	HistoricalEventFamine    HistoricalEventCategory = "famine"
	HistoricalEventDisaster  HistoricalEventCategory = "disaster"
	HistoricalEventMigration HistoricalEventCategory = "migration"
	HistoricalEventPolitical HistoricalEventCategory = "political"
	HistoricalEventLaw       HistoricalEventCategory = "law"
	// HistoricalEventOther is for a user-entered event none of the others
	// fit, such as a strike or a church founding (#2101). No bundled event
	// has it.
	HistoricalEventOther HistoricalEventCategory = "other"
)

// Valid reports whether c is one of the categories.
func (c HistoricalEventCategory) Valid() bool {
	switch c {
	case HistoricalEventWar, HistoricalEventEpidemic, HistoricalEventFamine, HistoricalEventDisaster,
		HistoricalEventMigration, HistoricalEventPolitical, HistoricalEventLaw, HistoricalEventOther:
		return true
	}
	return false
}

// HistoricalEvent is a historical event a user entered for their tree, such
// as a mill fire or a county flood (ADR-012 §4, #1893). It is shown on
// timelines beside the bundled set and matched to people by the same rule.
// It is main-only: local context, not a research claim a branch forks.
type HistoricalEvent struct {
	ID        uuid.UUID               `json:"id"`
	Name      string                  `json:"name"`
	StartYear int                     `json:"start_year"`
	EndYear   *int                    `json:"end_year,omitempty"` // nil for a single year
	Category  HistoricalEventCategory `json:"category"`
	// Countries are the names of the countries it applied to, as a place's
	// top level is written; empty means it applied everywhere.
	Countries []string `json:"countries,omitempty"`
	// Citations say where the event is documented, one per entry.
	Citations []string `json:"citations,omitempty"`
	Version   int64    `json:"version"`
}

// HistoricalEventValidationError is a validation error for a HistoricalEvent.
type HistoricalEventValidationError struct {
	Field   string
	Message string
}

func (e HistoricalEventValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// Limits on a user-entered historical event's text.
const (
	maxHistoricalEventName     = 200
	maxHistoricalEventCitation = 1000
	// maxHistoricalEventYear bounds both years, so a year fits every store's
	// integer column and is refused before it is appended.
	maxHistoricalEventYear = 9999
)

// NewHistoricalEvent creates a historical event with a new ID.
func NewHistoricalEvent(name string, startYear int, category HistoricalEventCategory) *HistoricalEvent {
	return &HistoricalEvent{ID: uuid.New(), Name: name, StartYear: startYear, Category: category, Version: 1}
}

// Validate checks the event as the bundled set's loader checks its entries:
// a name, a start year, an end year after it if any, a known category, and
// countries that are each one place part, since a country is matched against
// the top level of a place (ADR-012 §3).
func (h *HistoricalEvent) Validate() error {
	var errs []error
	add := func(field, msg string) {
		errs = append(errs, HistoricalEventValidationError{Field: field, Message: msg})
	}
	switch {
	case strings.TrimSpace(h.Name) == "":
		add("name", "cannot be empty")
	case utf8.RuneCountInString(h.Name) > maxHistoricalEventName:
		add("name", fmt.Sprintf("cannot exceed %d characters", maxHistoricalEventName))
	}
	switch {
	case h.StartYear == 0:
		add("start_year", "is required")
	case h.StartYear < -maxHistoricalEventYear || h.StartYear > maxHistoricalEventYear:
		add("start_year", fmt.Sprintf("must be between %d and %d", -maxHistoricalEventYear, maxHistoricalEventYear))
	}
	if h.EndYear != nil && (*h.EndYear < -maxHistoricalEventYear || *h.EndYear > maxHistoricalEventYear) {
		add("end_year", fmt.Sprintf("must be between %d and %d", -maxHistoricalEventYear, maxHistoricalEventYear))
	}
	if h.EndYear != nil && *h.EndYear <= h.StartYear {
		add("end_year", "must be after start_year; leave it out for a single year")
	}
	if !h.Category.Valid() {
		add("category", fmt.Sprintf("%q is not a category", h.Category))
	}
	for _, c := range h.Countries {
		switch {
		case strings.TrimSpace(c) == "":
			add("countries", "a country cannot be empty")
		case strings.Contains(c, ","):
			add("countries", fmt.Sprintf("%q is not one place part: a country contains no comma", c))
		case utf8.RuneCountInString(c) > maxHistoricalEventName:
			add("countries", fmt.Sprintf("a country cannot exceed %d characters", maxHistoricalEventName))
		}
	}
	for _, c := range h.Citations {
		switch {
		case strings.TrimSpace(c) == "":
			add("citations", "a citation cannot be empty")
		case utf8.RuneCountInString(c) > maxHistoricalEventCitation:
			add("citations", fmt.Sprintf("a citation cannot exceed %d characters", maxHistoricalEventCitation))
		}
	}
	return errors.Join(errs...)
}

// BundledHistoricalEventStreamID is the stream that records whether the
// bundled event with ID bundledID is hidden for the tree: a UUID derived from
// the ID, so every hide and show of one event lands on one stream.
func BundledHistoricalEventStreamID(bundledID string) uuid.UUID {
	return uuid.NewSHA1(bundledHistoricalEventNamespace, []byte(bundledID))
}

// bundledHistoricalEventNamespace is the namespace of
// BundledHistoricalEventStreamID. Changing it would orphan every logged hide.
var bundledHistoricalEventNamespace = uuid.MustParse("5d0b7d0e-3f43-4f8e-9a52-6c1f1b0e8a93")
