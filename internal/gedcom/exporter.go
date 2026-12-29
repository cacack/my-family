package gedcom

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/cacack/gedcom-go/v3/converter"
	"github.com/cacack/gedcom-go/v3/decoder"
	"github.com/cacack/gedcom-go/v3/encoder"
	"github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// DataLossDetail describes one feature that could not be represented when a
// GEDCOM export was downgraded to an older version (e.g. 7.0 data emitted as
// 5.5.1). It mirrors gedcom.DataLossItem in a JSON-friendly shape.
type DataLossDetail struct {
	// Feature is the name of the lost feature (e.g. "EXID external IDs").
	Feature string `json:"feature"`
	// Reason explains why it was lost (e.g. "Not supported in GEDCOM 5.5.1").
	Reason string `json:"reason"`
	// AffectedRecords lists the XREFs of records that were affected.
	AffectedRecords []string `json:"affectedRecords,omitempty"`
}

// ExportResult contains the results of a GEDCOM export operation.
type ExportResult struct {
	// Version is the GEDCOM version that was actually emitted.
	Version gedcom.Version
	// SourceVersion is the version the data naturally requires before any
	// downgrade conversion. It equals Version unless a downgrade occurred, in
	// which case it is the higher source version (e.g. 7.0 → 5.5.1).
	SourceVersion gedcom.Version
	// DataLoss lists features dropped when a downgrade conversion could not
	// represent them in the target version. Empty when nothing was lost.
	DataLoss []DataLossDetail
	// Warnings lists problems the export could not repair, such as a NOTE
	// pointer whose stored xref several NOTE records share (#1228) or that
	// points to no exported note and was dropped (#1353).
	Warnings              []string
	BytesWritten          int64
	PersonsExported       int
	FamiliesExported      int
	SourcesExported       int
	CitationsExported     int // the citations in the output (#1354)
	EventsExported        int
	AttributesExported    int
	NotesExported         int
	SubmittersExported    int
	RepositoriesExported  int
	AssociationsExported  int // the ASSO structures in the output (#2000)
	LDSOrdinancesExported int
	MediaExported         int
}

// ExportProgress represents the current progress of an export operation.
type ExportProgress struct {
	Phase      string  `json:"phase"`      // Current phase: "sources", "persons", "families", "notes", "submitters", "encoding"
	Current    int     `json:"current"`    // Current item number in this phase
	Total      int     `json:"total"`      // Total items in this phase
	Percentage float64 `json:"percentage"` // Overall progress percentage (0-100)
}

// ProgressCallback is called during export to report progress.
// Return an error to cancel the export.
type ProgressCallback func(progress ExportProgress) error

// ExportOptions configures a GEDCOM export.
type ExportOptions struct {
	// OnProgress, if non-nil, is called periodically to report progress.
	OnProgress ProgressCallback

	// TargetVersion selects the GEDCOM version to emit. When empty, the
	// exporter defaults to 5.5 and automatically upgrades to 7.0 if the data
	// uses 7.0-only structures. When set, the chosen version is emitted as-is
	// (the auto-upgrade rule is not applied, so the caller's choice wins).
	TargetVersion gedcom.Version
}

// Exporter handles GEDCOM file generation from repository data.
type Exporter struct {
	readStore repository.ReadModelStore
}

// NewExporter creates a new GEDCOM exporter. The export applies no privacy
// of its own: it writes what readStore returns, so to export as the principal
// on the call's context, pass a store wrapped by query.NewPrivacyStore. Family
// members that principal may not see are then written as placeholders.
func NewExporter(readStore repository.ReadModelStore) *Exporter {
	return &Exporter{readStore: readStore}
}

// Export generates a GEDCOM 5.5 file from all data in the repository.
// For progress tracking during large exports, use ExportWithProgress instead.
func (exp *Exporter) Export(ctx context.Context, w io.Writer) (*ExportResult, error) {
	return exp.ExportWithProgress(ctx, w, nil)
}

// ExportWithProgress generates a GEDCOM 5.5 file with optional progress callback.
// The onProgress callback is called periodically to report export progress.
// Pass nil for onProgress to disable progress tracking.
func (exp *Exporter) ExportWithProgress(ctx context.Context, w io.Writer, onProgress ProgressCallback) (*ExportResult, error) {
	return exp.ExportWithOptions(ctx, w, ExportOptions{OnProgress: onProgress})
}

// ExportWithOptions generates a GEDCOM file using the supplied options.
// It is the underlying implementation for Export and ExportWithProgress.
func (exp *Exporter) ExportWithOptions(ctx context.Context, w io.Writer, opts ExportOptions) (*ExportResult, error) {
	onProgress := opts.OnProgress
	result := &ExportResult{}

	// Helper to report progress (no-op if onProgress is nil)
	reportProgress := func(phase string, current, total int, overallPct float64) error {
		if onProgress != nil {
			return onProgress(ExportProgress{
				Phase:      phase,
				Current:    current,
				Total:      total,
				Percentage: overallPct,
			})
		}
		return nil
	}

	// Get all persons
	persons, err := repository.ListAll(ctx, 1000, exp.readStore.ListPersons)
	if err != nil {
		return nil, fmt.Errorf("failed to list persons: %w", err)
	}

	// Get all families
	families, err := repository.ListAll(ctx, 1000, exp.readStore.ListFamilies)
	if err != nil {
		return nil, fmt.Errorf("failed to list families: %w", err)
	}

	children, err := exp.readStore.ListAllFamilyChildren(ctx, domain.MainBranchID)
	if err != nil {
		return nil, fmt.Errorf("failed to list family children: %w", err)
	}
	// Placeholders fill the slots of family members the principal may not
	// see: each is written as an INDI with the name "Living", its sex and
	// its family links.
	persons, err = repository.WithFamilyMembers(ctx, exp.readStore, persons, families, children)
	if err != nil {
		return nil, err
	}

	// Get all sources
	sources, err := repository.ListAll(ctx, 1000, exp.readStore.ListSources)
	if err != nil {
		return nil, fmt.Errorf("failed to list sources: %w", err)
	}

	// Get notes and submitters counts for progress calculation
	notes, err := repository.ListAll(ctx, 1000, exp.readStore.ListNotes)
	if err != nil {
		return nil, fmt.Errorf("failed to list notes: %w", err)
	}

	submitters, err := repository.ListAll(ctx, 1000, exp.readStore.ListSubmitters)
	if err != nil {
		return nil, fmt.Errorf("failed to list submitters: %w", err)
	}

	repositories, err := repository.ListAll(ctx, 1000, exp.readStore.ListRepositories)
	if err != nil {
		return nil, fmt.Errorf("failed to list repositories: %w", err)
	}

	externalIDs, err := loadExternalIDs(ctx, exp.readStore)
	if err != nil {
		return nil, err
	}
	places, err := loadExportPlaces(ctx, exp.readStore)
	if err != nil {
		return nil, err
	}

	// Calculate total items for progress tracking
	// Weight persons more heavily since they have the most processing
	totalItems := len(sources) + len(persons)*2 + len(families) + len(notes) + len(submitters) + len(repositories) + 1 // +1 for encoding
	processedItems := 0

	// Create XREF mappings (UUID -> @Xn@)
	personXrefs := make(map[uuid.UUID]string)
	familyXrefs := make(map[uuid.UUID]string)
	sourceXrefs := make(map[uuid.UUID]string)
	repositoryXrefs := make(map[uuid.UUID]string)
	noteXrefs := make(map[uuid.UUID]string)

	// Sort persons by ID for stable output
	sort.Slice(persons, func(i, j int) bool {
		return persons[i].ID.String() < persons[j].ID.String()
	})
	// Sort submitters by ID for stable output
	sort.Slice(submitters, func(i, j int) bool {
		return submitters[i].ID.String() < submitters[j].ID.String()
	})

	// Every stored xref is reserved before any is generated, so a generated
	// xref never duplicates another record's stored one.
	var storedXrefs []string
	for _, p := range persons {
		storedXrefs = append(storedXrefs, p.GedcomXref)
	}
	for _, f := range families {
		storedXrefs = append(storedXrefs, f.GedcomXref)
	}
	for _, s := range sources {
		storedXrefs = append(storedXrefs, s.GedcomXref)
	}
	for _, r := range repositories {
		storedXrefs = append(storedXrefs, r.GedcomXref)
	}
	for _, n := range notes {
		storedXrefs = append(storedXrefs, n.GedcomXref)
	}
	for _, s := range submitters {
		storedXrefs = append(storedXrefs, s.GedcomXref)
	}
	xrefs := newXrefAllocator(storedXrefs)

	// A person or family keeps the xref it was imported under; one made in
	// the app gets an xref derived from its ID, so adding or removing a
	// record never renumbers another (#1849).
	for _, p := range persons {
		personXrefs[p.ID] = xrefs.assignStable(p.GedcomXref, "I", p.ID)
	}

	// Sort families by ID for stable output
	sort.Slice(families, func(i, j int) bool {
		return families[i].ID.String() < families[j].ID.String()
	})
	for _, f := range families {
		familyXrefs[f.ID] = xrefs.assignStable(f.GedcomXref, "F", f.ID)
	}

	// Sort sources by ID for stable output
	sort.Slice(sources, func(i, j int) bool {
		return sources[i].ID.String() < sources[j].ID.String()
	})
	for i, s := range sources {
		// Use GedcomXref if available (for round-trip), otherwise generate
		sourceXrefs[s.ID] = xrefs.assign(s.GedcomXref, "S", i+1)
	}

	// Sort repositories by ID for stable output and assign xrefs.
	sort.Slice(repositories, func(i, j int) bool {
		return repositories[i].ID.String() < repositories[j].ID.String()
	})
	// repoNameToXref lets sources that reference a repository by name be linked
	// to the standalone REPO record via a SOUR.REPO cross-reference. repoIDToXref
	// is the authoritative ID-based map, preferred over name matching (issue #525).
	repoNameToXref := make(map[string]string)
	repoIDToXref := make(map[uuid.UUID]string)
	// A SOUR.REPO pointer kept in RepositoryName and a NOTE pointer kept in
	// Notes name their record by its raw stored xref; each resolves against
	// records of its own type only (#1228).
	repoPointers := newPointerTargets("REPO", &result.Warnings)
	for i, r := range repositories {
		// Use GedcomXref if available (for round-trip), otherwise generate.
		repositoryXrefs[r.ID] = xrefs.assign(r.GedcomXref, "R", i+1)
		repoIDToXref[r.ID] = repositoryXrefs[r.ID]
		repoPointers.add(r.GedcomXref, repositoryXrefs[r.ID])
		if r.Name != "" {
			repoNameToXref[r.Name] = repositoryXrefs[r.ID]
		}
	}

	// Sort notes by ID for stable output. Their xrefs are assigned before any
	// record is built so that every NOTE pointer can be resolved.
	sort.Slice(notes, func(i, j int) bool {
		return notes[i].ID.String() < notes[j].ID.String()
	})
	notePointers := newPointerTargets("NOTE", &result.Warnings)
	for i, n := range notes {
		// Use GedcomXref if available (for round-trip), otherwise generate
		noteXrefs[n.ID] = xrefs.assign(n.GedcomXref, "N", i+1)
		notePointers.add(n.GedcomXref, noteXrefs[n.ID])
	}

	// Each media item is written as an OBJE record linked from its owner. Its
	// xref is generated: an import makes one item per owner of an OBJE record,
	// so several items can share a stored xref (#1435). Those items share a
	// group, and the ones that would still write the same record are written
	// as that one record linked from each owner, so a re-import keeps them a
	// group (#1478). An owner holding two such items, as a person merge can
	// leave, links that record once in each place (#1507). An item's crop is
	// written on its owner's first link, which makes the export GEDCOM 7.0,
	// and so are the title and notes that set it apart from the other items
	// of its record (shareMediaText), as an import gives each item its first
	// link's (#1584). A shared note whose text an import copied into an item's
	// description is written as a pointer to the note (mediaNoteIndex, #1901).
	// An item is linked in each of its places: on its owner's record, or under
	// the event, attribute or citation an import found the link under
	// (placedMedia, #1753, #1973), and its links are numbered when an import
	// would read them in another order (numberLinks, #2032). A person's profile photo is marked _PRIM Y on its first link, and no other
	// link is (#1871), and is linked first on the person (ownedMedia, #1924).
	media, err := ownedMedia(ctx, exp.readStore, persons, families, sources)
	if err != nil {
		return nil, err
	}
	mediaLinks := make(map[uuid.UUID][]*gedcom.MediaLink)
	type recordSlot struct {
		xref string
		slot mediaSlot
	}
	linked := make(map[recordSlot]bool)
	placed := newPlacedMedia()
	mediaRecords := make([]*gedcom.Record, 0, len(media))
	groupRecords := make(map[uuid.UUID][]*gedcom.Record)
	recordItems := make(map[*gedcom.Record][]linkedMedia)
	itemRecords := make(map[uuid.UUID]string) // each item's OBJE xref
	profilePhotos := make(map[uuid.UUID]bool) // the item each person's link marks _PRIM Y (#1871)
	for _, m := range repository.OneProfilePhotoEach(media) {
		profilePhotos[m.ID] = true
	}
	for _, m := range media {
		obj := toGedcomMediaObject(m)
		rec := matchingGroupRecord(groupRecords, m.GroupID, obj)
		if rec == nil {
			rec = &gedcom.Record{
				XRef:   xrefs.assign("", "O", len(mediaRecords)+1),
				Type:   gedcom.RecordTypeMedia,
				Entity: obj,
			}
			mediaRecords = append(mediaRecords, rec)
			if m.GroupID != nil {
				groupRecords[*m.GroupID] = append(groupRecords[*m.GroupID], rec)
			}
		}
		itemRecords[m.ID] = rec.XRef
		for i, place := range m.Places() {
			slot, below := placeSlot(m.EntityID, place)
			key := recordSlot{rec.XRef, slot}
			if linked[key] {
				continue
			}
			linked[key] = true
			link := &gedcom.MediaLink{MediaXRef: rec.XRef}
			if i == 0 {
				link.Crop = mediaCrop(m)
				if profilePhotos[m.ID] {
					link.Tags = []*gedcom.Tag{{Level: 1, Tag: profilePhotoTag, Value: "Y"}}
				}
				recordItems[rec] = append(recordItems[rec], linkedMedia{m, link})
			}
			placed.order[m.EntityID] = append(placed.order[m.EntityID], link)
			placed.items[link] = m.ID
			if below {
				placed.add(slot, link)
			} else {
				mediaLinks[m.EntityID] = append(mediaLinks[m.EntityID], link)
			}
		}
	}
	// Each person tagged in a photo links its record, after the person's
	// other links, with the tag's box as CROP (ADR-015 §3). A 5.5 or 5.5.1
	// export, which has no CROP, writes the link without it. A person who
	// owns an item of the record first placed under an event or citation is
	// linked there, after that place's link (#2030, #2034).
	boxes := opts.TargetVersion == "" || opts.TargetVersion == gedcom.Version70
	tagged, err := exp.mediaTagLinks(ctx, media, itemRecords, personXrefs, boxes, placed)
	if err != nil {
		return nil, err
	}
	result.Warnings = append(result.Warnings, tagged.warnings()...)
	noteIndex := newMediaNoteIndex(notes, noteXrefs, opts.TargetVersion == "" || opts.TargetVersion == gedcom.Version70)
	taggedPeople := tagged.people()
	for _, rec := range mediaRecords {
		items := recordItems[rec]
		nonOwnerTagged := slices.ContainsFunc(taggedPeople[rec.XRef], func(person uuid.UUID) bool {
			return !slices.ContainsFunc(items, func(it linkedMedia) bool { return it.item.EntityID == person })
		})
		shareMediaText(rec, items, noteIndex, nonOwnerTagged)
	}

	// Build GEDCOM document. Encoding is left unset: the encoder declares
	// CHAR UTF-8 for every 5.x output, and 7.0 has no CHAR (#1983).
	doc := &gedcom.Document{
		Header: &gedcom.Header{
			Version:      gedcom.Version55,
			SourceSystem: "MyFamily",
		},
		Records: make([]*gedcom.Record, 0),
	}

	// Add source records
	for i, s := range sources {
		xref := sourceXrefs[s.ID]
		s.Notes = notePointers.remapNotes(s.Notes, noteJoin, "SOUR "+xref)
		s.RepositoryName = repoPointers.remap(s.RepositoryName, noteJoin)
		src := toGedcomSource(s, repoIDToXref, repoNameToXref)
		src.ExternalIDs = externalIDs.sources[s.ID]
		src.Media = placed.withLeftover(mediaLinks[s.ID], s.ID)
		doc.Records = append(doc.Records, &gedcom.Record{
			XRef:   xref,
			Type:   gedcom.RecordTypeSource,
			Entity: src, // Encoder converts Entity -> Tags automatically
		})
		result.SourcesExported++
		processedItems++

		// Report progress every 10 items or at the end
		if i%10 == 0 || i == len(sources)-1 {
			pct := float64(processedItems) / float64(totalItems) * 100
			if err := reportProgress("sources", i+1, len(sources), pct); err != nil {
				return result, err
			}
		}
	}

	// A child link's NOTEs are written under the child's FAMC (#1977).
	for i, c := range children {
		children[i].Notes = notePointers.remapNotes(c.Notes, noteJoin, "INDI "+personXrefs[c.PersonID])
	}
	childLinks := childFamilyLinks(children, familyXrefs)
	spouseFamilies := spouseLinks(families, familyXrefs)

	// Add individual records
	for i, p := range persons {
		xref := personXrefs[p.ID]
		// Fetch citations for this person's events
		birthCitations, _ := exp.readStore.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactPersonBirth, p.ID)
		deathCitations, _ := exp.readStore.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactPersonDeath, p.ID)
		nameCitations, _ := exp.readStore.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactPersonName, p.ID)

		// Fetch this person's names, their NOTE pointers remapped like the person's
		names, _ := exp.readStore.GetPersonNames(ctx, domain.MainBranchID, p.ID)
		for j := range names {
			names[j].Notes = notePointers.remapNotes(names[j].Notes, noteJoin, "INDI "+xref)
		}

		// Fetch events and attributes for this person
		events, _ := exp.readStore.ListEventsForPerson(ctx, domain.MainBranchID, p.ID)
		notePointers.remapEvents(events, "INDI "+xref)
		attributes, _ := exp.readStore.ListAttributesForPerson(ctx, domain.MainBranchID, p.ID)
		for j := range attributes {
			attributes[j].Notes = notePointers.remapNotes(attributes[j].Notes, noteJoin, "INDI "+xref)
		}
		result.EventsExported += len(events)
		result.AttributesExported += len(attributes)

		// Fetch associations for this person (where this person is the PersonID)
		allAssocs, _ := exp.readStore.ListAssociationsForPerson(ctx, domain.MainBranchID, p.ID)
		// Filter to only associations where this person is the PersonID (the one who has the association)
		var associations []repository.AssociationReadModel
		for _, a := range allAssocs {
			if a.PersonID == p.ID {
				a.Notes = notePointers.remapNotes(a.Notes, associationNoteJoin, "INDI "+xref)
				associations = append(associations, a)
			}
		}
		assocCitations, _ := exp.readStore.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactPersonAssociation, p.ID)
		assocs := newEventAssociations(p.ID, associations, assocCitations, personXrefs, sourceXrefs, externalIDs.citationAPIDs, placed)

		// Fetch LDS ordinances for this person
		ldsOrdinances, _ := exp.readStore.ListLDSOrdinancesForPerson(ctx, p.ID)
		result.LDSOrdinancesExported += len(ldsOrdinances)
		notePointers.remapOrdinances(ldsOrdinances, "INDI "+xref)

		p.Notes = notePointers.remapNotes(p.Notes, noteJoin, "INDI "+xref)
		p.BirthNotes = notePointers.remapNotes(p.BirthNotes, noteJoin, "INDI "+xref)
		p.DeathNotes = notePointers.remapNotes(p.DeathNotes, noteJoin, "INDI "+xref)
		indi := toGedcomIndividual(p, names, sourceXrefs, nameCitations, birthCitations, deathCitations, events, attributes, assocs, externalIDs.citationAPIDs, placed, exp.readStore, ctx)
		indi.LDSOrdinances = toGedcomIndividualLDSOrdinances(ldsOrdinances, familyXrefs)
		// The citations of the person as a whole (#1581)
		generalCitations, _ := exp.readStore.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactPersonGeneral, p.ID)
		indi.SourceCitations = toGedcomSourceCitations(generalCitations, sourceXrefs, externalIDs.citationAPIDs, placed)
		indi.ExternalIDs = externalIDs.persons[p.ID]
		indi.RefNumbers, indi.UIDs = toGedcomRefNumbers(p.ReferenceNumbers), p.UIDs
		indi.Tags = extensionTags(p.GedcomExtensions, "") // written after the typed fields (#1858)
		indi.ChildInFamilies = childLinks[p.ID]
		indi.SpouseInFamilies = spouseFamilies[p.ID]
		// After toGedcomIndividual and the record's citations, which take the
		// links they write in place.
		indi.Media = append(placed.withLeftover(mediaLinks[p.ID], p.ID), tagged.links[p.ID]...)
		placed.numberLinks(p.ID, individualMediaLinks(indi))
		result.AssociationsExported += len(individualAssociations(indi))
		citations := individualCitations(indi)
		notePointers.remapCitations(citations, "INDI "+xref)
		result.CitationsExported += len(citations)
		doc.Records = append(doc.Records, &gedcom.Record{
			XRef:   xref,
			Type:   gedcom.RecordTypeIndividual,
			Entity: indi, // Encoder converts Entity -> Tags automatically
		})
		result.PersonsExported++
		processedItems += 2 // Persons count double due to extra processing

		// Report progress every 10 items or at the end
		if i%10 == 0 || i == len(persons)-1 {
			pct := float64(processedItems) / float64(totalItems) * 100
			if err := reportProgress("persons", i+1, len(persons), pct); err != nil {
				return result, err
			}
		}
	}

	// Add family records
	for i, f := range families {
		xref := familyXrefs[f.ID]
		children, _ := exp.readStore.GetFamilyChildren(ctx, domain.MainBranchID, f.ID)
		marriageCitations, _ := exp.readStore.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactFamilyMarriage, f.ID)

		// Fetch events for this family
		familyEvents, _ := exp.readStore.ListEventsForFamily(ctx, domain.MainBranchID, f.ID)
		notePointers.remapEvents(familyEvents, "FAM "+xref)
		f.MarriageNotes = notePointers.remapNotes(f.MarriageNotes, noteJoin, "FAM "+xref)
		f.Notes = notePointers.remapNotes(f.Notes, noteJoin, "FAM "+xref)
		result.EventsExported += len(familyEvents)

		// Fetch LDS ordinances for this family
		familyLDSOrdinances, _ := exp.readStore.ListLDSOrdinancesForFamily(ctx, f.ID)
		result.LDSOrdinancesExported += len(familyLDSOrdinances)
		notePointers.remapOrdinances(familyLDSOrdinances, "FAM "+xref)

		// The associations of the family (#2330) and under its events (#1981)
		familyAssocs, _ := exp.readStore.ListAssociationsForFamily(ctx, domain.MainBranchID, f.ID)
		for j := range familyAssocs {
			familyAssocs[j].Notes = notePointers.remapNotes(familyAssocs[j].Notes, associationNoteJoin, "FAM "+xref)
		}
		assocCitations, _ := exp.readStore.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactFamilyAssociation, f.ID)
		assocs := newEventAssociations(f.ID, familyAssocs, assocCitations, personXrefs, sourceXrefs, externalIDs.citationAPIDs, placed)

		fam := toGedcomFamily(f, personXrefs, sourceXrefs, children, marriageCitations, familyEvents, familyLDSOrdinances, assocs, externalIDs.citationAPIDs, placed, exp.readStore, ctx)
		// The citations of the family as a whole (#1581)
		generalCitations, _ := exp.readStore.GetCitationsForFact(ctx, domain.MainBranchID, domain.FactFamilyGeneral, f.ID)
		fam.SourceCitations = toGedcomSourceCitations(generalCitations, sourceXrefs, externalIDs.citationAPIDs, placed)
		fam.ExternalIDs = externalIDs.families[f.ID]
		fam.RefNumbers, fam.UIDs = toGedcomRefNumbers(f.ReferenceNumbers), f.UIDs
		fam.Tags = extensionTags(f.GedcomExtensions, "") // written after the typed fields (#1858)
		// After toGedcomFamily and the record's citations, which take the
		// links they write in place.
		fam.Media = placed.withLeftover(mediaLinks[f.ID], f.ID)
		placed.numberLinks(f.ID, familyMediaLinks(fam))
		result.AssociationsExported += len(familyAssociations(fam))
		citations := familyCitations(fam)
		notePointers.remapCitations(citations, "FAM "+xref)
		result.CitationsExported += len(citations)
		doc.Records = append(doc.Records, &gedcom.Record{
			XRef:   xref,
			Type:   gedcom.RecordTypeFamily,
			Entity: fam, // Encoder converts Entity -> Tags automatically
		})
		result.FamiliesExported++
		processedItems++

		// Report progress every 10 items or at the end
		if i%10 == 0 || i == len(families)-1 {
			pct := float64(processedItems) / float64(totalItems) * 100
			if err := reportProgress("families", i+1, len(families), pct); err != nil {
				return result, err
			}
		}
	}

	for i, n := range notes {
		xref := noteXrefs[n.ID]

		// Notes carrying GEDCOM 7.0 metadata (MIME, language, or translations)
		// round-trip as SNOTE records; plain notes stay as NOTE records for
		// GEDCOM 5.5.1 compatibility, and become SNOTE records in a 7.0
		// export (shareNoteRecords).
		doc.Records = append(doc.Records, toGedcomNoteRecord(xref, n))
		result.NotesExported++
		processedItems++

		// Report progress every 10 items or at the end
		if i%10 == 0 || i == len(notes)-1 {
			pct := float64(processedItems) / float64(totalItems) * 100
			if err := reportProgress("notes", i+1, len(notes), pct); err != nil {
				return result, err
			}
		}
	}

	for i, s := range submitters {
		// Use GedcomXref if available (for round-trip), otherwise generate
		xref := xrefs.assign(s.GedcomXref, "U", i+1)

		subm := toGedcomSubmitter(s)
		doc.Records = append(doc.Records, &gedcom.Record{
			XRef:   xref,
			Type:   gedcom.RecordTypeSubmitter,
			Entity: subm,
		})
		result.SubmittersExported++
		processedItems++

		// Report progress every 10 items or at the end
		if i%10 == 0 || i == len(submitters)-1 {
			pct := float64(processedItems) / float64(totalItems) * 100
			if err := reportProgress("submitters", i+1, len(submitters), pct); err != nil {
				return result, err
			}
		}
	}

	// Add repository records (REPO). Standalone records that sources reference
	// via SOUR.REPO cross-references.
	for i, r := range repositories {
		xref := repositoryXrefs[r.ID]
		r.Notes = notePointers.remapNotes(r.Notes, noteJoin, "REPO "+xref)
		repo := toGedcomRepository(r)
		repo.ExternalIDs = externalIDs.repositories[r.ID]
		doc.Records = append(doc.Records, &gedcom.Record{
			XRef:   xref,
			Type:   gedcom.RecordTypeRepository,
			Entity: repo,
		})
		result.RepositoriesExported++
		processedItems++

		// Report progress every 10 items or at the end
		if i%10 == 0 || i == len(repositories)-1 {
			pct := float64(processedItems) / float64(totalItems) * 100
			if err := reportProgress("repositories", i+1, len(repositories), pct); err != nil {
				return result, err
			}
		}
	}

	doc.Records = append(doc.Records, mediaRecords...)
	result.MediaExported = len(mediaRecords)
	places.addTo(doc)

	// Resolve the target GEDCOM version. An explicit caller choice always wins.
	// Otherwise default to 5.5 and upgrade to 7.0 if the document uses any
	// 7.0-only structures. The library's RequiresGEDCOM7 inspects the whole
	// document — negated events (NO), EXID, SNOTE, SCHMA, TRAN, association
	// PHRASE, media CROP, SDATE, CREA — so such documents are emitted as 7.0
	// instead of silently lossy 5.5.1 (issue #539). A FamilySearch EXID on a
	// person does not count: the downgrade path writes it as _FSFTID, so
	// FamilySearch trees keep defaulting to 5.5 (#1175).
	targetVersion := opts.TargetVersion
	if targetVersion == "" {
		targetVersion = gedcom.Version55
		if requiresGEDCOM7(doc) {
			targetVersion = gedcom.Version70
		}
	}
	result.Version = targetVersion
	result.SourceVersion = targetVersion
	if targetVersion == gedcom.Version70 {
		typeMediaRestrictions(doc)
	} else {
		pedigrees551(doc)
	}

	// Report encoding phase
	if err := reportProgress("encoding", 0, 1, 99.0); err != nil {
		return result, err
	}

	// Use a counting writer to track bytes written
	cw := &countingWriter{w: w}

	if (doc.RequiresGEDCOM7() || hasVoidAssociate(doc)) && targetVersion != gedcom.Version70 {
		// Downgrade path (issue #189, Option B): the caller forced a version that
		// cannot represent the document's 7.0-only structures. Transform the
		// document via the converter so the emitted file is internally consistent
		// and report exactly what is dropped — rather than emitting a document
		// mislabeled as 5.5.x that still contains 7.0 structures.
		//
		// The converter operates on parsed tags, which the exporter's
		// entity-based document does not carry, so materialize it first by
		// encoding at 7.0 (lossless) and re-parsing.
		converted, report, err := exp.encodeDowngraded(cw, doc, targetVersion)
		if err != nil {
			return result, err
		}
		result.SourceVersion = report.SourceVersion
		result.DataLoss = toDataLossDetails(report)
		// What the downgrade dropped is not in the output (#2000).
		result.AssociationsExported = countRecordTags(converted, "ASSO")
		result.CitationsExported = countRecordTags(converted, "SOUR")
	} else {
		if targetVersion == gedcom.Version70 {
			upcasePedigrees(doc)
			typeNames(doc, targetVersion)
			shareNoteRecords(doc)
			if err := dates70(ctx, doc); err != nil {
				return result, err
			}
			declared, err := exp.readStore.ListGedcomSchemaTags(ctx)
			if err != nil {
				return result, fmt.Errorf("failed to list GEDCOM schema tags: %w", err)
			}
			if err := encodeWithSchema(cw, doc, declared); err != nil {
				return result, err
			}
		} else if err := encoder.EncodeWithOptions(cw, doc, encodeOptions(targetVersion)); err != nil {
			return result, fmt.Errorf("failed to write GEDCOM: %w", err)
		}
	}

	if tagged.boxesLeftOut > 0 {
		result.SourceVersion = gedcom.Version70
		result.DataLoss = append(result.DataLoss, DataLossDetail{
			Feature: "Photo tag boxes (CROP)",
			Reason: fmt.Sprintf("GEDCOM %s has no CROP: %d %s left out; each tagged person still links the photo",
				targetVersion, tagged.boxesLeftOut, plural(tagged.boxesLeftOut, "box", "boxes")),
		})
	}

	result.BytesWritten = cw.count

	// Report completion
	if err := reportProgress("complete", 1, 1, 100.0); err != nil {
		return result, err
	}

	return result, nil
}

