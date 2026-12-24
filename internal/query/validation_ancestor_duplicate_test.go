package query_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// A parent and child sharing a name are not suggested as duplicates: nobody is
// their own ancestor (gedcom-go v3.29.0). Two namesakes no link joins still are.
func TestFindDuplicates_LeavesOutAParentAndChildOfOneName(t *testing.T) {
	f := newHealthFixture()
	mother, daughter, family := uuid.New(), uuid.New(), uuid.New()
	f.savePerson(t, domain.MainBranchID, mother, "Ada", "", "")
	f.savePerson(t, domain.MainBranchID, daughter, "Ada", "", "")

	_, total, err := f.validation.FindDuplicates(f.ctx, 10, 0)
	require.NoError(t, err)
	require.Equal(t, 1, total, "unlinked namesakes")

	require.NoError(t, f.store.SaveFamily(f.ctx, domain.MainBranchID, &repository.FamilyReadModel{
		ID: family, Partner1ID: &mother, Version: 1,
	}))
	require.NoError(t, f.store.SaveFamilyChild(f.ctx, domain.MainBranchID, &repository.FamilyChildReadModel{
		FamilyID: family, PersonID: daughter,
	}))

	_, total, err = f.validation.FindDuplicates(f.ctx, 10, 0)
	require.NoError(t, err)
	assert.Zero(t, total, "mother and daughter")
}
