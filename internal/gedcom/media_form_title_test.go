package gedcom_test

import (
	"context"
	"maps"
	"mime"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/gedcom"
)

// emptyFormMediaGedcom has a media record whose FILE and FORM have no value,
// as Ancestry writes for a text-only story (#1974).
const emptyFormMediaGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 OBJE @O1@
0 @O1@ OBJE
1 FILE
2 FORM
2 TITL Story
0 TRLR
`

// untitledMediaGedcom has two media records with no TITL (#1975).
const untitledMediaGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 OBJE @O1@
1 OBJE @O2@
0 @O1@ OBJE
1 FILE photos/one.jpg
2 FORM image/jpeg
0 @O2@ OBJE
1 FILE photos/two.jpg
2 FORM image/jpeg
0 TRLR
`

// mediaTagPathCounts counts data's lines by tag path (as not_kept does),
// keeping only the paths of OBJE records and the links to them.
func mediaTagPathCounts(t *testing.T, data string) map[string]int {
	t.Helper()
	result, _, _, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(data))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	counts := map[string]int{}
	for path, n := range result.TagPathCounts {
		if strings.HasPrefix(path, "OBJE") || strings.Contains(path, ".OBJE") {
			counts[path] = n
		}
	}
	return counts
}

// An empty FORM imports with a warning naming the FORM export writes, and the
// 7.0 export writes that FORM under the FILE, so it validates and not_kept
// no longer lists OBJE.FILE.FORM (#1974).
func TestRoundTrip_MediaEmptyForm(t *testing.T) {
	result, out := importAndExport70(t, emptyFormMediaGedcom)

	want := `Media @O1@ FILE "" has an empty FORM; it will be exported as FORM application/octet-stream`
	if !slices.Contains(result.Warnings, want) {
		t.Errorf("warnings %q lack %q", result.Warnings, want)
	}
	for _, nk := range result.NotKept {
		if nk.Path == "OBJE.FILE.FORM" {
			t.Errorf("not_kept lists %+v", nk)
		}
	}
	if !strings.Contains(out, "1 FILE\n2 FORM application/octet-stream\n2 TITL Story\n") {
		t.Errorf("export lacks the FILE with its FORM:\n%s", out)
	}
	validate70(t, out)
}

// mediaForm's fallback is the media type of the path's extension without its
// parameters, also under TRAN, else application/octet-stream (#1974), as for
// an extension the app does not know that the host maps to a type that is not
// an image's (#2317).
func TestExport_MediaEmptyFormFallback(t *testing.T) {
	for ext, typ := range map[string]string{".unknowntext": "text/troff", ".unknownimage": "image/x-unknown"} {
		if err := mime.AddExtensionType(ext, typ); err != nil {
			t.Fatal(err)
		}
	}
	const input = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 OBJE @O1@
0 @O1@ OBJE
1 FILE photos/one.JPG
2 FORM
2 TRAN notes/one.txt
3 FORM
1 FILE scans/two.tif2
2 FORM
1 FILE scans/three.pdf
2 FORM
1 FILE photos/four.unknowntext
2 FORM
1 FILE photos/five.unknownimage
2 FORM
0 TRLR
`
	result, out := importAndExport70(t, input)
	for _, want := range []string{
		"1 FILE photos/one.JPG\n2 FORM image/jpeg\n",
		"2 TRAN notes/one.txt\n3 FORM text/plain\n",
		"1 FILE scans/two.tif2\n2 FORM application/octet-stream\n",
		"1 FILE scans/three.pdf\n2 FORM application/pdf\n",
		"1 FILE photos/four.unknowntext\n2 FORM application/octet-stream\n",
		"1 FILE photos/five.unknownimage\n2 FORM image/x-unknown\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks\n%s\nin\n%s", want, out)
		}
	}
	if n := len(result.Warnings); n != 6 {
		t.Errorf("warnings %q, want one per empty FORM", result.Warnings)
	}
	validate70(t, out)
}

// Media records with no TITL are exported with none, not their import xref,
// so the media tag paths count the same after a round trip (#1975).
func TestRoundTrip_UntitledMedia(t *testing.T) {
	result, out := importAndExport70(t, untitledMediaGedcom)
	if len(result.Warnings) != 0 || len(result.NotKept) != 0 {
		t.Errorf("warnings %q, not_kept %+v; want none", result.Warnings, result.NotKept)
	}
	if strings.Contains(out, "TITL") {
		t.Errorf("export writes a TITL:\n%s", out)
	}
	if got, want := mediaTagPathCounts(t, out), mediaTagPathCounts(t, untitledMediaGedcom); !maps.Equal(got, want) {
		t.Errorf("media tag path counts = %v, want %v", got, want)
	}
	validate70(t, out)
}

// An inline media link with no TITL is exported with none, not its file path
// (#1975).
func TestRoundTrip_UntitledInlineMedia(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 OBJE
2 FILE photos/one.jpg
3 FORM image/jpeg
0 TRLR
`
	result, out := importAndExport70(t, input)
	if len(result.Warnings) != 0 {
		t.Errorf("warnings %q, want none", result.Warnings)
	}
	if strings.Contains(out, "TITL") {
		t.Errorf("export writes a TITL:\n%s", out)
	}
	validate70(t, out)
}

// A record that names several files is exported with every FILE, in the order it
// gave them, each with its own title and form (#2250).
func TestRoundTrip_MediaKeepsEveryFileInOrder(t *testing.T) {
	const input = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 OBJE @O1@
0 @O1@ OBJE
1 FILE letter/z-first.jpg
2 FORM image/jpeg
2 TITL Letter
1 FILE letter/a-second.jpg
2 FORM image/jpeg
1 FILE letter/m-third.pdf
2 FORM application/pdf
2 TITL Envelope
1 FILE letter/a-second.jpg
2 FORM image/jpeg
0 TRLR
`
	const files = `1 FILE letter/z-first.jpg
2 FORM image/jpeg
2 TITL Letter
1 FILE letter/a-second.jpg
2 FORM image/jpeg
1 FILE letter/m-third.pdf
2 FORM application/pdf
2 TITL Envelope
1 FILE letter/a-second.jpg
2 FORM image/jpeg
`
	for _, version := range []gedcomgo.Version{gedcomgo.Version551, gedcomgo.Version70} {
		t.Run(string(version), func(t *testing.T) {
			data := input
			for range 2 { // the export's own export too
				_, data = importAndExportVersion(t, data, version)
				if strings.Count(data, "\n1 FILE ") != 4 || !strings.Contains(data, files) {
					t.Fatalf("export lacks the record's files as imported:\n%s\nin\n%s", files, data)
				}
			}
		})
	}
}
