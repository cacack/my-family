package query

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// FamilyService provides query operations for families.
type FamilyService struct {
	readStore repository.ReadModelStore
}

// NewFamilyService creates a new family query service.
func NewFamilyService(readStore repository.ReadModelStore) *FamilyService {
	return &FamilyService{readStore: readStore}
}

// Family represents a family in query results.
type Family struct {
	ID                uuid.UUID       `json:"id"`
	Partner1ID        *uuid.UUID      `json:"partner1_id,omitempty"`
	Partner1GivenName *string         `json:"partner1_given_name,omitempty"`
	Partner1Surname   *string         `json:"partner1_surname,omitempty"`
	Partner2ID        *uuid.UUID      `json:"partner2_id,omitempty"`
	Partner2GivenName *string         `json:"partner2_given_name,omitempty"`
	Partner2Surname   *string         `json:"partner2_surname,omitempty"`
	RelationshipType  *string         `json:"relationship_type,omitempty"`
	MarriageDate      *domain.GenDate `json:"marriage_date,omitempty"`
	MarriagePlace     *string         `json:"marriage_place,omitempty"`
	MarriagePlaceLat  *string         `json:"marriage_place_latitude,omitempty"`
	MarriagePlaceLong *string         `json:"marriage_place_longitude,omitempty"`
	// MarriagePlaceOrigin is the pair's origin as read (domain.EffectiveCoordinateOrigin, #1563).
	MarriagePlaceOrigin *domain.CoordinateOrigin `json:"marriage_place_coordinates_origin,omitempty"`
	// MarriagePlaceResolved is the place the marriage text resolves to
	// (ADR-009 §5), set by GetFamily and ListFamilies.
	MarriagePlaceResolved *ResolvedPlace `json:"marriage_place_resolved,omitempty"`
	MarriageTypeDetail    *string        `json:"marriage_type_detail,omitempty"`
	MarriageNotes         *string        `json:"marriage_notes,omitempty"`
	Notes                 *string        `json:"notes,omitempty"`
	Private               bool           `json:"private,omitempty"` // ADR-008 §2
	// Partner1Marks and Partner2Marks are the partners' privacy marks.
	Partner1Marks PersonMarks `json:"partner1_marks"`
	Partner2Marks PersonMarks `json:"partner2_marks"`
	// ReferenceNumbers and UIDs are the record's GEDCOM REFNs and UIDs (#1856).
	ReferenceNumbers []domain.ReferenceNumber `json:"reference_numbers,omitempty"`
	UIDs             []string                 `json:"uids,omitempty"`
	ChildCount       int                      `json:"child_count"`
	Version          int64                    `json:"version"`
}

// FamilyDetail includes children information.
type FamilyDetail struct {
	Family
	Partner1Gender *string                     `json:"partner1_gender,omitempty"`
	Partner2Gender *string                     `json:"partner2_gender,omitempty"`
	Children       []FamilyChildInfo           `json:"children,omitempty"`
	ExternalIDs    []domain.ExternalIdentifier `json:"external_ids,omitempty"`
}

// FamilyChildInfo represents a child in a family.
type FamilyChildInfo struct {
	ID               uuid.UUID `json:"id"`
	GivenName        string    `json:"given_name"`
	Surname          string    `json:"surname"`
	Gender           *string   `json:"gender,omitempty"`
	RelationshipType string    `json:"relationship_type"`
	PedigreePhrase   string    `json:"pedigree_phrase,omitempty"` // #1977
	Notes            string    `json:"notes,omitempty"`           // the link's notes (#1977)
	PersonMarks
}

// FamilyListResult contains paginated family results.
type FamilyListResult struct {
	Items  []Family `json:"items"`
	Total  int      `json:"total"`
	Limit  int      `json:"limit"`
	Offset int      `json:"offset"`
}

