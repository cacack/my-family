package domain

import (
	"strings"

	gedcomlib "github.com/cacack/gedcom-go/v3/gedcom"
)

// NoteSeparator separates the notes of a notes field that holds several, as a
// GEDCOM import writes a record's or event's several NOTEs (#1859). It is the
// ASCII record separator, which GEDCOM bans from line values and a text box
// does not type, so a note's own blank lines stay inside it.
const NoteSeparator = "\x1e"

// legacyNoteJoin joined the notes of a notes field before NoteSeparator.
const legacyNoteJoin = "\n\n"

// NoteJoinOf returns the separator v's notes are joined with: NoteSeparator,
// or a blank line for a value with no NoteSeparator, which holds one note or
// was written before NoteSeparator (#1859).
func NoteJoinOf(v string) string {
	if strings.Contains(v, NoteSeparator) {
		return NoteSeparator
	}
	return legacyNoteJoin
}

// SplitNotes returns the notes v holds, in order, leaving out empty ones. A
// value with no NoteSeparator is one note, except that each blank-line
// separated part that is a NOTE pointer (an xref, which an import keeps
// verbatim) is a note of its own: before NoteSeparator, an import joined a
// record's NOTE pointers and texts with a blank line.
func SplitNotes(v string) []string {
	if v == "" {
		return nil
	}
	if strings.Contains(v, NoteSeparator) {
		var notes []string
		for _, n := range strings.Split(v, NoteSeparator) {
			if n != "" {
				notes = append(notes, n)
			}
		}
		return notes
	}
	var notes, text []string
	flush := func() {
		if len(text) > 0 {
			notes = append(notes, strings.Join(text, legacyNoteJoin))
			text = nil
		}
	}
	for _, part := range strings.Split(v, legacyNoteJoin) {
		if gedcomlib.IsPointerXRef(part) {
			flush()
			notes = append(notes, part)
		} else {
			text = append(text, part)
		}
	}
	flush()
	return notes
}

// JoinNotes returns the notes of a, then those of b, as one stored value: each
// note of either (SplitNotes) stays a note of its own, joined with
// NoteSeparator. When one is empty it returns the other as it is.
func JoinNotes(a, b string) string {
	switch {
	case b == "":
		return a
	case a == "":
		return b
	}
	return strings.Join(append(SplitNotes(a), SplitNotes(b)...), NoteSeparator)
}

// NotesText returns v as one text to show or edit: its notes separated by a
// blank line.
func NotesText(v string) string {
	return strings.ReplaceAll(v, NoteSeparator, legacyNoteJoin)
}
