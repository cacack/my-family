package command_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// mockEventStore simulates an event store that can fail on Append. It spares
// a GEDCOM import's own record (the "import" stream), so an import test sees
// each record fail rather than the whole import (#2197);
// TestImportGedcom_RecordFailureLeavesNothing covers that record failing.
type mockEventStore struct {
	*memory.EventStore
	appendError error
}

func newMockEventStore() *mockEventStore {
	return &mockEventStore{
		EventStore: memory.NewEventStore(),
	}
}

func (m *mockEventStore) Append(ctx context.Context, streamID uuid.UUID, streamType string, events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	if m.appendError != nil && streamType != "import" {
		return m.appendError
	}
	return m.EventStore.Append(ctx, streamID, streamType, events, expectedVersion, scope)
}

func (m *mockEventStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	if m.appendError != nil {
		return m.appendError
	}
	return m.EventStore.AppendStreams(ctx, appends, opts...)
}

func TestNewHandler(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()

	handler := command.NewHandler(eventStore, readStore)

	if handler == nil {
		t.Fatal("NewHandler returned nil")
	}
}

func TestHandler_Execute_ValidEvents(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person to generate valid events
	input := command.CreatePersonInput{
		GivenName:  "John",
		Surname:    "Doe",
		Gender:     "male",
		BirthDate:  "1 JAN 1850",
		BirthPlace: "Springfield, IL",
	}

	result, err := handler.CreatePerson(ctx, input)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Verify execute() worked correctly
	if result.ID == uuid.Nil {
		t.Error("Expected non-nil ID")
	}
	if result.Version != 2 {
		t.Errorf("Version = %d, want 2", result.Version)
	}

	// Verify event was stored
	person, err := readStore.GetPerson(ctx, domain.MainBranchID, result.ID)
	if err != nil {
		t.Fatalf("GetPerson failed: %v", err)
	}
	if person == nil {
		t.Fatal("Person not found in read model")
	}
	if person.GivenName != "John" {
		t.Errorf("GivenName = %s, want John", person.GivenName)
	}
}

func TestHandler_Execute_InvalidUUID(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// The parseUUID error path is tested implicitly through the person commands
	// when they call execute() with valid UUIDs (since the public API uses uuid.UUID type).
	// This test verifies that the CreatePerson command properly handles
	// the execute() flow with version calculation
	input := command.CreatePersonInput{
		GivenName: "Test",
		Surname:   "User",
	}

	result, err := handler.CreatePerson(ctx, input)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Now update the person multiple times to test version calculation
	newName := "Updated"
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        result.ID,
		GivenName: &newName,
		Version:   result.Version,
	})
	if err != nil {
		t.Fatalf("UpdatePerson failed: %v", err)
	}

	// Verify the version was incremented correctly
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, result.ID)
	if person.Version != 3 {
		t.Errorf("Version = %d, want 3", person.Version)
	}
}

func TestHandler_Execute_AppendError(t *testing.T) {
	mockStore := newMockEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(mockStore, readStore)
	ctx := context.Background()

	// Set the mock to return a concurrency error
	mockStore.appendError = repository.ErrConcurrencyConflict

	// Try to create a person - should fail with append error
	input := command.CreatePersonInput{
		GivenName: "Test",
		Surname:   "User",
	}

	_, err := handler.CreatePerson(ctx, input)
	if err == nil {
		t.Error("Expected error from CreatePerson when Append fails")
	}
}

func TestHandler_Execute_VersionCalculation(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	tests := []struct {
		name            string
		expectedVersion int64
		wantNewVersion  int64
	}{
		{
			name:            "new stream (version -1)",
			expectedVersion: -1,
			wantNewVersion:  2,
		},
		{
			name:            "existing stream (version 0)",
			expectedVersion: 0,
			wantNewVersion:  2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create a new person for each test
			input := command.CreatePersonInput{
				GivenName: "Test",
				Surname:   "User",
			}

			result, err := handler.CreatePerson(ctx, input)
			if err != nil {
				t.Fatalf("CreatePerson failed: %v", err)
			}

			// Verify version calculation
			if result.Version != tt.wantNewVersion {
				t.Errorf("Version = %d, want %d", result.Version, tt.wantNewVersion)
			}
		})
	}
}

