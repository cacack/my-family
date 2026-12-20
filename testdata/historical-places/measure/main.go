// Command measure runs the historical place test set (#1564) against the
// geocoder's Nominatim provider and the candidate historical sources, and
// prints the hit and wrong-match rates of each. It lives under testdata so the
// module's build, vet, lint and coverage skip it. It makes live requests to
// public services, paced at one per second per service, and sends nothing but
// the place names in places.tsv.
//
// Usage, from the repository root:
//
//	go run ./testdata/historical-places/measure [-geonames cities500.txt] [-only Wikidata] [-v]
//
// cities500.txt is the unzipped GeoNames dump
// https://download.geonames.org/export/dump/cities500.zip; without it the
// GeoNames rows are skipped.
//
// A result is a hit when the top candidate lies within the place's tolerance
// of its known location, a wrong match when it lies outside it, and a miss
// when there is no candidate. A lookup that failed also counts as a miss; the
// number that failed is printed to stderr for each source. "In first 5" counts
// the places whose location is among the first five candidates, the list the
// app offers to pick from. Each source is asked for the leftmost non-empty part
// of the name, except Nominatim, which is asked for the whole name with its
// non-empty parts joined. "+fallback" retries a miss with the leading part
// dropped, down to the last part. "+date" prefers a candidate that existed in
// the event's year.
package main

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/cacack/my-family/internal/geocode"
)

const userAgent = "my-family-spike/1564 (+https://github.com/cacack/my-family/issues/1564)"

type place struct {
	name      string
	year      int // 0 when unknown
	lat, lon  float64
	tolerance float64
}

type point struct {
	lat, lon float64
	label    string
	// from and to bound the years the candidate existed; 0 is unknown.
	from, to int
}

// source looks a query up and returns its candidates, best first.
type source func(ctx context.Context, query string) ([]point, error)

func main() {
	geonamesPath := flag.String("geonames", "", "path to GeoNames cities500.txt")
	verbose := flag.Bool("v", false, "print every lookup")
	only := flag.String("only", "", "run only the source with this name")
	flag.Parse()

	places, err := readPlaces("testdata/historical-places/places.tsv")
	if err != nil {
		fail(err)
	}

	nominatim := geocode.NewNominatim("https://nominatim.openstreetmap.org", "https://github.com/cacack/my-family/issues/1564", "spike",
		&http.Client{Timeout: 60 * time.Second}) // the same deadline get gives the other sources
	sources := []struct {
		name   string
		whole  bool // ask for the whole name, not its leftmost part
		search source
	}{
		{"Nominatim", true, paced(func(ctx context.Context, q string) ([]point, error) {
			cs, err := nominatim.Search(ctx, q, 5)
			pts := make([]point, len(cs))
			for i, c := range cs {
				pts[i] = point{lat: c.Latitude, lon: c.Longitude, label: c.DisplayName}
			}
			return pts, err
		})},
		{"Wikidata", false, paced(wikidata)},
		{"WHG", false, paced(whg)},
		{"GOV", false, paced(gov)},
		{"Getty TGN", false, paced(tgn)},
	}
	if *geonamesPath != "" {
		gn, err := loadGeoNames(*geonamesPath)
		if err != nil {
			fail(err)
		}
		sources = append(sources, struct {
			name   string
			whole  bool
			search source
		}{"GeoNames (offline)", false, gn})
	}

	ctx := context.Background()
	fmt.Printf("%d places\n\n", len(places))
	fmt.Println("| Source | Hit | Wrong match | Miss | In first 5 |")
	fmt.Println("|---|---|---|---|---|")
	for _, s := range sources {
		if *only != "" && s.name != *only {
			continue
		}
		var plain, fallback, dated tally
		failed := 0
		for _, p := range places {
			parts := nameParts(p.name)
			first := parts
			if !s.whole {
				first = parts[:1]
			}
			cands, err := s.search(ctx, strings.Join(first, ", "))
			if err != nil {
				failed++
				fmt.Fprintf(os.Stderr, "%s %q: %v\n", s.name, p.name, err)
			}
			plain.add(p, cands, 0)
			dated.add(p, cands, p.year)
			// Fallback: on a miss, drop the leading part and try again.
			fb := cands
			for rest := parts[1:]; len(fb) == 0 && len(rest) > 0; rest = rest[1:] {
				q := rest
				if !s.whole {
					q = rest[:1]
				}
				if fb, err = s.search(ctx, strings.Join(q, ", ")); err != nil {
					failed++
					fmt.Fprintf(os.Stderr, "%s %q fallback %q: %v\n", s.name, p.name, strings.Join(q, ", "), err)
				}
			}
			fallback.add(p, fb, 0)
			if *verbose {
				fmt.Fprintf(os.Stderr, "%-12s %-40q %s | fallback %s | date %s\n", s.name, p.name, describe(p, top(cands, 0)), describe(p, top(fb, 0)), describe(p, top(cands, p.year)))
			}
		}
		fmt.Println(plain.row(s.name))
		fmt.Println(fallback.row(s.name + " +fallback"))
		if s.name == "Wikidata" || s.name == "WHG" {
			fmt.Println(dated.row(s.name + " +date"))
		}
		if failed > 0 {
			fmt.Fprintf(os.Stderr, "%s: %d lookups failed and count as misses\n", s.name, failed)
		}
	}
}

