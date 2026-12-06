package gedcom_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// eventContactGedcom is the fixture of #1855 with a FAX and a WWW added:
// a residence with an address, phone, email, fax and web address.
const eventContactGedcom = "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @X_I100@ INDI\n1 NAME John /Example/\n" +
	"1 RESI\n2 DATE 1950\n2 ADDR 1 Main Street\n2 PHON +1 555 0100\n2 EMAIL john@example.com\n" +
	"2 FAX +1 555 0101\n2 WWW https://example.com\n0 TRLR\n"

// The PHON, EMAIL, FAX and WWW of a person or family event are each kept
// through a GEDCOM 7.0 round trip under the event, beside its ADDR or
// without one, also on the record's BIRT, DEAT and MARR, and the export is
// stable (#1855).
func TestRoundTrip_EventContactDetails(t *testing.T) {
	head := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @X_I100@ INDI\n1 NAME John /Example/\n"
	for _, tc := range []struct {
		name, data, want string
	}{
		{"residence keeps phone, email, fax and web address", eventContactGedcom,
			"1 RESI\n2 DATE 1950\n2 ADDR 1 Main Street\n2 PHON +1 555 0100\n2 EMAIL john@example.com\n" +
				"2 FAX +1 555 0101\n2 WWW https://example.com\n"},
		{"event keeps a phone without an address", head + "1 OCCU Smith\n1 CENS\n2 DATE 1940\n2 PHON 555 0102\n0 TRLR\n",
			"1 CENS\n2 DATE 1940\n2 PHON 555 0102\n"},
		{"record birth keeps its email", head + "1 BIRT\n2 DATE 1900\n2 EMAIL birth@example.com\n0 TRLR\n",
			"1 BIRT\n2 DATE 1900\n2 EMAIL birth@example.com\n"},
		{"record death keeps its web address", head + "1 DEAT\n2 DATE 1990\n2 WWW https://example.org\n0 TRLR\n",
			"1 DEAT\n2 DATE 1990\n2 WWW https://example.org\n"},
		{"family events keep theirs", head + "1 FAMS @F1@\n0 @F1@ FAM\n1 HUSB @X_I100@\n" +
			"1 MARR\n2 DATE 1925\n2 PHON 555 0103\n1 DIV\n2 DATE 1930\n2 FAX 555 0104\n0 TRLR\n",
			"1 MARR\n2 DATE 1925\n2 PHON 555 0103\n1 DIV\n2 DATE 1930\n2 FAX 555 0104\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, first := importAndExport70(t, tc.data)
			if !strings.Contains(first, tc.want) {
				t.Errorf("export has no\n%s\nin:\n%s", tc.want, first)
			}
			if _, second := importAndExport70(t, first); second != first {
				t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
			}
		})
	}
}

// issue1982Gedcom is the repro of #1982: a RESI with two EMAILs and an
// extension under its ADDR, and a BAPL with a NOTE.
const issue1982Gedcom = "0 HEAD\n1 GEDC\n2 VERS 7.0\n1 SCHMA\n2 TAG _NAME https://example.com/_NAME\n" +
	"0 @I1@ INDI\n1 NAME John /Example/\n" +
	"1 RESI\n2 ADDR 1 Main St\n3 _NAME Example House\n2 EMAIL one@example.com\n2 EMAIL two@example.com\n" +
	"1 BAPL\n2 DATE 1 JAN 1950\n2 NOTE An ordinance note\n" +
	"0 TRLR\n"

// The #1982 repro keeps both EMAILs under the RESI and the BAPL's NOTE, with
// no warning about either. The ADDR extension waits on gedcom-go, which drops
// it (https://github.com/cacack/gedcom-go/issues/1102).
func TestRoundTrip_Issue1982(t *testing.T) {
	result, out := importAndExport70(t, issue1982Gedcom)
	for _, w := range result.Warnings {
		if strings.Contains(w, "EMAIL") || strings.Contains(w, "NOTE") {
			t.Errorf("import warns about a kept value: %q", w)
		}
	}
	for _, want := range []string{
		"1 RESI\n2 ADDR 1 Main St\n2 EMAIL one@example.com\n2 EMAIL two@example.com\n",
		"1 BAPL\n2 DATE 1 JAN 1950\n2 NOTE An ordinance note\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("export has no\n%s\nin:\n%s", want, out)
		}
	}
	for _, n := range result.NotKept {
		if n.Path != "INDI.RESI.ADDR._NAME" {
			t.Errorf("not_kept lists %s (%d)", n.Path, n.Count)
		}
	}
	validate70(t, out)
}

