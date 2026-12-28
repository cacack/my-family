package repository_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func TestStoredEvent_DecodeMetadata(t *testing.T) {
	tests := []struct {
		name     string
		metadata json.RawMessage
		wantUser string
		wantCorr string
		wantErr  bool
	}{
		{name: "none"},
		{name: "user and correlation", metadata: json.RawMessage(`{"user_id":"u1","correlation_id":"c1"}`), wantUser: "u1", wantCorr: "c1"},
		{name: "undecodable", metadata: json.RawMessage(`{not json`), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evt := repository.StoredEvent{EventType: "PersonCreated", Metadata: tt.metadata}
			got, err := evt.DecodeMetadata()
			if (err != nil) != tt.wantErr {
				t.Fatalf("DecodeMetadata() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got.UserID != tt.wantUser || got.CorrelationID != tt.wantCorr {
				t.Errorf("DecodeMetadata() = %+v, want user %q correlation %q", got, tt.wantUser, tt.wantCorr)
			}
		})
	}
}

// testDuplicatePair is a fixed pair for the duplicate dismissal decode cases.
var testDuplicatePair, _ = domain.NewDuplicatePair(
	uuid.MustParse("11111111-1111-1111-1111-111111111111"),
	uuid.MustParse("22222222-2222-2222-2222-222222222222"))

// testBrickWallPerson and testBrickWallSince are fixed values for the brick-wall
// decode cases (#802).
var (
	testBrickWallPerson = uuid.MustParse("33333333-3333-3333-3333-333333333333")
	testBrickWallSince  = time.Date(2020, 3, 1, 12, 0, 0, 0, time.UTC)
)

func TestEventStore_Append(t *testing.T) {
	store := memory.NewEventStore()
	ctx := context.Background()

	streamID := uuid.New()
	person := domain.NewPerson("John", "Doe")
	event := domain.NewPersonCreated(person)

	// Append first event with expectedVersion -1 (new stream)
	err := store.Append(ctx, streamID, "Person", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		t.Fatalf("Append failed: %v", err)
	}

	// Verify event count
	if store.EventCount() != 1 {
		t.Errorf("EventCount = %d, want 1", store.EventCount())
	}
}

func TestEventStore_ReadStream(t *testing.T) {
	store := memory.NewEventStore()
	ctx := context.Background()

	streamID := uuid.New()
	person := domain.NewPerson("John", "Doe")
	event := domain.NewPersonCreated(person)

	// Append event
	err := store.Append(ctx, streamID, "Person", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		t.Fatalf("Append failed: %v", err)
	}

	// Read stream
	events, err := store.ReadStream(ctx, streamID)
	if err != nil {
		t.Fatalf("ReadStream failed: %v", err)
	}

	if len(events) != 1 {
		t.Fatalf("Expected 1 event, got %d", len(events))
	}

	if events[0].EventType != "PersonCreated" {
		t.Errorf("EventType = %s, want PersonCreated", events[0].EventType)
	}
	if events[0].Version != 1 {
		t.Errorf("Version = %d, want 1", events[0].Version)
	}
}

func TestEventStore_ConcurrencyConflict(t *testing.T) {
	store := memory.NewEventStore()
	ctx := context.Background()

	streamID := uuid.New()
	person := domain.NewPerson("John", "Doe")
	event := domain.NewPersonCreated(person)

	// Append first event
	err := store.Append(ctx, streamID, "Person", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		t.Fatalf("Append failed: %v", err)
	}

	// Try to append with wrong expected version (should fail)
	event2 := domain.NewPersonUpdated(person.ID, map[string]any{"given_name": "Jane"})
	err = store.Append(ctx, streamID, "Person", []domain.Event{event2}, 0, repository.MainScope)
	if err != repository.ErrConcurrencyConflict {
		t.Errorf("Expected ErrConcurrencyConflict, got %v", err)
	}

	// Append with correct expected version (should succeed)
	err = store.Append(ctx, streamID, "Person", []domain.Event{event2}, 1, repository.MainScope)
	if err != nil {
		t.Fatalf("Append with correct version failed: %v", err)
	}
}

func TestEventStore_GetStreamVersion(t *testing.T) {
	store := memory.NewEventStore()
	ctx := context.Background()

	streamID := uuid.New()

	// Non-existent stream should return 0
	version, err := store.GetStreamVersion(ctx, streamID, domain.MainBranchID)
	if err != nil {
		t.Fatalf("GetStreamVersion failed: %v", err)
	}
	if version != 0 {
		t.Errorf("Version = %d, want 0 for new stream", version)
	}

	// Append events
	person := domain.NewPerson("John", "Doe")
	err = store.Append(ctx, streamID, "Person", []domain.Event{domain.NewPersonCreated(person)}, -1, repository.MainScope)
	if err != nil {
		t.Fatalf("Append failed: %v", err)
	}

	version, err = store.GetStreamVersion(ctx, streamID, domain.MainBranchID)
	if err != nil {
		t.Fatalf("GetStreamVersion failed: %v", err)
	}
	if version != 1 {
		t.Errorf("Version = %d, want 1", version)
	}
}

func TestEventStore_ReadAll(t *testing.T) {
	store := memory.NewEventStore()
	ctx := context.Background()

	// Create multiple streams with events
	for i := 0; i < 3; i++ {
		streamID := uuid.New()
		person := domain.NewPerson("John", "Doe")
		event := domain.NewPersonCreated(person)
		err := store.Append(ctx, streamID, "Person", []domain.Event{event}, -1, repository.MainScope)
		if err != nil {
			t.Fatalf("Append failed: %v", err)
		}
	}

	// Read all from position 0
	events, err := store.ReadAll(ctx, 0, 10)
	if err != nil {
		t.Fatalf("ReadAll failed: %v", err)
	}
	if len(events) != 3 {
		t.Errorf("Expected 3 events, got %d", len(events))
	}

	// Read with limit
	events, err = store.ReadAll(ctx, 0, 2)
	if err != nil {
		t.Fatalf("ReadAll with limit failed: %v", err)
	}
	if len(events) != 2 {
		t.Errorf("Expected 2 events with limit, got %d", len(events))
	}

	// Read from position
	events, err = store.ReadAll(ctx, 1, 10)
	if err != nil {
		t.Fatalf("ReadAll from position failed: %v", err)
	}
	if len(events) != 2 {
		t.Errorf("Expected 2 events from position 1, got %d", len(events))
	}
}

func TestStoredEvent_DecodeEvent(t *testing.T) {
	store := memory.NewEventStore()
	ctx := context.Background()

	streamID := uuid.New()
	person := domain.NewPerson("John", "Doe")
	person.Gender = domain.GenderMale
	event := domain.NewPersonCreated(person)

	err := store.Append(ctx, streamID, "Person", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		t.Fatalf("Append failed: %v", err)
	}

	events, err := store.ReadStream(ctx, streamID)
	if err != nil {
		t.Fatalf("ReadStream failed: %v", err)
	}

	decoded, err := events[0].DecodeEvent()
	if err != nil {
		t.Fatalf("DecodeEvent failed: %v", err)
	}

	pc, ok := decoded.(domain.PersonCreated)
	if !ok {
		t.Fatalf("Expected PersonCreated, got %T", decoded)
	}

	if pc.GivenName != "John" {
		t.Errorf("GivenName = %s, want John", pc.GivenName)
	}
	if pc.Gender != domain.GenderMale {
		t.Errorf("Gender = %s, want male", pc.Gender)
	}
}

