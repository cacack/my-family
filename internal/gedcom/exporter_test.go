package gedcom_test

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"

	gcgedcom "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

func setupExportTestData(t *testing.T, readStore *memory.ReadModelStore) (uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()

	// Create persons
	john := uuid.New()
	jane := uuid.New()
	junior := uuid.New()

	persons := []repository.PersonReadModel{
		{
			ID:           john,
			GivenName:    "John",
			Surname:      "Doe",
			FullName:     "John Doe",
			Gender:       domain.GenderMale,
			BirthDateRaw: "15 JAN 1850",
			BirthPlace:   "Springfield, IL",
			DeathDateRaw: "20 MAR 1920",
			DeathPlace:   "Chicago, IL",
		},
		{
			ID:           jane,
			GivenName:    "Jane",
			Surname:      "Smith",
			FullName:     "Jane Smith",
			Gender:       domain.GenderFemale,
			BirthDateRaw: "ABT 1855",
			BirthPlace:   "Boston, MA",
		},
		{
			ID:           junior,
			GivenName:    "Junior",
			Surname:      "Doe",
			FullName:     "Junior Doe",
			Gender:       domain.GenderMale,
			BirthDateRaw: "1880",
		},
	}

	for _, p := range persons {
		pm := p
		if err := readStore.SavePerson(ctx, domain.MainBranchID, &pm); err != nil {
			t.Fatal(err)
		}
	}

	// Create family
	familyID := uuid.New()
	family := &repository.FamilyReadModel{
		ID:                familyID,
		Partner1ID:        &john,
		Partner1GivenName: "John",
		Partner1Surname:   "Doe",
		Partner2ID:        &jane,
		Partner2GivenName: "Jane",
		Partner2Surname:   "Smith",
		RelationshipType:  domain.RelationMarriage,
		MarriageDateRaw:   "10 JUN 1875",
		MarriagePlace:     "Springfield, IL",
	}
	if err := readStore.SaveFamily(ctx, domain.MainBranchID, family); err != nil {
		t.Fatal(err)
	}

	// Link child
	child := &repository.FamilyChildReadModel{
		FamilyID:         familyID,
		PersonID:         junior,
		PersonGivenName:  "Junior",
		PersonSurname:    "Doe",
		RelationshipType: domain.ChildBiological,
	}
	if err := readStore.SaveFamilyChild(ctx, domain.MainBranchID, child); err != nil {
		t.Fatal(err)
	}

	return john, jane, junior
}

func TestExport(t *testing.T) {
	readStore := memory.NewReadModelStore()
	setupExportTestData(t, readStore)

	exporter := gedcom.NewExporter(readStore)
	ctx := context.Background()

	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	// Verify counts
	if result.PersonsExported != 3 {
		t.Errorf("PersonsExported = %d, want 3", result.PersonsExported)
	}
	if result.FamiliesExported != 1 {
		t.Errorf("FamiliesExported = %d, want 1", result.FamiliesExported)
	}
	if result.BytesWritten == 0 {
		t.Error("BytesWritten should not be 0")
	}

	// Verify GEDCOM structure
	output := buf.String()

	// Check header
	if !strings.HasPrefix(output, "0 HEAD\n") {
		t.Error("Output should start with GEDCOM header")
	}
	if !strings.Contains(output, "1 GEDC\n") {
		t.Error("Output should contain GEDC tag")
	}
	if !strings.Contains(output, "2 VERS 5.5\n") {
		t.Error("Output should contain GEDCOM version 5.5")
	}
	if !strings.Contains(output, "1 CHAR UTF-8\n") {
		t.Error("Output should contain UTF-8 character set")
	}

	// Check trailer
	if !strings.HasSuffix(output, "0 TRLR\n") {
		t.Error("Output should end with TRLR")
	}

	// Check individuals
	if !strings.Contains(output, "INDI\n") {
		t.Error("Output should contain INDI records")
	}
	if !strings.Contains(output, "1 NAME John /Doe/\n") {
		t.Error("Output should contain John Doe name")
	}
	if !strings.Contains(output, "1 SEX M\n") {
		t.Error("Output should contain male sex")
	}
	if !strings.Contains(output, "1 SEX F\n") {
		t.Error("Output should contain female sex")
	}

	// Check birth event
	if !strings.Contains(output, "1 BIRT\n") {
		t.Error("Output should contain BIRT event")
	}
	if !strings.Contains(output, "2 DATE 15 JAN 1850\n") {
		t.Error("Output should contain birth date")
	}
	if !strings.Contains(output, "2 PLAC Springfield, IL\n") {
		t.Error("Output should contain birth place")
	}

	// Check death event
	if !strings.Contains(output, "1 DEAT\n") {
		t.Error("Output should contain DEAT event")
	}

	// Check families
	if !strings.Contains(output, "FAM\n") {
		t.Error("Output should contain FAM records")
	}
	if !strings.Contains(output, "1 HUSB @I") {
		t.Error("Output should contain HUSB reference")
	}
	if !strings.Contains(output, "1 WIFE @I") {
		t.Error("Output should contain WIFE reference")
	}
	if !strings.Contains(output, "1 CHIL @I") {
		t.Error("Output should contain CHIL reference")
	}

	// Check marriage event
	if !strings.Contains(output, "1 MARR\n") {
		t.Error("Output should contain MARR event")
	}
	if !strings.Contains(output, "2 DATE 10 JUN 1875\n") {
		t.Error("Output should contain marriage date")
	}
}

func TestExport_EmptyDatabase(t *testing.T) {
	readStore := memory.NewReadModelStore()
	exporter := gedcom.NewExporter(readStore)
	ctx := context.Background()

	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	if result.PersonsExported != 0 {
		t.Errorf("PersonsExported = %d, want 0", result.PersonsExported)
	}
	if result.FamiliesExported != 0 {
		t.Errorf("FamiliesExported = %d, want 0", result.FamiliesExported)
	}

	output := buf.String()

	// Should still have valid header and trailer
	if !strings.HasPrefix(output, "0 HEAD\n") {
		t.Error("Empty export should still have header")
	}
	if !strings.HasSuffix(output, "0 TRLR\n") {
		t.Error("Empty export should still have trailer")
	}
}

func TestExport_ApproximateDates(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	person := &repository.PersonReadModel{
		ID:           uuid.New(),
		GivenName:    "Test",
		Surname:      "Person",
		FullName:     "Test Person",
		BirthDateRaw: "ABT 1850",
	}
	readStore.SavePerson(ctx, domain.MainBranchID, person)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()
	if !strings.Contains(output, "2 DATE ABT 1850\n") {
		t.Error("Output should preserve approximate dates")
	}
}

func TestExport_DateRanges(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	person := &repository.PersonReadModel{
		ID:           uuid.New(),
		GivenName:    "Test",
		Surname:      "Person",
		FullName:     "Test Person",
		BirthDateRaw: "BET 1850 AND 1860",
	}
	readStore.SavePerson(ctx, domain.MainBranchID, person)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()
	if !strings.Contains(output, "2 DATE BET 1850 AND 1860\n") {
		t.Error("Output should preserve date ranges")
	}
}

func TestExport_Notes(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	person := &repository.PersonReadModel{
		ID:        uuid.New(),
		GivenName: "Test",
		Surname:   "Person",
		FullName:  "Test Person",
		Notes:     "First line of notes.\nSecond line of notes.",
	}
	readStore.SavePerson(ctx, domain.MainBranchID, person)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()
	if !strings.Contains(output, "1 NOTE First line of notes.\n") {
		t.Error("Output should contain NOTE tag")
	}
	if !strings.Contains(output, "2 CONT Second line of notes.\n") {
		t.Error("Output should contain CONT continuation")
	}
}

func TestExport_MultiLineNoteRoundTrip(t *testing.T) {
	// A multi-line person note survives export -> re-import (#1202).
	readStore := memory.NewReadModelStore()
	ctx := context.Background()
	const notes = "Line one\n\nLine two"
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        uuid.New(),
		GivenName: "Test",
		Surname:   "Person",
		FullName:  "Test Person",
		Notes:     notes,
	})

	buf := &bytes.Buffer{}
	if _, err := gedcom.NewExporter(readStore).Export(ctx, buf); err != nil {
		t.Fatal(err)
	}
	_, persons, _, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(ctx, buf)
	if err != nil {
		t.Fatalf("re-import failed: %v", err)
	}
	if len(persons) != 1 {
		t.Fatalf("len(persons) = %d, want 1", len(persons))
	}
	if persons[0].Notes != notes {
		t.Errorf("re-imported Notes = %q, want %q", persons[0].Notes, notes)
	}
}

func TestExport_SingleParentFamily(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	mother := uuid.New()
	child := uuid.New()

	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        mother,
		GivenName: "Jane",
		Surname:   "Doe",
		FullName:  "Jane Doe",
		Gender:    domain.GenderFemale,
	})
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        child,
		GivenName: "Child",
		Surname:   "Doe",
		FullName:  "Child Doe",
	})

	familyID := uuid.New()
	readStore.SaveFamily(ctx, domain.MainBranchID, &repository.FamilyReadModel{
		ID:                familyID,
		Partner2ID:        &mother,
		Partner2GivenName: "Jane",
		Partner2Surname:   "Doe",
	})
	readStore.SaveFamilyChild(ctx, domain.MainBranchID, &repository.FamilyChildReadModel{
		FamilyID:        familyID,
		PersonID:        child,
		PersonGivenName: "Child",
		PersonSurname:   "Doe",
	})

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	// Should have WIFE but not HUSB
	if !strings.Contains(output, "1 WIFE @I") {
		t.Error("Single-parent family should have WIFE")
	}
	if strings.Contains(output, "1 HUSB @I") {
		t.Error("Single-parent family should not have HUSB when no father")
	}
	if !strings.Contains(output, "1 CHIL @I") {
		t.Error("Family should have CHIL")
	}
}

func TestExport_WithSources(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create a source
	sourceID := uuid.New()
	source := &repository.SourceReadModel{
		ID:             sourceID,
		SourceType:     "book",
		Title:          "Parish Records",
		Author:         "John Clerk",
		Publisher:      "County Archive",
		PublishDateRaw: "1850",
		RepositoryName: "State Archive",
		Notes:          "Important source",
	}
	if err := readStore.SaveSource(ctx, domain.MainBranchID, source); err != nil {
		t.Fatal(err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	// Verify source was exported
	if result.SourcesExported != 1 {
		t.Errorf("SourcesExported = %d, want 1", result.SourcesExported)
	}

	output := buf.String()

	// Check source record
	if !strings.Contains(output, "SOUR\n") {
		t.Error("Output should contain SOUR record")
	}
	if !strings.Contains(output, "1 TITL Parish Records\n") {
		t.Error("Output should contain source title")
	}
	if !strings.Contains(output, "1 AUTH John Clerk\n") {
		t.Error("Output should contain source author")
	}
	if !strings.Contains(output, "1 PUBL County Archive, 1850\n") {
		t.Error("Output should contain source publisher and publish date")
	}
	if !strings.Contains(output, "1 REPO\n") {
		t.Error("Output should contain REPO tag")
	}
	if !strings.Contains(output, "2 NAME State Archive\n") {
		t.Error("Output should contain repository name")
	}
	if !strings.Contains(output, "1 NOTE Important source\n") {
		t.Error("Output should contain source notes")
	}
}

func TestExport_SourcePublishDate(t *testing.T) {
	// GEDCOM has no tag for a source's publish date, so an entered date goes
	// into the free-text PUBL value with the publisher (#1703).
	tests := []struct {
		name        string
		publisher   string
		publishDate string
		wantPubl    string // "" means no PUBL line
	}{
		{"publisher and date", "Government Printing Office", "1901", "1 PUBL Government Printing Office, 1901\n"},
		{"date only", "", "ABT 1901", "1 PUBL ABT 1901\n"},
		{"publisher only", "County Archive", "", "1 PUBL County Archive\n"},
		{"publisher already ends with date", "London, 1900", "1900", "1 PUBL London, 1900\n"},
		{"date inside the publisher's last part", "Suite 1901", "1901", "1 PUBL Suite 1901, 1901\n"},
		{"publisher ends with date in another case", "London, abt 1900", "ABT 1900", "1 PUBL London, abt 1900\n"},
		{"publisher ends with date after a colon", "Provo: 1901", "1901", "1 PUBL Provo: 1901\n"},
		{"publisher ends with date after a bare comma", "London,1900", "1900", "1 PUBL London,1900\n"},
		{"publisher is the date", "1901", "1901", "1 PUBL 1901\n"},
		{"neither", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			readStore := memory.NewReadModelStore()
			ctx := context.Background()
			if err := readStore.SaveSource(ctx, domain.MainBranchID, &repository.SourceReadModel{
				ID:             uuid.New(),
				SourceType:     "book",
				Title:          "Census Report",
				Publisher:      tt.publisher,
				PublishDateRaw: tt.publishDate,
				GedcomXref:     "@S1@",
			}); err != nil {
				t.Fatal(err)
			}

			buf := &bytes.Buffer{}
			if _, err := gedcom.NewExporter(readStore).Export(ctx, buf); err != nil {
				t.Fatal(err)
			}
			output := buf.String()

			// Isolate the 0 @S1@ SOUR record so the PUBL line is checked under it.
			start := strings.Index(output, "0 @S1@ SOUR\n")
			if start < 0 {
				t.Fatalf("output has no 0 @S1@ SOUR record:\n%s", output)
			}
			record := output[start+len("0 @S1@ SOUR\n"):]
			if end := strings.Index(record, "\n0 "); end >= 0 {
				record = record[:end+1]
			}

			if tt.wantPubl == "" {
				if strings.Contains(record, "1 PUBL") {
					t.Errorf("source record should have no PUBL line:\n%s", record)
				}
				return
			}
			if !strings.Contains(record, tt.wantPubl) {
				t.Errorf("source record missing %q:\n%s", tt.wantPubl, record)
			}
		})
	}
}

func TestExport_SourceWithXref(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create a source with GedcomXref
	sourceID := uuid.New()
	source := &repository.SourceReadModel{
		ID:         sourceID,
		SourceType: "book",
		Title:      "Test Source",
		GedcomXref: "@S100@",
	}
	if err := readStore.SaveSource(ctx, domain.MainBranchID, source); err != nil {
		t.Fatal(err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	// Should preserve the original XREF
	if !strings.Contains(output, "0 @S100@ SOUR\n") {
		t.Error("Output should preserve original GEDCOM XREF for source")
	}
}

func TestExport_WithCitations(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create a source
	sourceID := uuid.New()
	source := &repository.SourceReadModel{
		ID:         sourceID,
		SourceType: "book",
		Title:      "Birth Register",
	}
	readStore.SaveSource(ctx, domain.MainBranchID, source)

	// Create a person
	personID := uuid.New()
	person := &repository.PersonReadModel{
		ID:           personID,
		GivenName:    "John",
		Surname:      "Doe",
		FullName:     "John Doe",
		BirthDateRaw: "1 JAN 1850",
		BirthPlace:   "Springfield",
	}
	readStore.SavePerson(ctx, domain.MainBranchID, person)

	// Create a citation for birth event
	citationID := uuid.New()
	citation := &repository.CitationReadModel{
		ID:            citationID,
		SourceID:      sourceID,
		FactType:      domain.FactPersonBirth,
		FactOwnerID:   personID,
		Page:          "123",
		SourceQuality: "original",
		InformantType: "primary",
		EvidenceType:  "direct",
		QuotedText:    "Born January 1st",
	}
	readStore.SaveCitation(ctx, domain.MainBranchID, citation)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	// Verify citation was exported
	if result.CitationsExported != 1 {
		t.Errorf("CitationsExported = %d, want 1", result.CitationsExported)
	}

	output := buf.String()

	// Check citation in birth event
	if !strings.Contains(output, "1 BIRT\n") {
		t.Error("Output should contain BIRT event")
	}
	if !strings.Contains(output, "2 SOUR @S") {
		t.Error("Output should contain source reference in BIRT")
	}
	if !strings.Contains(output, "3 PAGE 123\n") {
		t.Error("Output should contain citation page")
	}
	if !strings.Contains(output, "3 QUAY 3\n") {
		t.Error("Output should contain QUAY 3 for direct/primary evidence")
	}
	if !strings.Contains(output, "3 DATA\n") {
		t.Error("Output should contain DATA tag")
	}
	if !strings.Contains(output, "4 TEXT Born January 1st\n") {
		t.Error("Output should contain quoted text")
	}
}

func TestExport_FamilyCitations(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create a source
	sourceID := uuid.New()
	source := &repository.SourceReadModel{
		ID:         sourceID,
		SourceType: "archive",
		Title:      "Marriage Records",
	}
	readStore.SaveSource(ctx, domain.MainBranchID, source)

	// Create persons
	husbandID := uuid.New()
	wifeID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        husbandID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
	})
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        wifeID,
		GivenName: "Jane",
		Surname:   "Smith",
		FullName:  "Jane Smith",
	})

	// Create family with marriage
	familyID := uuid.New()
	family := &repository.FamilyReadModel{
		ID:               familyID,
		Partner1ID:       &husbandID,
		Partner2ID:       &wifeID,
		RelationshipType: domain.RelationMarriage,
		MarriageDateRaw:  "10 JUN 1875",
		MarriagePlace:    "Chicago",
	}
	readStore.SaveFamily(ctx, domain.MainBranchID, family)

	// Create citation for marriage
	citation := &repository.CitationReadModel{
		ID:            uuid.New(),
		SourceID:      sourceID,
		FactType:      domain.FactFamilyMarriage,
		FactOwnerID:   familyID,
		Page:          "456",
		InformantType: "secondary",
		QuotedText:    "Married on June 10th",
	}
	readStore.SaveCitation(ctx, domain.MainBranchID, citation)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	if result.CitationsExported != 1 {
		t.Errorf("CitationsExported = %d, want 1", result.CitationsExported)
	}

	output := buf.String()

	// Check citation in marriage event
	if !strings.Contains(output, "1 MARR\n") {
		t.Error("Output should contain MARR event")
	}
	if !strings.Contains(output, "2 SOUR @S") {
		t.Error("Output should contain source reference in MARR")
	}
	if !strings.Contains(output, "3 PAGE 456\n") {
		t.Error("Output should contain citation page")
	}
	if !strings.Contains(output, "3 QUAY 2\n") {
		t.Error("Output should contain QUAY 2 for secondary informant")
	}
}

