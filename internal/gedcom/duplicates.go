package gedcom

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/cacack/gedcom-go/v3/validator"
)

// maxDuplicateWarnings bounds the potential duplicates an import names. The
// pairs grow with the square of the people sharing a name (900 undated
// namesakes make over 400,000), and every warning is stored in the import's
// event and report.
const maxDuplicateWarnings = 50

// DuplicateConfig returns the settings every potential-duplicate check uses,
// at import and on the quality page (#1884). It also weighs shared spouses and
// children (#1880), so a woman recorded under her maiden and her married name
// is still paired. The settings are shared, not the records: an import checks
// the file as written, the quality page the records as stored.
func DuplicateConfig() *validator.DuplicateConfig {
	return &validator.DuplicateConfig{CompareRelatives: true}
}

// validateImport returns the validator's errors and warnings on doc, and the
// warnings that name its potential duplicates. Those are apart because the
// validator rates them as information, below the strictness an import uses.
func validateImport(doc *gedcom.Document) (issues []validator.Issue, duplicateWarnings []string) {
	v := validator.NewWithOptions(&validator.ValidateOptions{
		Strictness:             validator.StrictnessNormal,
		Duplicates:             DuplicateConfig(),
		SkipDuplicateDetection: true, // run below, for its pairs
	})
	report := v.FindPotentialDuplicatesReport(doc)
	return slices.Concat(report.LimitIssues, v.ValidateAll(doc)), warnDuplicates(report.Pairs)
}

// warnDuplicates returns a warning for each of the maxDuplicateWarnings most
// likely pairs, most likely first, and one that counts the rest.
func warnDuplicates(pairs []validator.DuplicatePair) []string {
	slices.SortStableFunc(pairs, func(a, b validator.DuplicatePair) int {
		return cmp.Compare(b.Confidence, a.Confidence)
	})
	named := pairs[:min(len(pairs), maxDuplicateWarnings)]
	warnings := make([]string, 0, len(named)+1)
	for _, pair := range named {
		warnings = append(warnings, pair.ToIssue().Error())
	}
	if rest := len(pairs) - len(named); rest > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"Potential duplicates not listed here: %d. The Quality page lists the potential duplicates in the tree.", rest))
	}
	return warnings
}
