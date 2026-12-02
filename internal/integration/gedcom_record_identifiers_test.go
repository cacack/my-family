package integration_test

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/repository"
)

// A person's and a family's REFNs and UIDs (issue #1856).
//
// They are kept in the read model on every backend: the API returns them on
// the person and family, an edit through the API keeps them, and the GEDCOM
// export writes them back, also after a rebuild.

const recordIdentifiersGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @X_I100@ INDI
1 NAME John /Example/
1 REFN 12345
2 TYPE Record number
1 UID bbcc0025-34cb-4542-8cfb-45ba201c9c2c
1 CHAN
2 DATE 1 JAN 2020
3 TIME 12:00:00
1 FAMS @X_F1@
0 @X_F1@ FAM
1 HUSB @X_I100@
1 REFN 77
1 UID 0b1d9a3e-6a2f-4e47-9f0b-2c1f5e8d7a11
0 TRLR
`

func TestGedcomImport_RecordReferenceNumbersAndUIDs(t *testing.T) {
	wantPerson := []any{map[string]any{"value": "12345", "type": "Record number"}}
	wantFamily := []any{map[string]any{"value": "77"}}
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(recordIdentifiersGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			server := newServer(t, st)

			families := jsonArray(t, mustDo(t, server, http.MethodGet, "/api/v1/families", "", http.StatusOK), "items")
			if len(families) != 1 {
				t.Fatalf("families = %v, want 1", families)
			}
			family, _ := families[0].(map[string]any)
			familyPath := "/api/v1/families/" + mustString(t, family, "id")
			personPath := "/api/v1/persons/" + mustString(t, family, "partner1_id")

			check := func(stage string) {
				t.Helper()
				person := getEntity(t, server, personPath, "")
				if got := optionalArray(t, person, "reference_numbers"); !reflect.DeepEqual(got, wantPerson) {
					t.Errorf("%s: person reference_numbers = %v, want %v", stage, got, wantPerson)
				}
				if got := optionalArray(t, person, "uids"); !reflect.DeepEqual(got, []any{"bbcc0025-34cb-4542-8cfb-45ba201c9c2c"}) {
					t.Errorf("%s: person uids = %v", stage, got)
				}
				family := getEntity(t, server, familyPath, "")
				if got := optionalArray(t, family, "reference_numbers"); !reflect.DeepEqual(got, wantFamily) {
					t.Errorf("%s: family reference_numbers = %v, want %v", stage, got, wantFamily)
				}
				if got := optionalArray(t, family, "uids"); !reflect.DeepEqual(got, []any{"0b1d9a3e-6a2f-4e47-9f0b-2c1f5e8d7a11"}) {
					t.Errorf("%s: family uids = %v", stage, got)
				}
				records := exportRecords(t, server)
				if want := "1 REFN 12345\n2 TYPE Record number\n1 UID bbcc0025-34cb-4542-8cfb-45ba201c9c2c\n"; !strings.Contains(records["@X_I100@"], want) {
					t.Errorf("%s: exported person has no\n%s\nin:\n%s", stage, want, records["@X_I100@"])
				}
				if want := "1 REFN 77\n1 UID 0b1d9a3e-6a2f-4e47-9f0b-2c1f5e8d7a11\n"; !strings.Contains(records["@X_F1@"], want) {
					t.Errorf("%s: exported family has no\n%s\nin:\n%s", stage, want, records["@X_F1@"])
				}
			}
			check("imported")

			mustDo(t, server, http.MethodPut, personPath,
				fmt.Sprintf(`{"birth_place":"Riverton","version":%d}`, entityVersion(t, server, personPath, "")), http.StatusOK)
			mustDo(t, server, http.MethodPut, familyPath,
				fmt.Sprintf(`{"marriage_place":"Riverton","version":%d}`, entityVersion(t, server, familyPath, "")), http.StatusOK)
			check("edited")

			if _, err := repository.RebuildReadModel(ctx, st.events, st.read, st.branches, st.snapshots); err != nil {
				t.Fatalf("rebuild: %v", err)
			}
			check("rebuilt")
		})
	}
}
