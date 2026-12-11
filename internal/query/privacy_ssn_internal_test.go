package query

import (
	"reflect"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/repository"
)

// TestMaskCitationSSNs_CoversEveryTextField fails when a string field is
// added to CitationReadModel without a decision on masking it (#1827): every
// string field is either masked or listed here as holding no free text.
func TestMaskCitationSSNs_CoversEveryTextField(t *testing.T) {
	notText := map[string]bool{
		"SourceTitle": true, "FactType": true, "SourceQuality": true, "InformantType": true,
		"EvidenceType": true, "EntryDate": true, "TemplateID": true, "GedcomXref": true, "Restriction": true,
	}
	const ssn = "123-45-6789"
	var c repository.CitationReadModel
	rv := reflect.ValueOf(&c).Elem()
	for i := range rv.NumField() {
		if rv.Field(i).Kind() == reflect.String {
			rv.Field(i).SetString(ssn)
		}
	}
	masked := reflect.ValueOf(maskCitationSSNs(c))
	for i := range rv.NumField() {
		f := rv.Type().Field(i)
		if f.Type.Kind() != reflect.String || notText[f.Name] {
			continue
		}
		if strings.Contains(masked.Field(i).String(), ssn) {
			t.Errorf("CitationReadModel.%s is not masked: mask it in maskCitationSSNs or list it as not text", f.Name)
		}
	}
}

// A template field holding a number after a line break is stored as JSON,
// where the break is the escape \n; the number must still be masked in the
// read model and in a merge conflict's encoded value (#1827).
func TestMaskCitationSSNs_TemplateFieldsAfterAnEscape(t *testing.T) {
	const stored = `{"number":"Number:\n123-45-6789"}`
	const want = `{"number":"Number:\n***-**-6789"}`
	if got := maskCitationSSNs(repository.CitationReadModel{FieldsJSON: stored}).FieldsJSON; got != want {
		t.Errorf("FieldsJSON = %s, want %s", got, want)
	}
	value := stored
	got := maskConflictSSNs([]MergeConflictField{{Field: "fields", BranchValue: &value}})
	if *got[0].BranchValue != want {
		t.Errorf("conflict value = %s, want %s", *got[0].BranchValue, want)
	}
}
