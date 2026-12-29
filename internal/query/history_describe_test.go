package query

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// storedEvent builds a StoredEvent as the store would hold it.
func storedEvent(t *testing.T, streamID uuid.UUID, position int64, e domain.Event) repository.StoredEvent {
	t.Helper()
	data, err := json.Marshal(e)
	require.NoError(t, err)
	return repository.StoredEvent{ID: uuid.New(), StreamID: streamID, EventType: e.EventType(), Data: data, Position: position, Version: position}
}

// A person merge is reported on the survivor as "merged", with the merged
// person's name and every field the merge actually changed.
func TestTransform_PersonMerged(t *testing.T) {
	ctx := context.Background()
	es := memory.NewEventStore()
	survivor, merged := uuid.New(), uuid.New()
	require.NoError(t, es.Append(ctx, survivor, "Person", []domain.Event{
		domain.PersonCreated{BaseEvent: domain.NewBaseEvent(), PersonID: survivor, GivenName: "Ada", Surname: "Lovelace", BirthPlace: "London"},
		domain.NewPersonMerged(survivor, merged,
			map[string]any{"full_name": "Ada Byron", "given_name": "Ada"},
			map[string]any{"given_name": "Ada", "birth_place": "Marylebone"},
			nil, nil, nil, nil, nil),
	}, -1, repository.MainScope))

	service := NewHistoryService(es, memory.NewReadModelStore())
	history, err := service.GetEntityHistory(ctx, "person", survivor, 10, 0)
	require.NoError(t, err)
	require.Len(t, history.Entries, 2)

	merge := history.Entries[1]
	assert.Equal(t, "person", merge.EntityType)
	assert.Equal(t, "merged", merge.Action)
	assert.Equal(t, "Ada Lovelace", merge.EntityName)
	assert.Equal(t, map[string]FieldChange{
		"merged_person": {NewValue: "Ada Byron"},
		"birth_place":   {OldValue: "London", NewValue: "Marylebone"},
	}, merge.Changes, "an unchanged resolved field is not a change")
}

// When the state read hits its cap, the entries past the last event read carry
// no old value rather than a stale one.
func TestTransform_TruncatedStateReadOmitsOldValues(t *testing.T) {
	ctx := context.Background()
	es := memory.NewEventStore()
	person := uuid.New()
	require.NoError(t, es.Append(ctx, person, "Person", []domain.Event{
		domain.PersonCreated{BaseEvent: domain.NewBaseEvent(), PersonID: person, GivenName: "Ada", Surname: "Lovelace", BirthPlace: "London"},
		domain.NewPersonUpdated(person, map[string]any{"birth_place": "Marylebone"}),
		domain.NewPersonUpdated(person, map[string]any{"birth_place": "Ockham"}),
	}, -1, repository.MainScope))

	saved := maxHistoryStateEvents
	maxHistoryStateEvents = 2
	t.Cleanup(func() { maxHistoryStateEvents = saved })

	service := NewHistoryService(es, memory.NewReadModelStore())
	history, err := service.GetEntityHistory(ctx, "person", person, 10, 0)
	require.NoError(t, err)
	require.Len(t, history.Entries, 3)
	assert.Equal(t, FieldChange{OldValue: "London", NewValue: "Marylebone"}, history.Entries[1].Changes["birth_place"])
	assert.Equal(t, FieldChange{NewValue: "Ockham"}, history.Entries[2].Changes["birth_place"], "past the cap the prior value is unknown")
}

