package domain_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
)

func TestHistoricalEvent_Validate(t *testing.T) {
	year := func(y int) *int { return &y }
	tests := []struct {
		name   string
		modify func(*domain.HistoricalEvent)
		field  string // the field the error names; "" for a valid event
	}{
		{"valid single year", func(*domain.HistoricalEvent) {}, ""},
		{"valid span, countries and citations", func(h *domain.HistoricalEvent) {
			h.EndYear, h.Countries, h.Citations = year(1890), []string{"Scotland"}, []string{"Dundee Courier, 3 Mar 1889"}
		}, ""},
		{"BC year", func(h *domain.HistoricalEvent) { h.StartYear = -44 }, ""},
		{"no name", func(h *domain.HistoricalEvent) { h.Name = "  " }, "name"},
		{"long name", func(h *domain.HistoricalEvent) { h.Name = strings.Repeat("a", 201) }, "name"},
		{"no start year", func(h *domain.HistoricalEvent) { h.StartYear = 0 }, "start_year"},
		{"end year not after start", func(h *domain.HistoricalEvent) { h.EndYear = year(1889) }, "end_year"},
		{"unknown category", func(h *domain.HistoricalEvent) { h.Category = "flood" }, "category"},
		{"empty country", func(h *domain.HistoricalEvent) { h.Countries = []string{" "} }, "countries"},
		{"country of two parts", func(h *domain.HistoricalEvent) { h.Countries = []string{"Dundee, Scotland"} }, "countries"},
		{"long country", func(h *domain.HistoricalEvent) { h.Countries = []string{strings.Repeat("a", 201)} }, "countries"},
		{"empty citation", func(h *domain.HistoricalEvent) { h.Citations = []string{""} }, "citations"},
		{"long citation", func(h *domain.HistoricalEvent) { h.Citations = []string{strings.Repeat("a", 1001)} }, "citations"},
		{"200 non-ASCII characters", func(h *domain.HistoricalEvent) {
			h.Name, h.Countries, h.Citations = strings.Repeat("é", 200), []string{strings.Repeat("é", 200)}, []string{strings.Repeat("é", 1000)}
		}, ""},
		{"201 non-ASCII characters", func(h *domain.HistoricalEvent) { h.Name = strings.Repeat("é", 201) }, "name"},
		{"start year at the bound", func(h *domain.HistoricalEvent) { h.StartYear, h.EndYear = -9999, year(9999) }, ""},
		{"start year past the bound", func(h *domain.HistoricalEvent) { h.StartYear = 2147483648 }, "start_year"},
		{"end year past the bound", func(h *domain.HistoricalEvent) { h.EndYear = year(10000) }, "end_year"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := domain.NewHistoricalEvent("Mill fire", 1889, domain.HistoricalEventDisaster)
			tt.modify(h)
			err := h.Validate()
			if tt.field == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.field+":")
		})
	}
}

func TestNewHistoricalEvent(t *testing.T) {
	h := domain.NewHistoricalEvent("Mill fire", 1889, domain.HistoricalEventDisaster)
	assert.NotEqual(t, uuid.Nil, h.ID)
	assert.Equal(t, int64(1), h.Version)
	assert.Equal(t, "category: bad", domain.HistoricalEventValidationError{Field: "category", Message: "bad"}.Error())
}

func TestHistoricalEventCategory_Valid(t *testing.T) {
	for _, c := range []domain.HistoricalEventCategory{"war", "epidemic", "famine", "disaster", "migration", "political", "law", "other"} {
		assert.True(t, c.Valid(), c)
	}
	assert.False(t, domain.HistoricalEventCategory("flood").Valid())
}

// Every hide and show of one bundled event lands on one stream, and two
// events never share one.
func TestBundledHistoricalEventStreamID(t *testing.T) {
	a := domain.BundledHistoricalEventStreamID("wikidata:Q8676")
	assert.Equal(t, a, domain.BundledHistoricalEventStreamID("wikidata:Q8676"))
	assert.NotEqual(t, a, domain.BundledHistoricalEventStreamID("wikidata:Q46083"))

	hidden := domain.NewBundledHistoricalEventHidden("wikidata:Q8676", "American Civil War")
	shown := domain.NewBundledHistoricalEventShown("wikidata:Q8676", "American Civil War")
	assert.Equal(t, a, hidden.AggregateID())
	assert.Equal(t, a, shown.AggregateID())
	assert.Equal(t, "BundledHistoricalEventHidden", hidden.EventType())
	assert.Equal(t, "BundledHistoricalEventShown", shown.EventType())
}

func TestHistoricalEventEvents(t *testing.T) {
	end := 1890
	h := domain.NewHistoricalEvent("Mill fire", 1889, domain.HistoricalEventDisaster)
	h.EndYear, h.Countries, h.Citations = &end, []string{"Scotland"}, []string{"Courier"}
	created := domain.NewHistoricalEventCreated(h)
	assert.Equal(t, "HistoricalEventCreated", created.EventType())
	assert.Equal(t, h.ID, created.AggregateID())
	assert.Equal(t, []any{"Mill fire", 1889, &end, domain.HistoricalEventDisaster, []string{"Scotland"}, []string{"Courier"}},
		[]any{created.Name, created.StartYear, created.EndYear, created.Category, created.Countries, created.Citations})

	updated := domain.NewHistoricalEventUpdated(h.ID, map[string]any{"name": "Great mill fire"})
	assert.Equal(t, "HistoricalEventUpdated", updated.EventType())
	assert.Equal(t, h.ID, updated.AggregateID())

	deleted := domain.NewHistoricalEventDeleted(h.ID, "duplicate")
	assert.Equal(t, "HistoricalEventDeleted", deleted.EventType())
	assert.Equal(t, h.ID, deleted.AggregateID())
	assert.Equal(t, "duplicate", deleted.Reason)
}
