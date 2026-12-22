package command

import (
	"reflect"
	"slices"
	"testing"

	"github.com/cacack/my-family/internal/gedcom"
)

// TestRecordCounts_CoversAllRecordTypes ties the record types an import
// counts to AllRecordTypes, which the API spec's step names are checked
// against (#2123).
func TestRecordCounts_CoversAllRecordTypes(t *testing.T) {
	parsed := parsedGedcom{
		persons:       make([]gedcom.PersonData, 1),
		families:      make([]gedcom.FamilyData, 1),
		sources:       make([]gedcom.SourceData, 1),
		citations:     make([]gedcom.CitationData, 1),
		repositories:  make([]gedcom.RepositoryData, 1),
		events:        make([]gedcom.EventData, 1),
		attributes:    make([]gedcom.AttributeData, 1),
		notes:         make([]gedcom.NoteData, 1),
		submitters:    make([]gedcom.SubmitterData, 1),
		associations:  make([]gedcom.AssociationData, 1),
		ldsOrdinances: make([]gedcom.LDSOrdinanceData, 1),
		media:         make([]gedcom.MediaData, 1),
	}
	var got []RecordType
	for _, r := range recordCounts(parsed) {
		got = append(got, r.Type)
	}
	if want := AllRecordTypes(); !slices.Equal(got, want) {
		t.Errorf("recordCounts types = %v, want AllRecordTypes %v", got, want)
	}

	// A record type added to parsedGedcom must be counted too.
	slicesOf := 0
	typ := reflect.TypeFor[parsedGedcom]()
	for i := range typ.NumField() {
		if typ.Field(i).Type.Kind() == reflect.Slice {
			slicesOf++
		}
	}
	if slicesOf != len(AllRecordTypes()) {
		t.Errorf("parsedGedcom has %d record slices, AllRecordTypes has %d", slicesOf, len(AllRecordTypes()))
	}
}
