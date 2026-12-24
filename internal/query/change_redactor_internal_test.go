package query

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// redactorTree is a dead and a living person, a family of the two, and one
// record of every other type the redactor checks, attached to the dead
// person where it has an owner, saved straight into a memory store.
type redactorTree struct {
	redactor     changeRedactor
	dead, living uuid.UUID
	family       uuid.UUID
	records      map[string]uuid.UUID // by history entity type
}

func newRedactorTree(t *testing.T) *redactorTree {
	t.Helper()
	ctx := context.Background()
	raw := memory.NewReadModelStore()
	main := domain.MainBranchID
	now := time.Now().UTC()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	tr := &redactorTree{redactor: redactorFor(NewPrivacyStore(raw)), records: map[string]uuid.UUID{}}
	person := func(given string, dead bool) uuid.UUID {
		p := &repository.PersonReadModel{ID: uuid.New(), GivenName: given, FullName: given, DeathEvidence: dead, Version: 1, UpdatedAt: now}
		must(raw.SavePerson(ctx, main, p))
		return p.ID
	}
	tr.dead, tr.living = person("Dora", true), person("Lena", false)
	dora, err := raw.GetPerson(ctx, main, tr.dead)
	must(err)
	dora.BirthPlace = "Boston, MA"
	must(raw.SavePerson(ctx, main, dora))
	tr.family = uuid.New()
	must(raw.SaveFamily(ctx, main, &repository.FamilyReadModel{ID: tr.family, Partner1ID: &tr.dead, Partner2ID: &tr.living, Version: 1, UpdatedAt: now}))

	id := func(entityType string) uuid.UUID {
		tr.records[entityType] = uuid.New()
		return tr.records[entityType]
	}
	must(raw.SaveSource(ctx, main, &repository.SourceReadModel{ID: id(entityTypeSource), Title: "Register", SourceType: domain.SourceOther, Version: 1, UpdatedAt: now}))
	must(raw.SaveCitation(ctx, main, &repository.CitationReadModel{ID: id(entityTypeCitation), SourceID: tr.records[entityTypeSource],
		FactType: domain.FactPersonBirth, FactOwnerID: tr.dead, Version: 1, CreatedAt: now}))
	must(raw.SaveMedia(ctx, main, &repository.MediaReadModel{ID: id(entityTypeMedia), EntityType: "person", EntityID: tr.dead, Title: "Photo", Version: 1, UpdatedAt: now}))
	must(raw.SaveNote(ctx, main, &repository.NoteReadModel{ID: id(entityTypeNote), Text: "note", Version: 1, UpdatedAt: now}))
	must(raw.SaveSubmitter(ctx, &repository.SubmitterReadModel{ID: id(entityTypeSubmitter), Name: "Researcher", Version: 1, UpdatedAt: now}))
	must(raw.SaveRepository(ctx, &repository.RepositoryReadModel{ID: id(entityTypeRepository), Name: "Archive", Version: 1, UpdatedAt: now}))
	must(raw.SaveAssociation(ctx, main, &repository.AssociationReadModel{ID: id(entityTypeAssociation), PersonID: tr.dead, AssociateID: tr.dead, Role: "witness", Version: 1, UpdatedAt: now}))
	must(raw.SaveEvent(ctx, main, &repository.EventReadModel{ID: id(entityTypeLifeEvent), OwnerType: "person", OwnerID: tr.dead, FactType: domain.FactPersonBurial, Version: 1, CreatedAt: now}))
	must(raw.SaveAttribute(ctx, main, &repository.AttributeReadModel{ID: id(entityTypeAttribute), PersonID: tr.dead, FactType: domain.FactPersonOccupation, Value: "Smith", Version: 1, CreatedAt: now}))
	must(raw.SaveLDSOrdinance(ctx, &repository.LDSOrdinanceReadModel{ID: id(entityTypeLDSOrdinance), Type: domain.LDSBaptism, PersonID: &tr.dead, Version: 1, UpdatedAt: now}))
	must(raw.SaveEvidenceAnalysis(ctx, main, &repository.EvidenceAnalysisReadModel{ID: id(entityTypeEvidenceAnalysis), FactType: domain.FactPersonBirth, SubjectID: tr.dead, Version: 1, CreatedAt: now, UpdatedAt: now}))
	must(raw.SaveEvidenceConflict(ctx, main, &repository.EvidenceConflictReadModel{ID: id(entityTypeEvidenceConflict), FactType: domain.FactPersonBirth, SubjectID: tr.dead, Status: domain.ConflictStatusOpen, Version: 1, CreatedAt: now, UpdatedAt: now}))
	must(raw.SaveResearchLog(ctx, main, &repository.ResearchLogReadModel{ID: id(entityTypeResearchLog), SubjectID: tr.dead, SubjectType: "person", Version: 1, CreatedAt: now, UpdatedAt: now}))
	must(raw.SaveProofSummary(ctx, main, &repository.ProofSummaryReadModel{ID: id(entityTypeProofSummary), FactType: domain.FactPersonBirth, SubjectID: tr.dead, Version: 1, CreatedAt: now, UpdatedAt: now}))
	must(raw.SaveDuplicateDismissal(ctx, main, &repository.DuplicateDismissalReadModel{ID: id(entityTypeDuplicatePair), Person1ID: tr.dead, Person2ID: tr.dead, CreatedAt: now, UpdatedAt: now}))
	// A place resolves from its use: Dora's birth place.
	tr.records[entityTypePlace] = repository.PlaceID("boston,ma")
	return tr
}

