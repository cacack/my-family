package command_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func newRelativeTestEnv() (*memory.EventStore, *memory.ReadModelStore, *command.Handler) {
	es := memory.NewEventStore()
	rs := memory.NewReadModelStore()
	bs := memory.NewBranchStore()
	ss := memory.NewSnapshotStore(es)
	return es, rs, command.NewHandlerWithBranches(es, rs, bs, ss)
}

func eventCount(t *testing.T, es *memory.EventStore) int {
	t.Helper()
	events, err := es.ReadAll(context.Background(), 0, 10000)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return len(events)
}

func mustCreatePerson(t *testing.T, h *command.Handler, in command.CreatePersonInput) *command.CreatePersonResult {
	t.Helper()
	res, err := h.CreatePerson(context.Background(), in)
	if err != nil {
		t.Fatalf("CreatePerson(%q %q): %v", in.GivenName, in.Surname, err)
	}
	return res
}

func mustGetFamily(t *testing.T, rs *memory.ReadModelStore, branchID domain.BranchID, id uuid.UUID) *domain.RelationType {
	t.Helper()
	fam, err := rs.GetFamily(context.Background(), branchID, id)
	if err != nil {
		t.Fatalf("GetFamily(%s): %v", id, err)
	}
	if fam == nil {
		t.Fatalf("GetFamily(%s): nil", id)
	}
	rel := fam.RelationshipType
	return &rel
}

func TestAddRelative_ParentFlowAndSlotLimit(t *testing.T) {
	es, rs, h := newRelativeTestEnv()
	ctx := context.Background()

	child := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "David", Surname: "Hooey", Gender: "male"})

	// First parent creates a family with relationship_type = unknown and links child with user-selected relation.
	fatherRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:    child.ID,
		Relation:          command.RelativeParent,
		Person:            &command.CreatePersonInput{GivenName: "Francis", Surname: "Hooey", Gender: "male"},
		ChildRelationType: "adopted",
	})
	if err != nil {
		t.Fatalf("AddRelative father: %v", err)
	}

	if got := *mustGetFamily(t, rs, domain.MainBranchID, fatherRes.FamilyID); got != domain.RelationUnknown {
		t.Errorf("family RelationshipType = %q, want %q", got, domain.RelationUnknown)
	}
	children, err := rs.GetFamilyChildren(ctx, domain.MainBranchID, fatherRes.FamilyID)
	if err != nil {
		t.Fatalf("GetFamilyChildren: %v", err)
	}
	if len(children) != 1 {
		t.Fatalf("GetFamilyChildren len = %d, want 1", len(children))
	}
	if children[0].RelationshipType != domain.ChildAdopted {
		t.Errorf("child RelationshipType = %q, want %q", children[0].RelationshipType, domain.ChildAdopted)
	}

	// Second parent with explicit FamilyID fills partner2_id on the same family.
	motherRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID: child.ID,
		Relation:       command.RelativeParent,
		FamilyID:       &fatherRes.FamilyID,
		Person:         &command.CreatePersonInput{GivenName: "Elizabeth", Surname: "Cobb", Gender: "female"},
	})
	if err != nil {
		t.Fatalf("AddRelative mother: %v", err)
	}
	if motherRes.FamilyID != fatherRes.FamilyID {
		t.Errorf("mother FamilyID = %s, want %s", motherRes.FamilyID, fatherRes.FamilyID)
	}

	// Third parent is refused BEFORE creating the person (zero events appended).
	before := eventCount(t, es)
	_, err = h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID: child.ID,
		Relation:       command.RelativeParent,
		Person:         &command.CreatePersonInput{GivenName: "Extra", Surname: "Parent", Gender: "male"},
	})
	if !errors.Is(err, command.ErrParentSlotsFull) {
		t.Fatalf("third parent err = %v, want ErrParentSlotsFull", err)
	}
	if got := eventCount(t, es); got != before {
		t.Errorf("failed AddRelative wrote %d events, want 0", got-before)
	}

	// Also cover filling partner1_id when a family initially only had partner2_id set.
	child2 := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Sam", Surname: "Cobb"})
	mother2 := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Mary", Surname: "Cobb", Gender: "female"})
	p2OnlyFam, err := h.CreateFamily(ctx, command.CreateFamilyInput{Partner2ID: &mother2.ID})
	if err != nil {
		t.Fatalf("CreateFamily(partner2 only): %v", err)
	}
	if _, err := h.LinkChild(ctx, command.LinkChildInput{FamilyID: p2OnlyFam.ID, ChildID: child2.ID, RelationType: "biological"}); err != nil {
		t.Fatalf("LinkChild: %v", err)
	}
	existingFather := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Tom", Surname: "Cobb", Gender: "male"})
	fillP1Res, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:   child2.ID,
		Relation:         command.RelativeParent,
		ExistingPersonID: &existingFather.ID,
	})
	if err != nil {
		t.Fatalf("AddRelative fill partner1_id: %v", err)
	}
	updatedFam, err := rs.GetFamily(ctx, domain.MainBranchID, fillP1Res.FamilyID)
	if err != nil || updatedFam == nil {
		t.Fatalf("GetFamily updatedFam: %v, %v", updatedFam, err)
	}
	if updatedFam.Partner1ID == nil || *updatedFam.Partner1ID != existingFather.ID {
		t.Errorf("Partner1ID = %v, want %s", updatedFam.Partner1ID, existingFather.ID)
	}
}

