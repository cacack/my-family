package command_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func historicalHandler() (*command.Handler, *memory.ReadModelStore, *memory.EventStore) {
	events := memory.NewEventStore()
	read := memory.NewReadModelStore()
	return command.NewHandler(events, read), read, events
}

func TestCreateHistoricalEvent(t *testing.T) {
	ctx := context.Background()
	handler, read, _ := historicalHandler()

	res, err := handler.CreateHistoricalEvent(ctx, command.CreateHistoricalEventInput{
		Name: " Mill fire ", StartYear: 1889, EndYear: ptr(1890), Category: domain.HistoricalEventDisaster,
		Countries: []string{" Scotland "}, Citations: []string{"Dundee Courier, 3 Mar 1889"},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.Version)
	got, err := read.GetHistoricalEvent(ctx, res.ID)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "Mill fire", got.Name)
	assert.Equal(t, []string{"Scotland"}, got.Countries)
	assert.Equal(t, 1890, *got.EndYear)

	for name, input := range map[string]command.CreateHistoricalEventInput{
		"no name":          {StartYear: 1889, Category: domain.HistoricalEventDisaster},
		"no start year":    {Name: "Fire", Category: domain.HistoricalEventDisaster},
		"unknown category": {Name: "Fire", StartYear: 1889, Category: "flood"},
		"two-part country": {Name: "Fire", StartYear: 1889, Category: domain.HistoricalEventDisaster, Countries: []string{"Dundee, Scotland"}},
	} {
		_, err := handler.CreateHistoricalEvent(ctx, input)
		assert.ErrorIs(t, err, command.ErrInvalidInput, name)
	}
}

func TestUpdateHistoricalEvent(t *testing.T) {
	ctx := context.Background()
	handler, read, _ := historicalHandler()
	res, err := handler.CreateHistoricalEvent(ctx, command.CreateHistoricalEventInput{
		Name: "Mill fire", StartYear: 1889, EndYear: ptr(1890), Category: domain.HistoricalEventDisaster,
		Countries: []string{"Scotland"}, Citations: []string{"Courier"},
	})
	require.NoError(t, err)

	// Every field at once; end year and citations cleared.
	up, err := handler.UpdateHistoricalEvent(ctx, command.UpdateHistoricalEventInput{
		ID: res.ID, Name: ptr("Great mill fire"), StartYear: ptr(1888), EndYear: command.Clear[int](),
		Category: ptr(domain.HistoricalEventLaw), Countries: command.Set([]string{"England", " Wales"}),
		Citations: command.Clear[[]string](), Version: res.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), up.Version)
	got, err := read.GetHistoricalEvent(ctx, res.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.HistoricalEventReadModel{ID: res.ID, Name: "Great mill fire", StartYear: 1888,
		Category: domain.HistoricalEventLaw, Countries: []string{"England", "Wales"},
		Version: 2, UpdatedAt: got.UpdatedAt}, *got)

	// Setting an end year again.
	up, err = handler.UpdateHistoricalEvent(ctx, command.UpdateHistoricalEventInput{ID: res.ID, EndYear: command.Set(1895), Version: 2})
	require.NoError(t, err)
	got, err = read.GetHistoricalEvent(ctx, res.ID)
	require.NoError(t, err)
	assert.Equal(t, 1895, *got.EndYear)

	// Nothing changed: no event, same version.
	same, err := handler.UpdateHistoricalEvent(ctx, command.UpdateHistoricalEventInput{ID: res.ID, Name: ptr("Great mill fire"), Version: up.Version})
	require.NoError(t, err)
	assert.Equal(t, up.Version, same.Version)

	// The event as it would be is validated: an end year before the start.
	_, err = handler.UpdateHistoricalEvent(ctx, command.UpdateHistoricalEventInput{ID: res.ID, StartYear: ptr(1900), Version: up.Version})
	assert.ErrorIs(t, err, command.ErrInvalidInput)

	_, err = handler.UpdateHistoricalEvent(ctx, command.UpdateHistoricalEventInput{ID: res.ID, Name: ptr("x"), Version: 1})
	assert.ErrorIs(t, err, repository.ErrConcurrencyConflict)
	_, err = handler.UpdateHistoricalEvent(ctx, command.UpdateHistoricalEventInput{ID: uuid.New(), Name: ptr("x"), Version: 1})
	assert.ErrorIs(t, err, command.ErrHistoricalEventNotFound)
}

