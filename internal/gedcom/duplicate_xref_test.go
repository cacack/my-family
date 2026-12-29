package gedcom_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/gedcom"
)

// TestImportDuplicateXrefReportedOnce checks that a redefined xref, which the
// decoder and the validator both find, reaches the import result only once,
// while the validator's other findings still do.
func TestImportDuplicateXrefReportedOnce(t *testing.T) {
	const gedcomData = `0 HEAD
1 GEDC
2 VERS 5.5
1 CHAR UTF-8
0 @I1@ INDI
1 NAME John /Doe/
0 @I1@ INDI
1 NAME Johnny /Doe/
0 @I2@ INDI
1 NAME Kid /Doe/
0 @F1@ FAM
1 CHIL @I2@
0 TRLR
`
	result, _, _, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(gedcomData))
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}

	findings := slices.Concat(result.Warnings, result.Errors)
	if n := countContaining(findings, "DUPLICATE_XREF"); n != 1 {
		t.Errorf("DUPLICATE_XREF findings = %d, want 1; findings: %v", n, findings)
	}
	// The one-way CHIL link is a validator-only finding and must survive.
	if n := countContaining(result.Warnings, "@I2@ in family @F1@"); n != 1 {
		t.Errorf("one-way link warnings for @I2@ = %d, want 1; warnings: %v", n, result.Warnings)
	}
}

// TestImportMediaSharingXref checks the item two OBJE records with one xref
// give (#1902): it is private when either record is, and records with no xref
// are not taken for each other.
func TestImportMediaSharingXref(t *testing.T) {
	for _, tc := range []struct {
		name            string
		first, second   string // the records' lines after FILE
		wantRestriction string
	}{
		{name: "neither private"},
		{name: "first private", first: "1 RESN CONFIDENTIAL\n", wantRestriction: "CONFIDENTIAL"},
		{name: "second private", second: "1 RESN CONFIDENTIAL\n", wantRestriction: "confidential"},
		{name: "second private by extension", second: "1 _RESN confidential\n", wantRestriction: "confidential"},
		{name: "second only locked", second: "1 RESN LOCKED\n"},
		{name: "both private", first: "1 RESN LOCKED, CONFIDENTIAL\n", second: "1 RESN CONFIDENTIAL\n", wantRestriction: "LOCKED, CONFIDENTIAL"},
		{name: "first locked, second private", first: "1 RESN LOCKED\n", second: "1 RESN CONFIDENTIAL\n", wantRestriction: "LOCKED, CONFIDENTIAL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
				"0 @M1@ OBJE\n1 FILE a.jpg\n2 FORM image/jpeg\n" + tc.first +
				"0 @M1@ OBJE\n1 FILE b.jpg\n2 FORM image/jpeg\n" + tc.second +
				"0 OBJE\n1 FILE c.jpg\n2 FORM image/jpeg\n" +
				"0 OBJE\n1 FILE d.jpg\n2 FORM image/jpeg\n" +
				"0 @I1@ INDI\n1 NAME A /B/\n1 OBJE @M1@\n" +
				"0 @F1@ FAM\n1 HUSB @I1@\n1 OBJE @M1@\n0 TRLR\n"
			result, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(input))
			if err != nil {
				t.Fatalf("Import failed: %v", err)
			}
			var files []string
			for _, m := range media {
				files = append(files, m.FileRef)
			}
			if want := []string{"a.jpg", "c.jpg", "d.jpg"}; !slices.Equal(files, want) {
				t.Fatalf("files = %v, want %v", files, want)
			}
			if media[0].Restriction != tc.wantRestriction {
				t.Errorf("restriction = %q, want %q", media[0].Restriction, tc.wantRestriction)
			}
			if len(media[0].Owners) != 2 {
				t.Errorf("owners = %+v, want the person and the family", media[0].Owners)
			}
			if result.MediaXrefToID["@M1@"] != media[0].ID {
				t.Errorf("MediaXrefToID[@M1@] = %s, want the item's %s", result.MediaXrefToID["@M1@"], media[0].ID)
			}
			if n := countContaining(result.Warnings, "media records share the xref"); n != 1 {
				t.Errorf("shared xref warnings = %d, want 1; warnings: %q", n, result.Warnings)
			}
		})
	}
}