// tally counts the top candidate's verdicts, and in listed the places
// whose known location is among the first geocode.MaxCandidates candidates,
// since the app shows that many for a person to pick from.
type tally struct{ hit, wrong, miss, listed int }

func (t *tally) add(p place, cands []point, year int) {
	for i, c := range cands {
		if i < geocode.MaxCandidates && distanceKm(p.lat, p.lon, c.lat, c.lon) <= p.tolerance {
			t.listed++
			break
		}
	}
	c := top(cands, year)
	switch {
	case c == nil:
		t.miss++
	case distanceKm(p.lat, p.lon, c.lat, c.lon) <= p.tolerance:
		t.hit++
	default:
		t.wrong++
	}
}

func (t tally) row(name string) string {
	n := float64(t.hit + t.wrong + t.miss)
	pct := func(v int) string { return fmt.Sprintf("%d (%.0f%%)", v, 100*float64(v)/n) }
	return fmt.Sprintf("| %s | %s | %s | %s | %s |", name, pct(t.hit), pct(t.wrong), pct(t.miss), pct(t.listed))
}

func describe(p place, c *point) string {
	if c == nil {
		return "miss"
	}
	verdict := "HIT"
	if distanceKm(p.lat, p.lon, c.lat, c.lon) > p.tolerance {
		verdict = "WRONG"
	}
	return fmt.Sprintf("%s %.0fkm %q", verdict, distanceKm(p.lat, p.lon, c.lat, c.lon), c.label)
}

// top returns the first candidate, or with a year, the first that existed in
// that year (a candidate with no dates counts as existing), falling back to
// the first.
func top(cands []point, year int) *point {
	if len(cands) == 0 {
		return nil
	}
	if year != 0 {
		for i, c := range cands {
			if (c.from == 0 || c.from <= year) && (c.to == 0 || year <= c.to) {
				return &cands[i]
			}
		}
	}
	return &cands[0]
}

// nameParts splits a GEDCOM place into its non-empty parts, smallest first.
func nameParts(name string) []string {
	var parts []string
	for _, p := range strings.Split(name, ",") {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return parts
}

func distanceKm(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371
	rad := math.Pi / 180
	dLat, dLon := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Asin(math.Sqrt(a))
}

// paced spaces a source's requests at one per second and caches its answers.
func paced(s source) source {
	var last time.Time
	cache := map[string][]point{}
	return func(ctx context.Context, q string) ([]point, error) {
		if c, ok := cache[q]; ok {
			return c, nil
		}
		time.Sleep(time.Until(last.Add(time.Second)))
		last = time.Now()
		c, err := s(ctx, q)
		if err == nil {
			cache[q] = c
		}
		return c, err
	}
}

func getJSON(ctx context.Context, u string, accept string, v any) error {
	body, err := get(ctx, u, accept)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

func get(ctx context.Context, u string, accept string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", accept)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", u, resp.StatusCode)
	}
	return body, nil
}

