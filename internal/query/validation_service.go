package query

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/gedcom-go/v3/gedcom"
	"github.com/cacack/gedcom-go/v3/validator"
	"github.com/cacack/my-family/internal/domain"
	gedcomfile "github.com/cacack/my-family/internal/gedcom"
	"github.com/cacack/my-family/internal/repository"
)

// ValidationService provides data validation using gedcom-go's validator.
// It bridges the read model data to the validator by reconstructing
// minimal gedcom structures for validation.
type ValidationService struct {
	readStore repository.ReadModelStore
}

// NewValidationService creates a new ValidationService.
func NewValidationService(readStore repository.ReadModelStore) *ValidationService {
	return &ValidationService{readStore: readStore}
}

// ValidationReport contains aggregate validation metrics and top issues.
type ValidationReport struct {
	TotalIndividuals  int                     `json:"total_individuals"`
	TotalFamilies     int                     `json:"total_families"`
	TotalSources      int                     `json:"total_sources"`
	BirthDateCoverage float64                 `json:"birth_date_coverage"`
	DeathDateCoverage float64                 `json:"death_date_coverage"`
	SourceCoverage    float64                 `json:"source_coverage"`
	ErrorCount        int                     `json:"error_count"`
	WarningCount      int                     `json:"warning_count"`
	InfoCount         int                     `json:"info_count"`
	TopIssues         []ValidationReportIssue `json:"top_issues"`
}

// ValidationReportIssue represents an issue code with its count.
type ValidationReportIssue struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

// DuplicateResult represents a potential duplicate pair of persons.
type DuplicateResult struct {
	Person1ID    uuid.UUID `json:"person1_id"`
	Person1Name  string    `json:"person1_name"`
	Person2ID    uuid.UUID `json:"person2_id"`
	Person2Name  string    `json:"person2_name"`
	Confidence   float64   `json:"confidence"`
	MatchReasons []string  `json:"match_reasons"`
}

// ValidationIssueResult represents a single validation issue. Each record it
// names carries its kind ("person", "family", "source") and display name, so a
// caller can show and link it without another read.
type ValidationIssueResult struct {
	Severity          string     `json:"severity"`
	Code              string     `json:"code"`
	Message           string     `json:"message"`
	RecordID          *uuid.UUID `json:"record_id,omitempty"`
	RecordType        string     `json:"record_type,omitempty"`
	RecordName        string     `json:"record_name,omitempty"`
	RelatedRecordID   *uuid.UUID `json:"related_record_id,omitempty"`
	RelatedRecordType string     `json:"related_record_type,omitempty"`
	RelatedRecordName string     `json:"related_record_name,omitempty"`
}

// GetQualityReport returns a comprehensive validation quality report for the
// mainline.
func (s *ValidationService) GetQualityReport(ctx context.Context) (*ValidationReport, error) {
	return s.GetQualityReportOn(ctx, domain.MainBranchID)
}

// GetQualityReportOn returns the validation quality report of branchID's view
// of the tree (ADR-005): the mainline for domain.MainBranchID, else the
// branch's copy-on-write overlay.
func (s *ValidationService) GetQualityReportOn(ctx context.Context, branchID domain.BranchID) (*ValidationReport, error) {
	view, err := s.buildGedcomDocument(ctx, branchID)
	if err != nil {
		return nil, err
	}

	dismissed, err := s.dismissedPairIDs(ctx, branchID)
	if err != nil {
		return nil, err
	}

	// Generate quality report with strict mode to get all severity levels
	qr := strictValidator().QualityReport(view.doc)
	errs := view.withoutDismissedIssues(qr.Errors, dismissed)
	warnings := append(view.withoutDismissedIssues(qr.Warnings, dismissed), view.nameStyleIssues()...)
	info := view.withoutDismissedIssues(qr.Info, dismissed)

	// Count issues by code for top issues
	issueCounts := make(map[string]int)
	allIssues := append(append(append([]validator.Issue{}, errs...), warnings...), info...)
	for _, issue := range allIssues {
		issueCounts[issue.Code]++
	}

	// Sort issues by count and take top 10
	topIssues := make([]ValidationReportIssue, 0, len(issueCounts))
	for code, count := range issueCounts {
		topIssues = append(topIssues, ValidationReportIssue{Code: code, Count: count})
	}
	sort.Slice(topIssues, func(i, j int) bool {
		return topIssues[i].Count > topIssues[j].Count
	})
	if len(topIssues) > 10 {
		topIssues = topIssues[:10]
	}

	return &ValidationReport{
		TotalIndividuals:  qr.TotalIndividuals,
		TotalFamilies:     qr.TotalFamilies,
		TotalSources:      qr.TotalSources,
		BirthDateCoverage: qr.BirthDateCoverage,
		DeathDateCoverage: qr.DeathDateCoverage,
		SourceCoverage:    qr.SourceCoverage,
		ErrorCount:        len(errs),
		WarningCount:      len(warnings),
		InfoCount:         len(info),
		TopIssues:         topIssues,
	}, nil
}

