package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// errFamilyHasNoMembers reports a GEDCOM family with no partner and no child,
// which is not imported.
var errFamilyHasNoMembers = errors.New("family has no partners or children")

// ErrImportCancelled is wrapped by the error of an import whose context ended,
// or whose Stop was closed, before it stored every record (#2119, #2120). Its
// transaction is rolled back, so the tree keeps nothing of it (ADR-018).
var ErrImportCancelled = errors.New("GEDCOM import cancelled")

// ErrImportNotStored is wrapped by the error of an import whose transaction
// could not begin or commit: the database's failure, not the file's. Like a
// cancelled import, it leaves the tree as it was (ADR-018).
var ErrImportNotStored = errors.New("GEDCOM import not stored")

// ImportGedcomInput contains the data for importing a GEDCOM file.
type ImportGedcomInput struct {
	Filename string
	FileSize int64
	Reader   io.Reader

	// ImportID, when not zero, is the ID the import is recorded under: its
	// result's and its GedcomImported event's. An import job passes its own
	// ID, so RecordedImport can find the import it committed (#2197). It
	// must not be an earlier import's ID. When zero the import gets a new one.
	ImportID uuid.UUID

	// OnProgress, when non-nil, is called as the import goes on: while it
	// reads the file, before each record it stores, and once as it starts
	// checking what it kept (#2120). It is called on the import's goroutine,
	// so it must be quick. When nil there is no overhead.
	OnProgress func(ImportProgress)

	// Stop, when not nil, stops the import once it is closed (#2120), as ctx
	// ending does, but only between records: unlike ctx it never cuts a
	// record's write short. Either way the import's transaction is rolled
	// back, and the tree keeps nothing of it (ADR-018).
	Stop <-chan struct{}
}

// ImportPhase names the step an import is at.
type ImportPhase string

// The steps of an import, in order.
const (
	// ImportReading reads the file. Done and Total count bytes; Total is -1
	// when the file's size is unknown.
	ImportReading ImportPhase = "reading"
	// ImportStoring stores the records read. Done and Total count records.
	ImportStoring ImportPhase = "storing"
	// ImportChecking counts the lines the import did not keep (#1861). Total
	// is -1: the step reports no count.
	ImportChecking ImportPhase = "checking"
)

// ImportProgress is how far an import has got: the step it is at, and how
// much of that step is done out of how much.
type ImportProgress struct {
	Phase ImportPhase
	Done  int64
	Total int64
	// Version is the GEDCOM version the file declares, from the storing
	// step on, once the file is read; empty while it is read (#2122).
	Version string

	// Records counts the records the file holds of each type, in the order
	// they are stored; a type it holds none of is left out (#2123). Their
	// counts add up to the storing step's Total, so the type being stored
	// follows from Done. It is set from the storing step on, and is the same
	// slice in every report of one import: it must not be changed.
	Records []RecordCount
	// CountsNotKept reports whether the import ends by counting what it did
	// not keep (the checking step). Set from the storing step on.
	CountsNotKept bool
	// Failures counts the errors the import has met so far, those of reading
	// the file included, and LastFailure is the latest one's message, as the
	// result's Errors give it. Set from the storing step on.
	Failures    int
	LastFailure string
}

// RecordType names a type of record an import stores.
type RecordType string

// The types of record an import stores, in the order it stores them.
const (
	RecordRepositories  RecordType = "repositories"
	RecordSources       RecordType = "sources"
	RecordPersons       RecordType = "persons"
	RecordFamilies      RecordType = "families"
	RecordCitations     RecordType = "citations"
	RecordEvents        RecordType = "events"
	RecordAttributes    RecordType = "attributes"
	RecordNotes         RecordType = "notes"
	RecordSubmitters    RecordType = "submitters"
	RecordAssociations  RecordType = "associations"
	RecordLDSOrdinances RecordType = "lds_ordinances"
	RecordMedia         RecordType = "media"
)

// AllRecordTypes returns every type of record an import stores, in the order
// it stores them. The API names an import's steps after them, so its spec
// must list each one (internal/api/enums_contract_test.go).
func AllRecordTypes() []RecordType {
	return []RecordType{
		RecordRepositories, RecordSources, RecordPersons, RecordFamilies,
		RecordCitations, RecordEvents, RecordAttributes, RecordNotes,
		RecordSubmitters, RecordAssociations, RecordLDSOrdinances, RecordMedia,
	}
}

// RecordCount is how many records of a type an import stores.
type RecordCount struct {
	Type  RecordType
	Count int64
}

// ImportGedcomResult contains the result of a GEDCOM import.
type ImportGedcomResult struct {
	ImportID              uuid.UUID
	PersonsImported       int
	FamiliesImported      int
	SourcesImported       int
	CitationsImported     int
	RepositoriesImported  int
	EventsImported        int
	AttributesImported    int
	NotesImported         int
	SubmittersImported    int
	AssociationsImported  int
	LDSOrdinancesImported int
	MediaImported         int // media items created: one per owner of an OBJE record
	Warnings              []string
	Errors                []string

	// NotKept lists, by tag path, the file's lines the import did not keep:
	// those an export of what it stored does not write back (#1861). It is
	// meaningful only when NotKeptCounted is true.
	NotKept []gedcom.NotKept
	// NotKeptCounted reports whether the import counted NotKept. It does not
	// for a file of more than NotKeptMaxRecords records, or when counting
	// fails; a warning then says why (#1942).
	NotKeptCounted bool
}

// NotKeptMaxRecords is the most records (INDI, FAM, SOUR, NOTE and the other
// level-0 lines but HEAD and TRLR) a GEDCOM file can hold for its import to
// count what it did not keep (#1942). Counting stores the file a second time
// in a scratch in-memory store, exports that and parses the export; its cost
// grows faster than the file (BenchmarkImportGedcomNotKept: about 7s extra for
// 12,000 records, 2 minutes for 47,000), so above this the import skips it
// and warns. ImportResult.not_kept in openapi.yaml states the limit too.
const NotKeptMaxRecords = 10_000

// ImportGedcom imports persons and families from a GEDCOM file.
func (h *Handler) ImportGedcom(ctx context.Context, input ImportGedcomInput) (*ImportGedcomResult, error) {
	return h.importGedcom(ctx, input, NotKeptMaxRecords)
}

