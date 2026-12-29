package gedcom_test

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// The importer reads an OBJE record's RESN and the person, family and source
// records that link to it, each once (#1435).
func TestImportMediaObject_RestrictionAndOwners(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 RESN LOCKED, PRIVACY
1 FILE a.jpg
2 FORM image/jpeg
0 @M2@ OBJE
1 FILE b.jpg
2 FORM image/jpeg
0 @I1@ INDI
1 NAME A /B/
1 OBJE @M1@
1 OBJE @M1@
0 @F1@ FAM
1 HUSB @I1@
1 OBJE @M1@
0 @S1@ SOUR
1 TITL S
1 OBJE @M1@
0 TRLR
`
	result, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(input))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(media) != 2 {
		t.Fatalf("len(media) = %d, want 2", len(media))
	}
	m1, m2 := media[0], media[1]
	if m1.Restriction != "LOCKED, PRIVACY" {
		t.Errorf("@M1@ restriction = %q, want LOCKED, PRIVACY", m1.Restriction)
	}
	want := []gedcom.MediaOwner{
		{EntityType: "person", EntityID: result.PersonXrefToID["@I1@"]},
		{EntityType: "family", EntityID: result.FamilyXrefToID["@F1@"]},
		{EntityType: "source", EntityID: result.SourceXrefToID["@S1@"]},
	}
	if !reflect.DeepEqual(m1.Owners, want) {
		t.Errorf("@M1@ owners = %+v, want %+v", m1.Owners, want)
	}
	if m2.Restriction != "" || len(m2.Owners) != 0 {
		t.Errorf("@M2@ = restriction %q, owners %+v; want neither", m2.Restriction, m2.Owners)
	}
}

// An inline OBJE link with no title imports with none, not its file's path
// (#1975), and one with no FILE describes no media and is skipped, even with
// a 5.5 FORM beside it (#1479).
func TestImportInlineMedia_TitleFallback(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @I1@ INDI
1 NAME A /B/
1 OBJE
2 FILE photos/a.jpg
3 FORM jpg
1 OBJE
2 TITL Nothing here
1 OBJE
2 FORM bmp
1 OBJE
2 FORM jpg
2 TITL Embedded
2 BLOB
3 CONT .HM.......k.1..F.jwA.Dzzzzw............A....1.........
0 TRLR
`
	result, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(input))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(media) != 1 {
		t.Fatalf("media = %+v, want one item", media)
	}
	m := media[0]
	want := []gedcom.MediaOwner{{EntityType: "person", EntityID: result.PersonXrefToID["@I1@"]}}
	if m.Title != "" || m.FileRef != "photos/a.jpg" || m.GedcomXref != "" || m.Format != "jpg" || !reflect.DeepEqual(m.Owners, want) {
		t.Errorf("inline media = %+v, want untitled photos/a.jpg owned by @I1@ with no xref", m)
	}
}

// In the 5.5 layout a FORM with no FILE beside it decodes to a file with an
// empty path; such an inline OBJE names no file and is skipped (#1479).
func TestImportInlineMedia_FormWithoutFile55(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 5.5
0 @I1@ INDI
1 NAME A /B/
1 OBJE
2 FORM bmp
1 OBJE
2 FORM jpg
2 TITL Embedded
1 OBJE
2 FORM jpg
2 FILE photos/a.jpg
2 TITL Kept
0 TRLR
`
	_, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(input))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(media) != 1 || media[0].Title != "Kept" || media[0].FileRef != "photos/a.jpg" {
		t.Errorf("media = %+v, want only Kept", media)
	}
}

// OBJE links under citations of a name, an association and an attribute make
// the person an owner (#1479), at the citation each sits under (#1753), an
// association's among them since its citations are imported (#1981).
func TestImportMediaObject_LinksUnderNameAssociationAttributeCitations(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @M1@ OBJE
1 FILE name.jpg
0 @M2@ OBJE
1 FILE asso.jpg
0 @M3@ OBJE
1 FILE attr.jpg
0 @S1@ SOUR
1 TITL Register
0 @I2@ INDI
1 NAME God /Father/
0 @I1@ INDI
1 NAME A /B/
2 SOUR @S1@
3 OBJE @M1@
1 ASSO @I2@
2 RELA Godfather
2 SOUR @S1@
3 OBJE @M2@
1 OCCU Farmer
2 SOUR @S1@
3 OBJE @M3@
0 TRLR
`
	result, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(input))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(media) != 3 {
		t.Fatalf("media = %+v, want three records", media)
	}
	underCitation := map[string]bool{"@M1@": true, "@M2@": true, "@M3@": true}
	for _, m := range media {
		if len(m.Owners) != 1 || m.Owners[0].EntityType != "person" || m.Owners[0].EntityID != result.PersonXrefToID["@I1@"] {
			t.Errorf("%s owners = %+v, want @I1@ alone", m.GedcomXref, m.Owners)
			continue
		}
		if pos := m.Owners[0].Position; (pos.CitationID != nil) != underCitation[m.GedcomXref] || pos.FactID != nil {
			t.Errorf("%s position = %+v, want under a citation: %v", m.GedcomXref, pos, underCitation[m.GedcomXref])
		}
	}
}

