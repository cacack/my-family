package historicalevent_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/historicalevent"
	"github.com/cacack/my-family/internal/repository"
)

// The bundled data is well formed: every event and country passes Parse, and
// every country an event lists exists.
func TestBundled(t *testing.T) {
	set, err := historicalevent.Bundled()
	if err != nil {
		t.Fatalf("bundled set: %v", err)
	}
	all := set.Between(-10000, 10000)
	if len(all) == 0 {
		t.Fatal("bundled set has no events")
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].StartYear > all[i].StartYear {
			t.Errorf("events out of order: %s before %s", all[i-1].ID, all[i].ID)
		}
	}
	civilWar := set.Between(1863, 1863)
	if !containsID(civilWar, "wikidata:Q8676") {
		t.Errorf("Between(1863, 1863) = %v, want the American Civil War", ids(civilWar))
	}
	// A country's first name is its display name, so reordering names in
	// countries.json changes what users see.
	e, ok := set.Event("wikidata:Q8676")
	want := []string{"United States of America", "Confederate States of America"}
	if !ok || !slices.Equal(e.CountryNames(), want) {
		t.Errorf("Civil War CountryNames = %q, want %q", e.CountryNames(), want)
	}
}

func TestParseRejects(t *testing.T) {
	const country = `[{"id":"Q30","names":["United States","USA"]}]`
	const event = `{"id":"wikidata:Q8676","wikidata":"Q8676","name":"American Civil War","start_year":1861,"end_year":1865,"category":"war","countries":["Q30"]}`
	if _, err := historicalevent.Parse([]byte("["+event+"]"), []byte(country)); err != nil {
		t.Fatalf("valid set rejected: %v", err)
	}
	for _, tc := range []struct{ name, events, countries, want string }{
		{"unknown field", `[{"id":"wikidata:Q1","wikidata":"Q1","name":"x","start_year":1,"category":"war","countries":[],"region":"x"}]`, country, "unknown field"},
		{"bad item", strings.Replace(event, `"wikidata":"Q8676"`, `"wikidata":"8676"`, 1), country, "not a Wikidata item"},
		{"id mismatch", strings.Replace(event, `"id":"wikidata:Q8676"`, `"id":"wikidata:Q1"`, 1), country, "id is not"},
		{"no name", strings.Replace(event, `"American Civil War"`, `" "`, 1), country, "no name"},
		{"no start", strings.Replace(event, `"start_year":1861`, `"start_year":0`, 1), country, "no start year"},
		{"end before start", strings.Replace(event, `"end_year":1865`, `"end_year":1860`, 1), country, "not after start"},
		{"end is start", strings.Replace(event, `"end_year":1865`, `"end_year":1861`, 1), country, "not after start"},
		{"bad category", strings.Replace(event, `"war"`, `"battle"`, 1), country, "category"},
		{"other category", strings.Replace(event, `"war"`, `"other"`, 1), country, "only for events entered"},
		{"no countries list", strings.Replace(event, `,"countries":["Q30"]`, ``, 1), country, "no countries list"},
		{"unknown country", strings.Replace(event, `["Q30"]`, `["Q183"]`, 1), country, "not in the countries list"},
		{"country twice in event", strings.Replace(event, `["Q30"]`, `["Q30","Q30"]`, 1), country, "listed twice"},
		{"event twice", "[" + event + "," + event + "]", country, "listed twice"},
		{"country bad id", "[]", `[{"id":"US","names":["USA"]}]`, "not a Wikidata item"},
		{"country twice", "[]", `[{"id":"Q30","names":["USA"]},{"id":"Q30","names":["US"]}]`, "listed twice"},
		{"country no names", "[]", `[{"id":"Q30","names":[]}]`, "no names"},
		{"comma in name", "[]", `[{"id":"Q884","names":["Korea, Republic of"]}]`, "not one place part"},
		{"empty name", "[]", `[{"id":"Q884","names":[" "]}]`, "not one place part"},
		{"shared name", "[]", `[{"id":"Q30","names":["USA"]},{"id":"Q31","names":["usa"]}]`, "also a name of Q30"},
		{"bad events json", "{", country, "events"},
		{"bad countries json", "[]", "{", "countries"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := tc.events
			if !strings.HasPrefix(events, "[") && events != "{" {
				events = "[" + events + "]"
			}
			_, err := historicalevent.Parse([]byte(events), []byte(tc.countries))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func testSet(t *testing.T) *historicalevent.Set {
	t.Helper()
	set, err := historicalevent.Parse([]byte(`[
		{"id":"wikidata:Q8676","wikidata":"Q8676","name":"American Civil War","start_year":1861,"end_year":1865,"category":"war","countries":["Q30"]},
		{"id":"wikidata:Q46083","wikidata":"Q46083","name":"Franco-Prussian War","start_year":1870,"end_year":1871,"category":"war","countries":["Q142","Q27306"]},
		{"id":"wikidata:Q70520","wikidata":"Q70520","name":"Great Chicago Fire","start_year":1871,"category":"disaster","countries":["Q30"]},
		{"id":"wikidata:Q178275","wikidata":"Q178275","name":"1918–1920 flu pandemic","start_year":1918,"end_year":1920,"category":"epidemic","countries":[]}
	]`), []byte(`[
		{"id":"Q30","names":["United States","USA"]},
		{"id":"Q142","names":["France"]},
		{"id":"Q27306","names":["Prussia"]}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestEvent(t *testing.T) {
	set := testSet(t)
	fire := set.Between(1871, 1871)
	if got := ids(fire); strings.Join(got, " ") != "wikidata:Q46083 wikidata:Q70520" {
		t.Fatalf("Between(1871, 1871) = %v", got)
	}
	if fire[1].LastYear() != 1871 || fire[0].LastYear() != 1871 {
		t.Errorf("LastYear = %d, %d; want 1871, 1871", fire[0].LastYear(), fire[1].LastYear())
	}
	if got := fire[1].SourceURL(); got != "https://www.wikidata.org/wiki/Q70520" {
		t.Errorf("SourceURL = %q", got)
	}
}

// CountryNames are each listed country's first name, in the event's order,
// and none for a worldwide event (#2102).
func TestCountryNames(t *testing.T) {
	set := testSet(t)
	for id, want := range map[string][]string{
		"wikidata:Q46083":  {"France", "Prussia"},
		"wikidata:Q70520":  {"United States"},
		"wikidata:Q178275": {},
	} {
		e, ok := set.Event(id)
		if !ok {
			t.Fatalf("Event(%s) not found", id)
		}
		if got := e.CountryNames(); !slices.Equal(got, want) {
			t.Errorf("%s: CountryNames = %q, want %q", id, got, want)
		}
	}
}

func TestBetweenIsInclusive(t *testing.T) {
	set := testSet(t)
	for _, tc := range []struct {
		from, to int
		want     string
	}{
		{1800, 1860, ""},
		{1800, 1861, "wikidata:Q8676"},   // starts in the last year
		{1865, 1869, "wikidata:Q8676"},   // ends in the first year
		{1866, 1869, ""},                 // between events
		{1872, 1917, ""},                 // a point in time is one year
		{1920, 1920, "wikidata:Q178275"}, // a single-year span
		{1860, 1918, "wikidata:Q8676 wikidata:Q46083 wikidata:Q70520 wikidata:Q178275"},
	} {
		if got := strings.Join(ids(set.Between(tc.from, tc.to)), " "); got != tc.want {
			t.Errorf("Between(%d, %d) = %q, want %q", tc.from, tc.to, got, tc.want)
		}
	}
}

func TestMatching(t *testing.T) {
	set := testSet(t)
	aliases := repository.PlaceAliases{"deutschland": "prussia", "the states": "usa"}
	for _, tc := range []struct {
		name   string
		places []string
		want   string
	}{
		{"other country sees only worldwide", []string{"france"}, "wikidata:Q46083 wikidata:Q178275"},
		{"no places sees only worldwide", nil, "wikidata:Q178275"},
		{"listed name", []string{"usa"}, "wikidata:Q8676 wikidata:Q70520 wikidata:Q178275"},
		{"one-part place matches nothing", []string{"boston"}, "wikidata:Q178275"},
		// A top-level place aliased to a listed name: the walk resolves the
		// place's own key, and the country's name resolves to it unchanged.
		{"place aliased to a listed name", []string{"prussia"}, "wikidata:Q46083 wikidata:Q178275"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			places := map[string]bool{}
			for _, p := range tc.places {
				places[p] = true
			}
			if got := strings.Join(ids(set.Matching(1850, 1950, places, aliases)), " "); got != tc.want {
				t.Errorf("Matching = %q, want %q", got, tc.want)
			}
		})
	}
	// A listed name aliased to the place's spelling matches it too.
	got := ids(set.Matching(1861, 1861, map[string]bool{"the states": true}, repository.PlaceAliases{"usa": "the states"}))
	if strings.Join(got, " ") != "wikidata:Q8676" {
		t.Errorf("Matching through an alias of the listed name = %v", got)
	}
}

// A user-entered event's countries are matched by the bundled set's rule
// (ADR-012 §3, #1893), and a name of a listed country stands for that
// country.
func TestNamesMatch(t *testing.T) {
	set := testSet(t)
	aliases := repository.PlaceAliases{"deutschland": "prussia"}
	for _, tc := range []struct {
		name   string
		names  []string
		places []string
		want   bool
	}{
		{"no countries is worldwide", nil, nil, true},
		{"a name that is the place", []string{"Scotland"}, []string{"scotland"}, true},
		{"case and spacing are ignored", []string{" scotland "}, []string{"scotland"}, true},
		{"another country", []string{"Scotland"}, []string{"england"}, false},
		{"no places", []string{"Scotland"}, nil, false},
		{"a listed country's other name", []string{"USA"}, []string{"united states"}, true},
		{"one of several names", []string{"France", "USA"}, []string{"usa"}, true},
		{"an alias of the name", []string{"Deutschland"}, []string{"prussia"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			places := map[string]bool{}
			for _, p := range tc.places {
				places[p] = true
			}
			if got := set.NamesMatch(tc.names, places, aliases); got != tc.want {
				t.Errorf("NamesMatch(%q, %v) = %v, want %v", tc.names, tc.places, got, tc.want)
			}
		})
	}
}

func TestSetEvent(t *testing.T) {
	set := testSet(t)
	if e, ok := set.Event("wikidata:Q8676"); !ok || e.Name != "American Civil War" {
		t.Errorf("Event(wikidata:Q8676) = %+v, %v", e, ok)
	}
	if _, ok := set.Event("wikidata:Q1"); ok {
		t.Error("Event(wikidata:Q1) found, want none")
	}
}

func TestLifetime(t *testing.T) {
	year := func(y int) *int { return &y }
	for _, tc := range []struct {
		name         string
		birth, death *int
		want         historicalevent.Years
		wantNoReason historicalevent.NoLifetime
	}{
		{"birth to death", year(1850), year(1910), historicalevent.Years{From: 1850, To: 1910}, ""},
		{"died the year born", year(1850), year(1850), historicalevent.Years{From: 1850, To: 1850}, ""},
		{"no death: birth plus threshold", year(1800), nil, historicalevent.Years{From: 1800, To: 1910}, ""},
		{"no death: this year when earlier", year(1950), nil, historicalevent.Years{From: 1950, To: 2026}, ""},
		{"no death: born after this year", year(2100), nil, historicalevent.Years{From: 2100, To: 2100}, ""},
		{"no birth", nil, year(1900), historicalevent.Years{}, historicalevent.NoBirthYear},
		{"death before birth", year(1900), year(1899), historicalevent.Years{}, historicalevent.DeathBeforeBirth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := historicalevent.Lifetime(tc.birth, tc.death, 110, 2026)
			if got != tc.want || reason != tc.wantNoReason {
				t.Errorf("Lifetime = %v, %q; want %v, %q", got, reason, tc.want, tc.wantNoReason)
			}
		})
	}
}

func ids(events []historicalevent.Event) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.ID
	}
	return out
}

func containsID(events []historicalevent.Event, id string) bool {
	for _, e := range events {
		if e.ID == id {
			return true
		}
	}
	return false
}