// childPedigrees is the PEDI value of each non-biological child relationship,
// the one childPedigreeType reads back: 5.5.1's form, except "other", which
// only GEDCOM 7.0 has (pedigrees551 leaves it out of a 5.5.1 export).
var childPedigrees = map[domain.ChildRelationType]string{
	domain.ChildAdopted: "adopted",
	domain.ChildFoster:  "foster",
	domain.ChildOther:   "other",
}

// ChildPedigree returns the PEDI value of a child relationship: empty for a
// biological one, which gedcom-go reads as birth.
func ChildPedigree(rel domain.ChildRelationType) string {
	return childPedigrees[rel]
}

// pedigreeOther is childPedigrees' value for domain.ChildOther.
const pedigreeOther = "other"

// childFamilyLinks returns, per person, a FAMC link for each exported family
// the person is a child of, in family xref order. GEDCOM 5.5.1 links children
// in both directions, so each CHIL has a FAMC pointing back (#1374). PEDI is
// set for a child that is not biological, and for a biological one with a
// PHRASE, as "birth", since a PHRASE goes under a PEDI; without it an imported
// adopted child came back biological (#622). The link's NOTEs go under the
// FAMC (#1977).
func childFamilyLinks(children []repository.FamilyChildReadModel, familyXrefs map[uuid.UUID]string) map[uuid.UUID][]gedcom.FamilyLink {
	links := map[uuid.UUID][]gedcom.FamilyLink{}
	for _, c := range children {
		xref := familyXrefs[c.FamilyID]
		if xref == "" {
			continue
		}
		link := gedcom.FamilyLink{FamilyXRef: xref, Pedigree: ChildPedigree(c.RelationshipType), PedigreePhrase: c.PedigreePhrase}
		if link.Pedigree == "" && link.PedigreePhrase != "" {
			link.Pedigree = "birth"
		}
		link.NoteXRefs, link.InlineNotes = splitNotes(c.Notes)
		links[c.PersonID] = append(links[c.PersonID], link)
	}
	for _, l := range links {
		sort.Slice(l, func(i, j int) bool { return l[i].FamilyXRef < l[j].FamilyXRef })
	}
	return links
}

// spouseLinks returns, per person, a FAMS link for each family the person is
// a partner in, in family record order. GEDCOM 5.5.1 links spouses in both
// directions, so each HUSB/WIFE has a FAMS pointing back (#1357). families
// are the exported family records; a family without an xref gets no link.
func spouseLinks(families []repository.FamilyReadModel, familyXrefs map[uuid.UUID]string) map[uuid.UUID][]gedcom.FamilyLink {
	links := map[uuid.UUID][]gedcom.FamilyLink{}
	for _, f := range families {
		xref := familyXrefs[f.ID]
		if xref == "" {
			continue
		}
		var linked uuid.UUID
		for _, partner := range []*uuid.UUID{f.Partner1ID, f.Partner2ID} {
			if partner == nil || *partner == linked {
				continue
			}
			links[*partner] = append(links[*partner], gedcom.FamilyLink{FamilyXRef: xref})
			linked = *partner
		}
	}
	return links
}

// pedigrees551 fits each FAMC's PEDI to GEDCOM 5.5.x, which has neither the
// value OTHER nor a PHRASE (#1977): a PEDI "other" is left out, so the child
// reads back biological, and every PHRASE is dropped. Without this a PHRASE
// would force the downgrade path (RequiresGEDCOM7) and "other" would be
// written as a value 5.5.1 does not define.
func pedigrees551(doc *gedcom.Document) {
	for _, rec := range doc.Records {
		if indi, ok := rec.GetIndividual(); ok {
			for i := range indi.ChildInFamilies {
				link := &indi.ChildInFamilies[i]
				if link.Pedigree == pedigreeOther {
					link.Pedigree = ""
				}
				link.PedigreePhrase = ""
			}
		}
	}
}

// upcasePedigrees writes each FAMC's PEDI in GEDCOM 7.0's upper-case
// enumeration form ("ADOPTED" rather than 5.5.1's "adopted").
func upcasePedigrees(doc *gedcom.Document) {
	for _, rec := range doc.Records {
		if indi, ok := rec.GetIndividual(); ok {
			for i := range indi.ChildInFamilies {
				indi.ChildInFamilies[i].Pedigree = strings.ToUpper(indi.ChildInFamilies[i].Pedigree)
			}
		}
	}
}

// factDate is the date of an exported event, attribute or LDS ordinance: its
// DATE value, and the parsed form whose Phrase the encoder writes as the
// DATE's PHRASE.
type factDate struct {
	value  *string
	parsed **gedcom.Date
}