// Entities the read model does not hold are named from their own events: a
// person by their primary name variant, a citation by its source's title, a
// long note by an excerpt.
func TestTransform_NamesFromEventStreams(t *testing.T) {
	ctx := context.Background()
	service := NewHistoryService(&mockEventStore{}, &mockReadModelStore{})

	person, source, citation, note := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	nameless := storedEvent(t, person, 1, domain.PersonCreated{BaseEvent: domain.NewBaseEvent(), PersonID: person})
	longText := strings.Repeat("Parish records mention the family repeatedly. ", 3)
	events := []repository.StoredEvent{
		nameless,
		storedEvent(t, person, 2, domain.NameAdded{BaseEvent: domain.NewBaseEvent(), PersonID: person, NameID: uuid.New(), GivenName: "Jane", Surname: "Doe", Nickname: "Jenny", IsPrimary: true}),
		storedEvent(t, source, 3, domain.SourceCreated{BaseEvent: domain.NewBaseEvent(), SourceID: source, Title: "Parish Register"}),
		storedEvent(t, citation, 4, domain.CitationCreated{BaseEvent: domain.NewBaseEvent(), CitationID: citation, SourceID: source, FactType: domain.FactPersonBurial}),
		storedEvent(t, note, 5, domain.NoteCreated{BaseEvent: domain.NewBaseEvent(), NoteID: note, Text: longText}),
	}

	entries, err := service.transformStoredEvents(ctx, events)
	require.NoError(t, err)
	require.Len(t, entries, 5)
	assert.Equal(t, `Jane "Jenny" Doe`, entries[0].EntityName)
	assert.Equal(t, FieldChange{NewValue: `Jane "Jenny" Doe`}, entries[1].Changes["name"])
	assert.Equal(t, "Parish Register", entries[2].EntityName)
	assert.Equal(t, "Parish Register (Burial)", entries[3].EntityName)
	require.NotNil(t, entries[3].ParentEntityID)
	assert.Equal(t, source, *entries[3].ParentEntityID)
	assert.True(t, strings.HasSuffix(entries[4].EntityName, "…"), entries[4].EntityName)
	assert.LessOrEqual(t, len([]rune(entries[4].EntityName)), noteExcerptLength+1)
}

// A name variant whose earlier state is not in the batch's streams reports
// only what can be known: the new name, or nothing for a removal.
func TestTransform_NameChangesWithoutPriorState(t *testing.T) {
	service := NewHistoryService(&mockEventStore{}, &mockReadModelStore{})
	person, nameID := uuid.New(), uuid.New()

	entries, err := service.transformStoredEvents(context.Background(), []repository.StoredEvent{
		storedEvent(t, person, 1, domain.NameUpdated{BaseEvent: domain.NewBaseEvent(), PersonID: person, NameID: nameID, GivenName: "Ann", Surname: "Lee"}),
		storedEvent(t, person, 2, domain.NameRemoved{BaseEvent: domain.NewBaseEvent(), PersonID: person, NameID: uuid.New()}),
	})
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, map[string]FieldChange{"name": {NewValue: "Ann Lee"}}, entries[0].Changes)
	assert.Empty(t, entries[1].Changes)
	assert.Equal(t, "person", entries[1].EntityType)
}

// Brick walls (#802) show in the person's history as updates naming the note
// set and the time the wall was broken through.
func TestTransform_BrickWalls(t *testing.T) {
	ctx := context.Background()
	es := memory.NewEventStore()
	person := uuid.New()
	since := time.Date(2020, 3, 1, 12, 0, 0, 0, time.UTC)
	resolved := domain.NewBrickWallResolved(person, "no baptism found", since)
	require.NoError(t, es.Append(ctx, person, "Person", []domain.Event{
		domain.PersonCreated{BaseEvent: domain.NewBaseEvent(), PersonID: person, GivenName: "Heinrich", Surname: "Mueller"},
		domain.NewBrickWallSet(person, "no baptism found"),
		resolved,
	}, -1, repository.MainScope))

	service := NewHistoryService(es, memory.NewReadModelStore())
	history, err := service.GetEntityHistory(ctx, "person", person, 10, 0)
	require.NoError(t, err)
	require.Len(t, history.Entries, 3)
	for _, entry := range history.Entries[1:] {
		assert.Equal(t, "person", entry.EntityType)
		assert.Equal(t, "updated", entry.Action)
		assert.Equal(t, "Heinrich Mueller", entry.EntityName)
	}
	assert.Equal(t, map[string]FieldChange{"brick_wall_note": {NewValue: "no baptism found"}}, history.Entries[1].Changes)
	assert.Equal(t, map[string]FieldChange{"brick_wall_resolved_at": {NewValue: resolved.ResolvedAt.Format(time.RFC3339Nano)}}, history.Entries[2].Changes)
}

