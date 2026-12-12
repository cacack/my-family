package command_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
)

// tagFixture is a branch fixture holding two people and a 100x100 photo of
// the first.
type tagFixture struct {
	f            *branchFixture
	ada, charles uuid.UUID
	photo        uuid.UUID
}

func newTagFixture(t *testing.T) tagFixture {
	t.Helper()
	ctx := context.Background()
	f := newBranchFixture()
	person := func(given string) uuid.UUID {
		res, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: given, Surname: "Example"})
		if err != nil {
			t.Fatalf("CreatePerson(%s) failed: %v", given, err)
		}
		return res.ID
	}
	tf := tagFixture{f: f, ada: person("Ada"), charles: person("Charles")}
	photo, err := f.handler.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: tf.ada, Title: "Group", MediaType: "photo", Filename: "group.jpg", FileData: createTestJPEG(),
	})
	if err != nil {
		t.Fatalf("UploadMedia failed: %v", err)
	}
	tf.photo = photo.ID
	return tf
}

func (tf tagFixture) tag(t *testing.T, h *command.Handler, person *uuid.UUID) *command.CreateMediaTagResult {
	t.Helper()
	res, err := h.CreateMediaTag(context.Background(), command.CreateMediaTagInput{MediaID: tf.photo, PersonID: person, Left: 10, Top: 10})
	if err != nil {
		t.Fatalf("CreateMediaTag failed: %v", err)
	}
	return res
}

func TestCreateMediaTag_Refusals(t *testing.T) {
	tf := newTagFixture(t)
	ctx := context.Background()
	h := tf.f.handler
	sixty, ten := 60, 10
	missing := uuid.New()

	pdf, err := h.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: tf.ada, Title: "Letter", MediaType: "document", Filename: "letter.pdf",
		FileData: []byte("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n1 0 obj\n<<>>\nendobj\ntrailer\n<<>>\n%%EOF\n"),
	})
	if err != nil {
		t.Fatalf("upload PDF: %v", err)
	}

	tests := []struct {
		name  string
		input command.CreateMediaTagInput
		want  error
	}{
		{"no such photo", command.CreateMediaTagInput{MediaID: uuid.New()}, command.ErrMediaNotFound},
		{"not an image", command.CreateMediaTagInput{MediaID: pdf.ID}, command.ErrInvalidInput},
		{"no such person", command.CreateMediaTagInput{MediaID: tf.photo, PersonID: &missing}, command.ErrInvalidInput},
		{"negative left", command.CreateMediaTagInput{MediaID: tf.photo, Left: -1}, command.ErrInvalidInput},
		{"corner outside", command.CreateMediaTagInput{MediaID: tf.photo, Left: 100}, command.ErrInvalidInput},
		{"past the right edge", command.CreateMediaTagInput{MediaID: tf.photo, Left: 50, Width: &sixty}, command.ErrInvalidInput},
		{"past the bottom edge", command.CreateMediaTagInput{MediaID: tf.photo, Top: 95, Height: &ten}, command.ErrInvalidInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := h.CreateMediaTag(ctx, tt.input); !errors.Is(err, tt.want) {
				t.Errorf("CreateMediaTag = %v, want %v", err, tt.want)
			}
		})
	}
}

// An imported item names a file the app does not hold, so only the box's own
// rules are checked, and a 5.5.1 FORM jpg is an image (ADR-015 §1).
func TestCreateMediaTag_PathOnlyPhoto(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()
	if _, err := f.handler.ImportGedcom(ctx, command.ImportGedcomInput{Reader: strings.NewReader(mediaReferenceGedcom)}); err != nil {
		t.Fatalf("import: %v", err)
	}
	items, err := f.readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(items) != 1 {
		t.Fatalf("imported media = %v, %v; want one", items, err)
	}
	res, err := f.handler.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: items[0].ID, Left: 5000, Top: 5000})
	if err != nil {
		t.Fatalf("CreateMediaTag on a path-only photo = %v, want accepted", err)
	}
	if res.Version != 1 {
		t.Errorf("version = %d, want 1", res.Version)
	}
}

