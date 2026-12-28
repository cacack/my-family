package memory

import (
	"bytes"
	"context"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// branchKey identifies a read-model row inside a specific branch's overlay
// (ADR-005). For single-row slice entities the id is the entity id; for
// collection slice entities (names, children, external ids) the id is the
// parent id and the value is that parent's whole bucket. The mainline uses
// branch == domain.MainBranchID; non-main branches hold copy-on-write shadow
// rows and tombstones layered over main.
type branchKey struct {
	branch domain.BranchID
	id     uuid.UUID
}

// resolveRow returns the overlay-resolved pointer for a single-row slice entity
// at (branch, id): the branch's own row when the branch has written one (a nil
// pointer is a tombstone), otherwise the main row. ok reports whether any row
// exists for the key (a tombstone counts as existing). When branch is
// MainBranchID only the main row is consulted, reproducing pre-branch behavior.
func resolveRow[T any](m map[branchKey]*T, branch domain.BranchID, id uuid.UUID) (row *T, ok bool) {
	if v, present := m[branchKey{branch, id}]; present {
		return v, true
	}
	if branch != domain.MainBranchID {
		if v, present := m[branchKey{domain.MainBranchID, id}]; present {
			return v, true
		}
	}
	return nil, false
}

// resolveRowsByIDs is resolveRow for many ids: copies of the rows visible on
// branch for ids, deduplicated and ordered by id (the order the SQL backends
// return their batched lookups in, #697). Ids with no visible row — never
// written, or hidden by a branch tombstone — are absent.
func resolveRowsByIDs[T any](m map[branchKey]*T, branch domain.BranchID, ids []uuid.UUID) []T {
	if len(ids) == 0 {
		return nil
	}
	sorted := slices.Clone(ids)
	slices.SortFunc(sorted, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	sorted = slices.Compact(sorted)
	var rows []T
	for _, id := range sorted {
		if row, _ := resolveRow(m, branch, id); row != nil {
			rows = append(rows, *row)
		}
	}
	return rows
}

// resolveAllRows returns the overlay-resolved rows for a single-row slice entity
// visible on branch: every main row, then the branch's shadow rows layered over
// them (a nil branch value is a tombstone that removes the id). When branch is
// MainBranchID this is exactly the set of main rows.
func resolveAllRows[T any](m map[branchKey]*T, branch domain.BranchID) []*T {
	resolved := make(map[uuid.UUID]*T)
	for k, v := range m {
		if k.branch == domain.MainBranchID && v != nil {
			resolved[k.id] = v
		}
	}
	if branch != domain.MainBranchID {
		for k, v := range m {
			if k.branch != branch {
				continue
			}
			if v == nil {
				delete(resolved, k.id) // tombstone hides the main row
			} else {
				resolved[k.id] = v
			}
		}
	}
	out := make([]*T, 0, len(resolved))
	for _, v := range resolved {
		out = append(out, v)
	}
	return out
}

// resolveBucket returns the overlay-resolved slice for a collection slice entity
// at (branch, parent): the branch's own bucket when present (an empty bucket is
// a tombstone that hides main), otherwise main's bucket. ok reports whether any
// bucket exists for the key.
func resolveBucket[T any](m map[branchKey][]T, branch domain.BranchID, parent uuid.UUID) (rows []T, ok bool) {
	if v, present := m[branchKey{branch, parent}]; present {
		return v, true
	}
	if branch != domain.MainBranchID {
		if v, present := m[branchKey{domain.MainBranchID, parent}]; present {
			return v, true
		}
	}
	return nil, false
}

// resolveAllBuckets returns the overlay-resolved bucket for every parent visible
// on branch: main's buckets, then the branch's buckets layered over them (a
// branch bucket wins wholesale; an empty branch bucket is a tombstone).
func resolveAllBuckets[T any](m map[branchKey][]T, branch domain.BranchID) map[uuid.UUID][]T {
	resolved := make(map[uuid.UUID][]T)
	for k, v := range m {
		if k.branch == domain.MainBranchID {
			resolved[k.id] = v
		}
	}
	if branch != domain.MainBranchID {
		for k, v := range m {
			if k.branch == branch {
				resolved[k.id] = v
			}
		}
	}
	return resolved
}

// bucketForWrite returns a fresh, mutable copy of the effective bucket for
// (branch, parent) to support copy-on-write: a branch mutation seeds from the
// branch's own bucket if it has one, else from main, so the first branch edit
// forks main's bucket rather than aliasing it.
func bucketForWrite[T any](m map[branchKey][]T, branch domain.BranchID, parent uuid.UUID) []T {
	v, _ := resolveBucket(m, branch, parent)
	if len(v) == 0 {
		return nil
	}
	cp := make([]T, len(v))
	copy(cp, v)
	return cp
}

// storeBucket writes a collection slice entity's bucket for (branch, parent). On
// main an empty bucket is a real removal (the key is deleted); on a non-main
// branch an empty bucket is stored as a present tombstone so the main fallback
// does not resurrect the parent's rows.
func storeBucket[T any](m map[branchKey][]T, branch domain.BranchID, parent uuid.UUID, rows []T) {
	key := branchKey{branch, parent}
	if branch == domain.MainBranchID && len(rows) == 0 {
		delete(m, key)
		return
	}
	m[key] = rows
}

// ReadModelStore is an in-memory implementation of repository.ReadModelStore for testing.
type ReadModelStore struct {
	mu sync.RWMutex
	// Branch-aware slice entities (ADR-005): keyed by (branch, id). Single-row
	// maps use a nil value as a tombstone; collection maps use a present-but-empty
	// bucket as a tombstone. See branchKey and the resolve* helpers above.
	persons               map[branchKey]*repository.PersonReadModel
	personNames           map[branchKey][]repository.PersonNameReadModel       // keyed by (branch, person ID)
	nameOwners            map[branchKey]uuid.UUID                              // (branch, name ID) -> person last saved under; a hint, see SavePersonName
	personExternalIDs     map[branchKey][]repository.PersonExternalIDReadModel // keyed by (branch, person ID)
	families              map[branchKey]*repository.FamilyReadModel
	familyChildren        map[branchKey][]repository.FamilyChildReadModel        // keyed by (branch, family ID)
	familyExternalIDs     map[branchKey][]repository.FamilyExternalIDReadModel   // keyed by (branch, family ID)
	pedigreeEdges         map[branchKey]*repository.PedigreeEdge                 // keyed by (branch, person ID)
	sources               map[branchKey]*repository.SourceReadModel              // branch-scoped (#758)
	sourceExternalIDs     map[branchKey][]repository.SourceExternalIDReadModel   // branch-scoped bucket keyed by source ID (#758)
	citations             map[branchKey]*repository.CitationReadModel            // branch-scoped (#758)
	citationExternalIDs   map[branchKey][]repository.CitationExternalIDReadModel // branch-scoped bucket keyed by citation ID (#1175)
	media                 map[branchKey]*mediaRow                                // branch-scoped metadata; bytes shared (#759)
	events                map[branchKey]*repository.EventReadModel               // branch-scoped (#757)
	attributes            map[branchKey]*repository.AttributeReadModel           // branch-scoped (#757)
	notes                 map[branchKey]*repository.NoteReadModel                // branch-scoped (#758)
	submitters            map[uuid.UUID]*repository.SubmitterReadModel
	repositories          map[uuid.UUID]*repository.RepositoryReadModel
	repositoryExternalIDs map[uuid.UUID][]repository.RepositoryExternalIDReadModel // keyed by repository ID
	associations          map[branchKey]*repository.AssociationReadModel           // branch-scoped (#757)
	mediaTags             map[branchKey]*repository.MediaTagReadModel              // branch-scoped (ADR-015)
	ldsOrdinances         map[uuid.UUID]*repository.LDSOrdinanceReadModel
	evidenceAnalyses      map[branchKey]*repository.EvidenceAnalysisReadModel   // branch-scoped (#760)
	evidenceConflicts     map[branchKey]*repository.EvidenceConflictReadModel   // branch-scoped (#760)
	researchLogs          map[branchKey]*repository.ResearchLogReadModel        // branch-scoped (#760)
	proofSummaries        map[branchKey]*repository.ProofSummaryReadModel       // branch-scoped (#760)
	duplicateDismissals   map[branchKey]*repository.DuplicateDismissalReadModel // branch-scoped (#1036)
	places                map[uuid.UUID]*repository.PlaceFactsReadModel         // main-only (ADR-009, PL-005)
	placeAliases          []repository.PlaceAliasReadModel                      // main-only (ADR-009 §3, PL-005)
	placeDismissals       map[repository.PlaceDismissalReadModel]struct{}       // main-only (#1741, PL-005)
	historicalEvents      map[uuid.UUID]*repository.HistoricalEventReadModel    // main-only (#1893)
	hiddenHistorical      map[string]struct{}                                   // main-only (#1893)
	placeForms            map[uuid.UUID][]repository.PlaceFormReadModel         // main-only (ADR-009 §8, PL-005)
	placeExternalIDs      map[uuid.UUID][]repository.PlaceExternalIDReadModel   // main-only (ADR-009 §8, PL-005)
	gedcomSchemaTags      map[string]string                                     // main-only (#1852)
	projectionFailures    []repository.ProjectionFailure                        // #845
	rebuildState          []byte                                                // #845; outlives ResetReadModel
	schemaVersion         int                                                   // #680; outlives ResetReadModel

	// Lookup indexes; see referrers.go.
	referrers       referrers
	mediaShadows    map[uuid.UUID]map[domain.BranchID]struct{} // media ID -> branches that have had a row of it; a hint
	mediaTombstones map[uuid.UUID]struct{}                     // main media tombstones that may still be kept; a hint
}

// NewReadModelStore creates a new in-memory read model store.
func NewReadModelStore() *ReadModelStore {
	s := &ReadModelStore{}
	s.clear()
	return s
}

// clear empties every table. The caller holds s.mu (or owns s exclusively).
func (s *ReadModelStore) clear() {
	s.persons = make(map[branchKey]*repository.PersonReadModel)
	s.personNames = make(map[branchKey][]repository.PersonNameReadModel)
	s.nameOwners = make(map[branchKey]uuid.UUID)
	s.personExternalIDs = make(map[branchKey][]repository.PersonExternalIDReadModel)
	s.families = make(map[branchKey]*repository.FamilyReadModel)
	s.familyChildren = make(map[branchKey][]repository.FamilyChildReadModel)
	s.familyExternalIDs = make(map[branchKey][]repository.FamilyExternalIDReadModel)
	s.pedigreeEdges = make(map[branchKey]*repository.PedigreeEdge)
	s.sources = make(map[branchKey]*repository.SourceReadModel)
	s.sourceExternalIDs = make(map[branchKey][]repository.SourceExternalIDReadModel)
	s.citations = make(map[branchKey]*repository.CitationReadModel)
	s.citationExternalIDs = make(map[branchKey][]repository.CitationExternalIDReadModel)
	s.media = make(map[branchKey]*mediaRow)
	s.events = make(map[branchKey]*repository.EventReadModel)
	s.attributes = make(map[branchKey]*repository.AttributeReadModel)
	s.notes = make(map[branchKey]*repository.NoteReadModel)
	s.submitters = make(map[uuid.UUID]*repository.SubmitterReadModel)
	s.repositories = make(map[uuid.UUID]*repository.RepositoryReadModel)
	s.repositoryExternalIDs = make(map[uuid.UUID][]repository.RepositoryExternalIDReadModel)
	s.associations = make(map[branchKey]*repository.AssociationReadModel)
	s.mediaTags = make(map[branchKey]*repository.MediaTagReadModel)
	s.ldsOrdinances = make(map[uuid.UUID]*repository.LDSOrdinanceReadModel)
	s.evidenceAnalyses = make(map[branchKey]*repository.EvidenceAnalysisReadModel)
	s.evidenceConflicts = make(map[branchKey]*repository.EvidenceConflictReadModel)
	s.researchLogs = make(map[branchKey]*repository.ResearchLogReadModel)
	s.proofSummaries = make(map[branchKey]*repository.ProofSummaryReadModel)
	s.duplicateDismissals = make(map[branchKey]*repository.DuplicateDismissalReadModel)
	s.places = make(map[uuid.UUID]*repository.PlaceFactsReadModel)
	s.placeAliases = nil
	s.placeDismissals = make(map[repository.PlaceDismissalReadModel]struct{})
	s.historicalEvents = make(map[uuid.UUID]*repository.HistoricalEventReadModel)
	s.hiddenHistorical = make(map[string]struct{})
	s.placeForms = make(map[uuid.UUID][]repository.PlaceFormReadModel)
	s.placeExternalIDs = make(map[uuid.UUID][]repository.PlaceExternalIDReadModel)
	s.gedcomSchemaTags = make(map[string]string)
	s.projectionFailures = nil
	s.referrers = make(referrers)
	s.mediaShadows = make(map[uuid.UUID]map[domain.BranchID]struct{})
	s.mediaTombstones = make(map[uuid.UUID]struct{})
}

// GetPerson retrieves a person by ID, resolving the branch overlay.
func (s *ReadModelStore) GetPerson(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.PersonReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	p, ok := resolveRow(s.persons, branchID, id)
	if !ok || p == nil {
		return nil, nil
	}
	// Return a copy
	result := *p
	return &result, nil
}

// GetPersonsByIDs retrieves every visible person among ids on branchID (#697).
func (s *ReadModelStore) GetPersonsByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.PersonReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return resolveRowsByIDs(s.persons, branchID, ids), nil
}

// matchesResearchStatusFilter checks if a person matches the research status filter.
func matchesResearchStatusFilter(p *repository.PersonReadModel, filter *string) bool {
	if filter == nil {
		return true
	}
	switch *filter {
	case "unset":
		return p.ResearchStatus == ""
	case "unassessed":
		return p.ResearchStatus == "" || p.ResearchStatus == domain.ResearchStatusUnknown
	}
	return string(p.ResearchStatus) == *filter
}

// comparePersons compares two persons on the sort field, then given name, then
// id: the SQL stores' ORDER BY <field>, given_name, id. A nil birth date
// compares as equal to any other; ListPersons places undated people itself.
func comparePersons(a, b *repository.PersonReadModel, sortField string) int {
	var cmp int
	switch sortField {
	case "given_name":
		cmp = strings.Compare(a.GivenName, b.GivenName)
	case "birth_date":
		if a.BirthDateSort != nil && b.BirthDateSort != nil {
			cmp = compareTimestamps(*a.BirthDateSort, *b.BirthDateSort)
		}
	case "updated_at":
		cmp = compareTimestamps(a.UpdatedAt, b.UpdatedAt)
	default: // surname
		cmp = strings.Compare(a.Surname, b.Surname)
	}
	if cmp == 0 {
		cmp = strings.Compare(a.GivenName, b.GivenName)
	}
	if cmp == 0 {
		cmp = bytes.Compare(a.ID[:], b.ID[:])
	}
	return cmp
}

// compareTimestamps compares two timestamps.
func compareTimestamps(a, b time.Time) int {
	if a.Before(b) {
		return -1
	}
	if a.After(b) {
		return 1
	}
	return 0
}

// ListPersons returns a paginated list of persons.
func (s *ReadModelStore) ListPersons(ctx context.Context, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Convert overlay-resolved rows to slice, applying research_status filter.
	resolved := resolveAllRows(s.persons, opts.BranchID)
	persons := make([]repository.PersonReadModel, 0, len(resolved))
	for _, p := range resolved {
		if matchesResearchStatusFilter(p, opts.ResearchStatus) && !opts.Privacy.Protects(p) {
			persons = append(persons, *p)
		}
	}

	// Sort. No birth date sorts last in both directions, as the SQL stores'
	// NULLS LAST does (#1078); id ends every order so pages are stable (#1176).
	sort.Slice(persons, func(i, j int) bool {
		a, b := persons[i].BirthDateSort, persons[j].BirthDateSort
		if opts.Sort == "birth_date" && (a == nil) != (b == nil) {
			return b == nil
		}
		cmp := comparePersons(&persons[i], &persons[j], opts.Sort)
		if opts.Order == "desc" {
			return cmp > 0
		}
		return cmp < 0
	})

	total := len(persons)

	// Paginate
	start := opts.Offset
	if start > len(persons) {
		start = len(persons)
	}
	end := start + opts.Limit
	if end > len(persons) {
		end = len(persons)
	}

	return persons[start:end], total, nil
}

// SearchPersons searches for persons by name, including alternate names.
func (s *ReadModelStore) SearchPersons(ctx context.Context, opts repository.SearchOptions) ([]repository.PersonReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Trim the query and places like the SQL stores, so "  O'Brien  " is a search
	// for O'Brien and " London" filters on "London".
	opts.Query = strings.TrimSpace(opts.Query)
	opts.BirthPlace = strings.TrimSpace(opts.BirthPlace)
	opts.DeathPlace = strings.TrimSpace(opts.DeathPlace)
	hasQuery := opts.Query != ""
	hasDateFilter := opts.BirthDateFrom != nil || opts.BirthDateTo != nil ||
		opts.DeathDateFrom != nil || opts.DeathDateTo != nil
	hasPlaceFilter := opts.BirthPlace != "" || opts.DeathPlace != ""
	if !hasQuery && !hasDateFilter && !hasPlaceFilter {
		return nil, 0, nil
	}

	queryLower := strings.ToLower(opts.Query)
	foundIDs := make(map[uuid.UUID]bool)
	var results []repository.PersonReadModel

	// Search the overlay-resolved persons for the requested branch.
	for _, p := range resolveAllRows(s.persons, opts.BranchID) {
		if !s.matchesSearchFilters(p, opts) {
			continue
		}
		if s.personMatchesQuery(p, queryLower, opts) && !foundIDs[p.ID] {
			results = append(results, *p)
			foundIDs[p.ID] = true
		}
	}

	// Search in person_names table for alternate names (only if text query provided)
	if opts.Query != "" {
		s.searchAlternateNames(opts.BranchID, queryLower, opts, foundIDs, &results)
	}

	// Sort results to match postgres/sqlite behavior
	sortSearchResults(results, opts)

	// Page after sorting; the total counts every match.
	limit := opts.Limit
	if limit <= 0 {
		limit = len(results)
	}
	return repository.Page(results, opts.Offset, limit), len(results), nil
}

// personMatchesQuery checks if a person matches the text query (or returns true if no query).
// A plain query matches as PostgreSQL's full_name ILIKE '%' || q || '%' and a
// fuzzy query is trigram similarity, as PostgreSQL's pg_trgm `%` (DB-005).
func (s *ReadModelStore) personMatchesQuery(p *repository.PersonReadModel, queryLower string, opts repository.SearchOptions) bool {
	if queryLower == "" {
		return true
	}
	fullName := domain.JoinFullName(p.GivenName, p.Surname)
	if opts.Fuzzy {
		return repository.TrigramMatch(queryLower, p.GivenName) ||
			repository.TrigramMatch(queryLower, p.Surname) ||
			repository.TrigramMatch(queryLower, fullName)
	}
	soundex := opts.Soundex
	if repository.ContainsFold(fullName, queryLower) {
		return true
	}
	if soundex {
		for _, word := range strings.Fields(queryLower) {
			if repository.SoundexMatch(word, p.GivenName) || repository.SoundexMatch(word, p.Surname) {
				return true
			}
		}
	}
	return false
}

// searchAlternateNames searches person_names for alternate name matches.
func (s *ReadModelStore) searchAlternateNames(branchID domain.BranchID, queryLower string, opts repository.SearchOptions, foundIDs map[uuid.UUID]bool, results *[]repository.PersonReadModel) {
	for personID, names := range resolveAllBuckets(s.personNames, branchID) {
		if foundIDs[personID] {
			continue
		}
		for _, name := range names {
			if altNameMatches(name, queryLower, opts) {
				if p, ok := resolveRow(s.persons, branchID, personID); ok && p != nil && !foundIDs[personID] && s.matchesSearchFilters(p, opts) {
					*results = append(*results, *p)
					foundIDs[personID] = true
				}
				break
			}
		}
	}
}

// altNameMatches checks if a PersonNameReadModel matches via substring, trigram
// similarity (fuzzy) or Soundex.
func altNameMatches(name repository.PersonNameReadModel, queryLower string, opts repository.SearchOptions) bool {
	if opts.Fuzzy {
		return repository.TrigramMatch(queryLower, name.GivenName) ||
			repository.TrigramMatch(queryLower, name.Surname) ||
			repository.TrigramMatch(queryLower, domain.JoinFullName(name.GivenName, name.Surname)) ||
			repository.TrigramMatch(queryLower, name.Nickname)
	}
	soundex := opts.Soundex
	if nameMatchesQuery(name, queryLower) {
		return true
	}
	if soundex {
		for _, word := range strings.Fields(queryLower) {
			if repository.SoundexMatch(word, name.GivenName) ||
				repository.SoundexMatch(word, name.Surname) ||
				repository.SoundexMatch(word, name.Nickname) {
				return true
			}
		}
	}
	return false
}

// sortSearchResults sorts results by the requested field and direction.
func sortSearchResults(results []repository.PersonReadModel, opts repository.SearchOptions) {
	desc := strings.EqualFold(opts.Order, "desc")
	sort.SliceStable(results, func(i, j int) bool {
		var cmp int
		switch opts.Sort {
		case "birth_date", "death_date":
			a, b := results[i].BirthDateSort, results[j].BirthDateSort
			if opts.Sort == "death_date" {
				a, b = results[i].DeathDateSort, results[j].DeathDateSort
			}
			// No date sorts last in both directions, as the SQL stores'
			// NULLS LAST does.
			if (a == nil) != (b == nil) {
				return b == nil
			}
			cmp = compareTimePtr(a, b)
		default: // "name", "relevance" or empty: by name, as the SQLite store
			cmp = strings.Compare(results[i].Surname, results[j].Surname)
			if cmp == 0 {
				cmp = strings.Compare(results[i].GivenName, results[j].GivenName)
			}
		}
		// Ties break on id so pages never overlap or skip a match (#902).
		if cmp == 0 {
			cmp = bytes.Compare(results[i].ID[:], results[j].ID[:])
		}
		if desc {
			return cmp > 0
		}
		return cmp < 0
	})
}

// compareTimePtr does a three-way comparison of nullable times. Nil sorts last.
func compareTimePtr(a, b *time.Time) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return 1 // nil sorts last
	}
	if b == nil {
		return -1
	}
	return a.Compare(*b)
}

