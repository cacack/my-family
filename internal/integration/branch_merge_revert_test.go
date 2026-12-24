package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

// revertScene is a tree written event by event, on main and then on a branch.
type revertScene struct {
	*restoreTree
	branch *domain.Branch
	// written are the event types the branch holds.
	written map[string]bool
}

func (s *revertScene) fork() {
	s.t.Helper()
	branch, err := s.h.CreateBranch(context.Background(), "hypothesis", "")
	if err != nil {
		s.t.Fatal(err)
	}
	s.branch = branch
}

// change appends an event to its stream on the branch and projects it.
func (s *revertScene) change(streamType string, event domain.Event) uuid.UUID {
	s.t.Helper()
	ctx := context.Background()
	id, branch := event.AggregateID(), domain.BranchID(s.branch.ID)
	version, err := s.st.events.GetStreamVersion(ctx, id, branch)
	if err != nil {
		s.t.Fatal(err)
	}
	if version == 0 {
		if version, err = s.st.events.GetStreamVersion(ctx, id, domain.MainBranchID); err != nil {
			s.t.Fatal(err)
		}
	}
	expected := version
	if version == 0 {
		expected = -1
	}
	if err := s.st.events.Append(ctx, id, streamType, []domain.Event{event}, expected, repository.AppendScope{BranchID: branch}); err != nil {
		s.t.Fatalf("append %s: %v", event.EventType(), err)
	}
	if err := repository.NewProjector(s.st.read, nil).Project(ctx, event, version+1, branch); err != nil {
		s.t.Fatalf("project %s: %v", event.EventType(), err)
	}
	s.written[event.EventType()] = true
	return id
}

func (s *revertScene) merge() {
	s.t.Helper()
	res, err := s.h.MergeBranch(context.Background(), command.MergeBranchInput{BranchID: s.branch.ID})
	if err != nil {
		s.t.Fatalf("merge: %v (%+v)", err, res)
	}
}

// mainRows is every row main has of the kinds a merge can change, by kind and
// id, less versions and record times.
func mainRows(t *testing.T, rs repository.ReadModelStore) map[string]string {
	t.Helper()
	ctx, main := context.Background(), domain.MainBranchID
	out := map[string]string{}
	add := func(kind string, id uuid.UUID, row any) { out[kind+"/"+id.String()] = contentOf(t, row) }
	for _, p := range must[[]repository.PersonReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListPersons)) {
		add("person", p.ID, p)
		add("names", p.ID, must[[]repository.PersonNameReadModel](t)(rs.GetPersonNames(ctx, main, p.ID)))
		add("person ids", p.ID, must[[]repository.PersonExternalIDReadModel](t)(rs.GetPersonExternalIDs(ctx, main, p.ID)))
		add("pedigree", p.ID, must[*repository.PedigreeEdge](t)(rs.GetPedigreeEdge(ctx, main, p.ID)))
	}
	for _, f := range must[[]repository.FamilyReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListFamilies)) {
		add("family", f.ID, f)
		add("children", f.ID, must[[]repository.FamilyChildReadModel](t)(rs.GetFamilyChildren(ctx, main, f.ID)))
		add("family ids", f.ID, must[[]repository.FamilyExternalIDReadModel](t)(rs.GetFamilyExternalIDs(ctx, main, f.ID)))
	}
	for _, x := range must[[]repository.SourceReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListSources)) {
		add("source", x.ID, x)
		add("source ids", x.ID, must[[]repository.SourceExternalIDReadModel](t)(rs.GetSourceExternalIDs(ctx, main, x.ID)))
	}
	for _, x := range must[[]repository.CitationReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListCitations)) {
		add("citation", x.ID, x)
		add("citation ids", x.ID, must[[]repository.CitationExternalIDReadModel](t)(rs.GetCitationExternalIDs(ctx, main, x.ID)))
	}
	for _, x := range must[[]repository.MediaReadModel](t)(rs.ListAllMedia(ctx, main)) {
		add("media", x.ID, must[*repository.MediaReadModel](t)(rs.GetMediaWithData(ctx, main, x.ID)))
		add("thumbnail", x.ID, must[repository.MediaContent](t)(rs.GetMediaThumbnail(ctx, main, x.ID)))
		add("tags", x.ID, must[[]repository.MediaTagReadModel](t)(rs.ListMediaTagsForMedia(ctx, main, x.ID)))
	}
	for _, x := range must[[]repository.EventReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListEvents)) {
		add("life event", x.ID, x)
	}
	for _, x := range must[[]repository.AttributeReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListAttributes)) {
		add("attribute", x.ID, x)
	}
	for _, x := range must[[]repository.NoteReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListNotes)) {
		add("note", x.ID, x)
	}
	for _, x := range must[[]repository.AssociationReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListAssociations)) {
		add("association", x.ID, x)
	}
	for _, x := range must[[]repository.EvidenceAnalysisReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListEvidenceAnalyses)) {
		add("analysis", x.ID, x)
	}
	for _, x := range must[[]repository.EvidenceConflictReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListEvidenceConflicts)) {
		add("conflict", x.ID, x)
	}
	for _, x := range must[[]repository.ResearchLogReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListResearchLogs)) {
		add("research log", x.ID, x)
	}
	for _, x := range must[[]repository.ProofSummaryReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListProofSummaries)) {
		add("proof summary", x.ID, x)
	}
	for _, x := range must[[]repository.DuplicateDismissalReadModel](t)(repository.ListAllOn(ctx, main, 100, rs.ListDuplicateDismissals)) {
		add("dismissal", x.ID, x)
	}
	return out
}

