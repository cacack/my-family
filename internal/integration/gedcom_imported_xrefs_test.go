package integration_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/repository"
)

// Stable person and family xrefs on export (issue #1849).
//
// A person or family imported from a file is exported under the xref it had
// there, one made through the API under an xref that collides with no
// imported one, and no record's xref changes when another is added. The xref
// is kept in the read model, so it survives a rebuild on every backend.

const importedXrefsGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @X_I100@ INDI
1 NAME John /Example/
1 FAMS @X_F1@
0 @X_I101@ INDI
1 NAME Mary /Sample/
1 FAMS @X_F1@
0 @X_F1@ FAM
1 HUSB @X_I100@
1 WIFE @X_I101@
0 @X_S1@ SOUR
1 TITL An example source
0 TRLR
`

func TestGedcomExport_PersonAndFamilyXrefsAreStable(t *testing.T) {
	imported := map[string]bool{"@X_I100@": true, "@X_I101@": true, "@X_F1@": true, "@X_S1@": true}
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(importedXrefsGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			server := newServer(t, st)

			first := exportRecords(t, server)
			for xref := range imported {
				if _, ok := first[xref]; !ok {
					t.Errorf("first export lacks imported %s: %v", xref, first)
				}
			}

			// A person and a family made through the API get xrefs of their own.
			anne := createPerson(t, server, "Anne", "Made")
			createFamily(t, server, anne, createPerson(t, server, "Bob", "Made"))
			second := exportRecords(t, server)
			if len(second) != len(first)+3 {
				t.Fatalf("second export has %d records, want %d: %v", len(second), len(first)+3, second)
			}
			for xref, rec := range second {
				if _, ok := first[xref]; !ok && imported[xref] {
					t.Errorf("new record %s takes an imported xref", rec)
				}
			}
			assertRecordsKept(t, "second", first, second)

			// Adding one more person leaves every earlier record as it was.
			createPerson(t, server, "Cara", "Made")
			third := exportRecords(t, server)
			if len(third) != len(second)+1 {
				t.Fatalf("third export has %d records, want %d: %v", len(third), len(second)+1, third)
			}
			assertRecordsKept(t, "third", second, third)

			// The xrefs come from the read model, so a rebuild keeps them.
			if _, err := repository.RebuildReadModel(ctx, st.events, st.read, st.branches, st.snapshots); err != nil {
				t.Fatalf("rebuild: %v", err)
			}
			assertRecordsKept(t, "rebuilt", third, exportRecords(t, server))
		})
	}
}

// exportRecords exports the mainline as GEDCOM 7.0 through the API and returns
// each INDI, FAM and SOUR record's lines by its xref.
func exportRecords(t *testing.T, server *api.Server) map[string]string {
	t.Helper()
	rec := do(t, server, http.MethodGet, "/api/v1/gedcom/export?version=7.0", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("export: status %d: %s", rec.Code, rec.Body.String())
	}
	records := map[string]string{}
	var xref string
	for _, line := range strings.Split(strings.ReplaceAll(rec.Body.String(), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "0 ") {
			xref = ""
			if fields := strings.Fields(line); len(fields) == 3 && (fields[2] == "INDI" || fields[2] == "FAM" || fields[2] == "SOUR") {
				if _, dup := records[fields[1]]; dup {
					t.Fatalf("xref %s is exported twice:\n%s", fields[1], rec.Body.String())
				}
				xref = fields[1]
			}
		}
		if xref != "" {
			records[xref] += line + "\n"
		}
	}
	return records
}

// assertRecordsKept checks that every record of before is in after under the
// same xref and with the same lines.
func assertRecordsKept(t *testing.T, stage string, before, after map[string]string) {
	t.Helper()
	for xref, rec := range before {
		got, ok := after[xref]
		switch {
		case !ok:
			t.Errorf("%s export lost %s:\n%s", stage, xref, rec)
		case got != rec:
			t.Errorf("%s export changed %s:\n%s\nwant:\n%s", stage, xref, got, rec)
		}
	}
}
