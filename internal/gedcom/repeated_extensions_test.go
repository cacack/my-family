package gedcom_test

import (
	"maps"
	"strings"
	"testing"
)

// repeatedExtensionsGedcom repeats an extension tag on a person, on a family
// and under a CHIL child link (#1979), and holds a second CHIL of the same
// child with an extension of its own.
const repeatedExtensionsGedcom = "0 HEAD\n1 GEDC\n2 VERS 7.0\n1 SCHMA\n" +
	"2 TAG _MOOD https://example.com/_MOOD\n2 TAG _CX https://example.com/_CX\n2 TAG _FAMX https://example.com/_FAMX\n" +
	"0 @I1@ INDI\n1 NAME John /Example/\n1 _MOOD first\n1 _MOOD second\n2 _SUB under second\n" +
	"0 @I2@ INDI\n1 NAME Ann /Example/\n" +
	"0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I2@\n2 _CX one\n2 _CX two\n1 _FAMX alpha\n1 _FAMX beta\n" +
	"0 TRLR\n"

// A repeated extension tag on a person, a family and a child link comes back
// with every line, in order, and the export is stable (#1979).
func TestRoundTrip_RepeatedExtensions(t *testing.T) {
	result, first := importAndExport70(t, repeatedExtensionsGedcom)
	records := recordsByHead(first)
	for _, tc := range []struct{ record, want string }{
		{"0 @I1@ INDI", "1 _MOOD first\n1 _MOOD second\n2 _SUB under second\n"},
		{"0 @F1@ FAM", "1 CHIL @I2@\n2 _CX one\n2 _CX two\n"},
		{"0 @F1@ FAM", "1 _FAMX alpha\n1 _FAMX beta\n"},
	} {
		if !strings.Contains(records[tc.record], tc.want) {
			t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, first)
		}
	}
	for _, n := range result.NotKept {
		if strings.Contains(n.Path, "_MOOD") || strings.Contains(n.Path, "_CX") || strings.Contains(n.Path, "_FAMX") {
			t.Errorf("not_kept lists %s (%d)", n.Path, n.Count)
		}
	}
	validate70(t, first)
	if _, second := importAndExport70(t, first); !maps.Equal(recordsByHead(second), records) {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}

// The family keeps one link per child, so the extensions under a second CHIL
// of the same child are kept under the one CHIL it writes, not lost (#1979).
func TestRoundTrip_SecondChildLinkExtensionsKept(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n1 SCHMA\n2 TAG _CX https://example.com/_CX\n" +
		"0 @I1@ INDI\n1 NAME John /Example/\n1 FAMS @F1@\n" +
		"0 @I2@ INDI\n1 NAME Ann /Example/\n1 FAMC @F1@\n" +
		"0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I2@\n2 _CX one\n1 CHIL @I2@\n2 _CX two\n0 TRLR\n"
	result, out := importAndExport70(t, data)
	if want := "1 CHIL @I2@\n2 _CX one\n2 _CX two\n"; !strings.Contains(out, want) {
		t.Errorf("export has no\n%s\nin:\n%s", want, out)
	}
	for _, n := range result.NotKept {
		if n.Path == "FAM.CHIL._CX" {
			t.Errorf("not_kept lists %s (%d)", n.Path, n.Count)
		}
	}
}

// When one of two lines at a tag path is lost, not_kept counts the one lost
// even though the other is kept: here gedcom-go reads one _APID of a citation
// (https://github.com/cacack/gedcom-go/issues/1101), the #1979 repro.
func TestImportNotKept_CountsPartlyLostRepeat(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n1 SCHMA\n2 TAG _APID https://example.com/_APID\n" +
		"0 @I1@ INDI\n1 NAME John /Example/\n2 SOUR @S1@\n3 PAGE p. 1\n3 _APID 1,100::1\n3 _APID 1,100::2\n" +
		"0 @S1@ SOUR\n1 TITL Example Register\n0 TRLR\n"
	result, out := importAndExport70(t, data)
	if n := strings.Count(out, "3 _APID "); n != 1 {
		t.Fatalf("export has %d _APID lines, want the 1 gedcom-go reads; if the upstream fix landed, assert both here", n)
	}
	for _, n := range result.NotKept {
		if n.Path == "INDI.NAME.SOUR._APID" {
			if n.Count != 1 {
				t.Errorf("not_kept counts %d at %s, want 1", n.Count, n.Path)
			}
			return
		}
	}
	t.Errorf("not_kept has no INDI.NAME.SOUR._APID: %v", result.NotKept)
}
