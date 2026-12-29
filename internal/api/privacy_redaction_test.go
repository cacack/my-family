package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
)

// The read-surface table of ADR-008 for people, families, charts, search and
// media, driven through the API as every principal of ADR-008 §4. The tree
// holds a dead person, a private one and two living ones; a visitor, and a
// viewer once the owner turns "viewers see living" off, see the living as
// placeholders and the private one not at all.

// redactionPerson is a person of the redaction tree, a Smith born in
// Springfield. One with no death year is living, so must be born recently
// enough for the living rule to find them so.
type redactionPerson struct {
	given, gender string
	born, died    int
	private       bool
}

func (r redactionPerson) living() bool { return r.died == 0 }

// redactionPeople is everyone in the redaction tree. What each principal is
// shown is worked out from it, so a person added here is checked for too.
var redactionPeople = []redactionPerson{
	{given: "Dora", gender: "female", born: 1850, died: 1920},
	{given: "Petra", gender: "female", born: 1850, died: 1920, private: true},
	{given: "Lena", gender: "female", born: 1990},
	{given: "Kit", gender: "male", born: 2015},
}

// redactionTree is the tree's IDs.
type redactionTree struct {
	people                                   map[string]string // redactionPeople's IDs by given name
	dead, private, living, kid, family       string
	livingMedia, deadMedia, deadPrivateMedia string
}

// privacyPrincipal is one way of calling the API, and what it may see.
type privacyPrincipal struct {
	name                    string
	cookie                  *http.Cookie
	seesLiving, seesPrivate bool
}

// springfieldPlaceID is the ID of the place Springfield, under which the
// redaction fixture records its people's places.
var springfieldPlaceID = repository.PlaceID("springfield").String()

func buildRedactionTree(t *testing.T, f *authFixture, owner *http.Cookie) redactionTree {
	t.Helper()
	create := func(path, body string) string {
		t.Helper()
		rec := f.do(t, request{method: http.MethodPost, path: path, body: body, cookie: owner})
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST %s: %d %s", path, rec.Code, rec.Body)
		}
		return decode[map[string]any](t, rec)["id"].(string)
	}
	setPrivate := func(path string) {
		t.Helper()
		rec := f.do(t, request{method: http.MethodGet, path: path, cookie: owner})
		version := decode[map[string]any](t, rec)["version"]
		rec = f.do(t, request{method: http.MethodPut, path: path, cookie: owner, body: fmt.Sprintf(`{"private":true,"version":%v}`, version)})
		if rec.Code != http.StatusOK {
			t.Fatalf("mark %s private: %d %s", path, rec.Code, rec.Body)
		}
	}
	upload := func(personID string) string {
		t.Helper()
		req, err := createMultipartRequest("/api/v1/persons/"+personID+"/media", "file", "photo.jpg", createTestJPEGImage(),
			map[string]string{"title": "Photo", "media_type": "photo"})
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(owner)
		rec := httptest.NewRecorder()
		f.server.Echo().ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload: %d %s", rec.Code, rec.Body)
		}
		return decode[map[string]any](t, rec)["id"].(string)
	}

	tr := redactionTree{people: map[string]string{}}
	for _, r := range redactionPeople {
		death := ""
		if !r.living() {
			death = fmt.Sprintf(`"death_date":"%d",`, r.died)
		}
		id := create("/api/v1/persons", fmt.Sprintf(`{"given_name":%q,"surname":"Smith","gender":%q,"birth_date":"%d",%s"birth_place":"Springfield"}`,
			r.given, r.gender, r.born, death))
		if r.private {
			setPrivate("/api/v1/persons/" + id)
		}
		tr.people[r.given] = id
	}
	tr.dead, tr.private, tr.living, tr.kid = tr.people["Dora"], tr.people["Petra"], tr.people["Lena"], tr.people["Kit"]
	create("/api/v1/persons/"+tr.living+"/names", `{"given_name":"Lena","surname":"Maiden","name_type":"birth"}`)
	tr.family = create("/api/v1/families", fmt.Sprintf(
		`{"partner1_id":%q,"partner2_id":%q,"relationship_type":"marriage","marriage_date":"2012","marriage_place":"Chapel"}`, tr.dead, tr.living))
	if rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/families/" + tr.family + "/children", cookie: owner,
		body: fmt.Sprintf(`{"person_id":%q,"relationship_type":"biological"}`, tr.kid)}); rec.Code != http.StatusCreated {
		t.Fatalf("add child: %d %s", rec.Code, rec.Body)
	}
	tr.livingMedia = upload(tr.living)
	tr.deadMedia = upload(tr.dead)
	tr.deadPrivateMedia = upload(tr.dead)
	setPrivate("/api/v1/media/" + tr.deadPrivateMedia)
	return tr
}