func TestUpdateMediaTag(t *testing.T) {
	tf := newTagFixture(t)
	ctx := context.Background()
	h := tf.f.handler
	created := tf.tag(t, h, &tf.ada)
	get := func() *repository.MediaTagReadModel {
		t.Helper()
		tag, err := tf.f.readStore.GetMediaTag(ctx, domain.MainBranchID, created.ID)
		if err != nil || tag == nil {
			t.Fatalf("GetMediaTag = %v, %v", tag, err)
		}
		return tag
	}

	// Sending the current values back changes nothing.
	left := 10
	same, err := h.UpdateMediaTag(ctx, command.UpdateMediaTagInput{ID: created.ID, PersonID: command.Set(tf.ada), Left: &left, Version: 1})
	if err != nil || same.Version != 1 {
		t.Fatalf("no-op update = %+v, %v; want version 1", same, err)
	}

	top, width := 20, 30
	res, err := h.UpdateMediaTag(ctx, command.UpdateMediaTagInput{
		ID: created.ID, PersonID: command.Set(tf.charles), Top: &top, Width: command.Set(width), Height: command.Set(width), Version: 1,
	})
	if err != nil || res.Version != 2 {
		t.Fatalf("update = %+v, %v; want version 2", res, err)
	}
	if tag := get(); *tag.PersonID != tf.charles || tag.Left != 10 || tag.Top != 20 || *tag.Width != 30 || *tag.Height != 30 {
		t.Errorf("updated tag = %+v", tag)
	}

	res, err = h.UpdateMediaTag(ctx, command.UpdateMediaTagInput{
		ID: created.ID, PersonID: command.Clear[uuid.UUID](), Height: command.Clear[int](), Version: 2,
	})
	if err != nil || res.Version != 3 {
		t.Fatalf("clearing update = %+v, %v; want version 3", res, err)
	}
	if tag := get(); tag.PersonID != nil || tag.Height != nil || *tag.Width != 30 {
		t.Errorf("cleared tag = %+v, want an unknown face to the bottom edge", tag)
	}

	missing, far := uuid.New(), 95
	for _, tt := range []struct {
		name  string
		input command.UpdateMediaTagInput
		want  error
	}{
		{"no such tag", command.UpdateMediaTagInput{ID: uuid.New(), Version: 1}, command.ErrMediaTagNotFound},
		{"stale version", command.UpdateMediaTagInput{ID: created.ID, Left: &far, Version: 2}, repository.ErrConcurrencyConflict},
		{"no such person", command.UpdateMediaTagInput{ID: created.ID, PersonID: command.Set(missing), Version: 3}, command.ErrInvalidInput},
		{"box past the edge", command.UpdateMediaTagInput{ID: created.ID, Left: &far, Version: 3}, command.ErrInvalidInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := h.UpdateMediaTag(ctx, tt.input); !errors.Is(err, tt.want) {
				t.Errorf("UpdateMediaTag = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDeleteMediaTag(t *testing.T) {
	tf := newTagFixture(t)
	ctx := context.Background()
	h := tf.f.handler
	created := tf.tag(t, h, nil)

	if err := h.DeleteMediaTag(ctx, uuid.New(), 1, ""); !errors.Is(err, command.ErrMediaTagNotFound) {
		t.Errorf("delete of no tag = %v, want ErrMediaTagNotFound", err)
	}
	if err := h.DeleteMediaTag(ctx, created.ID, 2, ""); !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Errorf("delete at a stale version = %v, want ErrConcurrencyConflict", err)
	}
	if err := h.DeleteMediaTag(ctx, created.ID, 1, "wrong box"); err != nil {
		t.Fatalf("DeleteMediaTag: %v", err)
	}
	if tag, err := tf.f.readStore.GetMediaTag(ctx, domain.MainBranchID, created.ID); err != nil || tag != nil {
		t.Errorf("deleted tag = %+v, %v; want none", tag, err)
	}
}

// Merging people moves the merged person's tags to the survivor (ADR-015 §2).
func TestMergePersons_MovesTags(t *testing.T) {
	tf := newTagFixture(t)
	ctx := context.Background()
	h := tf.f.handler
	survivorTag := tf.tag(t, h, &tf.ada)
	mergedTag := tf.tag(t, h, &tf.charles)

	ada, _ := tf.f.readStore.GetPerson(ctx, domain.MainBranchID, tf.ada)
	charles, _ := tf.f.readStore.GetPerson(ctx, domain.MainBranchID, tf.charles)
	if _, err := h.MergePersons(ctx, command.MergePersonsInput{
		SurvivorID: tf.ada, MergedID: tf.charles, SurvivorVersion: ada.Version, MergedVersion: charles.Version,
	}); err != nil {
		t.Fatalf("MergePersons: %v", err)
	}

	tags, err := tf.f.readStore.ListMediaTagsForPerson(ctx, domain.MainBranchID, tf.ada)
	if err != nil || len(tags) != 2 || tags[0].ID != survivorTag.ID || tags[1].ID != mergedTag.ID {
		t.Errorf("survivor's tags = %+v, %v; want both boxes", tags, err)
	}
}

// A branch's tag naming a person or photo main no longer has is a merge
// blocker, so the branch's work is never dropped silently (ADR-015 §2).
func TestMergeBranch_TagBlockers(t *testing.T) {
	ctx := context.Background()
	deletePerson := func(t *testing.T, tf tagFixture, id uuid.UUID) {
		t.Helper()
		p, err := tf.f.readStore.GetPerson(ctx, domain.MainBranchID, id)
		if err != nil || p == nil {
			t.Fatalf("GetPerson: %v, %v", p, err)
		}
		if err := tf.f.handler.DeletePerson(ctx, command.DeletePersonInput{ID: id, Version: p.Version}); err != nil {
			t.Fatalf("DeletePerson: %v", err)
		}
	}
	deletePhoto := func(t *testing.T, tf tagFixture) {
		t.Helper()
		m, err := tf.f.readStore.GetMedia(ctx, domain.MainBranchID, tf.photo)
		if err != nil || m == nil {
			t.Fatalf("GetMedia: %v, %v", m, err)
		}
		if err := tf.f.handler.DeleteMedia(ctx, tf.photo, m.Version, ""); err != nil {
			t.Fatalf("DeleteMedia: %v", err)
		}
	}

	tests := []struct {
		name string
		// run makes the branch's change and main's, and returns the blocker
		// the merge must report.
		run func(t *testing.T, tf tagFixture, scoped *command.Handler) (stream, referenced uuid.UUID, kind command.MergeBlockerKind)
	}{
		{"a tag naming a person main deleted", func(t *testing.T, tf tagFixture, scoped *command.Handler) (uuid.UUID, uuid.UUID, command.MergeBlockerKind) {
			tag := tf.tag(t, scoped, &tf.charles)
			deletePerson(t, tf, tf.charles)
			return tag.ID, tf.charles, command.BlockerMissingPerson
		}},
		{"a tag re-pointed at a person main deleted", func(t *testing.T, tf tagFixture, scoped *command.Handler) (uuid.UUID, uuid.UUID, command.MergeBlockerKind) {
			tag := tf.tag(t, tf.f.handler, nil)
			if _, err := scoped.UpdateMediaTag(ctx, command.UpdateMediaTagInput{ID: tag.ID, PersonID: command.Set(tf.charles), Version: 1}); err != nil {
				t.Fatalf("branch update: %v", err)
			}
			deletePerson(t, tf, tf.charles)
			return tag.ID, tf.charles, command.BlockerMissingPerson
		}},
		{"a tag on a photo main deleted", func(t *testing.T, tf tagFixture, scoped *command.Handler) (uuid.UUID, uuid.UUID, command.MergeBlockerKind) {
			tag := tf.tag(t, scoped, nil)
			deletePhoto(t, tf)
			return tag.ID, tf.photo, command.BlockerMissingTagPhoto
		}},
		{"an edit of a tag main removed with its photo", func(t *testing.T, tf tagFixture, scoped *command.Handler) (uuid.UUID, uuid.UUID, command.MergeBlockerKind) {
			tag := tf.tag(t, tf.f.handler, nil)
			left := 20
			if _, err := scoped.UpdateMediaTag(ctx, command.UpdateMediaTagInput{ID: tag.ID, Left: &left, Version: 1}); err != nil {
				t.Fatalf("branch update: %v", err)
			}
			deletePhoto(t, tf)
			return tag.ID, tag.ID, command.BlockerMissingTagPhoto
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tf := newTagFixture(t)
			branch, err := tf.f.handler.CreateBranch(ctx, "faces", "")
			if err != nil {
				t.Fatalf("CreateBranch: %v", err)
			}
			stream, referenced, kind := tt.run(t, tf, tf.f.handler.WithBranch(branch))

			_, err = tf.f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID})
			var blocked *command.MergeBlockedError
			if !errors.As(err, &blocked) {
				t.Fatalf("MergeBranch = %v, want *MergeBlockedError", err)
			}
			if len(blocked.Blockers) != 1 {
				t.Fatalf("blockers = %+v, want one", blocked.Blockers)
			}
			b := blocked.Blockers[0]
			if b.StreamID != stream || b.ReferencedID != referenced || b.Kind != kind || b.EntityType != "media_tag" {
				t.Errorf("blocker = %+v, want %s on stream %s referencing %s", b, kind, stream, referenced)
			}

			// Leaving the tag out clears it.
			pre, err := tf.f.handler.PrecheckMerge(ctx, command.PrecheckMergeInput{
				BranchID: branch.ID, Resolutions: map[uuid.UUID]command.MergeResolution{stream: command.ResolveMain},
			})
			if err != nil || len(pre) != 0 {
				t.Errorf("precheck with the tag left out = %+v, %v; want none", pre, err)
			}
		})
	}
}

// A branch edit of a tag main deleted itself is a delete_edit conflict, not
// the missing-photo blocker (#2028): only "main" is offered, "branch" is
// refused before the blocker checks run, and "main" leaves the edit out.
func TestMergeBranch_EditOfTagMainDeleted(t *testing.T) {
	tf := newTagFixture(t)
	ctx := context.Background()
	tag := tf.tag(t, tf.f.handler, nil)
	branch, err := tf.f.handler.CreateBranch(ctx, "faces", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	left := 20
	if _, err := tf.f.handler.WithBranch(branch).UpdateMediaTag(ctx, command.UpdateMediaTagInput{ID: tag.ID, Left: &left, Version: 1}); err != nil {
		t.Fatalf("branch update: %v", err)
	}
	if err := tf.f.handler.DeleteMediaTag(ctx, tag.ID, 1, "wrong box"); err != nil {
		t.Fatalf("DeleteMediaTag: %v", err)
	}

	res, err := tf.f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID})
	if !errors.Is(err, command.ErrMergeConflicts) {
		t.Fatalf("MergeBranch = %v, want ErrMergeConflicts", err)
	}
	if len(res.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v, want one", res.Conflicts)
	}
	c := res.Conflicts[0]
	if c.StreamID != tag.ID || c.Kind != query.ConflictDeleteEdit || c.DeletedBy != "main" || !slices.Equal(c.SupportedResolutions, []string{"main"}) {
		t.Errorf("conflict = %+v, want main's delete of the tag, resolvable to main only", c)
	}

	_, err = tf.f.handler.MergeBranch(ctx, command.MergeBranchInput{
		BranchID: branch.ID, Resolutions: map[uuid.UUID]command.MergeResolution{tag.ID: command.ResolveBranch},
	})
	if !errors.Is(err, command.ErrUnsupportedResolution) {
		t.Errorf("MergeBranch resolved branch = %v, want ErrUnsupportedResolution", err)
	}

	if _, err := tf.f.handler.MergeBranch(ctx, command.MergeBranchInput{
		BranchID: branch.ID, Resolutions: map[uuid.UUID]command.MergeResolution{tag.ID: command.ResolveMain},
	}); err != nil {
		t.Fatalf("MergeBranch resolved main: %v", err)
	}
	if got, err := tf.f.readStore.GetMediaTag(ctx, domain.MainBranchID, tag.ID); err != nil || got != nil {
		t.Errorf("tag after the merge = %+v, %v; want main's delete kept", got, err)
	}
}

