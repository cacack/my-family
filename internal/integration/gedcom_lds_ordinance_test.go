package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/repository"
)

// An LDS ordinance's family, status date and place coordinates (issue #1857).
//
// An SLGC's FAMC, an ordinance's STAT.DATE and its TIME (issue #1938), and
// the MAP under its PLAC are
// kept in the read model on every backend, so the GEDCOM export writes them
// back, also after a rebuild.

const ldsOrdinanceGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @X_I100@ INDI
1 NAME John /Example/
1 BAPL
2 PLAC Salt Lake City, Salt Lake, Utah, USA
3 MAP
4 LATI N40.7608
4 LONG W111.8910
1 SLGC
2 DATE 2 JAN 1990
2 FAMC @X_F1@
2 STAT COMPLETED
3 DATE 2 JAN 1990
1 FAMC @X_F1@
0 @X_F1@ FAM
1 CHIL @X_I100@
1 SLGS
2 PLAC Manti, Sanpete, Utah, USA
3 MAP
4 LATI N39.2683
4 LONG W111.6369
2 STAT COMPLETED
3 DATE 4 JAN 1990
4 TIME 10:00
0 TRLR
`

func TestGedcomImport_LDSOrdinanceFamilyAndStatusDate(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(ldsOrdinanceGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			server := newServer(t, st)

			check := func(stage string) {
				t.Helper()
				records := exportRecords(t, server)
				if want := "1 SLGC\n2 DATE 2 JAN 1990\n2 STAT COMPLETED\n3 DATE 2 JAN 1990\n2 FAMC @X_F1@\n"; !strings.Contains(records["@X_I100@"], want) {
					t.Errorf("%s: exported person has no\n%s\nin:\n%s", stage, want, records["@X_I100@"])
				}
				if want := "1 BAPL\n2 PLAC Salt Lake City, Salt Lake, Utah, USA\n3 MAP\n4 LATI N40.7608\n4 LONG W111.8910\n"; !strings.Contains(records["@X_I100@"], want) {
					t.Errorf("%s: exported person has no\n%s\nin:\n%s", stage, want, records["@X_I100@"])
				}
				if want := "1 SLGS\n2 PLAC Manti, Sanpete, Utah, USA\n3 MAP\n4 LATI N39.2683\n4 LONG W111.6369\n2 STAT COMPLETED\n3 DATE 4 JAN 1990\n4 TIME 10:00\n"; !strings.Contains(records["@X_F1@"], want) {
					t.Errorf("%s: exported family has no\n%s\nin:\n%s", stage, want, records["@X_F1@"])
				}
			}
			check("imported")

			if _, err := repository.RebuildReadModel(ctx, st.events, st.read, st.branches, st.snapshots); err != nil {
				t.Fatalf("rebuild: %v", err)
			}
			check("rebuilt")
		})
	}
}
