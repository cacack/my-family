package query_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// storeMethodClass says how query.PrivacyStore treats a read-model method.
// Every class but classRedacted passes straight through to the wrapped store.
type storeMethodClass struct {
	name   string
	reason string // why there is nothing to redact; noPersonalData only
}

var (
	// classRedacted methods apply the principal's repository.Privacy.
	classRedacted = storeMethodClass{name: "redacted"}
	// classWrite methods change records and return only an error.
	classWrite = storeMethodClass{name: "write"}
	// classHousekeeping methods run the read model itself: resets, versions,
	// rebuilds and projection failures.
	classHousekeeping = storeMethodClass{name: "housekeeping"}
)

// noPersonalData classes a read that passes through because what it returns
// holds nothing about a person, for the reason given.
func noPersonalData(reason string) storeMethodClass {
	return storeMethodClass{name: "no personal data", reason: reason}
}

// storeMethodClasses names every ReadModelStore method with its class. It is
// the list of PrivacyStore's pass-throughs: a method that is not
// classRedacted shows every principal what the store holds. The class of a
// redacted method that needs an ID, a name or text is declared here, not
// checked: such a method needs a redaction test of its own.
var storeMethodClasses = map[string]storeMethodClass{
	"GetPerson":                    classRedacted,
	"GetPersonsByIDs":              classRedacted,
	"ListPersons":                  classRedacted,
	"SearchPersons":                classRedacted,
	"GetPersonName":                classRedacted,
	"GetPersonNames":               classRedacted,
	"ListPersonNames":              classRedacted,
	"GetPersonExternalIDs":         classRedacted,
	"ListPersonExternalIDs":        classRedacted,
	"GetFamily":                    classRedacted,
	"GetFamiliesByIDs":             classRedacted,
	"ListFamilies":                 classRedacted,
	"GetFamiliesForPerson":         classRedacted,
	"GetFamiliesForPersons":        classRedacted,
	"GetFamilyExternalIDs":         classRedacted,
	"ListFamilyExternalIDs":        classRedacted,
	"GetFamilyChildren":            classRedacted,
	"GetFamilyChildrenByFamilyIDs": classRedacted,
	"ListAllFamilyChildren":        classRedacted,
	"GetChildrenOfFamily":          classRedacted,
	"GetChildFamilies":             classRedacted,
	"GetChildFamily":               classRedacted,
	"GetChildFamiliesByPersonIDs":  classRedacted,
	"GetPedigreeEdge":              classRedacted,
	"GetPedigreeEdgesByPersonIDs":  classRedacted,
	"GetSource":                    classRedacted,
	"GetSourcesByIDs":              classRedacted,
	"ListSources":                  classRedacted,
	"SearchSources":                classRedacted,
	"GetSourceExternalIDs":         classRedacted,
	"ListSourceExternalIDs":        classRedacted,
	"GetCitation":                  classRedacted,
	"GetCitationsByIDs":            classRedacted,
	"ListCitations":                classRedacted,
	"GetCitationsForSource":        classRedacted,
	"CountCitationsBySource":       classRedacted,
	"GetCitationsForSources":       classRedacted,
	"GetCitationsForPerson":        classRedacted,
	"GetCitationsForFact":          classRedacted,
	"GetCitationsForFactInstance":  classRedacted,
	"GetCitationExternalIDs":       classRedacted,
	"ListCitationExternalIDs":      classRedacted,
	"GetMedia":                     classRedacted,
	"GetMediaWithData":             classRedacted,
	"GetMediaThumbnail":            classRedacted,
	"ListMediaForEntity":           classRedacted,
	"ListMediaInGroup":             classRedacted,
	"ListProfilePhotos":            classRedacted,
	"ListAllMedia":                 classRedacted,
	"ListMediaAwaitingFile":        classRedacted,
	"GetMediaTag":                  classRedacted,
	"ListMediaTagsForMedia":        classRedacted,
	"ListMediaTagsForPerson":       classRedacted,
	"GetEvent":                     classRedacted,
	"ListEvents":                   classRedacted,
	"ListEventsForPerson":          classRedacted,
	"ListEventsForFamily":          classRedacted,
	"GetAttribute":                 classRedacted,
	"ListAttributes":               classRedacted,
	"ListAttributesForPerson":      classRedacted,
	"GetNote":                      classRedacted,
	"ListNotes":                    classRedacted,
	"GetSubmitter":                 classRedacted,
	"ListSubmitters":               classRedacted,
	"GetAssociation":               classRedacted,
	"ListAssociations":             classRedacted,
	"ListAssociationsForPerson":    classRedacted,
	"ListAssociationsForFamily":    classRedacted,
	"GetLDSOrdinance":              classRedacted,
	"ListLDSOrdinances":            classRedacted,
	"ListLDSOrdinancesForPerson":   classRedacted,
	"ListLDSOrdinancesForFamily":   classRedacted,
	"GetEvidenceAnalysis":          classRedacted,
	"ListEvidenceAnalyses":         classRedacted,
	"GetAnalysesForFact":           classRedacted,
	"GetAnalysesBySubject":         classRedacted,
	"GetEvidenceConflict":          classRedacted,
	"ListEvidenceConflicts":        classRedacted,
	"GetConflictsForSubject":       classRedacted,
	"ListUnresolvedConflicts":      classRedacted,
	"GetResearchLog":               classRedacted,
	"ListResearchLogs":             classRedacted,
	"GetResearchLogsForSubject":    classRedacted,
	"GetProofSummary":              classRedacted,
	"ListProofSummaries":           classRedacted,
	"GetProofSummariesForFact":     classRedacted,
	"GetProofSummariesBySubject":   classRedacted,
	"GetDuplicateDismissal":        classRedacted,
	"ListDuplicateDismissals":      classRedacted,
	"GetSurnameIndex":              classRedacted,
	"GetSurnamesByLetter":          classRedacted,
	"GetPersonsBySurname":          classRedacted,
	"GetPlaceHierarchy":            classRedacted,
	"GetPersonsByPlace":            classRedacted,
	"GetCemeteryIndex":             classRedacted,
	"GetPersonsByCemetery":         classRedacted,
	"ListPlaces":                   classRedacted,
	"ListUnmappedPlaces":           classRedacted,
	"GetPlaceFacts":                classRedacted,
	"ListPlaceFacts":               classRedacted,
	"ListPlaceForms":               classRedacted,
	"ListPlaceExternalIDs":         classRedacted,
	"GetMapLocations":              classRedacted,
	"GetBrickWalls":                classRedacted,

	"GetHistoricalEvent":         noPersonalData("a historical event is local history, not a record of a person (ADR-012 §3)"),
	"ListHistoricalEvents":       noPersonalData("a historical event is local history, not a record of a person (ADR-012 §3)"),
	"ListHiddenHistoricalEvents": noPersonalData("the IDs of the historical events the tree hides, not records of a person"),
	"GetRepository":              noPersonalData("a repository is an archive or library, not a person"),
	"ListRepositories":           noPersonalData("a repository is an archive or library, not a person"),
	"GetRepositoryExternalIDs":   noPersonalData("a repository is an archive or library, not a person"),
	"ListRepositoryExternalIDs":  noPersonalData("a repository is an archive or library, not a person"),
	"ListPlaceAliases":           noPersonalData("names places, not people; read only to resolve the places of records already shown (ADR-009 §10)"),
	"ListPlaceDismissals":        noPersonalData("names places, not people; read only to drop pairs from suggestions among places already shown (ADR-009 §10)"),
	"ListGedcomSchemaTags":       noPersonalData("a tag's URI says what the tag means, nothing about a person"),

	"SavePerson":                   classWrite,
	"DeletePerson":                 classWrite,
	"SavePersonName":               classWrite,
	"DeletePersonName":             classWrite,
	"ReplacePersonExternalIDs":     classWrite,
	"SaveFamily":                   classWrite,
	"DeleteFamily":                 classWrite,
	"ReplaceFamilyExternalIDs":     classWrite,
	"SaveFamilyChild":              classWrite,
	"DeleteFamilyChild":            classWrite,
	"SavePedigreeEdge":             classWrite,
	"DeletePedigreeEdge":           classWrite,
	"SaveSource":                   classWrite,
	"DeleteSource":                 classWrite,
	"ReplaceSourceExternalIDs":     classWrite,
	"SaveCitation":                 classWrite,
	"DeleteCitation":               classWrite,
	"ReplaceCitationExternalIDs":   classWrite,
	"SaveMedia":                    classWrite,
	"DeleteMedia":                  classWrite,
	"SaveMediaTag":                 classWrite,
	"DeleteMediaTag":               classWrite,
	"SaveEvent":                    classWrite,
	"DeleteEvent":                  classWrite,
	"SaveAttribute":                classWrite,
	"DeleteAttribute":              classWrite,
	"SaveNote":                     classWrite,
	"DeleteNote":                   classWrite,
	"SaveSubmitter":                classWrite,
	"DeleteSubmitter":              classWrite,
	"SaveHistoricalEvent":          classWrite,
	"DeleteHistoricalEvent":        classWrite,
	"SetHistoricalEventHidden":     classWrite,
	"SaveRepository":               classWrite,
	"DeleteRepository":             classWrite,
	"ReplaceRepositoryExternalIDs": classWrite,
	"SaveAssociation":              classWrite,
	"DeleteAssociation":            classWrite,
	"SaveLDSOrdinance":             classWrite,
	"DeleteLDSOrdinance":           classWrite,
	"SaveEvidenceAnalysis":         classWrite,
	"DeleteEvidenceAnalysis":       classWrite,
	"SaveEvidenceConflict":         classWrite,
	"DeleteEvidenceConflict":       classWrite,
	"SaveResearchLog":              classWrite,
	"DeleteResearchLog":            classWrite,
	"SaveProofSummary":             classWrite,
	"DeleteProofSummary":           classWrite,
	"SaveDuplicateDismissal":       classWrite,
	"DeleteDuplicateDismissal":     classWrite,
	"SavePlaceFacts":               classWrite,
	"ReplacePlaceAliases":          classWrite,
	"SavePlaceDismissal":           classWrite,
	"ReplacePlaceForms":            classWrite,
	"ReplacePlaceExternalIDs":      classWrite,
	"SaveGedcomSchemaTags":         classWrite,

	"PurgeBranch":             classHousekeeping,
	"ResetReadModel":          classHousekeeping,
	"GetSchemaVersion":        classHousekeeping,
	"SetSchemaVersion":        classHousekeeping,
	"SaveRebuildState":        classHousekeeping,
	"GetRebuildState":         classHousekeeping,
	"ClearRebuildState":       classHousekeeping,
	"RecordProjectionFailure": classHousekeeping,
	"ListProjectionFailures":  classHousekeeping,
}

