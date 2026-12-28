package gedcom_test

import (
	"context"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

const (
	ancestryFixture = "../../testdata/gedcom-5.5/ancestry-dialect.ged"
	ancestryTable   = "../../docs/ANCESTRY-FIDELITY.md"
)

// ancestryVendorTags are the vendor tags of the Ancestry export the fixture is
// modeled on (#1571).
var ancestryVendorTags = []string{
	"_APID", "_ATL", "_CLON", "_CREA", "_DATE", "_ENCR", "_ENV", "_HGHT", "_HPID", "_LKID", "_MILT", "_MSER", "_MTYPE",
	"_OID", "_ORIG", "_PID", "_PRIM", "_SIZE", "_STYPE", "_TID", "_TREE", "_URL", "_USER", "_WDTH", "_WPID",
}

// The results a row of the fidelity tables can give.
const (
	resultKept       = "Kept"
	resultImportOnly = "Import only"
	resultDropped    = "Dropped"
)

// rewrittenPaths are the paths whose text the export writes another way: it
// names itself in the header, and joins a publication's date and place to PUBL.
var rewrittenPaths = []string{"HEAD.SOUR", "SOUR.PUBL"}

// mixedPath is what becomes of the fixture's lines at a path that some rows call
// kept and others lost.
type mixedPath struct {
	lost int      // lines that are not written back
	kept []string // values that are written back at the path, sorted
}

// mixedPaths has every path that the tables call both kept and lost. The rows
// alone would not tell how many lines may be lost there, or which.
var mixedPaths = map[string]mixedPath{
	"INDI.NAME.SOUR._APID": {lost: 1, kept: []string{"1,1111::1001"}},
	"INDI.SOUR":            {lost: 1, kept: []string{"@S1@", "@S2@", "@S3@"}},
	"INDI.SOUR._APID":      {lost: 3, kept: []string{"1,1111::1001", "1,2222::2001"}},
	// "*.SOUR._APID" is kept, but not on a citation that is itself dropped.
	"INDI.DEAT.SOUR._APID": {lost: 1},
	"INDI.SEX.SOUR._APID":  {lost: 1},
	// The marriage that is kept is written on the family.
	"INDI.MARR":      {lost: 1},
	"INDI.MARR.DATE": {lost: 1},
	"INDI.MARR.PLAC": {lost: 1},
}

// fidelityRow is a row of the "Vendor tags" or "Other structures" table.
type fidelityRow struct {
	name   string
	paths  []string
	result string
	issue  string
	vendor bool // of the "Vendor tags" table
}

// fidelityDoc is what docs/ANCESTRY-FIDELITY.md says in its tables.
type fidelityDoc struct {
	rows     []fidelityRow
	warnings []string // the quoted part of each kind of warning
}

var codeSpan = regexp.MustCompile("`([^`]+)`")

// codeSpans returns the texts between backticks in a table cell.
func codeSpans(cell string) []string {
	var spans []string
	for _, m := range codeSpan.FindAllStringSubmatch(cell, -1) {
		spans = append(spans, m[1])
	}
	return spans
}

// readFidelityDoc parses the tables of docs/ANCESTRY-FIDELITY.md.
func readFidelityDoc(t *testing.T) fidelityDoc {
	t.Helper()
	text, err := os.ReadFile(ancestryTable)
	if err != nil {
		t.Fatal(err)
	}
	columns := map[string]int{"Vendor tags": 5, "Other structures": 5, "Warnings": 3}
	var doc fidelityDoc
	section, line := "", 0
	for _, l := range strings.Split(string(text), "\n") {
		if title, ok := strings.CutPrefix(l, "## "); ok {
			section, line = title, 0
			continue
		}
		if !strings.HasPrefix(l, "|") {
			continue
		}
		line++
		if line <= 2 { // the head and the rule under it
			continue
		}
		cells := strings.Split(strings.Trim(l, "|"), "|")
		if len(cells) != columns[section] {
			t.Fatalf("section %q: row has %d cells, want %d: %s", section, len(cells), columns[section], l)
		}
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if section == "Warnings" {
			doc.warnings = append(doc.warnings, codeSpans(cells[0])...)
			continue
		}
		doc.rows = append(doc.rows, fidelityRow{
			name: cells[0], paths: codeSpans(cells[1]), result: cells[2], issue: cells[4], vendor: section == "Vendor tags",
		})
	}
	if len(doc.rows) == 0 || len(doc.warnings) == 0 {
		t.Fatalf("%s: %d rows and %d warnings read, want some of each", ancestryTable, len(doc.rows), len(doc.warnings))
	}
	return doc
}

// matchesPath reports whether a tag path is one that pattern names, in which
// "*" stands for one tag or more.
func matchesPath(pattern, path string) bool {
	expr := strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, `.+`)
	return regexp.MustCompile("^" + expr + "$").MatchString(path)
}