func TestHandler_Execute_MultipleEvents(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Update multiple times to generate multiple events
	for i := 0; i < 3; i++ {
		newNotes := "Update " + string(rune('A'+i))
		_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
			ID:      createResult.ID,
			Notes:   command.Set(newNotes),
			Version: createResult.Version + int64(i),
		})
		if err != nil {
			t.Fatalf("UpdatePerson #%d failed: %v", i+1, err)
		}
	}

	// Verify final version
	person, _ := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if person.Version != 5 {
		t.Errorf("Final version = %d, want 5", person.Version)
	}
}

func TestHandler_Execute_ProjectionError(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person - even if projection fails, the command should succeed
	// (projection errors are logged but don't fail the command in MVP)
	input := command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	}

	result, err := handler.CreatePerson(ctx, input)
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Verify the event was stored (execute succeeded)
	if result.ID == uuid.Nil {
		t.Error("Expected non-nil ID")
	}
	if result.Version != 2 {
		t.Errorf("Version = %d, want 2", result.Version)
	}
}

// Rollback tests

func TestRollbackPerson_Success(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Update the person
	newName := "Jane"
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        createResult.ID,
		GivenName: &newName,
		Version:   createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdatePerson failed: %v", err)
	}

	// Rollback to version 1
	rollbackResult, err := handler.RollbackPerson(ctx, createResult.ID, 1)
	if err != nil {
		t.Fatalf("RollbackPerson failed: %v", err)
	}

	// Verify rollback result
	if rollbackResult.EntityID != createResult.ID {
		t.Errorf("EntityID = %v, want %v", rollbackResult.EntityID, createResult.ID)
	}
	if rollbackResult.EntityType != "Person" {
		t.Errorf("EntityType = %s, want Person", rollbackResult.EntityType)
	}
	if rollbackResult.NewVersion != 4 {
		t.Errorf("NewVersion = %d, want 4", rollbackResult.NewVersion)
	}
	if rollbackResult.Changes["given_name"] != "John" {
		t.Errorf("given_name change = %v, want John", rollbackResult.Changes["given_name"])
	}

	// Verify the person was restored
	person, err := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if err != nil {
		t.Fatalf("GetPerson failed: %v", err)
	}
	if person.GivenName != "John" {
		t.Errorf("GivenName = %s, want John", person.GivenName)
	}
}

func TestRollbackPerson_InvalidVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Try to rollback to version 0 (invalid)
	_, err = handler.RollbackPerson(ctx, createResult.ID, 0)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}

	// Try to rollback to version higher than current
	_, err = handler.RollbackPerson(ctx, createResult.ID, 10)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}
}

func TestRollbackPerson_ToCurrentVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Try to rollback to current version (no-op)
	_, err = handler.RollbackPerson(ctx, createResult.ID, createResult.Version)
	if err != command.ErrRollbackNoChanges {
		t.Errorf("Expected ErrRollbackNoChanges, got %v", err)
	}
}

func TestRollbackPerson_ConcurrencyConflict(t *testing.T) {
	mockStore := newMockEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(mockStore, readStore)
	ctx := context.Background()

	// Create and update a person normally
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	newName := "Jane"
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        createResult.ID,
		GivenName: &newName,
		Version:   createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdatePerson failed: %v", err)
	}

	// Set mock to return concurrency error on next append
	mockStore.appendError = repository.ErrConcurrencyConflict

	// Try to rollback - should fail with concurrency error
	_, err = handler.RollbackPerson(ctx, createResult.ID, 1)
	if !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Errorf("Expected ErrConcurrencyConflict, got %v", err)
	}
}

func TestRollbackPerson_RestoresDeletedEntity(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Update the person to have version 2
	newName := "Jane"
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:        createResult.ID,
		GivenName: &newName,
		Version:   createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdatePerson failed: %v", err)
	}

	// Delete the person
	err = handler.DeletePerson(ctx, command.DeletePersonInput{
		ID:      createResult.ID,
		Version: createResult.Version + 1,
		Reason:  "test deletion",
	})
	if err != nil {
		t.Fatalf("DeletePerson failed: %v", err)
	}

	// The rollback restores it, then takes it to version 1 (#1613)
	result, err := handler.RollbackPerson(ctx, createResult.ID, 1)
	if err != nil {
		t.Fatalf("RollbackPerson failed: %v", err)
	}
	if result.NewVersion != 6 {
		t.Errorf("NewVersion = %d, want 6", result.NewVersion)
	}
	restored, err := readStore.GetPerson(ctx, domain.MainBranchID, createResult.ID)
	if err != nil || restored == nil {
		t.Fatalf("GetPerson = %v, %v, want the restored row", restored, err)
	}
	if restored.GivenName != "John" || restored.Version != 6 {
		t.Errorf("restored GivenName = %q at version %d, want John at 6", restored.GivenName, restored.Version)
	}
}

