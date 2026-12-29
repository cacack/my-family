package command_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// placeOrderGedcom is John, with a birth and a death, his marriage, and a
// photo that neither record links yet.
const placeOrderGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/portrait.jpg
2 FORM image/jpeg
0 @I1@ INDI
1 NAME John /Doe/
1 BIRT
2 DATE 1900
1 DEAT
2 DATE 1970
1 FAMS @F1@
0 @F1@ FAM
1 HUSB @I1@
1 MARR
2 DATE 1925
0 TRLR
`

// oneMedia returns the only media item of readStore.
func oneMedia(t *testing.T, readStore *memory.ReadModelStore) repository.MediaReadModel {
	t.Helper()
	media, err := readStore.ListAllMedia(context.Background(), domain.MainBranchID)
	if err != nil || len(media) != 1 {
		t.Fatalf("media = %+v, %v; want one item", media, err)
	}
	return media[0]
}

// placeNames names each of m's places: its fact type, or "record".
func placeNames(m repository.MediaReadModel) []string {
	var names []string
	for _, place := range m.Places() {
		switch {
		case place.CitationID != nil:
			names = append(names, "citation")
		case place.FactID != nil:
			names = append(names, string(place.FactType))
		default:
			names = append(names, "record")
		}
	}
	return names
}

// A photo keeps the order of its places and its own crop through export,
// re-import and export again, whichever place is first; its links are
// numbered only when they would be read in another order (ADR-015 §3, #2032).
func TestImportGedcom_PhotoPlaceOrderRoundTrip(t *testing.T) {
	const (
		record   = "record"
		birth    = string(domain.FactPersonBirth)
		death    = string(domain.FactPersonDeath)
		burial   = string(domain.FactPersonBurial) // John has none: an event since deleted
		marriage = string(domain.FactFamilyMarriage)
	)
	for _, tc := range []struct {
		name     string
		owner    string // the record linking the photo
		places   []string
		cropped  bool
		tagged   bool     // John is tagged in the photo
		want     []string // the re-imported places; nil for places
		numbered int      // links the export numbers
	}{
		{name: "cropped, birth then record", owner: "INDI", places: []string{birth, record}, cropped: true, numbered: 2},
		{name: "uncropped, birth then record", owner: "INDI", places: []string{birth, record}, numbered: 2},
		{name: "cropped, record between events out of file order", owner: "INDI", places: []string{death, record, birth}, cropped: true, numbered: 3},
		{name: "cropped, events out of file order", owner: "INDI", places: []string{death, birth}, cropped: true, numbered: 2},
		{name: "cropped, record then birth", owner: "INDI", places: []string{record, birth}, cropped: true},
		{name: "uncropped, birth then record, owner tagged", owner: "INDI", places: []string{birth, record}, tagged: true, numbered: 2},
		{name: "cropped, birth then record, owner tagged", owner: "INDI", places: []string{birth, record}, cropped: true, tagged: true, numbered: 2},
		{name: "cropped, deleted event then record", owner: "INDI", places: []string{burial, record}, cropped: true, want: []string{record}},
		{name: "cropped, deleted event then record, owner tagged", owner: "INDI", places: []string{burial, record}, cropped: true, tagged: true, want: []string{record}},
		{name: "uncropped, record then birth then deleted event", owner: "INDI", places: []string{record, birth, burial}, want: []string{record, birth}},
		{name: "uncropped, deleted event then birth then record", owner: "INDI", places: []string{burial, birth, record}, want: []string{record, birth}},
		{name: "uncropped, deleted event then birth then deleted event", owner: "INDI", places: []string{burial, birth, burial}, want: []string{record, birth}},
		{name: "cropped, birth then deleted event then record", owner: "INDI", places: []string{birth, burial, record}, cropped: true, want: []string{birth, record}, numbered: 2},
		{name: "cropped, marriage then record", owner: "FAM", places: []string{marriage, record}, cropped: true, numbered: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			name := map[string]string{"INDI": "1 NAME John /Doe/\n", "FAM": "1 HUSB @I1@\n"}[tc.owner]
			readStore := importGedcom(t, strings.Replace(placeOrderGedcom, name, name+"1 OBJE @M1@\n", 1))
			photo := oneMedia(t, readStore)
			places := make([]domain.MediaPlace, len(tc.places))
			for i, place := range tc.places {
				switch place {
				case record:
				case burial:
					places[i] = domain.MediaPlace{FactType: domain.FactPersonBurial, FactID: new(uuid.New())}
				default:
					places[i] = domain.MediaPlace{FactType: domain.FactType(place), FactID: &photo.EntityID}
				}
			}
			photo.FactType, photo.FactID, photo.MorePlaces = places[0].FactType, places[0].FactID, places[1:]
			crop := [4]*int{}
			if tc.cropped {
				photo.CropTop, photo.CropLeft, photo.CropHeight, photo.CropWidth = new(11), new(22), new(33), new(44)
				crop = cropOf(photo)
			}
			if err := readStore.SaveMedia(ctx, domain.MainBranchID, &photo); err != nil {
				t.Fatalf("SaveMedia: %v", err)
			}
			if tc.tagged {
				handler := command.NewHandler(memory.NewEventStore(), readStore)
				if _, err := handler.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: photo.ID, PersonID: &photo.EntityID, Left: 20, Top: 10, Width: new(80), Height: new(100)}); err != nil {
					t.Fatalf("CreateMediaTag: %v", err)
				}
			}

			first := exportGedcom(t, readStore)
			if n := strings.Count(mediaLines(first), " _LINK_ORDER "); n != tc.numbered {
				t.Errorf("export numbers %d links, want %d:\n%s", n, tc.numbered, first)
			}
			again := importGedcom(t, first)
			got := oneMedia(t, again)
			want := tc.want
			if want == nil {
				want = tc.places
			}
			if names := placeNames(got); !slices.Equal(names, want) {
				t.Errorf("re-imported places = %q, want %q; exported:\n%s", names, want, first)
			}
			wantCrop(t, "re-imported photo", got, crop)
			if tc.tagged {
				wantOwnerTag(t, again, got)
			} else if tags, err := again.ListMediaTagsForMedia(ctx, domain.MainBranchID, got.ID); err != nil || len(tags) != 0 {
				t.Errorf("re-imported tags = %+v, %v; want none", tags, err)
			}
			if second := exportGedcom(t, again); mediaLines(second) != mediaLines(first) {
				t.Errorf("second export's media =\n%s\nwant the first's\n%s", mediaLines(second), mediaLines(first))
			}
		})
	}
}

// citedPlacesGedcom links one photo from John's birth, its citation, and the
// citations of his name and record, and another from his marriage and the
// family record's citation.
const citedPlacesGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/portrait.jpg
2 FORM image/jpeg
0 @M2@ OBJE
1 FILE photos/wedding.jpg
2 FORM image/jpeg
0 @S1@ SOUR
1 TITL Family Register
0 @I1@ INDI
1 NAME John /Doe/
2 SOUR @S1@
3 PAGE name
3 OBJE @M1@
1 BIRT
2 DATE 1900
2 OBJE @M1@
2 SOUR @S1@
3 PAGE birth
3 OBJE @M1@
1 FAMS @F1@
1 SOUR @S1@
2 PAGE person
2 OBJE @M1@
0 @F1@ FAM
1 HUSB @I1@
1 MARR
2 DATE 1925
2 OBJE @M2@
1 SOUR @S1@
2 PAGE family
2 OBJE @M2@
0 TRLR
`

