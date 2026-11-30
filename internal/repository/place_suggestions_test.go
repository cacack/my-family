package repository

import (
	"reflect"
	"testing"

	"github.com/google/uuid"
)

// TestPlaceSuggestions is #1741's matching rule: two places are suggested
// when their keys are equal once accents are removed, compatibility
// characters normalized and inner spaces collapsed, each with its reason;
// nothing looser pairs them.
func TestPlaceSuggestions(t *testing.T) {
	place := func(text string, count int) PlaceReadModel {
		key := PlaceKey(text)
		return PlaceReadModel{ID: PlaceID(key), Key: key, Name: text, Spelling: text, Count: count}
	}
	tests := []struct {
		name  string
		a, b  string
		want  []string // reasons; nil when the pair is not suggested
		swaps bool     // b is the target
	}{
		{"accents", "Köln, Germany", "Koln, Germany", []string{SuggestionAccents}, false},
		{"decomposed accent", "Köln, Germany", "Koln, Germany", []string{SuggestionAccents}, false},
		{"inner spaces", "New  York, NY", "New York, NY", []string{SuggestionSpaces}, false},
		{"tab inside a part", "New\tYork, NY", "New York, NY", []string{SuggestionSpaces}, false},
		{"compatibility", "ﬁnland", "Finland", []string{SuggestionCompatibility}, false},
		{"full-width capital", "Ｂoston, MA", "Boston, MA", []string{SuggestionCompatibility}, false},
		{"precomposed and decomposed only", "Köln", "Köln", []string{SuggestionCompatibility, SuggestionAccents}, false},
		{"accent and spaces", "Sankt  Pölten", "Sankt Polten", []string{SuggestionAccents, SuggestionSpaces}, false},
		{"different state", "Boston, MA", "Boston, ME", nil, false},
		{"abbreviation", "Boston, Mass.", "Boston, MA", nil, false},
		{"letter with no decomposition", "Tønder", "Tonder", nil, false},
		{"greek tonos", "Αθήνα", "Αθηνα", []string{SuggestionAccents}, false},
		{"cyrillic short i", "Йошкар-Ола", "Иошкар-Ола", []string{SuggestionAccents}, false},
		{"devanagari vowel sign", "कुल", "कल", nil, false},
		{"hebrew vowel point", "בָּר", "בר", nil, false},
		{"target has more records", "Koln, Germany", "Köln, Germany", []string{SuggestionAccents}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := place(tt.a, 3), place(tt.b, 1)
			if tt.swaps {
				a.Count, b.Count = 1, 3
			}
			got := PlaceSuggestions([]PlaceReadModel{a, b}, nil)
			if a.Key == b.Key || tt.want == nil {
				if len(got) != 0 {
					t.Fatalf("PlaceSuggestions(%q, %q) = %+v, want none", tt.a, tt.b, got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("PlaceSuggestions(%q, %q) = %+v, want one pair", tt.a, tt.b, got)
			}
			absorbed, target := b, a
			if tt.swaps {
				absorbed, target = a, b
			}
			if got[0].Place.ID != absorbed.ID || got[0].Target.ID != target.ID || got[0].Count != 4 ||
				!reflect.DeepEqual(got[0].Reasons, tt.want) {
				t.Errorf("got place %q target %q count %d reasons %v; want place %q target %q count 4 reasons %v",
					got[0].Place.Key, got[0].Target.Key, got[0].Count, got[0].Reasons, absorbed.Key, target.Key, tt.want)
			}
		})
	}
}

// TestPlaceSuggestions_ListRules covers what the list leaves out and how it
// sorts: an absorbed place, a dismissed pair (in either order) and a place
// with no key are never paired; three spellings give every pair; ties in
// count go to the smaller key; pairs sort by records affected.
func TestPlaceSuggestions_ListRules(t *testing.T) {
	place := func(key string, count int) PlaceReadModel {
		return PlaceReadModel{ID: PlaceID(key), Key: key, Name: key, Count: count}
	}
	target := uuid.New()
	absorbed := place("zürich", 9)
	absorbed.ResolvesTo = &target
	places := []PlaceReadModel{
		place("köln", 2), place("koln", 2), place("kö ln", 1),
		place("new  york", 5), place("new york", 7),
		absorbed, place("zurich", 1),
		place("münchen", 4), place("munchen", 4),
		{Key: ""},
	}
	got := PlaceSuggestions(places, []PlaceDismissalReadModel{NewPlaceDismissal("munchen", "münchen")})
	type pair struct{ place, target string }
	var pairs []pair
	for _, s := range got {
		pairs = append(pairs, pair{s.Place.Key, s.Target.Key})
	}
	want := []pair{{"new  york", "new york"}, {"köln", "koln"}}
	if !reflect.DeepEqual(pairs, want) {
		t.Errorf("pairs = %v, want %v", pairs, want)
	}

	if d := NewPlaceDismissal("b", "a"); d.Key != "a" || d.OtherKey != "b" {
		t.Errorf("NewPlaceDismissal(b, a) = %+v, want keys in order", d)
	}
}