// ListFamiliesInput contains options for listing families.
type ListFamiliesInput struct {
	Limit    int
	Offset   int
	BranchID domain.BranchID // Branch scope; zero value = MainBranchID (main line)
}

// ListFamilies returns a paginated list of families.
func (s *FamilyService) ListFamilies(ctx context.Context, input ListFamiliesInput) (*FamilyListResult, error) {
	opts := repository.ListOptions{
		Limit:    input.Limit,
		Offset:   input.Offset,
		BranchID: input.BranchID,
	}

	if opts.Limit <= 0 {
		opts.Limit = 20
	}
	if opts.Limit > 100 {
		opts.Limit = 100
	}

	readModels, total, err := s.readStore.ListFamilies(ctx, opts)
	if err != nil {
		return nil, err
	}

	places, err := NewPlaceResolver(ctx, s.readStore, opts.BranchID)
	if err != nil {
		return nil, err
	}
	families := make([]Family, len(readModels))
	for i, rm := range readModels {
		families[i] = convertReadModelToFamily(rm)
		places.resolveFamily(&families[i])
	}
	if err := s.markPartners(ctx, opts.BranchID, families); err != nil {
		return nil, err
	}

	return &FamilyListResult{
		Items:  families,
		Total:  total,
		Limit:  opts.Limit,
		Offset: opts.Offset,
	}, nil
}

// markPartners sets the partners' privacy marks on families, from one batched
// person read.
func (s *FamilyService) markPartners(ctx context.Context, branchID domain.BranchID, families []Family) error {
	var ids []uuid.UUID
	for _, f := range families {
		for _, id := range []*uuid.UUID{f.Partner1ID, f.Partner2ID} {
			if id != nil {
				ids = append(ids, *id)
			}
		}
	}
	marks, err := personMarksByID(ctx, s.readStore, branchID, ids, livingCutoff(ctx))
	if err != nil {
		return err
	}
	for i := range families {
		if id := families[i].Partner1ID; id != nil {
			families[i].Partner1Marks = marks[*id]
		}
		if id := families[i].Partner2ID; id != nil {
			families[i].Partner2Marks = marks[*id]
		}
	}
	return nil
}

