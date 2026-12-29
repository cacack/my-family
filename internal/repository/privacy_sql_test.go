package repository_test

import (
	"testing"
	"time"

	"github.com/cacack/my-family/internal/repository"
)

// The builders' text, with a made-up dialect to show where its two parts go.
// What the conditions select is tested on each database by
// TestPrivacy_GoAndSQLFormsAgree (internal/integration).
func TestPrivacySQL(t *testing.T) {
	s := repository.PrivacySQL{
		DeathEvidence: "<evidence>",
		DateLiteral:   func(d time.Time) string { return "<" + d.Format(time.DateOnly) + ">" },
	}
	const (
		values     = "',' || REPLACE(LOWER(COALESCE(restriction, '')), ' ', '') || ','"
		notPrivate = " AND NOT (" + values + " LIKE '%,confidential,%' OR " + values + " LIKE '%,privacy,%')"
		notLiving  = " AND (COALESCE(living_override, '') = 'deceased' OR (COALESCE(living_override, '') <> 'living' AND " +
			"(<evidence> OR living_ref_date < <1916-05-04>)))"
		partners = " AND (partner1_id IS NULL OR partner1_id IN (SELECT id FROM shown_persons))" +
			" AND (partner2_id IS NULL OR partner2_id IN (SELECT id FROM shown_persons))"
	)
	cutoff := time.Date(1916, 5, 4, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name                   string
		privacy                repository.Privacy
		record, person, family string
		conds                  int
	}{
		{"hides nothing", repository.Privacy{}, "", "", partners, 0},
		{"private", repository.Privacy{HidePrivate: true}, notPrivate, notPrivate, notPrivate + partners, 1},
		{"living", repository.Privacy{HideLiving: true, LivingCutoff: cutoff}, "", notLiving, partners, 1},
		{
			"private and living", repository.Privacy{HidePrivate: true, HideLiving: true, LivingCutoff: cutoff},
			notPrivate, notPrivate + notLiving, notPrivate + partners, 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s.Record(tt.privacy); got != tt.record {
				t.Errorf("Record = %q, want %q", got, tt.record)
			}
			if got := s.Person(tt.privacy); got != tt.person {
				t.Errorf("Person = %q, want %q", got, tt.person)
			}
			if got := s.ShownFamily(tt.privacy); got != tt.family {
				t.Errorf("ShownFamily = %q, want %q", got, tt.family)
			}
			if got := len(s.PersonConds(tt.privacy)); got != tt.conds {
				t.Errorf("PersonConds has %d conditions, want %d", got, tt.conds)
			}
		})
	}
}