func TestStoredEvent_DecodeEvent_AllTypes(t *testing.T) {
	store := memory.NewEventStore()
	ctx := context.Background()

	snapshotDeleteID := uuid.New()

	tests := []struct {
		name      string
		event     domain.Event
		eventType string
		validate  func(t *testing.T, decoded domain.Event)
	}{
		{
			name:      "PersonCreated",
			event:     domain.NewPersonCreated(domain.NewPerson("John", "Doe")),
			eventType: "PersonCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.PersonCreated)
				if !ok {
					t.Fatalf("Expected PersonCreated, got %T", decoded)
				}
				if e.GivenName != "John" {
					t.Errorf("GivenName = %s, want John", e.GivenName)
				}
			},
		},
		{
			name:      "PersonUpdated",
			event:     domain.NewPersonUpdated(uuid.New(), map[string]any{"given_name": "Jane"}),
			eventType: "PersonUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.PersonUpdated)
				if !ok {
					t.Fatalf("Expected PersonUpdated, got %T", decoded)
				}
				if e.Changes["given_name"] != "Jane" {
					t.Errorf("Changes[given_name] = %v, want Jane", e.Changes["given_name"])
				}
			},
		},
		{
			name:      "PersonDeleted",
			event:     domain.NewPersonDeleted(uuid.New(), "test reason"),
			eventType: "PersonDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.PersonDeleted)
				if !ok {
					t.Fatalf("Expected PersonDeleted, got %T", decoded)
				}
				if e.Reason != "test reason" {
					t.Errorf("Reason = %s, want test reason", e.Reason)
				}
			},
		},
		{
			name:      "FamilyCreated",
			event:     domain.NewFamilyCreated(domain.NewFamily()),
			eventType: "FamilyCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				_, ok := decoded.(domain.FamilyCreated)
				if !ok {
					t.Fatalf("Expected FamilyCreated, got %T", decoded)
				}
			},
		},
		{
			name:      "FamilyUpdated",
			event:     domain.NewFamilyUpdated(uuid.New(), map[string]any{"marriage_place": "Springfield"}),
			eventType: "FamilyUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.FamilyUpdated)
				if !ok {
					t.Fatalf("Expected FamilyUpdated, got %T", decoded)
				}
				if e.Changes["marriage_place"] != "Springfield" {
					t.Errorf("Changes[marriage_place] = %v, want Springfield", e.Changes["marriage_place"])
				}
			},
		},
		{
			name:      "ChildLinkedToFamily",
			event:     domain.NewChildLinkedToFamily(domain.NewFamilyChild(uuid.New(), uuid.New(), domain.ChildBiological)),
			eventType: "ChildLinkedToFamily",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.ChildLinkedToFamily)
				if !ok {
					t.Fatalf("Expected ChildLinkedToFamily, got %T", decoded)
				}
				if e.RelationshipType != domain.ChildBiological {
					t.Errorf("RelationshipType = %v, want biological", e.RelationshipType)
				}
			},
		},
		{
			name:      "ChildUnlinkedFromFamily",
			event:     domain.NewChildUnlinkedFromFamily(uuid.New(), uuid.New()),
			eventType: "ChildUnlinkedFromFamily",
			validate: func(t *testing.T, decoded domain.Event) {
				_, ok := decoded.(domain.ChildUnlinkedFromFamily)
				if !ok {
					t.Fatalf("Expected ChildUnlinkedFromFamily, got %T", decoded)
				}
			},
		},
		{
			name:      "FamilyDeleted",
			event:     domain.NewFamilyDeleted(uuid.New(), "test reason"),
			eventType: "FamilyDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.FamilyDeleted)
				if !ok {
					t.Fatalf("Expected FamilyDeleted, got %T", decoded)
				}
				if e.Reason != "test reason" {
					t.Errorf("Reason = %s, want test reason", e.Reason)
				}
			},
		},
		{
			name:      "GedcomImported",
			event:     domain.NewGedcomImported("test.ged", 100, 10, 5, nil, nil),
			eventType: "GedcomImported",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.GedcomImported)
				if !ok {
					t.Fatalf("Expected GedcomImported, got %T", decoded)
				}
				if e.Filename != "test.ged" {
					t.Errorf("Filename = %s, want test.ged", e.Filename)
				}
			},
		},
		{
			name:      "SourceCreated",
			event:     domain.NewSourceCreated(domain.NewSource("Test Source", domain.SourceBook)),
			eventType: "SourceCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.SourceCreated)
				if !ok {
					t.Fatalf("Expected SourceCreated, got %T", decoded)
				}
				if e.Title != "Test Source" {
					t.Errorf("Title = %s, want Test Source", e.Title)
				}
				if e.SourceType != domain.SourceBook {
					t.Errorf("SourceType = %v, want book", e.SourceType)
				}
			},
		},
		{
			name:      "SourceUpdated",
			event:     domain.NewSourceUpdated(uuid.New(), map[string]any{"title": "Updated Title", "author": "New Author"}),
			eventType: "SourceUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.SourceUpdated)
				if !ok {
					t.Fatalf("Expected SourceUpdated, got %T", decoded)
				}
				if e.Changes["title"] != "Updated Title" {
					t.Errorf("Changes[title] = %v, want Updated Title", e.Changes["title"])
				}
				if e.Changes["author"] != "New Author" {
					t.Errorf("Changes[author] = %v, want New Author", e.Changes["author"])
				}
			},
		},
		{
			name:      "SourceDeleted",
			event:     domain.NewSourceDeleted(uuid.New(), "no longer needed"),
			eventType: "SourceDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.SourceDeleted)
				if !ok {
					t.Fatalf("Expected SourceDeleted, got %T", decoded)
				}
				if e.Reason != "no longer needed" {
					t.Errorf("Reason = %s, want no longer needed", e.Reason)
				}
			},
		},
		{
			name:      "CitationCreated",
			event:     domain.NewCitationCreated(domain.NewCitation(uuid.New(), domain.FactPersonBirth, uuid.New())),
			eventType: "CitationCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.CitationCreated)
				if !ok {
					t.Fatalf("Expected CitationCreated, got %T", decoded)
				}
				if e.FactType != domain.FactPersonBirth {
					t.Errorf("FactType = %v, want person_birth", e.FactType)
				}
			},
		},
		{
			name:      "CitationUpdated",
			event:     domain.NewCitationUpdated(uuid.New(), map[string]any{"page": "123", "evidence_type": "direct"}),
			eventType: "CitationUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.CitationUpdated)
				if !ok {
					t.Fatalf("Expected CitationUpdated, got %T", decoded)
				}
				if e.Changes["page"] != "123" {
					t.Errorf("Changes[page] = %v, want 123", e.Changes["page"])
				}
				if e.Changes["evidence_type"] != "direct" {
					t.Errorf("Changes[evidence_type] = %v, want direct", e.Changes["evidence_type"])
				}
			},
		},
		{
			name:      "CitationDeleted",
			event:     domain.NewCitationDeleted(uuid.New(), "duplicate"),
			eventType: "CitationDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.CitationDeleted)
				if !ok {
					t.Fatalf("Expected CitationDeleted, got %T", decoded)
				}
				if e.Reason != "duplicate" {
					t.Errorf("Reason = %s, want duplicate", e.Reason)
				}
			},
		},
		{
			name: "MediaCreated",
			event: func() domain.Event {
				m := domain.NewMedia("Test Photo", "person", uuid.New())
				m.MimeType = "image/jpeg"
				return domain.NewMediaCreated(m)
			}(),
			eventType: "MediaCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.MediaCreated)
				if !ok {
					t.Fatalf("Expected MediaCreated, got %T", decoded)
				}
				if e.Title != "Test Photo" {
					t.Errorf("Title = %s, want Test Photo", e.Title)
				}
			},
		},
		{
			name:      "MediaUpdated",
			event:     domain.NewMediaUpdated(uuid.New(), map[string]any{"title": "New Title"}),
			eventType: "MediaUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.MediaUpdated)
				if !ok {
					t.Fatalf("Expected MediaUpdated, got %T", decoded)
				}
				if e.Changes["title"] != "New Title" {
					t.Errorf("Changes[title] = %v, want New Title", e.Changes["title"])
				}
			},
		},
		{
			name:      "MediaContentAttached",
			event:     domain.NewMediaContentAttached(uuid.New(), "image/png", "scan.png", []byte{1, 2}, nil),
			eventType: "MediaContentAttached",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.MediaContentAttached)
				if !ok {
					t.Fatalf("Expected MediaContentAttached, got %T", decoded)
				}
				if e.Filename != "scan.png" || e.FileSize != 2 || len(e.FileData) != 2 {
					t.Errorf("decoded = %+v, want scan.png with its 2 bytes", e)
				}
			},
		},
		{
			name:      "MediaThumbnailRegenerated",
			event:     domain.NewMediaThumbnailRegenerated(uuid.New(), []byte{1, 2}),
			eventType: "MediaThumbnailRegenerated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.MediaThumbnailRegenerated)
				if !ok {
					t.Fatalf("Expected MediaThumbnailRegenerated, got %T", decoded)
				}
				if len(e.ThumbnailData) != 2 {
					t.Errorf("decoded = %+v, want its 2 bytes", e)
				}
			},
		},
		{
			name:      "MediaDeleted",
			event:     domain.NewMediaDeleted(uuid.New(), "user request"),
			eventType: "MediaDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.MediaDeleted)
				if !ok {
					t.Fatalf("Expected MediaDeleted, got %T", decoded)
				}
				if e.Reason != "user request" {
					t.Errorf("Reason = %s, want user request", e.Reason)
				}
			},
		},
		{
			name:      "MediaRestored",
			event:     domain.NewMediaRestored(domain.MediaCreated{MediaID: uuid.New(), Title: "Portrait", FileData: []byte{1}}),
			eventType: "MediaRestored",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.MediaRestored)
				if !ok {
					t.Fatalf("Expected MediaRestored, got %T", decoded)
				}
				if e.Title != "Portrait" || e.FileData != nil {
					t.Errorf("decoded = %+v, want Portrait with no bytes", e)
				}
			},
		},
		{
			name:      "NameAdded",
			event:     domain.NewNameAdded(domain.NewPersonName(uuid.New(), "John", "Doe")),
			eventType: "NameAdded",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.NameAdded)
				if !ok {
					t.Fatalf("Expected NameAdded, got %T", decoded)
				}
				if e.GivenName != "John" {
					t.Errorf("GivenName = %s, want John", e.GivenName)
				}
			},
		},
		{
			name:      "NameUpdated",
			event:     domain.NewNameUpdated(domain.NewPersonName(uuid.New(), "Jane", "Smith")),
			eventType: "NameUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.NameUpdated)
				if !ok {
					t.Fatalf("Expected NameUpdated, got %T", decoded)
				}
				if e.GivenName != "Jane" {
					t.Errorf("GivenName = %s, want Jane", e.GivenName)
				}
			},
		},
		{
			name:      "NameRemoved",
			event:     domain.NewNameRemoved(uuid.New(), uuid.New()),
			eventType: "NameRemoved",
			validate: func(t *testing.T, decoded domain.Event) {
				_, ok := decoded.(domain.NameRemoved)
				if !ok {
					t.Fatalf("Expected NameRemoved, got %T", decoded)
				}
			},
		},
		{
			name: "SnapshotCreated",
			event: func() domain.Event {
				s, _ := domain.NewSnapshot("Test Snapshot", "Test description", 42)
				return domain.NewSnapshotCreated(s)
			}(),
			eventType: "SnapshotCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.SnapshotCreated)
				if !ok {
					t.Fatalf("Expected SnapshotCreated, got %T", decoded)
				}
				if e.Name != "Test Snapshot" {
					t.Errorf("Name = %s, want Test Snapshot", e.Name)
				}
				if e.Position != 42 {
					t.Errorf("Position = %d, want 42", e.Position)
				}
			},
		},
		{
			name: "SnapshotDeleted",
			event: func() domain.Event {
				return domain.NewSnapshotDeleted(snapshotDeleteID, domain.MainBranchID)
			}(),
			eventType: "SnapshotDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.SnapshotDeleted)
				if !ok {
					t.Fatalf("Expected SnapshotDeleted, got %T", decoded)
				}
				if e.SnapshotID != snapshotDeleteID {
					t.Errorf("SnapshotID = %s, want %s", e.SnapshotID, snapshotDeleteID)
				}
			},
		},
		{
			name: "BranchCreated",
			event: func() domain.Event {
				b, _ := domain.NewBranch("Hypothesis A", "Exploring an unproven line", 42)
				return domain.NewBranchCreated(b)
			}(),
			eventType: "BranchCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.BranchCreated)
				if !ok {
					t.Fatalf("Expected BranchCreated, got %T", decoded)
				}
				if e.Name != "Hypothesis A" {
					t.Errorf("Name = %s, want Hypothesis A", e.Name)
				}
				if e.BasePosition != 42 {
					t.Errorf("BasePosition = %d, want 42", e.BasePosition)
				}
			},
		},
		{
			name: "BranchUpdated",
			event: domain.NewBranchUpdated(&domain.Branch{
				ID:              uuid.New(),
				Description:     "desc",
				Hypothesis:      "Was Mary the daughter of John?",
				Subjects:        []domain.BranchSubject{{Type: domain.BranchSubjectPerson, ID: uuid.Nil}},
				Outcome:         domain.BranchOutcomeProved,
				ProofSummaryIDs: []uuid.UUID{uuid.Nil},
			}, []string{"outcome"}),
			eventType: "BranchUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.BranchUpdated)
				if !ok {
					t.Fatalf("Expected BranchUpdated, got %T", decoded)
				}
				if e.Hypothesis != "Was Mary the daughter of John?" || e.Outcome != domain.BranchOutcomeProved ||
					e.Description != "desc" || len(e.Subjects) != 1 || len(e.ProofSummaryIDs) != 1 ||
					len(e.ChangedFields) != 1 || e.ChangedFields[0] != "outcome" {
					t.Errorf("decoded = %+v", e)
				}
			},
		},
		{
			name:      "BranchDeleted with close record",
			event:     domain.NewBranchClosed(uuid.New(), domain.BranchOutcomeDisproved, "Other parents named"),
			eventType: "BranchDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.BranchDeleted)
				if !ok {
					t.Fatalf("Expected BranchDeleted, got %T", decoded)
				}
				if e.Outcome != domain.BranchOutcomeDisproved || e.Reason != "Other parents named" {
					t.Errorf("decoded = %+v", e)
				}
			},
		},
		{
			name:      "BranchDeleted",
			event:     domain.NewBranchDeleted(uuid.New()),
			eventType: "BranchDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				_, ok := decoded.(domain.BranchDeleted)
				if !ok {
					t.Fatalf("Expected BranchDeleted, got %T", decoded)
				}
			},
		},
		{
			name:      "BranchMerged",
			event:     domain.NewBranchMerged(uuid.New(), 42, 99, "", nil),
			eventType: "BranchMerged",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.BranchMerged)
				if !ok {
					t.Fatalf("Expected BranchMerged, got %T", decoded)
				}
				if e.MergedAtPosition != 99 {
					t.Errorf("MergedAtPosition = %d, want 99", e.MergedAtPosition)
				}
			},
		},
		{
			name: "BranchMergeResumed",
			event: domain.NewBranchMergeResumed(uuid.New(), 99,
				map[uuid.UUID]int64{uuid.Nil: 3}, map[uuid.UUID]string{uuid.Nil: "branch"}),
			eventType: "BranchMergeResumed",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.BranchMergeResumed)
				if !ok {
					t.Fatalf("Expected BranchMergeResumed, got %T", decoded)
				}
				if e.MergedAtPosition != 99 || e.ReplayStreamVersions[uuid.Nil] != 3 || e.Resolutions[uuid.Nil] != "branch" {
					t.Errorf("decoded = %+v, want position 99, plan {nil: 3}, resolutions {nil: branch}", e)
				}
			},
		},
		{
			name: "BranchMergeReverted",
			event: domain.NewBranchMergeReverted(uuid.New(), uuid.New(), "wrong parish",
				map[uuid.UUID]string{uuid.Nil: "keep"}, map[uuid.UUID]string{uuid.Nil: "checked"}, []uuid.UUID{uuid.Max}, 4),
			eventType: "BranchMergeReverted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.BranchMergeReverted)
				if !ok {
					t.Fatalf("Expected BranchMergeReverted, got %T", decoded)
				}
				if e.ClaimID == uuid.Nil || e.Reason != "wrong parish" || e.Resolutions[uuid.Nil] != "keep" || e.Rationales[uuid.Nil] != "checked" ||
					len(e.AlreadyUndoneStreamIDs) != 1 || e.AlreadyUndoneStreamIDs[0] != uuid.Max || e.RevertedRecordCount != 4 {
					t.Errorf("decoded = %+v", e)
				}
			},
		},
		{
			name:      "RepositoryCreated",
			event:     domain.NewRepositoryCreated(domain.NewRepository("National Archives")),
			eventType: "RepositoryCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.RepositoryCreated)
				if !ok {
					t.Fatalf("Expected RepositoryCreated, got %T", decoded)
				}
				if e.Name != "National Archives" {
					t.Errorf("Name = %s, want National Archives", e.Name)
				}
			},
		},
		{
			name:      "RepositoryUpdated",
			event:     domain.NewRepositoryUpdated(uuid.New(), map[string]any{"name": "Updated Archives"}),
			eventType: "RepositoryUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.RepositoryUpdated)
				if !ok {
					t.Fatalf("Expected RepositoryUpdated, got %T", decoded)
				}
				if e.Changes["name"] != "Updated Archives" {
					t.Errorf("Changes[name] = %v, want Updated Archives", e.Changes["name"])
				}
			},
		},
		{
			name:      "RepositoryDeleted",
			event:     domain.NewRepositoryDeleted(uuid.New(), "closed permanently"),
			eventType: "RepositoryDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.RepositoryDeleted)
				if !ok {
					t.Fatalf("Expected RepositoryDeleted, got %T", decoded)
				}
				if e.Reason != "closed permanently" {
					t.Errorf("Reason = %s, want closed permanently", e.Reason)
				}
			},
		},
		{
			name:      "LifeEventUpdated",
			event:     domain.NewLifeEventUpdated(uuid.New(), map[string]any{"place": "Springfield"}),
			eventType: "LifeEventUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.LifeEventUpdated)
				if !ok {
					t.Fatalf("Expected LifeEventUpdated, got %T", decoded)
				}
				if e.Changes["place"] != "Springfield" {
					t.Errorf("Changes[place] = %v, want Springfield", e.Changes["place"])
				}
			},
		},
		{
			name:      "AttributeUpdated",
			event:     domain.NewAttributeUpdated(uuid.New(), map[string]any{"value": "blue eyes"}),
			eventType: "AttributeUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.AttributeUpdated)
				if !ok {
					t.Fatalf("Expected AttributeUpdated, got %T", decoded)
				}
				if e.Changes["value"] != "blue eyes" {
					t.Errorf("Changes[value] = %v, want blue eyes", e.Changes["value"])
				}
			},
		},
		{
			name: "LifeEventCreated",
			event: domain.NewLifeEventCreatedFromModel(&domain.LifeEvent{
				ID:       uuid.New(),
				FactType: domain.FactPersonBirth,
				Place:    "Springfield",
			}),
			eventType: "LifeEventCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.LifeEventCreated)
				if !ok {
					t.Fatalf("Expected LifeEventCreated, got %T", decoded)
				}
				if e.Place != "Springfield" {
					t.Errorf("Place = %s, want Springfield", e.Place)
				}
			},
		},
		{
			name:      "LifeEventDeleted",
			event:     domain.NewLifeEventDeleted(uuid.New(), "duplicate"),
			eventType: "LifeEventDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.LifeEventDeleted)
				if !ok {
					t.Fatalf("Expected LifeEventDeleted, got %T", decoded)
				}
				if e.Reason != "duplicate" {
					t.Errorf("Reason = %s, want duplicate", e.Reason)
				}
			},
		},
		{
			name: "AttributeCreated",
			event: domain.NewAttributeCreatedFromModel(&domain.Attribute{
				ID:       uuid.New(),
				PersonID: uuid.New(),
				FactType: domain.FactPersonOccupation,
				Value:    "Blacksmith",
			}),
			eventType: "AttributeCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.AttributeCreated)
				if !ok {
					t.Fatalf("Expected AttributeCreated, got %T", decoded)
				}
				if e.Value != "Blacksmith" {
					t.Errorf("Value = %s, want Blacksmith", e.Value)
				}
			},
		},
		{
			name:      "AttributeDeleted",
			event:     domain.NewAttributeDeleted(uuid.New(), "incorrect"),
			eventType: "AttributeDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.AttributeDeleted)
				if !ok {
					t.Fatalf("Expected AttributeDeleted, got %T", decoded)
				}
				if e.Reason != "incorrect" {
					t.Errorf("Reason = %s, want incorrect", e.Reason)
				}
			},
		},
		{
			name: "EvidenceAnalysisCreated",
			event: domain.NewEvidenceAnalysisCreated(&domain.EvidenceAnalysis{
				ID:         uuid.New(),
				FactType:   domain.FactPersonBirth,
				SubjectID:  uuid.New(),
				Conclusion: "Birth confirmed",
			}),
			eventType: "EvidenceAnalysisCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.EvidenceAnalysisCreated)
				if !ok {
					t.Fatalf("Expected EvidenceAnalysisCreated, got %T", decoded)
				}
				if e.Conclusion != "Birth confirmed" {
					t.Errorf("Conclusion = %s, want Birth confirmed", e.Conclusion)
				}
			},
		},
		{
			name:      "EvidenceAnalysisUpdated",
			event:     domain.NewEvidenceAnalysisUpdated(uuid.New(), map[string]any{"conclusion": "Updated conclusion"}),
			eventType: "EvidenceAnalysisUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.EvidenceAnalysisUpdated)
				if !ok {
					t.Fatalf("Expected EvidenceAnalysisUpdated, got %T", decoded)
				}
				if e.Changes["conclusion"] != "Updated conclusion" {
					t.Errorf("Changes[conclusion] = %v, want Updated conclusion", e.Changes["conclusion"])
				}
			},
		},
		{
			name:      "EvidenceAnalysisDeleted",
			event:     domain.NewEvidenceAnalysisDeleted(uuid.New(), "superseded"),
			eventType: "EvidenceAnalysisDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.EvidenceAnalysisDeleted)
				if !ok {
					t.Fatalf("Expected EvidenceAnalysisDeleted, got %T", decoded)
				}
				if e.Reason != "superseded" {
					t.Errorf("Reason = %s, want superseded", e.Reason)
				}
			},
		},
		{
			name: "EvidenceConflictDetected",
			event: domain.NewEvidenceConflictDetected(&domain.EvidenceConflict{
				ID:          uuid.New(),
				FactType:    domain.FactPersonBirth,
				SubjectID:   uuid.New(),
				AnalysisIDs: []uuid.UUID{uuid.New(), uuid.New()},
				Description: "Conflicting birth dates",
				Status:      domain.ConflictStatusOpen,
			}),
			eventType: "EvidenceConflictDetected",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.EvidenceConflictDetected)
				if !ok {
					t.Fatalf("Expected EvidenceConflictDetected, got %T", decoded)
				}
				if e.Description != "Conflicting birth dates" {
					t.Errorf("Description = %s, want Conflicting birth dates", e.Description)
				}
			},
		},
		{
			name:      "EvidenceConflictResolved",
			event:     domain.NewEvidenceConflictResolved(uuid.New(), "Certificate is authoritative", domain.ConflictStatusResolved),
			eventType: "EvidenceConflictResolved",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.EvidenceConflictResolved)
				if !ok {
					t.Fatalf("Expected EvidenceConflictResolved, got %T", decoded)
				}
				if e.Resolution != "Certificate is authoritative" {
					t.Errorf("Resolution = %s, want Certificate is authoritative", e.Resolution)
				}
			},
		},
		{
			name:      "EvidenceConflictDeleted",
			event:     domain.NewEvidenceConflictDeleted(uuid.Max, "Merge reverted"),
			eventType: "EvidenceConflictDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.EvidenceConflictDeleted)
				if !ok || e.ConflictID != uuid.Max || e.Reason != "Merge reverted" {
					t.Errorf("decoded = %#v", decoded)
				}
			},
		},
		{
			name: "ResearchLogCreated",
			event: domain.NewResearchLogCreated(&domain.ResearchLog{
				ID:                uuid.New(),
				SubjectID:         uuid.New(),
				SubjectType:       "person",
				Repository:        "National Archives",
				SearchDescription: "Census search",
				Outcome:           domain.ResearchOutcomeFound,
				SearchDate:        time.Now().UTC(),
			}),
			eventType: "ResearchLogCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.ResearchLogCreated)
				if !ok {
					t.Fatalf("Expected ResearchLogCreated, got %T", decoded)
				}
				if e.Repository != "National Archives" {
					t.Errorf("Repository = %s, want National Archives", e.Repository)
				}
			},
		},
		{
			name:      "ResearchLogUpdated",
			event:     domain.NewResearchLogUpdated(uuid.New(), map[string]any{"notes": "Updated notes"}),
			eventType: "ResearchLogUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.ResearchLogUpdated)
				if !ok {
					t.Fatalf("Expected ResearchLogUpdated, got %T", decoded)
				}
				if e.Changes["notes"] != "Updated notes" {
					t.Errorf("Changes[notes] = %v, want Updated notes", e.Changes["notes"])
				}
			},
		},
		{
			name:      "ResearchLogDeleted",
			event:     domain.NewResearchLogDeleted(uuid.New(), "duplicate"),
			eventType: "ResearchLogDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.ResearchLogDeleted)
				if !ok {
					t.Fatalf("Expected ResearchLogDeleted, got %T", decoded)
				}
				if e.Reason != "duplicate" {
					t.Errorf("Reason = %s, want duplicate", e.Reason)
				}
			},
		},
		{
			name: "ProofSummaryCreated",
			event: domain.NewProofSummaryCreated(&domain.ProofSummary{
				ID:         uuid.New(),
				FactType:   domain.FactPersonBirth,
				SubjectID:  uuid.New(),
				Conclusion: "Birth year is 1850",
				Argument:   "Multiple sources agree",
			}),
			eventType: "ProofSummaryCreated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.ProofSummaryCreated)
				if !ok {
					t.Fatalf("Expected ProofSummaryCreated, got %T", decoded)
				}
				if e.Argument != "Multiple sources agree" {
					t.Errorf("Argument = %s, want Multiple sources agree", e.Argument)
				}
			},
		},
		{
			name:      "ProofSummaryUpdated",
			event:     domain.NewProofSummaryUpdated(uuid.New(), map[string]any{"argument": "Revised argument"}),
			eventType: "ProofSummaryUpdated",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.ProofSummaryUpdated)
				if !ok {
					t.Fatalf("Expected ProofSummaryUpdated, got %T", decoded)
				}
				if e.Changes["argument"] != "Revised argument" {
					t.Errorf("Changes[argument] = %v, want Revised argument", e.Changes["argument"])
				}
			},
		},
		{
			name:      "ProofSummaryDeleted",
			event:     domain.NewProofSummaryDeleted(uuid.New(), "obsolete"),
			eventType: "ProofSummaryDeleted",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.ProofSummaryDeleted)
				if !ok {
					t.Fatalf("Expected ProofSummaryDeleted, got %T", decoded)
				}
				if e.Reason != "obsolete" {
					t.Errorf("Reason = %s, want obsolete", e.Reason)
				}
			},
		},
		{
			name:      "DuplicateDismissed",
			event:     domain.NewDuplicateDismissed(testDuplicatePair, "father and son"),
			eventType: "DuplicateDismissed",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.DuplicateDismissed)
				if !ok {
					t.Fatalf("Expected DuplicateDismissed, got %T", decoded)
				}
				if e.PairID != testDuplicatePair.ID() || e.Person1ID != testDuplicatePair.Person1ID ||
					e.Person2ID != testDuplicatePair.Person2ID || e.Reason != "father and son" {
					t.Errorf("decoded %+v", e)
				}
			},
		},
		{
			name:      "DuplicateRestored",
			event:     domain.NewDuplicateRestored(testDuplicatePair),
			eventType: "DuplicateRestored",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.DuplicateRestored)
				if !ok {
					t.Fatalf("Expected DuplicateRestored, got %T", decoded)
				}
				if e.PairID != testDuplicatePair.ID() || e.Person1ID != testDuplicatePair.Person1ID {
					t.Errorf("decoded %+v", e)
				}
			},
		},
		{
			name:      "BrickWallSet",
			event:     domain.NewBrickWallSet(testBrickWallPerson, "no baptism found"),
			eventType: "BrickWallSet",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.BrickWallSet)
				if !ok {
					t.Fatalf("Expected BrickWallSet, got %T", decoded)
				}
				if e.PersonID != testBrickWallPerson || e.Note != "no baptism found" || e.Since.IsZero() {
					t.Errorf("decoded %+v", e)
				}
			},
		},
		{
			name:      "BrickWallResolved",
			event:     domain.NewBrickWallResolved(testBrickWallPerson, "no baptism found", testBrickWallSince),
			eventType: "BrickWallResolved",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.BrickWallResolved)
				if !ok {
					t.Fatalf("Expected BrickWallResolved, got %T", decoded)
				}
				if e.PersonID != testBrickWallPerson || e.Note != "no baptism found" ||
					!e.Since.Equal(testBrickWallSince) || e.ResolvedAt.IsZero() {
					t.Errorf("decoded %+v", e)
				}
			},
		},
		{
			name: "BrickWallBackfilled",
			event: domain.BrickWallBackfilled{BaseEvent: domain.NewBaseEvent(), PersonID: testBrickWallPerson,
				Note: "census gap", Since: testBrickWallSince, ResolvedAt: &testBrickWallSince},
			eventType: "BrickWallBackfilled",
			validate: func(t *testing.T, decoded domain.Event) {
				e, ok := decoded.(domain.BrickWallBackfilled)
				if !ok {
					t.Fatalf("Expected BrickWallBackfilled, got %T", decoded)
				}
				if e.PersonID != testBrickWallPerson || e.Note != "census gap" ||
					!e.Since.Equal(testBrickWallSince) || e.ResolvedAt == nil || !e.ResolvedAt.Equal(testBrickWallSince) {
					t.Errorf("decoded %+v", e)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			streamID := uuid.New()
			err := store.Append(ctx, streamID, "Test", []domain.Event{tt.event}, -1, repository.MainScope)
			if err != nil {
				t.Fatalf("Append failed: %v", err)
			}

			events, err := store.ReadStream(ctx, streamID)
			if err != nil {
				t.Fatalf("ReadStream failed: %v", err)
			}

			if len(events) != 1 {
				t.Fatalf("Expected 1 event, got %d", len(events))
			}

			if events[0].EventType != tt.eventType {
				t.Errorf("EventType = %s, want %s", events[0].EventType, tt.eventType)
			}

			decoded, err := events[0].DecodeEvent()
			if err != nil {
				t.Fatalf("DecodeEvent failed: %v", err)
			}

			tt.validate(t, decoded)
		})
	}
}

