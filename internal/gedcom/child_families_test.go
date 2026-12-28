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
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// childFamiliesGedcom has a child of three families: a birth family, an
// adoptive one and a foster one that holds only the child (#1848).
const childFamiliesGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @X_I1@ INDI
1 NAME Child /Example/
1 SEX M
1 FAMC @X_F1@
1 FAMC @X_F2@
2 PEDI ADOPTED
1 FAMC @X_F3@
2 PEDI FOSTER
0 @X_I2@ INDI
1 NAME Birth /Father/
1 SEX M
1 FAMS @X_F1@
0 @X_I3@ INDI
1 NAME Adoptive /Mother/
1 SEX F
1 FAMS @X_F2@
0 @X_F1@ FAM
1 HUSB @X_I2@
1 CHIL @X_I1@
0 @X_F2@ FAM
1 WIFE @X_I3@
1 CHIL @X_I1@
0 @X_F3@ FAM
1 CHIL @X_I1@
0 TRLR
`

// importAndExport70 imports data through the command handler into an
// in-memory store and returns the import result and the GEDCOM 7.0 export.
func importAndExport70(t *testing.T, data string) (*command.ImportGedcomResult, string) {
	t.Helper()
	return importAndExportVersion(t, data, gedcomgo.Version70)
}

// importAndExportVersion is importAndExport70 with the export's GEDCOM
// version given.
func importAndExportVersion(t *testing.T, data string, version gedcomgo.Version) (*command.ImportGedcomResult, string) {
	t.Helper()
	result, exported, _ := importAndExportStore(t, data, version)
	return result, exported
}

// importAndExportStore is importAndExportVersion, returning also the read model
// the import filled.
func importAndExportStore(t *testing.T, data string, version gedcomgo.Version) (*command.ImportGedcomResult, string, repository.ReadModelStore) {
	t.Helper()
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	result, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "t.ged", Reader: strings.NewReader(data),
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	buf := &bytes.Buffer{}
	if _, err := gedcom.NewExporter(readStore).ExportWithOptions(ctx, buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
		t.Fatalf("export: %v", err)
	}
	return result, buf.String(), readStore
}

// gedcomRecords returns each level-0 record of out as its lines.
func gedcomRecords(out string) [][]string {
	var records [][]string
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "0 ") {
			records = append(records, nil)
		}
		if len(records) > 0 && line != "" {
			records[len(records)-1] = append(records[len(records)-1], line)
		}
	}
	return records
}

// TestRoundTrip_ChildOfSeveralFamilies checks that a child of three families
// keeps every FAMC with its PEDI, that each family lists the child, and that
// a family holding only the child is exported, through two round trips with
// no warning (#1848).
func TestRoundTrip_ChildOfSeveralFamilies(t *testing.T) {
	data := childFamiliesGedcom
	for _, stage := range []string{"first export", "second export"} {
		result, out := importAndExport70(t, data)
		if result.FamiliesImported != 3 || result.PersonsImported != 3 {
			t.Errorf("%s: imported %d families and %d persons, want 3 and 3", stage, result.FamiliesImported, result.PersonsImported)
		}
		if len(result.Warnings) != 0 || len(result.Errors) != 0 {
			t.Errorf("%s: import warnings %q, errors %q; want none", stage, result.Warnings, result.Errors)
		}

		var childXref string
		var famc []string // each FAMC xref, with " PEDI <value>" when one follows
		fams := map[string][]string{}
		for _, rec := range gedcomRecords(out) {
			fields := strings.Fields(rec[0])
			if len(fields) < 3 {
				continue
			}
			switch fields[2] {
			case "INDI":
				if !strings.Contains(strings.Join(rec, "\n"), "1 NAME Child /Example/") {
					continue
				}
				childXref = fields[1]
				for _, line := range rec {
					if xref, ok := strings.CutPrefix(line, "1 FAMC "); ok {
						famc = append(famc, xref)
					} else if pedi, ok := strings.CutPrefix(line, "2 PEDI "); ok && len(famc) > 0 {
						famc[len(famc)-1] += " PEDI " + pedi
					}
				}
			case "FAM":
				fams[fields[1]] = nil
				for _, line := range rec {
					if xref, ok := strings.CutPrefix(line, "1 CHIL "); ok {
						fams[fields[1]] = append(fams[fields[1]], xref)
					}
				}
			}
		}

		if len(fams) != 3 {
			t.Errorf("%s: %d FAM records, want 3:\n%s", stage, len(fams), out)
		}
		if len(famc) != 3 {
			t.Fatalf("%s: child FAMC links = %q, want 3:\n%s", stage, famc, out)
		}
		var pedigrees []string
		for _, link := range famc {
			xref, pedi, _ := strings.Cut(link, " PEDI ")
			if children, ok := fams[xref]; !ok || len(children) != 1 || children[0] != childXref {
				t.Errorf("%s: family %s children = %q, want [%s]", stage, xref, children, childXref)
			}
			if pedi != "" {
				pedigrees = append(pedigrees, pedi)
			}
		}
		slices.Sort(pedigrees)
		if strings.Join(pedigrees, ",") != "ADOPTED,FOSTER" {
			t.Errorf("%s: child PEDI values = %q, want ADOPTED and FOSTER", stage, pedigrees)
		}
		data = out
	}
}
