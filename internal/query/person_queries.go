// Package query provides CQRS query services for the genealogy application.
package query

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// ErrNotFound is returned when a requested entity doesn't exist.
var ErrNotFound = errors.New("not found")

// PersonService provides query operations for persons.
type PersonService struct {
	readStore repository.ReadModelStore
}

// NewPersonService creates a new person query service.
func NewPersonService(readStore repository.ReadModelStore) *PersonService {
	return &PersonService{readStore: readStore}
}

// Person represents a person in query results.
type Person struct {
	ID             uuid.UUID       `json:"id"`
	GivenName      string          `json:"given_name"`
	Surname        string          `json:"surname"`
	Gender         *string         `json:"gender,omitempty"`
	BirthDate      *domain.GenDate `json:"birth_date,omitempty"`
	BirthPlace     *string         `json:"birth_place,omitempty"`
	BirthPlaceLat  *string         `json:"birth_place_latitude,omitempty"`
	BirthPlaceLong *string         `json:"birth_place_longitude,omitempty"`
	DeathDate      *domain.GenDate `json:"death_date,omitempty"`
	DeathPlace     *string         `json:"death_place,omitempty"`
	DeathPlaceLat  *string         `json:"death_place_latitude,omitempty"`
	DeathPlaceLong *string         `json:"death_place_longitude,omitempty"`
	// The origin of each pair as read (domain.EffectiveCoordinateOrigin, #1563).
	BirthPlaceOrigin *domain.CoordinateOrigin `json:"birth_place_coordinates_origin,omitempty"`
	DeathPlaceOrigin *domain.CoordinateOrigin `json:"death_place_coordinates_origin,omitempty"`
	// The places the birth and death texts resolve to (ADR-009 §5), set by
	// GetPerson and ListPersons.
	BirthPlaceResolved  *ResolvedPlace `json:"birth_place_resolved,omitempty"`
	DeathPlaceResolved  *ResolvedPlace `json:"death_place_resolved,omitempty"`
	Notes               *string        `json:"notes,omitempty"`
	BirthNotes          *string        `json:"birth_notes,omitempty"` // NOTEs on the birth (#1718)
	DeathNotes          *string        `json:"death_notes,omitempty"` // NOTEs on the death (#1718)
	ResearchStatus      *string        `json:"research_status,omitempty"`
	BrickWallNote       *string        `json:"brick_wall_note,omitempty"`
	BrickWallSince      *time.Time     `json:"brick_wall_since,omitempty"`
	BrickWallResolvedAt *time.Time     `json:"brick_wall_resolved_at,omitempty"`
	// Living is the living rule's verdict today (ADR-008 §1), and
	// LivingOverride the editor's override of it ("" is auto).
	Living         bool   `json:"living"`
	LivingOverride string `json:"living_override,omitempty"`
	Private        bool   `json:"private,omitempty"` // restriction marks the person private (ADR-008 §2)
	// Redacted marks the placeholder shown instead of a protected person
	// (ADR-008 §3).
	Redacted bool `json:"redacted,omitempty"`
	// ReferenceNumbers and UIDs are the record's GEDCOM REFNs and UIDs (#1856).
	ReferenceNumbers []domain.ReferenceNumber `json:"reference_numbers,omitempty"`
	UIDs             []string                 `json:"uids,omitempty"`
	Version          int64                    `json:"version"`
}

// PersonName represents a name variant for a person in query results.
type PersonName struct {
	ID             uuid.UUID `json:"id"`
	PersonID       uuid.UUID `json:"person_id"`
	GivenName      string    `json:"given_name"`
	Surname        string    `json:"surname"`
	FullName       string    `json:"full_name"`
	NamePrefix     string    `json:"name_prefix,omitempty"`
	NameSuffix     string    `json:"name_suffix,omitempty"`
	SurnamePrefix  string    `json:"surname_prefix,omitempty"`
	Nickname       string    `json:"nickname,omitempty"`
	NameType       string    `json:"name_type"`
	NameTypePhrase string    `json:"name_type_phrase,omitempty"`
	IsPrimary      bool      `json:"is_primary"`
	Notes          string    `json:"notes,omitempty"`
}