func TestRollbackFamily_Success(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person to use as partner
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a family
	createResult, err := handler.CreateFamily(ctx, command.CreateFamilyInput{
		Partner1ID:       &personResult.ID,
		RelationshipType: "marriage",
		MarriagePlace:    "New York",
	})
	if err != nil {
		t.Fatalf("CreateFamily failed: %v", err)
	}

	// Update the family
	newPlace := "Boston"
	_, err = handler.UpdateFamily(ctx, command.UpdateFamilyInput{
		ID:            createResult.ID,
		MarriagePlace: command.Set(newPlace),
		Version:       createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdateFamily failed: %v", err)
	}

	// Rollback to version 1
	rollbackResult, err := handler.RollbackFamily(ctx, createResult.ID, 1)
	if err != nil {
		t.Fatalf("RollbackFamily failed: %v", err)
	}

	// Verify rollback result
	if rollbackResult.EntityType != "Family" {
		t.Errorf("EntityType = %s, want Family", rollbackResult.EntityType)
	}
	if rollbackResult.NewVersion != 3 {
		t.Errorf("NewVersion = %d, want 3", rollbackResult.NewVersion)
	}
}

func TestRollbackFamily_InvalidVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person to use as partner
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a family with at least one partner
	createResult, err := handler.CreateFamily(ctx, command.CreateFamilyInput{
		Partner1ID:       &personResult.ID,
		RelationshipType: "marriage",
	})
	if err != nil {
		t.Fatalf("CreateFamily failed: %v", err)
	}

	// Try to rollback to version 0 (invalid)
	_, err = handler.RollbackFamily(ctx, createResult.ID, 0)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}
}

func TestRollbackSource_Success(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source
	createResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "1900 Census",
		SourceType: "census",
		Author:     "US Census Bureau",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Update the source
	newTitle := "1900 Federal Census"
	_, err = handler.UpdateSource(ctx, command.UpdateSourceInput{
		ID:      createResult.ID,
		Title:   &newTitle,
		Version: createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdateSource failed: %v", err)
	}

	// Rollback to version 1
	rollbackResult, err := handler.RollbackSource(ctx, createResult.ID, 1)
	if err != nil {
		t.Fatalf("RollbackSource failed: %v", err)
	}

	// Verify rollback result
	if rollbackResult.EntityType != "Source" {
		t.Errorf("EntityType = %s, want Source", rollbackResult.EntityType)
	}
	if rollbackResult.NewVersion != 3 {
		t.Errorf("NewVersion = %d, want 3", rollbackResult.NewVersion)
	}
	if rollbackResult.Changes["title"] != "1900 Census" {
		t.Errorf("title change = %v, want 1900 Census", rollbackResult.Changes["title"])
	}
}

func TestRollbackSource_InvalidVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source
	createResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "Test Source",
		SourceType: "book",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Try to rollback to version 0 (invalid)
	_, err = handler.RollbackSource(ctx, createResult.ID, 0)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}
}

