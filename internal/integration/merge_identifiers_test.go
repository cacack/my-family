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

const mergeIdentifiersGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 REFN 100
2 TYPE Card
1 UID 11111111-1111-4111-8111-111111111111
1 EXID KEEP-1
2 TYPE http://www.familysearch.org/ark
0 @I2@ INDI
1 NAME Johnny /Example/
1 REFN 100
2 TYPE Card
1 REFN 200
1 UID 11111111-1111-4111-8111-111111111111
1 UID 22222222-2222-4222-8222-222222222222
1 EXID KEEP-1
2 TYPE http://www.familysearch.org/ark
1 EXID MOVE-2
2 TYPE http://www.familysearch.org/ark
0 TRLR
`

// A person merge adds the merged person's REFNs, UIDs and EXIDs to the
// survivor's, each once, and the export writes all of them, also after a
// rebuild (#1937). A person merge made on a branch does so on main once the
// branch is merged.
func TestMergePersons_IdentifiersReachTheExport(t *testing.T) {
	want := []string{
		"1 REFN 100\n2 TYPE Card\n", "1 REFN 200\n",
		"1 UID 11111111-1111-4111-8111-111111111111\n", "1 UID 22222222-2222-4222-8222-222222222222\n",
		"1 EXID KEEP-1\n2 TYPE http://www.familysearch.org/ark\n", "1 EXID MOVE-2\n2 TYPE http://www.familysearch.org/ark\n",
	}
	for _, backend := range backends {
		for _, onBranch := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/branch=%t", backend.name, onBranch), func(t *testing.T) {
				ctx := context.Background()
				st := backend.setup(t)
				h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
				if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(mergeIdentifiersGedcom)}); err != nil {
					t.Fatalf("import: %v", err)
				}
				server := newServer(t, st)
				persons, err := repository.ListAll(ctx, 100, st.read.ListPersons)
				if err != nil {
					t.Fatal(err)
				}
				var f mergeFixture
				for _, p := range persons {
					switch p.GivenName {
					case "John":
						f.survivor = p.ID.String()
					case "Johnny":
						f.merged = p.ID.String()
					}
				}

				var branchID string
				if onBranch {
					branchID = createBranch(t, server, "same person")
				}
				mergePersonsOn(t, server, f, branchID, http.StatusOK)
				if onBranch {
					if got := exportRecords(t, server); strings.Contains(got["@I1@"], "MOVE-2") || !strings.Contains(got["@I2@"], "MOVE-2") {
						t.Errorf("main's export before the branch merge = %v, want both persons' own identifiers", got)
					}
					mustDo(t, server, http.MethodPost, "/api/v1/branches/"+branchID+"/merge", `{}`, http.StatusOK)
				}

				check := func(stage string) {
					t.Helper()
					records := exportRecords(t, server)
					if _, ok := records["@I2@"]; ok {
						t.Errorf("%s: the merged person is still exported", stage)
					}
					survivor := records["@I1@"]
					for _, structure := range want {
						if n := strings.Count(survivor, structure); n != 1 {
							t.Errorf("%s: survivor has %q %d times, want once, in:\n%s", stage, structure, n, survivor)
						}
					}
					for tag, n := range map[string]int{"REFN": 2, "UID": 2, "EXID": 2} {
						if got := strings.Count(survivor, "\n1 "+tag+" "); got != n {
							t.Errorf("%s: survivor has %d %s, want %d, in:\n%s", stage, got, tag, n, survivor)
						}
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
