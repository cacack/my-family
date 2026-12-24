package query

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// writeMain appends events to a stream on main and projects them.
func (f *branchTestFixture) writeMain(t *testing.T, streamID uuid.UUID, streamType string, events ...domain.Event) {
	t.Helper()
	projector := repository.NewProjector(f.readStore, f.branchStore)
	version, err := f.eventStore.GetStreamVersion(f.ctx, streamID, domain.MainBranchID)
	require.NoError(t, err)
	require.NoError(t, f.eventStore.Append(f.ctx, streamID, streamType, events, anyVersion, repository.MainScope))
	for i, e := range events {
		require.NoError(t, projector.Project(f.ctx, e, version+int64(i)+1, domain.MainBranchID), e.EventType())
	}
}

// TestGetRestorePoints_CountsOnlyMain (#1613): a rollback is mainline-only, so
// a branch's events on the same stream are no restore points, and a record
// main deleted offers the versions before its delete.
func TestGetRestorePoints_CountsOnlyMain(t *testing.T) {
	f := newBranchTestFixture(t)
	person := uuid.New()
	created := domain.NewPersonCreated(&domain.Person{ID: person, GivenName: "Ada", Surname: "Byron"})
	f.writeMain(t, person, "Person", created, domain.NewPersonUpdated(person, map[string]any{"surname": "King"}))
	branch := f.forkBranch(t, "Edits")
	f.appendBranch(t, branch, person, "Person",
		domain.NewPersonUpdated(person, map[string]any{"surname": "Lovelace"}), domain.NewPersonDeleted(person, ""))
	service := NewRollbackService(f.eventStore, f.readStore)

	points := func() (actions []string, restorable []bool) {
		t.Helper()
		result, err := service.GetRestorePoints(f.ctx, "Person", person, 20, 0)
		require.NoError(t, err)
		assert.Equal(t, len(result.RestorePoints), result.TotalCount)
		for _, p := range result.RestorePoints {
			actions, restorable = append(actions, p.Action), append(restorable, p.IsRestorable)
		}
		return actions, restorable
	}

	actions, restorable := points()
	assert.Equal(t, []string{"updated", "created"}, actions, "the branch's edit and delete are not main's")
	assert.Equal(t, []bool{false, true}, restorable)
	shown := func(entityType string, id uuid.UUID) bool {
		t.Helper()
		is, err := service.ShownDeleted(f.ctx, entityType, id)
		require.NoError(t, err)
		return is
	}
	assert.False(t, shown("Person", person), "only the branch deleted it")

	f.writeMain(t, person, "Person", domain.NewPersonDeleted(person, ""))
	actions, restorable = points()
	assert.Equal(t, []string{"deleted", "updated", "created"}, actions)
	assert.Equal(t, []bool{false, true, true}, restorable)
	assert.True(t, shown("Person", person))
	assert.False(t, shown("Family", person), "a person is no deleted family")
	assert.False(t, shown("Person", uuid.New()))

	f.writeMain(t, person, "Person", domain.NewPersonRestored(created, nil, nil))
	actions, restorable = points()
	assert.Equal(t, []string{"restored", "deleted", "updated", "created"}, actions)
	assert.Equal(t, []bool{false, false, true, true}, restorable, "the delete is no version to roll back to")
}

// TestStateAtVersion_Restored: the state of a restored record is the restored
// one, whole, with nothing left of what the stream held before.
func TestStateAtVersion_Restored(t *testing.T) {
	f := newBranchTestFixture(t)
	person, child, family, citation := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.writeMain(t, person, "Person",
		domain.PersonCreated{BaseEvent: domain.NewBaseEvent(), PersonID: person, GivenName: "Ada", Surname: "Byron", Notes: "old"},
		domain.NewPersonDeleted(person, ""),
		domain.NewPersonRestored(domain.PersonCreated{PersonID: person, GivenName: "Augusta", ResearchStatus: domain.ResearchStatusProbable}, nil, nil))
	f.writeMain(t, child, "Person", domain.NewPersonCreated(&domain.Person{ID: child, GivenName: "Kit"}))
	f.writeMain(t, family, "Family",
		domain.FamilyCreated{BaseEvent: domain.NewBaseEvent(), FamilyID: family, Partner1ID: &person, MarriagePlace: "Ockham"},
		domain.NewFamilyDeleted(family, ""),
		domain.NewFamilyRestored(domain.FamilyCreated{FamilyID: family, Partner1ID: &person}, []domain.RestoredChild{{PersonID: child, RelationshipType: domain.ChildBiological}}))
	f.writeMain(t, citation, "Citation",
		domain.CitationCreated{BaseEvent: domain.NewBaseEvent(), CitationID: citation, SourceID: uuid.New(), FactOwnerID: person, Fields: map[string]string{"roll": "7"}})
	service := NewRollbackService(f.eventStore, f.readStore)

	state, err := service.GetStateAtVersion(f.ctx, "Person", person, 3)
	require.NoError(t, err)
	assert.False(t, state.IsDeleted)
	assert.Equal(t, "Augusta", state.State["given_name"])
	assert.Equal(t, "probable", state.State["research_status"])
	assert.NotContains(t, state.State, "notes")

	state, err = service.GetStateAtVersion(f.ctx, "Family", family, 3)
	require.NoError(t, err)
	assert.False(t, state.IsDeleted)
	assert.Equal(t, []string{child.String()}, state.State["children"])
	assert.NotContains(t, state.State, "marriage_place")

	state, err = service.GetStateAtVersion(f.ctx, "Citation", citation, 1)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"roll": "7"}, state.State["fields"])
}