func compareRows(t *testing.T, got, want map[string]string) {
	t.Helper()
	keys := map[string]bool{}
	for k := range got {
		keys[k] = true
	}
	for k := range want {
		keys[k] = true
	}
	for k := range keys {
		if got[k] != want[k] {
			t.Errorf("%s: %s", k, diffAt(got[k], want[k]))
		}
	}
}

// records are one record of every kind, about the same person and family.
type records struct {
	person, family, source, citation, lifeEvent, attribute, association, note uuid.UUID
	media, tag, analysis, conflict, log, proof, name, otherName, child        uuid.UUID
}

// recordsOf writes a record of every kind with every field set. write is the
// scene's write or change.
func (s *revertScene) recordsOf(write func(string, domain.Event) uuid.UUID, given string, friend uuid.UUID) records {
	s.t.Helper()
	r := records{child: s.person("Child of " + given)}
	r.person = write("Person", fillEvent(func(e *domain.PersonCreated) { e.GivenName, e.Surname = given, "Sample" }))
	name := fillEvent(func(e *domain.NameAdded) {
		e.PersonID, e.GivenName, e.Surname, e.GedcomValue = r.person, given, "Sample", given+"  /Sample/ "
	})
	other := fillEvent(func(e *domain.NameAdded) { e.PersonID, e.IsPrimary = r.person, false })
	r.name, r.otherName = name.NameID, other.NameID
	write("Person", name)
	write("Person", other)
	r.family = write("Family", fillEvent(func(e *domain.FamilyCreated) { e.Partner1ID, e.Partner2ID = &r.person, nil }))
	write("Family", fillEvent(func(e *domain.ChildLinkedToFamily) { e.FamilyID, e.PersonID = r.family, r.child }))
	r.source = write("Source", fillEvent(func(e *domain.SourceCreated) { e.SourceType, e.RepositoryID = domain.SourceBook, nil }))
	r.lifeEvent = write("event", fillEvent(func(e *domain.LifeEventCreated) {
		e.PersonID, e.FamilyID, e.FactType, e.GedcomXref = &r.person, nil, domain.FactPersonResidence, ""
	}))
	r.attribute = uuid.New()
	if s.branch == nil { // no command writes one on a branch
		r.attribute = write("Attribute", fillEvent(func(e *domain.AttributeCreated) {
			e.PersonID, e.FactType, e.GedcomXref = r.person, domain.FactPersonOccupation, ""
		}))
	}
	r.citation = write("Citation", fillEvent(func(e *domain.CitationCreated) {
		e.SourceID, e.FactType, e.FactOwnerID, e.FactID = r.source, domain.FactPersonResidence, r.person, &r.lifeEvent
	}))
	r.note = write("Note", fillEvent(func(e *domain.NoteCreated) { e.GedcomXref = "@N" + given + "@" }))
	r.association = write("Association", fillEvent(func(e *domain.AssociationCreated) {
		e.PersonID, e.AssociateID, e.FamilyID, e.FactType, e.FactID = r.person, friend, nil, domain.FactPersonResidence, &r.lifeEvent
		e.NoteIDs = []uuid.UUID{r.note}
	}))
	r.media = write("Media", fillEvent(func(e *domain.MediaCreated) {
		e.EntityType, e.EntityID, e.GroupID = "person", r.person, nil
		e.MimeType, e.MediaType = "image/png", domain.MediaPhoto
		e.FactType, e.FactID, e.CitationID = domain.FactPersonResidence, &r.lifeEvent, &r.citation
		e.MorePlaces = []domain.MediaPlace{{FactType: domain.FactPersonResidence}}
	}))
	r.tag = write("MediaTag", fillEvent(func(e *domain.MediaTagCreated) { e.MediaID, e.PersonID = r.media, &friend }))
	r.analysis = write("EvidenceAnalysis", fillEvent(func(e *domain.EvidenceAnalysisCreated) {
		e.SubjectID, e.FactType, e.FactID, e.CitationIDs = r.person, domain.FactPersonResidence, &r.lifeEvent, []uuid.UUID{r.citation}
	}))
	r.conflict = write("EvidenceConflict", fillEvent(func(e *domain.EvidenceConflictDetected) {
		e.SubjectID, e.FactType, e.FactID, e.Status = r.person, domain.FactPersonResidence, &r.lifeEvent, domain.ConflictStatusOpen
		e.AnalysisIDs = []uuid.UUID{r.analysis}
	}))
	r.log = write("ResearchLog", fillEvent(func(e *domain.ResearchLogCreated) {
		e.SubjectID, e.SubjectType, e.Outcome = r.person, "person", domain.ResearchOutcomeFound
	}))
	r.proof = write("ProofSummary", fillEvent(func(e *domain.ProofSummaryCreated) {
		e.SubjectID, e.FactType, e.FactID, e.AnalysisIDs = r.person, domain.FactPersonResidence, &r.lifeEvent, []uuid.UUID{r.analysis}
	}))
	return r
}