// strictValidator returns a validator reporting every severity level. Its
// duplicate detection also weighs shared spouses and children (#1880), so a
// woman recorded under her maiden and her married name is still paired; every
// duplicate check (FindDuplicatesOn, validation issues, the quality report and
// branch health) goes through it, so they agree.
func strictValidator() *validator.Validator {
	return validator.NewWithOptions(&validator.ValidateOptions{
		Strictness: validator.StrictnessStrict,
		Duplicates: &validator.DuplicateConfig{CompareRelatives: true},
	})
}

// FindDuplicates returns potential duplicate persons on the mainline with
// pagination.
func (s *ValidationService) FindDuplicates(ctx context.Context, limit, offset int) ([]DuplicateResult, int, error) {
	return s.FindDuplicatesOn(ctx, domain.MainBranchID, limit, offset)
}

// FindDuplicatesOn returns potential duplicate persons in branchID's view of
// the tree, with pagination.
func (s *ValidationService) FindDuplicatesOn(ctx context.Context, branchID domain.BranchID, limit, offset int) ([]DuplicateResult, int, error) {
	view, err := s.buildGedcomDocument(ctx, branchID)
	if err != nil {
		return nil, 0, err
	}
	dismissed, err := s.dismissedPairIDs(ctx, branchID)
	if err != nil {
		return nil, 0, err
	}
	pairs := withoutDismissed(view.duplicates(), dismissed)

	// Total count before pagination
	total := len(pairs)

	// Apply pagination
	if offset >= len(pairs) {
		return []DuplicateResult{}, total, nil
	}
	end := offset + limit
	if end > len(pairs) {
		end = len(pairs)
	}
	return pairs[offset:end], total, nil
}

// DismissedDuplicate is a suggested duplicate pair a researcher marked as not
// a duplicate (#1036), with the two persons' current names.
type DismissedDuplicate struct {
	Person1ID   uuid.UUID
	Person1Name string
	Person2ID   uuid.UUID
	Person2Name string
	Reason      string
	DismissedAt time.Time
}

// DismissedDuplicatesPage is one page of dismissed pairs, newest first. Total
// counts every listed pair, not just the page.
type DismissedDuplicatesPage struct {
	Items []DismissedDuplicate
	Total int
}

// dismissedPairIDs returns the pair ids dismissed in branchID's view (#1036).
func (s *ValidationService) dismissedPairIDs(ctx context.Context, branchID domain.BranchID) (map[uuid.UUID]bool, error) {
	rows, err := repository.ListAllOn(ctx, branchID, 1000, s.readStore.ListDuplicateDismissals)
	if err != nil {
		return nil, err
	}
	ids := make(map[uuid.UUID]bool, len(rows))
	for i := range rows {
		ids[rows[i].ID] = true
	}
	return ids, nil
}

// withoutDismissed drops the pairs whose pair id is dismissed, keeping order.
func withoutDismissed(pairs []DuplicateResult, dismissed map[uuid.UUID]bool) []DuplicateResult {
	if len(dismissed) == 0 {
		return pairs
	}
	kept := pairs[:0:0]
	for _, p := range pairs {
		if pair, err := domain.NewDuplicatePair(p.Person1ID, p.Person2ID); err == nil && dismissed[pair.ID()] {
			continue
		}
		kept = append(kept, p)
	}
	return kept
}

