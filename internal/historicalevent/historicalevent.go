// Package historicalevent is the bundled set of historical events (wars,
// epidemics, famines and the like) shown beside a person's own events on
// their timeline (ADR-012). The set is drawn from Wikidata (CC0), embedded in
// the binary and read-only: it has no events, projections or tables.
package historicalevent

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

//go:embed data/events.json data/countries.json
var data embed.FS

// Category is the kind of a historical event (ADR-012 §2), bundled or
// user-entered.
type Category = domain.HistoricalEventCategory

// The categories an event may have.
const (
	CategoryWar       = domain.HistoricalEventWar
	CategoryEpidemic  = domain.HistoricalEventEpidemic
	CategoryFamine    = domain.HistoricalEventFamine
	CategoryDisaster  = domain.HistoricalEventDisaster
	CategoryMigration = domain.HistoricalEventMigration
	CategoryPolitical = domain.HistoricalEventPolitical
	CategoryLaw       = domain.HistoricalEventLaw
	CategoryOther     = domain.HistoricalEventOther
)

// Event is one historical event of the bundled set.
type Event struct {
	// ID is "wikidata:" plus Wikidata, stable across releases.
	ID string `json:"id"`
	// Wikidata is the ID of the Wikidata item the event was drawn from.
	Wikidata  string   `json:"wikidata"`
	Name      string   `json:"name"`
	StartYear int      `json:"start_year"`
	EndYear   *int     `json:"end_year,omitempty"`
	Category  Category `json:"category"`
	// Countries are the IDs of the countries it applied to; empty means
	// worldwide.
	Countries []string `json:"countries"`
	// countryNames are the readable names of Countries, in order: each
	// country's first name. Parse sets them.
	countryNames []string
}

// CountryNames are the readable names of the countries the event applied to,
// such as "United States of America", in the order it lists them; empty means
// worldwide (#2102). The slice is shared with the set; callers must not
// modify it.
func (e Event) CountryNames() []string {
	return e.countryNames
}

// LastYear is the event's end year, or its start year when it is a point in
// time.
func (e Event) LastYear() int {
	if e.EndYear != nil {
		return *e.EndYear
	}
	return e.StartYear
}

// Overlaps reports whether the event's years overlap from to to, both ends
// inclusive.
func (e Event) Overlaps(from, to int) bool {
	return e.StartYear <= to && e.LastYear() >= from
}

// SourceURL is the address of the Wikidata item the event was drawn from.
func (e Event) SourceURL() string {
	return "https://www.wikidata.org/wiki/" + e.Wikidata
}

// Country is a Wikidata country item and the names it is recorded under in
// genealogy data. A historical state is a country of its own.
type Country struct {
	ID string `json:"id"`
	// Names are the names a place may give the country. Order matters: the
	// first is the readable name shown for it (see Event.CountryNames).
	Names []string `json:"names"`
}

// Set is a validated set of events, ordered by start year, then end year, then
// ID, with the countries they name.
type Set struct {
	events    []Event
	countries map[string]Country
	// byName is the ID of the country each name is a name of, by PlaceKey.
	byName map[string]string
}

// wikidataItem is a Wikidata item ID.
var wikidataItem = regexp.MustCompile(`^Q[1-9]\d*$`)

// Parse reads and validates a set from its events and countries JSON: every
// event and country well formed, every country an event lists present, no
// ID twice, and no country name a comma would split or two countries share.
func Parse(eventsJSON, countriesJSON []byte) (*Set, error) {
	var events []Event
	if err := decodeStrict(eventsJSON, &events); err != nil {
		return nil, fmt.Errorf("events: %w", err)
	}
	var countries []Country
	if err := decodeStrict(countriesJSON, &countries); err != nil {
		return nil, fmt.Errorf("countries: %w", err)
	}

	s := &Set{events: events, countries: make(map[string]Country, len(countries)), byName: map[string]string{}}
	nameOwner := s.byName
	for _, c := range countries {
		if !wikidataItem.MatchString(c.ID) {
			return nil, fmt.Errorf("country %q: id is not a Wikidata item", c.ID)
		}
		if _, dup := s.countries[c.ID]; dup {
			return nil, fmt.Errorf("country %s: listed twice", c.ID)
		}
		if len(c.Names) == 0 {
			return nil, fmt.Errorf("country %s: no names", c.ID)
		}
		for _, name := range c.Names {
			key := repository.PlaceKey(name)
			if strings.Contains(name, ",") || key == "" {
				return nil, fmt.Errorf("country %s: name %q is not one place part", c.ID, name)
			}
			if owner, taken := nameOwner[key]; taken {
				return nil, fmt.Errorf("country %s: name %q is also a name of %s", c.ID, name, owner)
			}
			nameOwner[key] = c.ID
		}
		s.countries[c.ID] = c
	}

	ids := map[string]bool{}
	for i, e := range s.events {
		if err := s.checkEvent(e); err != nil {
			return nil, fmt.Errorf("event %q: %w", e.ID, err)
		}
		if ids[e.ID] {
			return nil, fmt.Errorf("event %s: listed twice", e.ID)
		}
		ids[e.ID] = true
		s.events[i].countryNames = make([]string, len(e.Countries))
		for j, id := range e.Countries {
			s.events[i].countryNames[j] = s.countries[id].Names[0]
		}
	}
	slices.SortStableFunc(s.events, func(a, b Event) int {
		if a.StartYear != b.StartYear {
			return a.StartYear - b.StartYear
		}
		if a.LastYear() != b.LastYear() {
			return a.LastYear() - b.LastYear()
		}
		return strings.Compare(a.ID, b.ID)
	})
	return s, nil
}

