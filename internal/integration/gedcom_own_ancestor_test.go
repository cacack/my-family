package integration_test

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// A file in which a person is their own ancestor (#1646): Adam is the child
// of Bert and Cora, and Bert is the child of Adam. The import finishes, and
// the pedigree, descendancy and ahnentafel for Adam return, each listing a
// person once: the walk stops where it comes back to someone it has met.
func TestGedcomImport_OwnAncestor(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			f, err := os.Open("../../testdata/gedcom-edge-cases/own-ancestor.ged")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			result, err := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots).
				ImportGedcom(ctx, command.ImportGedcomInput{Filename: "own-ancestor.ged", Reader: f})
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			if result.PersonsImported != 3 || result.FamiliesImported != 2 || len(result.Errors) != 0 {
				t.Fatalf("imported %d persons and %d families, errors %v; want 3, 2 and none",
					result.PersonsImported, result.FamiliesImported, result.Errors)
			}

			persons, err := repository.ListAll(ctx, 100, st.read.ListPersons)
			if err != nil {
				t.Fatal(err)
			}
			ids := make(map[string]uuid.UUID, len(persons))
			names := make(map[uuid.UUID]string, len(persons))
			for _, p := range persons {
				ids[p.GivenName], names[p.ID] = p.ID, p.GivenName
			}
			adam := ids["Adam"]

			pedigreeService := query.NewPedigreeService(st.read)
			pedigree, err := pedigreeService.GetPedigree(ctx, query.GetPedigreeInput{PersonID: adam, MaxGenerations: 10})
			if err != nil {
				t.Fatalf("pedigree: %v", err)
			}
			var inPedigree []string
			var walk func(n *query.PedigreeNode)
			walk = func(n *query.PedigreeNode) {
				if n == nil {
					return
				}
				inPedigree = append(inPedigree, names[n.ID])
				walk(n.Father)
				walk(n.Mother)
			}
			walk(pedigree.Root)
			assertNames(t, "pedigree", inPedigree, "Adam", "Bert", "Cora")

			ahnentafel, err := query.NewAhnentafelService(pedigreeService).GetAhnentafel(ctx, query.GetAhnentafelInput{PersonID: adam, MaxGenerations: 10})
			if err != nil {
				t.Fatalf("ahnentafel: %v", err)
			}
			var inAhnentafel []string
			for _, e := range ahnentafel.Entries {
				inAhnentafel = append(inAhnentafel, names[e.ID])
			}
			assertNames(t, "ahnentafel", inAhnentafel, "Adam", "Bert", "Cora")

			descendancy, err := query.NewDescendancyService(st.read).GetDescendancy(ctx, query.GetDescendancyInput{PersonID: adam, MaxGenerations: 10})
			if err != nil {
				t.Fatalf("descendancy: %v", err)
			}
			var inDescendancy []string
			var down func(n *query.DescendancyNode)
			down = func(n *query.DescendancyNode) {
				inDescendancy = append(inDescendancy, names[n.ID])
				for _, c := range n.Children {
					down(c)
				}
			}
			down(descendancy.Root)
			assertNames(t, "descendancy", inDescendancy, "Adam", "Bert")
		})
	}
}

// assertNames checks that a report lists exactly want, in order.
func assertNames(t *testing.T, report string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s lists %v, want %v", report, got, want)
	}
}
