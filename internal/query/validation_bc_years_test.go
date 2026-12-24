package query

import (
	"testing"

	"github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
)

// Ages the validator computes across BC and AD count no year 0: 10 BC to
// AD 10 is 19 years (#1066).
func TestValidatorDate_YearsAcrossBCAndAD(t *testing.T) {
	tests := []struct {
		from, to string
		want     int
	}{
		{"10 BC", "10", 19},
		{"1 JAN 10 BC", "1 JAN 10", 19},
		{"2 BC", "1", 2},
		{"44 BC", "10 BC", 34},
		{"1850", "1920", 70},
	}
	for _, tt := range tests {
		t.Run(tt.from+" to "+tt.to, func(t *testing.T) {
			years, _, err := gedcom.YearsBetween(validatorDate(tt.from), validatorDate(tt.to))
			require.NoError(t, err)
			assert.Equal(t, tt.want, years)
		})
	}
}

func TestValidatorDate(t *testing.T) {
	d := validatorDate("15 MAR 44 BC")
	require.NotNil(t, d)
	assert.Equal(t, gedcom.Date{Original: "15 MAR 44 BC", Year: 44, Month: 3, Day: 15, IsBC: true}, *d)

	assert.True(t, validatorDate("10 BC").IsBefore(validatorDate("10")))
	assert.True(t, validatorDate("44 BC").IsBefore(validatorDate("10 BC")))

	assert.Nil(t, validatorDate("(about the time of the war)"))
	assert.Nil(t, validatorDate(""))
}

// Every stored form reaches the validator as gedcom-go itself parses it, with
// its modifier, calendar and end date (#2235).
func TestValidatorDate_QualifiersAndEndDates(t *testing.T) {
	tests := []struct {
		raw       string
		qualifier domain.DateQualifier
		modifier  gedcom.DateModifier
		end       *gedcom.Date
	}{
		{"1850", domain.DateExact, gedcom.ModifierNone, nil},
		{"ABT 1850", domain.DateAbout, gedcom.ModifierAbout, nil},
		{"CAL 1850", domain.DateCalc, gedcom.ModifierCalculated, nil},
		{"EST 1850", domain.DateEst, gedcom.ModifierEstimated, nil},
		{"BEF 5 MAR 1850", domain.DateBef, gedcom.ModifierBefore, nil},
		{"AFT MAR 1850", domain.DateAft, gedcom.ModifierAfter, nil},
		{"TO 1850", domain.DateTo, gedcom.ModifierTo, nil},
		{"FROM 1850", domain.DateFrom, gedcom.ModifierFrom, nil},
		{"FROM 1850 TO 2 JUN 1860", domain.DateFrom, gedcom.ModifierFromTo, &gedcom.Date{Year: 1860, Month: 6, Day: 2}},
		{"BET 1850 AND JUN 1860", domain.DateBet, gedcom.ModifierBetween, &gedcom.Date{Year: 1860, Month: 6}},
		{"BET 44 BC AND 10 BC", domain.DateBet, gedcom.ModifierBetween, &gedcom.Date{Year: 10, IsBC: true}},
		{
			"BET @#DJULIAN@ 1700 AND @#DGREGORIAN@ 1710", domain.DateBet, gedcom.ModifierBetween,
			&gedcom.Date{Year: 1710},
		},
		{
			"BET 1740 AND @#DHEBREW@ 5510", domain.DateBet, gedcom.ModifierBetween,
			&gedcom.Date{Year: 5510, Calendar: gedcom.CalendarHebrew},
		},
		{"INT 1850", domain.DateInt, gedcom.ModifierInterpreted, nil},
		// A dual year is its later year before 25 March and its first year from
		// then on.
		{"1 FEB 1700/01", domain.DateExact, gedcom.ModifierNone, nil},
		{"1 APR 1700/01", domain.DateExact, gedcom.ModifierNone, nil},
		{"ABT 1700/01", domain.DateAbout, gedcom.ModifierAbout, nil},
		{"45/44 BC", domain.DateExact, gedcom.ModifierNone, nil},
		{
			"BET 1 JAN 1700 AND 1 FEB 1700/01", domain.DateBet, gedcom.ModifierBetween,
			&gedcom.Date{Year: 1700, Month: 2, Day: 1, DualYear: 1701},
		},
		{
			"BET 1 JAN 1700 AND 1 APR 1700/01", domain.DateBet, gedcom.ModifierBetween,
			&gedcom.Date{Year: 1700, Month: 4, Day: 1, DualYear: 1701},
		},
		{
			"FROM 1 APR 1699/00 TO 1705", domain.DateFrom, gedcom.ModifierFromTo,
			&gedcom.Date{Year: 1705},
		},
	}
	covered := make(map[domain.DateQualifier]bool)
	for _, tt := range tests {
		covered[tt.qualifier] = true
		t.Run(tt.raw, func(t *testing.T) {
			require.Equal(t, tt.qualifier, domain.ParseGenDate(tt.raw).Qualifier)
			got := validatorDate(tt.raw)
			require.NotNil(t, got)
			assert.Equal(t, tt.modifier, got.Modifier)
			assert.Equal(t, tt.end, got.EndDate)

			// "INT 1850" has no phrase, so gedcom-go does not parse it.
			if tt.qualifier == domain.DateInt {
				return
			}
			parsed, err := gedcom.ParseDate(tt.raw)
			require.NoError(t, err)
			gotEarliest, gotLatest, gotOK := got.Bounds()
			earliest, latest, ok := parsed.Bounds()
			assert.Equal(t, []any{earliest, latest, ok}, []any{gotEarliest, gotLatest, gotOK})
			assert.Equal(t, parsed.Modifier, got.Modifier)
		})
	}
	for _, q := range domain.AllDateQualifiers() {
		assert.True(t, covered[q], "no case for qualifier %q", q)
	}
}