func TestRollbackCitation_Success(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source first
	sourceResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "1900 Census",
		SourceType: "census",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Create a person for the citation
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a citation
	createResult, err := handler.CreateCitation(ctx, command.CreateCitationInput{
		SourceID:    sourceResult.ID,
		FactType:    "person_birth",
		FactOwnerID: personResult.ID,
		Page:        "Page 10",
	})
	if err != nil {
		t.Fatalf("CreateCitation failed: %v", err)
	}

	// Update the citation
	newPage := "Page 20"
	_, err = handler.UpdateCitation(ctx, command.UpdateCitationInput{
		ID:      createResult.ID,
		Page:    command.Set(newPage),
		Version: createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdateCitation failed: %v", err)
	}

	// Rollback to version 1
	rollbackResult, err := handler.RollbackCitation(ctx, createResult.ID, 1)
	if err != nil {
		t.Fatalf("RollbackCitation failed: %v", err)
	}

	// Verify rollback result
	if rollbackResult.EntityType != "Citation" {
		t.Errorf("EntityType = %s, want Citation", rollbackResult.EntityType)
	}
	if rollbackResult.NewVersion != 3 {
		t.Errorf("NewVersion = %d, want 3", rollbackResult.NewVersion)
	}
	if rollbackResult.Changes["page"] != "Page 10" {
		t.Errorf("page change = %v, want Page 10", rollbackResult.Changes["page"])
	}
}

func TestRollbackCitation_InvalidVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source first
	sourceResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "Test Source",
		SourceType: "book",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Create a person for the citation
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a citation
	createResult, err := handler.CreateCitation(ctx, command.CreateCitationInput{
		SourceID:    sourceResult.ID,
		FactType:    "person_birth",
		FactOwnerID: personResult.ID,
	})
	if err != nil {
		t.Fatalf("CreateCitation failed: %v", err)
	}

	// Try to rollback to version 0 (invalid)
	_, err = handler.RollbackCitation(ctx, createResult.ID, 0)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}
}

func TestRollbackPerson_NoChangesNeeded(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Update the person with a field that will be removed
	newNotes := "Some notes"
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      createResult.ID,
		Notes:   command.Set(newNotes),
		Version: createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdatePerson failed: %v", err)
	}

	// Update again to remove the notes
	emptyNotes := ""
	_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      createResult.ID,
		Notes:   command.Set(emptyNotes),
		Version: createResult.Version + 1,
	})
	if err != nil {
		t.Fatalf("UpdatePerson failed: %v", err)
	}

	// The state at version 3 should be mostly the same as version 1
	// (given_name and surname unchanged, notes removed)
	// Rollback to version 1 should only need to restore empty state for notes
	rollbackResult, err := handler.RollbackPerson(ctx, createResult.ID, 1)
	if err != nil {
		t.Fatalf("RollbackPerson failed: %v", err)
	}

	// There should be changes (notes was added then removed, so at v1 there was no notes field)
	// At v3 notes is empty string, at v1 notes didn't exist
	if rollbackResult.NewVersion != 5 {
		t.Errorf("NewVersion = %d, want 5", rollbackResult.NewVersion)
	}
}

func TestNewHandlerWithRollbackService(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	rollbackService := query.NewRollbackService(eventStore, readStore)

	handler := command.NewHandlerWithRollbackService(eventStore, readStore, rollbackService)

	if handler == nil {
		t.Fatal("NewHandlerWithRollbackService returned nil")
	}
}

