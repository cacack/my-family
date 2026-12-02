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

// An event holds one value of each of PHON, EMAIL, FAX and WWW: the import
// keeps the first and names the others in a warning (#1855).
func TestImport_EventExtraContactValuesAreWarnedAbout(t *testing.T) {
	result, out := importAndExport70(t, "0 HEAD\n1 GEDC\n2 VERS 7.0\n0 @X_I100@ INDI\n1 NAME John /Example/\n"+
		"1 RESI\n2 PHON 555 0100\n2 PHON 555 0199\n2 EMAIL john@example.com\n0 TRLR\n")
	if !strings.Contains(out, "1 RESI\n2 PHON 555 0100\n2 EMAIL john@example.com\n") || strings.Contains(out, "555 0199") {
		t.Errorf("export does not keep only the first phone:\n%s", out)
	}
	want := "Individual @X_I100@: RESI has 2 PHON values, only the first imported"
	var found int
	for _, w := range result.Warnings {
		if strings.Contains(w, want) {
			found++
		}
		if strings.Contains(w, "EMAIL") {
			t.Errorf("warning about the one email: %q", w)
		}
	}
	if found != 1 {
		t.Errorf("warnings = %q, want one %q", result.Warnings, want)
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
