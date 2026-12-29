package gedcom_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
)

// familyRecordAssociationsGedcom has two ASSO on the FAM record, one to a
// person with no record, beside one under its MARR.
const familyRecordAssociationsGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 FAMS @F1@
0 @I4@ INDI
1 NAME Paul /Witness/
0 @F1@ FAM
1 HUSB @I1@
1 MARR
2 DATE 1 JUN 1920
2 ASSO @I4@
3 ROLE CLERGY
1 ASSO @I4@
2 PHRASE Friend of the family
2 ROLE WITN
2 SOUR @S1@
3 PAGE Entry 12
3 OBJE @O1@
3 NOTE In the margin
2 NOTE Signed the register
1 ASSO @VOID@
2 PHRASE Jane Example
2 ROLE NGHBR
0 @S1@ SOUR
1 TITL Parish register
0 @O1@ OBJE
1 FILE entry.jpg
2 FORM image/jpeg
0 TRLR
`

// TestRoundTrip_FamilyRecordAssociation checks that an ASSO on a FAM record is
// stored for the family with its role, phrase, note and citation and no
// event, draws no warning and no not_kept entry, and is written back on the
// FAM record once, through two round trips (#2330).
func TestRoundTrip_FamilyRecordAssociation(t *testing.T) {
	ctx, main := context.Background(), domain.MainBranchID
	result, first, rs := importAndExportStore(t, familyRecordAssociationsGedcom, gedcomgo.Version70)
	if len(result.Warnings) != 0 {
		t.Errorf("import warnings %q, want none", result.Warnings)
	}
	for _, nk := range result.NotKept {
		if strings.Contains(nk.Path, "ASSO") {
			t.Errorf("not_kept lists %+v", nk)
		}
	}
	if result.AssociationsImported != 3 {
		t.Errorf("AssociationsImported = %d, want 3", result.AssociationsImported)
	}

	families, _, err := rs.ListFamilies(ctx, repository.DefaultListOptions())
	if err != nil || len(families) != 1 {
		t.Fatalf("families = %+v, %v; want 1", families, err)
	}
	familyID := families[0].ID
	stored, err := rs.ListAssociationsForFamily(ctx, main, familyID)
	if err != nil || len(stored) != 3 {
		t.Fatalf("family associations = %+v, %v; want 3", stored, err)
	}
	i := slices.IndexFunc(stored, func(a repository.AssociationReadModel) bool { return a.Role == domain.RoleWitness })
	if i < 0 {
		t.Fatalf("no witness in %+v", stored)
	}
	a := stored[i]
	if a.FamilyID == nil || *a.FamilyID != familyID || a.FactType != "" || a.FactID != nil ||
		a.AssociateName != "Paul Witness" || a.Phrase != "Friend of the family" || a.Notes != "Signed the register" {
		t.Errorf("association = %+v, want the family's own, with its phrase and note and no event", a)
	}
	citations, err := rs.GetCitationsForFact(ctx, main, domain.FactFamilyAssociation, familyID)
	if err != nil || len(citations) != 1 || citations[0].FactID == nil || *citations[0].FactID != a.ID || citations[0].Page != "Entry 12" {
		t.Errorf("citations = %+v, %v; want the association's one", citations, err)
	}

	_, second := importAndExport70(t, first)
	wants := []string{
		"1 MARR\n2 DATE 1 JUN 1920\n2 ASSO @I4@\n3 ROLE CLERGY\n",
		"1 ASSO @I4@\n2 PHRASE Friend of the family\n2 ROLE WITN\n2 SOUR @S1@\n3 PAGE Entry 12\n",
		"3 NOTE In the margin\n2 NOTE Signed the register\n",
		"1 ASSO @VOID@\n2 PHRASE Jane Example\n2 ROLE NGHBR\n",
	}
	for stage, out := range map[string]string{"first export": first, "second export": second} {
		fam := recordsByHead(out)["0 @F1@ FAM"]
		for _, want := range wants {
			if strings.Count(fam, want) != 1 {
				t.Errorf("%s does not have %q once:\n%s", stage, want, out)
			}
		}
		if n := len(associationLine.FindAllString(out, -1)); n != 3 {
			t.Errorf("%s has %d ASSO, want 3:\n%s", stage, n, out)
		}
	}
	validate70(t, first)
}

// TestImport_FamilyRecordAssociationMissingAssociate checks that an ASSO on a
// FAM record to an individual the file lacks is left out with a warning
// naming the family, and reported in not_kept (#2330).
func TestImport_FamilyRecordAssociationMissingAssociate(t *testing.T) {
	input := strings.Replace(familyRecordAssociationsGedcom, "1 ASSO @VOID@", "1 ASSO @I9@", 1)
	result, _ := importAndExport70(t, input)
	if result.AssociationsImported != 2 {
		t.Errorf("AssociationsImported = %d, want 2", result.AssociationsImported)
	}
	const want = "Family @F1@: association references unknown individual @I9@, skipping"
	if !slices.Contains(result.Warnings, want) {
		t.Errorf("warnings = %q, want %q", result.Warnings, want)
	}
	if !slices.ContainsFunc(result.NotKept, func(nk gedcom.NotKept) bool { return nk.Path == "FAM.ASSO" && nk.Count == 1 }) {
		t.Errorf("not_kept = %+v, want one FAM.ASSO", result.NotKept)
	}
}