// factDates returns the dates of doc's events, attributes and LDS ordinances.
func factDates(doc *gedcom.Document) []factDate {
	var dates []factDate
	for _, rec := range doc.Records {
		var events []*gedcom.Event
		var attrs []*gedcom.Attribute
		var ords []*gedcom.LDSOrdinance
		if indi, ok := rec.GetIndividual(); ok {
			events, attrs, ords = indi.Events, indi.Attributes, indi.LDSOrdinances
		} else if fam, ok := rec.GetFamily(); ok {
			events, attrs, ords = fam.Events, fam.Attributes, fam.LDSOrdinances
		}
		for _, ev := range events {
			dates = append(dates, factDate{&ev.Date, &ev.ParsedDate})
		}
		for _, at := range attrs {
			dates = append(dates, factDate{&at.Date, &at.ParsedDate})
		}
		for _, o := range ords {
			dates = append(dates, factDate{&o.Date, &o.ParsedDate})
		}
	}
	return dates
}

// dates70 writes each fact date held in a form only GEDCOM 5.5 has as 7.0
// does (#1906):
//   - 7.0 has neither INT nor a parenthesized date value, so "INT 1750 (about
//     seventeen fifty)" becomes the DATE value "1750" with the PHRASE "about
//     seventeen fifty" beneath it, "BET 1890 AND 1950 (Est. 1890-1950)" the
//     DATE value "BET 1890 AND 1950" with the PHRASE "Est. 1890-1950" (#1978),
//     and "(unknown)" an empty DATE with the PHRASE "unknown" (#1851);
//   - a dual year becomes its New Style year with the date as written as the
//     PHRASE (dualDate);
//   - gedcom-go's converter maps the rest: calendar escapes ("@#DJULIAN@ 1700"
//     is "JULIAN 1700"), B.C. epochs ("44 BC" is "44 BCE"), lower case and
//     leading zeros.
//
// Import reads each result back as the same date (importedDate), except a
// dual year, which reads back as a date interpreted from its PHRASE.
func dates70(ctx context.Context, doc *gedcom.Document) error {
	var dates []factDate
	var events []*gedcom.Event
	for _, d := range factDates(doc) {
		phraseDate(d.value, d.parsed)
		dualDate(d.value, d.parsed)
		// What is left of a phrase is blank ("()"), which stays as written.
		if value := strings.TrimSpace(*d.value); value != "" && !strings.HasPrefix(value, "(") {
			dates = append(dates, d)
			events = append(events, &gedcom.Event{Type: gedcom.EventBirth, Date: *d.value, ParsedDate: *d.parsed})
		}
	}
	if len(events) == 0 {
		return nil
	}

	// The converter takes a whole document, and would change more of doc than
	// its dates, so it is given one that holds only the dates.
	scratch := &gedcom.Document{
		Header: &gedcom.Header{Version: gedcom.Version551},
		Records: []*gedcom.Record{{
			XRef: "@I1@", Type: gedcom.RecordTypeIndividual,
			Entity: &gedcom.Individual{XRef: "@I1@", Events: events},
		}},
	}
	converted, _, err := converter.ConvertWithOptions(scratch, gedcom.Version70, &converter.ConvertOptions{Context: ctx})
	if err != nil {
		return fmt.Errorf("failed to convert dates to GEDCOM 7.0: %w", err)
	}
	indi := converted.GetIndividual("@I1@")
	if indi == nil || len(indi.Events) != len(dates) {
		return errors.New("failed to convert dates to GEDCOM 7.0: the converter changed the number of dates")
	}
	for i, d := range dates {
		*d.value, *d.parsed = indi.Events[i].Date, indi.Events[i].ParsedDate
	}
	return nil
}

// dualDate rewrites a value with a dual year ("11 FEB 1731/32"), which 7.0 has
// no form for, in place, with parsed carrying the date as written as its
// phrase, followed by any phrase the date already had: "11 FEB 1731/32 (Old
// Style)". gedcom-go's converter leaves a dual year as written, since the
// choice of a 7.0 form is the caller's (cacack/gedcom-go#1178).
//
// The value becomes the date in New Style (newStyleYear): "11 FEB 1732", but
// "1 APR 1700" for "1 APR 1700/01". Where the two years are not consecutive
// ("1850/60") the slash is not a dual year and the year meant is unknown, so
// the value is left empty with only the phrase. A value without a dual year is
// left alone. It runs after phraseDate, so value holds no phrase itself.
func dualDate(date *string, parsed **gedcom.Date) {
	written, err := gedcom.ParseDate(*date)
	if err != nil || written.DualYear == 0 && (written.EndDate == nil || written.EndDate.DualYear == 0) {
		return
	}
	phrase := strings.TrimSpace(*date)
	if *parsed != nil && (*parsed).Phrase != "" {
		phrase += " (" + (*parsed).Phrase + ")"
	}

	gd := domain.ParseGenDate(*date)
	if gd.Qualifier == domain.DateInt {
		gd.Qualifier = domain.DateExact // 7.0 has no INT
	}
	known := newStyleYear(written, gd.Year)
	if written.EndDate != nil {
		known = newStyleYear(written.EndDate, gd.Year2) && known
	}
	if known {
		value := gd.Format()
		if p, err := gedcom.ParseDate(value); err == nil {
			p.Phrase = phrase
			*date, *parsed = value, p
			return
		}
	}
	*date, *parsed = "", &gedcom.Date{Calendar: gedcom.CalendarGregorian, IsPhrase: true, Phrase: phrase}
}

// newStyleYear corrects year, the later year of the dual date d as the domain
// reads it, to the year d falls in when years start on 1 January: d's first
// year from 25 March on. A date that does not say which side of 25 March it
// falls on keeps the later year. It reports whether d's years are consecutive;
// a d without a dual year is left alone.
func newStyleYear(d *gedcom.Date, year *int) bool {
	if d.DualYear == 0 {
		return true
	}
	first, following := d.Year, d.Year+1
	if d.IsBC {
		first, following = -d.Year, d.Year-1
	}
	if year == nil || d.DualYear != following {
		return false
	}
	oldNewYear := d.Calendar == gedcom.CalendarGregorian || d.Calendar == gedcom.CalendarJulian
	if oldNewYear && (d.Month > 3 || d.Month == 3 && d.Day >= 25) {
		*year = first
	}
	return true
}

// phraseDate rewrites one value with a trailing phrase, "INT <date>
// (<phrase>)" or "<date> (<phrase>)", in place as <date> with parsed carrying
// <phrase>, and one "(<phrase>)" value as an empty value with parsed carrying
// <phrase>; any other value, including a blank phrase "()", which as a PHRASE
// would leave no DATE line, is left alone.
func phraseDate(date *string, parsed **gedcom.Date) {
	raw := strings.TrimSpace(*date)
	if p, err := gedcom.ParseDate(raw); err == nil && p.IsPhrase && strings.TrimSpace(p.Phrase) != "" {
		*date = ""
		*parsed = &gedcom.Date{Calendar: gedcom.CalendarGregorian, Phrase: p.Phrase, IsPhrase: true}
		return
	}
	gd := domain.ParseGenDate(raw)
	if gd.InterpretedFrom == "" || gd.Year == nil {
		return
	}
	value, _, _ := strings.Cut(raw, "(")
	if strings.HasPrefix(strings.ToUpper(value), "INT ") {
		value = value[len("INT "):]
	}
	*date = strings.TrimSpace(value)
	p, err := gedcom.ParseDate(*date)
	if err != nil {
		p = &gedcom.Date{Original: *date}
	}
	p.Phrase = gd.InterpretedFrom
	*parsed = p
}

// shareNoteRecords turns each plain NOTE record into an SNOTE record with the
// same xref, text and extension tags (its _RESN). GEDCOM 7.0 has no NOTE record, and its NOTE takes text,
// so a pointer left as "NOTE @N1@" is read as the text "@N1@" (#622). The
// encoder writes a 7.0 pointer to an SNOTE record as SNOTE.
func shareNoteRecords(doc *gedcom.Document) {
	for _, rec := range doc.Records {
		if note, ok := rec.Entity.(*gedcom.Note); ok && rec.Type == gedcom.RecordTypeNote {
			rec.Type = gedcom.RecordTypeSharedNote
			rec.Entity = &gedcom.SharedNote{XRef: rec.XRef, Text: note.Text, Tags: note.Tags}
		}
	}
}

// exportExternalIDs is every main-branch external identifier the export
// writes, keyed by the ID of the record that owns it. Export reads each kind
// once, before the record loops, rather than once per record (#617), and a
// failed read fails the export instead of silently dropping identifiers. The
// encoder emits each EXID as an `EXID <value>` / `TYPE <uri>` structure, which
// also upgrades the export to GEDCOM 7.0 via RequiresGEDCOM7.
type exportExternalIDs struct {
	persons, families, sources, repositories map[uuid.UUID][]*gedcom.ExternalID
	// citationAPIDs is each citation's Ancestry APID, written as _APID (#1175).
	citationAPIDs map[uuid.UUID]*gedcom.AncestryAPID
}

// loadExternalIDs reads every main-branch external identifier, one query per
// record type.
func loadExternalIDs(ctx context.Context, rs repository.ReadModelStore) (*exportExternalIDs, error) {
	persons, err := rs.ListPersonExternalIDs(ctx, domain.MainBranchID)
	if err != nil {
		return nil, fmt.Errorf("failed to list person external ids: %w", err)
	}
	families, err := rs.ListFamilyExternalIDs(ctx, domain.MainBranchID)
	if err != nil {
		return nil, fmt.Errorf("failed to list family external ids: %w", err)
	}
	sources, err := rs.ListSourceExternalIDs(ctx, domain.MainBranchID)
	if err != nil {
		return nil, fmt.Errorf("failed to list source external ids: %w", err)
	}
	citations, err := rs.ListCitationExternalIDs(ctx, domain.MainBranchID)
	if err != nil {
		return nil, fmt.Errorf("failed to list citation external ids: %w", err)
	}
	repositories, err := rs.ListRepositoryExternalIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list repository external ids: %w", err)
	}

	citationAPIDs := make(map[uuid.UUID]*gedcom.AncestryAPID, len(citations))
	for citationID, ids := range citations {
		if apid := citationAncestryAPID(ids); apid != nil {
			citationAPIDs[citationID] = apid
		}
	}
	return &exportExternalIDs{
		persons: toGedcomExternalIDs(persons, func(id repository.PersonExternalIDReadModel) (string, string) {
			return id.Value, id.Type
		}),
		families: toGedcomExternalIDs(families, func(id repository.FamilyExternalIDReadModel) (string, string) {
			return id.Value, id.Type
		}),
		sources: toGedcomExternalIDs(sources, func(id repository.SourceExternalIDReadModel) (string, string) {
			return id.Value, id.Type
		}),
		repositories: toGedcomExternalIDs(repositories, func(id repository.RepositoryExternalIDReadModel) (string, string) {
			return id.Value, id.Type
		}),
		citationAPIDs: citationAPIDs,
	}, nil
}

// toGedcomRefNumbers converts a record's reference numbers to GEDCOM REFNs,
// in order (#1856).
func toGedcomRefNumbers(refns []domain.ReferenceNumber) []gedcom.RefNumber {
	var out []gedcom.RefNumber
	for _, r := range refns {
		out = append(out, gedcom.RefNumber{Value: r.Value, Type: r.Type})
	}
	return out
}

// toGedcomExternalIDs converts each owner's read-model external IDs, in
// sequence order, to GEDCOM EXIDs; field extracts an ID's value and type.
func toGedcomExternalIDs[T any](byOwner map[uuid.UUID][]T, field func(T) (value, typ string)) map[uuid.UUID][]*gedcom.ExternalID {
	out := make(map[uuid.UUID][]*gedcom.ExternalID, len(byOwner))
	for owner, ids := range byOwner {
		for _, id := range ids {
			value, typ := field(id)
			out[owner] = append(out[owner], &gedcom.ExternalID{Value: value, Type: typ})
		}
	}
	return out
}

// citationAncestryAPID returns a citation's Ancestry APID, kept as an
// external ID of type ancestryAPIDExternalIDType (#1175), for export as
// _APID; nil when it has none. The encoder writes only Raw, so a value
// ParseAPID rejects is still written back unchanged.
//
// TODO(#1979): write every _APID once gedcom-go encodes more than one per
// citation: https://github.com/cacack/gedcom-go/issues/1101
func citationAncestryAPID(ids []repository.CitationExternalIDReadModel) *gedcom.AncestryAPID {
	for _, ext := range ids {
		if ext.Type != ancestryAPIDExternalIDType {
			continue
		}
		if apid := gedcom.ParseAPID(ext.Value); apid != nil {
			return apid
		}
		return &gedcom.AncestryAPID{Raw: ext.Value}
	}
	return nil
}

// requiresGEDCOM7 reports whether doc needs GEDCOM 7.0 for anything other
// than a FamilySearch EXID on an individual, which the converter maps
// losslessly to the 5.5.x vendor tag _FSFTID. An individual with several, as
// after a person merge (#1937), does need 7.0: gedcom-go reads one _FSFTID per
// person (cacack/gedcom-go#1173), so a re-import would lose the others. doc
// itself is not modified.
func requiresGEDCOM7(doc *gedcom.Document) bool {
	view := *doc
	view.Records = make([]*gedcom.Record, len(doc.Records))
	for i, rec := range doc.Records {
		view.Records[i] = rec
		indi, ok := rec.Entity.(*gedcom.Individual)
		if !ok || len(indi.ExternalIDs) == 0 {
			continue
		}
		indiView := *indi
		indiView.ExternalIDs = nil
		skipped := false
		for _, ext := range indi.ExternalIDs {
			if !skipped && isFamilySearchExternalIDType(ext.Type) {
				skipped = true
				continue
			}
			indiView.ExternalIDs = append(indiView.ExternalIDs, ext)
		}
		recView := *rec
		recView.Entity = &indiView
		view.Records[i] = &recView
	}
	return view.RequiresGEDCOM7() || hasVoidAssociate(doc)
}

// hasVoidAssociate reports whether an individual's own ASSO points at the null
// pointer, which only GEDCOM 7.0 has. RequiresGEDCOM7 misses one without a
// PHRASE (cacack/gedcom-go#1181); an ASSO anywhere else needs 7.0 by itself.
func hasVoidAssociate(doc *gedcom.Document) bool {
	return slices.ContainsFunc(doc.Records, func(rec *gedcom.Record) bool {
		indi, ok := rec.Entity.(*gedcom.Individual)
		return ok && slices.ContainsFunc(indi.Associations, func(a *gedcom.Association) bool {
			return a.IndividualXRef == NullPointer
		})
	})
}

// isFamilySearchExternalIDType reports whether an EXID TYPE names a
// FamilySearch ARK, matching the converter's rule for mapping to _FSFTID:
// "ark" must be a whole path segment, so ".../arkansas" does not match.
func isFamilySearchExternalIDType(typeURI string) bool {
	const ark = "familysearch.org/ark"
	lower := strings.ToLower(typeURI)
	idx := strings.Index(lower, ark)
	if idx < 0 {
		return false
	}
	rest := lower[idx+len(ark):]
	return rest == "" || rest[0] == ':' || rest[0] == '/'
}

// encodeDowngraded emits doc to w at targetVersion (an older version than the
// document's 7.0 content requires) and returns the conversion report describing
// what was transformed or dropped. Because the gedcom-go converter works on
// parsed tags rather than the exporter's typed entities, the document is first
// encoded at 7.0 (lossless) and re-parsed, then converted to targetVersion, then
// encoded to w.
func (exp *Exporter) encodeDowngraded(w io.Writer, doc *gedcom.Document, targetVersion gedcom.Version) (*gedcom.Document, *gedcom.ConversionReport, error) {
	var full bytes.Buffer
	if err := encoder.EncodeWithOptions(&full, doc, encodeOptions(gedcom.Version70)); err != nil {
		return nil, nil, fmt.Errorf("failed to encode document for conversion: %w", err)
	}
	// StrictMode keeps this a real check: a lenient decode would silently
	// recover from a malformed line in our own encoder output.
	parsed, err := decoder.DecodeWithOptions(bytes.NewReader(full.Bytes()), &decoder.DecodeOptions{StrictMode: true})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to re-parse document for conversion: %w", err)
	}
	converted, report, err := converter.ConvertWithOptions(parsed, targetVersion, converter.DefaultOptions())
	if err != nil {
		return nil, nil, fmt.Errorf("failed to convert export to %s: %w", targetVersion, err)
	}
	// The converter deliberately keeps vendor extensions through a downgrade
	// (and maps 7.0-only EXIDs to vendor tags like _FSFTID); encodeOptions
	// keeps them in the output. See issue #599.
	if err := encoder.EncodeWithOptions(w, converted, encodeOptions(targetVersion)); err != nil {
		return nil, nil, fmt.Errorf("failed to write GEDCOM: %w", err)
	}
	return converted, report, nil
}

// countRecordTags returns the number of lines tagged name under the INDI and
// FAM records of doc, a converted document, whose records hold tags. Those
// inside a kept vendor extension are not counted, as they are not when the
// export is not converted.
func countRecordTags(doc *gedcom.Document, name string) int {
	n := 0
	for _, rec := range doc.Records {
		if rec.Type != gedcom.RecordTypeIndividual && rec.Type != gedcom.RecordTypeFamily {
			continue
		}
		extension := 0 // the level of the extension the line is in, 0 for none
		for _, tag := range rec.Tags {
			if extension > 0 && tag.Level > extension {
				continue
			}
			extension = 0
			if strings.HasPrefix(tag.Tag, "_") {
				extension = tag.Level
			} else if tag.Tag == name {
				n++
			}
		}
	}
	return n
}

// encodeOptions returns the options for every export encode: LF line endings
// and targetVersion, which selects the emitted version without mutating
// doc.Header.Version. DropUnknownTags is deliberately left unset: its zero
// value keeps vendor "_"-prefixed tags (_FSFTID, _APID, ...) in the output.
func encodeOptions(targetVersion gedcom.Version) *encoder.EncodeOptions {
	return &encoder.EncodeOptions{LineEnding: "\n", TargetVersion: targetVersion}
}

