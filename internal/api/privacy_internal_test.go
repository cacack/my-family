package api

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// The JSON export's person converter carries the living verdict, the override
// and the private flag, as GET /persons does (ADR-008).
func TestConvertReadModelPersonToGenerated_CarriesPrivacy(t *testing.T) {
	cutoff := repository.DefaultTreeSettings().LivingCutoff(time.Now())
	private := convertReadModelPersonToGenerated(repository.PersonReadModel{
		ID:             uuid.New(),
		Restriction:    "confidential",
		LivingOverride: domain.LivingOverrideDeceased,
	}, cutoff)
	if private.Private == nil || !*private.Private {
		t.Errorf("Private = %v, want true", private.Private)
	}
	if private.Living == nil || *private.Living {
		t.Errorf("Living = %v, want false", private.Living)
	}
	if private.LivingOverride == nil || *private.LivingOverride != LivingOverrideDeceased {
		t.Errorf("LivingOverride = %v, want deceased", private.LivingOverride)
	}

	public := convertReadModelPersonToGenerated(repository.PersonReadModel{ID: uuid.New()}, cutoff)
	if public.Private != nil {
		t.Errorf("Private = %v, want omitted", *public.Private)
	}
	if public.Living == nil || !*public.Living {
		t.Errorf("Living = %v, want true for a person with no dates", public.Living)
	}
	if public.LivingOverride == nil || *public.LivingOverride != LivingOverrideAuto {
		t.Errorf("LivingOverride = %v, want auto", public.LivingOverride)
	}
}

// The living verdict follows the cutoff it is given, which the tree's
// threshold sets (ADR-008 §6).
func TestConvertReadModelPersonToGenerated_JudgesLivingAtTheCutoff(t *testing.T) {
	born := time.Date(1930, 6, 1, 0, 0, 0, 0, time.UTC)
	rm := repository.PersonReadModel{ID: uuid.New(), LivingRefDate: &born}
	now := time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)
	for years, want := range map[int]bool{110: true, 90: false} {
		cutoff := repository.TreeSettings{LivingThresholdYears: years}.LivingCutoff(now)
		if got := convertReadModelPersonToGenerated(rm, cutoff).Living; got == nil || *got != want {
			t.Errorf("born 1930, threshold %d: Living = %v, want %v", years, got, want)
		}
	}
}

// A search hit carries every privacy mark of its person, and a placeholder's
// living verdict is omitted, as on Person (ADR-008 §3).
func TestConvertSearchResults_CarriesMarks(t *testing.T) {
	tests := []struct {
		name                      string
		marks                     query.PersonMarks
		living, private, redacted *bool
	}{
		{name: "deceased", living: new(false)},
		{name: "living and private", marks: query.PersonMarks{Living: true, Private: true}, living: new(true), private: new(true)},
		{name: "placeholder", marks: query.PersonMarks{Living: true, Redacted: true}, redacted: new(true)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items := convertSearchResults([]query.SearchResult{{Person: query.Person{ID: uuid.New(), PersonMarks: tt.marks}}})
			if len(items) != 1 {
				t.Fatalf("len(items) = %d, want 1", len(items))
			}
			got := items[0]
			for _, f := range []struct {
				field     string
				got, want *bool
			}{
				{"living", got.Living, tt.living},
				{"private", got.Private, tt.private},
				{"redacted", got.Redacted, tt.redacted},
			} {
				if (f.got == nil) != (f.want == nil) || (f.got != nil && *f.got != *f.want) {
					t.Errorf("%s = %s, want %s", f.field, stringOfFlag(f.got), stringOfFlag(f.want))
				}
			}
		})
	}
}

// stringOfFlag spells an optional flag for a test failure.
func stringOfFlag(b *bool) string {
	switch {
	case b == nil:
		return "omitted"
	case *b:
		return "true"
	default:
		return "false"
	}
}

// Every converter to a full person sends the same marks, and a placeholder
// sends neither the living verdict nor the override.
func TestConvertPerson_CarriesMarks(t *testing.T) {
	cutoff := time.Date(1916, time.January, 1, 0, 0, 0, 0, time.UTC)
	for name, visibility := range map[string]repository.Visibility{
		"shown":       repository.Visible,
		"placeholder": repository.Hidden,
	} {
		t.Run(name, func(t *testing.T) {
			rm := repository.PersonReadModel{ID: uuid.New(), Restriction: domain.RestrictionConfidential, Visibility: visibility}
			p := query.Person{ID: rm.ID, PersonMarks: query.MarksOfPerson(&rm, cutoff)}
			detail := convertQueryPersonDetailToGenerated(&query.PersonDetail{Person: p})
			redacted := visibility != repository.Visible

			for surface, got := range map[string]Person{
				"query person": convertQueryPersonToGenerated(p),
				"read model":   convertReadModelPersonToGenerated(rm, cutoff),
				"person detail": {
					Living: detail.Living, LivingOverride: detail.LivingOverride,
					Private: detail.Private, Redacted: detail.Redacted,
				},
			} {
				if got.Private == nil || !*got.Private {
					t.Errorf("%s: private = %v, want true", surface, got.Private)
				}
				if (got.Redacted != nil) != redacted || (redacted && !*got.Redacted) {
					t.Errorf("%s: redacted = %v, want set %v", surface, got.Redacted, redacted)
				}
				if redacted {
					if got.Living != nil || got.LivingOverride != nil {
						t.Errorf("%s: placeholder sends living %v, override %v", surface, got.Living, got.LivingOverride)
					}
					continue
				}
				if got.Living == nil || !*got.Living {
					t.Errorf("%s: living = %v, want true", surface, got.Living)
				}
				if got.LivingOverride == nil || *got.LivingOverride != LivingOverrideAuto {
					t.Errorf("%s: living override = %v, want auto", surface, got.LivingOverride)
				}
			}
		})
	}
}