// An OBJE link under the citation of an ASSO on the FAM record makes the
// family an owner, at that citation (#2330).
func TestImportMediaObject_LinkUnderFamilyAssociationCitation(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE asso.jpg
2 FORM image/jpeg
0 @S1@ SOUR
1 TITL Register
0 @I1@ INDI
1 NAME A /B/
0 @F1@ FAM
1 HUSB @I1@
1 ASSO @I1@
2 ROLE WITN
2 SOUR @S1@
3 OBJE @M1@
0 TRLR
`
	result, _, _, _, citations, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(input))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(citations) != 1 {
		t.Fatalf("citations = %+v, want the association's one", citations)
	}
	want := []gedcom.MediaOwner{{
		EntityType: "family", EntityID: result.FamilyXrefToID["@F1@"],
		Position: gedcom.MediaPosition{CitationID: &citations[0].ID},
	}}
	if len(media) != 1 || !reflect.DeepEqual(media[0].Owners, want) {
		t.Errorf("media = %+v, want one item owned by @F1@ at the association's citation", media)
	}
}

// A 5.5.1 OBJE record carries its restriction as _RESN, which the importer
// reads like RESN.
func TestImportMediaObject_ExtensionRestriction(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @M1@ OBJE
1 FILE a.jpg
2 FORM jpg
1 _RESN confidential
0 TRLR
`
	_, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(input))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(media) != 1 || media[0].Restriction != "confidential" {
		t.Fatalf("media = %+v, want one with restriction confidential", media)
	}
}