// nameMatchesQuery checks if a PersonNameReadModel matches the query, as
// PostgreSQL's search_name or nickname ILIKE '%' || q || '%'.
func nameMatchesQuery(name repository.PersonNameReadModel, queryLower string) bool {
	return repository.ContainsFold(domain.JoinFullName(name.GivenName, name.Surname), queryLower) ||
		repository.ContainsFold(name.Nickname, queryLower)
}

// matchesSearchFilters checks if a person matches the date/place filters in SearchOptions.
func (s *ReadModelStore) matchesSearchFilters(p *repository.PersonReadModel, opts repository.SearchOptions) bool {
	if opts.Privacy.Protects(p) {
		return false
	}
	if opts.BirthDateFrom != nil && (p.BirthDateSort == nil || p.BirthDateSort.Before(*opts.BirthDateFrom)) {
		return false
	}
	if opts.BirthDateTo != nil && (p.BirthDateSort == nil || p.BirthDateSort.After(*opts.BirthDateTo)) {
		return false
	}
	if opts.DeathDateFrom != nil && (p.DeathDateSort == nil || p.DeathDateSort.Before(*opts.DeathDateFrom)) {
		return false
	}
	if opts.DeathDateTo != nil && (p.DeathDateSort == nil || p.DeathDateSort.After(*opts.DeathDateTo)) {
		return false
	}
	if opts.BirthPlace != "" && !repository.ContainsFold(p.BirthPlace, opts.BirthPlace) {
		return false
	}
	if opts.DeathPlace != "" && !repository.ContainsFold(p.DeathPlace, opts.DeathPlace) {
		return false
	}
	return true
}

// SavePerson saves or updates a person on the given branch.
func (s *ReadModelStore) SavePerson(ctx context.Context, branchID domain.BranchID, person *repository.PersonReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := *person
	s.persons[branchKey{branchID, person.ID}] = &result
	return nil
}

// DeletePerson removes a person. On main this is a real removal; on a non-main
// branch it writes tombstones (for the person and its cascaded names/external
// IDs) so the main fallback does not resurrect the entity.
func (s *ReadModelStore) DeletePerson(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if branchID == domain.MainBranchID {
		// Reproduce the pre-#669 ON DELETE CASCADE explicitly (read-model FKs were
		// dropped for branch scoping). person_names, person_external_ids,
		// pedigree_edges and associations (both person_id and associate_id) were
		// ON DELETE CASCADE. attributes referenced persons(id) with NO ON DELETE
		// (RESTRICT), which would have blocked the delete; blocking is not
		// reproducible against an append-only event log, so we cascade-delete
		// orphan attributes too. The person's own life events (owner_type
		// "person") go with it as well (#757), so no backend keeps counting a
		// deleted person's burial in the cemetery index.
		delete(s.persons, branchKey{domain.MainBranchID, id})
		delete(s.personNames, branchKey{domain.MainBranchID, id})
		delete(s.personExternalIDs, branchKey{domain.MainBranchID, id})
		delete(s.pedigreeEdges, branchKey{domain.MainBranchID, id})
		// family_children referenced persons(id) ON DELETE CASCADE (the child side),
		// so remove the deleted person from every mainline family it was a child of.
		for _, familyID := range s.familiesListingChild(domain.MainBranchID, id) {
			children := s.familyChildren[branchKey{domain.MainBranchID, familyID}]
			out := children[:0]
			for _, c := range children {
				if c.PersonID != id {
					out = append(out, c)
				}
			}
			storeBucket(s.familyChildren, domain.MainBranchID, familyID, out)
		}
		s.cascadePersonFacts(domain.MainBranchID, id)
		s.cascadeMedia(domain.MainBranchID, "person", id)
		s.cascadeGPS(domain.MainBranchID, id)
		return nil
	}
	// Branch delete: tombstone the person and its branch-scoped dependents,
	// including the person/family facts it owns or is associated through.
	s.persons[branchKey{branchID, id}] = nil           // tombstone
	s.personNames[branchKey{branchID, id}] = nil       // cascade tombstone
	s.personExternalIDs[branchKey{branchID, id}] = nil // cascade tombstone
	s.pedigreeEdges[branchKey{branchID, id}] = nil     // cascade tombstone
	s.cascadePersonFacts(branchID, id)
	s.cascadeMedia(branchID, "person", id)
	s.cascadeGPS(branchID, id)
	return nil
}

// removeRow deletes the row (branch, id) from a single-row branch-scoped map: on
// main it is a real removal, on a non-main branch it stores a nil tombstone so
// the main fallback does not resurrect the row. Callers hold s.mu.
func removeRow[T any](m map[branchKey]*T, branch domain.BranchID, id uuid.UUID) {
	if branch == domain.MainBranchID {
		delete(m, branchKey{branch, id})
		return
	}
	m[branchKey{branch, id}] = nil
}

// cascadePersonFacts removes, on branch, every life event, attribute and
// association the person owns (associations on either side). Main rows are hard
// deleted; a branch tombstones each row visible on it (#757). Callers hold s.mu.
func (s *ReadModelStore) cascadePersonFacts(branch domain.BranchID, personID uuid.UUID) {
	for _, e := range resolveReferring(s.events, s.referrers, branch, personID) {
		if e.OwnerType == "person" && e.OwnerID == personID {
			removeRow(s.events, branch, e.ID)
		}
	}
	for _, a := range resolveReferring(s.attributes, s.referrers, branch, personID) {
		if a.PersonID == personID {
			removeRow(s.attributes, branch, a.ID)
		}
	}
	for _, a := range resolveReferring(s.associations, s.referrers, branch, personID) {
		if a.PersonID == personID || a.AssociateID == personID {
			removeRow(s.associations, branch, a.ID)
		}
	}
}

// SavePersonName saves or updates a person name variant on the given branch.
// On a non-main branch the person's name bucket is copied-on-write from main
// before the mutation is applied.
func (s *ReadModelStore) SavePersonName(ctx context.Context, branchID domain.BranchID, name *repository.PersonNameReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	nameCopy := *name
	nameCopy.FullName = name.JoinFullName()

	// A name saved under a different person than the one the scope currently
	// files it under has been re-owned (PersonMerged moves the merged person's
	// names to the survivor, #834). Names are bucketed per person, so take it
	// out of its old owner's bucket — copy-on-write on a branch — or it would
	// resolve under both, as the SQL backends' per-id overlay does not.
	//
	// The old owner comes from nameOwners, the person each name id was last
	// saved under in each scope, so this is O(1) per save rather than a scan
	// of every bucket (a GEDCOM import saves one name per NameAdded). The index
	// is only a hint: an entry left behind by a delete or purge names a bucket
	// that no longer holds the id, which the membership check below skips.
	for _, owner := range s.nameOwnerCandidates(branchID, name.ID) {
		if owner == name.PersonID {
			continue
		}
		current, _ := resolveBucket(s.personNames, branchID, owner)
		if !slices.ContainsFunc(current, func(n repository.PersonNameReadModel) bool { return n.ID == name.ID }) {
			continue
		}
		seeded := bucketForWrite(s.personNames, branchID, owner)
		kept := seeded[:0]
		for _, n := range seeded {
			if n.ID != name.ID {
				kept = append(kept, n)
			}
		}
		storeBucket(s.personNames, branchID, owner, kept)
	}
	s.nameOwners[branchKey{branchID, name.ID}] = name.PersonID

	names := bucketForWrite(s.personNames, branchID, name.PersonID)
	updated := false
	for i := range names {
		if names[i].ID == name.ID {
			names[i] = nameCopy
			updated = true
			break
		}
	}
	if !updated {
		names = append(names, nameCopy)
	}
	storeBucket(s.personNames, branchID, name.PersonID, names)
	return nil
}

// nameOwnerCandidates returns the persons a name id may currently be filed
// under in a scope: the one it was last saved under on the branch, and on main
// (a branch that never wrote the name resolves main's bucket for it).
func (s *ReadModelStore) nameOwnerCandidates(branchID domain.BranchID, nameID uuid.UUID) []uuid.UUID {
	var owners []uuid.UUID
	if owner, ok := s.nameOwners[branchKey{branchID, nameID}]; ok {
		owners = append(owners, owner)
	}
	if branchID != domain.MainBranchID {
		if owner, ok := s.nameOwners[branchKey{domain.MainBranchID, nameID}]; ok {
			owners = append(owners, owner)
		}
	}
	return owners
}

// GetPersonName retrieves a person name by ID within the branch overlay.
func (s *ReadModelStore) GetPersonName(ctx context.Context, branchID domain.BranchID, nameID uuid.UUID) (*repository.PersonNameReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, owner := range s.nameOwnerCandidates(branchID, nameID) {
		names, _ := resolveBucket(s.personNames, branchID, owner)
		for _, n := range names {
			if n.ID == nameID {
				result := n
				return &result, nil
			}
		}
	}
	return nil, nil
}

// GetPersonNames retrieves all name variants for a person within the branch overlay.
func (s *ReadModelStore) GetPersonNames(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.PersonNameReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	names, ok := resolveBucket(s.personNames, branchID, personID)
	if !ok || len(names) == 0 {
		return nil, nil
	}
	result := make([]repository.PersonNameReadModel, len(names))
	copy(result, names)

	sortPersonNames(result)
	return result, nil
}

// ListPersonNames returns every person's names visible on the branch, keyed
// by person ID, each ordered as GetPersonNames orders them.
func (s *ReadModelStore) ListPersonNames(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.PersonNameReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make(map[uuid.UUID][]repository.PersonNameReadModel)
	for personID, names := range resolveAllBuckets(s.personNames, branchID) {
		if len(names) > 0 {
			result := slices.Clone(names)
			sortPersonNames(result)
			out[personID] = result
		}
	}
	return out, nil
}

// sortPersonNames orders names by is_primary DESC, then name_type.
func sortPersonNames(names []repository.PersonNameReadModel) {
	sort.Slice(names, func(i, j int) bool {
		if names[i].IsPrimary != names[j].IsPrimary {
			return names[i].IsPrimary // true comes before false
		}
		return names[i].NameType < names[j].NameType
	})
}

// DeletePersonName removes a person name within the branch overlay. On a
// non-main branch the owning person's name bucket is copied-on-write before the
// name is removed, so the branch shadows main without mutating it.
func (s *ReadModelStore) DeletePersonName(ctx context.Context, branchID domain.BranchID, nameID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, personID := range s.nameOwnerCandidates(branchID, nameID) {
		names, _ := resolveBucket(s.personNames, branchID, personID)
		for _, n := range names {
			if n.ID != nameID {
				continue
			}
			seeded := bucketForWrite(s.personNames, branchID, personID)
			out := seeded[:0]
			for _, sn := range seeded {
				if sn.ID != nameID {
					out = append(out, sn)
				}
			}
			storeBucket(s.personNames, branchID, personID, out)
			return nil
		}
	}
	return nil
}

// External identifiers (#617). Every external-id bucket — person, family,
// source, citation, repository — shares the helpers below; the typed methods
// only name their map and stamp the parent ID.

// stampExternalIDs copies ids for storage as one parent's bucket, giving each
// its position as Sequence (and, via stamp, the parent's ID). Buckets are thus
// stored in sequence order, so reads need not sort.
func stampExternalIDs[T any](ids []T, stamp func(id *T, seq int)) []T {
	if len(ids) == 0 {
		return nil
	}
	stored := slices.Clone(ids)
	for i := range stored {
		stamp(&stored[i], i)
	}
	return stored
}

// cloneExternalIDs returns a caller-owned copy of a stored bucket, nil when empty.
func cloneExternalIDs[T any](ids []T) []T {
	if len(ids) == 0 {
		return nil
	}
	return slices.Clone(ids)
}

// listExternalIDBuckets returns a copy of every non-empty bucket in m visible
// on branch, keyed by parent ID.
func listExternalIDBuckets[T any](m map[branchKey][]T, branch domain.BranchID) map[uuid.UUID][]T {
	out := make(map[uuid.UUID][]T)
	for parent, ids := range resolveAllBuckets(m, branch) {
		if len(ids) > 0 {
			out[parent] = slices.Clone(ids)
		}
	}
	return out
}

// ReplacePersonExternalIDs replaces all external identifiers for a person on the
// given branch. On a non-main branch an empty set writes a tombstone bucket so
// the main fallback does not resurrect the identifiers.
func (s *ReadModelStore) ReplacePersonExternalIDs(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, ids []repository.PersonExternalIDReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	storeBucket(s.personExternalIDs, branchID, personID, stampExternalIDs(ids, func(id *repository.PersonExternalIDReadModel, seq int) {
		id.PersonID, id.Sequence = personID, seq
	}))
	return nil
}

// GetPersonExternalIDs retrieves all external identifiers for a person within the
// branch overlay, ordered by their original sequence.
func (s *ReadModelStore) GetPersonExternalIDs(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.PersonExternalIDReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids, _ := resolveBucket(s.personExternalIDs, branchID, personID)
	return cloneExternalIDs(ids), nil
}