// ListDismissedDuplicatesOn lists the pairs marked not a duplicate in
// branchID's view (#1036), newest dismissal first. A pair naming a person the
// scope no longer has is left out: it can never be suggested again, so there
// is nothing to restore.
func (s *ValidationService) ListDismissedDuplicatesOn(ctx context.Context, branchID domain.BranchID, limit, offset int) (*DismissedDuplicatesPage, error) {
	rows, err := repository.ListAllOn(ctx, branchID, 1000, s.readStore.ListDuplicateDismissals)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, 2*len(rows))
	for i := range rows {
		ids = append(ids, rows[i].Person1ID, rows[i].Person2ID)
	}
	persons, err := s.readStore.GetPersonsByIDs(ctx, branchID, ids)
	if err != nil {
		return nil, err
	}
	names := make(map[uuid.UUID]string, len(persons))
	for i := range persons {
		names[persons[i].ID] = persons[i].FullName
	}

	items := make([]DismissedDuplicate, 0, len(rows))
	for i := range rows {
		name1, ok1 := names[rows[i].Person1ID]
		name2, ok2 := names[rows[i].Person2ID]
		if !ok1 || !ok2 {
			continue
		}
		items = append(items, DismissedDuplicate{
			Person1ID: rows[i].Person1ID, Person1Name: name1,
			Person2ID: rows[i].Person2ID, Person2Name: name2,
			Reason: rows[i].Reason, DismissedAt: rows[i].CreatedAt,
		})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].DismissedAt.After(items[j].DismissedAt) })

	page := &DismissedDuplicatesPage{Items: []DismissedDuplicate{}, Total: len(items)}
	if offset < 0 {
		offset = 0
	}
	if offset >= len(items) {
		return page, nil
	}
	end := len(items)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	page.Items = items[offset:end]
	return page, nil
}

// ValidationIssuesPage is the result of a paginated validation-issues query.
// The severity counts ignore the severity filter; Total reflects the
// post-severity-filter, pre-pagination count. Issues with a skipped code are in
// none of them.
type ValidationIssuesPage struct {
	Issues       []ValidationIssueResult
	Total        int
	ErrorCount   int
	WarningCount int
	InfoCount    int
}

// GetValidationIssues returns the mainline's validation issues, optionally
// filtered by severity and paginated. limit <= 0 means "no limit"; offset < 0
// is treated as 0. Issues whose code is in skipRules are left out of the list
// and of every count.
func (s *ValidationService) GetValidationIssues(ctx context.Context, severityFilter string, limit, offset int, skipRules ...string) (*ValidationIssuesPage, error) {
	return s.GetValidationIssuesOn(ctx, domain.MainBranchID, severityFilter, limit, offset, skipRules...)
}

// GetValidationIssuesOn is GetValidationIssues over branchID's view of the tree.
func (s *ValidationService) GetValidationIssuesOn(ctx context.Context, branchID domain.BranchID, severityFilter string, limit, offset int, skipRules ...string) (*ValidationIssuesPage, error) {
	view, err := s.buildGedcomDocument(ctx, branchID)
	if err != nil {
		return nil, err
	}

	dismissed, err := s.dismissedPairIDs(ctx, branchID)
	if err != nil {
		return nil, err
	}

	// Get the issues of every severity so we can compute global counts
	// even when a severity filter is applied.
	allIssues := view.withoutDismissedIssues(strictValidator().ValidateAll(view.doc), dismissed)
	allIssues = append(allIssues, view.nameStyleIssues()...)
	// Skipped here rather than by the validator's SkipRules, which would miss
	// the name style issues: they come from a validator of their own.
	allIssues = slices.DeleteFunc(allIssues, func(issue validator.Issue) bool {
		return slices.Contains(skipRules, issue.Code)
	})

	page := &ValidationIssuesPage{
		Issues: []ValidationIssueResult{},
	}
	for _, issue := range allIssues {
		switch issue.Severity {
		case validator.SeverityError:
			page.ErrorCount++
		case validator.SeverityWarning:
			page.WarningCount++
		case validator.SeverityInfo:
			page.InfoCount++
		}
	}

	// Filter by severity if specified
	issues := allIssues
	if severityFilter != "" {
		filtered := make([]validator.Issue, 0, len(allIssues))
		targetSeverity := severityStringToConst(severityFilter)
		for _, issue := range allIssues {
			if issue.Severity == targetSeverity {
				filtered = append(filtered, issue)
			}
		}
		issues = filtered
	}

	page.Total = len(issues)

	// Apply pagination. Defensive bounds: clamp offset/limit to [0, len].
	if offset < 0 {
		offset = 0
	}
	if offset >= len(issues) {
		return page, nil
	}
	end := len(issues)
	if limit > 0 {
		end = offset + limit
		if end > len(issues) {
			end = len(issues)
		}
	}
	pageIssues := issues[offset:end]

	results := make([]ValidationIssueResult, 0, len(pageIssues))
	for _, issue := range pageIssues {
		results = append(results, view.issueResult(issue))
	}

	page.Issues = results
	return page, nil
}

