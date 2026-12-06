package command

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// ErrParentSlotsFull is returned when adding a parent to a family whose two
// partner slots are already occupied.
var ErrParentSlotsFull = errors.New("both parent slots are already filled for this family")

// RelativeRelation identifies the kind of relative AddRelative links.
type RelativeRelation string

// Supported RelativeRelation values.
const (
	RelativeParent  RelativeRelation = "parent"
	RelativePartner RelativeRelation = "partner"
	RelativeChild   RelativeRelation = "child"
	RelativeSibling RelativeRelation = "sibling"
)

// AddRelativeInput contains the parameters for adding or linking a relative to
// TargetPersonID in one precondition-checked command.
type AddRelativeInput struct {
	TargetPersonID          uuid.UUID
	Relation                RelativeRelation
	Person                  *CreatePersonInput
	ExistingPersonID        *uuid.UUID
	FamilyID                *uuid.UUID
	RelationshipType        string
	MarriageDate            string
	ChildRelationType       string
	TargetChildRelationType string
	SharedParent            *CreatePersonInput
}

// AddRelativeResult reports the added or linked relative and the affected family.
type AddRelativeResult struct {
	PersonID       uuid.UUID
	FamilyID       uuid.UUID
	SharedParentID *uuid.UUID
}

type preparedRelative struct {
	existingID *uuid.UUID
	newPerson  *domain.Person
	events     []domain.Event
}

func (p preparedRelative) commit(ctx context.Context, h *Handler) (uuid.UUID, error) {
	if p.existingID != nil {
		return *p.existingID, nil
	}
	if _, err := h.execute(ctx, p.newPerson.ID.String(), "Person", p.events, -1); err != nil {
		return uuid.Nil, fmt.Errorf("executing create relative command: %w", err)
	}
	return p.newPerson.ID, nil
}

// AddRelative creates or links a parent, partner, child, or sibling of
// input.TargetPersonID after checking every precondition up front.
func (h *Handler) AddRelative(ctx context.Context, input AddRelativeInput) (*AddRelativeResult, error) {
	target, err := h.readStore.GetPerson(ctx, h.branchID, input.TargetPersonID)
	if err != nil {
		return nil, fmt.Errorf("getting target person: %w", err)
	}
	if target == nil {
		return nil, ErrPersonNotFound
	}

	subject, err := h.prepareRelativeSubject(ctx, input)
	if err != nil {
		return nil, err
	}

	switch input.Relation {
	case RelativeParent:
		return h.addParentRelative(ctx, input, subject)
	case RelativePartner:
		return h.addPartnerRelative(ctx, input, subject)
	case RelativeChild:
		return h.addChildRelative(ctx, input, subject)
	case RelativeSibling:
		return h.addSiblingRelative(ctx, input, subject)
	default:
		return nil, fmt.Errorf("%w: unsupported relation %q", ErrInvalidInput, input.Relation)
	}
}

func (h *Handler) prepareRelativeSubject(ctx context.Context, input AddRelativeInput) (preparedRelative, error) {
	if (input.Person == nil) == (input.ExistingPersonID == nil) {
		return preparedRelative{}, fmt.Errorf("%w: supply exactly one of person or existing_person_id", ErrInvalidInput)
	}
	if input.Person != nil {
		person, events, err := preparePersonCreate(*input.Person)
		if err != nil {
			return preparedRelative{}, err
		}
		return preparedRelative{newPerson: person, events: events}, nil
	}

	id := *input.ExistingPersonID
	if id == input.TargetPersonID {
		return preparedRelative{}, fmt.Errorf("%w: cannot link a person as their own relative", ErrInvalidInput)
	}
	existing, err := h.readStore.GetPerson(ctx, h.branchID, id)
	if err != nil {
		return preparedRelative{}, fmt.Errorf("getting existing relative: %w", err)
	}
	if existing == nil {
		return preparedRelative{}, ErrPersonNotFound
	}
	return preparedRelative{existingID: &id}, nil
}

