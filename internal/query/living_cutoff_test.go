package query_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// midnightStore lets a day pass after every person read, as a request that
// crosses midnight would see. Use it inside a synctest bubble.
type midnightStore struct {
	repository.ReadModelStore
}

func (s midnightStore) GetPerson(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.PersonReadModel, error) {
	defer time.Sleep(24 * time.Hour)
	return s.ReadModelStore.GetPerson(ctx, branchID, id)
}

func (s midnightStore) GetPersonsByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.PersonReadModel, error) {
	defer time.Sleep(24 * time.Hour)
	return s.ReadModelStore.GetPersonsByIDs(ctx, branchID, ids)
}

// TestLivingCutoff_OncePerRequest checks that a request reading people across
// midnight judges them all by the day it started (#1472). Everyone here is
// presumed living that day and deceased the next.
func TestLivingCutoff_OncePerRequest(t *testing.T) {
	main := domain.MainBranchID
	type family struct {
		id, father, mother, child, spouse, grandfather uuid.UUID
	}

	tests := []struct {
		name string
		// living returns each person's verdict, keyed by their role.
		living func(ctx context.Context, store repository.ReadModelStore, f family) (map[string]bool, error)
		want   int
	}{
		{"group sheet", func(ctx context.Context, store repository.ReadModelStore, f family) (map[string]bool, error) {
			gs, err := query.NewFamilyService(store).GetGroupSheet(ctx, main, f.id)
			if err != nil {
				return nil, err
			}
			return map[string]bool{
				"husband":          gs.Husband.Living,
				"wife":             gs.Wife.Living,
				"child":            gs.Children[0].Living,
				"husband's father": gs.Husband.FatherMarks.Living,
				"child's spouse":   gs.Children[0].SpouseMarks.Living,
			}, nil
		}, 5},
		{"ancestors", func(ctx context.Context, store repository.ReadModelStore, f family) (map[string]bool, error) {
			people, err := query.NewPedigreeService(store).GetAncestors(ctx, main, f.child, 5)
			got := make(map[string]bool)
			for _, p := range people {
				got[p.GivenName] = p.Living
			}
			return got, err
		}, 3},
		{"relationship", func(ctx context.Context, store repository.ReadModelStore, f family) (map[string]bool, error) {
			rel, err := query.NewRelationshipService(store).GetRelationship(ctx, main, f.child, f.grandfather)
			if err != nil {
				return nil, err
			}
			got := map[string]bool{"person A": rel.PersonA.Living, "person B": rel.PersonB.Living}
			for _, node := range rel.Paths[0].PathFromA {
				got["path: "+node.Name] = node.Living
			}
			return got, nil
		}, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				store := memory.NewReadModelStore()
				born := repository.DefaultTreeSettings().LivingCutoff(time.Now())
				person := func(given string) uuid.UUID {
					id := uuid.New()
					require.NoError(t, store.SavePerson(ctx, main, &repository.PersonReadModel{
						ID: id, GivenName: given, LivingRefDate: &born, Version: 1,
					}))
					return id
				}
				couple := func(partner1, partner2 uuid.UUID) uuid.UUID {
					id := uuid.New()
					require.NoError(t, store.SaveFamily(ctx, main, &repository.FamilyReadModel{
						ID: id, Partner1ID: &partner1, Partner2ID: &partner2, Version: 1,
					}))
					return id
				}

				f := family{
					father: person("Father"), mother: person("Mother"), child: person("Child"),
					spouse: person("Spouse"), grandfather: person("Grandfather"),
				}
				f.id = couple(f.father, f.mother)
				couple(f.child, f.spouse)
				require.NoError(t, store.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{
					FamilyID: f.id, PersonID: f.child, RelationshipType: domain.ChildBiological,
				}))
				require.NoError(t, store.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{
					PersonID: f.child, FatherID: &f.father, MotherID: &f.mother,
				}))
				require.NoError(t, store.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{
					PersonID: f.father, FatherID: &f.grandfather,
				}))

				got, err := tt.living(ctx, midnightStore{store}, f)
				require.NoError(t, err)
				require.Len(t, got, tt.want)
				for who, living := range got {
					if !living {
						t.Errorf("%s is judged by a later day's cutoff", who)
					}
				}
			})
		})
	}
}
