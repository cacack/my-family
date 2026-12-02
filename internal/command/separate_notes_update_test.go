package command_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
)

// A repository's notes and a citation's analysis sent back as the one text a
// response gives them (domain.NotesText) keep their several notes apart; an
// edited text is recorded (#1859).
func TestUpdate_KeepsSeparateNotes(t *testing.T) {
	several := "First." + domain.NoteSeparator + "Second."
	shown := domain.NotesText(several)

	t.Run("repository notes", func(t *testing.T) {
		for _, tt := range []struct {
			notes string
			want  []string
		}{{shown, nil}, {shown + " Edited.", []string{"notes"}}} {
			ctx, events, _, handler := newTestHandler()
			created, err := handler.CreateRepository(ctx, command.CreateRepositoryInput{Name: "Archive", Notes: several})
			if err != nil {
				t.Fatalf("CreateRepository: %v", err)
			}
			if _, err := handler.UpdateRepository(ctx, command.UpdateRepositoryInput{
				ID: created.ID, Name: ptr("Archive"), Notes: command.Set(tt.notes), Version: created.Version,
			}); err != nil {
				t.Fatalf("UpdateRepository: %v", err)
			}
			checkRecorded(t, events, created.ID, int(created.Version), tt.want)
		}
	})

	t.Run("citation analysis", func(t *testing.T) {
		for _, tt := range []struct {
			analysis string
			want     []string
		}{{shown, nil}, {shown + " Edited.", []string{"analysis"}}} {
			ctx, events, _, handler := newTestHandler()
			source, err := handler.CreateSource(ctx, command.CreateSourceInput{SourceType: "census", Title: "1880 Census"})
			if err != nil {
				t.Fatalf("CreateSource: %v", err)
			}
			created, err := handler.CreateCitation(ctx, command.CreateCitationInput{
				SourceID: source.ID, FactType: "person_birth", FactOwnerID: uuid.New(), Analysis: several,
			})
			if err != nil {
				t.Fatalf("CreateCitation: %v", err)
			}
			if _, err := handler.UpdateCitation(ctx, command.UpdateCitationInput{
				ID: created.ID, Analysis: command.Set(tt.analysis), Version: created.Version,
			}); err != nil {
				t.Fatalf("UpdateCitation: %v", err)
			}
			checkRecorded(t, events, created.ID, int(created.Version), tt.want)
		}
	})
}
