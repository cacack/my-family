package command

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Association-related errors.
var (
	ErrAssociationNotFound = errors.New("association not found")
	// ErrAssociationHasCitations rejects deleting an association a citation
	// names (#1981).
	ErrAssociationHasCitations = errors.New("association has citations and cannot be deleted")
)

// CreateAssociationInput contains the data for creating a new association.
type CreateAssociationInput struct {
	PersonID    uuid.UUID
	AssociateID uuid.UUID
	Role        string
	Phrase      string
	Notes       string
	NoteIDs     []uuid.UUID
	GedcomXref  string
}

// CreateAssociationResult contains the result of creating an association.
type CreateAssociationResult struct {
	ID      uuid.UUID
	Version int64
}

// CreateAssociation creates a new association record.
func (h *Handler) CreateAssociation(ctx context.Context, input CreateAssociationInput) (*CreateAssociationResult, error) {
	// Create association entity
	association := domain.NewAssociation(input.PersonID, input.AssociateID, input.Role)

	if input.Phrase != "" {
		association.SetPhrase(input.Phrase)
	}
	if input.Notes != "" {
		association.SetNotes(input.Notes)
	}
	for _, noteID := range input.NoteIDs {
		association.AddNoteID(noteID)
	}
	if input.GedcomXref != "" {
		association.SetGedcomXref(input.GedcomXref)
	}

	// Validate association
	if err := association.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	// Verify that PersonID and AssociateID exist on the handler's branch scope, so
	// a branch can associate a person that exists only on that branch (and cannot
	// associate one the branch deleted).
	person, err := h.readStore.GetPerson(ctx, h.branchID, input.PersonID)
	if err != nil {
		return nil, fmt.Errorf("failed to verify person: %w", err)
	}
	if person == nil {
		return nil, fmt.Errorf("%w: person %s not found", ErrInvalidInput, input.PersonID)
	}

	associate, err := h.readStore.GetPerson(ctx, h.branchID, input.AssociateID)
	if err != nil {
		return nil, fmt.Errorf("failed to verify associate: %w", err)
	}
	if associate == nil {
		return nil, fmt.Errorf("%w: associate %s not found", ErrInvalidInput, input.AssociateID)
	}

	// Create event
	event := domain.NewAssociationCreated(association)

	// Execute command (append + project)
	version, err := h.execute(ctx, association.ID.String(), "Association", []domain.Event{event}, -1)
	if err != nil {
		return nil, fmt.Errorf("executing create association command: %w", err)
	}

	return &CreateAssociationResult{
		ID:      association.ID,
		Version: version,
	}, nil
}

// UpdateAssociationInput contains the data for updating an association.
type UpdateAssociationInput struct {
	ID      uuid.UUID
	Role    *string // required: cannot be cleared
	Phrase  Patch[string]
	Notes   Patch[string]
	NoteIDs Patch[[]uuid.UUID]
	Version int64 // Required for optimistic locking
}

// UpdateAssociationResult contains the result of updating an association.
type UpdateAssociationResult struct {
	Version int64
}

// UpdateAssociation updates an existing association record.
func (h *Handler) UpdateAssociation(ctx context.Context, input UpdateAssociationInput) (*UpdateAssociationResult, error) {
	// Get current association from read model
	current, err := h.readStore.GetAssociation(ctx, h.branchID, input.ID)
	if err != nil {
		return nil, fmt.Errorf("getting association: %w", err)
	}
	if current == nil {
		return nil, ErrAssociationNotFound
	}

	// Check version for optimistic locking
	if current.Version != input.Version {
		return nil, repository.ErrConcurrencyConflict
	}

	// Build changes map
	changes := make(map[string]any)
	testAssociation := domain.Association{
		ID:          current.ID,
		PersonID:    current.PersonID,
		FamilyID:    current.FamilyID,
		FactType:    current.FactType,
		FactID:      current.FactID,
		AssociateID: current.AssociateID,
		Role:        current.Role,
		Phrase:      current.Phrase,
	}

	if input.Role != nil && *input.Role != current.Role {
		changes["role"] = *input.Role
		testAssociation.Role = *input.Role
	}

	recordChange(changes, "phrase", input.Phrase, &testAssociation.Phrase)
	if notes, ok := input.Notes.Change(); ok && notes != current.Notes {
		changes["notes"] = notes
	}
	recordListChange(changes, "note_ids", input.NoteIDs, current.NoteIDs)

	// No changes?
	if len(changes) == 0 {
		return &UpdateAssociationResult{Version: current.Version}, nil
	}

	// Only the fields this update changes are validated: GEDCOM import stores
	// RELA/ROLE text and self-references as written, and those stored values
	// must not block an unrelated edit (e.g. notes only).
	if err := changedFieldErrors(testAssociation.Validate(), changes); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	// Create event
	event := domain.NewAssociationUpdated(input.ID, changes)

	// Execute command
	version, err := h.execute(ctx, input.ID.String(), "Association", []domain.Event{event}, input.Version)
	if err != nil {
		return nil, fmt.Errorf("executing update association command: %w", err)
	}

	return &UpdateAssociationResult{Version: version}, nil
}

// DeleteAssociation deletes an association record.
func (h *Handler) DeleteAssociation(ctx context.Context, id uuid.UUID, version int64, reason string) error {
	// Get current association from read model
	current, err := h.readStore.GetAssociation(ctx, h.branchID, id)
	if err != nil {
		return fmt.Errorf("getting association: %w", err)
	}
	if current == nil {
		return ErrAssociationNotFound
	}

	// Check version for optimistic locking
	if current.Version != version {
		return repository.ErrConcurrencyConflict
	}

	if err := h.checkAssociationUncited(ctx, current); err != nil {
		return err
	}

	// Create event
	event := domain.NewAssociationDeleted(id, reason)

	// Execute command
	_, err = h.execute(ctx, id.String(), "Association", []domain.Event{event}, version)
	if err != nil {
		return fmt.Errorf("executing delete association command: %w", err)
	}
	return nil
}

// checkAssociationUncited returns ErrAssociationHasCitations when a citation
// names assoc: deleting it would leave the citation naming a deleted fact,
// which export then drops (#1981).
func (h *Handler) checkAssociationUncited(ctx context.Context, assoc *repository.AssociationReadModel) error {
	factType, owner := assoc.CitedAs()
	citations, err := h.readStore.GetCitationsForFactInstance(ctx, h.branchID, factType, owner, assoc.ID)
	if err != nil {
		return fmt.Errorf("getting citations for association: %w", err)
	}
	for _, c := range citations {
		if c.FactID != nil && *c.FactID == assoc.ID {
			return ErrAssociationHasCitations
		}
	}
	return nil
}

// changedFieldErrors keeps the association validation errors whose field is
// one of the changed fields and drops those on fields the update left alone.
func changedFieldErrors(err error, changes map[string]any) error {
	if err == nil {
		return nil
	}
	errs := []error{err}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		errs = joined.Unwrap()
	}
	var kept []error
	for _, e := range errs {
		var fieldErr domain.AssociationValidationError
		if errors.As(e, &fieldErr) {
			if _, changed := changes[fieldErr.Field]; !changed {
				continue
			}
		}
		kept = append(kept, e)
	}
	return errors.Join(kept...)
}
