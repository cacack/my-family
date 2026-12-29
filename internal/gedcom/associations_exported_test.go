package gedcom_test

import (
	"bytes"
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// associationLine matches an ASSO structure at any level.
var associationLine = regexp.MustCompile(`(?m)^\d+ ASSO `)

// TestExport_FamilyAssociationOfUnwrittenEvent checks that a family
// association whose event is not written goes on the FAM record with its
// citation, or is reported as data loss in a 5.5.1 export, and that
// AssociationsExported counts the ASSO structures written (#2000).
func TestExport_FamilyAssociationOfUnwrittenEvent(t *testing.T) {
	const onRecord = "\n1 ASSO @I2@\n2 ROLE WITN\n2 SOUR @S1@\n3 PAGE Entry 12\n"
	const underDivorce = "\n1 DIV\n2 DATE 1950\n2 ASSO @I2@\n3 ROLE OFFICIATOR\n"
	tests := []struct {
		name string
		// event is the FactType of the association's event, saved in the read
		// model unless missing.
		event    domain.FactType
		missing  bool
		version  gedcomgo.Version // "" for the default
		want     []string
		wantLoss bool
	}{
		{name: "event deleted", event: domain.FactFamilyEngagement, missing: true, want: []string{onRecord, underDivorce}},
		{name: "event type with no tag", event: "family_unknown", want: []string{onRecord, underDivorce}},
		{name: "event deleted, 5.5.1", event: domain.FactFamilyEngagement, missing: true, version: gedcomgo.Version551, wantLoss: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			rs := memory.NewReadModelStore()
			main := domain.MainBranchID
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}

			partnerID, witnessID, familyID := uuid.New(), uuid.New(), uuid.New()
			must(rs.SavePerson(ctx, main, &repository.PersonReadModel{ID: partnerID, GivenName: "Ann", Surname: "Lee", FullName: "Ann Lee", GedcomXref: "@I1@"}))
			must(rs.SavePerson(ctx, main, &repository.PersonReadModel{ID: witnessID, GivenName: "Bo", Surname: "Ray", FullName: "Bo Ray", GedcomXref: "@I2@"}))
			must(rs.SaveFamily(ctx, main, &repository.FamilyReadModel{ID: familyID, Partner1ID: &partnerID, GedcomXref: "@F1@"}))
			sourceID := uuid.New()
			must(rs.SaveSource(ctx, main, &repository.SourceReadModel{ID: sourceID, SourceType: "book", Title: "Register", GedcomXref: "@S1@"}))

			divorceID, eventID := uuid.New(), uuid.New()
			must(rs.SaveEvent(ctx, main, &repository.EventReadModel{ID: divorceID, OwnerType: "family", OwnerID: familyID, FactType: domain.FactFamilyDivorce, DateRaw: "1950"}))
			if !tt.missing {
				must(rs.SaveEvent(ctx, main, &repository.EventReadModel{ID: eventID, OwnerType: "family", OwnerID: familyID, FactType: tt.event, DateRaw: "1920"}))
			}

			associate := func(factType domain.FactType, factID, associateID uuid.UUID, role string) uuid.UUID {
				id := uuid.New()
				must(rs.SaveAssociation(ctx, main, &repository.AssociationReadModel{ID: id, FamilyID: &familyID, FactType: factType, FactID: &factID, AssociateID: associateID, Role: role}))
				return id
			}
			associate(domain.FactFamilyDivorce, divorceID, witnessID, "officiator")
			associate(domain.FactFamilyDivorce, divorceID, uuid.New(), "clergy") // its associate is not exported
			leftID := associate(tt.event, eventID, witnessID, domain.RoleWitness)
			must(rs.SaveCitation(ctx, main, &repository.CitationReadModel{ID: uuid.New(), SourceID: sourceID, FactType: domain.FactFamilyAssociation, FactOwnerID: familyID, FactID: &leftID, Page: "Entry 12", Version: 1}))

			var buf bytes.Buffer
			result, err := gedcom.NewExporter(rs).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: tt.version})
			must(err)
			out := strings.ReplaceAll(buf.String(), "\r\n", "\n")
			for _, want := range tt.want {
				if !strings.Contains(out, want) {
					t.Errorf("export lacks %q:\n%s", want, out)
				}
			}
			written := len(associationLine.FindAllString(out, -1))
			if written != len(tt.want) {
				t.Errorf("%d ASSO written, want %d:\n%s", written, len(tt.want), out)
			}
			if result.AssociationsExported != written {
				t.Errorf("AssociationsExported = %d, want the %d written", result.AssociationsExported, written)
			}
			wantCitations := 1
			if tt.wantLoss {
				wantCitations = 0 // dropped with its ASSO
			}
			if cited := len(sourceCitationLine.FindAllString(out, -1)); cited != wantCitations || result.CitationsExported != wantCitations {
				t.Errorf("%d citations written, CitationsExported = %d, want %d", cited, result.CitationsExported, wantCitations)
			}
			if !tt.wantLoss {
				validate70(t, out)
				return
			}
			reported := false
			for _, loss := range result.DataLoss {
				reported = reported || strings.Contains(loss.Feature+loss.Reason+strings.Join(loss.AffectedRecords, " "), "ASSO")
			}
			if !reported {
				t.Errorf("data loss %+v does not name the ASSO", result.DataLoss)
			}
		})
	}
}