// gedcomView is one scope's tree rebuilt as a gedcom.Document for the
// validator, with what it takes to map the validator's answers back: record
// ids by XRef, and each record's kind and display name.
type gedcomView struct {
	doc     *gedcom.Document
	xrefMap map[string]uuid.UUID
	labels  map[uuid.UUID]recordLabel
}

// recordLabel is a validated record's kind ("person", "family", "source") and
// display name.
type recordLabel struct {
	kind string
	name string
}

// nameStyleChecks are the gedcom-go personal-name style checks the quality
// page lists (#1881): those that read only the NAME value, which the view
// builds as "<given> /<surname>/". The others read what the view does not
// hold: text after the surname, or the raw NSFX, NICK, GIVN, SURN and
// extension lines under NAME.
var nameStyleChecks = []string{
	validator.CodeNameAllCaps,
	validator.CodeNameSpacing,
	validator.CodeNameQuotesOrParens,
	validator.CodeNameUncertainMark,
}

// nameStyleIssues runs nameStyleChecks over the view's person names, as
// warnings on each person.
//
// gedcom-go runs its style checks over raw NAME lines only, and other checks
// read a record's raw lines in place of its typed fields once it has any
// (dates, for one). So the names go into a document of their own, holding
// only each person's NAME line, and only the style codes are kept from it.
func (v *gedcomView) nameStyleIssues() []validator.Issue {
	names := &gedcom.Document{XRefMap: make(map[string]*gedcom.Record)}
	for _, record := range v.doc.Records {
		individual, ok := record.Entity.(*gedcom.Individual)
		if !ok || len(individual.Names) == 0 {
			continue
		}
		nameRecord := &gedcom.Record{
			XRef: record.XRef,
			Type: gedcom.RecordTypeIndividual,
			Tags: []*gedcom.Tag{{Level: 1, Tag: "NAME", Value: individual.Names[0].Full}},
		}
		names.Records = append(names.Records, nameRecord)
		names.XRefMap[record.XRef] = nameRecord
	}
	style := validator.NewWithOptions(&validator.ValidateOptions{
		Strictness:             validator.StrictnessStrict,
		SkipDuplicateDetection: true,
		StyleChecks:            nameStyleChecks,
	})
	var issues []validator.Issue
	for _, issue := range style.ValidateAll(names) {
		if slices.Contains(nameStyleChecks, issue.Code) {
			issues = append(issues, issue)
		}
	}
	return issues
}

// messageUncitedSource words UNREFERENCED_RECORD, which in the view, whose only
// records of a kind gedcom-go checks are sources, means a source no citation
// shown to the reader names.
const messageUncitedSource = "source has no citations"

// issueResult maps a validator issue back onto record ids, kinds and names.
func (v *gedcomView) issueResult(issue validator.Issue) ValidationIssueResult {
	result := ValidationIssueResult{
		Severity: severityConstToString(issue.Severity),
		Code:     issue.Code,
		Message:  issue.Message,
	}
	if issue.Code == validator.CodeUnreferencedRecord {
		// gedcom-go's text speaks of a file and spells out the record's id.
		result.Message = messageUncitedSource
	}
	if id, ok := v.xrefMap[issue.RecordXRef]; ok && issue.RecordXRef != "" {
		label := v.labels[id]
		result.RecordID = &id
		result.RecordType, result.RecordName = label.kind, label.name
	}
	if id, ok := v.xrefMap[issue.RelatedXRef]; ok && issue.RelatedXRef != "" {
		label := v.labels[id]
		result.RelatedRecordID = &id
		result.RelatedRecordType, result.RelatedRecordName = label.kind, label.name
	}
	return result
}

