package command

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
)

// Note-related errors.
var (
	ErrNoteNotFound = errors.New("note not found")
	// ErrNoteInUse refuses to delete a note that records still point to; the
	// error that carries it is a *NoteInUseError (#1376).
	ErrNoteInUse = errors.New("note is referenced and cannot be deleted")
)

// NoteInUseError refuses to delete a note and lists the records that point
// to it. It matches ErrNoteInUse with errors.Is.
type NoteInUseError struct {
	References []gedcom.NoteReference
}

func (e *NoteInUseError) Error() string {
	return fmt.Sprintf("%v: %d records point to it", ErrNoteInUse, len(e.References))
}

func (e *NoteInUseError) Unwrap() error { return ErrNoteInUse }

// CreateNoteInput contains the data for creating a new note.
type CreateNoteInput struct {
	Text       string
	GedcomXref string
	Private    bool // creates the note private
}

// CreateNoteResult contains the result of creating a note.
type CreateNoteResult struct {
	ID      uuid.UUID
	Version int64
}

// CreateNote creates a new note record.
func (h *Handler) CreateNote(ctx context.Context, input CreateNoteInput) (*CreateNoteResult, error) {
	// Create note entity
	note := domain.NewNote(input.Text)

	if input.GedcomXref != "" {
		if err := validateGedcomXref(input.GedcomXref); err != nil {
			return nil, err
		}
		note.SetGedcomXref(input.GedcomXref)
	}

	// Validate note
	if err := note.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	// Create event
	event := domain.NewNoteCreated(note)
	event.Restriction = createdRestriction(input.Private)

	// Execute command (append + project)
	version, err := h.execute(ctx, note.ID.String(), "Note", []domain.Event{event}, -1)
	if err != nil {
		return nil, fmt.Errorf("executing create note command: %w", err)
	}

	return &CreateNoteResult{
		ID:      note.ID,
		Version: version,
	}, nil
}

// UpdateNoteInput contains the data for updating a note.
type UpdateNoteInput struct {
	ID      uuid.UUID
	Text    *string
	Private *bool // marks or unmarks the note private
	Version int64 // Required for optimistic locking
}

// UpdateNoteResult contains the result of updating a note.
type UpdateNoteResult struct {
	Version int64
}

// UpdateNote updates an existing note record.
func (h *Handler) UpdateNote(ctx context.Context, input UpdateNoteInput) (*UpdateNoteResult, error) {
	// Get current note from read model
	current, err := h.readStore.GetNote(ctx, h.branchID, input.ID)
	if err != nil {
		return nil, fmt.Errorf("getting note: %w", err)
	}
	if current == nil {
		return nil, ErrNoteNotFound
	}

	// Check version for optimistic locking
	if current.Version != input.Version {
		return nil, repository.ErrConcurrencyConflict
	}

	// Build changes map
	changes := make(map[string]any)
	testNote := domain.Note{ID: current.ID, Text: current.Text}

	if input.Text != nil && *input.Text != current.Text {
		changes["text"] = *input.Text
		testNote.Text = *input.Text
	}
	recordPrivate(changes, input.Private, current.Restriction)

	// No changes?
	if len(changes) == 0 {
		return &UpdateNoteResult{Version: current.Version}, nil
	}

	// Validate updated note
	if err := testNote.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	// Create event
	event := domain.NewNoteUpdated(input.ID, changes)

	// Execute command
	version, err := h.execute(ctx, input.ID.String(), "Note", []domain.Event{event}, input.Version)
	if err != nil {
		return nil, fmt.Errorf("executing update note command: %w", err)
	}

	return &UpdateNoteResult{Version: version}, nil
}

// DeleteNote deletes a note record. It refuses with a *NoteInUseError while
// any record still points to the note.
func (h *Handler) DeleteNote(ctx context.Context, id uuid.UUID, version int64, reason string) error {
	// Get current note from read model
	current, err := h.readStore.GetNote(ctx, h.branchID, id)
	if err != nil {
		return fmt.Errorf("getting note: %w", err)
	}
	if current == nil {
		return ErrNoteNotFound
	}

	// Check version for optimistic locking
	if current.Version != version {
		return repository.ErrConcurrencyConflict
	}

	// Refuse while records still point to the note: deleting it would leave
	// their pointers dangling (#1376).
	refs, err := gedcom.NoteReferences(ctx, h.readStore, h.branchID, current)
	if err != nil {
		return fmt.Errorf("finding references to note: %w", err)
	}
	if len(refs) > 0 {
		return &NoteInUseError{References: refs}
	}

	// Create event
	event := domain.NewNoteDeleted(id, reason)

	// Execute command
	_, err = h.execute(ctx, id.String(), "Note", []domain.Event{event}, version)
	if err != nil {
		return fmt.Errorf("executing delete note command: %w", err)
	}
	return nil
}
