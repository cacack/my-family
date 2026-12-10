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

// ErrTargetHasParentFamily is returned when adding a sibling with shared_parent
// for a target person who already belongs to a parent family.
var ErrTargetHasParentFamily = errors.New("target person already has a parent family; omit shared_parent")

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
	Person         repository.PersonReadModel
	FamilyID       uuid.UUID
	SharedParentID *uuid.UUID
}

type preparedRelative struct {
	personID uuid.UUID
	existing bool
	write    *streamWrite
	created  *domain.PersonCreated
	readRow  *repository.PersonReadModel
}

func (p preparedRelative) committedPerson() repository.PersonReadModel {
	if p.readRow != nil {
		return *p.readRow
	}
	rm := repository.PersonReadModelFromCreated(*p.created, int64(len(p.write.events)))
	repository.SetLivingFacts(rm, nil)
	return *rm
}

// commitRelativeWrites appends every non-nil stream write in a single
// event-store transaction (ADR-014), projecting them in the order given.
func (h *Handler) commitRelativeWrites(ctx context.Context, writes ...*streamWrite) error {
	batch := make([]streamWrite, 0, len(writes))
	for _, w := range writes {
		if w != nil {
			batch = append(batch, *w)
		}
	}
	if _, err := h.executeStreams(ctx, batch...); err != nil {
		if errors.Is(err, repository.ErrConcurrencyConflict) {
			return repository.ErrConcurrencyConflict
		}
		return err
	}
	return nil
}

// AddRelative creates or links a parent, partner, child, or sibling of
// input.TargetPersonID after checking every precondition and validating the
// target family up front, committing all stream writes in one transaction.
func (h *Handler) AddRelative(ctx context.Context, input AddRelativeInput) (*AddRelativeResult, error) {
	if input.Relation != RelativeParent && input.Relation != RelativePartner &&
		input.Relation != RelativeChild && input.Relation != RelativeSibling {
		return nil, fmt.Errorf("%w: unsupported relation %q", ErrInvalidInput, input.Relation)
	}
	if input.MarriageDate != "" && input.Relation != RelativePartner {
		return nil, fmt.Errorf("%w: marriage_date is only valid when relation is partner", ErrInvalidFamilyInput)
	}

	// Serialize ancestry-mutating relations across the whole branch and ensure
	// no committed ancestry event failed to project, so concurrent or subsequent
	// requests cannot validate against stale state and persist a cycle.
	if input.Relation != RelativePartner {
		unlock, err := h.beginBranchAncestryWrite(ctx)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}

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

	var res *AddRelativeResult
	switch input.Relation {
	case RelativeParent:
		res, err = h.addParentRelative(ctx, input, subject)
	case RelativePartner:
		res, err = h.addPartnerRelative(ctx, input, subject)
	case RelativeChild:
		res, err = h.addChildRelative(ctx, input, subject)
	case RelativeSibling:
		res, err = h.addSiblingRelative(ctx, input, subject)
	default:
		return nil, fmt.Errorf("%w: unsupported relation %q", ErrInvalidInput, input.Relation)
	}
	if err != nil {
		return nil, err
	}
	res.Person = subject.committedPerson()
	return res, nil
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
		var created *domain.PersonCreated
		for _, ev := range events {
			if c, ok := ev.(domain.PersonCreated); ok {
				created = &c
				break
			}
		}
		return preparedRelative{
			personID: person.ID,
			created:  created,
			write: &streamWrite{
				streamID:        person.ID,
				streamType:      "Person",
				events:          events,
				expectedVersion: -1,
			},
		}, nil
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
	return preparedRelative{personID: id, existing: true, readRow: existing}, nil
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
	if subject.existing {
		isAnc, err := h.isAncestor(ctx, input.TargetPersonID, subject.personID)
		if err != nil {
			return nil, fmt.Errorf("checking circular ancestry: %w", err)
		}
		if isAnc {
			return nil, ErrCircularAncestry
		}
	}

	relID := subject.personID
	family := domain.NewFamily()
	family.Partner1ID = &relID
	family.RelationshipType = famRel
	if err := family.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidFamilyInput, err.Error())
	}

	fc := domain.NewFamilyChild(family.ID, input.TargetPersonID, childRel)
	famWrite := &streamWrite{
		streamID:        family.ID,
		streamType:      familyStreamType,
		events:          []domain.Event{domain.NewFamilyCreated(family), domain.NewChildLinkedToFamily(fc)},
		expectedVersion: -1,
	}
	if err := h.commitRelativeWrites(ctx, subject.write, famWrite); err != nil {
		return nil, fmt.Errorf("creating parent family: %w", err)
	}
	return &AddRelativeResult{PersonID: relID, FamilyID: family.ID}, nil
}