// GetFamily returns a family by ID with children.
//
// branchID scopes the family, its children, and its external IDs to the same
// branch; the zero value (MainBranchID) reproduces the pre-branch behavior.
func (s *FamilyService) GetFamily(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*FamilyDetail, error) {
	rm, err := s.readStore.GetFamily(ctx, branchID, id)
	if err != nil {
		return nil, err
	}
	if rm == nil {
		return nil, ErrNotFound
	}

	family := convertReadModelToFamily(*rm)
	places, err := NewPlaceResolver(ctx, s.readStore, branchID)
	if err != nil {
		return nil, err
	}
	places.resolveFamily(&family)
	detail := &FamilyDetail{
		Family: family,
	}

	// Get children
	children, err := s.readStore.GetFamilyChildren(ctx, branchID, id)
	if err != nil {
		return nil, err
	}

	for _, c := range children {
		detail.Children = append(detail.Children, FamilyChildInfo{
			ID:               c.PersonID,
			GivenName:        c.PersonGivenName,
			Surname:          c.PersonSurname,
			RelationshipType: string(c.RelationshipType),
			PedigreePhrase:   c.PedigreePhrase,
			Notes:            c.Notes,
		})
	}

	if err := s.attachPeople(ctx, branchID, detail); err != nil {
		return nil, err
	}

	// Get GEDCOM 7.0 external identifiers (EXID) so the UI can render
	// "View on <system>" links.
	externalIDs, err := s.readStore.GetFamilyExternalIDs(ctx, branchID, id)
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

// attachPeople fills the partner and child genders and privacy marks on
// detail from one batched person read.
func (s *FamilyService) attachPeople(ctx context.Context, branchID domain.BranchID, detail *FamilyDetail) error {
	ids := make([]uuid.UUID, 0, len(detail.Children)+2)
	if detail.Partner1ID != nil {
		ids = append(ids, *detail.Partner1ID)
	}
	if detail.Partner2ID != nil {
		ids = append(ids, *detail.Partner2ID)
	}
	for _, c := range detail.Children {
		ids = append(ids, c.ID)
	}
	if len(ids) == 0 {
		return nil
	}

	persons, err := s.readStore.GetPersonsByIDs(ctx, branchID, ids)
	if err != nil {
		return err
	}
	cutoff := livingCutoff(ctx)
	genders := make(map[uuid.UUID]*string, len(persons))
	marks := make(map[uuid.UUID]PersonMarks, len(persons))
	for i := range persons {
		p := &persons[i]
		if p.Gender != "" {
			g := string(p.Gender)
			genders[p.ID] = &g
		}
		marks[p.ID] = personMarks(p, cutoff)
	}

	if detail.Partner1ID != nil {
		detail.Partner1Gender = genders[*detail.Partner1ID]
		detail.Partner1Marks = marks[*detail.Partner1ID]
	}
	if detail.Partner2ID != nil {
		detail.Partner2Gender = genders[*detail.Partner2ID]
		detail.Partner2Marks = marks[*detail.Partner2ID]
	}
	for i := range detail.Children {
		detail.Children[i].Gender = genders[detail.Children[i].ID]
		detail.Children[i].PersonMarks = marks[detail.Children[i].ID]
	}
	return nil
}

// GetFamiliesForPerson returns all families where a person is a partner within the given branch.
func (s *FamilyService) GetFamiliesForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]Family, error) {
	readModels, err := s.readStore.GetFamiliesForPerson(ctx, branchID, personID)
	if err != nil {
		return nil, err
	}

	families := make([]Family, len(readModels))
	for i, rm := range readModels {
		families[i] = convertReadModelToFamily(rm)
	}

	return families, nil
}

// Helper function to convert read model to query result.
func convertReadModelToFamily(rm repository.FamilyReadModel) Family {
	f := Family{
		ID:         rm.ID,
		Partner1ID: rm.Partner1ID,
		Partner2ID: rm.Partner2ID,
		ChildCount: rm.ChildCount,
		Private:    rm.Restriction.IsPrivate(),
		Version:    rm.Version,
	}
	f.ReferenceNumbers, f.UIDs = rm.ReferenceNumbers, rm.UIDs

	if rm.Partner1GivenName != "" {
		v := rm.Partner1GivenName
		f.Partner1GivenName = &v
	}
	if rm.Partner1Surname != "" {
		v := rm.Partner1Surname
		f.Partner1Surname = &v
	}
	if rm.Partner2GivenName != "" {
		v := rm.Partner2GivenName
		f.Partner2GivenName = &v
	}
	if rm.Partner2Surname != "" {
		v := rm.Partner2Surname
		f.Partner2Surname = &v
	}
	if rm.RelationshipType != "" {
		rt := string(rm.RelationshipType)
		f.RelationshipType = &rt
	}
	if rm.MarriageDateRaw != "" {
		gd := domain.ParseGenDate(rm.MarriageDateRaw)
		f.MarriageDate = &gd
	}
	if rm.MarriagePlace != "" {
		f.MarriagePlace = &rm.MarriagePlace
	}
	f.MarriagePlaceLat = nonEmpty(rm.MarriagePlaceLat)
	f.MarriagePlaceLong = nonEmpty(rm.MarriagePlaceLong)
	f.MarriagePlaceOrigin = domain.EffectiveCoordinateOrigin(f.MarriagePlaceLat, f.MarriagePlaceLong, rm.MarriagePlaceOrigin)
	if rm.MarriageTypeDetail != "" {
		f.MarriageTypeDetail = &rm.MarriageTypeDetail
	}
	if rm.MarriageNotes != "" {
		f.MarriageNotes = &rm.MarriageNotes
	}
	if rm.Notes != "" {
		f.Notes = &rm.Notes
	}

	return f
}