// isDismissedDuplicate reports whether issue is the POTENTIAL_DUPLICATE issue
// of a pair dismissed in the view's scope (#1036).
func (v *gedcomView) isDismissedDuplicate(issue validator.Issue, dismissed map[uuid.UUID]bool) bool {
	if issue.Code != validator.CodePotentialDuplicate || len(dismissed) == 0 {
		return false
	}
	first, ok1 := v.xrefMap[issue.RecordXRef]
	second, ok2 := v.xrefMap[issue.RelatedXRef]
	if !ok1 || !ok2 {
		return false
	}
	pair, err := domain.NewDuplicatePair(first, second)
	return err == nil && dismissed[pair.ID()]
}

// withoutDismissedIssues drops the POTENTIAL_DUPLICATE issues of dismissed
// pairs, keeping order, so validation agrees with FindDuplicatesOn.
func (v *gedcomView) withoutDismissedIssues(issues []validator.Issue, dismissed map[uuid.UUID]bool) []validator.Issue {
	kept := make([]validator.Issue, 0, len(issues))
	for _, issue := range issues {
		if !v.isDismissedDuplicate(issue, dismissed) {
			kept = append(kept, issue)
		}
	}
	return kept
}

// duplicates returns every potential duplicate pair in the view, in the
// validator's order, mapped back onto person ids.
func (v *gedcomView) duplicates() []DuplicateResult {
	pairs := strictValidator().FindPotentialDuplicates(v.doc)
	results := make([]DuplicateResult, 0, len(pairs))
	for _, pair := range pairs {
		result := DuplicateResult{
			Confidence:   pair.Confidence,
			MatchReasons: pair.MatchReasons,
		}

		// Map XRef back to UUID
		if id, ok := v.xrefMap[pair.Individual1.XRef]; ok {
			result.Person1ID = id
			result.Person1Name = getDisplayNameFromIndividual(pair.Individual1)
		}
		if id, ok := v.xrefMap[pair.Individual2.XRef]; ok {
			result.Person2ID = id
			result.Person2Name = getDisplayNameFromIndividual(pair.Individual2)
		}

		results = append(results, result)
	}
	return results
}

// buildGedcomDocument reconstructs a gedcom.Document from branchID's view of
// the read model (ADR-005). Every read is set-based: one paged list per record
// type and one read of every child link and citation, so the cost does not grow with a
// query per family.
func (s *ValidationService) buildGedcomDocument(ctx context.Context, branchID domain.BranchID) (*gedcomView, error) {
	records, err := loadScopeRecords(ctx, s.readStore, branchID)
	if err != nil {
		return nil, err
	}
	return s.gedcomViewOf(records), nil
}

// scopeRecords is every person, family, source and child link one scope sees,
// read once so several checks over the same scope share the reads.
type scopeRecords struct {
	persons  []repository.PersonReadModel
	families []repository.FamilyReadModel
	sources  []repository.SourceReadModel
	links    []repository.FamilyChildReadModel
	// citations is every citation of sources the principal may see (ADR-008).
	citations []repository.CitationReadModel
	// withheld is the people the families and child links point to that the
	// store resolves but does not list: those the principal may not see
	// (ADR-008).
	withheld map[uuid.UUID]bool
}

// loadScopeRecords reads branchID's persons, families, sources, child links and
// citations, each with set-based reads whatever the tree size.
func loadScopeRecords(ctx context.Context, readStore repository.ReadModelStore, branchID domain.BranchID) (*scopeRecords, error) {
	// Load all persons using pagination to avoid truncation
	persons, err := repository.ListAllOn(ctx, branchID, 1000, readStore.ListPersons)
	if err != nil {
		return nil, err
	}

	// Load all families
	families, err := repository.ListAllOn(ctx, branchID, 1000, readStore.ListFamilies)
	if err != nil {
		return nil, err
	}

	// Load all sources
	sources, err := repository.ListAllOn(ctx, branchID, 1000, readStore.ListSources)
	if err != nil {
		return nil, err
	}

	// Every child link the scope sees.
	links, err := readStore.ListAllFamilyChildren(ctx, branchID)
	if err != nil {
		return nil, err
	}

	// Every citation of those sources, in one read.
	sourceIDs := make([]uuid.UUID, len(sources))
	for i := range sources {
		sourceIDs[i] = sources[i].ID
	}
	citations, err := readStore.GetCitationsForSources(ctx, branchID, sourceIDs)
	if err != nil {
		return nil, err
	}

	records := &scopeRecords{persons: persons, families: families, sources: sources, links: links, citations: citations}
	if err := records.findWithheld(ctx, readStore, branchID); err != nil {
		return nil, err
	}
	return records, nil
}

