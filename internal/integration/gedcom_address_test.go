package integration_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	gcgedcom "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
)

// Address text survives an import → export → import round trip (issue #1291).
//
// Since gedcom-go v3.6.0 the ADDR payload, the only address text in GEDCOM
// 7.0 and the common case in 5.x, is in Address.Full, and Line1-Line3 hold
// only ADR1-ADR3. Ann's residence and the repository give their address only
// as the payload, Bob's residence only as ADR1. Cal's gives a one-line
// payload plus an ADR2 the payload lacks, as many 5.x exporters write it.

const addressGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @I1@ INDI
1 NAME Ann /Doe/
1 RESI
2 DATE 1880
2 ADDR 12 Mill St
3 CONT Apt 4
3 CITY Lowell
0 @I2@ INDI
1 NAME Bob /Doe/
1 RESI
2 DATE 1890
2 ADDR
3 ADR1 5 Elm St
3 CITY Boston
0 @I3@ INDI
1 NAME Cal /Doe/
1 RESI
2 DATE 1900
2 ADDR 9 Oak St
3 ADR1 9 Oak St
3 ADR2 Rear House
3 CITY Salem
0 @R1@ REPO
1 NAME County Archive
1 ADDR 1 Archive Way
2 CITY Salem
0 TRLR
`

func TestGedcomImport_AddressTextSurvivesRoundTrip(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			first := importAndReplay(t, ctx, backend, addressGedcom)
			assertImportedAddresses(t, ctx, first)

			for _, version := range []gcgedcom.Version{gcgedcom.Version551, gcgedcom.Version70} {
				t.Run(string(version), func(t *testing.T) {
					var buf bytes.Buffer
					if _, err := gedcom.NewExporter(first.read).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
						t.Fatalf("export: %v", err)
					}
					out := buf.String()
					// The text is written as the ADDR payload, not as ADR1
					// under an empty ADDR.
					for _, want := range []string{"2 ADDR 12 Mill St\n3 CONT Apt 4\n", "2 ADDR 5 Elm St\n", "2 ADDR 9 Oak St\n3 CONT Rear House\n", "1 ADDR 1 Archive Way\n"} {
						if !strings.Contains(out, want) {
							t.Errorf("export lacks %q:\n%s", want, out)
						}
					}
					if strings.Contains(out, "ADR1") {
						t.Errorf("export writes ADR1:\n%s", out)
					}

					assertImportedAddresses(t, ctx, importAndReplay(t, ctx, backend, out))
				})
			}
		})
	}
}

// importAndReplay imports text into a new store of backend, then replays the
// log into an empty read model, so what it returns comes from the events.
func importAndReplay(t *testing.T, ctx context.Context, backend backend, text string) stores {
	t.Helper()
	st := backend.setup(t)
	h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
	if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(text)}); err != nil {
		t.Fatalf("import: %v", err)
	}
	fresh := backend.setup(t)
	replayLog(t, ctx, st.events, fresh.read)
	return fresh
}

// Every phone, email, fax and website of a repository survives an import →
// export → import round trip, in order, read back from the events (#2002).
func TestGedcomImport_RepositoryContactsSurviveRoundTrip(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @R1@ REPO
1 NAME County Archive
1 PHON 555-0001
1 PHON 555-0002
1 EMAIL desk@example.com
1 EMAIL records@example.com
1 FAX 555-0003
1 FAX 555-0004
1 WWW https://example.com
1 WWW https://archive.example.com
0 @I1@ INDI
1 NAME Ann /Doe/
0 TRLR
`
	var want domain.Address
	want.SetContacts([]string{"555-0001", "555-0002"}, []string{"desk@example.com", "records@example.com"},
		[]string{"555-0003", "555-0004"}, []string{"https://example.com", "https://archive.example.com"})

	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			text := input
			// The first pass reads the input, the second its export.
			for _, pass := range []string{"import", "re-import"} {
				st := importAndReplay(t, ctx, backend, text)
				repos, _, err := st.read.ListRepositories(ctx, repository.ListOptions{Limit: 10})
				if err != nil {
					t.Fatal(err)
				}
				if len(repos) != 1 || !repos[0].Address.Equal(&want) {
					t.Fatalf("%s: repositories = %+v, want one with address %+v", pass, repos, want)
				}
				var buf bytes.Buffer
				if _, err := gedcom.NewExporter(st.read).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: gcgedcom.Version70}); err != nil {
					t.Fatalf("export: %v", err)
				}
				text = buf.String()
			}
		})
	}
}

func assertImportedAddresses(t *testing.T, ctx context.Context, st stores) {
	t.Helper()
	for _, tc := range []struct {
		given string
		want  domain.Address
	}{
		{"Ann", domain.Address{Line1: "12 Mill St", Line2: "Apt 4", City: "Lowell"}},
		{"Bob", domain.Address{Line1: "5 Elm St", City: "Boston"}},
		{"Cal", domain.Address{Line1: "9 Oak St", Line2: "Rear House", City: "Salem"}},
	} {
		person := findPerson(t, ctx, st.read, tc.given)
		events, err := st.read.ListEventsForPerson(ctx, domain.MainBranchID, person.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) != 1 || events[0].Address == nil || !events[0].Address.Equal(&tc.want) {
			t.Errorf("%s's residence = %+v, want address %+v", tc.given, events, tc.want)
		}
	}

	repos, _, err := st.read.ListRepositories(ctx, repository.ListOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Address{Line1: "1 Archive Way", City: "Salem"}
	if len(repos) != 1 || repos[0].Address == nil || !repos[0].Address.Equal(&want) {
		t.Errorf("repositories = %+v, want one with address %+v", repos, want)
	}
}
