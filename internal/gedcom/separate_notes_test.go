package gedcom_test

import (
	"maps"
	"strings"
	"testing"
)

// separateNotesGedcom is the fixture of #1859: two NOTEs under a person,
// under a death, under a source, under a name, under a family and its
// marriage, and under an event, plus a note holding a blank line.
const separateNotesGedcom = "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
	"0 @X_I100@ INDI\n1 NAME John /Example/\n" +
	"2 NOTE First note on the name.\n2 NOTE Second note on the name.\n" +
	"1 DEAT\n2 DATE 4 JUL 1970\n" +
	"2 NOTE First note on the death.\n2 NOTE Second note on the death.\n" +
	"1 BURI\n2 DATE 8 JUL 1970\n" +
	"2 NOTE First note on the burial.\n2 NOTE Second note on the burial.\n" +
	"1 NOTE First note on the person.\n1 NOTE Second note on the person.\n" +
	"1 NOTE A note with a blank line.\n2 CONT\n2 CONT After the blank line.\n" +
	"1 FAMS @X_F1@\n" +
	"0 @X_F1@ FAM\n1 HUSB @X_I100@\n1 MARR\n2 DATE 1940\n" +
	"2 NOTE First note on the marriage.\n2 NOTE Second note on the marriage.\n" +
	"1 NOTE First note on the family.\n1 NOTE Second note on the family.\n" +
	"0 @X_S1@ SOUR\n1 TITL An example source\n" +
	"1 NOTE First note on the source.\n1 NOTE Second note on the source.\n" +
	"0 TRLR\n"

// Each NOTE of a record, event or name stays a NOTE of its own through a
// GEDCOM 7.0 round trip, in file order, and a note holding a blank line stays
// one note (#1859).
func TestRoundTrip_SeparateNotesStaySeparate(t *testing.T) {
	_, first := importAndExport70(t, separateNotesGedcom)
	records := recordsByHead(first)
	for _, tc := range []struct{ record, want string }{
		{"0 @X_I100@ INDI", "2 NOTE First note on the name.\n2 NOTE Second note on the name.\n"},
		{"0 @X_I100@ INDI", "2 NOTE First note on the death.\n2 NOTE Second note on the death.\n"},
		{"0 @X_I100@ INDI", "2 NOTE First note on the burial.\n2 NOTE Second note on the burial.\n"},
		{"0 @X_I100@ INDI", "1 NOTE First note on the person.\n1 NOTE Second note on the person.\n" +
			"1 NOTE A note with a blank line.\n2 CONT\n2 CONT After the blank line.\n"},
		{"0 @X_F1@ FAM", "2 NOTE First note on the marriage.\n2 NOTE Second note on the marriage.\n"},
		{"0 @X_F1@ FAM", "1 NOTE First note on the family.\n1 NOTE Second note on the family.\n"},
		{"0 @X_S1@ SOUR", "1 NOTE First note on the source.\n1 NOTE Second note on the source.\n"},
	} {
		if !strings.Contains(records[tc.record], tc.want) {
			t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, first)
		}
	}
	if got := strings.Count(first, " NOTE "); got != 15 {
		t.Errorf("export has %d NOTE lines, want the fixture's 15:\n%s", got, first)
	}
	if _, second := importAndExport70(t, first); !maps.Equal(recordsByHead(second), records) {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}