// wikidata searches labels and aliases (wbsearchentities), keeps the matches
// that have coordinates (P625), in search order, with inception (P571) and
// dissolution (P576) years.
func wikidata(ctx context.Context, q string) ([]point, error) {
	var found struct {
		Search []struct{ ID string } `json:"search"`
	}
	u := "https://www.wikidata.org/w/api.php?" + url.Values{
		"action": {"wbsearchentities"}, "search": {q}, "language": {"en"},
		"uselang": {"en"}, "type": {"item"}, "limit": {"10"}, "format": {"json"},
	}.Encode()
	if err := getJSON(ctx, u, "application/json", &found); err != nil {
		return nil, err
	}
	if len(found.Search) == 0 {
		return nil, nil
	}
	ids := make([]string, len(found.Search))
	for i, s := range found.Search {
		ids[i] = s.ID
	}
	var ents struct {
		Entities map[string]struct {
			Labels map[string]struct{ Value string } `json:"labels"`
			Claims map[string][]struct {
				Mainsnak struct {
					Datavalue struct {
						Value json.RawMessage `json:"value"`
					} `json:"datavalue"`
				} `json:"mainsnak"`
			} `json:"claims"`
		} `json:"entities"`
	}
	u = "https://www.wikidata.org/w/api.php?" + url.Values{
		"action": {"wbgetentities"}, "ids": {strings.Join(ids, "|")},
		"props": {"labels|claims"}, "languages": {"en"}, "format": {"json"},
	}.Encode()
	if err := getJSON(ctx, u, "application/json", &ents); err != nil {
		return nil, err
	}
	year := func(claims []struct {
		Mainsnak struct {
			Datavalue struct {
				Value json.RawMessage `json:"value"`
			} `json:"datavalue"`
		} `json:"mainsnak"`
	}) int {
		for _, c := range claims {
			var t struct{ Time string }
			if json.Unmarshal(c.Mainsnak.Datavalue.Value, &t) == nil && len(t.Time) > 5 {
				if y, err := strconv.Atoi(strings.SplitN(t.Time[1:], "-", 2)[0]); err == nil {
					return y
				}
			}
		}
		return 0
	}
	var pts []point
	for _, id := range ids {
		e := ents.Entities[id]
		for _, c := range e.Claims["P625"] {
			var co struct{ Latitude, Longitude float64 }
			if json.Unmarshal(c.Mainsnak.Datavalue.Value, &co) == nil {
				pts = append(pts, point{lat: co.Latitude, lon: co.Longitude, label: e.Labels["en"].Value + " (" + id + ")",
					from: year(e.Claims["P571"]), to: year(e.Claims["P576"])})
				break
			}
		}
	}
	return pts, nil
}

