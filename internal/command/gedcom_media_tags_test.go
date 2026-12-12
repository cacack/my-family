package command_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// taggedPhotoGedcom is a GEDCOM 7.0 file in which John, Mary and Will each
// link one photo with a different CROP, as other programs mark the people in
// a photo (ADR-015 §3).
const taggedPhotoGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/reunion.jpg
2 FORM image/jpeg
2 TITL Reunion
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
2 CROP
3 TOP 10
3 LEFT 20
3 HEIGHT 100
3 WIDTH 80
0 @I2@ INDI
1 NAME Mary /Roe/
1 OBJE @M1@
2 CROP
3 TOP 15
3 LEFT 120
3 HEIGHT 90
3 WIDTH 70
0 @I3@ INDI
1 NAME Will /Doe/
1 OBJE @M1@
2 CROP
3 TOP 12
3 LEFT 230
0 TRLR
`

// importGedcom imports ged into a new store and returns it.
func importGedcom(t *testing.T, ged string) *memory.ReadModelStore {
	t.Helper()
	readStore := memory.NewReadModelStore()
	result, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(context.Background(), command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(ged)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("ImportGedcom errors: %v", result.Errors)
	}
	return readStore
}

// givenNames maps each person's ID in readStore to their given name.
func givenNames(t *testing.T, readStore repository.ReadModelStore) map[string]string {
	t.Helper()
	persons, _, err := readStore.ListPersons(context.Background(), repository.DefaultListOptions())
	if err != nil {
		t.Fatalf("ListPersons: %v", err)
	}
	names := make(map[string]string)
	for _, p := range persons {
		names[p.ID.String()] = p.GivenName
	}
	return names
}

// Three people linking one photo with different CROPs import as one item,
// owned by the first of them with no crop, and a tag for each with their box
// (ADR-015 §3).
func TestImportGedcom_CroppedPhotoLinksBecomeTags(t *testing.T) {
	ctx := context.Background()
	readStore := importGedcom(t, taggedPhotoGedcom)
	names := givenNames(t, readStore)

	media, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 {
		t.Fatalf("media = %+v, %v; want one item", media, err)
	}
	photo := media[0]
	if names[photo.EntityID.String()] != "John" || photo.GroupID != nil {
		t.Errorf("photo owner %s, group %v; want John's, no group", names[photo.EntityID.String()], photo.GroupID)
	}
	wantCrop(t, "the photo", photo, [4]*int{})

	tags, err := readStore.ListMediaTagsForMedia(ctx, domain.MainBranchID, photo.ID)
	if err != nil || len(tags) != 3 {
		t.Fatalf("tags = %+v, %v; want three", tags, err)
	}
	want := map[string][4]any{
		"John": {20, 10, 80, 100},
		"Mary": {120, 15, 70, 90},
		"Will": {230, 12, nil, nil},
	}
	for _, tag := range tags {
		if tag.PersonID == nil {
			t.Errorf("tag %+v names no one", tag)
			continue
		}
		name := names[tag.PersonID.String()]
		if got := [4]any{tag.Left, tag.Top, deref(tag.Width), deref(tag.Height)}; got != want[name] {
			t.Errorf("%s's box = %v, want %v", name, got, want[name])
		}
		delete(want, name)
	}
	if len(want) > 0 {
		t.Errorf("no tag for %v", want)
	}
}

// Export, re-import and export again write the same media records, links and
// crops (ADR-015 §3), the photo owned by a family whose people are tagged.
func TestImportGedcom_PhotoTagsRoundTrip(t *testing.T) {
	const ged = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/wedding.jpg
2 FORM image/jpeg
2 TITL Wedding
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
2 CROP
3 TOP 10
3 LEFT 20
3 HEIGHT 100
3 WIDTH 80
1 OBJE @M1@
2 CROP
3 LEFT 400
0 @I2@ INDI
1 NAME Mary /Roe/
1 OBJE @M1@
2 CROP
3 TOP 15
3 LEFT 120
0 @I3@ INDI
1 NAME Will /Doe/
1 OBJE @M1@
2 CROP
3 TOP 12
3 LEFT 230
3 WIDTH 60
0 @F1@ FAM
1 HUSB @I1@
1 WIFE @I2@
1 OBJE @M1@
0 TRLR
`
	first := exportGedcom(t, importGedcom(t, ged))
	second := exportGedcom(t, importGedcom(t, first))
	if media := mediaLines(first); media != mediaLines(second) {
		t.Errorf("second export's media =\n%s\nwant the first's\n%s", mediaLines(second), media)
	}
	if n := strings.Count(first, "2 CROP"); n != 4 {
		t.Errorf("export writes %d CROPs, want one per tag (4):\n%s", n, first)
	}
}

