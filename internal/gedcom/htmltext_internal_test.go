package gedcom

import "testing"

func TestIsHTMLNote(t *testing.T) {
	tests := []struct {
		mime string
		want bool
	}{
		{"text/html", true},
		{"TEXT/HTML; charset=utf-8", true},
		{"text/plain", false},
		{"", false},
		{"not a type;;", false},
	}
	for _, tt := range tests {
		if got := isHTMLNote(NoteData{MIME: tt.mime}); got != tt.want {
			t.Errorf("isHTMLNote(%q) = %v, want %v", tt.mime, got, tt.want)
		}
	}
}

func TestHTMLToText(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"plain", "No markup.", "No markup."},
		{"inline tags", "A <b>bold</b> and <i>italic</i> word.", "A bold and italic word."},
		{"entities", "Tom &amp; Jerry &lt;3 &nbsp;x", "Tom & Jerry <3 x"},
		{"paragraphs", "<p>One.</p>\n\n<p>Two.</p>", "One.\nTwo."},
		{"line break", "One.<br/>Two.<br>Three.", "One.\nTwo.\nThree."},
		{"list", "<ul><li>a</li><li>b</li></ul>", "a\nb"},
		{"source white space", "Spread\n  over\tlines", "Spread over lines"},
		{"space between tags", "a<b> b</b>", "a b"},
		{"script and style", "<style>p{}</style>Kept<script>alert(1)</script>.", "Kept."},
		{"empty", "<p></p>", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := htmlToText(tt.in); got != tt.want {
				t.Errorf("htmlToText(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
