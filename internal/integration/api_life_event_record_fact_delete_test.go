package integration_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/command"
)

// An editor removes an imported negative assertion (NO BIRT) or a competing
// death through DELETE /life-events/{id} (issue #1951). The row holding the
// record death's own detail stays protected (400), as does any update of a
// record-fact row; the removal survives a replay and is gone from the GEDCOM
// export, which keeps the record's own birth and death.

const recordFactDeleteGedcom = `0 HEAD
1 GEDC
2 VERS 7.0
0 @I1@ INDI
1 NAME Ann /Negated/
1 BIRT
2 DATE 1830
1 NO BIRT
1 DEAT
2 DATE 1890
2 CAUS Fever
1 DEAT
2 DATE 1891
2 PLAC Elsewhere
0 TRLR
`

func TestAPI_DeleteImportedRecordFactRows(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(recordFactDeleteGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			server := newServer(t, st)
			path := "/api/v1/persons/" + personIDByGivenName(t, server, "Ann") + "/life-events"

			var negated, competing, detail map[string]any
			for _, e := range lifeEvents(t, server, path) {
				switch {
				case e["is_negated"] == true:
					negated = e
				case e["holds_record_detail"] == true:
					detail = e
				case e["fact_type"] == "person_death":
					competing = e
				}
			}
			if negated == nil || competing == nil || detail == nil {
				t.Fatalf("imported rows: negated %v, competing %v, detail %v", negated, competing, detail)
			}
			deletePath := func(e map[string]any) string {
				return fmt.Sprintf("/api/v1/life-events/%s?version=%v", mustString(t, e, "id"), e["version"])
			}

			mustDo(t, server, http.MethodPut, "/api/v1/life-events/"+mustString(t, negated, "id"),
				fmt.Sprintf(`{"version":%v,"notes":"x"}`, negated["version"]), http.StatusBadRequest)
			mustDo(t, server, http.MethodDelete, deletePath(detail), "", http.StatusBadRequest)
			mustDo(t, server, http.MethodDelete, deletePath(negated), "", http.StatusNoContent)
			mustDo(t, server, http.MethodDelete, deletePath(competing), "", http.StatusNoContent)

			rebuilt := backend.setup(t)
			replayLog(t, ctx, st.events, rebuilt.read)
			server = newServer(t, rebuilt)

			events := lifeEvents(t, server, path)
			assertFactTypes(t, events, "person_death")
			if events[0]["id"] != detail["id"] || events[0]["holds_record_detail"] != true {
				t.Errorf("rebuilt events = %v, want only the death detail row %v", events, detail["id"])
			}

			rec := do(t, server, http.MethodGet, "/api/v1/gedcom/export", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("export: %d %s", rec.Code, rec.Body)
			}
			ged := rec.Body.String()
			for _, want := range []string{"1 BIRT\n2 DATE 1830\n", "1 DEAT\n2 DATE 1890\n", "2 CAUS Fever\n"} {
				if !strings.Contains(ged, want) {
					t.Errorf("export lacks %q:\n%s", want, ged)
				}
			}
			for _, unwanted := range []string{"1 NO BIRT", "1891", "Elsewhere"} {
				if strings.Contains(ged, unwanted) {
					t.Errorf("export still has %q:\n%s", unwanted, ged)
				}
			}
		})
	}
}

// A branch that deletes an imported NO BIRT row and a competing death row
// carries both deletions to main when merged (issue #2068): main lists neither
// afterwards, nor after a replay of the log, and the row holding the record
// death's detail keeps its mark, cause and version.
func TestBranchMerge_DeleteImportedRecordFactRows(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "t.ged", Reader: strings.NewReader(recordFactDeleteGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			server := newServer(t, st)
			path := "/api/v1/persons/" + personIDByGivenName(t, server, "Ann") + "/life-events"
			branchID := createBranch(t, server, "Ann's records")

			var negated, competing, detail map[string]any
			for _, e := range lifeEvents(t, server, scoped(path, branchID)) {
				switch {
				case e["is_negated"] == true:
					negated = e
				case e["holds_record_detail"] == true:
					detail = e
				case e["fact_type"] == "person_death":
					competing = e
				}
			}
			if negated == nil || competing == nil || detail == nil {
				t.Fatalf("branch rows: negated %v, competing %v, detail %v", negated, competing, detail)
			}
			for _, e := range []map[string]any{negated, competing} {
				mustDo(t, server, http.MethodDelete, fmt.Sprintf("/api/v1/life-events/%s?version=%v&branch=%s",
					mustString(t, e, "id"), e["version"], branchID), "", http.StatusNoContent)
			}
			if n := len(lifeEvents(t, server, path)); n != 3 {
				t.Fatalf("main lists %d rows before the merge, want all 3", n)
			}

			mustDo(t, server, http.MethodPost, mergePath(branchID), mergeBody("duplicates of the record"), http.StatusOK)

			assertOnlyDetail := func(t *testing.T, server *api.Server) {
				t.Helper()
				events := lifeEvents(t, server, path)
				assertFactTypes(t, events, "person_death")
				got := events[0]
				if got["id"] != detail["id"] || got["holds_record_detail"] != true ||
					got["version"] != detail["version"] || got["cause"] != detail["cause"] || got["cause"] != "Fever" {
					t.Errorf("main rows = %v, want only the untouched death detail row %v", events, detail)
				}
			}
			assertOnlyDetail(t, server)

			rebuilt := backend.setup(t)
			replayLog(t, ctx, st.events, rebuilt.read)
			assertOnlyDetail(t, newServer(t, rebuilt))
		})
	}
}