// redactionFixture builds the tree and signs in each principal. settings
// are the owner's privacy settings; visitors are let in.
func redactionFixture(t *testing.T, viewersSeeLiving bool) (*authFixture, redactionTree, []privacyPrincipal) {
	t.Helper()
	f, cookies := rolesFixture(t)
	tr := buildRedactionTree(t, f, cookies[repository.RoleOwner])
	f.server.SetVisitorsProtectedForTest(true)
	settings := repository.DefaultTreeSettings()
	settings.AnonymousAccess = repository.AnonymousAccessViewer
	settings.ViewersSeeLiving = viewersSeeLiving
	if err := f.accounts.SaveTreeSettings(context.Background(), repository.DefaultTreeID, settings); err != nil {
		t.Fatalf("SaveTreeSettings: %v", err)
	}
	return f, tr, []privacyPrincipal{
		{"owner", cookies[repository.RoleOwner], true, true},
		{"editor", cookies[repository.RoleEditor], true, true},
		{"viewer", cookies[repository.RoleViewer], viewersSeeLiving, false},
		{"anonymous", nil, false, false},
	}
}

func (p privacyPrincipal) get(t *testing.T, f *authFixture, path string) *httptest.ResponseRecorder {
	t.Helper()
	return f.do(t, request{method: http.MethodGet, path: path, cookie: p.cookie})
}

// getJSON GETs path as p and decodes the body, failing unless the status is
// 200.
func (p privacyPrincipal) getJSON(t *testing.T, f *authFixture, path string) map[string]any {
	t.Helper()
	rec := p.get(t, f, path)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s GET %s: %d %s", p.name, path, rec.Code, rec.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return out
}

// itemNames returns the sorted given names of the items of a list response,
// and its total.
func itemNames(body map[string]any) ([]string, float64) {
	var names []string
	items, _ := body["items"].([]any)
	for _, item := range items {
		names = append(names, item.(map[string]any)["given_name"].(string))
	}
	slices.Sort(names)
	total, _ := body["total"].(float64)
	return names, total
}

// seesPerson reports whether p's lists and searches return r.
func (p privacyPrincipal) seesPerson(r redactionPerson) bool {
	return (p.seesLiving || !r.living()) && (p.seesPrivate || !r.private)
}

// shownPeople is the sorted given names p's lists and searches return.
func (p privacyPrincipal) shownPeople() []string {
	var names []string
	for _, r := range redactionPeople {
		if p.seesPerson(r) {
			names = append(names, r.given)
		}
	}
	slices.Sort(names)
	return names
}

// hiddenPeople is the sorted given names of the redaction tree p may not see.
func (p privacyPrincipal) hiddenPeople() []string {
	var names []string
	for _, r := range redactionPeople {
		if !p.seesPerson(r) {
			names = append(names, r.given)
		}
	}
	slices.Sort(names)
	return names
}