// GroupSheet types for family group sheet view

// GroupSheetEvent represents an event with date, place, and citations.
type GroupSheetEvent struct {
	Date      string               `json:"date,omitempty"`
	Place     string               `json:"place,omitempty"`
	IsNegated bool                 `json:"is_negated,omitempty"`
	Citations []GroupSheetCitation `json:"citations,omitempty"`
}

// GroupSheetCitation represents a citation reference for the group sheet.
type GroupSheetCitation struct {
	ID          uuid.UUID `json:"id"`
	SourceID    uuid.UUID `json:"source_id"`
	SourceTitle string    `json:"source_title"`
	Page        string    `json:"page,omitempty"`
	Detail      string    `json:"detail,omitempty"`
}

// GroupSheetPerson represents a person in the group sheet with events.
type GroupSheetPerson struct {
	ID          uuid.UUID        `json:"id"`
	GivenName   string           `json:"given_name"`
	Surname     string           `json:"surname"`
	Gender      string           `json:"gender,omitempty"`
	Birth       *GroupSheetEvent `json:"birth,omitempty"`
	Death       *GroupSheetEvent `json:"death,omitempty"`
	FatherName  string           `json:"father_name,omitempty"`
	FatherID    *uuid.UUID       `json:"father_id,omitempty"`
	FatherMarks *PersonMarks     `json:"father_marks,omitempty"` // set with FatherID
	MotherName  string           `json:"mother_name,omitempty"`
	MotherID    *uuid.UUID       `json:"mother_id,omitempty"`
	MotherMarks *PersonMarks     `json:"mother_marks,omitempty"` // set with MotherID
	Living      bool             `json:"living"`                 // living rule verdict today (ADR-008 §1)
	Private     bool             `json:"private,omitempty"`      // record marked private (ADR-008 §2)
	Redacted    bool             `json:"redacted,omitempty"`     // placeholder for a protected person (ADR-008 §3)
}

// GroupSheetChild represents a child entry in the group sheet.
type GroupSheetChild struct {
	ID               uuid.UUID        `json:"id"`
	GivenName        string           `json:"given_name"`
	Surname          string           `json:"surname"`
	Gender           string           `json:"gender,omitempty"`
	RelationshipType string           `json:"relationship_type,omitempty"`
	Sequence         *int             `json:"sequence,omitempty"`
	Birth            *GroupSheetEvent `json:"birth,omitempty"`
	Death            *GroupSheetEvent `json:"death,omitempty"`
	SpouseName       string           `json:"spouse_name,omitempty"`
	SpouseID         *uuid.UUID       `json:"spouse_id,omitempty"`
	SpouseMarks      *PersonMarks     `json:"spouse_marks,omitempty"` // set with SpouseID
	Living           bool             `json:"living"`                 // living rule verdict today (ADR-008 §1)
	Private          bool             `json:"private,omitempty"`      // record marked private (ADR-008 §2)
	Redacted         bool             `json:"redacted,omitempty"`     // placeholder for a protected person (ADR-008 §3)
}

// GroupSheet represents a traditional family group sheet.
type GroupSheet struct {
	ID       uuid.UUID         `json:"id"`
	Husband  *GroupSheetPerson `json:"husband,omitempty"`
	Wife     *GroupSheetPerson `json:"wife,omitempty"`
	Marriage *GroupSheetEvent  `json:"marriage,omitempty"`
	Children []GroupSheetChild `json:"children,omitempty"`
}