// PreviewConversion reports what a GEDCOM export at targetVersion would change,
// without writing any output. It builds the same document the exporter would
// emit and runs the downgrade conversion, so callers can warn about data loss
// before initiating a download.
//
// This costs the same as a full export (it reads the whole read model and, for
// downgrades, runs the encode/re-parse/convert round trip); only the output
// bytes are discarded. Call it on demand, not reactively. The returned
// ExportResult carries SourceVersion and DataLoss; its entity and byte counts
// are also accurate and safe to display.
func (exp *Exporter) PreviewConversion(ctx context.Context, targetVersion gedcom.Version) (*ExportResult, error) {
	return exp.ExportWithOptions(ctx, io.Discard, ExportOptions{TargetVersion: targetVersion})
}

// toDataLossDetails distills a conversion report's feature-level data loss into
// the JSON-friendly ExportResult representation.
func toDataLossDetails(report *gedcom.ConversionReport) []DataLossDetail {
	if report == nil || len(report.DataLoss) == 0 {
		return nil
	}
	details := make([]DataLossDetail, 0, len(report.DataLoss))
	for _, item := range report.DataLoss {
		details = append(details, DataLossDetail{
			Feature:         item.Feature,
			Reason:          item.Reason,
			AffectedRecords: item.AffectedRecords,
		})
	}
	return details
}

// countingWriter wraps an io.Writer and counts bytes written.
type countingWriter struct {
	w     io.Writer
	count int64
}

func (cw *countingWriter) Write(p []byte) (n int, err error) {
	n, err = cw.w.Write(p)
	cw.count += int64(n)
	return n, err
}

// publicationText builds a source's PUBL value. GEDCOM 5.5.1 and 7 have no tag
// for a source's publication date; PUBL is free text that conventionally holds
// publisher, place and date together, so an entered publish date is appended
// to the publisher ("Government Printing Office, 1901"), or stands alone when
// there is no publisher (#1703). A publisher that already ends with the date
// as its own part after a separator (e.g. imported "London, 1900"), or that is
// the date, compared without regard to case, is written as is, so the date is
// not doubled; "Suite 1901" does not end with the date 1901 (#1716).
// The fold is one-way: import keeps the whole PUBL text as the publisher and
// does not split a date back out (parseSource), so a re-imported source has
// the date only as publisher text, not as a publish date. A DATE written under
// PUBL (as Ancestry does) is imported as the publish date, and a PLAC there is
// folded into the publisher as "Place: Publisher" (publisherWithPlace, #1860).
func publicationText(publisher, publishDate string) string {
	switch {
	case publishDate == "", publisherEndsWithDate(publisher, publishDate):
		return publisher
	case publisher == "":
		return publishDate
	default:
		return publisher + ", " + publishDate
	}
}

// publisherEndsWithDate reports whether publisher is publishDate or ends with
// it as its own part after a ",", ";" or ":" separator, ignoring case and
// surrounding whitespace ("London, abt 1900" ends with "ABT 1900", and so does
// the imported place fold "Provo: 1901" with "1901"). A date inside the last
// part ("Suite 1901") does not count.
func publisherEndsWithDate(publisher, publishDate string) bool {
	p := strings.ToLower(strings.TrimSpace(publisher))
	d := strings.ToLower(strings.TrimSpace(publishDate))
	before, found := strings.CutSuffix(p, d)
	if !found {
		return false
	}
	before = strings.TrimRight(before, " \t")
	return before == "" || strings.ContainsAny(before[len(before)-1:], ",;:")
}

// toGedcomSource converts a repository SourceReadModel to a gedcom.Source entity.
// The encoder will automatically convert this to GEDCOM tags, handling CONT/CONC.
//
// repoIDToXref maps a Repository's ID to the xref of its standalone REPO record;
// it is the authoritative link and is preferred when the source carries a
// RepositoryID. repoNameToXref maps a Repository's name (and any @XREF@ used as a
// name) to the same xref, used as a fallback for legacy sources linked only by
// name. When neither resolves, fall back to an inline repository definition.
func toGedcomSource(s repository.SourceReadModel, repoIDToXref map[uuid.UUID]string, repoNameToXref map[string]string) *gedcom.Source {
	src := &gedcom.Source{}

	// Title
	if s.Title != "" {
		src.Title = s.Title
	}

	// Author
	if s.Author != "" {
		src.Author = s.Author
	}

	// Publisher and publish date (as PUBL)
	src.Publication = publicationText(s.Publisher, s.PublishDateRaw)

	// Repository. Prefer the authoritative RepositoryID link (issue #525): it is
	// robust against duplicate or renamed repository names. Fall back to name
	// matching only when no ID is present (e.g. legacy data). Built as a
	// structured RepositoryLink so the CALN subordinate round-trips too.
	repoLink := &gedcom.SourceRepositoryLink{}
	switch {
	case s.RepositoryID != nil && repoIDToXref[*s.RepositoryID] != "":
		// Source links to a Repository entity by ID: emit a SOUR.REPO
		// cross-reference to the standalone REPO record.
		repoLink.XRef = repoIDToXref[*s.RepositoryID]
	case s.RepositoryName == "":
		// No repository link at all.
	case repoNameToXref[s.RepositoryName] != "":
		// Legacy: source references a Repository entity by name.
		repoLink.XRef = repoNameToXref[s.RepositoryName]
	case gedcom.IsPointerXRef(s.RepositoryName):
		// Already an XREF (e.g. an unresolved import reference): preserve it.
		repoLink.XRef = s.RepositoryName
	default:
		// Inline repository with NAME subordinate (name-only / unlinked source).
		repoLink.Inline = &gedcom.InlineRepository{Name: s.RepositoryName}
	}
	if s.CallNumber != "" {
		repoLink.CallNumbers = []*gedcom.CallNumber{{Value: s.CallNumber}}
	}
	if repoLink.XRef != "" || repoLink.Inline != nil || len(repoLink.CallNumbers) > 0 {
		src.RepositoryLinks = []*gedcom.SourceRepositoryLink{repoLink}
	}

	// Notes - encoder handles CONT/CONC automatically for multiline text
	src.NoteXRefs, src.InlineNotes = splitNotes(s.Notes)
	src.Tags = extensionRestrictionTags(s.Restriction)

	return src
}

// taggedMedia is what an export writes of the people tagged in photos: a link
// from each tagged person to the photo's record, and the counts of the tags
// and boxes it leaves out, for the export report (ADR-015 §3).
type taggedMedia struct {
	links map[uuid.UUID][]*gedcom.MediaLink // by person
	// unknownFaces are tags naming no person, which GEDCOM has no form for;
	// notExported are tags whose person is not written, or only as a
	// placeholder; boxesLeftOut are boxes a 5.5.x export has no CROP for.
	unknownFaces, notExported, boxesLeftOut int
}

// mediaTagLinks returns the links of the people tagged in media, item by
// item, whose records are itemRecords. A tag's person must be written
// (personXrefs) and not redacted, so it is never a placeholder. Each link
// carries the tag's box as CROP when boxes is set. An item's tags are taken
// by their box, so an export does not depend on the order they were made in.
// Only an image can be tagged (ADR-015 §1), so the tags of an item that stores
// another file, or whose group does, are not read.
//
// The link of a person who owns an item of the photo's record goes with that
// item's first place. When that is under an event or citation it goes in
// placed, after that place's link: at record level it would be the record's
// first link on re-import, which reads record-level links first, and come back
// as the item's crop (#2030). Which item of a group holds the tag makes no
// difference, as a re-import gives every tag to the first (#2034).
func (exp *Exporter) mediaTagLinks(ctx context.Context, media []repository.MediaReadModel, itemRecords map[uuid.UUID]string, personXrefs map[uuid.UUID]string, boxes bool, placed *placedMedia) (*taggedMedia, error) {
	tagged := &taggedMedia{links: make(map[uuid.UUID][]*gedcom.MediaLink)}
	otherFile := make(map[uuid.UUID]bool) // groups whose stored file is not an image
	for _, m := range media {
		if m.GroupID != nil && !m.MayBeImage() {
			otherFile[*m.GroupID] = true
		}
	}
	type ownedRecord struct {
		owner uuid.UUID
		xref  string
	}
	firstPlaces := make(map[ownedRecord]domain.MediaPlace) // of each owner's first item of a record
	for _, m := range media {
		key := ownedRecord{m.EntityID, itemRecords[m.ID]}
		if _, ok := firstPlaces[key]; !ok {
			firstPlaces[key] = m.Places()[0]
		}
	}
	for _, m := range media {
		if !m.MayBeImage() || (m.GroupID != nil && otherFile[*m.GroupID]) {
			continue
		}
		tags, err := exp.readStore.ListMediaTagsForMedia(ctx, domain.MainBranchID, m.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to list the tags of media %s: %w", m.ID, err)
		}
		slices.SortStableFunc(tags, compareTagBoxes)
		for _, tag := range tags {
			switch {
			case tag.PersonID == nil:
				tagged.unknownFaces++
			case tag.Redacted || personXrefs[*tag.PersonID] == "":
				tagged.notExported++
			default:
				link := &gedcom.MediaLink{MediaXRef: itemRecords[m.ID]}
				if boxes {
					link.Crop = &gedcom.CropRegion{Left: tag.Left, Top: tag.Top, Width: derefInt(tag.Width), Height: derefInt(tag.Height)}
				} else {
					tagged.boxesLeftOut++
				}
				// A person who owns no item of the record has the zero place, record level.
				if slot, below := placeSlot(*tag.PersonID, firstPlaces[ownedRecord{*tag.PersonID, link.MediaXRef}]); below {
					placed.addTag(slot, link)
				} else {
					tagged.links[*tag.PersonID] = append(tagged.links[*tag.PersonID], link)
				}
			}
		}
	}
	return tagged, nil
}

// people returns the people the tags link to each OBJE record, by its xref.
func (t *taggedMedia) people() map[string][]uuid.UUID {
	people := make(map[string][]uuid.UUID)
	for person, links := range t.links {
		for _, link := range links {
			people[link.MediaXRef] = append(people[link.MediaXRef], person)
		}
	}
	return people
}

// warnings are the export report's lines for the tags the export leaves out.
func (t *taggedMedia) warnings() []string {
	var warnings []string
	if t.unknownFaces > 0 {
		warnings = append(warnings, fmt.Sprintf("%d photo %s naming no one left out: GEDCOM has no form for an unknown face",
			t.unknownFaces, plural(t.unknownFaces, "tag", "tags")))
	}
	if t.notExported > 0 {
		warnings = append(warnings, fmt.Sprintf("%d photo %s left out: the tagged person is not exported",
			t.notExported, plural(t.notExported, "tag", "tags")))
	}
	return warnings
}

// compareTagBoxes orders tags by their box: left, top, width, then height,
// an absent size after any set one.
func compareTagBoxes(a, b repository.MediaTagReadModel) int {
	size := func(v *int) int {
		if v == nil {
			return math.MaxInt
		}
		return *v
	}
	return cmp.Or(cmp.Compare(a.Left, b.Left), cmp.Compare(a.Top, b.Top),
		cmp.Compare(size(a.Width), size(b.Width)), cmp.Compare(size(a.Height), size(b.Height)))
}

