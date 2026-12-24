package command

import (
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// The restore events (ADR-019 §2) of read-model rows: the inverse of the
// projections of the created events they embed. A field a projection sets from
// a created event must be read back here, which
// TestRestorePerson_BringsBackEverything (internal/integration) and its
// neighbors hold.

// genDateOf returns the date a row's raw text holds, or nil for none.
func genDateOf(raw string) *domain.GenDate {
	if raw == "" {
		return nil
	}
	d := domain.ParseGenDate(raw)
	return &d
}

// externalIDsOf returns the external identifiers of rows, each read by get.
func externalIDsOf[T any](rows []T, get func(T) (value, idType string)) []domain.ExternalIdentifier {
	var ids []domain.ExternalIdentifier
	for _, row := range rows {
		value, idType := get(row)
		ids = append(ids, domain.ExternalIdentifier{Value: value, Type: idType})
	}
	return ids
}

// idListOf returns the ids of a row's JSON list, empty when it has none.
func idListOf(raw string) ([]uuid.UUID, error) {
	if raw == "" {
		return nil, nil
	}
	var ids []uuid.UUID
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, fmt.Errorf("decoding id list %q: %w", raw, err)
	}
	return ids, nil
}

func restoredPerson(p *repository.PersonReadModel, names []repository.PersonNameReadModel, externalIDs []domain.ExternalIdentifier) domain.PersonRestored {
	restoredNames := make([]domain.RestoredName, len(names))
	for i, n := range names {
		restoredNames[i] = domain.RestoredName{
			NameID: n.ID, GivenName: n.GivenName, Surname: n.Surname,
			NamePrefix: n.NamePrefix, NameSuffix: n.NameSuffix, SurnamePrefix: n.SurnamePrefix,
			Nickname: n.Nickname, NameType: n.NameType, NameTypePhrase: n.NameTypePhrase,
			IsPrimary: n.IsPrimary, Notes: n.Notes, GedcomValue: n.GedcomValue,
		}
	}
	var wall *domain.RestoredBrickWall
	if p.BrickWallSince != nil {
		wall = &domain.RestoredBrickWall{Note: p.BrickWallNote, Since: *p.BrickWallSince, ResolvedAt: p.BrickWallResolvedAt}
	}
	return domain.NewPersonRestored(domain.PersonCreated{
		PersonID: p.ID, GivenName: p.GivenName, Surname: p.Surname, Gender: p.Gender,
		BirthDate: genDateOf(p.BirthDateRaw), BirthPlace: p.BirthPlace,
		DeathDate: genDateOf(p.DeathDateRaw), DeathPlace: p.DeathPlace,
		Notes: p.Notes, ResearchStatus: p.ResearchStatus, GedcomXref: p.GedcomXref,
		BirthPlaceLat: p.BirthPlaceLat, BirthPlaceLong: p.BirthPlaceLong, BirthPlaceOrigin: p.BirthPlaceOrigin,
		DeathPlaceLat: p.DeathPlaceLat, DeathPlaceLong: p.DeathPlaceLong, DeathPlaceOrigin: p.DeathPlaceOrigin,
		ExternalIDs: externalIDs, ReferenceNumbers: p.ReferenceNumbers, UIDs: p.UIDs, GedcomExtensions: p.GedcomExtensions,
		BirthNotes: p.BirthNotes, DeathNotes: p.DeathNotes,
		BirthTypeDetail: p.BirthTypeDetail, DeathTypeDetail: p.DeathTypeDetail,
		Restriction: p.Restriction, LivingOverride: p.LivingOverride,
	}, restoredNames, wall)
}