// importGedcom is ImportGedcom with the record limit for counting what the
// import did not keep, so tests and benchmarks can set it.
func (h *Handler) importGedcom(ctx context.Context, input ImportGedcomInput, notKeptMaxRecords int) (*ImportGedcomResult, error) {
	importer := gedcom.NewImporter()
	stop, cancelStop := stopContext(ctx, input.Stop)
	defer cancelStop()

	existingXrefs, err := h.storedGedcomXrefs(ctx)
	if err != nil {
		if stopped := importStopped(ctx, "", nil); stopped != nil {
			return nil, logImportStopped(stopped)
		}
		return nil, fmt.Errorf("failed to read existing GEDCOM xrefs: %w", err)
	}

	// Parse the GEDCOM file, forwarding progress callbacks when requested.
	importResult, persons, families, sources, citations, repositories, events, attributes, notes, submitters, associations, ldsOrdinances, media, err := importer.ImportWithOptions(stop, input.Reader, gedcom.ImportOptions{
		TotalSize:     input.FileSize,
		OnProgress:    readingProgress(input.OnProgress),
		ExistingXrefs: existingXrefs,
	})
	if err != nil {
		if stopped := importStopped(stop, "", nil); stopped != nil {
			return nil, logImportStopped(stopped)
		}
		return nil, fmt.Errorf("failed to parse GEDCOM file: %w", err)
	}

	// Validate the import data
	if err := gedcom.ValidateImportData(persons, families); err != nil {
		return nil, fmt.Errorf("invalid GEDCOM data: %w", err)
	}

	parsed := parsedGedcom{
		result: importResult, persons: persons, families: families, sources: sources,
		citations: citations, repositories: repositories, events: events, attributes: attributes,
		notes: notes, submitters: submitters, associations: associations,
		ldsOrdinances: ldsOrdinances, media: media,
	}
	records := recordCount(importResult.TagPathCounts)
	countsNotKept := records <= notKeptMaxRecords
	var storedRecords []RecordCount // the storing step's, for the checking step's report
	onProgress := input.OnProgress
	if onProgress != nil {
		onProgress = func(p ImportProgress) {
			p.CountsNotKept = countsNotKept
			storedRecords = p.Records
			input.OnProgress(p)
		}
	}
	importID := input.ImportID
	if importID == uuid.Nil {
		importID = uuid.New()
	}
	var result *ImportGedcomResult
	err = h.inTreeTransaction(ctx, func(tx *Handler, savepoint savepointFunc) (err error) {
		result, err = tx.storeGedcom(ctx, stop, savepoint, importID, input.Filename, input.FileSize, parsed, onProgress)
		return err
	})
	if errors.Is(err, ErrImportCancelled) {
		return nil, logImportStopped(err)
	}
	if err != nil {
		return nil, logImportStopped(fmt.Errorf("%w: %w", ErrImportNotStored, err))
	}

	// The reason the lines not kept were not counted goes first among the
	// warnings, since the import page shows only the first few of them.
	if !countsNotKept {
		result.Warnings = slices.Insert(result.Warnings, 0, fmt.Sprintf(
			"The lines the import did not keep were not counted: the file has %d records, more than the %d they are counted for",
			records, notKeptMaxRecords))
		return result, nil
	}
	if onProgress != nil {
		checking := ImportProgress{Phase: ImportChecking, Total: -1, Records: storedRecords, Failures: len(result.Errors),
			Version: string(parsed.result.Version)}
		if len(result.Errors) > 0 {
			checking.LastFailure = result.Errors[len(result.Errors)-1]
		}
		onProgress(checking)
	}
	notKept, err := notKeptStructures(stop, parsed)
	if err != nil {
		result.Warnings = slices.Insert(result.Warnings, 0,
			fmt.Sprintf("The lines the import did not keep were not counted: %v", err))
		return result, nil
	}
	result.NotKept, result.NotKeptCounted = notKept, true

	return result, nil
}

// RecordedImport returns the GedcomImported event of the import recorded under
// importID (ImportGedcomInput.ImportID), or nil when no such import committed
// (#2197). The event is stored in the import's transaction, so it is there
// when the import committed, unless storing it failed, which the import's
// result reports in its errors: then the records are there without it.
func (h *Handler) RecordedImport(ctx context.Context, importID uuid.UUID) (*domain.GedcomImported, error) {
	stored, err := h.eventStore.ReadStream(ctx, importID)
	if err != nil {
		return nil, fmt.Errorf("read the record of import %s: %w", importID, err)
	}
	for i := range stored {
		if stored[i].EventType != "GedcomImported" {
			continue
		}
		event, err := stored[i].DecodeEvent()
		if err != nil {
			return nil, fmt.Errorf("decode the record of import %s: %w", importID, err)
		}
		if imported, ok := event.(domain.GedcomImported); ok {
			return &imported, nil
		}
	}
	return nil, nil
}

// stopContext returns a context that ends with ctx or once stop is closed,
// and its cancel. A nil stop is never closed. Once stop is closed its Err
// reports it, after waiting for Done to close, so importStopped stops at the
// very next record.
func stopContext(ctx context.Context, stop <-chan struct{}) (context.Context, context.CancelFunc) {
	stopCtx, cancel := context.WithCancel(ctx)
	if stop == nil {
		return stopCtx, cancel
	}
	go func() {
		select {
		case <-stop:
			cancel()
		case <-stopCtx.Done():
		}
	}()
	return stoppable{Context: stopCtx, stop: stop}, cancel
}

// stoppable is a context whose Err reports a closed stop from the moment it
// is closed. Err waits for the goroutine that cancels the context, which
// stop's closing sets off, so Done is closed whenever Err is not nil, as the
// context contract requires.
type stoppable struct {
	context.Context
	stop <-chan struct{}
}

func (c stoppable) Err() error {
	select {
	case <-c.stop:
		<-c.Done()
	default:
	}
	return c.Context.Err()
}

// readingProgress returns the parser's progress callback reporting to
// onProgress, or nil when onProgress is nil.
func readingProgress(onProgress func(ImportProgress)) gedcom.ImportProgressCallback {
	if onProgress == nil {
		return nil
	}
	return func(bytesRead, totalBytes int64) {
		onProgress(ImportProgress{Phase: ImportReading, Done: bytesRead, Total: totalBytes})
	}
}

// importStopped returns nil while ctx is live, and once it is done, the error
// that ends the import: one wrapping ErrImportCancelled and ctx's error, which
// names the records it was storing and counts those it had stored, all of
// which its rollback undoes. storing and result are empty before the import
// stores anything.
func importStopped(ctx context.Context, storing string, result *ImportGedcomResult) error {
	if ctx.Err() == nil {
		return nil
	}
	if result == nil {
		return fmt.Errorf("%w while reading the file, before storing any record: %w", ErrImportCancelled, ctx.Err())
	}
	return fmt.Errorf("%w while storing %s, after %d repositories, %d sources, %d persons, "+
		"%d families, %d citations, %d events, %d attributes, %d notes, %d submitters, "+
		"%d associations, %d LDS ordinances and %d media items, none of which is kept: %w",
		ErrImportCancelled, storing, result.RepositoriesImported, result.SourcesImported, result.PersonsImported,
		result.FamiliesImported, result.CitationsImported, result.EventsImported, result.AttributesImported,
		result.NotesImported, result.SubmittersImported, result.AssociationsImported,
		result.LDSOrdinancesImported, result.MediaImported, ctx.Err())
}

