package gedcom_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cacack/gedcom-go/v3/decoder"
	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// The tests in this file, and TestFoldContinuations_MatchesGedcomGo, confirm
// the gedcom-go behaviors the media import and export rely on (#1900), so an
// upgrade that changes one fails here.

var gedcomVersions = []gedcomgo.Version{gedcomgo.Version55, gedcomgo.Version551, gedcomgo.Version70}

// forEachVersion runs test for each GEDCOM version, with records as a file of
// that version.
func forEachVersion(t *testing.T, records string, test func(t *testing.T, version gedcomgo.Version, data string)) {
	t.Helper()
	for _, version := range gedcomVersions {
		t.Run(string(version), func(t *testing.T) {
			test(t, version, "0 HEAD\n1 GEDC\n2 VERS "+string(version)+"\n"+records+"0 TRLR\n")
		})
	}
}

func decodeGedcom(t *testing.T, data string) *gedcomgo.Document {
	t.Helper()
	doc, err := decoder.Decode(strings.NewReader(data))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return doc
}

// notKeptPaths returns the paths of result's not_kept entries that start with
// prefix.
func notKeptPaths(notKept []gedcom.NotKept, prefix string) []string {
	var paths []string
	for _, nk := range notKept {
		if strings.HasPrefix(nk.Path, prefix) {
			paths = append(paths, nk.Path)
		}
	}
	return paths
}

// Under an inline OBJE, where no GEDCOM version defines a restriction,
// gedcom-go gives a _RESN among the link's extension tags and a RESN only
// among the record's raw tags, with a warning. The import reads neither, so
// both items are unrestricted, and not_kept lists both.
func TestGedcomGo_InlineMediaRestriction(t *testing.T) {
	const records = `0 @I1@ INDI
1 NAME Ann /Lee/
1 OBJE
2 FILE a.jpg
3 FORM image/jpeg
2 RESN confidential
1 OBJE
2 FILE b.jpg
3 FORM image/jpeg
2 _RESN confidential
`
	forEachVersion(t, records, func(t *testing.T, version gedcomgo.Version, data string) {
		indi := decodeGedcom(t, data).Individuals()[0]
		if len(indi.Media) != 2 {
			t.Fatalf("links = %d, want 2", len(indi.Media))
		}
		if tags := indi.Media[0].Tags; len(tags) != 0 {
			t.Errorf("tags of the link with RESN = %+v, want none", tags)
		}
		if !slices.ContainsFunc(indi.Tags, func(tag *gedcomgo.Tag) bool { return tag.Level == 2 && tag.Tag == "RESN" }) {
			t.Error("the person's raw tags lack the RESN line")
		}
		tags := indi.Media[1].Tags
		if len(tags) != 1 || tags[0].Level != 1 || tags[0].Tag != "_RESN" || tags[0].Value != "confidential" {
			t.Errorf("tags of the link with _RESN = %+v, want its level-1 _RESN", tags)
		}

		result, _, rs := importAndExportStore(t, data, version)
		media, err := rs.ListAllMedia(context.Background(), domain.MainBranchID)
		if err != nil || len(media) != 2 {
			t.Fatalf("media = %+v, %v; want 2 items", media, err)
		}
		for _, m := range media {
			if m.Restriction != "" {
				t.Errorf("restriction of %q = %q, want none", m.Files[0].Path, m.Restriction)
			}
		}
		if got := notKeptPaths(result.NotKept, "INDI.OBJE."); !slices.Contains(got, "INDI.OBJE.RESN") || !slices.Contains(got, "INDI.OBJE._RESN") {
			t.Errorf("not_kept = %q, want the RESN and the _RESN", got)
		}
		if !slices.ContainsFunc(result.Warnings, func(w string) bool { return strings.Contains(w, "RESN is not allowed under OBJE") }) {
			t.Errorf("warnings = %q, want one for the RESN", result.Warnings)
		}
	})
}

// An empty file reference is written as a FILE line with no value, not left
// out with its FORM, and reads back as one file with an empty reference.
func TestGedcomGo_EmptyFileReference(t *testing.T) {
	const records = "0 @I1@ INDI\n1 NAME Ann /Lee/\n1 OBJE @O1@\n0 @O1@ OBJE\n1 FILE\n2 FORM image/jpeg\n2 TITL Story\n"
	forEachVersion(t, records, func(t *testing.T, version gedcomgo.Version, data string) {
		_, out := importAndExportVersion(t, data, version)
		want := []string{"0 @O1@ OBJE", "1 FILE", "2 FORM image/jpeg", "2 TITL Story"}
		if got := recordOf(out, "0 @O1@ OBJE"); !slices.Equal(got, want) {
			t.Errorf("record = %q, want %q", got, want)
		}
		files := decodeGedcom(t, out).MediaObjects()[0].Files
		if len(files) != 1 || files[0].FileRef != "" || files[0].Form != "image/jpeg" {
			t.Errorf("files read back = %+v, want one with an empty reference", files)
		}
	})
}