// Every ReadModelStore method has a class, so a new pass-through is a line in
// storeMethodClasses a reviewer sees (#1467).
func TestPrivacyStore_EveryMethodIsClassified(t *testing.T) {
	iface := reflect.TypeFor[repository.ReadModelStore]()
	errorType := reflect.TypeFor[error]()
	for i := range iface.NumMethod() {
		m := iface.Method(i)
		class, ok := storeMethodClasses[m.Name]
		if !ok {
			t.Errorf("%s has no class: add it to storeMethodClasses, as classRedacted unless PrivacyStore may show every principal all it returns; a redacted method that listArgs cannot call needs a redaction test of its own", m.Name)
			continue
		}
		if class == classWrite && (m.Type.NumOut() != 1 || m.Type.Out(0) != errorType) {
			t.Errorf("%s is classed as a write but returns more than an error", m.Name)
		}
		if class == noPersonalData("") {
			t.Errorf("%s is classed as no personal data without a reason", m.Name)
		}
	}
	for name := range storeMethodClasses {
		if _, ok := iface.MethodByName(name); !ok {
			t.Errorf("storeMethodClasses lists %s, which ReadModelStore does not have", name)
		}
	}
}

// listArgs returns the arguments that make a method list all it can on main
// for ctx, or false for a method that takes more than a context, a branch and
// list options: one that needs the ID, name or text of what to read.
func listArgs(ctx context.Context, m reflect.Type) ([]reflect.Value, bool) {
	args := make([]reflect.Value, m.NumIn())
	for i := range args {
		switch m.In(i) {
		case reflect.TypeFor[context.Context]():
			args[i] = reflect.ValueOf(ctx)
		case reflect.TypeFor[domain.BranchID]():
			args[i] = reflect.ValueOf(domain.MainBranchID)
		case reflect.TypeFor[repository.ListOptions]():
			args[i] = reflect.ValueOf(repository.ListOptions{Limit: 100})
		case reflect.TypeFor[repository.SearchOptions]():
			// A search with no terms finds nobody; this one finds everybody.
			args[i] = reflect.ValueOf(repository.SearchOptions{Query: "Smith", Limit: 100})
		case reflect.TypeFor[repository.Privacy](), reflect.TypeFor[bool]():
			args[i] = reflect.Zero(m.In(i)) // hide nothing; list flags off
		default:
			return nil, false
		}
	}
	return args, true
}

