package gedcom_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
)

// unmodeledExtensionsGedcom is the fixture of #1858: an extension structure
// with children on a person record, one in a citation's DATA and one beside
// the citation's _APID, and one under a family's CHIL pointer line.
const unmodeledExtensionsGedcom = "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
	"0 @X_I100@ INDI\n1 NAME John /Example/\n" +
	"1 BIRT\n2 DATE 1900\n" +
	"2 SOUR @X_S1@\n3 PAGE birth page\n3 DATA\n4 _WWW https://example.com/record/1\n" +
	"3 _APID 1,1234::5678\n3 _CITE Kept beside the APID\n" +
	"1 _WLNK\n2 TITL A web link\n2 NOTE https://example.com/page\n" +
	"1 FAMC @X_F1@\n" +
	"0 @X_F1@ FAM\n1 CHIL @X_I100@\n2 _FREL Natural\n2 _MREL Adopted\n1 _FAMX Family extension\n" +
	"0 @X_S1@ SOUR\n1 TITL An example source\n" +
	"0 TRLR\n"

// Extension structures the import has no field for are kept and exported in
// their original positions, and the export is stable (#1858): under a record
// (_WLNK with both children, _FAMX), under a citation (_CITE, beside _APID),
// in a citation's DATA (_WWW) and under a pointer line (CHIL's _FREL and
// _MREL). The NOTE under _WLNK is kept with it, so it draws no warning.
func TestRoundTrip_UnmodeledExtensions(t *testing.T) {
	result, first := importAndExport70(t, unmodeledExtensionsGedcom)
	for _, w := range result.Warnings {
		if strings.Contains(w, "_WLNK") {
			t.Errorf("import warns about the kept _WLNK: %q", w)
		}
	}
	records := recordsByHead(first)
	for _, tc := range []struct{ record, want string }{
		{"0 @X_I100@ INDI", "2 SOUR @X_S1@\n3 PAGE birth page\n3 DATA\n4 _WWW https://example.com/record/1\n3 _APID 1,1234::5678\n3 _CITE Kept beside the APID\n"},
		{"0 @X_I100@ INDI", "1 _WLNK\n2 TITL A web link\n2 NOTE https://example.com/page\n"},
		{"0 @X_F1@ FAM", "1 CHIL @X_I100@\n2 _FREL Natural\n2 _MREL Adopted\n"},
		{"0 @X_F1@ FAM", "1 _FAMX Family extension\n"},
	} {
		if !strings.Contains(records[tc.record], tc.want) {
			t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, first)
		}
	}
	if _, second := importAndExport70(t, first); !maps.Equal(recordsByHead(second), records) {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}

// A 5.5.1 export, which converts a 7.0 encode down, keeps the extensions in
// the same positions (#1858).
func TestRoundTrip_UnmodeledExtensions551(t *testing.T) {
	out := importAndExport(t, unmodeledExtensionsGedcom)
	records := recordsByHead(out)
	for _, tc := range []struct{ record, want string }{
		{"0 @X_I100@ INDI", "3 DATA\n4 _WWW https://example.com/record/1\n3 _APID 1,1234::5678\n3 _CITE Kept beside the APID\n"},
		{"0 @X_I100@ INDI", "1 _WLNK\n2 TITL A web link\n2 NOTE https://example.com/page\n"},
		{"0 @X_F1@ FAM", "1 CHIL @X_I100@\n2 _FREL Natural\n2 _MREL Adopted\n"},
	} {
		if !strings.Contains(records[tc.record], tc.want) {
			t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, out)
		}
	}
}

// The extensions the import keeps in fields of their own are not written a
// second time: _UID and _FSFTID on a record, _APID and _RESN on a citation
// (#1858).
func TestRoundTrip_FieldedExtensionsWrittenOnce(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 5.5.1\n1 CHAR UTF-8\n" +
		"0 @I1@ INDI\n1 NAME Ann /Example/\n1 _UID 0123456789ABCDEF\n1 _FSFTID KWCJ-QN7\n" +
		"1 BIRT\n2 DATE 1900\n2 SOUR @S1@\n3 _APID 1,7602::2771226\n3 _RESN PRIVACY\n" +
		"0 @S1@ SOUR\n1 TITL Register\n" +
		"0 TRLR\n"
	out := importAndExport(t, data)
	for _, tag := range []string{"_UID", "_FSFTID", "_APID", "_RESN"} {
		if n := strings.Count(out, " "+tag+" "); n != 1 {
			t.Errorf("export has %d %s lines, want 1:\n%s", n, tag, out)
		}
	}
}