// whg asks the World Historical Gazetteer's legacy index API, in its order,
// keeping features with a point and their attested years.
func whg(ctx context.Context, q string) ([]point, error) {
	var fc struct {
		Features []struct {
			Properties struct {
				Title string `json:"title"`
			} `json:"properties"`
			Geometry *struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
				Geometries  []struct {
					Type        string          `json:"type"`
					Coordinates json.RawMessage `json:"coordinates"`
				} `json:"geometries"`
			} `json:"geometry"`
			// When is one LPF "when" object or a list of them.
			When json.RawMessage `json:"when"`
		} `json:"features"`
	}
	u := "https://whgazetteer.org/api/index/?" + url.Values{"name": {q}}.Encode()
	if err := getJSON(ctx, u, "application/json", &fc); err != nil {
		return nil, err
	}
	pointOf := func(typ string, raw json.RawMessage) (float64, float64, bool) {
		var c []float64
		if typ == "Point" && json.Unmarshal(raw, &c) == nil && len(c) >= 2 {
			return c[1], c[0], true
		}
		return 0, 0, false
	}
	num := func(raw json.RawMessage) int {
		var n json.Number
		var s string
		if json.Unmarshal(raw, &n) == nil {
			v, _ := strconv.Atoi(strings.SplitN(n.String(), ".", 2)[0])
			return v
		}
		if json.Unmarshal(raw, &s) == nil {
			v, _ := strconv.Atoi(strings.SplitN(strings.TrimPrefix(s, "+"), "-", 2)[0])
			return v
		}
		return 0
	}
	var pts []point
	for _, f := range fc.Features {
		if f.Geometry == nil {
			continue
		}
		lat, lon, ok := pointOf(f.Geometry.Type, f.Geometry.Coordinates)
		for _, g := range f.Geometry.Geometries {
			if !ok {
				lat, lon, ok = pointOf(g.Type, g.Coordinates)
			}
		}
		if !ok {
			continue
		}
		p := point{lat: lat, lon: lon, label: f.Properties.Title}
		type when struct {
			Timespans []struct {
				Start, End struct{ In, Earliest, Latest json.RawMessage }
			} `json:"timespans"`
		}
		var whens []when
		if json.Unmarshal(f.When, &whens) != nil {
			var w when
			_ = json.Unmarshal(f.When, &w)
			whens = []when{w}
		}
		var spans []struct {
			Start, End struct{ In, Earliest, Latest json.RawMessage }
		}
		for _, w := range whens {
			spans = append(spans, w.Timespans...)
		}
		for _, ts := range spans {
			from := num(ts.Start.In) + num(ts.Start.Earliest)
			to := num(ts.End.In) + num(ts.End.Latest)
			if from != 0 && (p.from == 0 || from < p.from) {
				p.from = from
			}
			if to != 0 && to > p.to {
				p.to = to
			}
		}
		pts = append(pts, p)
	}
	return pts, nil
}

var (
	govRow  = regexp.MustCompile(`(?s)<tr[^>]*>(.*?)</tr>`)
	govCell = regexp.MustCompile(`(?s)<td[^>]*>(.*?)</td>`)
	govID   = regexp.MustCompile(`/item/show/([A-Za-z0-9_]+)`)
	govTag  = regexp.MustCompile(`<[^>]*>`)
)

// govSettlement lists the GOV object types that are places people lived.
var govSettlement = []string{"Stadt", "Dorf", "Ort", "Siedlung", "Weiler", "Flecken", "Gemeinde", "Burg", "Schloss"}

// gov reads the GOV name search page (its REST search answered HTTP 500 when
// this ran), keeps the settlements in page order, and asks the REST API for
// each one's position.
func gov(ctx context.Context, q string) ([]point, error) {
	body, err := get(ctx, "https://gov.genealogy.net/search/name?"+url.Values{"name": {q}}.Encode(), "text/html")
	if err != nil {
		return nil, err
	}
	var pts []point
	for _, row := range govRow.FindAllStringSubmatch(string(body), -1) {
		cells := govCell.FindAllStringSubmatch(row[1], -1)
		id := govID.FindStringSubmatch(row[1])
		if len(cells) < 3 || id == nil {
			continue
		}
		text := func(i int) string {
			return strings.TrimSpace(html.UnescapeString(govTag.ReplaceAllString(cells[i][1], " ")))
		}
		settlement := false
		for _, t := range govSettlement {
			settlement = settlement || strings.Contains(text(2), t)
		}
		if !settlement {
			continue
		}
		pos, err := get(ctx, "https://gov.genealogy.net/api/position/"+url.PathEscape(id[1]), "text/plain")
		if err != nil {
			// A settlement with no recorded position answers 404 and is
			// skipped; any other failure fails the lookup, so it is counted.
			if strings.HasSuffix(err.Error(), ": HTTP 404") {
				continue
			}
			return nil, fmt.Errorf("GOV %s position: %w", id[1], err)
		}
		lon, lat, ok := strings.Cut(strings.TrimSpace(string(pos)), ",")
		la, err1 := strconv.ParseFloat(lat, 64)
		lo, err2 := strconv.ParseFloat(lon, 64)
		if ok && err1 == nil && err2 == nil {
			pts = append(pts, point{lat: la, lon: lo, label: strings.Join(strings.Fields(text(1)), " ") + " (" + id[1] + ")"})
		}
		// Three settlements, not geocode.MaxCandidates: each costs a paced
		// position request. ADR-016's GOV "in first 5" counts these three.
		if len(pts) == 3 {
			break
		}
		time.Sleep(time.Second)
	}
	return pts, nil
}