// TestEntityHistory_Restored (#1613): a restore shows in the record's history
// as "restored", named as its created event is, and what changes after it is
// compared with what it brought back.
func TestEntityHistory_Restored(t *testing.T) {
	f := newBranchTestFixture(t)
	person, nameID, media := uuid.New(), uuid.New(), uuid.New()
	created := domain.NewPersonCreated(&domain.Person{ID: person, GivenName: "Ada", Surname: "Byron"})
	item := domain.MediaCreated{BaseEvent: domain.NewBaseEvent(), MediaID: media, EntityType: "person", EntityID: person, Title: "Portrait", MimeType: "image/png"}
	f.writeMain(t, person, "Person", created, domain.NewPersonUpdated(person, map[string]any{"notes": "gone"}))
	f.writeMain(t, media, "Media", item)
	f.writeMain(t, person, "Person",
		domain.NewPersonDeleted(person, ""),
		domain.NewPersonRestored(created, []domain.RestoredName{{NameID: nameID, GivenName: "Ada", Surname: "Byron", IsPrimary: true}}, nil))
	f.writeMain(t, media, "Media", domain.NewMediaRestored(item))
	f.writeMain(t, person, "Person",
		domain.NewPersonUpdated(person, map[string]any{"notes": "new"}),
		domain.NewNameUpdated(personName(person, nameID, "Ada", "Lovelace")))
	history := NewHistoryService(f.eventStore, f.readStore)

	result, err := history.GetEntityHistory(f.ctx, "person", person, 20, 0)
	require.NoError(t, err)
	assertReadableEntries(t, result.Entries)
	entries := map[string][]ChangeEntry{}
	for _, e := range result.Entries {
		entries[e.Action] = append(entries[e.Action], e)
	}
	require.Len(t, entries["restored"], 1)
	assert.Equal(t, "person", entries["restored"][0].EntityType)
	for _, e := range entries["updated"] {
		for field, change := range e.Changes {
			switch {
			case field == "notes" && change.NewValue == "new":
				assert.Nil(t, change.OldValue, "the restore did not bring the notes back")
			case field == "surname":
				assert.Equal(t, "Byron", change.OldValue, "the name the restore brought back")
			}
		}
	}

	result, err = history.GetEntityHistory(f.ctx, "media", media, 20, 0)
	require.NoError(t, err)
	var actions []string
	for _, e := range result.Entries {
		actions = append(actions, e.Action)
	}
	assert.ElementsMatch(t, []string{"created", "restored"}, actions)
}

// TestEntityNames_FromRestoreEvent: a record with no row is named from its
// restore event as it is from its created event.
func TestEntityNames_FromRestoreEvent(t *testing.T) {
	person, source := uuid.New(), uuid.New()
	names := &entityNames{}
	stored := func(id uuid.UUID, event domain.Event) *repository.StoredEvent {
		evt, err := repository.EncodeEvent(id, "", event, 1, 1)
		require.NoError(t, err)
		return &evt
	}
	assert.Equal(t, "Ada Byron", names.personName(person, stored(person, domain.NewPersonRestored(domain.PersonCreated{PersonID: person, GivenName: "Ada", Surname: "Byron"}, nil, nil))))
	assert.Equal(t, "Census", names.sourceName(source, stored(source, domain.NewSourceRestored(domain.SourceCreated{SourceID: source, Title: "Census"}))))
}

