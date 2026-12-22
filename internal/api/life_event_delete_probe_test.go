package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPrivacyRedaction_LifeEventDeleteCitedFromPrivateSource checks that the
// refusal to delete a cited life event does not reveal a private source's
// title or ID to a caller who may not see that source (#2086). The command
// names the citation from the unfiltered store, so this holds only while
// every role that may delete life events sees private sources (ADR-008 §4):
// a principal below editor, or an owner previewing as one, is refused before
// the command runs, with the same response as for an event nothing cites. A
// caller who sees the source still gets its title and ID (#1949).
func TestPrivacyRedaction_LifeEventDeleteCitedFromPrivateSource(t *testing.T) {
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

	create := func(path, body string) map[string]any {
		t.Helper()
		rec := f.do(t, request{method: http.MethodPost, path: path, cookie: owner, body: body})
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST %s: %d %s", path, rec.Code, rec.Body)
		}
		return decode[map[string]any](t, rec)
	}
	const title = "Sealed Parish Register"
	sourceID := create("/api/v1/sources", fmt.Sprintf(`{"source_type":"church_record","title":%q,"private":true}`, title))["id"].(string)
	lifeEvents := "/api/v1/persons/" + tr.dead + "/life-events"
	cited := create(lifeEvents, `{"fact_type":"person_burial"}`)
	uncited := create(lifeEvents, `{"fact_type":"person_burial"}`)
	citationID := create("/api/v1/citations", fmt.Sprintf(`{"source_id":%q,"fact_type":"person_burial","fact_owner_id":%q,"fact_id":%q}`,
		sourceID, tr.dead, cited["id"]))["id"].(string)
	deletePath := func(event map[string]any) string {
		return fmt.Sprintf("/api/v1/life-events/%s?version=%v", event["id"], event["version"])
	}

	for _, p := range principals {
		t.Run(p.name, func(t *testing.T) {
			var more []*http.Cookie
			if c := preview[p.name]; c != nil {
				more = []*http.Cookie{c}
			}
			send := func(method, path string) *httptest.ResponseRecorder {
				return f.do(t, request{method: method, path: path, cookie: p.cookie, more: more})
			}
			sees := send(http.MethodGet, "/api/v1/sources/"+sourceID).Code == http.StatusOK
			if sees != p.seesPrivate {
				t.Fatalf("GET the private source: sees = %v, want %v", sees, p.seesPrivate)
			}

			rec := send(http.MethodDelete, deletePath(cited))
			if p.seesPrivate {
				// The refusal names the source and points to the citation (#1949).
				body := decode[map[string]any](t, rec)
				details, _ := body["details"].(map[string]any)
				if rec.Code != http.StatusConflict || !strings.Contains(body["message"].(string), title) ||
					details["source_id"] != sourceID || details["citation_id"] != citationID {
					t.Errorf("delete: %d %s; want 409 naming %q, source %s and citation %s",
						rec.Code, rec.Body, title, sourceID, citationID)
				}
				return
			}
			if rec.Code/100 == 2 || rec.Code == http.StatusConflict {
				t.Fatalf("a caller who may not see the source reached the command: %d %s", rec.Code, rec.Body)
			}
			for _, secret := range []string{title, sourceID, citationID} {
				if strings.Contains(rec.Body.String(), secret) {
					t.Errorf("delete response %s reveals %q", rec.Body, secret)
				}
			}
			other := send(http.MethodDelete, deletePath(uncited))
			if rec.Code != other.Code || rec.Body.String() != other.Body.String() {
				t.Errorf("cited: %d %s; uncited: %d %s; want the same response", rec.Code, rec.Body, other.Code, other.Body)
			}
		})
	}
}