// clearedChanges sets every field of an *Updated event to nothing but those in
// set, so a revert has every field to put back.
func clearedChanges(fields []string, set map[string]any) map[string]any {
	changes := map[string]any{}
	for _, field := range fields {
		changes[field] = nil
	}
	for field, value := range set {
		changes[field] = value
	}
	return changes
}

// editAll changes every field of every record on the branch.
func (s *revertScene) editAll(r records) {
	s.t.Helper()
	base := domain.NewBaseEvent
	s.change("Person", domain.PersonUpdated{BaseEvent: base(), PersonID: r.person, Changes: clearedChanges(
		[]string{"birth_place_origin", "death_place_origin", "birth_place_lat", "birth_place_long", "death_place", "death_place_lat", "death_place_long",
			"death_date", "notes", "birth_notes", "death_notes", "research_status", "restriction", "living_override"},
		map[string]any{"given_name": "Edited", "gender": "male", "birth_date": "2 FEB 1902", "birth_place": "Elsewhere"})})
	s.change("Person", domain.NameUpdated{BaseEvent: base(), PersonID: r.person, NameID: r.name, GivenName: "Edited", Surname: "Name", IsPrimary: true})
	s.change("Person", domain.NewNameRemoved(r.person, r.otherName))
	s.change("Family", domain.FamilyUpdated{BaseEvent: base(), FamilyID: r.family, Changes: clearedChanges(
		[]string{"partner1_id", "marriage_date", "marriage_place", "marriage_place_lat", "marriage_place_long", "marriage_place_origin", "restriction"},
		map[string]any{"partner2_id": r.person.String(), "relationship_type": "unknown"})})
	s.change("Family", domain.NewChildUnlinkedFromFamily(r.family, r.child))
	s.change("Source", domain.SourceUpdated{BaseEvent: base(), SourceID: r.source, Changes: clearedChanges(
		[]string{"author", "publisher", "publish_date", "url", "repository_name", "collection_name", "call_number", "notes", "restriction"},
		map[string]any{"title": "Other", "source_type": "vital_record"})})
	s.change("event", domain.LifeEventUpdated{BaseEvent: base(), EventID: r.lifeEvent, Changes: clearedChanges(
		[]string{"place", "address", "description", "cause", "age", "is_negated", "type_detail", "notes", "place_lat", "place_long"},
		map[string]any{"date": "1901"})})
	s.change("Citation", domain.CitationUpdated{BaseEvent: base(), CitationID: r.citation, Changes: clearedChanges(
		[]string{"page", "volume", "source_quality", "informant_type", "evidence_type", "quoted_text", "entry_date", "analysis", "template_id", "fields", "restriction"}, nil)})
	s.change("Note", domain.NoteUpdated{BaseEvent: base(), NoteID: r.note, Changes: clearedChanges([]string{"restriction"}, map[string]any{"text": "Rewritten"})})
	s.change("Association", domain.AssociationUpdated{BaseEvent: base(), AssociationID: r.association, Changes: clearedChanges(
		[]string{"phrase", "notes", "note_ids"}, map[string]any{"role": "witness"})})
	s.change("Media", domain.MediaUpdated{BaseEvent: base(), MediaID: r.media, Changes: clearedChanges(
		[]string{"description", "crop_left", "crop_top", "crop_width", "crop_height", "files", "format", "translations", "restriction"},
		map[string]any{"title": "Other", "media_type": "document"})})
	s.change("Media", domain.MediaUpdated{BaseEvent: base(), MediaID: r.media, Changes: map[string]any{domain.MediaUnplaceFactChange: r.lifeEvent.String()}})
	s.change("MediaTag", domain.MediaTagUpdated{BaseEvent: base(), TagID: r.tag, Changes: map[string]any{"person_id": nil, "left": 5, "top": 6, "width": nil, "height": nil}})
	s.change("EvidenceAnalysis", domain.EvidenceAnalysisUpdated{BaseEvent: base(), AnalysisID: r.analysis, Changes: clearedChanges(
		[]string{"fact_id", "citation_ids", "research_status", "notes"}, map[string]any{"conclusion": "Otherwise"})})
	s.change("EvidenceConflict", domain.NewEvidenceConflictResolved(r.conflict, "The first is right", domain.ConflictStatusResolved))
	s.change("ResearchLog", domain.ResearchLogUpdated{BaseEvent: base(), LogID: r.log, Changes: clearedChanges(
		[]string{"notes"}, map[string]any{"repository": "Archive", "search_description": "Again", "outcome": "not_found"})})
	s.change("ProofSummary", domain.ProofSummaryUpdated{BaseEvent: base(), SummaryID: r.proof, Changes: clearedChanges(
		[]string{"fact_id", "analysis_ids", "research_status"}, map[string]any{"conclusion": "Otherwise", "argument": "New"})})
}

