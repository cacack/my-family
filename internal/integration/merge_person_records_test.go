package integration_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/repository"
)

const mergePersonRecordsGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 CONL
2 DATE 2 FEB 1950
1 ASSO @I2@
2 PHRASE Self from survivor
2 ROLE OTHER
1 _MILT Shared service
0 @I2@ INDI
1 NAME Johnny /Example/
1 BIRT
2 DATE 1 JAN 1900
2 ASSO @I3@
3 PHRASE Midwife
3 ROLE OTHER
1 BAPL
2 DATE 1 JAN 1950
1 ASSO @I3@
2 PHRASE Employer
2 ROLE OTHER
2 SOUR @S1@
3 PAGE 42
1 ASSO @I1@
2 PHRASE Self from merged
2 ROLE OTHER
1 _MILT Shared service
1 _MILT Own service
2 _UNIT 5th
0 @I3@ INDI
1 NAME Casey /Other/
1 ASSO @I2@
2 PHRASE Employee
2 ROLE OTHER
0 @I4@ INDI
1 NAME Robin /Other/
0 @F1@ FAM
1 HUSB @I3@
1 WIFE @I4@
1 MARR
2 ASSO @I2@
3 ROLE WITN
0 @S1@ SOUR
1 TITL Ledger
0 TRLR
`

// A person merge moves the merged person's LDS ordinances, associations on
// either side and kept GEDCOM extensions to the survivor, and drops the
// associations between the two. The export writes them, also after a rebuild
// (#2282). A merge made on a branch does so on main once the branch is merged.
func TestMergePersons_RecordsReachTheSurvivor(t *testing.T) {
	for _, backend := range backends {
		for _, onBranch := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/branch=%t", backend.name, onBranch), func(t *testing.T) {
				ctx := context.Background()
				st := backend.setup(t)
				h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
				if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(mergePersonRecordsGedcom)}); err != nil {
					t.Fatalf("import: %v", err)
				}
				server := newServer(t, st)
				persons, err := repository.ListAll(ctx, 100, st.read.ListPersons)
				if err != nil {
					t.Fatal(err)
				}
				byName := map[string]string{}
				for _, p := range persons {
					byName[p.GivenName] = p.ID.String()
				}
				f := mergeFixture{survivor: byName["John"], merged: byName["Johnny"]}
				other := byName["Casey"]

				// associations returns owner and associate by phrase, or by role
				// for the one without a phrase, as the scope shows them.
				associations := func(branchID string) map[string][2]string {
					t.Helper()
					got := map[string][2]string{}
					for _, item := range jsonArray(t, getEntity(t, server, "/api/v1/associations", branchID), "associations") {
						a := item.(map[string]any)
						key, _ := a["phrase"].(string)
						if key == "" {
							key, _ = a["role"].(string)
						}
						owner, _ := a["person_id"].(string)
						associate, _ := a["associate_id"].(string)
						got[key] = [2]string{owner, associate}
					}
					return got
				}
				checkAssociations := func(stage, branchID string) {
					t.Helper()
					want := map[string][2]string{
						"Employer": {f.survivor, other},
						"Midwife":  {f.survivor, other},
						"Employee": {other, f.survivor},
						"witness":  {"", f.survivor},
					}
					got := associations(branchID)
					if fmt.Sprint(got) != fmt.Sprint(want) {
						t.Errorf("%s: associations = %v, want %v", stage, got, want)
					}
				}
				// ordinances returns the person of each ordinance by type.
				ordinances := func() map[string]string {
					t.Helper()
					got := map[string]string{}
					for _, item := range jsonArray(t, getEntity(t, server, "/api/v1/lds-ordinances", ""), "lds_ordinances") {
						o := item.(map[string]any)
						kind, _ := o["type"].(string)
						got[kind], _ = o["person_id"].(string)
					}
					return got
				}

				if got := associations(""); len(got) != 6 {
					t.Fatalf("imported associations = %v, want 6", got)
				}
				var branchID string
				if onBranch {
					branchID = createBranch(t, server, "same person")
				}
				before := associations("")
				mergePersonsOn(t, server, f, branchID, http.StatusOK)
				if onBranch {
					checkAssociations("on the branch", branchID)
					if got := associations(""); fmt.Sprint(got) != fmt.Sprint(before) {
						t.Errorf("main's associations before the branch merge = %v, want %v", got, before)
					}
					if got := ordinances(); got["BAPL"] != f.merged {
						t.Errorf("main's BAPL before the branch merge is of %s, want the merged person %s", got["BAPL"], f.merged)
					}
					if got := exportRecords(t, server); strings.Contains(got["@I1@"], "Own service") || !strings.Contains(got["@I2@"], "Own service") {
						t.Errorf("main's export before the branch merge = %v, want both persons' own extensions", got)
					}
					mustDo(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`, http.StatusOK)
				}

				check := func(stage string) {
					t.Helper()
					checkAssociations(stage, "")
					if got := ordinances(); len(got) != 2 || got["BAPL"] != f.survivor || got["CONL"] != f.survivor {
						t.Errorf("%s: ordinances = %v, want BAPL and CONL of the survivor %s", stage, got, f.survivor)
					}
					records := exportRecords(t, server)
					if _, ok := records["@I2@"]; ok {
						t.Errorf("%s: the merged person is still exported", stage)
					}
					for xref, structures := range map[string][]string{
						"@I1@": {
							"1 BAPL\n2 DATE 1 JAN 1950\n", "1 CONL\n2 DATE 2 FEB 1950\n",
							"\n1 ASSO @I3@\n", "\n2 ASSO @I3@\n", "PHRASE Employer\n", "PHRASE Midwife\n", "PAGE 42\n",
							"1 _MILT Shared service\n", "1 _MILT Own service\n2 _UNIT 5th\n",
						},
						"@I3@": {"1 ASSO @I1@\n"},
						"@F1@": {"2 ASSO @I1@\n"},
					} {
						for _, structure := range structures {
							if n := strings.Count(records[xref], structure); n != 1 {
								t.Errorf("%s: %s has %q %d times, want once, in:\n%s", stage, xref, structure, n, records[xref])
							}
						}
					}
					if strings.Contains(records["@I1@"], "ASSO @I1@") {
						t.Errorf("%s: the survivor is associated with themselves:\n%s", stage, records["@I1@"])
					}
				}
				check("merged")
				if _, err := repository.RebuildReadModel(ctx, st.events, st.read, st.branches, st.snapshots); err != nil {
					t.Fatalf("rebuild: %v", err)
				}
				check("rebuilt")
			})
		}
	}
}
