package api_test

import "testing"

// TestImportGedcom_PublicationDateAndPlace_API checks that the API returns the
// DATE Ancestry writes under a source's PUBL as its publish date, and the PLAC
// there folded into its publisher, in the source list and the source detail
// the source page reads (#1860).
func TestImportGedcom_PublicationDateAndPlace_API(t *testing.T) {
	server := setupBranchTestServer()
	importGEDCOMText(t, server, "0 HEAD\n1 GEDC\n2 VERS 7.0\n"+
		"0 @X_I1@ INDI\n1 NAME Ann /Example/\n"+
		"0 @X_S1@ SOUR\n1 TITL An example source\n"+
		"1 PUBL Example Press\n2 DATE 2011\n2 PLAC Provo, Utah, Utah, USA\n"+
		"0 TRLR\n")

	items := readRecord(t, server, "/api/v1/sources")["sources"].([]any)
	if len(items) != 1 {
		t.Fatalf("sources = %v, want 1", items)
	}
	for _, source := range []map[string]any{
		items[0].(map[string]any),
		readRecord(t, server, "/api/v1/sources/"+items[0].(map[string]any)["id"].(string)),
	} {
		if source["publisher"] != "Provo, Utah, Utah, USA: Example Press" || source["publish_date"] != "2011" {
			t.Errorf("publisher = %v, publish_date = %v; want %q and %q",
				source["publisher"], source["publish_date"], "Provo, Utah, Utah, USA: Example Press", "2011")
		}
	}
}