// TestCompareBranch_RestoredOnMainIsNotDeleted (#1613): a record main deleted
// and restored after the branch forked is there, so the branch's edit of it is
// no conflict with the delete, neither compared nor merged. What main did to a
// field besides still is.
func TestCompareBranch_RestoredOnMainIsNotDeleted(t *testing.T) {
	f := newBranchTestFixture(t)
	person := uuid.New()
	created := domain.NewPersonCreated(&domain.Person{ID: person, GivenName: "Ada", Surname: "Byron"})
	f.writeMain(t, person, "Person", created)
	branch := f.forkBranch(t, "Married name")
	f.appendBranch(t, branch, person, "Person", domain.NewPersonUpdated(person, map[string]any{"surname": "Lovelace"}))
	conflicts := func() []MergeConflict {
		t.Helper()
		compared, err := f.service.CompareBranch(f.ctx, branch.ID)
		require.NoError(t, err)
		plan, err := f.service.PlanMerge(f.ctx, branch.ID)
		require.NoError(t, err)
		assert.Len(t, plan.Conflicts, len(compared.Conflicts))
		return compared.Conflicts
	}

	f.writeMain(t, person, "Person", domain.NewPersonDeleted(person, ""))
	deleted := conflicts()
	require.Len(t, deleted, 1)
	assert.Equal(t, ConflictDeleteEdit, deleted[0].Kind)

	f.writeMain(t, person, "Person", domain.NewPersonRestored(created, nil, nil))
	assert.Empty(t, conflicts(), "deleted and restored is no change")

	f.writeMain(t, person, "Person", domain.NewPersonUpdated(person, map[string]any{"surname": "King"}))
	edited := conflicts()
	require.Len(t, edited, 1)
	assert.Equal(t, ConflictEditEdit, edited[0].Kind)
	assert.Equal(t, []string{"surname"}, edited[0].Fields)
}

// TestClassifyConflicts_RestoreReplacesWhatMainAsserted: main's own edits
// before the delete stand at the values the restore brought back.
func TestClassifyConflicts_RestoreReplacesWhatMainAsserted(t *testing.T) {
	person, nameID, family, child := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	name := personName(person, nameID, "Ada", "King")
	restoredName := domain.RestoredName{NameID: nameID, GivenName: "Ada", Surname: "King", NameType: domain.NameTypeBirth, IsPrimary: true, GedcomValue: "Ada /King/"}
	personRestored := func(surname, notes string, names ...domain.RestoredName) domain.Event {
		return domain.NewPersonRestored(domain.PersonCreated{PersonID: person, GivenName: "Ada", Surname: surname, Notes: notes}, names, nil)
	}
	familyRestored := func(children ...domain.RestoredChild) domain.Event {
		return domain.NewFamilyRestored(domain.FamilyCreated{FamilyID: family}, children)
	}
	updated := func(changes map[string]any) domain.Event { return domain.NewPersonUpdated(person, changes) }

	tests := []struct {
		name         string
		stream       uuid.UUID
		branch       domain.Event
		main         []domain.Event
		wantConflict string // the contested field, or empty for none
	}{
		{"the edit came back", person, updated(map[string]any{"surname": "Lovelace"}),
			[]domain.Event{updated(map[string]any{"surname": "King"}), domain.NewPersonDeleted(person, ""), personRestored("King", "")}, "surname"},
		{"the edit came back equal to the branch's", person, updated(map[string]any{"surname": "King"}),
			[]domain.Event{updated(map[string]any{"surname": "Other"}), domain.NewPersonDeleted(person, ""), personRestored("King", "")}, ""},
		{"a value the restored record lacks", person, updated(map[string]any{"notes": "kept"}),
			[]domain.Event{updated(map[string]any{"notes": "kept"}), domain.NewPersonDeleted(person, ""), personRestored("King", "")}, "notes"},
		{"a cleared field stays cleared", person, updated(map[string]any{"notes": nil}),
			[]domain.Event{updated(map[string]any{"notes": nil}), domain.NewPersonDeleted(person, ""), personRestored("King", "")}, ""},
		{"a name that came back", person, domain.NewNameUpdated(name),
			[]domain.Event{domain.NewNameUpdated(name), domain.NewPersonDeleted(person, ""), personRestored("King", "", restoredName)}, ""},
		{"a name that did not come back", person, domain.NewNameUpdated(name),
			[]domain.Event{domain.NewNameUpdated(name), domain.NewPersonDeleted(person, ""), personRestored("King", "")}, nameFieldKey(nameID)},
		{"a child that came back", family, childLinked(family, child),
			[]domain.Event{childLinked(family, child), domain.NewFamilyDeleted(family, ""), familyRestored(domain.RestoredChild{PersonID: child})}, ""},
		{"a child that did not come back", family, childLinked(family, child),
			[]domain.Event{childLinked(family, child), domain.NewFamilyDeleted(family, ""), familyRestored()}, childFieldKey(child)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			streamType := "Person"
			if tt.stream == family {
				streamType = "Family"
			}
			main := newEventLog(t)
			for _, e := range tt.main {
				main.add(tt.stream, streamType, e)
			}
			conflicts := classifyConflicts(newEventLog(t).add(tt.stream, streamType, tt.branch).events, main.events, nil)
			if tt.wantConflict == "" {
				assert.Empty(t, conflicts)
				return
			}
			require.Len(t, conflicts, 1)
			assert.Equal(t, ConflictEditEdit, conflicts[0].Kind)
			assert.Equal(t, []string{tt.wantConflict}, conflicts[0].Fields)
		})
	}
}

