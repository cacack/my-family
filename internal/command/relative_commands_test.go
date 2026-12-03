package command_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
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

func TestAddRelative_ParentFlowAndSlotLimit(t *testing.T) {
	es, rs, h := newRelativeTestEnv()
	ctx := context.Background()

	child, err := h.CreatePerson(ctx, command.CreatePersonInput{GivenName: "David", Surname: "Hooey", Gender: "male"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}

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

	fam, err := rs.GetFamily(ctx, domain.MainBranchID, fatherRes.FamilyID)
	if err != nil || fam == nil {
		t.Fatalf("GetFamily: %v, %v", fam, err)
	}
	if fam.RelationshipType != domain.RelationUnknown {
		t.Errorf("family RelationshipType = %q, want %q", fam.RelationshipType, domain.RelationUnknown)
	}
	children, err := rs.GetFamilyChildren(ctx, domain.MainBranchID, fam.ID)
	if err != nil || len(children) != 1 {
		t.Fatalf("GetFamilyChildren: %v, len=%d", err, len(children))
	}
	if children[0].RelationshipType != domain.ChildAdopted {
		t.Errorf("child RelationshipType = %q, want %q", children[0].RelationshipType, domain.ChildAdopted)
	}

	// Second parent fills the remaining partner slot on the same family.
	motherRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID: child.ID,
		Relation:       command.RelativeParent,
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
}

func TestAddRelative_PartnerChildAndSibling(t *testing.T) {
	es, rs, h := newRelativeTestEnv()
	ctx := context.Background()

	focus, err := h.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Alex", Surname: "Rivera", Gender: "male"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}

	// Partner with omitted relationship_type defaults to unknown.
	partnerRes, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID: focus.ID,
		Relation:       command.RelativePartner,
		Person:         &command.CreatePersonInput{GivenName: "Sam", Surname: "Lee", Gender: "female"},
	})
	if err != nil {
		t.Fatalf("AddRelative partner: %v", err)
	}
	partnerFam, _ := rs.GetFamily(ctx, domain.MainBranchID, partnerRes.FamilyID)
	if partnerFam.RelationshipType != domain.RelationUnknown {
		t.Errorf("partner family RelationshipType = %q, want unknown", partnerFam.RelationshipType)
	}

	// Child attached to existing partner family.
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

	// Sibling with shared_parent creates parent + family (unknown) + links both children.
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
	sibFam, _ := rs.GetFamily(ctx, domain.MainBranchID, sibRes.FamilyID)
	if sibFam.RelationshipType != domain.RelationUnknown {
		t.Errorf("sibling family RelationshipType = %q, want unknown", sibFam.RelationshipType)
	}

	// Adding a second sibling reuses the now-existing parent family.
	sib2Res, err := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:    focus.ID,
		Relation:          command.RelativeSibling,
		Person:            &command.CreatePersonInput{GivenName: "Taylor", Surname: "Rivera"},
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

	grandparent, _ := h.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Grand", Surname: "Parent", Gender: "male"})
	parentRes, _ := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:    grandparent.ID,
		Relation:          command.RelativeChild,
		Person:            &command.CreatePersonInput{GivenName: "Mid", Surname: "Parent", Gender: "female"},
		ChildRelationType: "biological",
	})
	childRes, _ := h.AddRelative(ctx, command.AddRelativeInput{
		TargetPersonID:    parentRes.PersonID,
		Relation:          command.RelativeChild,
		Person:            &command.CreatePersonInput{GivenName: "Young", Surname: "Child", Gender: "male"},
		ChildRelationType: "biological",
	})
	otherFamPerson, _ := h.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Unrelated", Surname: "Adult"})
	otherFam, _ := h.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &otherFamPerson.ID})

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
			name: "ancestor linked as child of descendant (cycle)",
			in: command.AddRelativeInput{
				TargetPersonID:    childRes.PersonID,
				Relation:          command.RelativeChild,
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
	if mainPerson, _ := rs.GetPerson(ctx, domain.MainBranchID, branchRes.PersonID); mainPerson != nil {
		t.Errorf("branch-created relative leaked onto mainline")
	}
	if branchPerson, _ := rs.GetPerson(ctx, domain.BranchID(branch.ID), branchRes.PersonID); branchPerson == nil {
		t.Errorf("branch-created relative missing on branch")
	}
}