// ListPersonExternalIDs returns every person's external identifiers visible on
// the branch, keyed by person ID.
func (s *ReadModelStore) ListPersonExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.PersonExternalIDReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return listExternalIDBuckets(s.personExternalIDs, branchID), nil
}

// ReplaceFamilyExternalIDs replaces all external identifiers for a family on the
// given branch. On a non-main branch an empty set writes a tombstone bucket so
// the main fallback does not resurrect the identifiers.
func (s *ReadModelStore) ReplaceFamilyExternalIDs(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID, ids []repository.FamilyExternalIDReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	storeBucket(s.familyExternalIDs, branchID, familyID, stampExternalIDs(ids, func(id *repository.FamilyExternalIDReadModel, seq int) {
		id.FamilyID, id.Sequence = familyID, seq
	}))
	return nil
}

// GetFamilyExternalIDs retrieves all external identifiers for a family within the
// branch overlay, ordered by their original sequence.
func (s *ReadModelStore) GetFamilyExternalIDs(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.FamilyExternalIDReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids, _ := resolveBucket(s.familyExternalIDs, branchID, familyID)
	return cloneExternalIDs(ids), nil
}

// ListFamilyExternalIDs returns every family's external identifiers visible on
// the branch, keyed by family ID.
func (s *ReadModelStore) ListFamilyExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.FamilyExternalIDReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return listExternalIDBuckets(s.familyExternalIDs, branchID), nil
}

// ReplaceSourceExternalIDs replaces all external identifiers for a source on the
// given branch (#758). On a non-main branch an empty set writes a tombstone
// bucket so the main fallback does not resurrect the identifiers.
func (s *ReadModelStore) ReplaceSourceExternalIDs(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID, ids []repository.SourceExternalIDReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	storeBucket(s.sourceExternalIDs, branchID, sourceID, stampExternalIDs(ids, func(id *repository.SourceExternalIDReadModel, seq int) {
		id.SourceID, id.Sequence = sourceID, seq
	}))
	return nil
}

// GetSourceExternalIDs retrieves all external identifiers for a source within the
// branch overlay, ordered by their original sequence.
func (s *ReadModelStore) GetSourceExternalIDs(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID) ([]repository.SourceExternalIDReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids, _ := resolveBucket(s.sourceExternalIDs, branchID, sourceID)
	return cloneExternalIDs(ids), nil
}

// ListSourceExternalIDs returns every source's external identifiers visible on
// the branch, keyed by source ID.
func (s *ReadModelStore) ListSourceExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.SourceExternalIDReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return listExternalIDBuckets(s.sourceExternalIDs, branchID), nil
}

// ReplaceRepositoryExternalIDs replaces all external identifiers for a repository.
func (s *ReadModelStore) ReplaceRepositoryExternalIDs(ctx context.Context, repositoryID uuid.UUID, ids []repository.RepositoryExternalIDReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored := stampExternalIDs(ids, func(id *repository.RepositoryExternalIDReadModel, seq int) {
		id.RepositoryID, id.Sequence = repositoryID, seq
	})
	if stored == nil {
		delete(s.repositoryExternalIDs, repositoryID)
		return nil
	}
	s.repositoryExternalIDs[repositoryID] = stored
	return nil
}

// GetRepositoryExternalIDs retrieves all external identifiers for a repository,
// ordered by their original sequence.
func (s *ReadModelStore) GetRepositoryExternalIDs(ctx context.Context, repositoryID uuid.UUID) ([]repository.RepositoryExternalIDReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneExternalIDs(s.repositoryExternalIDs[repositoryID]), nil
}

// ListRepositoryExternalIDs returns every repository's external identifiers,
// keyed by repository ID.
func (s *ReadModelStore) ListRepositoryExternalIDs(ctx context.Context) (map[uuid.UUID][]repository.RepositoryExternalIDReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[uuid.UUID][]repository.RepositoryExternalIDReadModel, len(s.repositoryExternalIDs))
	for parent, ids := range s.repositoryExternalIDs {
		out[parent] = slices.Clone(ids)
	}
	return out, nil
}

// GetFamily retrieves a family by ID, resolving the branch overlay.
func (s *ReadModelStore) GetFamily(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.FamilyReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	f, ok := resolveRow(s.families, branchID, id)
	if !ok || f == nil {
		return nil, nil
	}
	result := []repository.FamilyReadModel{*f}
	if err := repository.ResolveFamilyNames(ctx, s.personsByIDsLocked, branchID, result); err != nil {
		return nil, err
	}
	return &result[0], nil
}

// GetFamiliesByIDs retrieves every visible family among ids on branchID (#697).
func (s *ReadModelStore) GetFamiliesByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.FamilyReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.withFamilyNames(ctx, branchID, resolveRowsByIDs(s.families, branchID, ids))
}

// ListFamilies returns a paginated list of families for the requested branch.
func (s *ReadModelStore) ListFamilies(ctx context.Context, opts repository.ListOptions) ([]repository.FamilyReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	resolved := resolveAllRows(s.families, opts.BranchID)
	families := make([]repository.FamilyReadModel, 0, len(resolved))
	for _, f := range resolved {
		if !opts.Privacy.Hides(f.Restriction) {
			families = append(families, *f)
		}
	}

	total := len(families)

	// Sort by updated_at DESC, id DESC (the SQL stores' order) so pages are
	// stable (#1176).
	sort.Slice(families, func(i, j int) bool {
		cmp := compareTimestamps(families[i].UpdatedAt, families[j].UpdatedAt)
		if cmp == 0 {
			cmp = bytes.Compare(families[i].ID[:], families[j].ID[:])
		}
		return cmp > 0
	})

	// Paginate
	start := opts.Offset
	if start > len(families) {
		start = len(families)
	}
	end := start + opts.Limit
	if end > len(families) {
		end = len(families)
	}

	page, err := s.withFamilyNames(ctx, opts.BranchID, families[start:end])
	return page, total, err
}

// GetFamiliesForPerson returns all families where the person is a partner,
// resolving the branch overlay.
func (s *ReadModelStore) GetFamiliesForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.FamilyReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.FamilyReadModel
	for _, f := range resolveReferring(s.families, s.referrers, branchID, personID) {
		if (f.Partner1ID != nil && *f.Partner1ID == personID) ||
			(f.Partner2ID != nil && *f.Partner2ID == personID) {
			results = append(results, *f)
		}
	}
	return s.withFamilyNames(ctx, branchID, results)
}

// SaveFamily saves or updates a family on the given branch.
func (s *ReadModelStore) SaveFamily(ctx context.Context, branchID domain.BranchID, family *repository.FamilyReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := *family
	s.families[branchKey{branchID, family.ID}] = &result
	s.referrers.add(family.ID, family.Partner1ID, family.Partner2ID)
	return nil
}

// DeleteFamily removes a family. On main this is a real removal; on a non-main
// branch it writes tombstones (for the family and its cascaded children/external
// IDs) so the main fallback does not resurrect the entity.
func (s *ReadModelStore) DeleteFamily(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// The family's own life events (owner_type "family") cascade with it (#757),
	// and so do its associations (#1981) and its media (#759).
	for _, e := range resolveReferring(s.events, s.referrers, branchID, id) {
		if e.OwnerType == "family" && e.OwnerID == id {
			removeRow(s.events, branchID, e.ID)
		}
	}
	for _, a := range resolveReferring(s.associations, s.referrers, branchID, id) {
		if a.FamilyID != nil && *a.FamilyID == id {
			removeRow(s.associations, branchID, a.ID)
		}
	}
	s.cascadeMedia(branchID, "family", id)
	// So do the GPS artifacts whose subject is the family (#760).
	s.cascadeGPS(branchID, id)
	if branchID == domain.MainBranchID {
		delete(s.families, branchKey{domain.MainBranchID, id})
		delete(s.familyChildren, branchKey{domain.MainBranchID, id})
		delete(s.familyExternalIDs, branchKey{domain.MainBranchID, id})
		return nil
	}
	s.families[branchKey{branchID, id}] = nil          // tombstone
	s.familyChildren[branchKey{branchID, id}] = nil    // cascade tombstone
	s.familyExternalIDs[branchKey{branchID, id}] = nil // cascade tombstone
	return nil
}

// GetFamilyChildren returns all children for a family within the branch overlay
// (ADR-005). It is GetFamilyChildrenByFamilyIDs for one family, so the family
// group sheet and the descendancy walk always list siblings in the same order
// (sequence with unsequenced children last, then bytewise surname, given name
// and person id) on every backend.
func (s *ReadModelStore) GetFamilyChildren(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.FamilyChildReadModel, error) {
	return s.GetFamilyChildrenByFamilyIDs(ctx, branchID, []uuid.UUID{familyID})
}

// ListAllFamilyChildren returns every child link branchID sees, resolving each
// family's children bucket through the overlay as GetFamilyChildren does,
// ordered by family id then person id.
func (s *ReadModelStore) ListAllFamilyChildren(ctx context.Context, branchID domain.BranchID) ([]repository.FamilyChildReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var result []repository.FamilyChildReadModel
	for _, children := range resolveAllBuckets(s.familyChildren, branchID) {
		result = append(result, children...)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].FamilyID != result[j].FamilyID {
			return result[i].FamilyID.String() < result[j].FamilyID.String()
		}
		return result[i].PersonID.String() < result[j].PersonID.String()
	})
	if err := repository.ResolveFamilyChildNames(ctx, s.personsByIDsLocked, branchID, result); err != nil {
		return nil, err
	}
	return result, nil
}

// GetChildrenOfFamily returns person read models for all children in a family,
// resolving both the children bucket and each person through the branch overlay.
func (s *ReadModelStore) GetChildrenOfFamily(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.PersonReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	children, _ := resolveBucket(s.familyChildren, branchID, familyID)
	var result []repository.PersonReadModel
	for _, child := range children {
		if p, ok := resolveRow(s.persons, branchID, child.PersonID); ok && p != nil {
			result = append(result, *p)
		}
	}
	return result, nil
}

// GetChildFamilies returns every family the person is a child of, ordered by
// family id, resolving the branch overlay.
func (s *ReadModelStore) GetChildFamilies(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.FamilyReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var result []repository.FamilyReadModel
	for _, familyID := range s.familiesListingChild(branchID, personID) {
		if f, ok := resolveRow(s.families, branchID, familyID); ok && f != nil {
			result = append(result, *f)
		}
	}
	slices.SortFunc(result, func(a, b repository.FamilyReadModel) int {
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	if err := repository.ResolveFamilyNames(ctx, s.personsByIDsLocked, branchID, result); err != nil {
		return nil, err
	}
	return result, nil
}

// GetChildFamily returns the primary family where the person is a child,
// resolving the branch overlay and ordering candidates by CompareChildFamilies.
func (s *ReadModelStore) GetChildFamily(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) (*repository.FamilyReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var edge *repository.PedigreeEdge
	if resolvedEdge, ok := resolveRow(s.pedigreeEdges, branchID, personID); ok {
		edge = resolvedEdge
	}

	var bestFamily *repository.FamilyReadModel
	var bestRel domain.ChildRelationType
	for _, familyID := range s.familiesListingChild(branchID, personID) {
		children, _ := resolveBucket(s.familyChildren, branchID, familyID)
		for _, child := range children {
			if child.PersonID != personID {
				continue
			}
			f, ok := resolveRow(s.families, branchID, familyID)
			if !ok || f == nil {
				continue
			}
			if bestFamily == nil || repository.CompareChildFamilies(f, child.RelationshipType, bestFamily, bestRel, edge) < 0 {
				bestFamily = f
				bestRel = child.RelationshipType
			}
		}
	}
	if bestFamily == nil {
		return nil, nil
	}
	result := []repository.FamilyReadModel{*bestFamily}
	if err := repository.ResolveFamilyNames(ctx, s.personsByIDsLocked, branchID, result); err != nil {
		return nil, err
	}
	return &result[0], nil
}

// SaveFamilyChild saves a family child relationship on the given branch. On a
// non-main branch the family's children bucket is copied-on-write from main
// before the mutation is applied.
func (s *ReadModelStore) SaveFamilyChild(ctx context.Context, branchID domain.BranchID, child *repository.FamilyChildReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	children := bucketForWrite(s.familyChildren, branchID, child.FamilyID)
	updated := false
	for i := range children {
		if children[i].PersonID == child.PersonID {
			children[i] = *child
			updated = true
			break
		}
	}
	if !updated {
		children = append(children, *child)
	}
	storeBucket(s.familyChildren, branchID, child.FamilyID, children)
	s.referrers.add(child.FamilyID, &child.PersonID)
	return nil
}

// DeleteFamilyChild removes a family child relationship within the branch
// overlay. It is a no-op when the child is absent; otherwise, on a non-main
// branch the family's children bucket is copied-on-write before removal.
func (s *ReadModelStore) DeleteFamilyChild(ctx context.Context, branchID domain.BranchID, familyID, personID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	children := bucketForWrite(s.familyChildren, branchID, familyID)
	out := children[:0]
	removed := false
	for _, c := range children {
		if c.PersonID == personID {
			removed = true
			continue
		}
		out = append(out, c)
	}
	if !removed {
		return nil
	}
	storeBucket(s.familyChildren, branchID, familyID, out)
	return nil
}

// GetPedigreeEdge returns the pedigree edge for a person, resolving the branch overlay.
func (s *ReadModelStore) GetPedigreeEdge(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) (*repository.PedigreeEdge, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	edge, ok := resolveRow(s.pedigreeEdges, branchID, personID)
	if !ok || edge == nil {
		return nil, nil
	}
	result := []repository.PedigreeEdge{*edge}
	if err := repository.ResolvePedigreeEdgeNames(ctx, s.personsByIDsLocked, branchID, result); err != nil {
		return nil, err
	}
	return &result[0], nil
}

// personsByIDsLocked is GetPersonsByIDs for a caller that already holds s.mu;
// the family reads resolve member names through it (#1207).
func (s *ReadModelStore) personsByIDsLocked(_ context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.PersonReadModel, error) {
	return resolveRowsByIDs(s.persons, branchID, ids), nil
}

// withFamilyNames resolves the partner names of families (#1207); the caller
// holds s.mu.
func (s *ReadModelStore) withFamilyNames(ctx context.Context, branchID domain.BranchID, families []repository.FamilyReadModel) ([]repository.FamilyReadModel, error) {
	if err := repository.ResolveFamilyNames(ctx, s.personsByIDsLocked, branchID, families); err != nil {
		return nil, err
	}
	return families, nil
}

// SavePedigreeEdge saves a pedigree edge on the given branch.
func (s *ReadModelStore) SavePedigreeEdge(ctx context.Context, branchID domain.BranchID, edge *repository.PedigreeEdge) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := *edge
	s.pedigreeEdges[branchKey{branchID, edge.PersonID}] = &result
	return nil
}

// DeletePedigreeEdge removes a pedigree edge. On main this is a real removal; on
// a non-main branch it writes a tombstone so the main fallback does not
// resurrect the edge.
func (s *ReadModelStore) DeletePedigreeEdge(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if branchID == domain.MainBranchID {
		delete(s.pedigreeEdges, branchKey{domain.MainBranchID, personID})
		return nil
	}
	s.pedigreeEdges[branchKey{branchID, personID}] = nil // tombstone
	return nil
}

// PurgeBranch hard-deletes every map entry keyed to branchID across the
// branch-scoped entities (the seven #669 slice entities, life events,
// attributes and associations (#757), and sources, source external IDs,
// citations and notes (#758), media (#759) and the GPS artifacts (#760)). It is
// a no-op for the mainline (domain.MainBranchID), which is never purged. See
// ADR-005 and the branch-delete projection handler.
func (s *ReadModelStore) PurgeBranch(ctx context.Context, branchID domain.BranchID) error {
	if branchID == domain.MainBranchID {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	deleteBranchRows(s.persons, branchID)
	deleteBranchRows(s.personNames, branchID)
	deleteBranchRows(s.nameOwners, branchID)
	deleteBranchRows(s.personExternalIDs, branchID)
	deleteBranchRows(s.families, branchID)
	deleteBranchRows(s.familyExternalIDs, branchID)
	deleteBranchRows(s.familyChildren, branchID)
	deleteBranchRows(s.pedigreeEdges, branchID)
	deleteBranchRows(s.events, branchID)
	deleteBranchRows(s.attributes, branchID)
	deleteBranchRows(s.associations, branchID)
	deleteBranchRows(s.mediaTags, branchID)
	deleteBranchRows(s.sources, branchID)
	deleteBranchRows(s.sourceExternalIDs, branchID)
	deleteBranchRows(s.citations, branchID)
	deleteBranchRows(s.citationExternalIDs, branchID)
	deleteBranchRows(s.notes, branchID)
	deleteBranchRows(s.media, branchID)
	deleteBranchRows(s.evidenceAnalyses, branchID)
	deleteBranchRows(s.evidenceConflicts, branchID)
	deleteBranchRows(s.researchLogs, branchID)
	deleteBranchRows(s.proofSummaries, branchID)
	deleteBranchRows(s.duplicateDismissals, branchID)
	// Drop main media tombstones kept alive only for this branch's shadows (#759).
	s.collectMainMediaTombstones()
	return nil
}

// deleteBranchRows removes every entry of a branch-keyed slice map whose key
// belongs to branch. It works for both single-row (*T) and bucket ([]T) slice
// maps because it only inspects the key.
func deleteBranchRows[V any](m map[branchKey]V, branch domain.BranchID) {
	for k := range m {
		if k.branch == branch {
			delete(m, k)
		}
	}
}

// Reset clears all data.
func (s *ReadModelStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clear()
}

// ResetReadModel empties every table (#845).
func (s *ReadModelStore) ResetReadModel(ctx context.Context) error {
	s.Reset()
	return nil
}

// GetSchemaVersion returns the stamped read-model schema version, or 0 (#680).
func (s *ReadModelStore) GetSchemaVersion(ctx context.Context) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.schemaVersion, nil
}

// SetSchemaVersion stamps the read-model schema version (#680).
func (s *ReadModelStore) SetSchemaVersion(ctx context.Context, version int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.schemaVersion = version
	return nil
}

// RecordProjectionFailure stores a projection-failure marker (#845).
func (s *ReadModelStore) RecordProjectionFailure(ctx context.Context, failure repository.ProjectionFailure) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projectionFailures = append(s.projectionFailures, failure)
	return nil
}

