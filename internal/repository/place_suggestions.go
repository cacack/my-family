package repository

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Reasons a place suggestion gives (#1741): which rule makes two keys equal.
const (
	// SuggestionAccents: the keys differ in accents ("köln" and "koln").
	SuggestionAccents = "accents"
	// SuggestionCompatibility: the keys differ in Unicode compatibility
	// characters, such as a ligature or a full-width letter ("ﬁ" and "fi").
	SuggestionCompatibility = "compatibility"
	// SuggestionSpaces: the keys differ in runs of inner spaces
	// ("new  york" and "new york").
	SuggestionSpaces = "spaces"
)

// suggestionRule is one of the equality rules of a place suggestion.
type suggestionRule struct {
	reason string
	apply  func(string) string
}

// suggestionRules are applied in this order: compatibility first, so a
// compatibility space joins its neighbors before spaces collapse.
var suggestionRules = []suggestionRule{
	{SuggestionCompatibility, norm.NFKC.String},
	{SuggestionAccents, stripAccents},
	{SuggestionSpaces, collapseSpaces},
}

// stripAccents removes the nonspacing marks on Latin, Greek and Cyrillic
// letters from s's canonical decomposition and recomposes the rest, so
// "köln" is "koln". A letter with no decomposition, such as "ø" or "ß", is
// kept, and so is a mark on any other script's letter: in Devanagari or
// Hebrew a nonspacing mark can be a vowel that tells two names apart.
func stripAccents(s string) string {
	accented := false // the last letter is one whose marks are accents
	return norm.NFC.String(strings.Map(func(r rune) rune {
		if !unicode.Is(unicode.Mn, r) {
			accented = unicode.In(r, unicode.Latin, unicode.Greek, unicode.Cyrillic)
			return r
		}
		if accented {
			return -1
		}
		return r
	}, norm.NFD.String(s)))
}

// collapseSpaces replaces each run of white space in s with one space.
func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// suggestionKey is key with the given rules applied in order, then
// case-folded again (PlaceKey's fold), since a compatibility character can
// decompose to a capital ("ℌ" to "H").
func suggestionKey(key string, rules []suggestionRule) string {
	for _, r := range rules {
		key = r.apply(key)
	}
	return strings.Map(foldRune, key)
}

// suggestionReasons returns the reasons two keys that suggestionKey makes
// equal are suggested, in the order of suggestionRules: each rule without
// which they would differ. When no single rule is needed, because another
// rule does its work too, it is every rule that changes either key.
func suggestionReasons(a, b string) []string {
	var reasons []string
	for i, r := range suggestionRules {
		others := slices.Delete(slices.Clone(suggestionRules), i, i+1)
		if suggestionKey(a, others) != suggestionKey(b, others) {
			reasons = append(reasons, r.reason)
		}
	}
	if len(reasons) > 0 {
		return reasons
	}
	for _, r := range suggestionRules {
		if r.apply(a) != a || r.apply(b) != b {
			reasons = append(reasons, r.reason)
		}
	}
	return reasons
}

// PlaceDismissalReadModel is a row of place_dismissals (#1741): two places an
// editor said are not one place, by key, Key sorting before OtherKey. The
// table is MAIN-ONLY (PL-005) and holds keys, as place_aliases does.
type PlaceDismissalReadModel struct {
	Key      string
	OtherKey string
}

// NewPlaceDismissal returns the row for the pair of keys a and b, in order.
func NewPlaceDismissal(a, b string) PlaceDismissalReadModel {
	if b < a {
		a, b = b, a
	}
	return PlaceDismissalReadModel{Key: a, OtherKey: b}
}

// PlaceSuggestion is a pair of places that may be one place (#1741): Place,
// the one with fewer records, would be joined to Target with an alias.
// Reasons say which rules make their keys equal; Count is the number of
// records the two places count together.
type PlaceSuggestion struct {
	Place   PlaceReadModel
	Target  PlaceReadModel
	Reasons []string
	Count   int
}

// PlaceSuggestions pairs the places of a list (ListPlaces) whose keys are
// equal once accents are removed, Unicode compatibility characters are
// normalized and runs of inner spaces are collapsed (#1741). Nothing looser
// pairs them: edit distance and abbreviations are left out. An absorbed
// place is not paired, as it is already an alias, and neither is a pair in
// dismissals. The list holds only the places the reader may see, so no pair
// names a hidden place (ADR-009 §10). In each pair the place with more
// records is the target, ties going to the bytewise smaller key. Pairs sort
// by Count, highest first, then by the target's and the place's key. It is
// shared by every store so the suggestions are the same on each (DB-001).
func PlaceSuggestions(places []PlaceReadModel, dismissals []PlaceDismissalReadModel) []PlaceSuggestion {
	dismissed := make(map[PlaceDismissalReadModel]bool, len(dismissals))
	for _, d := range dismissals {
		dismissed[d] = true
	}
	groups := make(map[string][]PlaceReadModel)
	for _, p := range places {
		if p.ResolvesTo != nil || p.Key == "" {
			continue
		}
		k := suggestionKey(p.Key, suggestionRules)
		groups[k] = append(groups[k], p)
	}

	var suggestions []PlaceSuggestion
	for _, group := range groups {
		for i := range group {
			for j := i + 1; j < len(group); j++ {
				a, b := group[i], group[j]
				if dismissed[NewPlaceDismissal(a.Key, b.Key)] {
					continue
				}
				if b.Count > a.Count || b.Count == a.Count && b.Key < a.Key {
					a, b = b, a
				}
				suggestions = append(suggestions, PlaceSuggestion{
					Place: b, Target: a, Reasons: suggestionReasons(b.Key, a.Key), Count: a.Count + b.Count,
				})
			}
		}
	}
	slices.SortFunc(suggestions, func(x, y PlaceSuggestion) int {
		return cmp.Or(cmp.Compare(y.Count, x.Count), cmp.Compare(x.Target.Key, y.Target.Key), cmp.Compare(x.Place.Key, y.Place.Key))
	})
	return suggestions
}
