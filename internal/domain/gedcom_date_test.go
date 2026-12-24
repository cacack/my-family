package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gedcomlib "github.com/cacack/gedcom-go/v3/gedcom"
)

func TestGenDate_GedcomDate(t *testing.T) {
	assert.Nil(t, ParseGenDate("").GedcomDate())
	assert.Nil(t, ParseGenDate("(in the war)").GedcomDate())

	// A calendar gedcom-go does not know cannot be placed.
	year := 1850
	assert.Nil(t, GenDate{Year: &year, Calendar: "DROMAN"}.GedcomDate())

	// Each end keeps its own calendar.
	raw := "FROM @#DJULIAN@ 3 FEB 1700 TO @#DGREGORIAN@ MAR 1710"
	assert.Equal(t, &gedcomlib.Date{
		Original: raw, Year: 1700, Month: 2, Day: 3,
		Calendar: gedcomlib.CalendarJulian, Modifier: gedcomlib.ModifierFromTo,
		EndDate: &gedcomlib.Date{Year: 1710, Month: 3},
	}, ParseGenDate(raw).GedcomDate())

	// A range whose end cannot be read is still not an exact date.
	open := ParseGenDate("BET 1850 AND spring").GedcomDate()
	require.NotNil(t, open)
	assert.Equal(t, gedcomlib.ModifierBetween, open.Modifier)
	assert.Nil(t, open.EndDate)

	// Every qualifier has a modifier of its own, so a new one can't be missed.
	seen := make(map[gedcomlib.DateModifier]DateQualifier)
	for _, q := range AllDateQualifiers() {
		modifier, ok := gedcomModifiers[q]
		require.True(t, ok, "no modifier for %q", q)
		assert.Empty(t, seen[modifier], "%q shares a modifier", q)
		seen[modifier] = q
	}
}
