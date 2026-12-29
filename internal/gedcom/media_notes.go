package gedcom

import (
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/repository"
)

// mediaNoteText returns the text a media description gives for a shared note:
// the note's own, without markup when it is HTML (#1774).
func mediaNoteText(note NoteData) string {
	if isHTMLNote(note) {
		return htmlToText(note.Text)
	}
	return note.Text
}

// mediaNoteIndex finds the shared notes whose text an import copied into a
// media description (mediaNotes), so that export points to the note instead
// of writing its text a second time (#1901). The read model does not record
// which notes those were, so any note with the same text matches. It holds the
// notes by the first paragraph of their text, the longest first.
type mediaNoteIndex map[string][]indexedNote

// indexedNote is a note's export xref and the paragraphs of its text.
type indexedNote struct {
	xref       string
	paragraphs []string
}

// newMediaNoteIndex indexes notes, whose export xrefs are xrefs. A private
// note is left out, as an import does not copy its text. So is an HTML note
// when html is false: a 5.5 or 5.5.1 export drops its MIME, and a re-import
// would copy its markup.
func newMediaNoteIndex(notes []repository.NoteReadModel, xrefs map[uuid.UUID]string, html bool) mediaNoteIndex {
	index := make(mediaNoteIndex)
	for _, n := range notes {
		data := NoteData{Text: n.Text, MIME: n.MIME}
		text := mediaNoteText(data)
		if text == "" || n.Restriction.IsPrivate() || (!html && isHTMLNote(data)) {
			continue
		}
		paragraphs := strings.Split(text, mediaTextJoin)
		index[paragraphs[0]] = append(index[paragraphs[0]], indexedNote{xrefs[n.ID], paragraphs})
	}
	for _, found := range index {
		slices.SortStableFunc(found, func(a, b indexedNote) int { return len(b.paragraphs) - len(a.paragraphs) })
	}
	return index
}

// mediaTextPart is a part of a media description: the text of a shared note,
// named by its export xref, or else a paragraph with no noteXref.
type mediaTextPart struct {
	noteXref, text string
}

// split returns the parts of description. Each note is found once: an import
// gives a note pointed to twice only once, so a repeat of its text stays text.
func (index mediaNoteIndex) split(description string) []mediaTextPart {
	if description == "" {
		return nil
	}
	var parts []mediaTextPart
	found := make(map[string]bool)
	paragraphs := strings.Split(description, mediaTextJoin)
	for len(paragraphs) > 0 {
		candidates := index[paragraphs[0]]
		i := slices.IndexFunc(candidates, func(n indexedNote) bool {
			return !found[n.xref] && len(n.paragraphs) <= len(paragraphs) &&
				slices.Equal(n.paragraphs, paragraphs[:len(n.paragraphs)])
		})
		if i < 0 {
			parts = append(parts, mediaTextPart{text: paragraphs[0]})
			paragraphs = paragraphs[1:]
			continue
		}
		note := candidates[i]
		found[note.xref] = true
		parts = append(parts, mediaTextPart{noteXref: note.xref, text: strings.Join(note.paragraphs, mediaTextJoin)})
		paragraphs = paragraphs[len(note.paragraphs):]
	}
	return parts
}

// leadingMediaNotes returns the notes parts begin with, the text that follows
// them, and the parts after that, which begin with a note. An import reads an
// OBJE record's or link's pointers ahead of its text, so this is as much as
// one of them can hold in order.
func leadingMediaNotes(parts []mediaTextPart) (xrefs []string, text string, rest []mediaTextPart) {
	for len(parts) > 0 && parts[0].noteXref != "" {
		xrefs = append(xrefs, parts[0].noteXref)
		parts = parts[1:]
	}
	n := slices.IndexFunc(parts, func(p mediaTextPart) bool { return p.noteXref != "" })
	if n < 0 {
		n = len(parts)
	}
	return xrefs, joinMediaText(parts[:n]), parts[n:]
}

// joinMediaText returns the text of parts, as split was given it.
func joinMediaText(parts []mediaTextPart) string {
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = p.text
	}
	return strings.Join(texts, mediaTextJoin)
}