// mediaLines returns the lines of out's OBJE records and of each record's
// OBJE links, record by record in xref order, as an export orders persons by
// ID, which a re-import changes.
func mediaLines(out string) string {
	blocks := make(map[string]string)
	var record string
	inLink, linkLevel := false, ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "0 ") {
			record = line
		}
		level, rest, _ := strings.Cut(line, " ")
		switch {
		case strings.HasSuffix(record, " OBJE"):
			blocks[record] += line + "\n"
		case strings.HasPrefix(rest, "OBJE "):
			inLink, linkLevel = true, level
			blocks[record] += line + "\n"
		case inLink && level > linkLevel:
			blocks[record] += line + "\n"
		default:
			inLink = false
		}
	}
	var b strings.Builder
	for _, record := range slices.Sorted(maps.Keys(blocks)) {
		b.WriteString("[" + record + "]\n" + blocks[record])
	}
	return b.String()
}

// An item with its own crop and tags comes back with that crop as a tag on
// its owner, owned by a tagged person (not asserted); the second round trip is
// then stable (ADR-015 §3).
func TestImportGedcom_PhotoCropAndTagsRoundTrip(t *testing.T) {
	ctx := context.Background()
	readStore := importGedcom(t, linkOnlyPhotoGedcom)
	media, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 {
		t.Fatalf("media = %+v, %v; want one item", media, err)
	}
	photo := media[0]
	var mary *repository.PersonReadModel
	persons, _, _ := readStore.ListPersons(ctx, repository.DefaultListOptions())
	for i := range persons {
		if persons[i].GivenName == "Mary" {
			mary = &persons[i]
		}
	}
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: photo.ID, PersonID: &mary.ID, Left: 120, Top: 15}); err != nil {
		t.Fatalf("CreateMediaTag: %v", err)
	}

	again := importGedcom(t, exportGedcom(t, readStore))
	media, err = again.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 {
		t.Fatalf("re-imported media = %+v, %v; want one item", media, err)
	}
	wantCrop(t, "re-imported photo", media[0], [4]*int{})
	tags, err := again.ListMediaTagsForMedia(ctx, domain.MainBranchID, media[0].ID)
	if err != nil || len(tags) != 2 {
		t.Fatalf("re-imported tags = %+v, %v; want John's crop and Mary's tag", tags, err)
	}
	againNames := givenNames(t, again)
	boxes := map[string][2]int{}
	for _, tag := range tags {
		boxes[againNames[tag.PersonID.String()]] = [2]int{tag.Left, tag.Top}
	}
	if boxes["John"] != [2]int{20, 10} || boxes["Mary"] != [2]int{120, 15} {
		t.Errorf("re-imported boxes = %v, want John's crop and Mary's tag", boxes)
	}

	second := exportGedcom(t, again)
	if third := exportGedcom(t, importGedcom(t, second)); mediaLines(third) != mediaLines(second) {
		t.Errorf("third export's media =\n%s\nwant the second's\n%s", mediaLines(third), mediaLines(second))
	}
}