func TestPrivacyRedaction_PersonSurfaces(t *testing.T) {
	for _, viewersSeeLiving := range []bool{true, false} {
		t.Run(fmt.Sprintf("viewers see living %v", viewersSeeLiving), func(t *testing.T) {
			f, tr, principals := redactionFixture(t, viewersSeeLiving)
			for _, p := range principals {
				t.Run(p.name, func(t *testing.T) {
					want := p.shownPeople()
					for _, path := range []string{
						"/api/v1/persons",                                          // listPersons
						"/api/v1/search?q=Smith",                                   // searchPersons
						"/api/v1/search?q=Smith&fuzzy=true",                        // searchPersons, fuzzy
						"/api/v1/browse/surnames/Smith/persons",                    // getPersonsBySurname
						"/api/v1/browse/places/" + springfieldPlaceID + "/persons", // getPersonsByPlace
					} {
						names, total := itemNames(p.getJSON(t, f, path))
						if !slices.Equal(names, want) || int(total) != len(want) {
							t.Errorf("%s: %v (total %v), want %v", path, names, total, want)
						}
					}
					// A hidden name matches nothing, not even its total.
					for _, q := range []string{"Lena", "Maiden", "Petra"} {
						_, total := itemNames(p.getJSON(t, f, "/api/v1/search?q="+q))
						hidden := (q == "Petra" && !p.seesPrivate) || (q != "Petra" && !p.seesLiving)
						if hidden != (total == 0) {
							t.Errorf("search %q: total %v; hidden %v", q, total, hidden)
						}
					}

					// getPerson: the dead person in full, the living one a
					// placeholder, the private one not found.
					if body := p.getJSON(t, f, "/api/v1/persons/"+tr.dead); body["given_name"] != "Dora" || body["redacted"] != nil {
						t.Errorf("dead person = %v", body)
					}
					living := p.getJSON(t, f, "/api/v1/persons/"+tr.living)
					if p.seesLiving {
						if living["given_name"] != "Lena" || living["redacted"] != nil {
							t.Errorf("living person = %v, want her in full", living)
						}
					} else {
						for _, key := range []string{"surname", "birth_date", "birth_place", "names", "notes"} {
							if v, ok := living[key]; ok && v != "" && v != nil {
								t.Errorf("living placeholder shows %s = %v", key, v)
							}
						}
						if living["given_name"] != "Living" || living["redacted"] != true || living["gender"] != "female" {
							t.Errorf("living person = %v, want the placeholder", living)
						}
					}
					if rec := p.get(t, f, "/api/v1/persons/"+tr.private); (rec.Code == http.StatusOK) != p.seesPrivate {
						t.Errorf("private person: %d, want shown %v", rec.Code, p.seesPrivate)
					}

					// Sub-resources of a protected person are empty; its quality is not found.
					names := p.getJSON(t, f, "/api/v1/persons/"+tr.living+"/names")
					if items, _ := names["items"].([]any); (len(items) > 0) != p.seesLiving {
						t.Errorf("living person's names = %v, want shown %v", names, p.seesLiving)
					}
					media := p.getJSON(t, f, "/api/v1/persons/"+tr.living+"/media")
					if items, _ := media["items"].([]any); (len(items) > 0) != p.seesLiving {
						t.Errorf("living person's media = %v, want shown %v", media, p.seesLiving)
					}
					if rec := p.get(t, f, "/api/v1/quality/persons/"+tr.living); (rec.Code == http.StatusOK) != p.seesLiving {
						t.Errorf("living person's quality: %d, want shown %v", rec.Code, p.seesLiving)
					}

					// The event-output redactor empties a protected person's
					// log, and a private person's sub-resources are not
					// found, as their page is not. Visitors never reach the
					// change log (TestAnonymous_ChangeLogNeedsSignIn).
					logSubs := []string{"history", "restore-points"}
					if p.cookie == nil {
						logSubs = nil
					}
					for _, sub := range logSubs {
						log := p.getJSON(t, f, "/api/v1/persons/"+tr.living+"/"+sub)
						if items, _ := log["items"].([]any); (len(items) > 0) != p.seesLiving {
							t.Errorf("living person's %s = %v, want shown %v", sub, log, p.seesLiving)
						}
					}
					for _, sub := range append(logSubs, "media", "associations") {
						if rec := p.get(t, f, "/api/v1/persons/"+tr.private+"/"+sub); (rec.Code == http.StatusOK) != p.seesPrivate {
							t.Errorf("private person's %s: %d, want shown %v", sub, rec.Code, p.seesPrivate)
						}
					}
				})
			}
		})
	}
}

// Media content and thumbnails of a protected person, and private media,
// are not found (ADR-008 §5).
func TestPrivacyRedaction_MediaBytes(t *testing.T) {
	for _, viewersSeeLiving := range []bool{true, false} {
		t.Run(fmt.Sprintf("viewers see living %v", viewersSeeLiving), func(t *testing.T) {
			f, tr, principals := redactionFixture(t, viewersSeeLiving)
			for _, p := range principals {
				for media, shown := range map[string]bool{
					tr.deadMedia:        true,
					tr.livingMedia:      p.seesLiving,
					tr.deadPrivateMedia: p.seesPrivate,
				} {
					for _, path := range []string{"/api/v1/media/" + media, "/api/v1/media/" + media + "/content", "/api/v1/media/" + media + "/thumbnail"} {
						rec := p.get(t, f, path)
						if shown && rec.Code != http.StatusOK || !shown && rec.Code != http.StatusNotFound {
							t.Errorf("%s GET %s: %d, want shown %v", p.name, path, rec.Code, shown)
						}
					}
				}
				dead := p.getJSON(t, f, "/api/v1/persons/"+tr.dead+"/media")
				want := 1
				if p.seesPrivate {
					want = 2
				}
				if items, _ := dead["items"].([]any); len(items) != want || dead["total"] != float64(want) {
					t.Errorf("%s: the dead person's media = %v, want %d", p.name, dead, want)
				}
			}
		})
	}
}

