package command_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// profilePhotoGedcom is the issue's example (#1871): John links two photos,
// and _PRIM Y marks @O1@ his primary one.
const profilePhotoGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @O2@
1 OBJE @O1@
2 _PRIM Y
0 @O1@ OBJE
1 FILE photos/doe-john.jpg
2 FORM image/jpeg
0 @O2@ OBJE
1 FILE photos/doe-house.jpg
2 FORM image/jpeg
0 TRLR
`

// importGedcomResult imports ged into a new store and returns it with the
// import's result.
func importGedcomResult(t *testing.T, ged string) (*memory.ReadModelStore, *command.ImportGedcomResult) {
	t.Helper()
	readStore := memory.NewReadModelStore()
	result, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(context.Background(), command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(ged)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("ImportGedcom errors: %v", result.Errors)
	}
	return readStore, result
}

// profilePhotoFiles returns the file path of each marked item in readStore,
// by its owner's given name.
func profilePhotoFiles(t *testing.T, readStore repository.ReadModelStore) map[string][]string {
	t.Helper()
	media, err := readStore.ListAllMedia(context.Background(), domain.MainBranchID)
	if err != nil {
		t.Fatalf("ListAllMedia: %v", err)
	}
	names := givenNames(t, readStore)
	marked := make(map[string][]string)
	for _, m := range media {
		if m.ProfilePhoto {
			if len(m.Files) == 0 {
				t.Fatalf("marked item %s has no file", m.ID)
			}
			name := names[m.EntityID.String()]
			marked[name] = append(marked[name], m.Files[0].Path)
		}
	}
	return marked
}

// The example's @O1@ imports as John's profile photo; an export marks its
// link, and only it, _PRIM Y; and a re-import keeps it (#1871).
func TestImportGedcom_ProfilePhotoRoundTrip(t *testing.T) {
	readStore, result := importGedcomResult(t, profilePhotoGedcom)
	if got := profilePhotoFiles(t, readStore); len(got) != 1 || len(got["John"]) != 1 || got["John"][0] != "photos/doe-john.jpg" {
		t.Fatalf("profile photos = %v, want John's photos/doe-john.jpg", got)
	}
	for _, nk := range result.NotKept {
		if strings.Contains(nk.Path, "_PRIM") {
			t.Errorf("not kept %+v, want _PRIM kept", nk)
		}
	}

	exported := exportGedcom(t, readStore)
	if n := strings.Count(exported, "_PRIM"); n != 1 {
		t.Fatalf("export writes %d _PRIM lines, want 1:\n%s", n, exported)
	}
	if xref := markedRecord(t, exported); !strings.Contains(objeRecord(exported, xref), "photos/doe-john.jpg") {
		t.Errorf("_PRIM marks the link to %s, want John's portrait:\n%s", xref, exported)
	}

	again := importGedcom(t, exported)
	if got := profilePhotoFiles(t, again); len(got) != 1 || len(got["John"]) != 1 || got["John"][0] != "photos/doe-john.jpg" {
		t.Errorf("re-imported profile photos = %v, want John's photos/doe-john.jpg", got)
	}
}

// markedRecord returns the xref of the OBJE link that out marks _PRIM Y.
func markedRecord(t *testing.T, out string) string {
	t.Helper()
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == "2 _PRIM Y" && i > 0 {
			if _, xref, ok := strings.Cut(lines[i-1], "1 OBJE "); ok {
				return strings.TrimSpace(xref)
			}
		}
	}
	t.Fatalf("no link marked _PRIM Y:\n%s", out)
	return ""
}

// objeRecord returns the lines of out's OBJE record xref.
func objeRecord(out, xref string) string {
	_, rest, ok := strings.Cut(out, "0 "+xref+" OBJE\n")
	if !ok {
		return ""
	}
	record, _, _ := strings.Cut(rest, "\n0 ")
	return record
}

// Only one image a person links can be their profile photo: a second mark,
// a mark on a file that is not an image, a mark from a family, and _PRIM N
// are not kept as one (#1871).
func TestImportGedcom_ProfilePhotoMarks(t *testing.T) {
	const ged = `0 HEAD
1 GEDC
2 VERS 5.5.1
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @O1@
2 _PRIM Y
1 OBJE @O2@
2 _PRIM Y
0 @I2@ INDI
1 NAME Mary /Roe/
1 OBJE @O3@
2 _PRIM Y
1 OBJE @O2@
2 _PRIM y
0 @I3@ INDI
1 NAME Will /Doe/
1 OBJE @O2@
2 _PRIM N
1 OBJE
2 FILE photos/will.png
2 FORM png
2 _PRIM Y
0 @F1@ FAM
1 HUSB @I1@
1 WIFE @I2@
1 OBJE @O1@
2 _PRIM Y
0 @O1@ OBJE
1 FILE photos/john.jpg
2 FORM image/jpeg
0 @O2@ OBJE
1 FILE photos/wedding.jpg
2 FORM image/jpeg
0 @O3@ OBJE
1 FILE papers/will.pdf
2 FORM application/pdf
0 TRLR
`
	readStore := importGedcom(t, ged)
	got := profilePhotoFiles(t, readStore)
	want := map[string]string{"John": "photos/john.jpg", "Mary": "photos/wedding.jpg", "Will": "photos/will.png"}
	if len(got) != len(want) {
		t.Errorf("profile photos = %v, want %v", got, want)
	}
	for name, file := range want {
		if len(got[name]) != 1 || got[name][0] != file {
			t.Errorf("%s's profile photos = %v, want [%s]", name, got[name], file)
		}
	}
}

// A mark is kept on an item whose FORM does not say what it is, unless the
// person marks one known to be an image, and never on one whose FORM names
// another format (#2300).
func TestImportGedcom_ProfilePhotoOfUnknownFormat(t *testing.T) {
	const ged = `0 HEAD