// ListProjectionFailures returns up to limit markers, oldest first (#845).
func (s *ReadModelStore) ListProjectionFailures(ctx context.Context, limit int) ([]repository.ProjectionFailure, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := min(max(limit, 0), len(s.projectionFailures))
	return append([]repository.ProjectionFailure(nil), s.projectionFailures[:n]...), nil
}

// SaveRebuildState stores the state of a rebuild in progress (#845).
func (s *ReadModelStore) SaveRebuildState(ctx context.Context, state []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rebuildState = append([]byte{}, state...)
	return nil
}

// GetRebuildState returns the saved rebuild state, or nil (#845).
func (s *ReadModelStore) GetRebuildState(ctx context.Context) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.rebuildState == nil {
		return nil, nil
	}
	return append([]byte{}, s.rebuildState...), nil
}

// ClearRebuildState deletes the saved rebuild state (#845).
func (s *ReadModelStore) ClearRebuildState(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rebuildState = nil
	return nil
}

// GetSource retrieves a source by ID within the branch overlay (ADR-005, #758).
func (s *ReadModelStore) GetSource(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.SourceReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	src, _ := resolveRow(s.sources, branchID, id)
	if src == nil {
		return nil, nil
	}
	result := *src
	return &result, nil
}

// GetSourcesByIDs retrieves every visible source among ids on branchID (#697).
func (s *ReadModelStore) GetSourcesByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.SourceReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return resolveRowsByIDs(s.sources, branchID, ids), nil
}

// compareSources orders sources by title, then id — the order the SQL backends
// return them in.
func compareSources(a, b *repository.SourceReadModel) int {
	if cmp := strings.Compare(a.Title, b.Title); cmp != 0 {
		return cmp
	}
	return strings.Compare(a.ID.String(), b.ID.String())
}

// ListSources returns a paginated list of the sources visible on opts.BranchID.
func (s *ReadModelStore) ListSources(ctx context.Context, opts repository.ListOptions) ([]repository.SourceReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	resolved := resolveAllRows(s.sources, opts.BranchID)
	sources := make([]repository.SourceReadModel, 0, len(resolved))
	title := repository.CompileContains(opts.Query)
	for _, src := range resolved {
		if opts.Query == "" || title.Match(src.Title) {
			sources = append(sources, *src)
		}
	}

	// Sort by title (id breaks ties)
	sort.Slice(sources, func(i, j int) bool {
		cmp := compareSources(&sources[i], &sources[j])
		if opts.Order == "desc" {
			return cmp > 0
		}
		return cmp < 0
	})

	total := len(sources)
	start, end := pageBounds(len(sources), opts)
	return sources[start:end], total, nil
}

// SearchSources searches the sources visible on branchID by title or author
// (case-insensitive substring). The overlay is resolved first and the query is
// matched against the winning rows, so a branch retitle is found under its new
// title only and a branch-deleted source is never returned.
func (s *ReadModelStore) SearchSources(ctx context.Context, branchID domain.BranchID, query string, limit int) ([]repository.SourceReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query = strings.ToLower(query)
	var results []repository.SourceReadModel
	for _, src := range resolveAllRows(s.sources, branchID) {
		if strings.Contains(strings.ToLower(src.Title), query) || strings.Contains(strings.ToLower(src.Author), query) {
			results = append(results, *src)
		}
	}
	sort.Slice(results, func(i, j int) bool { return compareSources(&results[i], &results[j]) < 0 })
	if limit >= 0 && len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

// SaveSource saves or updates a source on the given branch (ADR-005, #758).
func (s *ReadModelStore) SaveSource(ctx context.Context, branchID domain.BranchID, source *repository.SourceReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := *source
	s.sources[branchKey{branchID, source.ID}] = &result
	return nil
}

// DeleteSource removes a source on the given branch: a real removal on main, a
// tombstone on a non-main branch. The source's external identifiers and its
// citations and media go with it on the same branch (#758, #759) — the manual cascade that
// replaces the dropped foreign keys; other branches are untouched.
func (s *ReadModelStore) DeleteSource(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, c := range resolveReferring(s.citations, s.referrers, branchID, id) {
		if c.SourceID == id {
			removeRow(s.citations, branchID, c.ID)
			storeBucket(s.citationExternalIDs, branchID, c.ID, nil)
		}
	}
	s.cascadeMedia(branchID, "source", id)
	storeBucket(s.sourceExternalIDs, branchID, id, nil)
	removeRow(s.sources, branchID, id)
	return nil
}

// GetCitation retrieves a citation by ID within the branch overlay (ADR-005, #758).
func (s *ReadModelStore) GetCitation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.CitationReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cit, _ := resolveRow(s.citations, branchID, id)
	if cit == nil {
		return nil, nil
	}
	result := *cit
	return &result, nil
}

// GetCitationsByIDs retrieves every visible citation among ids on branchID (#697).
func (s *ReadModelStore) GetCitationsByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.CitationReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return resolveRowsByIDs(s.citations, branchID, ids), nil
}

// compareCitations orders citations by source title, then fact type, then id —
// the order the SQL backends return them in.
func compareCitations(a, b *repository.CitationReadModel) int {
	cmp := strings.Compare(a.SourceTitle, b.SourceTitle)
	if cmp == 0 {
		cmp = strings.Compare(string(a.FactType), string(b.FactType))
	}
	if cmp == 0 {
		cmp = strings.Compare(a.ID.String(), b.ID.String())
	}
	return cmp
}

// ListCitations returns the citations visible on opts.BranchID with pagination.
func (s *ReadModelStore) ListCitations(ctx context.Context, opts repository.ListOptions) ([]repository.CitationReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	resolved := resolveAllRows(s.citations, opts.BranchID)
	citations := make([]repository.CitationReadModel, 0, len(resolved))
	for _, cit := range resolved {
		citations = append(citations, *cit)
	}

	// Sort by source title, then by fact type, then by ID for deterministic ordering
	sort.Slice(citations, func(i, j int) bool {
		cmp := compareCitations(&citations[i], &citations[j])
		if opts.Order == "desc" {
			return cmp > 0
		}
		return cmp < 0
	})

	total := len(citations)
	start, end := pageBounds(len(citations), opts)
	return citations[start:end], total, nil
}

// filterCitations returns the citations of a source or a fact owner visible on
// branchID that keep accepts, in compareCitations order. The filter is applied
// to the winning row, so a branch that re-pointed a citation lists it under
// its new source/owner only. Callers hold s.mu.
func (s *ReadModelStore) filterCitations(branchID domain.BranchID, target uuid.UUID, keep func(*repository.CitationReadModel) bool) []repository.CitationReadModel {
	return keepCitations(resolveReferring(s.citations, s.referrers, branchID, target), keep)
}

// keepCitations returns copies of the citations keep accepts, in
// compareCitations order.
func keepCitations(rows []*repository.CitationReadModel, keep func(*repository.CitationReadModel) bool) []repository.CitationReadModel {
	var results []repository.CitationReadModel
	for _, cit := range rows {
		if keep(cit) {
			results = append(results, *cit)
		}
	}
	sort.Slice(results, func(i, j int) bool { return compareCitations(&results[i], &results[j]) < 0 })
	return results
}

// GetCitationsForSource returns all citations of a source within the branch overlay.
func (s *ReadModelStore) GetCitationsForSource(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID) ([]repository.CitationReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.filterCitations(branchID, sourceID, func(c *repository.CitationReadModel) bool {
		return c.SourceID == sourceID
	}), nil
}

// CountCitationsBySource counts the visible citations of each of sourceIDs on
// branchID (see the interface).
func (s *ReadModelStore) CountCitationsBySource(ctx context.Context, branchID domain.BranchID, sourceIDs []uuid.UUID) (map[uuid.UUID]int, error) {
	counts := make(map[uuid.UUID]int)
	if len(sourceIDs) == 0 {
		return counts, nil
	}
	wanted := make(map[uuid.UUID]bool, len(sourceIDs))
	for _, id := range sourceIDs {
		wanted[id] = true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, cit := range resolveAllRows(s.citations, branchID) {
		if wanted[cit.SourceID] {
			counts[cit.SourceID]++
		}
	}
	return counts, nil
}

// GetCitationsForSources returns the visible citations of any of sourceIDs on
// branchID (see the interface).
func (s *ReadModelStore) GetCitationsForSources(ctx context.Context, branchID domain.BranchID, sourceIDs []uuid.UUID) ([]repository.CitationReadModel, error) {
	if len(sourceIDs) == 0 {
		return nil, nil
	}
	wanted := make(map[uuid.UUID]bool, len(sourceIDs))
	for _, id := range sourceIDs {
		wanted[id] = true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return keepCitations(resolveAllRows(s.citations, branchID), func(c *repository.CitationReadModel) bool {
		return wanted[c.SourceID]
	}), nil
}

// GetCitationsForPerson returns all citations of a person's facts within the
// branch overlay.
func (s *ReadModelStore) GetCitationsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.CitationReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.filterCitations(branchID, personID, func(c *repository.CitationReadModel) bool {
		return c.FactOwnerID == personID && strings.HasPrefix(string(c.FactType), "person_")
	}), nil
}

// GetCitationsForFact returns all citations of a specific fact within the branch
// overlay.
func (s *ReadModelStore) GetCitationsForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, factOwnerID uuid.UUID) ([]repository.CitationReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.filterCitations(branchID, factOwnerID, func(c *repository.CitationReadModel) bool {
		return c.FactType == factType && c.FactOwnerID == factOwnerID
	}), nil
}

// GetCitationsForFactInstance returns the citations of one life event or
// attribute within the branch overlay (see the interface).
func (s *ReadModelStore) GetCitationsForFactInstance(ctx context.Context, branchID domain.BranchID, factType domain.FactType, factOwnerID, factID uuid.UUID) ([]repository.CitationReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.filterCitations(branchID, factOwnerID, func(c *repository.CitationReadModel) bool {
		return c.FactType == factType && c.FactOwnerID == factOwnerID && (c.FactID == nil || *c.FactID == factID)
	}), nil
}

// SaveCitation saves or updates a citation on the given branch (ADR-005, #758).
func (s *ReadModelStore) SaveCitation(ctx context.Context, branchID domain.BranchID, citation *repository.CitationReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := *citation
	s.citations[branchKey{branchID, citation.ID}] = &result
	s.referrers.add(citation.ID, &result.SourceID, &result.FactOwnerID)
	return nil
}

// DeleteCitation removes a citation: a real removal on main, a tombstone on a
// non-main branch. Other branches' rows are untouched.
func (s *ReadModelStore) DeleteCitation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	removeRow(s.citations, branchID, id)
	storeBucket(s.citationExternalIDs, branchID, id, nil)
	return nil
}

// ReplaceCitationExternalIDs replaces all external identifiers for a citation
// on the given branch (#1175), the same bucket model as
// ReplaceSourceExternalIDs.
func (s *ReadModelStore) ReplaceCitationExternalIDs(ctx context.Context, branchID domain.BranchID, citationID uuid.UUID, ids []repository.CitationExternalIDReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	storeBucket(s.citationExternalIDs, branchID, citationID, stampExternalIDs(ids, func(id *repository.CitationExternalIDReadModel, seq int) {
		id.CitationID, id.Sequence = citationID, seq
	}))
	return nil
}

// GetCitationExternalIDs retrieves all external identifiers for a citation
// within the branch overlay, ordered by their original sequence.
func (s *ReadModelStore) GetCitationExternalIDs(ctx context.Context, branchID domain.BranchID, citationID uuid.UUID) ([]repository.CitationExternalIDReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids, _ := resolveBucket(s.citationExternalIDs, branchID, citationID)
	return cloneExternalIDs(ids), nil
}

// ListCitationExternalIDs returns every citation's external identifiers
// visible on the branch, keyed by citation ID.
func (s *ReadModelStore) ListCitationExternalIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID][]repository.CitationExternalIDReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return listExternalIDBuckets(s.citationExternalIDs, branchID), nil
}

// mediaRow is one stored media row (ADR-005, #759). Unlike the other
// single-row maps, a tombstone is a row with deleted set rather than a nil
// entry, because a MAIN tombstone must keep its bytes while a branch shadow
// still borrows them (the blob rule on repository.ReadModelStore). FileData,
// ThumbnailData and their hashes on a branch shadow row of a mainline item are
// always empty.
type mediaRow struct {
	m       repository.MediaReadModel
	deleted bool
}

// mediaWinner returns the row branch resolves for id — its own row, else main's
// — or nil when neither exists. Callers hold s.mu.
func (s *ReadModelStore) mediaWinner(branch domain.BranchID, id uuid.UUID) *mediaRow {
	if r, ok := s.media[branchKey{branch, id}]; ok {
		return r
	}
	if branch != domain.MainBranchID {
		return s.media[branchKey{domain.MainBranchID, id}]
	}
	return nil
}

// visibleMedia returns every live media row branch sees, one per id. Callers
// hold s.mu.
func (s *ReadModelStore) visibleMedia(branch domain.BranchID) []*mediaRow {
	out := make([]*mediaRow, 0)
	seen := make(map[uuid.UUID]bool)
	for k := range s.media {
		if (k.branch != branch && k.branch != domain.MainBranchID) || seen[k.id] {
			continue
		}
		seen[k.id] = true
		if r := s.mediaWinner(branch, k.id); r != nil && !r.deleted {
			out = append(out, r)
		}
	}
	return out
}

// metadataOnly returns a copy of a stored row without its bytes or hashes.
func metadataOnly(r *mediaRow) *repository.MediaReadModel {
	result := r.m
	result.FileData = nil
	result.ThumbnailData = nil
	result.ContentHash = ""
	result.ThumbnailHash = ""
	return &result
}

// GetMedia retrieves media metadata by ID within the branch overlay (ADR-005,
// #759); FileData and ThumbnailData are left empty.
func (s *ReadModelStore) GetMedia(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	r := s.mediaWinner(branchID, id)
	if r == nil || r.deleted {
		return nil, nil
	}
	return s.mediaMetadata(r), nil
}

// rowFile and rowThumbnail are the file and the thumbnail m itself stores.
func rowFile(m *repository.MediaReadModel) repository.MediaContent {
	return repository.MediaContent{Data: m.FileData, Hash: m.ContentHash}
}

func rowThumbnail(m *repository.MediaReadModel) repository.MediaContent {
	return repository.MediaContent{Data: m.ThumbnailData, Hash: m.ThumbnailHash}
}

// sharedMediaBytes returns the file and the thumbnail branch reads for the
// winning row w: w's own, else main's (#759). Callers hold s.mu.
func (s *ReadModelStore) sharedMediaBytes(w *mediaRow, id uuid.UUID) (file, thumb repository.MediaContent) {
	file, thumb = rowFile(&w.m), rowThumbnail(&w.m)
	if main, ok := s.media[branchKey{domain.MainBranchID, id}]; ok && main != w {
		if file.Empty() {
			file = rowFile(&main.m)
		}
		if thumb.Empty() {
			thumb = rowThumbnail(&main.m)
		}
	}
	return file, thumb
}

// mediaMetadata is what the metadata-only reads return for the winning row w:
// its metadata without bytes, with HasContent and HasThumbnail set from the
// shared bytes (#903, #1732). Callers hold s.mu.
func (s *ReadModelStore) mediaMetadata(w *mediaRow) *repository.MediaReadModel {
	result := metadataOnly(w)
	file, thumb := s.sharedMediaBytes(w, w.m.ID)
	result.HasContent = !file.Empty()
	result.HasThumbnail = !thumb.Empty()
	return result
}

// GetMediaWithData retrieves the full media record within the branch overlay:
// the winning row's metadata, and the shared bytes with the content facts of the
// row that holds them (#759).
func (s *ReadModelStore) GetMediaWithData(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	r := s.mediaWinner(branchID, id)
	if r == nil || r.deleted {
		return nil, nil
	}
	result := r.m
	file, thumb := s.sharedMediaBytes(r, id)
	if main, ok := s.media[branchKey{domain.MainBranchID, id}]; ok && rowFile(&r.m).Empty() && !file.Empty() {
		result.MimeType, result.Filename, result.FileSize = main.m.MimeType, main.m.Filename, main.m.FileSize
	}
	result.FileData, result.ContentHash = file.Data, file.Hash
	result.ThumbnailData, result.ThumbnailHash = thumb.Data, thumb.Hash
	result.HasContent = !file.Empty()
	result.HasThumbnail = !thumb.Empty()
	return &result, nil
}

