package gedcom_test

import (
	"bufio"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/gedcom"
)

// recordCitationsGedcom cites a source for a person and for a family as a
// whole, beside a citation of the person's birth, as Ancestry writes them.
const recordCitationsGedcom = "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n" +
	"0 @I1@ INDI\n1 NAME John /Example/\n1 SEX M\n" +
	"1 BIRT\n2 DATE 1900\n2 SOUR @S1@\n3 PAGE birth page\n" +
	"1 FAMS @F1@\n" +
	"1 SOUR @S1@\n2 PAGE person page\n2 QUAY 3\n2 DATA\n3 DATE 3 MAR 1901\n3 TEXT Quoted from the entry.\n3 _WEB Y\n4 NOTE Kept in the data extension\n" +
	"2 OBJE @M1@\n2 NOTE A note on the person citation.\n2 _APID 1,7602::2771226\n2 _FLAG x\n3 NOTE Kept in the extension\n" +
	"1 SOUR @S2@\n2 PAGE second page\n" +
	"0 @F1@ FAM\n1 HUSB @I1@\n1 MARR\n2 DATE 1925\n" +
	"1 SOUR @S1@\n2 PAGE family page\n2 _APID 1,2222::33\n" +
	"0 @S1@ SOUR\n1 TITL An example source\n" +
	"0 @S2@ SOUR\n1 TITL Another example source\n" +
	"0 @M1@ OBJE\n1 FILE entry.jpg\n2 FORM jpg\n2 TITL Entry\n" +
	"0 TRLR\n"

// A SOUR directly under an INDI or FAM record is imported as a citation of the
// person or family as a whole and written back as a level-1 SOUR with all it
// held, in 5.5.1 and 7.0, and a re-import of the export yields the same (#1581).
func TestRoundTrip_RecordCitations(t *testing.T) {
	for _, version := range []gedcomgo.Version{gedcomgo.Version551, gedcomgo.Version70} {
		t.Run(string(version), func(t *testing.T) {
			result, first := importAndExportVersion(t, recordCitationsGedcom, version)
			if slices.ContainsFunc(result.Warnings, func(w string) bool { return strings.Contains(w, "not imported") }) {
				t.Errorf("import warnings = %q, want none of something not imported", result.Warnings)
			}
			if result.CitationsImported != 4 {
				t.Errorf("CitationsImported = %d, want 4", result.CitationsImported)
			}
			records := recordsByHead(first)
			for _, tc := range []struct{ record, want string }{
				{"0 @I1@ INDI", "1 SOUR @S1@\n2 PAGE person page\n"},
				{"0 @I1@ INDI", "3 DATE 3 MAR 1901\n3 TEXT Quoted from the entry.\n3 _WEB Y\n4 NOTE Kept in the data extension\n"},
				{"0 @I1@ INDI", "\n2 NOTE A note on the person citation.\n"},
				{"0 @I1@ INDI", "\n2 OBJE @O1@\n"},
				{"0 @I1@ INDI", "\n2 _APID 1,7602::2771226\n"},
				{"0 @I1@ INDI", "\n2 _FLAG x\n3 NOTE Kept in the extension\n"},
				{"0 @I1@ INDI", "1 SOUR @S2@\n2 PAGE second page\n"},
				{"0 @I1@ INDI", "2 SOUR @S1@\n3 PAGE birth page\n"},
				{"0 @F1@ FAM", "1 SOUR @S1@\n2 PAGE family page\n2 _APID 1,2222::33\n"},
			} {
				if !strings.Contains(records[tc.record], tc.want) {
					t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, first)
				}
			}
			again, second := importAndExportVersion(t, first, version)
			if again.CitationsImported != 4 {
				t.Errorf("re-import: CitationsImported = %d, want 4", again.CitationsImported)
			}
			if !maps.Equal(recordsByHead(second), records) {
				t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
			}
		})
	}
}