// checkEvent reports what is wrong with e, if anything.
func (s *Set) checkEvent(e Event) error {
	switch {
	case !wikidataItem.MatchString(e.Wikidata):
		return fmt.Errorf("wikidata %q is not a Wikidata item", e.Wikidata)
	case e.ID != "wikidata:"+e.Wikidata:
		return fmt.Errorf("id is not wikidata:%s", e.Wikidata)
	case strings.TrimSpace(e.Name) == "":
		return fmt.Errorf("no name")
	case e.StartYear == 0:
		return fmt.Errorf("no start year")
	case e.EndYear != nil && *e.EndYear <= e.StartYear:
		return fmt.Errorf("end year %d is not after start year %d", *e.EndYear, e.StartYear)
	case !e.Category.Valid():
		return fmt.Errorf("category %q is not one of the categories", e.Category)
	case e.Category == CategoryOther:
		return fmt.Errorf("category %q is only for events entered for a tree", e.Category)
	case e.Countries == nil:
		return fmt.Errorf("no countries list (an empty one means worldwide)")
	}
	seen := map[string]bool{}
	for _, id := range e.Countries {
		if _, ok := s.countries[id]; !ok {
			return fmt.Errorf("country %s is not in the countries list", id)
		}
		if seen[id] {
			return fmt.Errorf("country %s listed twice", id)
		}
		seen[id] = true
	}
	return nil
}

// decodeStrict decodes JSON into v, rejecting fields v does not have.
func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// Bundled returns the set embedded in the binary. Its validity is pinned by a
// test, so an error here means a broken build.
var Bundled = sync.OnceValues(func() (*Set, error) {
	events, err := data.ReadFile("data/events.json")
	if err != nil {
		return nil, err
	}
	countries, err := data.ReadFile("data/countries.json")
	if err != nil {
		return nil, err
	}
	return Parse(events, countries)
})

// Event returns the event with ID id, and whether the set holds it.
func (s *Set) Event(id string) (Event, bool) {
	for _, e := range s.events {
		if e.ID == id {
			return e, true
		}
	}
	return Event{}, false
}

// Between returns the events whose years overlap from to to, both ends
// inclusive, in the set's order.
func (s *Set) Between(from, to int) []Event {
	out := []Event{}
	for _, e := range s.events {
		if e.Overlaps(from, to) {
			out = append(out, e)
		}
	}
	return out
}

// Matching returns the events that overlap from to to and either list no
// country or list one with a name that, under PlaceKey and then resolved
// through aliases, is one of countryPlaces: the resolved keys of the
// top-level places of a person's records (ADR-012 §3).
func (s *Set) Matching(from, to int, countryPlaces map[string]bool, aliases repository.PlaceAliases) []Event {
	out := []Event{}
	for _, e := range s.Between(from, to) {
		if len(e.Countries) == 0 || s.listsCountryIn(e, countryPlaces, aliases) {
			out = append(out, e)
		}
	}
	return out
}

// NamesMatch reports whether a user-entered event listing the country names
// names is shown for a person whose country places are countryPlaces, by the
// bundled set's rule (ADR-012 §3, #1893): it lists none (worldwide), or one
// of its names, under PlaceKey and then resolved through aliases, is one of
// countryPlaces. A name that is a name of a listed country stands for that
// country, so "USA" matches a place recorded under "United States".
func (s *Set) NamesMatch(names []string, countryPlaces map[string]bool, aliases repository.PlaceAliases) bool {
	if len(names) == 0 {
		return true
	}
	for _, name := range names {
		key := repository.PlaceKey(name)
		if countryPlaces[aliases.Resolve(key)] {
			return true
		}
		if id, ok := s.byName[key]; ok && s.listsCountryIn(Event{Countries: []string{id}}, countryPlaces, aliases) {
			return true
		}
	}
	return false
}

// listsCountryIn reports whether one of e's countries has a name that
// resolves to one of keys.
func (s *Set) listsCountryIn(e Event, keys map[string]bool, aliases repository.PlaceAliases) bool {
	for _, id := range e.Countries {
		for _, name := range s.countries[id].Names {
			if keys[aliases.Resolve(repository.PlaceKey(name))] {
				return true
			}
		}
	}
	return false
}