func TestExport_MultipleCitations(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create sources
	source1ID := uuid.New()
	source2ID := uuid.New()
	readStore.SaveSource(ctx, domain.MainBranchID, &repository.SourceReadModel{
		ID:         source1ID,
		SourceType: "book",
		Title:      "Source 1",
	})
	readStore.SaveSource(ctx, domain.MainBranchID, &repository.SourceReadModel{
		ID:         source2ID,
		SourceType: "book",
		Title:      "Source 2",
	})

	// Create person
	personID := uuid.New()
	person := &repository.PersonReadModel{
		ID:           personID,
		GivenName:    "John",
		Surname:      "Doe",
		FullName:     "John Doe",
		BirthDateRaw: "1850",
	}
	readStore.SavePerson(ctx, domain.MainBranchID, person)

	// Create two citations for birth
	readStore.SaveCitation(ctx, domain.MainBranchID, &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    source1ID,
		FactType:    domain.FactPersonBirth,
		FactOwnerID: personID,
		Page:        "10",
	})
	readStore.SaveCitation(ctx, domain.MainBranchID, &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    source2ID,
		FactType:    domain.FactPersonBirth,
		FactOwnerID: personID,
		Page:        "20",
	})

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	// Should have exported both citations
	if result.CitationsExported != 2 {
		t.Errorf("CitationsExported = %d, want 2", result.CitationsExported)
	}

	output := buf.String()

	// Should have both page numbers
	if !strings.Contains(output, "3 PAGE 10\n") {
		t.Error("Output should contain first citation page")
	}
	if !strings.Contains(output, "3 PAGE 20\n") {
		t.Error("Output should contain second citation page")
	}
}

func TestExport_CitationQualityMapping(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	sourceID := uuid.New()
	readStore.SaveSource(ctx, domain.MainBranchID, &repository.SourceReadModel{
		ID:         sourceID,
		SourceType: "book",
		Title:      "Test Source",
	})

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:           personID,
		GivenName:    "Test",
		Surname:      "Person",
		FullName:     "Test Person",
		BirthDateRaw: "1850",
		DeathDateRaw: "1920",
	})

	tests := []struct {
		name          string
		evidenceType  domain.EvidenceType
		informantType domain.InformantType
		wantQuality   string
		wantNoQuality bool // no GPS rating: no QUAY line at all
		factType      domain.FactType
	}{
		{
			name:          "direct and primary",
			evidenceType:  domain.EvidenceDirect,
			informantType: domain.InformantPrimary,
			wantQuality:   "3 QUAY 3",
			factType:      domain.FactPersonBirth,
		},
		{
			name:          "secondary informant",
			informantType: domain.InformantSecondary,
			wantQuality:   "3 QUAY 2",
			factType:      domain.FactPersonDeath,
		},
		{
			name:         "indirect evidence",
			evidenceType: domain.EvidenceIndirect,
			wantQuality:  "3 QUAY 1",
			factType:     domain.FactPersonBirth,
		},
		{
			// Negative evidence writes no QUAY, as in v2: pre-v3 imports stored
			// QUAY-less citations as negative, indistinguishable from QUAY 0.
			name:          "negative evidence",
			evidenceType:  domain.EvidenceNegative,
			wantNoQuality: true,
			factType:      domain.FactPersonDeath,
		},
		{
			name:          "no rating",
			wantNoQuality: true,
			factType:      domain.FactPersonDeath,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Clear previous citations
			readStore := memory.NewReadModelStore()
			readStore.SaveSource(ctx, domain.MainBranchID, &repository.SourceReadModel{
				ID:         sourceID,
				SourceType: "book",
				Title:      "Test Source",
			})
			readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
				ID:           personID,
				GivenName:    "Test",
				Surname:      "Person",
				FullName:     "Test Person",
				BirthDateRaw: "1850",
				DeathDateRaw: "1920",
			})

			citation := &repository.CitationReadModel{
				ID:            uuid.New(),
				SourceID:      sourceID,
				FactType:      tt.factType,
				FactOwnerID:   personID,
				EvidenceType:  tt.evidenceType,
				InformantType: tt.informantType,
			}
			readStore.SaveCitation(ctx, domain.MainBranchID, citation)

			exporter := gedcom.NewExporter(readStore)
			buf := &bytes.Buffer{}
			_, err := exporter.Export(ctx, buf)
			if err != nil {
				t.Fatal(err)
			}

			output := buf.String()
			if tt.wantNoQuality {
				// No rating must not become QUAY 0 ("unreliable evidence")
				if strings.Contains(output, "QUAY") {
					t.Errorf("Output should not contain QUAY tag without a rating, got:\n%s", output)
				}
			} else if !strings.Contains(output, tt.wantQuality) {
				t.Errorf("Output should contain %s, got:\n%s", tt.wantQuality, output)
			}
		})
	}
}

func TestExport_SourceWithMultilineNotes(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	source := &repository.SourceReadModel{
		ID:         uuid.New(),
		SourceType: "book",
		Title:      "Test Source",
		Notes:      "First line\nSecond line\nThird line",
	}
	readStore.SaveSource(ctx, domain.MainBranchID, source)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	// Should have NOTE with CONT
	if !strings.Contains(output, "1 NOTE First line\n") {
		t.Error("Output should contain first line of notes")
	}
	if !strings.Contains(output, "2 CONT Second line\n") {
		t.Error("Output should contain CONT for second line")
	}
	if !strings.Contains(output, "2 CONT Third line\n") {
		t.Error("Output should contain CONT for third line")
	}
}

func TestExport_CitationWithMultilineText(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	sourceID := uuid.New()
	readStore.SaveSource(ctx, domain.MainBranchID, &repository.SourceReadModel{
		ID:         sourceID,
		SourceType: "book",
		Title:      "Test Source",
	})

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:           personID,
		GivenName:    "Test",
		Surname:      "Person",
		FullName:     "Test Person",
		BirthDateRaw: "1850",
	})

	citation := &repository.CitationReadModel{
		ID:          uuid.New(),
		SourceID:    sourceID,
		FactType:    domain.FactPersonBirth,
		FactOwnerID: personID,
		QuotedText:  "First line of quote\nSecond line of quote",
	}
	readStore.SaveCitation(ctx, domain.MainBranchID, citation)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	// Should have TEXT with CONT
	if !strings.Contains(output, "4 TEXT First line of quote\n") {
		t.Error("Output should contain first line of quoted text")
	}
	if !strings.Contains(output, "5 CONT Second line of quote\n") {
		t.Error("Output should contain CONT for second line of quoted text")
	}
}

// Event export tests

func TestExport_PersonBurialEvent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:           personID,
		GivenName:    "John",
		Surname:      "Doe",
		FullName:     "John Doe",
		DeathDateRaw: "20 MAR 1920",
		DeathPlace:   "Chicago, IL",
	})

	// Add burial event
	event := &repository.EventReadModel{
		ID:        uuid.New(),
		OwnerType: "person",
		OwnerID:   personID,
		FactType:  domain.FactPersonBurial,
		DateRaw:   "23 MAR 1920",
		Place:     "Springfield Cemetery, IL",
	}
	readStore.SaveEvent(ctx, domain.MainBranchID, event)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	// Verify event was exported
	if result.EventsExported != 1 {
		t.Errorf("EventsExported = %d, want 1", result.EventsExported)
	}

	output := buf.String()

	// Check burial event
	if !strings.Contains(output, "1 BURI\n") {
		t.Error("Output should contain BURI event")
	}
	if !strings.Contains(output, "2 DATE 23 MAR 1920\n") {
		t.Error("Output should contain burial date")
	}
	if !strings.Contains(output, "2 PLAC Springfield Cemetery, IL\n") {
		t.Error("Output should contain burial place")
	}
}

func TestExport_PersonBaptismEvent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:           personID,
		GivenName:    "Mary",
		Surname:      "Smith",
		FullName:     "Mary Smith",
		BirthDateRaw: "1 JAN 1855",
	})

	// Add baptism event
	event := &repository.EventReadModel{
		ID:        uuid.New(),
		OwnerType: "person",
		OwnerID:   personID,
		FactType:  domain.FactPersonBaptism,
		DateRaw:   "15 JAN 1855",
		Place:     "First Presbyterian Church",
	}
	readStore.SaveEvent(ctx, domain.MainBranchID, event)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	if result.EventsExported != 1 {
		t.Errorf("EventsExported = %d, want 1", result.EventsExported)
	}

	output := buf.String()

	if !strings.Contains(output, "1 BAPM\n") {
		t.Error("Output should contain BAPM event")
	}
	if !strings.Contains(output, "2 DATE 15 JAN 1855\n") {
		t.Error("Output should contain baptism date")
	}
}

func TestExport_PersonCensusEvent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        personID,
		GivenName: "Robert",
		Surname:   "Jones",
		FullName:  "Robert Jones",
	})

	// Add census event
	event := &repository.EventReadModel{
		ID:        uuid.New(),
		OwnerType: "person",
		OwnerID:   personID,
		FactType:  domain.FactPersonCensus,
		DateRaw:   "1880",
		Place:     "Springfield, IL",
	}
	readStore.SaveEvent(ctx, domain.MainBranchID, event)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	if !strings.Contains(output, "1 CENS\n") {
		t.Error("Output should contain CENS event")
	}
	if !strings.Contains(output, "2 DATE 1880\n") {
		t.Error("Output should contain census date")
	}
}

func TestExport_PersonImmigrationEvent(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        personID,
		GivenName: "Hans",
		Surname:   "Mueller",
		FullName:  "Hans Mueller",
	})

	// Add immigration event
	event := &repository.EventReadModel{
		ID:        uuid.New(),
		OwnerType: "person",
		OwnerID:   personID,
		FactType:  domain.FactPersonImmigration,
		DateRaw:   "1880",
		Place:     "Ellis Island, NY",
	}
	readStore.SaveEvent(ctx, domain.MainBranchID, event)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	if !strings.Contains(output, "1 IMMI\n") {
		t.Error("Output should contain IMMI event")
	}
	if !strings.Contains(output, "2 PLAC Ellis Island, NY\n") {
		t.Error("Output should contain immigration place")
	}
}

// Attribute export tests

func TestExport_PersonOccupationAttribute(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        personID,
		GivenName: "William",
		Surname:   "Taylor",
		FullName:  "William Taylor",
	})

	// Add occupation attribute
	attr := &repository.AttributeReadModel{
		ID:       uuid.New(),
		PersonID: personID,
		FactType: domain.FactPersonOccupation,
		Value:    "Blacksmith",
		DateRaw:  "1860",
		Place:    "Springfield, IL",
	}
	readStore.SaveAttribute(ctx, domain.MainBranchID, attr)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	if result.AttributesExported != 1 {
		t.Errorf("AttributesExported = %d, want 1", result.AttributesExported)
	}

	output := buf.String()

	if !strings.Contains(output, "1 OCCU Blacksmith\n") {
		t.Error("Output should contain OCCU attribute with value")
	}
	if !strings.Contains(output, "2 DATE 1860\n") {
		t.Error("Output should contain occupation date")
	}
	if !strings.Contains(output, "2 PLAC Springfield, IL\n") {
		t.Error("Output should contain occupation place")
	}
}

func TestExport_PersonResidenceAttribute(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        personID,
		GivenName: "Sarah",
		Surname:   "Brown",
		FullName:  "Sarah Brown",
	})

	// Add residence attribute
	attr := &repository.AttributeReadModel{
		ID:       uuid.New(),
		PersonID: personID,
		FactType: domain.FactPersonResidence,
		Value:    "123 Main St",
		DateRaw:  "1870",
		Place:    "Springfield, IL",
	}
	readStore.SaveAttribute(ctx, domain.MainBranchID, attr)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	if !strings.Contains(output, "1 RESI 123 Main St\n") {
		t.Error("Output should contain RESI attribute with value")
	}
}

// Family event export tests

func TestExport_FamilyMarriageBann(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	husbandID := uuid.New()
	wifeID := uuid.New()

	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        husbandID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
	})
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        wifeID,
		GivenName: "Jane",
		Surname:   "Smith",
		FullName:  "Jane Smith",
	})

	familyID := uuid.New()
	readStore.SaveFamily(ctx, domain.MainBranchID, &repository.FamilyReadModel{
		ID:               familyID,
		Partner1ID:       &husbandID,
		Partner2ID:       &wifeID,
		RelationshipType: domain.RelationMarriage,
		MarriageDateRaw:  "1 JUN 1875",
	})

	// Add marriage bann event
	event := &repository.EventReadModel{
		ID:        uuid.New(),
		OwnerType: "family",
		OwnerID:   familyID,
		FactType:  domain.FactFamilyMarriageBann,
		DateRaw:   "1 MAY 1875",
		Place:     "First Church, Springfield, IL",
	}
	readStore.SaveEvent(ctx, domain.MainBranchID, event)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	if result.EventsExported != 1 {
		t.Errorf("EventsExported = %d, want 1", result.EventsExported)
	}

	output := buf.String()

	if !strings.Contains(output, "1 MARB\n") {
		t.Error("Output should contain MARB event")
	}
	if !strings.Contains(output, "2 DATE 1 MAY 1875\n") {
		t.Error("Output should contain marriage bann date")
	}
}

