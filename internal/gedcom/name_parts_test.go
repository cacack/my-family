package gedcom_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/gedcom"
)

// namePartsGedcom is the fixture of #1850: a name with its given name and
// surname as GIVN and SURN, one with every other name part too, and one whose
// SURN differs from the text between the slashes.
const namePartsGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @X_I100@ INDI
1 NAME John Quincy /Example/
2 GIVN John Quincy
2 SURN Example
0 @X_I101@ INDI
1 NAME Dr. Hans /von Example/ Jr.
2 NPFX Dr.
2 GIVN Hans
2 SPFX von
2 SURN Example
2 NSFX Jr.
2 NICK Hansi
0 @X_I102@ INDI
1 NAME Mary /Example-Sample/
2 GIVN Mary
2 SURN Sample
0 TRLR
`

// nameLines returns, for each INDI of out by xref, its NAME line and the
// name part lines beneath it, sorted.
func nameLines(out string) map[string][]string {
	names := map[string][]string{}
	for _, rec := range gedcomRecords(out) {
		fields := strings.Fields(rec[0])
		if len(fields) < 3 || fields[2] != "INDI" {
			continue
		}
		var lines []string
		inName := false
		for _, line := range rec[1:] {
			switch {
			case strings.HasPrefix(line, "1 NAME "):
				inName = true
				lines = append(lines, line)
			case strings.HasPrefix(line, "1 "):
				inName = false
			case inName && strings.HasPrefix(line, "2 "):
				lines = append(lines, line)
			}
		}
		slices.Sort(lines)
		names[fields[1]] = lines
	}
	return names
}

// TestRoundTrip_NamePartsKept imports the #1850 fixture and exports it as 7.0:
// every name comes back with its NAME value and each of its name part lines.
func TestRoundTrip_NamePartsKept(t *testing.T) {
	_, out := importAndExport70(t, namePartsGedcom)
	got, want := nameLines(out), nameLines(namePartsGedcom)
	for xref, lines := range want {
		if !slices.Equal(got[xref], lines) {
			t.Errorf("%s NAME lines = %q, want %q:\n%s", xref, got[xref], lines, out)
		}
	}
}

// TestRoundTrip_EachNamePartKept states, for each name part line under a NAME,
// whether a round trip keeps it (#1850): all six are kept.
func TestRoundTrip_EachNamePartKept(t *testing.T) {
	_, out := importAndExport70(t, namePartsGedcom)
	got := nameLines(out)
	tests := []struct {
		xref, line string
		kept       bool
	}{
		{"@X_I100@", "2 GIVN John Quincy", true},
		{"@X_I100@", "2 SURN Example", true},
		{"@X_I101@", "2 NPFX Dr.", true},
		{"@X_I101@", "2 NSFX Jr.", true},
		{"@X_I101@", "2 SPFX von", true},
		{"@X_I101@", "2 NICK Hansi", true},
	}
	for _, tt := range tests {
		t.Run(strings.Fields(tt.line)[1], func(t *testing.T) {
			if kept := slices.Contains(got[tt.xref], tt.line); kept != tt.kept {
				t.Errorf("%s %q kept = %v, want %v; NAME lines: %q", tt.xref, tt.line, kept, tt.kept, got[tt.xref])
			}
		})
	}
}

// TestRoundTrip_SurnameDifferentFromNameValue checks that a name whose SURN
// differs from the text between the slashes keeps both through a round trip
// (#1850): the NAME value as imported, and the SURN beneath it.
func TestRoundTrip_SurnameDifferentFromNameValue(t *testing.T) {
	_, out := importAndExport70(t, namePartsGedcom)
	got := nameLines(out)["@X_I102@"]
	for _, line := range []string{"1 NAME Mary /Example-Sample/", "2 SURN Sample", "2 GIVN Mary"} {
		if !slices.Contains(got, line) {
			t.Errorf("export lacks %q; NAME lines: %q\n%s", line, got, out)
		}
	}
}

// TestRoundTrip_NameValueKept checks that NAME values with a prefix, a suffix
// or no surname are written as imported (#1821), whether or not the name
// parts are also given on their own lines.
func TestRoundTrip_NameValueKept(t *testing.T) {
	values := []string{
		"1 NAME Lt. Cmndr. Joseph /Allen/ jr.\n2 NPFX Lt. Cmndr.\n2 GIVN Joseph\n2 SURN Allen\n2 NSFX jr.",
		"1 NAME Lt. Cmndr. Joseph /Allen/ jr.",
		"1 NAME Mrs. /Allen/\n2 NPFX Mrs.\n2 SURN Allen",
		"1 NAME Barbara",
		"1 NAME /Allen/",
	}
	for _, version := range []gedcomgo.Version{gedcomgo.Version551, gedcomgo.Version70} {
		for _, value := range values {
			t.Run(string(version)+"/"+value, func(t *testing.T) {
				_, out := importAndExportVersion(t, "0 HEAD\n1 GEDC\n2 VERS "+string(version)+"\n0 @I1@ INDI\n"+value+"\n0 TRLR\n", version)
				line, _, _ := strings.Cut(value, "\n")
				if !slices.Contains(strings.Split(out, "\n"), line) {
					t.Errorf("export lacks %q:\n%s", line, out)
				}
			})
		}
	}
}

// TestImport_GivenNameEqualToPrefix checks that a GIVN line with the same text
// as the prefix is kept, while a given name the parser took from the NAME
// value is not (#1821).
func TestImport_GivenNameEqualToPrefix(t *testing.T) {
	const names = "1 NAME Major /Allen/\n2 NPFX Major\n2 SURN Allen\n" +
		"1 NAME Major /Allen/\n2 NPFX Major\n2 GIVN Major\n2 SURN Allen\n" +
		"1 NAME Major /Allen/\n2 NPFX Major\n2 GIVN\n2 SURN Allen\n"
	file := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n" + names + "0 TRLR\n"
	_, persons, _, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	_, out := importAndExport70(t, file)
	var got []string
	for _, name := range persons[0].Names {
		got = append(got, name.GivenName)
	}
	if want := []string{"", "Major", ""}; !slices.Equal(got, want) {
		t.Errorf("given names = %q, want %q", got, want)
	}
	if n := strings.Count(out, "2 GIVN Major\n"); n != 1 {
		t.Errorf("export writes GIVN Major %d times, want 1:\n%s", n, out)
	}
}