// Every redacted list leaves rows out for an anonymous visitor, the most
// restricted reader, on a tree holding a protected record of every kind, and
// nothing for an owner. Rows are counted because a list may also redact fields
// of the rows it keeps, which alone would make its result differ. Which rows
// are left out is for each kind's own test. A new list whose kind the tree
// lacks fails until seedProtectedRecords holds one.
func TestPrivacyStore_RedactedListsHideProtectedRecords(t *testing.T) {
	tr := newPrivacyTree(t)
	seedProtectedRecords(t, tr)
	iface := reflect.TypeFor[repository.ReadModelStore]()
	decorated, raw := reflect.ValueOf(tr.store), reflect.ValueOf(tr.raw)
	for i := range iface.NumMethod() {
		m := iface.Method(i)
		args, ok := listArgs(visitorCtx, m.Type)
		if !ok || storeMethodClasses[m.Name] != classRedacted {
			continue
		}
		t.Run(m.Name, func(t *testing.T) {
			results := func(store reflect.Value, args []reflect.Value) []any {
				t.Helper()
				out, panicked := call(store.MethodByName(m.Name), args)
				if panicked {
					t.Fatal("panicked")
				}
				if err := out[len(out)-1]; err != nil {
					t.Fatal(err)
				}
				return out
			}
			rowCount := func(out []any) int {
				t.Helper()
				rows := reflect.ValueOf(out[0])
				if rows.Kind() != reflect.Slice && rows.Kind() != reflect.Map {
					t.Fatalf("returns a %T, not rows this test can count", out[0])
				}
				return rows.Len()
			}
			all := results(raw, args)
			if rowCount(all) == 0 {
				t.Fatal("the store lists nothing: add a protected record of this kind to seedProtectedRecords")
			}
			if got := results(decorated, args); rowCount(got) >= rowCount(all) {
				t.Errorf("a visitor gets %d rows of the store's %d, want the protected ones left out: %+v", rowCount(got), rowCount(all), got)
			}
			ownerArgs, _ := listArgs(ownerCtx, m.Type)
			if got := results(decorated, ownerArgs); !reflect.DeepEqual(got, all) {
				t.Errorf("an owner gets %+v, want what the store holds: %+v", got, all)
			}
		})
	}
}