func TestExport_FamilyAnnulment(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	husbandID := uuid.New()
	wifeID := uuid.New()

	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        husbandID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
	})
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        wifeID,
		GivenName: "Jane",
		Surname:   "Smith",
		FullName:  "Jane Smith",
	})

	familyID := uuid.New()
	readStore.SaveFamily(ctx, domain.MainBranchID, &repository.FamilyReadModel{
		ID:               familyID,
		Partner1ID:       &husbandID,
		Partner2ID:       &wifeID,
		RelationshipType: domain.RelationMarriage,
		MarriageDateRaw:  "1 JUN 1875",
	})

	// Add annulment event
	event := &repository.EventReadModel{
		ID:        uuid.New(),
		OwnerType: "family",
		OwnerID:   familyID,
		FactType:  domain.FactFamilyAnnulment,
		DateRaw:   "1 JAN 1876",
		Place:     "County Court, Springfield, IL",
	}
	readStore.SaveEvent(ctx, domain.MainBranchID, event)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	if !strings.Contains(output, "1 ANUL\n") {
		t.Error("Output should contain ANUL event")
	}
	if !strings.Contains(output, "2 DATE 1 JAN 1876\n") {
		t.Error("Output should contain annulment date")
	}
}

func TestExport_MultipleEventsAndAttributes(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:           personID,
		GivenName:    "John",
		Surname:      "Doe",
		FullName:     "John Doe",
		BirthDateRaw: "1 JAN 1850",
		DeathDateRaw: "20 MAR 1920",
	})

	// Add multiple events
	events := []*repository.EventReadModel{
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  domain.FactPersonBaptism,
			DateRaw:   "15 JAN 1850",
		},
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  domain.FactPersonBurial,
			DateRaw:   "23 MAR 1920",
			Place:     "Springfield Cemetery",
		},
	}
	for _, e := range events {
		readStore.SaveEvent(ctx, domain.MainBranchID, e)
	}

	// Add multiple attributes
	attributes := []*repository.AttributeReadModel{
		{
			ID:       uuid.New(),
			PersonID: personID,
			FactType: domain.FactPersonOccupation,
			Value:    "Farmer",
			DateRaw:  "1880",
		},
		{
			ID:       uuid.New(),
			PersonID: personID,
			FactType: domain.FactPersonResidence,
			Value:    "100 Main St",
			Place:    "Springfield, IL",
		},
	}
	for _, a := range attributes {
		readStore.SaveAttribute(ctx, domain.MainBranchID, a)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	if result.EventsExported != 2 {
		t.Errorf("EventsExported = %d, want 2", result.EventsExported)
	}
	if result.AttributesExported != 2 {
		t.Errorf("AttributesExported = %d, want 2", result.AttributesExported)
	}

	output := buf.String()

	// Verify events
	if !strings.Contains(output, "1 BAPM\n") {
		t.Error("Output should contain BAPM event")
	}
	if !strings.Contains(output, "1 BURI\n") {
		t.Error("Output should contain BURI event")
	}

	// Verify attributes
	if !strings.Contains(output, "1 OCCU Farmer\n") {
		t.Error("Output should contain OCCU attribute")
	}
	if !strings.Contains(output, "1 RESI 100 Main St\n") {
		t.Error("Output should contain RESI attribute")
	}
}

func TestExport_EventWithCause(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:           personID,
		GivenName:    "John",
		Surname:      "Doe",
		FullName:     "John Doe",
		DeathDateRaw: "20 MAR 1920",
	})

	// Add burial event with cause
	event := &repository.EventReadModel{
		ID:        uuid.New(),
		OwnerType: "person",
		OwnerID:   personID,
		FactType:  domain.FactPersonBurial,
		DateRaw:   "23 MAR 1920",
		Place:     "Springfield Cemetery",
		Cause:     "Natural causes",
	}
	readStore.SaveEvent(ctx, domain.MainBranchID, event)

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	if !strings.Contains(output, "2 CAUS Natural causes\n") {
		t.Error("Output should contain CAUS tag with cause value")
	}
}

func TestExport_AllEventTypes(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        personID,
		GivenName: "Test",
		Surname:   "Person",
		FullName:  "Test Person",
	})

	// Add all person event types
	eventTypes := []domain.FactType{
		domain.FactPersonBurial,
		domain.FactPersonCremation,
		domain.FactPersonBaptism,
		domain.FactPersonChristening,
		domain.FactPersonEmigration,
		domain.FactPersonImmigration,
		domain.FactPersonNaturalization,
		domain.FactPersonCensus,
	}

	for i, factType := range eventTypes {
		event := &repository.EventReadModel{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  factType,
			DateRaw:   "1 JAN 18" + string(rune('5'+i%5)) + "0",
		}
		readStore.SaveEvent(ctx, domain.MainBranchID, event)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	if result.EventsExported != len(eventTypes) {
		t.Errorf("EventsExported = %d, want %d", result.EventsExported, len(eventTypes))
	}

	output := buf.String()

	// Verify each event type is present in output
	expectedTags := []string{"BURI", "CREM", "BAPM", "CHR", "EMIG", "IMMI", "NATU", "CENS"}
	for _, tag := range expectedTags {
		if !strings.Contains(output, "1 "+tag+"\n") {
			t.Errorf("Output should contain %s event", tag)
		}
	}
}

func TestExport_AllAttributeTypes(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        personID,
		GivenName: "Test",
		Surname:   "Person",
		FullName:  "Test Person",
	})

	// Add all attribute types
	attrConfigs := []struct {
		factType domain.FactType
		value    string
	}{
		{domain.FactPersonOccupation, "Farmer"},
		{domain.FactPersonResidence, "123 Main St"},
		{domain.FactPersonEducation, "Grammar School"},
		{domain.FactPersonReligion, "Protestant"},
		{domain.FactPersonTitle, "Dr."},
	}

	for _, cfg := range attrConfigs {
		attr := &repository.AttributeReadModel{
			ID:       uuid.New(),
			PersonID: personID,
			FactType: cfg.factType,
			Value:    cfg.value,
		}
		readStore.SaveAttribute(ctx, domain.MainBranchID, attr)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	if result.AttributesExported != len(attrConfigs) {
		t.Errorf("AttributesExported = %d, want %d", result.AttributesExported, len(attrConfigs))
	}

	output := buf.String()

	// Verify each attribute type is present in output
	expectedTags := []string{
		"1 OCCU Farmer\n",
		"1 RESI 123 Main St\n",
		"1 EDUC Grammar School\n",
		"1 RELI Protestant\n",
		"1 TITL Dr.\n",
	}
	for _, expected := range expectedTags {
		if !strings.Contains(output, expected) {
			t.Errorf("Output should contain %q", expected)
		}
	}
}

func TestExport_AllFamilyEventTypes(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	husbandID := uuid.New()
	wifeID := uuid.New()

	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        husbandID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
	})
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        wifeID,
		GivenName: "Jane",
		Surname:   "Smith",
		FullName:  "Jane Smith",
	})

	familyID := uuid.New()
	readStore.SaveFamily(ctx, domain.MainBranchID, &repository.FamilyReadModel{
		ID:               familyID,
		Partner1ID:       &husbandID,
		Partner2ID:       &wifeID,
		RelationshipType: domain.RelationMarriage,
		MarriageDateRaw:  "1 JUN 1875",
	})

	// Add family event types (excluding marriage/divorce which are core)
	eventTypes := []domain.FactType{
		domain.FactFamilyMarriageBann,
		domain.FactFamilyMarriageContract,
		domain.FactFamilyMarriageLicense,
		domain.FactFamilyMarriageSettlement,
		domain.FactFamilyAnnulment,
		domain.FactFamilyEngagement,
	}

	for i, factType := range eventTypes {
		event := &repository.EventReadModel{
			ID:        uuid.New(),
			OwnerType: "family",
			OwnerID:   familyID,
			FactType:  factType,
			DateRaw:   "1 JUN 187" + string(rune('0'+i)),
		}
		readStore.SaveEvent(ctx, domain.MainBranchID, event)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	if result.EventsExported != len(eventTypes) {
		t.Errorf("EventsExported = %d, want %d", result.EventsExported, len(eventTypes))
	}

	output := buf.String()

	// Verify each family event type is present in output
	expectedTags := []string{"MARB", "MARC", "MARL", "MARS", "ANUL", "ENGA"}
	for _, tag := range expectedTags {
		if !strings.Contains(output, "1 "+tag+"\n") {
			t.Errorf("Output should contain %s event", tag)
		}
	}
}

func TestExport_MultipleNames(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create a person with multiple names
	personID := uuid.New()
	person := &repository.PersonReadModel{
		ID:           personID,
		GivenName:    "Maria",
		Surname:      "Schmidt",
		FullName:     "Maria Schmidt",
		Gender:       domain.GenderFemale,
		BirthDateRaw: "1850",
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatal(err)
	}

	// Add multiple names
	names := []repository.PersonNameReadModel{
		{
			ID:        uuid.New(),
			PersonID:  personID,
			GivenName: "Maria",
			Surname:   "Schmidt",
			FullName:  "Maria Schmidt",
			Nickname:  "Mitzi",
			NameType:  domain.NameTypeBirth,
			IsPrimary: true,
		},
		{
			ID:        uuid.New(),
			PersonID:  personID,
			GivenName: "Mary",
			Surname:   "Smith",
			FullName:  "Mary Smith",
			NameType:  domain.NameTypeMarried,
			IsPrimary: false,
		},
		{
			ID:            uuid.New(),
			PersonID:      personID,
			GivenName:     "Mary Elizabeth",
			Surname:       "Smith",
			FullName:      "Mary Elizabeth Smith",
			NamePrefix:    "Mrs.",
			NameSuffix:    "Sr.",
			SurnamePrefix: "von",
			NameType:      domain.NameTypeAKA,
			IsPrimary:     false,
		},
	}
	for _, n := range names {
		nm := n
		if err := readStore.SavePersonName(ctx, domain.MainBranchID, &nm); err != nil {
			t.Fatal(err)
		}
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	// Verify all three names are exported
	if !strings.Contains(output, "1 NAME Maria /Schmidt/") {
		t.Error("Output should contain birth name 'Maria /Schmidt/'")
	}
	if !strings.Contains(output, "1 NAME Mary /Smith/") {
		t.Error("Output should contain married name 'Mary /Smith/'")
	}
	if !strings.Contains(output, "1 NAME Mrs. Mary Elizabeth /von Smith/ Sr.") {
		t.Error("Output should contain AKA name 'Mrs. Mary Elizabeth /von Smith/ Sr.'")
	}

	// Verify TYPE tags: a 5.5 export writes each type, birth included, in
	// lower case (#1983)
	if !strings.Contains(output, "2 TYPE birth") {
		t.Error("Output should contain '2 TYPE birth'")
	}
	if !strings.Contains(output, "2 TYPE married") {
		t.Error("Output should contain '2 TYPE married'")
	}
	if !strings.Contains(output, "2 TYPE aka") {
		t.Error("Output should contain '2 TYPE aka'")
	}

	// Verify name components
	if !strings.Contains(output, "2 NICK Mitzi") {
		t.Error("Output should contain nickname 'Mitzi'")
	}
	if !strings.Contains(output, "2 NPFX Mrs.") {
		t.Error("Output should contain prefix 'Mrs.'")
	}
	if !strings.Contains(output, "2 NSFX Sr.") {
		t.Error("Output should contain suffix 'Sr.'")
	}
	if !strings.Contains(output, "2 SPFX von") {
		t.Error("Output should contain surname prefix 'von'")
	}
}

func TestExport_PrimaryNameFirst(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create a person
	personID := uuid.New()
	person := &repository.PersonReadModel{
		ID:           personID,
		GivenName:    "Johann",
		Surname:      "Muller",
		FullName:     "Johann Muller",
		Gender:       domain.GenderMale,
		BirthDateRaw: "1850",
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatal(err)
	}

	// Add multiple names - note that secondary name is added first but has IsPrimary=false
	names := []repository.PersonNameReadModel{
		{
			ID:        uuid.New(),
			PersonID:  personID,
			GivenName: "John",
			Surname:   "Miller",
			FullName:  "John Miller",
			NameType:  domain.NameTypeImmigrant,
			IsPrimary: false,
		},
		{
			ID:        uuid.New(),
			PersonID:  personID,
			GivenName: "Johann",
			Surname:   "Muller",
			FullName:  "Johann Muller",
			NameType:  domain.NameTypeBirth,
			IsPrimary: true,
		},
	}
	for _, n := range names {
		nm := n
		if err := readStore.SavePersonName(ctx, domain.MainBranchID, &nm); err != nil {
			t.Fatal(err)
		}
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	// Find the positions of both name tags
	birthNamePos := strings.Index(output, "1 NAME Johann /Muller/")
	immigrantNamePos := strings.Index(output, "1 NAME John /Miller/")

	if birthNamePos == -1 {
		t.Error("Output should contain birth name 'Johann /Muller/'")
	}
	if immigrantNamePos == -1 {
		t.Error("Output should contain immigrant name 'John /Miller/'")
	}

	// Primary (birth) name should appear before immigrant name
	if birthNamePos > immigrantNamePos {
		t.Error("Primary name should appear before secondary names")
	}
}

func TestExport_PlaceCoordinates(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create a person with birth and death place coordinates
	personID := uuid.New()
	birthLat := "N42.3601"
	birthLong := "W71.0589"
	deathLat := "N41.8781"
	deathLong := "W87.6298"

	person := &repository.PersonReadModel{
		ID:             personID,
		GivenName:      "John",
		Surname:        "Doe",
		FullName:       "John Doe",
		Gender:         domain.GenderMale,
		BirthDateRaw:   "15 JAN 1850",
		BirthPlace:     "Boston, MA, USA",
		BirthPlaceLat:  &birthLat,
		BirthPlaceLong: &birthLong,
		DeathDateRaw:   "20 MAR 1920",
		DeathPlace:     "Chicago, IL, USA",
		DeathPlaceLat:  &deathLat,
		DeathPlaceLong: &deathLong,
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatal(err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	// Verify birth place with MAP structure
	if !strings.Contains(output, "2 PLAC Boston, MA, USA\n") {
		t.Error("Output should contain birth place")
	}
	if !strings.Contains(output, "3 MAP\n") {
		t.Error("Output should contain MAP tag for birth place")
	}
	if !strings.Contains(output, "4 LATI N42.3601\n") {
		t.Error("Output should contain LATI tag with birth latitude")
	}
	if !strings.Contains(output, "4 LONG W71.0589\n") {
		t.Error("Output should contain LONG tag with birth longitude")
	}

	// Verify death place with MAP structure
	if !strings.Contains(output, "2 PLAC Chicago, IL, USA\n") {
		t.Error("Output should contain death place")
	}
	if !strings.Contains(output, "4 LATI N41.8781\n") {
		t.Error("Output should contain LATI tag with death latitude")
	}
	if !strings.Contains(output, "4 LONG W87.6298\n") {
		t.Error("Output should contain LONG tag with death longitude")
	}
}

func TestExport_MarriagePlaceCoordinates(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create two persons and a family with marriage place coordinates
	johnID := uuid.New()
	janeID := uuid.New()
	familyID := uuid.New()

	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        johnID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
		Gender:    domain.GenderMale,
	})
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        janeID,
		GivenName: "Jane",
		Surname:   "Smith",
		FullName:  "Jane Smith",
		Gender:    domain.GenderFemale,
	})

	marriageLat := "N39.7817"
	marriageLong := "W89.6501"

	family := &repository.FamilyReadModel{
		ID:                familyID,
		Partner1ID:        &johnID,
		Partner2ID:        &janeID,
		RelationshipType:  domain.RelationMarriage,
		MarriageDateRaw:   "15 JUN 1875",
		MarriagePlace:     "Springfield, IL, USA",
		MarriagePlaceLat:  &marriageLat,
		MarriagePlaceLong: &marriageLong,
	}
	if err := readStore.SaveFamily(ctx, domain.MainBranchID, family); err != nil {
		t.Fatal(err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	// Verify marriage place with MAP structure
	if !strings.Contains(output, "2 PLAC Springfield, IL, USA\n") {
		t.Error("Output should contain marriage place")
	}
	if !strings.Contains(output, "3 MAP\n") {
		t.Error("Output should contain MAP tag for marriage place")
	}
	if !strings.Contains(output, "4 LATI N39.7817\n") {
		t.Error("Output should contain LATI tag with marriage latitude")
	}
	if !strings.Contains(output, "4 LONG W89.6501\n") {
		t.Error("Output should contain LONG tag with marriage longitude")
	}
}

// Coordinates set through the person and family commands are exported as
// MAP/LATI/LONG under the event's PLAC and read back equal on import (#1604).
func TestRoundTrip_PlaceCoordinatesSetByCommand(t *testing.T) {
	ctx := context.Background()
	rs := memory.NewReadModelStore()
	h := command.NewHandler(memory.NewEventStore(), rs)
	pair := func(lat, long string) command.CoordinatesPatch {
		return command.CoordinatesPatch{Latitude: command.Set(lat), Longitude: command.Set(long)}
	}

	person, err := h.CreatePerson(ctx, command.CreatePersonInput{
		GivenName: "Ada", Surname: "Example", BirthDate: "1850", BirthPlace: "Boston",
		BirthPlaceCoordinates: pair("N42.3601", "W71.0589"),
	})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}
	if _, err := h.UpdatePerson(ctx, command.UpdatePersonInput{
		ID: person.ID, Version: person.Version, DeathDate: command.Set("1920"), DeathPlace: command.Set("Sydney"),
		DeathPlaceCoordinates: pair("S33.8688", "E151.2093"),
	}); err != nil {
		t.Fatalf("UpdatePerson: %v", err)
	}
	family, err := h.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &person.ID, MarriageDate: "1875", MarriagePlace: "Springfield"})
	if err != nil {
		t.Fatalf("CreateFamily: %v", err)
	}
	if _, err := h.UpdateFamily(ctx, command.UpdateFamilyInput{
		ID: family.ID, Version: family.Version, MarriagePlaceCoordinates: pair("N39.7817", "W89.6501"),
	}); err != nil {
		t.Fatalf("UpdateFamily: %v", err)
	}

	var buf bytes.Buffer
	if _, err := gedcom.NewExporter(rs).Export(ctx, &buf); err != nil {
		t.Fatalf("export: %v", err)
	}
	for _, want := range []string{
		"2 PLAC Boston\n3 MAP\n4 LATI N42.3601\n4 LONG W71.0589\n",
		"2 PLAC Sydney\n3 MAP\n4 LATI S33.8688\n4 LONG E151.2093\n",
		"2 PLAC Springfield\n3 MAP\n4 LATI N39.7817\n4 LONG W89.6501\n",
	} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("export lacks %q:\n%s", want, buf.String())
		}
	}

	_, persons, families, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(ctx, strings.NewReader(buf.String()))
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	if len(persons) != 1 || str(persons[0].BirthPlaceLat) != "N42.3601" || str(persons[0].BirthPlaceLong) != "W71.0589" ||
		str(persons[0].DeathPlaceLat) != "S33.8688" || str(persons[0].DeathPlaceLong) != "E151.2093" {
		t.Errorf("re-imported persons = %+v, want the birth and death coordinates", persons)
	}
	if len(families) != 1 || str(families[0].MarriagePlaceLat) != "N39.7817" || str(families[0].MarriagePlaceLong) != "W89.6501" {
		t.Errorf("re-imported families = %+v, want the marriage coordinates", families)
	}
}

