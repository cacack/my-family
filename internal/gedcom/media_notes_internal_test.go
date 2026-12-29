package gedcom

import (
	"slices"
	"testing"

	"github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// mediaText is the notes an OBJE record or link is written with.
type mediaText struct {
	xrefs, inline []string
}

// Each item's description is written with a pointer for each shared note in
// it, and re-reading the pointers and text gives the description back (#1901).
func TestShareMediaText_SharedNotes(t *testing.T) {
	const htmlText = "<p>Scanned in <b>2001</b>.</p>"
	notes := []repository.NoteReadModel{
		{ID: uuid.New(), GedcomXref: "@N1@", Text: "Reunion."},
		{ID: uuid.New(), GedcomXref: "@N2@", Text: "Reunion.\n\nOn the farm."},
		{ID: uuid.New(), GedcomXref: "@N3@", Text: "Second from the left."},
		{ID: uuid.New(), GedcomXref: "@N4@", Text: htmlText, MIME: "text/html"},
		{ID: uuid.New(), GedcomXref: "@N5@", Text: "Adopted.", Restriction: domain.Restriction("CONFIDENTIAL")},
		{ID: uuid.New(), GedcomXref: "@N6@"},
	}
	xrefs := make(map[uuid.UUID]string)
	texts := map[string]string{"@N4@": "Scanned in 2001."}
	for _, n := range notes {
		xrefs[n.ID] = n.GedcomXref
		if n.MIME == "" {
			texts[n.GedcomXref] = n.Text
		}
	}

	tests := []struct {
		name         string
		noHTML       bool
		descriptions []string
		record       mediaText
		links        []mediaText
	}{
		{"no description", false, []string{""}, mediaText{}, []mediaText{{}}},
		{"no shared note", false, []string{"A\n\nB"}, mediaText{inline: []string{"A\n\nB"}}, []mediaText{{}}},
		{"longest note first", false, []string{"Reunion.\n\nOn the farm.\n\nA"},
			mediaText{[]string{"@N2@"}, []string{"A"}}, []mediaText{{}}},
		{"part of a note", false, []string{"Reunion.\n\nOn the"},
			mediaText{[]string{"@N1@"}, []string{"On the"}}, []mediaText{{}}},
		{"edited note", false, []string{"Third from the left."}, mediaText{inline: []string{"Third from the left."}}, []mediaText{{}}},
		{"private note", false, []string{"Adopted."}, mediaText{inline: []string{"Adopted."}}, []mediaText{{}}},
		{"text repeated", false, []string{"Reunion.\n\nReunion."},
			mediaText{[]string{"@N1@"}, []string{"Reunion."}}, []mediaText{{}}},
		{"note after text", false, []string{"Reunion.\n\nA\n\nSecond from the left.\n\nB"},
			mediaText{[]string{"@N1@"}, []string{"A"}}, []mediaText{{[]string{"@N3@"}, []string{"B"}}}},
		{"note after text twice", false, []string{"A\n\nReunion.\n\nB\n\nSecond from the left."},
			mediaText{inline: []string{"A"}}, []mediaText{{[]string{"@N1@"}, []string{"B\n\nSecond from the left."}}}},
		{"HTML note", false, []string{"Scanned in 2001."}, mediaText{xrefs: []string{"@N4@"}}, []mediaText{{}}},
		{"HTML note before 7.0", true, []string{"Scanned in 2001."}, mediaText{inline: []string{"Scanned in 2001."}}, []mediaText{{}}},
		{"items share a note", false, []string{"Reunion.\n\nA\n\nSecond from the left.", "Reunion.\n\nA"},
			mediaText{[]string{"@N1@"}, []string{"A"}}, []mediaText{{xrefs: []string{"@N3@"}}, {}}},
		{"items share a note after text", false, []string{"A\n\nReunion.\n\nB", "A\n\nReunion.\n\nC"},
			mediaText{inline: []string{"A"}}, []mediaText{{[]string{"@N1@"}, []string{"B"}}, {[]string{"@N1@"}, []string{"C"}}}},
		{"items share a note's first paragraph", false, []string{"Reunion.\n\nOn the farm.", "Reunion.\n\nA"},
			mediaText{}, []mediaText{{xrefs: []string{"@N2@"}}, {[]string{"@N1@"}, []string{"A"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obj := &gedcom.MediaObject{Files: []*gedcom.MediaFile{{}}}
			var items []linkedMedia
			for _, d := range tt.descriptions {
				items = append(items, linkedMedia{repository.MediaReadModel{Description: d}, &gedcom.MediaLink{}})
			}
			shareMediaText(&gedcom.Record{Entity: obj}, items, newMediaNoteIndex(notes, xrefs, !tt.noHTML), false)

			check := func(where string, xrefs, inline []string, want mediaText) {
				if !slices.Equal(xrefs, want.xrefs) || !slices.Equal(inline, want.inline) {
					t.Errorf("%s = %q, %q; want %q, %q", where, xrefs, inline, want.xrefs, want.inline)
				}
			}
			check("record", obj.NoteXRefs, obj.InlineNotes, tt.record)
			for i, it := range items {
				check("link", it.link.NoteXRefs, it.link.InlineNotes, tt.links[i])
				var read []string
				for _, side := range []mediaText{{obj.NoteXRefs, obj.InlineNotes}, {it.link.NoteXRefs, it.link.InlineNotes}} {
					for _, xref := range side.xrefs {
						read = append(read, texts[xref])
					}
					read = append(read, side.inline...)
				}
				if got := joinNonEmpty(mediaTextJoin, read...); got != tt.descriptions[i] {
					t.Errorf("read back %q, want %q", got, tt.descriptions[i])
				}
			}
		})
	}
}