// derefInt is *v, or 0 for nil.
func derefInt(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

// plural is one when n is 1, else many.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ownedMedia returns the media items of persons, families and sources, owner
// by owner in the given order, from one listing of every item (#1480). Items
// whose owner is not among them are left out. A person's profile photo comes
// first among their items, so it is the first OBJE linked on the person (when
// linked there, not only under an event), the picture other apps show (#1924).
func ownedMedia(ctx context.Context, rs repository.ReadModelStore, persons []repository.PersonReadModel, families []repository.FamilyReadModel, sources []repository.SourceReadModel) ([]repository.MediaReadModel, error) {
	all, err := rs.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil {
		return nil, fmt.Errorf("failed to list media: %w", err)
	}
	type owner struct {
		typ string
		id  uuid.UUID
	}
	// ListAllMedia lists in ListMediaForEntity's order, so each owner's items
	// keep the order a per-owner listing gives them.
	byOwner := make(map[owner][]repository.MediaReadModel)
	for _, m := range all {
		o := owner{m.EntityType, m.EntityID}
		byOwner[o] = append(byOwner[o], m)
	}
	profilePhotos := make(map[uuid.UUID]bool)
	for _, m := range repository.OneProfilePhotoEach(all) {
		profilePhotos[m.ID] = true
	}
	media := make([]repository.MediaReadModel, 0, len(all))
	for _, p := range persons {
		items := byOwner[owner{"person", p.ID}]
		slices.SortStableFunc(items, func(a, b repository.MediaReadModel) int {
			switch {
			case profilePhotos[a.ID] == profilePhotos[b.ID]:
				return 0
			case profilePhotos[a.ID]:
				return -1
			default:
				return 1
			}
		})
		media = append(media, items...)
	}
	for _, f := range families {
		media = append(media, byOwner[owner{"family", f.ID}]...)
	}
	for _, s := range sources {
		media = append(media, byOwner[owner{"source", s.ID}]...)
	}
	return media, nil
}

// matchingGroupRecord returns the OBJE record already written for an item of
// group that is equal to obj apart from its title and notes, which can differ
// by owner (shareMediaText), or nil when there is none or the item has no
// group. An item whose files, media type or restriction were edited apart
// from its group is written as its own record.
func matchingGroupRecord(groupRecords map[uuid.UUID][]*gedcom.Record, group *uuid.UUID, obj *gedcom.MediaObject) *gedcom.Record {
	if group == nil {
		return nil
	}
	for _, rec := range groupRecords[*group] {
		if reflect.DeepEqual(withoutMediaText(rec.Entity.(*gedcom.MediaObject)), withoutMediaText(obj)) {
			return rec
		}
	}
	return nil
}

// withoutMediaText returns a copy of obj with no title on its first file. Its
// notes are not written yet (shareMediaText).
func withoutMediaText(obj *gedcom.MediaObject) *gedcom.MediaObject {
	c := *obj
	c.Files = slices.Clone(obj.Files)
	first := *c.Files[0]
	first.Title = ""
	c.Files[0] = &first
	return &c
}

// linkedMedia is a media item and its owner's link to the item's record.
type linkedMedia struct {
	item repository.MediaReadModel
	link *gedcom.MediaLink
}

// mediaSlot is a place in an owner's record a media link is written under
// (#1753): one of its events or attributes (factType and factID, as
// domain.Media names it) or one of its citations (citationID).
type mediaSlot struct {
	ownerID    uuid.UUID
	factType   domain.FactType
	factID     uuid.UUID
	citationID uuid.UUID
}

// factSlot is the slot of the fact factID of type factType on owner.
func factSlot(owner uuid.UUID, factType domain.FactType, factID uuid.UUID) mediaSlot {
	return mediaSlot{ownerID: owner, factType: factType, factID: factID}
}

// placedMedia holds the links of the media items imported from under an
// event, attribute or citation until the export writes that part of the
// owner's record and takes them. Its owner's record takes the links left,
// whose event or citation was deleted or is not written (leftover), so
// leftover must run only after the converters have written that record:
// called before, it takes every placed link to record level. The converters
// accept a nil *placedMedia, which holds none.
type placedMedia struct {
	links map[mediaSlot][]*gedcom.MediaLink
	slots map[uuid.UUID][]mediaSlot       // each owner's slots, in the order added
	tags  map[*gedcom.MediaLink]bool      // the links that are tags (addTag)
	items map[*gedcom.MediaLink]uuid.UUID // the item of each link in order
	// order is each owner's links, record-level ones included and tags left
	// out, item by item in the order of the item's places (numberLinks).
	order map[uuid.UUID][]*gedcom.MediaLink
}

func newPlacedMedia() *placedMedia {
	return &placedMedia{links: make(map[mediaSlot][]*gedcom.MediaLink), slots: make(map[uuid.UUID][]mediaSlot), tags: make(map[*gedcom.MediaLink]bool), items: make(map[*gedcom.MediaLink]uuid.UUID), order: make(map[uuid.UUID][]*gedcom.MediaLink)}
}

// placeSlot is the slot of place on owner; below reports that it is under an
// event, attribute or citation rather than on the owner's record.
func placeSlot(owner uuid.UUID, place domain.MediaPlace) (slot mediaSlot, below bool) {
	switch {
	case place.CitationID != nil:
		return mediaSlot{ownerID: owner, citationID: *place.CitationID}, true
	case place.FactID != nil:
		return factSlot(owner, place.FactType, *place.FactID), true
	default:
		return mediaSlot{ownerID: owner}, false
	}
}

// add places link in slot, which is below its owner's record (placeSlot).
func (p *placedMedia) add(slot mediaSlot, link *gedcom.MediaLink) {
	if _, ok := p.links[slot]; !ok {
		p.slots[slot.ownerID] = append(p.slots[slot.ownerID], slot)
	}
	p.links[slot] = append(p.links[slot], link)
}

// addTag places link, a tag of the slot's owner, in slot (mediaTagLinks).
func (p *placedMedia) addTag(slot mediaSlot, link *gedcom.MediaLink) {
	p.add(slot, link)
	p.tags[link] = true
}

// has reports whether links are placed in slot.
func (p *placedMedia) has(slot mediaSlot) bool {
	return p != nil && len(p.links[slot]) > 0
}

// take returns and removes the links placed in slot.
func (p *placedMedia) take(slot mediaSlot) []*gedcom.MediaLink {
	if p == nil {
		return nil
	}
	links := p.links[slot]
	delete(p.links, slot)
	return links
}

// leftover returns and removes the links still placed on owner.
func (p *placedMedia) leftover(owner uuid.UUID) []*gedcom.MediaLink {
	var links []*gedcom.MediaLink
	for _, slot := range p.slots[owner] {
		links = append(links, p.take(slot)...)
	}
	delete(p.slots, owner)
	return links
}

// withLeftover returns owner's record-level links joined (join) by its
// leftover placed links (leftover): an item placed on the record and under a
// deleted event is linked there once (#1973), and the owner's tag survives
// the event or citation it was placed under not being written (#2030).
func (p *placedMedia) withLeftover(links []*gedcom.MediaLink, owner uuid.UUID) []*gedcom.MediaLink {
	return p.join(links, p.leftover(owner), owner)
}

// join returns links, those of one place in owner's record, followed by more,
// the links of another place written into it, less those of an item the place
// already links: the link of the item's earlier place is kept, so the item
// keeps the order of its places and its first link's details, such as its
// crop (#2032). Two items of one record, which a person merge keeps for their
// crops, each keep a link, as do tags (addTag).
func (p *placedMedia) join(links, more []*gedcom.MediaLink, owner uuid.UUID) []*gedcom.MediaLink {
	for _, link := range more {
		at := slices.IndexFunc(links, func(l *gedcom.MediaLink) bool { return p.items[l] == p.items[link] })
		switch {
		case p.tags[link] || at < 0:
			links = append(links, link)
		case slices.Index(p.order[owner], link) < slices.Index(p.order[owner], links[at]):
			links[at] = link
		}
	}
	return links
}

// numberLinks numbers (linkOrderTag) owner's links to each OBJE record that
// an import would otherwise read in another order than their item's places,
// which would change its first place and so its crop (#2032). read is every
// link of owner's finished record in the order an import reads them
// (individualMediaLinks, familyMediaLinks); a link left out of the record
// (join) is not in it. Tag links get no number.
func (p *placedMedia) numberLinks(owner uuid.UUID, read []*gedcom.MediaLink) {
	readAt := make(map[*gedcom.MediaLink]int, len(read))
	for i, link := range read {
		readAt[link] = i
	}
	byRecord := make(map[string][]*gedcom.MediaLink)
	for _, link := range p.order[owner] {
		if _, written := readAt[link]; written {
			byRecord[link.MediaXRef] = append(byRecord[link.MediaXRef], link)
		}
	}
	for _, links := range byRecord {
		if slices.IsSortedFunc(links, func(a, b *gedcom.MediaLink) int { return cmp.Compare(readAt[a], readAt[b]) }) {
			continue
		}
		for i, link := range links {
			link.Tags = append(link.Tags, &gedcom.Tag{Level: 1, Tag: linkOrderTag, Value: strconv.Itoa(i + 1)})
		}
	}
}

// shareMediaText writes on rec, the record of items, the notes the items
// share: the parts their descriptions begin with in common, up to a shared
// note that follows text (leadingMediaNotes). Each item's link gets the rest
// of its description as its NOTEs, and its title as TITL where it differs from
// the record's (its first item's), so a re-import, which gives each owner the
// link's title and the record's notes followed by the link's
// (MediaData.OwnerText), restores every item from one record, less any blank
// paragraph beside a shared note. The text of a shared note in notes is
// written as a pointer to it (#1901), except one that follows text on the
// link, as a re-import would read it ahead of that text.
//
// When nonOwnerTagged, a person who owns none of the items links rec too, with
// no notes, and a re-import may make an item from that link alone
// (mediaOwnersAndTags). All the text the items share then stays on rec, a
// shared note that follows text included, written out.
func shareMediaText(rec *gedcom.Record, items []linkedMedia, notes mediaNoteIndex, nonOwnerTagged bool) {
	if len(items) == 0 {
		return
	}
	obj := rec.Entity.(*gedcom.MediaObject)
	parts := make([][]mediaTextPart, len(items))
	for i, it := range items {
		parts[i] = notes.split(it.item.Description)
	}
	shared := parts[0]
	for _, own := range parts[1:] {
		n := 0
		for n < len(shared) && n < len(own) && shared[n] == own[n] {
			n++
		}
		shared = shared[:n]
	}
	var common string
	var tail []mediaTextPart
	obj.NoteXRefs, common, tail = leadingMediaNotes(shared)
	if nonOwnerTagged {
		common, tail = joinMediaText(shared[len(obj.NoteXRefs):]), nil
	}
	obj.InlineNotes = appendNote(nil, common)
	for i, it := range items {
		if it.item.Title != obj.Files[0].Title {
			it.link.Title = it.item.Title
		}
		own := parts[i][len(shared)-len(tail):]
		it.link.NoteXRefs, _, _ = leadingMediaNotes(own)
		it.link.InlineNotes = appendNote(nil, joinMediaText(own[len(it.link.NoteXRefs):]))
	}
}

// gedcomMediaTypes is the MEDI value mapGedcomMediaType reads back as each
// media type; a document needs none, as it is the default.
var gedcomMediaTypes = map[domain.MediaType]string{
	domain.MediaPhoto: "PHOTO",
	domain.MediaAudio: "AUDIO",
	domain.MediaVideo: "VIDEO",
}

// toGedcomMediaObject converts a media item to an OBJE record. An imported
// item keeps its file references; an uploaded one, which has none, is written
// as one FILE naming its filename, as the GEDCOM file carries no content. The
// item's title and media type are written on the first file, where the
// importer reads them; shareMediaText writes its description. Its restriction
// is written as _RESN, which a 7.0 export turns into RESN
// (typeMediaRestrictions): GEDCOM 5.5 and 5.5.1 define no RESN on a media
// record (ADR-008 §2), and a typed one would make the export upgrade to 7.0.
func toGedcomMediaObject(m repository.MediaReadModel) *gedcom.MediaObject {
	obj := &gedcom.MediaObject{Tags: extensionRestrictionTags(m.Restriction)}
	for _, id := range m.ExternalIDs {
		if id.Type == domain.AncestryOIDType {
			obj.Tags = append(obj.Tags, &gedcom.Tag{Level: 1, Tag: ancestryOIDTag, Value: id.Value})
		}
	}
	for _, f := range m.Files {
		file := &gedcom.MediaFile{FileRef: f.Path, Form: mediaForm(f.Path, f.Format), MediaType: f.MediaType, MediaPhrase: f.MediaPhrase, Title: f.Title}
		for _, t := range f.Translations {
			file.Translations = append(file.Translations, &gedcom.MediaTranslation{FileRef: t.Path, Form: mediaForm(t.Path, t.Format)})
		}
		obj.Files = append(obj.Files, file)
	}
	if len(obj.Files) == 0 {
		ref := uploadFileRef(m)
		obj.Files = []*gedcom.MediaFile{{FileRef: ref, Form: mediaForm(ref, m.MimeType)}}
	}
	first := obj.Files[0]
	first.Title = m.Title
	// A document is written with no MEDI: mapGedcomMediaType("") reads it back
	// as one, so the overwrite below leaves its MediaType empty.
	if mapGedcomMediaType(first.MediaType) != m.MediaType && !importedImageAsDocument(m, first.MediaType) {
		first.MediaType = gedcomMediaTypes[m.MediaType]
	}
	return obj
}

// importedImageAsDocument reports whether m, whose first file has the MEDI value
// medi, is an image that a version before #1569 imported as a document, not one
// the user made a document: those versions kept no external ID, which every
// Ancestry record, the source of this MEDI value, now brings.
func importedImageAsDocument(m repository.MediaReadModel, medi string) bool {
	return m.MediaType == domain.MediaDocument && strings.EqualFold(medi, "image") && len(m.ExternalIDs) == 0
}

// mediaForm is the FORM written for the file at path: form, or, when form is
// empty, the media type of path's extension without parameters, else
// application/octet-stream, as GEDCOM requires a FORM under every FILE and
// TRAN (#1974). The type comes from the host's MIME table, so one that is not
// an image's is not written for a path that may name a photo: an import would
// drop the photo's tags and profile photo mark (domain.MayBeImage, #2317).
func mediaForm(path, form string) string {
	if form != "" {
		return form
	}
	guess, _, _ := strings.Cut(mime.TypeByExtension(filepath.Ext(path)), ";")
	guess = strings.TrimSpace(guess)
	if guess == "" || domain.MayBeImage("", path) && !domain.MayBeImage(guess, path) {
		return "application/octet-stream"
	}
	return guess
}

// mediaCrop is the CROP of the link to m's record, or nil when m has no crop.
// An absent field is written as 0, which the encoder leaves out: TOP and LEFT
// default to 0, and WIDTH and HEIGHT to the rest of the image.
func mediaCrop(m repository.MediaReadModel) *gedcom.CropRegion {
	if m.CropLeft == nil && m.CropTop == nil && m.CropWidth == nil && m.CropHeight == nil {
		return nil
	}
	return &gedcom.CropRegion{Left: derefInt(m.CropLeft), Top: derefInt(m.CropTop), Width: derefInt(m.CropWidth), Height: derefInt(m.CropHeight)}
}

// uploadFileRef is the FILE value of an item with no file references: its
// filename, or, for an item with content but no filename, its title, as FILE
// must name a file (#1585). The title, unlike the item's ID, is shared by the
// items of a group, which matchingGroupRecord writes as one record. An item
// with neither, such as one imported from an OBJE with no FILE, has no file
// to name and is written with an empty FILE, so no reference is made up.
func uploadFileRef(m repository.MediaReadModel) string {
	if m.Filename != "" {
		return m.Filename
	}
	if m.FileSize > 0 {
		return m.Title
	}
	return ""
}

// typeMediaRestrictions turns each OBJE record's _RESN into the RESN GEDCOM
// 7.0 defines there.
func typeMediaRestrictions(doc *gedcom.Document) {
	for _, rec := range doc.Records {
		obj, ok := rec.Entity.(*gedcom.MediaObject)
		if !ok {
			continue
		}
		obj.Restriction = extensionRestriction(obj.Tags)
		obj.Tags = slices.DeleteFunc(obj.Tags, func(t *gedcom.Tag) bool { return t.Tag == extensionRestrictionTag })
	}
}

// extensionRestrictionTags returns the _RESN line of a record type GEDCOM
// gives no RESN (see extensionRestriction), or nil for no restriction.
func extensionRestrictionTags(r domain.Restriction) []*gedcom.Tag {
	if r == "" {
		return nil
	}
	return []*gedcom.Tag{{Level: 1, Tag: extensionRestrictionTag, Value: string(r)}}
}

// toGedcomIndividual converts a repository PersonReadModel to a gedcom.Individual entity.
// The encoder will automatically convert this to GEDCOM tags, handling CONT/CONC.
// names are the person's names and nameCitations its person_name citations;
// each citation is written under the NAME it is linked to (#1165).
func toGedcomIndividual(p repository.PersonReadModel, names []repository.PersonNameReadModel, sourceXrefs map[uuid.UUID]string, nameCitations, birthCitations, deathCitations []repository.CitationReadModel, events []repository.EventReadModel, attributes []repository.AttributeReadModel, assocs *eventAssociations, citationAPIDs map[uuid.UUID]*gedcom.AncestryAPID, placed *placedMedia, readStore repository.ReadModelStore, ctx context.Context) *gedcom.Individual {
	indi := &gedcom.Individual{Restriction: string(p.Restriction)}

	if len(names) == 0 {
		// Fallback to person's primary name fields if no names in person_names
		// table. A person with no name at all gets no NAME, as in its source.
		if p.GivenName != "" || p.Surname != "" {
			indi.Names = []*gedcom.PersonalName{{
				Full:    formatGedcomName("", p.GivenName, "", p.Surname, ""),
				Given:   p.GivenName,
				Surname: p.Surname,
			}}
		}
	} else {
		// Sort names: primary first, then others
		names = sortNamesByPrimary(names)
		for _, nm := range names {
			indi.Names = append(indi.Names, toGedcomPersonalName(nm))
		}
	}
	for i, cits := range nameCitationsByName(nameCitations, names, len(indi.Names)) {
		indi.Names[i].SourceCitations = toGedcomSourceCitations(cits, sourceXrefs, citationAPIDs, placed)
	}

	// Sex
	if p.Gender != "" {
		switch p.Gender {
		case domain.GenderMale:
			indi.Sex = "M"
		case domain.GenderFemale:
			indi.Sex = "F"
		}
	}

	// Birth event. Media placed under it write the BIRT even when it holds
	// nothing else: an empty BIRT re-imports as the record's birth again. So
	// does the record's own age, cause or address (recordDetailIndex), which
	// as a "1 BIRT Y" would re-import as a bare birth, losing the record role.
	birthSlot := factSlot(p.ID, domain.FactPersonBirth, p.ID)
	hasBirth := hasBirthField(p) || namesRecord(birthCitations, p.ID) || placed.has(birthSlot) || assocs.has(birthSlot) ||
		recordDetailIndex(events, domain.FactPersonBirth) >= 0 || keepsExtensionsUnder(p.GedcomExtensions, gedcom.EventBirth)
	if hasBirth {
		birthEvent := &gedcom.Event{Type: gedcom.EventBirth, EventTypeDetail: p.BirthTypeDetail, Media: placed.take(birthSlot),
			Associations: assocs.take(birthSlot),
			Tags:         extensionTags(p.GedcomExtensions, string(gedcom.EventBirth))} // its kept extensions (#1858)
		birthEvent.NoteXRefs, birthEvent.InlineNotes = splitNotes(p.BirthNotes)
		if p.BirthDateRaw != "" {
			birthEvent.Date = p.BirthDateRaw
		}
		birthEvent.PlaceDetail = toGedcomPlace(p.BirthPlace, p.BirthPlaceLat, p.BirthPlaceLong)
		// Citations for birth
		birthEvent.SourceCitations = toGedcomSourceCitations(fieldCitations(birthCitations, events), sourceXrefs, citationAPIDs, placed)
		merged, rest := mergeableBirthEvents(events)
		for _, e := range merged {
			// Written into this BIRT, not as a "1 BIRT Y" that re-import
			// would drop beside it (#1714).
			detail := toGedcomEvent(e, true, sourceXrefs, citationAPIDs, placed, assocs, readStore, ctx)
			xrefs, inline := splitNotes(e.Notes)
			birthEvent.NoteXRefs = append(birthEvent.NoteXRefs, xrefs...)
			birthEvent.InlineNotes = appendNote(append(birthEvent.InlineNotes, inline...), e.Description)
			birthEvent.SourceCitations = append(birthEvent.SourceCitations, detail.SourceCitations...)
			birthEvent.Media = placed.join(birthEvent.Media, detail.Media, p.ID)
			birthEvent.Associations = append(birthEvent.Associations, detail.Associations...)
			birthEvent.Tags = append(birthEvent.Tags, detail.Tags...)
		}
		if len(merged) > 0 {
			events = rest
		}
		events = writeRecordDetail(birthEvent, events, domain.FactPersonBirth, sourceXrefs, citationAPIDs, placed, assocs, readStore, ctx)
		indi.Events = append(indi.Events, birthEvent)
	}

	// Death event. Media placed under it alone do not write the DEAT: an
	// empty DEAT re-imports as death evidence (bareDeath), so they fall back
	// to the record (placed.leftover).
	deathSlot := factSlot(p.ID, domain.FactPersonDeath, p.ID)
	hasDeath := hasDeathField(p) || namesRecord(deathCitations, p.ID) || keepsExtensionsUnder(p.GedcomExtensions, gedcom.EventDeath)
	if hasDeath {
		deathEvent := &gedcom.Event{Type: gedcom.EventDeath, EventTypeDetail: p.DeathTypeDetail, Media: placed.take(deathSlot),
			Associations: assocs.take(deathSlot),
			Tags:         extensionTags(p.GedcomExtensions, string(gedcom.EventDeath))} // its kept extensions (#1858)
		deathEvent.NoteXRefs, deathEvent.InlineNotes = splitNotes(p.DeathNotes)
		if p.DeathDateRaw != "" {
			deathEvent.Date = p.DeathDateRaw
		}
		deathEvent.PlaceDetail = toGedcomPlace(p.DeathPlace, p.DeathPlaceLat, p.DeathPlaceLong)
		// Citations for death
		deathEvent.SourceCitations = toGedcomSourceCitations(fieldCitations(deathCitations, events), sourceXrefs, citationAPIDs, placed)
		merged, rest := mergeableDeathDetails(events)
		var description string
		var address *domain.Address
		for _, e := range merged {
			// Written into this DEAT, not as a DEAT of its own (#1455, #1706).
			detail := toGedcomEvent(e, true, sourceXrefs, citationAPIDs, placed, assocs, readStore, ctx)
			deathEvent.Cause, deathEvent.Age = cmp.Or(deathEvent.Cause, detail.Cause), cmp.Or(deathEvent.Age, detail.Age)
			deathEvent.Associations = append(deathEvent.Associations, detail.Associations...)
			if address.IsEmpty() {
				address = e.Address
			}
			description = cmp.Or(description, e.Description)
			deathEvent.SourceCitations = append(deathEvent.SourceCitations, detail.SourceCitations...)
			deathEvent.Media = placed.join(deathEvent.Media, detail.Media, p.ID)
			deathEvent.Tags = append(deathEvent.Tags, detail.Tags...)
		}
		setEventAddress(deathEvent, address)
		if len(merged) > 0 {
			// GEDCOM has no slot for a named event's descriptor, so it is
			// written as the DEAT's last NOTE, as toGedcomEvent does (#1707);
			// re-import reads it into the death notes, moving field once.
			deathEvent.InlineNotes = appendNote(deathEvent.InlineNotes, description)
			events = rest
		}
		indi.Events = append(indi.Events, deathEvent)
	}

	// Additional life events (burial, baptism, emigration, etc.)
	for _, event := range events {
		fieldOwnsUnlinked := (event.FactType == domain.FactPersonBirth && hasBirth) ||
			(event.FactType == domain.FactPersonDeath && hasDeath)
		if gedcomEvent := toGedcomEvent(event, fieldOwnsUnlinked, sourceXrefs, citationAPIDs, placed, assocs, readStore, ctx); gedcomEvent != nil {
			indi.Events = append(indi.Events, gedcomEvent)
		}
	}

	// Attributes (occupation, residence, education, etc.)
	for _, attr := range attributes {
		if gedcomAttr := toGedcomAttribute(attr, sourceXrefs, citationAPIDs, placed, assocs, readStore, ctx); gedcomAttr != nil {
			indi.Attributes = append(indi.Attributes, gedcomAttr)
		}
	}

	// Notes - encoder handles CONT/CONC automatically for multiline text
	indi.NoteXRefs, indi.InlineNotes = splitNotes(p.Notes)

	// Associations (godparents, witnesses, etc.) on the record, and those of
	// an event or attribute not written (#1981)
	indi.Associations = assocs.rest()

	return indi
}

// eventAssociations holds an owner's associations by the part of its record
// they sit under (#1981), as placedMedia holds media links: the record, or
// one of its events or attributes (factSlot). Each converter takes those of
// the event or attribute it writes; rest returns the others. The converters
// accept a nil *eventAssociations, which holds none.
type eventAssociations struct {
	bySlot map[mediaSlot][]*gedcom.Association
	order  []mediaSlot // the slots, in the order first added
}

// newEventAssociations converts the associations of ownerID to GEDCOM, each
// with its citations (those of citations whose fact_id is its ID), placed by
// the fact it names. An association whose associate has no xref is left out.
func newEventAssociations(ownerID uuid.UUID, associations []repository.AssociationReadModel, citations []repository.CitationReadModel, personXrefs, sourceXrefs map[uuid.UUID]string, citationAPIDs map[uuid.UUID]*gedcom.AncestryAPID, placed *placedMedia) *eventAssociations {
	assocs := &eventAssociations{bySlot: make(map[mediaSlot][]*gedcom.Association)}
	for _, a := range associations {
		ga := toGedcomAssociation(a, personXrefs)
		if ga == nil {
			continue
		}
		cits := slices.DeleteFunc(slices.Clone(citations), func(c repository.CitationReadModel) bool {
			return c.FactID == nil || *c.FactID != a.ID
		})
		ga.SourceCitations = toGedcomSourceCitations(cits, sourceXrefs, citationAPIDs, placed)
		slot := mediaSlot{ownerID: ownerID}
		if a.FactID != nil {
			slot = factSlot(ownerID, a.FactType, *a.FactID)
		}
		if _, ok := assocs.bySlot[slot]; !ok {
			assocs.order = append(assocs.order, slot)
		}
		assocs.bySlot[slot] = append(assocs.bySlot[slot], ga)
	}
	return assocs
}

// has reports whether associations are placed in slot.
func (a *eventAssociations) has(slot mediaSlot) bool {
	return a != nil && len(a.bySlot[slot]) > 0
}

// take returns and removes the associations placed in slot.
func (a *eventAssociations) take(slot mediaSlot) []*gedcom.Association {
	if a == nil {
		return nil
	}
	taken := a.bySlot[slot]
	delete(a.bySlot, slot)
	return taken
}

// rest returns and removes the associations not yet taken, in the order
// their slots were added.
func (a *eventAssociations) rest() []*gedcom.Association {
	if a == nil {
		return nil
	}
	var rest []*gedcom.Association
	for _, slot := range a.order {
		rest = append(rest, a.take(slot)...)
	}
	return rest
}

// toGedcomAssociation converts a repository AssociationReadModel to a gedcom.Association.
func toGedcomAssociation(a repository.AssociationReadModel, personXrefs map[uuid.UUID]string) *gedcom.Association {
	// Look up the associate's XREF
	associateXref, found := personXrefs[a.AssociateID]
	if a.AssociateID == uuid.Nil {
		associateXref, found = NullPointer, true // no record of their own (#2121)
	}
	if !found {
		// Can't export without a valid XREF
		return nil
	}

	assoc := &gedcom.Association{
		IndividualXRef: associateXref,
		Role:           mapRoleToGedcom(a.Role),
	}

	// PHRASE (GEDCOM 7.0)
	if a.Phrase != "" {
		assoc.Phrase = a.Phrase
	}

	assoc.NoteXRefs, assoc.InlineNotes = splitAssociationNotes(a.Notes)

	return assoc
}

// mapRoleToGedcom converts internal role names to GEDCOM RELA values.
func mapRoleToGedcom(role string) string {
	switch role {
	case domain.RoleGodparent:
		return "GODP"
	case domain.RoleWitness:
		return "WITN"
	default:
		// Return custom role as-is (GEDCOM 5.5.1 allows free text)
		return strings.ToUpper(role)
	}
}

// toGedcomPersonalName converts a PersonNameReadModel to a gedcom.PersonalName.
// The NAME value is the one the name was imported with, if it has one, else
// built from the parts; each part is written beneath it (GIVN, SURN, NPFX,
// NSFX, SPFX, NICK), so a value and parts that disagree both survive (#1850).
func toGedcomPersonalName(nm repository.PersonNameReadModel) *gedcom.PersonalName {
	pn := &gedcom.PersonalName{
		Full:    nm.GedcomValue,
		Given:   nm.GivenName,
		Surname: nm.Surname,
	}
	if pn.Full == "" {
		pn.Full = formatGedcomName(nm.NamePrefix, nm.GivenName, nm.SurnamePrefix, nm.Surname, nm.NameSuffix)
	}

	// TYPE in its 5.x form; typeNames rewrites it once a 7.0 export is
	// decided. The stored phrase is set now, so a name with one makes the
	// export default to 7.0, the version that can carry it.
	pn.Type, pn.TypePhrase = mapNameTypeToGedcom(nm.NameType, nm.NameTypePhrase, gedcom.Version551)

	// Name components
	if nm.NamePrefix != "" {
		pn.Prefix = nm.NamePrefix
	}
	if nm.NameSuffix != "" {
		pn.Suffix = nm.NameSuffix
	}
	if nm.SurnamePrefix != "" {
		pn.SurnamePrefix = nm.SurnamePrefix
	}
	if nm.Nickname != "" {
		pn.Nickname = nm.Nickname
	}

	pn.NoteXRefs, pn.InlineNotes = splitNotes(nm.Notes)

	return pn
}

// nameCitationsByName groups a person's person_name citations by the NAME
// they are written under: names, sorted primary first, in that order, and n
// NAMEs in all. A citation goes under the name its fact_id names; one with no
// fact_id (cited before #1165) or naming no current name goes under the first,
// primary NAME, so it is still exported.
func nameCitationsByName(citations []repository.CitationReadModel, names []repository.PersonNameReadModel, n int) [][]repository.CitationReadModel {
	groups := make([][]repository.CitationReadModel, n)
	if n == 0 {
		return groups
	}
	for _, c := range citations {
		i := 0
		if c.FactID != nil {
			if j := slices.IndexFunc(names, func(nm repository.PersonNameReadModel) bool { return nm.ID == *c.FactID }); j >= 0 {
				i = j
			}
		}
		groups[i] = append(groups[i], c)
	}
	return groups
}

// individualCitations returns the source citations written under indi. They
// are counted from what is built, so a citation dropped on the way (its
// source not exported, or a name citation with no NAME to go under) is not
// counted, and one on a life event or attribute is (#1354).
func individualCitations(indi *gedcom.Individual) []*gedcom.SourceCitation {
	citations := slices.Clone(indi.SourceCitations)
	for _, nm := range indi.Names {
		citations = append(citations, nm.SourceCitations...)
	}
	for _, e := range indi.Events {
		citations = append(citations, e.SourceCitations...)
	}
	for _, a := range indi.Attributes {
		citations = append(citations, a.SourceCitations...)
	}
	return append(citations, associationsCitations(individualAssociations(indi))...)
}

// associationsCitations returns the source citations under assocs (#1981).
func associationsCitations(assocs []*gedcom.Association) []*gedcom.SourceCitation {
	var citations []*gedcom.SourceCitation
	for _, a := range assocs {
		citations = append(citations, a.SourceCitations...)
	}
	return citations
}

// familyCitations returns the source citations written under fam, as
// individualCitations does for an individual.
func familyCitations(fam *gedcom.Family) []*gedcom.SourceCitation {
	citations := slices.Clone(fam.SourceCitations)
	for _, e := range fam.Events {
		citations = append(citations, e.SourceCitations...)
	}
	for _, a := range fam.Attributes {
		citations = append(citations, a.SourceCitations...)
	}
	return append(citations, associationsCitations(familyAssociations(fam))...)
}

// individualAssociations returns the associations written under indi, its
// events' and attributes' first, counted from what is built as its citations
// are, so one whose associate is not exported is not counted (#2000).
func individualAssociations(indi *gedcom.Individual) []*gedcom.Association {
	var assocs []*gedcom.Association
	for _, e := range indi.Events {
		assocs = append(assocs, e.Associations...)
	}
	for _, a := range indi.Attributes {
		assocs = append(assocs, a.Associations...)
	}
	return append(assocs, indi.Associations...)
}

// familyAssociations returns the associations written under fam, as
// individualAssociations does for an individual. No family attribute is
// exported, so none has any.
func familyAssociations(fam *gedcom.Family) []*gedcom.Association {
	var assocs []*gedcom.Association
	for _, e := range fam.Events {
		assocs = append(assocs, e.Associations...)
	}
	return append(assocs, fam.Associations...)
}

// toGedcomSourceCitations converts a slice of CitationReadModel to gedcom.SourceCitation slice.
// citationAPIDs supplies each citation's Ancestry APID; it may be nil. Each
// citation takes the media links placed under it.
func toGedcomSourceCitations(citations []repository.CitationReadModel, sourceXrefs map[uuid.UUID]string, citationAPIDs map[uuid.UUID]*gedcom.AncestryAPID, placed *placedMedia) []*gedcom.SourceCitation {
	var result []*gedcom.SourceCitation

	for _, cit := range citations {
		srcXref, ok := sourceXrefs[cit.SourceID]
		if !ok {
			continue
		}

		citation := &gedcom.SourceCitation{
			SourceXRef: srcXref,
		}

		if cit.Page != "" {
			citation.Page = cit.Page
		}

		// QUAY (quality) - only when a rating maps; a nil Quality writes no
		// QUAY line, whereas &0 would assert "unreliable evidence".
		if q, ok := mapGPSToGedcomQuality(cit.SourceQuality, cit.InformantType, cit.EvidenceType); ok {
			citation.Quality = &q
		}

		// DATA with the entry date and the quoted text (#1853)
		if cit.EntryDate != "" || cit.QuotedText != "" {
			citation.Data = &gedcom.SourceCitationData{Date: cit.EntryDate}
			if cit.QuotedText != "" {
				citation.Data.Text = []*gedcom.SourceText{{Value: cit.QuotedText}}
			}
		}

		// The analysis is the citation's NOTEs; its pointers are remapped by
		// remapCitations once the record is built (#1853).
		citation.NoteXRefs, citation.InlineNotes = splitNotes(cit.Analysis)

		citation.AncestryAPID = citationAPIDs[cit.ID]
		citation.Media = placed.take(mediaSlot{ownerID: cit.FactOwnerID, citationID: cit.ID})
		citation.Tags = extensionRestrictionTags(cit.Restriction)
		setCitationExtensions(citation, cit.GedcomExtensions)

		result = append(result, citation)
	}

	return result
}

// hasBirthField, hasDeathField and hasMarriageField report whether the
// person's birth or death, or the family's marriage, held on the record itself
// rather than as a life event, is exported.
func hasBirthField(p repository.PersonReadModel) bool {
	return p.BirthDateRaw != "" || toGedcomPlace(p.BirthPlace, p.BirthPlaceLat, p.BirthPlaceLong) != nil || p.BirthNotes != "" || p.BirthTypeDetail != ""
}

func hasDeathField(p repository.PersonReadModel) bool {
	return p.DeathDateRaw != "" || toGedcomPlace(p.DeathPlace, p.DeathPlaceLat, p.DeathPlaceLong) != nil || p.DeathNotes != "" || p.DeathTypeDetail != ""
}

func hasMarriageField(f repository.FamilyReadModel) bool {
	return f.RelationshipType == domain.RelationMarriage || f.MarriageDateRaw != "" ||
		toGedcomPlace(f.MarriagePlace, f.MarriagePlaceLat, f.MarriagePlaceLong) != nil || f.MarriageNotes != "" || f.MarriageTypeDetail != ""
}

// toGedcomPlace returns the PLAC of a record's place text and own pair, nil
// when it has neither. A pair with no text is written under a valueless PLAC,
// the shape it was imported from, rather than dropped (#1807). A half pair
// (only a latitude or only a longitude) is written as held, under a MAP with
// that half alone (#1862).
func toGedcomPlace(place string, lat, long *string) *gedcom.PlaceDetail {
	latitude, longitude := derefString(lat), derefString(long)
	if place == "" && latitude == "" && longitude == "" {
		return nil
	}
	detail := &gedcom.PlaceDetail{Name: place}
	if latitude != "" || longitude != "" {
		detail.Coordinates = &gedcom.Coordinates{Latitude: latitude, Longitude: longitude}
	}
	return detail
}

// derefString returns *s, or "" when s is nil.
func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// namesRecord reports whether one of the citations names the birth, death or
// marriage held on the owner's record (fact_id = the owner's ID, #1319). Such
// a citation is exported under that event even when the record holds nothing
// else of it, as with a bare "1 BIRT" carrying only a SOUR.
func namesRecord(citations []repository.CitationReadModel, ownerID uuid.UUID) bool {
	return slices.ContainsFunc(citations, func(c repository.CitationReadModel) bool { return c.FactID != nil && *c.FactID == ownerID })
}

// fieldCitations returns the citations of a birth, death or marriage held on
// the person or family record: those of its fact type not linked to one of
// the owner's life events, such as a NO BIRT (#1300). That is the ones naming
// the record itself (#1319) and those with no fact_id.
func fieldCitations(citations []repository.CitationReadModel, events []repository.EventReadModel) []repository.CitationReadModel {
	var result []repository.CitationReadModel
	for _, c := range citations {
		if c.FactID != nil && slices.ContainsFunc(events, func(e repository.EventReadModel) bool { return e.ID == *c.FactID }) {
			continue
		}
		result = append(result, c)
	}
	return result
}

// mergeableBirthEvents splits the person's events into the dateless,
// placeless (no name, no coordinates) birth life events that hold nothing but notes, a description and
// citations, and the rest. With a record birth the importer drops a bare
// "1 BIRT Y" and reads a later BIRT with notes as a birth life event
// (recordEvent), so the exporter writes the first into the record's BIRT, and
// the file has one birth (#1714). One with an age, cause or address stays a
// BIRT of its own, as the importer keeps it (eventDetail), unless it holds the
// record BIRT's own detail (writeRecordDetail).
func mergeableBirthEvents(events []repository.EventReadModel) (merged, rest []repository.EventReadModel) {
	for _, e := range events {
		if e.FactType == domain.FactPersonBirth && !e.IsNegated && e.DateRaw == "" && e.Place == "" &&
			e.PlaceLat == nil && e.PlaceLong == nil &&
			e.TypeDetail == "" && e.Cause == "" && e.Age == "" && (e.Address == nil || e.Address.IsEmpty()) {
			merged = append(merged, e)
			continue
		}
		rest = append(rest, e)
	}
	return merged, rest
}

// writeRecordDetail writes into the record's BIRT or MARR (into) the age,
// cause and address of the life event of factType marked as holding them,
// which the importer keeps for the record's own (recordDetailEvent), with the
// event's citations and media, and returns events without it, so the
// record's event keeps its detail through a round trip. Like
// mergeableDeathDetails, it takes the marked event only while it holds
// nothing else: one that now has a date, place, notes, TYPE or descriptor
// stays an event of its own.
func writeRecordDetail(into *gedcom.Event, events []repository.EventReadModel, factType domain.FactType, sourceXrefs map[uuid.UUID]string, citationAPIDs map[uuid.UUID]*gedcom.AncestryAPID, placed *placedMedia, assocs *eventAssociations, readStore repository.ReadModelStore, ctx context.Context) []repository.EventReadModel {
	i := recordDetailIndex(events, factType)
	if i < 0 {
		return events
	}
	detail := toGedcomEvent(events[i], true, sourceXrefs, citationAPIDs, placed, assocs, readStore, ctx)
	into.Associations = append(into.Associations, detail.Associations...)
	into.Age, into.Cause = detail.Age, detail.Cause
	setEventAddress(into, events[i].Address)
	into.SourceCitations = append(into.SourceCitations, detail.SourceCitations...)
	into.Media = placed.join(into.Media, detail.Media, events[i].OwnerID)
	into.Tags = append(into.Tags, detail.Tags...)
	return slices.Delete(slices.Clone(events), i, i+1)
}

// recordDetailIndex returns the index in events of the life event of
// factType marked as holding the record BIRT's or MARR's own detail that
// writeRecordDetail writes into it, or -1.
func recordDetailIndex(events []repository.EventReadModel, factType domain.FactType) int {
	return slices.IndexFunc(events, func(e repository.EventReadModel) bool {
		return e.HoldsRecordDetail && e.FactType == factType && !e.IsNegated && e.DateRaw == "" && e.Place == "" &&
			e.PlaceLat == nil && e.PlaceLong == nil && e.Notes == "" && e.TypeDetail == "" && e.Description == ""
	})
}

// mergeableDeathDetails splits the person's events into the dateless,
// placeless (no name, no coordinates) death life events that hold nothing but
// a cause, age, address or description, which the importer keeps for the DEAT
// the person record holds (deathLifeEvents), and the rest. The exporter
// writes the first into the record's DEAT, so the file has one death (#1706).
// Like the importer, it takes them in order and leaves among the rest one
// whose detail conflicts with those taken before it, so none is dropped. It
// takes first the event marked as holding the record DEAT's own detail, so
// that detail stays in the record's DEAT whatever the order of the events'
// IDs, which a re-import renews (#1721).
func mergeableDeathDetails(events []repository.EventReadModel) (merged, rest []repository.EventReadModel) {
	order := make([]int, len(events))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		switch {
		case events[a].HoldsRecordDetail == events[b].HoldsRecordDetail:
			return 0
		case events[a].HoldsRecordDetail:
			return -1
		}
		return 1
	})
	taken := make([]bool, len(events))
	conflicts := func(a, b string) bool { return a != "" && b != "" && a != b }
	var cause, age, description string
	var address *domain.Address
	for _, i := range order {
		e := events[i]
		if e.FactType != domain.FactPersonDeath || e.IsNegated || e.DateRaw != "" || e.Place != "" ||
			e.PlaceLat != nil || e.PlaceLong != nil ||
			e.Notes != "" || e.TypeDetail != "" ||
			conflicts(cause, e.Cause) || conflicts(age, e.Age) || conflicts(description, e.Description) ||
			address != nil && e.Address != nil && !address.Equal(e.Address) {
			continue
		}
		cause, age, description = cmp.Or(cause, e.Cause), cmp.Or(age, e.Age), cmp.Or(description, e.Description)
		if address == nil {
			address = e.Address
		}
		merged = append(merged, e)
		taken[i] = true
	}
	// The rest keep the read model's order.
	for i, e := range events {
		if !taken[i] {
			rest = append(rest, e)
		}
	}
	return merged, rest
}

