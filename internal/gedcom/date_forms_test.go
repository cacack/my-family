package gedcom_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	gcgedcom "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
)

// v5DateForms are dates in forms only GEDCOM 5.5 has, with the lines a 7.0
// export writes for each (#1906).
var v5DateForms = []struct {
	stored string
	want70 string
	dual   string // for a dual year, how the 7.0 form is stored when read back
}{
	{stored: "44 BC", want70: "2 DATE 44 BCE\n"},
	{stored: "BET 44 B.C. AND 40 B.C.", want70: "2 DATE BET 44 BCE AND 40 BCE\n"},
	{stored: "@#DJULIAN@ 1700", want70: "2 DATE JULIAN 1700\n"},
	{stored: "@#DFRENCH R@ 11 NIVO 6", want70: "2 DATE FRENCH_R 11 NIVO 6\n"},
	{stored: "BET @#DJULIAN@ 1700 AND @#DGREGORIAN@ 1710", want70: "2 DATE BET JULIAN 1700 AND GREGORIAN 1710\n"},
	{stored: "INT @#DJULIAN@ 1700 (the old king's day)", want70: "2 DATE JULIAN 1700\n3 PHRASE the old king's day\n"},
	{stored: "(sometime in spring)", want70: "2 DATE\n3 PHRASE sometime in spring\n"},
	{stored: "11 FEB 1731/32", want70: "2 DATE 11 FEB 1732\n3 PHRASE 11 FEB 1731/32\n", dual: "INT 11 FEB 1732 (11 FEB 1731/32)"},
	{stored: "1699/00", want70: "2 DATE 1700\n3 PHRASE 1699/00\n", dual: "INT 1700 (1699/00)"},
	{stored: "BET 1731/32 AND 1740/41", want70: "2 DATE BET 1732 AND 1741\n3 PHRASE BET 1731/32 AND 1740/41\n", dual: "BET 1732 AND 1741 (BET 1731/32 AND 1740/41)"},
	{stored: "INT 11 FEB 1731/32 (Old Style)", want70: "2 DATE 11 FEB 1732\n3 PHRASE 11 FEB 1731/32 (Old Style)\n", dual: "INT 11 FEB 1732 (11 FEB 1731/32 (Old Style))"},
	{stored: "@#DJULIAN@ 11 FEB 1731/32", want70: "2 DATE JULIAN 11 FEB 1732\n3 PHRASE @@#DJULIAN@ 11 FEB 1731/32\n", dual: "INT JULIAN 11 FEB 1732 (@#DJULIAN@ 11 FEB 1731/32)"},
	{stored: "24 MAR 1731/32", want70: "2 DATE 24 MAR 1732\n3 PHRASE 24 MAR 1731/32\n", dual: "INT 24 MAR 1732 (24 MAR 1731/32)"},
	{stored: "25 MAR 1731/32", want70: "2 DATE 25 MAR 1731\n3 PHRASE 25 MAR 1731/32\n", dual: "INT 25 MAR 1731 (25 MAR 1731/32)"},
	{stored: "1 APR 1700/01", want70: "2 DATE 1 APR 1700\n3 PHRASE 1 APR 1700/01\n", dual: "INT 1 APR 1700 (1 APR 1700/01)"},
	{stored: "BET 1 JAN 1700/01 AND 1 APR 1701/02", want70: "2 DATE BET 1 JAN 1701 AND 1 APR 1701\n3 PHRASE BET 1 JAN 1700/01 AND 1 APR 1701/02\n", dual: "BET 1 JAN 1701 AND 1 APR 1701 (BET 1 JAN 1700/01 AND 1 APR 1701/02)"},
	{stored: "45/44 BC", want70: "2 DATE 44 BCE\n3 PHRASE 45/44 BC\n", dual: "INT 44 BCE (45/44 BC)"},
	{stored: "1 APR 45/44 BC", want70: "2 DATE 1 APR 45 BCE\n3 PHRASE 1 APR 45/44 BC\n", dual: "INT 1 APR 45 BCE (1 APR 45/44 BC)"},
	{stored: "FROM 1731/32", want70: "2 DATE FROM 1732\n3 PHRASE FROM 1731/32\n", dual: "FROM 1732 (FROM 1731/32)"},
	{stored: "TO 1731/32", want70: "2 DATE TO 1732\n3 PHRASE TO 1731/32\n", dual: "TO 1732 (TO 1731/32)"},
	{stored: "FROM 1700 TO 1731/32", want70: "2 DATE FROM 1700 TO 1732\n3 PHRASE FROM 1700 TO 1731/32\n", dual: "FROM 1700 TO 1732 (FROM 1700 TO 1731/32)"},
	{stored: "INT 1731/32", want70: "2 DATE 1732\n3 PHRASE INT 1731/32\n", dual: "INT 1732 (INT 1731/32)"},
	{stored: "1850/60", want70: "2 DATE\n3 PHRASE 1850/60\n", dual: "(1850/60)"},
	{stored: "BET 1850/60 AND 1870", want70: "2 DATE\n3 PHRASE BET 1850/60 AND 1870\n", dual: "(BET 1850/60 AND 1870)"},
	{stored: "1731/32 BC", want70: "2 DATE\n3 PHRASE 1731/32 BC\n", dual: "(1731/32 BC)"},
}

