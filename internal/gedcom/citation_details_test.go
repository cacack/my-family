package gedcom_test

import (
	"bytes"
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository/memory"
)

// citationDetailsGedcom is the fixture of #1853: a NOTE under a name's
// citation and under a birth's, a DATA.DATE under the birth's, and a citation
// under SEX.
const citationDetailsGedcom = "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
	"0 @X_I100@ INDI\n1 NAME John /Example/\n" +
	"2 SOUR @X_S1@\n3 PAGE name page\n3 NOTE A note on the name citation.\n" +
	"1 SEX M\n2 SOUR @X_S1@\n3 PAGE sex page\n" +
	"1 BIRT\n2 DATE 1900\n" +
	"2 SOUR @X_S1@\n3 PAGE birth page\n3 DATA\n4 DATE 3 MAR 1901\n4 TEXT Transcribed text of the entry.\n" +
	"3 NOTE A note on the birth citation.\n" +
	"0 @X_S1@ SOUR\n1 TITL An example source\n" +
	"0 TRLR\n"

// A citation's NOTE and its DATA.DATE are kept under that citation through a
// GEDCOM 7.0 round trip, and the export is stable (#1853). The citation under
// SEX, which gedcom-go has no typed home for, is named in a warning.
func TestRoundTrip_CitationNoteAndEntryDate(t *testing.T) {
	result, first := importAndExport70(t, citationDetailsGedcom)
	wantWarning := `Individual @X_I100@: SOUR under SEX not imported: "@X_S1@"`
	if len(result.Warnings) != 1 || result.Warnings[0] != wantWarning {
		t.Errorf("import warnings = %q, want only %q", result.Warnings, wantWarning)
	}
	records := recordsByHead(first)
	indi := records["0 @X_I100@ INDI"]
	for _, want := range []string{
		"2 SURN Example\n2 SOUR @X_S1@\n3 PAGE name page\n3 NOTE A note on the name citation.\n",
		"2 SOUR @X_S1@\n3 PAGE birth page\n3 DATA\n4 DATE 3 MAR 1901\n4 TEXT Transcribed text of the entry.\n3 NOTE A note on the birth citation.\n",
	} {
		if !strings.Contains(indi, want) {
			t.Errorf("INDI has no\n%s\nin:\n%s", want, first)
		}
	}
	if _, second := importAndExport70(t, first); !maps.Equal(recordsByHead(second), records) {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}

// A DATA holding only a DATE, and a NOTE pointer under a citation, are kept
// on an event, an attribute and a family event (#1853).
func TestRoundTrip_CitationEntryDateAloneAndNotePointer(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n" +
		"0 @I1@ INDI\n1 NAME Ann /Example/\n" +
		"1 OCCU Weaver\n2 SOUR @S1@\n3 DATA\n4 DATE 1 JAN 1880\n3 NOTE @N1@\n" +
		"1 FAMS @F1@\n" +
		"0 @F1@ FAM\n1 WIFE @I1@\n1 MARR\n2 DATE 1879\n2 SOUR @S1@\n3 NOTE Married by banns.\n" +
		"0 @S1@ SOUR\n1 TITL Register\n" +
		"0 @N1@ NOTE Shared reasoning\n" +
		"0 TRLR\n"
	out := importAndExport(t, data)
	records := recordsByHead(out)
	for _, tc := range []struct{ record, want string }{
		{"0 @I1@ INDI", "1 OCCU Weaver\n2 SOUR @S1@\n3 DATA\n4 DATE 1 JAN 1880\n3 NOTE @N1@\n"},
		{"0 @F1@ FAM", "2 SOUR @S1@\n3 NOTE Married by banns.\n"},
	} {
		if !strings.Contains(records[tc.record], tc.want) {
			t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, out)
		}
	}
}

// A NOTE under a citation the import does not keep is still warned about:
// one under an inline citation and one under a citation on SEX (#1853). One
// under an ASSO's citation is kept, with the citation (#1981).
func TestImport_CitationNoteNotKeptWarns(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n" +
		"0 @I1@ INDI\n1 NAME Ann /Example/\n" +
		"1 BIRT\n2 SOUR Family bible\n3 NOTE Inline citation note\n" +
		"1 SEX F\n2 SOUR @S1@\n3 NOTE Sex citation note\n" +
		"1 ASSO @I2@\n2 RELA Godmother\n2 SOUR @S1@\n3 NOTE Association citation note\n" +
		"0 @I2@ INDI\n1 NAME Mary /Example/\n" +
		"0 @S1@ SOUR\n1 TITL Register\n" +
		"0 TRLR\n"
	result, _ := importAndExport70(t, data)
	for _, want := range []string{
		`Individual @I1@: NOTE under BIRT.SOUR not imported: "Inline citation note"`,
		`Individual @I1@: NOTE under SEX.SOUR not imported: "Sex citation note"`,
		`Individual @I1@: SOUR under SEX not imported: "@S1@"`,
	} {
		var found bool
		for _, w := range result.Warnings {
			found = found || w == want
		}
		if !found {
			t.Errorf("warnings = %q, want %q", result.Warnings, want)
		}
	}
	for _, w := range result.Warnings {
		if strings.Contains(w, "ASSO") {
			t.Errorf("warning %q, want none about the ASSO", w)
		}
	}
}

// A citation's NOTE pointer to no note in the export is dropped with a
// warning naming the record, as a pointer on an event is (#1353, #1853).
func TestExport_CitationNotePointerToNoNoteDropped(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n" +
		"0 @I1@ INDI\n1 NAME Ann /Example/\n1 BIRT\n2 SOUR @S1@\n3 NOTE @N9@\n3 NOTE Kept text\n" +
		"0 @S1@ SOUR\n1 TITL Register\n0 TRLR\n"
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	if _, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "t.ged", Reader: strings.NewReader(data),
	}); err != nil {
		t.Fatalf("import: %v", err)
	}
	buf := &bytes.Buffer{}
	result, err := gedcom.NewExporter(readStore).Export(ctx, buf)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "2 SOUR @S1@\n3 NOTE Kept text\n") || strings.Contains(out, "@N9@") {
		t.Errorf("export should keep the text note and drop @N9@:\n%s", out)
	}
	want := "INDI @I1@ points to NOTE @N9@, which is not in the export; the pointer was dropped"
	if !slices.Contains(result.Warnings, want) {
		t.Errorf("export warnings = %q, want %q", result.Warnings, want)
	}
}
