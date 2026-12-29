package command_test

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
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

// An owner tagged in their own uncropped photo first placed under an event
// keeps the tag: the export links the tag after the event's link, so the
// re-import makes the item from the event's link, with no crop, and reads the
// tag link as a tag. Export, re-import and export again write the same media
// records and links (ADR-015 §3, #2030).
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

	first := exportGedcom(t, readStore)
	again := importGedcom(t, first)
	media, err = again.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 {
		t.Fatalf("re-imported media = %+v, %v; want one item", media, err)
	}
	wantCrop(t, "re-imported photo", media[0], [4]*int{})
	if media[0].FactID == nil || media[0].FactType != domain.FactPersonBirth || len(media[0].MorePlaces) != 0 {
		t.Errorf("re-imported places = %s %v + %+v, want the birth only", media[0].FactType, media[0].FactID, media[0].MorePlaces)
	}
	wantOwnerTag(t, again, media[0])
	if second := exportGedcom(t, again); mediaLines(second) != mediaLines(first) {
		t.Errorf("second export's media =\n%s\nwant the first's\n%s", mediaLines(second), mediaLines(first))
	}
}

// An owner tagged in their own uncropped photo first placed under a citation
// keeps the tag the same way: the export links the tag after the citation's
// link (#2030).
func TestImportGedcom_OwnerTaggedInPhotoUnderCitationRoundTrip(t *testing.T) {
	const ged = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/reunion.jpg
2 FORM image/jpeg
0 @S1@ SOUR
1 TITL Family Register
0 @I1@ INDI
1 NAME John /Doe/
1 BIRT
2 DATE 1900
2 SOUR @S1@
3 PAGE p. 1
3 OBJE @M1@
0 TRLR
`
	ctx := context.Background()
	readStore := importGedcom(t, ged)
	media, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 || media[0].CitationID == nil {
		t.Fatalf("media = %+v, %v; want one item under the citation", media, err)
	}
	photo := media[0]
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: photo.ID, PersonID: &photo.EntityID, Left: 20, Top: 10, Width: new(80), Height: new(100)}); err != nil {
		t.Fatalf("CreateMediaTag: %v", err)
	}

	first := exportGedcom(t, readStore)
	again := importGedcom(t, first)
	media, err = again.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 {
		t.Fatalf("re-imported media = %+v, %v; want one item", media, err)
	}
	wantCrop(t, "re-imported photo", media[0], [4]*int{})
	if media[0].CitationID == nil || media[0].FactID != nil || len(media[0].MorePlaces) != 0 {
		t.Errorf("re-imported places = citation %v fact %v + %+v, want the citation only", media[0].CitationID, media[0].FactID, media[0].MorePlaces)
	}
	wantOwnerTag(t, again, media[0])
	if second := exportGedcom(t, again); mediaLines(second) != mediaLines(first) {
		t.Errorf("second export's media =\n%s\nwant the first's\n%s", mediaLines(second), mediaLines(first))
	}
}

// An owner tagged in their own photo first placed under an event that is not
// exported, as it was deleted, still keeps the tag: the event's links go to
// the record, the place's link first (#2030).
func TestImportGedcom_OwnerTaggedInPhotoUnderDeletedEventRoundTrip(t *testing.T) {
	const ged = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/reunion.jpg
2 FORM image/jpeg
0 @I1@ INDI
1 NAME John /Doe/
1 RESI
2 DATE 1900
2 OBJE @M1@
0 TRLR
`
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(ged)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	media, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 || media[0].FactID == nil {
		t.Fatalf("media = %+v, %v; want one item under the residence", media, err)
	}
	photo := media[0]
	if _, err := handler.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: photo.ID, PersonID: &photo.EntityID, Left: 20, Top: 10, Width: new(80), Height: new(100)}); err != nil {
		t.Fatalf("CreateMediaTag: %v", err)
	}
	event, err := readStore.GetEvent(ctx, domain.MainBranchID, *photo.FactID)
	if err != nil || event == nil {
		t.Fatalf("GetEvent = %+v, %v", event, err)
	}
	if err := handler.DeleteLifeEvent(ctx, event.ID, event.Version, "test"); err != nil {
		t.Fatalf("DeleteLifeEvent: %v", err)
	}

	out := exportGedcom(t, readStore)
	if strings.Contains(out, "RESI") {
		t.Fatalf("export writes the deleted residence:\n%s", out)
	}
	again := importGedcom(t, out)
	media, err = again.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(media) != 1 {
		t.Fatalf("re-imported media = %+v, %v; want one item", media, err)
	}
	wantCrop(t, "re-imported photo", media[0], [4]*int{})
	if media[0].FactID != nil || media[0].CitationID != nil || len(media[0].MorePlaces) != 0 {
		t.Errorf("re-imported places = %v + %+v, want record level only", media[0].FactID, media[0].MorePlaces)
	}
	wantOwnerTag(t, again, media[0])
}