1 GEDC
2 VERS 7.0
0 @O1@ OBJE
1 FILE photos/john.jpg
2 FORM photo
0 @O2@ OBJE
1 FILE photos/wedding.jpg
2 FORM image/jpeg
0 @O3@ OBJE
1 FILE photos/will.jpg
2 FORM pdf
0 @O4@ OBJE
1 FILE photos/mary.jfif
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @O1@
2 _PRIM Y
0 @I2@ INDI
1 NAME Mary /Roe/
1 OBJE @O4@
2 _PRIM Y
0 @I3@ INDI
1 NAME Ruth /Roe/
1 OBJE @O1@
2 _PRIM Y
1 OBJE @O2@
2 _PRIM Y
0 @I4@ INDI
1 NAME Will /Doe/
1 OBJE @O3@
2 _PRIM Y
0 TRLR
`
	got := profilePhotoFiles(t, importGedcom(t, ged))
	want := map[string][]string{"John": {"photos/john.jpg"}, "Mary": {"photos/mary.jfif"}, "Ruth": {"photos/wedding.jpg"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("profile photos = %v, want %v", got, want)
	}
}

// An item whose imported mark Validate would refuse can still be edited, and
// keeps the mark (#2300).
func TestUpdateMedia_ImportedMarkOfUnknownFormat(t *testing.T) {
	const ged = `0 HEAD
1 GEDC
2 VERS 7.0
0 @O1@ OBJE
1 FILE photos/john.jpg
2 FORM photo
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @O1@
2 _PRIM Y
0 TRLR
`
	ctx := context.Background()
	events, readStore := memory.NewEventStore(), memory.NewReadModelStore()
	handler := command.NewHandler(events, readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(ged)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	media, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 || !media[0].ProfilePhoto {
		t.Fatalf("media = %+v, %v; want one marked item", media, err)
	}
	title := "John at the lake"
	if _, err := handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: media[0].ID, Title: &title, Version: media[0].Version}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	got, err := readStore.GetMedia(ctx, domain.MainBranchID, media[0].ID)
	if err != nil || got == nil || got.Title != title || !got.ProfilePhoto {
		t.Errorf("media = %+v, %v; want title %q and the mark", got, err, title)
	}
}

// Every link a person has to one record counts: _PRIM Y on the second marks
// the item (#1871).
func TestImportGedcom_ProfilePhotoOnLaterLink(t *testing.T) {
	const ged = `0 HEAD
1 GEDC
2 VERS 5.5.1
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @O1@
1 BIRT
2 DATE 1900
2 OBJE @O1@
3 _PRIM Y
0 @O1@ OBJE
1 FILE photos/john.jpg
2 FORM image/jpeg
0 TRLR
`
	if got := profilePhotoFiles(t, importGedcom(t, ged)); len(got["John"]) != 1 {
		t.Errorf("profile photos = %v, want John's photos/john.jpg", got)
	}
}

// An edited photo saved as a person's profile photo exports as its own OBJE
// record, with its own file, linked first on the person and marked _PRIM Y,
// even when newer photos follow it; the original keeps its record (#1924).
func TestExportGedcom_EditedProfilePhotoFirst(t *testing.T) {
	f := newProfilePhotoFixture(t)
	f.upload(t, "person", f.person, "original.jpg", createTestJPEG())
	_, err := f.handler.UploadMedia(f.ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: f.person, Title: "Edited", Filename: "edited.jpg",
		FileData: createTestJPEG(), ProfilePhoto: true,
	})
	if err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	f.upload(t, "person", f.person, "later.jpg", createTestJPEG())

	exported := exportGedcom(t, f.readStore)
	_, indi, _ := strings.Cut(exported, " INDI\n")
	indi, _, _ = strings.Cut(indi, "\n0 ")
	_, first, ok := strings.Cut(indi, "1 OBJE ")
	if !ok {
		t.Fatalf("person links no OBJE:\n%s", exported)
	}
	first, _, _ = strings.Cut(first, "\n")
	if xref := markedRecord(t, exported); xref != first {
		t.Errorf("first link is %s, _PRIM Y marks %s; want the edited photo first:\n%s", first, xref, exported)
	}
	if record := objeRecord(exported, first); !strings.Contains(record, "edited.jpg") {
		t.Errorf("first linked record = %q, want the edited photo's file", record)
	}
	for _, file := range []string{"original.jpg", "later.jpg"} {
		if !strings.Contains(exported, file) {
			t.Errorf("export lacks %s:\n%s", file, exported)
		}
	}
}