// GetMediaThumbnail retrieves just the thumbnail of a media item visible on
// branchID (#759): its bytes, or its hash.
func (s *ReadModelStore) GetMediaThumbnail(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (repository.MediaContent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	r := s.mediaWinner(branchID, id)
	if r == nil || r.deleted {
		return repository.MediaContent{}, nil
	}
	_, thumb := s.sharedMediaBytes(r, id)
	return thumb, nil
}

// sortMediaNewestFirst sorts by created_at DESC, id DESC (the SQL backends'
// order).
func sortMediaNewestFirst(items []repository.MediaReadModel) {
	sort.Slice(items, func(i, j int) bool {
		cmp := compareTimestamps(items[i].CreatedAt, items[j].CreatedAt)
		if cmp == 0 {
			cmp = strings.Compare(items[i].ID.String(), items[j].ID.String())
		}
		return cmp > 0
	})
}

// ListMediaForEntity returns a paginated list of the media attached to an
// entity as opts.BranchID sees it (ADR-005, #759), newest first; the entity
// filter is decided on each item's winning row.
func (s *ReadModelStore) ListMediaForEntity(ctx context.Context, entityType string, entityID uuid.UUID, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.MediaReadModel
	for _, r := range s.mediaReferring(opts.BranchID, entityID) {
		if r.m.EntityType == entityType && r.m.EntityID == entityID && !opts.Privacy.Hides(r.m.Restriction) {
			results = append(results, *s.mediaMetadata(r))
		}
	}

	total := len(results)
	sortMediaNewestFirst(results)

	// Apply pagination
	if opts.Offset > 0 {
		if opts.Offset >= len(results) {
			results = nil
		} else {
			results = results[opts.Offset:]
		}
	}

	if opts.Limit > 0 && len(results) > opts.Limit {
		results = results[:opts.Limit]
	}

	return results, total, nil
}

// ListMediaInGroup returns the media items branchID sees in group groupID
// (#1478).
func (s *ReadModelStore) ListMediaInGroup(ctx context.Context, branchID domain.BranchID, groupID uuid.UUID) ([]repository.MediaReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.MediaReadModel
	for _, r := range s.mediaReferring(branchID, groupID) {
		if r.m.GroupID != nil && *r.m.GroupID == groupID {
			results = append(results, *s.mediaMetadata(r))
		}
	}
	return results, nil
}

// ListProfilePhotos returns the profile photo branchID sees of each of
// personIDs (#1871).
func (s *ReadModelStore) ListProfilePhotos(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]repository.MediaReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.MediaReadModel
	for _, personID := range personIDs {
		for _, r := range s.mediaReferring(branchID, personID) {
			if r.m.ProfilePhoto && r.m.EntityType == "person" && r.m.EntityID == personID {
				results = append(results, *s.mediaMetadata(r))
			}
		}
	}
	return repository.OneProfilePhotoEach(results), nil
}

// ListAllMedia returns every media item branchID sees, newest first (#1480).
func (s *ReadModelStore) ListAllMedia(ctx context.Context, branchID domain.BranchID) ([]repository.MediaReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.allMedia(branchID), nil
}

// allMedia is ListAllMedia. Callers hold s.mu.
func (s *ReadModelStore) allMedia(branchID domain.BranchID) []repository.MediaReadModel {
	var results []repository.MediaReadModel
	for _, r := range s.visibleMedia(branchID) {
		results = append(results, *s.mediaMetadata(r))
	}
	sortMediaNewestFirst(results)
	return results
}

// ListMediaAwaitingFile returns a page of the media items opts.BranchID sees
// that show no stored file, newest first (#1579).
func (s *ReadModelStore) ListMediaAwaitingFile(ctx context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	awaiting := repository.MediaAwaitingFile(s.allMedia(opts.BranchID), s.allMedia(domain.MainBranchID))
	return repository.Page(awaiting, opts.Offset, opts.Limit), len(awaiting), nil
}

// SaveMedia saves or updates a media record on the given branch (ADR-005,
// #759), clearing any prior tombstone. It enforces the blob rule: on a non-main
// branch an id that has a main row stores no bytes whatever the caller passes,
// and nil bytes never overwrite stored ones.
func (s *ReadModelStore) SaveMedia(ctx context.Context, branchID domain.BranchID, media *repository.MediaReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	key := branchKey{branchID, media.ID}
	row := &mediaRow{m: *media}
	row.m.MorePlaces = slices.Clone(media.MorePlaces) // not shared with the caller's copy
	_, hasMain := s.media[branchKey{domain.MainBranchID, media.ID}]
	prev, hasOwn := s.media[key]
	// A byte-less branch save of an id with no row anywhere is a metadata edit
	// of an item main has since deleted: store nothing rather than a shadow
	// with no bytes (parity with the SQL backends).
	if branchID != domain.MainBranchID && rowFile(media).Empty() && !hasMain && !hasOwn {
		return nil
	}
	if branchID != domain.MainBranchID && hasMain {
		row.m.FileData, row.m.ThumbnailData = nil, nil
		row.m.ContentHash, row.m.ThumbnailHash = "", ""
	}
	if hasOwn {
		if rowFile(&row.m).Empty() {
			row.m.FileData, row.m.ContentHash = prev.m.FileData, prev.m.ContentHash
		}
		if rowThumbnail(&row.m).Empty() {
			row.m.ThumbnailData, row.m.ThumbnailHash = prev.m.ThumbnailData, prev.m.ThumbnailHash
		}
	}
	s.media[key] = row
	s.referrers.add(media.ID, &row.m.EntityID, media.GroupID)
	s.trackMediaShadow(branchID, media.ID)
	if branchID == domain.MainBranchID {
		s.releaseBranchMediaBytes(media.ID, row)
	}
	return nil
}

// releaseBranchMediaBytes clears the byte columns of every branch row of id
// once main's row holds the same bytes — a branch upload merged into main —
// so the bytes are stored exactly once and the branch reads them through the
// main fallback (#759). Callers hold s.mu.
func (s *ReadModelStore) releaseBranchMediaBytes(id uuid.UUID, main *mediaRow) {
	for branch := range s.mediaShadows[id] {
		r, ok := s.media[branchKey{branch, id}]
		if !ok {
			continue
		}
		if !rowFile(&main.m).Empty() {
			r.m.FileData, r.m.ContentHash = nil, ""
		}
		if !rowThumbnail(&main.m).Empty() {
			r.m.ThumbnailData, r.m.ThumbnailHash = nil, ""
		}
		// While main holds the bytes, a shadow carries main's content facts, so
		// it describes the bytes it reads through the fallback even when a file
		// was attached after the shadow was taken (#1504).
		if !rowFile(&main.m).Empty() {
			r.m.MimeType, r.m.Filename, r.m.FileSize = main.m.MimeType, main.m.Filename, main.m.FileSize
		}
	}
}

// DeleteMedia removes a media item on the given branch (ADR-005, #759): a
// metadata-only tombstone off main; on main a real removal, unless a branch
// still shows the item through a live shadow row, in which case main's row
// stays as a tombstone that keeps the shared bytes.
func (s *ReadModelStore) DeleteMedia(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.removeMedia(branchID, id)
	s.collectMainMediaTombstones()
	return nil
}

// cascadeMedia removes, on branch, every media item the branch sees attached
// to (entityType, entityID) — the manual cascade of DeletePerson, DeleteFamily
// and DeleteSource (#759). Callers hold s.mu.
func (s *ReadModelStore) cascadeMedia(branch domain.BranchID, entityType string, entityID uuid.UUID) {
	for _, r := range s.mediaReferring(branch, entityID) {
		if r.m.EntityType == entityType && r.m.EntityID == entityID {
			s.removeMedia(branch, r.m.ID)
		}
	}
	s.collectMainMediaTombstones()
}

// removeMedia deletes one media id on branch under the blob rule. Callers hold
// s.mu.
func (s *ReadModelStore) removeMedia(branch domain.BranchID, id uuid.UUID) {
	if branch == domain.MainBranchID {
		main, ok := s.media[branchKey{domain.MainBranchID, id}]
		if !ok {
			return
		}
		if s.hasLiveMediaShadow(id, domain.MainBranchID) {
			main.deleted = true
			s.mediaTombstones[id] = struct{}{}
			return
		}
		delete(s.media, branchKey{domain.MainBranchID, id})
		return
	}
	w := s.mediaWinner(branch, id)
	if w == nil || w.deleted {
		return // nothing visible to hide
	}
	key := branchKey{branch, id}
	if own, ok := s.media[key]; ok {
		own.deleted = true
		return
	}
	s.media[key] = &mediaRow{m: *metadataOnly(w), deleted: true}
	s.trackMediaShadow(branch, id)
}

// hasLiveMediaShadow reports whether a non-main branch other than except shows
// id through a live row of its own. Callers hold s.mu.
func (s *ReadModelStore) hasLiveMediaShadow(id uuid.UUID, except domain.BranchID) bool {
	for branch := range s.mediaShadows[id] {
		if r, ok := s.media[branchKey{branch, id}]; ok && branch != except && !r.deleted {
			return true
		}
	}
	return false
}

// collectMainMediaTombstones drops every main media tombstone that no live
// branch shadow needs any more. Callers hold s.mu.
func (s *ReadModelStore) collectMainMediaTombstones() {
	for id := range s.mediaTombstones {
		key := branchKey{domain.MainBranchID, id}
		if r, ok := s.media[key]; ok && r.deleted {
			if s.hasLiveMediaShadow(id, domain.MainBranchID) {
				continue // still needed
			}
			delete(s.media, key)
		}
		delete(s.mediaTombstones, id)
	}
}

// GetEvent retrieves a life event by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetEvent(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.EventReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	e, _ := resolveRow(s.events, branchID, id)
	if e == nil {
		return nil, nil
	}
	eventCopy := *e
	return &eventCopy, nil
}

// compareEvents orders life events by fact type, then date (undated last), then
// id — the order the SQL backends return them in.
func compareEvents(a, b *repository.EventReadModel) int {
	cmp := strings.Compare(string(a.FactType), string(b.FactType))
	if cmp == 0 {
		switch {
		case a.DateSort != nil && b.DateSort != nil:
			cmp = a.DateSort.Compare(*b.DateSort)
		case a.DateSort == nil && b.DateSort != nil:
			cmp = 1 // nil dates sort after non-nil
		case a.DateSort != nil && b.DateSort == nil:
			cmp = -1
		}
	}
	if cmp == 0 {
		cmp = strings.Compare(a.ID.String(), b.ID.String())
	}
	return cmp
}

// listOwnerEvents returns the life events of one owner visible on branchID,
// in compareEvents order.
func (s *ReadModelStore) listOwnerEvents(branchID domain.BranchID, ownerType string, ownerID uuid.UUID) []repository.EventReadModel {
	var results []repository.EventReadModel
	for _, e := range resolveReferring(s.events, s.referrers, branchID, ownerID) {
		if e.OwnerType == ownerType && e.OwnerID == ownerID {
			results = append(results, *e)
		}
	}
	sort.Slice(results, func(i, j int) bool { return compareEvents(&results[i], &results[j]) < 0 })
	return results
}

// ListEventsForPerson returns all life events of a person within the branch overlay.
func (s *ReadModelStore) ListEventsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.EventReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listOwnerEvents(branchID, "person", personID), nil
}

// ListEventsForFamily returns all life events of a family within the branch overlay.
func (s *ReadModelStore) ListEventsForFamily(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.EventReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listOwnerEvents(branchID, "family", familyID), nil
}

// ListEvents returns the life events visible on opts.BranchID whose owner
// opts.Privacy shows (ADR-008 §3), with pagination.
func (s *ReadModelStore) ListEvents(ctx context.Context, opts repository.ListOptions) ([]repository.EventReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	resolved := resolveAllRows(s.events, opts.BranchID)
	shown := s.shownOwners(opts.BranchID, opts.Privacy)
	events := make([]repository.EventReadModel, 0, len(resolved))
	for _, e := range resolved {
		if shown.event(e) {
			events = append(events, *e)
		}
	}

	// Sort by fact type, then by date, then by ID for deterministic ordering
	sort.Slice(events, func(i, j int) bool {
		cmp := compareEvents(&events[i], &events[j])
		if opts.Order == "desc" {
			return cmp > 0
		}
		return cmp < 0
	})

	total := len(events)
	start, end := pageBounds(len(events), opts)
	return events[start:end], total, nil
}

// pageBounds clamps opts' offset/limit window to a slice of length n.
func pageBounds(n int, opts repository.ListOptions) (start, end int) {
	start = opts.Offset
	if start > n {
		start = n
	}
	if start < 0 {
		start = 0
	}
	end = start + opts.Limit
	if end > n || opts.Limit < 0 {
		end = n
	}
	return start, end
}

// SaveEvent saves or updates a life event on the given branch (ADR-005).
func (s *ReadModelStore) SaveEvent(ctx context.Context, branchID domain.BranchID, event *repository.EventReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	eventCopy := *event
	s.events[branchKey{branchID, event.ID}] = &eventCopy
	s.referrers.add(event.ID, &eventCopy.OwnerID)
	return nil
}

// DeleteEvent removes a life event: a real removal on main, a tombstone on a
// non-main branch so the main fallback does not resurrect it.
func (s *ReadModelStore) DeleteEvent(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	removeRow(s.events, branchID, id)
	return nil
}

// GetAttribute retrieves an attribute by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetAttribute(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.AttributeReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	a, _ := resolveRow(s.attributes, branchID, id)
	if a == nil {
		return nil, nil
	}
	attrCopy := *a
	return &attrCopy, nil
}

// compareAttributes orders attributes by fact type, then value, then id — the
// order the SQL backends return them in.
func compareAttributes(a, b *repository.AttributeReadModel) int {
	cmp := strings.Compare(string(a.FactType), string(b.FactType))
	if cmp == 0 {
		cmp = strings.Compare(a.Value, b.Value)
	}
	if cmp == 0 {
		cmp = strings.Compare(a.ID.String(), b.ID.String())
	}
	return cmp
}

// ListAttributesForPerson returns all attributes of a person within the branch overlay.
func (s *ReadModelStore) ListAttributesForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.AttributeReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.AttributeReadModel
	for _, a := range resolveReferring(s.attributes, s.referrers, branchID, personID) {
		if a.PersonID == personID {
			results = append(results, *a)
		}
	}
	sort.Slice(results, func(i, j int) bool { return compareAttributes(&results[i], &results[j]) < 0 })
	return results, nil
}

// ListAttributes returns the attributes visible on opts.BranchID whose person
// opts.Privacy shows (ADR-008 §3), with pagination.
func (s *ReadModelStore) ListAttributes(ctx context.Context, opts repository.ListOptions) ([]repository.AttributeReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	resolved := resolveAllRows(s.attributes, opts.BranchID)
	shown := s.shownOwners(opts.BranchID, opts.Privacy)
	attributes := make([]repository.AttributeReadModel, 0, len(resolved))
	for _, a := range resolved {
		if shown.attribute(a) {
			attributes = append(attributes, *a)
		}
	}

	// Sort by fact type, then by value, then by ID for deterministic ordering
	sort.Slice(attributes, func(i, j int) bool {
		cmp := compareAttributes(&attributes[i], &attributes[j])
		if opts.Order == "desc" {
			return cmp > 0
		}
		return cmp < 0
	})

	total := len(attributes)
	start, end := pageBounds(len(attributes), opts)
	return attributes[start:end], total, nil
}

// SaveAttribute saves or updates an attribute on the given branch (ADR-005).
func (s *ReadModelStore) SaveAttribute(ctx context.Context, branchID domain.BranchID, attribute *repository.AttributeReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	attrCopy := *attribute
	s.attributes[branchKey{branchID, attribute.ID}] = &attrCopy
	s.referrers.add(attribute.ID, &attrCopy.PersonID)
	return nil
}

// DeleteAttribute removes an attribute: a real removal on main, a tombstone on a
// non-main branch.
func (s *ReadModelStore) DeleteAttribute(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	removeRow(s.attributes, branchID, id)
	return nil
}

// GetSurnameIndex returns a list of unique surnames with counts and letter
// distribution, aggregated over branchID's overlay of persons (ADR-005).
func (s *ReadModelStore) GetSurnameIndex(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.SurnameEntry, []repository.LetterCount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	surnameCount := make(map[string]int)
	surnamesByLetter := make(map[string]map[string]bool) // letter -> set of surnames

	for _, p := range resolveAllRows(s.persons, branchID) {
		if privacy.Protects(p) {
			continue
		}
		surname := p.Surname
		surnameCount[surname]++
		if surname != "" {
			letter := strings.ToUpper(string(surname[0]))
			if surnamesByLetter[letter] == nil {
				surnamesByLetter[letter] = make(map[string]bool)
			}
			surnamesByLetter[letter][surname] = true
		}
	}

	surnames := make([]repository.SurnameEntry, 0, len(surnameCount))
	for name, count := range surnameCount {
		surnames = append(surnames, repository.SurnameEntry{Surname: name, Count: count})
	}
	sort.Slice(surnames, func(i, j int) bool {
		return surnames[i].Surname < surnames[j].Surname
	})

	letters := make([]repository.LetterCount, 0, len(surnamesByLetter))
	for letter, surnameSet := range surnamesByLetter {
		letters = append(letters, repository.LetterCount{Letter: letter, Count: len(surnameSet)})
	}
	sort.Slice(letters, func(i, j int) bool {
		return letters[i].Letter < letters[j].Letter
	})

	return surnames, letters, nil
}

// GetSurnamesByLetter returns surnames starting with a specific letter, aggregated
// over branchID's overlay of persons (ADR-005).
func (s *ReadModelStore) GetSurnamesByLetter(ctx context.Context, branchID domain.BranchID, letter string, privacy repository.Privacy) ([]repository.SurnameEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	surnameCount := make(map[string]int)
	for _, p := range resolveAllRows(s.persons, branchID) {
		surname := p.Surname
		if surname != "" && strings.EqualFold(string(surname[0]), letter) && !privacy.Protects(p) {
			surnameCount[surname]++
		}
	}

	surnames := make([]repository.SurnameEntry, 0, len(surnameCount))
	for name, count := range surnameCount {
		surnames = append(surnames, repository.SurnameEntry{Surname: name, Count: count})
	}
	sort.Slice(surnames, func(i, j int) bool {
		return surnames[i].Surname < surnames[j].Surname
	})

	return surnames, nil
}

