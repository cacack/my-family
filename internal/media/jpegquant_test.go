package media

import (
	"slices"
	"testing"
)

// The tables of a segment follow one another, each a byte or two to a value,
// and one that is cut short or has no place is refused.
func TestReducedJPEG_QuantTables(t *testing.T) {
	narrow := append([]byte{0x00, 7}, make([]byte, 63)...)
	wide := append([]byte{0x13, 0x01, 0x02}, make([]byte, 126)...)

	d := &reducedJPEG{}
	if err := d.quantTables(slices.Concat(narrow, wide)); err != nil {
		t.Fatalf("two whole tables: %v", err)
	}
	if want := [4]int32{7, 0, 0, 0x102}; d.quantDC != want {
		t.Errorf("DC values = %v, want %v", d.quantDC, want)
	}

	for name, segment := range map[string][]byte{
		"a table cut short":                narrow[:64],
		"a wide table cut short":           wide[:128],
		"a byte left after a table":        slices.Concat(narrow, []byte{0}),
		"a table number that is too large": append([]byte{0x04}, narrow[1:]...),
	} {
		if err := (&reducedJPEG{}).quantTables(segment); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