// logImportStopped logs the one line a stopped import leaves in the log, and
// returns err.
func logImportStopped(err error) error {
	slog.Warn("GEDCOM import stopped before it finished; the tree is as it was before it", "error", err)
	return err
}

// parsedGedcom is what the importer read from a GEDCOM file.
type parsedGedcom struct {
	result        *gedcom.ImportResult
	persons       []gedcom.PersonData
	families      []gedcom.FamilyData
	sources       []gedcom.SourceData
	citations     []gedcom.CitationData
	repositories  []gedcom.RepositoryData
	events        []gedcom.EventData
	attributes    []gedcom.AttributeData
	notes         []gedcom.NoteData
	submitters    []gedcom.SubmitterData
	associations  []gedcom.AssociationData
	ldsOrdinances []gedcom.LDSOrdinanceData
	media         []gedcom.MediaData
}

// recordCount is the number of records in a file's tag path counts: the
// paths of one tag, such as INDI.
func recordCount(tagPathCounts map[string]int) int {
	records := 0
	for path, n := range tagPathCounts {
		if !strings.Contains(path, ".") {
			records += n
		}
	}
	return records
}

// notKeptStructures stores parsed again in a scratch store, where it is the
// only data, and returns what an export of that store lacks of the file
// (#1861). The scratch store is in memory and is dropped afterwards. It runs
// after the import is recorded, so a context that ends here does not cancel
// the import: it only skips the count, and the error says so rather than
// carrying the scratch run's cancellation message.
func notKeptStructures(ctx context.Context, parsed parsedGedcom) ([]gedcom.NotKept, error) {
	scratch := memory.NewReadModelStore()
	err := NewHandler(memory.NewEventStore(), scratch).inTreeTransaction(ctx, func(tx *Handler, savepoint savepointFunc) error {
		_, err := tx.storeGedcom(ctx, ctx, savepoint, uuid.New(), "", 0, parsed, nil)
		return err
	})
	if err != nil {
		if errors.Is(err, ErrImportCancelled) {
			return nil, fmt.Errorf("the import was stopped first: %w", ctx.Err())
		}
		return nil, err
	}
	return gedcom.NotKeptStructures(ctx, scratch, parsed.result.Version, parsed.result.TagPathCounts)
}