// A 5.5 OBJE record gives its TITL and FORM at level 1, which the importer
// reads when its FILE gives none; a TITL or FORM under FILE takes precedence
// (#1755).
func TestImportMediaObject_RecordLevelTitleAndForm(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 5.5
0 @M1@ OBJE
1 FILE photo.jpg
1 FORM jpg
1 TITL Wedding photo
0 @M2@ OBJE
1 FORM bmp
1 TITL Record title
1 FILE scan.tif
2 FORM tif
2 TITL File title
0 @M3@ OBJE
1 TITL No file here
1 FORM pdf
0 @M4@ OBJE
1 FILE bare.jpg
0 TRLR
`
	_, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(input))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(media) != 4 {
		t.Fatalf("len(media) = %d, want 4", len(media))
	}
	tests := []struct {
		xref, title, format, fileFormat string
	}{
		{"@M1@", "Wedding photo", "jpg", "jpg"},
		{"@M2@", "File title", "tif", "tif"},
		{"@M3@", "No file here", "pdf", ""},
		{"@M4@", "", "", ""},
	}
	for i, tt := range tests {
		m := media[i]
		if m.GedcomXref != tt.xref || m.Title != tt.title || m.Format != tt.format || m.MimeType != tt.format {
			t.Errorf("media[%d] = xref %q, title %q, format %q, mime %q; want %q, %q, %q",
				i, m.GedcomXref, m.Title, m.Format, m.MimeType, tt.xref, tt.title, tt.format)
		}
		if len(m.Files) > 0 && m.Files[0].Format != tt.fileFormat {
			t.Errorf("%s file format = %q, want %q", tt.xref, m.Files[0].Format, tt.fileFormat)
		}
	}
}

// mediaExportStore holds a person with an uploaded private photo and a
// family with an imported document whose title and type were edited since.
func mediaExportStore(t *testing.T) *memory.ReadModelStore {
	t.Helper()
	ctx := context.Background()
	rs := memory.NewReadModelStore()
	now := time.Now()
	person := &repository.PersonReadModel{ID: uuid.New(), GedcomXref: "@I1@", GivenName: "Ann", Surname: "Lee", Version: 1, UpdatedAt: now}
	family := &repository.FamilyReadModel{ID: uuid.New(), GedcomXref: "@F1@", Partner1ID: &person.ID, RelationshipType: domain.RelationMarriage, Version: 1, UpdatedAt: now}
	if err := rs.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatalf("SavePerson: %v", err)
	}
	if err := rs.SaveFamily(ctx, domain.MainBranchID, family); err != nil {
		t.Fatalf("SaveFamily: %v", err)
	}
	for _, m := range []*repository.MediaReadModel{
		{
			ID: uuid.New(), EntityType: "person", EntityID: person.ID, Title: "Portrait", MimeType: "image/png",
			MediaType: domain.MediaPhoto, Filename: "portrait.png", FileSize: 1, FileData: []byte{1},
			Restriction: "confidential", Version: 1, CreatedAt: now, UpdatedAt: now,
		},
		{
			ID: uuid.New(), EntityType: "family", EntityID: family.ID, Title: "Marriage record", MediaType: domain.MediaPhoto,
			GedcomXref: "@M7@", Files: []domain.MediaFile{
				{Path: "scans/marriage.tif", Format: "tif", MediaType: "DOCUMENT", Title: "Old title"},
				{Path: "scans/marriage-back.tif", Format: "tif"},
			}, Version: 1, CreatedAt: now, UpdatedAt: now,
		},
	} {
		if err := rs.SaveMedia(ctx, domain.MainBranchID, m); err != nil {
			t.Fatalf("SaveMedia: %v", err)
		}
	}
	return rs
}

// recordOf returns the lines of out's level-0 record whose first line is head.
func recordOf(out, head string) []string {
	var record []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "0 ") {
			if len(record) > 0 && record[0] == head {
				return record
			}
			record = nil
		}
		record = append(record, line)
	}
	return nil
}

// A 5.5 export writes an OBJE record per media item, linked from its owner,
// with the item's title and type on the first file and its restriction as
// _RESN, and stays 5.5 (#1435).
func TestExport_MediaRecords(t *testing.T) {
	var buf bytes.Buffer
	result, err := gedcom.NewExporter(mediaExportStore(t)).Export(context.Background(), &buf)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	if result.Version != gedcomgo.Version55 || result.MediaExported != 2 {
		t.Errorf("version %s, media exported %d; want 5.5 and 2", result.Version, result.MediaExported)
	}

	indi := strings.Join(recordOf(out, "0 @I1@ INDI"), "\n")
	fam := strings.Join(recordOf(out, "0 @F1@ FAM"), "\n")
	if !strings.Contains(indi, "1 OBJE @O1@") || !strings.Contains(fam, "1 OBJE @O2@") {
		t.Errorf("owners do not link their media:\n%s", out)
	}
	for head, want := range map[string]string{
		"0 @O1@ OBJE": "1 FILE portrait.png\n2 FORM image/png\n3 TYPE PHOTO\n2 TITL Portrait\n1 _RESN confidential",
		"0 @O2@ OBJE": "1 FILE scans/marriage.tif\n2 FORM tif\n3 TYPE PHOTO\n2 TITL Marriage record\n1 FILE scans/marriage-back.tif\n2 FORM tif",
	} {
		if got := strings.Join(recordOf(out, head), "\n"); got != head+"\n"+want {
			t.Errorf("%s exported as\n%s\nwant\n%s\n%s", head, got, head, want)
		}
	}
}

// A 7.0 export writes the restriction as the RESN 7.0 defines on OBJE.
func TestExport_MediaRestrictionIn70(t *testing.T) {
	var buf bytes.Buffer
	if _, err := gedcom.NewExporter(mediaExportStore(t)).ExportWithOptions(context.Background(), &buf, gedcom.ExportOptions{TargetVersion: gedcomgo.Version70}); err != nil {
		t.Fatalf("export: %v", err)
	}
	obj := recordOf(buf.String(), "0 @O1@ OBJE")
	if !slices.Contains(obj, "1 RESN confidential") || slices.Contains(obj, "1 _RESN confidential") {
		t.Errorf("7.0 OBJE record = %q, want RESN and no _RESN", obj)
	}
}

// The exported media come back on import with their title, files and
// restriction.
func TestExport_MediaRecordsReimport(t *testing.T) {
	for _, version := range []gedcomgo.Version{gedcomgo.Version55, gedcomgo.Version551, gedcomgo.Version70} {
		t.Run(string(version), func(t *testing.T) {
			var buf bytes.Buffer
			if _, err := gedcom.NewExporter(mediaExportStore(t)).ExportWithOptions(context.Background(), &buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
				t.Fatalf("export: %v", err)
			}
			_, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), &buf)
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			byTitle := map[string]gedcom.MediaData{}
			for _, m := range media {
				byTitle[m.Title] = m
			}
			portrait, record := byTitle["Portrait"], byTitle["Marriage record"]
			if portrait.Restriction != "confidential" || portrait.MediaType != domain.MediaPhoto || len(portrait.Owners) != 1 ||
				len(portrait.Files) != 1 || portrait.Files[0].Path != "portrait.png" {
				t.Errorf("Portrait = %+v, want the private photo portrait.png with one owner", portrait)
			}
			if record.Restriction != "" || record.MediaType != domain.MediaPhoto || len(record.Owners) != 1 || len(record.Files) != 2 {
				t.Errorf("Marriage record = %+v, want the photo with two files and one owner", record)
			}
		})
	}
}

// An item with no file references is written with a FILE naming its filename,
// or, if it has content, its title; one imported with no FILE, and an empty
// file reference, as Ancestry writes, are written with an empty FILE (#1585).
// Every FILE has a FORM (#1974), and an untitled item has no TITL (#1975).
func TestExport_MediaWithoutFileReference(t *testing.T) {
	ctx := context.Background()
	rs := memory.NewReadModelStore()
	now := time.Now()
	person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Ann", Surname: "Lee", Version: 1, UpdatedAt: now}
	if err := rs.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatalf("SavePerson: %v", err)
	}
	for _, m := range []*repository.MediaReadModel{
		{Title: "Scan", MimeType: "image/png", MediaType: domain.MediaPhoto, FileSize: 1, FileData: []byte{1}},
		{Title: "Ancestry photo", MediaType: domain.MediaDocument, GedcomXref: "@M2@", Files: []domain.MediaFile{{Format: "jpg"}}},
		{MediaType: domain.MediaDocument, GedcomXref: "@M1@"},
	} {
		m.ID, m.EntityType, m.EntityID, m.Version, m.CreatedAt, m.UpdatedAt = uuid.New(), "person", person.ID, 1, now, now
		if err := rs.SaveMedia(ctx, domain.MainBranchID, m); err != nil {
			t.Fatalf("SaveMedia: %v", err)
		}
	}

	var buf bytes.Buffer
	if _, err := gedcom.NewExporter(rs).Export(ctx, &buf); err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"1 FILE Scan\n2 FORM image/png\n3 TYPE PHOTO\n2 TITL Scan",
		"1 FILE\n2 FORM jpg\n2 TITL Ancestry photo",
		"1 FILE\n2 FORM application/octet-stream\n0 ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks\n%s\nin\n%s", want, out)
		}
	}
	if strings.Contains(out, "TITL @") {
		t.Errorf("export writes an xref as a title:\n%s", out)
	}
}

// The items of a media group are written as one OBJE record linked from each
// owner, except an item whose file was edited apart from the others, which is
// written as its own record (#1478).
func TestExport_MediaGroupRecords(t *testing.T) {
	ctx := context.Background()
	rs := memory.NewReadModelStore()
	now := time.Now()
	group := uuid.New()
	for i, path := range []string{"photos/reunion.jpg", "photos/reunion.jpg", "photos/reunion-cropped.jpg"} {
		person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "P", Surname: strings.Repeat("x", i+1), Version: 1, UpdatedAt: now}
		if err := rs.SavePerson(ctx, domain.MainBranchID, person); err != nil {
			t.Fatalf("SavePerson: %v", err)
		}
		m := &repository.MediaReadModel{ID: uuid.New(), EntityType: "person", EntityID: person.ID, Title: "Reunion", MediaType: domain.MediaPhoto,
			GedcomXref: "@M1@", Files: []domain.MediaFile{{Path: path, Format: "jpg"}},
			Restriction: "confidential", GroupID: &group, Version: 1, CreatedAt: now, UpdatedAt: now}
		if err := rs.SaveMedia(ctx, domain.MainBranchID, m); err != nil {
			t.Fatalf("SaveMedia: %v", err)
		}
	}

	var buf bytes.Buffer
	result, err := gedcom.NewExporter(rs).Export(ctx, &buf)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	if result.MediaExported != 2 {
		t.Errorf("media exported %d, want 2 (the shared record and the edited copy):\n%s", result.MediaExported, out)
	}
	links := map[string]int{}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "1 OBJE @") {
			links[line]++
		}
	}
	for _, xref := range []string{"@O1@", "@O2@"} {
		want := 2
		if slices.Contains(recordOf(out, "0 "+xref+" OBJE"), "1 FILE photos/reunion-cropped.jpg") {
			want = 1
		}
		if links["1 OBJE "+xref] != want {
			t.Errorf("%s is linked %d times, want %d:\n%s", xref, links["1 OBJE "+xref], want, out)
		}
	}
}

// A person holding two alike items of a group, as a person merge can leave,
// links the group's record once in each place, and a re-import gives that
// person one item with those places (#1507, #1973).
func TestExport_MediaGroupLinkedOncePerOwner(t *testing.T) {
	ctx := context.Background()
	rs := memory.NewReadModelStore()
	now := time.Now()
	group := uuid.New()
	survivor := &repository.PersonReadModel{ID: uuid.New(), GedcomXref: "@I1@", GivenName: "Ann", Surname: "Lee", Version: 1, UpdatedAt: now}
	other := &repository.PersonReadModel{ID: uuid.New(), GedcomXref: "@I2@", GivenName: "Bob", Surname: "Lee", Version: 1, UpdatedAt: now}
	for _, p := range []*repository.PersonReadModel{survivor, other} {
		if err := rs.SavePerson(ctx, domain.MainBranchID, p); err != nil {
			t.Fatalf("SavePerson: %v", err)
		}
	}
	survivorBirth := []domain.MediaPlace{{FactType: domain.FactPersonBirth, FactID: &survivor.ID}}
	for _, owner := range []uuid.UUID{survivor.ID, survivor.ID, other.ID} {
		m := &repository.MediaReadModel{ID: uuid.New(), EntityType: "person", EntityID: owner, Title: "Reunion", MediaType: domain.MediaPhoto,
			GedcomXref: "@M1@", Files: []domain.MediaFile{{Path: "photos/reunion.jpg", Format: "jpg"}},
			GroupID: &group, Version: 1, CreatedAt: now, UpdatedAt: now}
		if owner == survivor.ID {
			m.MorePlaces = survivorBirth
		}
		if err := rs.SaveMedia(ctx, domain.MainBranchID, m); err != nil {
			t.Fatalf("SaveMedia: %v", err)
		}
	}

	var buf bytes.Buffer
	result, err := gedcom.NewExporter(rs).Export(ctx, &buf)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	if result.MediaExported != 1 {
		t.Fatalf("media exported %d, want 1:\n%s", result.MediaExported, out)
	}
	for head, want := range map[string][2]int{"0 @I1@ INDI": {1, 1}, "0 @I2@ INDI": {1, 0}} {
		var links [2]int // on the record, under the birth
		for _, line := range recordOf(out, head) {
			switch line {
			case "1 OBJE @O1@":
				links[0]++
			case "2 OBJE @O1@":
				links[1]++
			}
		}
		if links != want {
			t.Errorf("%s links @O1@ %v times (record, birth), want %v:\n%s", head, links, want, out)
		}
	}

	imported, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(ctx, strings.NewReader(out))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(media) != 1 || len(media[0].Owners) != 2 {
		t.Fatalf("re-imported media = %+v, want one record with two owners", media)
	}
	for _, xref := range []string{"@I1@", "@I2@"} {
		id := imported.PersonXrefToID[xref]
		n := slices.IndexFunc(media[0].Owners, func(o gedcom.MediaOwner) bool { return o.EntityID == id })
		if n < 0 {
			t.Errorf("%s is not an owner of the re-imported record: %+v", xref, media[0].Owners)
			continue
		}
		if more, want := len(media[0].Owners[n].MorePositions), map[string]int{"@I1@": 1, "@I2@": 0}[xref]; more != want {
			t.Errorf("%s owner has %d more places, want %d: %+v", xref, more, want, media[0].Owners[n])
		}
	}
}

// Media linked below record level or inline imports as items of the record
// that contains the link, which keep where the link sat (#1753). An export
// writes each link there again, under a record or life event, an attribute or
// a citation, and re-importing it gives every item the same owner and
// position (#1479, #1753). @M1@, linked from John's record and his BIRT, is
// one item in both places (#1973).
func TestExport_NestedAndInlineMediaRoundTrip(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 5.5.1
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @M1@ OBJE
1 FILE birth.jpg
2 FORM jpg
2 TITL Birth certificate
0 @M2@ OBJE
1 FILE marriage.jpg
2 FORM jpg
2 TITL Marriage record
0 @M3@ OBJE
1 FILE census.jpg
2 FORM jpg
2 TITL Census page
0 @M4@ OBJE
1 FILE grave.jpg
2 FORM jpg
2 TITL Grave
0 @M5@ OBJE
1 FILE decree.jpg
2 FORM jpg
2 TITL Divorce decree
0 @S1@ SOUR
1 TITL Census
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
1 OBJE
2 FILE photos/john.jpg
3 FORM jpg
2 TITL John at ten
1 BIRT
2 OBJE @M1@
2 SOUR @S1@
3 OBJE @M3@
1 BURI
2 PLAC Springfield
2 OBJE @M4@
1 OCCU Farmer
2 OBJE
3 FILE scans/work.pdf
4 FORM pdf
3 TITL Work record
1 FAMS @F1@
0 @F1@ FAM
1 HUSB @I1@
1 MARR
2 OBJE @M2@
1 DIV
2 DATE 1950
2 OBJE @M5@
0 TRLR
`
	ctx := context.Background()
	rs := memory.NewReadModelStore()
	if _, err := command.NewHandler(memory.NewEventStore(), rs).ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "m.ged", Reader: strings.NewReader(input),
	}); err != nil {
		t.Fatalf("import: %v", err)
	}
	want := map[string]string{
		"Birth certificate": "person | person > record person_birth",
		"John at ten":       "person",
		"Census page":       "person > citation of person_birth",
		"Grave":             "person > event person_burial",
		"Work record":       "person > attribute person_occupation",
		"Marriage record":   "family > record family_marriage",
		"Divorce decree":    "family > event family_divorce",
	}
	if got := mediaPlaces(t, rs); !maps.Equal(got, want) {
		t.Fatalf("imported media places = %v, want %v", got, want)
	}

	for _, version := range []gedcomgo.Version{gedcomgo.Version55, gedcomgo.Version551, gedcomgo.Version70} {
		t.Run(string(version), func(t *testing.T) {
			var buf bytes.Buffer
			result, err := gedcom.NewExporter(rs).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: version})
			if err != nil {
				t.Fatalf("export: %v", err)
			}
			out := buf.String()
			if result.MediaExported != len(want) {
				t.Errorf("media exported %d, want %d:\n%s", result.MediaExported, len(want), out)
			}
			// OBJE pointers by level: 1 on the record, 2 under an event or
			// attribute, 3 under an event's citation
			links := func(head string) [3]int {
				var n [3]int
				for _, line := range recordOf(out, head) {
					for level := range n {
						if strings.HasPrefix(line, fmt.Sprintf("%d OBJE @", level+1)) {
							n[level]++
						}
					}
				}
				return n
			}
			if p, f := links("0 @I1@ INDI"), links("0 @F1@ FAM"); p != [3]int{2, 3, 1} || f != [3]int{0, 2, 0} {
				t.Errorf("OBJE links by level: person %v, family %v; want [2 3 1] and [0 2 0]:\n%s", p, f, out)
			}

			again := memory.NewReadModelStore()
			if _, err := command.NewHandler(memory.NewEventStore(), again).ImportGedcom(ctx, command.ImportGedcomInput{
				Filename: "again.ged", Reader: strings.NewReader(out),
			}); err != nil {
				t.Fatalf("re-import: %v", err)
			}
			if got := mediaPlaces(t, again); !maps.Equal(got, want) {
				t.Errorf("re-imported media places = %v, want %v:\n%s", got, want, out)
			}
		})
	}
}