func TestAddRelative_PartnerChildAndSibling(t *testing.T) {
	es, rs, h := newRelativeTestEnv()
	ctx := context.Background()

	focus := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Alex", Surname: "Rivera", Gender: "male"})

	// Partner with omitted relationship_type defaults to unknown.
	partnerRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID: focus.ID,
		Relation:       command.RelativePartner,
		Person:         &command.CreatePersonInput{GivenName: "Sam", Surname: "Lee", Gender: "female"},
	})
	if err != nil {
		t.Fatalf("AddRelative partner: %v", err)
	}
	if got := *mustGetFamily(t, rs, domain.MainBranchID, partnerRes.FamilyID); got != domain.RelationUnknown {
		t.Errorf("partner family RelationshipType = %q, want unknown", got)
	}

	// Partner with explicit marriage relationship_type, marriage_date, and existing person.
	existingSpouse := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Jordan", Surname: "Taylor", Gender: "female"})
	marriedRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:   focus.ID,
		Relation:         command.RelativePartner,
		ExistingPersonID: &existingSpouse.ID,
		RelationshipType: "marriage",
		MarriageDate:     "15 JUN 2000",
	})
	if err != nil {
		t.Fatalf("AddRelative married existing partner: %v", err)
	}
	marriedFam, err := rs.GetFamily(ctx, domain.MainBranchID, marriedRes.FamilyID)
	if err != nil || marriedFam == nil {
		t.Fatalf("GetFamily marriedFam: %v, %v", marriedFam, err)
	}
	if marriedFam.RelationshipType != domain.RelationMarriage || marriedFam.MarriageDateRaw != "15 JUN 2000" {
		t.Errorf("marriedFam = (%q, %q), want (marriage, 15 JUN 2000)", marriedFam.RelationshipType, marriedFam.MarriageDateRaw)
	}

	// Child attached to existing partner family (new person + existing person).
	childRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:    focus.ID,
		Relation:          command.RelativeChild,
		FamilyID:          &partnerRes.FamilyID,
		Person:            &command.CreatePersonInput{GivenName: "Jamie", Surname: "Rivera"},
		ChildRelationType: "biological",
	})
	if err != nil {
		t.Fatalf("AddRelative child: %v", err)
	}
	if childRes.FamilyID != partnerRes.FamilyID {
		t.Errorf("child FamilyID = %s, want %s", childRes.FamilyID, partnerRes.FamilyID)
	}

	existingChild := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Riley", Surname: "Rivera"})
	existingChildRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:    focus.ID,
		Relation:          command.RelativeChild,
		FamilyID:          &partnerRes.FamilyID,
		ExistingPersonID:  &existingChild.ID,
		ChildRelationType: "adopted",
	})
	if err != nil {
		t.Fatalf("AddRelative existing child: %v", err)
	}
	if existingChildRes.PersonID != existingChild.ID || existingChildRes.FamilyID != partnerRes.FamilyID {
		t.Errorf("existingChildRes = %+v, want person %s in family %s", existingChildRes, existingChild.ID, partnerRes.FamilyID)
	}

	// Child without family_id creates a new single-partner family with unknown relationship_type.
	soloChildRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:    focus.ID,
		Relation:          command.RelativeChild,
		Person:            &command.CreatePersonInput{GivenName: "Morgan", Surname: "Rivera"},
		ChildRelationType: "foster",
	})
	if err != nil {
		t.Fatalf("AddRelative solo child: %v", err)
	}
	if soloChildRes.FamilyID == partnerRes.FamilyID {
		t.Errorf("solo child reused partner family unexpectedly")
	}

	// Sibling when focus has no parent family requires shared_parent (DI-005); omitting writes 0 events.
	before := eventCount(t, es)
	_, err = h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:    focus.ID,
		Relation:          command.RelativeSibling,
		Person:            &command.CreatePersonInput{GivenName: "Casey", Surname: "Rivera"},
		ChildRelationType: "biological",
	})
	if !errors.Is(err, command.ErrInvalidInput) {
		t.Fatalf("sibling without shared_parent err = %v, want ErrInvalidInput", err)
	}
	if got := eventCount(t, es); got != before {
		t.Errorf("failed sibling AddRelative wrote %d events, want 0", got-before)
	}

	// Sibling with shared_parent creates parent + family (unknown) + links both children in one transaction.
	sibRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:          focus.ID,
		Relation:                command.RelativeSibling,
		Person:                  &command.CreatePersonInput{GivenName: "Casey", Surname: "Rivera"},
		ChildRelationType:       "foster",
		TargetChildRelationType: "adopted",
		SharedParent:            &command.CreatePersonInput{GivenName: "Pat", Surname: "Rivera"},
	})
	if err != nil {
		t.Fatalf("AddRelative sibling with shared_parent: %v", err)
	}
	if sibRes.SharedParentID == nil {
		t.Fatal("expected SharedParentID to be set")
	}
	if got := *mustGetFamily(t, rs, domain.MainBranchID, sibRes.FamilyID); got != domain.RelationUnknown {
		t.Errorf("sibling family RelationshipType = %q, want unknown", got)
	}

	// Adding an existing person as a second sibling with explicit FamilyID reuses the parent family.
	existingSib := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Taylor", Surname: "Rivera"})
	sib2Res, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:    focus.ID,
		Relation:          command.RelativeSibling,
		FamilyID:          &sibRes.FamilyID,
		ExistingPersonID:  &existingSib.ID,
		ChildRelationType: "biological",
	})
	if err != nil {
		t.Fatalf("AddRelative second sibling: %v", err)
	}
	if sib2Res.FamilyID != sibRes.FamilyID {
		t.Errorf("second sibling FamilyID = %s, want %s", sib2Res.FamilyID, sibRes.FamilyID)
	}
}

