package gedcom

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/cacack/gedcom-go/v3/decoder"
	"github.com/cacack/gedcom-go/v3/encoder"
	"github.com/cacack/gedcom-go/v3/gedcom"
)

// undeclaredTagURIBase is the start of the URI a GEDCOM 7.0 export declares
// for an extension tag no imported file gave one, the tag following it
// (#1852, ADR-013): the decision record that says how the app keeps and
// writes extension tags.
const undeclaredTagURIBase = "https://github.com/cacack/my-family/blob/main/docs/adr/013-gedcom-extension-structures.md#"

// encodeWithSchema writes doc as GEDCOM 7.0 with a HEAD.SCHMA that has one
// TAG line for each extension tag the records are written with (#1852). A
// tag's URI is the one an imported file declared for it in declared, or
// undeclaredTagURIBase followed by the tag. The records are encoded first to
// learn which tags they hold, so a document with any is encoded twice; one
// with none is written as it is, with no SCHMA.
func encodeWithSchema(w io.Writer, doc *gedcom.Document, declared map[string]string) error {
	var body bytes.Buffer
	if err := encoder.EncodeWithOptions(&body, doc, encodeOptions(gedcom.Version70)); err != nil {
		return fmt.Errorf("failed to write GEDCOM: %w", err)
	}
	tags := extensionTagsIn(body.Bytes())
	if len(tags) == 0 {
		_, err := w.Write(body.Bytes())
		return err
	}
	headerTags, err := schemaHeaderTags(doc.Header, tags, declared)
	if err != nil {
		return err
	}
	header := *doc.Header
	header.Tags = headerTags
	withSchema := *doc
	withSchema.Header = &header
	if err := encoder.EncodeWithOptions(w, &withSchema, encodeOptions(gedcom.Version70)); err != nil {
		return fmt.Errorf("failed to write GEDCOM: %w", err)
	}
	return nil
}

// extensionTagsIn returns the extension tags of the GEDCOM lines in data,
// once each and sorted: the tag of each line, after its level and any xref,
// that begins with an underscore.
func extensionTagsIn(data []byte) []string {
	var tags []string
	for line := range bytes.Lines(data) {
		fields := strings.Fields(string(line))
		if len(fields) > 1 && strings.HasPrefix(fields[1], "@") {
			fields = fields[1:]
		}
		if len(fields) > 1 && isExtensionTag(fields[1]) && !slices.Contains(tags, fields[1]) {
			tags = append(tags, fields[1])
		}
	}
	slices.Sort(tags)
	return tags
}

// schemaHeaderTags returns the lines header is written as in GEDCOM 7.0,
// with a SCHMA after its GEDC that declares each of tags with its URI. The
// lines are read back from the encoder's own output, so the header keeps
// every line it would have had without the SCHMA.
func schemaHeaderTags(header *gedcom.Header, tags []string, declared map[string]string) ([]*gedcom.Tag, error) {
	var buf bytes.Buffer
	if err := encoder.EncodeWithOptions(&buf, &gedcom.Document{Header: header}, encodeOptions(gedcom.Version70)); err != nil {
		return nil, fmt.Errorf("failed to write GEDCOM header: %w", err)
	}
	parsed, err := decoder.DecodeWithOptions(&buf, &decoder.DecodeOptions{StrictMode: true})
	if err != nil {
		return nil, fmt.Errorf("failed to read GEDCOM header back: %w", err)
	}
	lines := parsed.Header.Tags

	schema := []*gedcom.Tag{{Level: 1, Tag: "SCHMA"}}
	for _, tag := range tags {
		uri := declared[tag]
		if uri == "" {
			uri = undeclaredTagURIBase + tag
		}
		schema = append(schema, &gedcom.Tag{Level: 2, Tag: "TAG", Value: tag + " " + uri})
	}

	// GEDCOM 7.0 puts SCHMA straight after GEDC, the header's first line.
	at := len(lines)
	for i, l := range lines {
		if l.Level == 1 && l.Tag != "GEDC" && i > 0 {
			at = i
			break
		}
	}
	return slices.Insert(lines, at, schema...), nil
}
