package gedcom_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
)

const familyEventsHead = "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n"

// familyEventsImport is what an import made of a file with family events on
// its people.
type familyEventsImport struct {
	families []gedcom.FamilyData
	// events are the life events, each as "<owner type> <fact type> <date> <place>".
	events       []string
	data         []gedcom.EventData
	citations    []gedcom.CitationData
	associations []gedcom.AssociationData
	warnings     []string // those of something not imported
}

func importFamilyEvents(t *testing.T, records string) familyEventsImport {
	t.Helper()
	result, _, families, _, citations, _, events, _, _, _, associations, _, _, err := gedcom.NewImporter().Import(
		context.Background(), strings.NewReader(familyEventsHead+records+"0 TRLR\n"))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	got := familyEventsImport{families: families, data: events, citations: citations, associations: associations}
	for _, e := range events {
		got.events = append(got.events, strings.TrimSpace(fmt.Sprintf("%s %s %s %s", e.OwnerType, e.FactType, e.Date, e.Place)))
	}
	for _, w := range result.Warnings {
		if strings.Contains(w, "not imported") {
			got.warnings = append(got.warnings, w)
		}
	}
	return got
}

// Each event tag GEDCOM allows on a family only is imported from a person as
// the family's fact, never as a generic event, when negated too; with no
// family to hold it, it is left out with a warning (#1967).
func TestImport_FamilyEventOnIndividual(t *testing.T) {
	tags := map[string]domain.FactType{
		"MARR": domain.FactFamilyMarriage,
		"DIV":  domain.FactFamilyDivorce,
		"MARB": domain.FactFamilyMarriageBann,
		"MARC": domain.FactFamilyMarriageContract,
		"MARL": domain.FactFamilyMarriageLicense,
		"MARS": domain.FactFamilyMarriageSettlement,
		"ANUL": domain.FactFamilyAnnulment,
		"ENGA": domain.FactFamilyEngagement,
		"DIVF": domain.FactFamilyDivorceFiling,
	}
	const detail = "2 DATE 5 SEP 1875\n2 PLAC Chicago\n"
	for tag, factType := range tags {
		t.Run(tag, func(t *testing.T) {
			got := importFamilyEvents(t, "0 @I1@ INDI\n1 NAME A /B/\n1 "+tag+"\n"+detail+"1 FAMS @F1@\n0 @F1@ FAM\n1 HUSB @I1@\n")
			if tag == "MARR" {
				if f := got.families[0]; f.RelationshipType != domain.RelationMarriage || f.MarriageDate != "5 SEP 1875" || f.MarriagePlace != "Chicago" {
					t.Errorf("family = %+v, want the marriage on it", f)
				}
				if len(got.events) != 0 {
					t.Errorf("events = %q, want none beside the family's marriage", got.events)
				}
			} else if want := []string{"family " + string(factType) + " 5 SEP 1875 Chicago"}; !slices.Equal(got.events, want) {
				t.Errorf("events = %q, want %q", got.events, want)
			}
			if len(got.warnings) != 0 {
				t.Errorf("warnings = %q, want none", got.warnings)
			}
		})
		t.Run("NO "+tag, func(t *testing.T) {
			got := importFamilyEvents(t, "0 @I1@ INDI\n1 NAME A /B/\n1 NO "+tag+"\n0 @F1@ FAM\n1 WIFE @I1@\n")
			if want := []string{"family " + string(factType)}; !slices.Equal(got.events, want) || !got.data[0].IsNegated {
				t.Errorf("events = %q, want %q, negated", got.events, want)
			}
		})
		t.Run(tag+" with no family", func(t *testing.T) {
			got := importFamilyEvents(t, "0 @I1@ INDI\n1 NAME A /B/\n1 "+tag+"\n"+detail+"2 NOTE Heard from a cousin\n")
			if len(got.events) != 0 {
				t.Errorf("events = %q, want none", got.events)
			}
			want := "Individual @I1@: " + tag + ` "5 SEP 1875" "Chicago" not imported: it is a family event, and the person is a spouse in no family of the file`
			if !slices.Contains(got.warnings, want) {
				t.Errorf("warnings = %q, want %q", got.warnings, want)
			}
			if !slices.ContainsFunc(got.warnings, func(w string) bool { return strings.Contains(w, "Heard from a cousin") }) {
				t.Errorf("warnings = %q, want one of the dropped note", got.warnings)
			}
		})
	}
}