// findWithheld sets withheld to the people linked as partners or children
// whom the store resolves but does not list. A link to a person who does not
// resolve is not withheld, so a broken reference is still reported.
func (r *scopeRecords) findWithheld(ctx context.Context, readStore repository.ReadModelStore, branchID domain.BranchID) error {
	listed := make(map[uuid.UUID]bool, len(r.persons))
	for _, p := range r.persons {
		listed[p.ID] = true
	}
	var unlisted []uuid.UUID
	for _, f := range r.families {
		for _, id := range []*uuid.UUID{f.Partner1ID, f.Partner2ID} {
			if id != nil && !listed[*id] {
				unlisted = append(unlisted, *id)
			}
		}
	}
	for _, link := range r.links {
		if !listed[link.PersonID] {
			unlisted = append(unlisted, link.PersonID)
		}
	}
	if len(unlisted) == 0 {
		return nil
	}
	resolved, err := readStore.GetPersonsByIDs(ctx, branchID, unlisted)
	if err != nil {
		return err
	}
	r.withheld = make(map[uuid.UUID]bool, len(resolved))
	for _, p := range resolved {
		r.withheld[p.ID] = true
	}
	return nil
}

// memberXRef is the family member pointer to person id: its XRef, or, for a
// withheld person, the GEDCOM null pointer. The null pointer keeps the member
// without naming them, so the validator reports neither a broken reference
// naming a withheld person nor an empty family the owner does not see (#1518).
func (r *scopeRecords) memberXRef(id uuid.UUID) string {
	if r.withheld[id] {
		return gedcomNullPointer
	}
	return personXRef(id)
}

// gedcomNullPointer is the GEDCOM 7.0 null pointer, which the validator treats
// as a deliberate absence in a document that declares no version.
const gedcomNullPointer = "@VOID@"

// gedcomViewOf builds the gedcom view of one scope's already-loaded records.
func (s *ValidationService) gedcomViewOf(records *scopeRecords) *gedcomView {
	persons, families, sources := records.persons, records.families, records.sources

	// Child links grouped by family, in birth order. The grouping copies the
	// links, so the shared slice keeps its order for other checks.
	childrenByFamily := make(map[uuid.UUID][]repository.FamilyChildReadModel)
	for _, link := range records.links {
		childrenByFamily[link.FamilyID] = append(childrenByFamily[link.FamilyID], link)
	}
	for _, children := range childrenByFamily {
		sortChildrenByBirthOrder(children)
	}

	view := &gedcomView{
		doc: &gedcom.Document{
			Records: make([]*gedcom.Record, 0, len(persons)+len(families)+len(sources)),
			XRefMap: make(map[string]*gedcom.Record),
		},
		xrefMap: make(map[string]uuid.UUID),
		labels:  make(map[uuid.UUID]recordLabel, len(persons)+len(families)+len(sources)),
	}
	add := func(id uuid.UUID, recordType gedcom.RecordType, entity any, label recordLabel) {
		xref := recordXRef(id)
		record := &gedcom.Record{XRef: xref, Type: recordType, Entity: entity}
		view.xrefMap[xref] = id
		view.labels[id] = label
		view.doc.Records = append(view.doc.Records, record)
		view.doc.XRefMap[xref] = record
	}

	// Add persons as individuals
	individuals := make(map[uuid.UUID]*gedcom.Individual, len(persons))
	for _, person := range persons {
		individual := s.personToIndividual(person)
		individuals[person.ID] = individual
		add(person.ID, gedcom.RecordTypeIndividual, individual,
			recordLabel{kind: entityTypePerson, name: person.FullName})
	}

	gedFamilies := make(map[uuid.UUID]*gedcom.Family, len(families))

	// Add families, and give each listed member the FAMS or FAMC that points
	// back: gedcom-go counts a family link only when both sides record it. A FAMC
	// carries the child's pedigree, so the parent/child date checks skip
	// adopted, foster and other non-birth children (#2233).
	// This must agree with memberXRef: a withheld member is not in individuals,
	// so the family names the null pointer and no back-link is added.
	for i := range families {
		family := &families[i]
		children := childrenByFamily[family.ID]
		gedFamily := s.familyToGedcomFamily(*family, children, records.memberXRef)
		gedFamilies[family.ID] = gedFamily
		add(family.ID, gedcom.RecordTypeFamily, gedFamily,
			recordLabel{kind: entityTypeFamily, name: family.PartnerNames()})
		link := gedcom.FamilyLink{FamilyXRef: familyXRef(family.ID)}
		for _, partnerID := range []*uuid.UUID{family.Partner1ID, family.Partner2ID} {
			if partnerID == nil {
				continue
			}
			if individual := individuals[*partnerID]; individual != nil {
				individual.SpouseInFamilies = append(individual.SpouseInFamilies, link)
			}
		}
		for _, child := range children {
			if individual := individuals[child.PersonID]; individual != nil {
				individual.ChildInFamilies = append(individual.ChildInFamilies, gedcom.FamilyLink{
					FamilyXRef: link.FamilyXRef,
					Pedigree:   gedcomfile.ChildPedigree(child.RelationshipType),
				})
			}
		}
	}

	// Add sources
	for _, source := range sources {
		add(source.ID, gedcom.RecordTypeSource, s.sourceToGedcomSource(source),
			recordLabel{kind: entityTypeSource, name: source.Title})
	}

	attachCitations(records.citations, individuals, gedFamilies)

	return view
}