// GetGroupSheet returns a family group sheet with full details.
//
// branchID scopes the family and every person/child/pedigree lookup it fans out
// to, including the negated life events (#757) and the citations (#758) it
// reads; the zero value (MainBranchID) reproduces the pre-branch behavior.
func (s *FamilyService) GetGroupSheet(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID) (*GroupSheet, error) {
	// Get family details
	family, err := s.readStore.GetFamily(ctx, branchID, familyID)
	if err != nil {
		return nil, err
	}
	if family == nil {
		return nil, ErrNotFound
	}

	gs := &GroupSheet{
		ID: family.ID,
	}

	// Get marriage event
	if family.MarriageDateRaw != "" || family.MarriagePlace != "" {
		gs.Marriage = &GroupSheetEvent{
			Date:  family.MarriageDateRaw,
			Place: family.MarriagePlace,
		}
		// Get marriage citations
		citations, err := s.readStore.GetCitationsForFact(ctx, branchID, domain.FactFamilyMarriage, familyID)
		if err == nil && len(citations) > 0 {
			gs.Marriage.Citations = convertCitationsToGroupSheet(citations)
		}
	}

	// Check for negated marriage events
	s.applyNegatedFamilyEvents(ctx, branchID, familyID, &gs.Marriage)

	cutoff := livingCutoff(ctx)

	// Get husband/partner1 details
	if family.Partner1ID != nil {
		husband, err := s.getGroupSheetPerson(ctx, branchID, *family.Partner1ID, cutoff)
		if err == nil {
			gs.Husband = husband
		}
	}

	// Get wife/partner2 details
	if family.Partner2ID != nil {
		wife, err := s.getGroupSheetPerson(ctx, branchID, *family.Partner2ID, cutoff)
		if err == nil {
			gs.Wife = wife
		}
	}

	// Get children
	children, err := s.readStore.GetFamilyChildren(ctx, branchID, familyID)
	if err == nil {
		for _, child := range children {
			gsChild, err := s.getGroupSheetChild(ctx, branchID, child, cutoff)
			if err == nil {
				gs.Children = append(gs.Children, *gsChild)
			}
		}
	}

	if err := s.markRelatives(ctx, branchID, gs, cutoff); err != nil {
		return nil, err
	}

	return gs, nil
}

// markRelatives sets the privacy marks of the partners' parents and the
// children's spouses named on gs, from one batched person read.
func (s *FamilyService) markRelatives(ctx context.Context, branchID domain.BranchID, gs *GroupSheet, cutoff time.Time) error {
	type relative struct {
		id    *uuid.UUID
		marks **PersonMarks
	}
	var relatives []relative
	for _, p := range []*GroupSheetPerson{gs.Husband, gs.Wife} {
		if p != nil {
			relatives = append(relatives, relative{p.FatherID, &p.FatherMarks}, relative{p.MotherID, &p.MotherMarks})
		}
	}
	for i := range gs.Children {
		relatives = append(relatives, relative{gs.Children[i].SpouseID, &gs.Children[i].SpouseMarks})
	}

	var ids []uuid.UUID
	for _, r := range relatives {
		if r.id != nil {
			ids = append(ids, *r.id)
		}
	}
	marks, err := personMarksByID(ctx, s.readStore, branchID, ids, cutoff)
	if err != nil {
		return err
	}
	for _, r := range relatives {
		if r.id == nil {
			continue
		}
		if m, ok := marks[*r.id]; ok {
			*r.marks = &m
		}
	}
	return nil
}

