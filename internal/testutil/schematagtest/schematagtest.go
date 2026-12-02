// Package schematagtest is the shared GEDCOM schema tag suite every
// repository.ReadModelStore runs, so the backends cannot drift (DB-001).
package schematagtest

import (
	"context"
	"maps"
	"testing"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// Run projects two GedcomImported events into store and checks the tag URIs
// they declared (#1852): a later import's URI for a tag replaces the earlier
// one, the other tags are kept, and an import that declared none changes
// nothing.
func Run(t *testing.T, store repository.ReadModelStore) {
	t.Helper()
	ctx := context.Background()
	projector := repository.NewProjector(store, nil)

	if got, err := store.ListGedcomSchemaTags(ctx); err != nil || len(got) != 0 {
		t.Fatalf("ListGedcomSchemaTags on an empty store = %v, %v; want none", got, err)
	}

	for i, tags := range []map[string]string{
		{"_APID": "https://example.com/ext/_APID", "_WLNK": "https://example.com/ext/_WLNK"},
		nil,
		{"_APID": "https://example.org/apid"},
	} {
		event := domain.NewGedcomImported("t.ged", 1, 0, 0, nil, nil)
		event.SchemaTags = tags
		if err := projector.Project(ctx, event, int64(i+1), domain.MainBranchID); err != nil {
			t.Fatalf("project import %d: %v", i, err)
		}
	}

	got, err := store.ListGedcomSchemaTags(ctx)
	if err != nil {
		t.Fatalf("ListGedcomSchemaTags: %v", err)
	}
	want := map[string]string{"_APID": "https://example.org/apid", "_WLNK": "https://example.com/ext/_WLNK"}
	if !maps.Equal(got, want) {
		t.Errorf("ListGedcomSchemaTags = %v, want %v", got, want)
	}
}
