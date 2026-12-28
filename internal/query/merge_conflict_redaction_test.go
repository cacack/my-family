package query

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
)

func roleCtx(role repository.Role) context.Context {
	return repository.ContextWithPrincipal(context.Background(), repository.Principal{Role: role})
}

// compareAs compares the branch as role, reading through the privacy decorator,
// and returns the conflicts by stream and the whole result as JSON.
func (f *branchTestFixture) compareAs(t *testing.T, role repository.Role, branch *domain.Branch) (map[uuid.UUID]MergeConflict, string) {
	t.Helper()
	service := NewBranchService(f.branchStore, f.eventStore, NewHistoryService(f.eventStore, NewPrivacyStore(f.readStore)))
	result, err := service.CompareBranch(roleCtx(role), branch.ID)
	require.NoError(t, err)
	byStream := map[uuid.UUID]MergeConflict{}
	for _, c := range result.Conflicts {
		byStream[c.StreamID] = c
	}
	text, err := json.Marshal(result.Conflicts)
	require.NoError(t, err)
	return byStream, string(text)
}

// A viewer sees the local paths in a media item's files conflict as base names,
// and web URLs whole; an editor sees them as recorded (#2272).
func TestConflictRedaction_LocalFilePaths(t *testing.T) {
	f := newBranchTestFixture(t)
	owner := f.person(t, "Ann", "Example")
	require.NoError(t, f.readStore.SavePerson(f.ctx, domain.MainBranchID, &repository.PersonReadModel{ID: owner, GivenName: "Ann", DeathEvidence: true, Version: 1}))
	photo := uuid.New()
	files := func(path string) []domain.MediaFile {
		return []domain.MediaFile{{Path: path, Translations: []domain.MediaTranslation{{Path: `C:\Users\jane\t.txt`}}}, {Path: "https://example.com/p.png"}}
	}
	f.appendMain(t, photo, domain.NewMediaCreated(&domain.Media{ID: photo, EntityType: "person", EntityID: owner, Title: "Photo", Files: files("/home/jane/base.png")}))
	require.NoError(t, f.readStore.SaveMedia(f.ctx, domain.MainBranchID, &repository.MediaReadModel{ID: photo, EntityType: "person", EntityID: owner, Title: "Photo", Version: 1}))

	branch := f.forkBranch(t, "files")
	f.appendBranch(t, branch, photo, "media", domain.NewMediaUpdated(photo, map[string]any{"files": files("/home/jane/branch.png")}))
	f.appendMain(t, photo, domain.NewMediaUpdated(photo, map[string]any{"files": files("/home/jane/main.png")}))

	conflicts, text := f.compareAs(t, repository.RoleViewer, branch)
	value := fieldValue(t, conflicts[photo], "files")
	for name, got := range map[string]*string{"base": value.BaseValue, "branch": value.BranchValue, "main": value.MainValue} {
		require.NotNil(t, got, name)
		assert.Contains(t, *got, `"`+name+`.png"`)
		assert.Contains(t, *got, `"t.txt"`)
		assert.Contains(t, *got, "https://example.com/p.png")
	}
	assert.NotContains(t, text, "jane")

	conflicts, _ = f.compareAs(t, repository.RoleEditor, branch)
	assert.Contains(t, *fieldValue(t, conflicts[photo], "files").BranchValue, "/home/jane/branch.png")
}