// The encoder leaves out a CROP field that is 0, its default, and keeps the
// CROP line even when every field is, as mediaCrop relies on.
func TestGedcomGo_ZeroCropFields(t *testing.T) {
	for _, tc := range []struct {
		name, crop string
		want       []string
		region     gedcomgo.CropRegion
	}{
		{"some zero", "3 TOP 0\n3 LEFT 0\n3 HEIGHT 30\n3 WIDTH 40\n", []string{"3 HEIGHT 30", "3 WIDTH 40"}, gedcomgo.CropRegion{Height: 30, Width: 40}},
		{"some absent", "3 TOP 10\n3 LEFT 20\n", []string{"3 TOP 10", "3 LEFT 20"}, gedcomgo.CropRegion{Top: 10, Left: 20}},
		{"all zero", "3 TOP 0\n3 LEFT 0\n", nil, gedcomgo.CropRegion{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, out := importAndExport70(t, "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Lee/\n1 OBJE @O1@\n2 CROP\n"+tc.crop+
				"0 @O1@ OBJE\n1 FILE a.jpg\n2 FORM image/jpeg\n0 TRLR\n")
			indi := recordOf(out, "0 @I1@ INDI")
			at := slices.Index(indi, "2 CROP")
			if at < 0 {
				t.Fatalf("person record = %q, want a CROP", indi)
			}
			if got := indi[at+1:]; !slices.Equal(got, tc.want) {
				t.Errorf("lines under CROP = %q, want %q", got, tc.want)
			}
			links := decodeGedcom(t, out).Individuals()[0].Media
			if len(links) != 1 || links[0].Crop == nil || *links[0].Crop != tc.region {
				t.Errorf("links read back = %+v, want one with crop %+v", links, tc.region)
			}
		})
	}
}

// A NOTE @VOID@ or SNOTE @VOID@ stays among the note pointers, NoteXRefs on a
// link and NoteXRefs or SharedNoteXRefs by its tag on a record, and is never
// inline text. The import leaves it out of the item's description, with a
// warning: the record's, or the link's if only the link has it.
func TestGedcomGo_VoidMediaNotePointers(t *testing.T) {
	const records = `0 @I1@ INDI
1 NAME Ann /Lee/
1 OBJE @O1@
2 NOTE @VOID@
2 SNOTE @VOID@
2 NOTE Held by the family
1 OBJE @O2@
2 NOTE @VOID@
0 @O1@ OBJE
1 FILE a.jpg
2 FORM image/jpeg
1 NOTE @VOID@
1 SNOTE @VOID@
0 @O2@ OBJE
1 FILE b.jpg
2 FORM image/jpeg
`
	forEachVersion(t, records, func(t *testing.T, version gedcomgo.Version, data string) {
		doc := decodeGedcom(t, data)
		void := []string{gedcom.NullPointer}
		link := doc.Individuals()[0].Media[0]
		if !slices.Equal(link.NoteXRefs, append(void, void...)) || !slices.Equal(link.InlineNotes, []string{"Held by the family"}) {
			t.Errorf("link pointers %q, inline %q; want both VOID pointers and the text", link.NoteXRefs, link.InlineNotes)
		}
		obj := doc.MediaObjects()[0]
		if !slices.Equal(obj.NoteXRefs, void) || !slices.Equal(obj.SharedNoteXRefs, void) || len(obj.InlineNotes) != 0 {
			t.Errorf("record pointers %q and %q, inline %q; want one VOID in each and no text", obj.NoteXRefs, obj.SharedNoteXRefs, obj.InlineNotes)
		}

		result, out := importAndExportVersion(t, data, version)
		for _, where := range []string{"Media @O1@", "Individual @I1@"} {
			if want := where + ": OBJE note @VOID@ points to no note record; not imported"; !slices.Contains(result.Warnings, want) {
				t.Errorf("warnings %q lack %q", result.Warnings, want)
			}
		}
		if strings.Contains(out, "VOID") || !strings.Contains(out, "1 FILE a.jpg\n2 FORM image/jpeg\n1 NOTE Held by the family\n") {
			t.Errorf("export = %s\nwant the text and no VOID", out)
		}
	})
}