func TestAddRelative_PreconditionRefusalsLeaveLogUntouched(t *testing.T) {
	es, rs, h := newRelativeTestEnv()
	ctx := context.Background()

	grandparent := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Grand", Surname: "Parent", Gender: "male"})
	parentRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:    grandparent.ID,
		Relation:          command.RelativeChild,
		Person:            &command.CreatePersonInput{GivenName: "Mid", Surname: "Parent", Gender: "female"},
		ChildRelationType: "biological",
	})
	if err != nil {
		t.Fatalf("seed parentRes: %v", err)
	}
	childRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:    parentRes.PersonID,
		Relation:          command.RelativeChild,
		Person:            &command.CreatePersonInput{GivenName: "Young", Surname: "Child", Gender: "male"},
		ChildRelationType: "biological",
	})
	if err != nil {
		t.Fatalf("seed childRes: %v", err)
	}
	otherFamPerson := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Unrelated", Surname: "Adult"})
	otherFam, err := h.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &otherFamPerson.ID})
	if err != nil {
		t.Fatalf("seed otherFam: %v", err)
	}
	orphan := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Solo", Surname: "Orphan"})
	missingID := uuid.New()

	before := eventCount(t, es)

	cases := []struct {
		name string
		in   command.AddRelativeInput
		want error
	}{
		{
			name: "missing target person",
			in: command.AddRelativeInput{
				TargetPersonID: uuid.New(),
				Relation:       command.RelativePartner,
				Person:         &command.CreatePersonInput{GivenName: "A", Surname: "B"},
			},
			want: command.ErrPersonNotFound,
		},
		{
			name: "missing existing_person_id",
			in: command.AddRelativeInput{
				TargetPersonID:   grandparent.ID,
				Relation:         command.RelativePartner,
				ExistingPersonID: &missingID,
			},
			want: command.ErrPersonNotFound,
		},
		{
			name: "unsupported relation",
			in: command.AddRelativeInput{
				TargetPersonID: grandparent.ID,
				Relation:       command.RelativeRelation("cousin"),
				Person:         &command.CreatePersonInput{GivenName: "A", Surname: "B"},
			},
			want: command.ErrInvalidInput,
		},
		{
			name: "empty person name",
			in: command.AddRelativeInput{
				TargetPersonID: grandparent.ID,
				Relation:       command.RelativePartner,
				Person:         &command.CreatePersonInput{},
			},
			want: command.ErrInvalidInput,
		},
		{
			name: "both person and existing_person_id supplied",
			in: command.AddRelativeInput{
				TargetPersonID:   grandparent.ID,
				Relation:         command.RelativePartner,
				Person:           &command.CreatePersonInput{GivenName: "A", Surname: "B"},
				ExistingPersonID: &otherFamPerson.ID,
			},
			want: command.ErrInvalidInput,
		},
		{
			name: "neither person nor existing_person_id supplied",
			in: command.AddRelativeInput{
				TargetPersonID: grandparent.ID,
				Relation:       command.RelativePartner,
			},
			want: command.ErrInvalidInput,
		},
		{
			name: "self link",
			in: command.AddRelativeInput{
				TargetPersonID:   grandparent.ID,
				Relation:         command.RelativePartner,
				ExistingPersonID: &grandparent.ID,
			},
			want: command.ErrInvalidInput,
		},
		{
			name: "marriage_date supplied on non-partner relation",
			in: command.AddRelativeInput{
				TargetPersonID:    grandparent.ID,
				Relation:          command.RelativeChild,
				Person:            &command.CreatePersonInput{GivenName: "A", Surname: "B"},
				ChildRelationType: "biological",
				MarriageDate:      "1990",
			},
			want: command.ErrInvalidFamilyInput,
		},
		{
			name: "invalid marriage_date on partner",
			in: command.AddRelativeInput{
				TargetPersonID: grandparent.ID,
				Relation:       command.RelativePartner,
				Person:         &command.CreatePersonInput{GivenName: "A", Surname: "B"},
				MarriageDate:   "31 FEB 1900",
			},
			want: command.ErrInvalidInput,
		},
		{
			name: "invalid relationship_type on partner",
			in: command.AddRelativeInput{
				TargetPersonID:   grandparent.ID,
				Relation:         command.RelativePartner,
				Person:           &command.CreatePersonInput{GivenName: "A", Surname: "B"},
				RelationshipType: "not-a-relation",
			},
			want: command.ErrInvalidFamilyInput,
		},
		{
			name: "invalid relationship_type on new parent family",
			in: command.AddRelativeInput{
				TargetPersonID:    orphan.ID,
				Relation:          command.RelativeParent,
				Person:            &command.CreatePersonInput{GivenName: "A", Surname: "B"},
				ChildRelationType: "biological",
				RelationshipType:  "not-a-relation",
			},
			want: command.ErrInvalidFamilyInput,
		},
		{
			name: "missing child_relationship_type on new parent family",
			in: command.AddRelativeInput{
				TargetPersonID: orphan.ID,
				Relation:       command.RelativeParent,
				Person:         &command.CreatePersonInput{GivenName: "A", Surname: "B"},
			},
			want: command.ErrInvalidInput,
		},
		{
			name: "invalid child_relationship_type",
			in: command.AddRelativeInput{
				TargetPersonID:    grandparent.ID,
				Relation:          command.RelativeChild,
				Person:            &command.CreatePersonInput{GivenName: "A", Surname: "B"},
				ChildRelationType: "stepchild",
			},
			want: command.ErrInvalidInput,
		},
		{
			name: "already a parent in existing child family",
			in: command.AddRelativeInput{
				TargetPersonID:   parentRes.PersonID,
				Relation:         command.RelativeParent,
				ExistingPersonID: &grandparent.ID,
			},
			want: command.ErrInvalidFamilyInput,
		},
		{
			name: "explicit parent family_id not found",
			in: command.AddRelativeInput{
				TargetPersonID: parentRes.PersonID,
				Relation:       command.RelativeParent,
				FamilyID:       &missingID,
				Person:         &command.CreatePersonInput{GivenName: "A", Surname: "B"},
			},
			want: command.ErrFamilyNotFound,
		},
		{
			name: "explicit parent family_id does not contain target child",
			in: command.AddRelativeInput{
				TargetPersonID: parentRes.PersonID,
				Relation:       command.RelativeParent,
				FamilyID:       &otherFam.ID,
				Person:         &command.CreatePersonInput{GivenName: "A", Surname: "B"},
			},
			want: command.ErrChildNotInFamily,
		},
		{
			name: "descendant linked as parent of grandparent (cycle)",
			in: command.AddRelativeInput{
				TargetPersonID:    grandparent.ID,
				Relation:          command.RelativeParent,
				ExistingPersonID:  &childRes.PersonID,
				ChildRelationType: "biological",
			},
			want: command.ErrCircularAncestry,
		},
		{
			name: "descendant linked as second parent on existing family (cycle)",
			in: command.AddRelativeInput{
				TargetPersonID:   parentRes.PersonID,
				Relation:         command.RelativeParent,
				ExistingPersonID: &childRes.PersonID,
			},
			want: command.ErrCircularAncestry,
		},
		{
			name: "ancestor linked as child of descendant without family_id (cycle)",
			in: command.AddRelativeInput{
				TargetPersonID:    childRes.PersonID,
				Relation:          command.RelativeChild,
				ExistingPersonID:  &grandparent.ID,
				ChildRelationType: "biological",
			},
			want: command.ErrCircularAncestry,
		},
		{
			name: "ancestor linked as child on existing partner family (cycle)",
			in: command.AddRelativeInput{
				TargetPersonID:    parentRes.PersonID,
				Relation:          command.RelativeChild,
				FamilyID:          &childRes.FamilyID,
				ExistingPersonID:  &grandparent.ID,
				ChildRelationType: "biological",
			},
			want: command.ErrCircularAncestry,
		},
		{
			name: "ancestor linked as sibling on existing parent family (cycle)",
			in: command.AddRelativeInput{
				TargetPersonID:    childRes.PersonID,
				Relation:          command.RelativeSibling,
				ExistingPersonID:  &grandparent.ID,
				ChildRelationType: "biological",
			},
			want: command.ErrCircularAncestry,
		},
		{
			name: "already-linked child linked again",
			in: command.AddRelativeInput{
				TargetPersonID:    otherFamPerson.ID,
				Relation:          command.RelativeChild,
				ExistingPersonID:  &childRes.PersonID,
				ChildRelationType: "biological",
			},
			want: command.ErrChildAlreadyLinked,
		},
		{
			name: "child attached to missing family_id",
			in: command.AddRelativeInput{
				TargetPersonID:    grandparent.ID,
				Relation:          command.RelativeChild,
				FamilyID:          &missingID,
				Person:            &command.CreatePersonInput{GivenName: "New", Surname: "Kid"},
				ChildRelationType: "biological",
			},
			want: command.ErrFamilyNotFound,
		},
		{
			name: "child attached to family where target is not a partner",
			in: command.AddRelativeInput{
				TargetPersonID:    grandparent.ID,
				Relation:          command.RelativeChild,
				FamilyID:          &otherFam.ID,
				Person:            &command.CreatePersonInput{GivenName: "New", Surname: "Kid"},
				ChildRelationType: "biological",
			},
			want: command.ErrInvalidFamilyInput,
		},
		{
			name: "missing child_relationship_type on child",
			in: command.AddRelativeInput{
				TargetPersonID: grandparent.ID,
				Relation:       command.RelativeChild,
				Person:         &command.CreatePersonInput{GivenName: "New", Surname: "Kid"},
			},
			want: command.ErrInvalidInput,
		},
		{
			name: "sibling with shared_parent when target already has parent family",
			in: command.AddRelativeInput{
				TargetPersonID:          childRes.PersonID,
				Relation:                command.RelativeSibling,
				Person:                  &command.CreatePersonInput{GivenName: "Sib", Surname: "Child"},
				ChildRelationType:       "biological",
				TargetChildRelationType: "biological",
				SharedParent:            &command.CreatePersonInput{GivenName: "Extra", Surname: "Parent"},
			},
			want: command.ErrTargetHasParentFamily,
		},
		{
			name: "sibling with empty shared_parent name",
			in: command.AddRelativeInput{
				TargetPersonID:          orphan.ID,
				Relation:                command.RelativeSibling,
				Person:                  &command.CreatePersonInput{GivenName: "Sib", Surname: "Orphan"},
				ChildRelationType:       "biological",
				TargetChildRelationType: "biological",
				SharedParent:            &command.CreatePersonInput{},
			},
			want: command.ErrInvalidInput,
		},
		{
			name: "sibling with shared_parent missing target_child_relationship_type",
			in: command.AddRelativeInput{
				TargetPersonID:    orphan.ID,
				Relation:          command.RelativeSibling,
				Person:            &command.CreatePersonInput{GivenName: "Sib", Surname: "Orphan"},
				ChildRelationType: "biological",
				SharedParent:      &command.CreatePersonInput{GivenName: "Pat", Surname: "Orphan"},
			},
			want: command.ErrInvalidInput,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := h.AddRelative(ctx, tc.in)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if got := eventCount(t, es); got != before {
				t.Fatalf("refused case %q appended %d events", tc.name, got-before)
			}
		})
	}

	// Branch isolation: AddRelative on a branch leaves mainline untouched.
	branch, err := h.CreateBranch(ctx, "hypothesis", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	branchRes, err := h.WithBranch(branch).AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID: grandparent.ID,
		Relation:       command.RelativePartner,
		Person:         &command.CreatePersonInput{GivenName: "Branch", Surname: "Partner"},
	})
	if err != nil {
		t.Fatalf("branch AddRelative: %v", err)
	}
	mainPerson, err := rs.GetPerson(ctx, domain.MainBranchID, branchRes.PersonID)
	if err != nil {
		t.Fatalf("GetPerson(main): %v", err)
	}
	if mainPerson != nil {
		t.Errorf("branch-created relative leaked onto mainline")
	}
	branchPerson, err := rs.GetPerson(ctx, domain.BranchID(branch.ID), branchRes.PersonID)
	if err != nil {
		t.Fatalf("GetPerson(branch): %v", err)
	}
	if branchPerson == nil {
		t.Errorf("branch-created relative missing on branch")
	}
}

