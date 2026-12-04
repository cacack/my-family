package gedcom_test

import (
	"slices"
	"testing"
)

// repositoryAddressGedcom is #1980's reproduction: a repository address on
// three lines, beside a person so the import accepts the file.
const repositoryAddressGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @R1@ REPO
1 NAME Example Archive
1 ADDR 1 Archive Road
2 CONT Floor 2
2 CONT Example City
0 @I1@ INDI
1 NAME Test /Person/
0 TRLR
`

// TestRoundTrip_RepositoryAddressLines checks that a repository's multi-line
// ADDR is exported as ADDR and two CONT lines, not joined into one, through
// two round trips (#1980). not_kept does not count CONT lines, so the lines
// are checked directly.
func TestRoundTrip_RepositoryAddressLines(t *testing.T) {
	want := []string{"1 ADDR 1 Archive Road", "2 CONT Floor 2", "2 CONT Example City"}
	_, first := importAndExport70(t, repositoryAddressGedcom)
	_, second := importAndExport70(t, first)
	for stage, out := range map[string]string{"first export": first, "second export": second} {
		block := eventBlock(out, "1 NAME Example Archive", want[0])
		if !slices.Equal(block, want) {
			t.Errorf("%s: REPO ADDR = %q, want %q\n%s", stage, block, want, out)
		}
	}
	validate70(t, second)
}