// PersonDetail includes family relationships and names.
type PersonDetail struct {
	Person
	Names             []PersonName                `json:"names,omitempty"`
	FamiliesAsPartner []FamilySummary             `json:"families_as_partner,omitempty"`
	FamilyAsChild     *FamilySummary              `json:"family_as_child,omitempty"`
	ExternalIDs       []domain.ExternalIdentifier `json:"external_ids,omitempty"`
}

// FamilySummary is a brief family representation.
type FamilySummary struct {
	ID               uuid.UUID `json:"id"`
	Partner1Name     *string   `json:"partner1_name,omitempty"`
	Partner2Name     *string   `json:"partner2_name,omitempty"`
	RelationshipType *string   `json:"relationship_type,omitempty"`
	// ChildRelationshipType and PedigreePhrase describe the person's link to
	// the family, set only on a PersonDetail's FamilyAsChild (#1977).
	ChildRelationshipType *string `json:"child_relationship_type,omitempty"`
	PedigreePhrase        *string `json:"pedigree_phrase,omitempty"`
}

// PersonListResult contains paginated person results.
type PersonListResult struct {
	Items  []Person `json:"items"`
	Total  int      `json:"total"`
	Limit  int      `json:"limit"`
	Offset int      `json:"offset"`
}

// ListPersonsInput contains options for listing persons.
type ListPersonsInput struct {
	Limit          int
	Offset         int
	Sort           string          // surname, given_name, birth_date, updated_at
	Order          string          // asc, desc
	ResearchStatus *string         // Filter by research_status: certain, probable, possible, unknown, "unset" for NULL, or "unassessed" for NULL or unknown
	BranchID       domain.BranchID // Branch scope; zero value = MainBranchID (main line)
}

// ListPersons returns a paginated list of persons.
func (s *PersonService) ListPersons(ctx context.Context, input ListPersonsInput) (*PersonListResult, error) {
	opts := repository.ListOptions{
		Limit:          input.Limit,
		Offset:         input.Offset,
		Sort:           input.Sort,
		Order:          input.Order,
		ResearchStatus: input.ResearchStatus,
		BranchID:       input.BranchID,
	}

	if opts.Limit <= 0 {
		opts.Limit = 20
	}
	if opts.Limit > 100 {
		opts.Limit = 100
	}
	if opts.Sort == "" {
		opts.Sort = "surname"
	}
	if opts.Order == "" {
		opts.Order = "asc"
	}

	readModels, total, err := s.readStore.ListPersons(ctx, opts)
	if err != nil {
		return nil, err
	}

	places, err := NewPlaceResolver(ctx, s.readStore, opts.BranchID)
	if err != nil {
		return nil, err
	}
	cutoff := livingCutoff(ctx)
	persons := make([]Person, len(readModels))
	for i, rm := range readModels {
		persons[i] = convertReadModelToPerson(rm, cutoff)
		places.resolvePerson(&persons[i])
	}

	return &PersonListResult{
		Items:  persons,
		Total:  total,
		Limit:  opts.Limit,
		Offset: opts.Offset,
	}, nil
}