// A file attached to an imported reference (#1504) shows in the item's
// history as an update naming the file, never its bytes.
func TestTransform_MediaContentAttached(t *testing.T) {
	ctx := context.Background()
	es := memory.NewEventStore()
	item := uuid.New()
	require.NoError(t, es.Append(ctx, item, "media", []domain.Event{
		domain.MediaCreated{BaseEvent: domain.NewBaseEvent(), MediaID: item, EntityType: "person", EntityID: uuid.New(), Title: "Wedding", MimeType: "jpg"},
		domain.NewMediaContentAttached(item, "image/jpeg", "wedding.jpg", []byte{1, 2, 3}, []byte{4}),
	}, -1, repository.MainScope))

	service := NewHistoryService(es, memory.NewReadModelStore())
	history, err := service.GetEntityHistory(ctx, "media", item, 10, 0)
	require.NoError(t, err)
	require.Len(t, history.Entries, 2)
	attach := history.Entries[1]
	assert.Equal(t, "media", attach.EntityType)
	assert.Equal(t, "updated", attach.Action)
	assert.Equal(t, "Wedding", attach.EntityName)
	assert.Equal(t, map[string]FieldChange{
		"mime_type": {OldValue: "jpg", NewValue: "image/jpeg"},
		"filename":  {OldValue: "", NewValue: "wedding.jpg"},
		"file_size": {OldValue: float64(0), NewValue: float64(3)},
	}, attach.Changes)
}

func TestConflictEntityType(t *testing.T) {
	assert.Equal(t, "life_event", conflictEntityType(&repository.StoredEvent{EventType: "LifeEventUpdated", StreamType: "event"}))
	assert.Equal(t, "person", conflictEntityType(&repository.StoredEvent{EventType: "NameAdded", StreamType: "Person"}))
	assert.Equal(t, "futurething", conflictEntityType(&repository.StoredEvent{EventType: "FutureThingCreated", StreamType: "FutureThing"}))
}

func TestFormatHelpers(t *testing.T) {
	assert.Equal(t, "Dr. John \"Jack\" van Smith Jr.", formatPersonNameFields(map[string]any{
		"name_prefix": "Dr.", "given_name": "John", "nickname": "Jack", "surname_prefix": "van", "surname": "Smith", "name_suffix": "Jr.",
	}))
	assert.Empty(t, formatPersonNameFields(nil))
	assert.Equal(t, "Marriage", factLabel("family_marriage"))
	assert.Equal(t, "Person as a Whole", factLabel("person_general"))
	assert.Equal(t, "Family as a Whole", factLabel("family_general"))
	assert.Equal(t, "Short note", excerpt("  Short\n note "))
	assert.Nil(t, emptyToNil(""))
	assert.Empty(t, parenthesize(""))
	assert.Equal(t, "Ada Byron", mergedPersonName(map[string]any{"given_name": "Ada", "surname": "Byron"}))
	assert.Equal(t, "raw text", normalizeFieldValue(map[string]any{"raw": "raw text", "year": 1850}))
	assert.Empty(t, (*streamState)(nil).str("anything"))
}

