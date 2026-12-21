package gedcom_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// Known-awkward input from real family files, each with a stated outcome
// (#1646). The fixtures are in testdata/gedcom-edge-cases.

// readEdgeCase returns the bytes of an edge-case fixture.
func readEdgeCase(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "gedcom-edge-cases", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// importEdgeCase imports an edge-case fixture into an in-memory tree and
// returns its read model and the persons stored, by given name.
func importEdgeCase(t *testing.T, name string) (*memory.ReadModelStore, map[string]repository.PersonReadModel) {
	t.Helper()
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	if _, err := command.NewHandler(memory.NewEventStore(), readStore).ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: name, Reader: bytes.NewReader(readEdgeCase(t, name)),
	}); err != nil {
		t.Fatalf("import %s: %v", name, err)
	}
	persons, err := repository.ListAll(ctx, 100, readStore.ListPersons)
	if err != nil {
		t.Fatal(err)
	}
	byName := make(map[string]repository.PersonReadModel, len(persons))
	for _, p := range persons {
		byName[p.GivenName] = p
	}
	return readStore, byName
}

// A man married twice, the first marriage ended by divorce: both families
// keep their partners, and the first keeps its divorce.
func TestImportEdgeCase_DivorceAndRemarriage(t *testing.T) {
	ctx := context.Background()
	readStore, persons := importEdgeCase(t, "remarriage.ged")
	john, mary, sarah := persons["John"].ID, persons["Mary"].ID, persons["Sarah"].ID

	families, err := readStore.GetFamiliesForPerson(ctx, domain.MainBranchID, john)
	if err != nil {
		t.Fatal(err)
	}
	if len(families) != 2 {
		t.Fatalf("John's families = %d, want 2", len(families))
	}
	byDate := make(map[string]repository.FamilyReadModel, 2)
	for _, f := range families {
		byDate[f.MarriageDateRaw] = f
	}
	for _, want := range []struct {
		marriage string
		partner  uuid.UUID
		divorce  string // the divorce date, "" for none
	}{
		{"4 JUN 1900", mary, "12 MAR 1910"},
		{"20 SEP 1912", sarah, ""},
	} {
		f, ok := byDate[want.marriage]
		if !ok {
			t.Errorf("no family married %s; families: %+v", want.marriage, families)
			continue
		}
		if f.Partner1ID == nil || *f.Partner1ID != john || f.Partner2ID == nil || *f.Partner2ID != want.partner {
			t.Errorf("family married %s: partners = %v, %v, want %s, %s", want.marriage, f.Partner1ID, f.Partner2ID, john, want.partner)
		}
		events, err := readStore.ListEventsForFamily(ctx, domain.MainBranchID, f.ID)
		if err != nil {
			t.Fatal(err)
		}
		var divorces []repository.EventReadModel
		for _, e := range events {
			if e.FactType == domain.FactFamilyDivorce {
				divorces = append(divorces, e)
			}
		}
		switch {
		case want.divorce == "" && len(divorces) != 0:
			t.Errorf("family married %s: divorces = %+v, want none", want.marriage, divorces)
		case want.divorce != "" && (len(divorces) != 1 || divorces[0].DateRaw != want.divorce || divorces[0].Place != "Reno, Washoe, Nevada, USA"):
			t.Errorf("family married %s: divorces = %+v, want one on %s at Reno", want.marriage, divorces, want.divorce)
		}
	}
}

// No SEX line, SEX U and SEX X are all stored as unknown gender, and the
// exporter writes no SEX line for unknown gender. Keeping SEX X apart from
// SEX U is out of scope (#1646).
func TestImportEdgeCase_UnknownSex(t *testing.T) {
	readStore, persons := importEdgeCase(t, "unknown-sex.ged")
	for _, name := range []string{"Avery", "Blake", "Casey"} {
		p, ok := persons[name]
		if !ok {
			t.Fatalf("%s not imported; persons: %v", name, persons)
		}
		if p.Gender != domain.GenderUnknown {
			t.Errorf("%s: gender = %q, want %q", name, p.Gender, domain.GenderUnknown)
		}
	}

	var buf bytes.Buffer
	if _, err := gedcom.NewExporter(readStore).Export(context.Background(), &buf); err != nil {
		t.Fatalf("export: %v", err)
	}
	individuals := 0
	for _, record := range gedcomRecords(buf.String()) {
		if !strings.HasSuffix(record[0], " INDI") {
			continue
		}
		individuals++
		for _, line := range record {
			if strings.HasPrefix(line, "1 SEX") {
				t.Errorf("record %q has %q, want no SEX line; export:\n%s", record[0], line, buf.String())
			}
		}
	}
	if individuals != 3 {
		t.Errorf("exported %d individuals, want 3; export:\n%s", individuals, buf.String())
	}
}