// GetPersonsBySurname returns persons with a specific surname from opts.BranchID's
// overlay of persons (ADR-005).
func (s *ReadModelStore) GetPersonsBySurname(ctx context.Context, surname string, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.PersonReadModel
	for _, p := range resolveAllRows(s.persons, opts.BranchID) {
		if strings.EqualFold(p.Surname, surname) && !opts.Privacy.Protects(p) {
			results = append(results, *p)
		}
	}

	total := len(results)

	// Sort by given name, then id (the SQL stores' order).
	sort.Slice(results, func(i, j int) bool {
		if results[i].GivenName != results[j].GivenName {
			return results[i].GivenName < results[j].GivenName
		}
		return bytes.Compare(results[i].ID[:], results[j].ID[:]) < 0
	})

	// Apply pagination
	if opts.Offset > 0 && opts.Offset < len(results) {
		results = results[opts.Offset:]
	} else if opts.Offset >= len(results) {
		results = nil
	}
	if opts.Limit > 0 && opts.Limit < len(results) {
		results = results[:opts.Limit]
	}

	return results, total, nil
}

// GetPlaceHierarchy returns the places directly under parent in the
// repository.PlaceTree of branchID's overlay of persons' birth and death
// places (ADR-005, ADR-009 §4), as on the SQL stores; the memory store has no
// key column and computes each key on read.
func (s *ReadModelStore) GetPlaceHierarchy(ctx context.Context, branchID domain.BranchID, parent uuid.UUID, privacy repository.Privacy) (*repository.PlaceLevel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	level, _ := s.placeTree(branchID, privacy).Level(parent)
	return &level, nil
}

// placeTree builds the repository.PlaceTree of the birth and death places of
// branchID's overlay of persons that privacy shows. The caller holds s.mu.
func (s *ReadModelStore) placeTree(branchID domain.BranchID, privacy repository.Privacy) *repository.PlaceTree {
	counts := make(map[[2]string]int)
	for _, p := range resolveAllRows(s.persons, branchID) {
		if !privacy.Protects(p) && (p.BirthPlace != "" || p.DeathPlace != "") {
			counts[[2]string{p.BirthPlace, p.DeathPlace}]++
		}
	}
	people := make([]repository.PersonPlaces, 0, len(counts))
	for places, n := range counts {
		people = append(people, repository.PersonPlaces{
			BirthKey: repository.PlaceKey(places[0]), BirthText: places[0],
			DeathKey: repository.PlaceKey(places[1]), DeathText: places[1],
			Count: n,
		})
	}
	return repository.BuildPlaceTree(people, s.placeFacts(), repository.PlaceAliasesByKey(s.placeAliases), s.placeForms)
}

// GetPersonsByPlace returns the persons of opts.BranchID's overlay (ADR-005)
// whose birth or death place is one of the keys at or beneath the place in
// the same repository.PlaceTree GetPlaceHierarchy reads.
func (s *ReadModelStore) GetPersonsByPlace(ctx context.Context, place uuid.UUID, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	keys := s.placeTree(opts.BranchID, opts.Privacy).KeysUnder(place)
	var results []repository.PersonReadModel
	for _, p := range resolveAllRows(s.persons, opts.BranchID) {
		under := slices.Contains(keys, repository.PlaceKey(p.BirthPlace)) || slices.Contains(keys, repository.PlaceKey(p.DeathPlace))
		if under && !opts.Privacy.Protects(p) {
			results = append(results, *p)
		}
	}

	total := len(results)

	// Sort by surname
	sort.Slice(results, func(i, j int) bool {
		if results[i].Surname != results[j].Surname {
			return results[i].Surname < results[j].Surname
		}
		if results[i].GivenName != results[j].GivenName {
			return results[i].GivenName < results[j].GivenName
		}
		return bytes.Compare(results[i].ID[:], results[j].ID[:]) < 0
	})

	// Apply pagination
	if opts.Offset > 0 && opts.Offset < len(results) {
		results = results[opts.Offset:]
	} else if opts.Offset >= len(results) {
		results = nil
	}
	if opts.Limit > 0 && opts.Limit < len(results) {
		results = results[:opts.Limit]
	}

	return results, total, nil
}

// GetCemeteryIndex returns burial/cremation places, one per place key
// (repository.CemeteryIndex), with the number of distinct owners placed there,
// counted over branchID's overlay of life events (ADR-005).
// A branch that tombstoned a person also tombstoned that person's life events
// (DeletePerson's cascade), so the index agrees with GetPersonsByCemetery.
func (s *ReadModelStore) GetCemeteryIndex(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.CemeteryEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// The owners privacy shows, as the SQL stores join them; nil when it shows
	// everyone.
	var shown map[uuid.UUID]bool
	if !privacy.SeesAll() {
		shown = make(map[uuid.UUID]bool)
		for _, p := range resolveAllRows(s.persons, branchID) {
			shown[p.ID] = !privacy.Protects(p)
		}
	}

	var uses []repository.CemeteryUse
	for _, e := range resolveAllRows(s.events, branchID) {
		if e.FactType != domain.FactPersonBurial && e.FactType != domain.FactPersonCremation {
			continue
		}
		if shown != nil && !shown[e.OwnerID] {
			continue
		}
		uses = append(uses, repository.CemeteryUse{Key: repository.PlaceKey(e.Place), Text: e.Place, OwnerID: e.OwnerID})
	}
	return repository.CemeteryIndex(uses, repository.PlaceAliasesByKey(s.placeAliases)), nil
}

// ListPlaces returns the places in use within branchID's overlay, from the
// places of the records privacy shows (repository.Places), as on the SQL
// stores. The memory store has no key column and computes each key on read.
func (s *ReadModelStore) ListPlaces(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.PlaceReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return repository.Places(s.placeUses(branchID, privacy), s.placeFacts(), repository.PlaceAliasesByKey(s.placeAliases), privacy), nil
}

// ListUnmappedPlaces returns the no-coordinates worklist from the records
// ListPlaces reads (repository.UnmappedPlaces), as on the SQL stores.
func (s *ReadModelStore) ListUnmappedPlaces(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.UnmappedPlace, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return repository.UnmappedPlaces(s.placeUses(branchID, privacy), s.placeFacts(), repository.PlaceAliasesByKey(s.placeAliases)), nil
}

// placeUses counts the place texts, with their own pairs, of the records
// visitShownPlaces visits. The caller holds s.mu.
func (s *ReadModelStore) placeUses(branchID domain.BranchID, privacy repository.Privacy) []repository.PlaceUse {
	// A use is keyed by value; "" stands for an unset half, which is how
	// repository.ResolveCoordinates reads an empty one too.
	type use struct{ text, lat, long string }
	counts := make(map[use]int)
	s.visitShownPlaces(branchID, privacy, func(place string, lat, long *string) {
		if place != "" {
			counts[use{place, valueOrEmpty(lat), valueOrEmpty(long)}]++
		}
	})
	uses := make([]repository.PlaceUse, 0, len(counts))
	for u, n := range counts {
		uses = append(uses, repository.PlaceUse{Key: repository.PlaceKey(u.text), Text: u.text,
			Latitude: nilIfEmpty(u.lat), Longitude: nilIfEmpty(u.long), Count: n})
	}
	return uses
}

// visitShownPlaces calls visit with the place text and own pair of each of
// the five place-bearing rows of branchID's overlay that privacy shows. A
// family's marriage place is shown only when the family is not hidden and
// each partner is shown, and a life event or attribute only when its owner
// is shown (ADR-008 §3). The caller holds s.mu.
func (s *ReadModelStore) visitShownPlaces(branchID domain.BranchID, privacy repository.Privacy, visit func(place string, lat, long *string)) {
	shown := s.shownOwners(branchID, privacy)
	for _, p := range resolveAllRows(s.persons, branchID) {
		if shown.person(p.ID) {
			visit(p.BirthPlace, p.BirthPlaceLat, p.BirthPlaceLong)
			visit(p.DeathPlace, p.DeathPlaceLat, p.DeathPlaceLong)
		}
	}
	for _, f := range resolveAllRows(s.families, branchID) {
		if shown.family(f.ID) {
			visit(f.MarriagePlace, f.MarriagePlaceLat, f.MarriagePlaceLong)
		}
	}
	for _, e := range resolveAllRows(s.events, branchID) {
		if shown.event(e) {
			visit(e.Place, e.PlaceLat, e.PlaceLong)
		}
	}
	for _, a := range resolveAllRows(s.attributes, branchID) {
		if shown.attribute(a) {
			visit(a.Place, a.PlaceLat, a.PlaceLong)
		}
	}
}

// ownersShown is what one privacy shows of a branch's overlay: the people
// shown in full, and the families whose own facts are shown. When the privacy
// hides nothing (all) it shows every owner, and the maps stay empty.
type ownersShown struct {
	all              bool
	people, families map[uuid.UUID]bool
}

// shownOwners returns the owners privacy shows on branchID: a person it does
// not protect, a family it does not hide whose every partner is such a person
// (ADR-008 §3). The caller holds s.mu.
func (s *ReadModelStore) shownOwners(branchID domain.BranchID, privacy repository.Privacy) ownersShown {
	shown := ownersShown{all: privacy.SeesAll(), people: make(map[uuid.UUID]bool), families: make(map[uuid.UUID]bool)}
	if shown.all {
		return shown
	}
	for _, p := range resolveAllRows(s.persons, branchID) {
		if !privacy.Protects(p) {
			shown.people[p.ID] = true
		}
	}
	partnerShown := func(id *uuid.UUID) bool { return id == nil || shown.people[*id] }
	for _, f := range resolveAllRows(s.families, branchID) {
		if !privacy.Hides(f.Restriction) && partnerShown(f.Partner1ID) && partnerShown(f.Partner2ID) {
			shown.families[f.ID] = true
		}
	}
	return shown
}

// person reports whether the person id is shown.
func (o ownersShown) person(id uuid.UUID) bool { return o.all || o.people[id] }

// family reports whether the family id's own facts are shown.
func (o ownersShown) family(id uuid.UUID) bool { return o.all || o.families[id] }

// event reports whether the owner of e is shown.
func (o ownersShown) event(e *repository.EventReadModel) bool {
	return o.all || e.OwnerType == "person" && o.person(e.OwnerID) || e.OwnerType == "family" && o.family(e.OwnerID)
}

// attribute reports whether the person of a is shown.
func (o ownersShown) attribute(a *repository.AttributeReadModel) bool { return o.person(a.PersonID) }

// valueOrEmpty is *v, or "" when v is nil.
func valueOrEmpty(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// nilIfEmpty is a pointer to v, or nil when v is "".
func nilIfEmpty(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// placeFacts returns a copy of every places row. The caller holds s.mu.
func (s *ReadModelStore) placeFacts() []repository.PlaceFactsReadModel {
	facts := make([]repository.PlaceFactsReadModel, 0, len(s.places))
	for _, f := range s.places {
		facts = append(facts, *f)
	}
	sort.Slice(facts, func(i, j int) bool { return facts[i].Key < facts[j].Key })
	return facts
}

// SavePlaceFacts inserts or replaces a place's facts (main-only, PL-005).
func (s *ReadModelStore) SavePlaceFacts(ctx context.Context, facts *repository.PlaceFactsReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := *facts
	s.places[f.ID] = &f
	return nil
}

// GetPlaceFacts returns the facts of the place with id, or nil.
func (s *ReadModelStore) GetPlaceFacts(ctx context.Context, id uuid.UUID) (*repository.PlaceFactsReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	f, ok := s.places[id]
	if !ok {
		return nil, nil
	}
	result := *f
	return &result, nil
}

// ListPlaceFacts returns the facts of every place that has any, by key; they
// are main's on every branch (PL-005).
func (s *ReadModelStore) ListPlaceFacts(ctx context.Context, _ domain.BranchID) ([]repository.PlaceFactsReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.placeFacts(), nil
}

// ListPlaceAliases returns every row of place_aliases, by key.
func (s *ReadModelStore) ListPlaceAliases(ctx context.Context) ([]repository.PlaceAliasReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.placeAliases), nil
}

// ReplacePlaceAliases replaces every row of place_aliases (main-only, PL-005).
func (s *ReadModelStore) ReplacePlaceAliases(ctx context.Context, aliases []repository.PlaceAliasReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.placeAliases = slices.Clone(aliases)
	sort.Slice(s.placeAliases, func(i, j int) bool { return s.placeAliases[i].Key < s.placeAliases[j].Key })
	return nil
}

// ListPlaceDismissals returns every row of place_dismissals, by key and other
// key.
func (s *ReadModelStore) ListPlaceDismissals(ctx context.Context) ([]repository.PlaceDismissalReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	dismissals := slices.Collect(maps.Keys(s.placeDismissals))
	slices.SortFunc(dismissals, func(a, b repository.PlaceDismissalReadModel) int {
		if c := strings.Compare(a.Key, b.Key); c != 0 {
			return c
		}
		return strings.Compare(a.OtherKey, b.OtherKey)
	})
	return dismissals, nil
}

// SavePlaceDismissal adds a row to place_dismissals (main-only, PL-005).
func (s *ReadModelStore) SavePlaceDismissal(ctx context.Context, d repository.PlaceDismissalReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.placeDismissals[d] = struct{}{}
	return nil
}

// ListGedcomSchemaTags returns every row of gedcom_schema_tags, as a URI by
// tag (main-only, #1852).
func (s *ReadModelStore) ListGedcomSchemaTags(ctx context.Context) (map[string]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.gedcomSchemaTags), nil
}

// SaveGedcomSchemaTags upserts each tag's URI (main-only, #1852).
func (s *ReadModelStore) SaveGedcomSchemaTags(ctx context.Context, tags map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.Copy(s.gedcomSchemaTags, tags)
	return nil
}

// ReplacePlaceForms replaces a place's forms (main-only, PL-005).
func (s *ReadModelStore) ReplacePlaceForms(ctx context.Context, placeID uuid.UUID, forms []repository.PlaceFormReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(forms) == 0 {
		delete(s.placeForms, placeID)
		return nil
	}
	stored := slices.Clone(forms)
	for i := range stored {
		stored[i].PlaceID = placeID
	}
	slices.SortFunc(stored, func(a, b repository.PlaceFormReadModel) int { return strings.Compare(a.PositionalKey, b.PositionalKey) })
	s.placeForms[placeID] = stored
	return nil
}

// ListPlaceForms returns every place's forms, keyed by place ID.
func (s *ReadModelStore) ListPlaceForms(ctx context.Context) (map[uuid.UUID][]repository.PlaceFormReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[uuid.UUID][]repository.PlaceFormReadModel, len(s.placeForms))
	for id, forms := range s.placeForms {
		out[id] = slices.Clone(forms)
	}
	return out, nil
}

// ReplacePlaceExternalIDs replaces a place's external IDs (main-only, PL-005).
func (s *ReadModelStore) ReplacePlaceExternalIDs(ctx context.Context, placeID uuid.UUID, ids []repository.PlaceExternalIDReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored := stampExternalIDs(ids, func(id *repository.PlaceExternalIDReadModel, seq int) {
		id.PlaceID, id.Sequence = placeID, seq
	})
	if stored == nil {
		delete(s.placeExternalIDs, placeID)
		return nil
	}
	s.placeExternalIDs[placeID] = stored
	return nil
}

// ListPlaceExternalIDs returns every place's external IDs, keyed by place ID.
func (s *ReadModelStore) ListPlaceExternalIDs(ctx context.Context) (map[uuid.UUID][]repository.PlaceExternalIDReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[uuid.UUID][]repository.PlaceExternalIDReadModel, len(s.placeExternalIDs))
	for id, ids := range s.placeExternalIDs {
		out[id] = slices.Clone(ids)
	}
	return out, nil
}

// GetPersonsByCemetery returns persons with burial/cremation events at the given
// place. Both sides of the join resolve through opts.BranchID's overlay (ADR-005):
// the branch-visible life events pick the owners, the branch-visible persons are
// returned.
func (s *ReadModelStore) GetPersonsByCemetery(ctx context.Context, place string, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Find distinct person IDs with burial/cremation events whose place has
	// the cemetery's key.
	aliases := repository.PlaceAliasesByKey(s.placeAliases)
	want := aliases.Resolve(repository.PlaceKey(place))
	matchedIDs := make(map[uuid.UUID]struct{})
	for _, e := range resolveAllRows(s.events, opts.BranchID) {
		if e.FactType != domain.FactPersonBurial && e.FactType != domain.FactPersonCremation {
			continue
		}
		if key := repository.PlaceKey(e.Place); key != "" && aliases.Resolve(key) == want {
			matchedIDs[e.OwnerID] = struct{}{}
		}
	}

	var results []repository.PersonReadModel
	for _, p := range resolveAllRows(s.persons, opts.BranchID) {
		if _, ok := matchedIDs[p.ID]; ok && !opts.Privacy.Protects(p) {
			results = append(results, *p)
		}
	}

	total := len(results)

	// Sort by surname, then given name
	sort.Slice(results, func(i, j int) bool {
		if results[i].Surname != results[j].Surname {
			return results[i].Surname < results[j].Surname
		}
		if results[i].GivenName != results[j].GivenName {
			return results[i].GivenName < results[j].GivenName
		}
		return bytes.Compare(results[i].ID[:], results[j].ID[:]) < 0
	})

	// Apply pagination
	if opts.Offset > 0 && opts.Offset < len(results) {
		results = results[opts.Offset:]
	} else if opts.Offset >= len(results) {
		results = nil
	}
	if opts.Limit > 0 && opts.Limit < len(results) {
		results = results[:opts.Limit]
	}

	return results, total, nil
}

