package gedcom

import (
	"slices"
	"testing"

	"github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
)

// Every imported attribute's fact type exports under the tag it came from,
// and is a valid fact type (#1287).
func TestPersonAttributeFactTypes_ExportUnderTheirOwnTag(t *testing.T) {
	for tag, factType := range personAttributeFactTypes {
		if !factType.IsValid() {
			t.Errorf("%s: fact type %q is not a valid FactType", tag, factType)
		}
		if got := mapFactTypeToGedcomTag(factType); got != string(tag) {
			t.Errorf("%s: fact type %q exports as %q", tag, factType, got)
		}
	}
}

// An attribute that is not imported, for want of a value or of a person fact
// type, is warned about instead of dropped silently (#1287).
func TestExtractAttributes_WarnsAboutAttributesNotImported(t *testing.T) {
	indi := &gedcom.Individual{
		XRef: "@I1@",
		Attributes: []*gedcom.Attribute{
			{Type: gedcom.AttributeOccupation},
			{Type: "_MILT", Value: "Navy"},
			nil,
			{Type: gedcom.AttributeNationality, Value: "American"},
		},
	}
	result := &ImportResult{}
	attrs, _ := extractAttributesFromIndividual(indi, uuid.New(), result)

	if len(attrs) != 1 || attrs[0].Value != "American" {
		t.Errorf("attributes = %+v, want only NATI", attrs)
	}
	want := []string{
		"Individual @I1@: attribute OCCU has no value, not imported",
		"Individual @I1@: attribute _MILT has no person fact type, not imported",
	}
	if !slices.Equal(result.Warnings, want) {
		t.Errorf("warnings = %q, want %q", result.Warnings, want)
	}
}

// A person's place facts follow the line of each event's and attribute's
// tag; with no lines, as in a document built in code, its events come
// before its attributes (#1879).
func TestPlaceFacts_OrderWithinAPerson(t *testing.T) {
	place := func(form string) *gedcom.PlaceDetail { return &gedcom.PlaceDetail{Name: "Kiel", Form: form} }
	for _, tc := range []struct {
		name               string
		birtLine, occuLine int
		want               []string
	}{
		{"built in code", 0, 0, []string{"BIRT", "OCCU"}},
		{"attribute first in file", 4, 2, []string{"OCCU", "BIRT"}},
		{"event first in file", 2, 4, []string{"BIRT", "OCCU"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := &gedcom.Document{Records: []*gedcom.Record{{
				Type: gedcom.RecordTypeIndividual,
				Entity: &gedcom.Individual{
					XRef:       "@I1@",
					Events:     []*gedcom.Event{{Type: gedcom.EventBirth, PlaceDetail: place("City"), LineNumber: tc.birtLine}},
					Attributes: []*gedcom.Attribute{{Type: gedcom.AttributeOccupation, PlaceDetail: place("Town"), LineNumber: tc.occuLine}},
				},
			}}}
			var got []string
			for _, p := range placeFacts(doc) {
				got = append(got, p.Tag)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("tags = %q, want %q", got, tc.want)
			}
		})
	}
}

// An attribute with no value is imported when it has a substructure the
// import keeps, which GEDCOM 7.0 allows, and refused otherwise (#1854).
func TestImportedAttributeFactType_AttributeWithoutValue(t *testing.T) {
	tests := []struct {
		name string
		attr *gedcom.Attribute
		want bool
	}{
		{"nothing beneath it", &gedcom.Attribute{Type: gedcom.AttributeFact}, false},
		{"only an age, not imported", &gedcom.Attribute{Type: gedcom.AttributeFact, Age: "42y"}, false},
		{"citation without a source", &gedcom.Attribute{Type: gedcom.AttributeFact, SourceCitations: []*gedcom.SourceCitation{nil, {Page: "p. 1"}}}, false},
		{"media link without a pointer or file", &gedcom.Attribute{Type: gedcom.AttributeFact, Media: []*gedcom.MediaLink{nil, {}}}, false},
		{"empty place", &gedcom.Attribute{Type: gedcom.AttributeFact, PlaceDetail: &gedcom.PlaceDetail{}}, false},
		{"type", &gedcom.Attribute{Type: gedcom.AttributeFact, TypeDetail: "Origin"}, true},
		{"date", &gedcom.Attribute{Type: gedcom.AttributeOccupation, Date: "1850"}, true},
		{"place", &gedcom.Attribute{Type: gedcom.AttributeFact, PlaceDetail: &gedcom.PlaceDetail{Name: "Ireland"}}, true},
		{"note pointer", &gedcom.Attribute{Type: gedcom.AttributeFact, NoteXRefs: []string{"@N1@"}}, true},
		{"inline note", &gedcom.Attribute{Type: gedcom.AttributeFact, InlineNotes: []string{"text"}}, true},
		{"citation", &gedcom.Attribute{Type: gedcom.AttributeFact, SourceCitations: []*gedcom.SourceCitation{{SourceXRef: "@S1@"}}}, true},
		{"media", &gedcom.Attribute{Type: gedcom.AttributeFact, Media: []*gedcom.MediaLink{{MediaXRef: "@O1@"}}}, true},
		{"unknown tag with a type", &gedcom.Attribute{Type: "_MILT", TypeDetail: "Navy"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, got := importedAttributeFactType(tt.attr); got != tt.want {
				t.Errorf("imported = %v, want %v", got, tt.want)
			}
		})
	}
}

// The life event types a user can enter (#1360) are the ones the importer
// stores as life events, without the record facts held on the person or
// family itself.
func TestLifeEventFactTypesMatchImporter(t *testing.T) {
	importable := func(m map[gedcom.EventType]domain.FactType, extra ...domain.FactType) []domain.FactType {
		types := extra
		for _, f := range m {
			if !f.IsRecordFact() {
				types = append(types, f)
			}
		}
		slices.Sort(types)
		return types
	}
	sorted := func(types []domain.FactType) []domain.FactType {
		types = slices.Clone(types)
		slices.Sort(types)
		return types
	}
	if got, want := sorted(domain.PersonLifeEventFactTypes()), importable(individualEventFactTypes, domain.FactPersonGenericEvent); !slices.Equal(got, want) {
		t.Errorf("PersonLifeEventFactTypes = %v, want %v", got, want)
	}
	if got, want := sorted(domain.FamilyLifeEventFactTypes()), importable(familyEventFactTypes); !slices.Equal(got, want) {
		t.Errorf("FamilyLifeEventFactTypes = %v, want %v", got, want)
	}
}
