package command

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"testing"

	"github.com/cacack/gedcom-go/v3/charset"
	gedcomgo "github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/cacack/gedcom-go/v3/parser"
	"github.com/cacack/gedcom-go/v3/version"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository/memory"
	"github.com/cacack/my-family/internal/repository/sqlite"
)

// BenchmarkImportShape measures the peak heap and wall time of a GEDCOM
// import as it is (the whole document decoded, then stored) against a
// two-pass prototype that indexes the file first and then converts and stores
// one record at a time (ADR-017, #2117). Each run imports into a new SQLite
// database on disk, so the heap is the importer's rather than an in-memory
// store's. Run it with -benchtime=1x, for example
//
//	go test ./internal/command -run '^$' -bench ImportShape -benchtime 1x
//
// and set the synthetic file's people with MYFAMILY_BENCH_PEOPLE (default
// 50000). Peak heap is sampled as BenchmarkImportGedcomNotKept samples it,
// less the heap in use as the import starts, after a GC: the files and the
// open database are not the import's.
func BenchmarkImportShape(b *testing.B) {
	people := 50_000
	if n, err := strconv.Atoi(os.Getenv("MYFAMILY_BENCH_PEOPLE")); err == nil && n > 0 {
		people = n
	}
	// Each file is made as its benchmarks start, so the other is not in the
	// heap: the GC lets garbage grow in proportion to the heap in use.
	files := []struct {
		name string
		data func() []byte
	}{
		{"royal92", func() []byte {
			data, err := os.ReadFile("../../testdata/gedcom-5.5/royal92.ged")
			if err != nil {
				b.Fatal(err)
			}
			return data
		}},
		{fmt.Sprintf("synthetic %d people", people), func() []byte { return syntheticGedcom(people) }},
	}
	shapes := []struct {
		name string
		run  func(context.Context, *Handler, []byte) (*ImportGedcomResult, error)
	}{
		{"whole document", func(ctx context.Context, h *Handler, file []byte) (*ImportGedcomResult, error) {
			return h.ImportGedcom(ctx, ImportGedcomInput{Filename: "bench.ged", FileSize: int64(len(file)), Reader: bytes.NewReader(file)})
		}},
		{"whole document, without not-kept pass", func(ctx context.Context, h *Handler, file []byte) (*ImportGedcomResult, error) {
			return h.importGedcom(ctx, ImportGedcomInput{Filename: "bench.ged", FileSize: int64(len(file)), Reader: bytes.NewReader(file)}, 0)
		}},
		{"whole document, decode and convert alone", func(ctx context.Context, _ *Handler, file []byte) (*ImportGedcomResult, error) {
			_, persons, families, _, _, _, events, _, _, _, _, _, _, err := gedcom.NewImporter().ImportWithOptions(ctx, bytes.NewReader(file), gedcom.ImportOptions{})
			return &ImportGedcomResult{PersonsImported: len(persons), FamiliesImported: len(families), EventsImported: len(events)}, err
		}},
		{"two passes, pass 1 alone", func(_ context.Context, _ *Handler, file []byte) (*ImportGedcomResult, error) {
			_, _, _, err := indexGedcom(bytes.NewReader(file))
			return &ImportGedcomResult{}, err
		}},
		{"two passes", func(ctx context.Context, h *Handler, file []byte) (*ImportGedcomResult, error) {
			return h.importTwoPass(ctx, file)
		}},
	}
	for _, file := range files {
		data := file.data()
		for _, shape := range shapes {
			b.Run(file.name+"/"+shape.name, func(b *testing.B) {
				var peak, base uint64
				var result *ImportGedcomResult
				for b.Loop() {
					h := sqliteHandler(b)
					runtime.GC()
					base = heapInUse()
					stop := samplePeakHeap(&peak)
					var err error
					result, err = shape.run(context.Background(), h, data)
					stop()
					if err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(peak-base)/(1<<20), "peak-heap-MB")
				b.ReportMetric(float64(len(data))/(1<<20), "file-MB")
				b.ReportMetric(float64(result.PersonsImported), "persons")
				b.ReportMetric(float64(result.FamiliesImported), "families")
				b.ReportMetric(float64(len(result.Errors)), "errors")
			})
		}
	}
}

// heapInUse is the heap samplePeakHeap samples: the bytes of live and
// unswept objects.
func heapInUse() uint64 {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample)
	return sample[0].Value.Uint64()
}

// sqliteHandler is a handler on a new SQLite database in a temporary
// directory, closed when b ends.
func sqliteHandler(b *testing.B) *Handler {
	b.Helper()
	db, err := sqlite.OpenDB(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { db.Close() })
	eventStore, err := sqlite.NewEventStore(db)
	if err != nil {
		b.Fatal(err)
	}
	readStore, err := sqlite.NewReadModelStore(db)
	if err != nil {
		b.Fatal(err)
	}
	return NewHandler(eventStore, readStore)
}

