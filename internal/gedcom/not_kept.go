package gedcom

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cacack/gedcom-go/v3/decoder"
	"github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/repository"
)

// An import accounts for every line of its file (#1861): a line is kept when
// an export of what the import stored writes it back at the same tag path,
// and is not kept otherwise. Both sides are counted from parsed files, so a
// structure no one anticipated is counted like any other. A family event
// written on a person counts at the path it is moved to (moveFamilyEvents).

// NotKept is a structure of an imported file that the import did not keep:
// Count of the file's lines at Path are missing from an export of what it
// stored.
type NotKept struct {
	// Path is the record type and the tags under it, such as
	// "INDI.SEX.SOUR.PAGE".
	Path  string
	Count int
}

// tagPathCounts counts the lines of records by tag path, the record's own line
// included. CONT and CONC lines continue their parent's value rather than
// being structures of their own, so they are not counted.
func tagPathCounts(records []*gedcom.Record) map[string]int {
	counts := make(map[string]int)
	for _, rec := range records {
		if rec == nil {
			continue
		}
		path := []string{string(rec.Type)}
		counts[path[0]]++
		for _, t := range rec.Tags {
			if t == nil || t.Level < 1 || t.Level > len(path) {
				continue
			}
			if t.Tag == "CONT" || t.Tag == "CONC" {
				continue
			}
			path = append(path[:t.Level], t.Tag)
			counts[strings.Join(path, ".")]++
		}
	}
	return counts
}

// NotKeptStructures exports readStore, which must hold one import's data and
// nothing else, at version and returns, sorted by path, each tag path of
// counts that the export has fewer lines at, with the shortfall. version is
// the imported file's; one the exporter cannot write is left to the export's
// default.
func NotKeptStructures(ctx context.Context, readStore repository.ReadModelStore, version gedcom.Version, counts map[string]int) ([]NotKept, error) {
	if !slices.Contains([]gedcom.Version{gedcom.Version55, gedcom.Version551, gedcom.Version70}, version) {
		version = ""
	}
	var buf bytes.Buffer
	if _, err := NewExporter(readStore).ExportWithOptions(ctx, &buf, ExportOptions{TargetVersion: version}); err != nil {
		return nil, fmt.Errorf("export imported data: %w", err)
	}
	exported, err := decoder.Decode(&buf)
	if err != nil {
		return nil, fmt.Errorf("read exported data: %w", err)
	}
	written := tagPathCounts(exported.Records)

	var notKept []NotKept
	for path, n := range counts {
		if missing := n - written[path]; missing > 0 {
			notKept = append(notKept, NotKept{Path: path, Count: missing})
		}
	}
	slices.SortFunc(notKept, func(a, b NotKept) int { return strings.Compare(a.Path, b.Path) })
	return notKept, nil
}
