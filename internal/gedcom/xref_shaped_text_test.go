package gedcom_test

import (
	"context"
	"maps"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// xrefTextGedcom has the text "@N1@", escaped as GEDCOM 5.5.1 writes it, as a
// note in every place the import keeps notes, and as a birth, marriage, death
// and burial descriptor, in a file that also has a NOTE record @N1@. Only the
// person's first note, its name's and the association's point to that record.
const xrefTextGedcom = "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n" +
	"0 @I1@ INDI\n1 NAME Ann /Example/\n2 NOTE @N1@\n2 NOTE @@N1@@\n" +
	"1 BIRT @@N1@@\n2 DATE 1850\n2 NOTE @@N1@@\n2 SOUR @S1@\n3 NOTE @@N1@@\n" +
	"1 DEAT @@N1@@\n2 DATE 1920\n2 NOTE @@N1@@\n" +
	"1 BURI @@N1@@\n2 DATE 1921\n2 NOTE @@N1@@\n" +
	"1 OCCU Smith\n2 NOTE @@N1@@\n" +
	"1 BAPL\n2 DATE 1860\n2 NOTE @@N1@@\n" +
	"1 ASSO @I2@\n2 RELA godfather\n2 NOTE @N1@\n2 NOTE @@N1@@\n" +
	"1 NOTE @N1@\n1 NOTE @@N1@@\n1 NOTE See\n2 CONT\n2 CONT @@N1@@\n2 CONT\n2 CONT or ann@@example.com\n" +
	"0 @I2@ INDI\n1 NAME Bob /Example/\n1 FAMC @F1@\n2 NOTE @@N1@@\n" +
	"0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I2@\n" +
	"1 MARR @@N1@@\n2 DATE 1875\n2 NOTE @@N1@@\n1 NOTE @@N1@@\n" +
	"0 @S1@ SOUR\n1 TITL Register\n1 NOTE @@N1@@\n" +
	"0 @R1@ REPO\n1 NAME Archive\n1 NOTE @@N1@@\n" +
	"0 @N1@ NOTE A shared note.\n0 TRLR\n"

// noteLineCounts counts out's lines that point to pointer from a tag line, and
// those whose value is text.
func noteLineCounts(out, tag, pointer, text string) (pointers, texts int) {
	for _, line := range strings.Split(out, "\n") {
		_, rest, _ := strings.Cut(line, " ")
		switch rest {
		case tag + " " + pointer:
			pointers++
		case "NOTE " + text, "CONT " + text:
			texts++
		}
	}
	return pointers, texts
}

// Text shaped like an xref stays text through a round trip, beside pointers to
// a note record with that xref (#1926).
func TestRoundTrip_TextShapedLikeAnXref(t *testing.T) {
	for _, tc := range []struct {
		version gedcomgo.Version
		tag     string
		text    string
	}{
		{gedcomgo.Version551, "NOTE", "@@N1@@"},
		{gedcomgo.Version70, "SNOTE", "@@N1@"},
	} {
		t.Run(string(tc.version), func(t *testing.T) {
			wantPointers, _ := noteLineCounts(xrefTextGedcom, "NOTE", "@N1@", "@@N1@@")
			wantTexts := strings.Count(xrefTextGedcom, "@@N1@@")
			result, first := importAndExportVersion(t, xrefTextGedcom, tc.version)
			for _, w := range result.Warnings {
				if strings.Contains(w, "N1@") {
					t.Errorf("import warned about the text: %s", w)
				}
			}
			pointers, texts := noteLineCounts(first, tc.tag, "@N1@", tc.text)
			if pointers != wantPointers || texts != wantTexts {
				t.Errorf("export has %d pointers and %d texts, want %d and %d:\n%s", pointers, texts, wantPointers, wantTexts, first)
			}
			_, second := importAndExportVersion(t, first, tc.version)
			if !maps.Equal(recordsByHead(second), recordsByHead(first)) {
				t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
			}
		})
	}
}

// The case of #1926: a birth descriptor "N1", which is no pointer, and a birth
// note "@N1@" are both kept as text, with no note record to point to.
func TestRoundTrip_BirthDescriptorAndNoteShapedLikeAnXref(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Example/\n" +
		"1 BIRT N1\n2 DATE 1850\n2 NOTE @@N1@\n0 TRLR\n"
	_, out := importAndExport70(t, data)
	if want := "2 NOTE @@N1@\n2 NOTE N1\n"; !strings.Contains(out, want) {
		t.Errorf("export has no\n%s\nin:\n%s", want, out)
	}
}

// Importing a second file whose NOTE @N1@ is renamed moves its pointers to
// the new xref and leaves the text "@N1@" alone, and only the records that
// point to a note count as its references (#1926).
func TestImport_RenamedNoteLeavesTextShapedLikeItsXref(t *testing.T) {
	ctx := context.Background()
	store := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), store)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "first.ged",
		Reader:   strings.NewReader("0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @I9@ INDI\n1 NAME Cid /Example/\n0 @N1@ NOTE Already here.\n0 TRLR\n"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "second.ged", Reader: strings.NewReader(xrefTextGedcom),
	}); err != nil {
		t.Fatal(err)
	}
	persons, err := repository.ListAllOn(ctx, domain.MainBranchID, 100, store.ListPersons)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range persons {
		if p.GivenName != "Ann" {
			continue
		}
		if want := "@N2@" + domain.NoteSeparator + "@@N1@" + domain.NoteSeparator + "See\n\n@@N1@\n\nor ann@example.com"; p.Notes != want {
			t.Errorf("Notes = %q, want %q", p.Notes, want)
		}
		if want := "@@N1@" + domain.NoteSeparator + "@@N1@"; p.BirthNotes != want {
			t.Errorf("BirthNotes = %q, want %q", p.BirthNotes, want)
		}
	}
	notes, err := repository.ListAllOn(ctx, domain.MainBranchID, 100, store.ListNotes)
	if err != nil {
		t.Fatal(err)
	}
	refs, err := gedcom.NotesReferences(ctx, store, domain.MainBranchID, notes)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"@N1@": "", "@N2@": "association name person"}
	for _, n := range notes {
		var types []string
		for _, ref := range refs[n.ID] {
			types = append(types, ref.Type)
		}
		if got := strings.Join(types, " "); got != want[n.GedcomXref] {
			t.Errorf("references to %s = %q, want %q", n.GedcomXref, got, want[n.GedcomXref])
		}
	}
}