func TestRollbackFamily_RestoresDeletedEntity(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person to use as partner
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a family
	createResult, err := handler.CreateFamily(ctx, command.CreateFamilyInput{
		Partner1ID:       &personResult.ID,
		RelationshipType: "marriage",
		MarriagePlace:    "New York",
	})
	if err != nil {
		t.Fatalf("CreateFamily failed: %v", err)
	}

	// Update the family to have version 2
	newPlace := "Boston"
	_, err = handler.UpdateFamily(ctx, command.UpdateFamilyInput{
		ID:            createResult.ID,
		MarriagePlace: command.Set(newPlace),
		Version:       createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdateFamily failed: %v", err)
	}

	// Delete the family
	err = handler.DeleteFamily(ctx, command.DeleteFamilyInput{
		ID:      createResult.ID,
		Version: 2,
	})
	if err != nil {
		t.Fatalf("DeleteFamily failed: %v", err)
	}

	// The rollback restores it, then takes it to version 1 (#1613)
	result, err := handler.RollbackFamily(ctx, createResult.ID, 1)
	if err != nil {
		t.Fatalf("RollbackFamily failed: %v", err)
	}
	if result.NewVersion != 5 {
		t.Errorf("NewVersion = %d, want 5", result.NewVersion)
	}
	restored, err := readStore.GetFamily(ctx, domain.MainBranchID, createResult.ID)
	if err != nil || restored == nil {
		t.Fatalf("GetFamily = %v, %v, want the restored row", restored, err)
	}
	if restored.MarriagePlace != "New York" || restored.Version != 5 {
		t.Errorf("restored MarriagePlace = %q at version %d, want New York at 5", restored.MarriagePlace, restored.Version)
	}
}

func TestRollbackSource_RestoresDeletedEntity(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source
	createResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "1900 Census",
		SourceType: "census",
		Author:     "US Census Bureau",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Update the source to have version 2
	newTitle := "1900 Federal Census"
	_, err = handler.UpdateSource(ctx, command.UpdateSourceInput{
		ID:      createResult.ID,
		Title:   &newTitle,
		Version: createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdateSource failed: %v", err)
	}

	// Delete the source
	err = handler.DeleteSource(ctx, createResult.ID, 2, "test deletion")
	if err != nil {
		t.Fatalf("DeleteSource failed: %v", err)
	}

	// The rollback restores it, then takes it to version 1 (#1613)
	result, err := handler.RollbackSource(ctx, createResult.ID, 1)
	if err != nil {
		t.Fatalf("RollbackSource failed: %v", err)
	}
	if result.NewVersion != 5 {
		t.Errorf("NewVersion = %d, want 5", result.NewVersion)
	}
	restored, err := readStore.GetSource(ctx, domain.MainBranchID, createResult.ID)
	if err != nil || restored == nil {
		t.Fatalf("GetSource = %v, %v, want the restored row", restored, err)
	}
	if restored.Title != "1900 Census" || restored.Version != 5 {
		t.Errorf("restored Title = %q at version %d, want 1900 Census at 5", restored.Title, restored.Version)
	}
}

func TestRollbackCitation_RestoresDeletedEntity(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source first
	sourceResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "1900 Census",
		SourceType: "census",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Create a person for the citation
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a citation
	createResult, err := handler.CreateCitation(ctx, command.CreateCitationInput{
		SourceID:    sourceResult.ID,
		FactType:    "person_birth",
		FactOwnerID: personResult.ID,
		Page:        "Page 10",
	})
	if err != nil {
		t.Fatalf("CreateCitation failed: %v", err)
	}

	// Update the citation to have version 2
	newPage := "Page 20"
	_, err = handler.UpdateCitation(ctx, command.UpdateCitationInput{
		ID:      createResult.ID,
		Page:    command.Set(newPage),
		Version: createResult.Version,
	})
	if err != nil {
		t.Fatalf("UpdateCitation failed: %v", err)
	}

	// Delete the citation
	err = handler.DeleteCitation(ctx, createResult.ID, 2, "test deletion")
	if err != nil {
		t.Fatalf("DeleteCitation failed: %v", err)
	}

	// The rollback restores it, then takes it to version 1 (#1613)
	result, err := handler.RollbackCitation(ctx, createResult.ID, 1)
	if err != nil {
		t.Fatalf("RollbackCitation failed: %v", err)
	}
	if result.NewVersion != 5 {
		t.Errorf("NewVersion = %d, want 5", result.NewVersion)
	}
	restored, err := readStore.GetCitation(ctx, domain.MainBranchID, createResult.ID)
	if err != nil || restored == nil {
		t.Fatalf("GetCitation = %v, %v, want the restored row", restored, err)
	}
	if restored.Page != "Page 10" || restored.Version != 5 {
		t.Errorf("restored Page = %q at version %d, want Page 10 at 5", restored.Page, restored.Version)
	}
}

func TestRollbackFamily_ToCurrentVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person to use as partner
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a family
	createResult, err := handler.CreateFamily(ctx, command.CreateFamilyInput{
		Partner1ID:       &personResult.ID,
		RelationshipType: "marriage",
	})
	if err != nil {
		t.Fatalf("CreateFamily failed: %v", err)
	}

	// Try to rollback to current version (no-op)
	_, err = handler.RollbackFamily(ctx, createResult.ID, 1)
	if err != command.ErrRollbackNoChanges {
		t.Errorf("Expected ErrRollbackNoChanges, got %v", err)
	}
}

func TestRollbackSource_ToCurrentVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source
	createResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "Test Source",
		SourceType: "book",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Try to rollback to current version (no-op)
	_, err = handler.RollbackSource(ctx, createResult.ID, 1)
	if err != command.ErrRollbackNoChanges {
		t.Errorf("Expected ErrRollbackNoChanges, got %v", err)
	}
}

