package query_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// revertScenario is a tree whose merges are written by the commands.
type revertScenario struct {
	t        *testing.T
	ctx      context.Context
	branches *query.BranchService
	history  *query.HistoryService
	h        *command.Handler
}

func newRevertScenario(t *testing.T) *revertScenario {
	events, read, branches := memory.NewEventStore(), memory.NewReadModelStore(), memory.NewBranchStore()
	history := query.NewHistoryService(events, read)
	return &revertScenario{
		t: t, ctx: context.Background(), history: history,
		branches: query.NewBranchService(branches, events, history),
		h:        command.NewHandlerWithBranches(events, read, branches, memory.NewSnapshotStore(events)),
	}
}

func (s *revertScenario) person(h *command.Handler, given string) *command.CreatePersonResult {
	s.t.Helper()
	res, err := h.CreatePerson(s.ctx, command.CreatePersonInput{GivenName: given, Surname: "Sample", BirthPlace: "York"})
	require.NoError(s.t, err)
	return res
}

func (s *revertScenario) branch(name string) *domain.Branch {
	s.t.Helper()
	b, err := s.h.CreateBranch(s.ctx, name, "")
	require.NoError(s.t, err)
	return b
}

func (s *revertScenario) mergeAndRevert(b *domain.Branch) {
	s.t.Helper()
	_, err := s.h.MergeBranch(s.ctx, command.MergeBranchInput{BranchID: b.ID})
	require.NoError(s.t, err)
	_, err = s.h.RevertMerge(s.ctx, command.RevertMergeInput{BranchID: b.ID, Reason: "Another parish"})
	require.NoError(s.t, err)
}

func (s *revertScenario) compare(b *domain.Branch) *query.BranchComparisonResult {
	s.t.Helper()
	c, err := s.branches.CompareBranch(s.ctx, b.ID)
	require.NoError(s.t, err)
	return c
}

// TestCompareBranch_AfterARevertedMerge (#842): a branch forked before a merge
// that edited and then deleted a person is compared against the values the
// revert restored, and neither the revert nor what it wrote counts among the
// reverted branch's changes.
func TestCompareBranch_AfterARevertedMerge(t *testing.T) {
	s := newRevertScenario(t)
	ada := s.person(s.h, "Ada")
	open := s.branch("still open")
	_, err := s.h.WithBranch(open).UpdatePerson(s.ctx, command.UpdatePersonInput{ID: ada.ID, BirthPlace: command.Set("Leeds"), Version: ada.Version})
	require.NoError(t, err)

	merged := s.branch("reverted")
	onMerged := s.h.WithBranch(merged)
	res, err := onMerged.UpdatePerson(s.ctx, command.UpdatePersonInput{ID: ada.ID, BirthPlace: command.Set("Hull"), Version: ada.Version})
	require.NoError(t, err)
	require.NoError(t, onMerged.DeletePerson(s.ctx, command.DeletePersonInput{ID: ada.ID, Version: res.Version}))
	own := s.compare(merged)
	s.mergeAndRevert(merged)

	c := s.compare(open)
	require.Len(t, c.Conflicts, 1)
	conflict := c.Conflicts[0]
	assert.Equal(t, query.ConflictEditEdit, conflict.Kind, "main has her again")
	require.Len(t, conflict.FieldValues, 1)
	require.NotNil(t, conflict.FieldValues[0].MainValue)
	assert.Equal(t, "York", *conflict.FieldValues[0].MainValue, "main's value is the one restored")

	after := s.compare(merged)
	assert.Equal(t, own.BranchChanges, after.BranchChanges)
	assert.Empty(t, after.MainChanges)
	require.NotNil(t, after.MergeRecord)
	assert.NotNil(t, after.MergeRecord.RevertedAt)
	assert.Equal(t, "Another parish", after.MergeRecord.RevertReason)
}