// A viewer's conflict values leave out each linked note, citation and analysis
// they may not see, and say nothing of a value that holds no other; an editor
// sees them all (#2272).
func TestConflictRedaction_LinkedRecords(t *testing.T) {
	f := newBranchTestFixture(t)
	main := domain.MainBranchID
	subject := f.person(t, "Ann", "Example")
	require.NoError(t, f.readStore.SavePerson(f.ctx, main, &repository.PersonReadModel{ID: subject, GivenName: "Ann", DeathEvidence: true, Version: 1}))

	note := func(text string, restriction domain.Restriction) uuid.UUID {
		id := uuid.New()
		f.appendMain(t, id, domain.NewNoteCreated(&domain.Note{ID: id, Text: text}))
		require.NoError(t, f.readStore.SaveNote(f.ctx, main, &repository.NoteReadModel{ID: id, Text: text, Restriction: restriction, Version: 1}))
		return id
	}
	citation := func(title string, restriction domain.Restriction) uuid.UUID {
		source := &repository.SourceReadModel{ID: uuid.New(), Title: title, SourceType: domain.SourceOther, Restriction: restriction, Version: 1}
		require.NoError(t, f.readStore.SaveSource(f.ctx, main, source))
		id := uuid.New()
		require.NoError(t, f.readStore.SaveCitation(f.ctx, main, &repository.CitationReadModel{ID: id, SourceID: source.ID, SourceTitle: title,
			FactType: domain.FactPersonBirth, FactOwnerID: subject, Version: 1}))
		return id
	}
	private := domain.Restriction(domain.RestrictionConfidential)
	openNote, secretNote := note("Open note", ""), note("Secret note", private)
	openCitation, secretCitation := citation("Open register", ""), citation("Secret register", private)

	assoc := uuid.New()
	f.appendMain(t, assoc, domain.NewAssociationCreated(&domain.Association{ID: assoc, PersonID: subject, AssociateID: subject, Role: "witness"}))
	require.NoError(t, f.readStore.SaveAssociation(f.ctx, main, &repository.AssociationReadModel{ID: assoc, PersonID: subject, AssociateID: subject, Role: "witness", Version: 1}))
	analysis := uuid.New()
	f.appendMain(t, analysis, domain.NewEvidenceAnalysisCreated(&domain.EvidenceAnalysis{ID: analysis, FactType: domain.FactPersonBirth, SubjectID: subject}))
	require.NoError(t, f.readStore.SaveEvidenceAnalysis(f.ctx, main, &repository.EvidenceAnalysisReadModel{ID: analysis, FactType: domain.FactPersonBirth, SubjectID: subject, Version: 1}))

	branch := f.forkBranch(t, "links")
	f.appendBranch(t, branch, assoc, "association", domain.NewAssociationUpdated(assoc, map[string]any{"note_ids": []uuid.UUID{openNote, secretNote}}))
	f.appendMain(t, assoc, domain.NewAssociationUpdated(assoc, map[string]any{"note_ids": []uuid.UUID{secretNote}}))
	f.appendBranch(t, branch, analysis, "EvidenceAnalysis", domain.NewEvidenceAnalysisUpdated(analysis, map[string]any{"citation_ids": []uuid.UUID{secretCitation, openCitation}}))
	f.appendMain(t, analysis, domain.NewEvidenceAnalysisUpdated(analysis, map[string]any{"citation_ids": []uuid.UUID{secretCitation}}))

	conflicts, text := f.compareAs(t, repository.RoleViewer, branch)
	notes := fieldValue(t, conflicts[assoc], "note_ids")
	assert.Equal(t, ptr("Open note"), notes.BranchValue)
	assert.Nil(t, notes.MainValue)
	citations := fieldValue(t, conflicts[analysis], "citation_ids")
	require.NotNil(t, citations.BranchValue)
	assert.Contains(t, *citations.BranchValue, "Open register")
	assert.Nil(t, citations.MainValue)
	assert.NotContains(t, text, "Secret")
	assert.NotContains(t, text, secretNote.String())
	assert.NotContains(t, text, secretCitation.String())

	conflicts, _ = f.compareAs(t, repository.RoleEditor, branch)
	assert.Equal(t, ptr("Open note; Secret note"), fieldValue(t, conflicts[assoc], "note_ids").BranchValue)
	assert.Contains(t, *fieldValue(t, conflicts[analysis], "citation_ids").MainValue, "Secret register")
}

// Each field that names records other than people and families hides one that
// does not resolve, and shows one the reader may see. People and families are
// left to their placeholder names.
func TestRedaction_HiddenReferences(t *testing.T) {
	tr := newRedactorTree(t)
	ctx := strictViewerCtx(false)
	for field, ref := range referenceFields {
		gone := uuid.New()
		refs := map[uuid.UUID][]string{gone: ref.types, tr.dead: ref.types, tr.living: ref.types}
		wantHidden := false
		for _, entityType := range ref.types {
			if entityType != entityTypePerson && entityType != entityTypeFamily {
				wantHidden = true
				refs[tr.records[entityType]] = ref.types
			}
		}
		hidden, err := tr.redactor.redaction(ctx, mainScope).hiddenReferences(ctx, refs)
		require.NoError(t, err, field)
		assert.Equal(t, wantHidden, hidden[gone], "%s: a record that does not resolve", field)
		for _, entityType := range ref.types {
			if id, ok := tr.records[entityType]; ok {
				assert.False(t, hidden[id], "%s: a shown %s", field, entityType)
			}
		}
		if strings.HasPrefix(field, "fact") || !wantHidden {
			assert.False(t, hidden[tr.dead] || hidden[tr.living], "%s: a person", field)
		}
	}
	hidden, err := tr.redactor.redaction(roleCtx(repository.RoleOwner), mainScope).hiddenReferences(ctx, map[uuid.UUID][]string{uuid.New(): {entityTypeNote}})
	require.NoError(t, err)
	assert.Empty(t, hidden, "an owner sees everything")
}