func TestStoredEvent_DecodeEvent_UnknownType(t *testing.T) {
	// Create a StoredEvent with unknown event type
	stored := repository.StoredEvent{
		ID:         uuid.New(),
		StreamID:   uuid.New(),
		StreamType: "Test",
		EventType:  "UnknownEventType",
		Data:       []byte(`{}`),
		Version:    1,
		Position:   1,
	}

	_, err := stored.DecodeEvent()
	if err == nil {
		t.Fatal("Expected error for unknown event type, got nil")
	}
	if err.Error() != "unknown event type: UnknownEventType" {
		t.Errorf("Error message = %s, want 'unknown event type: UnknownEventType'", err.Error())
	}
}

func TestStoredEvent_DecodeEvent_InvalidJSON(t *testing.T) {
	stored := repository.StoredEvent{
		ID:         uuid.New(),
		StreamID:   uuid.New(),
		StreamType: "Person",
		EventType:  "PersonCreated",
		Data:       []byte(`{invalid json`),
		Version:    1,
		Position:   1,
	}

	_, err := stored.DecodeEvent()
	if err == nil {
		t.Fatal("Expected error for invalid JSON, got nil")
	}
}

func TestStoredEvent_DecodeEvent_InvalidJSON_AllTypes(t *testing.T) {
	invalidJSON := []byte(`{invalid json`)

	eventTypes := []string{
		"PersonCreated", "PersonUpdated", "PersonDeleted",
		"FamilyCreated", "FamilyUpdated", "FamilyDeleted",
		"ChildLinkedToFamily", "ChildUnlinkedFromFamily",
		"GedcomImported",
		"SourceCreated", "SourceUpdated", "SourceDeleted",
		"CitationCreated", "CitationUpdated", "CitationDeleted",
		"MediaCreated", "MediaUpdated", "MediaContentAttached", "MediaThumbnailRegenerated", "MediaDeleted", "MediaRestored",
		"PersonRestored", "FamilyRestored", "SourceRestored", "CitationRestored", "MediaTagRestored", "NoteRestored", "AssociationRestored",
		"LifeEventRestored", "AttributeRestored", "EvidenceAnalysisRestored", "EvidenceConflictRestored", "ResearchLogRestored", "ProofSummaryRestored",
		"NameAdded", "NameUpdated", "NameRemoved",
		"SnapshotCreated", "SnapshotDeleted", "PersonMerged",
		"BranchCreated", "BranchUpdated", "BranchDeleted", "BranchMerged", "BranchMergeResumed", "BranchMergeReverted",
		"NoteCreated", "NoteUpdated", "NoteDeleted",
		"SubmitterCreated", "SubmitterUpdated", "SubmitterDeleted",
		"AssociationCreated", "AssociationUpdated", "AssociationDeleted",
		"LDSOrdinanceCreated", "LDSOrdinanceUpdated", "LDSOrdinanceDeleted",
		"RepositoryCreated", "RepositoryUpdated", "RepositoryDeleted",
		"LifeEventCreated", "LifeEventUpdated", "LifeEventDeleted",
		"AttributeCreated", "AttributeUpdated", "AttributeDeleted",
		"EvidenceAnalysisCreated", "EvidenceAnalysisUpdated", "EvidenceAnalysisDeleted",
		"EvidenceConflictDetected", "EvidenceConflictResolved", "EvidenceConflictDeleted",
		"ResearchLogCreated", "ResearchLogUpdated", "ResearchLogDeleted",
		"ProofSummaryCreated", "ProofSummaryUpdated", "ProofSummaryDeleted",
		"DuplicateDismissed", "DuplicateRestored", "ImportedValuesBackfilled",
		"BrickWallSet", "BrickWallResolved", "BrickWallBackfilled",
		"HistoricalEventCreated", "HistoricalEventUpdated", "HistoricalEventDeleted",
		"BundledHistoricalEventHidden", "BundledHistoricalEventShown",
	}

	for _, eventType := range eventTypes {
		t.Run(eventType, func(t *testing.T) {
			stored := repository.StoredEvent{
				ID:         uuid.New(),
				StreamID:   uuid.New(),
				StreamType: "Test",
				EventType:  eventType,
				Data:       invalidJSON,
				Version:    1,
				Position:   1,
			}

			_, err := stored.DecodeEvent()
			if err == nil {
				t.Fatalf("Expected error for invalid JSON in %s, got nil", eventType)
			}
		})
	}
}

