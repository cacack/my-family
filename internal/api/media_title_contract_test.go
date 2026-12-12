package api_test

import (
	"os"
	"regexp"
	"strconv"
	"testing"

	"github.com/cacack/my-family/internal/domain"
)

// webMaxMediaTitleLength matches the web app's media title limit.
var webMaxMediaTitleLength = regexp.MustCompile(`const MAX_MEDIA_TITLE_LENGTH\b[^=]*=\s*(\d+)`)

// TestMediaTitleLimitMatches fails when the media title limit in the spec or
// the web app's forms drifts from domain.MaxMediaTitleLength, so the forms and
// the backend accept the same titles (#1905). All three count characters
// (code points): Go runes, JSON Schema's maxLength, and the web app's
// mediaTitleLength.
func TestMediaTitleLimitMatches(t *testing.T) {
	for _, name := range []string{"MediaUpload", "MediaUpdate", "Media"} {
		schema := apiSpec.Components.Schemas[name]
		if schema == nil || schema.Value.Properties["title"] == nil {
			t.Errorf("%s has no title property", name)
			continue
		}
		got := schema.Value.Properties["title"].Value.MaxLength
		if got == nil || *got != domain.MaxMediaTitleLength {
			t.Errorf("%s.title maxLength = %v, want %d", name, got, domain.MaxMediaTitleLength)
		}
	}

	const path = "../../web/src/lib/utils/mediaTitle.ts"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the web app's media title limit: %v", err)
	}
	m := webMaxMediaTitleLength.FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatalf("%s: no MAX_MEDIA_TITLE_LENGTH number constant found", path)
	}
	if got, _ := strconv.Atoi(m[1]); got != domain.MaxMediaTitleLength {
		t.Errorf("%s: MAX_MEDIA_TITLE_LENGTH = %d, domain has %d", path, got, domain.MaxMediaTitleLength)
	}
}