// People a family, an association or a child link refers to are still named
// once they are gone from the read model: from their own folded stream, read
// in one extra set-based read when the batch does not already hold it.
func TestTransform_DeletedRelatedPeopleNamedFromStreams(t *testing.T) {
	ctx := context.Background()
	es := memory.NewEventStore()
	rs := memory.NewReadModelStore()
	projector := repository.NewProjector(rs, memory.NewBranchStore())
	versions := map[uuid.UUID]int64{}
	write := func(streamID uuid.UUID, streamType string, events ...domain.Event) {
		t.Helper()
		require.NoError(t, es.Append(ctx, streamID, streamType, events, -1, repository.MainScope))
		for _, e := range events {
			versions[streamID]++
			require.NoError(t, projector.Project(ctx, e, versions[streamID], domain.MainBranchID))
		}
	}

	ann, bob, kid, family, assoc := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	write(ann, "Person", domain.NewPersonCreated(&domain.Person{ID: ann, GivenName: "Ann", Surname: "Lee"}))
	write(bob, "Person", domain.NewPersonCreated(&domain.Person{ID: bob, GivenName: "Bob", Surname: "Lee"}))
	write(kid, "Person", domain.NewPersonCreated(&domain.Person{ID: kid, GivenName: "Cy", Surname: "Lee"}))
	write(family, "Family",
		domain.NewFamilyCreated(&domain.Family{ID: family, Partner1ID: &ann, Partner2ID: &bob}),
		domain.NewChildLinkedToFamily(&domain.FamilyChild{FamilyID: family, PersonID: kid, RelationshipType: domain.ChildBiological}))
	write(assoc, "Association", domain.NewAssociationCreated(&domain.Association{ID: assoc, PersonID: ann, AssociateID: bob, Role: "godparent"}))
	write(assoc, "Association", domain.NewAssociationDeleted(assoc, ""))
	noRecord := uuid.New() // an associate with no record is named by the phrase (#2121)
	write(noRecord, "Association", domain.NewAssociationCreated(&domain.Association{ID: noRecord, PersonID: ann, Role: "witness", Phrase: "Jane Example"}))
	write(family, "Family", domain.NewFamilyDeleted(family, ""))
	for _, id := range []uuid.UUID{ann, bob, kid} {
		write(id, "Person", domain.NewPersonDeleted(id, ""))
	}

	service := NewHistoryService(es, rs)

	// Entity history holds only the family's stream: the partners and the
	// child need the extra read.
	famHistory, err := service.GetEntityHistory(ctx, "family", family, 10, 0)
	require.NoError(t, err)
	require.Len(t, famHistory.Entries, 3)
	for _, entry := range famHistory.Entries {
		assert.Equal(t, "Ann Lee & Bob Lee", entry.EntityName, entry.Action)
	}
	assert.Equal(t, "Child linked: Cy Lee", famHistory.Entries[1].Changes["children"].NewValue)

	assocHistory, err := service.GetEntityHistory(ctx, "association", assoc, 10, 0)
	require.NoError(t, err)
	require.Len(t, assocHistory.Entries, 2)
	assert.Equal(t, "godparent: Ann Lee and Bob Lee", assocHistory.Entries[0].EntityName)

	noRecordHistory, err := service.GetEntityHistory(ctx, "association", noRecord, 10, 0)
	require.NoError(t, err)
	require.Len(t, noRecordHistory.Entries, 1)
	assert.Equal(t, "witness: Ann Lee and Jane Example", noRecordHistory.Entries[0].EntityName)

	// Global history: the people's streams are in the batch itself.
	global, err := service.GetGlobalHistory(ctx, GetGlobalHistoryInput{Limit: 50})
	require.NoError(t, err)
	for _, entry := range global.Entries {
		assert.NotContains(t, entry.EntityName, ann.String(), "%s %s", entry.EntityType, entry.Action)
		assert.NotContains(t, entry.EntityName, bob.String(), "%s %s", entry.EntityType, entry.Action)
	}
}

// A life event delete's move of a media item off the event reads in the
// item's history as a place change, not as the deleted event's raw id.
func TestFieldChanges_MediaUnplaceReadsAsPlaceChange(t *testing.T) {
	mediaID, eventID := uuid.New(), uuid.New()
	evt := storedEvent(t, mediaID, 2, domain.NewMediaUpdated(mediaID, map[string]any{
		domain.MediaUnplaceFactChange: eventID.String(), "title": "Register",
	}))
	got := fieldChanges(&evt, newStreamState(), true)
	assert.Equal(t, map[string]FieldChange{
		"places": {OldValue: "Under a deleted life event", NewValue: "Its owner's record"},
		"title":  {NewValue: "Register"},
	}, got)
}

// A person merge's carrying of a dropped item's places reads in the kept
// item's history as a place change (#2048).
func TestFieldChanges_MediaAddPlacesReadsAsPlaceChange(t *testing.T) {
	mediaID, eventID := uuid.New(), uuid.New()
	evt := storedEvent(t, mediaID, 2, domain.NewMediaUpdated(mediaID, map[string]any{
		domain.MediaAddPlacesChange: []domain.MediaPlace{{FactType: domain.FactPersonCensus, FactID: &eventID}},
	}))
	got := fieldChanges(&evt, newStreamState(), true)
	assert.Equal(t, map[string]FieldChange{
		"places": {OldValue: "Its own places", NewValue: "Also a merged copy's places"},
	}, got)
	label, ok := placeChangeOf(placeChangeKey(domain.MediaAddPlacesChange, "x"))
	assert.True(t, ok)
	assert.Equal(t, "Also a merged copy's places", label.NewValue)
	_, ok = placeChangeOf("title")
	assert.False(t, ok)
}
