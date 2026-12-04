package gedcom_test

import (
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
)

// nameTypesGedcom has a name of every GEDCOM 7.0 name type, OTHER with a
// PHRASE, and an untyped name (#1983).
const nameTypesGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 NAME Jack /Example/
2 TYPE AKA
1 NAME Johann /Beispiel/
2 TYPE BIRTH
1 NAME Giovanni /Esempio/
2 TYPE IMMIGRANT
1 NAME Joan /Maiden/
2 TYPE MAIDEN
1 NAME Joan /Married/
2 TYPE MARRIED
1 NAME Brother /John/
2 TYPE OTHER
3 PHRASE Monastic name
1 NAME Johnny /Stage/
2 TYPE PROFESSIONAL
0 TRLR
`

// nameTypeLines returns the NAME lines of out, each followed by its TYPE and
// PHRASE lines, as one string per name.
func nameTypeLines(out string) []string {
	var names []string
	inName := false
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "1 NAME "):
			names = append(names, line)
			inName = true
		case inName && (strings.HasPrefix(line, "2 TYPE ") || strings.HasPrefix(line, "3 PHRASE ")):
			names[len(names)-1] += "|" + line
		case strings.HasPrefix(line, "0 ") || strings.HasPrefix(line, "1 "):
			inName = false
		}
	}
	return names
}

// TestRoundTrip_NameTypes70 checks that each GEDCOM 7.0 name type is written
// back in upper case under its own name, BIRTH included, and that OTHER keeps
// its PHRASE (#1983).
func TestRoundTrip_NameTypes70(t *testing.T) {
	_, out := importAndExport70(t, nameTypesGedcom)
	got := map[string]bool{}
	for _, n := range nameTypeLines(out) {
		got[n] = true
	}
	for _, want := range []string{
		"1 NAME John /Example/",
		"1 NAME Jack /Example/|2 TYPE AKA",
		"1 NAME Johann /Beispiel/|2 TYPE BIRTH",
		"1 NAME Giovanni /Esempio/|2 TYPE IMMIGRANT",
		"1 NAME Joan /Maiden/|2 TYPE MAIDEN",
		"1 NAME Joan /Married/|2 TYPE MARRIED",
		"1 NAME Brother /John/|2 TYPE OTHER|3 PHRASE Monastic name",
		"1 NAME Johnny /Stage/|2 TYPE PROFESSIONAL",
	} {
		if !got[want] {
			t.Errorf("export lacks %q; names:\n%s", want, strings.Join(nameTypeLines(out), "\n"))
		}
	}
	validate70(t, out)
}

// TestRoundTrip_NameTypeEach70 round-trips a name of each GEDCOM 7.0 name
// type twice, so each value survives its own export and re-import (#1983).
func TestRoundTrip_NameTypeEach70(t *testing.T) {
	for _, typ := range []string{"AKA", "BIRTH", "IMMIGRANT", "MAIDEN", "MARRIED", "OTHER", "PROFESSIONAL"} {
		t.Run(typ, func(t *testing.T) {
			data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Example/\n2 TYPE " + typ + "\n0 TRLR\n"
			_, out := importAndExport70(t, data)
			_, out = importAndExport70(t, out)
			want := "1 NAME Ann /Example/|2 TYPE " + typ
			if names := nameTypeLines(out); len(names) != 1 || names[0] != want {
				t.Errorf("names = %q, want [%q]", names, want)
			}
		})
	}
}

// TestRoundTrip_ReligiousName checks that a religious name, which the 7.0
// enumeration lacks, is written as OTHER with the PHRASE "religious" and read
// back as religious, while 5.5.1 keeps its own lower-case value (#1983).
func TestRoundTrip_ReligiousName(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ann /Example/\n1 NAME Teresa /Example/\n2 TYPE religious\n0 TRLR\n"
	_, out55 := importAndExportVersion(t, data, gedcomgo.Version551)
	if !slices.Contains(nameTypeLines(out55), "1 NAME Teresa /Example/|2 TYPE religious") {
		t.Errorf("5.5.1 export lacks the religious TYPE:\n%s", out55)
	}
	_, out70 := importAndExport70(t, data)
	want := "1 NAME Teresa /Example/|2 TYPE OTHER|3 PHRASE religious"
	if !slices.Contains(nameTypeLines(out70), want) {
		t.Errorf("7.0 export lacks %q:\n%s", want, out70)
	}
	_, again := importAndExportVersion(t, out70, gedcomgo.Version551)
	if !slices.Contains(nameTypeLines(again), "1 NAME Teresa /Example/|2 TYPE religious") {
		t.Errorf("religious name did not survive 7.0 and back:\n%s", again)
	}
	validate70(t, out70)
}

// TestExport_NameTypeCasing55 checks that a 5.5.1 export keeps the
// lower-case name types it always wrote, BIRTH and MAIDEN included (#1983).
func TestExport_NameTypeCasing55(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Ann /Example/\n2 TYPE BIRTH\n1 NAME Ann /Maiden/\n2 TYPE MAIDEN\n1 NAME Ann /Other/\n2 TYPE aka\n0 TRLR\n"
	_, out := importAndExportVersion(t, data, gedcomgo.Version551)
	for _, want := range []string{"2 TYPE birth\n", "2 TYPE maiden\n", "2 TYPE aka\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("5.5.1 export lacks %q:\n%s", want, out)
		}
	}
}

// TestExport_HeaderChar checks that a 7.0 export has no HEAD.CHAR, which 7.0
// does not define, and a 5.5.1 export still declares UTF-8 (#1983).
func TestExport_HeaderChar(t *testing.T) {
	_, out70 := importAndExport70(t, nameTypesGedcom)
	if strings.Contains(out70, "1 CHAR ") {
		t.Errorf("7.0 export has a CHAR line:\n%s", out70)
	}
	_, out55 := importAndExportVersion(t, nameTypesGedcom, gedcomgo.Version551)
	if !strings.Contains(out55, "1 CHAR UTF-8\n") {
		t.Errorf("5.5.1 export lacks CHAR UTF-8:\n%s", out55)
	}
}
