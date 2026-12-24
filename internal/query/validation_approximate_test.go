package query_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
)

// A death before birth is an error only when the dates prove it: an ABT, CAL
// or EST date on either side caps it at a warning (gedcom-go#632, #875), and
// so does a range that may fall either side of the other date (#2235).
func TestValidation_DateOrderingSeverity(t *testing.T) {
	tests := []struct {
		birth, death, want string
	}{
		{"1900", "1899", "error"},
		{"ABT 1900", "ABT 1899", "warning"},
		{"CAL 1900", "1899", "warning"},
		{"1900", "EST 1899", "warning"},

		// The whole range is before the birth.
		{"1900", "BEF 1899", "error"},
		{"1900", "TO 1899", "error"},
		{"1900", "BET 1890 AND 1899", "error"},
		{"1900", "FROM 1890 TO 1899", "error"},
		{"AFT 1900", "1899", "error"},
		{"FROM 1900", "1899", "error"},
		{"BET 1900 AND 1910", "1899", "error"},
		{"BET 1900 AND 1910", "BET 1880 AND 1890", "error"},

		// The range starts before the birth but reaches past it.
		{"1900", "BET 1890 AND 1910", "warning"},
		{"1900", "FROM 1890 TO 1910", "warning"},
		{"1900", "AFT 1890", "warning"},
		{"1900", "FROM 1890", "warning"},
		{"BEF 1900", "1890", "warning"},

		// Nothing to report.
		{"1900", "BEF 1950", ""},
		{"1900", "AFT 1950", ""},
		{"BET 1890 AND 1900", "1895", ""},
		{"BET 1890 AND 1900", "BET 1950 AND 1960", ""},

		// Each end is read in its own calendar: Hebrew 5500 is 1739/40.
		{"BET 1730 AND @#DHEBREW@ 5500", "1735", ""},
		{"1750", "BET 1730 AND @#DHEBREW@ 5500", "error"},
	}
	for _, tt := range tests {
		t.Run(tt.birth+" / "+tt.death, func(t *testing.T) {
			f := newHealthFixture()
			f.savePerson(t, domain.MainBranchID, uuid.New(), "Ann", tt.birth, tt.death)
			page, err := f.validation.GetValidationIssues(f.ctx, "", 0, 0)
			require.NoError(t, err)
			var got []string
			for _, issue := range page.Issues {
				if issue.Code == "DEATH_BEFORE_BIRTH" {
					got = append(got, issue.Severity)
				}
			}
			var want []string
			if tt.want != "" {
				want = []string{tt.want}
			}
			assert.Equal(t, want, got)
		})
	}
}

// An age is checked over the span a range date allows, so a range is not read
// as its first year alone (#2235).
func TestValidation_ImpossibleAgeWithRangeDates(t *testing.T) {
	tests := []struct {
		birth, death, want string
	}{
		{"1800", "1950", "age of up to 150 years exceeds maximum reasonable age of 120"},
		{"1800", "BET 1850 AND 1950", "age of up to 150 years exceeds maximum reasonable age of 120"},
		{"BEF 1800", "1950", "age of at least 149 years exceeds maximum reasonable age of 120"},
		{"1800", "AFT 1950", "age of at least 149 years exceeds maximum reasonable age of 120"},
		{"1800", "BEF 1950", "age of up to 150 years exceeds maximum reasonable age of 120"},
		{"1800", "AFT 1850", ""},
		{"AFT 1800", "1850", ""},
		{"BET 1730 AND @#DHEBREW@ 5500", "1800", ""},
	}
	for _, tt := range tests {
		t.Run(tt.birth+" / "+tt.death, func(t *testing.T) {
			f := newHealthFixture()
			f.savePerson(t, domain.MainBranchID, uuid.New(), "Ann", tt.birth, tt.death)
			page, err := f.validation.GetValidationIssues(f.ctx, "", 0, 0)
			require.NoError(t, err)
			got := ""
			for _, issue := range page.Issues {
				if issue.Code == "IMPOSSIBLE_AGE" {
					got = issue.Message
				}
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// Only two exact dates rule a duplicate pair out: a bounded or range date is
// not read as its first year alone (#2235).
func TestFindDuplicates_OnlyExactDatesContradict(t *testing.T) {
	tests := []struct {
		name                           string
		birth1, death1, birth2, death2 string
		want                           int
	}{
		{"exact deaths three years apart", "1809", "1850", "1809", "1853", 0},
		{"exact deaths two years apart", "1809", "1850", "1809", "1852", 1},
		{"exact births three years apart", "1809", "", "1812", "", 0},
		{"death before", "ABT 1808", "BEF 1850", "10 AUG 1809", "17 OCT 1880", 1},
		{"death after", "1809", "AFT 1850", "1809", "1880", 1},
		{"death between", "1809", "BET 1850 AND 1890", "1809", "1880", 1},
		{"death from", "1809", "FROM 1850", "1809", "1880", 1},
		{"death from and to", "1809", "FROM 1850 TO 1890", "1809", "1880", 1},
		{"death to", "1809", "TO 1850", "1809", "1880", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newHealthFixture()
			f.savePerson(t, domain.MainBranchID, uuid.New(), "Carla", tt.birth1, tt.death1)
			f.savePerson(t, domain.MainBranchID, uuid.New(), "Carla", tt.birth2, tt.death2)
			pairs, total, err := f.validation.FindDuplicates(f.ctx, 10, 0)
			require.NoError(t, err)
			assert.Equal(t, tt.want, total)
			assert.Len(t, pairs, tt.want)
		})
	}
}