// seedProtectedRecords adds to tr a protected record of each kind that
// newPrivacyTree has none of, most of them belonging to the living person.
func seedProtectedRecords(t *testing.T, tr *privacyTree) {
	t.Helper()
	ctx, main := context.Background(), domain.MainBranchID
	now := time.Now().UTC()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// A living person with a brick wall, a surname nobody shown has, born where
	// nobody shown was.
	hamlet, latitude, longitude := "Hidden Hamlet", "N1.5", "W2.5"
	must(tr.raw.SavePerson(ctx, main, &repository.PersonReadModel{ID: uuid.New(), GivenName: "Hattie", Surname: "Hidden", FullName: "Hattie Hidden",
		BirthPlace: hamlet, BirthPlaceLat: &latitude, BirthPlaceLong: &longitude,
		BrickWallNote: "parents unknown", BrickWallSince: &now, Version: 1, UpdatedAt: now}))
	key := repository.PlaceKey(hamlet)
	placeID := repository.PlaceID(key)
	must(tr.raw.SavePlaceFacts(ctx, &repository.PlaceFactsReadModel{ID: placeID, Key: key, Name: hamlet, Version: 1, UpdatedAt: now}))
	must(tr.raw.ReplacePlaceForms(ctx, placeID, []repository.PlaceFormReadModel{{PlaceID: placeID, PositionalKey: key, Form: "Hamlet"}}))
	must(tr.raw.ReplacePlaceExternalIDs(ctx, placeID, []repository.PlaceExternalIDReadModel{{PlaceID: placeID, Value: "PL1"}}))
	must(tr.raw.SaveEvent(ctx, main, &repository.EventReadModel{ID: uuid.New(), OwnerType: "person", OwnerID: tr.private,
		FactType: domain.FactPersonBurial, Place: "Hidden Cemetery", Version: 1, CreatedAt: now}))

	source := &repository.SourceReadModel{ID: uuid.New(), SourceType: domain.SourceOther, Title: "Private letters", Restriction: "confidential", Version: 1, UpdatedAt: now}
	must(tr.raw.SaveSource(ctx, main, source))
	must(tr.raw.ReplaceSourceExternalIDs(ctx, main, source.ID, []repository.SourceExternalIDReadModel{{SourceID: source.ID, Value: "S1"}}))
	must(tr.raw.ReplaceCitationExternalIDs(ctx, main, tr.livingCitation, []repository.CitationExternalIDReadModel{{CitationID: tr.livingCitation, Value: "C1"}}))
	must(tr.raw.SaveMedia(ctx, main, &repository.MediaReadModel{ID: uuid.New(), EntityType: "person", EntityID: tr.living, Title: "no file",
		Files: []domain.MediaFile{{Path: privacyMediaPath}}, Version: 1, CreatedAt: now, UpdatedAt: now}))
	must(tr.raw.SaveNote(ctx, main, &repository.NoteReadModel{ID: uuid.New(), Text: "private", Restriction: "confidential", Version: 1, UpdatedAt: now}))
	must(tr.raw.SaveSubmitter(ctx, &repository.SubmitterReadModel{ID: uuid.New(), Name: "Researcher", Version: 1, UpdatedAt: now}))

	must(tr.raw.SaveEvidenceAnalysis(ctx, main, &repository.EvidenceAnalysisReadModel{ID: uuid.New(), FactType: domain.FactPersonBirth, SubjectID: tr.living, Conclusion: "1990", Version: 1, CreatedAt: now, UpdatedAt: now}))
	must(tr.raw.SaveEvidenceConflict(ctx, main, &repository.EvidenceConflictReadModel{ID: uuid.New(), FactType: domain.FactPersonBirth, SubjectID: tr.living, Description: "two dates", Status: domain.ConflictStatusOpen, Version: 1, CreatedAt: now, UpdatedAt: now}))
	must(tr.raw.SaveResearchLog(ctx, main, &repository.ResearchLogReadModel{ID: uuid.New(), SubjectType: "person", SubjectID: tr.living, Repository: "Archive", SearchDescription: "births", SearchDate: now, Version: 1, CreatedAt: now, UpdatedAt: now}))
	must(tr.raw.SaveProofSummary(ctx, main, &repository.ProofSummaryReadModel{ID: uuid.New(), FactType: domain.FactPersonBirth, SubjectID: tr.living, Conclusion: "1990", Version: 1, CreatedAt: now, UpdatedAt: now}))
	must(tr.raw.SaveDuplicateDismissal(ctx, main, &repository.DuplicateDismissalReadModel{ID: uuid.New(), Person1ID: tr.dead, Person2ID: tr.living, Version: 1, CreatedAt: now, UpdatedAt: now}))
}