func TestAddRelative_ConcurrentCyclePrevented(t *testing.T) {
	ctx := context.Background()

	runPair := func(t *testing.T, onBranch bool) {
		t.Helper()
		_, rs, base := newRelativeTestEnv()
		branchID := domain.MainBranchID
		w1, w2 := base, base
		if onBranch {
			branch, err := base.CreateBranch(ctx, "race-check", "")
			if err != nil {
				t.Fatalf("CreateBranch: %v", err)
			}
			branchID = domain.BranchID(branch.ID)
			w1 = base.WithBranch(branch)
			w2 = base.WithBranch(branch)
		}

		a := mustCreatePerson(t, w1, command.CreatePersonInput{GivenName: "Person", Surname: "Alpha"})
		b := mustCreatePerson(t, w2, command.CreatePersonInput{GivenName: "Person", Surname: "Beta"})

		// Race two handlers (separate WithBranch wrappers when onBranch) adding reciprocal parents:
		// A gets B as parent while B gets A as parent. Serialization across the branch must let
		// exactly one succeed and reject the other with ErrCircularAncestry.

		errs := make([]error, 2)
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)

		go func() {
			defer wg.Done()
			<-start
			_, errs[0] = w1.AddRelative(ctx, command.AddRelativeInput{
				TargetPersonID:    a.ID,
				Relation:          command.RelativeParent,
				ExistingPersonID:  &b.ID,
				ChildRelationType: "biological",
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errs[1] = w2.AddRelative(ctx, command.AddRelativeInput{
				TargetPersonID:    b.ID,
				Relation:          command.RelativeParent,
				ExistingPersonID:  &a.ID,
				ChildRelationType: "biological",
			})
		}()

		close(start)
		wg.Wait()

		var successes, cycles int
		for _, err := range errs {
			switch {
			case err == nil:
				successes++
			case errors.Is(err, command.ErrCircularAncestry):
				cycles++
			default:
				t.Fatalf("unexpected concurrent error: %v", err)
			}
		}
		if successes != 1 || cycles != 1 {
			t.Fatalf("concurrent outcomes: successes=%d cycles=%d (errs=%v), want 1 and 1", successes, cycles, errs)
		}

		famA, err := rs.GetChildFamily(ctx, branchID, a.ID)
		if err != nil {
			t.Fatalf("GetChildFamily(A): %v", err)
		}
		famB, err := rs.GetChildFamily(ctx, branchID, b.ID)
		if err != nil {
			t.Fatalf("GetChildFamily(B): %v", err)
		}
		if famA != nil && famB != nil {
			t.Fatalf("reciprocal parent families committed: famA=%+v famB=%+v", famA, famB)
		}
	}

	for range 10 {
		runPair(t, false)
		runPair(t, true)
	}
}

type failingChildReadStore struct {
	*memory.ReadModelStore
	failSavePerson       bool
	failChildLink        bool
	failProjectionMarker bool
}

func (s *failingChildReadStore) SavePerson(ctx context.Context, branchID domain.BranchID, p *repository.PersonReadModel) error {
	if s.failSavePerson {
		return errors.New("person projection failed")
	}
	return s.ReadModelStore.SavePerson(ctx, branchID, p)
}

func (s *failingChildReadStore) SaveFamilyChild(ctx context.Context, branchID domain.BranchID, fc *repository.FamilyChildReadModel) error {
	if s.failChildLink {
		return errors.New("child link projection failed")
	}
	return s.ReadModelStore.SaveFamilyChild(ctx, branchID, fc)
}

func (s *failingChildReadStore) RecordProjectionFailure(ctx context.Context, failure repository.ProjectionFailure) error {
	if s.failProjectionMarker {
		return errors.New("marker write failed")
	}
	return s.ReadModelStore.RecordProjectionFailure(ctx, failure)
}

func TestAddRelative_BlocksSubsequentAncestryWritesUntilProjectionRepair(t *testing.T) {
	ctx := context.Background()

	t.Run("persistent projection failure marker blocks until RebuildReadModel repairs state", func(t *testing.T) {
		es := memory.NewEventStore()
		rs := &failingChildReadStore{ReadModelStore: memory.NewReadModelStore(), failChildLink: true}
		bs := memory.NewBranchStore()
		ss := memory.NewSnapshotStore(es)
		h := command.NewHandlerWithBranches(es, rs, bs, ss)

		a := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Person", Surname: "Alpha"})
		b := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Person", Surname: "Beta"})
		branch, err := h.CreateBranch(ctx, "hypothesis", "")
		if err != nil {
			t.Fatalf("CreateBranch: %v", err)
		}

		// Commit B -> parent of A on the branch while SaveFamilyChild fails to project.
		// The event is durable, but the read model stays stale with a projection failure marker.
		if _, err := h.WithBranch(branch).AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID:    a.ID,
			Relation:          command.RelativeParent,
			ExistingPersonID:  &b.ID,
			ChildRelationType: "biological",
		}); err != nil {
			t.Fatalf("AddRelative with failing projection: %v", err)
		}

		// Subsequent reciprocal parent link on the same branch must be refused instead of validating against stale state.
		before := eventCount(t, es)
		_, err = h.WithBranch(branch).AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID:    b.ID,
			Relation:          command.RelativeParent,
			ExistingPersonID:  &a.ID,
			ChildRelationType: "biological",
		})
		if !errors.Is(err, command.ErrAncestryProjectionStale) {
			t.Fatalf("subsequent AddRelative err = %v, want ErrAncestryProjectionStale", err)
		}
		if got := eventCount(t, es); got != before {
			t.Fatalf("blocked AddRelative wrote %d events, want 0", got-before)
		}

		// LinkChild and partner-updating UpdateFamily on the stale branch are also blocked.
		soloFam, err := h.WithBranch(branch).AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID: a.ID,
			Relation:       command.RelativePartner,
			Person:         &command.CreatePersonInput{GivenName: "Spouse", Surname: "Alpha"},
		})
		if err != nil {
			t.Fatalf("AddRelative partner: %v", err)
		}
		c := mustCreatePerson(t, h.WithBranch(branch), command.CreatePersonInput{GivenName: "Person", Surname: "Gamma"})
		if _, err := h.WithBranch(branch).LinkChild(ctx, command.LinkChildInput{
			FamilyID:     soloFam.FamilyID,
			ChildID:      c.ID,
			RelationType: "biological",
		}); !errors.Is(err, command.ErrAncestryProjectionStale) {
			t.Fatalf("LinkChild on stale branch err = %v, want ErrAncestryProjectionStale", err)
		}

		// Mainline remains unaffected by a branch-only projection failure.
		mainChild := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Main", Surname: "Child"})
		if _, err := h.AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID:    mainChild.ID,
			Relation:          command.RelativeParent,
			ExistingPersonID:  &a.ID,
			ChildRelationType: "biological",
		}); err != nil {
			t.Fatalf("mainline AddRelative unexpectedly blocked by branch failure: %v", err)
		}

		// Once projection is repaired via RebuildReadModel, the branch sees the committed link and rejects the cycle properly.
		rs.failChildLink = false
		res, err := repository.RebuildReadModel(ctx, es, rs, bs, ss)
		if err != nil || res.Failed != 0 {
			t.Fatalf("RebuildReadModel = %+v, %v", res, err)
		}

		_, err = h.WithBranch(branch).AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID:    b.ID,
			Relation:          command.RelativeParent,
			ExistingPersonID:  &a.ID,
			ChildRelationType: "biological",
		})
		if !errors.Is(err, command.ErrCircularAncestry) {
			t.Fatalf("post-rebuild cycle check err = %v, want ErrCircularAncestry", err)
		}
	})

	t.Run("double fault when marker write also fails blocks via in-memory fallback", func(t *testing.T) {
		es := memory.NewEventStore()
		rs := &failingChildReadStore{
			ReadModelStore:       memory.NewReadModelStore(),
			failChildLink:        true,
			failProjectionMarker: true,
		}
		bs := memory.NewBranchStore()
		ss := memory.NewSnapshotStore(es)
		h := command.NewHandlerWithBranches(es, rs, bs, ss)

		a := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Person", Surname: "Alpha"})
		b := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Person", Surname: "Beta"})

		if _, err := h.AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID:    a.ID,
			Relation:          command.RelativeParent,
			ExistingPersonID:  &b.ID,
			ChildRelationType: "biological",
		}); err != nil {
			t.Fatalf("AddRelative: %v", err)
		}

		_, err := h.AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID:    b.ID,
			Relation:          command.RelativeParent,
			ExistingPersonID:  &a.ID,
			ChildRelationType: "biological",
		})
		if !errors.Is(err, command.ErrAncestryProjectionStale) {
			t.Fatalf("subsequent AddRelative after double fault err = %v, want ErrAncestryProjectionStale", err)
		}
	})

	t.Run("over 100 non-ancestry or unrelated-branch failures do not block, while ancestry failure beyond 100 does", func(t *testing.T) {
		es := memory.NewEventStore()
		rs := &failingChildReadStore{ReadModelStore: memory.NewReadModelStore()}
		bs := memory.NewBranchStore()
		ss := memory.NewSnapshotStore(es)
		h := command.NewHandlerWithBranches(es, rs, bs, ss)

		targetBranch, err := h.CreateBranch(ctx, "target-branch", "")
		if err != nil {
			t.Fatalf("CreateBranch target: %v", err)
		}
		otherBranch, err := h.CreateBranch(ctx, "other-branch", "")
		if err != nil {
			t.Fatalf("CreateBranch other: %v", err)
		}

		// Record >100 non-ancestry markers on targetBranch and mainline, plus >100 ancestry markers on otherBranch.
		for i := range 105 {
			if err := rs.RecordProjectionFailure(ctx, repository.ProjectionFailure{
				StreamID:  uuid.New(),
				BranchID:  domain.BranchID(targetBranch.ID),
				Version:   int64(i + 1),
				EventType: "NoteCreated",
				Error:     "non-ancestry",
			}); err != nil {
				t.Fatalf("RecordProjectionFailure NoteCreated: %v", err)
			}
			if err := rs.RecordProjectionFailure(ctx, repository.ProjectionFailure{
				StreamID:  uuid.New(),
				BranchID:  domain.BranchID(otherBranch.ID),
				Version:   int64(i + 1),
				EventType: "ChildLinkedToFamily",
				Error:     "unrelated branch ancestry",
			}); err != nil {
				t.Fatalf("RecordProjectionFailure other branch: %v", err)
			}
		}

		a := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Person", Surname: "Alpha"})
		p1 := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Person", Surname: "Parent1"})
		if _, err := h.WithBranch(targetBranch).AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID:    a.ID,
			Relation:          command.RelativeParent,
			ExistingPersonID:  &p1.ID,
			ChildRelationType: "biological",
		}); err != nil {
			t.Fatalf("targetBranch AddRelative unexpectedly blocked by >100 non-ancestry/unrelated markers: %v", err)
		}

		// Now inject an ancestry failure on targetBranch past entry #100 and confirm it IS detected.
		rs.failChildLink = true
		b := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Person", Surname: "Beta"})
		if _, err := h.WithBranch(targetBranch).AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID:    p1.ID,
			Relation:          command.RelativeParent,
			ExistingPersonID:  &b.ID,
			ChildRelationType: "biological",
		}); err != nil {
			t.Fatalf("AddRelative with late projection failure: %v", err)
		}

		if _, err := h.WithBranch(targetBranch).AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID:    b.ID,
			Relation:          command.RelativeParent,
			ExistingPersonID:  &p1.ID,
			ChildRelationType: "biological",
		}); !errors.Is(err, command.ErrAncestryProjectionStale) {
			t.Fatalf("ancestry failure beyond 100 markers err = %v, want ErrAncestryProjectionStale", err)
		}
	})
}

