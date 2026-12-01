package gedcom_test

import (
	"bytes"
	"context"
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

// importedXrefsGedcom is the fixture of #1849: people, a family and a source
// under xrefs that no positional numbering would produce.
const importedXrefsGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @X_I100@ INDI
1 NAME John /Example/
1 FAMS @X_F1@
0 @X_I101@ INDI
1 NAME Mary /Sample/
1 FAMS @X_F1@
0 @X_F1@ FAM
1 HUSB @X_I100@
1 WIFE @X_I101@
0 @X_S1@ SOUR
1 TITL An example source
0 TRLR
`

// recordXrefs returns the xref of every level-0 record of out by record type.
func recordXrefs(out string) map[string][]string {
	xrefs := map[string][]string{}
	for _, rec := range gedcomRecords(out) {
		if fields := strings.Fields(rec[0]); len(fields) >= 3 && strings.HasPrefix(fields[1], "@") {
			xrefs[fields[2]] = append(xrefs[fields[2]], fields[1])
		}
	}
	for _, list := range xrefs {
		slices.Sort(list)
	}
	return xrefs
}

// TestRoundTrip_PeopleAndFamiliesKeepImportedXrefs checks that every INDI and
// FAM of an imported file is exported under its own xref, as a SOUR already
// was (#1849).
func TestRoundTrip_PeopleAndFamiliesKeepImportedXrefs(t *testing.T) {
	_, out := importAndExport70(t, importedXrefsGedcom)
	got, want := recordXrefs(out), recordXrefs(importedXrefsGedcom)
	for _, typ := range []string{"INDI", "FAM", "SOUR"} {
		if !slices.Equal(got[typ], want[typ]) {
			t.Errorf("%s xrefs = %q, want %q:\n%s", typ, got[typ], want[typ], out)
		}
	}
}

// TestExport_SharedImportedXrefStaysDistinct imports two files that both use
// @X_I100@, for different people. The person whose ID sorts first keeps the
// xref, as a source does (#1177); the other is exported under the xref
// derived from its ID (#1849).
func TestExport_SharedImportedXrefStaysDistinct(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	h := command.NewHandler(memory.NewEventStore(), readStore)
	second := strings.ReplaceAll(strings.ReplaceAll(importedXrefsGedcom, "John /Example/", "Zed /Other/"), "Mary /Sample/", "Zoe /Other/")
	for _, data := range []string{importedXrefsGedcom, second} {
		if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(data)}); err != nil {
			t.Fatalf("import: %v", err)
		}
	}
	persons, err := repository.ListAll(ctx, 100, readStore.ListPersons)
	if err != nil {
		t.Fatal(err)
	}
	var holders []repository.PersonReadModel
	for _, p := range persons {
		if p.GedcomXref == "@X_I100@" {
			holders = append(holders, p)
		}
	}
	if len(holders) != 2 {
		t.Fatalf("%d people stored as @X_I100@, want 2", len(holders))
	}
	slices.SortFunc(holders, func(a, b repository.PersonReadModel) int { return strings.Compare(a.ID.String(), b.ID.String()) })
	keeper, other := holders[0], holders[1]

	buf := &bytes.Buffer{}
	if _, err := gedcom.NewExporter(readStore).ExportWithOptions(ctx, buf, gedcom.ExportOptions{TargetVersion: "7.0"}); err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	xrefOf := map[string]string{} // NAME -> xref of its INDI
	for _, rec := range gedcomRecords(out) {
		for _, line := range rec[1:] {
			if name, ok := strings.CutPrefix(line, "1 NAME "); ok && strings.HasSuffix(rec[0], " INDI") {
				xrefOf[name] = strings.Fields(rec[0])[1]
			}
		}
	}
	nameOf := func(p repository.PersonReadModel) string { return p.GivenName + " /" + p.Surname + "/" }
	if got := xrefOf[nameOf(keeper)]; got != "@X_I100@" {
		t.Errorf("%s (lower ID) exported as %s, want @X_I100@ kept:\n%s", nameOf(keeper), got, out)
	}
	if got, want := xrefOf[nameOf(other)], "@I"+derivedHex(other.ID)+"@"; got != want {
		t.Errorf("%s (higher ID) exported as %s, want %s:\n%s", nameOf(other), got, want, out)
	}
	all := recordXrefs(out)
	for typ, list := range all {
		if len(slices.Compact(slices.Clone(list))) != len(list) {
			t.Errorf("%s xrefs %q repeat:\n%s", typ, list, out)
		}
	}
	if len(all["INDI"]) != 4 || len(all["FAM"]) != 2 {
		t.Errorf("exported %d INDI and %d FAM, want 4 and 2:\n%s", len(all["INDI"]), len(all["FAM"]), out)
	}
}

// TestExport_DerivedXrefNeverTakesAStoredOne checks that a record made in the
// app is exported under the xref derived from its ID, unless another record
// was imported under that xref: then it falls back to a numbered xref (#1849).
func TestExport_DerivedXrefNeverTakesAStoredOne(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	made := uuid.MustParse("00000000-0000-0000-0000-0000000000b1")
	for _, p := range []*repository.PersonReadModel{
		{ID: uuid.New(), GivenName: "Imported", Surname: "Lee", GedcomXref: "@I0000000000B1@"},
		{ID: made, GivenName: "Made", Surname: "Lee"},
	} {
		if err := readStore.SavePerson(ctx, domain.MainBranchID, p); err != nil {
			t.Fatal(err)
		}
	}
	buf := &bytes.Buffer{}
	if _, err := gedcom.NewExporter(readStore).Export(ctx, buf); err != nil {
		t.Fatalf("export: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"0 @I0000000000B1@ INDI\n1 NAME Imported /Lee/", "0 @I1@ INDI\n1 NAME Made /Lee/"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
}

// derivedHex is the part of an xref the exporter derives from id: its last 12
// hex digits in upper case.
func derivedHex(id uuid.UUID) string {
	hex := strings.ToUpper(strings.ReplaceAll(id.String(), "-", ""))
	return hex[len(hex)-12:]
}