func strictViewerCtx(anonymous bool) context.Context {
	settings := repository.DefaultTreeSettings()
	settings.ViewersSeeLiving = false
	return repository.ContextWithTreeSettings(
		repository.ContextWithPrincipal(context.Background(), repository.Principal{Role: repository.RoleViewer, Anonymous: anonymous}), settings)
}

var mainScope = []domain.BranchID{domain.MainBranchID}

// Every record type the history knows resolves and is shown when it belongs
// to a dead person; one that does not resolve, or of a type the history does
// not know, is not.
func TestChangeRedactor_RecordShownForEveryType(t *testing.T) {
	tr := newRedactorTree(t)
	ctx := strictViewerCtx(false)
	v, _ := tr.redactor.privacy(ctx)
	if len(tr.records) != len(recordGetters) {
		t.Fatalf("the tree has %d record types, the redactor checks %d", len(tr.records), len(recordGetters))
	}
	check := tr.redactor.check(v, mainScope)
	for entityType, id := range tr.records {
		if shown, err := check.shown(ctx, entityType, id); err != nil || !shown {
			t.Errorf("%s of the dead person: shown = %v, %v; want shown", entityType, shown, err)
		}
		if shown, err := check.shown(ctx, entityType, uuid.New()); err != nil || shown {
			t.Errorf("unresolved %s: shown = %v, %v; want hidden", entityType, shown, err)
		}
	}
	for _, c := range []struct {
		entityType string
		id         uuid.UUID
		want       bool
	}{
		{entityTypePerson, tr.dead, true},
		{entityTypePerson, tr.living, false},
		{entityTypeFamily, tr.family, false},
		{entityTypeFamily, uuid.New(), false},
		{entityTypeBranch, uuid.New(), true},
		{"unknown", tr.dead, false},
	} {
		if shown, err := check.shown(ctx, c.entityType, c.id); err != nil || shown != c.want {
			t.Errorf("%s %s: shown = %v, %v; want %v", c.entityType, c.id, shown, err, c.want)
		}
	}
	for _, c := range []struct {
		subjectType string
		id          uuid.UUID
		want        bool
	}{{"", tr.dead, true}, {"", tr.family, false}, {"", tr.living, false}, {"person", tr.living, false}} {
		if shown, err := check.subjectShown(ctx, c.subjectType, c.id); err != nil || shown != c.want {
			t.Errorf("subject %q %s: shown = %v, %v; want %v", c.subjectType, c.id, shown, err, c.want)
		}
	}
}