// GetPerson returns a person by ID with family relationships and names.
//
// branchID scopes every sub-lookup to the same branch so a branch detail view
// never mixes branch and main rows; the zero value (MainBranchID) reproduces
// the pre-branch main-line behavior.
func (s *PersonService) GetPerson(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*PersonDetail, error) {
	person, err := s.GetPersonCore(ctx, branchID, id)
	if err != nil {
		return nil, err
	}
	detail := &PersonDetail{
		Person: *person,
	}
	places, err := NewPlaceResolver(ctx, s.readStore, branchID)
	if err != nil {
		return nil, err
	}
	places.resolvePerson(&detail.Person)

	// Get all names for the person
	nameReadModels, err := s.readStore.GetPersonNames(ctx, branchID, id)
	if err != nil {
		return nil, err
	}
	for _, nm := range nameReadModels {
		detail.Names = append(detail.Names, convertPersonNameReadModel(nm))
	}

	// Get families where person is a partner
	families, err := s.readStore.GetFamiliesForPerson(ctx, branchID, id)
	if err != nil {
		return nil, err
	}
	for _, f := range families {
		detail.FamiliesAsPartner = append(detail.FamiliesAsPartner, convertToFamilySummary(f))
	}

	// Get family where person is a child
	childFamily, err := s.readStore.GetChildFamily(ctx, branchID, id)
	if err != nil {
		return nil, err
	}
	if childFamily != nil {
		summary := convertToFamilySummary(*childFamily)
		children, err := s.readStore.GetFamilyChildren(ctx, branchID, childFamily.ID)
		if err != nil {
			return nil, err
		}
		for _, c := range children {
			if c.PersonID == id {
				rt := string(c.RelationshipType)
				summary.ChildRelationshipType = &rt
				if c.PedigreePhrase != "" {
					summary.PedigreePhrase = &c.PedigreePhrase
				}
				break
			}
		}
		detail.FamilyAsChild = &summary
	}

	// Get GEDCOM 7.0 external identifiers (EXID) so the UI can render
	// "View on <system>" links.
	externalIDs, err := s.readStore.GetPersonExternalIDs(ctx, branchID, id)
	if err != nil {
		return nil, err
	}
	for _, ext := range externalIDs {
		detail.ExternalIDs = append(detail.ExternalIDs, domain.ExternalIdentifier{
			Value: ext.Value,
			Type:  ext.Type,
		})
	}

	return detail, nil
}

// PersonFromReadModel converts a read-model row into a Person using the
// tree's living cutoff on ctx, without querying the read store.
func PersonFromReadModel(ctx context.Context, rm repository.PersonReadModel) Person {
	return convertReadModelToPerson(rm, livingCutoff(ctx))
}

// GetPersonCore returns a person's own fields without the names, families and
// external identifiers that GetPerson assembles. Callers that need only the
// person (or its version) use it so new PersonDetail sub-resources don't add
// queries to their path. It returns ErrNotFound for an unknown person.
func (s *PersonService) GetPersonCore(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*Person, error) {
	rm, err := s.readStore.GetPerson(ctx, branchID, id)
	if err != nil {
		return nil, err
	}
	// A private person keeps a placeholder in charts and families, but is
	// not found on its own (ADR-008 §3).
	if rm == nil || rm.Visibility == repository.Hidden {
		return nil, ErrNotFound
	}
	person := convertReadModelToPerson(*rm, livingCutoff(ctx))
	return &person, nil
}

// SearchPersonsInput contains options for searching persons.
type SearchPersonsInput struct {
	Query         string
	Fuzzy         bool
	Soundex       bool
	BirthDateFrom *time.Time
	BirthDateTo   *time.Time
	DeathDateFrom *time.Time
	DeathDateTo   *time.Time
	BirthPlace    string
	DeathPlace    string
	Sort          string
	Order         string
	Limit         int
	Offset        int
	BranchID      domain.BranchID // Branch scope; zero value = MainBranchID (main line)
}

// SearchResult represents a search result with relevance score.
type SearchResult struct {
	Person
	Score float64 `json:"score"`
}

// SearchPersonsResult contains search results.
type SearchPersonsResult struct {
	Items []SearchResult `json:"items"`
	Total int            `json:"total"` // Every match, not just this page
	Query string         `json:"query"`
}