func TestExport_PlaceWithoutCoordinates(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create a person with place but no coordinates
	personID := uuid.New()
	person := &repository.PersonReadModel{
		ID:         personID,
		GivenName:  "John",
		Surname:    "Doe",
		FullName:   "John Doe",
		BirthPlace: "Unknown City",
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatal(err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	output := buf.String()

	// Verify place is present but no MAP structure
	if !strings.Contains(output, "2 PLAC Unknown City\n") {
		t.Error("Output should contain birth place")
	}
	// MAP should NOT appear after this place
	placeIdx := strings.Index(output, "2 PLAC Unknown City\n")
	nextLineIdx := placeIdx + len("2 PLAC Unknown City\n")
	if nextLineIdx < len(output) {
		nextSection := output[nextLineIdx:]
		// Find next tag at level 2 or higher (end of place subordinates)
		lines := strings.Split(nextSection, "\n")
		if len(lines) > 0 && strings.HasPrefix(lines[0], "3 MAP") {
			t.Error("Output should NOT contain MAP tag when coordinates are missing")
		}
	}
}

// Progress callback tests

func TestExportWithProgress_CallsCallback(t *testing.T) {
	readStore := memory.NewReadModelStore()
	setupExportTestData(t, readStore)

	exporter := gedcom.NewExporter(readStore)
	ctx := context.Background()

	// Track progress callbacks
	var progressCalls []gedcom.ExportProgress
	callback := func(progress gedcom.ExportProgress) error {
		progressCalls = append(progressCalls, progress)
		return nil
	}

	buf := &bytes.Buffer{}
	result, err := exporter.ExportWithProgress(ctx, buf, callback)
	if err != nil {
		t.Fatal(err)
	}

	// Verify export succeeded
	if result.PersonsExported != 3 {
		t.Errorf("PersonsExported = %d, want 3", result.PersonsExported)
	}

	// Verify progress callbacks were called
	if len(progressCalls) == 0 {
		t.Fatal("Expected progress callbacks to be called")
	}

	// Verify we got callbacks for different phases
	phases := make(map[string]bool)
	for _, p := range progressCalls {
		phases[p.Phase] = true
	}

	// Should have persons and families phases (sources might be empty)
	if !phases["persons"] {
		t.Error("Expected 'persons' phase in progress callbacks")
	}
	if !phases["families"] {
		t.Error("Expected 'families' phase in progress callbacks")
	}
	if !phases["complete"] {
		t.Error("Expected 'complete' phase in progress callbacks")
	}

	// Last callback should be complete with 100%
	lastProgress := progressCalls[len(progressCalls)-1]
	if lastProgress.Phase != "complete" {
		t.Errorf("Last phase = %s, want 'complete'", lastProgress.Phase)
	}
	if lastProgress.Percentage != 100.0 {
		t.Errorf("Final percentage = %f, want 100.0", lastProgress.Percentage)
	}
}

func TestExportWithProgress_NoCallback(t *testing.T) {
	readStore := memory.NewReadModelStore()
	setupExportTestData(t, readStore)

	exporter := gedcom.NewExporter(readStore)
	ctx := context.Background()

	buf := &bytes.Buffer{}
	result, err := exporter.ExportWithProgress(ctx, buf, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Verify export still works without callback
	if result.PersonsExported != 3 {
		t.Errorf("PersonsExported = %d, want 3", result.PersonsExported)
	}
}

func TestExportWithProgress_CallbackCancellation(t *testing.T) {
	readStore := memory.NewReadModelStore()
	setupExportTestData(t, readStore)

	exporter := gedcom.NewExporter(readStore)
	ctx := context.Background()

	// Callback that returns an error to cancel export
	callCount := 0
	cancelErr := context.Canceled
	callback := func(_ gedcom.ExportProgress) error {
		callCount++
		if callCount >= 2 {
			return cancelErr
		}
		return nil
	}

	buf := &bytes.Buffer{}
	_, err := exporter.ExportWithProgress(ctx, buf, callback)

	// Should return the cancellation error
	if err != cancelErr {
		t.Errorf("Expected cancellation error, got %v", err)
	}
}

func TestExportWithProgress_ProgressPercentage(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Add more data for better progress tracking
	for i := 0; i < 30; i++ {
		person := &repository.PersonReadModel{
			ID:        uuid.New(),
			GivenName: "Person",
			Surname:   "Test",
		}
		readStore.SavePerson(ctx, domain.MainBranchID, person)
	}

	exporter := gedcom.NewExporter(readStore)

	var lastPercentage float64 = -1
	callback := func(progress gedcom.ExportProgress) error {
		// Percentage should be monotonically increasing or equal
		if progress.Percentage < lastPercentage {
			t.Errorf("Percentage decreased from %f to %f", lastPercentage, progress.Percentage)
		}
		// Percentage should be in valid range
		if progress.Percentage < 0 || progress.Percentage > 100 {
			t.Errorf("Percentage %f out of range [0, 100]", progress.Percentage)
		}
		lastPercentage = progress.Percentage
		return nil
	}

	buf := &bytes.Buffer{}
	_, err := exporter.ExportWithProgress(ctx, buf, callback)
	if err != nil {
		t.Fatal(err)
	}
}

func TestExport_LDSOrdinances(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create a person
	personID := uuid.New()
	person := &repository.PersonReadModel{
		ID:        personID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
		Gender:    domain.GenderMale,
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatal(err)
	}

	// Create individual LDS ordinances
	baptism := &repository.LDSOrdinanceReadModel{
		ID:        uuid.New(),
		Type:      domain.LDSBaptism,
		TypeLabel: "Baptism (LDS)",
		PersonID:  &personID,
		DateRaw:   "15 JAN 1880",
		Temple:    "SL",
		Status:    "COMPLETED",
	}
	if err := readStore.SaveLDSOrdinance(ctx, baptism); err != nil {
		t.Fatal(err)
	}

	confirmation := &repository.LDSOrdinanceReadModel{
		ID:        uuid.New(),
		Type:      domain.LDSConfirmation,
		TypeLabel: "Confirmation (LDS)",
		PersonID:  &personID,
		DateRaw:   "15 JAN 1880",
		Temple:    "SL",
		Status:    "COMPLETED",
	}
	if err := readStore.SaveLDSOrdinance(ctx, confirmation); err != nil {
		t.Fatal(err)
	}

	endowment := &repository.LDSOrdinanceReadModel{
		ID:        uuid.New(),
		Type:      domain.LDSEndowment,
		TypeLabel: "Endowment",
		PersonID:  &personID,
		DateRaw:   "20 FEB 1885",
		Temple:    "LOGAN",
		Status:    "COMPLETED",
		Place:     "Logan, Utah",
	}
	if err := readStore.SaveLDSOrdinance(ctx, endowment); err != nil {
		t.Fatal(err)
	}

	sealingChild := &repository.LDSOrdinanceReadModel{
		ID:        uuid.New(),
		Type:      domain.LDSSealingChild,
		TypeLabel: "Sealing to Parents",
		PersonID:  &personID,
		DateRaw:   "20 MAR 1885",
		Temple:    "MANTI",
		Status:    "COMPLETED",
	}
	if err := readStore.SaveLDSOrdinance(ctx, sealingChild); err != nil {
		t.Fatal(err)
	}

	// Create a family for spouse sealing
	familyID := uuid.New()
	partner2ID := uuid.New()
	partner2 := &repository.PersonReadModel{
		ID:        partner2ID,
		GivenName: "Jane",
		Surname:   "Smith",
		FullName:  "Jane Smith",
		Gender:    domain.GenderFemale,
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, partner2); err != nil {
		t.Fatal(err)
	}

	family := &repository.FamilyReadModel{
		ID:                familyID,
		Partner1ID:        &personID,
		Partner1GivenName: "John",
		Partner1Surname:   "Doe",
		Partner2ID:        &partner2ID,
		Partner2GivenName: "Jane",
		Partner2Surname:   "Smith",
		RelationshipType:  domain.RelationMarriage,
	}
	if err := readStore.SaveFamily(ctx, domain.MainBranchID, family); err != nil {
		t.Fatal(err)
	}

	sealingSpouse := &repository.LDSOrdinanceReadModel{
		ID:        uuid.New(),
		Type:      domain.LDSSealingSpouse,
		TypeLabel: "Sealing to Spouse",
		FamilyID:  &familyID,
		DateRaw:   "25 DEC 1885",
		Temple:    "SL",
		Status:    "COMPLETED",
	}
	if err := readStore.SaveLDSOrdinance(ctx, sealingSpouse); err != nil {
		t.Fatal(err)
	}

	// Export
	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	// Verify ordinances were exported
	if result.LDSOrdinancesExported != 5 {
		t.Errorf("LDSOrdinancesExported = %d, want 5", result.LDSOrdinancesExported)
	}

	output := buf.String()

	// Verify individual ordinances in output
	if !strings.Contains(output, "1 BAPL") {
		t.Error("Output should contain BAPL tag")
	}
	if !strings.Contains(output, "1 CONL") {
		t.Error("Output should contain CONL tag")
	}
	if !strings.Contains(output, "1 ENDL") {
		t.Error("Output should contain ENDL tag")
	}
	if !strings.Contains(output, "1 SLGC") {
		t.Error("Output should contain SLGC tag")
	}

	// Verify family ordinance in output
	if !strings.Contains(output, "1 SLGS") {
		t.Error("Output should contain SLGS tag")
	}

	// Verify specific date and temple codes
	if !strings.Contains(output, "2 DATE 15 JAN 1880") {
		t.Error("Output should contain baptism date")
	}
	if !strings.Contains(output, "2 TEMP SL") {
		t.Error("Output should contain SL temple code")
	}
	if !strings.Contains(output, "2 TEMP LOGAN") {
		t.Error("Output should contain LOGAN temple code")
	}
	if !strings.Contains(output, "2 TEMP MANTI") {
		t.Error("Output should contain MANTI temple code")
	}
	if !strings.Contains(output, "2 STAT COMPLETED") {
		t.Error("Output should contain COMPLETED status")
	}
}

func TestExport_LDSOrdinances_RoundTrip(t *testing.T) {
	// Test that LDS ordinances survive import->export round trip
	inputGedcom := `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @I1@ INDI
1 NAME John /Doe/
1 SEX M
1 BAPL
2 DATE 15 JAN 1880
2 TEMP SL
2 STAT COMPLETED
1 CONL
2 DATE 15 JAN 1880
2 TEMP SL
2 STAT COMPLETED
1 ENDL
2 DATE 20 FEB 1885
2 TEMP LOGAN
2 STAT COMPLETED
1 SLGC
2 DATE 20 MAR 1885
2 TEMP MANTI
2 STAT COMPLETED
0 @I2@ INDI
1 NAME Jane /Smith/
1 SEX F
0 @F1@ FAM
1 HUSB @I1@
1 WIFE @I2@
1 SLGS
2 DATE 25 DEC 1885
2 TEMP SL
2 STAT COMPLETED
0 TRLR
`

	// Import
	importer := gedcom.NewImporter()
	ctx := context.Background()
	result, persons, families, _, _, _, _, _, _, _, _, ldsOrdinances, _, err := importer.Import(ctx, strings.NewReader(inputGedcom))
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}

	if result.LDSOrdinancesImported != 5 {
		t.Errorf("LDSOrdinancesImported = %d, want 5", result.LDSOrdinancesImported)
	}

	// Build read store from imported data
	readStore := memory.NewReadModelStore()
	for _, p := range persons {
		person := &repository.PersonReadModel{
			ID:        p.ID,
			GivenName: p.GivenName,
			Surname:   p.Surname,
			FullName:  p.GivenName + " " + p.Surname,
			Gender:    p.Gender,
		}
		readStore.SavePerson(ctx, domain.MainBranchID, person)
	}

	for _, f := range families {
		fam := &repository.FamilyReadModel{
			ID:         f.ID,
			Partner1ID: f.Partner1ID,
			Partner2ID: f.Partner2ID,
		}
		readStore.SaveFamily(ctx, domain.MainBranchID, fam)
	}

	for _, ord := range ldsOrdinances {
		ldsOrd := &repository.LDSOrdinanceReadModel{
			ID:        ord.ID,
			Type:      ord.Type,
			TypeLabel: ord.Type.Label(),
			PersonID:  ord.PersonID,
			FamilyID:  ord.FamilyID,
			DateRaw:   ord.Date,
			Temple:    ord.Temple,
			Status:    ord.Status,
			Place:     ord.Place,
		}
		readStore.SaveLDSOrdinance(ctx, ldsOrd)
	}

	// Export
	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	exportResult, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	if exportResult.LDSOrdinancesExported != 5 {
		t.Errorf("LDSOrdinancesExported = %d, want 5", exportResult.LDSOrdinancesExported)
	}

	output := buf.String()

	// Verify all ordinance types are present
	expectedTags := []string{"1 BAPL", "1 CONL", "1 ENDL", "1 SLGC", "1 SLGS"}
	for _, tag := range expectedTags {
		if !strings.Contains(output, tag) {
			t.Errorf("Output should contain %s tag", tag)
		}
	}

	// Verify temple codes preserved
	expectedTemples := []string{"TEMP SL", "TEMP LOGAN", "TEMP MANTI"}
	for _, temple := range expectedTemples {
		if !strings.Contains(output, temple) {
			t.Errorf("Output should contain %s", temple)
		}
	}
}

func TestExport_NegatedEvents(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Create a person
	personID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:           personID,
		GivenName:    "Alice",
		Surname:      "Living",
		FullName:     "Alice Living",
		Gender:       domain.GenderFemale,
		BirthDateRaw: "15 JAN 1990",
	})

	// Create a negated death event (NO DEAT)
	negDeathID := uuid.New()
	readStore.SaveEvent(ctx, domain.MainBranchID, &repository.EventReadModel{
		ID:        negDeathID,
		OwnerType: "person",
		OwnerID:   personID,
		FactType:  domain.FactPersonDeath,
		IsNegated: true,
		Version:   1,
	})

	// Create persons for family
	husbandID := uuid.New()
	wifeID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        husbandID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
		Gender:    domain.GenderMale,
	})
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        wifeID,
		GivenName: "Jane",
		Surname:   "Smith",
		FullName:  "Jane Smith",
		Gender:    domain.GenderFemale,
	})

	// Create a family
	familyID := uuid.New()
	readStore.SaveFamily(ctx, domain.MainBranchID, &repository.FamilyReadModel{
		ID:               familyID,
		Partner1ID:       &husbandID,
		Partner2ID:       &wifeID,
		RelationshipType: domain.RelationUnknown,
	})

	// Create a negated marriage event (NO MARR)
	negMarrID := uuid.New()
	readStore.SaveEvent(ctx, domain.MainBranchID, &repository.EventReadModel{
		ID:        negMarrID,
		OwnerType: "family",
		OwnerID:   familyID,
		FactType:  domain.FactFamilyMarriage,
		IsNegated: true,
		Version:   1,
	})

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	// Should have exported the negated events
	if result.EventsExported != 2 {
		t.Errorf("EventsExported = %d, want 2", result.EventsExported)
	}

	output := buf.String()

	// Check for NO DEAT on the individual
	if !strings.Contains(output, "1 NO DEAT\n") {
		t.Error("Output should contain 'NO DEAT' for negated death event")
	}

	// Check for NO MARR on the family
	if !strings.Contains(output, "1 NO MARR\n") {
		t.Error("Output should contain 'NO MARR' for negated marriage event")
	}
}

