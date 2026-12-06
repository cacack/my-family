package gedcom_test

import (
	"maps"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
)

// ldsOrdinanceNotesGedcom has an inline NOTE or a NOTE pointer under a
// person's BAPL, ENDL and SLGC and a family's SLGS (#1982).
const ldsOrdinanceNotesGedcom = "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
	"0 @I1@ INDI\n1 NAME John /Example/\n1 FAMC @F1@\n" +
	"1 BAPL\n2 DATE 1 JAN 1950\n2 NOTE An ordinance note\n" +
	"1 ENDL\n2 DATE 2 JAN 1950\n2 NOTE Endowment note\n3 CONT second line\n" +
	"1 SLGC\n2 DATE 3 JAN 1950\n2 FAMC @F1@\n2 SNOTE @N1@\n" +
	"0 @I2@ INDI\n1 NAME Mary /Example/\n1 FAMS @F1@\n" +
	"0 @F1@ FAM\n1 WIFE @I2@\n1 CHIL @I1@\n1 SLGS\n2 DATE 4 JAN 1950\n2 NOTE Sealing note\n2 SNOTE @N1@\n" +
	"0 @N1@ SNOTE A shared note\n" +
	"0 TRLR\n"

// A NOTE under an LDS ordinance, inline or a pointer, is kept with no
// warning, not counted in not_kept and written back under it, and the export
// is stable (#1982).
func TestRoundTrip_LDSOrdinanceNotes(t *testing.T) {
	result, first := importAndExport70(t, ldsOrdinanceNotesGedcom)
	for _, w := range result.Warnings {
		if strings.Contains(w, "NOTE") {
			t.Errorf("import warns about a kept note: %q", w)
		}
	}
	for _, n := range result.NotKept {
		if strings.HasSuffix(n.Path, "NOTE") {
			t.Errorf("not_kept lists %s (%d)", n.Path, n.Count)
		}
	}
	records := recordsByHead(first)
	for _, tc := range []struct{ record, want string }{
		{"0 @I1@ INDI", "1 BAPL\n2 DATE 1 JAN 1950\n2 NOTE An ordinance note\n"},
		{"0 @I1@ INDI", "1 ENDL\n2 DATE 2 JAN 1950\n2 NOTE Endowment note\n3 CONT second line\n"},
		{"0 @I1@ INDI", "1 SLGC\n2 DATE 3 JAN 1950\n2 FAMC @F1@\n2 SNOTE @N1@\n"},
		// gedcom-go writes pointers before inline notes.
		{"0 @F1@ FAM", "1 SLGS\n2 DATE 4 JAN 1950\n2 SNOTE @N1@\n2 NOTE Sealing note\n"},
	} {
		if !strings.Contains(records[tc.record], tc.want) {
			t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, first)
		}
	}
	validate70(t, first)
	if _, second := importAndExport70(t, first); !maps.Equal(recordsByHead(second), records) {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}

// A 5.5.1 export writes an ordinance's notes too, a shared-note pointer as a
// NOTE pointer (#1982).
func TestRoundTrip_LDSOrdinanceNotes551(t *testing.T) {
	_, out := importAndExportVersion(t, ldsOrdinanceNotesGedcom, gedcomgo.Version551)
	records := recordsByHead(out)
	for _, tc := range []struct{ record, want string }{
		{"0 @I1@ INDI", "1 BAPL\n2 DATE 1 JAN 1950\n2 NOTE An ordinance note\n"},
		{"0 @F1@ FAM", "2 NOTE @N1@\n2 NOTE Sealing note\n"},
	} {
		if !strings.Contains(records[tc.record], tc.want) {
			t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, out)
		}
	}
}