// storeGedcom stores what the importer read from a GEDCOM file, record by
// record, and reports what it stored and what it could not, recording the
// import under importID. It runs in a
// tree transaction (inTreeTransaction), on h bound to it: each record is
// stored in a savepoint, so a record that fails leaves nothing behind, is
// reported, and the next is tried. Once ctx is done it stores no further
// record and returns importStopped's error instead (#2119), which rolls the
// transaction back; once stop is done it does the same, but stop never ends
// a write, which ctx would (#2120). Before each record it reports to
// onProgress, when not nil, how many it has done of how many. It runs twice
// per import (see notKeptStructures), so it must leave parsed unchanged and
// touch nothing outside h's stores.
func (h *Handler) storeGedcom(ctx, stop context.Context, savepoint savepointFunc, importID uuid.UUID, filename string, fileSize int64, parsed parsedGedcom, onProgress func(ImportProgress)) (*ImportGedcomResult, error) {
	importResult, persons, families, sources, citations, repositories, events, attributes, notes, submitters, associations, ldsOrdinances, media := parsed.result, parsed.persons, parsed.families, parsed.sources, parsed.citations, parsed.repositories, parsed.events, parsed.attributes, parsed.notes, parsed.submitters, parsed.associations, parsed.ldsOrdinances, parsed.media

	result := &ImportGedcomResult{
		ImportID: importID,
		// Cloned so that the two runs per import do not append into
		// one shared backing array.
		Warnings: slices.Clone(importResult.Warnings),
		Errors:   slices.Clone(importResult.Errors),
	}

	// next is called before each record: it stops the import once stop is
	// done, and otherwise reports the records done so far.
	records := recordCounts(parsed)
	var total int64
	for _, r := range records {
		total += r.Count
	}
	var done int64
	next := func(storing string) error {
		if err := importStopped(stop, storing, result); err != nil {
			return err
		}
		if onProgress != nil {
			p := ImportProgress{Phase: ImportStoring, Done: done, Total: total, Records: records, Failures: len(result.Errors),
				Version: string(importResult.Version)}
			if p.Failures > 0 {
				p.LastFailure = result.Errors[p.Failures-1]
			}
			onProgress(p)
		}
		done++
		return nil
	}

	// notImported holds the sources, persons and families whose import
	// failed, so that no media item is created for them.
	notImported := make(map[uuid.UUID]bool)

	// Import repositories first (before sources that reference them)
	for _, r := range repositories {
		if err := next("repositories"); err != nil {
			return nil, err
		}
		err := savepoint(ctx, func() error { return h.importRepository(ctx, r) })
		if err != nil {
			result.Errors = append(result.Errors,
				fmt.Sprintf("Failed to import repository %s (%s): %v", r.GedcomXref, r.Name, err))
			continue
		}
		result.RepositoriesImported++
	}

	// Import sources (after repositories so we can link them)
	for _, s := range sources {
		if err := next("sources"); err != nil {
			return nil, err
		}
		err := savepoint(ctx, func() error { return h.importSource(ctx, s) })
		if err != nil {
			result.Errors = append(result.Errors,
				fmt.Sprintf("Failed to import source %s (%s): %v", s.GedcomXref, s.Title, err))
			notImported[s.ID] = true
			continue
		}
		result.SourcesImported++
	}

	// Import persons
	for _, p := range persons {
		if err := next("persons"); err != nil {
			return nil, err
		}
		err := savepoint(ctx, func() error { return h.importPerson(ctx, p) })
		if err != nil {
			result.Errors = append(result.Errors,
				fmt.Sprintf("Failed to import person %s (%s %s): %v", p.GedcomXref, p.GivenName, p.Surname, err))
			notImported[p.ID] = true
			continue
		}
		result.PersonsImported++
	}

	// Import families (after persons so we can link them). A person can be a
	// child of several families (birth, adoptive, foster), and each link is
	// kept (#1848); one that cannot be is warned about by person and family.
	personXrefs := make(map[uuid.UUID]string, len(persons))
	for _, p := range persons {
		personXrefs[p.ID] = p.GedcomXref
	}
	for _, f := range families {
		if err := next("families"); err != nil {
			return nil, err
		}
		familyErr := savepoint(ctx, func() error { return h.importFamily(ctx, f) })
		if errors.Is(familyErr, errFamilyHasNoMembers) {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Family %s has no partners or children; not imported", f.GedcomXref))
			notImported[f.ID] = true
			continue
		}
		if familyErr != nil {
			result.Errors = append(result.Errors,
				fmt.Sprintf("Failed to import family %s: %v", f.GedcomXref, familyErr))
			notImported[f.ID] = true
		} else {
			result.FamiliesImported++
		}

		// Link children to family. When the family itself failed, no child
		// can be linked to it, and each link is still warned about by name.
		for i, childID := range f.ChildIDs {
			linkErr := familyErr
			if familyErr == nil {
				relType := domain.ChildBiological
				if i < len(f.ChildRelTypes) {
					relType = f.ChildRelTypes[i]
				}
				var extensions []domain.GedcomExtension
				if i < len(f.ChildExtensions) {
					extensions = f.ChildExtensions[i]
				}
				fc := domain.NewFamilyChild(f.ID, childID, relType)
				if i < len(f.ChildLinks) {
					fc.PedigreePhrase = f.ChildLinks[i].PedigreePhrase
					fc.Notes = f.ChildLinks[i].Notes
				}
				linkErr = savepoint(ctx, func() error { return h.linkChildToFamily(ctx, fc, extensions) })
			}
			if linkErr != nil {
				result.Warnings = append(result.Warnings,
					fmt.Sprintf("Child %s not linked to family %s: %v", personXrefs[childID], f.GedcomXref, linkErr))
			}
		}
	}

	// Import citations (after persons, families, and sources exist)
	// Build source lookup map from XRef to ID
	sourceXrefToID := make(map[string]uuid.UUID)
	for _, s := range sources {
		sourceXrefToID[s.GedcomXref] = s.ID
	}
	ownerXrefs := maps.Clone(personXrefs) // the records citations are of
	for _, f := range families {
		ownerXrefs[f.ID] = f.GedcomXref
	}

	for _, c := range citations {
		if err := next("citations"); err != nil {
			return nil, err
		}
		// A citation of a record that was not stored would cite nothing, so
		// it goes with the record (#1581).
		if notImported[c.FactOwnerID] {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Citation of source %s not imported: %s, which it cites, was not",
					gedcom.CutText(c.SourceXref), gedcom.CutText(ownerXrefs[c.FactOwnerID])))
			continue
		}
		// The importer already drops and warns of citations whose source is
		// not in the file (gedcom.withKnownSources); this only guards against
		// the two lookups drifting apart.
		sourceID, ok := sourceXrefToID[c.SourceXref]
		if !ok {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Citation references unknown source %s; not imported", c.SourceXref))
			continue
		}

		err := savepoint(ctx, func() error { return h.importCitation(ctx, c, sourceID) })
		if err != nil {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Failed to import citation: %v", err))
			continue
		}
		result.CitationsImported++
	}

	// Import events (after persons and families exist)
	for _, e := range events {
		if err := next("events"); err != nil {
			return nil, err
		}
		err := savepoint(ctx, func() error { return h.importEvent(ctx, e) })
		if err != nil {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Failed to import event (%s): %v", e.FactType, err))
			continue
		}
		result.EventsImported++
	}

	// Import attributes (after persons exist)
	for _, a := range attributes {
		if err := next("attributes"); err != nil {
			return nil, err
		}
		err := savepoint(ctx, func() error { return h.importAttribute(ctx, a) })
		if err != nil {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Failed to import attribute (%s): %v", a.FactType, err))
			continue
		}
		result.AttributesImported++
	}

	// Store the forms and EXIDs of the places the records name (ADR-009 §8).
	if err := h.importPlaceFacts(ctx, stop, savepoint, importResult.Places, result); err != nil {
		if stopped := importStopped(stop, "places", result); stopped != nil {
			return nil, stopped
		}
		result.Warnings = append(result.Warnings, fmt.Sprintf("Failed to import place forms and external IDs: %v", err))
	}

	// Import shared notes
	for _, n := range notes {
		if err := next("notes"); err != nil {
			return nil, err
		}
		err := savepoint(ctx, func() error { return h.importNote(ctx, n) })
		if err != nil {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Failed to import note (%s): %v", n.GedcomXref, err))
			continue
		}
		result.NotesImported++
	}

	// Import submitters
	for _, s := range submitters {
		if err := next("submitters"); err != nil {
			return nil, err
		}
		err := savepoint(ctx, func() error { return h.importSubmitter(ctx, s) })
		if err != nil {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Failed to import submitter (%s): %v", s.GedcomXref, err))
			continue
		}
		result.SubmittersImported++
	}

	// Import associations (after persons exist, since they reference PersonID and AssociateID)
	for _, a := range associations {
		if err := next("associations"); err != nil {
			return nil, err
		}
		err := savepoint(ctx, func() error { return h.importAssociation(ctx, a) })
		if err != nil {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Failed to import association (%s -> %s, %s): %v",
					a.PersonID.String(), a.AssociateID.String(), a.Role, err))
			continue
		}
		result.AssociationsImported++
	}

	// Import LDS ordinances (after persons and families exist)
	for _, o := range ldsOrdinances {
		if err := next("LDS ordinances"); err != nil {
			return nil, err
		}
		err := savepoint(ctx, func() error { return h.importLDSOrdinance(ctx, o) })
		if err != nil {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Failed to import LDS ordinance (%s): %v", o.Type, err))
			continue
		}
		result.LDSOrdinancesImported++
	}

	// Import media (after the persons, families and sources that own them).
	// An OBJE record linked from several records becomes one item per owner,
	// as a media item has one owner; one linked from none is not imported.
	// An inline OBJE link is one item of the record that contains it.
	// The items of one record share a group, which keeps their private mark
	// in step (#1478). The people tagged in a photo are tagged on its first
	// item (ADR-015 §3).
	for _, m := range media {
		if err := next("media"); err != nil {
			return nil, err
		}
		if len(m.Owners) == 0 {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Media %s (%q) is linked to no person, family or source; not imported", m.GedcomXref, m.Title))
			continue
		}
		var group *uuid.UUID
		if len(m.Owners) > 1 {
			g := uuid.New()
			group = &g
		}
		var first *uuid.UUID // the first item made
		for i, owner := range m.Owners {
			if notImported[owner.EntityID] {
				result.Warnings = append(result.Warnings,
					fmt.Sprintf("Media %s (%q) not imported for %s %s, which failed to import", m.GedcomXref, m.Title, owner.EntityType, owner.EntityID))
				continue
			}
			id := m.ID
			if i > 0 {
				id = uuid.New()
			}
			var shortened bool
			err := savepoint(ctx, func() (err error) {
				shortened, err = h.importMedia(ctx, id, group, owner, m)
				return err
			})
			if err != nil {
				result.Warnings = append(result.Warnings,
					fmt.Sprintf("Failed to import media %s (%q): %v", m.GedcomXref, m.Title, err))
				continue
			}
			if shortened {
				result.Warnings = append(result.Warnings,
					fmt.Sprintf("Media %s title is over %d characters; shortened, with the full title kept at the start of its description",
						m.GedcomXref, domain.MaxMediaTitleLength))
			}
			result.MediaImported++
			if first == nil {
				first = &id
			}
		}
		for _, tag := range m.Tags {
			switch {
			case first == nil:
				result.Warnings = append(result.Warnings,
					fmt.Sprintf("Media %s (%q): tag of person %s not imported, as the media was not", m.GedcomXref, m.Title, tag.PersonID))
			case notImported[tag.PersonID]:
				result.Warnings = append(result.Warnings,
					fmt.Sprintf("Media %s (%q): tag of person %s not imported, as the person failed to import", m.GedcomXref, m.Title, tag.PersonID))
			default:
				if err := savepoint(ctx, func() error { return h.importMediaTag(ctx, *first, tag) }); err != nil {
					result.Warnings = append(result.Warnings,
						fmt.Sprintf("Failed to import a tag of person %s on media %s (%q): %v", tag.PersonID, m.GedcomXref, m.Title, err))
				}
			}
		}
	}

	// An import cut short is not recorded as one that ran.
	if err := next("the import record"); err != nil {
		return nil, err
	}

	// The sources are saved once with the citations stored counted, rather
	// than once per citation (inTreeTransaction). A count that cannot be
	// saved fails the import: committing it would leave the counts wrong.
	if err := savepoint(ctx, func() error { return h.projector.FlushCitationCounts(ctx) }); err != nil {
		if stopped := importStopped(ctx, "the citation counts", result); stopped != nil {
			return nil, stopped
		}
		return nil, err
	}

	// Record the import event
	importEvent := domain.NewGedcomImported(
		filename,
		fileSize,
		result.PersonsImported,
		result.FamiliesImported,
		result.Warnings,
		result.Errors,
	)
	importEvent.ImportID = importID
	importEvent.MediaImported = result.MediaImported
	importEvent.SchemaTags = importResult.SchemaMappings

	// Store import event (using a special "import" stream) and project the
	// tag URIs its SCHMA declared, which a 7.0 export declares again (#1852).
	// A failure here fails the whole import, so its transaction rolls back: an
	// import commits only with its record, which is how a report left running
	// by a stopped server tells a committed import from one that kept nothing
	// (#2197).
	err := savepoint(ctx, func() error {
		if err := h.eventStore.Append(ctx, importEvent.ImportID, "import", []domain.Event{importEvent}, -1, repository.MainScope); err != nil {
			return err
		}
		return h.project(ctx, importEvent, 1, domain.MainBranchID)
	})
	if err != nil {
		// Cancelled during the append: the run is unrecorded, so it failed.
		if stopped := importStopped(ctx, "the import record", result); stopped != nil {
			return nil, stopped
		}
		return nil, fmt.Errorf("recording the import: %w", err)
	}

	return result, nil
}

