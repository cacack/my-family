package gedcom_test

import (
	"maps"
	"strings"
	"testing"
)

// publicationGedcom wraps the SOUR lines of a source @X_S1@ in a GEDCOM 7.0
// file with one person.
func publicationGedcom(sour string) string {
	return "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @X_I1@ INDI\n1 NAME Ann /Example/\n" +
		"0 @X_S1@ SOUR\n1 TITL An example source\n" + sour +
		"0 TRLR\n"
}

// The DATE and PLAC Ancestry writes under a source's PUBL are kept through a
// GEDCOM 7.0 round trip: the date as the publish date and the place folded
// into the publisher, written back as one PUBL text "Place: Publisher, Date".
// The export is stable through a second round trip and nothing is warned
// about (#1860).
func TestRoundTrip_PublicationDateAndPlace(t *testing.T) {
	data := publicationGedcom("1 PUBL Example Press\n2 DATE 2011\n2 PLAC Provo, Utah, Utah, USA\n")
	result, first := importAndExport70(t, data)
	if len(result.Warnings) != 0 || len(result.Errors) != 0 {
		t.Errorf("import warnings %q, errors %q; want none", result.Warnings, result.Errors)
	}
	records := recordsByHead(first)
	want := "1 PUBL Provo, Utah, Utah, USA: Example Press, 2011\n"
	if !strings.Contains(records["0 @X_S1@ SOUR"], want) {
		t.Errorf("SOUR has no %q in:\n%s", want, first)
	}
	if _, second := importAndExport70(t, first); !maps.Equal(recordsByHead(second), records) {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}

// Each shape of PUBL with a DATE or PLAC beneath it exports as the one PUBL
// text the fold rule gives (#1860).
func TestRoundTrip_PublicationDetailsFold(t *testing.T) {
	tests := []struct {
		name, sour, wantPubl string
	}{
		{"date only", "1 PUBL Example Press\n2 DATE 2011\n", "1 PUBL Example Press, 2011\n"},
		{"place only", "1 PUBL Example Press\n2 PLAC Provo\n", "1 PUBL Provo: Example Press\n"},
		{"no publisher", "1 PUBL\n2 DATE 2011\n2 PLAC Provo\n", "1 PUBL Provo, 2011\n"},
		{"publisher already names the place", "1 PUBL Provo: Example Press\n2 PLAC Provo\n", "1 PUBL Provo: Example Press\n"},
		{"first of each kept", "1 PUBL Example Press\n2 DATE 2011\n2 DATE 2012\n2 PLAC Provo\n2 PLAC Salt Lake\n", "1 PUBL Provo: Example Press, 2011\n"},
		{"multi-line publisher", "1 PUBL Example Press\n2 CONT Second line\n2 PLAC Provo\n", "1 PUBL Provo: Example Press\n2 CONT Second line\n"},
		{"DATE and PLAC not under PUBL", "1 PUBL Example Press\n1 DATA\n2 DATE 2011\n2 PLAC Provo\n", "1 PUBL Example Press\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, out := importAndExport70(t, publicationGedcom(tt.sour))
			if sour := recordsByHead(out)["0 @X_S1@ SOUR"]; !strings.Contains(sour, tt.wantPubl) {
				t.Errorf("SOUR has no %q in:\n%s", tt.wantPubl, sour)
			}
		})
	}
}

// A PUBL text that already ends with its date is written back unchanged, with
// or without a DATE beneath it naming that date, so the date is not doubled
// over an import and export (#1716).
func TestRoundTrip_PublicationEndingWithDate(t *testing.T) {
	tests := []struct {
		name, sour, wantPubl string
	}{
		{"no DATE", "1 PUBL Government Printing Office, 1901\n", "1 PUBL Government Printing Office, 1901\n"},
		{"DATE naming the same date", "1 PUBL Government Printing Office, 1901\n2 DATE 1901\n", "1 PUBL Government Printing Office, 1901\n"},
		{"DATE inside the last part", "1 PUBL Suite 1901\n2 DATE 1901\n", "1 PUBL Suite 1901, 1901\n"},
		{"PLAC folded before a PUBL that is the date", "1 PUBL 1901\n2 DATE 1901\n2 PLAC Provo\n", "1 PUBL Provo: 1901\n"},
		{"DATE after a semicolon", "1 PUBL London; 1900\n2 DATE 1900\n", "1 PUBL London; 1900\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, out := importAndExport70(t, publicationGedcom(tt.sour))
			sour := recordsByHead(out)["0 @X_S1@ SOUR"]
			var publ string
			for _, line := range strings.SplitAfter(sour, "\n") {
				if strings.HasPrefix(line, "1 PUBL") {
					publ = line
				}
			}
			if publ != tt.wantPubl {
				t.Errorf("PUBL line = %q, want %q in:\n%s", publ, tt.wantPubl, sour)
			}
		})
	}
}
