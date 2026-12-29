package gedcom_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
)

// voidAssociationsGedcom has an ASSO @VOID@ on an individual, under its
// baptism, and under a family's MARR and DIV (#2121).
const voidAssociationsGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 BAPM
2 DATE 7 JAN 1900
2 ASSO @VOID@
3 PHRASE Mary Godmother
3 ROLE GODP
3 SOUR @S1@
4 PAGE Folio 3
3 NOTE Signed with a mark
1 ASSO @VOID@
2 PHRASE Sam Neighbor
2 ROLE NGHBR
2 SOUR @S1@
3 PAGE Census
2 NOTE Lived next door
1 FAMS @F1@
0 @F1@ FAM
1 HUSB @I1@
1 MARR
2 DATE 1 JUN 1920
2 ASSO @VOID@
3 PHRASE Jane Example
3 ROLE OFFICIATOR
3 SOUR @S1@
4 PAGE Certificate
3 NOTE The officiant.
1 DIV
2 DATE 1950
2 ASSO @VOID@
3 PHRASE Lee Clerk
3 ROLE CLERGY
3 SOUR @S1@
4 PAGE Decree
3 NOTE Sealed it
0 @S1@ SOUR
1 TITL Parish register
0 TRLR
`

// TestRoundTrip_VoidAssociations checks that an ASSO whose associate has no
// record is stored with its phrase, role, note and citation, and written back
// where it was, through two round trips (#2121).
func TestRoundTrip_VoidAssociations(t *testing.T) {
	wants := []struct {
		factType                 domain.FactType
		phrase, role, note, page string
		exported                 string
	}{
		{"", "Sam Neighbor", "nghbr", "Lived next door", "Census",
			"1 ASSO @VOID@\n2 PHRASE Sam Neighbor\n2 ROLE NGHBR\n2 SOUR @S1@\n3 PAGE Census\n2 NOTE Lived next door\n"},
		{domain.FactPersonBaptism, "Mary Godmother", domain.RoleGodparent, "Signed with a mark", "Folio 3",
			"1 BAPM\n2 DATE 7 JAN 1900\n2 ASSO @VOID@\n3 PHRASE Mary Godmother\n3 ROLE GODP\n3 SOUR @S1@\n4 PAGE Folio 3\n3 NOTE Signed with a mark\n"},
		{domain.FactFamilyMarriage, "Jane Example", "officiator", "The officiant.", "Certificate",
			"1 MARR\n2 DATE 1 JUN 1920\n2 ASSO @VOID@\n3 PHRASE Jane Example\n3 ROLE OFFICIATOR\n3 SOUR @S1@\n4 PAGE Certificate\n3 NOTE The officiant.\n"},
		{domain.FactFamilyDivorce, "Lee Clerk", "clergy", "Sealed it", "Decree",
			"1 DIV\n2 DATE 1950\n2 ASSO @VOID@\n3 PHRASE Lee Clerk\n3 ROLE CLERGY\n3 SOUR @S1@\n4 PAGE Decree\n3 NOTE Sealed it\n"},
	}
	ctx := context.Background()
	input := voidAssociationsGedcom
	for _, stage := range []string{"first import", "import of the export"} {
		// "" is the default version, which the PHRASE makes 7.0.
		result, out, rs := importAndExportStore(t, input, "")
		if len(result.Warnings) != 0 {
			t.Errorf("%s: warnings %q, want none", stage, result.Warnings)
		}
		for _, nk := range result.NotKept {
			if strings.Contains(nk.Path, "ASSO") {
				t.Errorf("%s: not_kept lists %+v", stage, nk)
			}
		}
		stored, _, err := rs.ListAssociations(ctx, repository.ListOptions{Limit: 100})
		if err != nil || len(stored) != len(wants) {
			t.Fatalf("%s: %d associations, %v; want %d", stage, len(stored), err, len(wants))
		}
		byFact := map[domain.FactType]repository.AssociationReadModel{}
		for _, a := range stored {
			byFact[a.FactType] = a
		}
		out = strings.ReplaceAll(out, "\r\n", "\n")
		for _, want := range wants {
			a := byFact[want.factType]
			if a.AssociateID != uuid.Nil || a.AssociateName != "" || a.Phrase != want.phrase || a.Role != want.role || a.Notes != want.note {
				t.Errorf("%s: %q association = %+v, want %+v", stage, want.factType, a, want)
			}
			factType, owner := a.CitedAs()
			citations, err := rs.GetCitationsForFactInstance(ctx, domain.MainBranchID, factType, owner, a.ID)
			if err != nil || len(citations) != 1 || citations[0].Page != want.page {
				t.Errorf("%s: %q citations = %+v, %v; want page %q", stage, want.factType, citations, err, want.page)
			}
			if !strings.Contains(out, want.exported) {
				t.Errorf("%s: export lacks %q:\n%s", stage, want.exported, out)
			}
		}
		validate70(t, out)
		input = out
	}
}

// TestVoidAssociation_NoPhrase checks that an ASSO @VOID@ with no PHRASE keeps
// its role and note and makes the default export 7.0, and that a 5.5.1
// export, which has no null pointer, reports leaving it out (#2121).
func TestVoidAssociation_NoPhrase(t *testing.T) {
	const asso = "1 ASSO @VOID@\n2 ROLE GODP\n2 NOTE Name illegible\n"
	const input = "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME John /Example/\n" + asso + "0 TRLR\n"
	result, out, rs := importAndExportStore(t, input, "")
	if len(result.Warnings) != 0 {
		t.Errorf("warnings %q, want none", result.Warnings)
	}
	if out = strings.ReplaceAll(out, "\r\n", "\n"); !strings.Contains(out, "2 VERS 7.0\n") || !strings.Contains(out, asso) {
		t.Errorf("default export is not 7.0 with %q:\n%s", asso, out)
	}

	var buf bytes.Buffer
	exported, err := gedcom.NewExporter(rs).ExportWithOptions(context.Background(), &buf, gedcom.ExportOptions{TargetVersion: gedcomgo.Version551})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), gedcom.NullPointer) || exported.AssociationsExported != 0 || len(exported.DataLoss) == 0 {
		t.Errorf("5.5.1 export: %d associations, data loss %+v, want it left out and reported:\n%s", exported.AssociationsExported, exported.DataLoss, buf.String())
	}
}

// TestImport_MissingAssociateWarns checks that an ASSO to an individual the
// file lacks is still skipped with a warning.
func TestImport_MissingAssociateWarns(t *testing.T) {
	input := strings.Replace(voidAssociationsGedcom, "2 ASSO @VOID@\n3 PHRASE Jane", "2 ASSO @I9@\n3 PHRASE Jane", 1)
	result, _, rs := importAndExportStore(t, input, "")
	const want = "Family @F1@: association references unknown individual @I9@, skipping"
	if !strings.Contains(strings.Join(result.Warnings, "\n"), want) {
		t.Errorf("warnings %q, want %q", result.Warnings, want)
	}
	if _, total, err := rs.ListAssociations(context.Background(), repository.ListOptions{Limit: 100}); err != nil || total != 3 {
		t.Errorf("%d associations, %v; want the other 3", total, err)
	}
}