// deleteAll deletes every record on the branch, each by its own event, owners
// last.
func (s *revertScene) deleteAll(r records) {
	s.t.Helper()
	const why = "wrong"
	s.change("ProofSummary", domain.NewProofSummaryDeleted(r.proof, why))
	s.change("ResearchLog", domain.NewResearchLogDeleted(r.log, why))
	s.change("EvidenceAnalysis", domain.NewEvidenceAnalysisDeleted(r.analysis, why))
	s.change("MediaTag", domain.NewMediaTagDeleted(r.tag, why))
	s.change("Media", domain.NewMediaDeleted(r.media, why))
	s.change("Association", domain.NewAssociationDeleted(r.association, why))
	s.change("Note", domain.NewNoteDeleted(r.note, why))
	s.change("Citation", domain.NewCitationDeleted(r.citation, why))
	s.change("event", domain.NewLifeEventDeleted(r.lifeEvent, why))
	s.change("Family", domain.NewFamilyDeleted(r.family, why))
	s.change("Source", domain.NewSourceDeleted(r.source, why))
	s.change("Person", domain.NewPersonDeleted(r.person, why)) // takes the evidence conflict
}

// TestRevertMerge_RoundTrip (#842) merges a branch that creates, edits and
// deletes a record of every kind, using every event type a revert can undo,
// and reverts it: every row main has is as it was before the merge, live and
// after a rebuild from the log, and every earlier event is untouched.
func TestRevertMerge_RoundTrip(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx := context.Background()
			st := backend.setup(t)
			s := &revertScene{restoreTree: newRestoreTree(t, st), written: map[string]bool{}}
			server := newServer(t, st)

			friend, stranger := s.person("Friend"), s.person("Stranger")
			edited := s.recordsOf(s.write, "Avery", friend)
			deleted := s.recordsOf(s.write, "Blake", friend)
			cascaded := s.recordsOf(s.write, "Casey", friend)
			// Both edited and then deleted: the state from before the edit
			// comes back.
			both := s.recordsOf(s.write, "Devon", friend)
			dismissed := domain.NewDuplicateDismissed(must[domain.DuplicatePair](t)(domain.NewDuplicatePair(friend, stranger)), "different villages")
			s.write("DuplicatePair", dismissed)

			s.fork()
			created := s.recordsOf(s.change, "Emery", friend)
			s.editAll(edited)
			s.deleteAll(deleted)
			s.change("Family", domain.NewFamilyDeleted(cascaded.family, ""))
			s.change("Person", domain.NewPersonDeleted(cascaded.person, ""))
			s.editAll(both)
			s.deleteAll(both)
			s.change("DuplicatePair", domain.DuplicateRestored{BaseEvent: domain.NewBaseEvent(), PairID: dismissed.PairID, Person1ID: friend, Person2ID: stranger})
			s.change("DuplicatePair", domain.NewDuplicateDismissed(must[domain.DuplicatePair](t)(domain.NewDuplicatePair(friend, created.person)), "born later"))
			for _, eventType := range command.BranchAwareEventTypes() {
				if !s.written[eventType] && eventType != "PersonMerged" && !strings.HasPrefix(eventType, "Attribute") {
					t.Errorf("the branch holds no %s", eventType)
				}
			}

			before := mainRows(t, st.read)
			s.merge()
			merged := mainRows(t, st.read)
			if _, there := merged["person/"+deleted.person.String()]; there || merged["person/"+edited.person.String()] == before["person/"+edited.person.String()] {
				t.Fatal("the merge changed nothing")
			}
			log := must[[]repository.StoredEvent](t)(st.events.ReadAll(ctx, 0, 10000))

			resp := mustDo(t, server, http.MethodPost, "/api/v1/branches/"+s.branch.ID.String()+"/merge/revert", `{"reason": "The register was of another parish"}`, http.StatusOK)
			compareRows(t, mainRows(t, st.read), before)
			if len(jsonArray(t, resp, "records")) == 0 {
				t.Error("the response lists no records")
			}

			after := must[[]repository.StoredEvent](t)(st.events.ReadAll(ctx, 0, 10000))
			for i := range log {
				if after[i].ID != log[i].ID || after[i].Version != log[i].Version || string(after[i].Data) != string(log[i].Data) || string(after[i].Metadata) != string(log[i].Metadata) {
					t.Fatalf("event %d was rewritten", i)
				}
			}
			for _, evt := range after[len(log):] {
				if evt.EventType == "BranchMergeReverted" {
					continue
				}
				if meta := must[domain.EventMetadata](t)(evt.DecodeMetadata()); meta.RevertsMerge == nil || meta.RevertsMerge.BranchID != s.branch.ID {
					t.Errorf("%s does not name the merge it reverts: %+v", evt.EventType, meta)
				}
			}

			record, ok := mustDo(t, server, http.MethodGet, "/api/v1/branches/"+s.branch.ID.String()+"/compare", "", http.StatusOK)["merge_record"].(map[string]any)
			if !ok || record["reverted_at"] == nil || record["revert_reason"] != "The register was of another parish" {
				t.Errorf("merge record = %+v", record)
			}

			if _, err := repository.RebuildReadModel(ctx, st.events, st.read, st.branches, st.snapshots); err != nil {
				t.Fatalf("rebuild: %v", err)
			}
			compareRows(t, mainRows(t, st.read), before)
			if branch := must[*domain.Branch](t)(st.branches.Get(ctx, s.branch.ID)); branch.RevertedAt == nil {
				t.Error("the rebuild lost when the merge was reverted")
			}
		})
	}
}