// TestExport_NonNegated7xTriggerBumpsVersion verifies that a document using a
// GEDCOM 7.0-only structure that is NOT a negated event still bumps the export to
// 7.0. The old hasNegatedEvents helper only caught NO tags and would have emitted
// lossy 5.5.1 here; the library's RequiresGEDCOM7 catches the association PHRASE
// (issue #539).
func TestExport_NonNegated7xTriggerBumpsVersion(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	associateID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        personID,
		GivenName: "Alice",
		Surname:   "Smith",
		FullName:  "Alice Smith",
		Gender:    domain.GenderFemale,
	})
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        associateID,
		GivenName: "Bob",
		Surname:   "Jones",
		FullName:  "Bob Jones",
		Gender:    domain.GenderMale,
	})

	// An association with a PHRASE — a 7.0-only structure, not a negated event.
	readStore.SaveAssociation(ctx, domain.MainBranchID, &repository.AssociationReadModel{
		ID:          uuid.New(),
		PersonID:    personID,
		AssociateID: associateID,
		Role:        domain.RoleGodparent,
		Phrase:      "Lifelong family friend",
		Version:     1,
	})

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	if _, err := exporter.Export(ctx, buf); err != nil {
		t.Fatal(err)
	}
	output := buf.String()

	if !strings.Contains(output, "2 VERS 7.0\n") {
		t.Errorf("Export with a 7.0-only PHRASE should bump the header to 7.0; got:\n%s", output)
	}
	// Sanity: this was not triggered by a negated event.
	if strings.Contains(output, "1 NO ") {
		t.Error("Test should exercise a non-negated 7.0 trigger, but found a NO tag")
	}
}

func TestExport_NegatedEventRoundTrip(t *testing.T) {
	// Import GEDCOM with NO tags, then export and verify NO tags are preserved.
	gedcomInput := `0 HEAD
1 GEDC
2 VERS 7.0
1 CHAR UTF-8
0 @I1@ INDI
1 NAME Alice /Living/
1 SEX F
1 BIRT
2 DATE 15 JAN 1990
1 NO DEAT
0 @I2@ INDI
1 NAME John /Doe/
1 SEX M
0 @I3@ INDI
1 NAME Jane /Smith/
1 SEX F
0 @F1@ FAM
1 HUSB @I2@
1 WIFE @I3@
1 NO MARR
0 TRLR
`
	// Step 1: Import
	importer := gedcom.NewImporter()
	ctx := context.Background()

	_, persons, families, _, _, _, events, _, _, _, _, _, _, err := importer.Import(ctx, strings.NewReader(gedcomInput))
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}

	// Verify import produced negated events
	if len(events) != 2 {
		t.Fatalf("Import should produce 2 negated events, got %d", len(events))
	}

	// Step 2: Store in read model
	readStore := memory.NewReadModelStore()

	for _, p := range persons {
		pm := &repository.PersonReadModel{
			ID:           p.ID,
			GivenName:    p.GivenName,
			Surname:      p.Surname,
			FullName:     p.GivenName + " " + p.Surname,
			Gender:       p.Gender,
			BirthDateRaw: p.BirthDate,
			BirthPlace:   p.BirthPlace,
			DeathDateRaw: p.DeathDate,
			DeathPlace:   p.DeathPlace,
		}
		readStore.SavePerson(ctx, domain.MainBranchID, pm)
	}

	for _, f := range families {
		fm := &repository.FamilyReadModel{
			ID:               f.ID,
			Partner1ID:       f.Partner1ID,
			Partner2ID:       f.Partner2ID,
			RelationshipType: f.RelationshipType,
			MarriageDateRaw:  f.MarriageDate,
			MarriagePlace:    f.MarriagePlace,
		}
		readStore.SaveFamily(ctx, domain.MainBranchID, fm)
	}

	for _, e := range events {
		em := &repository.EventReadModel{
			ID:          e.ID,
			OwnerType:   e.OwnerType,
			OwnerID:     e.OwnerID,
			FactType:    e.FactType,
			DateRaw:     e.Date,
			Place:       e.Place,
			Description: e.Description,
			IsNegated:   e.IsNegated,
			Version:     1,
		}
		readStore.SaveEvent(ctx, domain.MainBranchID, em)
	}

	// Step 3: Export
	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	_, err = exporter.Export(ctx, buf)
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	output := buf.String()

	// Step 4: Verify NO tags survived the round trip
	if !strings.Contains(output, "1 NO DEAT\n") {
		t.Error("Round-trip should preserve 'NO DEAT' tag")
	}
	if !strings.Contains(output, "1 NO MARR\n") {
		t.Error("Round-trip should preserve 'NO MARR' tag")
	}

	// Verify normal birth still works
	if !strings.Contains(output, "1 BIRT\n") {
		t.Error("Round-trip should preserve normal BIRT event")
	}
	if !strings.Contains(output, "2 DATE 15 JAN 1990\n") {
		t.Error("Round-trip should preserve birth date")
	}
}

// TestExport_EventPlaceRoundTrip exports events with a place (one with
// coordinates, one without) and re-imports them, checking both places survive.
// The no-coordinates case guards against the place name being written only
// alongside a PlaceDetail that is allocated for coordinates.
func TestExport_EventPlaceRoundTrip(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	if err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID:        personID,
		GivenName: "John",
		Surname:   "Doe",
		FullName:  "John Doe",
		Gender:    domain.GenderMale,
	}); err != nil {
		t.Fatal(err)
	}

	lat := "N42.3601"
	long := "W71.0589"
	events := []*repository.EventReadModel{
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  domain.FactPersonBaptism,
			DateRaw:   "1 FEB 1850",
			Place:     "Boston, MA, USA",
			PlaceLat:  &lat,
			PlaceLong: &long,
			Version:   1,
		},
		{
			ID:        uuid.New(),
			OwnerType: "person",
			OwnerID:   personID,
			FactType:  domain.FactPersonBurial,
			DateRaw:   "25 MAR 1920",
			Place:     "Springfield, IL, USA",
			Version:   1,
		},
	}
	for _, e := range events {
		if err := readStore.SaveEvent(ctx, domain.MainBranchID, e); err != nil {
			t.Fatal(err)
		}
	}

	buf := &bytes.Buffer{}
	if _, err := gedcom.NewExporter(readStore).Export(ctx, buf); err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	_, _, _, _, _, _, imported, _, _, _, _, _, _, err := gedcom.NewImporter().Import(ctx, bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}

	byType := make(map[domain.FactType]gedcom.EventData)
	for _, e := range imported {
		byType[e.FactType] = e
	}

	bapm, ok := byType[domain.FactPersonBaptism]
	if !ok {
		t.Fatal("baptism event missing after round-trip")
	}
	if bapm.Place != "Boston, MA, USA" {
		t.Errorf("baptism place = %q, want %q", bapm.Place, "Boston, MA, USA")
	}
	if bapm.PlaceLat == nil || *bapm.PlaceLat != lat {
		t.Errorf("baptism latitude = %v, want %q", bapm.PlaceLat, lat)
	}
	if bapm.PlaceLong == nil || *bapm.PlaceLong != long {
		t.Errorf("baptism longitude = %v, want %q", bapm.PlaceLong, long)
	}

	buri, ok := byType[domain.FactPersonBurial]
	if !ok {
		t.Fatal("burial event missing after round-trip")
	}
	if buri.Place != "Springfield, IL, USA" {
		t.Errorf("burial place = %q, want %q", buri.Place, "Springfield, IL, USA")
	}
	if buri.PlaceLat != nil || buri.PlaceLong != nil {
		t.Errorf("burial should have no coordinates, got lat=%v long=%v", buri.PlaceLat, buri.PlaceLong)
	}
}