func TestAddRelative_ReturnsCommittedPerson(t *testing.T) {
	ctx := context.Background()

	t.Run("newly created relative survives SavePerson projection failure", func(t *testing.T) {
		es := memory.NewEventStore()
		rs := &failingChildReadStore{ReadModelStore: memory.NewReadModelStore()}
		bs := memory.NewBranchStore()
		ss := memory.NewSnapshotStore(es)
		h := command.NewHandlerWithBranches(es, rs, bs, ss)

		target := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Target", Surname: "Person"})
		rs.failSavePerson = true

		res, err := h.AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID: target.ID,
			Relation:       command.RelativePartner,
			Person: &command.CreatePersonInput{
				GivenName:  "Alice",
				Surname:    "Committed",
				Gender:     "female",
				BirthDate:  "12 APR 1985",
				BirthPlace: "Boston, MA",
			},
		})
		if err != nil {
			t.Fatalf("AddRelative failed: %v", err)
		}
		if res.Person.ID != res.PersonID {
			t.Errorf("res.Person.ID = %v, want %v", res.Person.ID, res.PersonID)
		}
		if res.Person.GivenName != "Alice" || res.Person.Surname != "Committed" || res.Person.Gender != domain.GenderFemale {
			t.Errorf("unexpected res.Person identity: %+v", res.Person)
		}
		if res.Person.BirthDateRaw != "12 APR 1985" || res.Person.BirthPlace != "Boston, MA" {
			t.Errorf("unexpected res.Person birth fields: raw=%q place=%q", res.Person.BirthDateRaw, res.Person.BirthPlace)
		}
		if res.Person.Version != 2 {
			t.Errorf("res.Person.Version = %d, want 2", res.Person.Version)
		}
		if !res.Person.LivingFacts().IsLiving(time.Now().AddDate(-110, 0, 0)) || res.Person.LivingRefDate == nil {
			t.Errorf("expected newly created 1985 person to evaluate as living")
		}
	})

	t.Run("existing relative preserves committed read model fields", func(t *testing.T) {
		es := memory.NewEventStore()
		rs := memory.NewReadModelStore()
		h := command.NewHandler(es, rs)

		target := mustCreatePerson(t, h, command.CreatePersonInput{GivenName: "Target", Surname: "One"})
		existing := mustCreatePerson(t, h, command.CreatePersonInput{
			GivenName: "Existing",
			Surname:   "Partner",
			DeathDate: "1990",
		})

		res, err := h.AddRelative(ctx, command.AddRelativeInput{
			TargetPersonID:   target.ID,
			Relation:         command.RelativePartner,
			ExistingPersonID: &existing.ID,
		})
		if err != nil {
			t.Fatalf("AddRelative failed: %v", err)
		}
		if res.Person.ID != existing.ID || res.Person.GivenName != "Existing" || res.Person.Version != existing.Version {
			t.Errorf("unexpected res.Person for existing relative: %+v", res.Person)
		}
		if !res.Person.DeathEvidence {
			t.Errorf("expected DeathEvidence = true for deceased existing relative")
		}
	})
}
