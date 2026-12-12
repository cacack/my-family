package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestUpdateMedia_ProfilePhoto makes a person's photo their profile photo
// through the API, moves the mark, refuses it on a file that is not an
// image, and clears it (#1871).
func TestUpdateMedia_ProfilePhoto(t *testing.T) {
	server := setupBranchTestServer()
	ada := createPerson(t, server, "Ada", "Lovelace")
	first := uploadTestPhoto(t, server, ada)
	second := uploadTestPhoto(t, server, ada)
	expect := func(method, path, body string, want int) map[string]any {
		t.Helper()
		rec := do(t, server, method, path, body)
		if rec.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body, want)
		}
		return decodeJSON(t, rec)
	}
	profilePhoto := func() any {
		t.Helper()
		return expect(http.MethodGet, "/api/v1/persons/"+ada, "", http.StatusOK)["profile_photo_id"]
	}
	if got := profilePhoto(); got != nil {
		t.Errorf("profile_photo_id = %v before any is chosen, want none", got)
	}

	if got := expect(http.MethodPut, "/api/v1/media/"+first, `{"profile_photo":true,"version":1}`, http.StatusOK); got["profile_photo"] != true {
		t.Errorf("marked item = %v, want profile_photo true", got)
	}
	if got := profilePhoto(); got != first {
		t.Errorf("profile_photo_id = %v, want the first photo %s", got, first)
	}

	expect(http.MethodPut, "/api/v1/media/"+second, `{"profile_photo":true,"version":1}`, http.StatusOK)
	if got := profilePhoto(); got != second {
		t.Errorf("profile_photo_id = %v, want the second photo %s", got, second)
	}
	if got := expect(http.MethodGet, "/api/v1/media/"+first, "", http.StatusOK); got["profile_photo"] != nil {
		t.Errorf("first photo = %v, want its mark cleared", got)
	}

	req, err := createMultipartRequest("/api/v1/persons/"+ada+"/media", "file", "will.pdf",
		[]byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF"), map[string]string{"title": "Will", "media_type": "document"})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload PDF: %d %s", rec.Code, rec.Body)
	}
	pdf := decodeJSON(t, rec)["id"].(string)
	expect(http.MethodPut, "/api/v1/media/"+pdf, `{"profile_photo":true,"version":1}`, http.StatusBadRequest)

	expect(http.MethodPut, "/api/v1/media/"+second, `{"profile_photo":false,"version":2}`, http.StatusOK)
	if got := profilePhoto(); got != nil {
		t.Errorf("profile_photo_id = %v after clearing, want none", got)
	}
}

// TestPrivacyRedaction_ProfilePhotos shows each person's profile photo on
// their page, in search results, on a family and in the charts only where
// the caller may see both the person in full and the photo (#1871): Lena's
// is hidden from a caller who may not see the living, and Dora's, a private
// photo, from one who may not see the private.
func TestPrivacyRedaction_ProfilePhotos(t *testing.T) {
	for _, viewersSeeLiving := range []bool{true, false} {
		t.Run(fmt.Sprintf("viewers see living %v", viewersSeeLiving), func(t *testing.T) {
			f, tr, principals := redactionFixture(t, viewersSeeLiving)
			owner := principals[0].cookie
			for _, item := range []string{tr.livingMedia, tr.deadPrivateMedia} {
				media := principals[0].getJSON(t, f, "/api/v1/media/"+item)
				rec := f.do(t, request{method: http.MethodPut, path: "/api/v1/media/" + item, cookie: owner,
					body: fmt.Sprintf(`{"profile_photo":true,"version":%v}`, media["version"])})
				if rec.Code != http.StatusOK {
					t.Fatalf("mark %s: %d %s", item, rec.Code, rec.Body)
				}
			}

			for _, p := range principals {
				t.Run(p.name, func(t *testing.T) {
					// want is each person's profile photo as p sees it.
					want := map[string]any{tr.dead: nil, tr.living: nil, tr.kid: nil}
					if p.seesPrivate {
						want[tr.dead] = tr.deadPrivateMedia
					}
					if p.seesLiving {
						want[tr.living] = tr.livingMedia
					}
					check := func(where string, person map[string]any) {
						t.Helper()
						id, _ := person["id"].(string)
						if id == "" {
							id, _ = person["person_id"].(string)
						}
						if got := person["profile_photo_id"]; got != want[id] {
							t.Errorf("%s: %s's profile_photo_id = %v, want %v", where, person["given_name"], got, want[id])
						}
					}

					check("Dora's page", p.getJSON(t, f, "/api/v1/persons/"+tr.dead))
					if p.seesLiving {
						check("Lena's page", p.getJSON(t, f, "/api/v1/persons/"+tr.living))
					}
					for _, item := range p.getJSON(t, f, "/api/v1/search?q=Smith")["items"].([]any) {
						check("search", item.(map[string]any))
					}

					family := p.getJSON(t, f, "/api/v1/families/"+tr.family)
					partner1, partner2 := family["partner1"].(map[string]any), family["partner2"].(map[string]any)
					check("family partner 1", partner1)
					if p.seesLiving {
						check("family partner 2", partner2)
					} else if got := partner2["profile_photo_id"]; got != nil {
						t.Errorf("family placeholder's profile_photo_id = %v, want none", got)
					}

					descendancy := p.getJSON(t, f, "/api/v1/descendancy/"+tr.dead)
					root := descendancy["root"].(map[string]any)
					check("descendancy root", root)
					if p.seesLiving {
						pedigree := p.getJSON(t, f, "/api/v1/pedigree/"+tr.kid)["root"].(map[string]any)
						check("pedigree root", pedigree)
						for _, parent := range []string{"father", "mother"} {
							if node, ok := pedigree[parent].(map[string]any); ok {
								check("pedigree "+parent, node)
							}
						}
					}
				})
			}
		})
	}
}