func TestEncodeEvent(t *testing.T) {
	streamID := uuid.New()
	person := domain.NewPerson("John", "Doe")
	person.Gender = domain.GenderMale
	event := domain.NewPersonCreated(person)

	stored, err := repository.EncodeEvent(streamID, "Person", event, 1, 1)
	if err != nil {
		t.Fatalf("EncodeEvent failed: %v", err)
	}

	if stored.StreamID != streamID {
		t.Errorf("StreamID = %v, want %v", stored.StreamID, streamID)
	}
	if stored.StreamType != "Person" {
		t.Errorf("StreamType = %s, want Person", stored.StreamType)
	}
	if stored.EventType != "PersonCreated" {
		t.Errorf("EventType = %s, want PersonCreated", stored.EventType)
	}
	if stored.Version != 1 {
		t.Errorf("Version = %d, want 1", stored.Version)
	}
	if stored.Position != 1 {
		t.Errorf("Position = %d, want 1", stored.Position)
	}
	if stored.Timestamp != event.OccurredAt() {
		t.Errorf("Timestamp = %v, want %v", stored.Timestamp, event.OccurredAt())
	}

	// Verify data can be decoded
	decoded, err := stored.DecodeEvent()
	if err != nil {
		t.Fatalf("DecodeEvent failed: %v", err)
	}
	pc, ok := decoded.(domain.PersonCreated)
	if !ok {
		t.Fatalf("Expected PersonCreated, got %T", decoded)
	}
	if pc.GivenName != "John" {
		t.Errorf("GivenName = %s, want John", pc.GivenName)
	}
}

