package gedcom_test

import (
	"strings"
	"testing"
)

// datePhraseGedcom dates a person's record birth, a life event that is not a
// birth, death or marriage, and a family's record marriage with a value and a
// PHRASE, and a record death, a life event and a family event with an empty
// DATE and a PHRASE, which GEDCOM 7.0 allows (#1851).
const datePhraseGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @X_I100@ INDI
1 NAME John /Example/
1 BIRT
2 DATE 1900
3 PHRASE 02/11/1900
1 DEAT
2 DATE
3 PHRASE after the war
1 RESI
2 DATE 1910
3 PHRASE the year of the flood
1 OCCU Farmer
2 DATE
3 PHRASE in his youth
1 FAMS @X_F1@
0 @X_F1@ FAM
1 HUSB @X_I100@
1 MARR
2 DATE 1925
3 PHRASE about harvest time
1 ENGA
2 DATE
3 PHRASE that spring
0 TRLR
`

// TestRoundTrip_DatePhrase checks that a DATE's PHRASE, beside a value or an
// empty one, is in a 7.0 export under its date, on a person's and a family's
// record events and on life events, through two round trips (#1851).
func TestRoundTrip_DatePhrase(t *testing.T) {
	tests := []struct {
		marker, event string
		want          []string // the DATE and PHRASE lines under the event
	}{
		{marker: "@X_I100@ INDI", event: "1 BIRT", want: []string{"2 DATE 1900", "3 PHRASE 02/11/1900"}},
		{marker: "@X_I100@ INDI", event: "1 DEAT", want: []string{"2 DATE", "3 PHRASE after the war"}},
		{marker: "@X_I100@ INDI", event: "1 RESI", want: []string{"2 DATE 1910", "3 PHRASE the year of the flood"}},
		{marker: "@X_I100@ INDI", event: "1 OCCU Farmer", want: []string{"2 DATE", "3 PHRASE in his youth"}},
		{marker: "@X_F1@ FAM", event: "1 MARR", want: []string{"2 DATE 1925", "3 PHRASE about harvest time"}},
		{marker: "@X_F1@ FAM", event: "1 ENGA", want: []string{"2 DATE", "3 PHRASE that spring"}},
	}
	_, first := importAndExport70(t, datePhraseGedcom)
	_, second := importAndExport70(t, first)
	for stage, out := range map[string]string{"first export": first, "second export": second} {
		for _, tt := range tests {
			block := eventBlock(out, tt.marker, tt.event)
			if !strings.Contains(strings.Join(block, "\n"), strings.Join(tt.want, "\n")) {
				t.Errorf("%s: %s %q = %q, want it to hold %q", stage, tt.marker, tt.event, block, tt.want)
			}
		}
	}
	if second != first {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}

// TestRoundTrip_RangeDatePhrase checks that a PHRASE under a range or
// approximate date (BET/AND, FROM/TO, BEF, AFT) on a person's record birth
// and death and a family's record marriage is in a 7.0 export under the same
// date, through two round trips, and that not_kept no longer lists it (#1978).
func TestRoundTrip_RangeDatePhrase(t *testing.T) {
	dates := []struct{ value, phrase string }{
		{"BET 1890 AND 1950", "Est. 1890-1950"}, // the #1978 repro
		{"FROM 1890 TO 1950", "while he farmed"},
		{"BEF 1890", "before the census"},
		{"AFT 1950", "after the war"},
	}
	events := []struct{ marker, anchor, event string }{
		{"@I1@ INDI", "1 NAME John /Example/\n", "BIRT"},
		{"@I1@ INDI", "1 NAME John /Example/\n", "DEAT"},
		{"@F1@ FAM", "1 HUSB @I1@\n", "MARR"},
	}
	const base = "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @I1@ INDI\n1 NAME John /Example/\n1 FAMS @F1@\n" +
		"0 @F1@ FAM\n1 HUSB @I1@\n" +
		"0 TRLR\n"
	for _, d := range dates {
		for _, e := range events {
			t.Run(e.marker+" "+e.event+" "+d.value, func(t *testing.T) {
				dated := "1 " + e.event + "\n2 DATE " + d.value + "\n3 PHRASE " + d.phrase + "\n"
				in := strings.Replace(base, e.anchor, e.anchor+dated, 1)
				want := "2 DATE " + d.value + "\n3 PHRASE " + d.phrase

				result, first := importAndExport70(t, in)
				for _, nk := range result.NotKept {
					if strings.HasSuffix(nk.Path, ".DATE.PHRASE") {
						t.Errorf("not_kept lists %+v", nk)
					}
				}
				_, second := importAndExport70(t, first)
				for stage, out := range map[string]string{"first export": first, "second export": second} {
					block := eventBlock(out, e.marker, "1 "+e.event)
					if !strings.Contains(strings.Join(block, "\n"), want) {
						t.Errorf("%s: %s %s = %q, want it to hold %q", stage, e.marker, e.event, block, want)
					}
				}
				validate70(t, first)
			})
		}
	}
}

// TestExport_DatePhraseAt551 checks that a 5.5.1 export, which has no PHRASE,
// writes a phrase that dates an empty DATE as the date phrase "(<phrase>)"
// and one beside a value as an INT date (#1851).
func TestExport_DatePhraseAt551(t *testing.T) {
	out := importAndExport(t, datePhraseGedcom)
	for _, want := range []string{
		"1 BIRT\n2 DATE INT 1900 (02/11/1900)\n",
		"1 DEAT\n2 DATE (after the war)\n",
		"1 OCCU Farmer\n2 DATE (in his youth)\n",
		"1 ENGA\n2 DATE (that spring)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "PHRASE") {
		t.Errorf("5.5.1 export has a PHRASE:\n%s", out)
	}
}

// TestExport_BlankDatePhraseAt70 checks that a blank date phrase "()" keeps its
// DATE line at 7.0 rather than becoming a PHRASE with no DATE, which would
// export a dated record death as a bare "1 DEAT" (#1851).
func TestExport_BlankDatePhraseAt70(t *testing.T) {
	in := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME A /B/\n1 DEAT\n2 DATE ()\n1 RESI\n2 DATE ( )\n0 TRLR\n"
	_, out := importAndExport70(t, in)
	for _, want := range []string{"1 DEAT\n2 DATE ()\n", "1 RESI\n2 DATE ( )\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "PHRASE") {
		t.Errorf("export has a PHRASE for a blank phrase:\n%s", out)
	}
}