// recordCounts counts the records of each type parsed holds, in the order
// storeGedcom stores them, leaving out the types it holds none of.
func recordCounts(parsed parsedGedcom) []RecordCount {
	all := []RecordCount{
		{RecordRepositories, int64(len(parsed.repositories))},
		{RecordSources, int64(len(parsed.sources))},
		{RecordPersons, int64(len(parsed.persons))},
		{RecordFamilies, int64(len(parsed.families))},
		{RecordCitations, int64(len(parsed.citations))},
		{RecordEvents, int64(len(parsed.events))},
		{RecordAttributes, int64(len(parsed.attributes))},
		{RecordNotes, int64(len(parsed.notes))},
		{RecordSubmitters, int64(len(parsed.submitters))},
		{RecordAssociations, int64(len(parsed.associations))},
		{RecordLDSOrdinances, int64(len(parsed.ldsOrdinances))},
		{RecordMedia, int64(len(parsed.media))},
	}
	return slices.DeleteFunc(all, func(r RecordCount) bool { return r.Count == 0 })
}

// storedGedcomXrefs returns the stored xrefs of the tree's sources,
// repositories, notes and submitters: the record types whose xref the GEDCOM
// exporter keeps, so an import must not reuse one for a new note (#1228).
func (h *Handler) storedGedcomXrefs(ctx context.Context) ([]string, error) {
	var xrefs []string
	sources, err := repository.ListAll(ctx, 1000, h.readStore.ListSources)
	if err != nil {
		return nil, err
	}
	for _, s := range sources {
		xrefs = append(xrefs, s.GedcomXref)
	}
	repositories, err := repository.ListAll(ctx, 1000, h.readStore.ListRepositories)
	if err != nil {
		return nil, err
	}
	for _, r := range repositories {
		xrefs = append(xrefs, r.GedcomXref)
	}
	notes, err := repository.ListAll(ctx, 1000, h.readStore.ListNotes)
	if err != nil {
		return nil, err
	}
	for _, n := range notes {
		xrefs = append(xrefs, n.GedcomXref)
	}
	submitters, err := repository.ListAll(ctx, 1000, h.readStore.ListSubmitters)
	if err != nil {
		return nil, err
	}
	for _, s := range submitters {
		xrefs = append(xrefs, s.GedcomXref)
	}
	return xrefs, nil
}