// TestRevertMerge_EditCreateDelete (#842): a merge that edits one person,
// creates another and deletes a third is undone for all three.
func TestRevertMerge_EditCreateDelete(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx, main := context.Background(), domain.MainBranchID
			st := backend.setup(t)
			s := &revertScene{restoreTree: newRestoreTree(t, st), written: map[string]bool{}}
			edited, deleted := s.person("Ada"), s.person("Cleo")
			s.fork()
			s.change("Person", domain.NewPersonUpdated(edited, map[string]any{"birth_place": "Hull", "gender": "female"}))
			created := s.change("Person", domain.NewPersonCreated(domain.NewPerson("Bea", "Sample")))
			s.change("Person", domain.NewPersonDeleted(deleted, ""))
			before := mainRows(t, st.read)
			s.merge()

			if _, err := s.h.RevertMerge(ctx, command.RevertMergeInput{BranchID: s.branch.ID}); err != nil {
				t.Fatal(err)
			}
			compareRows(t, mainRows(t, st.read), before)
			person := func(id uuid.UUID) *repository.PersonReadModel {
				return must[*repository.PersonReadModel](t)(st.read.GetPerson(ctx, main, id))
			}
			if a := person(edited); a.BirthPlace != "" || a.Gender == domain.GenderFemale {
				t.Errorf("the edited person = %+v", a)
			}
			if person(created) != nil {
				t.Error("the created person is still there")
			}
			if c := person(deleted); c == nil || c.FullName != "Cleo Sample" {
				t.Errorf("the deleted person = %+v", c)
			}
		})
	}
}