// linkOnlyPhotoGedcom gives John a photo with a crop of its own; Mary is in
// the file but not linked to it.
const linkOnlyPhotoGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/reunion.jpg
2 FORM image/jpeg
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
2 CROP
3 TOP 10
3 LEFT 20
0 @I2@ INDI
1 NAME Mary /Roe/
0 TRLR
`

// A cropped photo its one owner links twice, at record level with a CROP and
// under the birth without one, imports as one item with that crop and both
// places and no tag; export, re-import and export again write the same media
// records, links and crop (ADR-015 §3, #2025).
func TestImportGedcom_OneOwnerCroppedPhotoRoundTrip(t *testing.T) {
	const ged = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/reunion.jpg
2 FORM image/jpeg
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
2 CROP
3 TOP 10
3 LEFT 20
3 HEIGHT 100
3 WIDTH 80
1 BIRT
2 DATE 1900
2 OBJE @M1@
0 TRLR
`
	ctx := context.Background()
	readStore := importGedcom(t, ged)
	media, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 {
		t.Fatalf("media = %+v, %v; want one item", media, err)
	}
	photo := media[0]
	wantCrop(t, "the photo", photo, [4]*int{new(10), new(20), new(100), new(80)})
	if len(photo.MorePlaces) != 1 || photo.MorePlaces[0].FactType != domain.FactPersonBirth {
		t.Errorf("more places = %+v, want the birth", photo.MorePlaces)
	}
	if tags, err := readStore.ListMediaTagsForMedia(ctx, domain.MainBranchID, photo.ID); err != nil || len(tags) != 0 {
		t.Errorf("tags = %+v, %v; want none", tags, err)
	}

	first := exportGedcom(t, readStore)
	second := exportGedcom(t, importGedcom(t, first))
	if media := mediaLines(first); media != mediaLines(second) {
		t.Errorf("second export's media =\n%s\nwant the first's\n%s", mediaLines(second), media)
	}
	if n := strings.Count(first, "2 CROP"); n != 1 {
		t.Errorf("export writes %d CROPs, want the item's one:\n%s", n, first)
	}
}

// Known limitation (ADR-015 §3, #2025): a photo with no crop of its own whose
// first place is under an event and whose owner is tagged in it comes back
// with the tag's box as the item's crop, a record-level first place and no
// tag, since the owner's tag link is the record's first link on re-import.
// This pins the accepted shape so a change to it is seen.
func TestImportGedcom_OwnerTaggedInPhotoUnderEventRoundTrip(t *testing.T) {
	const ged = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/reunion.jpg
2 FORM image/jpeg
0 @I1@ INDI
1 NAME John /Doe/
1 BIRT
2 DATE 1900
2 OBJE @M1@
0 TRLR
`
	ctx := context.Background()
	readStore := importGedcom(t, ged)
	media, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 {
		t.Fatalf("media = %+v, %v; want one item", media, err)
	}
	photo := media[0]
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: photo.ID, PersonID: &photo.EntityID, Left: 20, Top: 10, Width: new(80), Height: new(100)}); err != nil {
		t.Fatalf("CreateMediaTag: %v", err)
	}

	again := importGedcom(t, exportGedcom(t, readStore))
	media, err = again.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 {
		t.Fatalf("re-imported media = %+v, %v; want one item", media, err)
	}
	wantCrop(t, "re-imported photo", media[0], [4]*int{new(10), new(20), new(100), new(80)})
	if media[0].FactID != nil || len(media[0].MorePlaces) != 1 || media[0].MorePlaces[0].FactType != domain.FactPersonBirth {
		t.Errorf("re-imported places = %v + %+v, want record level then the birth", media[0].FactID, media[0].MorePlaces)
	}
	if tags, err := again.ListMediaTagsForMedia(ctx, domain.MainBranchID, media[0].ID); err != nil || len(tags) != 0 {
		t.Errorf("re-imported tags = %+v, %v; want none", tags, err)
	}
}