func restoredFamily(f *repository.FamilyReadModel, children []repository.FamilyChildReadModel, externalIDs []domain.ExternalIdentifier) domain.FamilyRestored {
	links := make([]domain.RestoredChild, len(children))
	for i, c := range children {
		links[i] = domain.RestoredChild{
			PersonID: c.PersonID, RelationshipType: c.RelationshipType, Sequence: c.Sequence,
			PedigreePhrase: c.PedigreePhrase, Notes: c.Notes, GedcomExtensions: c.GedcomExtensions,
		}
	}
	return domain.NewFamilyRestored(domain.FamilyCreated{
		FamilyID: f.ID, Partner1ID: f.Partner1ID, Partner2ID: f.Partner2ID, RelationshipType: f.RelationshipType,
		MarriageDate: genDateOf(f.MarriageDateRaw), MarriagePlace: f.MarriagePlace,
		MarriagePlaceLat: f.MarriagePlaceLat, MarriagePlaceLong: f.MarriagePlaceLong, MarriagePlaceOrigin: f.MarriagePlaceOrigin,
		MarriageNotes: f.MarriageNotes, MarriageTypeDetail: f.MarriageTypeDetail,
		GedcomXref: f.GedcomXref, ExternalIDs: externalIDs, ReferenceNumbers: f.ReferenceNumbers, UIDs: f.UIDs,
		GedcomExtensions: f.GedcomExtensions, Notes: f.Notes, Restriction: f.Restriction,
	}, links)
}

func restoredSource(s *repository.SourceReadModel, externalIDs []domain.ExternalIdentifier) domain.SourceRestored {
	return domain.NewSourceRestored(domain.SourceCreated{
		SourceID: s.ID, SourceType: s.SourceType, Title: s.Title, Author: s.Author, Publisher: s.Publisher,
		PublishDate: genDateOf(s.PublishDateRaw), URL: s.URL,
		RepositoryID: s.RepositoryID, RepositoryName: s.RepositoryName,
		CollectionName: s.CollectionName, CallNumber: s.CallNumber, Notes: s.Notes,
		GedcomXref: s.GedcomXref, ExternalIDs: externalIDs, Restriction: s.Restriction,
	})
}

func restoredCitation(c *repository.CitationReadModel, externalIDs []domain.ExternalIdentifier) (domain.CitationRestored, error) {
	var fields map[string]string
	if c.FieldsJSON != "" {
		if err := json.Unmarshal([]byte(c.FieldsJSON), &fields); err != nil {
			return domain.CitationRestored{}, fmt.Errorf("decoding fields of citation %s: %w", c.ID, err)
		}
	}
	return domain.NewCitationRestored(domain.CitationCreated{
		CitationID: c.ID, SourceID: c.SourceID, FactType: c.FactType, FactOwnerID: c.FactOwnerID, FactID: c.FactID,
		Page: c.Page, Volume: c.Volume, SourceQuality: c.SourceQuality, InformantType: c.InformantType,
		EvidenceType: c.EvidenceType, QuotedText: c.QuotedText, EntryDate: c.EntryDate, Analysis: c.Analysis,
		TemplateID: c.TemplateID, Fields: fields, GedcomXref: c.GedcomXref, ExternalIDs: externalIDs,
		GedcomExtensions: c.GedcomExtensions, Restriction: c.Restriction,
	}), nil
}

func restoredLifeEvent(e *repository.EventReadModel) domain.LifeEventRestored {
	created := domain.LifeEventCreated{
		EventID: e.ID, FactType: e.FactType, Date: genDateOf(e.DateRaw),
		Place: e.Place, PlaceLat: e.PlaceLat, PlaceLong: e.PlaceLong, Address: e.Address,
		Description: e.Description, Cause: e.Cause, Age: e.Age, IsNegated: e.IsNegated,
		Notes: e.Notes, TypeDetail: e.TypeDetail, HoldsRecordDetail: e.HoldsRecordDetail,
		GedcomExtensions: e.GedcomExtensions,
	}
	owner := e.OwnerID
	if e.OwnerType == "family" {
		created.FamilyID = &owner
	} else {
		created.PersonID = &owner
	}
	return domain.NewLifeEventRestored(created)
}