func TestExport_Repositories(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Repository linked to a source by name.
	repoID := uuid.New()
	repo := &repository.RepositoryReadModel{
		ID:   repoID,
		Name: "National Archives",
		Address: &domain.Address{
			Line1:   "700 Pennsylvania Ave NW",
			City:    "Washington",
			State:   "DC",
			Country: "USA",
		},
		Notes:      "Federal repository",
		GedcomXref: "@R1@",
	}
	if err := readStore.SaveRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}

	// Source whose RepositoryName matches the repository: should become a
	// SOUR.REPO cross-reference, not an inline repository.
	linkedSource := &repository.SourceReadModel{
		ID:             uuid.New(),
		SourceType:     "book",
		Title:          "Census Records",
		RepositoryName: "National Archives",
		GedcomXref:     "@S1@",
	}
	if err := readStore.SaveSource(ctx, domain.MainBranchID, linkedSource); err != nil {
		t.Fatal(err)
	}

	// Source referencing a repository only by name (no Repository entity):
	// should keep the inline repository fallback.
	unlinkedSource := &repository.SourceReadModel{
		ID:             uuid.New(),
		SourceType:     "book",
		Title:          "Parish Register",
		RepositoryName: "St. Mary's Church",
		GedcomXref:     "@S2@",
	}
	if err := readStore.SaveSource(ctx, domain.MainBranchID, unlinkedSource); err != nil {
		t.Fatal(err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	if result.RepositoriesExported != 1 {
		t.Errorf("RepositoriesExported = %d, want 1", result.RepositoriesExported)
	}

	output := buf.String()

	// Standalone REPO record with name and address.
	if !strings.Contains(output, "0 @R1@ REPO\n") {
		t.Errorf("Output should contain standalone REPO record; got:\n%s", output)
	}
	if !strings.Contains(output, "1 NAME National Archives\n") {
		t.Error("Output should contain repository NAME")
	}
	if !strings.Contains(output, "700 Pennsylvania Ave NW") {
		t.Error("Output should contain repository address")
	}
	if !strings.Contains(output, "1 NOTE Federal repository\n") {
		t.Error("Output should contain repository note as inline NOTE")
	}

	// Linked source uses a SOUR.REPO cross-reference (no inline NAME).
	if !strings.Contains(output, "1 REPO @R1@\n") {
		t.Errorf("Linked source should reference REPO via xref; got:\n%s", output)
	}

	// Unlinked source keeps the inline repository fallback.
	if !strings.Contains(output, "2 NAME St. Mary's Church\n") {
		t.Errorf("Unlinked source should keep inline repository name; got:\n%s", output)
	}
}

// TestExport_SourceLinkedByRepositoryID verifies that a source linked to a
// repository by RepositoryID exports the correct SOUR.REPO cross-reference even
// when another repository shares the same name — the ID link must win over the
// fragile name match (issue #525).
func TestExport_SourceLinkedByRepositoryID(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Two repositories with the SAME name but different IDs and xrefs.
	repoA := &repository.RepositoryReadModel{
		ID:         uuid.New(),
		Name:       "National Archives",
		GedcomXref: "@RA@",
	}
	repoB := &repository.RepositoryReadModel{
		ID:         uuid.New(),
		Name:       "National Archives",
		GedcomXref: "@RB@",
	}
	if err := readStore.SaveRepository(ctx, repoA); err != nil {
		t.Fatal(err)
	}
	if err := readStore.SaveRepository(ctx, repoB); err != nil {
		t.Fatal(err)
	}

	// Source authoritatively linked to repoB by ID (its name would match either).
	repoBID := repoB.ID
	source := &repository.SourceReadModel{
		ID:             uuid.New(),
		SourceType:     "book",
		Title:          "Census Records",
		RepositoryID:   &repoBID,
		RepositoryName: "National Archives",
		GedcomXref:     "@S1@",
	}
	if err := readStore.SaveSource(ctx, domain.MainBranchID, source); err != nil {
		t.Fatal(err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	if _, err := exporter.Export(ctx, buf); err != nil {
		t.Fatal(err)
	}
	output := buf.String()

	// The source must reference repoB's xref (by ID), not repoA's.
	if !strings.Contains(output, "1 REPO @RB@\n") {
		t.Errorf("Source should reference repoB (@RB@) via its RepositoryID; got:\n%s", output)
	}
	if strings.Contains(output, "1 REPO @RA@\n") {
		t.Errorf("Source must not be mislinked to repoA (@RA@) by name; got:\n%s", output)
	}
}

// TestExport_RepositoryRoundTrip imports a GEDCOM containing REPO records and
// SOUR.REPO cross-references, exports it, and asserts the repositories and the
// source->repository links survive with no dropped data.
func TestExport_RepositoryRoundTrip(t *testing.T) {
	gedcomInput := `0 HEAD
1 GEDC
2 VERS 5.5
1 CHAR UTF-8
0 @S1@ SOUR
1 TITL 1900 Census
1 REPO @R1@
0 @S2@ SOUR
1 TITL Family Bible
0 @R1@ REPO
1 NAME National Archives
1 ADDR 700 Pennsylvania Ave NW
2 CITY Washington
2 STAE DC
2 CTRY USA
1 PHON 202-357-5000
1 EMAIL inquire@nara.gov
1 WWW https://www.archives.gov
0 @I1@ INDI
1 NAME Test /Person/
0 TRLR
`
	ctx := context.Background()

	// Step 1: Import.
	importer := gedcom.NewImporter()
	_, persons, _, sources, _, repositories, _, _, _, _, _, _, _, err := importer.Import(ctx, strings.NewReader(gedcomInput))
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}

	if len(repositories) != 1 {
		t.Fatalf("Import should produce 1 repository, got %d", len(repositories))
	}
	if len(sources) != 2 {
		t.Fatalf("Import should produce 2 sources, got %d", len(sources))
	}

	// Step 2: Store in read model.
	readStore := memory.NewReadModelStore()

	// Map repository xref -> name so linked sources can be re-linked by name.
	// (The SourceReadModel carries only RepositoryName, not RepositoryID.)
	repoNameByID := make(map[uuid.UUID]string)
	for _, r := range repositories {
		addr := &domain.Address{Line1: r.Address, City: r.City, State: r.State, Country: r.Country}
		addr.SetContacts(r.Phone, r.Email, r.Fax, r.Website)
		rm := &repository.RepositoryReadModel{
			ID:         r.ID,
			Name:       r.Name,
			Address:    addr,
			Notes:      r.Notes,
			GedcomXref: r.GedcomXref,
			Version:    1,
		}
		if err := readStore.SaveRepository(ctx, rm); err != nil {
			t.Fatalf("Failed to save repository: %v", err)
		}
		repoNameByID[r.ID] = r.Name
	}

	for _, s := range sources {
		// Resolved SOUR.REPO references set RepositoryID; bridge it to the
		// repository name the read model stores for display/export.
		repoName := s.RepositoryName
		if s.RepositoryID != nil {
			if name, ok := repoNameByID[*s.RepositoryID]; ok {
				repoName = name
			}
		}
		sm := &repository.SourceReadModel{
			ID:             s.ID,
			SourceType:     domain.SourceType(s.SourceType),
			Title:          s.Title,
			Author:         s.Author,
			Publisher:      s.Publisher,
			RepositoryName: repoName,
			Notes:          s.Notes,
			GedcomXref:     s.GedcomXref,
			Version:        1,
		}
		if err := readStore.SaveSource(ctx, domain.MainBranchID, sm); err != nil {
			t.Fatalf("Failed to save source: %v", err)
		}
	}

	for _, p := range persons {
		pm := &repository.PersonReadModel{
			ID:        p.ID,
			GivenName: p.GivenName,
			Surname:   p.Surname,
			FullName:  p.GivenName + " " + p.Surname,
		}
		if err := readStore.SavePerson(ctx, domain.MainBranchID, pm); err != nil {
			t.Fatalf("Failed to save person: %v", err)
		}
	}

	// Step 3: Export.
	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	if result.RepositoriesExported != 1 {
		t.Errorf("RepositoriesExported = %d, want 1", result.RepositoriesExported)
	}
	if result.SourcesExported != 2 {
		t.Errorf("SourcesExported = %d, want 2", result.SourcesExported)
	}

	output := buf.String()

	// Step 4: Assert nothing dropped.
	// Standalone REPO record preserved with its original xref and name.
	if !strings.Contains(output, "0 @R1@ REPO\n") {
		t.Errorf("Round-trip should preserve standalone REPO record; got:\n%s", output)
	}
	if !strings.Contains(output, "1 NAME National Archives\n") {
		t.Error("Round-trip should preserve repository NAME")
	}
	if !strings.Contains(output, "700 Pennsylvania Ave NW") {
		t.Error("Round-trip should preserve repository address")
	}
	// PHON/EMAIL/WWW are siblings of ADDR on a repository (gedcom-go v3); a
	// 5.x export doubles the @ in a value (gedcom-go v3.6.0).
	for _, want := range []string{"1 PHON 202-357-5000\n", "1 EMAIL inquire@@nara.gov\n", "1 WWW https://www.archives.gov\n"} {
		if !strings.Contains(output, want) {
			t.Errorf("Round-trip should preserve repository contact %q; got:\n%s", want, output)
		}
	}

	// Linked source (@S1@) keeps its SOUR.REPO cross-reference.
	if !strings.Contains(output, "1 REPO @R1@\n") {
		t.Errorf("Round-trip should preserve SOUR.REPO xref for linked source; got:\n%s", output)
	}

	// Source without a repository (@S2@) survives without a spurious REPO link.
	if !strings.Contains(output, "1 TITL Family Bible\n") {
		t.Errorf("Round-trip should preserve unlinked source; got:\n%s", output)
	}
}

// A repository's every PHON, EMAIL, FAX and WWW survives an import and export,
// in order (#2002).
func TestExport_RepositoryContactsRoundTrip(t *testing.T) {
	const contacts = `1 PHON 555-0001
1 PHON 555-0002
1 EMAIL desk@@example.com
1 EMAIL records@@example.com
1 FAX 555-0003
1 WWW https://example.com
1 WWW https://archive.example.com
`
	input := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n0 @R1@ REPO\n1 NAME County Archive\n" + contacts + "0 @I1@ INDI\n1 NAME Ann /Doe/\n0 TRLR\n"
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(input)}); err != nil {
		t.Fatalf("import: %v", err)
	}

	repos, _, err := readStore.ListRepositories(ctx, repository.ListOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var want domain.Address
	want.SetContacts([]string{"555-0001", "555-0002"}, []string{"desk@example.com", "records@example.com"},
		[]string{"555-0003"}, []string{"https://example.com", "https://archive.example.com"})
	if len(repos) != 1 || !repos[0].Address.Equal(&want) {
		t.Fatalf("repositories = %+v, want one with address %+v", repos, want)
	}

	var buf bytes.Buffer
	if _, err := gedcom.NewExporter(readStore).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: gcgedcom.Version551}); err != nil {
		t.Fatalf("export: %v", err)
	}
	if !strings.Contains(buf.String(), contacts) {
		t.Errorf("export lacks the contacts %q:\n%s", contacts, buf.String())
	}
}

// TestExport_TargetVersion verifies that ExportOptions.TargetVersion selects the
// emitted GEDCOM version and that an explicit choice always wins over the
// auto-upgrade rule (issue #189).
func TestExport_TargetVersion(t *testing.T) {
	tests := []struct {
		name        string
		target      gcgedcom.Version
		wantVersion gcgedcom.Version
	}{
		{name: "explicit 5.5", target: gcgedcom.Version55, wantVersion: gcgedcom.Version55},
		{name: "explicit 5.5.1", target: gcgedcom.Version551, wantVersion: gcgedcom.Version551},
		{name: "explicit 7.0", target: gcgedcom.Version70, wantVersion: gcgedcom.Version70},
		{name: "default auto-selects 5.5", target: "", wantVersion: gcgedcom.Version55},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			readStore := memory.NewReadModelStore()
			setupExportTestData(t, readStore)

			exporter := gedcom.NewExporter(readStore)
			buf := &bytes.Buffer{}
			result, err := exporter.ExportWithOptions(context.Background(), buf, gedcom.ExportOptions{TargetVersion: tt.target})
			if err != nil {
				t.Fatal(err)
			}

			if result.Version != tt.wantVersion {
				t.Errorf("result.Version = %q, want %q", result.Version, tt.wantVersion)
			}
			wantTag := "2 VERS " + tt.wantVersion.String() + "\n"
			if !strings.Contains(buf.String(), wantTag) {
				t.Errorf("output should contain %q; got:\n%s", wantTag, buf.String())
			}
		})
	}
}

// TestExport_TargetVersionOverridesAutoUpgrade verifies that an explicit older
// target version wins even when the data contains 7.0-only structures, i.e. the
// caller can force a downgrade (data-loss reporting is deferred to a later phase).
func TestExport_TargetVersionOverridesAutoUpgrade(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	personID := uuid.New()
	associateID := uuid.New()
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID: personID, GivenName: "Alice", Surname: "Smith", FullName: "Alice Smith", Gender: domain.GenderFemale,
	})
	readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID: associateID, GivenName: "Bob", Surname: "Jones", FullName: "Bob Jones", Gender: domain.GenderMale,
	})
	// A PHRASE is a 7.0-only structure that would normally auto-upgrade to 7.0.
	readStore.SaveAssociation(ctx, domain.MainBranchID, &repository.AssociationReadModel{
		ID: uuid.New(), PersonID: personID, AssociateID: associateID,
		Role: domain.RoleGodparent, Phrase: "Lifelong family friend", Version: 1,
	})

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.ExportWithOptions(ctx, buf, gedcom.ExportOptions{TargetVersion: gcgedcom.Version55})
	if err != nil {
		t.Fatal(err)
	}

	if result.Version != gcgedcom.Version55 {
		t.Errorf("explicit 5.5 should win over auto-upgrade; result.Version = %q", result.Version)
	}
	if !strings.Contains(buf.String(), "2 VERS 5.5\n") {
		t.Errorf("output should emit 5.5 despite 7.0-only data; got:\n%s", buf.String())
	}
}

func TestExport_ExternalIDs(t *testing.T) {
	// A person carrying GEDCOM 7.0 external identifiers must export each as an
	// `EXID <value>` / `TYPE <uri>` structure on the individual, which also
	// upgrades the export to GEDCOM 7.0.
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	person := &repository.PersonReadModel{
		ID:        uuid.New(),
		GivenName: "Test",
		Surname:   "Person",
		FullName:  "Test Person",
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatal(err)
	}
	if err := readStore.ReplacePersonExternalIDs(ctx, domain.MainBranchID, person.ID, []repository.PersonExternalIDReadModel{
		{Value: "KWCJ-QN7", Type: "http://www.familysearch.org/ark"},
		{Value: "12345", Type: "https://www.findagrave.com/"},
	}); err != nil {
		t.Fatal(err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	if _, err := exporter.Export(ctx, buf); err != nil {
		t.Fatal(err)
	}

	output := buf.String()
	// EXID presence is a 7.0-only structure, so the export must be GEDCOM 7.0.
	if !strings.Contains(output, "2 VERS 7.0") {
		t.Errorf("EXID data should upgrade export to GEDCOM 7.0; got:\n%s", output)
	}
	for _, want := range []string{
		"1 EXID KWCJ-QN7",
		"2 TYPE http://www.familysearch.org/ark",
		"1 EXID 12345",
		"2 TYPE https://www.findagrave.com/",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("export should contain %q; got:\n%s", want, output)
		}
	}
}

func TestExternalIDs_RoundTrip(t *testing.T) {
	// External identifiers on an individual must survive export → re-import
	// unchanged (GEDCOM 7.0 EXID/TYPE).
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	person := &repository.PersonReadModel{
		ID:        uuid.New(),
		GivenName: "Test",
		Surname:   "Person",
		FullName:  "Test Person",
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatal(err)
	}
	want := []repository.PersonExternalIDReadModel{
		{Value: "KWCJ-QN7", Type: "http://www.familysearch.org/ark"},
		{Value: "12345", Type: "https://www.findagrave.com/"},
	}
	if err := readStore.ReplacePersonExternalIDs(ctx, domain.MainBranchID, person.ID, want); err != nil {
		t.Fatal(err)
	}

	buf := &bytes.Buffer{}
	if _, err := gedcom.NewExporter(readStore).Export(ctx, buf); err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	importer := gedcom.NewImporter()
	_, persons, _, _, _, _, _, _, _, _, _, _, _, err := importer.Import(ctx, strings.NewReader(buf.String()))
	if err != nil {
		t.Fatalf("Import failed: %v\n%s", err, buf.String())
	}
	if len(persons) != 1 {
		t.Fatalf("len(persons) = %d, want 1\n%s", len(persons), buf.String())
	}

	got := persons[0].ExternalIDs
	if len(got) != len(want) {
		t.Fatalf("len(ExternalIDs) = %d, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Value != w.Value || got[i].Type != w.Type {
			t.Errorf("ExternalIDs[%d] = {%q, %q}, want {%q, %q}", i, got[i].Value, got[i].Type, w.Value, w.Type)
		}
	}
}

func TestExternalIDs_RoundTrip_FamilySourceRepository(t *testing.T) {
	// External identifiers on Family, Source, and Repository records must export
	// as GEDCOM 7.0 EXID/TYPE structures and survive re-import unchanged, matching
	// the Individual behavior.
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// Two partners so the family exports as a FAM record.
	husbandID, wifeID := uuid.New(), uuid.New()
	if err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{ID: husbandID, GivenName: "John", Surname: "Doe", FullName: "John Doe"}); err != nil {
		t.Fatal(err)
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{ID: wifeID, GivenName: "Jane", Surname: "Doe", FullName: "Jane Doe"}); err != nil {
		t.Fatal(err)
	}

	familyID := uuid.New()
	if err := readStore.SaveFamily(ctx, domain.MainBranchID, &repository.FamilyReadModel{ID: familyID, Partner1ID: &husbandID, Partner2ID: &wifeID, RelationshipType: domain.RelationMarriage}); err != nil {
		t.Fatal(err)
	}
	sourceID := uuid.New()
	if err := readStore.SaveSource(ctx, domain.MainBranchID, &repository.SourceReadModel{ID: sourceID, SourceType: domain.SourceBook, Title: "Test Source"}); err != nil {
		t.Fatal(err)
	}
	repoID := uuid.New()
	if err := readStore.SaveRepository(ctx, &repository.RepositoryReadModel{ID: repoID, Name: "Test Repo"}); err != nil {
		t.Fatal(err)
	}

	// Family carries two identifiers so the round-trip proves Sequence order is
	// preserved through the encode → decode cycle (not just presence).
	famIDs := []repository.FamilyExternalIDReadModel{
		{Value: "FAM-EXID-1", Type: "http://example.com/fam"},
		{Value: "FAM-EXID-2", Type: "http://example.com/fam2"},
	}
	if err := readStore.ReplaceFamilyExternalIDs(ctx, domain.MainBranchID, familyID, famIDs); err != nil {
		t.Fatal(err)
	}
	srcIDs := []repository.SourceExternalIDReadModel{{Value: "SRC-EXID-1", Type: "http://example.com/src"}}
	if err := readStore.ReplaceSourceExternalIDs(ctx, domain.MainBranchID, sourceID, srcIDs); err != nil {
		t.Fatal(err)
	}
	repoIDs := []repository.RepositoryExternalIDReadModel{{Value: "REPO-EXID-1", Type: "http://example.com/repo"}}
	if err := readStore.ReplaceRepositoryExternalIDs(ctx, repoID, repoIDs); err != nil {
		t.Fatal(err)
	}

	buf := &bytes.Buffer{}
	if _, err := gedcom.NewExporter(readStore).Export(ctx, buf); err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	output := buf.String()

	// EXID is a 7.0-only structure; each entity's identifier must be present.
	if !strings.Contains(output, "2 VERS 7.0") {
		t.Errorf("EXID data should upgrade export to GEDCOM 7.0; got:\n%s", output)
	}
	for _, want := range []string{"1 EXID FAM-EXID-1", "1 EXID FAM-EXID-2", "1 EXID SRC-EXID-1", "1 EXID REPO-EXID-1"} {
		if !strings.Contains(output, want) {
			t.Errorf("export should contain %q; got:\n%s", want, output)
		}
	}

	// Re-import and confirm each entity's external IDs round-trip.
	_, _, families, sources, _, repositories, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(ctx, strings.NewReader(output))
	if err != nil {
		t.Fatalf("Import failed: %v\n%s", err, output)
	}

	assertOneExternalID := func(name string, got []domain.ExternalIdentifier, wantValue, wantType string) {
		t.Helper()
		if len(got) != 1 {
			t.Fatalf("%s: len(ExternalIDs) = %d, want 1: %+v", name, len(got), got)
		}
		if got[0].Value != wantValue || got[0].Type != wantType {
			t.Errorf("%s: ExternalIDs[0] = {%q, %q}, want {%q, %q}", name, got[0].Value, got[0].Type, wantValue, wantType)
		}
	}

	if len(families) != 1 {
		t.Fatalf("len(families) = %d, want 1\n%s", len(families), output)
	}
	// Both family identifiers must survive re-import in their original order.
	famGot := families[0].ExternalIDs
	if len(famGot) != 2 {
		t.Fatalf("family: len(ExternalIDs) = %d, want 2: %+v", len(famGot), famGot)
	}
	for i, want := range famIDs {
		if famGot[i].Value != want.Value || famGot[i].Type != want.Type {
			t.Errorf("family: ExternalIDs[%d] = {%q, %q}, want {%q, %q}", i, famGot[i].Value, famGot[i].Type, want.Value, want.Type)
		}
	}

	if len(sources) != 1 {
		t.Fatalf("len(sources) = %d, want 1\n%s", len(sources), output)
	}
	assertOneExternalID("source", sources[0].ExternalIDs, "SRC-EXID-1", "http://example.com/src")

	if len(repositories) != 1 {
		t.Fatalf("len(repositories) = %d, want 1\n%s", len(repositories), output)
	}
	assertOneExternalID("repository", repositories[0].ExternalIDs, "REPO-EXID-1", "http://example.com/repo")
}