// sortChildrenByBirthOrder orders one family's children as the family page
// lists them: by sequence (unsequenced last), then name, then id, so every
// backend yields the same document.
func sortChildrenByBirthOrder(children []repository.FamilyChildReadModel) {
	sort.SliceStable(children, func(i, j int) bool {
		a, b := children[i], children[j]
		if (a.Sequence == nil) != (b.Sequence == nil) {
			return a.Sequence != nil
		}
		if a.Sequence != nil && *a.Sequence != *b.Sequence {
			return *a.Sequence < *b.Sequence
		}
		if a.PersonSurname != b.PersonSurname {
			return a.PersonSurname < b.PersonSurname
		}
		if a.PersonGivenName != b.PersonGivenName {
			return a.PersonGivenName < b.PersonGivenName
		}
		return a.PersonID.String() < b.PersonID.String()
	})
}

// personToIndividual converts a PersonReadModel to a gedcom.Individual.
func (s *ValidationService) personToIndividual(person repository.PersonReadModel) *gedcom.Individual {
	individual := &gedcom.Individual{
		XRef:   personXRef(person.ID),
		Events: make([]*gedcom.Event, 0),
	}

	// Set name
	if person.GivenName != "" || person.Surname != "" {
		name := &gedcom.PersonalName{
			Given:   person.GivenName,
			Surname: person.Surname,
		}
		// Build full name in GEDCOM format. A surname alone is "/Surname/",
		// with no leading space for the name style checks to flag.
		switch {
		case person.Surname == "":
			name.Full = person.GivenName
		case person.GivenName == "":
			name.Full = "/" + person.Surname + "/"
		default:
			name.Full = person.GivenName + " /" + person.Surname + "/"
		}
		individual.Names = []*gedcom.PersonalName{name}
	}

	// Set sex
	switch person.Gender {
	case domain.GenderMale:
		individual.Sex = "M"
	case domain.GenderFemale:
		individual.Sex = "F"
	default:
		individual.Sex = "U"
	}

	// Add birth event
	if person.BirthDateRaw != "" {
		birthEvent := &gedcom.Event{
			Type: gedcom.EventBirth,
			Date: person.BirthDateRaw,
		}
		birthEvent.SetPlaceName(person.BirthPlace)
		birthEvent.ParsedDate = validatorDate(person.BirthDateRaw)
		individual.Events = append(individual.Events, birthEvent)
	}

	// Add death event
	if person.DeathDateRaw != "" {
		deathEvent := &gedcom.Event{
			Type: gedcom.EventDeath,
			Date: person.DeathDateRaw,
		}
		deathEvent.SetPlaceName(person.DeathPlace)
		deathEvent.ParsedDate = validatorDate(person.DeathDateRaw)
		individual.Events = append(individual.Events, deathEvent)
	}

	return individual
}