// occurrenceFlagFactTypes holds the fact types of the named event tags the
// importer maps, whose line value is the [Y|<NULL>] occurrence flag: all but
// a generic EVEN, whose value is its descriptor, and RESI, which GEDCOM
// defines as an attribute although it is stored as a life event.
var occurrenceFlagFactTypes = func() map[domain.FactType]bool {
	set := make(map[domain.FactType]bool)
	for _, m := range []map[gedcom.EventType]domain.FactType{individualEventFactTypes, familyEventFactTypes} {
		for tag, factType := range m {
			if tag != gedcom.EventResidence && tag != gedcom.EventGeneric {
				set[factType] = true
			}
		}
	}
	return set
}()

// toGedcomEvent converts an EventReadModel to a gedcom.Event.
// fieldOwnsUnlinked is set when the owner also exports a birth, death or
// marriage of the event's fact type from its own record; citations with no
// fact_id are then written under that one only (#1300). They are mostly
// citations of that record event, imported or created before #1319 marked
// those with the owner's ID.
func toGedcomEvent(event repository.EventReadModel, fieldOwnsUnlinked bool, sourceXrefs map[uuid.UUID]string, citationAPIDs map[uuid.UUID]*gedcom.AncestryAPID, placed *placedMedia, assocs *eventAssociations, readStore repository.ReadModelStore, ctx context.Context) *gedcom.Event {
	tagName := FactTypeTag(event.FactType)
	if tagName == "" {
		return nil // Skip unknown event types
	}

	ge := &gedcom.Event{
		Type: gedcom.EventType(tagName),
	}

	// Set negative assertion flag for GEDCOM 7.0 NO tags
	ge.IsNegative = event.IsNegated

	if event.DateRaw != "" {
		ge.Date = event.DateRaw
	}

	ge.PlaceDetail = toGedcomPlace(event.Place, event.PlaceLat, event.PlaceLong)

	setEventAddress(ge, event.Address)

	// Only a generic EVEN carries a descriptor on its own line; a named event
	// tag's payload is the [Y|<NULL>] flag (#1276), so GEDCOM has no slot for
	// a named event's description. It is written as the event's last inline
	// NOTE (#1283, #1859). Re-import
	// reads that NOTE into notes, not description, and the next export writes
	// the same NOTE, so the text moves field once and is never duplicated.
	ge.NoteXRefs, ge.InlineNotes = splitNotes(event.Notes)
	if ge.Type == gedcom.EventGeneric {
		ge.Description = event.Description
	} else {
		ge.InlineNotes = appendNote(ge.InlineNotes, event.Description)
	}
	ge.EventTypeDetail = event.TypeDetail
	// A named event with no date or place is written with the "Y" flag
	// asserting that it happened, as in "1 BURI Y" (#1436, #1454). On import,
	// see bareDeath and bareBirth.
	if occurrenceFlagFactTypes[event.FactType] && !ge.IsNegative && ge.Date == "" && ge.PlaceDetail == nil {
		ge.Occurred = true
	}

	if event.Cause != "" {
		ge.Cause = event.Cause
	}

	if event.Age != "" {
		ge.Age = event.Age
	}

	ge.Media = placed.take(factSlot(event.OwnerID, event.FactType, event.ID))
	ge.Associations = assocs.take(factSlot(event.OwnerID, event.FactType, event.ID)) // #1981
	ge.Tags = extensionTags(event.GedcomExtensions, "")                              // written after the typed fields (#1858)

	// Fetch and add this event's citations: not those of another event of
	// the same fact type (#1294) or of the birth, death or marriage held on
	// the owner's record (#1319)
	if readStore != nil {
		citations, _ := readStore.GetCitationsForFactInstance(ctx, domain.MainBranchID, event.FactType, event.OwnerID, event.ID)
		if fieldOwnsUnlinked {
			citations = slices.DeleteFunc(citations, func(c repository.CitationReadModel) bool { return c.FactID == nil })
		}
		ge.SourceCitations = toGedcomSourceCitations(citations, sourceXrefs, citationAPIDs, placed)
	}

	return ge
}

