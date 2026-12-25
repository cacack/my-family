package api

import (
	"github.com/oapi-codegen/nullable"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
)

// notesInput returns a create request's notes field as the command stores it:
// one text, any domain.NoteSeparator in it replaced by a blank line, so only a
// GEDCOM import or a merge stores several notes (#1940).
func notesInput(notes *string) string {
	return domain.NotesText(stringValue(notes))
}

// notesPatch is notesInput for an update request's notes field. Several
// stored notes sent back unchanged stay apart (command.keepSeparateNotes).
func notesPatch(notes nullable.Nullable[string]) command.Patch[string] {
	return patchMap(notes, domain.NotesText)
}

// notesFields returns a stored notes value as a response gives it: as one
// text (notesText) and as its notes one item each (noteItems), so notes a
// GEDCOM import read as separate NOTEs stay apart (#1859).
func notesFields(notes string) (text *string, items *[]string) {
	return notesText(notes), noteItems(notes)
}

// notesText returns a stored notes value as one text, its notes separated by
// a blank line (domain.NotesText), or nil when it is empty.
func notesText(notes string) *string {
	if notes == "" {
		return nil
	}
	text := domain.NotesText(notes)
	return &text
}

// noteItems returns the notes of a stored notes value one item each, in
// order (domain.SplitNotes), or nil when it has none.
func noteItems(notes string) *[]string {
	if notes == "" {
		return nil
	}
	items := domain.SplitNotes(notes)
	return &items
}

// nameNotesText returns a name's stored notes as one text (domain.NotesText).
// A name's response always holds its notes, empty when it has none.
func nameNotesText(notes string) *string {
	text := domain.NotesText(notes)
	return &text
}