// A family with a living partner keeps its shape; the partner is the
// placeholder and the family's own facts are hidden. Charts keep the slot.
func TestPrivacyRedaction_FamiliesAndCharts(t *testing.T) {
	f, tr, principals := redactionFixture(t, false)
	for _, p := range principals {
		t.Run(p.name, func(t *testing.T) {
			family := p.getJSON(t, f, "/api/v1/families/"+tr.family)
			if p.seesLiving {
				if family["marriage_place"] != "Chapel" {
					t.Errorf("family = %v, want it in full", family)
				}
			} else if family["partner1_id"] != tr.dead || family["partner2_id"] != tr.living ||
				family["marriage_date"] != nil || family["marriage_place"] != nil {
				t.Errorf("family = %v, want its partners kept and its facts hidden", family)
			}
			// A family with a protected partner has no log to show.
			for _, sub := range []string{"history", "restore-points"} {
				if rec := p.get(t, f, "/api/v1/families/"+tr.family+"/"+sub); (rec.Code == http.StatusOK) != p.seesLiving {
					t.Errorf("family %s: %d, want shown %v", sub, rec.Code, p.seesLiving)
				}
			}
			for _, path := range []string{
				"/api/v1/families/" + tr.family,
				"/api/v1/families/" + tr.family + "/group-sheet",
				"/api/v1/pedigree/" + tr.kid,
				"/api/v1/descendancy/" + tr.dead,
				"/api/v1/tree/" + tr.kid,
				"/api/v1/tree/" + tr.dead,
				"/api/v1/families",
				"/api/v1/relationship/" + tr.dead + "/" + tr.kid,
			} {
				rec := p.get(t, f, path)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
				}
				if !p.seesLiving && containsAnyOutsideIDs(rec.Body.String(), livingFacts...) {
					t.Errorf("GET %s shows a living person: %s", path, rec.Body)
				}
			}
		})
	}
}

// livingFacts is what the redaction tree records of its living people and
// their marriage: the given names, the birth years and the marriage place.
var livingFacts = []string{"Lena", "Kit", "1990", "2015", "Chapel"}

func containsAny(s string, subs ...string) bool {
	return slices.ContainsFunc(subs, func(sub string) bool { return strings.Contains(s, sub) })
}

