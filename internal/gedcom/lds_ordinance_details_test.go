package gedcom_test

import (
	"maps"
	"strings"
	"testing"
)

// ldsOrdinanceDetailsGedcom is the fixture of #1857: a BAPL with coordinates
// under its place, an SLGC naming its family and a status date, and an SLGS
// with a status date and, under it, a time (#1938).
const ldsOrdinanceDetailsGedcom = "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
	"0 @X_I100@ INDI\n1 NAME John /Example/\n" +
	"1 BAPL\n2 DATE 1 JAN 1990\n2 PLAC Salt Lake City, Salt Lake, Utah, USA\n3 MAP\n4 LATI N40.7608\n4 LONG W111.8910\n" +
	"1 SLGC\n2 DATE 2 JAN 1990\n2 FAMC @X_F1@\n2 STAT COMPLETED\n3 DATE 2 JAN 1990\n" +
	"1 FAMC @X_F1@\n" +
	"0 @X_I101@ INDI\n1 NAME Mary /Sample/\n1 FAMS @X_F1@\n" +
	"0 @X_F1@ FAM\n1 WIFE @X_I101@\n1 CHIL @X_I100@\n" +
	"1 SLGS\n2 DATE 3 JAN 1990\n2 STAT COMPLETED\n3 DATE 4 JAN 1990\n4 TIME 10:00\n" +
	"0 TRLR\n"

// An SLGC's FAMC, an ordinance's STAT.DATE, on a person's SLGC and a
// family's SLGS, the TIME under the SLGS's STAT.DATE (#1938), and the MAP
// under a BAPL's PLAC are kept through a GEDCOM 7.0 round trip, and the
// export is stable (#1857).
func TestRoundTrip_LDSOrdinanceFamilyAndStatusDate(t *testing.T) {
	result, first := importAndExport70(t, ldsOrdinanceDetailsGedcom)
	if len(result.Warnings) != 0 {
		t.Errorf("import warnings = %q, want none", result.Warnings)
	}
	records := recordsByHead(first)
	for _, tc := range []struct{ record, want string }{
		// gedcom-go writes the FAMC after the STAT.
		{"0 @X_I100@ INDI", "1 SLGC\n2 DATE 2 JAN 1990\n2 STAT COMPLETED\n3 DATE 2 JAN 1990\n2 FAMC @X_F1@\n"},
		{"0 @X_F1@ FAM", "1 SLGS\n2 DATE 3 JAN 1990\n2 STAT COMPLETED\n3 DATE 4 JAN 1990\n4 TIME 10:00\n"},
	} {
		if !strings.Contains(records[tc.record], tc.want) {
			t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, first)
		}
	}
	// People are exported in no fixed order, so the records are compared.
	if _, second := importAndExport70(t, first); !maps.Equal(recordsByHead(second), records) {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}

	t.Run("BAPL place coordinates", func(t *testing.T) {
		want := "2 PLAC Salt Lake City, Salt Lake, Utah, USA\n3 MAP\n4 LATI N40.7608\n4 LONG W111.8910\n"
		if !strings.Contains(records["0 @X_I100@ INDI"], want) {
			t.Errorf("BAPL has no\n%s\nin:\n%s", want, first)
		}
	})
}

// A FAMC that names no family in the file, or sits under an ordinance other
// than SLGC, is dropped with a warning; the ordinance itself is kept (#1857).
func TestImport_LDSOrdinanceFamilyNotKeptWarns(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Example/\n" +
		"1 SLGC\n2 FAMC @F9@\n1 ENDL\n2 FAMC @F1@\n" +
		"0 @F1@ FAM\n1 CHIL @I1@\n0 TRLR\n"
	result, out := importAndExport70(t, data)
	for _, want := range []string{
		"Individual @I1@: SLGC family @F9@ not found",
		"Individual @I1@: FAMC @F1@ under ENDL not imported",
	} {
		var found bool
		for _, w := range result.Warnings {
			found = found || strings.Contains(w, want)
		}
		if !found {
			t.Errorf("warnings = %q, want one containing %q", result.Warnings, want)
		}
	}
	if result.LDSOrdinancesImported != 2 {
		t.Errorf("LDSOrdinancesImported = %d, want 2", result.LDSOrdinancesImported)
	}
	if strings.Contains(out, "2 FAMC") {
		t.Errorf("export writes a dropped ordinance FAMC:\n%s", out)
	}
}

// recordsByHead maps each level-0 line of out to its record's text.
func recordsByHead(out string) map[string]string {
	records := map[string]string{}
	for _, rec := range gedcomRecords(out) {
		records[rec[0]] = strings.Join(rec, "\n") + "\n"
	}
	return records
}

// A MAP under an ordinance PLAC that names no place cannot be written back,
// since an ordinance PLAC is written only from its name, so it is dropped
// with a warning rather than reported as kept (#1857).
func TestImport_LDSOrdinanceNamelessPlaceCoordinatesDropped(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Example/\n" +
		"1 BAPL\n2 DATE 1 JAN 1990\n2 PLAC\n3 MAP\n4 LATI N40.7608\n4 LONG W111.8910\n0 TRLR\n"
	result, out := importAndExport70(t, data)
	want := "Individual @I1@: BAPL coordinates have no place name; dropped"
	var found bool
	for _, w := range result.Warnings {
		found = found || strings.Contains(w, want)
	}
	if !found {
		t.Errorf("warnings = %q, want one containing %q", result.Warnings, want)
	}
	if strings.Contains(out, "MAP") {
		t.Errorf("export writes a dropped ordinance MAP:\n%s", out)
	}
}