func (h *Handler) addParentRelative(ctx context.Context, input AddRelativeInput, subject preparedRelative) (*AddRelativeResult, error) {
	childFam, err := h.resolveTargetChildFamily(ctx, input.TargetPersonID, input.FamilyID)
	if err != nil {
		return nil, err
	}
	if childFam != nil {
		return h.addParentToExistingFamily(ctx, childFam, subject)
	}

	childRel, err := parseRequiredChildRelation("child_relationship_type", input.ChildRelationType)
	if err != nil {
		return nil, err
	}
	famRel, err := parseOptionalFamilyRelation(input.RelationshipType)
	if err != nil {
		return nil, err
	}
	if subject.existingID != nil {
		isAnc, err := h.isAncestor(ctx, input.TargetPersonID, *subject.existingID)
		if err != nil {
			return nil, fmt.Errorf("checking circular ancestry: %w", err)
		}
		if isAnc {
			return nil, ErrCircularAncestry
		}
	}

	relID, err := subject.commit(ctx, h)
	if err != nil {
		return nil, err
	}
	family := domain.NewFamily()
	family.Partner1ID = &relID
	family.RelationshipType = famRel
	if err := family.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidFamilyInput, err.Error())
	}
	fc := domain.NewFamilyChild(family.ID, input.TargetPersonID, childRel)
	events := []domain.Event{domain.NewFamilyCreated(family), domain.NewChildLinkedToFamily(fc)}
	if _, err := h.execute(ctx, family.ID.String(), familyStreamType, events, -1); err != nil {
		return nil, fmt.Errorf("creating parent family: %w", err)
	}
	return &AddRelativeResult{PersonID: relID, FamilyID: family.ID}, nil
}

func (h *Handler) addParentToExistingFamily(ctx context.Context, childFam *repository.FamilyReadModel, subject preparedRelative) (*AddRelativeResult, error) {
	if childFam.Partner1ID != nil && childFam.Partner2ID != nil {
		return nil, ErrParentSlotsFull
	}
	if subject.existingID != nil {
		if (childFam.Partner1ID != nil && *childFam.Partner1ID == *subject.existingID) ||
			(childFam.Partner2ID != nil && *childFam.Partner2ID == *subject.existingID) {
			return nil, fmt.Errorf("%w: person is already a parent in this family", ErrInvalidFamilyInput)
		}
		if err := h.checkPartnerNotDescendant(ctx, childFam.ID, *subject.existingID); err != nil {
			return nil, err
		}
	}

	relID, err := subject.commit(ctx, h)
	if err != nil {
		return nil, err
	}
	slotKey := "partner1_id"
	if childFam.Partner1ID != nil {
		slotKey = "partner2_id"
	}
	event := domain.NewFamilyUpdated(childFam.ID, map[string]any{slotKey: relID.String()})
	if _, err := h.execute(ctx, childFam.ID.String(), familyStreamType, []domain.Event{event}, childFam.Version); err != nil {
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return nil, repository.ErrConcurrencyConflict
		}
		return nil, fmt.Errorf("updating parent family: %w", err)
	}
	return &AddRelativeResult{PersonID: relID, FamilyID: childFam.ID}, nil
}

func (h *Handler) addPartnerRelative(ctx context.Context, input AddRelativeInput, subject preparedRelative) (*AddRelativeResult, error) {
	famRel, err := parseOptionalFamilyRelation(input.RelationshipType)
	if err != nil {
		return nil, err
	}
	var marriageDate *domain.GenDate
	if input.MarriageDate != "" {
		normalized, err := normalizeDateInput("marriage_date", input.MarriageDate)
		if err != nil {
			return nil, err
		}
		if normalized != "" {
			md := domain.ParseGenDate(normalized)
			marriageDate = &md
		}
	}

	relID, err := subject.commit(ctx, h)
	if err != nil {
		return nil, err
	}
	family := domain.NewFamily()
	family.Partner1ID = &input.TargetPersonID
	family.Partner2ID = &relID
	family.RelationshipType = famRel
	family.MarriageDate = marriageDate
	if err := family.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidFamilyInput, err.Error())
	}
	if _, err := h.execute(ctx, family.ID.String(), familyStreamType, []domain.Event{domain.NewFamilyCreated(family)}, -1); err != nil {
		return nil, fmt.Errorf("creating partner family: %w", err)
	}
	return &AddRelativeResult{PersonID: relID, FamilyID: family.ID}, nil
}

