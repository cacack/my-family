package domain

import (
	"slices"
	"testing"
)

func TestSplitNotes(t *testing.T) {
	tests := []struct {
		name string
		v    string
		want []string
	}{
		{"empty", "", nil},
		{"one note", "Born at home.", []string{"Born at home."}},
		{"one note with a blank line", "First paragraph.\n\nSecond paragraph.", []string{"First paragraph.\n\nSecond paragraph."}},
		{"several notes", "First note." + NoteSeparator + "Second note.", []string{"First note.", "Second note."}},
		{"several notes, one with a blank line", "A\n\nB" + NoteSeparator + "C", []string{"A\n\nB", "C"}},
		{"several notes with a pointer", "@N1@" + NoteSeparator + "Text.", []string{"@N1@", "Text."}},
		{"empty notes left out", NoteSeparator + "A" + NoteSeparator + NoteSeparator + "B", []string{"A", "B"}},
		{"legacy pointers apart from text", "@N1@\n\nOne.\n\nTwo.\n\n@N2@", []string{"@N1@", "One.\n\nTwo.", "@N2@"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SplitNotes(tt.v); !slices.Equal(got, tt.want) {
				t.Errorf("SplitNotes(%q) = %q, want %q", tt.v, got, tt.want)
			}
		})
	}
}

func TestNoteJoinOf(t *testing.T) {
	if got := NoteJoinOf("A" + NoteSeparator + "B"); got != NoteSeparator {
		t.Errorf("NoteJoinOf(several) = %q, want NoteSeparator", got)
	}
	if got := NoteJoinOf("A\n\nB"); got != "\n\n" {
		t.Errorf("NoteJoinOf(one) = %q, want a blank line", got)
	}
}

func TestNotesText(t *testing.T) {
	if got, want := NotesText("A\n\nB"+NoteSeparator+"C"), "A\n\nB\n\nC"; got != want {
		t.Errorf("NotesText = %q, want %q", got, want)
	}
}

func TestJoinNotes(t *testing.T) {
	tests := []struct{ name, a, b, want string }{
		{"both empty", "", "", ""},
		{"first empty", "", "B", "B"},
		{"second empty", "A", "", "A"},
		{"one each", "A\n\nstill A", "B", "A\n\nstill A" + NoteSeparator + "B"},
		{"several each", "A" + NoteSeparator + "B", "C" + NoteSeparator + "D", "A" + NoteSeparator + "B" + NoteSeparator + "C" + NoteSeparator + "D"},
		{"older pointers", "@N1@\n\nA", "B", "@N1@" + NoteSeparator + "A" + NoteSeparator + "B"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := JoinNotes(tt.a, tt.b); got != tt.want {
				t.Errorf("JoinNotes = %q, want %q", got, tt.want)
			}
		})
	}
}
