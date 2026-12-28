package gedcom

import (
	"slices"

	"github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/cacack/gedcom-go/v3/validator"
)

// DuplicateConfig returns the settings every potential-duplicate check uses,
// at import and on the quality page, so both score a pair alike (#1884). It
// also weighs shared spouses and children (#1880), so a woman recorded under
// her maiden and her married name is still paired.
func DuplicateConfig() *validator.DuplicateConfig {
	return &validator.DuplicateConfig{CompareRelatives: true}
}

// importIssues returns the validator's findings an import reports: errors,
// warnings and potential duplicates. The validator rates a potential duplicate
// as information, below its normal strictness, so this asks for every finding
// and drops the rest of the information.
func importIssues(doc *gedcom.Document) []validator.Issue {
	issues := validator.NewWithOptions(&validator.ValidateOptions{
		Strictness: validator.StrictnessStrict,
		Duplicates: DuplicateConfig(),
	}).ValidateAll(doc)
	return slices.DeleteFunc(issues, func(issue validator.Issue) bool {
		return issue.Severity == validator.SeverityInfo && issue.Code != validator.CodePotentialDuplicate
	})
}
