package integration_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// keptEventsPrivacyGedcom gives a dead person (Dora) and a living one (Lena)
// a second dated BIRT, and Dora a second dated DEAT, which import keeps as
// life events with their notes (#1766). Dora's point to private shared notes;
// Lena's to a shared note nothing else points to, and it holds a media link.
// A private citation on Dora's kept birth holds another media link.
const keptEventsPrivacyGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @M1@ OBJE
1 FILE lena-birth.jpg
2 TITL Lena hospital photo
0 @M2@ OBJE
1 FILE sealed-scan.jpg
2 TITL Sealed register scan
0 @S1@ SOUR
1 TITL Parish register
0 @N1@ NOTE Sealed birth claim
1 _RESN confidential
0 @N2@ NOTE Sealed death claim
1 _RESN confidential
0 @N3@ NOTE Lena second birth claim
0 @I1@ INDI
1 NAME Dora /Deadwood/
1 SEX F
1 BIRT
2 DATE 2 FEB 1850
1 BIRT
2 DATE 1851
2 NOTE @N1@
2 SOUR @S1@
3 PAGE sealed page
3 _RESN confidential
3 OBJE @M2@
1 DEAT
2 DATE 3 MAR 1920
1 DEAT
2 DATE 1921
2 NOTE @N2@
0 @I2@ INDI
1 NAME Lena /Livingston/
1 SEX F
1 BIRT
2 DATE 12 MAR 1990
1 BIRT
2 DATE 1991
2 NOTE @N3@
2 OBJE @M1@
0 TRLR
`

// TestPrivacy_KeptBirthAndDeathEventsKeepTheirPrivacy checks, on every
// backend and for every principal, that a shared note on a kept BIRT or DEAT
// life event is hidden by the rules every shared note follows (ADR-008 §3): a
// private one from whoever may not see private records, one only a living
// person's event points to from whoever may not see the living. Media placed
// under a living person's life event is hidden with its owner. Media placed
// under a private citation stays shown, as its own record, and a GEDCOM export
// that leaves the citation out writes its link at record level, which names
// neither the citation nor its page (#1928).
func TestPrivacy_KeptBirthAndDeathEventsKeepTheirPrivacy(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(t.Context(), command.ImportGedcomInput{Filename: "k.ged", Reader: strings.NewReader(keptEventsPrivacyGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			assertKeptEventsImported(t, st.read)
			store := query.NewPrivacyStore(st.read)
			ss := api.NewStrictServer(newServer(t, st))

			for _, p := range exportPrincipals() {
				t.Run(p.name, func(t *testing.T) {
					want := map[string]bool{
						"Sealed birth claim":      p.seesPrivate,
						"Sealed death claim":      p.seesPrivate,
						"Lena second birth claim": p.seesLiving,
					}
					notes, _, err := store.ListNotes(p.ctx, repository.DefaultListOptions())
					if err != nil {
						t.Fatalf("list notes: %v", err)
					}
					for text, shown := range want {
						if got := slices.ContainsFunc(notes, func(n repository.NoteReadModel) bool { return n.Text == text }); got != shown {
							t.Errorf("notes list shows %q = %v, want %v", text, got, shown)
						}
					}
					raw, _, err := st.read.ListNotes(t.Context(), repository.DefaultListOptions())
					if err != nil {
						t.Fatalf("list raw notes: %v", err)
					}
					for _, n := range raw {
						got, err := store.GetNote(p.ctx, domain.MainBranchID, n.ID)
						if err != nil {
							t.Fatalf("get note: %v", err)
						}
						if (got != nil) != want[n.Text] {
							t.Errorf("get note %q shown = %v, want %v", n.Text, got != nil, want[n.Text])
						}
					}

					media, err := store.ListAllMedia(p.ctx, domain.MainBranchID)
					if err != nil {
						t.Fatalf("list media: %v", err)
					}
					for title, shown := range map[string]bool{"Lena hospital photo": p.seesLiving, "Sealed register scan": true} {
						if got := slices.ContainsFunc(media, func(m repository.MediaReadModel) bool { return m.Title == title }); got != shown {
							t.Errorf("media list shows %q = %v, want %v", title, got, shown)
						}
					}

					bodies := jsonExports(t, p.ctx, ss)
					out := gedcomExport(t, p.ctx, ss)["gedcom"]
					bodies["gedcom"] = out
					for text, shown := range map[string]bool{
						"Sealed birth claim":      p.seesPrivate,
						"Sealed death claim":      p.seesPrivate,
						"sealed page":             p.seesPrivate,
						"Lena second birth claim": p.seesLiving,
						"lena-birth.jpg":          p.seesLiving,
					} {
						for name, body := range bodies {
							if !shown && strings.Contains(body, text) {
								t.Errorf("%s export holds %q, which %s may not see", name, text, p.name)
							}
						}
						if shown && !strings.Contains(out, text) {
							t.Errorf("GEDCOM export lacks %q, which %s may see", text, p.name)
						}
					}
					if !p.seesPrivate {
						assertScanLinkedAtRecordLevel(t, out)
					}
				})
			}
		})
	}
}

// assertKeptEventsImported checks that the tree imported as the test needs:
// Dora's second birth and death and Lena's second birth are life events
// pointing to their notes, and each media item sits under the life event or
// citation that linked it.
func assertKeptEventsImported(t *testing.T, rs repository.ReadModelStore) {
	t.Helper()
	ctx := t.Context()
	events, _, err := rs.ListEvents(ctx, repository.DefaultListOptions())
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	withNotes := slices.DeleteFunc(slices.Clone(events), func(e repository.EventReadModel) bool { return e.Notes == "" })
	if len(withNotes) != 3 {
		t.Fatalf("%d life events with notes, want Dora's kept birth and death and Lena's kept birth: %+v", len(withNotes), events)
	}
	media := mediaPositions(t, ctx, rs)
	if got := media["Lena hospital photo"]; got != "person > event person_birth" {
		t.Errorf("Lena hospital photo sits at %q, want under her kept birth", got)
	}
	if got := media["Sealed register scan"]; got != "person > citation of person_birth" {
		t.Errorf("Sealed register scan sits at %q, want under the private citation", got)
	}
	citations, _, err := rs.ListCitations(ctx, repository.DefaultListOptions())
	if err != nil || len(citations) != 1 || !citations[0].Restriction.IsPrivate() {
		t.Fatalf("citations = %+v, %v; want one private citation", citations, err)
	}
}

// assertScanLinkedAtRecordLevel checks that an export without the private
// citation links the scan from Dora's record, not under any SOUR.
func assertScanLinkedAtRecordLevel(t *testing.T, out string) {
	t.Helper()
	scan := recordLines(out, "sealed-scan.jpg")
	if len(scan) == 0 {
		t.Fatalf("no media record holds the scan:\n%s", out)
	}
	ref := "OBJE " + strings.Fields(scan[0])[1]
	dora := recordLines(out, "Dora /Deadwood/")
	links := slices.DeleteFunc(slices.Clone(dora), func(l string) bool { return !strings.HasSuffix(l, " "+ref) })
	if len(links) != 1 || links[0] != "1 "+ref {
		t.Errorf("Dora's record %q links the scan as %q, want only %q at record level", dora, links, "1 "+ref)
	}
}