func TestErrorTypes(t *testing.T) {
	// Test that error types are properly defined
	if repository.ErrStreamNotFound == nil {
		t.Error("ErrStreamNotFound should not be nil")
	}
	if repository.ErrConcurrencyConflict == nil {
		t.Error("ErrConcurrencyConflict should not be nil")
	}
	if repository.ErrEventNotFound == nil {
		t.Error("ErrEventNotFound should not be nil")
	}

	// Test error messages
	if repository.ErrStreamNotFound.Error() != "stream not found" {
		t.Errorf("ErrStreamNotFound message = %s, want 'stream not found'", repository.ErrStreamNotFound.Error())
	}
	if repository.ErrConcurrencyConflict.Error() != "concurrency conflict: expected version mismatch" {
		t.Errorf("ErrConcurrencyConflict message = %s", repository.ErrConcurrencyConflict.Error())
	}
	if repository.ErrEventNotFound.Error() != "event not found" {
		t.Errorf("ErrEventNotFound message = %s, want 'event not found'", repository.ErrEventNotFound.Error())
	}
}

// TestEventStore_BranchVersioning drives the ADR-005 per-branch versioning
// scenario against the in-memory backend; sqlite and postgres carry identical
// copies of the scenario body against their engines (DB-001).
func TestEventStore_BranchVersioning(t *testing.T) {
	runBranchVersioningScenario(t, memory.NewEventStore())
}