// setEventAddress writes addr into ge: its text as the ADDR structure, if
// it has any, and its phone, email, fax and web address as the event's PHON,
// EMAIL, FAX and WWW (#1855).
func setEventAddress(ge *gedcom.Event, addr *domain.Address) {
	if addr.IsEmpty() {
		return
	}
	if a := convertDomainAddressToGedcom(addr); *a != (gedcom.Address{}) {
		ge.Address = a
	}
	ge.Phone, ge.Email, ge.Fax, ge.Website = addr.Phones(), addr.Emails(), addr.Faxes(), addr.Websites()
}

// convertDomainAddressToGedcom converts a domain.Address to a gedcom.Address.
func convertDomainAddressToGedcom(addr *domain.Address) *gedcom.Address {
	if addr == nil {
		return nil
	}
	// The address text goes in Full, the ADDR payload: the encoder writes the
	// ADDR value from Full alone, and GEDCOM 7.0 has no ADR1-ADR3.
	var lines []string
	for _, line := range []string{addr.Line1, addr.Line2, addr.Line3} {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return &gedcom.Address{
		Full:       strings.Join(lines, "\n"),
		City:       addr.City,
		State:      addr.State,
		PostalCode: addr.PostalCode,
		Country:    addr.Country,
	}
}

// toGedcomAttribute converts an AttributeReadModel to a gedcom.Attribute.
func toGedcomAttribute(attr repository.AttributeReadModel, sourceXrefs map[uuid.UUID]string, citationAPIDs map[uuid.UUID]*gedcom.AncestryAPID, placed *placedMedia, assocs *eventAssociations, readStore repository.ReadModelStore, ctx context.Context) *gedcom.Attribute {
	tagName := FactTypeTag(attr.FactType)
	if tagName == "" {
		return nil // Skip unknown attribute types
	}

	ga := &gedcom.Attribute{
		Type:       gedcom.AttributeType(tagName),
		Value:      attr.Value,
		TypeDetail: attr.TypeDetail,
	}

	if attr.DateRaw != "" {
		ga.Date = attr.DateRaw
	}

	ga.PlaceDetail = toGedcomPlace(attr.Place, attr.PlaceLat, attr.PlaceLong)

	ga.NoteXRefs, ga.InlineNotes = splitNotes(attr.Notes)
	ga.Media = placed.take(factSlot(attr.PersonID, attr.FactType, attr.ID))
	ga.Associations = assocs.take(factSlot(attr.PersonID, attr.FactType, attr.ID)) // #1981
	ga.Tags = extensionTags(attr.GedcomExtensions, "")                             // written after the typed fields (#1858)

	// The attribute's own citations, as a life event's: not those of another
	// attribute of the same fact type (#1294).
	if readStore != nil {
		citations, _ := readStore.GetCitationsForFactInstance(ctx, domain.MainBranchID, attr.FactType, attr.PersonID, attr.ID)
		ga.SourceCitations = toGedcomSourceCitations(citations, sourceXrefs, citationAPIDs, placed)
	}

	return ga
}

// toGedcomFamily converts a repository FamilyReadModel to a gedcom.Family entity.
// The encoder will automatically convert this to GEDCOM tags, handling CONT/CONC.
func toGedcomFamily(f repository.FamilyReadModel, personXrefs, sourceXrefs map[uuid.UUID]string, children []repository.FamilyChildReadModel, marriageCitations []repository.CitationReadModel, events []repository.EventReadModel, ldsOrdinances []repository.LDSOrdinanceReadModel, assocs *eventAssociations, citationAPIDs map[uuid.UUID]*gedcom.AncestryAPID, placed *placedMedia, readStore repository.ReadModelStore, ctx context.Context) *gedcom.Family {
	fam := &gedcom.Family{Restriction: string(f.Restriction)}
	fam.NoteXRefs, fam.InlineNotes = splitNotes(f.Notes)

	// Husband (Partner1)
	if f.Partner1ID != nil {
		if pXref, ok := personXrefs[*f.Partner1ID]; ok {
			fam.Husband = pXref
		}
	}

	// Wife (Partner2)
	if f.Partner2ID != nil {
		if pXref, ok := personXrefs[*f.Partner2ID]; ok {
			fam.Wife = pXref
		}
	}

	// Marriage event. Media placed under it alone do not write the MARR,
	// which would re-import the family as a marriage; they fall back to the
	// record (placed.leftover). Associations under it do (#1981): an ASSO on
	// the family record is not imported back.
	marriageSlot := factSlot(f.ID, domain.FactFamilyMarriage, f.ID)
	hasMarriage := hasMarriageField(f) || namesRecord(marriageCitations, f.ID) || assocs.has(marriageSlot) ||
		keepsExtensionsUnder(f.GedcomExtensions, gedcom.EventMarriage)
	if hasMarriage {
		marriageEvent := &gedcom.Event{Type: gedcom.EventMarriage, EventTypeDetail: f.MarriageTypeDetail, Media: placed.take(marriageSlot),
			Associations: assocs.take(marriageSlot),
			Tags:         extensionTags(f.GedcomExtensions, string(gedcom.EventMarriage))} // its kept extensions (#1858)
		marriageEvent.NoteXRefs, marriageEvent.InlineNotes = splitNotes(f.MarriageNotes)
		if f.MarriageDateRaw != "" {
			marriageEvent.Date = f.MarriageDateRaw
		}
		marriageEvent.PlaceDetail = toGedcomPlace(f.MarriagePlace, f.MarriagePlaceLat, f.MarriagePlaceLong)
		// Citations for marriage
		marriageEvent.SourceCitations = toGedcomSourceCitations(fieldCitations(marriageCitations, events), sourceXrefs, citationAPIDs, placed)
		events = writeRecordDetail(marriageEvent, events, domain.FactFamilyMarriage, sourceXrefs, citationAPIDs, placed, assocs, readStore, ctx)
		fam.Events = append(fam.Events, marriageEvent)
	}

	// Additional family events (divorce, annulment, engagement, etc.)
	for _, event := range events {
		fieldOwnsUnlinked := event.FactType == domain.FactFamilyMarriage && hasMarriage
		if gedcomEvent := toGedcomEvent(event, fieldOwnsUnlinked, sourceXrefs, citationAPIDs, placed, assocs, readStore, ctx); gedcomEvent != nil {
			fam.Events = append(fam.Events, gedcomEvent)
		}
	}

	// Children
	for _, c := range children {
		if pXref, ok := personXrefs[c.PersonID]; ok {
			fam.Children = append(fam.Children, pXref)
			if link, ok := childLinkOf(pXref, c.GedcomExtensions); ok {
				fam.ChildLinks = append(fam.ChildLinks, link) // the CHIL's _FREL and _MREL (#1858)
			}
			if ext, ok := childExtensionOf(pXref, c.GedcomExtensions); ok {
				fam.ChildExtensions = append(fam.ChildExtensions, ext) // its other extensions (#1858)
			}
		}
	}

	// LDS ordinances (SLGS - sealing to spouse)
	for _, ord := range ldsOrdinances {
		if ord.Type == domain.LDSSealingSpouse {
			fam.LDSOrdinances = append(fam.LDSOrdinances, toGedcomLDSOrdinance(ord, ""))
		}
	}

	// Associations of an event not written go on the record (#2000), where
	// only GEDCOM 7.0 has an ASSO; a downgrade reports them as data loss.
	fam.Associations = assocs.rest()

	return fam
}

// mapGPSToGedcomQuality maps GPS quality terms to GEDCOM QUAY values (0-3).
// ok is false when no rating maps, so the caller writes no QUAY line.
// This is the reverse of mapGedcomQualityToGPS in importer.go
// TODO: sourceQuality is reserved for future use when GEDCOM quality mapping is enhanced
func mapGPSToGedcomQuality(_ domain.SourceQuality, informantType domain.InformantType, evidenceType domain.EvidenceType) (quay int, ok bool) {
	// Priority: evidenceType > informantType > sourceQuality
	// QUAY 3 = Direct and primary evidence
	if evidenceType == domain.EvidenceDirect && informantType == domain.InformantPrimary {
		return 3, true
	}
	// QUAY 2 = Secondary evidence (informant type)
	if informantType == domain.InformantSecondary {
		return 2, true
	}
	// QUAY 1 = Questionable/Indirect evidence
	if evidenceType == domain.EvidenceIndirect {
		return 1, true
	}
	// Negative evidence writes no QUAY (not QUAY 0): pre-v3 imports stored
	// every QUAY-less citation as EvidenceNegative, and those spurious
	// negatives are indistinguishable from a genuine QUAY 0.
	// Default: no quality specified
	return 0, false
}

// xrefAllocator gives every exported record a distinct xref. A record keeps
// its stored GedcomXref when that is a valid pointer no other record has
// taken; otherwise it gets a generated one that skips every stored xref of any
// record type and every xref already given out (#1177).
//
// A stored xref can be invalid: 5.5.1 imports keep `@N 1@` verbatim and an
// API-supplied gedcom_xref is not validated. A space would fail the strict 7.0
// re-parse in encodeDowngraded, and a line break would fail the encoder
// (encoder.ErrLineBreak, gedcom-go#466) or forge a GEDCOM line.
type xrefAllocator struct {
	reserved map[string]bool // valid stored xrefs of every record type
	taken    map[string]bool // xrefs already given to a record
}

// newXrefAllocator reserves every valid xref in stored.
func newXrefAllocator(stored []string) *xrefAllocator {
	a := &xrefAllocator{reserved: map[string]bool{}, taken: map[string]bool{}}
	for _, xref := range stored {
		if gedcom.IsPointerXRef(xref) {
			a.reserved[xref] = true
		}
	}
	return a
}

// assign returns the xref for a record with the given stored xref: stored
// itself when it is valid and still free, otherwise the first @<prefix><n>@,
// counting up from n, that is neither reserved nor taken.
func (a *xrefAllocator) assign(stored, prefix string, n int) string {
	if gedcom.IsPointerXRef(stored) && !a.taken[stored] {
		a.taken[stored] = true
		return stored
	}
	xref := fmt.Sprintf("@%s%d@", prefix, n)
	for a.reserved[xref] || a.taken[xref] {
		n++
		xref = fmt.Sprintf("@%s%d@", prefix, n)
	}
	a.taken[xref] = true
	return xref
}

// stableXrefHexLen is how many hex digits of a record's ID make its derived
// xref: 48 random bits of a v4 UUID keep a chance collision negligible while
// the xref stays within GEDCOM 5.5.1's 20-character limit.
const stableXrefHexLen = 12

// assignStable is assign for a record whose generated xref must not depend on
// the other records: in place of a count it uses @<prefix><hex>@, the last
// stableXrefHexLen hex digits of id in upper case (GEDCOM 7.0 xrefs allow no
// lower case). Only if that is reserved or taken does it fall back to a count.
func (a *xrefAllocator) assignStable(stored, prefix string, id uuid.UUID) string {
	if gedcom.IsPointerXRef(stored) && !a.taken[stored] {
		a.taken[stored] = true
		return stored
	}
	idHex := strings.ToUpper(strings.ReplaceAll(id.String(), "-", ""))
	hex := idHex[len(idHex)-stableXrefHexLen:]
	if xref := "@" + prefix + hex + "@"; !a.reserved[xref] && !a.taken[xref] {
		a.taken[xref] = true
		return xref
	}
	return a.assign("", prefix, 1)
}

// pointerTargets resolves pointers to one record type (NOTE or REPO) that the
// read model keeps as the target's raw stored xref, to the xref that target
// is exported under. A pointer resolves against records of that type only, so
// a NOTE pointer never lands on a SOUR that shares its stored xref (#1228).
// When several records of the type share a stored xref the pointer is
// ambiguous: it resolves to the first and the export records a warning.
type pointerTargets struct {
	recordType string
	exported   map[string]string // stored xref -> export xref of the first record holding it
	holders    map[string]int    // stored xref -> number of records holding it
	warned     map[string]bool
	warnings   *[]string
}

func newPointerTargets(recordType string, warnings *[]string) *pointerTargets {
	return &pointerTargets{
		recordType: recordType,
		exported:   map[string]string{},
		holders:    map[string]int{},
		warned:     map[string]bool{},
		warnings:   warnings,
	}
}

// add records that the record stored as stored is exported as exported.
func (t *pointerTargets) add(stored, exported string) {
	if stored == "" {
		return
	}
	if t.holders[stored] == 0 {
		t.exported[stored] = exported
	}
	t.holders[stored]++
}

// remap rewrites v, or each sep-separated part of v, that is the stored xref
// of a record of this type to that record's export xref. One Notes value can
// hold several NOTE pointers: the importer joins a record's with noteJoin and
// an association's with "\n".
func (t *pointerTargets) remap(v, sep string) string {
	return renameXrefs(v, sep, t.resolve)
}

// resolve returns the export xref of the record stored as stored.
func (t *pointerTargets) resolve(stored string) (string, bool) {
	xref, ok := t.exported[stored]
	if ok && t.holders[stored] > 1 && !t.warned[stored] {
		t.warned[stored] = true
		*t.warnings = append(*t.warnings, fmt.Sprintf(
			// %q: a stored xref is not validated and can hold a line break.
			"%d %s records share the xref %q; pointers to it were linked to the first of them (exported as %s)",
			t.holders[stored], t.recordType, stored, xref))
	}
	return xref, ok
}

// remapNotes is remap for a Notes value of the record exported as owner (for
// example "INDI @I1@"), and drops each part that is a pointer to no exported
// record with a warning naming owner and the pointer. Such a pointer comes
// from a broken NOTE reference kept by import or a note deleted since: left
// in, 5.5.1 writes a dangling NOTE pointer and 7.0, whose NOTE takes text,
// writes the text "@N9@" (#1353).
func (t *pointerTargets) remapNotes(v, sep, owner string) string {
	if xref, ok := t.resolve(v); ok {
		return xref
	}
	parts, sep := splitParts(v, sep)
	kept := parts[:0]
	for _, part := range parts {
		if xref, ok := t.resolve(part); ok {
			kept = append(kept, xref)
			continue
		}
		if gedcom.IsPointerXRef(part) {
			*t.warnings = append(*t.warnings, fmt.Sprintf(
				"%s points to %s %s, which is not in the export; the pointer was dropped",
				owner, t.recordType, part))
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, sep)
}

// remapCitations remaps the NOTE pointers of each citation written under the
// record exported as owner, in place, as remapNotes does (#1853).
func (t *pointerTargets) remapCitations(citations []*gedcom.SourceCitation, owner string) {
	for _, c := range citations {
		kept := c.NoteXRefs[:0]
		for _, ptr := range c.NoteXRefs {
			if xref := t.remapNotes(ptr, noteJoin, owner); xref != "" {
				kept = append(kept, xref)
			}
		}
		c.NoteXRefs = kept
	}
}

// remapEvents remaps the NOTE pointers in each event's Notes, in place.
func (t *pointerTargets) remapEvents(events []repository.EventReadModel, owner string) {
	for i := range events {
		events[i].Notes = t.remapNotes(events[i].Notes, noteJoin, owner)
	}
}

// remapOrdinances remaps the NOTE pointers in each LDS ordinance's Notes, in
// place (#1982).
func (t *pointerTargets) remapOrdinances(ordinances []repository.LDSOrdinanceReadModel, owner string) {
	for i := range ordinances {
		ordinances[i].Notes = t.remapNotes(ordinances[i].Notes, noteJoin, owner)
	}
}

// renameXrefs replaces v, or else each sep-separated part of v, for which
// rename reports a new value. v is tried whole first because an invalid
// stored xref can contain sep.
func renameXrefs(v, sep string, rename func(string) (string, bool)) string {
	if xref, ok := rename(v); ok {
		return xref
	}
	parts, sep := splitParts(v, sep)
	for i, part := range parts {
		if xref, ok := rename(part); ok {
			parts[i] = xref
		}
	}
	return strings.Join(parts, sep)
}

// splitParts splits v on sep, the separator v's parts were joined with, and
// returns the parts and that separator. A Notes value (sep noteJoin) with
// one note, or written before noteJoin was domain.NoteSeparator, joins its
// parts with a blank line instead (domain.NoteJoinOf).
func splitParts(v, sep string) ([]string, string) {
	if sep == noteJoin {
		sep = domain.NoteJoinOf(v)
	}
	return strings.Split(v, sep), sep
}

// splitNotes splits a stored Notes value back into the NOTE pointers and the
// inline notes that GEDCOM models as separate lists (#1201, #1178): each of
// its notes (domain.SplitNotes) that is a valid pointer is a NOTE pointer,
// and each other one an inline NOTE of its own (#1859), without the escape
// that keeps text from reading as a pointer (#1926). The encoder writes
// every pointer ahead of the inline notes, so text interleaved with pointers
// keeps its own NOTE but not its place.
func splitNotes(notes string) (xrefs, inline []string) {
	for _, note := range domain.SplitNotes(notes) {
		if gedcom.IsPointerXRef(note) {
			xrefs = append(xrefs, note)
		} else {
			inline = append(inline, domain.UnescapeNoteText(note))
		}
	}
	return xrefs, inline
}

// splitAssociationNotes splits an association's Notes value, its NOTE
// values joined with associationNoteJoin, into its NOTE pointers and inline
// text: each line that is a valid pointer is a NOTE pointer, and each run of
// other lines between pointers one inline note, unescaped as in splitNotes.
func splitAssociationNotes(notes string) (xrefs, inline []string) {
	if notes == "" {
		return nil, nil
	}
	var text []string
	flush := func() {
		if len(text) > 0 {
			inline = append(inline, domain.UnescapeNoteText(strings.Join(text, associationNoteJoin)))
			text = nil
		}
	}
	for _, line := range strings.Split(notes, associationNoteJoin) {
		if gedcom.IsPointerXRef(line) {
			flush()
			xrefs = append(xrefs, line)
		} else {
			text = append(text, line)
		}
	}
	flush()
	return xrefs, inline
}

// appendNote appends text, when it is not empty, to inline as a NOTE of its
// own.
func appendNote(inline []string, text string) []string {
	if text == "" {
		return inline
	}
	return append(inline, text)
}

// formatGedcomName builds a NAME value from a name's parts, the same for every
// GEDCOM version: domain.JoinPersonName's order, with the surname and its
// prefix between slashes ("Dr. Hans /von Example/ Jr."). A name with no
// surname gets no slashes, except where a part holds a slash of its own, which
// would read back as a surname, and where there are no parts at all, since a
// NAME value may not be empty: both end in "//" (docs/CONVENTIONS.md "Person
// names").
//
// A file that gives NPFX, SPFX or NSFX but no GIVN or SURN is imported with
// that text in the given name or surname too. The value must not say it twice,
// so a prefix or suffix is left out where the text beside it already holds it.
func formatGedcomName(namePrefix, givenName, surnamePrefix, surname, nameSuffix string) string {
	if startsWithWords(givenName, namePrefix) {
		namePrefix = ""
	}
	if endsWithWords(givenName, nameSuffix) || endsWithWords(surname, nameSuffix) {
		nameSuffix = ""
	}
	if surname == "" {
		// The given name may hold the whole name ("Paul van Dyke").
		if strings.Contains(" "+givenName+" ", " "+surnamePrefix+" ") {
			surnamePrefix = ""
		}
		value := domain.JoinPersonName(namePrefix, givenName, surnamePrefix, "", nameSuffix)
		if value == "" {
			return "//"
		}
		if strings.Contains(value, "/") {
			return value + " //"
		}
		return value
	}
	if startsWithWords(surname, surnamePrefix) || endsWithWords(givenName, surnamePrefix) {
		surnamePrefix = ""
	}
	surname = domain.JoinPersonName("", "", surnamePrefix, surname, "")
	return domain.JoinPersonName(namePrefix, givenName, "", "/"+surname+"/", nameSuffix)
}

// startsWithWords reports whether text is words, or begins with them.
func startsWithWords(text, words string) bool {
	return strings.HasPrefix(text+" ", words+" ")
}

// endsWithWords reports whether text is words, or ends with them.
func endsWithWords(text, words string) bool {
	return strings.HasSuffix(" "+text, " "+words)
}

// sortNamesByPrimary sorts names with primary name first.
func sortNamesByPrimary(names []repository.PersonNameReadModel) []repository.PersonNameReadModel {
	// Simple stable sort: primary first
	sort.SliceStable(names, func(i, j int) bool {
		// Primary names come first
		if names[i].IsPrimary && !names[j].IsPrimary {
			return true
		}
		return false
	})
	return names
}

// religiousNamePhrase is the TYPE PHRASE a religious name is written with in
// GEDCOM 7.0, whose name-type enumeration has no RELIGIOUS (#1983).
const religiousNamePhrase = "religious"

// mapNameTypeToGedcom returns the TYPE value and PHRASE a name of nameType
// with the type phrase phrase is written with at version. GEDCOM 5.x writes
// the type in lower case; 7.0 writes its enumeration value (AKA, BIRTH,
// IMMIGRANT, MAIDEN, MARRIED, OTHER, PROFESSIONAL) in upper case, and a
// religious name as OTHER with the PHRASE "religious" unless it has its own
// phrase. An untyped name has no TYPE, so no PHRASE either.
func mapNameTypeToGedcom(nameType domain.NameType, phrase string, version gedcom.Version) (value, typePhrase string) {
	if nameType == "" {
		return "", ""
	}
	if version != gedcom.Version70 {
		return string(nameType), phrase
	}
	if nameType == domain.NameTypeReligious {
		if phrase == "" {
			phrase = religiousNamePhrase
		}
		return "OTHER", phrase
	}
	return strings.ToUpper(string(nameType)), phrase
}

// typeNames writes each name's TYPE and PHRASE as version does. The
// document's names are built in their 5.x form (toGedcomPersonalName), since
// the version is chosen from the built document; this maps each back to its
// domain type and writes it for version.
func typeNames(doc *gedcom.Document, version gedcom.Version) {
	for _, rec := range doc.Records {
		indi, ok := rec.GetIndividual()
		if !ok {
			continue
		}
		for _, name := range indi.Names {
			nameType, phrase := mapNameType(name.Type, name.TypePhrase)
			name.Type, name.TypePhrase = mapNameTypeToGedcom(nameType, phrase, version)
		}
	}
}

// FactTypeTag maps a FactType to its corresponding GEDCOM tag string.
// Returns an empty string for unknown or unmappable types.
func FactTypeTag(factType domain.FactType) string {
	switch factType {
	// Person events
	case domain.FactPersonBirth:
		return "BIRT"
	case domain.FactPersonDeath:
		return "DEAT"
	case domain.FactPersonBurial:
		return "BURI"
	case domain.FactPersonCremation:
		return "CREM"
	case domain.FactPersonBaptism:
		return "BAPM"
	case domain.FactPersonChristening:
		return "CHR"
	case domain.FactPersonEmigration:
		return "EMIG"
	case domain.FactPersonImmigration:
		return "IMMI"
	case domain.FactPersonNaturalization:
		return "NATU"
	case domain.FactPersonCensus:
		return "CENS"
	case domain.FactPersonAdoption:
		return "ADOP"
	case domain.FactPersonBarMitzvah:
		return "BARM"
	case domain.FactPersonBasMitzvah:
		return "BASM"
	case domain.FactPersonBlessing:
		return "BLES"
	case domain.FactPersonAdultChristening:
		return "CHRA"
	case domain.FactPersonConfirmation:
		return "CONF"
	case domain.FactPersonFirstCommunion:
		return "FCOM"
	case domain.FactPersonGraduation:
		return "GRAD"
	case domain.FactPersonRetirement:
		return "RETI"
	case domain.FactPersonOrdination:
		return "ORDN"
	case domain.FactPersonProbate:
		return "PROB"
	case domain.FactPersonWill:
		return "WILL"
	case domain.FactPersonGenericEvent:
		return string(gedcom.EventGeneric)
	// Person attributes
	case domain.FactPersonOccupation:
		return "OCCU"
	case domain.FactPersonResidence:
		return "RESI"
	case domain.FactPersonEducation:
		return "EDUC"
	case domain.FactPersonReligion:
		return "RELI"
	case domain.FactPersonTitle:
		return "TITL"
	case domain.FactPersonPhysicalDescription:
		return "DSCR"
	case domain.FactPersonNationality:
		return "NATI"
	case domain.FactPersonCaste:
		return "CAST"
	case domain.FactPersonProperty:
		return "PROP"
	case domain.FactPersonSocialSecurityNumber:
		return "SSN"
	case domain.FactPersonIdentificationNumber:
		return "IDNO"
	case domain.FactPersonChildrenCount:
		return "NCHI"
	case domain.FactPersonMarriageCount:
		return "NMR"
	case domain.FactPersonGenericFact:
		return "FACT"
	// Family events
	case domain.FactFamilyMarriage:
		return "MARR"
	case domain.FactFamilyDivorce:
		return "DIV"
	case domain.FactFamilyMarriageBann:
		return "MARB"
	case domain.FactFamilyMarriageContract:
		return "MARC"
	case domain.FactFamilyMarriageLicense:
		return "MARL"
	case domain.FactFamilyMarriageSettlement:
		return "MARS"
	case domain.FactFamilyAnnulment:
		return "ANUL"
	case domain.FactFamilyEngagement:
		return "ENGA"
	case domain.FactFamilyDivorceFiling:
		return "DIVF"
	case domain.FactFamilyCensus:
		return "CENS"
	case domain.FactFamilyResidence:
		return "RESI"
	case domain.FactFamilyGenericEvent:
		return string(gedcom.EventGeneric)
	default:
		return ""
	}
}

// toGedcomNoteRecord converts a repository NoteReadModel to a top-level GEDCOM
// note record. A note carrying GEDCOM 7.0 metadata (MIME media type, language
// tag, or translations) becomes an SNOTE record; a plain note becomes a NOTE
// record for GEDCOM 5.5.1 compatibility.
//
// The note text lives on the level-0 record line, with any additional lines
// emitted as CONT subordinates. SNOTE tags are built directly (rather than via
// the gedcom.SharedNote entity) so that the CONT continuation precedes the
// MIME/LANG/TRAN substructures, which the encoder's entity conversion cannot
// guarantee.
func toGedcomNoteRecord(xref string, n repository.NoteReadModel) *gedcom.Record {
	if n.MIME == "" && n.Language == "" && len(n.Translations) == 0 {
		// Value stays empty so the encoder derives the level-0 line and the
		// CONT/CONC continuation from Note.Text (enforcing MaxLineLength).
		return &gedcom.Record{
			XRef:   xref,
			Type:   gedcom.RecordTypeNote,
			Entity: &gedcom.Note{Text: n.Text, Tags: extensionRestrictionTags(n.Restriction)},
		}
	}

	firstLine, contLines := splitNoteText(n.Text)
	var tags []*gedcom.Tag
	for _, line := range contLines {
		tags = append(tags, &gedcom.Tag{Level: 1, Tag: "CONT", Value: line})
	}
	if n.MIME != "" {
		tags = append(tags, &gedcom.Tag{Level: 1, Tag: "MIME", Value: n.MIME})
	}
	if n.Language != "" {
		tags = append(tags, &gedcom.Tag{Level: 1, Tag: "LANG", Value: n.Language})
	}
	tags = append(tags, extensionRestrictionTags(n.Restriction)...)
	for _, tran := range n.Translations {
		tranFirst, tranCont := splitNoteText(tran.Text)
		tags = append(tags, &gedcom.Tag{Level: 1, Tag: "TRAN", Value: tranFirst})
		for _, line := range tranCont {
			tags = append(tags, &gedcom.Tag{Level: 2, Tag: "CONT", Value: line})
		}
		if tran.MIME != "" {
			tags = append(tags, &gedcom.Tag{Level: 2, Tag: "MIME", Value: tran.MIME})
		}
		if tran.Language != "" {
			tags = append(tags, &gedcom.Tag{Level: 2, Tag: "LANG", Value: tran.Language})
		}
	}

	return &gedcom.Record{
		XRef:  xref,
		Type:  gedcom.RecordTypeSharedNote,
		Value: firstLine,
		Tags:  tags,
	}
}

// splitNoteText splits note text into the first line (written on the record's
// level-0 line) and the remaining lines (emitted as CONT continuation tags).
func splitNoteText(text string) (first string, rest []string) {
	lines := strings.Split(text, "\n")
	return lines[0], lines[1:]
}

// toGedcomSubmitter converts a repository SubmitterReadModel to a gedcom.Submitter entity.
// The encoder will automatically convert this to GEDCOM tags.
func toGedcomSubmitter(s repository.SubmitterReadModel) *gedcom.Submitter {
	subm := &gedcom.Submitter{
		Name:  s.Name,
		Phone: s.Phone,
		Email: s.Email,
	}

	// Convert address if present
	if s.Address != nil && !s.Address.IsEmpty() {
		subm.Address = convertDomainAddressToGedcom(s.Address)
	}

	// GEDCOM allows multiple languages, but we only store one
	if s.Language != "" {
		subm.Language = []string{s.Language}
	}

	return subm
}

// toGedcomRepository converts a repository RepositoryReadModel to a gedcom.Repository entity.
// The encoder will automatically convert this to GEDCOM tags (NAME, ADDR, NOTE).
func toGedcomRepository(r repository.RepositoryReadModel) *gedcom.Repository {
	repo := &gedcom.Repository{
		Name: r.Name,
	}

	// Convert address if present. PHON/EMAIL/FAX/WWW are siblings of ADDR on a
	// repository, so they are written from the Repository's own fields, and a
	// contact-only repository gets no empty ADDR line.
	if r.Address != nil && !r.Address.IsEmpty() {
		if addr := convertDomainAddressToGedcom(r.Address); *addr != (gedcom.Address{}) {
			repo.Address = addr
		}
		repo.Phone, repo.Email, repo.Fax, repo.Website = r.Address.Phones(), r.Address.Emails(), r.Address.Faxes(), r.Address.Websites()
	}

	// Notes - encoder handles CONT/CONC automatically for multiline text.
	repo.NoteXRefs, repo.InlineNotes = splitNotes(r.Notes)

	return repo
}

// toGedcomIndividualLDSOrdinances converts a person's individual ordinances
// (BAPL, CONL, ENDL, SLGC; not the family-level SLGS). An SLGC's family is
// written as its FAMC when that family is exported (#1857).
func toGedcomIndividualLDSOrdinances(ordinances []repository.LDSOrdinanceReadModel, familyXrefs map[uuid.UUID]string) []*gedcom.LDSOrdinance {
	var out []*gedcom.LDSOrdinance
	for _, ord := range ordinances {
		if !ord.Type.IsValid() || !ord.Type.IsIndividual() {
			continue
		}
		var famc string
		if ord.ParentFamilyID != nil {
			famc = familyXrefs[*ord.ParentFamilyID]
		}
		out = append(out, toGedcomLDSOrdinance(ord, famc))
	}
	return out
}

// toGedcomLDSOrdinance converts a repository LDSOrdinanceReadModel to a
// gedcom.LDSOrdinance; famc is the xref of an SLGC's family, or "".
func toGedcomLDSOrdinance(ord repository.LDSOrdinanceReadModel, famc string) *gedcom.LDSOrdinance {
	out := &gedcom.LDSOrdinance{
		Type:       gedcom.LDSOrdinanceType(ord.Type),
		Date:       ord.DateRaw,
		Temple:     ord.Temple,
		Place:      ord.Place,
		Status:     ord.Status,
		StatusDate: ord.StatusDate,
		StatusTime: ord.StatusTime,
		FamilyXRef: famc,
	}
	out.NoteXRefs, out.InlineNotes = splitNotes(ord.Notes)
	// An ordinance PLAC is written only from Place, so a pair with no place
	// name would not be written and would still force a 7.0 export.
	if ord.Place != "" {
		out.PlaceDetail = toGedcomPlace(ord.Place, ord.PlaceLat, ord.PlaceLong)
	}
	return out
}