// Copies of an event on both spouses and the family are one event, one that
// contradicts the family's stays apart, and a spouse of several families gets
// each event on the family it can be told to belong to (#1967).
func TestImport_FamilyEventCopies(t *testing.T) {
	const couple = "0 @F1@ FAM\n1 HUSB @I1@\n1 WIFE @I2@\n"
	person := func(xref, events string) string { return "0 " + xref + " INDI\n1 NAME A /B/\n" + events }
	const second = "0 @F2@ FAM\n1 HUSB @I1@\n1 WIFE @I3@\n"
	const ambiguous = `Individual @I1@: MARR "1920" not imported: it is a family event, and does not say which of the person's 2 families it is of`

	tests := []struct {
		name      string
		records   string
		marriages []string // each family's date and place
		events    []string
		warnings  []string
	}{
		{"same on both spouses and the family",
			person("@I1@", "1 MARR\n2 DATE 1900\n2 PLAC Boston\n") + person("@I2@", "1 MARR\n2 DATE 1900\n2 PLAC Boston\n") + couple + "1 MARR\n2 DATE 1900\n2 PLAC Boston\n",
			[]string{"1900 Boston"}, nil, nil},
		{"on both spouses only",
			person("@I1@", "1 DIV\n2 DATE 1900\n") + person("@I2@", "1 DIV\n2 DATE 1900\n") + couple,
			[]string{" "}, []string{"family family_divorce 1900"}, nil},
		{"bare on the person",
			person("@I1@", "1 MARR Y\n") + person("@I2@", "") + couple + "1 MARR\n2 DATE 1900\n",
			[]string{"1900 "}, nil, nil},
		{"fuller on the person",
			person("@I1@", "1 MARR\n2 DATE 1900\n2 PLAC Boston\n") + person("@I2@", "") + couple + "1 MARR\n2 DATE 1900\n",
			[]string{"1900 Boston"}, nil, nil},
		{"the dated copy is taken before a bare one",
			person("@I1@", "1 DIV\n2 DATE 1920\n") + person("@I2@", "") + couple + "1 DIV Y\n1 DIV\n2 DATE 1920\n",
			[]string{" "}, []string{"family family_divorce", "family family_divorce 1920"}, nil},
		{"another date",
			person("@I1@", "1 MARR\n2 DATE 1901\n") + person("@I2@", "") + couple + "1 MARR\n2 DATE 1900\n",
			[]string{"1900 "}, []string{"family family_marriage 1901"}, nil},
		{"each only adds to the other",
			person("@I1@", "1 MARR\n2 PLAC Boston\n") + person("@I2@", "") + couple + "1 MARR\n2 DATE 1900\n",
			[]string{"1900 "}, []string{"family family_marriage  Boston"}, nil},
		{"negated beside one that happened",
			person("@I1@", "1 NO DIV\n") + person("@I2@", "") + couple + "1 DIV\n2 DATE 1900\n",
			[]string{" "}, []string{"family family_divorce 1900", "family family_divorce"}, nil},
		{"two families, each with its marriage",
			person("@I1@", "1 MARR\n2 DATE 1920\n1 MARR\n2 DATE 1900\n") + person("@I2@", "") + person("@I3@", "") +
				couple + "1 MARR\n2 DATE 1900\n" + second + "1 MARR\n2 DATE 1920\n",
			[]string{"1900 ", "1920 "}, nil, nil},
		{"two families, told apart by the other spouse",
			person("@I1@", "1 MARR\n2 DATE 1920\n") + person("@I2@", "") + person("@I3@", "1 MARR\n2 DATE 1920\n") + couple + second,
			[]string{" ", "1920 "}, nil, nil},
		{"the date in another case",
			person("@I1@", "1 MARR\n2 DATE 5 Sep 1900\n") + person("@I2@", "") + couple + "1 MARR\n2 DATE 5 SEP 1900\n",
			[]string{"5 SEP 1900 "}, nil, nil},
		{"other coordinates of the place",
			person("@I1@", "1 MARR\n2 PLAC Boston\n3 MAP\n4 LATI N42\n4 LONG W71\n") + person("@I2@", "") +
				couple + "1 MARR\n2 PLAC Boston\n3 MAP\n4 LATI N52\n4 LONG W0\n",
			[]string{" Boston"}, []string{"family family_marriage  Boston"}, nil},
		{"two families, one with it but for the coordinates",
			person("@I1@", "1 MARR\n2 PLAC Boston\n3 MAP\n4 LATI N42\n4 LONG W71\n") + person("@I2@", "") + person("@I3@", "") +
				couple + second + "1 MARR\n2 PLAC Boston\n2 TYPE Civil\n",
			[]string{" ", " Boston"}, nil, nil},
		{"each spouse with two families, one of them shared",
			person("@I1@", "1 MARR\n2 DATE 1920\n") + person("@I2@", "1 MARR\n2 DATE 1920\n") + person("@I3@", "") + person("@I4@", "") +
				couple + second + "0 @F3@ FAM\n1 HUSB @I4@\n1 WIFE @I2@\n",
			[]string{"1920 ", " ", " "}, nil, nil},
		{"the other spouse's copy is of another family",
			person("@I1@", "1 MARR\n2 DATE 1920\n") + person("@I2@", "1 MARR\n2 DATE 1920\n") + person("@I3@", "") + person("@I4@", "") +
				couple + second + "0 @F3@ FAM\n1 HUSB @I4@\n1 WIFE @I2@\n1 MARR\n2 DATE 1920\n",
			[]string{" ", " ", "1920 "}, nil, []string{ambiguous}},
		{"both other spouses with it, each with two families",
			person("@I1@", "1 MARR\n2 DATE 1920\n") + person("@I2@", "1 MARR\n2 DATE 1920\n") + person("@I3@", "1 MARR\n2 DATE 1920\n") + person("@I4@", "") +
				couple + second + "0 @F3@ FAM\n1 HUSB @I4@\n1 WIFE @I2@\n0 @F4@ FAM\n1 HUSB @I4@\n1 WIFE @I3@\n",
			[]string{"1920 ", "1920 ", " ", " "}, nil, []string{ambiguous}},
		{"two families, neither with it",
			person("@I1@", "1 MARR\n2 DATE 1920\n") + person("@I2@", "") + person("@I3@", "") + couple + second,
			[]string{" ", " "}, nil, []string{ambiguous}},
		{"two families, one with an undated marriage",
			person("@I1@", "1 MARR\n2 DATE 1920\n") + person("@I2@", "") + person("@I3@", "") + couple + "1 MARR Y\n" + second,
			[]string{" ", " "}, nil, []string{ambiguous}},
		{"two families, both with it",
			person("@I1@", "1 MARR\n2 DATE 1920\n") + person("@I2@", "") + person("@I3@", "") +
				couple + "1 MARR\n2 DATE 1920\n" + second + "1 MARR\n2 DATE 1920\n",
			[]string{"1920 ", "1920 "}, nil, []string{ambiguous}},
		{"an age",
			person("@I1@", "1 MARR\n2 DATE 1900\n2 AGE 25y\n") + person("@I2@", "") + couple,
			[]string{"1900 "}, nil,
			[]string{`Individual @I1@: AGE "25y" of MARR "1900" not imported: the event is kept on family @F1@, which has no age for one spouse`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := importFamilyEvents(t, tt.records)
			var marriages []string
			for _, f := range got.families {
				marriages = append(marriages, f.MarriageDate+" "+f.MarriagePlace)
			}
			if !slices.Equal(marriages, tt.marriages) {
				t.Errorf("marriages = %q, want %q", marriages, tt.marriages)
			}
			if !slices.Equal(got.events, tt.events) {
				t.Errorf("events = %q, want %q", got.events, tt.events)
			}
			if !slices.Equal(got.warnings, tt.warnings) {
				t.Errorf("warnings = %q, want %q", got.warnings, tt.warnings)
			}
		})
	}
}