// An item placed under a life event or citation the export does not write,
// as one since deleted, is linked from its owner's record; one placed under
// the record's birth writes that BIRT even when it holds nothing else (#1753).
// One under a record death or marriage that holds nothing else is linked from
// the record too: an empty DEAT would re-import as death evidence, and an
// empty MARR would make the family a marriage.
func TestExport_PlacedMediaFallsBackToRecord(t *testing.T) {
	ctx := context.Background()
	rs := memory.NewReadModelStore()
	now := time.Now()
	person := &repository.PersonReadModel{ID: uuid.New(), GedcomXref: "@I1@", GivenName: "Ann", Surname: "Lee", Version: 1, UpdatedAt: now}
	if err := rs.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatalf("SavePerson: %v", err)
	}
	family := &repository.FamilyReadModel{ID: uuid.New(), GedcomXref: "@F1@", Partner1ID: &person.ID, RelationshipType: domain.RelationPartnership, Version: 1, UpdatedAt: now}
	if err := rs.SaveFamily(ctx, domain.MainBranchID, family); err != nil {
		t.Fatalf("SaveFamily: %v", err)
	}
	gone := uuid.New()
	for _, m := range []*repository.MediaReadModel{
		{Title: "Lost event", FactType: domain.FactPersonBurial, FactID: &gone},
		{Title: "Lost citation", CitationID: &gone},
		{Title: "Birth", FactType: domain.FactPersonBirth, FactID: &person.ID},
		{Title: "Death", FactType: domain.FactPersonDeath, FactID: &person.ID},
		{Title: "Marriage", EntityType: "family", FactType: domain.FactFamilyMarriage, FactID: &family.ID},
	} {
		m.ID, m.EntityID, m.MediaType = uuid.New(), person.ID, domain.MediaPhoto
		if m.EntityType == "family" {
			m.EntityID = family.ID
		} else {
			m.EntityType = "person"
		}
		m.Files = []domain.MediaFile{{Path: m.Title + ".jpg", Format: "jpg"}}
		m.Version, m.CreatedAt, m.UpdatedAt = 1, now, now
		if err := rs.SaveMedia(ctx, domain.MainBranchID, m); err != nil {
			t.Fatalf("SaveMedia: %v", err)
		}
	}

	var buf bytes.Buffer
	if _, err := gedcom.NewExporter(rs).Export(ctx, &buf); err != nil {
		t.Fatalf("export: %v", err)
	}
	var record, birth int
	lines := recordOf(buf.String(), "0 @I1@ INDI")
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "1 OBJE @"):
			record++
		case line == "1 BIRT" && i+1 < len(lines) && strings.HasPrefix(lines[i+1], "2 OBJE @"):
			birth++
		}
	}
	if record != 3 || birth != 1 || slices.Contains(lines, "1 DEAT") {
		t.Errorf("record links %d, BIRT links %d; want 3 and 1, and no DEAT:\n%s", record, birth, buf.String())
	}
	fam := recordOf(buf.String(), "0 @F1@ FAM")
	if !slices.ContainsFunc(fam, func(line string) bool { return strings.HasPrefix(line, "1 OBJE @") }) ||
		slices.Contains(fam, "1 MARR") {
		t.Errorf("family record wants its link and no MARR:\n%s", strings.Join(fam, "\n"))
	}
}

