package query_test

import (
	"context"
	"testing"
	"time"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// TestBranchReview_CountsOnlyWhatTheReaderMaySee pins that the branch
// review's counts are of the records the reader is shown (#1590): a branch
// renames a dead and a living person and deletes research about each, and a
// viewer who may not see living people is told of the dead person's changes
// alone, an editor of both.
func TestBranchReview_CountsOnlyWhatTheReaderMaySee(t *testing.T) {
	ctx := context.Background()
	events := memory.NewEventStore()
	reads := memory.NewReadModelStore()
	branchStore := memory.NewBranchStore()
	h := command.NewHandlerWithBranches(events, reads, branchStore, memory.NewSnapshotStore(events))

	dead := mustOK(h.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Dora", Surname: "Open", DeathDate: "1 JAN 1900"}))
	living := mustOK(h.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Lena", Surname: "Hidden"}))
	logInput := func(subject *command.CreatePersonResult) command.CreateResearchLogInput {
		return command.CreateResearchLogInput{
			SubjectID: subject.ID, SubjectType: "person", Repository: "Parish", SearchDescription: "Register",
			Outcome: string(domain.ResearchOutcomeNotFound), SearchDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		}
	}
	deadLog := mustOK(h.CreateResearchLog(ctx, logInput(dead)))
	livingLog := mustOK(h.CreateResearchLog(ctx, logInput(living)))

	branch := mustOK(h.CreateBranch(ctx, "review", ""))
	onBranch := h.WithBranch(branch)
	for _, p := range []*command.CreatePersonResult{dead, living} {
		mustOK(onBranch.UpdatePerson(ctx, command.UpdatePersonInput{ID: p.ID, Surname: command.Set("Renamed"), Version: p.Version}))
	}
	branchLog := mustOK(onBranch.CreateResearchLog(ctx, logInput(dead)))
	for _, l := range []*command.CreateResearchLogResult{deadLog, livingLog, branchLog} {
		if err := onBranch.DeleteResearchLog(ctx, l.ID, l.Version, "wrong"); err != nil {
			t.Fatalf("DeleteResearchLog: %v", err)
		}
	}

	history := query.NewHistoryService(events, query.NewPrivacyStore(reads))
	service := query.NewBranchService(branchStore, events, history)
	settings := repository.DefaultTreeSettings()
	settings.ViewersSeeLiving = false
	strictViewer := repository.ContextWithTreeSettings(
		repository.ContextWithPrincipal(ctx, repository.Principal{Role: repository.RoleViewer}), settings)
	editor := repository.ContextWithPrincipal(ctx, repository.Principal{Role: repository.RoleEditor})

	for name, tc := range map[string]struct {
		ctx                   context.Context
		wantFacts, wantDelete int
	}{
		"viewer without living": {strictViewer, 1, 2},
		"editor":                {editor, 2, 3},
	} {
		t.Run(name, func(t *testing.T) {
			coverage, err := service.EvidenceCoverage(tc.ctx, branch.ID)
			if err != nil {
				t.Fatalf("EvidenceCoverage: %v", err)
			}
			if coverage.ChangedFactCount != tc.wantFacts || len(coverage.Uncovered) != tc.wantFacts {
				t.Errorf("changed facts = %d, uncovered %d; want %d of each", coverage.ChangedFactCount, len(coverage.Uncovered), tc.wantFacts)
			}
			archive, err := service.BranchResearchArchive(tc.ctx, branch.ID)
			if err != nil {
				t.Fatalf("BranchResearchArchive: %v", err)
			}
			if archive.DeletedCount != tc.wantDelete {
				t.Errorf("deleted count = %d, want %d", archive.DeletedCount, tc.wantDelete)
			}
		})
	}
}