// TestRevertMerge_NameAndPlaces (#842): undoing a rename brings back the text
// the name was imported with, and undoing a photo's move its earlier places.
func TestRevertMerge_NameAndPlaces(t *testing.T) {
	for _, backend := range backends {
		t.Run(backend.name, func(t *testing.T) {
			ctx, main := context.Background(), domain.MainBranchID
			st := backend.setup(t)
			s := &revertScene{restoreTree: newRestoreTree(t, st), written: map[string]bool{}}
			ada := s.person("Ada")
			name := domain.NewPersonName(ada, "Ada", "Sample")
			name.IsPrimary, name.GedcomValue = true, "Ada  /SAMPLE/"
			s.write("Person", domain.NewNameAdded(name))
			residence := s.write("event", domain.LifeEventCreated{BaseEvent: domain.NewBaseEvent(), EventID: uuid.New(), PersonID: &ada, FactType: domain.FactPersonResidence})
			photo := s.write("Media", domain.MediaCreated{
				BaseEvent: domain.NewBaseEvent(), MediaID: uuid.New(), EntityType: "person", EntityID: ada, Title: "Porch",
				MimeType: "image/png", MediaType: domain.MediaPhoto, Filename: "porch.png", FileSize: 3, FileData: []byte("png"),
				FactType: domain.FactPersonResidence, FactID: &residence, MorePlaces: []domain.MediaPlace{{FactType: domain.FactPersonBirth}},
			})
			places := func() string {
				return string(must[[]byte](t)(json.Marshal(must[*repository.MediaReadModel](t)(st.read.GetMedia(ctx, main, photo)).Places())))
			}
			earlier := places()

			s.fork()
			s.change("Person", domain.NameUpdated{BaseEvent: domain.NewBaseEvent(), PersonID: ada, NameID: name.ID, GivenName: "Augusta", Surname: "Sample", IsPrimary: true})
			if err := s.h.WithBranch(s.branch).DeleteLifeEvent(ctx, residence, 1, ""); err != nil {
				t.Fatal(err)
			}
			s.merge()
			if places() == earlier {
				t.Fatal("the merge did not move the photo")
			}

			if _, err := s.h.RevertMerge(ctx, command.RevertMergeInput{BranchID: s.branch.ID}); err != nil {
				t.Fatal(err)
			}
			names := must[[]repository.PersonNameReadModel](t)(st.read.GetPersonNames(ctx, main, ada))
			if len(names) != 1 || names[0].GivenName != "Ada" || names[0].GedcomValue != "Ada  /SAMPLE/" {
				t.Errorf("names = %+v", names)
			}
			if got := places(); got != earlier {
				t.Errorf("places = %s, want %s", got, earlier)
			}
		})
	}
}