// mediaPlaces describes where each media item of rs sits, by title: its
// owner's type, then the record fact, life event, attribute or citation of
// that owner its link sat under, if any.
func mediaPlaces(t *testing.T, rs repository.ReadModelStore) map[string]string {
	t.Helper()
	ctx := context.Background()
	all, err := rs.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil {
		t.Fatalf("ListAllMedia: %v", err)
	}
	places := make(map[string]string, len(all))
	for _, m := range all {
		var each []string
		for _, p := range m.Places() {
			place := m.EntityType
			switch {
			case p.CitationID != nil:
				c, err := rs.GetCitation(ctx, domain.MainBranchID, *p.CitationID)
				if err != nil || c == nil || c.FactOwnerID != m.EntityID {
					t.Fatalf("%s citation = %+v, %v; want one of its owner", m.Title, c, err)
				}
				place += " > citation of " + string(c.FactType)
			case p.FactID != nil && *p.FactID == m.EntityID:
				place += " > record " + string(p.FactType)
			case p.FactID != nil:
				if e, err := rs.GetEvent(ctx, domain.MainBranchID, *p.FactID); err == nil && e != nil && e.OwnerID == m.EntityID && e.FactType == p.FactType {
					place += " > event " + string(e.FactType)
				} else if a, err := rs.GetAttribute(ctx, domain.MainBranchID, *p.FactID); err == nil && a != nil && a.PersonID == m.EntityID && a.FactType == p.FactType {
					place += " > attribute " + string(a.FactType)
				} else {
					t.Fatalf("%s fact %s %s is no event or attribute of its owner", m.Title, p.FactType, *p.FactID)
				}
			}
			each = append(each, place)
		}
		places[m.Title] = strings.Join(each, " | ")
	}
	return places
}

