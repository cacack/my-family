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

			if rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/persons/" + tr.dead + "/life-events", cookie: owner,
				body: `{"fact_type":"person_burial","place":"Oakwood"}`}); rec.Code != http.StatusCreated {
				t.Fatalf("add burial: %d %s", rec.Code, rec.Body)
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

					// Every person list, and the home person of an account (#2277).
					for _, path := range []string{
						"/api/v1/persons",
						"/api/v1/browse/surnames/Smith/persons",
						"/api/v1/browse/places/" + springfieldPlaceID + "/persons",
						"/api/v1/browse/cemeteries/Oakwood/persons",
					} {
						items, _ := p.getJSON(t, f, path)["items"].([]any)
						if len(items) == 0 {
							t.Errorf("%s lists no one", path)
						}
						for _, item := range items {
							check(path, item.(map[string]any))
						}
					}
					if p.cookie != nil {
						f.setHome(t, p.cookie, tr.dead)
						check("home person", p.getJSON(t, f, homePersonPath)["person"].(map[string]any))
					}

					// The family tree: Dora, her spouse Lena and their child
					// Kit, then the same couple as Kit's parents.
					treeRoot := p.getJSON(t, f, "/api/v1/tree/"+tr.dead)["root"].(map[string]any)
					check("tree root", treeRoot)
					spouse := treeRoot["spouses"].([]any)[0].(map[string]any)
					check("tree spouse", spouse)
					for _, child := range treeRoot["children"].([]any) {
						check("tree child", child.(map[string]any))
					}
					if p.seesLiving {
						kid := p.getJSON(t, f, "/api/v1/tree/"+tr.kid)["root"].(map[string]any)
						check("tree father", kid["father"].(map[string]any))
						check("tree mother", kid["mother"].(map[string]any))

						relationship := p.getJSON(t, f, "/api/v1/relationship/"+tr.dead+"/"+tr.living)
						check("relationship person A", relationship["personA"].(map[string]any))
						check("relationship person B", relationship["personB"].(map[string]any))
					}

					descendancy := p.getJSON(t, f, "/api/v1/descendancy/"+tr.dead)
					root := descendancy["root"].(map[string]any)
					check("descendancy root", root)
					check("descendancy spouse", root["spouses"].([]any)[0].(map[string]any))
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

// TestUploadMedia_ProfilePhoto uploads an edited photo as a person's profile
// photo in one request (#1924): it replaces the one they had, leaves that
// item as it was, and on a research branch is the photo there only.
func TestUploadMedia_ProfilePhoto(t *testing.T) {
	server := setupBranchTestServer()
	ada := createPerson(t, server, "Ada", "Lovelace")
	original := uploadTestPhoto(t, server, ada)
	if rec := do(t, server, http.MethodPut, "/api/v1/media/"+original, `{"profile_photo":true,"version":1}`); rec.Code != http.StatusOK {
		t.Fatalf("mark original: %d %s", rec.Code, rec.Body)
	}
	upload := func(path, filename string, data []byte, profilePhoto string) *httptest.ResponseRecorder {
		t.Helper()
		req, err := createMultipartRequest(path, "file", filename, data,
			map[string]string{"title": "Edited", "media_type": "photo", "profile_photo": profilePhoto})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		return rec
	}
	profilePhoto := func(query string) any {
		t.Helper()
		rec := do(t, server, http.MethodGet, "/api/v1/persons/"+ada+query, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("get person: %d %s", rec.Code, rec.Body)
		}
		return decodeJSON(t, rec)["profile_photo_id"]
	}

	branch := createBranch(t, server, "edit")
	rec := upload("/api/v1/persons/"+ada+"/media?branch="+branch, "edited.jpg", createTestJPEGImage(), "true")
	if rec.Code != http.StatusCreated {
		t.Fatalf("branch upload: %d %s", rec.Code, rec.Body)
	}
	onBranch := decodeJSON(t, rec)["id"].(string)
	if got := profilePhoto("?branch=" + branch); got != onBranch {
		t.Errorf("branch profile_photo_id = %v, want the branch upload %s", got, onBranch)
	}
	if got := profilePhoto(""); got != original {
		t.Errorf("main profile_photo_id = %v after a branch upload, want the original %s", got, original)
	}

	rec = upload("/api/v1/persons/"+ada+"/media", "edited.jpg", createTestJPEGImage(), "true")
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	edited := decodeJSON(t, rec)
	if edited["profile_photo"] != true {
		t.Errorf("uploaded item = %v, want profile_photo true", edited)
	}
	if got := profilePhoto(""); got != edited["id"] {
		t.Errorf("profile_photo_id = %v, want the upload %v", got, edited["id"])
	}
	orig := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/media/"+original, ""))
	if orig["profile_photo"] != nil || orig["version"] != float64(3) {
		t.Errorf("original = %v, want its mark cleared and nothing else", orig)
	}

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"not a boolean": upload("/api/v1/persons/"+ada+"/media", "edited.jpg", createTestJPEGImage(), "yes"),
		"a PDF":         upload("/api/v1/persons/"+ada+"/media", "will.pdf", []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF"), "true"),
	} {
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, rec.Code, rec.Body)
		}
	}
}