func lastTag(path string) string { return path[strings.LastIndex(path, ".")+1:] }

func isVendorTag(tag string) bool { return strings.HasPrefix(tag, "_") }

// pathCounts counts lines by tag path.
func pathCounts(lines []gedcomLine) map[string]int {
	counts := make(map[string]int)
	for _, l := range lines {
		counts[l.path]++
	}
	return counts
}

// fidelityProblems imports and exports an Ancestry file and returns each way
// in which doc does not describe what became of it, and what the import stored.
func fidelityProblems(t *testing.T, doc fidelityDoc, file string) ([]string, repository.ReadModelStore) {
	t.Helper()
	result, exported, readStore := importAndExportStore(t, file, gedcomgo.Version551)
	if len(result.Errors) > 0 || !result.NotKeptCounted {
		t.Fatalf("import errors = %q, NotKeptCounted = %t", result.Errors, result.NotKeptCounted)
	}
	inLines, outLines := gedcomLines(t, []byte(file)), gedcomLines(t, []byte(exported))
	in, out := pathCounts(inLines), pathCounts(outLines)
	lost := make(map[string]int)
	for _, n := range result.NotKept {
		lost[n.Path] = n.Count
	}
	for path, n := range in { // the import does not count the header
		if strings.HasPrefix(path, "HEAD.") && n > out[path] {
			lost[path] = n - out[path]
		}
	}

	var problems []string
	problem := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	outValues := make(map[string][]string)
	for _, l := range outLines {
		outValues[l.path] = append(outValues[l.path], l.value)
	}
	mayLose := make(map[string]bool) // paths that a row says lose lines
	for _, path := range slices.Sorted(maps.Keys(in)) {
		var listed, saysKept, saysLost bool
		for _, row := range doc.rows {
			for _, pattern := range row.paths {
				if !matchesPath(pattern, path) {
					continue
				}
				listed = listed || row.vendor && lastTag(pattern) == lastTag(path)
				saysKept = saysKept || row.result == resultKept
				saysLost = saysLost || row.result != resultKept
			}
		}
		switch {
		case isVendorTag(lastTag(path)) && !listed:
			problem("vendor tag %s at %s is not in the table", lastTag(path), path)
		case lost[path] > 0 && !saysLost:
			problem("%s: %d of %d lines are not written back, and no row says so", path, lost[path], in[path])
		case saysLost && !saysKept && lost[path] < in[path]:
			problem("%s: %d of %d lines are written back, and no row says so", path, in[path]-lost[path], in[path])
		case saysLost && saysKept:
			want, ok := mixedPaths[path]
			got := mixedPath{lost: lost[path], kept: slices.Sorted(slices.Values(outValues[path]))}
			if !ok {
				problem("%s: rows say both kept and lost; add it to mixedPaths", path)
			} else if got.lost != want.lost || !slices.Equal(got.kept, want.kept) {
				problem("%s: %d lines lost and %q written back, want %d and %q", path, got.lost, got.kept, want.lost, want.kept)
			}
		}
		mayLose[path] = saysLost
	}

	// A line that no row calls lost comes back with its value, not only its tag.
	written := make(map[gedcomLine]int)
	for _, l := range outLines {
		written[l]++
	}
	for _, l := range inLines {
		if mayLose[l.path] || slices.Contains(rewrittenPaths, l.path) {
			continue
		}
		written[l]--
		if written[l] < 0 {
			problem("%s: value %q is not written back", l.path, l.value)
		}
	}

	for _, row := range doc.rows {
		for _, pattern := range row.paths {
			found := false
			for path, n := range in {
				if matchesPath(pattern, path) && (row.result == resultKept && lost[path] < n || row.result != resultKept && lost[path] > 0) {
					found = true
				}
			}
			if !found {
				problem("row %s: nothing at %s is %q in the file", row.name, pattern, row.result)
			}
		}
	}

	explained := make(map[string]bool)
	for _, w := range result.Warnings {
		known := false
		for _, kind := range doc.warnings {
			if strings.Contains(w, kind) {
				known, explained[kind] = true, true
			}
		}
		if !known {
			problem("warning of a kind the table does not explain: %s", w)
		}
	}
	for _, kind := range doc.warnings {
		if !explained[kind] {
			problem("no warning says %q", kind)
		}
	}
	return problems, readStore
}