// A 7.0 record NOTE with a space before "@N1@" is text (gedcom-go#1022), and a
// 5.5.1 one is a padded pointer; each keeps its place among the other notes.
func TestImport_RecordNoteWithPaddedXref(t *testing.T) {
	const rest = domain.NoteSeparator + "Text." + domain.NoteSeparator + "@N1@"
	for _, tc := range []struct{ name, version, below, want string }{
		{"5.5.1", "5.5.1", "", "@N1@" + rest},
		{"7.0", "7.0", "", " @N1@" + rest},
		{"7.0 with CONT", "7.0", "2 CONT more\n", " @N1@\nmore" + rest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, store := importAndExportStore(t, "0 HEAD\n1 GEDC\n2 VERS "+tc.version+"\n0 @I1@ INDI\n1 NAME Ann /Example/\n"+
				"1 NOTE  @N1@\n"+tc.below+"1 NOTE Text.\n1 NOTE @N1@\n0 @N1@ NOTE Shared.\n0 TRLR\n", gedcomgo.Version70)
			persons, err := repository.ListAllOn(context.Background(), domain.MainBranchID, 100, store.ListPersons)
			if err != nil || len(persons) != 1 {
				t.Fatalf("persons = %v, err = %v", persons, err)
			}
			if persons[0].Notes != tc.want {
				t.Errorf("Notes = %q, want %q", persons[0].Notes, tc.want)
			}
		})
	}
}
