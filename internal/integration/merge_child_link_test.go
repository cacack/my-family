package integration_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
)

const mergeChildLinkGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @I1@ INDI
1 NAME Paul /Doe/
1 SEX M
1 FAMS @F1@
0 @I2@ INDI
1 NAME Johnny /Doe/
1 FAMC @F1@
2 PEDI adopted
0 @I3@ INDI
1 NAME John /Doe/
0 @F1@ FAM
1 HUSB @I1@
1 CHIL @I2@
2 _FREL Adopted
2 _MREL Natural
0 TRLR
`

// A person merge that moves a child link to the survivor keeps the link's PEDI
// and its _FREL/_MREL, so an export writes them under the survivor's FAMC and
// CHIL (#1935).
func TestMergePersons_ChildLinkDetailsReachTheExport(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(mergeChildLinkGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			persons, err := repository.ListAll(ctx, 100, st.read.ListPersons)
			if err != nil {
				t.Fatal(err)
			}
			byName := map[string]repository.PersonReadModel{}
			for _, p := range persons {
				byName[p.GivenName] = p
			}
			survivor, merged := byName["John"], byName["Johnny"]
			if _, err := h.MergePersons(ctx, command.MergePersonsInput{
				SurvivorID: survivor.ID, MergedID: merged.ID,
				SurvivorVersion: survivor.Version, MergedVersion: merged.Version,
			}); err != nil {
				t.Fatalf("merge: %v", err)
			}

			fresh := backend.setup(t).read
			replayLog(t, ctx, st.events, fresh)
			for name, rs := range map[string]repository.ReadModelStore{"live": st.read, "replayed": fresh} {
				var buf bytes.Buffer
				if _, err := gedcom.NewExporter(rs).Export(ctx, &buf); err != nil {
					t.Fatalf("%s: export: %v", name, err)
				}
				out := strings.ReplaceAll(buf.String(), "\r\n", "\n")
				var person, family string
				for _, record := range strings.Split(out, "\n0 ") {
					switch {
					case strings.Contains(record, "\n1 NAME John /Doe/"):
						person = record
					case strings.HasSuffix(strings.SplitN(record, "\n", 2)[0], " FAM"):
						family = record
					}
				}
				xref, _, _ := strings.Cut(person, " ")
				familyXref, _, _ := strings.Cut(family, " ")
				if want := "\n1 FAMC " + familyXref + "\n2 PEDI adopted"; xref == "" || !strings.Contains(person, want) {
					t.Errorf("%s: survivor has no %q in:\n%s", name, want, out)
				}
				if want := "\n1 CHIL " + xref + "\n2 _FREL Adopted\n2 _MREL Natural"; !strings.Contains(family, want) {
					t.Errorf("%s: family has no %q in:\n%s", name, want, out)
				}
			}
		})
	}
}