// Every PHON, EMAIL, FAX and WWW of an event is kept in order, on a person's
// and a family's events, and the export is stable (#1982).
func TestRoundTrip_EventRepeatedContactValues(t *testing.T) {
	contacts := "2 PHON 555 0100\n2 PHON 555 0199\n2 EMAIL a@example.com\n2 EMAIL b@example.com\n2 EMAIL c@example.com\n" +
		"2 FAX 555 0200\n2 FAX 555 0201\n2 WWW https://example.com/1\n2 WWW https://example.com/2\n"
	data := "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @I1@ INDI\n1 NAME John /Example/\n1 FAMS @F1@\n" +
		"1 RESI\n" + contacts +
		"0 @F1@ FAM\n1 HUSB @I1@\n1 MARR\n2 DATE 1925\n" + contacts + "0 TRLR\n"
	result, first := importAndExport70(t, data)
	for _, w := range result.Warnings {
		if strings.Contains(w, "values") {
			t.Errorf("import warns about kept values: %q", w)
		}
	}
	if len(result.NotKept) != 0 {
		t.Errorf("not_kept = %v, want none", result.NotKept)
	}
	for _, want := range []string{"1 RESI\n" + contacts, "1 MARR\n2 DATE 1925\n" + contacts} {
		if !strings.Contains(first, want) {
			t.Errorf("export has no\n%s\nin:\n%s", want, first)
		}
	}
	if _, second := importAndExport70(t, first); second != first {
		t.Errorf("second export differs from the first:\n%s\nfirst:\n%s", second, first)
	}
}

// The contact details of a living person's residence and of their marriage
// reach only a principal who sees the person in full: a visitor, who sees
// them as a placeholder beside their late wife, gets an export with none of
// them, and the owner gets them all (#1855).
func TestExport_EventContactDetailsOfALivingPersonAreHiddenFromAPlaceholderViewer(t *testing.T) {
	ctx := context.Background()
	store := memory.NewReadModelStore()
	data := strings.Replace(eventContactGedcom, "1 RESI\n", "1 BIRT\n2 DATE 1990\n1 FAMS @F1@\n1 RESI\n", 1)
	data = strings.Replace(data, "0 TRLR\n", "0 @I2@ INDI\n1 NAME Mary /Example/\n1 DEAT\n2 DATE 2010\n1 FAMS @F1@\n"+
		"0 @F1@ FAM\n1 HUSB @X_I100@\n1 WIFE @I2@\n1 MARR\n2 DATE 2005\n2 PHON +1 555 0102\n0 TRLR\n", 1)
	if _, err := command.NewHandler(memory.NewEventStore(), store).ImportGedcom(ctx, command.ImportGedcomInput{
		Filename: "t.ged", Reader: strings.NewReader(data),
	}); err != nil {
		t.Fatalf("import: %v", err)
	}
	export := func(principal repository.Principal) string {
		t.Helper()
		var buf bytes.Buffer
		if _, err := gedcom.NewExporter(query.NewPrivacyStore(store)).ExportWithOptions(
			repository.ContextWithPrincipal(ctx, principal), &buf, gedcom.ExportOptions{TargetVersion: "7.0"}); err != nil {
			t.Fatalf("export: %v", err)
		}
		return buf.String()
	}
	contacts := []string{"+1 555 0100", "john@example.com", "+1 555 0101", "https://example.com", "+1 555 0102"}

	out := export(repository.Principal{Role: repository.RoleViewer, Anonymous: true})
	if !strings.Contains(out, "1 NAME Living //") || !strings.Contains(out, "Mary /Example/") {
		t.Fatalf("visitor export does not write the person as a placeholder:\n%s", out)
	}
	for _, hidden := range contacts {
		if strings.Contains(out, hidden) {
			t.Errorf("visitor export holds %q:\n%s", hidden, out)
		}
	}

	out = export(repository.Principal{Role: repository.RoleOwner})
	for _, want := range contacts {
		if !strings.Contains(out, want) {
			t.Errorf("owner export has no %q:\n%s", want, out)
		}
	}
}
