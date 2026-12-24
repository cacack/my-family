package integration_test

import (
	"context"
	"net/http"
	"testing"
)

// qualitySourcesFile has a person cited on their birth, one with no citation,
// and a source cited only on their marriage.
const qualitySourcesFile = `0 HEAD
1 GEDC
2 VERS 7.0
0 @S1@ SOUR
1 TITL Example Register
0 @S2@ SOUR
1 TITL Example Marriages
0 @I1@ INDI
1 NAME Alma /Example/
1 SEX F
1 BIRT
2 DATE 1 JAN 1950
2 SOUR @S1@
1 FAMS @F1@
0 @I2@ INDI
1 NAME Bert /Sample/
1 SEX M
1 BIRT
2 DATE 1 JAN 1950
1 FAMS @F1@
0 @F1@ FAM
1 HUSB @I2@
1 WIFE @I1@
1 MARR
2 DATE 1 JAN 1975
2 SOUR @S2@
0 TRLR
`

// The quality report of an imported tree counts the person cited on their
// birth as sourced, and no cited source as uncited, on every backend (#2234).
func TestQualityReport_SourcesOfAnImportedTree(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			st := backend.setup(t)
			importInto(t, context.Background(), st, []byte(qualitySourcesFile))

			report := mustDo(t, newServer(t, st), http.MethodGet, "/api/v1/quality/report", "", http.StatusOK)
			if got := report["source_coverage"]; got != 0.5 {
				t.Errorf("source_coverage = %v, want 0.5", got)
			}
			counts := map[string]any{}
			for _, entry := range jsonArray(t, report, "top_issues") {
				issue := entry.(map[string]any)
				counts[issue["code"].(string)] = issue["count"]
			}
			if got := counts["NO_SOURCES"]; got != 1.0 {
				t.Errorf("NO_SOURCES count = %v, want 1", got)
			}
			if got, ok := counts["UNREFERENCED_RECORD"]; ok {
				t.Errorf("UNREFERENCED_RECORD count = %v, want none: both sources are cited", got)
			}
		})
	}
}