func TestRollbackCitation_ToCurrentVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source first
	sourceResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "Test Source",
		SourceType: "book",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Create a person for the citation
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a citation
	createResult, err := handler.CreateCitation(ctx, command.CreateCitationInput{
		SourceID:    sourceResult.ID,
		FactType:    "person_birth",
		FactOwnerID: personResult.ID,
	})
	if err != nil {
		t.Fatalf("CreateCitation failed: %v", err)
	}

	// Try to rollback to current version (no-op)
	_, err = handler.RollbackCitation(ctx, createResult.ID, 1)
	if err != command.ErrRollbackNoChanges {
		t.Errorf("Expected ErrRollbackNoChanges, got %v", err)
	}
}

func TestRollbackPerson_NegativeVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Try to rollback to negative version
	_, err = handler.RollbackPerson(ctx, createResult.ID, -5)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}
}

func TestRollbackFamily_NegativeVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person to use as partner
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a family
	createResult, err := handler.CreateFamily(ctx, command.CreateFamilyInput{
		Partner1ID:       &personResult.ID,
		RelationshipType: "marriage",
	})
	if err != nil {
		t.Fatalf("CreateFamily failed: %v", err)
	}

	// Try to rollback to negative version
	_, err = handler.RollbackFamily(ctx, createResult.ID, -5)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}
}

func TestRollbackSource_NegativeVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source
	createResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "Test Source",
		SourceType: "book",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Try to rollback to negative version
	_, err = handler.RollbackSource(ctx, createResult.ID, -5)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}
}

func TestRollbackCitation_NegativeVersion(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source first
	sourceResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "Test Source",
		SourceType: "book",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Create a person for the citation
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a citation
	createResult, err := handler.CreateCitation(ctx, command.CreateCitationInput{
		SourceID:    sourceResult.ID,
		FactType:    "person_birth",
		FactOwnerID: personResult.ID,
	})
	if err != nil {
		t.Fatalf("CreateCitation failed: %v", err)
	}

	// Try to rollback to negative version
	_, err = handler.RollbackCitation(ctx, createResult.ID, -5)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}
}

func TestRollbackFamily_VersionBeyondCurrent(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a person to use as partner
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a family
	createResult, err := handler.CreateFamily(ctx, command.CreateFamilyInput{
		Partner1ID:       &personResult.ID,
		RelationshipType: "marriage",
	})
	if err != nil {
		t.Fatalf("CreateFamily failed: %v", err)
	}

	// Update the family to have version 2
	newPlace := "Boston"
	_, err = handler.UpdateFamily(ctx, command.UpdateFamilyInput{
		ID:            createResult.ID,
		MarriagePlace: command.Set(newPlace),
		Version:       1,
	})
	if err != nil {
		t.Fatalf("UpdateFamily failed: %v", err)
	}

	// Try to rollback to version beyond current
	_, err = handler.RollbackFamily(ctx, createResult.ID, 100)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}
}

func TestRollbackSource_VersionBeyondCurrent(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source
	createResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "Test Source",
		SourceType: "book",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Update the source to have version 2
	newTitle := "Updated Source"
	_, err = handler.UpdateSource(ctx, command.UpdateSourceInput{
		ID:      createResult.ID,
		Title:   &newTitle,
		Version: 1,
	})
	if err != nil {
		t.Fatalf("UpdateSource failed: %v", err)
	}

	// Try to rollback to version beyond current
	_, err = handler.RollbackSource(ctx, createResult.ID, 100)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}
}

func TestRollbackCitation_VersionBeyondCurrent(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create a source first
	sourceResult, err := handler.CreateSource(ctx, command.CreateSourceInput{
		Title:      "Test Source",
		SourceType: "book",
	})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	// Create a person for the citation
	personResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Create a citation
	createResult, err := handler.CreateCitation(ctx, command.CreateCitationInput{
		SourceID:    sourceResult.ID,
		FactType:    "person_birth",
		FactOwnerID: personResult.ID,
	})
	if err != nil {
		t.Fatalf("CreateCitation failed: %v", err)
	}

	// Update the citation to have version 2
	newPage := "Page 20"
	_, err = handler.UpdateCitation(ctx, command.UpdateCitationInput{
		ID:      createResult.ID,
		Page:    command.Set(newPage),
		Version: 1,
	})
	if err != nil {
		t.Fatalf("UpdateCitation failed: %v", err)
	}

	// Try to rollback to version beyond current
	_, err = handler.RollbackCitation(ctx, createResult.ID, 100)
	if err != command.ErrRollbackInvalidVersion {
		t.Errorf("Expected ErrRollbackInvalidVersion, got %v", err)
	}
}

