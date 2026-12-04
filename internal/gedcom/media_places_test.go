package gedcom_test

import (
	"slices"
	"strings"
	"testing"
)

// repeatedMediaLinksGedcom links @O1@ and @O2@ from one person more than once:
// under an event and its citation, and under the citations of two events
// (#1973).
const repeatedMediaLinksGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 BIRT
2 DATE 1 JAN 1900
2 SOUR @S1@
3 PAGE p. 1
3 OBJE @O1@
2 OBJE @O1@
1 EVEN
2 TYPE Graduation
2 SOUR @S1@
3 PAGE p. 2
3 OBJE @O2@
1 RESI
2 DATE 1920
2 SOUR @S1@
3 PAGE p. 3
3 OBJE @O2@
0 @S1@ SOUR
1 TITL Example Register
0 @O1@ OBJE
1 FILE photos/birth.jpg
2 FORM image/jpeg
2 TITL Birth
0 @O2@ OBJE
1 FILE documents/register.jpg
2 FORM image/jpeg
2 TITL Register
0 TRLR
`

// mediaLinkPaths returns each OBJE link in the record of out headed head as
// its tag path and the title of the OBJE record it points to, e.g.
// "BIRT.SOUR.OBJE Birth".
func mediaLinkPaths(t *testing.T, out, head string) []string {
	t.Helper()
	titles := map[string]string{}
	for _, rec := range gedcomRecords(out) {
		if fields := strings.Fields(rec[0]); len(fields) == 3 && fields[2] == "OBJE" {
			for _, line := range rec {
				if title, ok := strings.CutPrefix(line, "2 TITL "); ok {
					titles[fields[1]] = title
				}
			}
		}
	}
	var paths, stack []string
	for _, line := range recordOf(out, head)[1:] {
		fields := strings.SplitN(line, " ", 3)
		level := int(fields[0][0] - '0')
		stack = append(stack[:level-1], fields[1])
		if fields[1] == "OBJE" && len(fields) == 3 {
			title, ok := titles[fields[2]]
			if !ok {
				t.Fatalf("%s points to no OBJE record:\n%s", line, out)
			}
			paths = append(paths, strings.Join(stack, ".")+" "+title)
		}
	}
	slices.Sort(paths)
	return paths
}

// Every link from one person to the same OBJE record comes back where it was
// (#1973 AC1), also beside a record-level link to it (AC2); a second round
// trip writes the same links, and the export validates as 7.0.
func TestRoundTrip_MediaRepeatedLinks(t *testing.T) {
	recordLevel := strings.Replace(repeatedMediaLinksGedcom, "1 NAME John /Example/\n", "1 NAME John /Example/\n1 OBJE @O2@\n", 1)
	for _, tc := range []struct {
		name, data string
		want       []string
	}{
		{"below record level", repeatedMediaLinksGedcom, []string{
			"BIRT.OBJE Birth", "BIRT.SOUR.OBJE Birth", "EVEN.SOUR.OBJE Register", "RESI.SOUR.OBJE Register",
		}},
		{"with a record-level link", recordLevel, []string{
			"BIRT.OBJE Birth", "BIRT.SOUR.OBJE Birth", "EVEN.SOUR.OBJE Register", "OBJE Register", "RESI.SOUR.OBJE Register",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, out := importAndExport70(t, tc.data)
			if result.MediaImported != 2 {
				t.Errorf("MediaImported = %d, want 2 (one item per OBJE record)", result.MediaImported)
			}
			if got := mediaLinkPaths(t, out, "0 @I1@ INDI"); !slices.Equal(got, tc.want) {
				t.Errorf("links = %q, want %q:\n%s", got, tc.want, out)
			}
			for _, nk := range result.NotKept {
				if strings.HasSuffix(nk.Path, ".OBJE") {
					t.Errorf("not_kept lists %+v", nk)
				}
			}
			validate70(t, out)

			_, again := importAndExport70(t, out)
			if got := mediaLinkPaths(t, again, "0 @I1@ INDI"); !slices.Equal(got, tc.want) {
				t.Errorf("second round trip links = %q, want %q:\n%s", got, tc.want, again)
			}
		})
	}
}

// The PHRASE under FILE.FORM.MEDI comes back under MEDI OTHER, and not_kept no
// longer lists it (#1976).
func TestRoundTrip_MediaTypePhrase(t *testing.T) {
	const data = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 OBJE @O1@
0 @O1@ OBJE
1 FILE photos/portrait.jpg
2 FORM image/jpeg
3 MEDI OTHER
4 PHRASE image
2 TITL Portrait
0 TRLR
`
	result, out := importAndExport70(t, data)
	if !strings.Contains(out, "2 FORM image/jpeg\n3 MEDI OTHER\n4 PHRASE image\n") {
		t.Errorf("export lacks the MEDI OTHER with its PHRASE:\n%s", out)
	}
	for _, nk := range result.NotKept {
		if nk.Path == "OBJE.FILE.FORM.MEDI.PHRASE" {
			t.Errorf("not_kept lists %+v", nk)
		}
	}
	validate70(t, out)
}
