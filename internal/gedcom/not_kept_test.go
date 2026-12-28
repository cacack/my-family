package gedcom_test

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	gcgedcom "github.com/cacack/gedcom-go/v3/gedcom"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository/memory"
)

// everyLevel1Tag names the level-1 tags of INDI, FAM and SOUR in the GEDCOM
// 7.0 specification, each of which the fixture has a line under.
var everyLevel1Tag = map[string][]string{
	"INDI": {"RESN", "NAME", "SEX", "CAST", "DSCR", "EDUC", "IDNO", "NATI", "NCHI", "NMR", "OCCU", "PROP", "RELI", "RESI", "SSN", "TITL", "FACT",
		"ADOP", "BAPM", "BARM", "BASM", "BIRT", "BLES", "BURI", "CENS", "CHR", "CHRA", "CONF", "CREM", "DEAT", "EMIG", "FCOM", "GRAD", "IMMI", "NATU", "ORDN", "PROB", "RETI", "WILL", "EVEN",
		"NO", "BAPL", "CONL", "ENDL", "INIL", "SLGC", "FAMC", "FAMS", "SUBM", "ASSO", "ALIA", "ANCI", "DESI", "SOUR", "OBJE", "NOTE", "SNOTE", "UID", "EXID", "REFN", "CHAN", "CREA"},
	"FAM": {"RESN", "NCHI", "RESI", "FACT", "ANUL", "CENS", "DIV", "DIVF", "ENGA", "MARB", "MARC", "MARL", "MARR", "MARS", "EVEN",
		"NO", "HUSB", "WIFE", "CHIL", "ASSO", "SUBM", "SLGS", "SOUR", "OBJE", "NOTE", "SNOTE", "UID", "EXID", "REFN", "CHAN", "CREA"},
	"SOUR": {"DATA", "AUTH", "TITL", "ABBR", "PUBL", "TEXT", "REPO", "UID", "EXID", "REFN", "NOTE", "SNOTE", "OBJE", "CHAN", "CREA"},
}

// gedcomLine is a line of a GEDCOM file: its tag path from the record down,
// such as "INDI.BIRT.DATE", and its value.
type gedcomLine struct{ path, value string }

// gedcomLines reads the lines of a GEDCOM file from its text, apart from the
// importer. CONT and CONC lines are left out.
func gedcomLines(t *testing.T, text []byte) []gedcomLine {
	t.Helper()
	var lines []gedcomLine
	var path []string
	sc := bufio.NewScanner(bytes.NewReader(text))
	for sc.Scan() {
		fields := strings.SplitN(strings.TrimPrefix(sc.Text(), "\uFEFF"), " ", 3)
		if len(fields) < 2 {
			continue
		}
		level, err := strconv.Atoi(fields[0])
		if err != nil {
			t.Fatalf("line %q has no level", sc.Text())
		}
		tag, value := fields[1], strings.Join(fields[2:], "")
		if level == 0 && strings.HasPrefix(tag, "@") {
			tag, value, _ = strings.Cut(value, " ")
		}
		if tag == "CONT" || tag == "CONC" {
			continue
		}
		path = append(path[:level], tag)
		lines = append(lines, gedcomLine{path: strings.Join(path, "."), value: value})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

// textTagPaths counts a GEDCOM file's record lines by tag path from its text,
// the way #1861 was observed: HEAD and TRLR are left out too.
func textTagPaths(t *testing.T, text []byte) map[string]int {
	t.Helper()
	counts := make(map[string]int)
	for _, l := range gedcomLines(t, text) {
		if record, _, _ := strings.Cut(l.path, "."); record != "HEAD" && record != "TRLR" {
			counts[l.path]++
		}
	}
	return counts
}

// TestImportNotKept_AccountsForEveryLine imports a file with a line under
// every level-1 tag of INDI, FAM and SOUR in GEDCOM 7.0 and an extension tag,
// and checks that each of its lines is either in the export of what the import
// stored or counted in the import's summary of what it did not keep (#1861).
func TestImportNotKept_AccountsForEveryLine(t *testing.T) {
	ctx := context.Background()
	file, err := os.ReadFile("../../testdata/gedcom-7.0/every-level-1-tag.ged")
	if err != nil {
		t.Fatal(err)
	}
	in := textTagPaths(t, file)
	for record, tags := range everyLevel1Tag {
		for _, tag := range tags {
			if in[record+"."+tag] == 0 {
				t.Fatalf("fixture has no line under %s.%s", record, tag)
			}
		}
	}
	for _, record := range []string{"INDI", "FAM", "SOUR"} {
		if in[record+"._MOOD"] == 0 {
			t.Fatalf("fixture has no extension line under %s", record)
		}
	}

	// The person's NO DIV is moved to the family, and counted there (#1967).
	in["INDI.NO"]--
	in["FAM.NO"]++

	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	result, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "every-level-1-tag.ged", Reader: bytes.NewReader(file)})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.NotKept) == 0 {
		t.Fatal("the import kept every line of a file it cannot keep all of; want a summary")
	}
	notKept := make(map[string]int, len(result.NotKept))
	for _, n := range result.NotKept {
		notKept[n.Path] = n.Count
	}

	var exported bytes.Buffer
	if _, err := gedcom.NewExporter(readStore).ExportWithOptions(ctx, &exported, gedcom.ExportOptions{TargetVersion: gcgedcom.Version70}); err != nil {
		t.Fatal(err)
	}
	out := textTagPaths(t, exported.Bytes())

	for path, n := range in {
		want := max(0, n-out[path])
		if notKept[path] != want {
			t.Errorf("%s: %d in the file, %d in the export, %d counted as not kept; want %d", path, n, out[path], notKept[path], want)
		}
	}
	for path := range notKept {
		if in[path] == 0 {
			t.Errorf("%s counted as not kept but the file has no line there", path)
		}
	}
	t.Logf("not kept: %v", result.NotKept)
}
