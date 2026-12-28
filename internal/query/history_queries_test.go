package query

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// mockEventStore implements repository.EventStore for testing.
type mockEventStore struct {
	readByStreamFunc      func(ctx context.Context, streamID uuid.UUID, branchID domain.BranchID, limit, offset int) (*repository.HistoryPage, error)
	lastReadByStreamScope domain.BranchID
	readGlobalByTimeFunc  func(ctx context.Context, fromTime, toTime time.Time, eventTypes []string, limit, offset int) (*repository.HistoryPage, error)
	lastGlobalQuery       repository.GlobalHistoryQuery
}

func (m *mockEventStore) Append(ctx context.Context, streamID uuid.UUID, streamType string, events []domain.Event, expectedVersion int64, scope repository.AppendScope) error {
	return nil
}

func (m *mockEventStore) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	return nil
}

func (m *mockEventStore) ReadStream(ctx context.Context, streamID uuid.UUID) ([]repository.StoredEvent, error) {
	return nil, nil
}

func (m *mockEventStore) ReadEvent(ctx context.Context, id uuid.UUID) (*repository.StoredEvent, error) {
	return nil, repository.ErrEventNotFound
}

func (m *mockEventStore) ReadAll(ctx context.Context, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	return nil, nil
}

func (m *mockEventStore) ReadBranch(ctx context.Context, branchID domain.BranchID, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	return nil, nil
}

func (m *mockEventStore) ReadBranchTypes(ctx context.Context, branchID domain.BranchID, filter repository.EventTypeFilter, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	return nil, nil
}

func (m *mockEventStore) GetStreamVersion(ctx context.Context, streamID uuid.UUID, branchID domain.BranchID) (int64, error) {
	return 0, nil
}

func (m *mockEventStore) ReadStreamsForBranch(ctx context.Context, streamIDs []uuid.UUID, branchID domain.BranchID, fromPosition int64, limit int) ([]repository.StoredEvent, error) {
	return nil, nil
}

func (m *mockEventStore) CountMainDrift(ctx context.Context, scopes []repository.DriftScope, excludeEventTypes []string, limit int) (map[domain.BranchID]repository.DriftCount, error) {
	return map[domain.BranchID]repository.DriftCount{}, nil
}

func (m *mockEventStore) ReadByStream(ctx context.Context, streamID uuid.UUID, branchID domain.BranchID, limit, offset int) (*repository.HistoryPage, error) {
	m.lastReadByStreamScope = branchID
	if m.readByStreamFunc != nil {
		return m.readByStreamFunc(ctx, streamID, branchID, limit, offset)
	}
	return &repository.HistoryPage{}, nil
}

func (m *mockEventStore) readGlobalByTime(ctx context.Context, fromTime, toTime time.Time, eventTypes []string, limit, offset int) (*repository.HistoryPage, error) {
	if m.readGlobalByTimeFunc != nil {
		return m.readGlobalByTimeFunc(ctx, fromTime, toTime, eventTypes, limit, offset)
	}
	return &repository.HistoryPage{}, nil
}

func (m *mockEventStore) ReadGlobalHistory(ctx context.Context, q repository.GlobalHistoryQuery) (*repository.HistoryPage, error) {
	m.lastGlobalQuery = q
	return m.readGlobalByTime(ctx, q.FromTime, q.ToTime, q.IncludeEventTypes, q.Limit, q.Offset)
}

// mockReadModelStore implements repository.ReadModelStore for testing.
type mockReadModelStore struct {
	getPersonFunc   func(ctx context.Context, id uuid.UUID) (*repository.PersonReadModel, error)
	getFamilyFunc   func(ctx context.Context, id uuid.UUID) (*repository.FamilyReadModel, error)
	getSourceFunc   func(ctx context.Context, id uuid.UUID) (*repository.SourceReadModel, error)
	getCitationFunc func(ctx context.Context, id uuid.UUID) (*repository.CitationReadModel, error)
}

func (m *mockReadModelStore) GetPerson(ctx context.Context, _ domain.BranchID, id uuid.UUID) (*repository.PersonReadModel, error) {
	if m.getPersonFunc != nil {
		return m.getPersonFunc(ctx, id)
	}
	return nil, repository.ErrStreamNotFound
}

func (m *mockReadModelStore) GetFamily(ctx context.Context, _ domain.BranchID, id uuid.UUID) (*repository.FamilyReadModel, error) {
	if m.getFamilyFunc != nil {
		return m.getFamilyFunc(ctx, id)
	}
	return nil, repository.ErrStreamNotFound
}

func (m *mockReadModelStore) GetSource(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.SourceReadModel, error) {
	if m.getSourceFunc != nil {
		return m.getSourceFunc(ctx, id)
	}
	return nil, repository.ErrStreamNotFound
}

func (m *mockReadModelStore) GetCitation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.CitationReadModel, error) {
	if m.getCitationFunc != nil {
		return m.getCitationFunc(ctx, id)
	}
	return nil, repository.ErrStreamNotFound
}

// The batched lookups delegate to the per-id funcs so every test that stubs a
// single-row getter also stubs its batch. ErrStreamNotFound means "absent".
func (m *mockReadModelStore) GetPersonsByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.PersonReadModel, error) {
	return mockBatch(ctx, branchID, ids, m.GetPerson)
}

func (m *mockReadModelStore) GetFamiliesByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.FamilyReadModel, error) {
	return mockBatch(ctx, branchID, ids, m.GetFamily)
}

func (m *mockReadModelStore) GetSourcesByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.SourceReadModel, error) {
	return mockBatch(ctx, branchID, ids, m.GetSource)
}

func (m *mockReadModelStore) GetCitationsByIDs(ctx context.Context, branchID domain.BranchID, ids []uuid.UUID) ([]repository.CitationReadModel, error) {
	return mockBatch(ctx, branchID, ids, m.GetCitation)
}

func mockBatch[T any](ctx context.Context, branchID domain.BranchID, ids []uuid.UUID, get func(context.Context, domain.BranchID, uuid.UUID) (*T, error)) ([]T, error) {
	var rows []T
	for _, id := range ids {
		row, err := get(ctx, branchID, id)
		if errors.Is(err, repository.ErrStreamNotFound) || (err == nil && row == nil) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, *row)
	}
	return rows, nil
}

// resolveName resolves one entity's display name through the batched path the
// production code uses.
func resolveName(t *testing.T, service *HistoryService, entityType string, id uuid.UUID, evt *repository.StoredEvent) string {
	t.Helper()
	refs := newEntityRefs()
	refs.addEvent(entityType, id, evt)
	names, err := service.resolveEntityNames(context.Background(), refs)
	require.NoError(t, err)
	return names.name(entityType, id, evt)
}

// extractChangesResolved describes evt as a batch of one, as
// transformStoredEvents does, and returns its entry's field changes.
func extractChangesResolved(t *testing.T, service *HistoryService, evt repository.StoredEvent) (map[string]FieldChange, error) {
	t.Helper()
	desc, err := service.describeEvents(context.Background(), domain.MainBranchID, []repository.StoredEvent{evt})
	if err != nil {
		return nil, err
	}
	return desc.entryChanges(&evt), nil
}