// importPerson creates a person from GEDCOM data.
func (h *Handler) importPerson(ctx context.Context, p gedcom.PersonData) error {
	// Create person entity with all name components
	person := &domain.Person{
		ID:            p.ID,
		GivenName:     p.GivenName,
		Surname:       p.Surname,
		NamePrefix:    p.NamePrefix,
		NameSuffix:    p.NameSuffix,
		SurnamePrefix: p.SurnamePrefix,
		Nickname:      p.Nickname,
		NameType:      p.NameType,
		Gender:        p.Gender,
		BirthPlace:    p.BirthPlace,
		DeathPlace:    p.DeathPlace,
		Notes:         p.Notes,
		GedcomXref:    p.GedcomXref,
		Version:       1,
	}

	if p.BirthDate != "" {
		bd := domain.ParseGenDate(p.BirthDate)
		person.BirthDate = &bd
	}
	if p.DeathDate != "" {
		dd := domain.ParseGenDate(p.DeathDate)
		person.DeathDate = &dd
	}

	// Create event. Place coordinates, EXIDs and birth and death notes and TYPEs
	// are not domain.Person fields, so they are set on the event directly
	// (#1225, #1250, #1284).
	event := domain.NewPersonCreated(person)
	event.BirthPlaceLat, event.BirthPlaceLong = p.BirthPlaceLat, p.BirthPlaceLong
	event.DeathPlaceLat, event.DeathPlaceLong = p.DeathPlaceLat, p.DeathPlaceLong
	event.ExternalIDs = p.ExternalIDs
	event.ReferenceNumbers, event.UIDs = p.ReferenceNumbers, p.UIDs
	event.GedcomExtensions = p.GedcomExtensions
	event.BirthNotes, event.DeathNotes = p.BirthNotes, p.DeathNotes
	event.BirthTypeDetail, event.DeathTypeDetail = p.BirthTypeDetail, p.DeathTypeDetail
	event.Restriction = domain.Restriction(p.Restriction)

	// Append to event store
	err := h.eventStore.Append(ctx, person.ID, "person", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending person created event: %w", err)
	}

	// Project to read model
	if err := h.project(ctx, event, 1, domain.MainBranchID); err != nil {
		return fmt.Errorf("projecting person created event: %w", err)
	}

	// Emit NameAdded events for all names from GEDCOM
	// Track version to keep read model in sync with event stream
	currentVersion := int64(1) // PersonCreated was version 1
	for _, nameData := range p.Names {
		personName := domain.NewPersonName(person.ID, nameData.GivenName, nameData.Surname)
		// Keep the importer's ID: the NAME's citations link to it (#1165).
		if nameData.ID != uuid.Nil {
			personName.ID = nameData.ID
		}
		personName.Notes = nameData.Notes
		personName.NamePrefix = nameData.NamePrefix
		personName.NameSuffix = nameData.NameSuffix
		personName.SurnamePrefix = nameData.SurnamePrefix
		personName.Nickname = nameData.Nickname
		personName.NameType = nameData.NameType
		personName.NameTypePhrase = nameData.NameTypePhrase
		personName.IsPrimary = nameData.IsPrimary
		personName.GedcomValue = nameData.GedcomValue

		nameEvent := domain.NewNameAdded(personName)

		// Append name event to person stream with version tracking
		err := h.eventStore.Append(ctx, person.ID, "person", []domain.Event{nameEvent}, currentVersion, repository.MainScope)
		if err != nil {
			return fmt.Errorf("appending name added event: %w", err)
		}
		currentVersion++

		// Project to read model with correct version
		if err := h.project(ctx, nameEvent, currentVersion, domain.MainBranchID); err != nil {
			return fmt.Errorf("projecting name added event: %w", err)
		}
	}

	return nil
}

// importFamily creates a family from GEDCOM data.
func (h *Handler) importFamily(ctx context.Context, f gedcom.FamilyData) error {
	// Create family entity
	family := &domain.Family{
		ID:               f.ID,
		Partner1ID:       f.Partner1ID,
		Partner2ID:       f.Partner2ID,
		RelationshipType: f.RelationshipType,
		GedcomXref:       f.GedcomXref,
		Version:          1,
	}

	if f.MarriageDate != "" {
		md := domain.ParseGenDate(f.MarriageDate)
		family.MarriageDate = &md
	}
	family.MarriagePlace = f.MarriagePlace

	// A family that holds only children is kept: it is where they were
	// recorded as children, as of an adoptive or foster home whose parents
	// the file leaves out (#1848). One with no members at all is not.
	if family.Partner1ID == nil && family.Partner2ID == nil && len(f.ChildIDs) == 0 {
		return errFamilyHasNoMembers
	}

	// Create event. Marriage place coordinates, EXIDs, marriage notes and
	// TYPE, and notes are not domain.Family fields (#1225, #1250, #1265,
	// #1267, #1284).
	event := domain.NewFamilyCreated(family)
	event.MarriagePlaceLat, event.MarriagePlaceLong = f.MarriagePlaceLat, f.MarriagePlaceLong
	event.ExternalIDs = f.ExternalIDs
	event.ReferenceNumbers, event.UIDs = f.ReferenceNumbers, f.UIDs
	event.GedcomExtensions = f.GedcomExtensions
	event.MarriageNotes = f.MarriageNotes
	event.MarriageTypeDetail = f.MarriageTypeDetail
	event.Notes = f.Notes
	event.Restriction = domain.Restriction(f.Restriction)

	// Append to event store
	err := h.eventStore.Append(ctx, family.ID, "family", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending family created event: %w", err)
	}

	// Project to read model
	if err := h.project(ctx, event, 1, domain.MainBranchID); err != nil {
		return err
	}

	return nil
}

// importSource creates a source from GEDCOM data.
func (h *Handler) importSource(ctx context.Context, s gedcom.SourceData) error {
	// Parse source type - default to "other" if not specified or invalid
	sourceType := domain.SourceType(s.SourceType)
	if !sourceType.IsValid() {
		sourceType = domain.SourceOther
	}

	// Create source entity
	source := &domain.Source{
		ID:             s.ID,
		SourceType:     sourceType,
		Title:          s.Title,
		Author:         s.Author,
		Publisher:      s.Publisher,
		RepositoryID:   s.RepositoryID,
		RepositoryName: s.RepositoryName,
		CallNumber:     s.CallNumber,
		Notes:          s.Notes,
		GedcomXref:     s.GedcomXref,
		Version:        1,
	}
	if s.PublishDate != "" {
		pd := domain.ParseGenDate(s.PublishDate)
		source.PublishDate = &pd
	}

	// Create event
	event := domain.NewSourceCreated(source)
	event.ExternalIDs = s.ExternalIDs
	event.Restriction = domain.Restriction(s.Restriction)

	// Append to event store
	err := h.eventStore.Append(ctx, source.ID, "source", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending source created event: %w", err)
	}

	// Project to read model
	if err := h.project(ctx, event, 1, domain.MainBranchID); err != nil {
		return err
	}

	return nil
}

// importRepository creates a repository from GEDCOM data.
func (h *Handler) importRepository(ctx context.Context, r gedcom.RepositoryData) error {
	// Create repository entity
	repo := &domain.Repository{
		ID:            r.ID,
		Name:          r.Name,
		StreetAddress: r.Address,
		City:          r.City,
		State:         r.State,
		PostalCode:    r.PostalCode,
		Country:       r.Country,
		Phone:         r.Phone,
		Email:         r.Email,
		Website:       r.Website,
		Notes:         r.Notes,
		GedcomXref:    r.GedcomXref,
		Version:       1,
	}

	// Create event
	event := domain.NewRepositoryCreated(repo)
	event.ExternalIDs = r.ExternalIDs

	// Append to event store
	err := h.eventStore.Append(ctx, repo.ID, "repository", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending repository created event: %w", err)
	}

	// Project to read model
	if err := h.project(ctx, event, 1, domain.MainBranchID); err != nil {
		return err
	}

	return nil
}

