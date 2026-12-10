package query

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func TestTreeService_GetTree(t *testing.T) {
	ctx := context.Background()
	store := memory.NewReadModelStore()
	main := domain.MainBranchID

	savePerson := func(given, surname string, gender domain.Gender, birth, death string) uuid.UUID {
		id := uuid.New()
		require.NoError(t, store.SavePerson(ctx, main, &repository.PersonReadModel{
			ID:           id,
			GivenName:    given,
			Surname:      surname,
			FullName:     domain.JoinFullName(given, surname),
			Gender:       gender,
			BirthDateRaw: birth,
			BirthPlace:   "Toronto",
			DeathDateRaw: death,
			DeathPlace:   "Ottawa",
			Version:      1,
		}))
		return id
	}

	saveFamily := func(p1, p2 *uuid.UUID, marriageDate string) uuid.UUID {
		id := uuid.New()
		fam := &repository.FamilyReadModel{
			ID:               id,
			Partner1ID:       p1,
			Partner2ID:       p2,
			RelationshipType: domain.RelationMarriage,
			MarriageDateRaw:  marriageDate,
			Version:          1,
		}
		if p1 != nil {
			p, err := store.GetPerson(ctx, main, *p1)
			require.NoError(t, err)
			fam.Partner1GivenName = p.GivenName
			fam.Partner1Surname = p.Surname
		}
		if p2 != nil {
			p, err := store.GetPerson(ctx, main, *p2)
			require.NoError(t, err)
			fam.Partner2GivenName = p.GivenName
			fam.Partner2Surname = p.Surname
		}
		require.NoError(t, store.SaveFamily(ctx, main, fam))
		return id
	}

	linkChild := func(familyID uuid.UUID, father, mother *uuid.UUID, childID uuid.UUID) {
		require.NoError(t, store.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{
			FamilyID:         familyID,
			PersonID:         childID,
			RelationshipType: domain.ChildBiological,
		}))
		require.NoError(t, store.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{
			PersonID: childID,
			FatherID: father,
			MotherID: mother,
		}))
	}

	// Grandparents
	gf := savePerson("Grand", "Hooey", domain.GenderMale, "1915", "1990")
	gm := savePerson("Grace", "Hooey", domain.GenderFemale, "1918", "1995")
	gpFam := saveFamily(&gf, &gm, "1940")

	// Parents
	father := savePerson("Francis", "Hooey", domain.GenderMale, "7 MAY 1941", "25 DEC 2020")
	mother := savePerson("Elizabeth", "Cobb", domain.GenderFemale, "12 SEP 1947", "")
	linkChild(gpFam, &gf, &gm, father)
	parentFam := saveFamily(&father, &mother, "1970")

	// Focus person + spouse (with one parent linked) + 2 children
	focus := savePerson("David", "Hooey", domain.GenderMale, "12 DEC 1974", "")
	spouse := savePerson("Stacie", "Brownlee", domain.GenderFemale, "14 MAR 1979", "")
	spouseFather := savePerson("Ronald", "Brownlee", domain.GenderMale, "1950", "")
	spouseParentFam := saveFamily(&spouseFather, nil, "")
	linkChild(spouseParentFam, &spouseFather, nil, spouse)
	linkChild(parentFam, &father, &mother, focus)
	focusFam := saveFamily(&focus, &spouse, "2000")
	child1 := savePerson("Carter", "Hooey", domain.GenderMale, "18 JUN 2003", "")
	child2 := savePerson("Teagan", "Hooey", domain.GenderFemale, "24 APR 2007", "")
	linkChild(focusFam, &focus, &spouse, child2)
	linkChild(focusFam, &focus, &spouse, child1)

	// Sibling + spouse + child
	sibling := savePerson("Clark", "Hooey", domain.GenderMale, "29 JUL 1976", "")
	sibSpouse := savePerson("Kerry", "Hogg", domain.GenderFemale, "6 AUG 1976", "")
	linkChild(parentFam, &father, &mother, sibling)
	sibFam := saveFamily(&sibling, &sibSpouse, "2001")
	niece := savePerson("Lauren", "Hooey", domain.GenderFemale, "19 OCT 2002", "")
	linkChild(sibFam, &sibling, &sibSpouse, niece)

	svc := NewTreeService(store)

	t.Run("full tree around focus person includes ancestors, siblings, spouses and descendants", func(t *testing.T) {
		res, err := svc.GetTree(ctx, GetTreeInput{PersonID: focus, MaxGenerations: 4})
		require.NoError(t, err)
		require.NotNil(t, res.Root)

		assert.Equal(t, focus, res.Root.ID)
		assert.Equal(t, "David", res.Root.GivenName)
		require.NotNil(t, res.Root.ChildFamilyID)
		assert.Equal(t, parentFam, *res.Root.ChildFamilyID)
		assert.True(t, res.Root.HasFather)
		assert.True(t, res.Root.HasMother)

		// Ancestors
		require.NotNil(t, res.Root.Father)
		assert.Equal(t, father, res.Root.Father.ID)
		require.NotNil(t, res.Root.Father.Father)
		assert.Equal(t, gf, res.Root.Father.Father.ID)
		require.NotNil(t, res.Root.Father.Mother)
		assert.Equal(t, gm, res.Root.Father.Mother.ID)
		require.NotNil(t, res.Root.Mother)
		assert.Equal(t, mother, res.Root.Mother.ID)
		assert.Equal(t, 4, res.TotalAncestors)
		assert.Equal(t, 2, res.MaxAncestorGeneration)

		// Siblings + sibling's spouse & child
		require.Len(t, res.Siblings, 1)
		assert.Equal(t, sibling, res.Siblings[0].ID)
		require.Len(t, res.Siblings[0].Spouses, 1)
		assert.Equal(t, sibSpouse, res.Siblings[0].Spouses[0].ID)
		require.Len(t, res.Siblings[0].Children, 1)
		assert.Equal(t, niece, res.Siblings[0].Children[0].ID)

		// Focus person's spouse & children (sorted by birth date: Carter 2003 before Teagan 2007)
		require.Len(t, res.Root.Spouses, 1)
		assert.Equal(t, spouse, res.Root.Spouses[0].ID)
		assert.Equal(t, "Stacie", res.Root.Spouses[0].GivenName)
		assert.Equal(t, "Brownlee", res.Root.Spouses[0].Surname)
		assert.Equal(t, "female", res.Root.Spouses[0].Gender)
		require.NotNil(t, res.Root.Spouses[0].ChildFamilyID)
		assert.Equal(t, spouseParentFam, *res.Root.Spouses[0].ChildFamilyID)
		assert.True(t, res.Root.Spouses[0].HasFather)
		assert.False(t, res.Root.Spouses[0].HasMother)
		require.Len(t, res.Root.Children, 2)
		assert.Equal(t, child1, res.Root.Children[0].ID)
		assert.Equal(t, child2, res.Root.Children[1].ID)
		assert.Equal(t, 2, res.TotalDescendants)
		assert.Equal(t, 1, res.MaxDescendantGeneration)
	})

	t.Run("generation clamping and boundary flags", func(t *testing.T) {
		res, err := svc.GetTree(ctx, GetTreeInput{PersonID: focus, MaxGenerations: 1})
		require.NoError(t, err)
		require.NotNil(t, res.Root.Father)
		assert.Nil(t, res.Root.Father.Father, "stopped at 1 ancestor generation")
		assert.True(t, res.Root.Father.HasFather, "still reports HasFather at boundary")
		assert.True(t, res.Root.Father.HasMother, "still reports HasMother at boundary")

		// Default (0 -> 4) and max (>10 -> 10)
		resDefault, err := svc.GetTree(ctx, GetTreeInput{PersonID: focus, MaxGenerations: 0})
		require.NoError(t, err)
		assert.Equal(t, 4, resDefault.TotalAncestors)

		resMax, err := svc.GetTree(ctx, GetTreeInput{PersonID: focus, MaxGenerations: 25})
		require.NoError(t, err)
		assert.Equal(t, 4, resMax.TotalAncestors)
	})

	t.Run("person not found returns ErrNotFound", func(t *testing.T) {
		_, err := svc.GetTree(ctx, GetTreeInput{PersonID: uuid.New()})
		assert.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("missing ancestor relationships succeed without error", func(t *testing.T) {
		res, err := svc.GetTree(ctx, GetTreeInput{PersonID: gf, MaxGenerations: 4})
		require.NoError(t, err)
		assert.Nil(t, res.Root.ChildFamilyID)
		assert.False(t, res.Root.HasFather)
		assert.False(t, res.Root.HasMother)
		assert.Nil(t, res.Root.Father)
		assert.Nil(t, res.Root.Mother)
		assert.Equal(t, 0, res.TotalAncestors)
	})

	t.Run("ancestor store read errors propagate from GetTree", func(t *testing.T) {
		boom := errors.New("read failed")
		cases := []struct {
			name  string
			store *errAncestorReadStore
		}{
			{
				name:  "root GetChildFamily",
				store: &errAncestorReadStore{ReadModelStore: store, childFamilyID: focus, err: boom},
			},
			{
				name:  "ancestor GetChildFamily",
				store: &errAncestorReadStore{ReadModelStore: store, childFamilyID: father, err: boom},
			},
			{
				name:  "root GetPedigreeEdge",
				store: &errAncestorReadStore{ReadModelStore: store, pedigreeEdgeID: focus, err: boom},
			},
			{
				name:  "ancestor GetPedigreeEdge",
				store: &errAncestorReadStore{ReadModelStore: store, pedigreeEdgeID: father, err: boom},
			},
			{
				name:  "father GetPerson",
				store: &errAncestorReadStore{ReadModelStore: store, personID: father, err: boom},
			},
			{
				name:  "mother GetPerson",
				store: &errAncestorReadStore{ReadModelStore: store, personID: mother, err: boom},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := NewTreeService(tc.store).GetTree(ctx, GetTreeInput{PersonID: focus, MaxGenerations: 4})
				assert.ErrorIs(t, err, boom)
			})
		}
	})

	t.Run("shorter ancestor path under pedigree collapse expands within maxGen", func(t *testing.T) {
		collapseStore := memory.NewReadModelStore()
		mkPerson := func(given string) uuid.UUID {
			id := uuid.New()
			require.NoError(t, collapseStore.SavePerson(ctx, main, &repository.PersonReadModel{
				ID:        id,
				GivenName: given,
				Surname:   "Line",
				FullName:  given + " Line",
				Gender:    domain.GenderMale,
				Version:   1,
			}))
			return id
		}
		setFather := func(child, fatherID uuid.UUID) {
			require.NoError(t, collapseStore.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{
				PersonID: child,
				FatherID: &fatherID,
			}))
		}

		// Paternal line reaches shared at gen 3 (outer at gen 4, beyond maxGen=3),
		// while maternal line reaches shared at gen 2 (outer at gen 3, within maxGen=3).
		outer := mkPerson("Outer")
		shared := mkPerson("Shared")
		patGF := mkPerson("PatGF")
		patFather := mkPerson("PatFather")
		matMother := mkPerson("MatMother")
		collapseFocus := mkPerson("Focus")

		setFather(shared, outer)
		setFather(patGF, shared)
		setFather(patFather, patGF)
		setFather(matMother, shared)
		require.NoError(t, collapseStore.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{
			PersonID: collapseFocus,
			FatherID: &patFather,
			MotherID: &matMother,
		}))

		res, err := NewTreeService(collapseStore).GetTree(ctx, GetTreeInput{
			PersonID:       collapseFocus,
			MaxGenerations: 3,
		})
		require.NoError(t, err)

		// Shared is claimed at shallowest generation (2, via MatMother), allowing Outer at generation 3.
		require.NotNil(t, res.Root.Mother)
		require.NotNil(t, res.Root.Mother.Father)
		assert.Equal(t, shared, res.Root.Mother.Father.ID)
		assert.Equal(t, 2, res.Root.Mother.Father.Generation)
		require.NotNil(t, res.Root.Mother.Father.Father)
		assert.Equal(t, outer, res.Root.Mother.Father.Father.ID)
		assert.Equal(t, 3, res.Root.Mother.Father.Father.Generation)

		// Paternal grandfather still reports HasFather without duplicating Shared.
		require.NotNil(t, res.Root.Father)
		require.NotNil(t, res.Root.Father.Father)
		assert.Equal(t, patGF, res.Root.Father.Father.ID)
		assert.True(t, res.Root.Father.Father.HasFather)
		assert.Nil(t, res.Root.Father.Father.Father)

		assert.Equal(t, 5, res.TotalAncestors)
		assert.Equal(t, 3, res.MaxAncestorGeneration)
	})

	t.Run("ancestor cycle terminates without re-expanding visited nodes", func(t *testing.T) {
		cycleStore := memory.NewReadModelStore()
		a := uuid.New()
		b := uuid.New()
		for _, p := range []struct {
			id   uuid.UUID
			name string
		}{{a, "A"}, {b, "B"}} {
			require.NoError(t, cycleStore.SavePerson(ctx, main, &repository.PersonReadModel{
				ID:        p.id,
				GivenName: p.name,
				FullName:  p.name,
				Gender:    domain.GenderMale,
				Version:   1,
			}))
		}
		require.NoError(t, cycleStore.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{PersonID: a, FatherID: &b}))
		require.NoError(t, cycleStore.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{PersonID: b, FatherID: &a}))

		res, err := NewTreeService(cycleStore).GetTree(ctx, GetTreeInput{PersonID: a, MaxGenerations: 6})
		require.NoError(t, err)
		require.NotNil(t, res.Root.Father)
		assert.Equal(t, b, res.Root.Father.ID)
		assert.True(t, res.Root.Father.HasFather)
		assert.Nil(t, res.Root.Father.Father)
		assert.Equal(t, 1, res.TotalAncestors)
	})

	t.Run("shared descendant reachable earlier via sibling remains under focus lineage", func(t *testing.T) {
		sharedStore := memory.NewReadModelStore()
		mkPerson := func(given string, gender domain.Gender) uuid.UUID {
			id := uuid.New()
			require.NoError(t, sharedStore.SavePerson(ctx, main, &repository.PersonReadModel{
				ID:        id,
				GivenName: given,
				Surname:   "Line",
				FullName:  given + " Line",
				Gender:    gender,
				Version:   1,
			}))
			return id
		}
		mkFamily := func(p1, p2 *uuid.UUID, children ...uuid.UUID) uuid.UUID {
			famID := uuid.New()
			require.NoError(t, sharedStore.SaveFamily(ctx, main, &repository.FamilyReadModel{
				ID:               famID,
				Partner1ID:       p1,
				Partner2ID:       p2,
				RelationshipType: domain.RelationMarriage,
				Version:          1,
			}))
			for _, childID := range children {
				require.NoError(t, sharedStore.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{
					FamilyID:         famID,
					PersonID:         childID,
					RelationshipType: domain.ChildBiological,
				}))
				require.NoError(t, sharedStore.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{
					PersonID: childID,
					FatherID: p1,
					MotherID: p2,
				}))
			}
			return famID
		}

		// Parent family gives rootFocus and latSib.
		// Focus lineage: rootFocus (0) -> focusChild (1) -> focusGC (2) -> sharedX (3) -> deeperY (4).
		// Sibling lineage: latSib (0) -> sibChild (1) -> sharedX (2 via marriage to focusGC).
		parentP := mkPerson("Parent", domain.GenderMale)
		rootFocus := mkPerson("Focus", domain.GenderMale)
		latSib := mkPerson("Sibling", domain.GenderMale)
		mkFamily(&parentP, nil, rootFocus, latSib)

		focusChild := mkPerson("FocusChild", domain.GenderMale)
		mkFamily(&rootFocus, nil, focusChild)

		focusGC := mkPerson("FocusGC", domain.GenderMale)
		mkFamily(&focusChild, nil, focusGC)

		sibChild := mkPerson("SibChild", domain.GenderFemale)
		mkFamily(&latSib, nil, sibChild)

		sharedX := mkPerson("SharedX", domain.GenderMale)
		mkFamily(&focusGC, &sibChild, sharedX)

		deeperY := mkPerson("DeeperY", domain.GenderFemale)
		mkFamily(&sharedX, nil, deeperY)

		res, err := NewTreeService(sharedStore).GetTree(ctx, GetTreeInput{
			PersonID:       rootFocus,
			MaxGenerations: 4,
		})
		require.NoError(t, err)

		// All 4 descendants of rootFocus (focusChild, focusGC, sharedX, deeperY) stay in
		// the focus subtree and are counted in TotalDescendants.
		assert.Equal(t, 4, res.TotalDescendants)
		assert.Equal(t, 4, res.MaxDescendantGeneration)
		require.Len(t, res.Root.Children, 1)
		require.Len(t, res.Root.Children[0].Children, 1)
		require.Len(t, res.Root.Children[0].Children[0].Children, 1)
		assert.Equal(t, sharedX, res.Root.Children[0].Children[0].Children[0].ID)
		require.Len(t, res.Root.Children[0].Children[0].Children[0].Children, 1)
		assert.Equal(t, deeperY, res.Root.Children[0].Children[0].Children[0].Children[0].ID)

		// Lateral sibling keeps sibChild (and her spouse link to focusGC) without duplicating sharedX.
		require.Len(t, res.Siblings, 1)
		require.Len(t, res.Siblings[0].Children, 1)
		assert.Equal(t, sibChild, res.Siblings[0].Children[0].ID)
		assert.Empty(t, res.Siblings[0].Children[0].Children)
	})

	t.Run("multiple child families align GetChildFamily and siblings with GetPedigreeEdge across backends", func(t *testing.T) {
		for _, backend := range kinshipBackends() {
			t.Run(backend.name, func(t *testing.T) {
				bStore, _ := backend.open(t)
				mkP := func(given string, gender domain.Gender) uuid.UUID {
					id := uuid.New()
					require.NoError(t, bStore.SavePerson(ctx, main, &repository.PersonReadModel{
						ID:        id,
						GivenName: given,
						Surname:   "Test",
						FullName:  given + " Test",
						Gender:    gender,
						Version:   1,
					}))
					return id
				}

				alden := mkP("Alden", domain.GenderMale)
				briar := mkP("Briar", domain.GenderFemale)
				dana := mkP("Dana", domain.GenderFemale)
				wren := mkP("Wren", domain.GenderFemale)
				ellis := mkP("Ellis", domain.GenderMale)
				otherSib := mkP("Sage", domain.GenderFemale)

				// Force birthID < otherID lexicographically so naive ID/insertion order
				// would pick birthFam even though Ellis's PedigreeEdge comes from otherFam.
				birthID := uuid.MustParse("00000000-0000-0000-0000-000000000001")
				otherID := uuid.MustParse("ffffffff-ffff-ffff-ffff-ffffffffffff")

				require.NoError(t, bStore.SaveFamily(ctx, main, &repository.FamilyReadModel{
					ID: birthID, Partner1ID: &alden, Partner2ID: &briar, RelationshipType: domain.RelationMarriage, Version: 1,
				}))
				require.NoError(t, bStore.SaveFamily(ctx, main, &repository.FamilyReadModel{
					ID: otherID, Partner1ID: &dana, RelationshipType: domain.RelationMarriage, Version: 1,
				}))

				require.NoError(t, bStore.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{
					FamilyID: birthID, PersonID: wren, RelationshipType: domain.ChildBiological,
				}))
				require.NoError(t, bStore.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{
					FamilyID: birthID, PersonID: ellis, RelationshipType: domain.ChildBiological,
				}))
				require.NoError(t, bStore.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{
					FamilyID: otherID, PersonID: ellis, RelationshipType: domain.ChildAdopted,
				}))
				require.NoError(t, bStore.SaveFamilyChild(ctx, main, &repository.FamilyChildReadModel{
					FamilyID: otherID, PersonID: otherSib, RelationshipType: domain.ChildAdopted,
				}))

				// Ellis's pedigree edge points to Dana (otherID), as projected when a second family links Ellis.
				require.NoError(t, bStore.SavePedigreeEdge(ctx, main, &repository.PedigreeEdge{
					PersonID: ellis, MotherID: &dana,
				}))

				cf, err := bStore.GetChildFamily(ctx, main, ellis)
				require.NoError(t, err)
				require.NotNil(t, cf)
				assert.Equal(t, otherID, cf.ID, "GetChildFamily must match PedigreeEdge's family")

				res, err := NewTreeService(bStore).GetTree(ctx, GetTreeInput{PersonID: ellis, MaxGenerations: 3})
				require.NoError(t, err)
				require.NotNil(t, res.Root.ChildFamilyID)
				assert.Equal(t, otherID, *res.Root.ChildFamilyID)
				assert.Nil(t, res.Root.Father)
				require.NotNil(t, res.Root.Mother)
				assert.Equal(t, dana, res.Root.Mother.ID)

				// Only Sage (from otherID) is paired with Dana; Wren (from birthID) is excluded.
				require.Len(t, res.Siblings, 1)
				assert.Equal(t, otherSib, res.Siblings[0].ID)
			})
		}
	})

	t.Run("ancestor SQL statement count does not scale with tree width", func(t *testing.T) {
		const generations = 3
		for _, backend := range countedSQLBackends() {
			t.Run(backend.name, func(t *testing.T) {
				var stmtCounts []int64
				for _, fullBinary := range []bool{false, true} {
					bStore, counter := backend.open(t)
					k := kinshipTree{t: t, ctx: ctx, store: bStore}
					branch := domain.BranchID(uuid.New())

					var buildAnc func(child uuid.UUID, gen int)
					buildAnc = func(child uuid.UUID, gen int) {
						if gen > generations+1 {
							return
						}
						f := k.person(branch, fmt.Sprintf("F_%d", gen))
						if fullBinary {
							m := k.person(branch, fmt.Sprintf("M_%d", gen))
							fam := k.family(branch, f, m)
							k.child(branch, fam, f, m, child)
							buildAnc(f, gen+1)
							buildAnc(m, gen+1)
						} else {
							famID := uuid.New()
							require.NoError(t, bStore.SaveFamily(ctx, branch, &repository.FamilyReadModel{
								ID: famID, Partner1ID: &f, RelationshipType: domain.RelationMarriage, Version: 1,
							}))
							require.NoError(t, bStore.SaveFamilyChild(ctx, branch, &repository.FamilyChildReadModel{
								FamilyID: famID, PersonID: child, RelationshipType: domain.ChildBiological,
							}))
							require.NoError(t, bStore.SavePedigreeEdge(ctx, branch, &repository.PedigreeEdge{
								PersonID: child, FatherID: &f,
							}))
							buildAnc(f, gen+1)
						}
					}

					focusID := k.person(branch, "Focus")
					buildAnc(focusID, 1)

					counter.reset()
					res, err := NewTreeService(bStore).GetTree(ctx, GetTreeInput{
						PersonID: focusID, MaxGenerations: generations, BranchID: branch,
					})
					require.NoError(t, err)
					if fullBinary {
						assert.Equal(t, 14, res.TotalAncestors) // 2 + 4 + 8
					} else {
						assert.Equal(t, 3, res.TotalAncestors) // 1 + 1 + 1
					}
					stmtCounts = append(stmtCounts, counter.count())
				}
				require.Len(t, stmtCounts, 2)
				assert.Equal(t, stmtCounts[0], stmtCounts[1], "%s: ancestor SQL statement count must not grow with ancestor count per generation", backend.name)
			})
		}
	})
}

type errAncestorReadStore struct {
	repository.ReadModelStore
	childFamilyID  uuid.UUID
	pedigreeEdgeID uuid.UUID
	personID       uuid.UUID
	err            error
}

func (s *errAncestorReadStore) GetChildFamiliesByPersonIDs(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) (map[uuid.UUID]repository.FamilyReadModel, error) {
	if slices.Contains(personIDs, s.childFamilyID) {
		return nil, s.err
	}
	return s.ReadModelStore.GetChildFamiliesByPersonIDs(ctx, branchID, personIDs)
}

func (s *errAncestorReadStore) GetPedigreeEdgesByPersonIDs(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]repository.PedigreeEdge, error) {
	if slices.Contains(personIDs, s.pedigreeEdgeID) {
		return nil, s.err
	}
	return s.ReadModelStore.GetPedigreeEdgesByPersonIDs(ctx, branchID, personIDs)
}

func (s *errAncestorReadStore) GetPersonsByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.PersonReadModel, error) {
	if slices.Contains(ids, s.personID) {
		return nil, s.err
	}
	return s.ReadModelStore.GetPersonsByIDs(ctx, branchID, ids)
}