// TestExport_CountsAfterDowngrade checks that a 5.5.1 export counts only the
// ASSO it keeps, the one on the INDI record, and the citations it keeps, and
// that neither version counts the lines of a vendor extension (#2000).
func TestExport_CountsAfterDowngrade(t *testing.T) {
	const extension = "1 _VEND\n2 ASSO @I2@\n2 SOUR @S1@\n"
	input := strings.Replace(personEventAssociationsGedcom, "1 FAMS @F1@\n", "1 FAMS @F1@\n"+extension, 1)
	_, _, rs := importAndExportStore(t, input, gedcomgo.Version70)
	for version, want := range map[gedcomgo.Version]struct{ associations, citations int }{
		gedcomgo.Version70:  {6, 2},
		gedcomgo.Version551: {1, 1},
	} {
		var buf bytes.Buffer
		result, err := gedcom.NewExporter(rs).ExportWithOptions(context.Background(), &buf, gedcom.ExportOptions{TargetVersion: version})
		if err != nil {
			t.Fatal(err)
		}
		out := strings.ReplaceAll(buf.String(), "\r\n", "\n")
		if !strings.Contains(out, extension) {
			t.Fatalf("precondition: %s export lacks the extension:\n%s", version, out)
		}
		out = strings.Replace(out, extension, "", 1)
		if written := len(associationLine.FindAllString(out, -1)); written != want.associations || result.AssociationsExported != want.associations {
			t.Errorf("%s: %d ASSO written, AssociationsExported = %d, want %d", version, written, result.AssociationsExported, want.associations)
		}
		if written := len(sourceCitationLine.FindAllString(out, -1)); written != want.citations || result.CitationsExported != want.citations {
			t.Errorf("%s: %d citations written, CitationsExported = %d, want %d", version, written, result.CitationsExported, want.citations)
		}
	}
}

// TestImport_FamilyRecordAssociationReported checks that an import, which
// keeps no ASSO on the FAM record, reports it as not kept (#2000).
func TestImport_FamilyRecordAssociationReported(t *testing.T) {
	input := strings.Replace(personEventAssociationsGedcom, "1 DIV\n", "1 ASSO @I2@\n2 ROLE WITN\n1 DIV\n", 1)
	result, _ := importAndExport70(t, input)
	if want := (gedcom.NotKept{Path: "FAM.ASSO", Count: 1}); !slices.Contains(result.NotKept, want) {
		t.Errorf("not_kept = %+v, want it to list %+v", result.NotKept, want)
	}
}