// GetMapLocations returns aggregated geographic locations from the effective
// birth/death coordinates of branchID's overlay of persons (ADR-005, ADR-009
// §9), grouped by repository.MapLocations as on the SQL stores.
func (s *ReadModelStore) GetMapLocations(ctx context.Context, branchID domain.BranchID, privacy repository.Privacy) ([]repository.MapLocation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	facts := repository.PlaceFactsByKey(s.placeFacts())
	aliases := repository.PlaceAliasesByKey(s.placeAliases)
	persons := resolveAllRows(s.persons, branchID)
	// The SQL stores read the birth uses, then the death uses, each ordered
	// by place text; so does this one.
	sort.SliceStable(persons, func(i, j int) bool { return bytes.Compare(persons[i].ID[:], persons[j].ID[:]) < 0 })
	var births, deaths []repository.MapUse
	for _, p := range persons {
		if privacy.Protects(p) {
			continue
		}
		person := repository.MapPerson{
			ID: p.ID, GivenName: p.GivenName, Surname: p.Surname,
			Restriction: p.Restriction, LivingFacts: p.LivingFacts(),
		}
		if key := aliases.Resolve(repository.PlaceKey(p.BirthPlace)); key != "" {
			births = append(births, repository.MapUse{Person: person, EventType: "birth", Text: p.BirthPlace, Key: key,
				Latitude: p.BirthPlaceLat, Longitude: p.BirthPlaceLong, Origin: p.BirthPlaceOrigin, Place: facts[key]})
		}
		if key := aliases.Resolve(repository.PlaceKey(p.DeathPlace)); key != "" {
			deaths = append(deaths, repository.MapUse{Person: person, EventType: "death", Text: p.DeathPlace, Key: key,
				Latitude: p.DeathPlaceLat, Longitude: p.DeathPlaceLong, Origin: p.DeathPlaceOrigin, Place: facts[key]})
		}
	}
	byText := func(uses []repository.MapUse) {
		sort.SliceStable(uses, func(i, j int) bool { return uses[i].Text < uses[j].Text })
	}
	byText(births)
	byText(deaths)
	return repository.MapLocations(append(births, deaths...)), nil
}

// GetBrickWalls returns persons with brick wall status.
//
// MAIN-ONLY: brick walls are event-sourced (#802), but only main writes them so
// far (branch-scoping them is follow-up under #676), so reading a branch overlay
// here would report shadow rows whose brick-wall fields no writer maintains.
func (s *ReadModelStore) GetBrickWalls(ctx context.Context, includeResolved bool, privacy repository.Privacy) ([]repository.BrickWallEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var entries []repository.BrickWallEntry
	for _, p := range resolveAllRows(s.persons, domain.MainBranchID) {
		if p.BrickWallSince == nil || privacy.Protects(p) {
			continue
		}
		if !includeResolved && p.BrickWallResolvedAt != nil {
			continue
		}
		entries = append(entries, repository.BrickWallEntry{
			PersonID:   p.ID,
			PersonName: p.FullName,
			Note:       p.BrickWallNote,
			Since:      *p.BrickWallSince,
			ResolvedAt: p.BrickWallResolvedAt,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Since.After(entries[j].Since)
	})

	return entries, nil
}

// GetNote retrieves a note by ID within the branch overlay (ADR-005, #758).
func (s *ReadModelStore) GetNote(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.NoteReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	n, _ := resolveRow(s.notes, branchID, id)
	if n == nil {
		return nil, nil
	}
	result := *n
	return &result, nil
}

// ListNotes returns a paginated list of the notes visible on opts.BranchID.
func (s *ReadModelStore) ListNotes(ctx context.Context, opts repository.ListOptions) ([]repository.NoteReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.NoteReadModel
	for _, n := range resolveAllRows(s.notes, opts.BranchID) {
		results = append(results, *n)
	}

	total := len(results)

	// Sort by updated_at (id breaks ties so pages are stable)
	asc := opts.Order == "asc"
	sort.Slice(results, func(i, j int) bool {
		cmp := compareTimestamps(results[i].UpdatedAt, results[j].UpdatedAt)
		if cmp == 0 {
			cmp = strings.Compare(results[i].ID.String(), results[j].ID.String())
		}
		if asc {
			return cmp < 0
		}
		return cmp > 0
	})

	// Apply pagination
	if opts.Offset > 0 && opts.Offset < len(results) {
		results = results[opts.Offset:]
	} else if opts.Offset >= len(results) {
		results = nil
	}
	if opts.Limit > 0 && opts.Limit < len(results) {
		results = results[:opts.Limit]
	}

	return results, total, nil
}

// SaveNote saves or updates a note on the given branch (ADR-005, #758).
func (s *ReadModelStore) SaveNote(ctx context.Context, branchID domain.BranchID, note *repository.NoteReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := *note
	s.notes[branchKey{branchID, note.ID}] = &result
	return nil
}

// DeleteNote removes a note: a real removal on main, a tombstone on a non-main
// branch.
func (s *ReadModelStore) DeleteNote(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	removeRow(s.notes, branchID, id)
	return nil
}

// GetSubmitter retrieves a submitter by ID.
func (s *ReadModelStore) GetSubmitter(ctx context.Context, id uuid.UUID) (*repository.SubmitterReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	sub, exists := s.submitters[id]
	if !exists {
		return nil, nil
	}
	result := *sub
	return &result, nil
}

// ListSubmitters returns a paginated list of submitters.
func (s *ReadModelStore) ListSubmitters(ctx context.Context, opts repository.ListOptions) ([]repository.SubmitterReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.SubmitterReadModel
	for _, sub := range s.submitters {
		results = append(results, *sub)
	}

	total := len(results)

	// Sort by updated_at (or name), then id, as the SQL stores do.
	asc := opts.Order == "asc"
	sort.Slice(results, func(i, j int) bool {
		var cmp int
		if opts.Sort == "name" {
			cmp = strings.Compare(results[i].Name, results[j].Name)
		} else {
			cmp = compareTimestamps(results[i].UpdatedAt, results[j].UpdatedAt)
		}
		if cmp == 0 {
			cmp = bytes.Compare(results[i].ID[:], results[j].ID[:])
		}
		if asc {
			return cmp < 0
		}
		return cmp > 0
	})

	// Apply pagination
	if opts.Offset > 0 && opts.Offset < len(results) {
		results = results[opts.Offset:]
	} else if opts.Offset >= len(results) {
		results = nil
	}
	if opts.Limit > 0 && opts.Limit < len(results) {
		results = results[:opts.Limit]
	}

	return results, total, nil
}

// SaveSubmitter saves or updates a submitter.
func (s *ReadModelStore) SaveSubmitter(ctx context.Context, submitter *repository.SubmitterReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := *submitter
	s.submitters[submitter.ID] = &result
	return nil
}

// DeleteSubmitter removes a submitter.
func (s *ReadModelStore) DeleteSubmitter(ctx context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.submitters, id)
	return nil
}

// copyHistoricalEvent returns a copy of e that shares no slice or pointer
// with it.
func copyHistoricalEvent(e *repository.HistoricalEventReadModel) repository.HistoricalEventReadModel {
	c := *e
	if e.EndYear != nil {
		end := *e.EndYear
		c.EndYear = &end
	}
	c.Countries = slices.Clone(e.Countries)
	c.Citations = slices.Clone(e.Citations)
	return c
}

// GetHistoricalEvent returns the user-entered historical event with id, or nil.
func (s *ReadModelStore) GetHistoricalEvent(ctx context.Context, id uuid.UUID) (*repository.HistoricalEventReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.historicalEvents[id]
	if !ok {
		return nil, nil
	}
	c := copyHistoricalEvent(e)
	return &c, nil
}

// ListHistoricalEvents returns every user-entered historical event in
// repository.SortHistoricalEvents order.
func (s *ReadModelStore) ListHistoricalEvents(ctx context.Context) ([]repository.HistoricalEventReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]repository.HistoricalEventReadModel, 0, len(s.historicalEvents))
	for _, e := range s.historicalEvents {
		out = append(out, copyHistoricalEvent(e))
	}
	repository.SortHistoricalEvents(out)
	return out, nil
}

// SaveHistoricalEvent saves or replaces a user-entered historical event.
func (s *ReadModelStore) SaveHistoricalEvent(ctx context.Context, event *repository.HistoricalEventReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := copyHistoricalEvent(event)
	s.historicalEvents[event.ID] = &c
	return nil
}

// DeleteHistoricalEvent removes a user-entered historical event.
func (s *ReadModelStore) DeleteHistoricalEvent(ctx context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.historicalEvents, id)
	return nil
}

// ListHiddenHistoricalEvents returns the IDs of the hidden bundled events, in
// ID order.
func (s *ReadModelStore) ListHiddenHistoricalEvents(ctx context.Context) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := slices.Collect(maps.Keys(s.hiddenHistorical))
	slices.Sort(ids)
	return ids, nil
}

// SetHistoricalEventHidden hides or shows the bundled event with id.
func (s *ReadModelStore) SetHistoricalEventHidden(ctx context.Context, id string, hidden bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if hidden {
		s.hiddenHistorical[id] = struct{}{}
	} else {
		delete(s.hiddenHistorical, id)
	}
	return nil
}

// GetRepository retrieves a repository by ID.
func (s *ReadModelStore) GetRepository(ctx context.Context, id uuid.UUID) (*repository.RepositoryReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	repo, exists := s.repositories[id]
	if !exists {
		return nil, nil
	}
	result := *repo
	return &result, nil
}

// ListRepositories returns a paginated list of repositories.
func (s *ReadModelStore) ListRepositories(ctx context.Context, opts repository.ListOptions) ([]repository.RepositoryReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.RepositoryReadModel
	for _, repo := range s.repositories {
		results = append(results, *repo)
	}

	total := len(results)

	// Sort by name or updated_at (matches the postgres/sqlite implementations,
	// which default to updated_at and switch to name when opts.Sort == "name").
	sortField := opts.Sort
	if sortField == "" {
		sortField = "updated_at"
	}
	asc := opts.Order == "asc"
	sort.Slice(results, func(i, j int) bool {
		var cmp int
		if sortField == "name" {
			cmp = strings.Compare(results[i].Name, results[j].Name)
		} else {
			cmp = compareTimestamps(results[i].UpdatedAt, results[j].UpdatedAt)
		}
		// id is a stable tie-breaker so pagination is deterministic when sort
		// keys collide, matching the postgres/sqlite implementations.
		if cmp == 0 {
			cmp = strings.Compare(results[i].ID.String(), results[j].ID.String())
		}
		if asc {
			return cmp < 0
		}
		return cmp > 0
	})

	// Apply pagination
	if opts.Offset > 0 && opts.Offset < len(results) {
		results = results[opts.Offset:]
	} else if opts.Offset >= len(results) {
		results = nil
	}
	if opts.Limit > 0 && opts.Limit < len(results) {
		results = results[:opts.Limit]
	}

	return results, total, nil
}

// SaveRepository saves or updates a repository.
func (s *ReadModelStore) SaveRepository(ctx context.Context, repo *repository.RepositoryReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := *repo
	s.repositories[repo.ID] = &result
	return nil
}

// DeleteRepository removes a repository.
func (s *ReadModelStore) DeleteRepository(ctx context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.repositories, id)
	delete(s.repositoryExternalIDs, id)
	return nil
}

// GetAssociation retrieves an association by ID within the branch overlay (ADR-005).
func (s *ReadModelStore) GetAssociation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.AssociationReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	assoc, _ := resolveRow(s.associations, branchID, id)
	if assoc == nil {
		return nil, nil
	}
	result := *assoc
	return &result, nil
}

// ListAssociations returns a paginated list of the associations visible on
// opts.BranchID.
func (s *ReadModelStore) ListAssociations(ctx context.Context, opts repository.ListOptions) ([]repository.AssociationReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.AssociationReadModel
	for _, assoc := range resolveAllRows(s.associations, opts.BranchID) {
		results = append(results, *assoc)
	}

	total := len(results)

	// Sort by role or updated_at
	sortField := opts.Sort
	if sortField == "" {
		sortField = "updated_at"
	}
	asc := opts.Order == "asc"
	sort.Slice(results, func(i, j int) bool {
		var cmp int
		if sortField == "role" {
			cmp = strings.Compare(results[i].Role, results[j].Role)
		} else {
			cmp = compareTimestamps(results[i].UpdatedAt, results[j].UpdatedAt)
		}
		if !asc {
			cmp = -cmp
		}
		// id breaks ties ascending in both directions, as the SQL stores do.
		if cmp == 0 {
			cmp = bytes.Compare(results[i].ID[:], results[j].ID[:])
		}
		return cmp < 0
	})

	// Apply pagination
	if opts.Offset > 0 && opts.Offset < len(results) {
		results = results[opts.Offset:]
	} else if opts.Offset >= len(results) {
		results = nil
	}
	if opts.Limit > 0 && opts.Limit < len(results) {
		results = results[:opts.Limit]
	}

	return results, total, nil
}

// ListAssociationsForPerson returns all associations visible on branchID in
// which the person is either the subject or the associate.
func (s *ReadModelStore) ListAssociationsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.AssociationReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.AssociationReadModel
	for _, assoc := range resolveReferring(s.associations, s.referrers, branchID, personID) {
		if assoc.PersonID == personID || assoc.AssociateID == personID {
			results = append(results, *assoc)
		}
	}

	// Sort by role, then updated_at
	sort.Slice(results, func(i, j int) bool {
		cmp := strings.Compare(results[i].Role, results[j].Role)
		if cmp != 0 {
			return cmp < 0
		}
		return results[i].UpdatedAt.After(results[j].UpdatedAt)
	})

	return results, nil
}

// ListAssociationsForFamily returns the associations visible on branchID that
// the family owns (#1981), ordered as ListAssociationsForPerson orders them.
func (s *ReadModelStore) ListAssociationsForFamily(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) ([]repository.AssociationReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.AssociationReadModel
	for _, assoc := range resolveReferring(s.associations, s.referrers, branchID, familyID) {
		if assoc.FamilyID != nil && *assoc.FamilyID == familyID {
			results = append(results, *assoc)
		}
	}
	sort.Slice(results, func(i, j int) bool {
		if c := strings.Compare(results[i].Role, results[j].Role); c != 0 {
			return c < 0
		}
		return results[i].UpdatedAt.After(results[j].UpdatedAt)
	})
	return results, nil
}

// SaveAssociation saves or updates an association on the given branch (ADR-005).
func (s *ReadModelStore) SaveAssociation(ctx context.Context, branchID domain.BranchID, assoc *repository.AssociationReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := *assoc
	s.associations[branchKey{branchID, assoc.ID}] = &result
	s.referrers.add(assoc.ID, &result.PersonID, &result.AssociateID, result.FamilyID)
	return nil
}

// DeleteAssociation removes an association: a real removal on main, a tombstone
// on a non-main branch.
func (s *ReadModelStore) DeleteAssociation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	removeRow(s.associations, branchID, id)
	return nil
}

// GetMediaTag retrieves a photo tag by ID within the branch overlay (ADR-015).
func (s *ReadModelStore) GetMediaTag(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaTagReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	tag, _ := resolveRow(s.mediaTags, branchID, id)
	if tag == nil {
		return nil, nil
	}
	result := *tag
	return &result, nil
}

// ListMediaTagsForMedia returns the tags visible on branchID on a photo.
func (s *ReadModelStore) ListMediaTagsForMedia(ctx context.Context, branchID domain.BranchID, mediaID uuid.UUID) ([]repository.MediaTagReadModel, error) {
	return s.listMediaTags(branchID, mediaID, func(t *repository.MediaTagReadModel) bool { return t.MediaID == mediaID }), nil
}

// ListMediaTagsForPerson returns the tags visible on branchID naming a person.
func (s *ReadModelStore) ListMediaTagsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.MediaTagReadModel, error) {
	return s.listMediaTags(branchID, personID, func(t *repository.MediaTagReadModel) bool {
		return t.PersonID != nil && *t.PersonID == personID
	}), nil
}

// listMediaTags returns copies of the tags visible on branchID of a photo or a
// person (target) that keep selects, ordered by created_at, then id, as the SQL stores order them.
func (s *ReadModelStore) listMediaTags(branchID domain.BranchID, target uuid.UUID, keep func(*repository.MediaTagReadModel) bool) []repository.MediaTagReadModel {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.MediaTagReadModel
	for _, tag := range resolveReferring(s.mediaTags, s.referrers, branchID, target) {
		if keep(tag) {
			results = append(results, *tag)
		}
	}
	sort.Slice(results, func(i, j int) bool {
		if c := compareTimestamps(results[i].CreatedAt, results[j].CreatedAt); c != 0 {
			return c < 0
		}
		return bytes.Compare(results[i].ID[:], results[j].ID[:]) < 0
	})
	return results
}

// SaveMediaTag saves or updates a photo tag on the given branch (ADR-015).
func (s *ReadModelStore) SaveMediaTag(ctx context.Context, branchID domain.BranchID, tag *repository.MediaTagReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := *tag
	result.Redacted = false
	s.mediaTags[branchKey{branchID, tag.ID}] = &result
	s.referrers.add(tag.ID, &result.MediaID, result.PersonID)
	return nil
}

// DeleteMediaTag removes a photo tag: a real removal on main, a tombstone on
// a non-main branch.
func (s *ReadModelStore) DeleteMediaTag(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	removeRow(s.mediaTags, branchID, id)
	return nil
}

// GetLDSOrdinance retrieves an LDS ordinance by ID.
func (s *ReadModelStore) GetLDSOrdinance(ctx context.Context, id uuid.UUID) (*repository.LDSOrdinanceReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	ord, exists := s.ldsOrdinances[id]
	if !exists {
		return nil, nil
	}
	result := *ord
	return &result, nil
}