var uuidPattern = regexp.MustCompile(`(?i)[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)

// containsAnyOutsideIDs is containsAny over body with its record IDs taken
// out. An ID is a random UUID, so its digits can spell a year by chance; use
// this whenever a sub could occur in one (#1727). It takes out UUIDs only: a
// timestamp's fractional seconds are as random and stay in, so a body that
// carries one (a person with a brick wall has brick_wall_since) needs those
// taken out too. The redaction tree sets no brick wall.
func containsAnyOutsideIDs(body string, subs ...string) bool {
	return containsAny(uuidPattern.ReplaceAllString(body, "<id>"), subs...)
}

func TestContainsAnyOutsideIDs(t *testing.T) {
	// A redacted family as an anonymous visitor gets it, with IDs that
	// happen to hold the living people's birth years.
	const redacted = `{"children":[{"person":{"gender":"male","given_name":"Living","id":"0af02015-e0bf-40de-83bf-6615b6bad6cd","living":true,"redacted":true,"surname":""},` +
		`"person_id":"0af02015-e0bf-40de-83bf-6615b6bad6cd","relationship_type":"biological"}],"id":"381f636f-1990-44e2-a83a-c79141492015",` +
		`"partner1":{"birth_date":{"raw":"1850","year":1850},"given_name":"Dora","id":"afbc354c-1ebe-4a45-b86f-5b0287381990","living":false,"surname":"Smith"},` +
		`"partner2":{"gender":"female","given_name":"Living","id":"0AF01990-E0BF-40DE-83BF-6615B6BAD6CD","living":true,"redacted":true,"surname":""},` +
		`"relationship_type":"marriage","version":2}`
	if !containsAny(redacted, "1990") || !containsAny(redacted, "2015") {
		t.Fatal("the fixture's IDs should hold 1990 and 2015")
	}
	if containsAnyOutsideIDs(redacted, livingFacts...) {
		t.Errorf("a redacted response is taken for a leak because of its IDs: %s", redacted)
	}
	for name, leak := range map[string][2]string{
		"given name":      {`"given_name":"Living","id":"0af02015`, `"given_name":"Kit","id":"0af02015`},
		"display name":    {`"surname":""},"relationship_type"`, `"surname":"","name":"Lena Smith"},"relationship_type"`},
		"birth date":      {`"living":true,"redacted":true,"surname":""},"person_id"`, `"living":true,"birth_date":{"raw":"2015"},"surname":""},"person_id"`},
		"birth year":      {`"living":true,"redacted":true,"surname":""},"relationship_type"`, `"living":true,"birth_date":{"year":1990},"surname":""},"relationship_type"`},
		"marriage place":  {`"version":2}`, `"marriage_place":"Chapel","version":2}`},
		"beside an ID":    {`"version":2}`, `"note":"0af02015-e0bf-40de-83bf-6615b6bad6cd born 1990","version":2}`},
		"in a partial ID": {`"version":2}`, `"note":"0af01990-e0bf","version":2}`},
		"in a longer run": {`"version":2}`, `"marriage_date":"12 JUN 2015","version":2}`},
	} {
		t.Run(name, func(t *testing.T) {
			body := strings.Replace(redacted, leak[0], leak[1], 1)
			if body == redacted {
				t.Fatalf("%q is not in the fixture", leak[0])
			}
			if !containsAnyOutsideIDs(body, livingFacts...) {
				t.Errorf("a leak goes unseen: %s", body)
			}
		})
	}
}

// A placeholder is marked redacted wherever a chart or family shows it, a
// private parent reached through a visible family keeps its slot as the
// placeholder, and a private family's parentage is a gap in the pedigree
// (ADR-008 §3).
func TestPrivacyRedaction_ChartPlaceholders(t *testing.T) {
	f, tr, principals := redactionFixture(t, false)
	owner := principals[0].cookie
	send := func(method, path, body string, want int) map[string]any {
		t.Helper()
		rec := f.do(t, request{method: method, path: path, body: body, cookie: owner})
		if rec.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		return decode[map[string]any](t, rec)
	}
	family := func(p1, p2, child string) string {
		t.Helper()
		id := send(http.MethodPost, "/api/v1/families", fmt.Sprintf(`{"partner1_id":%q,"partner2_id":%q}`, p1, p2), http.StatusCreated)["id"].(string)
		send(http.MethodPost, "/api/v1/families/"+id+"/children", fmt.Sprintf(`{"person_id":%q}`, child), http.StatusCreated)
		return id
	}
	person := func(given string) string {
		return send(http.MethodPost, "/api/v1/persons", fmt.Sprintf(`{"given_name":%q,"surname":"Jones","gender":"male","birth_date":"1880","death_date":"1950"}`, given), http.StatusCreated)["id"].(string)
	}
	// Gus's mother is the private Petra; Hal's parents are recorded in a
	// private family.
	gus, hal := person("Gus"), person("Hal")
	family(tr.dead, tr.private, gus)
	secret := family(tr.dead, gus, hal)
	version := send(http.MethodGet, "/api/v1/families/"+secret, "", http.StatusOK)["version"]
	send(http.MethodPut, "/api/v1/families/"+secret, fmt.Sprintf(`{"private":true,"version":%v}`, version), http.StatusOK)

	redacted := func(node any) bool {
		m, _ := node.(map[string]any)
		return m["redacted"] == true
	}
	// parent returns the father or mother of a pedigree node that is id: the
	// slots follow sex, and the tree's women share one.
	parent := func(node map[string]any, id string) map[string]any {
		for _, slot := range []string{"father", "mother"} {
			if m, _ := node[slot].(map[string]any); m != nil && m["id"] == id {
				return m
			}
		}
		return nil
	}
	for _, p := range principals {
		t.Run(p.name, func(t *testing.T) {
			kid := p.getJSON(t, f, "/api/v1/pedigree/"+tr.kid)["root"].(map[string]any)
			mother := parent(kid, tr.living)
			if mother == nil || redacted(mother) == p.seesLiving || redacted(parent(kid, tr.dead)) || (!p.seesLiving && mother["birth_date"] != nil) {
				t.Errorf("pedigree(kid) = %v; want the living mother redacted %v, the dead one in full", kid, !p.seesLiving)
			}

			for _, e := range p.getJSON(t, f, "/api/v1/ahnentafel/"+tr.kid)["entries"].([]any) {
				entry := e.(map[string]any)
				switch entry["id"] {
				case tr.living:
					if redacted(entry) == p.seesLiving || (!p.seesLiving && entry["birth_date"] != nil) {
						t.Errorf("ahnentafel living mother = %v; want redacted %v", entry, !p.seesLiving)
					}
				case tr.dead:
					if redacted(entry) {
						t.Errorf("ahnentafel dead parent = %v; want it in full", entry)
					}
				}
			}

			// A private focus is not found; as a relative in a visible
			// chart she keeps her slot as the placeholder.
			for _, chart := range []string{"tree", "pedigree", "descendancy", "ahnentafel"} {
				if rec := p.get(t, f, "/api/v1/"+chart+"/"+tr.private); (rec.Code == http.StatusOK) != p.seesPrivate ||
					(!p.seesPrivate && rec.Code != http.StatusNotFound) {
					t.Errorf("%s(private): %d, want shown %v", chart, rec.Code, p.seesPrivate)
				}
			}
			// Nor is a private person on either side of the relationship
			// calculator: the answer is the one an unknown ID gets.
			relationshipPaths := func(id string) []string {
				var paths []string
				for _, pair := range []string{id + "/" + tr.dead, tr.dead + "/" + id, id + "/" + gus, gus + "/" + id, id + "/" + id} {
					paths = append(paths, "/api/v1/relationship/"+pair)
				}
				return paths
			}
			unknown := relationshipPaths(uuid.NewString())
			for i, path := range relationshipPaths(tr.private) {
				if p.seesPrivate {
					body := p.getJSON(t, f, path)
					for _, key := range []string{"personA", "personB"} {
						if person := body[key].(map[string]any); redacted(person) || (person["id"] == tr.private && person["given_name"] != "Petra") {
							t.Errorf("%s: %s = %v, want them in full", path, key, person)
						}
					}
					continue
				}
				got, want := p.get(t, f, path), p.get(t, f, unknown[i])
				if got.Code != http.StatusNotFound || want.Code != http.StatusNotFound || got.Body.String() != want.Body.String() {
					t.Errorf("%s: %d %s, want 404 as for an unknown ID: %d %s", path, got.Code, got.Body, want.Code, want.Body)
				}
			}
			gusTree := p.getJSON(t, f, "/api/v1/tree/"+gus)["root"].(map[string]any)
			if mother := parent(gusTree, tr.private); mother == nil || redacted(mother) == p.seesPrivate {
				t.Errorf("tree(gus) = %v; want the private mother, redacted %v", gusTree, !p.seesPrivate)
			}

			gus := p.getJSON(t, f, "/api/v1/pedigree/"+gus)["root"].(map[string]any)
			if mother := parent(gus, tr.private); mother == nil || redacted(mother) == p.seesPrivate {
				t.Errorf("pedigree(gus) = %v; want the private mother, redacted %v", gus, !p.seesPrivate)
			}

			halPedigree := p.getJSON(t, f, "/api/v1/pedigree/"+hal)["root"].(map[string]any)
			if hasParents := halPedigree["father"] != nil || halPedigree["mother"] != nil; hasParents != p.seesPrivate {
				t.Errorf("pedigree(hal) = %v; want parents shown %v", halPedigree, p.seesPrivate)
			}

			halTree := p.getJSON(t, f, "/api/v1/tree/"+hal)["root"].(map[string]any)
			if hasParents := halTree["father"] != nil || halTree["mother"] != nil; hasParents != p.seesPrivate {
				t.Errorf("tree(hal) = %v; want parents shown %v", halTree, p.seesPrivate)
			}

			root := p.getJSON(t, f, "/api/v1/descendancy/"+tr.dead)["root"].(map[string]any)
			sawPrivate := false
			for _, s := range root["spouses"].([]any) {
				spouse := s.(map[string]any)
				if spouse["id"] == tr.living && redacted(spouse) == p.seesLiving {
					t.Errorf("descendancy spouse = %v; want redacted %v", spouse, !p.seesLiving)
				}
				if spouse["id"] == tr.private {
					sawPrivate = true
					if redacted(spouse) == p.seesPrivate {
						t.Errorf("descendancy private spouse = %v; want redacted %v", spouse, !p.seesPrivate)
					}
				}
			}
			if !sawPrivate {
				t.Errorf("descendancy(dead) = %v; want the private spouse kept as a slot", root)
			}
			for _, c := range root["children"].([]any) {
				child := c.(map[string]any)
				if child["id"] == tr.kid && redacted(child) == p.seesLiving {
					t.Errorf("descendancy child = %v; want redacted %v", child, !p.seesLiving)
				}
			}

			fam := p.getJSON(t, f, "/api/v1/families/"+tr.family)
			child := fam["children"].([]any)[0].(map[string]any)["person"]
			if redacted(fam["partner2"]) == p.seesLiving || redacted(child) == p.seesLiving || redacted(fam["partner1"]) {
				t.Errorf("family = %v; want the living partner and kid redacted %v", fam, !p.seesLiving)
			}

			for _, item := range p.getJSON(t, f, "/api/v1/families?limit=100")["items"].([]any) {
				if listed := item.(map[string]any); listed["id"] == tr.family && (redacted(listed["partner2"]) == p.seesLiving || redacted(listed["partner1"])) {
					t.Errorf("listed family = %v; want the living partner redacted %v", listed, !p.seesLiving)
				}
			}

			sheet := p.getJSON(t, f, "/api/v1/families/"+tr.family+"/group-sheet")
			if child := sheet["children"].([]any)[0]; redacted(child) == p.seesLiving {
				t.Errorf("group sheet child = %v; want redacted %v", child, !p.seesLiving)
			}
		})
	}
}

// A placeholder carries no living verdict: worked out from its empty record,
// it would call even a long-dead hidden person living. A visible person keeps
// theirs on every surface (ADR-008 §3, #1495).
func TestPrivacyRedaction_PlaceholdersOmitLiving(t *testing.T) {
	f, tr, principals := redactionFixture(t, false)
	owner := principals[0].cookie
	send := func(path, body string) string {
		t.Helper()
		rec := f.do(t, request{method: http.MethodPost, path: path, body: body, cookie: owner})
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST %s: %d %s", path, rec.Code, rec.Body)
		}
		return decode[map[string]any](t, rec)["id"].(string)
	}
	// Kit marries the living Sam, so the first sheet names a child's spouse
	// and the second names Kit's parents.
	sam := send("/api/v1/persons", `{"given_name":"Sam","surname":"Brown","gender":"female","birth_date":"2014"}`)
	second := send("/api/v1/families", fmt.Sprintf(`{"partner1_id":%q,"partner2_id":%q}`, tr.kid, sam))

	for _, p := range principals {
		t.Run(p.name, func(t *testing.T) {
			placeholders, visible := map[string]int{}, map[string]int{}
			check := func(surface string, m map[string]any) {
				t.Helper()
				if m == nil {
					return
				}
				if m["redacted"] == true {
					placeholders[surface]++
					for _, key := range []string{"living", "living_override", "private"} {
						if v, ok := m[key]; ok {
							t.Errorf("%s placeholder carries %s = %v: %v", surface, key, v, m)
						}
					}
					return
				}
				visible[surface]++
				if _, ok := m["living"].(bool); !ok {
					t.Errorf("%s visible person has no living verdict: %v", surface, m)
				}
			}
			obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
			list := func(v any) []any { l, _ := v.([]any); return l }

			check("person", p.getJSON(t, f, "/api/v1/persons/"+tr.living))
			check("person", p.getJSON(t, f, "/api/v1/persons/"+tr.dead))

			pedigree := obj(p.getJSON(t, f, "/api/v1/pedigree/"+tr.kid)["root"])
			for _, node := range []any{pedigree, pedigree["father"], pedigree["mother"]} {
				check("pedigree", obj(node))
			}

			tree := obj(p.getJSON(t, f, "/api/v1/tree/"+tr.kid)["root"])
			for _, node := range []any{tree, tree["father"], tree["mother"]} {
				check("tree", obj(node))
			}

			descendancy := obj(p.getJSON(t, f, "/api/v1/descendancy/"+tr.dead)["root"])
			check("descendancy", descendancy)
			for _, c := range list(descendancy["children"]) {
				check("descendancy", obj(c))
			}
			for _, s := range list(descendancy["spouses"]) {
				check("descendancy spouse", obj(s))
			}

			for _, e := range list(p.getJSON(t, f, "/api/v1/ahnentafel/"+tr.kid)["entries"]) {
				if entry := obj(e); entry["id"] != nil {
					check("ahnentafel", entry)
				}
			}

			sheet := p.getJSON(t, f, "/api/v1/families/"+tr.family+"/group-sheet")
			check("group sheet", obj(sheet["husband"]))
			check("group sheet", obj(sheet["wife"]))
			for _, c := range list(sheet["children"]) {
				check("group sheet", obj(c))
				check("group sheet marks", obj(obj(c)["spouse_marks"]))
			}
			secondSheet := p.getJSON(t, f, "/api/v1/families/"+second+"/group-sheet")
			for _, partner := range []string{"husband", "wife"} {
				for _, key := range []string{"father_marks", "mother_marks"} {
					check("group sheet marks", obj(obj(secondSheet[partner])[key]))
				}
			}

			family := p.getJSON(t, f, "/api/v1/families/"+tr.family)
			check("family", obj(family["partner1"]))
			check("family", obj(family["partner2"]))
			for _, c := range list(family["children"]) {
				check("family", obj(obj(c)["person"]))
			}

			relationship := p.getJSON(t, f, "/api/v1/relationship/"+tr.dead+"/"+tr.kid)
			for _, path := range list(relationship["paths"]) {
				for _, key := range []string{"pathFromA", "pathFromB"} {
					for _, node := range list(obj(path)[key]) {
						check("relationship", obj(node))
					}
				}
			}

			for _, surface := range []string{"person", "pedigree", "tree", "descendancy", "descendancy spouse",
				"ahnentafel", "group sheet", "group sheet marks", "family", "relationship"} {
				if (placeholders[surface] > 0) == p.seesLiving {
					t.Errorf("%s: %d placeholders, want some %v", surface, placeholders[surface], !p.seesLiving)
				}
				if surface != "descendancy spouse" && visible[surface] == 0 {
					t.Errorf("%s: no visible person checked", surface)
				}
			}
		})
	}
}

// The Ahnentafel text export marks entries as the page does (#1533): a
// placeholder's name line ends with "(details hidden)" and carries no
// dates or places, and an owner sees "(living)" and "(private)".
func TestPrivacyRedaction_AhnentafelTextMarks(t *testing.T) {
	f, _, principals := redactionFixture(t, false)
	owner := principals[0].cookie
	send := func(method, path, body string) map[string]any {
		t.Helper()
		rec := f.do(t, request{method: method, path: path, body: body, cookie: owner})
		if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		return decode[map[string]any](t, rec)
	}
	// Ned (dead) has a living father, Lars, and a private mother, Pia.
	ned := send(http.MethodPost, "/api/v1/persons", `{"given_name":"Ned","surname":"Jones","gender":"male","birth_date":"1850","death_date":"1920"}`)["id"].(string)
	lars := send(http.MethodPost, "/api/v1/persons", `{"given_name":"Lars","surname":"Jones","gender":"male","birth_date":"1990","birth_place":"Springfield"}`)["id"].(string)
	pia := send(http.MethodPost, "/api/v1/persons", `{"given_name":"Pia","surname":"Jones","gender":"female","birth_date":"1820","death_date":"1890","death_place":"Springfield"}`)["id"].(string)
	version := send(http.MethodGet, "/api/v1/persons/"+pia, "")["version"]
	send(http.MethodPut, "/api/v1/persons/"+pia, fmt.Sprintf(`{"private":true,"version":%v}`, version))
	fam := send(http.MethodPost, "/api/v1/families", fmt.Sprintf(`{"partner1_id":%q,"partner2_id":%q}`, lars, pia))["id"].(string)
	send(http.MethodPost, "/api/v1/families/"+fam+"/children", fmt.Sprintf(`{"person_id":%q}`, ned))

	text := func(p privacyPrincipal) string {
		t.Helper()
		rec := p.get(t, f, "/api/v1/ahnentafel/"+ned+"?format=text")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", p.name, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	// entry returns the name line of entry n and the two event lines after it.
	entry := func(body string, n int) (string, []string) {
		t.Helper()
		lines := strings.Split(body, "\n")
		prefix := fmt.Sprintf("%d. ", n)
		for i, line := range lines {
			if strings.HasPrefix(line, prefix) && i+2 < len(lines) {
				return line, lines[i+1 : i+3]
			}
		}
		t.Fatalf("no entry %d in:\n%s", n, body)
		return "", nil
	}

	owners := text(principals[0])
	for n, want := range map[int]string{
		1: "1. Ned Jones",
		2: "2. Lars Jones (Father) (living)",
		3: "3. Pia Jones (Mother) (private)",
	} {
		if line, _ := entry(owners, n); line != want {
			t.Errorf("owner entry %d = %q, want %q", n, line, want)
		}
	}
	if strings.Contains(owners, "details hidden") {
		t.Errorf("owner text marks a placeholder:\n%s", owners)
	}

	viewer := principals[2]
	viewers := text(viewer)
	if line, _ := entry(viewers, 1); line != "1. Ned Jones" {
		t.Errorf("viewer entry 1 = %q, want it unmarked", line)
	}
	for _, n := range []int{2, 3} {
		line, events := entry(viewers, n)
		if !strings.HasSuffix(line, " (details hidden)") || containsAny(line, "(living)", "(private)", "Lars", "Pia") {
			t.Errorf("viewer entry %d = %q, want a placeholder marked only details hidden", n, line)
		}
		if events[0] != "   b. -" || events[1] != "   d. -" {
			t.Errorf("viewer entry %d events = %q, want no dates or places", n, events)
		}
	}
	if containsAny(viewers, "1990", "1820", "1890", "Springfield") {
		t.Errorf("viewer text leaks a placeholder's facts:\n%s", viewers)
	}
}
