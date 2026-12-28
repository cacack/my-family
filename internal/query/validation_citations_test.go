package query_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// The quality report's count of people without a source and the validation
// issue of a source without a citation (#2234).
const (
	noSources    = "NO_SOURCES"
	uncitedCode  = "UNREFERENCED_RECORD"
	uncitedWords = "source has no citations"
)

func (f *healthFixture) saveSource(t *testing.T, scope domain.BranchID, title string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	require.NoError(t, f.store.SaveSource(f.ctx, scope, &repository.SourceReadModel{
		ID: id, SourceType: domain.SourceOther, Title: title, Version: 1,
	}))
	return id
}

func (f *healthFixture) cite(t *testing.T, scope domain.BranchID, source uuid.UUID, factType domain.FactType, owner uuid.UUID, factID *uuid.UUID) {
	t.Helper()
	require.NoError(t, f.store.SaveCitation(f.ctx, scope, &repository.CitationReadModel{
		ID: uuid.New(), SourceID: source, FactType: factType, FactOwnerID: owner, FactID: factID, Version: 1,
	}))
}

// issueCount returns the count of code in report, or 0.
func issueCount(report *query.ValidationReport, code string) int {
	for _, issue := range report.TopIssues {
		if issue.Code == code {
			return issue.Count
		}
	}
	return 0
}

// A person counts as sourced when a citation is on their name, an event or an
// attribute, and the source then counts as cited. Every other finding of the
// report stays as it is.
func TestQualityReport_CountsPeopleWithACitation(t *testing.T) {
	type cited struct {
		name     string
		factType domain.FactType
		// record is set for a citation naming the fact on the person's record.
		record  bool
		factID  *uuid.UUID
		sourced bool
	}
	id := uuid.New()
	tests := []cited{
		{name: "birth, as a whole", factType: domain.FactPersonBirth, sourced: true},
		{name: "birth, on the record", factType: domain.FactPersonBirth, record: true, sourced: true},
		{name: "birth, on a life event", factType: domain.FactPersonBirth, factID: &id, sourced: true},
		{name: "death with no date", factType: domain.FactPersonDeath, record: true, sourced: true},
		{name: "name, as a whole", factType: domain.FactPersonName, sourced: true},
		{name: "one name", factType: domain.FactPersonName, factID: &id, sourced: true},
		{name: "event", factType: domain.FactPersonCensus, factID: &id, sourced: true},
		{name: "attribute", factType: domain.FactPersonOccupation, factID: &id, sourced: true},
		{name: "person as a whole", factType: domain.FactPersonGeneral, sourced: true},
		{name: "gender", factType: domain.FactPersonGender},
		{name: "association", factType: domain.FactPersonAssociation, factID: &id},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newHealthFixture()
			alma, bert := uuid.New(), uuid.New()
			f.savePerson(t, domain.MainBranchID, alma, "Alma", "1 JAN 1950", "")
			f.savePerson(t, domain.MainBranchID, bert, "Bert", "1 JAN 1850", "")
			register := f.saveSource(t, domain.MainBranchID, "Example Register")

			before, err := f.validation.GetQualityReport(f.ctx)
			require.NoError(t, err)
			assert.Zero(t, before.SourceCoverage)
			assert.Equal(t, 2, issueCount(before, noSources))
			assert.Equal(t, 1, issueCount(before, uncitedCode))

			factID := tt.factID
			if tt.record {
				factID = &alma
			}
			f.cite(t, domain.MainBranchID, register, tt.factType, alma, factID)
			f.cite(t, domain.MainBranchID, register, tt.factType, alma, factID)

			after, err := f.validation.GetQualityReport(f.ctx)
			require.NoError(t, err)
			wantCoverage, wantUnsourced := 0.0, 2
			if tt.sourced {
				wantCoverage, wantUnsourced = 0.5, 1
			}
			assert.Equal(t, wantCoverage, after.SourceCoverage)
			assert.Equal(t, wantUnsourced, issueCount(after, noSources))
			assert.Zero(t, issueCount(after, uncitedCode), "the source is cited")

			assert.Equal(t, before.BirthDateCoverage, after.BirthDateCoverage)
			assert.Equal(t, before.DeathDateCoverage, after.DeathDateCoverage)
			assert.Equal(t, before.ErrorCount, after.ErrorCount)
			assert.Equal(t, before.WarningCount, after.WarningCount)
			assert.Equal(t, before.InfoCount-(2-wantUnsourced)-1, after.InfoCount)
		})
	}
}