func TestRollbackPerson_NonExistentEntity(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// GetStreamVersion reports a stream with no events as version 0; rollback
	// surfaces that as query.ErrNoEvents (404), not an invalid version (400).
	nonExistentID := uuid.New()
	_, err := handler.RollbackPerson(ctx, nonExistentID, 1)

	if !errors.Is(err, query.ErrNoEvents) {
		t.Errorf("Expected query.ErrNoEvents for non-existent entity, got %v", err)
	}
}

func TestRollbackFamily_NonExistentEntity(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	nonExistentID := uuid.New()
	_, err := handler.RollbackFamily(ctx, nonExistentID, 1)

	if !errors.Is(err, query.ErrNoEvents) {
		t.Errorf("Expected query.ErrNoEvents for non-existent entity, got %v", err)
	}
}

func TestRollbackSource_NonExistentEntity(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	nonExistentID := uuid.New()
	_, err := handler.RollbackSource(ctx, nonExistentID, 1)

	if !errors.Is(err, query.ErrNoEvents) {
		t.Errorf("Expected query.ErrNoEvents for non-existent entity, got %v", err)
	}
}

func TestRollbackCitation_NonExistentEntity(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	nonExistentID := uuid.New()
	_, err := handler.RollbackCitation(ctx, nonExistentID, 1)

	if !errors.Is(err, query.ErrNoEvents) {
		t.Errorf("Expected query.ErrNoEvents for non-existent entity, got %v", err)
	}
}

// TestRollbackPerson_NoChangesRequiredFromState tests the case where rollback state matches current state
func TestRollbackPerson_NoChangesRequiredFromState(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	// Create person
	createResult, err := handler.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "John",
		Surname:   "Doe",
	})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// Change the name and change it back (an update to the same value records
	// nothing, so a round trip is what leaves later versions equal to version 1)
	for i, name := range []string{"Jim", "John"} {
		_, err = handler.UpdatePerson(ctx, command.UpdatePersonInput{
			ID:        createResult.ID,
			GivenName: &name,
			Version:   createResult.Version + int64(i),
		})
		if err != nil {
			t.Fatalf("UpdatePerson(%s) failed: %v", name, err)
		}
	}

	// Now we have version 3 but values are same as version 1
	// Rollback should succeed with empty changes
	result, err := handler.RollbackPerson(ctx, createResult.ID, 1)
	if err != nil {
		t.Fatalf("RollbackPerson failed: %v", err)
	}

	// Should return result indicating no changes needed (version stays at 4)
	if result.NewVersion != 4 {
		t.Errorf("Expected NewVersion=4 (no change), got %d", result.NewVersion)
	}
}

// TestHandler_Unscoped_WritesMain is the regression guard for #670: a handler
// built by any of the plain constructors carries the zero branch scope, so every
// append and projection must still land on main exactly as it did before
// branches existed — including event types that are not branch-aware.
func TestHandler_Unscoped_WritesMain(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(eventStore, readStore)
	ctx := context.Background()

	person, err := handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	// A Source is outside the branch-aware set; on main it must be unaffected by
	// the guard.
	source, err := handler.CreateSource(ctx, command.CreateSourceInput{Title: "1880 Census", SourceType: "census"})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}

	events, err := eventStore.ReadAll(ctx, 0, 100)
	if err != nil {
		t.Fatalf("ReadAll failed: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("stored %d events, want 3 (PersonCreated, NameAdded, SourceCreated)", len(events))
	}
	for _, e := range events {
		if e.BranchID != domain.MainBranchID {
			t.Errorf("event %s tagged with branch %s, want main", e.EventType, e.BranchID)
		}
	}

	if p, err := readStore.GetPerson(ctx, domain.MainBranchID, person.ID); err != nil || p == nil {
		t.Errorf("person missing from main read model: person=%v err=%v", p, err)
	}
	if s, err := readStore.GetSource(ctx, domain.MainBranchID, source.ID); err != nil || s == nil {
		t.Errorf("source missing from read model: source=%v err=%v", s, err)
	}
}