func (h *Handler) addParentToExistingFamily(ctx context.Context, childFam *repository.FamilyReadModel, subject preparedRelative) (*AddRelativeResult, error) {
	if childFam.Partner1ID != nil && childFam.Partner2ID != nil {
		return nil, ErrParentSlotsFull
	}
	if subject.existing {
		if (childFam.Partner1ID != nil && *childFam.Partner1ID == subject.personID) ||
			(childFam.Partner2ID != nil && *childFam.Partner2ID == subject.personID) {
			return nil, fmt.Errorf("%w: person is already a parent in this family", ErrInvalidFamilyInput)
		}
		if err := h.checkPartnerNotDescendant(ctx, childFam.ID, subject.personID); err != nil {
			return nil, err
		}
	}

	relID := subject.personID
	slotKey := "partner1_id"
	p1, p2 := &relID, childFam.Partner2ID
	if childFam.Partner1ID != nil {
		slotKey = "partner2_id"
		p1, p2 = childFam.Partner1ID, &relID
	}
	candidate := &domain.Family{
		ID:               childFam.ID,
		Partner1ID:       p1,
		Partner2ID:       p2,
		RelationshipType: childFam.RelationshipType,
	}
	if candidate.RelationshipType == "" {
		candidate.RelationshipType = domain.RelationUnknown
	}
	if err := candidate.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidFamilyInput, err.Error())
	}

	event := domain.NewFamilyUpdated(childFam.ID, map[string]any{slotKey: relID.String()})
	famWrite := &streamWrite{
		streamID:        childFam.ID,
		streamType:      familyStreamType,
		events:          []domain.Event{event},
		expectedVersion: childFam.Version,
	}
	if err := h.commitRelativeWrites(ctx, subject.write, famWrite); err != nil {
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

	relID := subject.personID
	family := domain.NewFamily()
	family.Partner1ID = &input.TargetPersonID
	family.Partner2ID = &relID
	family.RelationshipType = famRel
	family.MarriageDate = marriageDate
	if err := family.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidFamilyInput, err.Error())
	}

	famWrite := &streamWrite{
		streamID:        family.ID,
		streamType:      familyStreamType,
		events:          []domain.Event{domain.NewFamilyCreated(family)},
		expectedVersion: -1,
	}
	if err := h.commitRelativeWrites(ctx, subject.write, famWrite); err != nil {
		return nil, fmt.Errorf("creating partner family: %w", err)
	}
	return &AddRelativeResult{PersonID: relID, FamilyID: family.ID}, nil
}