// datedFacts is a 5.5.1 file with date on a birth, an attribute, an LDS
// ordinance and a marriage.
func datedFacts(date string) string {
	return "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n2 FORM LINEAGE-LINKED\n1 CHAR UTF-8\n" +
		"0 @I1@ INDI\n1 NAME A /B/\n1 BIRT\n2 DATE " + date + "\n1 OCCU Farmer\n2 DATE " + date + "\n1 BAPL\n2 DATE " + date + "\n1 FAMS @F1@\n" +
		"0 @F1@ FAM\n1 HUSB @I1@\n1 MARR\n2 DATE " + date + "\n0 TRLR\n"
}

func importedBirth(t *testing.T, data string) (string, *gedcom.ImportResult) {
	t.Helper()
	result, persons, _, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(data))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(persons) != 1 {
		t.Fatalf("persons = %d, want 1", len(persons))
	}
	return persons[0].BirthDate, result
}

func TestRoundTrip_V5DateFormsAt70(t *testing.T) {
	for _, tt := range v5DateForms {
		t.Run(tt.stored, func(t *testing.T) {
			_, out := importAndExport70(t, datedFacts(tt.stored))
			for _, owner := range []string{"1 BIRT\n", "1 OCCU Farmer\n", "1 BAPL\n", "1 MARR\n"} {
				if !strings.Contains(out, owner+tt.want70) {
					t.Errorf("export lacks %q:\n%s", owner+tt.want70, out)
				}
			}
			validate70(t, out)

			back, result := importedBirth(t, out)
			for _, w := range result.Warnings {
				if strings.Contains(w, "DATE_V5_FORM") {
					t.Errorf("re-import warns %q", w)
				}
			}
			// Raw is the text as written, which the version's form changes.
			reads := tt.stored
			if tt.dual != "" {
				reads = tt.dual
			}
			got, want := domain.ParseGenDate(back), domain.ParseGenDate(reads)
			got.Raw, want.Raw = "", ""
			if !reflect.DeepEqual(got, want) {
				t.Errorf("re-imported %q reads as %q, want %q (%+v, want %+v)", back, got.Format(), want.Format(), got, want)
			}

			// A second 7.0 export has nothing left to rewrite.
			if _, again := importAndExport70(t, out); !strings.Contains(again, "1 BIRT\n"+tt.want70) {
				t.Errorf("second export lacks %q:\n%s", tt.want70, again)
			}
		})
	}
}

// TestImport_V5DateFormWarning checks that the import does report a 5.5-only
// date form in a 7.0 file, so its absence above means something.
func TestImport_V5DateFormWarning(t *testing.T) {
	_, result := importedBirth(t, "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME A /B/\n1 BIRT\n2 DATE 44 BC\n0 TRLR\n")
	if !strings.Contains(strings.Join(result.Warnings, "\n"), "DATE_V5_FORM") {
		t.Errorf("warnings = %q, want a DATE_V5_FORM", result.Warnings)
	}
}

func TestExport_V5DateFormsKeptAt55(t *testing.T) {
	for _, version := range []gcgedcom.Version{gcgedcom.Version55, gcgedcom.Version551} {
		for _, tt := range v5DateForms {
			t.Run(string(version)+" "+tt.stored, func(t *testing.T) {
				_, out := importAndExportVersion(t, datedFacts(tt.stored), version)
				if got := strings.Count(out, "2 DATE "+tt.stored+"\n"); got != 4 {
					t.Errorf("export has %q %d times, want 4:\n%s", tt.stored, got, out)
				}
				if strings.Contains(out, "PHRASE") {
					t.Errorf("export has a PHRASE:\n%s", out)
				}
			})
		}
	}
}

// TestExport_UnreadDatesKeptAt70 checks that a date with no 7.0 form keeps
// its text at 7.0, beside dates that are rewritten.
func TestExport_UnreadDatesKeptAt70(t *testing.T) {
	in := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME A /B/\n" +
		"1 RESI\n2 DATE the wet summer\n1 RESI\n2 DATE ()\n1 RESI\n1 RESI\n2 DATE 44 BC\n1 RESI\n2 DATE 1850\n0 TRLR\n"
	_, out := importAndExport70(t, in)
	for _, want := range []string{"2 DATE the wet summer\n", "2 DATE ()\n", "2 DATE 44 BCE\n", "2 DATE 1850\n"} {
		if strings.Count(out, want) != 1 {
			t.Errorf("export does not have %q once:\n%s", want, out)
		}
	}
}