// A line break in a title or file reference cannot start a line of its own:
// it is written as CONT, a CRLF read back as "\n". A title reads back whole.
// A file reference keeps only its first line, a gap in gedcom-go:
// https://github.com/cacack/gedcom-go/issues/1182
func TestGedcomGo_LineBreaksInFileAndTitle(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	rs := memory.NewReadModelStore()
	person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Ann", Surname: "Lee", Version: 1, UpdatedAt: now}
	if err := rs.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatalf("SavePerson: %v", err)
	}
	if err := rs.SaveMedia(ctx, domain.MainBranchID, &repository.MediaReadModel{
		ID: uuid.New(), EntityType: "person", EntityID: person.ID, Title: "one\r\n0 @X1@ INDI", MediaType: domain.MediaPhoto,
		Files:   []domain.MediaFile{{Path: "a\n0 @X2@ INDI", Format: "image/jpeg"}},
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}

	for _, version := range gedcomVersions {
		t.Run(string(version), func(t *testing.T) {
			var buf bytes.Buffer
			if _, err := gedcom.NewExporter(rs).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
				t.Fatalf("export: %v", err)
			}
			doc := decodeGedcom(t, buf.String())
			if got := len(doc.Individuals()); got != 1 {
				t.Errorf("individuals = %d, want 1: a line break forged a record:\n%s", got, buf.String())
			}
			objs := doc.MediaObjects()
			if len(objs) != 1 || len(objs[0].Files) != 1 {
				t.Fatalf("media = %+v, want one record with one file", objs)
			}
			if got, want := objs[0].Files[0].Title, "one\n0 @X1@ INDI"; got != want {
				t.Errorf("title = %q, want %q", got, want)
			}
			if got := objs[0].Files[0].FileRef; got != "a" {
				t.Errorf("file reference = %q, want its first line %q (gedcom-go#1182)", got, "a")
			}
		})
	}
}

// gedcom-go gives a source record's own OBJE links. One in the citation of
// the source's NOTE is with that note, and one under DATA, where no version
// allows it, only a raw tag; the import follows neither, and says so.
func TestGedcomGo_MediaNestedUnderSource(t *testing.T) {
	const records = `0 @I1@ INDI
1 NAME Ann /Lee/
0 @S1@ SOUR
1 TITL Register
1 DATA
2 OBJE @O2@
1 OBJE @O1@
1 NOTE Copied
2 SOUR @S2@
3 OBJE @O3@
0 @S2@ SOUR
1 TITL Index
0 @O1@ OBJE
1 FILE a.jpg
2 FORM image/jpeg
0 @O2@ OBJE
1 FILE b.jpg
2 FORM image/jpeg
0 @O3@ OBJE
1 FILE c.jpg
2 FORM image/jpeg
`
	forEachVersion(t, records, func(t *testing.T, version gedcomgo.Version, data string) {
		src := decodeGedcom(t, data).Sources()[0]
		if len(src.Media) != 1 || src.Media[0].MediaXRef != "@O1@" {
			t.Errorf("source links = %+v, want only @O1@", src.Media)
		}
		if len(src.InlineNoteDetails) != 1 || len(src.InlineNoteDetails[0].SourceCitations) != 1 {
			t.Fatalf("note details = %+v, want one citation", src.InlineNoteDetails)
		}
		if links := src.InlineNoteDetails[0].SourceCitations[0].Media; len(links) != 1 || links[0].MediaXRef != "@O3@" {
			t.Errorf("links of the note's citation = %+v, want @O3@", links)
		}

		result, _ := importAndExportVersion(t, data, version)
		if result.MediaImported != 1 {
			t.Errorf("MediaImported = %d, want 1", result.MediaImported)
		}
		for _, xref := range []string{"@O2@", "@O3@"} {
			if want := `Media ` + xref + ` ("") is linked to no person, family or source; not imported`; !slices.Contains(result.Warnings, want) {
				t.Errorf("warnings %q lack %q", result.Warnings, want)
			}
		}
		if got := notKeptPaths(result.NotKept, "SOUR."); !slices.Contains(got, "SOUR.DATA.OBJE") || !slices.Contains(got, "SOUR.NOTE.SOUR.OBJE") {
			t.Errorf("not_kept = %q, want both nested links", got)
		}
	})
}

// Several files in one OBJE record, which GEDCOM 5.5.1 allows, do not upgrade
// an export to 7.0; a translation of a file, which it does not, does.
func TestGedcomGo_MultiFileMediaVersion(t *testing.T) {
	const files = "1 FILE a.jpg\n2 FORM image/jpeg\n1 FILE b.jpg\n2 FORM image/jpeg\n"
	for _, tc := range []struct {
		name, files string
		want        gedcomgo.Version
	}{
		{"several files", files, gedcomgo.Version55},
		{"a translation", files + "2 TRAN b.png\n3 FORM image/png\n", gedcomgo.Version70},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Lee/\n1 OBJE @O1@\n0 @O1@ OBJE\n" + tc.files + "0 TRLR\n"
			_, out := importAndExportVersion(t, data, "") // no version chosen
			doc := decodeGedcom(t, out)
			if doc.Header.Version != tc.want {
				t.Errorf("version = %s, want %s", doc.Header.Version, tc.want)
			}
			got := doc.MediaObjects()[0].Files
			if len(got) != 2 || got[0].FileRef != "a.jpg" || got[1].FileRef != "b.jpg" {
				t.Errorf("files = %+v, want a.jpg and b.jpg", got)
			}
		})
	}
}
