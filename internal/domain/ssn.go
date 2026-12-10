package domain

import (
	"regexp"
	"strings"
)

// ssnPattern finds candidates for a US Social Security number as written in
// a record: NNN-NN-NNNN. standsAlone rejects those that are part of a longer
// number.
var ssnPattern = regexp.MustCompile(`\d{3}-\d{2}-\d{4}`)

// MaskSocialSecurityNumbers returns text with every Social Security number
// written NNN-NN-NNNN masked to ***-**-NNNN, keeping the last four digits
// (ADR-008 §4, #1827). A match that touches a letter or digit on either
// side, or a hyphen joining it to another digit, is part of another
// identifier (a longer certificate or phone number) and is left as written,
// as is every other form. A hyphen joining a label or suffix, as in
// SSN-123-45-6789, does not save the number: a missed mask discloses it,
// while an extra one only hides part of another identifier.
func MaskSocialSecurityNumbers(text string) string {
	matches := ssnPattern.FindAllStringIndex(text, -1)
	if matches == nil {
		return text
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		if !standsAlone(text, m[0], m[1]) {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString("***-**-")
		b.WriteString(text[m[1]-4 : m[1]])
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

// standsAlone reports whether text[start:end] is bounded on both sides by
// the text's edge or a byte that cannot continue a number: neither a letter
// or digit, nor a hyphen followed (or, before the match, preceded) by a digit.
func standsAlone(text string, start, end int) bool {
	before := start == 0 || !alphanumeric(text[start-1]) &&
		(text[start-1] != '-' || start < 2 || !digit(text[start-2]))
	after := end == len(text) || !alphanumeric(text[end]) &&
		(text[end] != '-' || end+1 >= len(text) || !digit(text[end+1]))
	return before && after
}

func alphanumeric(c byte) bool {
	return digit(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func digit(c byte) bool { return c >= '0' && c <= '9' }