// runBranchVersioningScenario exercises per-(stream, branch) optimistic versioning
// and ReadBranch (ADR-005). Each backend package carries an identical copy of this
// body (there is no shared test harness in this repo, see branch_scenario_test.go);
// keeping the assertions byte-identical is the DB-001 parity guarantee. Fixtures
// use neutral placeholder names only (public repo -- no real PII).
func runBranchVersioningScenario(t *testing.T, store repository.EventStore) {
	t.Helper()
	ctx := context.Background()

	person := domain.NewPerson("Alex", "Placeholder")
	streamID := person.ID
	branchA := repository.AppendScope{BranchID: domain.BranchID(uuid.New())}
	branchB := repository.AppendScope{BranchID: domain.BranchID(uuid.New())}

	// --- Main reaches version 3. ---
	mainEvents := []domain.Event{
		domain.NewPersonCreated(person),
		domain.NewPersonUpdated(streamID, map[string]any{"birth_place": "Placeville"}),
		domain.NewPersonUpdated(streamID, map[string]any{"notes": "seeded on main"}),
	}
	for i, ev := range mainEvents {
		expected := int64(i) // -1 for the create, then the version it follows
		if i == 0 {
			expected = -1
		}
		if err := store.Append(ctx, streamID, "Person", []domain.Event{ev}, expected, repository.MainScope); err != nil {
			t.Fatalf("main append %d: %v", i, err)
		}
	}
	if v, err := store.GetStreamVersion(ctx, streamID, domain.MainBranchID); err != nil || v != 3 {
		t.Fatalf("main version after seeding = %d (err %v), want 3", v, err)
	}

	// The branches fork from main's tip.
	all, err := store.ReadAll(ctx, 0, 100)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("ReadAll after seeding returned %d events, want 3", len(all))
	}

	// --- Seeding: a branch's first write continues main's version line at 4. ---
	branchEdit := domain.NewPersonUpdated(streamID, map[string]any{"surname": "Revised-A"})
	if err := store.Append(ctx, streamID, "Person", []domain.Event{branchEdit}, 3, branchA); err != nil {
		t.Fatalf("branch A append (seeded from main v3): %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchA.BranchID); err != nil || v != 4 {
		t.Fatalf("branch A version = %d (err %v), want 4", v, err)
	}
	// The branch write did not advance main.
	if v, err := store.GetStreamVersion(ctx, streamID, domain.MainBranchID); err != nil || v != 3 {
		t.Fatalf("main version after branch A write = %d (err %v), want 3 (unchanged)", v, err)
	}

	// --- No cross-branch contention: a second branch writes the SAME stream from
	// the same base without either side seeing ErrConcurrencyConflict. ---
	if err := store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"surname": "Revised-B"})}, 3, branchB); err != nil {
		t.Fatalf("branch B append to the same stream: %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchB.BranchID); err != nil || v != 4 {
		t.Fatalf("branch B version = %d (err %v), want 4", v, err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchA.BranchID); err != nil || v != 4 {
		t.Fatalf("branch A version after branch B write = %d (err %v), want 4 (unchanged)", v, err)
	}

	// --- Main advances afterwards without contending with either branch. ---
	if err := store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "main moved on"})}, 3, repository.MainScope); err != nil {
		t.Fatalf("main append after branch writes: %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, domain.MainBranchID); err != nil || v != 4 {
		t.Fatalf("main version after its own 4th write = %d (err %v), want 4", v, err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchA.BranchID); err != nil || v != 4 {
		t.Fatalf("branch A version after main advanced = %d (err %v), want 4 (unchanged)", v, err)
	}

	// --- An untouched stream seeds from main's CURRENT version (#844): a branch
	// forked when main was at 3 that first writes after main reached 4 must accept
	// the version its live-overlay read shows (4), and refuse the as-of-fork 3. ---
	branchC := repository.AppendScope{BranchID: domain.BranchID(uuid.New())}
	err = store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "as-of-fork"})}, 3, branchC)
	if !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("branch C append at the as-of-fork version: want ErrConcurrencyConflict, got %v", err)
	}
	if err := store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "live overlay"})}, 4, branchC); err != nil {
		t.Fatalf("branch C append at main's current version: %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchC.BranchID); err != nil || v != 5 {
		t.Fatalf("branch C version = %d (err %v), want 5 (continuing main's current line)", v, err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, domain.MainBranchID); err != nil || v != 4 {
		t.Fatalf("main version after branch C write = %d (err %v), want 4 (unchanged)", v, err)
	}

	// --- A stream the branch reads through its own cross-stream shadow row
	// (#844): the caller reports that row's version as OverlayVersion, and the
	// branch's first write seeds from it instead of main's current version. ---
	branchD := repository.AppendScope{BranchID: domain.BranchID(uuid.New()), OverlayVersion: 9}
	err = store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "ahead of main"})}, 9, branchD)
	if !errors.Is(err, repository.ErrInvalidOverlayVersion) {
		t.Fatalf("branch D append with an overlay version ahead of main: want ErrInvalidOverlayVersion, got %v", err)
	}
	branchD.OverlayVersion = 3
	err = store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "main current"})}, 4, branchD)
	if !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("branch D append at main's version past its shadow: want ErrConcurrencyConflict, got %v", err)
	}
	if err := store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "shadow"})}, 3, branchD); err != nil {
		t.Fatalf("branch D append at its shadow row's version: %v", err)
	}
	// Once the branch has appended, its own line governs; OverlayVersion is ignored.
	branchD.OverlayVersion = 2
	if err := store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "own line"})}, 4, branchD); err != nil {
		t.Fatalf("branch D second append on its own line: %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, streamID, branchD.BranchID); err != nil || v != 5 {
		t.Fatalf("branch D version = %d (err %v), want 5 (continuing its shadow's line)", v, err)
	}

	// --- Optimistic concurrency still bites WITHIN a branch. ---
	err = store.Append(ctx, streamID, "Person",
		[]domain.Event{domain.NewPersonUpdated(streamID, map[string]any{"notes": "stale"})}, 3, branchA)
	if !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Fatalf("stale branch A append: want ErrConcurrencyConflict, got %v", err)
	}

	// --- expectedVersion -1 means "no prior events for this stream ON THIS BRANCH":
	// an aggregate created on a branch starts its own line at 1. ---
	branchOnly := domain.NewPerson("Sam", "Hypothesis")
	if err := store.Append(ctx, branchOnly.ID, "Person",
		[]domain.Event{domain.NewPersonCreated(branchOnly)}, -1, branchA); err != nil {
		t.Fatalf("branch A create of a new aggregate: %v", err)
	}
	if v, err := store.GetStreamVersion(ctx, branchOnly.ID, branchA.BranchID); err != nil || v != 1 {
		t.Fatalf("branch A version of branch-only aggregate = %d (err %v), want 1", v, err)
	}
	if v, err := store.GetStreamVersion(ctx, branchOnly.ID, domain.MainBranchID); err != nil || v != 0 {
		t.Fatalf("main version of branch-only aggregate = %d (err %v), want 0", v, err)
	}

	// --- ReadBranch returns a branch's OWN events, in position order. ---
	aEvents, err := store.ReadBranch(ctx, branchA.BranchID, 0, 100)
	if err != nil {
		t.Fatalf("ReadBranch(A): %v", err)
	}
	if len(aEvents) != 2 {
		t.Fatalf("ReadBranch(A) returned %d events, want 2 (its own deltas only)", len(aEvents))
	}
	for i, ev := range aEvents {
		if ev.BranchID != branchA.BranchID {
			t.Fatalf("ReadBranch(A) event %d has branch %v, want %v", i, ev.BranchID, branchA.BranchID)
		}
		if i > 0 && ev.Position <= aEvents[i-1].Position {
			t.Fatalf("ReadBranch(A) not ordered by position: %d after %d", ev.Position, aEvents[i-1].Position)
		}
	}
	// fromPosition is exclusive (same convention as ReadAll).
	rest, err := store.ReadBranch(ctx, branchA.BranchID, aEvents[0].Position, 100)
	if err != nil {
		t.Fatalf("ReadBranch(A, from tip of first): %v", err)
	}
	if len(rest) != 1 || rest[0].Position != aEvents[1].Position {
		t.Fatalf("ReadBranch(A) exclusive fromPosition: got %d events, want the 1 after position %d", len(rest), aEvents[0].Position)
	}
	// limit caps the result.
	limited, err := store.ReadBranch(ctx, branchA.BranchID, 0, 1)
	if err != nil {
		t.Fatalf("ReadBranch(A, limit 1): %v", err)
	}
	if len(limited) != 1 {
		t.Fatalf("ReadBranch(A, limit 1) returned %d events, want 1", len(limited))
	}
	// Main's own events are exactly the four main appends -- no branch deltas.
	mainOwn, err := store.ReadBranch(ctx, domain.MainBranchID, 0, 100)
	if err != nil {
		t.Fatalf("ReadBranch(main): %v", err)
	}
	if len(mainOwn) != 4 {
		t.Fatalf("ReadBranch(main) returned %d events, want 4", len(mainOwn))
	}
	for _, ev := range mainOwn {
		if !ev.BranchID.IsMain() {
			t.Fatalf("ReadBranch(main) returned a %v event", ev.BranchID)
		}
	}
}