// getGroupSheetPerson builds a GroupSheetPerson from a person ID within the given branch.
func (s *FamilyService) getGroupSheetPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, cutoff time.Time) (*GroupSheetPerson, error) {
	person, err := s.readStore.GetPerson(ctx, branchID, personID)
	if err != nil {
		return nil, err
	}
	if person == nil {
		return nil, ErrNotFound
	}

	gsp := &GroupSheetPerson{
		ID:        person.ID,
		GivenName: person.GivenName,
		Surname:   person.Surname,
		Gender:    string(person.Gender),
		Living:    person.LivingFacts().IsLiving(cutoff),
		Private:   person.Restriction.IsPrivate(),
		Redacted:  person.Visibility != repository.Visible,
	}

	// Birth event
	if person.BirthDateRaw != "" || person.BirthPlace != "" {
		gsp.Birth = &GroupSheetEvent{
			Date:  person.BirthDateRaw,
			Place: person.BirthPlace,
		}
		// Get birth citations
		citations, err := s.readStore.GetCitationsForFact(ctx, branchID, domain.FactPersonBirth, personID)
		if err == nil && len(citations) > 0 {
			gsp.Birth.Citations = convertCitationsToGroupSheet(citations)
		}
	}

	// Death event
	if person.DeathDateRaw != "" || person.DeathPlace != "" {
		gsp.Death = &GroupSheetEvent{
			Date:  person.DeathDateRaw,
			Place: person.DeathPlace,
		}
		// Get death citations
		citations, err := s.readStore.GetCitationsForFact(ctx, branchID, domain.FactPersonDeath, personID)
		if err == nil && len(citations) > 0 {
			gsp.Death.Citations = convertCitationsToGroupSheet(citations)
		}
	}

	// Check for negated birth/death events
	s.applyNegatedPersonEvents(ctx, branchID, personID, &gsp.Birth, &gsp.Death)

	// Get parents
	edge, err := s.readStore.GetPedigreeEdge(ctx, branchID, personID)
	if err == nil && edge != nil {
		if edge.FatherID != nil {
			gsp.FatherID = edge.FatherID
			gsp.FatherName = edge.FatherName
		}
		if edge.MotherID != nil {
			gsp.MotherID = edge.MotherID
			gsp.MotherName = edge.MotherName
		}
	}

	return gsp, nil
}

// getGroupSheetChild builds a GroupSheetChild from a FamilyChildReadModel within the given branch.
func (s *FamilyService) getGroupSheetChild(ctx context.Context, branchID domain.BranchID, child repository.FamilyChildReadModel, cutoff time.Time) (*GroupSheetChild, error) {
	person, err := s.readStore.GetPerson(ctx, branchID, child.PersonID)
	if err != nil {
		return nil, err
	}
	if person == nil {
		return nil, ErrNotFound
	}

	gsc := &GroupSheetChild{
		ID:               person.ID,
		GivenName:        person.GivenName,
		Surname:          person.Surname,
		Gender:           string(person.Gender),
		RelationshipType: string(child.RelationshipType),
		Sequence:         child.Sequence,
		Living:           person.LivingFacts().IsLiving(cutoff),
		Private:          person.Restriction.IsPrivate(),
		Redacted:         person.Visibility != repository.Visible,
	}

	// Birth event
	if person.BirthDateRaw != "" || person.BirthPlace != "" {
		gsc.Birth = &GroupSheetEvent{
			Date:  person.BirthDateRaw,
			Place: person.BirthPlace,
		}
		// Get birth citations
		citations, err := s.readStore.GetCitationsForFact(ctx, branchID, domain.FactPersonBirth, person.ID)
		if err == nil && len(citations) > 0 {
			gsc.Birth.Citations = convertCitationsToGroupSheet(citations)
		}
	}

	// Death event
	if person.DeathDateRaw != "" || person.DeathPlace != "" {
		gsc.Death = &GroupSheetEvent{
			Date:  person.DeathDateRaw,
			Place: person.DeathPlace,
		}
		// Get death citations
		citations, err := s.readStore.GetCitationsForFact(ctx, branchID, domain.FactPersonDeath, person.ID)
		if err == nil && len(citations) > 0 {
			gsc.Death.Citations = convertCitationsToGroupSheet(citations)
		}
	}

	// Check for negated birth/death events
	s.applyNegatedPersonEvents(ctx, branchID, person.ID, &gsc.Birth, &gsc.Death)

	// Get spouse (first partner family where this person is a partner)
	families, err := s.readStore.GetFamiliesForPerson(ctx, branchID, person.ID)
	if err == nil && len(families) > 0 {
		for _, fam := range families {
			// Find the other partner
			if fam.Partner1ID != nil && *fam.Partner1ID != person.ID {
				gsc.SpouseID = fam.Partner1ID
				gsc.SpouseName = domain.JoinFullName(fam.Partner1GivenName, fam.Partner1Surname)
				break
			}
			if fam.Partner2ID != nil && *fam.Partner2ID != person.ID {
				gsc.SpouseID = fam.Partner2ID
				gsc.SpouseName = domain.JoinFullName(fam.Partner2GivenName, fam.Partner2Surname)
				break
			}
		}
	}

	return gsc, nil
}

