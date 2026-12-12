package command_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// twoOwnerMediaGedcom has one OBJE record linked from two persons, so the
// import makes a media group of two items (#1478).
const twoOwnerMediaGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/wedding.jpg
2 FORM image/jpeg
3 MEDI PHOTO
2 TITL Wedding
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
0 @I2@ INDI
1 NAME Mary /Doe/
1 OBJE @M1@
0 TRLR
`

// mediaGroupFixture is a main with a two-item media group and a branch forked
// after the import.
type mediaGroupFixture struct {
	f      *branchFixture
	branch *domain.Branch
	first  uuid.UUID
	second uuid.UUID
}

func newMediaGroupFixture(t *testing.T) mediaGroupFixture {
	t.Helper()
	ctx := context.Background()
	f := newBranchFixture()
	if _, err := f.handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(twoOwnerMediaGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	persons, _, err := f.readStore.ListPersons(ctx, repository.DefaultListOptions())
	if err != nil || len(persons) != 2 {
		t.Fatalf("ListPersons = %d, %v; want 2", len(persons), err)
	}
	var ids []uuid.UUID
	var group *uuid.UUID
	for _, p := range persons {
		media, _, err := f.readStore.ListMediaForEntity(ctx, "person", p.ID, repository.DefaultListOptions())
		if err != nil || len(media) != 1 || media[0].GroupID == nil {
			t.Fatalf("media of %s = %+v, %v; want one grouped item", p.ID, media, err)
		}
		if group != nil && *group != *media[0].GroupID {
			t.Fatalf("the two copies are in different groups")
		}
		group = media[0].GroupID
		ids = append(ids, media[0].ID)
	}
	branch, err := f.handler.CreateBranch(ctx, "privacy-theory", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	return mediaGroupFixture{f: f, branch: branch, first: ids[0], second: ids[1]}
}

func (m mediaGroupFixture) media(t *testing.T, branchID domain.BranchID, id uuid.UUID) *repository.MediaReadModel {
	t.Helper()
	got, err := m.f.readStore.GetMedia(context.Background(), branchID, id)
	if err != nil || got == nil {
		t.Fatalf("GetMedia(%s) = %v, %v", id, got, err)
	}
	return got
}

// markFirstPrivateOnBranch marks the first copy private on the branch, which
// marks the whole group there.
func (m mediaGroupFixture) markFirstPrivateOnBranch(t *testing.T) {
	t.Helper()
	branchID := domain.BranchID(m.branch.ID)
	private := true
	item := m.media(t, branchID, m.first)
	if _, err := m.f.handler.WithBranch(m.branch).UpdateMedia(context.Background(), command.UpdateMediaInput{ID: m.first, Private: &private, Version: item.Version}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	if !m.media(t, branchID, m.second).Restriction.IsPrivate() {
		t.Fatal("marking one copy on the branch did not mark the other")
	}
}

func (m mediaGroupFixture) assertMainMarks(t *testing.T, want bool) {
	t.Helper()
	for _, id := range []uuid.UUID{m.first, m.second} {
		if got := m.media(t, domain.MainBranchID, id).Restriction.IsPrivate(); got != want {
			t.Errorf("main media %s private = %v, want %v", id, got, want)
		}
	}
}

// A branch marks a grouped photo private; the merge resolves the second copy
// to main. Replaying the mark on the first copy only would leave the photo
// public through the second, so the merge is refused, naming both copies, and
// main is unchanged (#1676).
func TestMergeBranch_MediaGroupPrivateMarkSplitIsRefused(t *testing.T) {
	m := newMediaGroupFixture(t)
	ctx := context.Background()
	m.markFirstPrivateOnBranch(t)
	resolutions := map[uuid.UUID]command.MergeResolution{m.second: command.ResolveMain}

	_, err := m.f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: m.branch.ID, Resolutions: resolutions})
	var blocked *command.MergeBlockedError
	if !errors.As(err, &blocked) {
		t.Fatalf("MergeBranch error = %v, want a MergeBlockedError", err)
	}
	if len(blocked.Blockers) != 1 {
		t.Fatalf("blockers = %+v, want one", blocked.Blockers)
	}
	b := blocked.Blockers[0]
	if b.Kind != command.BlockerMediaGroupSplitsPrivate || b.StreamID != m.first || b.ReferencedID != m.second {
		t.Errorf("blocker = %+v, want %s on %s against %s", b, command.BlockerMediaGroupSplitsPrivate, m.first, m.second)
	}
	// Both copies are titled "Wedding", so each is named with its owner.
	names := map[string]bool{b.EntityName: true, b.ReferencedName: true}
	if b.EntityType != "media" || b.ReferencedType != "media" || !names["Wedding (John Doe)"] || !names["Wedding (Mary Doe)"] {
		t.Errorf("blocker names = %s %q / %s %q, want both media \"Wedding\", one for each owner", b.EntityType, b.EntityName, b.ReferencedType, b.ReferencedName)
	}
	if b.SuggestedResolution != command.FixIncludeReferenced {
		t.Errorf("suggested fix = %s, want %s", b.SuggestedResolution, command.FixIncludeReferenced)
	}
	after, err := m.f.branchStore.Get(ctx, m.branch.ID)
	if err != nil || after.Status != domain.BranchStatusActive {
		t.Errorf("branch = %+v, %v; want still active", after, err)
	}
	m.assertMainMarks(t, false)

	// The precheck reports the same blocker, and its fix clears it.
	pre, err := m.f.handler.PrecheckMerge(ctx, command.PrecheckMergeInput{BranchID: m.branch.ID, Resolutions: resolutions})
	if err != nil || len(pre) != 1 || pre[0].Kind != command.BlockerMediaGroupSplitsPrivate {
		t.Fatalf("PrecheckMerge = %+v, %v; want the split blocker", pre, err)
	}
	resolutions[m.second] = command.ResolveBranch
	if pre, err := m.f.handler.PrecheckMerge(ctx, command.PrecheckMergeInput{BranchID: m.branch.ID, Resolutions: resolutions}); err != nil || len(pre) != 0 {
		t.Errorf("PrecheckMerge with the fix = %+v, %v; want no blockers", pre, err)
	}
}

// Leaving out the copy that carries the mark instead is refused too: the
// second copy's replay would still mark it alone.
func TestMergeBranch_MediaGroupPrivateMarkSplitEitherWayIsRefused(t *testing.T) {
	m := newMediaGroupFixture(t)
	m.markFirstPrivateOnBranch(t)

	_, err := m.f.handler.MergeBranch(context.Background(), command.MergeBranchInput{
		BranchID: m.branch.ID, Resolutions: map[uuid.UUID]command.MergeResolution{m.first: command.ResolveMain},
	})
	var blocked *command.MergeBlockedError
	if !errors.As(err, &blocked) || len(blocked.Blockers) != 1 || blocked.Blockers[0].StreamID != m.second || blocked.Blockers[0].ReferencedID != m.first {
		t.Fatalf("MergeBranch error = %v, want the second copy blocked against the first", err)
	}
	m.assertMainMarks(t, false)
}

// The same branch merged with both copies replayed marks both private on main.
func TestMergeBranch_MediaGroupPrivateMarkWholeMerges(t *testing.T) {
	m := newMediaGroupFixture(t)
	m.markFirstPrivateOnBranch(t)

	_, err := m.f.handler.MergeBranch(context.Background(), command.MergeBranchInput{
		BranchID: m.branch.ID,
		Resolutions: map[uuid.UUID]command.MergeResolution{
			m.first: command.ResolveBranch, m.second: command.ResolveBranch,
		},
	})
	if err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	m.assertMainMarks(t, true)
}

// A merge that changes no private mark of a grouped item — a title edit,
// which the branch gives every copy (#1868) — is not refused.
func TestMergeBranch_MediaGroupTitleEditMerges(t *testing.T) {
	m := newMediaGroupFixture(t)
	ctx := context.Background()
	branchID := domain.BranchID(m.branch.ID)
	title := "Wedding day"
	item := m.media(t, branchID, m.first)
	if _, err := m.f.handler.WithBranch(m.branch).UpdateMedia(ctx, command.UpdateMediaInput{ID: m.first, Title: &title, Version: item.Version}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}

	if _, err := m.f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: m.branch.ID}); err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	for _, id := range []uuid.UUID{m.first, m.second} {
		if got := m.media(t, domain.MainBranchID, id).Title; got != title {
			t.Errorf("main media %s title = %q, want %q", id, got, title)
		}
	}
	m.assertMainMarks(t, false)
}

// A branch retitles one copy of a group while main retitles the other. Each
// edit reaches every copy (#1868), so the merge reports conflicts and does not
// silently overwrite main's title, and main is unchanged.
func TestMergeBranch_MediaGroupTitleEditsOnBothSidesConflict(t *testing.T) {
	m := newMediaGroupFixture(t)
	ctx := context.Background()
	branchID := domain.BranchID(m.branch.ID)
	branchTitle, mainTitle := "Wedding day", "Wedding, 1923"
	item := m.media(t, branchID, m.first)
	if _, err := m.f.handler.WithBranch(m.branch).UpdateMedia(ctx, command.UpdateMediaInput{ID: m.first, Title: &branchTitle, Version: item.Version}); err != nil {
		t.Fatalf("UpdateMedia on the branch: %v", err)
	}
	item = m.media(t, domain.MainBranchID, m.second)
	if _, err := m.f.handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: m.second, Title: &mainTitle, Version: item.Version}); err != nil {
		t.Fatalf("UpdateMedia on main: %v", err)
	}

	_, err := m.f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: m.branch.ID})
	if !errors.Is(err, command.ErrMergeConflicts) {
		t.Fatalf("MergeBranch error = %v, want ErrMergeConflicts", err)
	}
	for _, id := range []uuid.UUID{m.first, m.second} {
		if got := m.media(t, domain.MainBranchID, id).Title; got != mainTitle {
			t.Errorf("main media %s title = %q, want main's %q kept", id, got, mainTitle)
		}
	}
}

// A branch that marks a group private and deletes one copy merges: the copy
// it deletes will not be on main to stay public.
func TestMergeBranch_MediaGroupPrivateMarkWithDeletedCopyMerges(t *testing.T) {
	m := newMediaGroupFixture(t)
	ctx := context.Background()
	m.markFirstPrivateOnBranch(t)
	branchID := domain.BranchID(m.branch.ID)
	second := m.media(t, branchID, m.second)
	if err := m.f.handler.WithBranch(m.branch).DeleteMedia(ctx, m.second, second.Version, "duplicate"); err != nil {
		t.Fatalf("DeleteMedia: %v", err)
	}

	if _, err := m.f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: m.branch.ID}); err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	if !m.media(t, domain.MainBranchID, m.first).Restriction.IsPrivate() {
		t.Error("main's remaining copy is not private")
	}
}

// A merge marking a grouped photo private is interrupted after one copy's
// mark lands. Main then edits the other copy, so the resume reports it
// pending; resolving it to main would leave the photo public through that
// copy, so the resume is refused the way MergeBranch is (#1676).
func TestResumeMerge_MediaGroupPrivateMarkSplitIsRefused(t *testing.T) {
	e := newEvidenceResume(t)
	ctx := context.Background()
	if _, err := e.f.handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(twoOwnerMediaGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	all, err := e.f.readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(all) != 2 {
		t.Fatalf("ListMedia = %d, %v; want the group's two copies", len(all), err)
	}
	branch, scoped := e.branch(t, "privacy-theory")
	scope := domain.BranchID(branch.ID)
	private := true
	first := e.media(t, scope, all[0].ID)
	if _, err := scoped.UpdateMedia(ctx, command.UpdateMediaInput{ID: first.ID, Private: &private, Version: first.Version}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}

	e.interrupt(t, branch, 2)
	var landed, rest uuid.UUID
	for _, item := range all {
		if e.media(t, domain.MainBranchID, item.ID).Restriction.IsPrivate() {
			landed = item.ID
		} else {
			rest = item.ID
		}
	}
	if landed == uuid.Nil || rest == uuid.Nil {
		t.Fatalf("after the interruption landed = %s, rest = %s; want one copy marked on main", landed, rest)
	}
	e.retitleMedia(t, e.f.handler, domain.MainBranchID, rest, "Wedding, 1901")

	res, err := e.f.handler.ResumeMerge(ctx, command.ResumeMergeInput{BranchID: branch.ID})
	if !errors.Is(err, command.ErrMergeResumeNeedsResolution) || res == nil || len(res.PendingStreamIDs) != 1 || res.PendingStreamIDs[0] != rest {
		t.Fatalf("ResumeMerge = %+v, %v; want %s pending", res, err, rest)
	}
	_, err = e.f.handler.ResumeMerge(ctx, command.ResumeMergeInput{
		BranchID: branch.ID, Resolutions: map[uuid.UUID]command.MergeResolution{rest: command.ResolveMain},
	})
	var blocked *command.MergeBlockedError
	if !errors.As(err, &blocked) || len(blocked.Blockers) != 1 {
		t.Fatalf("ResumeMerge with %s to main = %v, want one blocker", rest, err)
	}
	if b := blocked.Blockers[0]; b.Kind != command.BlockerMediaGroupSplitsPrivate || b.StreamID != landed || b.ReferencedID != rest {
		t.Errorf("blocker = %+v, want %s on %s against %s", b, command.BlockerMediaGroupSplitsPrivate, landed, rest)
	}
	if e.media(t, domain.MainBranchID, rest).Restriction.IsPrivate() {
		t.Error("the refused resume marked the other copy")
	}

	e.resume(t, branch.ID, map[uuid.UUID]command.MergeResolution{rest: command.ResolveBranch})
	for _, id := range []uuid.UUID{landed, rest} {
		if !e.media(t, domain.MainBranchID, id).Restriction.IsPrivate() {
			t.Errorf("main media %s is not private after the resume", id)
		}
	}
}

// A merge clearing a private group's mark is interrupted after one copy's
// change lands, and main then marks that copy private again, which leaves
// the other copy's stream untouched. Resuming would replay the other copy's
// change alone and show the photo through it, so the resume is refused: the
// landed copy is judged by main's current mark, not the branch's (#1676).
func TestResumeMerge_MediaGroupLandedCopyMarkedAgainOnMainIsRefused(t *testing.T) {
	e := newEvidenceResume(t)
	ctx := context.Background()
	if _, err := e.f.handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(twoOwnerMediaGedcom)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	all, err := e.f.readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(all) != 2 {
		t.Fatalf("ListMedia = %d, %v; want the group's two copies", len(all), err)
	}
	private, public := true, false
	setMark := func(h *command.Handler, scope domain.BranchID, id uuid.UUID, mark *bool) {
		t.Helper()
		item := e.media(t, scope, id)
		if _, err := h.UpdateMedia(ctx, command.UpdateMediaInput{ID: id, Private: mark, Version: item.Version}); err != nil {
			t.Fatalf("UpdateMedia(%s): %v", id, err)
		}
	}
	setMark(e.f.handler, domain.MainBranchID, all[0].ID, &private)
	branch, scoped := e.branch(t, "privacy-theory")
	setMark(scoped, domain.BranchID(branch.ID), all[0].ID, &public)

	e.interrupt(t, branch, 2)
	var landed, rest uuid.UUID
	for _, item := range all {
		if e.media(t, domain.MainBranchID, item.ID).Restriction.IsPrivate() {
			rest = item.ID
		} else {
			landed = item.ID
		}
	}
	if landed == uuid.Nil || rest == uuid.Nil {
		t.Fatalf("after the interruption landed = %s, rest = %s; want one copy cleared on main", landed, rest)
	}
	setMark(e.f.handler, domain.MainBranchID, landed, &private)

	_, err = e.f.handler.ResumeMerge(ctx, command.ResumeMergeInput{BranchID: branch.ID})
	var blocked *command.MergeBlockedError
	if !errors.As(err, &blocked) || len(blocked.Blockers) != 1 {
		t.Fatalf("ResumeMerge = %v, want one blocker", err)
	}
	if b := blocked.Blockers[0]; b.Kind != command.BlockerMediaGroupSplitsPrivate || b.StreamID != rest || b.ReferencedID != landed {
		t.Errorf("blocker = %+v, want %s on %s against %s", b, command.BlockerMediaGroupSplitsPrivate, rest, landed)
	}
	if !e.media(t, domain.MainBranchID, rest).Restriction.IsPrivate() {
		t.Error("the refused resume cleared the other copy")
	}
}

// A branch marks a group private and deletes the first copy's owner; the
// merge resolves the second copy to main. The first copy goes with its owner,
// so only the public second copy is left and nothing is split: the merge
// goes through.
func TestMergeBranch_MediaGroupChangeOnCopyRemovedWithOwnerMerges(t *testing.T) {
	m := newMediaGroupFixture(t)
	ctx := context.Background()
	m.markFirstPrivateOnBranch(t)
	m.deleteOwnerOnBranch(t, m.first)

	_, err := m.f.handler.MergeBranch(ctx, command.MergeBranchInput{
		BranchID: m.branch.ID, Resolutions: map[uuid.UUID]command.MergeResolution{m.second: command.ResolveMain},
	})
	if err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	if m.media(t, domain.MainBranchID, m.second).Restriction.IsPrivate() {
		t.Error("main's remaining copy is private; it was resolved to main")
	}
}

// A branch marks a group private, merges the first copy's owner into an
// unrelated person, and deletes that person; the merge resolves the second
// copy to main. The replay hands the first copy to the survivor and its
// delete removes it, so only the public second copy is left: nothing is
// split and the merge goes through.
func TestMergeBranch_MediaGroupCopyRemovedWithMergedOwnerMerges(t *testing.T) {
	m := newMediaGroupFixture(t)
	ctx := context.Background()
	survivor, err := m.f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Jon", Surname: "Doe"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}
	branch, err := m.f.handler.CreateBranch(ctx, "merged-owner", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	m.branch = branch
	m.markFirstPrivateOnBranch(t)
	branchID := domain.BranchID(branch.ID)
	onBranch := m.f.handler.WithBranch(branch)
	owner := m.media(t, domain.MainBranchID, m.first).EntityID
	merged, err := m.f.readStore.GetPerson(ctx, branchID, owner)
	if err != nil || merged == nil {
		t.Fatalf("GetPerson(%s) = %v, %v", owner, merged, err)
	}
	if _, err := onBranch.MergePersons(ctx, command.MergePersonsInput{
		SurvivorID: survivor.ID, MergedID: owner, SurvivorVersion: survivor.Version, MergedVersion: merged.Version,
	}); err != nil {
		t.Fatalf("branch MergePersons: %v", err)
	}
	s, err := m.f.readStore.GetPerson(ctx, branchID, survivor.ID)
	if err != nil || s == nil {
		t.Fatalf("GetPerson(%s) = %v, %v", survivor.ID, s, err)
	}
	if err := onBranch.DeletePerson(ctx, command.DeletePersonInput{ID: survivor.ID, Version: s.Version, Reason: "duplicate"}); err != nil {
		t.Fatalf("branch DeletePerson: %v", err)
	}

	_, err = m.f.handler.MergeBranch(ctx, command.MergeBranchInput{
		BranchID: branch.ID, Resolutions: map[uuid.UUID]command.MergeResolution{m.second: command.ResolveMain},
	})
	if err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	if got, err := m.f.readStore.GetMedia(ctx, domain.MainBranchID, m.first); err != nil || got != nil {
		t.Errorf("main's first copy = %+v, %v; want it removed with the survivor", got, err)
	}
	if m.media(t, domain.MainBranchID, m.second).Restriction.IsPrivate() {
		t.Error("main's remaining copy is private; it was resolved to main")
	}
}

// deleteOwnerOnBranch deletes the person a media copy belongs to on the
// branch, which removes the copy there without a MediaDeleted.
func (m mediaGroupFixture) deleteOwnerOnBranch(t *testing.T, mediaID uuid.UUID) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	branchID := domain.BranchID(m.branch.ID)
	owner := m.media(t, domain.MainBranchID, mediaID).EntityID
	p, err := m.f.readStore.GetPerson(ctx, branchID, owner)
	if err != nil || p == nil {
		t.Fatalf("GetPerson(%s) = %v, %v", owner, p, err)
	}
	if err := m.f.handler.WithBranch(m.branch).DeletePerson(ctx, command.DeletePersonInput{ID: owner, Version: p.Version, Reason: "duplicate"}); err != nil {
		t.Fatalf("branch DeletePerson: %v", err)
	}
	return owner
}

// The branch marks the group private, then deletes the first copy's owner,
// which leaves the first copy with no row on the branch. Keeping that owner
// and the second copy as main has them would still replay the mark onto
// main's first copy alone, so the merge is refused.
func TestMergeBranch_MediaGroupSplitWithCopyGoneOnBranchIsRefused(t *testing.T) {
	m := newMediaGroupFixture(t)
	m.markFirstPrivateOnBranch(t)
	owner := m.deleteOwnerOnBranch(t, m.first)
	resolutions := map[uuid.UUID]command.MergeResolution{owner: command.ResolveMain, m.second: command.ResolveMain}

	_, err := m.f.handler.MergeBranch(context.Background(), command.MergeBranchInput{BranchID: m.branch.ID, Resolutions: resolutions})
	var blocked *command.MergeBlockedError
	if !errors.As(err, &blocked) {
		t.Fatalf("MergeBranch error = %v, want a MergeBlockedError", err)
	}
	found := false
	for _, b := range blocked.Blockers {
		found = found || b.Kind == command.BlockerMediaGroupSplitsPrivate && b.StreamID == m.first && b.ReferencedID == m.second
	}
	if !found {
		t.Errorf("blockers = %+v, want the split of %s against %s", blocked.Blockers, m.first, m.second)
	}
	m.assertMainMarks(t, false)
}

// The branch marks the group private and deletes the second copy's owner.
// Replaying that delete removes the second copy from main, so leaving its
// own stream out does not split the group: the merge goes through.
func TestMergeBranch_MediaGroupCopyRemovedWithOwnerMerges(t *testing.T) {
	m := newMediaGroupFixture(t)
	m.markFirstPrivateOnBranch(t)
	m.deleteOwnerOnBranch(t, m.second)
	resolutions := map[uuid.UUID]command.MergeResolution{m.second: command.ResolveMain}

	if _, err := m.f.handler.MergeBranch(context.Background(), command.MergeBranchInput{BranchID: m.branch.ID, Resolutions: resolutions}); err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	if !m.media(t, domain.MainBranchID, m.first).Restriction.IsPrivate() {
		t.Error("main's first copy is not private")
	}
	if got, err := m.f.readStore.GetMedia(context.Background(), domain.MainBranchID, m.second); err != nil || got != nil {
		t.Errorf("main's second copy = %+v, %v; want it removed with its owner", got, err)
	}
}