// DecodeEvent reads a BranchMerged claim written before #832 (no merge record)
// and one written since, and ignores the envelope metadata either way (#832).
func TestDecodeEvent_BranchMergedAcrossVersions(t *testing.T) {
	stream := uuid.New()
	legacy := repository.StoredEvent{
		EventType: "BranchMerged",
		Data: []byte(`{"id":"` + uuid.NewString() + `","timestamp":"2025-01-01T00:00:00Z","branch_id":"` + uuid.NewString() +
			`","base_position":1,"merged_at_position":2,"replay_stream_versions":{"` + stream.String() + `":0}}`),
	}
	decoded, err := legacy.DecodeEvent()
	if err != nil {
		t.Fatalf("decoding a pre-#832 claim: %v", err)
	}
	claim, ok := decoded.(domain.BranchMerged)
	if !ok || claim.HasRecord() || claim.ReplayStreamVersions[stream] != 0 {
		t.Errorf("pre-#832 claim decoded as %+v", decoded)
	}

	count := 1
	current := domain.NewBranchMerged(uuid.New(), 1, 2, "note", map[uuid.UUID]int64{stream: 0})
	current.ReplayedEventCount = &count
	current.Resolutions = []domain.MergeDecision{{StreamID: stream, Kind: "edit_edit", Resolution: "branch"}}
	data, metadata, _, err := domain.EncodeForStore(domain.Stamp(current, domain.EventMetadata{UserID: "u"}, time.Time{}))
	if err != nil {
		t.Fatal(err)
	}
	stored := repository.StoredEvent{EventType: "BranchMerged", Data: data, Metadata: metadata}
	decoded, err = stored.DecodeEvent()
	if err != nil {
		t.Fatal(err)
	}
	if claim := decoded.(domain.BranchMerged); !claim.HasRecord() || len(claim.Resolutions) != 1 {
		t.Errorf("current claim decoded as %+v", claim)
	}
}