// mediaListCounter counts the media list calls an export makes.
type mediaListCounter struct {
	repository.ReadModelStore
	calls int
}

func (c *mediaListCounter) ListMediaForEntity(ctx context.Context, entityType string, entityID uuid.UUID, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
	c.calls++
	return c.ReadModelStore.ListMediaForEntity(ctx, entityType, entityID, opts)
}

func (c *mediaListCounter) ListMediaInGroup(ctx context.Context, branchID domain.BranchID, groupID uuid.UUID) ([]repository.MediaReadModel, error) {
	c.calls++
	return c.ReadModelStore.ListMediaInGroup(ctx, branchID, groupID)
}

func (c *mediaListCounter) ListAllMedia(ctx context.Context, branchID domain.BranchID) ([]repository.MediaReadModel, error) {
	c.calls++
	return c.ReadModelStore.ListAllMedia(ctx, branchID)
}

// An export lists media a number of times that does not grow with the number
// of people, families and sources (#1480).
func TestExport_MediaReadsDoNotGrowWithOwners(t *testing.T) {
	exportCalls := func(people int) int {
		t.Helper()
		ctx := context.Background()
		rs := memory.NewReadModelStore()
		now := time.Now()
		var first uuid.UUID
		for i := range people {
			p := &repository.PersonReadModel{ID: uuid.New(), GivenName: fmt.Sprintf("P%d", i), Surname: "Lee", Version: 1, UpdatedAt: now}
			if err := rs.SavePerson(ctx, domain.MainBranchID, p); err != nil {
				t.Fatalf("SavePerson: %v", err)
			}
			if i == 0 {
				first = p.ID
			}
			if i%2 == 1 {
				f := &repository.FamilyReadModel{ID: uuid.New(), Partner1ID: &p.ID, Version: 1, UpdatedAt: now}
				if err := rs.SaveFamily(ctx, domain.MainBranchID, f); err != nil {
					t.Fatalf("SaveFamily: %v", err)
				}
			}
		}
		photo := &repository.MediaReadModel{ID: uuid.New(), EntityType: "person", EntityID: first, Title: "Portrait",
			MediaType: domain.MediaPhoto, Filename: "portrait.png", Version: 1, CreatedAt: now, UpdatedAt: now}
		if err := rs.SaveMedia(ctx, domain.MainBranchID, photo); err != nil {
			t.Fatalf("SaveMedia: %v", err)
		}
		counter := &mediaListCounter{ReadModelStore: rs}
		var buf bytes.Buffer
		result, err := gedcom.NewExporter(counter).Export(ctx, &buf)
		if err != nil {
			t.Fatalf("export: %v", err)
		}
		if result.PersonsExported != people || result.MediaExported != 1 {
			t.Errorf("exported %d people and %d media, want %d and 1", result.PersonsExported, result.MediaExported, people)
		}
		return counter.calls
	}
	small, large := exportCalls(5), exportCalls(50)
	if small != large {
		t.Errorf("an export of 5 people lists media %d times, of 50 people %d times; want the same", small, large)
	}
}