// ListLDSOrdinances returns a paginated list of LDS ordinances.
func (s *ReadModelStore) ListLDSOrdinances(ctx context.Context, opts repository.ListOptions) ([]repository.LDSOrdinanceReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.LDSOrdinanceReadModel
	for _, ord := range s.ldsOrdinances {
		results = append(results, *ord)
	}

	total := len(results)

	// Sort by type or updated_at
	sortField := opts.Sort
	if sortField == "" {
		sortField = "updated_at"
	}
	asc := opts.Order == "asc"
	sort.Slice(results, func(i, j int) bool {
		var cmp int
		if sortField == "type" {
			cmp = strings.Compare(string(results[i].Type), string(results[j].Type))
		} else {
			cmp = compareTimestamps(results[i].UpdatedAt, results[j].UpdatedAt)
		}
		if cmp == 0 {
			cmp = bytes.Compare(results[i].ID[:], results[j].ID[:])
		}
		if asc {
			return cmp < 0
		}
		return cmp > 0
	})

	// Apply pagination
	if opts.Offset > 0 && opts.Offset < len(results) {
		results = results[opts.Offset:]
	} else if opts.Offset >= len(results) {
		results = nil
	}
	if opts.Limit > 0 && opts.Limit < len(results) {
		results = results[:opts.Limit]
	}

	return results, total, nil
}

// ListLDSOrdinancesForPerson returns all LDS ordinances for a given person.
func (s *ReadModelStore) ListLDSOrdinancesForPerson(ctx context.Context, personID uuid.UUID) ([]repository.LDSOrdinanceReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.LDSOrdinanceReadModel
	for _, ord := range s.ldsOrdinances {
		if ord.PersonID != nil && *ord.PersonID == personID {
			results = append(results, *ord)
		}
	}

	// Sort by type
	sort.Slice(results, func(i, j int) bool {
		return string(results[i].Type) < string(results[j].Type)
	})

	return results, nil
}

// ListLDSOrdinancesForFamily returns all LDS ordinances for a given family.
func (s *ReadModelStore) ListLDSOrdinancesForFamily(ctx context.Context, familyID uuid.UUID) ([]repository.LDSOrdinanceReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []repository.LDSOrdinanceReadModel
	for _, ord := range s.ldsOrdinances {
		if ord.FamilyID != nil && *ord.FamilyID == familyID {
			results = append(results, *ord)
		}
	}

	// Sort by type
	sort.Slice(results, func(i, j int) bool {
		return string(results[i].Type) < string(results[j].Type)
	})

	return results, nil
}

// SaveLDSOrdinance saves or updates an LDS ordinance.
func (s *ReadModelStore) SaveLDSOrdinance(ctx context.Context, ord *repository.LDSOrdinanceReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := *ord
	s.ldsOrdinances[ord.ID] = &result
	return nil
}

// DeleteLDSOrdinance removes an LDS ordinance.
func (s *ReadModelStore) DeleteLDSOrdinance(ctx context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.ldsOrdinances, id)
	return nil
}

// GPS artifacts (#760): evidence analyses, evidence conflicts, research logs and
// proof summaries are branch-scoped like the life events. Every read resolves the
// per-id overlay (resolveRow / resolveAllRows) first and only then applies its
// filter to the winning row, so a branch-side edit (a resolution, a re-pointed
// subject) or tombstone decides what the branch lists.

// gpsTimes extracts the fields every GPS artifact list sorts by.
type gpsTimes[T any] func(*T) (id uuid.UUID, createdAt, updatedAt time.Time)

// resolveGPS returns the resolved rows that keep accepts (nil keeps every row),
// as copies, sorted by created_at then id so the per-subject lists
// are deterministic on every backend. Callers hold s.mu.
func resolveGPS[T any](rows []*T, keep func(*T) bool, times gpsTimes[T]) []T {
	var out []T
	for _, row := range rows {
		if keep == nil || keep(row) {
			out = append(out, *row)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		idI, createdI, _ := times(&out[i])
		idJ, createdJ, _ := times(&out[j])
		if !createdI.Equal(createdJ) {
			return createdI.Before(createdJ)
		}
		return idI.String() < idJ.String()
	})
	return out
}

// pageGPS sorts rows by opts.Sort ("created_at", else updated_at) in opts.Order
// (id breaks ties in the same direction) and returns the requested page and the
// unpaged total. A non-positive limit returns every row from the offset on.
func pageGPS[T any](rows []T, opts repository.ListOptions, times gpsTimes[T]) ([]T, int) {
	asc := opts.Order == "asc"
	sort.Slice(rows, func(i, j int) bool {
		idI, createdI, updatedI := times(&rows[i])
		idJ, createdJ, updatedJ := times(&rows[j])
		ti, tj := updatedI, updatedJ
		if opts.Sort == "created_at" {
			ti, tj = createdI, createdJ
		}
		if ti.Equal(tj) {
			if asc {
				return idI.String() < idJ.String()
			}
			return idI.String() > idJ.String()
		}
		if asc {
			return ti.Before(tj)
		}
		return ti.After(tj)
	})

	total := len(rows)
	if opts.Offset > 0 && opts.Offset < len(rows) {
		rows = rows[opts.Offset:]
	} else if opts.Offset >= len(rows) {
		rows = nil
	}
	if opts.Limit > 0 && opts.Limit < len(rows) {
		rows = rows[:opts.Limit]
	}
	return rows, total
}

// getGPS returns a copy of the row id resolves to on branch, or nil.
func getGPS[T any](m map[branchKey]*T, branch domain.BranchID, id uuid.UUID) *T {
	row, _ := resolveRow(m, branch, id)
	if row == nil {
		return nil
	}
	result := *row
	return &result
}

func analysisTimes(a *repository.EvidenceAnalysisReadModel) (uuid.UUID, time.Time, time.Time) {
	return a.ID, a.CreatedAt, a.UpdatedAt
}

func conflictTimes(c *repository.EvidenceConflictReadModel) (uuid.UUID, time.Time, time.Time) {
	return c.ID, c.CreatedAt, c.UpdatedAt
}

func researchLogTimes(l *repository.ResearchLogReadModel) (uuid.UUID, time.Time, time.Time) {
	return l.ID, l.CreatedAt, l.UpdatedAt
}

func proofSummaryTimes(p *repository.ProofSummaryReadModel) (uuid.UUID, time.Time, time.Time) {
	return p.ID, p.CreatedAt, p.UpdatedAt
}

// cascadeGPS removes, on branch, every GPS artifact whose subject is subjectID —
// the manual cascade DeletePerson and DeleteFamily run (#760). Main rows are hard
// deleted; a branch tombstones each row visible on it. Callers hold s.mu.
func (s *ReadModelStore) cascadeGPS(branch domain.BranchID, subjectID uuid.UUID) {
	for _, a := range resolveReferring(s.evidenceAnalyses, s.referrers, branch, subjectID) {
		if a.SubjectID == subjectID {
			removeRow(s.evidenceAnalyses, branch, a.ID)
		}
	}
	for _, c := range resolveReferring(s.evidenceConflicts, s.referrers, branch, subjectID) {
		if c.SubjectID == subjectID {
			removeRow(s.evidenceConflicts, branch, c.ID)
		}
	}
	for _, l := range resolveReferring(s.researchLogs, s.referrers, branch, subjectID) {
		if l.SubjectID == subjectID {
			removeRow(s.researchLogs, branch, l.ID)
		}
	}
	for _, p := range resolveReferring(s.proofSummaries, s.referrers, branch, subjectID) {
		if p.SubjectID == subjectID {
			removeRow(s.proofSummaries, branch, p.ID)
		}
	}
}

// GetEvidenceAnalysis retrieves an evidence analysis by ID within the branch
// overlay (ADR-005, #760).
func (s *ReadModelStore) GetEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.EvidenceAnalysisReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return getGPS(s.evidenceAnalyses, branchID, id), nil
}

// ListEvidenceAnalyses returns a paginated list of the evidence analyses visible
// on opts.BranchID.
func (s *ReadModelStore) ListEvidenceAnalyses(ctx context.Context, opts repository.ListOptions) ([]repository.EvidenceAnalysisReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, total := pageGPS(resolveGPS(resolveAllRows(s.evidenceAnalyses, opts.BranchID), nil, analysisTimes), opts, analysisTimes)
	return rows, total, nil
}

// GetAnalysesForFact returns the evidence analyses for a fact type and subject
// visible on branchID, filtered on each id's winning row.
func (s *ReadModelStore) GetAnalysesForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, subjectID uuid.UUID) ([]repository.EvidenceAnalysisReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return resolveGPS(resolveReferring(s.evidenceAnalyses, s.referrers, branchID, subjectID), func(a *repository.EvidenceAnalysisReadModel) bool {
		return a.FactType == factType && a.SubjectID == subjectID
	}, analysisTimes), nil
}

// GetAnalysesBySubject returns the evidence analyses for a subject visible on
// branchID, regardless of fact type.
func (s *ReadModelStore) GetAnalysesBySubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.EvidenceAnalysisReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return resolveGPS(resolveReferring(s.evidenceAnalyses, s.referrers, branchID, subjectID), func(a *repository.EvidenceAnalysisReadModel) bool {
		return a.SubjectID == subjectID
	}, analysisTimes), nil
}

// SaveEvidenceAnalysis saves or updates an evidence analysis on the given
// branch; a save clears any prior tombstone.
func (s *ReadModelStore) SaveEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, analysis *repository.EvidenceAnalysisReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := *analysis
	s.evidenceAnalyses[branchKey{branchID, analysis.ID}] = &result
	s.referrers.add(analysis.ID, &result.SubjectID)
	return nil
}

// DeleteEvidenceAnalysis removes an evidence analysis: a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	removeRow(s.evidenceAnalyses, branchID, id)
	return nil
}

// GetEvidenceConflict retrieves an evidence conflict by ID within the branch
// overlay (ADR-005, #760).
func (s *ReadModelStore) GetEvidenceConflict(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.EvidenceConflictReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return getGPS(s.evidenceConflicts, branchID, id), nil
}

// ListEvidenceConflicts returns a paginated list of the evidence conflicts
// visible on opts.BranchID.
func (s *ReadModelStore) ListEvidenceConflicts(ctx context.Context, opts repository.ListOptions) ([]repository.EvidenceConflictReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var keep func(*repository.EvidenceConflictReadModel) bool
	if opts.ConflictStatus != nil {
		status := *opts.ConflictStatus
		keep = func(c *repository.EvidenceConflictReadModel) bool { return c.Status == status }
	}
	rows, total := pageGPS(resolveGPS(resolveAllRows(s.evidenceConflicts, opts.BranchID), keep, conflictTimes), opts, conflictTimes)
	return rows, total, nil
}

// GetConflictsForSubject returns the evidence conflicts for a subject visible on
// branchID.
func (s *ReadModelStore) GetConflictsForSubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.EvidenceConflictReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return resolveGPS(resolveReferring(s.evidenceConflicts, s.referrers, branchID, subjectID), func(c *repository.EvidenceConflictReadModel) bool {
		return c.SubjectID == subjectID
	}, conflictTimes), nil
}

// ListUnresolvedConflicts returns the open evidence conflicts visible on
// branchID. The overlay is resolved first and the status predicate applied to
// the winning row, so a conflict the branch resolved is not listed there even
// though main's row for it is still open.
func (s *ReadModelStore) ListUnresolvedConflicts(ctx context.Context, branchID domain.BranchID) ([]repository.EvidenceConflictReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return resolveGPS(resolveAllRows(s.evidenceConflicts, branchID), func(c *repository.EvidenceConflictReadModel) bool {
		return c.Status == domain.ConflictStatusOpen
	}, conflictTimes), nil
}

// SaveEvidenceConflict saves or updates an evidence conflict on the given
// branch; a save clears any prior tombstone.
func (s *ReadModelStore) SaveEvidenceConflict(ctx context.Context, branchID domain.BranchID, conflict *repository.EvidenceConflictReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := *conflict
	s.evidenceConflicts[branchKey{branchID, conflict.ID}] = &result
	s.referrers.add(conflict.ID, &result.SubjectID)
	return nil
}

// DeleteEvidenceConflict removes an evidence conflict: a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteEvidenceConflict(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	removeRow(s.evidenceConflicts, branchID, id)
	return nil
}

// GetResearchLog retrieves a research log by ID within the branch overlay
// (ADR-005, #760).
func (s *ReadModelStore) GetResearchLog(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.ResearchLogReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return getGPS(s.researchLogs, branchID, id), nil
}

// ListResearchLogs returns a paginated list of the research logs visible on
// opts.BranchID.
func (s *ReadModelStore) ListResearchLogs(ctx context.Context, opts repository.ListOptions) ([]repository.ResearchLogReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, total := pageGPS(resolveGPS(resolveAllRows(s.researchLogs, opts.BranchID), nil, researchLogTimes), opts, researchLogTimes)
	return rows, total, nil
}

// GetResearchLogsForSubject returns the research logs for a subject visible on
// branchID.
func (s *ReadModelStore) GetResearchLogsForSubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.ResearchLogReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return resolveGPS(resolveReferring(s.researchLogs, s.referrers, branchID, subjectID), func(l *repository.ResearchLogReadModel) bool {
		return l.SubjectID == subjectID
	}, researchLogTimes), nil
}

// SaveResearchLog saves or updates a research log on the given branch; a save
// clears any prior tombstone.
func (s *ReadModelStore) SaveResearchLog(ctx context.Context, branchID domain.BranchID, log *repository.ResearchLogReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := *log
	s.researchLogs[branchKey{branchID, log.ID}] = &result
	s.referrers.add(log.ID, &result.SubjectID)
	return nil
}

// DeleteResearchLog removes a research log: a real removal on main, a tombstone
// on a non-main branch.
func (s *ReadModelStore) DeleteResearchLog(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	removeRow(s.researchLogs, branchID, id)
	return nil
}

// GetProofSummary retrieves a proof summary by ID within the branch overlay
// (ADR-005, #760).
func (s *ReadModelStore) GetProofSummary(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.ProofSummaryReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return getGPS(s.proofSummaries, branchID, id), nil
}

// ListProofSummaries returns a paginated list of the proof summaries visible on
// opts.BranchID.
func (s *ReadModelStore) ListProofSummaries(ctx context.Context, opts repository.ListOptions) ([]repository.ProofSummaryReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, total := pageGPS(resolveGPS(resolveAllRows(s.proofSummaries, opts.BranchID), nil, proofSummaryTimes), opts, proofSummaryTimes)
	return rows, total, nil
}

// GetProofSummariesForFact returns the proof summaries for a fact type and
// subject visible on branchID.
func (s *ReadModelStore) GetProofSummariesForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, subjectID uuid.UUID) ([]repository.ProofSummaryReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return resolveGPS(resolveReferring(s.proofSummaries, s.referrers, branchID, subjectID), func(p *repository.ProofSummaryReadModel) bool {
		return p.FactType == factType && p.SubjectID == subjectID
	}, proofSummaryTimes), nil
}

// GetProofSummariesBySubject returns the proof summaries for a subject visible on
// branchID, regardless of fact type.
func (s *ReadModelStore) GetProofSummariesBySubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.ProofSummaryReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return resolveGPS(resolveReferring(s.proofSummaries, s.referrers, branchID, subjectID), func(p *repository.ProofSummaryReadModel) bool {
		return p.SubjectID == subjectID
	}, proofSummaryTimes), nil
}

// SaveProofSummary saves or updates a proof summary on the given branch; a save
// clears any prior tombstone.
func (s *ReadModelStore) SaveProofSummary(ctx context.Context, branchID domain.BranchID, summary *repository.ProofSummaryReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := *summary
	s.proofSummaries[branchKey{branchID, summary.ID}] = &result
	s.referrers.add(summary.ID, &result.SubjectID)
	return nil
}

// DeleteProofSummary removes a proof summary: a real removal on main, a
// tombstone on a non-main branch.
func (s *ReadModelStore) DeleteProofSummary(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	removeRow(s.proofSummaries, branchID, id)
	return nil
}

func dismissalTimes(d *repository.DuplicateDismissalReadModel) (uuid.UUID, time.Time, time.Time) {
	return d.ID, d.CreatedAt, d.UpdatedAt
}

// GetDuplicateDismissal retrieves a duplicate dismissal by pair id within the
// branch overlay (ADR-005, #1036).
func (s *ReadModelStore) GetDuplicateDismissal(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.DuplicateDismissalReadModel, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return getGPS(s.duplicateDismissals, branchID, id), nil
}

// ListDuplicateDismissals returns a paginated list of the duplicate dismissals
// visible on opts.BranchID.
func (s *ReadModelStore) ListDuplicateDismissals(ctx context.Context, opts repository.ListOptions) ([]repository.DuplicateDismissalReadModel, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, total := pageGPS(resolveGPS(resolveAllRows(s.duplicateDismissals, opts.BranchID), nil, dismissalTimes), opts, dismissalTimes)
	return rows, total, nil
}

// SaveDuplicateDismissal saves a duplicate dismissal on the given branch; a
// save clears any prior tombstone.
func (s *ReadModelStore) SaveDuplicateDismissal(ctx context.Context, branchID domain.BranchID, dismissal *repository.DuplicateDismissalReadModel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := *dismissal
	s.duplicateDismissals[branchKey{branchID, dismissal.ID}] = &result
	return nil
}

// DeleteDuplicateDismissal removes a duplicate dismissal: a real removal on
// main, a tombstone on a non-main branch.
func (s *ReadModelStore) DeleteDuplicateDismissal(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	removeRow(s.duplicateDismissals, branchID, id)
	return nil
}