// A SOUR the import makes no citation of is named in a warning with its record
// and the tag it sits under; one it keeps draws none (#1581).
func TestImport_DroppedCitationWarns(t *testing.T) {
	const missing = `: no source "@S9@" in the file`
	for _, tc := range []struct{ name, indi, fam, want string }{
		{name: "under SEX", indi: "1 SEX M\n2 SOUR @S1@\n", want: `Individual @I1@: SOUR under SEX not imported: "@S1@"`},
		{name: "under a custom event", indi: "1 _MILT\n2 DATE 1918\n2 SOUR @S1@\n3 PAGE 4\n",
			want: `Individual @I1@: SOUR under _MILT not imported as a citation: "@S1@"`},
		{name: "in an extension under an event", indi: "1 BIRT\n2 DATE 1900\n2 _X\n3 SOUR @S1@\n",
			want: `Individual @I1@: SOUR under BIRT._X not imported as a citation: "@S1@"`},
		{name: "under an LDS ordinance", indi: "1 BAPL\n2 DATE 1910\n2 SOUR @S1@\n", want: `Individual @I1@: SOUR under BAPL not imported: "@S1@"`},
		{name: "under a family attribute", fam: "1 NCHI 2\n2 SOUR @S1@\n", want: `Family @F1@: SOUR under NCHI not imported: "@S1@"`},
		{name: "on the record, no such source", indi: "1 SOUR @S9@\n", want: "Individual @I1@: SOUR not imported" + missing},
		{name: "under an event, no such source", fam: "1 MARR\n2 DATE 1900\n2 SOUR @S9@\n", want: "Family @F1@: SOUR under MARR not imported" + missing},
		{name: "describing its source", indi: "1 SOUR Family bible\n", want: `Individual @I1@: SOUR not imported: "Family bible"`},
		{name: "naming no source", indi: "1 BIRT\n2 DATE 1900\n2 SOUR\n3 _APID 1,2::3\n", want: `Individual @I1@: SOUR under BIRT not imported: ""`},
		{name: "under an association with no such person", indi: "1 ASSO @I9@\n2 RELA Friend\n2 SOUR @S1@\n",
			want: `Individual @I1@: SOUR under ASSO not imported: "@S1@"`},
		{name: "under an association", indi: "1 ASSO @I2@\n2 RELA Friend\n2 SOUR @S1@\n"},
		{name: "under a family's association", fam: "1 ASSO @I2@\n2 RELA Friend\n2 SOUR @S1@\n"},
		{name: "under a family's association with no such person", fam: "1 ASSO @I9@\n2 RELA Friend\n2 SOUR @S1@\n",
			want: `Family @F1@: SOUR under ASSO not imported: "@S1@"`},
		{name: "under an event's association", indi: "1 BIRT\n2 DATE 1900\n2 ASSO @I2@\n3 RELA Friend\n3 SOUR @S1@\n"},
		{name: "under a dropped attribute's association", indi: "1 OCCU\n2 ASSO @I2@\n3 RELA Friend\n3 SOUR @S1@\n"},
		{name: "under an attribute", indi: "1 OCCU\n2 SOUR @S1@\n"},
		{name: "under a negated event", fam: "1 NO DIV\n2 SOUR @S1@\n"},
		{name: "on both records", indi: "1 SOUR @S1@\n", fam: "1 SOUR @S1@\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n" +
				"0 @I1@ INDI\n1 NAME John /Example/\n1 FAMS @F1@\n" + tc.indi +
				"0 @I2@ INDI\n1 NAME Ann /Example/\n1 FAMS @F1@\n" +
				"0 @F1@ FAM\n1 HUSB @I1@\n1 WIFE @I2@\n" + tc.fam +
				"0 @S1@ SOUR\n1 TITL Register\n0 TRLR\n"
			result, _ := importAndExportVersion(t, data, gedcomgo.Version551)
			got := citationWarnings(result.Warnings)
			var want []string
			if tc.want != "" {
				want = []string{tc.want}
			}
			if !slices.Equal(got, want) {
				t.Errorf("citation warnings = %q, want %q (all: %q)", got, want, result.Warnings)
			}
			if links := strings.Count(tc.indi+tc.fam, "SOUR"); result.CitationsImported != links-len(want) {
				t.Errorf("CitationsImported = %d of %d links, with %d warned about", result.CitationsImported, links, len(want))
			}
		})
	}
}

// citationWarnings returns the warnings of warnings that say a SOUR line was not
// imported, without the validator's own, which begin with their severity.
func citationWarnings(warnings []string) []string {
	var named []string
	for _, w := range warnings {
		if _, rest, ok := strings.Cut(w, ": "); ok && strings.HasPrefix(rest, "SOUR") && !strings.HasPrefix(w, "[") {
			named = append(named, w)
		}
	}
	return named
}

// Every SOUR line of every fixture is imported as a citation or named in a
// warning, and never both (#1581).
func TestImport_AccountsForEverySourceLink(t *testing.T) {
	files, err := filepath.Glob("../../testdata/gedcom-*/*.ged")
	if err != nil || len(files) == 0 {
		t.Fatalf("fixtures = %v, %v", files, err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			links := sourceLinks(t, file)
			f, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()
			result, _, _, _, citations, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), f)
			if err != nil {
				t.Skipf("not importable: %v", err)
			}
			if warned := citationWarnings(result.Warnings); len(citations)+len(warned) != links {
				t.Errorf("%d SOUR lines, %d imported and %d warned about: %q", links, len(citations), len(warned), warned)
			}
		})
	}
}

// sourceLinks counts the SOUR lines below the records of a GEDCOM file, its
// header's own SOUR left out.
func sourceLinks(t *testing.T, file string) int {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	links, header := 0, false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(strings.TrimPrefix(sc.Text(), "\uFEFF"))
		if len(fields) < 2 {
			continue
		}
		if fields[0] == "0" {
			header = fields[1] == "HEAD"
		} else if fields[1] == "SOUR" && !header {
			links++
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return links
}

// A warning repeats only the start of a long record pointer, tag or source, so
// a small file cannot make a very large import result (#1581).
func TestImport_DroppedCitationWarningsAreShort(t *testing.T) {
	const lines = 50
	long := strings.Repeat("X", 100_000)
	for name, sour := range map[string]string{
		"record":        strings.Repeat("1 SOUR\n", lines),
		"missing":       "1 SOUR @" + long + "@\n",
		"substructures": "1 _" + long + "\n2 _" + long + "\n" + strings.Repeat("3 SOUR @S1@\n", lines),
	} {
		t.Run(name, func(t *testing.T) {
			data := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n" +
				"0 @I" + long + "@ INDI\n1 NAME John /Example/\n" + sour +
				"0 @S1@ SOUR\n1 TITL Register\n0 TRLR\n"
			result, _, _, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			got := citationWarnings(result.Warnings)
			if want := strings.Count(sour, " SOUR"); len(got) != want {
				t.Fatalf("%d citation warnings, want %d", len(got), want)
			}
			for _, w := range got {
				if len(w) > 300 {
					t.Fatalf("a warning is %d bytes long: %.300q...", len(w), w)
				}
			}
		})
	}
}