// tgn matches the name exactly against Getty TGN's names, most-named place
// first (TGN has no relevance ranking of its own).
func tgn(ctx context.Context, q string) ([]point, error) {
	lit, _ := json.Marshal(q)
	query := `PREFIX crm: <http://www.cidoc-crm.org/cidoc-crm/>
PREFIX rdfs: <http://www.w3.org/2000/01/rdf-schema#>
SELECT ?p ?label ?wkt (COUNT(?n) AS ?names) WHERE {
  ?t crm:P190_has_symbolic_content ` + string(lit) + ` .
  ?p crm:P1_is_identified_by ?t ; a crm:E53_Place ; rdfs:label ?label ;
     crm:P168_place_is_defined_by ?wkt ; crm:P1_is_identified_by ?n .
} GROUP BY ?p ?label ?wkt ORDER BY DESC(?names) LIMIT 10`
	body, err := get(ctx, "https://data.getty.edu/vocab/sparql?"+url.Values{"query": {query}}.Encode(), "text/csv")
	if err != nil {
		return nil, err
	}
	rows, err := csv.NewReader(strings.NewReader(string(body))).ReadAll()
	if err != nil {
		return nil, err
	}
	var pts []point
	for _, r := range rows[1:] {
		var lon, lat float64
		if _, err := fmt.Sscanf(r[2], "POINT(%g %g)", &lon, &lat); err == nil {
			pts = append(pts, point{lat: lat, lon: lon, label: r[1]})
		}
	}
	return pts, nil
}

// loadGeoNames indexes the GeoNames dump by its folded names, alternate names
// included, most populous place first.
func loadGeoNames(path string) (source, error) {
	f, err := os.Open(path) // #nosec G304 G703 -- path is the GeoNames dump the operator named.
	if err != nil {
		return nil, err
	}
	defer f.Close()
	type entry struct {
		point
		pop int
	}
	index := map[string][]entry{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		c := strings.Split(sc.Text(), "\t")
		if len(c) < 15 {
			continue
		}
		lat, _ := strconv.ParseFloat(c[4], 64)
		lon, _ := strconv.ParseFloat(c[5], 64)
		pop, _ := strconv.Atoi(c[14])
		e := entry{point{lat: lat, lon: lon, label: c[1] + " (" + c[8] + ")"}, pop}
		seen := map[string]bool{}
		for _, n := range append([]string{c[1], c[2]}, strings.Split(c[3], ",")...) {
			if k := fold(n); k != "" && !seen[k] {
				seen[k] = true
				index[k] = append(index[k], e)
			}
		}
	}
	for _, es := range index {
		sort.SliceStable(es, func(i, j int) bool { return es[i].pop > es[j].pop })
	}
	return func(_ context.Context, q string) ([]point, error) {
		var pts []point
		for _, e := range index[fold(q)] {
			pts = append(pts, e.point)
		}
		return pts, nil
	}, sc.Err()
}

// fold lowercases s and strips its diacritics.
func fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, _ := transform.String(t, strings.ToLower(strings.TrimSpace(s)))
	return out
}

func readPlaces(path string) ([]place, error) {
	data, err := os.ReadFile(path) // #nosec G304 G703 -- path is the place list the operator named.
	if err != nil {
		return nil, err
	}
	var places []place
	for i, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "name\t") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) != 6 {
			return nil, fmt.Errorf("%s:%d: want 6 columns, got %d", path, i+1, len(c))
		}
		p := place{name: c[0]} // column 6, where the place is today, is for readers only
		if c[1] != "" {
			if p.year, err = strconv.Atoi(c[1]); err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, i+1, err)
			}
		}
		for j, dst := range []*float64{&p.lat, &p.lon, &p.tolerance} {
			if *dst, err = strconv.ParseFloat(c[2+j], 64); err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, i+1, err)
			}
		}
		places = append(places, p)
	}
	return places, nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