// Two people each own an item of one grouped photo, first placed under an
// event, and one of them is tagged in it. Whichever item of the group holds
// the tag (a re-import gives it to the first), the export links it after the
// tagged owner's own link, under their event: export, re-import and export
// again write the same media records and links (ADR-015 §3, #2034).
func TestImportGedcom_OwnerTaggedInGroupedPhotoUnderEventRoundTrip(t *testing.T) {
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
0 @I2@ INDI
1 NAME Mary /Roe/
1 DEAT
2 DATE 1980
2 OBJE @M1@
0 TRLR
`
	const (
		link    = "2 OBJE @O1@\n"
		tagLink = link + "3 CROP\n4 TOP 10\n4 LEFT 20\n4 HEIGHT 100\n4 WIDTH 80\n"
	)
	for _, tt := range []struct {
		tagged, john, mary string // the tagged person, and the links each record has
	}{
		{"John", link + tagLink, link},
		{"Mary", link, link + tagLink},
	} {
		for _, item := range []string{"John", "Mary"} {
			t.Run(fmt.Sprintf("%s tagged in the item of %s", tt.tagged, item), func(t *testing.T) {
				ctx := context.Background()
				readStore := importGedcom(t, ged)
				person := personMedia(t, ctx, readStore, tt.tagged).EntityID
				handler := command.NewHandler(memory.NewEventStore(), readStore)
				if _, err := handler.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: personMedia(t, ctx, readStore, item).ID, PersonID: &person, Left: 20, Top: 10, Width: new(80), Height: new(100)}); err != nil {
					t.Fatalf("CreateMediaTag: %v", err)
				}

				want := "[0 @I1@ INDI]\n" + tt.john + "[0 @I2@ INDI]\n" + tt.mary
				first := exportGedcom(t, readStore)
				if got := mediaLines(first); !strings.HasPrefix(got, want+"[0 @O1@ OBJE]\n") {
					t.Errorf("first export's media =\n%s\nwant the links\n%s", got, want)
				}

				again := importGedcom(t, first)
				media, err := again.ListAllMedia(ctx, domain.MainBranchID)
				if err != nil || len(media) != 2 || media[0].GroupID == nil || media[1].GroupID == nil || *media[0].GroupID != *media[1].GroupID {
					t.Fatalf("re-imported media = %+v, %v; want one group of two items", media, err)
				}
				names := givenNames(t, again)
				var tagged []string
				for _, m := range media {
					owner := names[m.EntityID.String()]
					wantCrop(t, owner+"'s re-imported item", m, [4]*int{})
					wantFact := map[string]domain.FactType{"John": domain.FactPersonBirth, "Mary": domain.FactPersonDeath}[owner]
					if m.FactID == nil || m.FactType != wantFact || len(m.MorePlaces) != 0 {
						t.Errorf("%s's re-imported places = %s %v + %+v, want %s only", owner, m.FactType, m.FactID, m.MorePlaces, wantFact)
					}
					tags, err := again.ListMediaTagsForMedia(ctx, domain.MainBranchID, m.ID)
					if err != nil {
						t.Fatalf("ListMediaTagsForMedia: %v", err)
					}
					for _, tag := range tags {
						tagged = append(tagged, fmt.Sprintf("%s %d,%d %vx%v", names[tag.PersonID.String()], tag.Left, tag.Top, deref(tag.Width), deref(tag.Height)))
					}
				}
				if wantTags := []string{tt.tagged + " 20,10 80x100"}; !slices.Equal(tagged, wantTags) {
					t.Errorf("re-imported tags = %q, want %q", tagged, wantTags)
				}
				if second := exportGedcom(t, again); mediaLines(second) != mediaLines(first) {
					t.Errorf("second export's media =\n%s\nwant the first's\n%s", mediaLines(second), mediaLines(first))
				}
			})
		}
	}
}

// wantOwnerTag checks that photo has one tag, of its owner, with the box the
// owner-tag tests give it.
func wantOwnerTag(t *testing.T, readStore *memory.ReadModelStore, photo repository.MediaReadModel) {
	t.Helper()
	tags, err := readStore.ListMediaTagsForMedia(context.Background(), domain.MainBranchID, photo.ID)
	if err != nil || len(tags) != 1 {
		t.Fatalf("tags = %+v, %v; want the owner's one", tags, err)
	}
	tag := tags[0]
	if tag.PersonID == nil || *tag.PersonID != photo.EntityID || tag.Left != 20 || tag.Top != 10 || deref(tag.Width) != 80 || deref(tag.Height) != 100 {
		t.Errorf("tag = %+v, want the owner's at (20,10) 80x100", tag)
	}
}

// A photo's whole description comes back when someone else is tagged in it,
// whichever person's record is written first: a re-import can make the item
// from the tagged person's link, which has no notes (#1901).
func TestExportGedcom_TaggedPhotoKeepsNoteAfterText(t *testing.T) {
	const description = "Scanned.\n\nSecond from the left.\n\nWearing a hat."
	low, high := uuid.MustParse("00000000-0000-0000-0000-000000000001"), uuid.MustParse("00000000-0000-0000-0000-000000000002")
	for _, order := range []struct {
		name       string
		john, mary uuid.UUID
	}{{"owner first", low, high}, {"tagged person first", high, low}} {
		for _, crop := range []bool{true, false} {
			for _, target := range []gedcomgo.Version{"", gedcomgo.Version551, gedcomgo.Version70} {
				t.Run(fmt.Sprintf("%s, crop %t, version %q", order.name, crop, target), func(t *testing.T) {
					ctx := context.Background()
					rs := memory.NewReadModelStore()
					photo := &repository.MediaReadModel{
						ID: uuid.New(), EntityType: "person", EntityID: order.john, Title: "Reunion", Description: description,
						MediaType: domain.MediaPhoto, Files: []domain.MediaFile{{Path: "reunion.jpg", Format: "image/jpeg"}}, Version: 1,
					}
					if crop {
						photo.CropLeft, photo.CropTop = new(20), new(10)
					}
					for _, err := range []error{
						rs.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{ID: order.john, GivenName: "John", Surname: "Doe", Version: 1}),
						rs.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{ID: order.mary, GivenName: "Mary", Surname: "Roe", Version: 1}),
						rs.SaveNote(ctx, domain.MainBranchID, &repository.NoteReadModel{ID: uuid.New(), GedcomXref: "@N1@", Text: "Second from the left.", Version: 1}),
						rs.SaveMedia(ctx, domain.MainBranchID, photo),
						rs.SaveMediaTag(ctx, domain.MainBranchID, &repository.MediaTagReadModel{ID: uuid.New(), MediaID: photo.ID, PersonID: &order.mary, Left: 120, Top: 15, Version: 1}),
					} {
						if err != nil {
							t.Fatalf("seed: %v", err)
						}
					}
					var buf bytes.Buffer
					if _, err := gedcom.NewExporter(rs).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: target}); err != nil {
						t.Fatalf("export: %v", err)
					}
					media, err := importGedcom(t, buf.String()).ListAllMedia(ctx, domain.MainBranchID)
					if err != nil || len(media) == 0 {
						t.Fatalf("re-imported media = %+v, %v; want the photo", media, err)
					}
					for _, m := range media {
						if m.Description != description {
							t.Errorf("re-imported description = %q, want %q; export:\n%s", m.Description, description, buf.String())
						}
					}
				})
			}
		}
	}
}

// An owner tagged in their own photo leaves a shared note's text written once:
// their own link comes first and holds the pointer (#1901).
func TestExportGedcom_OwnerTaggedPhotoPointsToNoteAfterText(t *testing.T) {
	ctx := context.Background()
	readStore := importGedcom(t, `0 HEAD
1 GEDC
2 VERS 7.0
0 @N1@ SNOTE Second from the left.
0 @M1@ OBJE
1 FILE reunion.jpg
2 FORM image/jpeg
1 NOTE Scanned.
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
2 SNOTE @N1@
1 OBJE @M1@
2 CROP
3 TOP 10
3 LEFT 20
0 TRLR
`)
	out := exportGedcom(t, readStore)
	if n := strings.Count(out, "Second from the left."); n != 1 {
		t.Errorf("the note's text is in the export %d times, want once:\n%s", n, out)
	}
	const want = "Scanned.\n\nSecond from the left."
	for _, rs := range []repository.ReadModelStore{readStore, importGedcom(t, out)} {
		photo := personMedia(t, ctx, rs, "John")
		if tags, err := rs.ListMediaTagsForMedia(ctx, domain.MainBranchID, photo.ID); err != nil || len(tags) != 1 {
			t.Errorf("tags = %+v, %v; want John's", tags, err)
		}
		if photo.Description != want {
			t.Errorf("description = %q, want %q", photo.Description, want)
		}
	}
}