// importTwoPass is the prototype two-pass import. It is not the importer's
// shape and leaves out what does not change its memory: place facts, media,
// the not-kept count and the import record.
//
// Pass 1 reads the file one raw record at a time and keeps an index: each
// xref's record type and the ID it will be imported with, and the file's tag
// path counts. Pass 2 reads the file again and, for each record, converts it
// alone (with a stub record for each xref it points to, so the converters
// resolve its pointers) and stores it before reading the next.
func (h *Handler) importTwoPass(ctx context.Context, file []byte) (*ImportGedcomResult, error) {
	// The tag path counts are left: they are for the not-kept count.
	index, ver, _, err := indexGedcom(bytes.NewReader(file))
	if err != nil {
		return nil, err
	}
	result := &ImportGedcomResult{ImportID: uuid.New()}
	header := fmt.Sprintf("0 HEAD\n1 GEDC\n2 VERS %s\n1 CHAR UTF-8\n", cmp.Or(string(ver), "5.5.1"))
	importer := gedcom.NewImporter()
	var mini strings.Builder
	for raw, err := range parser.Records(charset.NewReader(bytes.NewReader(file))) {
		if err != nil {
			return nil, err
		}
		if raw.Type == "HEAD" || raw.Type == "TRLR" {
			continue
		}
		mini.Reset()
		mini.WriteString(header)
		stubs := map[string]bool{raw.XRef: true}
		for _, l := range raw.Lines {
			writeLine(&mini, l)
		}
		for _, l := range raw.Lines {
			if e, ok := index[l.Value]; ok && !stubs[l.Value] {
				stubs[l.Value] = true
				fmt.Fprintf(&mini, "0 %s %s\n", l.Value, e.typ)
			}
		}
		mini.WriteString("0 TRLR\n")
		r, persons, families, sources, citations, repositories, events, attributes, notes, submitters, associations, lds, _, err :=
			importer.ImportWithOptions(ctx, strings.NewReader(mini.String()), gedcom.ImportOptions{})
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("record %s: %v", raw.XRef, err))
			continue
		}
		// Give every ID the mini import made for an xref the one pass 1 gave it.
		ids := make(map[uuid.UUID]uuid.UUID)
		for _, m := range []map[string]uuid.UUID{r.PersonXrefToID, r.FamilyXrefToID, r.SourceXrefToID,
			r.RepositoryXrefToID, r.NoteXrefToID, r.SubmitterXrefToID} {
			for xref, id := range m {
				ids[id] = index[xref].id
			}
		}
		parsed := parsedGedcom{
			persons: own(persons, raw.XRef, func(p gedcom.PersonData) string { return p.GedcomXref }), families: own(families, raw.XRef, func(f gedcom.FamilyData) string { return f.GedcomXref }),
			sources: own(sources, raw.XRef, func(s gedcom.SourceData) string { return s.GedcomXref }), repositories: own(repositories, raw.XRef, func(r gedcom.RepositoryData) string { return r.GedcomXref }),
			notes: own(notes, raw.XRef, func(n gedcom.NoteData) string { return n.GedcomXref }), submitters: own(submitters, raw.XRef, func(s gedcom.SubmitterData) string { return s.GedcomXref }),
			citations: citations, events: events, attributes: attributes, associations: associations, ldsOrdinances: lds,
		}
		for _, items := range []any{parsed.persons, parsed.families, parsed.sources, parsed.repositories, parsed.notes,
			parsed.submitters, parsed.citations, parsed.events, parsed.attributes, parsed.associations, parsed.ldsOrdinances} {
			remapIDs(reflect.ValueOf(items), ids)
		}
		h.storeRecord(ctx, parsed, index, result)
	}
	return result, nil
}

// indexEntry is what pass 1 keeps of a record with an xref.
type indexEntry struct {
	typ string
	id  uuid.UUID
}

// indexGedcom is pass 1: it reads r one raw record at a time and returns the
// index of its xrefs, the version its header declares and its tag path counts.
func indexGedcom(r io.Reader) (map[string]indexEntry, gedcomgo.Version, map[string]int, error) {
	index := make(map[string]indexEntry)
	counts := make(map[string]int)
	var ver gedcomgo.Version
	path := make([]string, 0, 8)
	for raw, err := range parser.Records(charset.NewReader(r)) {
		if err != nil {
			return nil, "", nil, err
		}
		switch raw.Type {
		case "HEAD":
			ver = version.DeclaredVersion(raw.Lines)
			continue
		case "TRLR":
			continue
		}
		if raw.XRef != "" {
			index[raw.XRef] = indexEntry{typ: raw.Type, id: uuid.New()}
		}
		path = append(path[:0], raw.Type)
		counts[raw.Type]++
		for _, l := range raw.Lines[1:] {
			if l.Level < 1 || l.Level > len(path) || l.Tag == "CONT" || l.Tag == "CONC" {
				continue
			}
			path = append(path[:l.Level], l.Tag)
			counts[strings.Join(path, ".")]++
		}
	}
	return index, ver, counts, nil
}

