package gedcom_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository/memory"
)

// declaredSchemaGedcom is the fixture of #1852: a GEDCOM 7.0 file whose
// header declares the _APID its citation carries.
const declaredSchemaGedcom = "0 HEAD\n1 GEDC\n2 VERS 7.0\n1 SCHMA\n2 TAG _APID https://example.com/ext/_APID\n" +
	"0 @X_I100@ INDI\n1 NAME John /Example/\n" +
	"1 BIRT\n2 DATE 1900\n2 SOUR @X_S1@\n3 PAGE birth page\n3 _APID 1,1234::5678\n" +
	"0 @X_S1@ SOUR\n1 TITL An example source\n" +
	"0 TRLR\n"

// headerOf returns the HEAD record of a GEDCOM export, one line per entry.
func headerOf(out string) []string {
	for _, rec := range gedcomRecords(out) {
		if rec[0] == "0 HEAD" {
			return rec
		}
	}
	return nil
}

// A 7.0 export declares the _APID it writes in HEAD.SCHMA, straight after
// GEDC, with the URI the imported file gave it, and a second round trip
// keeps it (#1852).
func TestRoundTrip_SchemaKeepsImportedURI(t *testing.T) {
	_, first := importAndExport70(t, declaredSchemaGedcom)
	if !strings.Contains(first, "3 _APID 1,1234::5678\n") {
		t.Fatalf("export has no _APID:\n%s", first)
	}
	head := headerOf(first)
	want := []string{"0 HEAD", "1 GEDC", "2 VERS 7.0", "1 SCHMA", "2 TAG _APID https://example.com/ext/_APID"}
	if len(head) < len(want) || !slices.Equal(head[:len(want)], want) {
		t.Errorf("header = %q, want it to start %q", head, want)
	}
	if _, second := importAndExport70(t, first); !slices.Equal(headerOf(second), head) {
		t.Errorf("second export's header = %q, want %q", headerOf(second), head)
	}
}

// Every extension tag a 7.0 export writes has exactly one TAG line in
// HEAD.SCHMA, and no other tag has one (#1852): those kept as written, those
// the app writes from fields of its own (_APID, _RESN, _FREL, _MREL), and
// those of a file with no SCHMA, which get the documented default URI. An
// export with no extension tag has no SCHMA.
func TestExport70_DeclaresEveryExtensionTagOnce(t *testing.T) {
	fielded := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n" +
		"0 @I1@ INDI\n1 NAME Ann /Example/\n1 _UID 0123456789ABCDEF\n1 _FSFTID KWCJ-QN7\n" +
		"1 BIRT\n2 DATE 1900\n2 PLAC Boston\n2 SOUR @S1@\n3 _APID 1,7602::2771226\n3 _RESN PRIVACY\n" +
		"0 @S1@ SOUR\n1 TITL Register\n" +
		"0 TRLR\n"
	plain := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME Ann /Example/\n0 TRLR\n"
	for _, tc := range []struct {
		name, data string
		declared   map[string]string // the URI each tag must be declared with
	}{
		{"declared", declaredSchemaGedcom, map[string]string{"_APID": "https://example.com/ext/_APID"}},
		{"kept as written", unmodeledExtensionsGedcom, map[string]string{
			"_APID": "https://github.com/cacack/my-family/blob/main/docs/adr/013-gedcom-extension-structures.md#_APID",
		}},
		{"fielded", fielded, nil},
		{"none", plain, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, out := importAndExport70(t, tc.data)
			used := map[string]bool{}
			declared := map[string]int{}
			uris := map[string]string{}
			for _, rec := range gedcomRecords(out) {
				inSchema := false
				for _, line := range rec {
					fields := strings.Fields(line)
					if rec[0] == "0 HEAD" {
						if fields[0] == "1" {
							inSchema = fields[1] == "SCHMA"
						}
						if inSchema && fields[0] == "2" && fields[1] == "TAG" && len(fields) == 4 {
							declared[fields[2]]++
							uris[fields[2]] = fields[3]
						}
						continue
					}
					if len(fields) > 1 && strings.HasPrefix(fields[1], "@") {
						fields = fields[1:]
					}
					if len(fields) > 1 && strings.HasPrefix(fields[1], "_") {
						used[fields[1]] = true
					}
				}
			}
			for tag := range used {
				if declared[tag] != 1 {
					t.Errorf("%s is declared %d times, want once:\n%s", tag, declared[tag], out)
				}
			}
			for tag := range declared {
				if !used[tag] {
					t.Errorf("%s is declared but not written:\n%s", tag, out)
				}
			}
			for tag, uri := range tc.declared {
				if uris[tag] != uri {
					t.Errorf("%s is declared with %q, want %q", tag, uris[tag], uri)
				}
			}
			if len(used) == 0 && strings.Contains(out, "SCHMA") {
				t.Errorf("export with no extension tag has a SCHMA:\n%s", out)
			}
			if tc.name != "none" && len(used) == 0 {
				t.Errorf("fixture exported no extension tag:\n%s", out)
			}
		})
	}
}

// The SCHMA is the only line a 7.0 export's header gains: what it had
// without one, such as its PLAC FORM, is kept (#1852).
func TestExport70_SchemaKeepsHeaderLines(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n1 PLAC\n2 FORM City, Country\n" +
		"0 @I1@ INDI\n1 NAME Ann /Example/\n1 BIRT\n2 PLAC Boston, USA\n1 _WLNK A web link\n" +
		"0 TRLR\n"
	_, out := importAndExport70(t, data)
	head := headerOf(out)
	want := []string{
		"0 HEAD", "1 GEDC", "2 VERS 7.0", "1 SCHMA",
		"2 TAG _WLNK https://github.com/cacack/my-family/blob/main/docs/adr/013-gedcom-extension-structures.md#_WLNK",
		"1 SOUR MyFamily", "1 CHAR UTF-8", "1 PLAC", "2 FORM City, Country",
	}
	if !slices.Equal(head, want) {
		t.Errorf("header = %q, want %q", head, want)
	}
}

// A 5.5 or 5.5.1 export writes no SCHMA, though the imported file declared
// one and the export still writes its _APID (#1852).
func TestExport55_NoSchema(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	if _, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "t.ged", Reader: strings.NewReader(declaredSchemaGedcom),
	}); err != nil {
		t.Fatalf("import: %v", err)
	}
	for _, version := range []gedcomgo.Version{gedcomgo.Version55, gedcomgo.Version551} {
		buf := &bytes.Buffer{}
		if _, err := gedcom.NewExporter(readStore).ExportWithOptions(ctx, buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
			t.Fatalf("export %s: %v", version, err)
		}
		out := buf.String()
		if strings.Contains(out, "SCHMA") || !strings.Contains(out, "_APID") {
			t.Errorf("%s export has a SCHMA or no _APID:\n%s", version, out)
		}
	}
}