func (h *Handler) addChildRelative(ctx context.Context, input AddRelativeInput, subject preparedRelative) (*AddRelativeResult, error) {
	childRel, err := parseRequiredChildRelation("child_relationship_type", input.ChildRelationType)
	if err != nil {
		return nil, err
	}
	if err := h.checkExistingChildUnlinked(ctx, subject.existingID); err != nil {
		return nil, err
	}

	if input.FamilyID != nil {
		return h.addChildToExistingPartnerFamily(ctx, input.TargetPersonID, *input.FamilyID, childRel, subject)
	}

	famRel, err := parseOptionalFamilyRelation(input.RelationshipType)
	if err != nil {
		return nil, err
	}
	if subject.existingID != nil {
		isAnc, err := h.isAncestor(ctx, *subject.existingID, input.TargetPersonID)
		if err != nil {
			return nil, fmt.Errorf("checking circular ancestry: %w", err)
		}
		if isAnc {
			return nil, ErrCircularAncestry
		}
	}

	relID, err := subject.commit(ctx, h)
	if err != nil {
		return nil, err
	}
	family := domain.NewFamily()
	family.Partner1ID = &input.TargetPersonID
	family.RelationshipType = famRel
	if err := family.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidFamilyInput, err.Error())
	}
	fc := domain.NewFamilyChild(family.ID, relID, childRel)
	events := []domain.Event{domain.NewFamilyCreated(family), domain.NewChildLinkedToFamily(fc)}
	if _, err := h.execute(ctx, family.ID.String(), familyStreamType, events, -1); err != nil {
		return nil, fmt.Errorf("creating child family: %w", err)
	}
	return &AddRelativeResult{PersonID: relID, FamilyID: family.ID}, nil
}

func (h *Handler) addChildToExistingPartnerFamily(
	ctx context.Context,
	targetPersonID uuid.UUID,
	familyID uuid.UUID,
	childRel domain.ChildRelationType,
	subject preparedRelative,
) (*AddRelativeResult, error) {
	fam, err := h.readStore.GetFamily(ctx, h.branchID, familyID)
	if err != nil {
		return nil, fmt.Errorf("getting family: %w", err)
	}
	if fam == nil {
		return nil, ErrFamilyNotFound
	}
	isPartner := (fam.Partner1ID != nil && *fam.Partner1ID == targetPersonID) ||
		(fam.Partner2ID != nil && *fam.Partner2ID == targetPersonID)
	if !isPartner {
		return nil, fmt.Errorf("%w: target person is not a partner in family", ErrInvalidFamilyInput)
	}
	if subject.existingID != nil {
		if err := h.checkChildNotAncestorOfPartners(ctx, *subject.existingID, fam.Partner1ID, fam.Partner2ID); err != nil {
			return nil, err
		}
	}

	relID, err := subject.commit(ctx, h)
	if err != nil {
		return nil, err
	}
	fc := domain.NewFamilyChild(fam.ID, relID, childRel)
	if _, err := h.execute(ctx, fam.ID.String(), familyStreamType, []domain.Event{domain.NewChildLinkedToFamily(fc)}, fam.Version); err != nil {
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return nil, repository.ErrConcurrencyConflict
		}
		return nil, fmt.Errorf("linking child to family: %w", err)
	}
	return &AddRelativeResult{PersonID: relID, FamilyID: fam.ID}, nil
}