// SearchPersons searches for persons by name.
func (s *PersonService) SearchPersons(ctx context.Context, input SearchPersonsInput) (*SearchPersonsResult, error) {
	if input.Limit <= 0 {
		input.Limit = 20
	}
	if input.Limit > 100 {
		input.Limit = 100
	}
	if input.Offset < 0 {
		input.Offset = 0
	}

	opts := repository.SearchOptions{
		Query:         input.Query,
		Fuzzy:         input.Fuzzy,
		Soundex:       input.Soundex,
		BirthDateFrom: input.BirthDateFrom,
		BirthDateTo:   input.BirthDateTo,
		DeathDateFrom: input.DeathDateFrom,
		DeathDateTo:   input.DeathDateTo,
		BirthPlace:    input.BirthPlace,
		DeathPlace:    input.DeathPlace,
		Sort:          input.Sort,
		Order:         input.Order,
		Limit:         input.Limit,
		Offset:        input.Offset,
		BranchID:      input.BranchID,
	}

	readModels, total, err := s.readStore.SearchPersons(ctx, opts)
	if err != nil {
		return nil, err
	}

	cutoff := livingCutoff(ctx)
	results := make([]SearchResult, len(readModels))
	for i, rm := range readModels {
		results[i] = SearchResult{
			Person: convertReadModelToPerson(rm, cutoff),
			Score:  1.0, // In-memory search doesn't have scoring; SQLite/PostgreSQL would provide this
		}
	}

	return &SearchPersonsResult{
		Items: results,
		Total: total,
		Query: input.Query,
	}, nil
}

// convertReadModelToPerson converts a read-model person to a query result,
// judging the living rule against cutoff (see livingCutoff).
func convertReadModelToPerson(rm repository.PersonReadModel, cutoff time.Time) Person {
	p := Person{
		ID:        rm.ID,
		GivenName: rm.GivenName,
		Surname:   rm.Surname,
		Version:   rm.Version,
	}

	if rm.Gender != "" {
		g := string(rm.Gender)
		p.Gender = &g
	}
	if rm.BirthDateRaw != "" {
		gd := domain.ParseGenDate(rm.BirthDateRaw)
		p.BirthDate = &gd
	}
	if rm.BirthPlace != "" {
		p.BirthPlace = &rm.BirthPlace
	}
	if rm.DeathDateRaw != "" {
		gd := domain.ParseGenDate(rm.DeathDateRaw)
		p.DeathDate = &gd
	}
	if rm.DeathPlace != "" {
		p.DeathPlace = &rm.DeathPlace
	}
	p.BirthPlaceLat = nonEmpty(rm.BirthPlaceLat)
	p.BirthPlaceLong = nonEmpty(rm.BirthPlaceLong)
	p.DeathPlaceLat = nonEmpty(rm.DeathPlaceLat)
	p.DeathPlaceLong = nonEmpty(rm.DeathPlaceLong)
	p.BirthPlaceOrigin = domain.EffectiveCoordinateOrigin(p.BirthPlaceLat, p.BirthPlaceLong, rm.BirthPlaceOrigin)
	p.DeathPlaceOrigin = domain.EffectiveCoordinateOrigin(p.DeathPlaceLat, p.DeathPlaceLong, rm.DeathPlaceOrigin)
	if rm.Notes != "" {
		p.Notes = &rm.Notes
	}
	p.BirthNotes = nonEmpty(&rm.BirthNotes)
	p.DeathNotes = nonEmpty(&rm.DeathNotes)
	if rm.ResearchStatus != "" {
		rs := string(rm.ResearchStatus)
		p.ResearchStatus = &rs
	}
	if rm.BrickWallNote != "" {
		p.BrickWallNote = &rm.BrickWallNote
	}
	if rm.BrickWallSince != nil {
		p.BrickWallSince = rm.BrickWallSince
	}
	if rm.BrickWallResolvedAt != nil {
		p.BrickWallResolvedAt = rm.BrickWallResolvedAt
	}
	p.ReferenceNumbers, p.UIDs = rm.ReferenceNumbers, rm.UIDs
	p.Living = rm.LivingFacts().IsLiving(cutoff)
	p.LivingOverride = string(rm.LivingOverride)
	p.Private = rm.Restriction.IsPrivate()
	p.Redacted = rm.Visibility != repository.Visible

	return p
}

// livingCutoff is today's living-rule cutoff at the threshold of the tree
// settings on ctx (ADR-008 §6). A request that judges several people computes it
// once and passes it down, so crossing midnight cannot judge them by two dates.
func livingCutoff(ctx context.Context) time.Time {
	return repository.TreeSettingsFrom(ctx).LivingCutoff(time.Now())
}

