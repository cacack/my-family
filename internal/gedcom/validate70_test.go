package gedcom_test

import (
	"strings"
	"testing"

	"github.com/cacack/gedcom-go/v3/decoder"
	"github.com/cacack/gedcom-go/v3/validator"
)

// validate70 decodes data, a GEDCOM 7.0 export, and fails t on each error
// gedcom-go's validator reports with the 7.0 grammar check on (#1983).
// Warnings and suggestions do not fail it.
func validate70(t *testing.T, data string) {
	t.Helper()
	doc, err := decoder.Decode(strings.NewReader(data))
	if err != nil {
		t.Fatalf("decode export: %v", err)
	}
	opts := validator.DefaultOptions()
	opts.CheckGrammar = true
	for _, issue := range validator.NewWithOptions(opts).ValidateAll(doc) {
		if issue.Severity == validator.SeverityError {
			t.Errorf("7.0 validation: %s: %s (%s)", issue.Code, issue.Message, issue.RecordXRef)
		}
	}
}