// An item's crop, title and description are exported, the crop on its
// owner's first link as GEDCOM 7.0, and import back equal (#1584); the link
// in its other place carries none (#1973). The photo is linked twice by its
// one owner, so its crop is the item's, not a photo tag (ADR-015 §3, #2025).
func TestExport_MediaCropTitleAndDescriptionRoundTrip(t *testing.T) {
	ctx := context.Background()
	rs := memory.NewReadModelStore()
	now := time.Now()
	person := &repository.PersonReadModel{ID: uuid.New(), GedcomXref: "@I1@", GivenName: "Ann", Surname: "Lee", Version: 1, UpdatedAt: now}
	if err := rs.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatalf("SavePerson: %v", err)
	}
	item := &repository.MediaReadModel{
		ID: uuid.New(), EntityType: "person", EntityID: person.ID, Title: "Ann at the reunion",
		Description: "Taken in 1910.\n\nSecond from the left.", MediaType: domain.MediaPhoto,
		Files:    []domain.MediaFile{{Path: "photos/reunion.jpg", Format: "image/jpeg", Title: "Reunion"}},
		CropLeft: new(20), CropTop: new(10), CropWidth: new(80), CropHeight: new(100),
		MorePlaces: []domain.MediaPlace{{FactType: domain.FactPersonBirth, FactID: &person.ID}},
		Version:    1, CreatedAt: now, UpdatedAt: now,
	}
	if err := rs.SaveMedia(ctx, domain.MainBranchID, item); err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}

	var buf bytes.Buffer
	result, err := gedcom.NewExporter(rs).Export(ctx, &buf)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	if result.Version != gedcomgo.Version70 {
		t.Errorf("version = %s, want 7.0 for the crop", result.Version)
	}
	link := "1 OBJE @O1@\n2 CROP\n3 TOP 10\n3 LEFT 20\n3 HEIGHT 100\n3 WIDTH 80"
	birth := "1 BIRT\n2 OBJE @O1@\n"
	if indi := strings.Join(recordOf(out, "0 @I1@ INDI"), "\n") + "\n"; !strings.Contains(indi, link) || !strings.Contains(indi, birth) {
		t.Errorf("person record =\n%s\nwant the link\n%s\nand, with no crop,\n%s", indi, link, birth)
	}

	_, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(ctx, &buf)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(media) != 1 || len(media[0].Owners) != 1 || len(media[0].Tags) != 0 {
		t.Fatalf("media = %+v, want one record with one owner and no tags", media)
	}
	owner := media[0].Owners[0]
	if len(owner.MorePositions) != 1 || owner.MorePositions[0].FactType != domain.FactPersonBirth {
		t.Errorf("re-imported more places = %+v, want the birth", owner.MorePositions)
	}
	if title, description, _ := media[0].OwnerText(owner); title != item.Title || description != item.Description {
		t.Errorf("re-imported title %q, description %q; want %q, %q", title, description, item.Title, item.Description)
	}
	for name, pair := range map[string][2]*int{
		"left": {owner.CropLeft, item.CropLeft}, "top": {owner.CropTop, item.CropTop},
		"width": {owner.CropWidth, item.CropWidth}, "height": {owner.CropHeight, item.CropHeight},
	} {
		if pair[0] == nil || *pair[0] != *pair[1] {
			t.Errorf("re-imported crop %s = %v, want %d", name, pair[0], *pair[1])
		}
	}
}

// An item with no crop is linked with no CROP, and the export stays 5.5; its
// description is the record's NOTE.
func TestExport_MediaDescriptionWithoutCrop(t *testing.T) {
	ctx := context.Background()
	rs := memory.NewReadModelStore()
	now := time.Now()
	person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Ann", Surname: "Lee", Version: 1, UpdatedAt: now}
	if err := rs.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatalf("SavePerson: %v", err)
	}
	if err := rs.SaveMedia(ctx, domain.MainBranchID, &repository.MediaReadModel{
		ID: uuid.New(), EntityType: "person", EntityID: person.ID, Title: "Portrait", Description: "Studio portrait.",
		MimeType: "image/png", MediaType: domain.MediaPhoto, Filename: "portrait.png", FileSize: 1, FileData: []byte{1},
		Version: 1, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}
	var buf bytes.Buffer
	result, err := gedcom.NewExporter(rs).Export(ctx, &buf)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	if result.Version != gedcomgo.Version55 || strings.Contains(out, "CROP") {
		t.Errorf("version %s with CROP %t, want 5.5 and no CROP", result.Version, strings.Contains(out, "CROP"))
	}
	if obj := recordOf(out, "0 @O1@ OBJE"); !slices.Contains(obj, "1 NOTE Studio portrait.") {
		t.Errorf("OBJE record = %q, want the description as its NOTE", obj)
	}
}