// storeRecord stores the data converted from one record, as storeGedcom
// stores each.
func (h *Handler) storeRecord(ctx context.Context, p parsedGedcom, index map[string]indexEntry, result *ImportGedcomResult) {
	fail := func(what string, err error) {
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", what, err))
		}
	}
	for _, r := range p.repositories {
		fail("repository", h.importRepository(ctx, r))
	}
	for _, s := range p.sources {
		fail("source", h.importSource(ctx, s))
	}
	for _, x := range p.persons {
		err := h.importPerson(ctx, x)
		fail("person", err)
		if err == nil {
			result.PersonsImported++
		}
	}
	for _, f := range p.families {
		err := h.importFamily(ctx, f)
		fail("family", err)
		if err != nil {
			continue
		}
		result.FamiliesImported++
		for _, child := range f.ChildIDs {
			fail("child link", h.linkChildToFamily(ctx, domain.NewFamilyChild(f.ID, child, domain.ChildBiological), nil))
		}
	}
	for _, c := range p.citations {
		fail("citation", h.importCitation(ctx, c, index[c.SourceXref].id))
	}
	for _, e := range p.events {
		err := h.importEvent(ctx, e)
		fail("event", err)
		if err == nil {
			result.EventsImported++
		}
	}
	for _, a := range p.attributes {
		fail("attribute", h.importAttribute(ctx, a))
	}
	for _, n := range p.notes {
		fail("note", h.importNote(ctx, n))
	}
	for _, s := range p.submitters {
		fail("submitter", h.importSubmitter(ctx, s))
	}
	for _, a := range p.associations {
		fail("association", h.importAssociation(ctx, a))
	}
	for _, o := range p.ldsOrdinances {
		fail("LDS ordinance", h.importLDSOrdinance(ctx, o))
	}
}

// own returns the items of a mini import that are the record's own, not its
// stubs'.
func own[T any](items []T, xref string, xrefOf func(T) string) []T {
	var mine []T
	for _, it := range items {
		if xrefOf(it) == xref {
			mine = append(mine, it)
		}
	}
	return mine
}

// remapIDs replaces, in v and everything it holds, each UUID that ids maps.
func remapIDs(v reflect.Value, ids map[uuid.UUID]uuid.UUID) {
	switch v.Kind() {
	case reflect.Array:
		if v.Type() == reflect.TypeFor[uuid.UUID]() {
			if to, ok := ids[v.Interface().(uuid.UUID)]; ok && v.CanSet() {
				v.Set(reflect.ValueOf(to))
			}
		}
	case reflect.Pointer:
		if !v.IsNil() {
			remapIDs(v.Elem(), ids)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				remapIDs(v.Field(i), ids)
			}
		}
	case reflect.Slice:
		for i := range v.Len() {
			remapIDs(v.Index(i), ids)
		}
	}
}

// writeLine writes l to w as a GEDCOM line.
func writeLine(w *strings.Builder, l *parser.Line) {
	w.WriteString(strconv.Itoa(l.Level))
	if l.XRef != "" {
		w.WriteString(" " + l.XRef)
	}
	w.WriteString(" " + l.Tag)
	if l.Value != "" {
		w.WriteString(" " + l.Value)
	}
	w.WriteByte('\n')
}

// The prototype stores the events the importer stores, but for those it
// leaves out, so its measurements are of the same work (ADR-017).
func TestImportTwoPass_StoresWhatTheImporterStores(t *testing.T) {
	if testing.Short() {
		t.Skip("imports royal92 twice")
	}
	royal92, err := os.ReadFile("../../testdata/gedcom-5.5/royal92.ged")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range [][]byte{royal92, syntheticGedcom(300)} {
		eventTypes := func(run func(*Handler) error) map[string]int {
			events := memory.NewEventStore()
			if err := run(NewHandler(events, memory.NewReadModelStore())); err != nil {
				t.Fatal(err)
			}
			stored, err := events.ReadAll(context.Background(), 0, math.MaxInt32)
			if err != nil {
				t.Fatal(err)
			}
			counts := make(map[string]int)
			for _, e := range stored {
				counts[e.EventType]++
			}
			delete(counts, "GedcomImported") // left out of the prototype
			return counts
		}
		want := eventTypes(func(h *Handler) error {
			_, err := h.importGedcom(context.Background(), ImportGedcomInput{Reader: bytes.NewReader(file)}, 0)
			return err
		})
		got := eventTypes(func(h *Handler) error {
			_, err := h.importTwoPass(context.Background(), file)
			return err
		})
		if !maps.Equal(got, want) {
			t.Errorf("two-pass prototype stored events %v, want %v", got, want)
		}
	}
}
