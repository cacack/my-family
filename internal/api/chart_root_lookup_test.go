package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository/memory"
)

// A failed lookup of a chart's root person is a server error, not a chart
// or a 404 (#1923).
func TestCharts_RootLookupFailureIs500(t *testing.T) {
	cfg := &config.Config{AuthMode: config.AuthModeOpen, Port: 8080, LogFormat: "text"}
	es := memory.NewEventStore()
	rs := &failingRelativeProjectionStore{ReadModelStore: memory.NewReadModelStore()}
	server := api.NewServer(cfg, es, rs, memory.NewSnapshotStore(es), nil)
	root, err := command.NewHandler(es, rs).CreatePerson(context.Background(), command.CreatePersonInput{GivenName: "Root", Surname: "Person"})
	if err != nil {
		t.Fatalf("CreatePerson: %v", err)
	}
	rs.failUnknownGetPerson = true // targetID is nil, so every GetPerson fails

	for _, chart := range []string{"tree", "pedigree", "descendancy", "ahnentafel"} {
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/"+chart+"/"+root.ID.String(), http.NoBody))
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("%s with a failing root lookup: %d %s, want 500", chart, rec.Code, rec.Body)
		}
	}
}
