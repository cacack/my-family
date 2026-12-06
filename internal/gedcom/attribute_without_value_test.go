package gedcom_test

import (
	"slices"
	"strings"
	"testing"
)

// attributeWithoutValueGedcom holds attributes with no value of their own,
// which GEDCOM 7.0 allows when they have substructures: a FACT typed Origin
// with a place, as in #1854, and one with a date and a cited source. The OCCU
// has neither a value nor a substructure, so it is not imported.
const attributeWithoutValueGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @S1@ SOUR
1 TITL Parish register
0 @X_I100@ INDI
1 NAME John /Example/
1 FACT
2 TYPE Origin
2 PLAC Ireland
0 @X_I101@ INDI
1 NAME Mary /Example/
1 FACT
2 TYPE Emigration permit
2 DATE 1850
2 SOUR @S1@
3 PAGE folio 12
1 OCCU
0 TRLR
`

// TestRoundTrip_AttributeWithoutValue checks that an attribute with no value
// and a TYPE, place, date or citation is in a 7.0 export with them, through
// two round trips, and that one with nothing beneath it is still refused with
// its warning (#1854).
func TestRoundTrip_AttributeWithoutValue(t *testing.T) {
	tests := []struct {
		marker string
		want   []string // the FACT block in the export
	}{
		{marker: "@X_I100@ INDI", want: []string{"1 FACT", "2 TYPE Origin", "2 PLAC Ireland"}},
		{marker: "@X_I101@ INDI", want: []string{"1 FACT", "2 TYPE Emigration permit", "2 DATE 1850", "2 SOUR @S1@", "3 PAGE folio 12"}},
	}
	result, first := importAndExport70(t, attributeWithoutValueGedcom)
	_, second := importAndExport70(t, first)
	for stage, out := range map[string]string{"first export": first, "second export": second} {
		for _, tt := range tests {
			block := eventBlock(out, tt.marker, "1 FACT")
			for _, line := range tt.want {
				if !slices.Contains(block, line) {
					t.Errorf("%s: %s FACT = %q, want it to hold %q", stage, tt.marker, block, line)
				}
			}
		}
		if strings.Contains(out, "1 OCCU") {
			t.Errorf("%s: exports the OCCU that has no value and no substructure:\n%s", stage, out)
		}
	}
	// Records are exported in the order of their new IDs, so compare them as
	// sets.
	if got, want := sortedRecords(second), sortedRecords(first); !slices.Equal(got, want) {
		t.Errorf("second export's records differ from the first's:\n%s\nfirst:\n%s", second, first)
	}

	warning := "Individual @X_I101@: attribute OCCU has no value, not imported"
	if !slices.Contains(result.Warnings, warning) {
		t.Errorf("warnings = %q, want %q", result.Warnings, warning)
	}
	for _, w := range result.Warnings {
		if strings.Contains(w, "attribute FACT") {
			t.Errorf("unexpected warning %q", w)
		}
	}
}

// sortedRecords returns each level-0 record of out as one string, sorted.
func sortedRecords(out string) []string {
	var records []string
	for _, r := range gedcomRecords(out) {
		records = append(records, strings.Join(r, "\n"))
	}
	slices.Sort(records)
	return records
}