// A photo first placed under an event, or its citation, and also under a
// citation of the name or the record, which an import reads before events,
// keeps the order of its places, its crop and its owner's tag through export,
// re-import and export again (ADR-015 §3, #2035).
func TestImportGedcom_PhotoUnderEventAndCitationRoundTrip(t *testing.T) {
	// placed returns the photo of owner ("person" or "family") and its places
	// by name: "event", or the PAGE of the citation.
	placed := func(t *testing.T, readStore *memory.ReadModelStore, owner string) (repository.MediaReadModel, map[string]domain.MediaPlace) {
		t.Helper()
		ctx := context.Background()
		media, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
		if err != nil || len(media) != 2 {
			t.Fatalf("media = %+v, %v; want two items", media, err)
		}
		at := slices.IndexFunc(media, func(m repository.MediaReadModel) bool { return m.EntityType == owner })
		if at < 0 {
			t.Fatalf("media = %+v, want one of a %s", media, owner)
		}
		places := make(map[string]domain.MediaPlace)
		for _, place := range media[at].Places() {
			name := "record"
			if place.CitationID != nil {
				citation, err := readStore.GetCitation(ctx, domain.MainBranchID, *place.CitationID)
				if err != nil || citation == nil {
					t.Fatalf("GetCitation = %+v, %v", citation, err)
				}
				name = citation.Page
			} else if place.FactID != nil {
				name = "event"
			}
			places[name] = place
		}
		return media[at], places
	}

	for _, tc := range []struct {
		owner  string
		places []string
	}{
		{"person", []string{"event", "person"}},
		{"person", []string{"event", "name"}},
		{"person", []string{"event", "name", "person"}},
		{"person", []string{"event", "birth", "person", "name"}},
		{"person", []string{"birth", "person"}},
		{"person", []string{"birth", "name"}},
		{"family", []string{"event", "family"}},
	} {
		for _, cropped := range []bool{false, true} {
			for _, tagged := range []bool{false, true} {
				if tagged && tc.owner == "family" {
					continue // only a person is tagged
				}
				t.Run(fmt.Sprintf("%s, cropped %t, tagged %t", strings.Join(tc.places, " then "), cropped, tagged), func(t *testing.T) {
					ctx := context.Background()
					readStore := importGedcom(t, citedPlacesGedcom)
					photo, byName := placed(t, readStore, tc.owner)
					places := make([]domain.MediaPlace, len(tc.places))
					for i, name := range tc.places {
						place, ok := byName[name]
						if !ok {
							t.Fatalf("imported places = %+v, want one named %q", byName, name)
						}
						places[i] = place
					}
					photo.FactType, photo.FactID, photo.CitationID, photo.MorePlaces = places[0].FactType, places[0].FactID, places[0].CitationID, places[1:]
					crop := [4]*int{}
					if cropped {
						photo.CropTop, photo.CropLeft, photo.CropHeight, photo.CropWidth = new(11), new(22), new(33), new(44)
						crop = cropOf(photo)
					}
					if err := readStore.SaveMedia(ctx, domain.MainBranchID, &photo); err != nil {
						t.Fatalf("SaveMedia: %v", err)
					}
					if tagged {
						handler := command.NewHandler(memory.NewEventStore(), readStore)
						if _, err := handler.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: photo.ID, PersonID: &photo.EntityID, Left: 20, Top: 10, Width: new(80), Height: new(100)}); err != nil {
							t.Fatalf("CreateMediaTag: %v", err)
						}
					}

					first := exportGedcom(t, readStore)
					again := importGedcom(t, first)
					got, gotByName := placed(t, again, tc.owner)
					var names []string
					for _, place := range got.Places() {
						for name, p := range gotByName {
							if p.Equal(place) {
								names = append(names, name)
							}
						}
					}
					if !slices.Equal(names, tc.places) {
						t.Errorf("re-imported places = %q, want %q; exported:\n%s", names, tc.places, first)
					}
					wantCrop(t, "re-imported photo", got, crop)
					if tagged {
						wantOwnerTag(t, again, got)
					} else if tags, err := again.ListMediaTagsForMedia(ctx, domain.MainBranchID, got.ID); err != nil || len(tags) != 0 {
						t.Errorf("re-imported tags = %+v, %v; want none", tags, err)
					}
					if second := exportGedcom(t, again); mediaLines(second) != mediaLines(first) {
						t.Errorf("second export's media =\n%s\nwant the first's\n%s", mediaLines(second), mediaLines(first))
					}
				})
			}
		}
	}
}