func (h *Handler) addChildRelative(ctx context.Context, input AddRelativeInput, subject preparedRelative) (*AddRelativeResult, error) {
	childRel, err := parseRequiredChildRelation("child_relationship_type", input.ChildRelationType)
	if err != nil {
		return nil, err
	}
	if subject.existing {
		if err := h.checkExistingChildUnlinked(ctx, subject.personID); err != nil {
			return nil, err
		}
	}

	if input.FamilyID != nil {
		return h.addChildToExistingPartnerFamily(ctx, input.TargetPersonID, *input.FamilyID, childRel, subject)
	}

	famRel, err := parseOptionalFamilyRelation(input.RelationshipType)
	if err != nil {
		return nil, err
	}
	if subject.existing {
		isAnc, err := h.isAncestor(ctx, subject.personID, input.TargetPersonID)
		if err != nil {
			return nil, fmt.Errorf("checking circular ancestry: %w", err)
		}
		if isAnc {
			return nil, ErrCircularAncestry
		}
	}

	relID := subject.personID
	family := domain.NewFamily()
	family.Partner1ID = &input.TargetPersonID
	family.RelationshipType = famRel
	if err := family.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidFamilyInput, err.Error())
	}

	fc := domain.NewFamilyChild(family.ID, relID, childRel)
	famWrite := &streamWrite{
		streamID:        family.ID,
		streamType:      familyStreamType,
		events:          []domain.Event{domain.NewFamilyCreated(family), domain.NewChildLinkedToFamily(fc)},
		expectedVersion: -1,
	}
	if err := h.commitRelativeWrites(ctx, subject.write, famWrite); err != nil {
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
	if subject.existing {
		if err := h.checkChildNotAncestorOfPartners(ctx, subject.personID, fam.Partner1ID, fam.Partner2ID); err != nil {
			return nil, err
		}
	}

	relID := subject.personID
	fc := domain.NewFamilyChild(fam.ID, relID, childRel)
	famWrite := &streamWrite{
		streamID:        fam.ID,
		streamType:      familyStreamType,
		events:          []domain.Event{domain.NewChildLinkedToFamily(fc)},
		expectedVersion: fam.Version,
	}
	if err := h.commitRelativeWrites(ctx, subject.write, famWrite); err != nil {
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
	if subject.existing {
		if err := h.checkExistingChildUnlinked(ctx, subject.personID); err != nil {
			return nil, err
		}
	}

	childFam, err := h.resolveTargetChildFamily(ctx, input.TargetPersonID, input.FamilyID)
	if err != nil {
		return nil, err
	}
	if childFam != nil {
		if input.SharedParent != nil {
			return nil, ErrTargetHasParentFamily
		}
		if subject.existing {
			if err := h.checkChildNotAncestorOfPartners(ctx, subject.personID, childFam.Partner1ID, childFam.Partner2ID); err != nil {
				return nil, err
			}
		}
		relID := subject.personID
		fc := domain.NewFamilyChild(childFam.ID, relID, childRel)
		famWrite := &streamWrite{
			streamID:        childFam.ID,
			streamType:      familyStreamType,
			events:          []domain.Event{domain.NewChildLinkedToFamily(fc)},
			expectedVersion: childFam.Version,
		}
		if err := h.commitRelativeWrites(ctx, subject.write, famWrite); err != nil {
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

	relID := subject.personID
	family := domain.NewFamily()
	family.Partner1ID = &sharedParent.ID
	family.RelationshipType = famRel
	if err := family.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidFamilyInput, err.Error())
	}

	sharedParentWrite := &streamWrite{
		streamID:        sharedParent.ID,
		streamType:      "Person",
		events:          sharedParentEvents,
		expectedVersion: -1,
	}
	fcTarget := domain.NewFamilyChild(family.ID, input.TargetPersonID, targetChildRel)
	fcSib := domain.NewFamilyChild(family.ID, relID, childRel)
	famWrite := &streamWrite{
		streamID:   family.ID,
		streamType: familyStreamType,
		events: []domain.Event{
			domain.NewFamilyCreated(family),
			domain.NewChildLinkedToFamily(fcTarget),
			domain.NewChildLinkedToFamily(fcSib),
		},
		expectedVersion: -1,
	}
	if err := h.commitRelativeWrites(ctx, sharedParentWrite, subject.write, famWrite); err != nil {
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

func (h *Handler) checkExistingChildUnlinked(ctx context.Context, existingID uuid.UUID) error {
	existingFamily, err := h.readStore.GetChildFamily(ctx, h.branchID, existingID)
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