// applyNegatedPersonEvents checks the events table for negated birth/death events
// and applies them to the group sheet person's events. This handles the case where
// a negative assertion exists (e.g., "no birth recorded") but the person read model
// has no birth date/place.
func (s *FamilyService) applyNegatedPersonEvents(ctx context.Context, branchID domain.BranchID, personID uuid.UUID, birth **GroupSheetEvent, death **GroupSheetEvent) {
	events, err := s.readStore.ListEventsForPerson(ctx, branchID, personID)
	if err != nil {
		return
	}
	for _, evt := range events {
		if !evt.IsNegated {
			continue
		}
		switch evt.FactType {
		case domain.FactPersonBirth:
			if *birth == nil {
				*birth = &GroupSheetEvent{IsNegated: true}
			} else {
				(*birth).IsNegated = true
			}
			// Load citations for the negated birth event
			citations, err := s.readStore.GetCitationsForFact(ctx, branchID, domain.FactPersonBirth, personID)
			if err == nil && len(citations) > 0 {
				(*birth).Citations = convertCitationsToGroupSheet(citations)
			}
		case domain.FactPersonDeath:
			if *death == nil {
				*death = &GroupSheetEvent{IsNegated: true}
			} else {
				(*death).IsNegated = true
			}
			// Load citations for the negated death event
			citations, err := s.readStore.GetCitationsForFact(ctx, branchID, domain.FactPersonDeath, personID)
			if err == nil && len(citations) > 0 {
				(*death).Citations = convertCitationsToGroupSheet(citations)
			}
		}
	}
}

// applyNegatedFamilyEvents checks the events table for negated marriage events
// and applies them to the group sheet marriage event.
func (s *FamilyService) applyNegatedFamilyEvents(ctx context.Context, branchID domain.BranchID, familyID uuid.UUID, marriage **GroupSheetEvent) {
	events, err := s.readStore.ListEventsForFamily(ctx, branchID, familyID)
	if err != nil {
		return
	}
	for _, evt := range events {
		if !evt.IsNegated {
			continue
		}
		if evt.FactType == domain.FactFamilyMarriage {
			if *marriage == nil {
				*marriage = &GroupSheetEvent{IsNegated: true}
			} else {
				(*marriage).IsNegated = true
			}
			// Load citations for the negated marriage event
			citations, err := s.readStore.GetCitationsForFact(ctx, branchID, domain.FactFamilyMarriage, familyID)
			if err == nil && len(citations) > 0 {
				(*marriage).Citations = convertCitationsToGroupSheet(citations)
			}
		}
	}
}

// convertCitationsToGroupSheet converts citation read models to group sheet citations.
func convertCitationsToGroupSheet(citations []repository.CitationReadModel) []GroupSheetCitation {
	result := make([]GroupSheetCitation, len(citations))
	for i, c := range citations {
		result[i] = GroupSheetCitation{
			ID:          c.ID,
			SourceID:    c.SourceID,
			SourceTitle: c.SourceTitle,
			Page:        c.Page,
		}
		// Build detail string
		var detail string
		if c.Page != "" {
			detail = "p. " + c.Page
		}
		if c.Volume != "" {
			if detail != "" {
				detail += ", "
			}
			detail += "vol. " + c.Volume
		}
		result[i].Detail = detail
	}
	return result
}