// TestImportMediaSharingXrefFiles checks which of several OBJE records with one
// xref is imported, and that the warning names the files of the others (#1902).
func TestImportMediaSharingXrefFiles(t *testing.T) {
	const noFile = "1 NOTE no file\n1 RESN CONFIDENTIAL\n"
	file := func(paths ...string) string {
		var b strings.Builder
		for _, p := range paths {
			b.WriteString("1 FILE " + p + "\n2 FORM image/jpeg\n")
		}
		return b.String()
	}
	for _, tc := range []struct {
		name            string
		records         []string // each record's lines
		wantFile        string
		wantRestriction string
		wantWarning     string
	}{
		{
			name:            "first has no file",
			records:         []string{noFile, file("b.jpg"), file("c.jpg")},
			wantFile:        "b.jpg",
			wantRestriction: "confidential",
			wantWarning:     `3 media records share the xref @M1@; only the first with a file is used, with the links to all of them; not imported: "c.jpg"`,
		},
		{
			name:            "none has a file",
			records:         []string{noFile, "1 NOTE nor here\n"},
			wantRestriction: "CONFIDENTIAL",
			wantWarning:     "2 media records share the xref @M1@; only the first is used, with the links to all of them",
		},
		{
			name:        "same file",
			records:     []string{file("a.jpg"), file("a.jpg")},
			wantFile:    "a.jpg",
			wantWarning: "2 media records share the xref @M1@; only the first is used, with the links to all of them",
		},
		{
			name:        "many files",
			records:     []string{file("a.jpg"), file("1.jpg", "2.jpg", "3.jpg", "4.jpg"), file("5.jpg", "6.jpg", "7.jpg")},
			wantFile:    "a.jpg",
			wantWarning: `3 media records share the xref @M1@; only the first is used, with the links to all of them; not imported: "1.jpg", "2.jpg", "3.jpg", "4.jpg", "5.jpg" and 2 more`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := "0 HEAD\n1 GEDC\n2 VERS 7.0\n"
			for _, r := range tc.records {
				input += "0 @M1@ OBJE\n" + r
			}
			input += "0 @I1@ INDI\n1 NAME A /B/\n1 OBJE @M1@\n0 TRLR\n"
			result, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(input))
			if err != nil {
				t.Fatalf("Import failed: %v", err)
			}
			if len(media) != 1 || len(media[0].Owners) != 1 {
				t.Fatalf("media = %+v, want one item with one owner", media)
			}
			if media[0].FileRef != tc.wantFile {
				t.Errorf("file = %q, want %q", media[0].FileRef, tc.wantFile)
			}
			if media[0].Restriction != tc.wantRestriction {
				t.Errorf("restriction = %q, want %q", media[0].Restriction, tc.wantRestriction)
			}
			if !slices.Contains(result.Warnings, tc.wantWarning) {
				t.Errorf("warnings = %q, want %q", result.Warnings, tc.wantWarning)
			}
		})
	}
}

// TestImportMediaLinksOfPersonsSharingXref checks that two person records with
// one xref, which share an owner, give a photo both link one owner, not two
// (#1902).
func TestImportMediaLinksOfPersonsSharingXref(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 7.0
0 @M1@ OBJE
1 FILE a.jpg
2 FORM image/jpeg
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M1@
0 @I1@ INDI
1 NAME Johnny /Doe/
1 OBJE @M1@
0 TRLR
`
	result, _, _, _, _, _, _, _, _, _, _, _, media, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(input))
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if len(media) != 1 || len(media[0].Owners) != 1 {
		t.Fatalf("media = %+v, want one item with one owner", media)
	}
	if owner := media[0].Owners[0]; owner.EntityID != result.PersonXrefToID["@I1@"] || len(owner.MorePositions) != 0 {
		t.Errorf("owner = %+v, want @I1@ with one place", owner)
	}
}