// importCitation creates a citation from GEDCOM data.
func (h *Handler) importCitation(ctx context.Context, c gedcom.CitationData, sourceID uuid.UUID) error {
	// Parse fact type
	factType := domain.FactType(c.FactType)
	if !factType.IsValid() {
		return fmt.Errorf("invalid fact type: %s", c.FactType)
	}

	// Map quality string to GPS terms
	// The quality string from GEDCOM importer is already in GPS format:
	// "direct", "indirect", "secondary", "negative"
	var evidenceType domain.EvidenceType
	var informantType domain.InformantType
	switch c.Quality {
	case "direct":
		evidenceType = domain.EvidenceDirect
		informantType = domain.InformantPrimary
	case "secondary":
		informantType = domain.InformantSecondary
	case "indirect":
		evidenceType = domain.EvidenceIndirect
	case "negative":
		evidenceType = domain.EvidenceNegative
	}

	// Create citation entity
	citation := &domain.Citation{
		ID:            c.ID,
		SourceID:      sourceID,
		FactType:      factType,
		FactOwnerID:   c.FactOwnerID,
		FactID:        c.FactID,
		Page:          c.Page,
		InformantType: informantType,
		EvidenceType:  evidenceType,
		QuotedText:    c.QuotedText,
		EntryDate:     c.EntryDate,
		Analysis:      c.Notes,
		GedcomXref:    c.GedcomXref,
		Version:       1,
	}

	// Create event
	event := domain.NewCitationCreated(citation)
	event.ExternalIDs = c.ExternalIDs
	event.GedcomExtensions = c.GedcomExtensions
	event.Restriction = domain.Restriction(c.Restriction)

	// Append to event store
	err := h.eventStore.Append(ctx, citation.ID, "citation", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending citation created event: %w", err)
	}

	// Project to read model
	return h.project(ctx, event, 1, domain.MainBranchID)
}

// linkChildToFamily makes the child link fc, with the extensions kept from its
// CHIL line (#1858). A child already in the family, as from a repeated CHIL,
// keeps its one link; a child of another family is linked to this one too.
func (h *Handler) linkChildToFamily(ctx context.Context, fc *domain.FamilyChild, extensions []domain.GedcomExtension) error {
	familyID, childID := fc.FamilyID, fc.PersonID
	children, err := h.readStore.GetFamilyChildren(ctx, domain.MainBranchID, familyID)
	if err != nil {
		return fmt.Errorf("getting family children: %w", err)
	}
	for _, c := range children {
		if c.PersonID == childID {
			return nil
		}
	}

	event := domain.NewChildLinkedToFamily(fc)
	event.GedcomExtensions = extensions

	// Get current family version
	family, err := h.readStore.GetFamily(ctx, domain.MainBranchID, familyID)
	if err != nil {
		return fmt.Errorf("getting family: %w", err)
	}
	if family == nil {
		return ErrFamilyNotFound
	}

	// Append to event store
	err = h.eventStore.Append(ctx, familyID, "family", []domain.Event{event}, family.Version, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending child linked event: %w", err)
	}

	// Project to read model at the version the append produced.
	return h.project(ctx, event, family.Version+1, domain.MainBranchID)
}

// importEvent creates a life event from GEDCOM data.
func (h *Handler) importEvent(ctx context.Context, e gedcom.EventData) error {
	// Create domain model
	var lifeEvent *domain.LifeEvent
	if e.OwnerType == "person" {
		lifeEvent = domain.NewLifeEvent(e.OwnerID, e.FactType)
	} else {
		lifeEvent = domain.NewFamilyLifeEvent(e.OwnerID, e.FactType)
	}

	// Override ID to preserve GEDCOM-assigned ID
	lifeEvent.ID = e.ID
	lifeEvent.Place = e.Place
	lifeEvent.Address = e.Address
	lifeEvent.Description = e.Description
	lifeEvent.Cause = e.Cause
	lifeEvent.Age = e.Age
	lifeEvent.IsNegated = e.IsNegated

	// Set date if provided
	if e.Date != "" {
		lifeEvent.SetDate(e.Date)
	}

	// Create domain event from model; coordinates, notes, TYPE and the
	// record-detail marker are not LifeEvent fields (#1225, #1250, #1276, #1721),
	// nor are its kept extensions (#1858).
	event := domain.NewLifeEventCreatedFromModel(lifeEvent)
	event.PlaceLat, event.PlaceLong = e.PlaceLat, e.PlaceLong
	event.Notes = e.Notes
	event.TypeDetail = e.TypeDetail
	event.HoldsRecordDetail = e.HoldsRecordDetail
	event.GedcomExtensions = e.GedcomExtensions

	// Append to event store using owner's stream
	err := h.eventStore.Append(ctx, e.ID, "event", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending life event created event: %w", err)
	}

	// Project to read model
	if err := h.project(ctx, event, 1, domain.MainBranchID); err != nil {
		return fmt.Errorf("projecting life event created event: %w", err)
	}

	return nil
}

// importAttribute creates a person attribute from GEDCOM data.
func (h *Handler) importAttribute(ctx context.Context, a gedcom.AttributeData) error {
	// Create domain model
	attr := domain.NewAttribute(a.PersonID, a.FactType, a.Value)

	// Override ID to preserve GEDCOM-assigned ID
	attr.ID = a.ID
	attr.Place = a.Place

	// Set date if provided
	if a.Date != "" {
		attr.SetDate(a.Date)
	}

	// Create domain event from model; coordinates, notes, TYPE and kept
	// extensions are not Attribute fields (#1286, #1858).
	event := domain.NewAttributeCreatedFromModel(attr)
	event.PlaceLat, event.PlaceLong = a.PlaceLat, a.PlaceLong
	event.Notes = a.Notes
	event.TypeDetail = a.TypeDetail
	event.GedcomExtensions = a.GedcomExtensions

	// Append to event store
	err := h.eventStore.Append(ctx, a.ID, "attribute", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending attribute created event: %w", err)
	}

	// Project to read model
	return h.project(ctx, event, 1, domain.MainBranchID)
}