// Change entries about a protected record, or under a protected parent, are
// dropped; a merged-away person is the placeholder; a visitor does not see
// who made a change. A principal who sees everything gets entries as they
// were, and so does a service that does not read through the decorator.
func TestChangeRedactor_Entries(t *testing.T) {
	tr := newRedactorTree(t)
	user, name := "user-1", "Researcher One"
	parent := tr.living
	entries := []ChangeEntry{
		{EntityType: entityTypePerson, EntityID: tr.dead, UserID: &user, UserName: &name,
			Changes: map[string]FieldChange{mergedPersonField: {NewValue: "Lena"}}},
		{EntityType: entityTypePerson, EntityID: tr.living},
		{EntityType: entityTypeLifeEvent, EntityID: tr.records[entityTypeLifeEvent], ParentEntityType: entityTypePerson, ParentEntityID: &parent},
		{EntityType: entityTypeBranch, EntityID: uuid.New()},
	}

	for _, anonymous := range []bool{false, true} {
		got, err := tr.redactor.entries(strictViewerCtx(anonymous), mainScope, entries)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].EntityID != tr.dead || got[1].EntityType != entityTypeBranch {
			t.Fatalf("anonymous %v: entries = %+v, want the dead person's and the branch's", anonymous, got)
		}
		if got[0].Changes[mergedPersonField].NewValue != repository.PlaceholderGivenName {
			t.Errorf("merged person = %v, want the placeholder", got[0].Changes[mergedPersonField])
		}
		if (got[0].UserID == nil) != anonymous || (got[0].UserName == nil) != anonymous {
			t.Errorf("anonymous %v: attribution = %v %v", anonymous, got[0].UserID, got[0].UserName)
		}
	}
	if entries[0].Changes[mergedPersonField].NewValue != "Lena" {
		t.Error("redacting changed the caller's entries")
	}

	editor := repository.ContextWithPrincipal(context.Background(), repository.Principal{Role: repository.RoleEditor})
	for name, r := range map[string]changeRedactor{"editor": tr.redactor, "real store": redactorFor(memory.NewReadModelStore())} {
		ctx := editor
		if name == "real store" {
			ctx = strictViewerCtx(true)
		}
		if got, err := r.entries(ctx, mainScope, entries); err != nil || len(got) != len(entries) {
			t.Errorf("%s: entries = %d, %v; want all %d", name, len(got), err, len(entries))
		}
		if r.placeholderUnresolved(ctx) {
			t.Errorf("%s: unresolved people named as the placeholder", name)
		}
	}
	if !tr.redactor.placeholderUnresolved(strictViewerCtx(false)) {
		t.Error("viewer without living: unresolved people not named as the placeholder")
	}
}

// A media item's files change, as eventFields decodes it from the payload,
// shows a reader below editor each local path as its base name and a web
// URL whole; an editor sees it as recorded (#1678). A value that is not file
// references is dropped.
func TestChangeRedactor_MediaFilePaths(t *testing.T) {
	tr := newRedactorTree(t)
	recorded := []any{
		map[string]any{"path": "/home/jane/Genealogy/p.png", "translations": []any{map[string]any{"path": `C:\Users\jane\p.txt`, "format": "text/plain"}}},
		map[string]any{"path": "https://example.com/p.png"},
	}
	entries := []ChangeEntry{
		{EntityType: entityTypeMedia, EntityID: tr.records[entityTypeMedia],
			Changes: map[string]FieldChange{mediaFilesField: {OldValue: "not files", NewValue: recorded}, "title": {NewValue: "Photo"}}},
	}
	want := []domain.MediaFile{
		{Path: "p.png", Translations: []domain.MediaTranslation{{Path: "p.txt", Format: "text/plain"}}},
		{Path: "https://example.com/p.png"},
	}
	viewer := repository.ContextWithPrincipal(context.Background(), repository.Principal{Role: repository.RoleViewer})
	for name, ctx := range map[string]context.Context{"viewer": viewer, "visitor": strictViewerCtx(true)} {
		got, err := tr.redactor.entries(ctx, mainScope, entries)
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: entries = %+v, %v", name, got, err)
		}
		files := got[0].Changes[mediaFilesField]
		if !reflect.DeepEqual(files.NewValue, want) || files.OldValue != nil {
			t.Errorf("%s: files change = %+v, want new %+v and no old", name, files, want)
		}
		if got[0].Changes["title"].NewValue != "Photo" {
			t.Errorf("%s: title change = %+v", name, got[0].Changes["title"])
		}
	}
	if !reflect.DeepEqual(entries[0].Changes[mediaFilesField].NewValue, recorded) {
		t.Error("redacting changed the caller's entries")
	}
	editor := repository.ContextWithPrincipal(context.Background(), repository.Principal{Role: repository.RoleEditor})
	if got, err := tr.redactor.entries(editor, mainScope, entries); err != nil || !reflect.DeepEqual(got, entries) {
		t.Errorf("editor: entries = %+v, %v; want them as recorded", got, err)
	}
}

