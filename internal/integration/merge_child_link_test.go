package integration_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	gcgedcom "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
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

const mergeSameFamilyGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME Paul /Doe/
1 SEX M
1 FAMS @F1@
0 @I2@ INDI
1 NAME Johnny /Doe/
1 FAMC @F1@
2 PEDI OTHER
3 PHRASE Stepchild of the husband
2 NOTE Taken in after the fire
0 @I3@ INDI
1 NAME John /Doe/
1 FAMC @F1@
0 @F1@ FAM
1 HUSB @I1@
1 CHIL @I2@
2 _FREL Step
2 _MREL Natural
1 CHIL @I3@
2 _MREL Unknown
0 TRLR
`

// Merging two children of one family leaves the survivor's link with what only
// the merged person's held, and reports what it dropped; an export writes the
// kept values (#2283).
func TestMergePersons_SameFamilyChildLinksReachTheExport(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(mergeSameFamilyGedcom)}); err != nil {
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
			result, err := h.MergePersons(ctx, command.MergePersonsInput{
				SurvivorID: survivor.ID, MergedID: merged.ID,
				SurvivorVersion: survivor.Version, MergedVersion: merged.Version,
			})
			if err != nil {
				t.Fatalf("merge: %v", err)
			}
			var dropped []repository.DroppedChildLinkValue
			for _, d := range result.Summary.DroppedChildLinkValues {
				if d.FamilyName != "Paul Doe" {
					t.Errorf("family name = %q, want Paul Doe", d.FamilyName)
				}
				dropped = append(dropped, d.DroppedChildLinkValue)
			}
			if want := []repository.DroppedChildLinkValue{
				{Field: repository.ChildLinkRelationshipType, Value: "biological", Kept: "other", FromSurvivor: true},
				{Field: repository.ChildLinkGedcomExtension, Value: "_MREL Natural", Kept: "_MREL Unknown"},
			}; !slices.Equal(dropped, want) {
				t.Errorf("dropped = %+v, want %+v", dropped, want)
			}

			fresh := backend.setup(t).read
			replayLog(t, ctx, st.events, fresh)
			for name, rs := range map[string]repository.ReadModelStore{"live": st.read, "replayed": fresh} {
				var buf bytes.Buffer
				if _, err := gedcom.NewExporter(rs).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: gcgedcom.Version70}); err != nil {
					t.Fatalf("%s: export: %v", name, err)
				}
				out := strings.ReplaceAll(buf.String(), "\r\n", "\n")
				for _, want := range []string{
					"\n2 PEDI OTHER\n3 PHRASE Stepchild of the husband\n",
					"\n2 NOTE Taken in after the fire\n",
					"\n2 _FREL Step\n2 _MREL Unknown\n",
				} {
					if strings.Count(out, want) != 1 {
						t.Errorf("%s: want one %q in:\n%s", name, want, out)
					}
				}
				if n := strings.Count(out, "\n1 CHIL "); n != 1 {
					t.Errorf("%s: %d CHIL lines, want 1 in:\n%s", name, n, out)
				}
			}
		})
	}
}

// relinkBeforeAppend is an event store where another request changes a child
// link just before the first multi-stream append made once armed.
type relinkBeforeAppend struct {
	repository.EventStore
	relink func()
}

func (s *relinkBeforeAppend) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	if relink := s.relink; relink != nil {
		s.relink = nil
		relink()
	}
	return s.EventStore.AppendStreams(ctx, appends, opts...)
}

// A child link changed while a merge of two children of one family is under way
// refuses the merge, as its report of dropped values would be wrong; nothing is
// stored, and a second try reports the new value (#2283).
func TestMergePersons_ChildLinkChangedMeanwhile(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			events := &relinkBeforeAppend{EventStore: st.events}
			h := command.NewHandlerWithBranches(events, st.read, st.branches, st.snapshots)
			other := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			person := func(name string) command.MergePersonsInput {
				t.Helper()
				p, err := h.CreatePerson(ctx, command.CreatePersonInput{GivenName: name, Surname: "Doe"})
				if err != nil {
					t.Fatal(err)
				}
				return command.MergePersonsInput{SurvivorID: p.ID, SurvivorVersion: p.Version}
			}
			father, survivor, merged := person("Paul"), person("John"), person("Johnny")
			family, err := h.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &father.SurvivorID})
			if err != nil {
				t.Fatal(err)
			}
			link := func(child command.MergePersonsInput, relation domain.ChildRelationType) {
				t.Helper()
				if _, err := other.LinkChild(ctx, command.LinkChildInput{
					FamilyID: family.ID, ChildID: child.SurvivorID, RelationType: string(relation),
				}); err != nil {
					t.Fatal(err)
				}
			}
			link(survivor, domain.ChildAdopted)
			link(merged, domain.ChildAdopted)
			events.relink = func() {
				if err := other.UnlinkChild(ctx, command.UnlinkChildInput{FamilyID: family.ID, ChildID: merged.SurvivorID}); err != nil {
					t.Fatal(err)
				}
				link(merged, domain.ChildFoster)
			}

			input := command.MergePersonsInput{
				SurvivorID: survivor.SurvivorID, SurvivorVersion: survivor.SurvivorVersion,
				MergedID: merged.SurvivorID, MergedVersion: merged.SurvivorVersion,
			}
			if _, err := h.MergePersons(ctx, input); !errors.Is(err, repository.ErrConcurrencyConflict) {
				t.Fatalf("merge over a changed link = %v, want ErrConcurrencyConflict", err)
			}
			if p, err := st.read.GetPerson(ctx, domain.MainBranchID, merged.SurvivorID); err != nil || p == nil {
				t.Fatalf("merged person after the refusal = %v, %v; want them kept", p, err)
			}
			result, err := h.MergePersons(ctx, input)
			if err != nil {
				t.Fatalf("second try: %v", err)
			}
			if d := result.Summary.DroppedChildLinkValues; len(d) != 1 || d[0].Value != "foster" || d[0].Kept != "adopted" {
				t.Errorf("dropped = %+v, want foster for adopted", d)
			}
		})
	}
}