// Ancestry's ID for a media item is written back as _OID on its one OBJE
// record, whatever the version, and read again as the same external ID (#1569).
func TestExport_AncestryObjectIDRoundTrip(t *testing.T) {
	ctx := context.Background()
	sample, err := os.ReadFile("../../testdata/gedcom-5.5/ancestry-media-sample.ged")
	if err != nil {
		t.Fatal(err)
	}
	// importMedia stores a file and returns the external IDs of its items by title.
	importMedia := func(t *testing.T, ged []byte) (*memory.ReadModelStore, map[string][]domain.ExternalIdentifier) {
		t.Helper()
		rs := memory.NewReadModelStore()
		if _, err := command.NewHandler(memory.NewEventStore(), rs).ImportGedcom(ctx, command.ImportGedcomInput{Filename: "a.ged", Reader: bytes.NewReader(ged)}); err != nil {
			t.Fatalf("import: %v", err)
		}
		items, err := rs.ListAllMedia(ctx, domain.MainBranchID)
		if err != nil {
			t.Fatalf("ListAllMedia: %v", err)
		}
		ids := map[string][]domain.ExternalIdentifier{}
		for _, m := range items {
			ids[m.Title] = m.ExternalIDs
		}
		return rs, ids
	}
	rs, first := importMedia(t, sample)
	if len(first) != 3 {
		t.Fatalf("imported %v, want 3 media records", first)
	}
	for _, version := range []gedcomgo.Version{gedcomgo.Version55, gedcomgo.Version551, gedcomgo.Version70} {
		t.Run(string(version), func(t *testing.T) {
			var buf bytes.Buffer
			if _, err := gedcom.NewExporter(rs).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
				t.Fatalf("export: %v", err)
			}
			for title, ids := range first {
				if len(ids) != 1 {
					t.Fatalf("%s: external IDs = %+v, want one", title, ids)
				}
				if n := strings.Count(buf.String(), "\n1 _OID "+ids[0].Value+"\n"); n != 1 {
					t.Errorf("%s: export has %d _OID %s lines, want 1:\n%s", title, n, ids[0].Value, buf.String())
				}
			}
			if _, again := importMedia(t, buf.Bytes()); !reflect.DeepEqual(again, first) {
				t.Errorf("external IDs after the round trip = %+v, want %+v", again, first)
			}
		})
	}
}

// Export keeps Ancestry's TYPE image, also on an item imported as a document
// before #1569, but not on a photo the user made a document.
func TestExport_ImageMediaType(t *testing.T) {
	oid := []domain.ExternalIdentifier{{Value: "a1", Type: domain.AncestryOIDType}}
	for _, tc := range []struct {
		name      string
		mediaType domain.MediaType
		ids       []domain.ExternalIdentifier
		want      bool
	}{
		{"photo", domain.MediaPhoto, oid, true},
		{"document from an import before #1569", domain.MediaDocument, nil, true},
		{"photo the user made a document", domain.MediaDocument, oid, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			rs := memory.NewReadModelStore()
			person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Ann", Surname: "Lee", Version: 1}
			if err := rs.SavePerson(ctx, domain.MainBranchID, person); err != nil {
				t.Fatal(err)
			}
			if err := rs.SaveMedia(ctx, domain.MainBranchID, &repository.MediaReadModel{
				ID: uuid.New(), EntityType: "person", EntityID: person.ID, Title: "Portrait", MediaType: tc.mediaType,
				GedcomXref: "@O1@", ExternalIDs: tc.ids, Files: []domain.MediaFile{{Format: "jpg", MediaType: "image"}}, Version: 1,
			}); err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if _, err := gedcom.NewExporter(rs).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: gedcomgo.Version551}); err != nil {
				t.Fatalf("export: %v", err)
			}
			if got := strings.Contains(buf.String(), " TYPE image\n"); got != tc.want {
				t.Errorf("export has TYPE image = %v, want %v:\n%s", got, tc.want, buf.String())
			}
		})
	}
}

// A declared size or dimension that is not a positive number is not kept, and
// neither is an empty _OID (#1569).
func TestImportMediaObject_UnusableDeclaredDetails(t *testing.T) {
	ged := `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @I1@ INDI
1 OBJE @M1@
0 @M1@ OBJE
1 FILE
2 FORM jpg
3 TYPE image
3 _SIZE 12 KB
3 _WDTH -5
3 _HGHT 99999999999
1 _OID
1 CHAN
2 DATE 1 JAN 2020
0 TRLR
`
	_, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(ged))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(media) != 1 || len(media[0].Files) != 1 {
		t.Fatalf("media = %+v, want one item with one file", media)
	}
	if f := media[0].Files[0]; f.DeclaredSize != 0 || f.DeclaredWidth != 0 || f.DeclaredHeight != 0 {
		t.Errorf("declared = %d bytes, %d x %d, want none", f.DeclaredSize, f.DeclaredWidth, f.DeclaredHeight)
	}
	if media[0].ExternalIDs != nil || media[0].Date != "" {
		t.Errorf("external IDs = %+v, date = %q, want none (the CHAN date is not the record's)", media[0].ExternalIDs, media[0].Date)
	}
}