// PersonMarks are the privacy marks of a person named on another record, such
// as a family's partner or a group sheet's parent (ADR-008), so the reader
// sees them wherever the person appears.
type PersonMarks struct {
	Living   bool `json:"living"`             // living rule verdict today (ADR-008 §1)
	Private  bool `json:"private,omitempty"`  // record marked private (ADR-008 §2)
	Redacted bool `json:"redacted,omitempty"` // placeholder for a protected person (ADR-008 §3)
}

// personMarks returns the privacy marks of p, judging the living rule against
// cutoff (see livingCutoff).
func personMarks(p *repository.PersonReadModel, cutoff time.Time) PersonMarks {
	return PersonMarks{
		Living:   p.LivingFacts().IsLiving(cutoff),
		Private:  p.Restriction.IsPrivate(),
		Redacted: p.Visibility != repository.Visible,
	}
}

// personMarksByID reads the people ids name on branchID in one batch and
// returns each one's privacy marks, keyed by ID, judging the living rule against
// cutoff (see livingCutoff).
func personMarksByID(ctx context.Context, store repository.ReadModelStore, branchID domain.BranchID, ids []uuid.UUID, cutoff time.Time) (map[uuid.UUID]PersonMarks, error) {
	marks := make(map[uuid.UUID]PersonMarks, len(ids))
	if len(ids) == 0 {
		return marks, nil
	}
	persons, err := store.GetPersonsByIDs(ctx, branchID, ids)
	if err != nil {
		return nil, err
	}
	for i := range persons {
		marks[persons[i].ID] = personMarks(&persons[i], cutoff)
	}
	return marks, nil
}

// nonEmpty returns a copy of an optional read-model string, or nil when it is
// unset or empty, so an absent value is omitted from the response.
func nonEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	v := *s
	return &v
}

func convertToFamilySummary(rm repository.FamilyReadModel) FamilySummary {
	s := FamilySummary{
		ID: rm.ID,
	}
	if p1 := domain.JoinFullName(rm.Partner1GivenName, rm.Partner1Surname); p1 != "" {
		s.Partner1Name = &p1
	}
	if p2 := domain.JoinFullName(rm.Partner2GivenName, rm.Partner2Surname); p2 != "" {
		s.Partner2Name = &p2
	}
	if rm.RelationshipType != "" {
		rt := string(rm.RelationshipType)
		s.RelationshipType = &rt
	}
	return s
}

// GetPersonNames returns all names for a person within the given branch.
func (s *PersonService) GetPersonNames(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]PersonName, error) {
	// Verify the person exists
	rm, err := s.readStore.GetPerson(ctx, branchID, personID)
	if err != nil {
		return nil, err
	}
	if rm == nil {
		return nil, ErrNotFound
	}

	nameReadModels, err := s.readStore.GetPersonNames(ctx, branchID, personID)
	if err != nil {
		return nil, err
	}

	names := make([]PersonName, len(nameReadModels))
	for i, nm := range nameReadModels {
		names[i] = convertPersonNameReadModel(nm)
	}

	return names, nil
}

// convertPersonNameReadModel converts a PersonNameReadModel to a PersonName query result.
func convertPersonNameReadModel(rm repository.PersonNameReadModel) PersonName {
	return PersonName{
		ID:             rm.ID,
		PersonID:       rm.PersonID,
		GivenName:      rm.GivenName,
		Surname:        rm.Surname,
		FullName:       rm.FullName,
		NamePrefix:     rm.NamePrefix,
		NameSuffix:     rm.NameSuffix,
		SurnamePrefix:  rm.SurnamePrefix,
		Nickname:       rm.Nickname,
		NameType:       string(rm.NameType),
		NameTypePhrase: rm.NameTypePhrase,
		IsPrimary:      rm.IsPrimary,
		Notes:          rm.Notes,
	}
}

// GenDateToSortTime converts a GenDate to a sortable time for queries.
func GenDateToSortTime(gd *domain.GenDate) *time.Time {
	return repository.SortTime(gd)
}
