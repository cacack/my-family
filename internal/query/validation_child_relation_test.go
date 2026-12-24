package query_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// A parent's age is checked against birth children only: a step, adoptive or
// foster parent may be close in age to the child. The validation issues, the
// quality report and the branch health checks agree on it (#2233).
func TestValidation_ParentAgeFollowsChildRelation(t *testing.T) {
	const code = "UNREASONABLE_PARENT_AGE"

	// "" is a link saved without a type, which counts as birth.
	for _, rel := range append(domain.AllChildRelationTypes(), "") {
		t.Run("relation "+string(rel), func(t *testing.T) {
			want := 0
			if rel == domain.ChildBiological || rel == "" {
				want = 1
			}

			// The people are on the mainline; the branch links them.
			f := newHealthFixture()
			alma, bert, family := uuid.New(), uuid.New(), uuid.New()
			f.savePerson(t, domain.MainBranchID, alma, "Alma", "1 JAN 1950", "")
			f.savePerson(t, domain.MainBranchID, bert, "Bert", "1 JAN 1957", "")
			require.NoError(t, f.store.SaveFamily(f.ctx, domain.MainBranchID, &repository.FamilyReadModel{
				ID: family, Partner1ID: &alma, Version: 1,
			}))
			link := &repository.FamilyChildReadModel{FamilyID: family, PersonID: bert, RelationshipType: rel}
			require.NoError(t, f.store.SaveFamilyChild(f.ctx, f.branch, link))

			health, err := f.health.BranchHealth(f.ctx, f.branch)
			require.NoError(t, err)
			got := 0
			for _, issue := range health.ValidationIssues {
				if issue.Code == code {
					got++
				}
			}
			assert.Equal(t, want, got, "branch health")

			require.NoError(t, f.store.SaveFamilyChild(f.ctx, domain.MainBranchID, link))
			page, err := f.validation.GetValidationIssues(f.ctx, "", 1000, 0)
			require.NoError(t, err)
			got = 0
			for _, issue := range page.Issues {
				if issue.Code == code {
					got++
				}
			}
			assert.Equal(t, want, got, "validation issues")

			report, err := f.validation.GetQualityReport(f.ctx)
			require.NoError(t, err)
			got = 0
			for _, issue := range report.TopIssues {
				if issue.Code == code {
					got = issue.Count
				}
			}
			assert.Equal(t, want, got, "quality report")
		})
	}
}