// A citation on a family's fact sources neither partner, but its source is
// cited; one of a record the view does not have is passed over.
func TestQualityReport_FamilyCitationsSourceNoPerson(t *testing.T) {
	for _, factType := range []domain.FactType{domain.FactFamilyMarriage, domain.FactFamilyCensus, domain.FactFamilyAssociation, domain.FactFamilyGeneral} {
		t.Run(string(factType), func(t *testing.T) {
			f := newHealthFixture()
			alma, family := uuid.New(), uuid.New()
			f.savePerson(t, domain.MainBranchID, alma, "Alma", "1 JAN 1950", "")
			require.NoError(t, f.store.SaveFamily(f.ctx, domain.MainBranchID, &repository.FamilyReadModel{
				ID: family, Partner1ID: &alma, MarriageDateRaw: "1 JAN 1975", Version: 1,
			}))
			register := f.saveSource(t, domain.MainBranchID, "Example Register")
			f.cite(t, domain.MainBranchID, register, factType, family, nil)
			// Only a citation of a record not in the view: it cites nothing shown.
			orphaned := f.saveSource(t, domain.MainBranchID, "Orphaned Register")
			f.cite(t, domain.MainBranchID, orphaned, factType, uuid.New(), nil)

			report, err := f.validation.GetQualityReport(f.ctx)
			require.NoError(t, err)
			assert.Zero(t, report.SourceCoverage)
			assert.Equal(t, 1, issueCount(report, noSources))
			assert.Equal(t, 1, issueCount(report, uncitedCode), "only the orphaned register")
		})
	}
}

// A cited name with no given name or surname still sources its person.
func TestQualityReport_CitedBlankName(t *testing.T) {
	f := newHealthFixture()
	id := uuid.New()
	require.NoError(t, f.store.SavePerson(f.ctx, domain.MainBranchID, &repository.PersonReadModel{ID: id, Version: 1}))
	f.cite(t, domain.MainBranchID, f.saveSource(t, domain.MainBranchID, "Example Register"), domain.FactPersonName, id, nil)

	report, err := f.validation.GetQualityReport(f.ctx)
	require.NoError(t, err)
	assert.Equal(t, 1.0, report.SourceCoverage)
}

// A source nothing cites is a validation issue naming the source, on the scope
// it is uncited in.
func TestValidationIssues_UncitedSource(t *testing.T) {
	f := newHealthFixture()
	alma := uuid.New()
	f.savePerson(t, domain.MainBranchID, alma, "Alma", "1 JAN 1950", "")
	register := f.saveSource(t, domain.MainBranchID, "Example Register")

	page, err := f.validation.GetValidationIssues(f.ctx, "info", 0, 0)
	require.NoError(t, err)
	require.Len(t, page.Issues, 1)
	issue := page.Issues[0]
	assert.Equal(t, uncitedCode, issue.Code)
	assert.Equal(t, uncitedWords, issue.Message)
	assert.Equal(t, &register, issue.RecordID)
	assert.Equal(t, "source", issue.RecordType)
	assert.Equal(t, "Example Register", issue.RecordName)

	// A citation made on the branch resolves it there only.
	f.cite(t, f.branch, register, domain.FactPersonBirth, alma, nil)
	page, err = f.validation.GetValidationIssuesOn(f.ctx, f.branch, "", 0, 0)
	require.NoError(t, err)
	assert.Empty(t, page.Issues)
	report, err := f.validation.GetQualityReportOn(f.ctx, f.branch)
	require.NoError(t, err)
	assert.Equal(t, 1.0, report.SourceCoverage)
	report, err = f.validation.GetQualityReport(f.ctx)
	require.NoError(t, err)
	assert.Zero(t, report.SourceCoverage)
}

// Citations the reader may not see, private or of a private source, leave the
// figures they are shown as if those citations did not exist (ADR-008).
func TestQualityReport_LeavesOutHiddenCitations(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	for _, hidden := range []string{"citation", "source"} {
		t.Run("private "+hidden, func(t *testing.T) {
			tr := newPrivacyTree(t)
			// Dora is left with one citation of her birth.
			require.NoError(t, tr.raw.DeleteCitation(ctx, main, tr.deadPrivateCitation))
			c, err := tr.raw.GetCitation(ctx, main, tr.deadCitation)
			require.NoError(t, err)
			validation := query.NewValidationService(tr.store)
			coverage := func(reader context.Context) (float64, int, int) {
				report, err := validation.GetQualityReport(reader)
				require.NoError(t, err)
				return report.SourceCoverage, issueCount(report, noSources), report.TotalIndividuals
			}

			// A visitor sees Dora alone of the tree.
			share, unsourced, people := coverage(visitorCtx)
			assert.Equal(t, 1, people)
			assert.Equal(t, 1.0, share)
			assert.Zero(t, unsourced)

			if hidden == "citation" {
				c.Restriction = "confidential"
				require.NoError(t, tr.raw.SaveCitation(ctx, main, c))
			} else {
				source, err := tr.raw.GetSource(ctx, main, c.SourceID)
				require.NoError(t, err)
				source.Restriction = "confidential"
				require.NoError(t, tr.raw.SaveSource(ctx, main, source))
			}
			share, unsourced, _ = coverage(visitorCtx)
			assert.Zero(t, share)
			assert.Equal(t, 1, unsourced)

			// Lena's and Dora's births are cited, to a reader who sees all four.
			share, unsourced, people = coverage(ownerCtx)
			assert.Equal(t, 4, people)
			assert.Equal(t, 0.5, share)
			assert.Equal(t, 2, unsourced)
		})
	}
}