// A citation whose DATA holds only an extension is exported with a DATA for
// it (#1858).
func TestRoundTrip_CitationDataOnlyExtension(t *testing.T) {
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
		"0 @I1@ INDI\n1 NAME Ann /Example/\n" +
		"1 NAME Ann /Other/\n2 SOUR @S1@\n3 DATA\n4 _WWW https://example.com/2\n" +
		"0 @S1@ SOUR\n1 TITL Register\n" +
		"0 TRLR\n"
	_, out := importAndExport70(t, data)
	if want := "2 SOUR @S1@\n3 DATA\n4 _WWW https://example.com/2\n"; !strings.Contains(out, want) {
		t.Errorf("export has no\n%s\nin:\n%s", want, out)
	}
}

// A NOTE inside an extension structure the import keeps is kept with it, so
// it draws no dropped-note warning and is exported: this pins droppedNotes'
// keptInExtension to extensionBlocks and citationExtensions (#1858).
func TestRoundTrip_NoteInKeptExtensionNotWarned(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"record", "0 @I1@ INDI\n1 NAME Ann /Example/\n1 _WLNK\n2 NOTE kept-note\n",
			"1 _WLNK\n2 NOTE kept-note\n"},
		{"family", "0 @I1@ INDI\n1 NAME Ann /Example/\n0 @F1@ FAM\n1 HUSB @I1@\n1 _FAMX\n2 NOTE kept-note\n",
			"1 _FAMX\n2 NOTE kept-note\n"},
		{"citation", "0 @I1@ INDI\n1 NAME Ann /Example/\n1 BIRT\n2 DATE 1900\n2 SOUR @S1@\n3 _CITE\n4 NOTE kept-note\n",
			"3 _CITE\n4 NOTE kept-note\n"},
		{"citation DATA", "0 @I1@ INDI\n1 NAME Ann /Example/\n1 BIRT\n2 DATE 1900\n2 SOUR @S1@\n3 DATA\n4 _WWW\n5 NOTE kept-note\n",
			"3 DATA\n4 _WWW\n5 NOTE kept-note\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n" + tc.body +
				"0 @S1@ SOUR\n1 TITL Register\n0 TRLR\n"
			result, out := importAndExport70(t, data)
			for _, w := range result.Warnings {
				if strings.Contains(w, "kept-note") {
					t.Errorf("import warns about a kept note: %q", w)
				}
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("export has no\n%s\nin:\n%s", tc.want, out)
			}
		})
	}
}

// eventExtensionsGedcom has extension structures under events and an
// attribute: the BIRT and DEAT a person record holds, a burial and a 7.0
// negative assertion kept as life events, an occupation, the MARR a family
// record holds and a divorce kept as a life event; and one under a CHIL
// beside its _FREL.
const eventExtensionsGedcom = "0 HEAD\n1 GEDC\n2 VERS 7.0\n" +
	"0 @I1@ INDI\n1 NAME Ann /Example/\n" +
	"1 BIRT\n2 DATE 1900\n2 _XYZ value\n3 _SUB x\n" +
	"1 DEAT\n2 DATE 1980\n2 _DX dead\n" +
	"1 BURI\n2 DATE 1980\n2 _BX buried\n" +
	"1 NO EMIG\n2 _NX never\n" +
	"1 OCCU Farmer\n2 _OX occ\n3 NOTE kept-note\n" +
	"0 @I2@ INDI\n1 NAME Bob /Example/\n" +
	"0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I2@\n2 _FREL Natural\n2 _CX child ext\n3 _CSUB sub\n" +
	"1 MARR\n2 DATE 1920\n2 _MX married\n" +
	"1 DIV\n2 DATE 1930\n2 _VX divorced\n" +
	"0 TRLR\n"

