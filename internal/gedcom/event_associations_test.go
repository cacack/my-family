package gedcom_test

import (
	"strings"
	"testing"
)

// familyEventAssociationGedcom is the #1981 repro, with a PHRASE, a NOTE and
// a SOUR under the ASSO.
const familyEventAssociationGedcom = `0 HEAD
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
3 PHRASE The officiant
3 ROLE WITN
3 NOTE Signed the register
3 SOUR @S1@
4 PAGE Entry 12
0 @S1@ SOUR
1 TITL Parish register
0 TRLR
`

// TestRoundTrip_FamilyEventAssociation checks that an ASSO under a family's
// MARR, with its ROLE, PHRASE, NOTE and SOUR, is in a 7.0 export under the
// MARR, through two round trips, with no warning and nothing under it in
// not_kept (#1981).
func TestRoundTrip_FamilyEventAssociation(t *testing.T) {
	const want = "1 MARR\n2 DATE 1 JUN 1920\n2 ASSO @I4@\n3 PHRASE The officiant\n3 ROLE WITN\n3 SOUR @S1@\n4 PAGE Entry 12\n3 NOTE Signed the register\n"
	result, first := importAndExport70(t, familyEventAssociationGedcom)
	if len(result.Warnings) != 0 {
		t.Errorf("import warnings %q, want none", result.Warnings)
	}
	for _, nk := range result.NotKept {
		if strings.HasPrefix(nk.Path, "FAM.MARR") {
			t.Errorf("not_kept lists %+v", nk)
		}
	}
	_, second := importAndExport70(t, first)
	for stage, out := range map[string]string{"first export": first, "second export": second} {
		if !strings.Contains(strings.ReplaceAll(out, "\r\n", "\n"), want) {
			t.Errorf("%s lacks %q:\n%s", stage, want, out)
		}
	}
	validate70(t, first)
}

// personEventAssociationsGedcom has an ASSO on the INDI record and under a
// record BIRT, a BAPM life event, a DEAT, an OCCU attribute and a family's
// DIV, with citations and notes under some of them.
const personEventAssociationsGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 BIRT
2 DATE 1 JAN 1900
2 ASSO @I2@
3 ROLE FATH
1 BAPM
2 DATE 7 JAN 1900
2 ASSO @I2@
3 ROLE GODP
3 SOUR @S1@
4 PAGE Folio 3
4 NOTE The godfather signed
1 DEAT
2 DATE 1 JAN 1980
2 ASSO @I2@
3 ROLE OTHER
3 PHRASE Doctor
1 OCCU Miller
2 ASSO @I2@
3 ROLE FRIEND
1 ASSO @I2@
2 ROLE FRIEND
2 SOUR @S1@
3 NOTE Letters
1 FAMS @F1@
0 @I2@ INDI
1 NAME Paul /Witness/
0 @F1@ FAM
1 HUSB @I1@
1 DIV
2 DATE 1950
2 ASSO @I2@
3 ROLE WITN
0 @S1@ SOUR
1 TITL Parish register
0 TRLR
`

// TestRoundTrip_PersonEventAssociations checks that an ASSO under a person's
// event or attribute, under a family event other than MARR, and on the INDI
// record keeps its place, its notes and its citations through two round
// trips at 7.0 (#1981).
func TestRoundTrip_PersonEventAssociations(t *testing.T) {
	result, first := importAndExport70(t, personEventAssociationsGedcom)
	if len(result.Warnings) != 0 {
		t.Errorf("import warnings %q, want none", result.Warnings)
	}
	for _, nk := range result.NotKept {
		if strings.Contains(nk.Path, "ASSO") {
			t.Errorf("not_kept lists %+v", nk)
		}
	}
	_, second := importAndExport70(t, first)
	wants := []string{
		"1 BIRT\n2 DATE 1 JAN 1900\n2 ASSO @I2@\n3 ROLE FATH\n",
		"1 DEAT\n2 DATE 1 JAN 1980\n2 ASSO @I2@\n3 PHRASE Doctor\n3 ROLE OTHER\n",
		"1 BAPM\n2 DATE 7 JAN 1900\n2 ASSO @I2@\n3 ROLE GODP\n3 SOUR @S1@\n4 PAGE Folio 3\n4 NOTE The godfather signed\n",
		"1 OCCU Miller\n2 ASSO @I2@\n3 ROLE FRIEND\n",
		"1 ASSO @I2@\n2 ROLE FRIEND\n2 SOUR @S1@\n3 NOTE Letters\n",
		"1 DIV\n2 DATE 1950\n2 ASSO @I2@\n3 ROLE WITN\n",
	}
	for stage, out := range map[string]string{"first export": first, "second export": second} {
		out = strings.ReplaceAll(out, "\r\n", "\n")
		for _, want := range wants {
			if !strings.Contains(out, want) {
				t.Errorf("%s lacks %q:\n%s", stage, want, out)
			}
		}
		if n := strings.Count(out, "ASSO @I2@"); n != len(wants) {
			t.Errorf("%s has %d ASSO, want %d:\n%s", stage, n, len(wants), out)
		}
	}
	validate70(t, first)
}