// On a branch, a tag's box is checked against main's image bytes, also once
// the branch holds its own row for the photo (#2028): the branch reads the
// shared bytes from main.
func TestCreateMediaTag_BranchChecksBox(t *testing.T) {
	tf := newTagFixture(t)
	ctx := context.Background()
	branch, err := tf.f.handler.CreateBranch(ctx, "faces", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	scoped := tf.f.handler.WithBranch(branch)
	sixty := 60
	tooWide := command.CreateMediaTagInput{MediaID: tf.photo, Left: 50, Width: &sixty}

	if _, err := scoped.CreateMediaTag(ctx, tooWide); !errors.Is(err, command.ErrInvalidInput) {
		t.Errorf("branch tag past the edge = %v, want ErrInvalidInput", err)
	}
	title := "Group, retitled on the branch"
	if _, err := scoped.UpdateMedia(ctx, command.UpdateMediaInput{ID: tf.photo, Title: &title, Version: 1}); err != nil {
		t.Fatalf("branch UpdateMedia: %v", err)
	}
	if _, err := scoped.CreateMediaTag(ctx, tooWide); !errors.Is(err, command.ErrInvalidInput) {
		t.Errorf("branch tag past the edge after a branch edit = %v, want ErrInvalidInput", err)
	}
}

// A branch tag on a photo the branch itself creates merges with it.
func TestMergeBranch_TagOnBranchPhoto(t *testing.T) {
	tf := newTagFixture(t)
	ctx := context.Background()
	branch, err := tf.f.handler.CreateBranch(ctx, "new scan", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	scoped := tf.f.handler.WithBranch(branch)
	photo, err := scoped.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: tf.ada, Title: "Scan", MediaType: "photo", Filename: "scan.jpg", FileData: createTestJPEG(),
	})
	if err != nil {
		t.Fatalf("branch upload: %v", err)
	}
	tag, err := scoped.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: photo.ID, PersonID: &tf.charles, Left: 1, Top: 1})
	if err != nil {
		t.Fatalf("branch tag: %v", err)
	}
	if _, err := tf.f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID}); err != nil {
		t.Fatalf("MergeBranch: %v", err)
	}
	if got, err := tf.f.readStore.GetMediaTag(ctx, domain.MainBranchID, tag.ID); err != nil || got == nil || got.MediaID != photo.ID {
		t.Errorf("merged tag = %+v, %v; want it on the branch's photo", got, err)
	}
}