// validatorDate builds the gedcom-go date the validator reads from a stored
// date, or nil when it has no year. A BC year is given in gedcom-go's own
// form, the positive year with IsBC set ("44 BC" is Year 44, IsBC). gedcom-go
// v3 counts such years astronomically in YearsBetween and Compare, so there
// is no year 0 and 10 BC to AD 10 is 19 years, not 20; 1 BC is checked like
// any other year.
//
// The date's qualifier is carried as the Modifier, with the end date of a BET
// or FROM ... TO range and the calendar of each end, so the validator reads
// the date as it does in a GEDCOM file (#2235):
//   - Duplicate detection rules a pair out on its dates only when both are
//     exact, so "BEF 1850" does not contradict a death in 1880.
//   - An ordering check is an error only when every reading of both dates
//     proves it, and a warning when a range leaves it possible or either date
//     is ABT, CAL or EST (gedcom-go#632).
//   - An age is checked over the whole span the dates allow, not from a
//     range's first date alone.
func validatorDate(raw string) *gedcom.Date {
	return domain.ParseGenDate(raw).GedcomDate()
}

// familyToGedcomFamily converts a FamilyReadModel to a gedcom.Family, pointing
// to each partner and child with memberXRef.
func (s *ValidationService) familyToGedcomFamily(family repository.FamilyReadModel, children []repository.FamilyChildReadModel, memberXRef func(uuid.UUID) string) *gedcom.Family {
	gedFamily := &gedcom.Family{
		XRef:     familyXRef(family.ID),
		Events:   make([]*gedcom.Event, 0),
		Children: make([]string, 0, len(children)),
	}

	// Set spouses
	if family.Partner1ID != nil {
		gedFamily.Husband = memberXRef(*family.Partner1ID)
	}
	if family.Partner2ID != nil {
		gedFamily.Wife = memberXRef(*family.Partner2ID)
	}

	// Set children
	for _, child := range children {
		gedFamily.Children = append(gedFamily.Children, memberXRef(child.PersonID))
	}

	// Add marriage event
	if family.MarriageDateRaw != "" {
		marriageEvent := &gedcom.Event{
			Type: gedcom.EventMarriage,
			Date: family.MarriageDateRaw,
		}
		marriageEvent.SetPlaceName(family.MarriagePlace)
		marriageEvent.ParsedDate = validatorDate(family.MarriageDateRaw)
		gedFamily.Events = append(gedFamily.Events, marriageEvent)
	}

	return gedFamily
}

// sourceToGedcomSource converts a SourceReadModel to a gedcom.Source.
func (s *ValidationService) sourceToGedcomSource(source repository.SourceReadModel) *gedcom.Source {
	return &gedcom.Source{
		XRef:        sourceXRef(source.ID),
		Title:       source.Title,
		Author:      source.Author,
		Publication: source.Publisher,
	}
}

// Helper functions for XRef generation. Every record's XRef is its id, so
// the kinds share one form.
func recordXRef(id uuid.UUID) string {
	return "@" + id.String() + "@"
}

func personXRef(id uuid.UUID) string { return recordXRef(id) }

func familyXRef(id uuid.UUID) string { return recordXRef(id) }

func sourceXRef(id uuid.UUID) string { return recordXRef(id) }

// getDisplayNameFromIndividual returns a display name for a gedcom.Individual.
func getDisplayNameFromIndividual(ind *gedcom.Individual) string {
	if ind == nil || len(ind.Names) == 0 {
		return ""
	}
	name := ind.Names[0]
	if name.Full != "" {
		// Remove slashes from GEDCOM format
		return strings.ReplaceAll(strings.ReplaceAll(name.Full, "/", ""), "  ", " ")
	}
	if name.Given != "" || name.Surname != "" {
		return domain.JoinFullName(name.Given, name.Surname)
	}
	return ""
}

// severityConstToString converts validator.Severity to string.
func severityConstToString(s validator.Severity) string {
	switch s {
	case validator.SeverityError:
		return "error"
	case validator.SeverityWarning:
		return "warning"
	case validator.SeverityInfo:
		return "info"
	default:
		return "unknown"
	}
}

// severityStringToConst converts string to validator.Severity.
func severityStringToConst(s string) validator.Severity {
	switch strings.ToLower(s) {
	case "error":
		return validator.SeverityError
	case "warning":
		return validator.SeverityWarning
	case "info":
		return validator.SeverityInfo
	default:
		return validator.SeverityInfo
	}
}
