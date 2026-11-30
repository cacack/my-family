package gedcom

import (
	"mime"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// isHTMLNote reports whether note is a GEDCOM 7.0 shared note whose text is
// HTML (MIME text/html).
func isHTMLNote(note NoteData) bool {
	mediaType, _, err := mime.ParseMediaType(note.MIME)
	return err == nil && mediaType == "text/html"
}

// htmlBreaks are the elements whose start or end begins a new line of text.
var htmlBreaks = map[string]bool{
	"br": true, "p": true, "div": true, "li": true, "tr": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"blockquote": true, "pre": true, "ul": true, "ol": true, "table": true,
}

// htmlToText returns the plain text of an HTML fragment for a plain-text
// field: markup removed, entities decoded, runs of white space collapsed to
// one space, a line per block or <br>, and the text of script and style
// elements left out (#1774).
func htmlToText(s string) string {
	var b strings.Builder
	skip := 0
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return plainLines(b.String())
		case html.TextToken:
			if skip == 0 {
				b.WriteString(strings.Map(func(r rune) rune {
					if unicode.IsSpace(r) {
						return ' '
					}
					return r
				}, string(z.Text())))
			}
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			switch tag := string(name); {
			case tag == "script" || tag == "style":
				if tt == html.StartTagToken {
					skip++
				} else if tt == html.EndTagToken && skip > 0 {
					skip--
				}
			case htmlBreaks[tag]:
				b.WriteByte('\n')
			}
		}
	}
}

// plainLines collapses each run of spaces in s to one, trims each line and
// drops the empty ones.
func plainLines(s string) string {
	var lines []string
	for line := range strings.SplitSeq(s, "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