// An import reads a record's numbered links before its others, and ignores a
// number that is not one from 1 up (#2032).
func TestImportGedcom_LinkOrderNumbers(t *testing.T) {
	for _, tc := range []struct {
		name, recordLink, deathLink string
		want                        []string
	}{
		{"one link numbered", "", "3 _LINK_ORDER 1\n", []string{"person_death", "record", "person_birth"}},
		{"the largest number", "", "3 _LINK_ORDER 9223372036854775807\n", []string{"person_death", "record", "person_birth"}},
		{"not a number", "2 _LINK_ORDER last\n", "3 _LINK_ORDER 0\n", []string{"record", "person_birth", "person_death"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ged := strings.NewReplacer(
				"1 NAME John /Doe/\n", "1 NAME John /Doe/\n1 OBJE @M1@\n"+tc.recordLink,
				"2 DATE 1900\n", "2 DATE 1900\n2 OBJE @M1@\n",
				"2 DATE 1970\n", "2 DATE 1970\n2 OBJE @M1@\n"+tc.deathLink,
			).Replace(placeOrderGedcom)
			if got := placeNames(oneMedia(t, importGedcom(t, ged))); !slices.Equal(got, tc.want) {
				t.Errorf("places = %q, want %q", got, tc.want)
			}
		})
	}
}

// Two OBJE records with the same xref import as one item, from the first,
// holding the place of every link to the xref once, with a warning naming the
// xref (#1902).
func TestImportGedcom_MediaRecordsSharingXref(t *testing.T) {
	const file = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE photos/first.jpg
2 FORM image/jpeg
0 @M1@ OBJE
1 FILE photos/second.jpg
2 FORM image/jpeg
0 @I1@ INDI
1 NAME John /Doe/
1 BIRT
2 DATE 1900
2 OBJE @M1@
1 OBJE @M1@
1 OBJE @M1@
0 TRLR
`
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(file)})
	if err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	m := oneMedia(t, readStore)
	if result.MediaImported != 1 {
		t.Errorf("MediaImported = %d, want 1", result.MediaImported)
	}
	if len(m.Files) != 1 || m.Files[0].Path != "photos/first.jpg" {
		t.Errorf("files = %+v, want only photos/first.jpg", m.Files)
	}
	if got, want := placeNames(m), []string{"record", string(domain.FactPersonBirth)}; !slices.Equal(got, want) {
		t.Errorf("places = %v, want %v", got, want)
	}
	const warning = `2 media records share the xref @M1@; only the first is used, with the links to all of them; not imported: "photos/second.jpg"`
	if n := len(slices.DeleteFunc(slices.Clone(result.Warnings), func(w string) bool { return w != warning })); n != 1 {
		t.Errorf("warning %q given %d times, want once; warnings: %q", warning, n, result.Warnings)
	}
	for _, path := range []string{"OBJE", "OBJE.FILE"} {
		if !slices.ContainsFunc(result.NotKept, func(k gedcom.NotKept) bool { return k.Path == path && k.Count == 1 }) {
			t.Errorf("NotKept = %v, want one %s, the second record's", result.NotKept, path)
		}
	}
}
