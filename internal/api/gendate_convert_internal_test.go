package api

import (
	"testing"

	"github.com/cacack/my-family/internal/domain"
)

// TestConvertDomainGenDateGregorianEquivalent checks the API GenDate carries a
// Gregorian equivalent for a date in another calendar (#1946), and none for a
// Gregorian date or one that won't convert.
func TestConvertDomainGenDateGregorianEquivalent(t *testing.T) {
	tests := []struct {
		name                string
		date                domain.GenDate
		wantYear, wantMonth int
		wantDay             int // 0 means no day
		wantNone            bool
	}{
		{name: "hebrew year only", date: domain.ParseGenDate("@#DHEBREW@ 5610"), wantYear: 1849},
		{name: "hebrew full date", date: domain.ParseGenDate("@#DHEBREW@ 1 TSH 5610"), wantYear: 1849, wantMonth: 9, wantDay: 17},
		{name: "french republican", date: domain.ParseGenDate("@#DFRENCH R@ 1 VEND 0002"), wantYear: 1793, wantMonth: 9, wantDay: 22},
		{name: "julian dual year", date: domain.ParseGenDate("@#DJULIAN@ 11 FEB 1731/32"), wantYear: 1732, wantMonth: 2, wantDay: 22},
		{name: "range end that won't convert", date: domain.GenDate{Qualifier: domain.DateBet, Calendar: domain.CalendarHebrew, Year: new(5610), Year2: new(5785), Month2: new(14), Calendar2: domain.CalendarHebrew}, wantYear: 1849},
		{name: "gregorian", date: domain.ParseGenDate("12 MAR 1850"), wantNone: true},
		{name: "unrecognized calendar", date: domain.GenDate{Calendar: "DROMAN", Year: new(1850)}, wantNone: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := convertDomainGenDateToGenerated(&tt.date)
			if tt.wantNone {
				if got.GregorianYear != nil || got.GregorianMonth != nil || got.GregorianDay != nil {
					t.Fatalf("want no Gregorian equivalent, got %v/%v/%v", got.GregorianYear, got.GregorianMonth, got.GregorianDay)
				}
				return
			}
			if got.GregorianYear == nil || *got.GregorianYear != tt.wantYear {
				t.Errorf("gregorian_year = %v, want %d", got.GregorianYear, tt.wantYear)
			}
			checkOptional(t, "gregorian_month", got.GregorianMonth, tt.wantMonth)
			checkOptional(t, "gregorian_day", got.GregorianDay, tt.wantDay)
			// The native components stay as entered.
			if got.Year == nil || *got.Year != *tt.date.Year {
				t.Errorf("year = %v, want native %d", got.Year, *tt.date.Year)
			}
		})
	}
}

func checkOptional(t *testing.T, field string, got *int, want int) {
	t.Helper()
	if want == 0 {
		if got != nil {
			t.Errorf("%s = %d, want unset", field, *got)
		}
		return
	}
	if got == nil || *got != want {
		t.Errorf("%s = %v, want %d", field, got, want)
	}
}