// Stub methods for other ReadModelStore methods
func (m *mockReadModelStore) ListPersons(ctx context.Context, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) SearchPersons(ctx context.Context, opts repository.SearchOptions) ([]repository.PersonReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) SavePerson(ctx context.Context, _ domain.BranchID, person *repository.PersonReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeletePerson(ctx context.Context, _ domain.BranchID, id uuid.UUID) error {
	return nil
}

// Person name stub methods
func (m *mockReadModelStore) SavePersonName(ctx context.Context, _ domain.BranchID, name *repository.PersonNameReadModel) error {
	return nil
}
func (m *mockReadModelStore) GetPersonName(ctx context.Context, _ domain.BranchID, nameID uuid.UUID) (*repository.PersonNameReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetPersonNames(ctx context.Context, _ domain.BranchID, personID uuid.UUID) ([]repository.PersonNameReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListPersonNames(ctx context.Context, _ domain.BranchID) (map[uuid.UUID][]repository.PersonNameReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) DeletePersonName(ctx context.Context, _ domain.BranchID, nameID uuid.UUID) error {
	return nil
}
func (m *mockReadModelStore) ReplacePersonExternalIDs(ctx context.Context, _ domain.BranchID, personID uuid.UUID, ids []repository.PersonExternalIDReadModel) error {
	return nil
}
func (m *mockReadModelStore) GetPersonExternalIDs(ctx context.Context, _ domain.BranchID, personID uuid.UUID) ([]repository.PersonExternalIDReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ReplaceFamilyExternalIDs(ctx context.Context, _ domain.BranchID, familyID uuid.UUID, ids []repository.FamilyExternalIDReadModel) error {
	return nil
}
func (m *mockReadModelStore) GetFamilyExternalIDs(ctx context.Context, _ domain.BranchID, familyID uuid.UUID) ([]repository.FamilyExternalIDReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ReplaceSourceExternalIDs(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID, ids []repository.SourceExternalIDReadModel) error {
	return nil
}
func (m *mockReadModelStore) GetSourceExternalIDs(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID) ([]repository.SourceExternalIDReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ReplaceCitationExternalIDs(ctx context.Context, branchID domain.BranchID, citationID uuid.UUID, ids []repository.CitationExternalIDReadModel) error {
	return nil
}
func (m *mockReadModelStore) GetCitationExternalIDs(ctx context.Context, branchID domain.BranchID, citationID uuid.UUID) ([]repository.CitationExternalIDReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ReplaceRepositoryExternalIDs(ctx context.Context, repositoryID uuid.UUID, ids []repository.RepositoryExternalIDReadModel) error {
	return nil
}
func (m *mockReadModelStore) GetRepositoryExternalIDs(ctx context.Context, repositoryID uuid.UUID) ([]repository.RepositoryExternalIDReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListPersonExternalIDs(ctx context.Context, _ domain.BranchID) (map[uuid.UUID][]repository.PersonExternalIDReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListFamilyExternalIDs(ctx context.Context, _ domain.BranchID) (map[uuid.UUID][]repository.FamilyExternalIDReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListSourceExternalIDs(ctx context.Context, _ domain.BranchID) (map[uuid.UUID][]repository.SourceExternalIDReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListCitationExternalIDs(ctx context.Context, _ domain.BranchID) (map[uuid.UUID][]repository.CitationExternalIDReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListRepositoryExternalIDs(ctx context.Context) (map[uuid.UUID][]repository.RepositoryExternalIDReadModel, error) {
	return nil, nil
}

func (m *mockReadModelStore) ListFamilies(ctx context.Context, opts repository.ListOptions) ([]repository.FamilyReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) GetFamiliesForPerson(ctx context.Context, _ domain.BranchID, personID uuid.UUID) ([]repository.FamilyReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveFamily(ctx context.Context, _ domain.BranchID, family *repository.FamilyReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteFamily(ctx context.Context, _ domain.BranchID, id uuid.UUID) error {
	return nil
}
func (m *mockReadModelStore) GetFamilyChildren(ctx context.Context, _ domain.BranchID, familyID uuid.UUID) ([]repository.FamilyChildReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListAllFamilyChildren(ctx context.Context, _ domain.BranchID) ([]repository.FamilyChildReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetChildrenOfFamily(ctx context.Context, _ domain.BranchID, familyID uuid.UUID) ([]repository.PersonReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetChildFamilies(ctx context.Context, _ domain.BranchID, personID uuid.UUID) ([]repository.FamilyReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetChildFamily(ctx context.Context, _ domain.BranchID, personID uuid.UUID) (*repository.FamilyReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetChildFamiliesByPersonIDs(ctx context.Context, _ domain.BranchID, personIDs []uuid.UUID) (map[uuid.UUID]repository.FamilyReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveFamilyChild(ctx context.Context, _ domain.BranchID, child *repository.FamilyChildReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteFamilyChild(ctx context.Context, _ domain.BranchID, familyID, personID uuid.UUID) error {
	return nil
}
func (m *mockReadModelStore) GetPedigreeEdge(ctx context.Context, _ domain.BranchID, personID uuid.UUID) (*repository.PedigreeEdge, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetPedigreeEdgesByPersonIDs(ctx context.Context, _ domain.BranchID, personIDs []uuid.UUID) ([]repository.PedigreeEdge, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetFamiliesForPersons(ctx context.Context, _ domain.BranchID, personIDs []uuid.UUID) ([]repository.FamilyReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetFamilyChildrenByFamilyIDs(ctx context.Context, _ domain.BranchID, familyIDs []uuid.UUID) ([]repository.FamilyChildReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SavePedigreeEdge(ctx context.Context, _ domain.BranchID, edge *repository.PedigreeEdge) error {
	return nil
}
func (m *mockReadModelStore) DeletePedigreeEdge(ctx context.Context, _ domain.BranchID, personID uuid.UUID) error {
	return nil
}
func (m *mockReadModelStore) PurgeBranch(ctx context.Context, branchID domain.BranchID) error {
	return nil
}
func (m *mockReadModelStore) ListSources(ctx context.Context, opts repository.ListOptions) ([]repository.SourceReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) SearchSources(ctx context.Context, branchID domain.BranchID, query string, limit int) ([]repository.SourceReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveSource(ctx context.Context, branchID domain.BranchID, source *repository.SourceReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteSource(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	return nil
}
func (m *mockReadModelStore) ListCitations(ctx context.Context, opts repository.ListOptions) ([]repository.CitationReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) GetCitationsForSource(ctx context.Context, branchID domain.BranchID, sourceID uuid.UUID) ([]repository.CitationReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) CountCitationsBySource(ctx context.Context, branchID domain.BranchID, sourceIDs []uuid.UUID) (map[uuid.UUID]int, error) {
	return map[uuid.UUID]int{}, nil
}
func (m *mockReadModelStore) GetCitationsForSources(ctx context.Context, branchID domain.BranchID, sourceIDs []uuid.UUID) ([]repository.CitationReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetCitationsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.CitationReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetCitationsForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, factOwnerID uuid.UUID) ([]repository.CitationReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetCitationsForFactInstance(ctx context.Context, branchID domain.BranchID, factType domain.FactType, factOwnerID, factID uuid.UUID) ([]repository.CitationReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveCitation(ctx context.Context, branchID domain.BranchID, citation *repository.CitationReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteCitation(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	return nil
}

// Media stub methods
func (m *mockReadModelStore) GetMedia(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetMediaWithData(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetMediaThumbnail(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (repository.MediaContent, error) {
	return repository.MediaContent{}, nil
}
func (m *mockReadModelStore) ListMediaForEntity(ctx context.Context, entityType string, entityID uuid.UUID, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) ListMediaInGroup(ctx context.Context, branchID domain.BranchID, groupID uuid.UUID) ([]repository.MediaReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListProfilePhotos(ctx context.Context, branchID domain.BranchID, personIDs []uuid.UUID) ([]repository.MediaReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListAllMedia(ctx context.Context, branchID domain.BranchID) ([]repository.MediaReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListMediaAwaitingFile(ctx context.Context, opts repository.ListOptions) ([]repository.MediaReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) SaveMedia(ctx context.Context, branchID domain.BranchID, media *repository.MediaReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteMedia(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	return nil
}

func (m *mockReadModelStore) GetMediaTag(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaTagReadModel, error) {
	return nil, nil
}

func (m *mockReadModelStore) ListMediaTagsForMedia(ctx context.Context, branchID domain.BranchID, mediaID uuid.UUID) ([]repository.MediaTagReadModel, error) {
	return nil, nil
}

func (m *mockReadModelStore) ListMediaTagsForPerson(ctx context.Context, branchID domain.BranchID, personID uuid.UUID) ([]repository.MediaTagReadModel, error) {
	return nil, nil
}

func (m *mockReadModelStore) SaveMediaTag(ctx context.Context, branchID domain.BranchID, tag *repository.MediaTagReadModel) error {
	return nil
}

func (m *mockReadModelStore) DeleteMediaTag(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	return nil
}

// Event stub methods
func (m *mockReadModelStore) GetEvent(ctx context.Context, _ domain.BranchID, id uuid.UUID) (*repository.EventReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListEvents(ctx context.Context, opts repository.ListOptions) ([]repository.EventReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) ListEventsForPerson(ctx context.Context, _ domain.BranchID, personID uuid.UUID) ([]repository.EventReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListEventsForFamily(ctx context.Context, _ domain.BranchID, familyID uuid.UUID) ([]repository.EventReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveEvent(ctx context.Context, _ domain.BranchID, event *repository.EventReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteEvent(ctx context.Context, _ domain.BranchID, id uuid.UUID) error {
	return nil
}

// Attribute stub methods
func (m *mockReadModelStore) GetAttribute(ctx context.Context, _ domain.BranchID, id uuid.UUID) (*repository.AttributeReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListAttributes(ctx context.Context, opts repository.ListOptions) ([]repository.AttributeReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) ListAttributesForPerson(ctx context.Context, _ domain.BranchID, personID uuid.UUID) ([]repository.AttributeReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveAttribute(ctx context.Context, _ domain.BranchID, attribute *repository.AttributeReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteAttribute(ctx context.Context, _ domain.BranchID, id uuid.UUID) error {
	return nil
}

// Browse stub methods
func (m *mockReadModelStore) GetSurnameIndex(ctx context.Context, branchID domain.BranchID, _ repository.Privacy) ([]repository.SurnameEntry, []repository.LetterCount, error) {
	return nil, nil, nil
}
func (m *mockReadModelStore) GetSurnamesByLetter(ctx context.Context, branchID domain.BranchID, letter string, _ repository.Privacy) ([]repository.SurnameEntry, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetPersonsBySurname(ctx context.Context, surname string, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) GetPlaceHierarchy(ctx context.Context, branchID domain.BranchID, parent uuid.UUID, _ repository.Privacy) (*repository.PlaceLevel, error) {
	return &repository.PlaceLevel{}, nil
}
func (m *mockReadModelStore) GetPersonsByPlace(ctx context.Context, place uuid.UUID, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) GetCemeteryIndex(ctx context.Context, _ domain.BranchID, _ repository.Privacy) ([]repository.CemeteryEntry, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetPersonsByCemetery(ctx context.Context, place string, opts repository.ListOptions) ([]repository.PersonReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) ListPlaces(ctx context.Context, _ domain.BranchID, _ repository.Privacy) ([]repository.PlaceReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListUnmappedPlaces(ctx context.Context, _ domain.BranchID, _ repository.Privacy) ([]repository.UnmappedPlace, error) {
	return nil, nil
}
func (m *mockReadModelStore) SavePlaceFacts(ctx context.Context, _ *repository.PlaceFactsReadModel) error {
	return nil
}
func (m *mockReadModelStore) GetPlaceFacts(ctx context.Context, _ uuid.UUID) (*repository.PlaceFactsReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListPlaceFacts(ctx context.Context, _ domain.BranchID) ([]repository.PlaceFactsReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListPlaceAliases(ctx context.Context) ([]repository.PlaceAliasReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ReplacePlaceAliases(ctx context.Context, _ []repository.PlaceAliasReadModel) error {
	return nil
}
func (m *mockReadModelStore) ListGedcomSchemaTags(ctx context.Context) (map[string]string, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveGedcomSchemaTags(ctx context.Context, _ map[string]string) error {
	return nil
}
func (m *mockReadModelStore) ListPlaceDismissals(ctx context.Context) ([]repository.PlaceDismissalReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SavePlaceDismissal(ctx context.Context, _ repository.PlaceDismissalReadModel) error {
	return nil
}
func (m *mockReadModelStore) ReplacePlaceForms(ctx context.Context, _ uuid.UUID, _ []repository.PlaceFormReadModel) error {
	return nil
}
func (m *mockReadModelStore) ListPlaceForms(ctx context.Context) (map[uuid.UUID][]repository.PlaceFormReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ReplacePlaceExternalIDs(ctx context.Context, _ uuid.UUID, _ []repository.PlaceExternalIDReadModel) error {
	return nil
}
func (m *mockReadModelStore) ListPlaceExternalIDs(ctx context.Context) (map[uuid.UUID][]repository.PlaceExternalIDReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetMapLocations(ctx context.Context, branchID domain.BranchID, _ repository.Privacy) ([]repository.MapLocation, error) {
	return nil, nil
}

// Brick wall stub methods
func (m *mockReadModelStore) GetBrickWalls(ctx context.Context, includeResolved bool, _ repository.Privacy) ([]repository.BrickWallEntry, error) {
	return nil, nil
}

func (m *mockReadModelStore) ResetReadModel(ctx context.Context) error { return nil }
func (m *mockReadModelStore) SaveRebuildState(ctx context.Context, state []byte) error {
	return nil
}
func (m *mockReadModelStore) GetRebuildState(ctx context.Context) ([]byte, error) { return nil, nil }
func (m *mockReadModelStore) ClearRebuildState(ctx context.Context) error         { return nil }
func (m *mockReadModelStore) GetSchemaVersion(ctx context.Context) (int, error)   { return 0, nil }
func (m *mockReadModelStore) SetSchemaVersion(ctx context.Context, v int) error   { return nil }
func (m *mockReadModelStore) RecordProjectionFailure(ctx context.Context, f repository.ProjectionFailure) error {
	return nil
}
func (m *mockReadModelStore) ListProjectionFailures(ctx context.Context, limit int) ([]repository.ProjectionFailure, error) {
	return nil, nil
}

// Note stub methods
func (m *mockReadModelStore) GetNote(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.NoteReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListNotes(ctx context.Context, opts repository.ListOptions) ([]repository.NoteReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) SaveNote(ctx context.Context, branchID domain.BranchID, note *repository.NoteReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteNote(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	return nil
}

// Submitter stub methods
func (m *mockReadModelStore) GetSubmitter(ctx context.Context, id uuid.UUID) (*repository.SubmitterReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListSubmitters(ctx context.Context, opts repository.ListOptions) ([]repository.SubmitterReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) SaveSubmitter(ctx context.Context, submitter *repository.SubmitterReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteSubmitter(ctx context.Context, id uuid.UUID) error {
	return nil
}

// Repository stub methods
func (m *mockReadModelStore) GetRepository(ctx context.Context, id uuid.UUID) (*repository.RepositoryReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListRepositories(ctx context.Context, opts repository.ListOptions) ([]repository.RepositoryReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) SaveRepository(ctx context.Context, repo *repository.RepositoryReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteRepository(ctx context.Context, id uuid.UUID) error {
	return nil
}

func (m *mockReadModelStore) GetHistoricalEvent(ctx context.Context, id uuid.UUID) (*repository.HistoricalEventReadModel, error) {
	return nil, nil
}

func (m *mockReadModelStore) ListHistoricalEvents(ctx context.Context) ([]repository.HistoricalEventReadModel, error) {
	return nil, nil
}

func (m *mockReadModelStore) SaveHistoricalEvent(ctx context.Context, event *repository.HistoricalEventReadModel) error {
	return nil
}

func (m *mockReadModelStore) DeleteHistoricalEvent(ctx context.Context, id uuid.UUID) error {
	return nil
}

func (m *mockReadModelStore) ListHiddenHistoricalEvents(ctx context.Context) ([]string, error) {
	return nil, nil
}

func (m *mockReadModelStore) SetHistoricalEventHidden(ctx context.Context, id string, hidden bool) error {
	return nil
}

// Association stub methods
func (m *mockReadModelStore) GetAssociation(ctx context.Context, _ domain.BranchID, id uuid.UUID) (*repository.AssociationReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListAssociations(ctx context.Context, opts repository.ListOptions) ([]repository.AssociationReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) ListAssociationsForPerson(ctx context.Context, _ domain.BranchID, personID uuid.UUID) ([]repository.AssociationReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListAssociationsForFamily(ctx context.Context, _ domain.BranchID, familyID uuid.UUID) ([]repository.AssociationReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveAssociation(ctx context.Context, _ domain.BranchID, association *repository.AssociationReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteAssociation(ctx context.Context, _ domain.BranchID, id uuid.UUID) error {
	return nil
}

// LDS Ordinance stub methods
func (m *mockReadModelStore) GetLDSOrdinance(ctx context.Context, id uuid.UUID) (*repository.LDSOrdinanceReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListLDSOrdinances(ctx context.Context, opts repository.ListOptions) ([]repository.LDSOrdinanceReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) ListLDSOrdinancesForPerson(ctx context.Context, personID uuid.UUID) ([]repository.LDSOrdinanceReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListLDSOrdinancesForFamily(ctx context.Context, familyID uuid.UUID) ([]repository.LDSOrdinanceReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveLDSOrdinance(ctx context.Context, ordinance *repository.LDSOrdinanceReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteLDSOrdinance(ctx context.Context, id uuid.UUID) error {
	return nil
}

// Evidence analysis stub methods
func (m *mockReadModelStore) GetEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.EvidenceAnalysisReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListEvidenceAnalyses(ctx context.Context, opts repository.ListOptions) ([]repository.EvidenceAnalysisReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) GetAnalysesForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, subjectID uuid.UUID) ([]repository.EvidenceAnalysisReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetAnalysesBySubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.EvidenceAnalysisReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, analysis *repository.EvidenceAnalysisReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteEvidenceAnalysis(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	return nil
}

// Evidence conflict stub methods
func (m *mockReadModelStore) GetEvidenceConflict(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.EvidenceConflictReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListEvidenceConflicts(ctx context.Context, opts repository.ListOptions) ([]repository.EvidenceConflictReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) GetConflictsForSubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.EvidenceConflictReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListUnresolvedConflicts(ctx context.Context, branchID domain.BranchID) ([]repository.EvidenceConflictReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveEvidenceConflict(ctx context.Context, branchID domain.BranchID, conflict *repository.EvidenceConflictReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteEvidenceConflict(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	return nil
}

// Research log stub methods
func (m *mockReadModelStore) GetResearchLog(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.ResearchLogReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListResearchLogs(ctx context.Context, opts repository.ListOptions) ([]repository.ResearchLogReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) GetResearchLogsForSubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.ResearchLogReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveResearchLog(ctx context.Context, branchID domain.BranchID, log *repository.ResearchLogReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteResearchLog(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	return nil
}

// Duplicate dismissal stub methods
func (m *mockReadModelStore) GetDuplicateDismissal(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.DuplicateDismissalReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListDuplicateDismissals(ctx context.Context, opts repository.ListOptions) ([]repository.DuplicateDismissalReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) SaveDuplicateDismissal(ctx context.Context, branchID domain.BranchID, d *repository.DuplicateDismissalReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteDuplicateDismissal(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	return nil
}

// Proof summary stub methods
func (m *mockReadModelStore) GetProofSummary(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.ProofSummaryReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) ListProofSummaries(ctx context.Context, opts repository.ListOptions) ([]repository.ProofSummaryReadModel, int, error) {
	return nil, 0, nil
}
func (m *mockReadModelStore) GetProofSummariesForFact(ctx context.Context, branchID domain.BranchID, factType domain.FactType, subjectID uuid.UUID) ([]repository.ProofSummaryReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) GetProofSummariesBySubject(ctx context.Context, branchID domain.BranchID, subjectID uuid.UUID) ([]repository.ProofSummaryReadModel, error) {
	return nil, nil
}
func (m *mockReadModelStore) SaveProofSummary(ctx context.Context, branchID domain.BranchID, summary *repository.ProofSummaryReadModel) error {
	return nil
}
func (m *mockReadModelStore) DeleteProofSummary(ctx context.Context, branchID domain.BranchID, id uuid.UUID) error {
	return nil
}

func TestNewHistoryService(t *testing.T) {
	eventStore := &mockEventStore{}
	readStore := &mockReadModelStore{}

	service := NewHistoryService(eventStore, readStore)

	assert.NotNil(t, service)
	assert.Equal(t, eventStore, service.eventStore)
	assert.Equal(t, readStore, service.readStore)
}

func TestGetEntityHistory(t *testing.T) {
	personID := uuid.New()
	now := time.Now().UTC()

	personCreatedEvent := domain.NewPersonCreated(&domain.Person{
		ID:        personID,
		GivenName: "John",
		Surname:   "Smith",
	})
	createdData, _ := json.Marshal(personCreatedEvent)

	tests := []struct {
		name           string
		entityType     string
		entityID       uuid.UUID
		limit          int
		offset         int
		mockEvents     []repository.StoredEvent
		mockTotalCount int
		mockHasMore    bool
		mockPerson     *repository.PersonReadModel
		wantEntries    int
		wantEntityType string
		wantAction     string
		wantName       string
	}{
		{
			name:       "person creation event",
			entityType: "person",
			entityID:   personID,
			limit:      20,
			offset:     0,
			mockEvents: []repository.StoredEvent{
				{
					ID:         uuid.New(),
					StreamID:   personID,
					StreamType: "person",
					EventType:  "PersonCreated",
					Data:       createdData,
					Version:    1,
					Position:   1,
					Timestamp:  now,
				},
			},
			mockTotalCount: 1,
			mockHasMore:    false,
			mockPerson: &repository.PersonReadModel{
				ID:       personID,
				FullName: "John Smith",
			},
			wantEntries:    1,
			wantEntityType: "person",
			wantAction:     "created",
			wantName:       "John Smith",
		},
		{
			name:           "empty history",
			entityType:     "person",
			entityID:       personID,
			limit:          20,
			offset:         0,
			mockEvents:     []repository.StoredEvent{},
			mockTotalCount: 0,
			mockHasMore:    false,
			wantEntries:    0,
		},
		{
			name:       "default limit",
			entityType: "person",
			entityID:   personID,
			limit:      0, // Should default to 20
			offset:     0,
			mockEvents: []repository.StoredEvent{
				{
					ID:         uuid.New(),
					StreamID:   personID,
					StreamType: "person",
					EventType:  "PersonCreated",
					Data:       createdData,
					Version:    1,
					Position:   1,
					Timestamp:  now,
				},
			},
			mockTotalCount: 1,
			mockHasMore:    false,
			mockPerson: &repository.PersonReadModel{
				ID:       personID,
				FullName: "John Smith",
			},
			wantEntries:    1,
			wantEntityType: "person",
			wantAction:     "created",
			wantName:       "John Smith",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eventStore := &mockEventStore{
				readByStreamFunc: func(ctx context.Context, streamID uuid.UUID, branchID domain.BranchID, limit, offset int) (*repository.HistoryPage, error) {
					assert.Equal(t, tt.entityID, streamID)
					return &repository.HistoryPage{
						Events:     tt.mockEvents,
						TotalCount: tt.mockTotalCount,
						HasMore:    tt.mockHasMore,
					}, nil
				},
			}

			readStore := &mockReadModelStore{
				getPersonFunc: func(ctx context.Context, id uuid.UUID) (*repository.PersonReadModel, error) {
					if tt.mockPerson != nil && id == tt.entityID {
						return tt.mockPerson, nil
					}
					return nil, repository.ErrStreamNotFound
				},
			}

			service := NewHistoryService(eventStore, readStore)
			result, err := service.GetEntityHistory(context.Background(), tt.entityType, tt.entityID, tt.limit, tt.offset)

			require.NoError(t, err)
			assert.Equal(t, tt.wantEntries, len(result.Entries))
			assert.Equal(t, tt.mockTotalCount, result.TotalCount)
			assert.Equal(t, tt.mockHasMore, result.HasMore)

			if tt.wantEntries > 0 {
				entry := result.Entries[0]
				assert.Equal(t, tt.wantEntityType, entry.EntityType)
				assert.Equal(t, tt.wantAction, entry.Action)
				assert.Equal(t, tt.wantName, entry.EntityName)
			}
		})
	}
}

func TestGetGlobalHistory(t *testing.T) {
	fromTime := time.Now().Add(-24 * time.Hour).UTC()
	toTime := time.Now().UTC()
	personID := uuid.New()

	personCreatedEvent := domain.NewPersonCreated(&domain.Person{
		ID:        personID,
		GivenName: "John",
		Surname:   "Smith",
	})
	createdData, _ := json.Marshal(personCreatedEvent)

	tests := []struct {
		name           string
		input          GetGlobalHistoryInput
		mockEvents     []repository.StoredEvent
		mockTotalCount int
		mockHasMore    bool
		mockPerson     *repository.PersonReadModel
		wantEntries    int
		wantEntityType string
	}{
		{
			name: "global history with time range",
			input: GetGlobalHistoryInput{
				FromTime:   fromTime,
				ToTime:     toTime,
				EventTypes: []string{"PersonCreated"},
				Limit:      20,
				Offset:     0,
			},
			mockEvents: []repository.StoredEvent{
				{
					ID:         uuid.New(),
					StreamID:   personID,
					StreamType: "person",
					EventType:  "PersonCreated",
					Data:       createdData,
					Version:    1,
					Position:   1,
					Timestamp:  fromTime.Add(1 * time.Hour),
				},
			},
			mockTotalCount: 1,
			mockHasMore:    false,
			mockPerson: &repository.PersonReadModel{
				ID:       personID,
				FullName: "John Smith",
			},
			wantEntries:    1,
			wantEntityType: "person",
		},
		{
			name: "default limit",
			input: GetGlobalHistoryInput{
				FromTime:   fromTime,
				ToTime:     toTime,
				EventTypes: nil,
				Limit:      0, // Should default to 20
				Offset:     0,
			},
			mockEvents:     []repository.StoredEvent{},
			mockTotalCount: 0,
			mockHasMore:    false,
			wantEntries:    0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eventStore := &mockEventStore{
				readGlobalByTimeFunc: func(ctx context.Context, fromTime, toTime time.Time, eventTypes []string, limit, offset int) (*repository.HistoryPage, error) {
					return &repository.HistoryPage{
						Events:     tt.mockEvents,
						TotalCount: tt.mockTotalCount,
						HasMore:    tt.mockHasMore,
					}, nil
				},
			}

			readStore := &mockReadModelStore{
				getPersonFunc: func(ctx context.Context, id uuid.UUID) (*repository.PersonReadModel, error) {
					if tt.mockPerson != nil && id == personID {
						return tt.mockPerson, nil
					}
					return nil, repository.ErrStreamNotFound
				},
			}

			service := NewHistoryService(eventStore, readStore)
			result, err := service.GetGlobalHistory(context.Background(), tt.input)

			require.NoError(t, err)
			assert.Equal(t, tt.wantEntries, len(result.Entries))
			assert.Equal(t, tt.mockTotalCount, result.TotalCount)
			assert.Equal(t, tt.mockHasMore, result.HasMore)

			if tt.wantEntries > 0 {
				entry := result.Entries[0]
				assert.Equal(t, tt.wantEntityType, entry.EntityType)
			}
		})
	}
}

func TestClassifyHistoryEvent(t *testing.T) {
	tests := []struct {
		eventType      string
		wantEntityType string
		wantAction     string
		wantExcluded   bool
	}{
		{"PersonCreated", "person", "created", false},
		{"PersonUpdated", "person", "updated", false},
		{"PersonDeleted", "person", "deleted", false},
		{"FamilyCreated", "family", "created", false},
		{"ChildLinkedToFamily", "family", "updated", false},
		{"ChildUnlinkedFromFamily", "family", "updated", false},
		{"CitationDeleted", "citation", "deleted", false},
		{"NameAdded", "person", "updated", false},
		{"PersonMerged", "person", "merged", false},
		{"LifeEventCreated", "life_event", "created", false},
		{"EvidenceConflictDetected", "evidence_conflict", "created", false},
		{"EvidenceConflictResolved", "evidence_conflict", "updated", false},
		{"GedcomImported", "", "", true},
		{"SnapshotCreated", "", "", true},
		{"SnapshotDeleted", "", "", true},
		{"BranchCreated", "branch", "created", false},
		{"BranchMerged", "branch", "merged", false},
		{"BranchDeleted", "branch", "deleted", false},
		{"BranchMergeResumed", "", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.eventType, func(t *testing.T) {
			class, ok := classifyHistoryEvent(tt.eventType)
			require.True(t, ok)
			assert.Equal(t, tt.wantExcluded, class.Excluded())
			assert.Equal(t, tt.wantEntityType, class.EntityType)
			assert.Equal(t, tt.wantAction, class.Action)
		})
	}

	_, ok := classifyHistoryEvent("UnknownEvent")
	assert.False(t, ok, "an unlisted type is reported as unknown to the caller, never mapped")
}

func TestExtractChanges(t *testing.T) {
	service := NewHistoryService(&mockEventStore{}, &mockReadModelStore{})

	tests := []struct {
		name        string
		event       repository.StoredEvent
		wantChanges bool
		wantFields  []string
	}{
		{
			name: "person updated event",
			event: repository.StoredEvent{
				EventType: "PersonUpdated",
				Data: mustMarshal(domain.PersonUpdated{
					PersonID: uuid.New(),
					Changes: map[string]any{
						"given_name": "Jane",
						"surname":    "Doe",
					},
				}),
			},
			wantChanges: true,
			wantFields:  []string{"given_name", "surname"},
		},
		{
			name: "family updated event",
			event: repository.StoredEvent{
				EventType: "FamilyUpdated",
				Data: mustMarshal(domain.FamilyUpdated{
					FamilyID: uuid.New(),
					Changes: map[string]any{
						"marriage_place": "New York",
					},
				}),
			},
			wantChanges: true,
			wantFields:  []string{"marriage_place"},
		},
		{
			name: "creation event has no changes",
			event: repository.StoredEvent{
				EventType: "PersonCreated",
				Data: mustMarshal(domain.PersonCreated{
					PersonID:  uuid.New(),
					GivenName: "John",
					Surname:   "Smith",
				}),
			},
			wantChanges: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			changes, err := extractChangesResolved(t, service, tt.event)
			require.NoError(t, err)

			if tt.wantChanges {
				assert.NotNil(t, changes)
				assert.Equal(t, len(tt.wantFields), len(changes))
				for _, field := range tt.wantFields {
					assert.Contains(t, changes, field)
				}
			} else {
				assert.Nil(t, changes)
			}
		})
	}
}

func TestGetEntityName(t *testing.T) {
	personID := uuid.New()
	familyID := uuid.New()
	sourceID := uuid.New()
	citationID := uuid.New()

	readStore := &mockReadModelStore{
		getPersonFunc: func(ctx context.Context, id uuid.UUID) (*repository.PersonReadModel, error) {
			if id == personID {
				return &repository.PersonReadModel{
					ID:       personID,
					FullName: "John Smith",
				}, nil
			}
			return nil, repository.ErrStreamNotFound
		},
		getFamilyFunc: func(ctx context.Context, id uuid.UUID) (*repository.FamilyReadModel, error) {
			if id == familyID {
				return &repository.FamilyReadModel{
					ID:                familyID,
					Partner1GivenName: "John",
					Partner1Surname:   "Smith",
					Partner2GivenName: "Jane",
					Partner2Surname:   "Doe",
				}, nil
			}
			return nil, repository.ErrStreamNotFound
		},
		getSourceFunc: func(ctx context.Context, id uuid.UUID) (*repository.SourceReadModel, error) {
			if id == sourceID {
				return &repository.SourceReadModel{
					ID:    sourceID,
					Title: "1900 Census",
				}, nil
			}
			return nil, repository.ErrStreamNotFound
		},
		getCitationFunc: func(ctx context.Context, id uuid.UUID) (*repository.CitationReadModel, error) {
			if id == citationID {
				return &repository.CitationReadModel{
					ID:          citationID,
					SourceTitle: "1900 Census",
					FactType:    domain.FactPersonBirth,
				}, nil
			}
			return nil, repository.ErrStreamNotFound
		},
	}

	service := NewHistoryService(&mockEventStore{}, readStore)

	tests := []struct {
		name       string
		entityType string
		entityID   uuid.UUID
		event      *repository.StoredEvent
		wantName   string
	}{
		{
			name:       "person from read model",
			entityType: "person",
			entityID:   personID,
			event:      &repository.StoredEvent{EventType: "PersonCreated"},
			wantName:   "John Smith",
		},
		{
			name:       "family from read model",
			entityType: "family",
			entityID:   familyID,
			event:      &repository.StoredEvent{EventType: "FamilyCreated"},
			wantName:   "John Smith & Jane Doe",
		},
		{
			name:       "source from read model",
			entityType: "source",
			entityID:   sourceID,
			event:      &repository.StoredEvent{EventType: "SourceCreated"},
			wantName:   "1900 Census",
		},
		{
			name:       "citation from read model",
			entityType: "citation",
			entityID:   citationID,
			event:      &repository.StoredEvent{EventType: "CitationCreated"},
			wantName:   "1900 Census (Birth)",
		},
		{
			name:       "unknown entity type",
			entityType: "unknown",
			entityID:   uuid.New(),
			event:      &repository.StoredEvent{EventType: "UnknownEvent"},
			wantName:   "", // Will be the UUID string
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name := resolveName(t, service, tt.entityType, tt.entityID, tt.event)
			if tt.wantName != "" {
				assert.Equal(t, tt.wantName, name)
			} else {
				// For unknown types, we expect the UUID
				assert.Equal(t, tt.entityID.String(), name)
			}
		})
	}
}

func TestGetPersonNameFallback(t *testing.T) {
	personID := uuid.New()
	deletedPersonID := uuid.New()

	readStore := &mockReadModelStore{
		getPersonFunc: func(ctx context.Context, id uuid.UUID) (*repository.PersonReadModel, error) {
			// Person exists in read model
			if id == personID {
				return &repository.PersonReadModel{
					ID:       personID,
					FullName: "John Smith",
				}, nil
			}
			// Deleted person not in read model
			return nil, repository.ErrStreamNotFound
		},
	}

	service := NewHistoryService(&mockEventStore{}, readStore)

	t.Run("person found in read model", func(t *testing.T) {
		evt := &repository.StoredEvent{
			EventType: "PersonCreated",
		}
		name := resolveName(t, service, "person", personID, evt)
		assert.Equal(t, "John Smith", name)
	})

	t.Run("person deleted, extract from creation event", func(t *testing.T) {
		evt := &repository.StoredEvent{
			EventType: "PersonCreated",
			Data: mustMarshal(domain.PersonCreated{
				PersonID:  deletedPersonID,
				GivenName: "Jane",
				Surname:   "Doe",
			}),
		}
		name := resolveName(t, service, "person", deletedPersonID, evt)
		assert.Equal(t, "Jane Doe", name)
	})

	t.Run("person deleted, no creation event data", func(t *testing.T) {
		evt := &repository.StoredEvent{
			EventType: "PersonDeleted",
		}
		name := resolveName(t, service, "person", deletedPersonID, evt)
		assert.Equal(t, deletedPersonID.String(), name)
	})
}

func TestGetFamilyNameVariations(t *testing.T) {
	familyID := uuid.New()

	tests := []struct {
		name     string
		family   *repository.FamilyReadModel
		wantName string
	}{
		{
			name: "both partners",
			family: &repository.FamilyReadModel{
				ID:                familyID,
				Partner1GivenName: "John",
				Partner1Surname:   "Smith",
				Partner2GivenName: "Jane",
				Partner2Surname:   "Doe",
			},
			wantName: "John Smith & Jane Doe",
		},
		{
			name: "partner1 only",
			family: &repository.FamilyReadModel{
				ID:                familyID,
				Partner1GivenName: "John",
				Partner1Surname:   "Smith",
			},
			wantName: "John Smith",
		},
		{
			name: "partner2 only",
			family: &repository.FamilyReadModel{
				ID:                familyID,
				Partner2GivenName: "Jane",
				Partner2Surname:   "Doe",
			},
			wantName: "Jane Doe",
		},
		{
			name: "no partners (deleted)",
			family: &repository.FamilyReadModel{
				ID: familyID,
			},
			wantName: familyID.String(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			readStore := &mockReadModelStore{
				getFamilyFunc: func(ctx context.Context, id uuid.UUID) (*repository.FamilyReadModel, error) {
					if id == familyID {
						return tt.family, nil
					}
					return nil, repository.ErrStreamNotFound
				},
			}

			service := NewHistoryService(&mockEventStore{}, readStore)
			evt := &repository.StoredEvent{EventType: "FamilyCreated"}
			name := resolveName(t, service, "family", familyID, evt)
			assert.Equal(t, tt.wantName, name)
		})
	}
}

func TestGetSourceNameFallback(t *testing.T) {
	sourceID := uuid.New()
	deletedSourceID := uuid.New()

	readStore := &mockReadModelStore{
		getSourceFunc: func(ctx context.Context, id uuid.UUID) (*repository.SourceReadModel, error) {
			// Source exists in read model
			if id == sourceID {
				return &repository.SourceReadModel{
					ID:    sourceID,
					Title: "1900 Census",
				}, nil
			}
			// Deleted source not in read model
			return nil, repository.ErrStreamNotFound
		},
	}

	service := NewHistoryService(&mockEventStore{}, readStore)

	t.Run("source found in read model", func(t *testing.T) {
		evt := &repository.StoredEvent{
			EventType: "SourceCreated",
		}
		name := resolveName(t, service, "source", sourceID, evt)
		assert.Equal(t, "1900 Census", name)
	})

	t.Run("source deleted, extract from creation event", func(t *testing.T) {
		evt := &repository.StoredEvent{
			EventType: "SourceCreated",
			Data: mustMarshal(domain.SourceCreated{
				SourceID: deletedSourceID,
				Title:    "1920 Census",
			}),
		}
		name := resolveName(t, service, "source", deletedSourceID, evt)
		assert.Equal(t, "1920 Census", name)
	})

	t.Run("source deleted, no creation event data", func(t *testing.T) {
		evt := &repository.StoredEvent{
			EventType: "SourceDeleted",
		}
		name := resolveName(t, service, "source", deletedSourceID, evt)
		assert.Equal(t, deletedSourceID.String(), name)
	})
}

func TestTransformStoredEvents(t *testing.T) {
	personID := uuid.New()
	now := time.Now().UTC()

	personCreatedEvent := domain.NewPersonCreated(&domain.Person{
		ID:        personID,
		GivenName: "John",
		Surname:   "Smith",
	})
	createdData, _ := json.Marshal(personCreatedEvent)

	personUpdatedEvent := domain.NewPersonUpdated(personID, map[string]any{
		"given_name": "Jane",
	})
	updatedData, _ := json.Marshal(personUpdatedEvent)

	userID := "user-123"
	metadata, _ := json.Marshal(domain.EventMetadata{
		UserID: userID,
	})

	readStore := &mockReadModelStore{
		getPersonFunc: func(ctx context.Context, id uuid.UUID) (*repository.PersonReadModel, error) {
			if id == personID {
				return &repository.PersonReadModel{
					ID:       personID,
					FullName: "John Smith",
				}, nil
			}
			return nil, repository.ErrStreamNotFound
		},
	}

	service := NewHistoryService(&mockEventStore{}, readStore)

	events := []repository.StoredEvent{
		{
			ID:         uuid.New(),
			StreamID:   personID,
			StreamType: "person",
			EventType:  "PersonCreated",
			Data:       createdData,
			Metadata:   metadata,
			Version:    1,
			Position:   1,
			Timestamp:  now,
		},
		{
			ID:         uuid.New(),
			StreamID:   personID,
			StreamType: "person",
			EventType:  "PersonUpdated",
			Data:       updatedData,
			Version:    2,
			Position:   2,
			Timestamp:  now.Add(1 * time.Hour),
		},
	}

	entries, err := service.transformStoredEvents(context.Background(), events)

	require.NoError(t, err)
	assert.Equal(t, 2, len(entries))

	// Check first entry (created)
	assert.Equal(t, "person", entries[0].EntityType)
	assert.Equal(t, "created", entries[0].Action)
	assert.Equal(t, "John Smith", entries[0].EntityName)
	assert.Equal(t, personID, entries[0].EntityID)
	assert.Nil(t, entries[0].Changes)
	assert.NotNil(t, entries[0].UserID)
	assert.Equal(t, userID, *entries[0].UserID)

	// Check second entry (updated)
	assert.Equal(t, "person", entries[1].EntityType)
	assert.Equal(t, "updated", entries[1].Action)
	assert.Equal(t, "John Smith", entries[1].EntityName)
	assert.NotNil(t, entries[1].Changes)
	assert.Contains(t, entries[1].Changes, "given_name")
}

func TestChildLinkedToFamilyProducesUpdatedAction(t *testing.T) {
	familyID := uuid.New()
	childID := uuid.New()
	now := time.Now().UTC()

	linkedEvent := domain.NewChildLinkedToFamily(&domain.FamilyChild{
		FamilyID:         familyID,
		PersonID:         childID,
		RelationshipType: domain.ChildBiological,
	})
	linkedData, _ := json.Marshal(linkedEvent)

	readStore := &mockReadModelStore{
		getFamilyFunc: func(ctx context.Context, id uuid.UUID) (*repository.FamilyReadModel, error) {
			if id == familyID {
				return &repository.FamilyReadModel{
					ID:                familyID,
					Partner1GivenName: "John",
					Partner1Surname:   "Smith",
					Partner2GivenName: "Jane",
					Partner2Surname:   "Smith",
				}, nil
			}
			return nil, repository.ErrStreamNotFound
		},
		getPersonFunc: func(ctx context.Context, id uuid.UUID) (*repository.PersonReadModel, error) {
			if id == childID {
				return &repository.PersonReadModel{
					ID:       childID,
					FullName: "Bobby Smith",
				}, nil
			}
			return nil, repository.ErrStreamNotFound
		},
	}

	service := NewHistoryService(&mockEventStore{}, readStore)

	events := []repository.StoredEvent{
		{
			ID:         uuid.New(),
			StreamID:   familyID,
			StreamType: "family",
			EventType:  "ChildLinkedToFamily",
			Data:       linkedData,
			Version:    2,
			Position:   2,
			Timestamp:  now,
		},
	}

	entries, err := service.transformStoredEvents(context.Background(), events)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	entry := entries[0]
	assert.Equal(t, "family", entry.EntityType)
	assert.Equal(t, "updated", entry.Action)
	assert.Equal(t, "John Smith & Jane Smith", entry.EntityName)
	require.Contains(t, entry.Changes, "children")
	assert.Equal(t, "Child linked: Bobby Smith", entry.Changes["children"].NewValue)
}

func TestChildUnlinkedFromFamilyProducesUpdatedAction(t *testing.T) {
	familyID := uuid.New()
	childID := uuid.New()
	now := time.Now().UTC()

	unlinkedEvent := domain.NewChildUnlinkedFromFamily(familyID, childID)
	unlinkedData, _ := json.Marshal(unlinkedEvent)

	readStore := &mockReadModelStore{
		getFamilyFunc: func(ctx context.Context, id uuid.UUID) (*repository.FamilyReadModel, error) {
			if id == familyID {
				return &repository.FamilyReadModel{
					ID:                familyID,
					Partner1GivenName: "John",
					Partner1Surname:   "Smith",
					Partner2GivenName: "Jane",
					Partner2Surname:   "Smith",
				}, nil
			}
			return nil, repository.ErrStreamNotFound
		},
		getPersonFunc: func(ctx context.Context, id uuid.UUID) (*repository.PersonReadModel, error) {
			if id == childID {
				return &repository.PersonReadModel{
					ID:       childID,
					FullName: "Bobby Smith",
				}, nil
			}
			return nil, repository.ErrStreamNotFound
		},
	}

	service := NewHistoryService(&mockEventStore{}, readStore)

	events := []repository.StoredEvent{
		{
			ID:         uuid.New(),
			StreamID:   familyID,
			StreamType: "family",
			EventType:  "ChildUnlinkedFromFamily",
			Data:       unlinkedData,
			Version:    3,
			Position:   3,
			Timestamp:  now,
		},
	}

	entries, err := service.transformStoredEvents(context.Background(), events)
	require.NoError(t, err)
	require.Len(t, entries, 1)

	entry := entries[0]
	assert.Equal(t, "family", entry.EntityType)
	assert.Equal(t, "updated", entry.Action)
	assert.Equal(t, "John Smith & Jane Smith", entry.EntityName)
	require.Contains(t, entry.Changes, "children")
	assert.Equal(t, "Child unlinked: Bobby Smith", entry.Changes["children"].NewValue)
}

func TestGedcomImportedEventsAreSkipped(t *testing.T) {
	importID := uuid.New()
	now := time.Now().UTC()

	importEvent := domain.NewGedcomImported("family.ged", 1024, 10, 5, nil, nil)
	importData, _ := json.Marshal(importEvent)

	service := NewHistoryService(&mockEventStore{}, &mockReadModelStore{})

	events := []repository.StoredEvent{
		{
			ID:         uuid.New(),
			StreamID:   importID,
			StreamType: "import",
			EventType:  "GedcomImported",
			Data:       importData,
			Version:    1,
			Position:   1,
			Timestamp:  now,
		},
	}

	entries, err := service.transformStoredEvents(context.Background(), events)
	require.NoError(t, err)
	assert.Empty(t, entries, "GedcomImported events should be filtered out")
}

// TestSnapshotEventsAreSkipped covers issue #624: snapshot markers are on the
// log for the audit trail, but a change log — and especially the diff BETWEEN
// two snapshots, which reads the range one of them sits in — must not list them
// as genealogical changes.
func TestSnapshotEventsAreSkipped(t *testing.T) {
	now := time.Now().UTC()

	snapshot, err := domain.NewSnapshot("Pre-DNA results", "before", 1)
	require.NoError(t, err)
	createdData, _ := json.Marshal(domain.NewSnapshotCreated(snapshot))
	deletedData, _ := json.Marshal(domain.NewSnapshotDeleted(snapshot.ID, domain.MainBranchID))

	service := NewHistoryService(&mockEventStore{}, &mockReadModelStore{})

	events := []repository.StoredEvent{
		{
			ID:         uuid.New(),
			StreamID:   snapshot.ID,
			StreamType: "snapshot",
			EventType:  "SnapshotCreated",
			Data:       createdData,
			Version:    1,
			Position:   2,
			Timestamp:  now,
		},
		{
			ID:         uuid.New(),
			StreamID:   snapshot.ID,
			StreamType: "snapshot",
			EventType:  "SnapshotDeleted",
			Data:       deletedData,
			Version:    2,
			Position:   3,
			Timestamp:  now,
		},
	}

	entries, err := service.transformStoredEvents(context.Background(), events)
	require.NoError(t, err)
	assert.Empty(t, entries, "snapshot lifecycle events should be filtered out of the change log")
}

// An event type missing from the catalog never surfaces as "unknown": the
// ChangeEntry contract has no such value. (The coverage test keeps every
// decodable type in the catalog; this pins the defensive path.)
func TestUnknownEventTypeIsNeverReportedAsUnknown(t *testing.T) {
	service := NewHistoryService(&mockEventStore{}, &mockReadModelStore{})
	entries, err := service.transformStoredEvents(context.Background(), []repository.StoredEvent{{
		ID: uuid.New(), StreamID: uuid.New(), EventType: "CompletelyUnknownEvent", Data: []byte(`{}`),
	}})
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestGetFamilyNameFallbackFromCreationEvent(t *testing.T) {
	familyID := uuid.New()
	partner1ID := uuid.New()
	partner2ID := uuid.New()

	readStore := &mockReadModelStore{
		getFamilyFunc: func(ctx context.Context, id uuid.UUID) (*repository.FamilyReadModel, error) {
			return nil, repository.ErrStreamNotFound
		},
		getPersonFunc: func(ctx context.Context, id uuid.UUID) (*repository.PersonReadModel, error) {
			if id == partner1ID {
				return &repository.PersonReadModel{ID: partner1ID, FullName: "John Smith"}, nil
			}
			if id == partner2ID {
				return &repository.PersonReadModel{ID: partner2ID, FullName: "Jane Doe"}, nil
			}
			return nil, repository.ErrStreamNotFound
		},
	}

	service := NewHistoryService(&mockEventStore{}, readStore)

	t.Run("both partners from creation event", func(t *testing.T) {
		evt := &repository.StoredEvent{
			EventType: "FamilyCreated",
			Data: mustMarshal(domain.FamilyCreated{
				FamilyID:   familyID,
				Partner1ID: &partner1ID,
				Partner2ID: &partner2ID,
			}),
		}
		name := resolveName(t, service, "family", familyID, evt)
		assert.Equal(t, "John Smith & Jane Doe", name)
	})

	t.Run("one partner from creation event", func(t *testing.T) {
		evt := &repository.StoredEvent{
			EventType: "FamilyCreated",
			Data: mustMarshal(domain.FamilyCreated{
				FamilyID:   familyID,
				Partner1ID: &partner1ID,
			}),
		}
		name := resolveName(t, service, "family", familyID, evt)
		assert.Equal(t, "John Smith", name)
	})

	t.Run("no partners falls back to ID", func(t *testing.T) {
		evt := &repository.StoredEvent{
			EventType: "FamilyCreated",
			Data: mustMarshal(domain.FamilyCreated{
				FamilyID: familyID,
			}),
		}
		name := resolveName(t, service, "family", familyID, evt)
		assert.Equal(t, familyID.String(), name)
	})
}

// Helper function to marshal data for tests
func mustMarshal(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

// TestHistoryService_GetEntityHistory_BranchIsolation is the query-layer half of
// the ADR-005 isolation rule: an entity's history endpoint takes no branch
// parameter, so it must report the mainline and never interleave a branch's
// in-progress edits. The counts must come from the filtered set too — a
// post-filter would leave TotalCount/HasMore describing the shared log.
func TestHistoryService_GetEntityHistory_BranchIsolation(t *testing.T) {
	ctx := context.Background()
	eventStore := memory.NewEventStore()
	service := NewHistoryService(eventStore, memory.NewReadModelStore())

	person := domain.NewPerson("Main", "Person")
	streamID := person.ID
	branchID := domain.BranchID(uuid.New())

	require.NoError(t, eventStore.Append(ctx, streamID, "Person", []domain.Event{
		domain.NewPersonCreated(person),
		domain.NewPersonUpdated(streamID, map[string]any{"surname": "Revised"}),
	}, -1, repository.MainScope))

	require.NoError(t, eventStore.Append(ctx, streamID, "Person", []domain.Event{
		domain.NewPersonUpdated(streamID, map[string]any{"surname": "Hypothesis"}),
	}, -1, repository.AppendScope{BranchID: branchID}))

	result, err := service.GetEntityHistory(ctx, "person", streamID, 20, 0)
	require.NoError(t, err)

	assert.Equal(t, 2, result.TotalCount, "branch event must not be counted in main history")
	assert.Len(t, result.Entries, 2)
	assert.False(t, result.HasMore)

	// Pagination is computed over main's events alone.
	paged, err := service.GetEntityHistory(ctx, "person", streamID, 1, 0)
	require.NoError(t, err)
	assert.Equal(t, 2, paged.TotalCount)
	assert.True(t, paged.HasMore)
}

// The history endpoints carry no ?branch= parameter, so the service must pin the
// read to main rather than leaving the scope to the store's default.
func TestHistoryService_GetEntityHistory_ScopesToMain(t *testing.T) {
	eventStore := &mockEventStore{}
	service := NewHistoryService(eventStore, &mockReadModelStore{})

	_, err := service.GetEntityHistory(context.Background(), "person", uuid.New(), 20, 0)
	require.NoError(t, err)
	assert.Equal(t, domain.MainBranchID, eventStore.lastReadByStreamScope)
}