// eventExtensionWants are the lines of eventExtensionsGedcom an export must
// hold, by record.
var eventExtensionWants = []struct{ record, want string }{
	{"0 @I1@ INDI", "1 BIRT\n2 DATE 1900\n2 _XYZ value\n3 _SUB x\n"},
	{"0 @I1@ INDI", "1 DEAT\n2 DATE 1980\n2 _DX dead\n"},
	{"0 @I1@ INDI", "1 BURI\n2 DATE 1980\n2 _BX buried\n"},
	{"0 @I1@ INDI", "1 OCCU Farmer\n2 _OX occ\n3 NOTE kept-note\n"},
	{"0 @F1@ FAM", "1 CHIL @I2@\n2 _FREL Natural\n2 _CX child ext\n3 _CSUB sub\n"},
	{"0 @F1@ FAM", "1 MARR\n2 DATE 1920\n2 _MX married\n"},
	{"0 @F1@ FAM", "1 DIV\n2 DATE 1930\n2 _VX divorced\n"},
}

// Extension structures under an event, an attribute and a CHIL other than
// _FREL/_MREL are kept and exported in their original positions, whether the
// event is held on the record or kept as a life event, and the export is
// stable (#1858). The NOTE under _OX is kept with it, so it draws no warning.
func TestRoundTrip_EventExtensions(t *testing.T) {
	result, first := importAndExport70(t, eventExtensionsGedcom)
	for _, w := range result.Warnings {
		if strings.Contains(w, "kept-note") {
			t.Errorf("import warns about a kept note: %q", w)
		}
	}
	records := recordsByHead(first)
	wants := append(slices.Clone(eventExtensionWants),
		struct{ record, want string }{"0 @I1@ INDI", "1 NO EMIG\n2 _NX never\n"})
	for _, tc := range wants {
		if !strings.Contains(records[tc.record], tc.want) {
			t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, first)
		}
	}
	if _, second := importAndExport70(t, first); !maps.Equal(recordsByHead(second), records) {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}

// A 5.5.1 export keeps the event, attribute and CHIL extensions in the same
// positions (#1858).
func TestRoundTrip_EventExtensions551(t *testing.T) {
	_, out := importAndExportVersion(t, eventExtensionsGedcom, gedcomgo.Version551)
	if !strings.Contains(out, "\n2 VERS 5.5.1\n") {
		t.Fatalf("export is not 5.5.1:\n%s", out)
	}
	records := recordsByHead(out)
	for _, tc := range eventExtensionWants {
		if !strings.Contains(records[tc.record], tc.want) {
			t.Errorf("%s has no\n%s\nin:\n%s", tc.record, tc.want, out)
		}
	}
}

// The extensions of a bare BIRT, DEAT or MARR are kept where the import folds
// the event: into the record's own event beside a dated one, or into the
// death life event without one. Each is written once (#1858).
func TestRoundTrip_BareEventExtensions(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"bare birth beside the record's", "0 @I1@ INDI\n1 NAME Ann /Example/\n1 BIRT\n2 DATE 1900\n1 BIRT\n2 _BB bare\n",
			"1 BIRT\n2 DATE 1900\n2 _BB bare\n"},
		{"bare death beside the record's", "0 @I1@ INDI\n1 NAME Ann /Example/\n1 DEAT\n2 DATE 1980\n1 DEAT\n2 _BB bare\n",
			"1 DEAT\n2 DATE 1980\n2 _BB bare\n"},
		{"bare death alone", "0 @I1@ INDI\n1 NAME Ann /Example/\n1 DEAT\n2 _BB bare\n",
			"1 DEAT Y\n2 _BB bare\n"},
		{"birth with only an extension", "0 @I1@ INDI\n1 NAME Ann /Example/\n1 BIRT\n2 _BB bare\n",
			"1 BIRT\n2 _BB bare\n"},
		{"marriage with only an extension", "0 @I1@ INDI\n1 NAME Ann /Example/\n0 @F1@ FAM\n1 HUSB @I1@\n1 MARR\n2 _BB bare\n",
			"1 MARR\n2 _BB bare\n"},
		{"bare marriage beside the record's", "0 @I1@ INDI\n1 NAME Ann /Example/\n0 @F1@ FAM\n1 HUSB @I1@\n1 MARR\n2 DATE 1920\n1 MARR\n2 _BB bare\n",
			"1 MARR\n2 DATE 1920\n2 _BB bare\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n" + tc.body + "0 TRLR\n"
			_, first := importAndExport70(t, data)
			if !strings.Contains(first, tc.want) || strings.Count(first, "\n2 _BB ") != 1 {
				t.Errorf("export has not exactly one\n%s\nin:\n%s", tc.want, first)
			}
			if _, second := importAndExport70(t, first); second != first {
				t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
			}
		})
	}
}
