package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
)

// TestPrivacyRedaction_MediaTagPersonProbe checks that a caller who may not
// see a private person cannot tell that person's ID from an unknown one by
// tagging a photo with it (#2037). The tag commands look the person up in the
// unfiltered store, so this holds only while every role that may write tags
// sees private people (ADR-008 §4): a principal below editor, or an owner
// previewing as one, is refused before any lookup, with the same response for
// both IDs.
func TestPrivacyRedaction_MediaTagPersonProbe(t *testing.T) {
	f, tr, principals := redactionFixture(t, false)
	owner := principals[0].cookie
	principals = append(principals,
		privacyPrincipal{name: "owner previewing as viewer", cookie: owner},
		privacyPrincipal{name: "owner previewing as visitor", cookie: owner},
	)
	preview := map[string]*http.Cookie{
		"owner previewing as viewer":  previewCookie("viewer"),
		"owner previewing as visitor": previewCookie("visitor"),
	}

	rec := f.do(t, request{method: http.MethodPost, path: "/api/v1/media/" + tr.deadMedia + "/tags", cookie: owner,
		body: `{"left":0,"top":0}`})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tag an unknown face: %d %s", rec.Code, rec.Body)
	}
	tagID := decode[map[string]any](t, rec)["id"].(string)
	tagVersion := func() int64 {
		t.Helper()
		items := principals[0].getJSON(t, f, "/api/v1/media/"+tr.deadMedia+"/tags")["items"].([]any)
		for _, item := range items {
			if tag := item.(map[string]any); tag["id"] == tagID {
				return int64(tag["version"].(float64))
			}
		}
		t.Fatalf("tag %s not listed", tagID)
		return 0
	}

	unknown := uuid.NewString()
	for _, p := range principals {
		t.Run(p.name, func(t *testing.T) {
			var more []*http.Cookie
			if c := preview[p.name]; c != nil {
				more = []*http.Cookie{c}
			}
			for _, op := range []struct {
				name string
				send func(person string) *httptest.ResponseRecorder
			}{
				{"create", func(person string) *httptest.ResponseRecorder {
					return f.do(t, request{method: http.MethodPost, path: "/api/v1/media/" + tr.deadMedia + "/tags",
						cookie: p.cookie, more: more, body: fmt.Sprintf(`{"person_id":%q,"left":0,"top":0}`, person)})
				}},
				{"update", func(person string) *httptest.ResponseRecorder {
					return f.do(t, request{method: http.MethodPut, path: "/api/v1/media/" + tr.deadMedia + "/tags/" + tagID,
						cookie: p.cookie, more: more, body: fmt.Sprintf(`{"person_id":%q,"version":%d}`, person, tagVersion())})
				}},
			} {
				t.Run(op.name, func(t *testing.T) {
					private, missing := op.send(tr.private), op.send(unknown)
					if p.seesPrivate {
						// A caller who sees Petra may tag her; only the unknown ID is refused.
						if private.Code/100 != 2 || missing.Code != http.StatusBadRequest {
							t.Errorf("private: %d %s; unknown: %d %s; want success, then 400",
								private.Code, private.Body, missing.Code, missing.Body)
						}
						return
					}
					if private.Code/100 == 2 {
						t.Fatalf("a caller who may not see Petra tagged her: %d %s", private.Code, private.Body)
					}
					if private.Code != missing.Code || private.Body.String() != missing.Body.String() {
						t.Errorf("private ID: %d %s; unknown ID: %d %s; want the same response",
							private.Code, private.Body, missing.Code, missing.Body)
					}
				})
			}
		})
	}
}