func readAncestryFixture(t *testing.T) string {
	t.Helper()
	file, err := os.ReadFile(ancestryFixture)
	if err != nil {
		t.Fatal(err)
	}
	return string(file)
}

// The fixture holds the vendor tags of a real Ancestry export, all of them and
// no other, so it cannot be thinned without a failure (#1571).
func TestAncestryFidelity_FixtureHoldsEveryVendorTag(t *testing.T) {
	tags := make(map[string]bool)
	for _, l := range gedcomLines(t, []byte(readAncestryFixture(t))) {
		if tag := lastTag(l.path); isVendorTag(tag) {
			tags[tag] = true
		}
	}
	if got := slices.Sorted(maps.Keys(tags)); !slices.Equal(got, ancestryVendorTags) {
		t.Errorf("vendor tags of the fixture = %q, want %q", got, ancestryVendorTags)
	}
}

// docs/ANCESTRY-FIDELITY.md lists every vendor tag, every loss and every kind
// of warning of the fixture's import, with its true result (#1571).
func TestAncestryFidelity(t *testing.T) {
	doc := readFidelityDoc(t)
	problems, readStore := fidelityProblems(t, doc, readAncestryFixture(t))
	for _, p := range problems {
		t.Error(p)
	}

	issueLink := regexp.MustCompile(`\]\(https://github\.com/cacack/(my-family|gedcom-go)/issues/\d+\)`)
	stored := storedAncestryValues(t, readStore)
	for _, row := range doc.rows {
		switch row.result {
		case resultKept:
		case resultDropped:
			if !issueLink.MatchString(row.issue) && row.issue != "Not user data" {
				t.Errorf("row %s: dropped, with issue cell %q; want a linked issue or %q", row.name, row.issue, "Not user data")
			}
		case resultImportOnly:
			for _, path := range row.paths {
				if v, ok := stored[path]; !ok || v[0] != v[1] {
					t.Errorf("row %s: the import stored %q for %s, want %q", row.name, v[0], path, v[1])
				}
			}
		default:
			t.Errorf("row %s: result %q, want %q, %q or %q", row.name, row.result, resultKept, resultImportOnly, resultDropped)
		}
	}
}

// storedAncestryValues returns, for each path of the fixture whose value is
// stored but not written back, the value the import stored and the wanted one.
func storedAncestryValues(t *testing.T, readStore repository.ReadModelStore) map[string][2]string {
	t.Helper()
	ctx := context.Background()
	sources, err := repository.ListAll(ctx, 100, readStore.ListSources)
	if err != nil {
		t.Fatal(err)
	}
	source := slices.IndexFunc(sources, func(s repository.SourceReadModel) bool { return s.Title == "1930 Example Census" })
	media, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil {
		t.Fatal(err)
	}
	item := slices.IndexFunc(media, func(m repository.MediaReadModel) bool { return m.Title == "IMG_0001.PNG" })
	if source < 0 || item < 0 || len(media[item].Files) != 1 {
		t.Fatalf("fixture's source or media item not imported: %+v, %+v", sources, media)
	}
	file := media[item].Files[0]
	return map[string][2]string{
		"SOUR.PUBL.DATE":       {sources[source].PublishDateRaw, "2002"},
		"SOUR.PUBL.PLAC":       {sources[source].Publisher, "Provo, UT, USA: Ancestry.com Operations Inc"},
		"OBJE.DATE":            {media[item].DateRaw, "5 Mar 1944"},
		"OBJE.FILE.FORM._SIZE": {fmt.Sprint(file.DeclaredSize), "423904"},
		"OBJE.FILE.FORM._WDTH": {fmt.Sprint(file.DeclaredWidth), "1242"},
		"OBJE.FILE.FORM._HGHT": {fmt.Sprint(file.DeclaredHeight), "2208"},
	}
}

