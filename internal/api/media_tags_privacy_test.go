package api_test

import (
	"fmt"
	"maps"
	"net/http"
	"testing"
)

// TestPrivacyRedaction_MediaTags lists the tags of a shown photo as each
// principal (ADR-015 §2): a living person's tag keeps their ID, marked
// redacted, with no name, for a caller who may not see the living; a private
// person's tag is an unknown face for a caller who may not see the private.
// A photo the caller may not see lists nothing: it is not found.
func TestPrivacyRedaction_MediaTags(t *testing.T) {
	for _, viewersSeeLiving := range []bool{true, false} {
		t.Run(fmt.Sprintf("viewers see living %v", viewersSeeLiving), func(t *testing.T) {
			f, tr, principals := redactionFixture(t, viewersSeeLiving)
			owner := principals[0].cookie
			tag := func(photo, person string) {
				t.Helper()
				rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/media/" + photo + "/tags", cookie: owner,
					body: fmt.Sprintf(`{"person_id":%q,"left":0,"top":0}`, person)})
				if rec.Code != http.StatusCreated {
					t.Fatalf("tag %s: %d %s", person, rec.Code, rec.Body)
				}
			}
			for _, person := range []string{tr.dead, tr.living, tr.private} {
				tag(tr.deadMedia, person)
			}
			tag(tr.livingMedia, tr.dead)
			tag(tr.deadPrivateMedia, tr.dead)

			for _, p := range principals {
				t.Run(p.name, func(t *testing.T) {
					items := p.getJSON(t, f, "/api/v1/media/"+tr.deadMedia+"/tags")["items"].([]any)
					if len(items) != 3 {
						t.Fatalf("tags = %v, want all three boxes", items)
					}
					dora, lena, petra := items[0].(map[string]any), items[1].(map[string]any), items[2].(map[string]any)
					if dora["person_id"] != tr.dead || dora["person_name"] != "Dora Smith" || dora["redacted"] != nil {
						t.Errorf("Dora's tag = %v, want her named", dora)
					}
					if p.seesLiving {
						if lena["person_id"] != tr.living || lena["person_name"] != "Lena Smith" || lena["redacted"] != nil {
							t.Errorf("Lena's tag = %v, want her named", lena)
						}
					} else if lena["person_id"] != tr.living || lena["person_name"] != nil || lena["redacted"] != true {
						t.Errorf("Lena's tag = %v, want her ID, redacted, with no name", lena)
					}
					if p.seesPrivate {
						if petra["person_id"] != tr.private || petra["person_name"] != "Petra Smith" {
							t.Errorf("Petra's tag = %v, want her named", petra)
						}
					} else if _, named := petra["person_id"]; named || petra["person_name"] != nil || petra["redacted"] != nil {
						t.Errorf("Petra's tag = %v, want an unknown face", petra)
					}

					for photo, shown := range map[string]bool{tr.livingMedia: p.seesLiving, tr.deadPrivateMedia: p.seesPrivate} {
						if rec := p.get(t, f, "/api/v1/media/"+photo+"/tags"); (rec.Code == http.StatusOK) != shown {
							t.Errorf("tags of photo %s: %d, want shown %v", photo, rec.Code, shown)
						}
					}
				})
			}
		})
	}
}

// TestPrivacyRedaction_PersonTaggedMedia lists each person's media as each
// principal (ADR-015 §2, #1846): a photo someone is tagged in is listed when
// the caller sees the photo, and a protected person lists nothing.
func TestPrivacyRedaction_PersonTaggedMedia(t *testing.T) {
	for _, viewersSeeLiving := range []bool{true, false} {
		t.Run(fmt.Sprintf("viewers see living %v", viewersSeeLiving), func(t *testing.T) {
			f, tr, principals := redactionFixture(t, viewersSeeLiving)
			owner := principals[0].cookie
			for photo, person := range map[string]string{tr.livingMedia: tr.dead, tr.deadMedia: tr.living} {
				rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/media/" + photo + "/tags", cookie: owner,
					body: fmt.Sprintf(`{"person_id":%q,"left":0,"top":0}`, person)})
				if rec.Code != http.StatusCreated {
					t.Fatalf("tag: %d %s", rec.Code, rec.Body)
				}
			}
			media := func(p privacyPrincipal, person string) map[string]bool {
				t.Helper()
				ids := map[string]bool{}
				body := p.getJSON(t, f, "/api/v1/persons/"+person+"/media")
				for _, item := range body["items"].([]any) {
					m := item.(map[string]any)
					ids[m["id"].(string)] = m["tag"] != nil
				}
				if total := int(body["total"].(float64)); total != len(ids) {
					t.Errorf("total = %d, want %d", total, len(ids))
				}
				return ids
			}

			for _, p := range principals {
				t.Run(p.name, func(t *testing.T) {
					// Dora's own photos, and Lena's photo she is tagged in when Lena's photos are shown.
					want := map[string]bool{tr.deadMedia: false}
					if p.seesPrivate {
						want[tr.deadPrivateMedia] = false
					}
					if p.seesLiving {
						want[tr.livingMedia] = true
					}
					if got := media(p, tr.dead); !maps.Equal(got, want) {
						t.Errorf("Dora's media = %v, want %v (id: tagged)", got, want)
					}

					want = map[string]bool{}
					if p.seesLiving {
						want = map[string]bool{tr.livingMedia: false, tr.deadMedia: true}
					}
					if got := media(p, tr.living); !maps.Equal(got, want) {
						t.Errorf("Lena's media = %v, want %v (id: tagged)", got, want)
					}
				})
			}
		})
	}
}
