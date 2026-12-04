package gedcom_test

import (
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
)

// childLinkPedigreeGedcom is the #1977 repro: a child link with a PEDI OTHER,
// its PHRASE, and a NOTE under the FAMC.
const childLinkPedigreeGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME John /Example/
1 FAMS @F1@
0 @I3@ INDI
1 NAME Mary /Example/
1 FAMC @F1@
2 PEDI OTHER
3 PHRASE Stepchild of the husband
2 NOTE A note on the child link
0 @F1@ FAM
1 HUSB @I1@
1 CHIL @I3@
0 TRLR
`

// TestRoundTrip_ChildLinkPedigreeOther checks that a FAMC's PEDI OTHER, its
// PHRASE and its NOTE are in a 7.0 export under the FAMC, through two round
// trips, with no warning and none of the three paths in not_kept (#1977).
func TestRoundTrip_ChildLinkPedigreeOther(t *testing.T) {
	const want = "1 FAMC @F1@\n2 PEDI OTHER\n3 PHRASE Stepchild of the husband\n2 NOTE A note on the child link\n"
	result, first := importAndExport70(t, childLinkPedigreeGedcom)
	if len(result.Warnings) != 0 {
		t.Errorf("import warnings %q, want none", result.Warnings)
	}
	for _, nk := range result.NotKept {
		if strings.HasPrefix(nk.Path, "INDI.FAMC") {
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

// TestRoundTrip_ChildLinkSharedNoteAndPhrase checks that a FAMC's shared-note
// pointer and a PHRASE under a PEDI other than OTHER round-trip at 7.0 (#1977).
func TestRoundTrip_ChildLinkSharedNoteAndPhrase(t *testing.T) {
	in := strings.Replace(childLinkPedigreeGedcom,
		"2 PEDI OTHER\n3 PHRASE Stepchild of the husband\n2 NOTE A note on the child link\n",
		"2 PEDI ADOPTED\n3 PHRASE Adopted by the father\n2 SNOTE @N1@\n", 1)
	in = strings.Replace(in, "0 TRLR\n", "0 @N1@ SNOTE Why the link is there\n0 TRLR\n", 1)
	const want = "1 FAMC @F1@\n2 PEDI ADOPTED\n3 PHRASE Adopted by the father\n2 SNOTE @N1@\n"
	result, out := importAndExport70(t, in)
	if len(result.Warnings) != 0 {
		t.Errorf("import warnings %q, want none", result.Warnings)
	}
	if !strings.Contains(strings.ReplaceAll(out, "\r\n", "\n"), want) {
		t.Errorf("export lacks %q:\n%s", want, out)
	}
	validate70(t, out)
}

// TestExport_ChildLinkPedigreeOtherAt551 checks that a 5.5.1 export, which
// has neither PEDI OTHER nor PHRASE, leaves out the PEDI of an OTHER link and
// its PHRASE, but keeps the FAMC's NOTE (#1977).
func TestExport_ChildLinkPedigreeOtherAt551(t *testing.T) {
	_, out := importAndExportVersion(t, childLinkPedigreeGedcom, gedcomgo.Version551)
	out = strings.ReplaceAll(out, "\r\n", "\n")
	if !strings.Contains(out, "1 FAMC @F1@\n2 NOTE A note on the child link\n") {
		t.Errorf("export lacks the FAMC and its NOTE:\n%s", out)
	}
	if strings.Contains(out, "PEDI") || strings.Contains(out, "PHRASE") {
		t.Errorf("5.5.1 export has a PEDI or PHRASE:\n%s", out)
	}
}

// TestImport_FamcNoteOfUnlinkedFamilyWarns checks that a FAMC's NOTE is still
// reported dropped when the family does not list the child, so no child link
// is made to keep it (#1977).
func TestImport_FamcNoteOfUnlinkedFamilyWarns(t *testing.T) {
	in := strings.Replace(childLinkPedigreeGedcom, "1 CHIL @I3@\n", "", 1)
	result, _ := importAndExport70(t, in)
	if !strings.Contains(strings.Join(result.Warnings, "\n"), "NOTE under FAMC not imported") {
		t.Errorf("warnings %q, want the FAMC note reported dropped", result.Warnings)
	}
}
