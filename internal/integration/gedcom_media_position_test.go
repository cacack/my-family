package integration_test

import (
	"bytes"
	"context"
	"maps"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
)

// mediaPositionGedcom links OBJE records under a person's birth, a person's
// life event, a citation and a family's marriage, and at record level.
const mediaPositionGedcom = `0 HEAD
1 GEDC
2 VERS 5.5.1
2 FORM LINEAGE-LINKED
1 CHAR UTF-8
0 @M1@ OBJE
1 FILE birth.jpg
2 TITL Birth certificate
0 @M2@ OBJE
1 FILE grave.jpg
2 TITL Grave
0 @M3@ OBJE
1 FILE census.jpg
2 TITL Census page
0 @M4@ OBJE
1 FILE wedding.jpg
2 TITL Wedding
0 @M5@ OBJE
1 FILE portrait.jpg
2 TITL Portrait
0 @S1@ SOUR
1 TITL Census
0 @I1@ INDI
1 NAME John /Doe/
1 OBJE @M5@
1 BIRT
2 DATE 1900
2 OBJE @M1@
1 BURI
2 PLAC Springfield
2 OBJE @M2@
2 SOUR @S1@
3 OBJE @M3@
1 FAMS @F1@
0 @F1@ FAM
1 HUSB @I1@
1 MARR
2 DATE 1925
2 OBJE @M4@
0 TRLR
`

// TestGedcom_MediaKeepsItsPosition imports media linked under events and a
// citation, on every backend: each item keeps where its link sat after a
// replay of the log, and a GEDCOM 5.5.1 or 7.0 export re-imports to the same
// owner and position for every item (#1753).
func TestGedcom_MediaKeepsItsPosition(t *testing.T) {
	want := map[string]string{
		"Birth certificate": "person > record person_birth",
		"Grave":             "person > event person_burial",
		"Census page":       "person > citation of person_burial",
		"Wedding":           "family > record family_marriage",
		"Portrait":          "person",
	}
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			h := command.NewHandlerWithBranches(st.events, st.read, st.branches, st.snapshots)
			if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "p.ged", Reader: strings.NewReader(mediaPositionGedcom)}); err != nil {
				t.Fatalf("import: %v", err)
			}
			if got := mediaPositions(t, ctx, st.read); !maps.Equal(got, want) {
				t.Fatalf("imported positions = %v, want %v", got, want)
			}

			fresh := backend.setup(t)
			replayLog(t, ctx, st.events, fresh.read)
			if got := mediaPositions(t, ctx, fresh.read); !maps.Equal(got, want) {
				t.Errorf("replayed positions = %v, want %v", got, want)
			}

			for _, version := range []gedcomgo.Version{gedcomgo.Version551, gedcomgo.Version70} {
				var buf bytes.Buffer
				if _, err := gedcom.NewExporter(st.read).ExportWithOptions(ctx, &buf, gedcom.ExportOptions{TargetVersion: version}); err != nil {
					t.Fatalf("export %s: %v", version, err)
				}
				again := backend.setup(t)
				h := command.NewHandlerWithBranches(again.events, again.read, again.branches, again.snapshots)
				if _, err := h.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "again.ged", Reader: &buf}); err != nil {
					t.Fatalf("re-import %s: %v", version, err)
				}
				if got := mediaPositions(t, ctx, again.read); !maps.Equal(got, want) {
					t.Errorf("%s re-imported positions = %v, want %v", version, got, want)
				}
			}
		})
	}
}

// mediaPositions describes where each media item of rs sits, by title: its
// owner's type, then the record fact, life event or citation of that owner its
// link sat under, if any.
func mediaPositions(t *testing.T, ctx context.Context, rs repository.ReadModelStore) map[string]string {
	t.Helper()
	all, err := rs.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil {
		t.Fatalf("list media: %v", err)
	}
	positions := make(map[string]string, len(all))
	for _, m := range all {
		position := m.EntityType
		switch {
		case m.CitationID != nil:
			c, err := rs.GetCitation(ctx, domain.MainBranchID, *m.CitationID)
			if err != nil || c == nil || c.FactOwnerID != m.EntityID {
				t.Fatalf("%s citation = %+v, %v; want one of its owner", m.Title, c, err)
			}
			position += " > citation of " + string(c.FactType)
		case m.FactID != nil && *m.FactID == m.EntityID:
			position += " > record " + string(m.FactType)
		case m.FactID != nil:
			e, err := rs.GetEvent(ctx, domain.MainBranchID, *m.FactID)
			if err != nil || e == nil || e.OwnerID != m.EntityID || e.FactType != m.FactType {
				t.Fatalf("%s event = %+v, %v; want a %s of its owner", m.Title, e, err, m.FactType)
			}
			position += " > event " + string(e.FactType)
		}
		positions[m.Title] = position
	}
	return positions
}