// What only a spouse's copy of the family's marriage has, such as a note, a
// citation or a photo, is added to the family's, once, and the export writes
// it there; the import counts none of the copies' lines as not kept but those
// it has no field for (#1967).
func TestRoundTrip_FamilyEventOnIndividual(t *testing.T) {
	const shared = "2 DATE 5 SEP 1875\n2 PLAC Chicago\n3 MAP\n4 LATI N41.8781\n4 LONG W87.6298\n2 SOUR @S1@\n3 PAGE Shared page\n3 _APID 1,5678::87654321\n"
	const added = "2 SOUR @S1@\n3 PAGE Own page\n3 NOTE On the citation\n2 NOTE In church\n2 OBJE @M1@\n" +
		"2 ASSO @I3@\n3 ROLE WITN\n2 PHON 555 0100\n2 _FLAG x\n3 _SUB y\n"
	const file = "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @I1@ INDI\n1 NAME John /Example/\n1 MARR\n" + shared + added + "2 AGNC County clerk\n1 FAMS @F1@\n" +
		"0 @I2@ INDI\n1 NAME Jane /Sample/\n1 MARR\n" + shared + added + "1 FAMS @F1@\n" +
		"0 @I3@ INDI\n1 NAME Will /Witness/\n" +
		"0 @F1@ FAM\n1 HUSB @I1@\n1 WIFE @I2@\n1 MARR\n" + shared +
		"0 @S1@ SOUR\n1 TITL Marriage register\n0 @M1@ OBJE\n1 FILE wedding.jpg\n2 FORM image/jpeg\n2 TITL Wedding\n0 TRLR\n"

	result, out := importAndExportVersion(t, file, gedcomgo.Version70)
	if result.CitationsImported != 2 || result.AssociationsImported != 1 {
		t.Errorf("citations, associations = %d, %d; want 2, 1", result.CitationsImported, result.AssociationsImported)
	}
	for _, w := range result.Warnings {
		if strings.Contains(w, "not imported") {
			t.Errorf("warning %q, want none of something not imported", w)
		}
	}
	if want := []gedcom.NotKept{{Path: "FAM.MARR.AGNC", Count: 1}}; !slices.Equal(result.NotKept, want) {
		t.Errorf("NotKept = %v, want %v", result.NotKept, want)
	}

	if n := strings.Count(out, "1 MARR"); n != 1 {
		t.Errorf("export has %d MARR, want 1:\n%s", n, out)
	}
	if strings.Contains(out, "1 EVEN") {
		t.Errorf("export has a generic event:\n%s", out)
	}
	marriage := marriageBlocks(out)
	for _, want := range []string{"2 DATE 5 SEP 1875", "2 PLAC Chicago", "4 LATI N41.8781", "3 PAGE Shared page", "3 _APID 1,5678::87654321",
		"3 PAGE Own page", "3 NOTE On the citation", "2 NOTE In church", "2 OBJE @", "2 ASSO @", "2 PHON 555 0100", "2 _FLAG x\n3 _SUB y"} {
		if strings.Count(marriage, want) != 1 {
			t.Errorf("MARR has %d %q, want 1:\n%s", strings.Count(marriage, want), want, marriage)
		}
	}
}