func TestExport_SharedNote(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	note := &repository.NoteReadModel{
		ID:       uuid.New(),
		Text:     "<p>Rich text note</p>",
		MIME:     "text/html",
		Language: "en",
		Translations: []domain.NoteTranslation{
			{Text: "Nota en texto plano", MIME: "text/plain", Language: "es"},
		},
	}
	if err := readStore.SaveNote(ctx, domain.MainBranchID, note); err != nil {
		t.Fatalf("SaveNote failed: %v", err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	result, err := exporter.Export(ctx, buf)
	if err != nil {
		t.Fatal(err)
	}

	if result.NotesExported != 1 {
		t.Errorf("NotesExported = %d, want 1", result.NotesExported)
	}

	output := buf.String()
	// A note carrying SNOTE metadata must be emitted as an SNOTE record, which
	// in turn upgrades the export to GEDCOM 7.0.
	if !strings.Contains(output, "2 VERS 7.0") {
		t.Errorf("Output should be GEDCOM 7.0:\n%s", output)
	}
	for _, want := range []string{
		"SNOTE <p>Rich text note</p>",
		"1 MIME text/html",
		"1 LANG en",
		"1 TRAN Nota en texto plano",
		"2 MIME text/plain",
		"2 LANG es",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("Output should contain %q:\n%s", want, output)
		}
	}
}

func TestExport_PlainNoteStaysNote(t *testing.T) {
	// A shared note without any GEDCOM 7.0 metadata must round-trip as a plain
	// NOTE record, not an SNOTE, to preserve GEDCOM 5.5.1 compatibility.
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	note := &repository.NoteReadModel{
		ID:   uuid.New(),
		Text: "A plain shared note",
	}
	if err := readStore.SaveNote(ctx, domain.MainBranchID, note); err != nil {
		t.Fatalf("SaveNote failed: %v", err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	if _, err := exporter.Export(ctx, buf); err != nil {
		t.Fatal(err)
	}

	output := buf.String()
	if !strings.Contains(output, "0 @N1@ NOTE A plain shared note") {
		t.Errorf("Output should contain a plain NOTE record:\n%s", output)
	}
	if strings.Contains(output, "SNOTE") {
		t.Errorf("Plain note must not export as SNOTE:\n%s", output)
	}
}

func TestSharedNote_RoundTrip(t *testing.T) {
	// A shared note with metadata and a translation must survive
	// export → re-import unchanged, including multi-line primary and
	// translation text: the exporter emits CONT continuation lines and
	// gedcom-go's decoder folds them back in (#598, #1711).
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	original := &repository.NoteReadModel{
		ID:       uuid.New(),
		Text:     "<p>Rich text note.</p>\nSecond paragraph.\nThird line.",
		MIME:     "text/html",
		Language: "en",
		Translations: []domain.NoteTranslation{
			{Text: "Nota de texto enriquecido.\nSegunda línea.", MIME: "text/plain", Language: "es"},
		},
	}
	if err := readStore.SaveNote(ctx, domain.MainBranchID, original); err != nil {
		t.Fatalf("SaveNote failed: %v", err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	if _, err := exporter.Export(ctx, buf); err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	importer := gedcom.NewImporter()
	_, _, _, _, _, _, _, _, notes, _, _, _, _, err := importer.Import(ctx, strings.NewReader(buf.String()))
	if err != nil {
		t.Fatalf("Import failed: %v\n%s", err, buf.String())
	}
	if len(notes) != 1 {
		t.Fatalf("len(notes) = %d, want 1\n%s", len(notes), buf.String())
	}

	n := notes[0]
	if n.Text != original.Text {
		t.Errorf("Text = %q, want %q", n.Text, original.Text)
	}
	if n.MIME != original.MIME {
		t.Errorf("MIME = %q, want %q", n.MIME, original.MIME)
	}
	if n.Language != original.Language {
		t.Errorf("Language = %q, want %q", n.Language, original.Language)
	}
	if len(n.Translations) != 1 {
		t.Fatalf("len(Translations) = %d, want 1", len(n.Translations))
	}
	got := n.Translations[0]
	want := original.Translations[0]
	if got.Text != want.Text || got.MIME != want.MIME || got.Language != want.Language {
		t.Errorf("Translation = %+v, want %+v", got, want)
	}
}

func TestSharedNote_MultiLineTranslationImportExportImport(t *testing.T) {
	// A GEDCOM 7.0 shared note whose TRAN text spans a CONT line keeps the
	// whole translation through import → export → import (#1711).
	const data = `0 HEAD
1 GEDC
2 VERS 7.0
0 @N1@ SNOTE Primary text
1 LANG en
1 TRAN Primera línea
2 CONT Segunda línea
2 LANG es
0 @I1@ INDI
1 NAME Ada /Lovelace/
1 SNOTE @N1@
0 TRLR
`
	const want = "Primera línea\nSegunda línea"

	out := importAndExport(t, data)
	if !strings.Contains(out, "CONT Segunda línea") {
		t.Fatalf("export lacks the translation's CONT line:\n%s", out)
	}

	_, _, _, _, _, _, _, _, notes, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(out))
	if err != nil {
		t.Fatalf("re-import: %v\n%s", err, out)
	}
	if len(notes) != 1 || len(notes[0].Translations) != 1 {
		t.Fatalf("notes = %+v, want one note with one translation\n%s", notes, out)
	}
	if got := notes[0].Translations[0]; got.Text != want || got.Language != "es" {
		t.Errorf("translation = %+v, want Text %q, Language %q", got, want, "es")
	}
}

func TestExport_DowngradeReportsDataLoss(t *testing.T) {
	// Exporting 7.0-only data (EXID) to 5.5.1 forces a downgrade conversion,
	// which must be reported in ExportResult.DataLoss. A non-FamilySearch EXID
	// has no faithful 5.x vendor-tag equivalent, so it is dropped and reported
	// (a FamilySearch ARK EXID would instead be mapped to _FSFTID — see
	// TestExport_DowngradeEXIDToVendorTag).
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Test", Surname: "Person", FullName: "Test Person"}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatal(err)
	}
	if err := readStore.ReplacePersonExternalIDs(ctx, domain.MainBranchID, person.ID, []repository.PersonExternalIDReadModel{
		{Value: "12345678", Type: "https://www.findagrave.com"},
	}); err != nil {
		t.Fatal(err)
	}

	buf := &bytes.Buffer{}
	res, err := gedcom.NewExporter(readStore).ExportWithOptions(ctx, buf, gedcom.ExportOptions{TargetVersion: gcgedcom.Version551})
	if err != nil {
		t.Fatal(err)
	}

	if res.Version != gcgedcom.Version551 {
		t.Errorf("Version = %q, want 5.5.1", res.Version)
	}
	if res.SourceVersion != gcgedcom.Version70 {
		t.Errorf("SourceVersion = %q, want 7.0 (data requires 7.0)", res.SourceVersion)
	}
	if len(res.DataLoss) == 0 {
		t.Fatalf("expected data loss downgrading EXID to 5.5.1; got none")
	}
	foundEXID := false
	for _, d := range res.DataLoss {
		if strings.Contains(d.Feature, "EXID") {
			foundEXID = true
			if len(d.AffectedRecords) == 0 {
				t.Errorf("EXID data loss should list affected records; got %+v", d)
			}
		}
	}
	if !foundEXID {
		t.Errorf("data loss should mention EXID; got %+v", res.DataLoss)
	}
	if !strings.Contains(buf.String(), "2 VERS 5.5.1\n") {
		t.Errorf("output should be emitted as 5.5.1; got:\n%s", buf.String())
	}
}

func TestExport_DowngradeEXIDToVendorTag(t *testing.T) {
	// EXID is 7.0-only, but a FamilySearch ARK identifier has a faithful 5.x
	// vendor-tag equivalent (_FSFTID). On a 5.5.1 downgrade it must survive as
	// _FSFTID rather than being dropped as data loss (issue #599, slice c).
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Test", Surname: "Person", FullName: "Test Person"}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatal(err)
	}
	if err := readStore.ReplacePersonExternalIDs(ctx, domain.MainBranchID, person.ID, []repository.PersonExternalIDReadModel{
		{Value: "KWCJ-QN7", Type: "http://www.familysearch.org/ark"},
	}); err != nil {
		t.Fatal(err)
	}

	buf := &bytes.Buffer{}
	res, err := gedcom.NewExporter(readStore).ExportWithOptions(ctx, buf, gedcom.ExportOptions{TargetVersion: gcgedcom.Version551})
	if err != nil {
		t.Fatal(err)
	}

	out := buf.String()
	if !strings.Contains(out, "1 _FSFTID KWCJ-QN7\n") {
		t.Errorf("FamilySearch EXID should be emitted as _FSFTID on 5.5.1 downgrade; got:\n%s", out)
	}
	if strings.Contains(out, "EXID") {
		t.Errorf("EXID (7.0-only) should not appear in 5.5.1 output; got:\n%s", out)
	}
	// The identifier was converted, not lost — it must not be in DataLoss.
	for _, d := range res.DataLoss {
		if strings.Contains(d.Feature, "EXID") {
			t.Errorf("converted FamilySearch EXID must not be reported as data loss; got %+v", res.DataLoss)
		}
	}
}

func TestExport_NoDowngradeNoDataLoss(t *testing.T) {
	// Data with no 7.0-only structures needs no conversion: no data loss, and
	// SourceVersion equals the emitted version.
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Plain", Surname: "Person", FullName: "Plain Person"}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatal(err)
	}

	buf := &bytes.Buffer{}
	res, err := gedcom.NewExporter(readStore).ExportWithOptions(ctx, buf, gedcom.ExportOptions{TargetVersion: gcgedcom.Version551})
	if err != nil {
		t.Fatal(err)
	}

	if len(res.DataLoss) != 0 {
		t.Errorf("plain data should have no data loss; got %+v", res.DataLoss)
	}
	if res.SourceVersion != gcgedcom.Version551 {
		t.Errorf("SourceVersion = %q, want 5.5.1 (no conversion)", res.SourceVersion)
	}
}

func TestPreviewConversion(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Test", Surname: "Person", FullName: "Test Person"}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, person); err != nil {
		t.Fatal(err)
	}
	// Use a non-FamilySearch EXID so the downgrade is genuinely lossy: a
	// FamilySearch ARK would be mapped to _FSFTID and report no loss.
	if err := readStore.ReplacePersonExternalIDs(ctx, domain.MainBranchID, person.ID, []repository.PersonExternalIDReadModel{
		{Value: "12345678", Type: "https://www.findagrave.com"},
	}); err != nil {
		t.Fatal(err)
	}

	exporter := gedcom.NewExporter(readStore)

	// A downgrade preview reports loss without writing a file.
	down, err := exporter.PreviewConversion(ctx, gcgedcom.Version551)
	if err != nil {
		t.Fatal(err)
	}
	if down.SourceVersion != gcgedcom.Version70 || len(down.DataLoss) == 0 {
		t.Errorf("preview 5.5.1: source=%q dataLoss=%d, want source 7.0 with loss", down.SourceVersion, len(down.DataLoss))
	}

	// Previewing at 7.0 keeps everything; no loss.
	up, err := exporter.PreviewConversion(ctx, gcgedcom.Version70)
	if err != nil {
		t.Fatal(err)
	}
	if len(up.DataLoss) != 0 {
		t.Errorf("preview 7.0 should have no data loss; got %+v", up.DataLoss)
	}
}

// TestExport_InlineRepositoryNameRoundTrip verifies that a name-only source
// (inline SOUR.REPO with NAME, no Repository entity) keeps its repository name
// and call number through an export/re-import cycle (issue #546).
func TestExport_InlineRepositoryNameRoundTrip(t *testing.T) {
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	if err := readStore.SaveSource(ctx, domain.MainBranchID, &repository.SourceReadModel{
		ID:             uuid.New(),
		SourceType:     "book",
		Title:          "Parish Register",
		RepositoryName: "Parish Archive",
		CallNumber:     "MS-123",
	}); err != nil {
		t.Fatal(err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	if _, err := exporter.Export(ctx, buf); err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	output := buf.String()
	for _, want := range []string{"1 REPO\n", "2 NAME Parish Archive\n", "2 CALN MS-123\n"} {
		if !strings.Contains(output, want) {
			t.Errorf("Export output missing %q; got:\n%s", want, output)
		}
	}

	// Re-import the export and assert nothing was dropped.
	importer := gedcom.NewImporter()
	_, _, _, sources, _, _, _, _, _, _, _, _, _, err := importer.Import(ctx, strings.NewReader(output))
	if err != nil {
		t.Fatalf("Re-import failed: %v", err)
	}
	if len(sources) != 1 {
		t.Fatalf("len(sources) = %d, want 1", len(sources))
	}
	if sources[0].RepositoryName != "Parish Archive" {
		t.Errorf("Round-trip RepositoryName = %q, want Parish Archive", sources[0].RepositoryName)
	}
	if sources[0].CallNumber != "MS-123" {
		t.Errorf("Round-trip CallNumber = %q, want MS-123", sources[0].CallNumber)
	}
}

func TestExport_ContactOnlyRepositoryHasNoEmptyAddr(t *testing.T) {
	// A repository with contact details but no postal address writes PHON/EMAIL/
	// WWW on the repository itself and no empty ADDR line (gedcom-go v3, #875).
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	if err := readStore.SaveRepository(ctx, &repository.RepositoryReadModel{
		ID:      uuid.New(),
		Name:    "Online Archive",
		Address: &domain.Address{Phone: "555-0100", Email: "help@example.org", Website: "https://example.org"},
	}); err != nil {
		t.Fatal(err)
	}

	buf := &bytes.Buffer{}
	if _, err := gedcom.NewExporter(readStore).Export(ctx, buf); err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	output := buf.String()
	for _, want := range []string{"1 PHON 555-0100\n", "1 EMAIL help@@example.org\n", "1 WWW https://example.org\n"} {
		if !strings.Contains(output, want) {
			t.Errorf("export should contain %q; got:\n%s", want, output)
		}
	}
	if strings.Contains(output, "ADDR") {
		t.Errorf("contact-only repository must not export an ADDR line; got:\n%s", output)
	}
}

func TestExport_InvalidGedcomXrefFallsBack(t *testing.T) {
	// A stored gedcom_xref that is not a valid pointer (a line break from the
	// API, or a space kept from a 5.5.1 import) exports under the generated
	// xref: no encoder failure, no forged line, and every pointer that names
	// the record by its stored xref follows it (#875).
	tests := []struct {
		name     string
		noteXref string
		repoXref string
	}{
		{name: "LF", noteXref: "@N1\n0 _FORGED@", repoXref: "@R1\n0 _FORGED@"},
		{name: "CRLF", noteXref: "@N1\r\n0 _FORGED@", repoXref: "@R1\r\n0 _FORGED@"},
		{name: "space", noteXref: "@N 1@", repoXref: "@R 1@"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			readStore := memory.NewReadModelStore()
			ctx := context.Background()

			if err := readStore.SaveNote(ctx, domain.MainBranchID, &repository.NoteReadModel{
				ID:         uuid.New(),
				Text:       "A shared note",
				GedcomXref: tt.noteXref,
			}); err != nil {
				t.Fatal(err)
			}
			if err := readStore.SaveRepository(ctx, &repository.RepositoryReadModel{
				ID:         uuid.New(),
				Name:       "Some Archive",
				GedcomXref: tt.repoXref,
			}); err != nil {
				t.Fatal(err)
			}
			// References by raw stored xref, as an import keeps them.
			if err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
				ID: uuid.New(), GivenName: "Test", Surname: "Person", Notes: tt.noteXref,
			}); err != nil {
				t.Fatal(err)
			}
			if err := readStore.SaveSource(ctx, domain.MainBranchID, &repository.SourceReadModel{
				ID: uuid.New(), SourceType: "book", Title: "Register", RepositoryName: tt.repoXref,
			}); err != nil {
				t.Fatal(err)
			}

			buf := &bytes.Buffer{}
			if _, err := gedcom.NewExporter(readStore).Export(ctx, buf); err != nil {
				t.Fatalf("Export failed: %v", err)
			}

			output := buf.String()
			for _, want := range []string{
				"0 @N1@ NOTE A shared note\n", "0 @R1@ REPO\n",
				"1 NOTE @N1@\n", "1 REPO @R1@\n",
			} {
				if !strings.Contains(output, want) {
					t.Errorf("export should contain %q; got:\n%s", want, output)
				}
			}
			for _, line := range strings.Split(output, "\n") {
				if strings.HasPrefix(line, "0 _FORGED") {
					t.Errorf("export contains a forged line %q; got:\n%s", line, output)
				}
			}
			if strings.Contains(output, "\r") || strings.Contains(output, tt.noteXref) || strings.Contains(output, tt.repoXref) {
				t.Errorf("export must not contain a CR or a stored invalid xref; got:\n%q", output)
			}

			// The pointers resolve on re-import.
			result, _, _, sources, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(ctx, strings.NewReader(output))
			if err != nil {
				t.Fatalf("Re-import failed: %v", err)
			}
			if _, ok := result.NoteXrefToID["@N1@"]; !ok {
				t.Errorf("re-import has no note @N1@; got %v", result.NoteXrefToID)
			}
			if len(sources) != 1 || sources[0].RepositoryID == nil {
				t.Errorf("re-imported source should link its repository by ID; got %+v", sources)
			}
		})
	}
}