func TestDeleteHistoricalEvent(t *testing.T) {
	ctx := context.Background()
	handler, read, _ := historicalHandler()
	res, err := handler.CreateHistoricalEvent(ctx, command.CreateHistoricalEventInput{Name: "Mill fire", StartYear: 1889, Category: domain.HistoricalEventDisaster})
	require.NoError(t, err)

	assert.ErrorIs(t, handler.DeleteHistoricalEvent(ctx, res.ID, 2), repository.ErrConcurrencyConflict)
	require.NoError(t, handler.DeleteHistoricalEvent(ctx, res.ID, res.Version))
	got, err := read.GetHistoricalEvent(ctx, res.ID)
	require.NoError(t, err)
	assert.Nil(t, got)
	assert.ErrorIs(t, handler.DeleteHistoricalEvent(ctx, res.ID, res.Version), command.ErrHistoricalEventNotFound)
}

func TestSetBundledHistoricalEventHidden(t *testing.T) {
	ctx := context.Background()
	handler, read, events := historicalHandler()
	const civilWar = "wikidata:Q8676"
	stream := domain.BundledHistoricalEventStreamID(civilWar)
	streamLen := func() int {
		t.Helper()
		got, err := events.ReadStream(ctx, stream)
		if errors.Is(err, repository.ErrStreamNotFound) {
			return 0
		}
		require.NoError(t, err)
		return len(got)
	}
	hidden := func() []string {
		t.Helper()
		ids, err := read.ListHiddenHistoricalEvents(ctx)
		require.NoError(t, err)
		return ids
	}

	// Showing an event that is shown appends nothing.
	require.NoError(t, handler.SetBundledHistoricalEventHidden(ctx, civilWar, false))
	assert.Equal(t, 0, streamLen())

	require.NoError(t, handler.SetBundledHistoricalEventHidden(ctx, civilWar, true))
	require.NoError(t, handler.SetBundledHistoricalEventHidden(ctx, civilWar, true))
	assert.Equal(t, []string{civilWar}, hidden())
	assert.Equal(t, 1, streamLen())

	require.NoError(t, handler.SetBundledHistoricalEventHidden(ctx, civilWar, false))
	assert.Empty(t, hidden())
	assert.Equal(t, 2, streamLen())

	assert.ErrorIs(t, handler.SetBundledHistoricalEventHidden(ctx, "wikidata:Q1", true), command.ErrHistoricalEventNotFound)

	// A hide the read model never saw, as when its projection failed, is
	// still the state: showing the event appends the show that undoes it.
	const worldWarI = "wikidata:Q361"
	wwi := domain.BundledHistoricalEventStreamID(worldWarI)
	require.NoError(t, events.Append(ctx, wwi, "HistoricalEvent",
		[]domain.Event{domain.NewBundledHistoricalEventHidden(worldWarI, "World War I")}, -1, repository.MainScope))
	require.NoError(t, handler.SetBundledHistoricalEventHidden(ctx, worldWarI, false))
	got, err := events.ReadStream(ctx, wwi)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "BundledHistoricalEventShown", got[1].EventType)
}

func TestRollbackHistoricalEvent(t *testing.T) {
	ctx := context.Background()
	handler, read, _ := historicalHandler()
	res, err := handler.CreateHistoricalEvent(ctx, command.CreateHistoricalEventInput{
		Name: "Mill fire", StartYear: 1889, Category: domain.HistoricalEventDisaster, Countries: []string{"Scotland"},
	})
	require.NoError(t, err)
	_, err = handler.UpdateHistoricalEvent(ctx, command.UpdateHistoricalEventInput{
		ID: res.ID, Name: ptr("Great mill fire"), EndYear: command.Set(1891), Countries: command.Clear[[]string](), Version: 1,
	})
	require.NoError(t, err)

	result, err := handler.RollbackHistoricalEvent(ctx, res.ID, 1)
	require.NoError(t, err)
	assert.Equal(t, int64(3), result.NewVersion)
	got, err := read.GetHistoricalEvent(ctx, res.ID)
	require.NoError(t, err)
	assert.Equal(t, "Mill fire", got.Name)
	assert.Nil(t, got.EndYear)
	assert.Equal(t, []string{"Scotland"}, got.Countries)

	require.NoError(t, handler.DeleteHistoricalEvent(ctx, res.ID, 3))
	_, err = handler.RollbackHistoricalEvent(ctx, res.ID, 1)
	assert.ErrorIs(t, err, command.ErrRollbackDeletedEntity)
}

// Historical events are main-only: a branch-scoped write is refused.
func TestHistoricalEvent_MainOnly(t *testing.T) {
	ctx := context.Background()
	handler, _, _ := historicalHandler()
	branch, err := domain.NewBranch("Research", "", 0)
	require.NoError(t, err)
	_, err = handler.WithBranch(branch).CreateHistoricalEvent(ctx, command.CreateHistoricalEventInput{Name: "Mill fire", StartYear: 1889, Category: domain.HistoricalEventDisaster})
	assert.ErrorIs(t, err, command.ErrEventTypeNotBranchAware)
}