// What only one copy has under the DATE or PLAC both give is added there: the
// copies are one event, and no line of either is reported as not kept (#1967).
// The birthplace, which has no FORM, keeps the export from moving the
// marriage's to the header.
func TestRoundTrip_FamilyEventDetailOnIndividual(t *testing.T) {
	const file = "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @I1@ INDI\n1 NAME John /Example/\n1 BIRT\n2 PLAC Boston\n1 MARR\n2 DATE 5 SEP 1875\n3 PHRASE Michaelmas term\n" +
		"2 PLAC Chicago, Illinois\n3 FORM City, State\n3 MAP\n4 LATI N41.8781\n4 LONG W87.6298\n" +
		"3 EXID 1\n4 TYPE https://example.com/a\n3 EXID 2\n4 TYPE https://example.com/a\n1 FAMS @F1@\n" +
		"0 @F1@ FAM\n1 HUSB @I1@\n1 MARR\n2 DATE 5 SEP 1875\n2 PLAC Chicago, Illinois\n3 EXID 1\n4 TYPE https://example.com/a\n" +
		"2 NOTE In church\n0 TRLR\n"

	result, out := importAndExportVersion(t, file, gedcomgo.Version70)
	if len(result.NotKept) != 0 {
		t.Errorf("NotKept = %v, want none", result.NotKept)
	}
	if n := strings.Count(out, "1 MARR"); n != 1 {
		t.Errorf("export has %d MARR, want 1:\n%s", n, out)
	}
	marriage := marriageBlocks(out)
	for _, want := range []string{"5 SEP 1875", "Michaelmas term", "2 PLAC Chicago, Illinois", "3 FORM City, State", "4 LATI N41.8781", "4 LONG W87.6298",
		"3 EXID 1\n", "3 EXID 2\n", "2 NOTE In church"} {
		if strings.Count(marriage, want) != 1 {
			t.Errorf("MARR has %d %q, want 1:\n%s", strings.Count(marriage, want), want, marriage)
		}
	}
}