func TestExport_SpacedXrefDowngrade(t *testing.T) {
	// A 5.5.1 import keeps a spaced xref like @N 1@ verbatim. Forcing a 5.5.1
	// export of 7.0-only data (an association PHRASE) runs the strict 7.0
	// re-parse in encodeDowngraded, which rejects a spaced xref; the note must
	// export under its generated xref, with its references following (#875).
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	if err := readStore.SaveNote(ctx, domain.MainBranchID, &repository.NoteReadModel{
		ID: uuid.New(), Text: "A shared note", GedcomXref: "@N 1@",
	}); err != nil {
		t.Fatal(err)
	}
	personID, associateID := uuid.New(), uuid.New()
	for _, p := range []*repository.PersonReadModel{
		{ID: personID, GivenName: "Ann", Surname: "Smith", Notes: "@N 1@"},
		{ID: associateID, GivenName: "Bob", Surname: "Jones"},
	} {
		if err := readStore.SavePerson(ctx, domain.MainBranchID, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := readStore.SaveAssociation(ctx, domain.MainBranchID, &repository.AssociationReadModel{
		ID: uuid.New(), PersonID: personID, AssociateID: associateID,
		Role: domain.RoleGodparent, Phrase: "Family friend", Notes: "@N 1@", Version: 1,
	}); err != nil {
		t.Fatal(err)
	}

	exporter := gedcom.NewExporter(readStore)
	buf := &bytes.Buffer{}
	res, err := exporter.ExportWithOptions(ctx, buf, gedcom.ExportOptions{TargetVersion: gcgedcom.Version551})
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	if res.SourceVersion != gcgedcom.Version70 {
		t.Errorf("SourceVersion = %q, want 7.0 (the downgrade path)", res.SourceVersion)
	}

	output := buf.String()
	for _, want := range []string{"2 VERS 5.5.1\n", "0 @N1@ NOTE A shared note\n", "1 NOTE @N1@\n", "2 NOTE @N1@\n"} {
		if !strings.Contains(output, want) {
			t.Errorf("export should contain %q; got:\n%s", want, output)
		}
	}
	if strings.Contains(output, "@N 1@") {
		t.Errorf("export must not contain the spaced xref; got:\n%s", output)
	}

	result, _, _, _, _, _, _, _, _, _, assocs, _, _, err := gedcom.NewImporter().Import(ctx, strings.NewReader(output))
	if err != nil {
		t.Fatalf("Re-import failed: %v", err)
	}
	if _, ok := result.NoteXrefToID["@N1@"]; !ok {
		t.Errorf("re-import has no note @N1@; got %v", result.NoteXrefToID)
	}
	if len(assocs) != 1 || assocs[0].Notes != "@N1@" {
		t.Errorf("re-imported association notes = %+v, want @N1@", assocs)
	}

	if _, err := exporter.PreviewConversion(ctx, gcgedcom.Version551); err != nil {
		t.Errorf("PreviewConversion failed: %v", err)
	}
}

func TestExport_SpacedXrefMultipleNotePointers(t *testing.T) {
	// The importer joins a record's NOTE values with "\n\n", so a 5.5.1 person
	// with two spaced note pointers stores "@N 1@\n\n@N 2@". Both notes export
	// under generated xrefs, so both pointers must follow them (#875).
	readStore := memory.NewReadModelStore()
	ctx := context.Background()
	for i, xref := range []string{"@N 1@", "@N 2@"} {
		if err := readStore.SaveNote(ctx, domain.MainBranchID, &repository.NoteReadModel{
			ID: uuid.New(), Text: "Note " + strconv.Itoa(i+1), GedcomXref: xref,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID: uuid.New(), GivenName: "Ann", Surname: "Smith", Notes: "@N 1@\n\n@N 2@",
	}); err != nil {
		t.Fatal(err)
	}

	for _, version := range []gcgedcom.Version{gcgedcom.Version551, gcgedcom.Version70} {
		t.Run(string(version), func(t *testing.T) {
			buf := &bytes.Buffer{}
			if _, err := gedcom.NewExporter(readStore).ExportWithOptions(ctx, buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
				t.Fatalf("Export failed: %v", err)
			}
			output := buf.String()
			if strings.Contains(output, "@N 1@") || strings.Contains(output, "@N 2@") {
				t.Errorf("export must not point at a spaced xref; got:\n%s", output)
			}
			xrefs := map[string]bool{}
			for _, line := range strings.Split(output, "\n") {
				if strings.HasPrefix(line, "0 @N") {
					xrefs[strings.Fields(line)[1]] = true
				}
			}
			if len(xrefs) != 2 {
				t.Fatalf("export should hold two note records; got:\n%s", output)
			}
			// The person writes one NOTE pointer per note (#1201), each now
			// naming an exported note record.
			var refs []string
			for _, line := range strings.Split(output, "\n") {
				if v, ok := strings.CutPrefix(line, "1 "+notePointerTag(version)+" "); ok {
					refs = append(refs, v)
				}
			}
			if len(refs) != 2 || refs[0] == refs[1] || !xrefs[refs[0]] || !xrefs[refs[1]] {
				t.Errorf("person note pointers = %q, want the two exported note xrefs %v; got:\n%s", refs, xrefs, output)
			}
		})
	}
}

func TestExport_RepositoryNameWithLineBreak(t *testing.T) {
	// A pointer-shaped RepositoryName with a line break is not a valid xref,
	// so it exports as an inline repository name rather than failing (#875).
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	if err := readStore.SaveSource(ctx, domain.MainBranchID, &repository.SourceReadModel{
		ID: uuid.New(), SourceType: "book", Title: "Register", RepositoryName: "@R1\n0 _FORGED@",
	}); err != nil {
		t.Fatal(err)
	}

	buf := &bytes.Buffer{}
	if _, err := gedcom.NewExporter(readStore).Export(ctx, buf); err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	output := buf.String()
	if strings.Contains(output, "1 REPO @") {
		t.Errorf("RepositoryName must not become a REPO pointer; got:\n%s", output)
	}
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "0 _FORGED") {
			t.Errorf("export contains a forged line %q; got:\n%s", line, output)
		}
	}
}

func TestAssociationNotes_RoundTrip(t *testing.T) {
	// Association Notes holds NOTE pointers and inline text in one string,
	// one value per line. The exporter sends each valid pointer line to
	// NoteXRefs and the remaining text to InlineNotes; the v3 encoder writes
	// both lists as NOTE lines, and the importer keeps the values verbatim
	// (#875, #1178).
	tests := []struct {
		name      string
		notes     string
		wantLines []string
		wantNotes string // re-imported Notes; empty means notes
	}{
		{name: "pointer", notes: "@N1@", wantLines: []string{"2 NOTE @N1@\n"}},
		{name: "inline", notes: "Met at church", wantLines: []string{"2 NOTE Met at church\n"}},
		// Not a valid pointer, so it is inline text, whose @ a 5.x export
		// doubles (gedcom-go v3.6.0); the import reads it back as the text
		// "@N 1@", stored escaped so that it is no pointer (#1926).
		{name: "spaced", notes: "@N 1@", wantLines: []string{"2 NOTE @@N 1@@\n"}, wantNotes: "@@N 1@"},
		{name: "text like a pointer", notes: "@N1@\n@@N1@", wantLines: []string{"2 NOTE @N1@\n", "2 NOTE @@N1@@\n"}},
		{name: "mixed", notes: "@N1@\nsee baptism", wantLines: []string{"2 NOTE @N1@\n", "2 NOTE see baptism\n"}},
		{name: "multiline inline", notes: "Met at church\nin 1850", wantLines: []string{"2 NOTE Met at church\n", "3 CONT in 1850\n"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			readStore := memory.NewReadModelStore()
			ctx := context.Background()

			personID, associateID := uuid.New(), uuid.New()
			for _, p := range []*repository.PersonReadModel{
				{ID: personID, GivenName: "Ann", Surname: "Smith"},
				{ID: associateID, GivenName: "Bob", Surname: "Jones"},
			} {
				if err := readStore.SavePerson(ctx, domain.MainBranchID, p); err != nil {
					t.Fatal(err)
				}
			}
			// The note @N1@ points at; a pointer to no note is dropped (#1353).
			if err := readStore.SaveNote(ctx, domain.MainBranchID, &repository.NoteReadModel{
				ID: uuid.New(), Text: "Baptism", GedcomXref: "@N1@",
			}); err != nil {
				t.Fatal(err)
			}
			if err := readStore.SaveAssociation(ctx, domain.MainBranchID, &repository.AssociationReadModel{
				ID: uuid.New(), PersonID: personID, AssociateID: associateID,
				Role: domain.RoleWitness, Notes: tt.notes, Version: 1,
			}); err != nil {
				t.Fatal(err)
			}

			buf := &bytes.Buffer{}
			if _, err := gedcom.NewExporter(readStore).Export(ctx, buf); err != nil {
				t.Fatalf("Export failed: %v", err)
			}
			output := buf.String()
			for _, want := range tt.wantLines {
				if !strings.Contains(output, want) {
					t.Errorf("export should contain %q; got:\n%s", want, output)
				}
			}

			_, _, _, _, _, _, _, _, _, _, assocs, _, _, err := gedcom.NewImporter().Import(ctx, strings.NewReader(output))
			if err != nil {
				t.Fatalf("Re-import failed: %v", err)
			}
			if len(assocs) != 1 {
				t.Fatalf("len(assocs) = %d, want 1", len(assocs))
			}
			want := tt.wantNotes
			if want == "" {
				want = tt.notes
			}
			if assocs[0].Notes != want {
				t.Errorf("re-imported Notes = %q, want %q", assocs[0].Notes, want)
			}
		})
	}
}

func TestMultilineSourceFields_RoundTrip(t *testing.T) {
	// gedcom-go v3.3.0 folds CONT lines under a source's TITL/AUTH/PUBL and a
	// citation's PAGE into the value with "\n" (gedcom-go#442). my-family keeps
	// the multi-line value on import, and the export writes it back as CONT
	// lines (#875).
	gedcomInput := `0 HEAD
1 GEDC
2 VERS 5.5.1
1 CHAR UTF-8
0 @S1@ SOUR
1 TITL Parish Register
2 CONT Baptisms 1850-1860
1 AUTH Rev. John Smith
2 CONT Curate
1 PUBL Diocesan Press
2 CONT London, 1900
0 @I1@ INDI
1 NAME Test /Person/
1 BIRT
2 DATE 1850
2 SOUR @S1@
3 PAGE Folio 12
4 CONT Entry 34
0 TRLR
`
	ctx := context.Background()

	_, persons, _, sources, citations, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(ctx, strings.NewReader(gedcomInput))
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if len(persons) != 1 || len(sources) != 1 || len(citations) != 1 {
		t.Fatalf("got %d persons, %d sources, %d citations; want 1 each", len(persons), len(sources), len(citations))
	}

	src := sources[0]
	for _, c := range []struct{ field, got, want string }{
		{"Title", src.Title, "Parish Register\nBaptisms 1850-1860"},
		{"Author", src.Author, "Rev. John Smith\nCurate"},
		{"Publisher", src.Publisher, "Diocesan Press\nLondon, 1900"},
		{"Page", citations[0].Page, "Folio 12\nEntry 34"},
	} {
		if c.got != c.want {
			t.Errorf("imported %s = %q, want %q", c.field, c.got, c.want)
		}
	}

	readStore := memory.NewReadModelStore()
	if err := readStore.SaveSource(ctx, domain.MainBranchID, &repository.SourceReadModel{
		ID:         src.ID,
		SourceType: domain.SourceType(src.SourceType),
		Title:      src.Title,
		Author:     src.Author,
		Publisher:  src.Publisher,
		GedcomXref: src.GedcomXref,
	}); err != nil {
		t.Fatal(err)
	}
	p := persons[0]
	if err := readStore.SavePerson(ctx, domain.MainBranchID, &repository.PersonReadModel{
		ID: p.ID, GivenName: p.GivenName, Surname: p.Surname, FullName: p.GivenName + " " + p.Surname, BirthDateRaw: "1850",
	}); err != nil {
		t.Fatal(err)
	}
	if err := readStore.SaveCitation(ctx, domain.MainBranchID, &repository.CitationReadModel{
		ID:          citations[0].ID,
		SourceID:    src.ID,
		FactType:    domain.FactPersonBirth,
		FactOwnerID: p.ID,
		Page:        citations[0].Page,
	}); err != nil {
		t.Fatal(err)
	}

	buf := &bytes.Buffer{}
	if _, err := gedcom.NewExporter(readStore).Export(ctx, buf); err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	output := buf.String()
	for _, want := range []string{
		"1 TITL Parish Register\n2 CONT Baptisms 1850-1860\n",
		"1 AUTH Rev. John Smith\n2 CONT Curate\n",
		"1 PUBL Diocesan Press\n2 CONT London, 1900\n",
		"3 PAGE Folio 12\n4 CONT Entry 34\n",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("export should contain %q; got:\n%s", want, output)
		}
	}
}