// importNote creates a shared note from GEDCOM data.
func (h *Handler) importNote(ctx context.Context, n gedcom.NoteData) error {
	// Create note entity
	note := domain.NewNoteWithID(n.ID, n.Text)
	note.SetGedcomXref(n.GedcomXref)
	// Preserve GEDCOM 7.0 shared note (SNOTE) metadata when present.
	note.SetSharedNoteMetadata(n.MIME, n.Language, n.Translations)

	// Create event
	event := domain.NewNoteCreated(note)
	event.Restriction = domain.Restriction(n.Restriction)

	// Append to event store
	err := h.eventStore.Append(ctx, note.ID, "note", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending note created event: %w", err)
	}

	// Project to read model
	return h.project(ctx, event, 1, domain.MainBranchID)
}

// importSubmitter creates a submitter from GEDCOM data.
func (h *Handler) importSubmitter(ctx context.Context, s gedcom.SubmitterData) error {
	// Create submitter entity
	submitter := domain.NewSubmitterWithID(s.ID, s.Name)
	submitter.SetGedcomXref(s.GedcomXref)

	if s.Address != nil {
		submitter.SetAddress(s.Address)
	}
	for _, phone := range s.Phone {
		submitter.AddPhone(phone)
	}
	for _, email := range s.Email {
		submitter.AddEmail(email)
	}
	if s.Language != "" {
		submitter.SetLanguage(s.Language)
	}

	// Create event
	event := domain.NewSubmitterCreated(submitter)

	// Append to event store
	err := h.eventStore.Append(ctx, submitter.ID, "submitter", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending submitter created event: %w", err)
	}

	// Project to read model
	return h.project(ctx, event, 1, domain.MainBranchID)
}

// importAssociation creates an association from GEDCOM data.
func (h *Handler) importAssociation(ctx context.Context, a gedcom.AssociationData) error {
	// Create association entity
	association := domain.NewAssociationWithID(a.ID, a.PersonID, a.AssociateID, a.Role)
	association.FamilyID, association.FactType, association.FactID = a.FamilyID, a.FactType, a.FactID

	if a.Phrase != "" {
		association.SetPhrase(a.Phrase)
	}
	if a.Notes != "" {
		association.SetNotes(a.Notes)
	}

	// Create event
	event := domain.NewAssociationCreated(association)

	// Append to event store
	err := h.eventStore.Append(ctx, association.ID, "association", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending association created event: %w", err)
	}

	// Project to read model
	return h.project(ctx, event, 1, domain.MainBranchID)
}

// importLDSOrdinance creates an LDS ordinance from GEDCOM data.
func (h *Handler) importLDSOrdinance(ctx context.Context, o gedcom.LDSOrdinanceData) error {
	// Create ordinance entity
	ordinance := domain.NewLDSOrdinanceWithID(o.ID, o.Type)

	if o.PersonID != nil {
		ordinance.SetPersonID(*o.PersonID)
	}
	if o.FamilyID != nil {
		ordinance.SetFamilyID(*o.FamilyID)
	}
	if o.Date != "" {
		ordinance.SetDate(o.Date)
	}
	if o.Place != "" {
		ordinance.SetPlace(o.Place)
	}
	if o.Temple != "" {
		ordinance.SetTemple(o.Temple)
	}
	if o.Status != "" {
		ordinance.SetStatus(o.Status)
	}
	ordinance.ParentFamilyID = o.ParentFamilyID
	ordinance.StatusDate = o.StatusDate
	ordinance.StatusTime = o.StatusTime
	ordinance.Notes = o.Notes
	ordinance.PlaceLat, ordinance.PlaceLong = o.PlaceLat, o.PlaceLong

	// Create event
	event := domain.NewLDSOrdinanceCreated(ordinance)

	// Append to event store
	err := h.eventStore.Append(ctx, ordinance.ID, "LDSOrdinance", []domain.Event{event}, -1, repository.MainScope)
	if err != nil {
		return fmt.Errorf("appending LDS ordinance created event: %w", err)
	}

	// Project to read model
	return h.project(ctx, event, 1, domain.MainBranchID)
}

// importMediaTag tags the person of tag in the photo mediaID, with the box of
// the link's CROP (ADR-015 §3).
func (h *Handler) importMediaTag(ctx context.Context, mediaID uuid.UUID, tag gedcom.MediaTagData) error {
	t := domain.NewMediaTag(mediaID, &tag.PersonID, tag.Left, tag.Top, tag.Width, tag.Height)
	if err := t.Validate(); err != nil {
		return err
	}
	event := domain.NewMediaTagCreated(t)
	if err := h.eventStore.Append(ctx, t.ID, mediaTagStream, []domain.Event{event}, -1, repository.MainScope); err != nil {
		return fmt.Errorf("appending media tag created event: %w", err)
	}
	return h.project(ctx, event, 1, domain.MainBranchID)
}

// importMedia creates the media item id, owned by owner and in group (nil for
// none), from an OBJE record. The file references are kept; no file content is
// read. The owner's first link gives the item its title, notes and crop
// (#1584), and each of its links a place in the owner's record (#1753, #1973).
// shortened reports that an over-long title was shortened (#1761).
func (h *Handler) importMedia(ctx context.Context, id uuid.UUID, group *uuid.UUID, owner gedcom.MediaOwner, m gedcom.MediaData) (shortened bool, err error) {
	title, description, shortened := m.OwnerText(owner)
	item := domain.NewMedia(title, owner.EntityType, owner.EntityID)
	item.ID = id
	item.Description = description
	item.CropLeft, item.CropTop, item.CropWidth, item.CropHeight = owner.CropLeft, owner.CropTop, owner.CropWidth, owner.CropHeight
	item.FactType, item.FactID, item.CitationID = owner.Position.FactType, owner.Position.FactID, owner.Position.CitationID
	item.MorePlaces = owner.MorePositions
	item.MimeType = m.MimeType
	item.MediaType = m.MediaType
	item.GedcomXref = m.GedcomXref
	item.Files = m.Files
	item.Format = m.Format
	item.Translations = m.Translations
	item.ExternalIDs = m.ExternalIDs
	item.Date = genDateOf(m.Date)
	if err := item.Validate(); err != nil {
		return false, err
	}
	// Set after Validate, which refuses a mark on what only may be an image:
	// the importer checked the mark, and keeps one there (#2300).
	item.ProfilePhoto = owner.ProfilePhoto

	event := domain.NewMediaCreated(item)
	event.Restriction = domain.Restriction(m.Restriction)
	event.GroupID = group

	if err := h.eventStore.Append(ctx, item.ID, "media", []domain.Event{event}, -1, repository.MainScope); err != nil {
		return false, fmt.Errorf("appending media created event: %w", err)
	}

	return shortened, h.project(ctx, event, 1, domain.MainBranchID)
}