// A photo tag's history is shown when its photo is shown and its person, if
// any, is shown in full; an entry moving a tag from a protected person names
// that person, so it is dropped even when the tag's person now is shown.
func TestChangeRedactor_MediaTags(t *testing.T) {
	tr := newRedactorTree(t)
	ctx := strictViewerCtx(false)
	raw := tr.redactor.store.inner
	main := domain.MainBranchID
	livingPhoto := uuid.New()
	if err := raw.SaveMedia(context.Background(), main, &repository.MediaReadModel{ID: livingPhoto, EntityType: "person", EntityID: tr.living, Title: "Photo", Version: 1}); err != nil {
		t.Fatal(err)
	}
	tag := func(mediaID uuid.UUID, personID *uuid.UUID) uuid.UUID {
		t.Helper()
		row := &repository.MediaTagReadModel{ID: uuid.New(), MediaID: mediaID, PersonID: personID, Version: 1}
		if err := raw.SaveMediaTag(context.Background(), main, row); err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	photo := tr.records[entityTypeMedia]
	deadTag, livingTag, unknownTag := tag(photo, &tr.dead), tag(photo, &tr.living), tag(photo, nil)
	hiddenPhotoTag := tag(livingPhoto, nil)

	v, _ := tr.redactor.privacy(ctx)
	check := tr.redactor.check(v, mainScope)
	for name, c := range map[string]struct {
		id   uuid.UUID
		want bool
	}{
		"dead person's tag":       {deadTag, true},
		"unknown face":            {unknownTag, true},
		"living person's tag":     {livingTag, false},
		"tag on a hidden photo":   {hiddenPhotoTag, false},
		"tag that does not exist": {uuid.New(), false},
	} {
		if shown, err := check.shown(ctx, entityTypeMediaTag, c.id); err != nil || shown != c.want {
			t.Errorf("%s: shown = %v, %v; want %v", name, shown, err, c.want)
		}
	}

	dead, living := tr.dead.String(), tr.living.String()
	parent := tr.dead
	entries := []ChangeEntry{
		{EntityType: entityTypeMediaTag, EntityID: deadTag, ParentEntityType: entityTypePerson, ParentEntityID: &parent,
			Changes: map[string]FieldChange{mediaTagPersonField: {OldValue: nil, NewValue: dead}}},
		{EntityType: entityTypeMediaTag, EntityID: deadTag, ParentEntityType: entityTypePerson, ParentEntityID: &parent,
			Changes: map[string]FieldChange{mediaTagPersonField: {OldValue: living, NewValue: dead}}},
		{EntityType: entityTypeMediaTag, EntityID: deadTag, ParentEntityType: entityTypePerson, ParentEntityID: &parent,
			Changes: map[string]FieldChange{mediaTagPersonField: {OldValue: "not an id", NewValue: dead}}},
		{EntityType: entityTypeMediaTag, EntityID: livingTag},
	}
	got, err := tr.redactor.entries(ctx, mainScope, entries)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Changes[mediaTagPersonField].OldValue != nil {
		t.Errorf("entries = %+v, want only the tag naming the dead person alone", got)
	}
}

// The merge review, restore points, changed facts and the research archive
// keep only what is about a shown record; a visitor does not see who merged.
func TestChangeRedactor_OtherOutputs(t *testing.T) {
	tr := newRedactorTree(t)
	ctx := strictViewerCtx(true)

	conflicts, err := tr.redactor.conflicts(ctx, mainScope, []MergeConflict{
		{StreamID: tr.dead, EntityType: entityTypePerson}, {StreamID: tr.living, EntityType: entityTypePerson},
	})
	if err != nil || len(conflicts) != 1 || conflicts[0].StreamID != tr.dead {
		t.Errorf("conflicts = %+v, %v; want the dead person's", conflicts, err)
	}

	record := &MergeRecord{MergedBy: "user-1", MergedByName: "Researcher One", RevertedBy: "user-2", RevertedByName: "Researcher Two",
		Decisions:  []MergeRecordDecision{{StreamID: tr.dead, EntityType: entityTypePerson}, {StreamID: tr.living, EntityType: entityTypePerson}},
		Exclusions: []MergeRecordExclusion{{StreamID: tr.living, EntityType: entityTypePerson}, {StreamID: tr.dead, EntityType: entityTypePerson}},
	}
	if err := tr.redactor.mergeRecord(ctx, mainScope, record); err != nil {
		t.Fatal(err)
	}
	if record.MergedBy != "" || record.MergedByName != "" || record.RevertedBy != "" || record.RevertedByName != "" || len(record.Decisions) != 1 || len(record.Exclusions) != 1 ||
		record.Decisions[0].StreamID != tr.dead || record.Exclusions[0].StreamID != tr.dead {
		t.Errorf("merge record = %+v, want the dead person's decision and exclusion and no attribution", record)
	}
	if err := tr.redactor.mergeRecord(ctx, mainScope, nil); err != nil {
		t.Errorf("nil merge record: %v", err)
	}

	if got := tr.redactor.streams(ctx, []uuid.UUID{tr.dead, tr.living}, []ChangeEntry{{EntityID: tr.dead}}); len(got) != 1 || got[0] != tr.dead {
		t.Errorf("streams = %v, want the dead person's", got)
	}

	points := &RestorePointsResult{RestorePoints: []RestorePoint{{Version: 1}}, TotalCount: 1, Limit: 20}
	for id, want := range map[uuid.UUID]int{tr.dead: 1, tr.living: 0} {
		got, err := tr.redactor.restorePoints(ctx, entityTypePerson, id, points)
		if err != nil || len(got.RestorePoints) != want || got.TotalCount != want || got.Limit != 20 {
			t.Errorf("restore points of %s = %+v, %v; want %d", id, got, err, want)
		}
	}

	// The person merged in no longer resolves, so they are named as the
	// placeholder, and the points passed in are left as they were.
	merged := &RestorePointsResult{TotalCount: 2, RestorePoints: []RestorePoint{
		{Version: 2, Action: actionMerged, Summary: "merged with Lena"}, {Version: 1, Action: actionCreated, Summary: "created Dora"},
	}}
	redacted, err := tr.redactor.restorePoints(ctx, entityTypePerson, tr.dead, merged)
	if err != nil || len(redacted.RestorePoints) != 2 || redacted.TotalCount != 2 ||
		redacted.RestorePoints[0].Summary != "merged with "+repository.PlaceholderGivenName ||
		redacted.RestorePoints[1].Summary != "created Dora" {
		t.Errorf("merge restore points = %+v, %v; want the merged person as the placeholder", redacted, err)
	}
	if merged.RestorePoints[0].Summary != "merged with Lena" {
		t.Errorf("redaction changed its input: %+v", merged)
	}

	facts, err := tr.redactor.changedFacts(ctx, mainScope, []ChangedFact{
		{SubjectType: entityTypePerson, SubjectID: tr.living}, {SubjectType: entityTypePerson, SubjectID: tr.dead},
	})
	if err != nil || len(facts) != 1 || facts[0].SubjectID != tr.dead {
		t.Errorf("changed facts = %+v, %v; want the dead person's", facts, err)
	}

	archive := &BranchResearchArchive{
		ResearchLogs: []ArchivedResearchLog{{ResearchLogEntry: ResearchLogEntry{SubjectID: tr.dead, SubjectType: "person"}},
			{ResearchLogEntry: ResearchLogEntry{SubjectID: tr.living, SubjectType: "person"}}},
		EvidenceAnalyses: []ArchivedEvidenceAnalysis{{EvidenceAnalysis: EvidenceAnalysis{SubjectID: tr.living}},
			{EvidenceAnalysis: EvidenceAnalysis{SubjectID: tr.dead}}},
		ProofSummaries: []ArchivedProofSummary{{ProofSummaryResult: ProofSummaryResult{SubjectID: uuid.New()}}},
	}
	if err := tr.redactor.archive(ctx, mainScope, archive); err != nil {
		t.Fatal(err)
	}
	if len(archive.ResearchLogs) != 1 || archive.ResearchLogs[0].SubjectID != tr.dead || len(archive.EvidenceAnalyses) != 1 ||
		archive.EvidenceAnalyses[0].SubjectID != tr.dead || len(archive.ProofSummaries) != 0 {
		t.Errorf("archive = %+v, want only the dead person's research", archive)
	}
}

// A person the read model does not hold is named as the placeholder when
// unresolved people are protected, else from their folded stream.
func TestHistoryDescription_UnresolvedPersonPlaceholder(t *testing.T) {
	id := uuid.New()
	state := newStreamState()
	state.created = true
	state.fields["given_name"], state.fields["surname"] = "Lena", "Gone"
	for _, protect := range []bool{false, true} {
		d := &historyDescription{names: &entityNames{}, states: map[uuid.UUID]*streamState{id: state}, placeholderUnresolved: protect}
		want := "Lena Gone"
		if protect {
			want = repository.PlaceholderGivenName
		}
		if got := d.personLabel(id); got != want {
			t.Errorf("protect %v: personLabel = %q, want %q", protect, got, want)
		}
		if got := d.stateLabel(entityTypePerson, id); got != want {
			t.Errorf("protect %v: stateLabel = %q, want %q", protect, got, want)
		}
	}
}

// A protected record's history is empty, total included; a shown one's keeps
// its entries and total.
func TestChangeRedactor_EntityHistory(t *testing.T) {
	tr := newRedactorTree(t)
	ctx := strictViewerCtx(false)
	for id, want := range map[uuid.UUID]int{tr.dead: 1, tr.living: 0} {
		result := &ChangeHistoryResult{Entries: []ChangeEntry{{EntityType: entityTypePerson, EntityID: id}}, TotalCount: 1, Limit: 20}
		got, err := tr.redactor.entityHistory(ctx, mainScope, entityTypePerson, id, result)
		if err != nil || len(got.Entries) != want || got.TotalCount != want || got.Limit != 20 {
			t.Errorf("history of %s = %+v, %v; want %d entries", id, got, err, want)
		}
	}
}

// A merge's skipped streams are checked by their own record, not by whether
// the comparison's capped change list shows them (#1590): with no change
// shown, the dead person's skipped stream stays and the living one's, or one
// of unknown type, is dropped.
func TestChangeRedactor_MergeRecordSkippedStreams(t *testing.T) {
	tr := newRedactorTree(t)
	unknown := uuid.New()
	record := &MergeRecord{
		SkippedStreamIDs: []uuid.UUID{tr.living, tr.dead, unknown},
		skippedTypes:     map[uuid.UUID]string{tr.living: entityTypePerson, tr.dead: entityTypePerson},
	}
	if err := tr.redactor.mergeRecord(strictViewerCtx(false), mainScope, record); err != nil {
		t.Fatal(err)
	}
	if len(record.SkippedStreamIDs) != 1 || record.SkippedStreamIDs[0] != tr.dead {
		t.Errorf("skipped streams = %v, want the dead person's", record.SkippedStreamIDs)
	}
}

// skippedTypes types a skipped stream as the branch's events touched it, else
// as the merge record's decisions and exclusions name it.
func TestSkippedTypes(t *testing.T) {
	touched, decided, excluded, unknown := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	record := &MergeRecord{
		SkippedStreamIDs: []uuid.UUID{touched, decided, excluded, unknown},
		Decisions:        []MergeRecordDecision{{StreamID: decided, EntityType: entityTypeFamily}, {StreamID: touched, EntityType: entityTypeFamily}},
		Exclusions:       []MergeRecordExclusion{{StreamID: excluded, EntityType: entityTypeSource}},
	}
	got := skippedTypes(record, map[uuid.UUID]string{touched: entityTypePerson})
	want := map[uuid.UUID]string{touched: entityTypePerson, decided: entityTypeFamily, excluded: entityTypeSource}
	if !maps.Equal(got, want) {
		t.Errorf("skippedTypes = %v, want %v", got, want)
	}
}

// A citation's changed values and merge conflict values carry Social Security
// numbers masked for a principal below editor, and in full for an editor
// (#1827). Other records' values are left as written.
func TestChangeRedactor_MasksCitationSSNs(t *testing.T) {
	tr := newRedactorTree(t)
	const page, masked = "Number: 123-45-6789; Issue State: Ohio", "Number: ***-**-6789; Issue State: Ohio"
	citation := tr.records[entityTypeCitation]
	entries := []ChangeEntry{
		{EntityType: entityTypeCitation, EntityID: citation, Changes: map[string]FieldChange{
			"page":   {OldValue: "123-45-0000", NewValue: page},
			"fields": {NewValue: map[string]any{"number": "123-45-6789", "list": []any{"987-65-4321"}, "count": 3.0}},
			"quoted": {NewValue: map[string]string{"text": "123-45-6789"}},
		}},
		{EntityType: entityTypeAttribute, EntityID: tr.records[entityTypeAttribute], Changes: map[string]FieldChange{"value": {NewValue: page}}},
	}
	value := page
	conflicts := []MergeConflict{
		{StreamID: citation, EntityType: entityTypeCitation, FieldValues: []MergeConflictField{{Field: "page", BranchValue: &value}}},
		{StreamID: tr.records[entityTypeAttribute], EntityType: entityTypeAttribute, FieldValues: []MergeConflictField{{Field: "value", MainValue: &value}}},
	}
	editor := repository.ContextWithPrincipal(context.Background(), repository.Principal{Role: repository.RoleEditor})
	viewer := repository.ContextWithPrincipal(context.Background(), repository.Principal{Role: repository.RoleViewer})

	for name, ctx := range map[string]context.Context{"viewer": viewer, "visitor": strictViewerCtx(true), "editor": editor} {
		wantPage, wantField, wantList, wantQuoted := masked, "***-**-6789", "***-**-4321", "***-**-6789"
		if name == "editor" {
			wantPage, wantField, wantList, wantQuoted = page, "123-45-6789", "987-65-4321", "123-45-6789"
		}
		got, err := tr.redactor.entries(ctx, mainScope, entries)
		if err != nil || len(got) != 2 {
			t.Fatalf("%s: entries = %+v, %v", name, got, err)
		}
		changes := got[0].Changes
		fields := changes["fields"].NewValue.(map[string]any)
		if changes["page"].NewValue != wantPage || fields["number"] != wantField || fields["list"].([]any)[0] != wantList ||
			fields["count"] != 3.0 || changes["quoted"].NewValue.(map[string]string)["text"] != wantQuoted {
			t.Errorf("%s: citation changes = %+v", name, changes)
		}
		if name != "editor" && changes["page"].OldValue != "***-**-0000" {
			t.Errorf("%s: old page = %v, want it masked", name, changes["page"].OldValue)
		}
		if got[1].Changes["value"].NewValue != page {
			t.Errorf("%s: an attribute's value = %v, want it as written", name, got[1].Changes["value"].NewValue)
		}

		shown, err := tr.redactor.conflicts(ctx, mainScope, conflicts)
		if err != nil || len(shown) != 2 {
			t.Fatalf("%s: conflicts = %+v, %v", name, shown, err)
		}
		if *shown[0].FieldValues[0].BranchValue != wantPage || shown[0].FieldValues[0].MainValue != nil || *shown[1].FieldValues[0].MainValue != page {
			t.Errorf("%s: conflict values = %+v / %+v", name, shown[0].FieldValues, shown[1].FieldValues)
		}
	}
	if entries[0].Changes["page"].NewValue != page || value != page {
		t.Error("masking changed the caller's entries")
	}
}

// prime answers shown for people and families with batch reads and must
// agree with the per-record check, for visible, protected and unknown
// records, on the mainline and in a comparison's two scopes, where a record
// only the branch holds still resolves.
func TestShownCheck_PrimeAgreesWithRecordShown(t *testing.T) {
	tr := newRedactorTree(t)
	ctx := strictViewerCtx(false)
	v, active := tr.redactor.privacy(ctx)
	if !active {
		t.Fatal("a strict viewer's privacy is not active")
	}
	raw := tr.redactor.store.inner
	branch := domain.BranchID(uuid.New())
	onBranch := &repository.PersonReadModel{ID: uuid.New(), GivenName: "Bea", FullName: "Bea", DeathEvidence: true, Version: 1}
	if err := raw.SavePerson(context.Background(), branch, onBranch); err != nil {
		t.Fatal(err)
	}
	deadFamily := uuid.New()
	if err := raw.SaveFamily(context.Background(), domain.MainBranchID, &repository.FamilyReadModel{ID: deadFamily, Partner1ID: &tr.dead, Version: 1}); err != nil {
		t.Fatal(err)
	}
	keys := []shownKey{
		{entityTypePerson, tr.dead}, {entityTypePerson, tr.living}, {entityTypePerson, uuid.New()}, {entityTypePerson, onBranch.ID},
		{entityTypeFamily, tr.family}, {entityTypeFamily, deadFamily}, {entityTypeFamily, uuid.New()},
		{entityTypeSource, tr.records[entityTypeSource]},
	}
	for name, scopes := range map[string][]domain.BranchID{"main": mainScope, "comparison": {branch, domain.MainBranchID}} {
		primed := tr.redactor.check(v, scopes)
		if err := primed.prime(ctx, keys); err != nil {
			t.Fatal(err)
		}
		if _, ok := primed.memo[keys[len(keys)-1]]; ok {
			t.Errorf("%s: prime answered a source, which it leaves to shown", name)
		}
		for _, key := range keys {
			want, err := tr.redactor.check(v, scopes).shown(ctx, key.entityType, key.id)
			if err != nil {
				t.Fatal(err)
			}
			got, err := primed.shown(ctx, key.entityType, key.id)
			if err != nil || got != want {
				t.Errorf("%s: primed shown(%s %s) = %v, %v; want %v", name, key.entityType, key.id, got, err, want)
			}
		}
		for key, want := range map[shownKey]bool{
			{entityTypePerson, tr.dead}: true, {entityTypePerson, tr.living}: false,
			{entityTypeFamily, deadFamily}: true, {entityTypeFamily, tr.family}: false,
			{entityTypePerson, onBranch.ID}: name == "comparison",
		} {
			if got, _ := primed.shown(ctx, key.entityType, key.id); got != want {
				t.Errorf("%s: shown(%s %s) = %v, want %v", name, key.entityType, key.id, got, want)
			}
		}
	}
}

// One redaction of a comparison reads a record once across its branch
// changes, main changes, conflicts and merge record (#1521), and returns the
// store's error from a batch read.
func TestRedaction_ReadsARecordOnceAcrossAComparison(t *testing.T) {
	tr := newRedactorTree(t)
	ctx := strictViewerCtx(false)
	counting := &countingReadStore{ReadModelStore: tr.redactor.store.inner}
	redactor := redactorFor(NewPrivacyStore(counting))
	person := ChangeEntry{EntityType: entityTypePerson, EntityID: tr.dead}
	family := ChangeEntry{EntityType: entityTypeFamily, EntityID: tr.family}
	record := &MergeRecord{
		Decisions:        []MergeRecordDecision{{StreamID: tr.dead, EntityType: entityTypePerson}},
		Exclusions:       []MergeRecordExclusion{{StreamID: tr.family, EntityType: entityTypeFamily}},
		SkippedStreamIDs: []uuid.UUID{tr.dead},
		skippedTypes:     map[uuid.UUID]string{tr.dead: entityTypePerson},
	}

	x := redactor.redaction(ctx, mainScope)
	branchChanges, err := x.entries(ctx, []ChangeEntry{person, family})
	if err != nil || len(branchChanges) != 1 {
		t.Fatalf("branch changes = %+v, %v; want the dead person's", branchChanges, err)
	}
	if _, err := x.entries(ctx, []ChangeEntry{person, family}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.conflicts(ctx, []MergeConflict{{StreamID: tr.dead, EntityType: entityTypePerson}, {StreamID: tr.family, EntityType: entityTypeFamily}}); err != nil {
		t.Fatal(err)
	}
	if err := x.mergeRecord(ctx, record); err != nil {
		t.Fatal(err)
	}
	// The family and the people (its partners with the person) are each one
	// batch read, the first time they are asked about, and never again.
	if single, batched := counting.counts(); single != 0 || batched != 2 {
		t.Errorf("reads = %d single, %d batched; want 0 and 2", single, batched)
	}

	counting.failAll = errors.New("store down")
	for name, entry := range map[string]ChangeEntry{"family": family, "person": person} {
		if _, err := redactor.entries(ctx, mainScope, []ChangeEntry{entry}); !errors.Is(err, counting.failAll) {
			t.Errorf("%s: entries error = %v, want the store's", name, err)
		}
	}
	if _, err := redactor.conflicts(ctx, mainScope, []MergeConflict{{StreamID: tr.dead, EntityType: entityTypePerson}}); !errors.Is(err, counting.failAll) {
		t.Errorf("conflicts error = %v, want the store's", err)
	}
	if err := redactor.mergeRecord(ctx, mainScope, &MergeRecord{SkippedStreamIDs: record.SkippedStreamIDs, skippedTypes: record.skippedTypes}); !errors.Is(err, counting.failAll) {
		t.Errorf("merge record error = %v, want the store's", err)
	}
}