// The same name, "José Müller", in four encodings is stored identically:
// precomposed (NFC), though ANSEL spells é and ü as a combining mark and a
// letter.
func TestImportEdgeCase_EncodingsStoreTheSameName(t *testing.T) {
	const wantGiven, wantSurname = "José", "Müller"
	for _, file := range []string{
		"encoding-utf8-bom.ged",
		"encoding-utf16le.ged",
		"encoding-ansel.ged",
		"encoding-windows1252.ged",
	} {
		t.Run(file, func(t *testing.T) {
			_, persons := importEdgeCase(t, file)
			if len(persons) != 1 {
				t.Fatalf("persons = %v, want one", persons)
			}
			for _, p := range persons {
				if p.GivenName != wantGiven || p.Surname != wantSurname || p.FullName != wantGiven+" "+wantSurname {
					t.Errorf("stored name = %+q / %+q / %+q, want %+q / %+q / %+q",
						p.GivenName, p.Surname, p.FullName, wantGiven, wantSurname, wantGiven+" "+wantSurname)
				}
			}
		})
	}
}

// A file cut off in the middle of a record imports what was read and returns
// an import error that names the truncation.
func TestImportEdgeCase_TruncatedFile(t *testing.T) {
	result, persons, _, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), bytes.NewReader(readEdgeCase(t, "truncated.ged")))
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if n := countContaining(result.Errors, "may be truncated"); n != 1 {
		t.Errorf("truncation errors = %d, want 1; errors: %v", n, result.Errors)
	}
	if len(persons) == 0 || persons[0].GivenName != "John" || persons[0].BirthDate != "1 JAN 1900" {
		t.Errorf("persons = %+v, want John born 1 JAN 1900 first", persons)
	}
}

// Pointers to records not in the file are each warned of by xref, and no
// family member, citation or association returned refers to a record the
// result does not hold.
func TestImportEdgeCase_DanglingPointers(t *testing.T) {
	result, persons, families, sources, citations, _, _, _, _, _, associations, _, _, err := gedcom.NewImporter().Import(context.Background(), bytes.NewReader(readEdgeCase(t, "dangling-pointers.ged")))
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	for _, xref := range []string{"@F9@", "@I7@", "@I8@", "@I9@", "@S9@"} {
		if countContaining(result.Warnings, xref) == 0 {
			t.Errorf("no warning names %s; warnings: %v", xref, result.Warnings)
		}
	}

	personIDs := make(map[uuid.UUID]bool, len(persons))
	for _, p := range persons {
		personIDs[p.ID] = true
	}
	sourceXrefs := make(map[string]bool, len(sources))
	for _, s := range sources {
		sourceXrefs[s.GedcomXref] = true
	}
	if len(families) != 1 {
		t.Fatalf("families = %d, want 1", len(families))
	}
	fam := families[0]
	members := append([]uuid.UUID{}, fam.ChildIDs...)
	for _, partner := range []*uuid.UUID{fam.Partner1ID, fam.Partner2ID} {
		if partner != nil {
			members = append(members, *partner)
		}
	}
	if len(members) != 2 {
		t.Errorf("family members = %v, want John and Kid", members)
	}
	for _, id := range members {
		if !personIDs[id] {
			t.Errorf("family member %s is not an imported person", id)
		}
	}
	if len(citations) != 1 {
		t.Errorf("citations = %+v, want only the one of @S1@", citations)
	}
	for _, c := range citations {
		if !sourceXrefs[c.SourceXref] {
			t.Errorf("citation of %s, a source not imported", c.SourceXref)
		}
	}
	for _, a := range associations {
		if !personIDs[a.AssociateID] {
			t.Errorf("association with %s (%s), a person not imported", a.AssociateXref, a.AssociateID)
		}
	}
	if len(associations) != 0 {
		t.Errorf("associations = %+v, want none", associations)
	}
}