func (h *Handler) addSiblingRelative(ctx context.Context, input AddRelativeInput, subject preparedRelative) (*AddRelativeResult, error) {
	childRel, err := parseRequiredChildRelation("child_relationship_type", input.ChildRelationType)
	if err != nil {
		return nil, err
	}
	if err := h.checkExistingChildUnlinked(ctx, subject.existingID); err != nil {
		return nil, err
	}

	childFam, err := h.resolveTargetChildFamily(ctx, input.TargetPersonID, input.FamilyID)
	if err != nil {
		return nil, err
	}
	if childFam != nil {
		if subject.existingID != nil {
			if err := h.checkChildNotAncestorOfPartners(ctx, *subject.existingID, childFam.Partner1ID, childFam.Partner2ID); err != nil {
				return nil, err
			}
		}
		relID, err := subject.commit(ctx, h)
		if err != nil {
			return nil, err
		}
		fc := domain.NewFamilyChild(childFam.ID, relID, childRel)
		if _, err := h.execute(ctx, childFam.ID.String(), familyStreamType, []domain.Event{domain.NewChildLinkedToFamily(fc)}, childFam.Version); err != nil {
			if errors.Is(err, repository.ErrConcurrencyConflict) {
				return nil, repository.ErrConcurrencyConflict
			}
			return nil, fmt.Errorf("linking sibling to family: %w", err)
		}
		return &AddRelativeResult{PersonID: relID, FamilyID: childFam.ID}, nil
	}

	if input.SharedParent == nil {
		return nil, fmt.Errorf("%w: shared_parent is required when target person has no parent family", ErrInvalidInput)
	}
	sharedParent, sharedParentEvents, err := preparePersonCreate(*input.SharedParent)
	if err != nil {
		return nil, fmt.Errorf("shared_parent: %w", err)
	}
	targetChildRel, err := parseRequiredChildRelation("target_child_relationship_type", input.TargetChildRelationType)
	if err != nil {
		return nil, err
	}
	famRel, err := parseOptionalFamilyRelation(input.RelationshipType)
	if err != nil {
		return nil, err
	}

	if _, err := h.execute(ctx, sharedParent.ID.String(), "Person", sharedParentEvents, -1); err != nil {
		return nil, fmt.Errorf("creating shared parent: %w", err)
	}
	relID, err := subject.commit(ctx, h)
	if err != nil {
		return nil, err
	}
	family := domain.NewFamily()
	family.Partner1ID = &sharedParent.ID
	family.RelationshipType = famRel
	if err := family.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidFamilyInput, err.Error())
	}
	fcTarget := domain.NewFamilyChild(family.ID, input.TargetPersonID, targetChildRel)
	fcSib := domain.NewFamilyChild(family.ID, relID, childRel)
	events := []domain.Event{
		domain.NewFamilyCreated(family),
		domain.NewChildLinkedToFamily(fcTarget),
		domain.NewChildLinkedToFamily(fcSib),
	}
	if _, err := h.execute(ctx, family.ID.String(), familyStreamType, events, -1); err != nil {
		return nil, fmt.Errorf("creating sibling parent family: %w", err)
	}
	parentID := sharedParent.ID
	return &AddRelativeResult{
		PersonID:       relID,
		FamilyID:       family.ID,
		SharedParentID: &parentID,
	}, nil
}

func (h *Handler) resolveTargetChildFamily(ctx context.Context, targetPersonID uuid.UUID, explicitFamilyID *uuid.UUID) (*repository.FamilyReadModel, error) {
	if explicitFamilyID == nil {
		fam, err := h.readStore.GetChildFamily(ctx, h.branchID, targetPersonID)
		if err != nil {
			return nil, fmt.Errorf("getting target child family: %w", err)
		}
		return fam, nil
	}

	fam, err := h.readStore.GetFamily(ctx, h.branchID, *explicitFamilyID)
	if err != nil {
		return nil, fmt.Errorf("getting family: %w", err)
	}
	if fam == nil {
		return nil, ErrFamilyNotFound
	}
	children, err := h.readStore.GetFamilyChildren(ctx, h.branchID, fam.ID)
	if err != nil {
		return nil, fmt.Errorf("getting family children: %w", err)
	}
	for _, c := range children {
		if c.PersonID == targetPersonID {
			return fam, nil
		}
	}
	return nil, ErrChildNotInFamily
}

func (h *Handler) checkExistingChildUnlinked(ctx context.Context, existingID *uuid.UUID) error {
	if existingID == nil {
		return nil
	}
	existingFamily, err := h.readStore.GetChildFamily(ctx, h.branchID, *existingID)
	if err != nil {
		return fmt.Errorf("getting child family: %w", err)
	}
	if existingFamily != nil {
		return ErrChildAlreadyLinked
	}
	return nil
}

func (h *Handler) checkChildNotAncestorOfPartners(ctx context.Context, childID uuid.UUID, partner1ID, partner2ID *uuid.UUID) error {
	for _, pID := range []*uuid.UUID{partner1ID, partner2ID} {
		if pID == nil {
			continue
		}
		isAnc, err := h.isAncestor(ctx, childID, *pID)
		if err != nil {
			return fmt.Errorf("checking circular ancestry: %w", err)
		}
		if isAnc {
			return ErrCircularAncestry
		}
	}
	return nil
}

func parseOptionalFamilyRelation(raw string) (domain.RelationType, error) {
	if raw == "" {
		return domain.RelationUnknown, nil
	}
	rel := domain.RelationType(raw)
	if !rel.IsValid() {
		return "", fmt.Errorf("%w: invalid relationship_type %q", ErrInvalidFamilyInput, raw)
	}
	return rel, nil
}

func parseRequiredChildRelation(field, raw string) (domain.ChildRelationType, error) {
	if raw == "" {
		return "", fmt.Errorf("%w: %s is required", ErrInvalidInput, field)
	}
	rel := domain.ChildRelationType(raw)
	if !rel.IsValid() {
		return "", fmt.Errorf("%w: invalid %s %q", ErrInvalidInput, field, raw)
	}
	return rel, nil
}
