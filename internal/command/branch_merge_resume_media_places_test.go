package command_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// placedGroupGedcom links one OBJE under John's birth and Jane's residence,
// so a merge of Jane into John drops her item and carries its place.
const placedGroupGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @O1@ OBJE
1 FILE census.jpg
2 FORM jpg
2 TITL Census page
0 @I1@ INDI
1 NAME John /Doe/
1 BIRT
2 DATE 1900
2 OBJE @O1@
0 @I2@ INDI
1 NAME Jane /Doe/
1 RESI
2 PLAC Springfield
2 OBJE @O1@
0 TRLR
`

// A branch's person merge drops Jane's item and carries its place to John's.
// The merge is interrupted after the drop lands and before the carry does,
// and main then edits John's item, so the resume reports it pending.
// Resolving it to main would leave neither item holding the place, so the
// resume is refused, asking for John's item to be brought along; doing that
// lands the place (#2079).
func TestResumeMerge_LandedDropKeepsCarriedPlaces(t *testing.T) {
	ctx := context.Background()
	for failAt := 1; failAt <= 12; failAt++ {
		e := newEvidenceResume(t)
		if _, err := e.f.handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "p.ged", Reader: strings.NewReader(placedGroupGedcom)}); err != nil {
			t.Fatalf("ImportGedcom: %v", err)
		}
		persons, _, err := e.f.readStore.ListPersons(ctx, repository.DefaultListOptions())
		if err != nil {
			t.Fatalf("ListPersons: %v", err)
		}
		var john, jane repository.PersonReadModel
		for _, p := range persons {
			switch p.GivenName {
			case "John":
				john = p
			case "Jane":
				jane = p
			}
		}
		mediaOf := func(person uuid.UUID) repository.MediaReadModel {
			t.Helper()
			items, _, err := e.f.readStore.ListMediaForEntity(ctx, "person", person, repository.ListOptions{Limit: 10, BranchID: domain.MainBranchID})
			if err != nil || len(items) != 1 {
				t.Fatalf("media of %s = %+v, %v; want one item", person, items, err)
			}
			return items[0]
		}
		kept, dropped := mediaOf(john.ID), mediaOf(jane.ID)
		residence := dropped.Places()[0]

		branch, scoped := e.branch(t, "research")
		if _, err := scoped.MergePersons(ctx, command.MergePersonsInput{
			SurvivorID: john.ID, MergedID: jane.ID, SurvivorVersion: john.Version, MergedVersion: jane.Version,
		}); err != nil {
			t.Fatalf("MergePersons on the branch: %v", err)
		}
		e.faulty.armed, e.faulty.failAt, e.faulty.mainAppends = true, failAt, 0
		_, err = e.f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID})
		e.faulty.armed = false
		if err == nil {
			t.Fatal("no interruption left the drop on main without the carry")
		}
		if e.media(t, domain.MainBranchID, dropped.ID) != nil {
			continue // the drop has not landed yet
		}
		if !errors.Is(err, command.ErrMergePartiallyApplied) {
			t.Fatalf("MergeBranch error = %v, want ErrMergePartiallyApplied", err)
		}
		if slices.ContainsFunc(e.media(t, domain.MainBranchID, kept.ID).Places(), residence.Equal) {
			t.Fatal("the carry landed with the drop; no interruption separates them")
		}

		e.retitleMedia(t, e.f.handler, domain.MainBranchID, kept.ID, "Census page, 1910")
		res, err := e.f.handler.ResumeMerge(ctx, command.ResumeMergeInput{BranchID: branch.ID})
		if !errors.Is(err, command.ErrMergeResumeNeedsResolution) || res == nil || !slices.Contains(res.PendingStreamIDs, kept.ID) {
			t.Fatalf("ResumeMerge = %+v, %v; want %s pending", res, err, kept.ID)
		}
		_, err = e.f.handler.ResumeMerge(ctx, command.ResumeMergeInput{
			BranchID: branch.ID, Resolutions: map[uuid.UUID]command.MergeResolution{kept.ID: command.ResolveMain},
		})
		var blocked *command.MergeBlockedError
		if !errors.As(err, &blocked) || len(blocked.Blockers) != 1 {
			t.Fatalf("ResumeMerge with %s to main = %v, want one blocker", kept.ID, err)
		}
		if b := blocked.Blockers[0]; b.Kind != command.BlockerDroppedMediaLosesPlaces || b.StreamID != dropped.ID ||
			b.ReferencedID != kept.ID || b.SuggestedResolution != command.FixIncludeReferenced {
			t.Errorf("blocker = %+v, want the landed drop of %s naming %s, fixed by including it", b, dropped.ID, kept.ID)
		}

		e.resume(t, branch.ID, map[uuid.UUID]command.MergeResolution{kept.ID: command.ResolveBranch})
		if !slices.ContainsFunc(e.media(t, domain.MainBranchID, kept.ID).Places(), residence.Equal) {
			t.Errorf("John's item on main has places %+v, want Jane's residence %+v", e.media(t, domain.MainBranchID, kept.ID).Places(), residence)
		}
		return
	}
	t.Fatal("no interruption point lands the drop before the carry")
}