// TestCompareBranch_RevertedNameKeepsGedcomValue: a revert puts an imported
// name back with its GEDCOM value, which an edit never carries. A branch that
// holds the same name does not conflict with it.
func TestCompareBranch_RevertedNameKeepsGedcomValue(t *testing.T) {
	events, read, branches := memory.NewEventStore(), memory.NewReadModelStore(), memory.NewBranchStore()
	history := query.NewHistoryService(events, read)
	s := &revertScenario{
		t: t, ctx: context.Background(), history: history,
		branches: query.NewBranchService(branches, events, history),
		h:        command.NewHandlerWithBranches(events, read, branches, memory.NewSnapshotStore(events)),
	}
	_, err := s.h.ImportGedcom(s.ctx, command.ImportGedcomInput{Filename: "a.ged", Reader: strings.NewReader(
		"0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ada  /Sample/\n2 GIVN Ada\n2 SURN Sample\n0 TRLR\n")})
	require.NoError(t, err)
	people, _, err := read.ListPersons(s.ctx, repository.ListOptions{Limit: 10})
	require.NoError(t, err)
	require.Len(t, people, 1)
	names, err := read.GetPersonNames(s.ctx, domain.MainBranchID, people[0].ID)
	require.NoError(t, err)
	require.Len(t, names, 1)
	require.NotEmpty(t, names[0].GedcomValue)

	rename := func(h *command.Handler, given string) {
		t.Helper()
		_, err := h.UpdateName(s.ctx, command.UpdateNameInput{PersonID: people[0].ID, NameID: names[0].ID, GivenName: &given})
		require.NoError(t, err)
	}
	open, merged := s.branch("still open"), s.branch("reverted")
	rename(s.h.WithBranch(open), "Adah")
	rename(s.h.WithBranch(open), "Ada")
	rename(s.h.WithBranch(merged), "Augusta")
	s.mergeAndRevert(merged)

	back, err := read.GetPersonNames(s.ctx, domain.MainBranchID, people[0].ID)
	require.NoError(t, err)
	require.Equal(t, names[0].GedcomValue, back[0].GedcomValue)
	assert.Empty(t, s.compare(open).Conflicts)
}

// TestHistory_RevertedMerge: the revert is an entry of the branch, with its
// reason, and what it wrote are changes of main's records.
func TestHistory_RevertedMerge(t *testing.T) {
	s := newRevertScenario(t)
	ada := s.person(s.h, "Ada")
	merged := s.branch("reverted")
	_, err := s.h.WithBranch(merged).UpdatePerson(s.ctx, command.UpdatePersonInput{ID: ada.ID, BirthPlace: command.Set("Hull"), Version: ada.Version})
	require.NoError(t, err)
	s.mergeAndRevert(merged)

	lifecycle, err := s.history.GetGlobalHistory(s.ctx, query.GetGlobalHistoryInput{EventTypes: query.HistoryEventTypesForEntity("branch"), Limit: 20})
	require.NoError(t, err)
	last := lifecycle.Entries[len(lifecycle.Entries)-1]
	assert.Equal(t, "reverted", last.Action)
	assert.Equal(t, "branch", last.EntityType)
	assert.Equal(t, "Another parish", last.Changes["revert_reason"].NewValue)

	person, err := s.history.GetEntityHistory(s.ctx, "person", ada.ID, 20, 0)
	require.NoError(t, err)
	back := person.Entries[len(person.Entries)-1]
	assert.Equal(t, "York", back.Changes["birth_place"].NewValue)
	assert.Nil(t, back.MergedFrom)
}

// TestDescribeStates puts a conflict's three states into words: references and
// child links by name, a photo's places by what it is under.
func TestDescribeStates(t *testing.T) {
	s := newRevertScenario(t)
	ada := s.person(s.h, "Ada")
	child := "children[" + ada.ID.String() + "]"
	places := []any{
		map[string]any{"fact_type": "person_birth"},
		map[string]any{"fact_type": "person_birth", "citation_id": ada.ID.String()},
		map[string]any{"citation_id": ada.ID.String()},
		map[string]any{},
	}
	described, err := s.branches.DescribeStates(s.ctx, []query.StatesToDescribe{
		{Fields: []string{"partner1_id", child}, Before: map[string]any{"partner1_id": ada.ID.String()}, After: map[string]any{child: map[string]any{}}},
		{Fields: []string{"places"}, Before: map[string]any{"places": places}},
	})
	require.NoError(t, err)
	require.Len(t, described, 2)

	text := func(v *string) string {
		if v == nil {
			return "-"
		}
		return *v
	}
	partner, link := described[0][0], described[0][1]
	assert.Equal(t, []string{"Ada Sample", "-", "-"}, []string{text(partner.Before), text(partner.After), text(partner.Now)})
	assert.Contains(t, link.Label, "Ada Sample")
	assert.Equal(t, "Not linked", text(link.Before))
	assert.Equal(t, "Linked as a child", text(link.After))
	place := described[1][0]
	assert.Equal(t, "Birth; A citation of the birth; A citation; Its owner's record", text(place.Before))
	assert.Equal(t, "Its owner's record", text(place.Now))
	assert.Equal(t, "Places", place.Label)

	none, err := s.branches.DescribeStates(s.ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, none)
}