// The check behind TestAncestryFidelity finds what the tables leave out and
// what they say wrongly (#1571).
func TestAncestryFidelity_FindsWhatTheTableDoesNotSay(t *testing.T) {
	const birth = "1 BIRT\n2 DATE 30 July 1891\n"
	row := func(doc *fidelityDoc, name string) *fidelityRow {
		i := slices.IndexFunc(doc.rows, func(r fidelityRow) bool { return r.name == name })
		if i < 0 {
			t.Fatalf("no row %q", name)
		}
		return &doc.rows[i]
	}
	for _, tc := range []struct {
		name  string
		lines string // added to the birth in the fixture
		apid  string // in place of the _APID of the person's own citation of @S1@
		edit  func(*fidelityDoc)
		want  string
	}{
		{name: "an unlisted tag the import keeps", lines: "2 _NEWTAG x\n", want: "vendor tag _NEWTAG at INDI.BIRT._NEWTAG is not in the table"},
		{name: "a listed tag in a place of its own", lines: "2 _OID x\n", want: "vendor tag _OID at INDI.BIRT._OID is not in the table"},
		{name: "an unlisted loss", lines: "2 TEMP SLAKE\n", want: "INDI.BIRT.TEMP: 1 of 1 lines are not written back, and no row says so"},
		{name: "an unlisted kind of warning", lines: "2 SOUR @S9@\n", want: `warning of a kind the table does not explain: Individual @I1@: SOUR under BIRT not imported: no source "@S9@" in the file`},
		{name: "a loss listed as kept", edit: func(d *fidelityDoc) { row(d, "`_ATL`").result = resultKept },
			want: "OBJE._ATL: 2 of 2 lines are not written back, and no row says so"},
		{name: "a kept tag listed as dropped", edit: func(d *fidelityDoc) { row(d, "`_MILT`").result = resultDropped },
			want: "INDI._MILT: 1 of 1 lines are written back, and no row says so"},
		{name: "a row about nothing in the file", edit: func(d *fidelityDoc) { row(d, "`_ATL`").paths = []string{"OBJE._ATL", "FAM._ATL"} },
			want: "row `_ATL`: nothing at FAM._ATL is \"Dropped\" in the file"},
		{name: "a further loss where some are kept", apid: "200000000003:1030:100000004",
			want: `INDI.SOUR._APID: 4 lines lost and ["1,2222::2001"] written back, want 3 and ["1,1111::1001" "1,2222::2001"]`},
		{name: "another value where some are kept", apid: "1,1111::1009",
			want: `INDI.SOUR._APID: 3 lines lost and ["1,1111::1009" "1,2222::2001"] written back, want 3 and ["1,1111::1001" "1,2222::2001"]`},
		{name: "a warning no longer given", edit: func(d *fidelityDoc) { d.warnings = append(d.warnings, "gone") }, want: `no warning says "gone"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := readFidelityDoc(t)
			if tc.edit != nil {
				tc.edit(&doc)
			}
			file := strings.Replace(readAncestryFixture(t), birth, birth+tc.lines, 1)
			if !strings.Contains(file, birth+tc.lines) {
				t.Fatalf("the fixture has no %q", birth)
			}
			if tc.apid != "" {
				const apid = "\n2 _APID 1,1111::1001\n"
				if strings.Count(file, apid) != 1 {
					t.Fatalf("the fixture does not have %q once", apid)
				}
				file = strings.Replace(file, apid, "\n2 _APID "+tc.apid+"\n", 1)
			}
			problems, _ := fidelityProblems(t, doc, file)
			if !slices.Contains(problems, tc.want) {
				t.Errorf("problems = %q, want one that is %q", problems, tc.want)
			}
		})
	}
}