func restoredAttribute(a *repository.AttributeReadModel) domain.AttributeRestored {
	return domain.NewAttributeRestored(domain.AttributeCreated{
		AttributeID: a.ID, PersonID: a.PersonID, FactType: a.FactType, Value: a.Value, Date: genDateOf(a.DateRaw),
		Place: a.Place, PlaceLat: a.PlaceLat, PlaceLong: a.PlaceLong,
		Notes: a.Notes, TypeDetail: a.TypeDetail, GedcomExtensions: a.GedcomExtensions,
	})
}

func restoredAssociation(a *repository.AssociationReadModel) domain.AssociationRestored {
	return domain.NewAssociationRestored(domain.AssociationCreated{
		AssociationID: a.ID, PersonID: a.PersonID, FamilyID: a.FamilyID, FactType: a.FactType, FactID: a.FactID,
		AssociateID: a.AssociateID, Role: a.Role, Phrase: a.Phrase, Notes: a.Notes, NoteIDs: a.NoteIDs,
		GedcomXref: a.GedcomXref,
	})
}

func restoredNote(n *repository.NoteReadModel) domain.NoteRestored {
	return domain.NewNoteRestored(domain.NoteCreated{
		NoteID: n.ID, Text: n.Text, MIME: n.MIME, Language: n.Language, Translations: n.Translations,
		GedcomXref: n.GedcomXref, Restriction: n.Restriction,
	})
}

func restoredTag(t *repository.MediaTagReadModel, person *uuid.UUID) domain.MediaTagRestored {
	return domain.NewMediaTagRestored(domain.MediaTagCreated{
		TagID: t.ID, MediaID: t.MediaID, PersonID: person,
		Left: t.Left, Top: t.Top, Width: t.Width, Height: t.Height,
	})
}

func restoredAnalysis(a *repository.EvidenceAnalysisReadModel) (domain.EvidenceAnalysisRestored, error) {
	citations, err := idListOf(a.CitationIDsJSON)
	if err != nil {
		return domain.EvidenceAnalysisRestored{}, err
	}
	return domain.NewEvidenceAnalysisRestored(domain.EvidenceAnalysisCreated{
		AnalysisID: a.ID, FactType: a.FactType, SubjectID: a.SubjectID, FactID: a.FactID, CitationIDs: citations,
		Conclusion: a.Conclusion, ResearchStatus: a.ResearchStatus, Notes: a.Notes,
	}), nil
}

func restoredConflict(c *repository.EvidenceConflictReadModel) (domain.EvidenceConflictRestored, error) {
	analyses, err := idListOf(c.AnalysisIDsJSON)
	if err != nil {
		return domain.EvidenceConflictRestored{}, err
	}
	return domain.NewEvidenceConflictRestored(domain.EvidenceConflictDetected{
		ConflictID: c.ID, FactType: c.FactType, SubjectID: c.SubjectID, FactID: c.FactID, AnalysisIDs: analyses,
		Description: c.Description, Status: c.Status,
	}, c.Resolution), nil
}

func restoredResearchLog(l *repository.ResearchLogReadModel) domain.ResearchLogRestored {
	return domain.NewResearchLogRestored(domain.ResearchLogCreated{
		LogID: l.ID, SubjectID: l.SubjectID, SubjectType: l.SubjectType, Repository: l.Repository,
		SearchDescription: l.SearchDescription, Outcome: l.Outcome, Notes: l.Notes, SearchDate: l.SearchDate,
	})
}

func restoredProofSummary(s *repository.ProofSummaryReadModel) (domain.ProofSummaryRestored, error) {
	analyses, err := idListOf(s.AnalysisIDsJSON)
	if err != nil {
		return domain.ProofSummaryRestored{}, err
	}
	return domain.NewProofSummaryRestored(domain.ProofSummaryCreated{
		SummaryID: s.ID, FactType: s.FactType, SubjectID: s.SubjectID, FactID: s.FactID, Conclusion: s.Conclusion,
		Argument: s.Argument, AnalysisIDs: analyses, ResearchStatus: s.ResearchStatus,
	}), nil
}
