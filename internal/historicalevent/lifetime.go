package historicalevent

// Years is a span of years, both ends inclusive.
type Years struct {
	From int
	To   int
}

// NoLifetime says why a person has no lifetime to match events against.
type NoLifetime string

// The reasons a person has no lifetime.
const (
	NoBirthYear      NoLifetime = "no_birth_year"
	DeathBeforeBirth NoLifetime = "death_before_birth"
)

// Lifetime is the span of years a person's historical events are matched
// against (ADR-012 §3.1), from the narrowest reading of their dates:
// birthYear the latest year the birth allows, deathYear the earliest year the
// death allows, either nil when there is none. With no death year the span
// runs to birthYear plus the living threshold, or to currentYear if that is
// earlier, but never before birthYear (a birth after currentYear gives the
// one year of the birth). reason is set, and the span empty, when there is no birth year or
// the death year is before it.
func Lifetime(birthYear, deathYear *int, thresholdYears, currentYear int) (span Years, reason NoLifetime) {
	if birthYear == nil {
		return Years{}, NoBirthYear
	}
	if deathYear != nil {
		if *deathYear < *birthYear {
			return Years{}, DeathBeforeBirth
		}
		return Years{From: *birthYear, To: *deathYear}, ""
	}
	return Years{From: *birthYear, To: max(*birthYear, min(*birthYear+thresholdYears, currentYear))}, ""
}
