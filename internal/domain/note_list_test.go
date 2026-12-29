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

func TestEscapeNoteText(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"empty", "", ""},
		{"plain", "Born at home.", "Born at home."},
		{"no at signs", "N1", "N1"},
		{"pointer", "@N1@", "@@N1@"},
		{"pointer with a space", "@N 1@", "@@N 1@"},
		{"already doubled", "@@N1@", "@@@N1@"},
		{"doubled on both sides", "@@N1@@", "@@N1@@"},
		{"at signs only", "@@@", "@@@"},
		{"inside a line", "See @N1@", "See @N1@"},
		{"email", "ann@example.com", "ann@example.com"},
		{"paragraph of its own", "See\n\n@N1@\n\nabove", "See\n\n@@N1@\n\nabove"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EscapeNoteText(tt.text)
			if got != tt.want {
				t.Errorf("EscapeNoteText(%q) = %q, want %q", tt.text, got, tt.want)
			}
			if back := UnescapeNoteText(got); back != tt.text {
				t.Errorf("UnescapeNoteText(%q) = %q, want %q", got, back, tt.text)
			}
		})
	}
	// Text stored before the escape is left as it is.
	if got := UnescapeNoteText("@N 1@"); got != "@N 1@" {
		t.Errorf("UnescapeNoteText = %q, want it unchanged", got)
	}
}
