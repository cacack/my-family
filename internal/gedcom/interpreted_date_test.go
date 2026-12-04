package gedcom_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	gcgedcom "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// GEDCOM 7.0 has no INT date: it writes the date as the DATE value and the
// prose it was read from as a PHRASE beneath. Import reads that pair as an
// interpreted date, and export writes an interpreted date that way at 7.0.
func TestImport_DatePhraseReadsAsInterpretedDate(t *testing.T) {
	tests := []struct {
		name    string
		version string
		deat    string // the DEAT's lines beneath "1 DEAT"
		want    string // the person record's death date
	}{
		{name: "7.0 date with a phrase", version: "7.0", deat: "2 DATE 1750\n3 PHRASE about seventeen fifty\n", want: "INT 1750 (about seventeen fifty)"},
		{name: "7.0 qualified date with a phrase", version: "7.0", deat: "2 DATE ABT 1750\n3 PHRASE around then\n", want: "ABT 1750 (around then)"},
		{name: "7.0 date without a phrase", version: "7.0", deat: "2 DATE 1750\n", want: "1750"},
		{name: "7.0 empty date with a phrase", version: "7.0", deat: "2 DATE\n3 PHRASE unknown\n", want: "(unknown)"},
		{name: "5.5.1 INT date", version: "5.5.1", deat: "2 DATE INT 1750 (about seventeen fifty)\n", want: "INT 1750 (about seventeen fifty)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := "0 HEAD\n1 GEDC\n2 VERS " + tt.version + "\n0 @I1@ INDI\n1 NAME A /B/\n1 DEAT\n" + tt.deat +
				"1 RESI\n" + tt.deat + "0 TRLR\n"
			_, persons, _, _, _, _, events, _, _, _, _, _, _, err := gedcom.NewImporter().Import(context.Background(), strings.NewReader(data))
			if err != nil {
				t.Fatalf("Import: %v", err)
			}
			if len(persons) != 1 {
				t.Fatalf("persons = %d, want 1", len(persons))
			}
			if got := persons[0].DeathDate; got != tt.want {
				t.Errorf("DeathDate = %q, want %q", got, tt.want)
			}
			if len(events) != 1 || events[0].Date != tt.want {
				t.Errorf("life events = %+v, want one dated %q", events, tt.want)
			}
		})
	}
}

func TestExport_InterpretedDateWritesPhraseAt70(t *testing.T) {
	const interpreted = "INT 1750 (about seventeen fifty)"
	tests := []struct {
		version string
		want    string
	}{
		{version: "7.0", want: "2 DATE 1750\n3 PHRASE about seventeen fifty\n"},
		{version: "5.5.1", want: "2 DATE " + interpreted + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			ctx := context.Background()
			rs := memory.NewReadModelStore()
			person := &repository.PersonReadModel{ID: uuid.New(), GivenName: "A", Surname: "B", DeathDateRaw: interpreted, Version: 1}
			if err := rs.SavePerson(ctx, domain.MainBranchID, person); err != nil {
				t.Fatalf("SavePerson: %v", err)
			}
			event := &repository.EventReadModel{ID: uuid.New(), OwnerType: "person", OwnerID: person.ID, FactType: domain.FactPersonResidence, DateRaw: interpreted}
			if err := rs.SaveEvent(ctx, domain.MainBranchID, event); err != nil {
				t.Fatalf("SaveEvent: %v", err)
			}

			var buf bytes.Buffer
			if _, err := gedcom.NewExporter(rs).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: gcgedcom.Version(tt.version)}); err != nil {
				t.Fatalf("Export: %v", err)
			}
			out := buf.String()
			for _, owner := range []string{"1 DEAT\n", "1 RESI\n"} {
				if !strings.Contains(out, owner+tt.want) {
					t.Errorf("export lacks %q:\n%s", owner+tt.want, out)
				}
			}

			_, persons, _, _, _, _, _, _, _, _, _, _, _, err := gedcom.NewImporter().Import(ctx, &buf)
			if err != nil {
				t.Fatalf("re-import: %v", err)
			}
			if len(persons) != 1 || persons[0].DeathDate != interpreted {
				t.Errorf("re-imported death date = %+v, want %q", persons, interpreted)
			}
		})
	}
}
