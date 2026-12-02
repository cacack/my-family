package gedcom_test

import (
	"strings"
	"testing"
)

// recordIdentifiersGedcom is the fixture of #1856: a person with a typed REFN,
// a UID and a CHAN, and a family with an untyped REFN.
const recordIdentifiersGedcom = "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
	"0 @X_I100@ INDI\n1 NAME John /Example/\n1 REFN 12345\n2 TYPE Record number\n" +
	"1 UID bbcc0025-34cb-4542-8cfb-45ba201c9c2c\n1 CHAN\n2 DATE 1 JAN 2020\n3 TIME 12:00:00\n1 FAMS @X_F1@\n" +
	"0 @X_F1@ FAM\n1 HUSB @X_I100@\n1 REFN 77\n1 UID 0b1d9a3e-6a2f-4e47-9f0b-2c1f5e8d7a11\n0 TRLR\n"

// A person's and a family's REFNs, with their TYPE, and UIDs are kept through
// a GEDCOM 7.0 round trip, in file order, and the export is stable (#1856).
func TestRoundTrip_RecordReferenceNumbersAndUIDs(t *testing.T) {
	_, first := importAndExport70(t, recordIdentifiersGedcom)
	records := map[string]string{}
	for _, rec := range gedcomRecords(first) {
		records[rec[0]] = strings.Join(rec, "\n") + "\n"
	}
	for _, tc := range []struct{ record, want string }{
		{"0 @X_I100@ INDI", "1 REFN 12345\n2 TYPE Record number\n1 UID bbcc0025-34cb-4542-8cfb-45ba201c9c2c\n"},
		{"0 @X_F1@ FAM", "1 REFN 77\n1 UID 0b1d9a3e-6a2f-4e47-9f0b-2c1f5e8d7a11\n"},
	} {
		if !strings.Contains(records[tc.record], tc.want) {
			t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, first)
		}
	}
	if _, second := importAndExport70(t, first); second != first {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}

// Several REFNs and UIDs on one record are all kept, in file order (#1856).
func TestRoundTrip_SeveralReferenceNumbersAndUIDsKeepTheirOrder(t *testing.T) {
	_, out := importAndExport70(t, "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Example/\n"+
		"1 REFN B2\n1 REFN A1\n2 TYPE Card\n1 UID u-2\n1 UID u-1\n0 TRLR\n")
	if want := "1 REFN B2\n1 REFN A1\n2 TYPE Card\n1 UID u-2\n1 UID u-1\n"; !strings.Contains(out, want) {
		t.Errorf("export has no\n%s\nin:\n%s", want, out)
	}
}

// A record's CHAN is replaced by the app's own change history: the import
// says so in one warning counting the people and families that had one, and
// the export writes no CHAN (#1856).
func TestImport_RecordChangeDateIsReplacedWithAWarning(t *testing.T) {
	data := strings.Replace(recordIdentifiersGedcom, "1 REFN 77\n", "1 REFN 77\n1 CHAN\n2 DATE 2 FEB 2021\n", 1)
	data = strings.Replace(data, "0 TRLR\n", "0 @I2@ INDI\n1 NAME Ann /Example/\n0 TRLR\n", 1)
	result, out := importAndExport70(t, data)
	want := "CHAN change dates not imported on 2 people and families"
	var found int
	for _, w := range result.Warnings {
		if strings.Contains(w, "CHAN") {
			found++
			if !strings.Contains(w, want) {
				t.Errorf("warning = %q, want it to contain %q", w, want)
			}
		}
	}
	if found != 1 {
		t.Errorf("warnings = %q, want one about CHAN", result.Warnings)
	}
	if strings.Contains(out, "CHAN") || strings.Contains(out, "1 JAN 2020") {
		t.Errorf("export writes the imported CHAN:\n%s", out)
	}

	// A file without CHAN gets no such warning.
	result, _ = importAndExport70(t, "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Example/\n0 TRLR\n")
	for _, w := range result.Warnings {
		if strings.Contains(w, "CHAN") {
			t.Errorf("warning without a CHAN: %q", w)
		}
	}
}