// TestConflictState_FamilyRestoredSetsChildren: the values a conflict shows
// after a restore are the links the restored family has.
func TestConflictState_FamilyRestoredSetsChildren(t *testing.T) {
	family, stays, goes := uuid.New(), uuid.New(), uuid.New()
	log := newEventLog(t).
		add(family, "Family", childLinked(family, goes)).
		add(family, "Family", domain.NewFamilyRestored(domain.FamilyCreated{FamilyID: family}, []domain.RestoredChild{{PersonID: stays}}))
	state := newConflictState()
	for i := range log.events {
		state.apply(&log.events[i])
	}
	assert.Equal(t, map[uuid.UUID]string{goes: relationUnlinked, stays: relationLinked}, state.children)
}

// TestRestoredEvents_AreClassifiedAndDecoded (ES-007, ES-008): each restore
// event decodes to its own type, holds its created event's payload, and has a
// "restored" action in the history.
func TestRestoredEvents_AreClassifiedAndDecoded(t *testing.T) {
	restored := []domain.RestoredEvent{
		domain.NewMediaRestored(domain.MediaCreated{}),
		domain.NewPersonRestored(domain.PersonCreated{}, nil, nil),
		domain.NewFamilyRestored(domain.FamilyCreated{}, nil),
		domain.NewSourceRestored(domain.SourceCreated{}),
		domain.NewCitationRestored(domain.CitationCreated{}),
		domain.NewLifeEventRestored(domain.LifeEventCreated{}),
		domain.NewAttributeRestored(domain.AttributeCreated{}),
		domain.NewAssociationRestored(domain.AssociationCreated{}),
		domain.NewNoteRestored(domain.NoteCreated{}),
		domain.NewMediaTagRestored(domain.MediaTagCreated{}),
		domain.NewEvidenceAnalysisRestored(domain.EvidenceAnalysisCreated{}),
		domain.NewEvidenceConflictRestored(domain.EvidenceConflictDetected{}, ""),
		domain.NewResearchLogRestored(domain.ResearchLogCreated{}),
		domain.NewProofSummaryRestored(domain.ProofSummaryCreated{}),
	}
	covered := map[string]bool{}
	for _, evt := range restored {
		eventType := evt.EventType()
		covered[eventType] = true
		assert.True(t, domain.IsRestoredEventType(eventType), eventType)
		assert.Equal(t, evt.Created().EventType(), domain.CreatedEventType(eventType))
		assert.Equal(t, actionRestored, historyEventCatalog[eventType].Action, eventType)
		assert.Equal(t, historyEventCatalog[evt.Created().EventType()].EntityType, historyEventCatalog[eventType].EntityType, eventType)

		data, err := json.Marshal(evt)
		require.NoError(t, err)
		stored := repository.StoredEvent{EventType: eventType, Data: data}
		decoded, err := stored.DecodeEvent()
		require.NoError(t, err)
		assert.Equal(t, reflect.TypeOf(evt), reflect.TypeOf(decoded), eventType)
	}
	for _, eventType := range decodableEventTypes(t) {
		if strings.HasSuffix(eventType, "Restored") && eventType != "DuplicateRestored" {
			assert.True(t, covered[eventType], "%s is not covered", eventType)
		}
	}
	assert.False(t, domain.IsRestoredEventType("DuplicateRestored"))
}
