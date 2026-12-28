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
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// linkFixture is an upload to John, linked to Jane (#1868).
type linkFixture struct {
	f              *branchFixture
	john, jane     uuid.UUID
	upload, copied uuid.UUID
}

func newLinkFixture(t *testing.T) *linkFixture {
	t.Helper()
	return newLinkFixtureWith(t, branchFixtureDeps{})
}

func newLinkFixtureWith(t *testing.T, deps branchFixtureDeps) *linkFixture {
	t.Helper()
	ctx := context.Background()
	f := newBranchFixtureWith(deps)
	lf := &linkFixture{f: f}
	for _, p := range []*uuid.UUID{&lf.john, &lf.jane} {
		res, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Person", Surname: "Doe"})
		if err != nil {
			t.Fatalf("CreatePerson: %v", err)
		}
		*p = res.ID
	}
	up, err := f.handler.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: lf.john, Title: "Directory", MediaType: "document",
		Filename: "directory.jpg", FileData: createTestJPEG(), Private: true,
	})
	if err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	lf.upload = up.ID
	linked, err := f.handler.LinkMedia(ctx, command.LinkMediaInput{ID: up.ID, EntityType: "person", EntityID: lf.jane})
	if err != nil {
		t.Fatalf("LinkMedia: %v", err)
	}
	lf.copied = linked.ID
	return lf
}

func (lf *linkFixture) get(t *testing.T, id uuid.UUID) *repository.MediaReadModel {
	t.Helper()
	m, err := lf.f.readStore.GetMedia(context.Background(), domain.MainBranchID, id)
	if err != nil || m == nil {
		t.Fatalf("GetMedia %s = %v, %v", id, m, err)
	}
	return m
}

// TestLinkMedia_Copy: the copy joins the group the link starts on the item,
// stores no bytes, and shares the title and private mark.
func TestLinkMedia_Copy(t *testing.T) {
	lf := newLinkFixture(t)
	upload, copied := lf.get(t, lf.upload), lf.get(t, lf.copied)
	if upload.GroupID == nil || copied.GroupID == nil || *upload.GroupID != *copied.GroupID {
		t.Fatalf("groups = %v and %v, want one shared group", upload.GroupID, copied.GroupID)
	}
	if copied.HasContent || !upload.HasContent {
		t.Errorf("has_content = %v (copy) and %v (upload), want the bytes stored on the upload only", copied.HasContent, upload.HasContent)
	}
	if copied.EntityID != lf.jane || copied.Title != "Directory" || !copied.Restriction.IsPrivate() ||
		copied.Filename != "directory.jpg" || copied.FileSize != upload.FileSize || copied.MimeType != "image/jpeg" {
		t.Errorf("copy = %+v, want Jane's, sharing the title, private mark and file facts", copied)
	}

	// A third owner joins the same group.
	ctx := context.Background()
	family, err := lf.f.handler.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &lf.john})
	if err != nil {
		t.Fatalf("CreateFamily: %v", err)
	}
	third, err := lf.f.handler.LinkMedia(ctx, command.LinkMediaInput{ID: lf.copied, EntityType: "family", EntityID: family.ID})
	if err != nil {
		t.Fatalf("LinkMedia: %v", err)
	}
	if g := lf.get(t, third.ID).GroupID; g == nil || *g != *upload.GroupID {
		t.Errorf("third item's group = %v, want %v", g, *upload.GroupID)
	}

	// A rollback of the upload to before the link keeps it in the group.
	if _, err := lf.f.handler.UpdateMedia(ctx, command.UpdateMediaInput{ID: lf.upload, Title: new("Renamed"), Version: lf.get(t, lf.upload).Version}); err != nil {
		t.Fatalf("UpdateMedia: %v", err)
	}
	if _, err := lf.f.handler.RollbackMedia(ctx, lf.upload, 1); err != nil {
		t.Fatalf("RollbackMedia: %v", err)
	}
	if g := lf.get(t, lf.upload).GroupID; g == nil || *g != *upload.GroupID {
		t.Errorf("group after rollback = %v, want %v kept", g, *upload.GroupID)
	}
	if got := lf.get(t, lf.copied).Title; got != "Directory" {
		t.Errorf("copy's title after the rollback = %q, want Directory", got)
	}
}

// TestLinkMedia_Refusals: an owner already showing the item, an unknown item,
// an invalid owner type and a branch handler are refused.
func TestLinkMedia_Refusals(t *testing.T) {
	lf := newLinkFixture(t)
	ctx := context.Background()
	branch, err := lf.f.handler.CreateBranch(ctx, "research", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	tests := []struct {
		name    string
		handler *command.Handler
		input   command.LinkMediaInput
		want    error
	}{
		{"own owner", lf.f.handler, command.LinkMediaInput{ID: lf.upload, EntityType: "person", EntityID: lf.john}, command.ErrMediaAlreadyLinked},
		{"linked owner", lf.f.handler, command.LinkMediaInput{ID: lf.upload, EntityType: "person", EntityID: lf.jane}, command.ErrMediaAlreadyLinked},
		{"unknown item", lf.f.handler, command.LinkMediaInput{ID: uuid.New(), EntityType: "person", EntityID: lf.jane}, command.ErrMediaNotFound},
		{"bad owner type", lf.f.handler, command.LinkMediaInput{ID: lf.upload, EntityType: "place", EntityID: uuid.New()}, command.ErrInvalidInput},
		{"branch", lf.f.handler.WithBranch(branch), command.LinkMediaInput{ID: lf.upload, EntityType: "person", EntityID: uuid.New()}, command.ErrMediaLinkNotBranchScoped},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.handler.LinkMedia(ctx, tt.input); !errors.Is(err, tt.want) {
				t.Errorf("LinkMedia = %v, want %v", err, tt.want)
			}
		})
	}
	// An ungrouped item linked to its own owner is refused without starting a
	// group.
	solo, err := lf.f.handler.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: lf.jane, Title: "Solo", Filename: "solo.jpg", FileData: createTestJPEG(),
	})
	if err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	if _, err := lf.f.handler.LinkMedia(ctx, command.LinkMediaInput{ID: solo.ID, EntityType: "person", EntityID: lf.jane}); !errors.Is(err, command.ErrMediaAlreadyLinked) {
		t.Errorf("LinkMedia to own owner = %v, want ErrMediaAlreadyLinked", err)
	}
	if m := lf.get(t, solo.ID); m.GroupID != nil || m.Version != solo.Version {
		t.Errorf("solo item = %+v, want it unchanged", m)
	}
}

// TestAttachMediaContent_RefusesALinkedCopy: a copy shows its group's file,
// so a file attached to it would be stored twice (#1868).
func TestAttachMediaContent_RefusesALinkedCopy(t *testing.T) {
	lf := newLinkFixture(t)
	_, err := lf.f.handler.AttachMediaContent(context.Background(), command.AttachMediaContentInput{ID: lf.copied, Filename: "x.jpg", FileData: createTestJPEG()})
	if !errors.Is(err, command.ErrMediaHasContent) {
		t.Errorf("AttachMediaContent = %v, want ErrMediaHasContent", err)
	}
}

// TestDeleteMedia_BranchUnlinkKeepsTheFile: a branch delete of the item that
// stores the file hands nothing on, and the branch's copy still shows main's
// bytes (repository.MediaContentHolder).
func TestDeleteMedia_BranchUnlinkKeepsTheFile(t *testing.T) {
	lf := newLinkFixture(t)
	ctx := context.Background()
	branch, err := lf.f.handler.CreateBranch(ctx, "research", "")
	if err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	if err := lf.f.handler.WithBranch(branch).DeleteMedia(ctx, lf.upload, lf.get(t, lf.upload).Version, "unlink"); err != nil {
		t.Fatalf("branch DeleteMedia: %v", err)
	}
	if m, _ := lf.f.readStore.GetMedia(ctx, domain.BranchID(branch.ID), lf.upload); m != nil {
		t.Fatalf("upload still on the branch: %+v", m)
	}
	copied, err := lf.f.readStore.GetMedia(ctx, domain.BranchID(branch.ID), lf.copied)
	if err != nil || copied == nil {
		t.Fatalf("branch copy = %v, %v", copied, err)
	}
	holder, err := repository.MediaContentHolder(ctx, lf.f.readStore, domain.BranchID(branch.ID), copied)
	if err != nil || holder == nil || holder.ID != lf.upload {
		t.Errorf("branch copy's holder = %v, %v; want main's upload", holder, err)
	}
	if lf.get(t, lf.copied).HasContent {
		t.Errorf("main's copy stores bytes after a branch delete, want none handed on")
	}
}

// TestDeleteMediaEverywhere deletes every item of the group, and refuses a
// stale version or an unknown item.
func TestDeleteMediaEverywhere(t *testing.T) {
	lf := newLinkFixture(t)
	ctx := context.Background()
	if err := lf.f.handler.DeleteMediaEverywhere(ctx, uuid.New(), 1, ""); !errors.Is(err, command.ErrMediaNotFound) {
		t.Errorf("unknown item: %v, want ErrMediaNotFound", err)
	}
	if err := lf.f.handler.DeleteMediaEverywhere(ctx, lf.copied, 99, ""); !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Errorf("stale version: %v, want ErrConcurrencyConflict", err)
	}
	if err := lf.f.handler.DeleteMediaEverywhere(ctx, lf.copied, lf.get(t, lf.copied).Version, "everywhere"); err != nil {
		t.Fatalf("DeleteMediaEverywhere: %v", err)
	}
	all, err := lf.f.readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(all) != 0 {
		t.Errorf("media after delete everywhere = %v, %v; want none", all, err)
	}

	// An item with no group is deleted alone.
	solo, err := lf.f.handler.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: lf.jane, Title: "Solo", Filename: "solo.jpg", FileData: createTestJPEG(),
	})
	if err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	if err := lf.f.handler.DeleteMediaEverywhere(ctx, solo.ID, solo.Version, ""); err != nil {
		t.Fatalf("DeleteMediaEverywhere solo: %v", err)
	}
}

// TestDeleteSource_HandsLinkedFileOn: deleting a source whose item stores a
// linked file hands it to the copy (#1868).
func TestDeleteSource_HandsLinkedFileOn(t *testing.T) {
	lf := newLinkFixture(t)
	ctx := context.Background()
	src, err := lf.f.handler.CreateSource(ctx, command.CreateSourceInput{SourceType: "book", Title: "Directory"})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	up, err := lf.f.handler.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "source", EntityID: src.ID, Title: "Page", Filename: "page.jpg", FileData: createTestJPEG(),
	})
	if err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	linked, err := lf.f.handler.LinkMedia(ctx, command.LinkMediaInput{ID: up.ID, EntityType: "person", EntityID: lf.jane})
	if err != nil {
		t.Fatalf("LinkMedia: %v", err)
	}
	if err := lf.f.handler.DeleteSource(ctx, src.ID, src.Version, ""); err != nil {
		t.Fatalf("DeleteSource: %v", err)
	}
	if m := lf.get(t, linked.ID); !m.HasContent || !m.HasThumbnail {
		t.Errorf("copy after the source's delete = %+v, want it storing the file and thumbnail", m)
	}
}

// TestLinkMedia_RecordsTheGroupOnTheItem: a link of an item already in a
// group still writes the item, at the version read, so two concurrent links
// of it conflict instead of both adding a copy.
func TestLinkMedia_RecordsTheGroupOnTheItem(t *testing.T) {
	lf := newLinkFixture(t)
	ctx := context.Background()
	before := lf.get(t, lf.upload).Version
	family, err := lf.f.handler.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &lf.john})
	if err != nil {
		t.Fatalf("CreateFamily: %v", err)
	}
	if _, err := lf.f.handler.LinkMedia(ctx, command.LinkMediaInput{ID: lf.upload, EntityType: "family", EntityID: family.ID}); err != nil {
		t.Fatalf("LinkMedia: %v", err)
	}
	if after := lf.get(t, lf.upload).Version; after != before+1 {
		t.Errorf("upload version after a second link = %d, want %d", after, before+1)
	}
}

// TestDeleteMedia_NoHandoffWhileAnotherItemStoresTheFile: deleting the item
// that stores the file hands nothing on while another item of the group still
// stores one, so the bytes are not stored twice.
func TestDeleteMedia_NoHandoffWhileAnotherItemStoresTheFile(t *testing.T) {
	lf := newLinkFixture(t)
	ctx := context.Background()
	// An imported group can have several items storing bytes (#1478).
	other, err := lf.f.handler.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: lf.jane, Title: "Directory", Filename: "directory.jpg", FileData: createTestJPEG(),
	})
	if err != nil {
		t.Fatalf("UploadMedia: %v", err)
	}
	stored := lf.get(t, other.ID)
	stored.GroupID = lf.get(t, lf.upload).GroupID
	if err := lf.f.readStore.SaveMedia(ctx, domain.MainBranchID, stored); err != nil {
		t.Fatalf("SaveMedia: %v", err)
	}
	if err := lf.f.handler.DeleteMedia(ctx, lf.upload, lf.get(t, lf.upload).Version, "unlink"); err != nil {
		t.Fatalf("DeleteMedia: %v", err)
	}
	if lf.get(t, lf.copied).HasContent {
		t.Errorf("copy stores the file after the delete, want it left to the other item that stores one")
	}
}

// TestMergeBranch_DeleteOfLinkedFileIsRefused: a branch delete of the item
// that stores a linked file, or of its owner, cannot hand the file on, so its
// merge is refused naming the copy that would lose it (#1868). Deleting every
// item of the group merges.
func TestMergeBranch_DeleteOfLinkedFileIsRefused(t *testing.T) {
	var bob uuid.UUID // a person on main before the branch
	tests := []struct {
		name    string
		del     func(t *testing.T, lf *linkFixture, h *command.Handler, branchID domain.BranchID)
		blocked bool
	}{
		{"media delete", func(t *testing.T, lf *linkFixture, h *command.Handler, branchID domain.BranchID) {
			m, _ := lf.f.readStore.GetMedia(context.Background(), branchID, lf.upload)
			if err := h.DeleteMedia(context.Background(), lf.upload, m.Version, "unlink"); err != nil {
				t.Fatalf("branch DeleteMedia: %v", err)
			}
		}, true},
		{"owner delete", func(t *testing.T, lf *linkFixture, h *command.Handler, branchID domain.BranchID) {
			p, _ := lf.f.readStore.GetPerson(context.Background(), branchID, lf.john)
			if err := h.DeletePerson(context.Background(), command.DeletePersonInput{ID: lf.john, Version: p.Version}); err != nil {
				t.Fatalf("branch DeletePerson: %v", err)
			}
		}, true},
		{"owner merged into a deleted person", func(t *testing.T, lf *linkFixture, h *command.Handler, branchID domain.BranchID) {
			// The replayed merge moves John's upload to Bob, whose delete removes it.
			ctx := context.Background()
			survivor, _ := lf.f.readStore.GetPerson(ctx, branchID, bob)
			john, _ := lf.f.readStore.GetPerson(ctx, branchID, lf.john)
			merged, err := h.MergePersons(ctx, command.MergePersonsInput{
				SurvivorID: bob, MergedID: lf.john, SurvivorVersion: survivor.Version, MergedVersion: john.Version,
			})
			if err != nil {
				t.Fatalf("branch MergePersons: %v", err)
			}
			if err := h.DeletePerson(ctx, command.DeletePersonInput{ID: bob, Version: merged.Version}); err != nil {
				t.Fatalf("branch DeletePerson: %v", err)
			}
		}, true},
		{"delete everywhere", func(t *testing.T, lf *linkFixture, h *command.Handler, branchID domain.BranchID) {
			m, _ := lf.f.readStore.GetMedia(context.Background(), branchID, lf.upload)
			if err := h.DeleteMediaEverywhere(context.Background(), lf.upload, m.Version, ""); err != nil {
				t.Fatalf("branch DeleteMediaEverywhere: %v", err)
			}
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lf := newLinkFixture(t)
			ctx := context.Background()
			created, err := lf.f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Bob", Surname: "Doe"})
			if err != nil {
				t.Fatalf("CreatePerson: %v", err)
			}
			bob = created.ID
			branch, err := lf.f.handler.CreateBranch(ctx, "research", "")
			if err != nil {
				t.Fatalf("CreateBranch: %v", err)
			}
			tt.del(t, lf, lf.f.handler.WithBranch(branch), domain.BranchID(branch.ID))

			_, err = lf.f.handler.MergeBranch(ctx, command.MergeBranchInput{BranchID: branch.ID})
			var blocked *command.MergeBlockedError
			if !tt.blocked {
				if err != nil {
					t.Fatalf("MergeBranch = %v, want merged", err)
				}
				return
			}
			if !errors.As(err, &blocked) || len(blocked.Blockers) != 1 {
				t.Fatalf("MergeBranch = %v, want one blocker", err)
			}
			if b := blocked.Blockers[0]; b.Kind != command.BlockerDeleteStrandsMediaFile || b.ReferencedID != lf.copied ||
				b.SuggestedResolution != command.FixLeaveOut || !strings.Contains(b.ReferencedName, "(") {
				t.Errorf("blocker = %+v, want %s against the copy, named with its owner", b, command.BlockerDeleteStrandsMediaFile)
			}
			if !lf.get(t, lf.upload).HasContent {
				t.Errorf("main's upload lost its file after a refused merge")
			}
		})
	}
}

// The copy a link adds keeps the item's external IDs, date and declared
// details, so the group stays one record on export (#1569).
func TestLinkMedia_CopyKeepsImportedDetails(t *testing.T) {
	ctx := context.Background()
	readStore := memory.NewReadModelStore()
	handler := command.NewHandler(memory.NewEventStore(), readStore)
	ged := `0 HEAD
1 GEDC
2 VERS 5.5.1
0 @I1@ INDI
1 NAME Ann /Lee/
1 OBJE @M1@
0 @I2@ INDI
1 NAME Bob /Lee/
0 @M1@ OBJE
1 FILE
2 FORM jpg
3 TYPE image
3 _SIZE 100
2 TITL Photo
1 _OID abc
1 DATE 22 Jun 2018
0 TRLR
`
	if _, err := handler.ImportGedcom(ctx, command.ImportGedcomInput{Filename: "m.ged", Reader: strings.NewReader(ged)}); err != nil {
		t.Fatalf("ImportGedcom: %v", err)
	}
	items, err := readStore.ListAllMedia(ctx, domain.MainBranchID)
	if err != nil || len(items) != 1 {
		t.Fatalf("media = %+v, %v, want one item", items, err)
	}
	persons, _, err := readStore.ListPersons(ctx, repository.DefaultListOptions())
	if err != nil || len(persons) != 2 {
		t.Fatalf("persons = %+v, %v, want two", persons, err)
	}
	other := persons[0].ID
	if other == items[0].EntityID {
		other = persons[1].ID
	}
	linked, err := handler.LinkMedia(ctx, command.LinkMediaInput{ID: items[0].ID, EntityType: "person", EntityID: other})
	if err != nil {
		t.Fatalf("LinkMedia: %v", err)
	}
	copied, err := readStore.GetMedia(ctx, domain.MainBranchID, linked.ID)
	if err != nil || copied == nil {
		t.Fatalf("GetMedia = %v, %v", copied, err)
	}
	want := []domain.ExternalIdentifier{{Value: "abc", Type: domain.AncestryOIDType}}
	if !slices.Equal(copied.ExternalIDs, want) || copied.DateRaw != "22 Jun 2018" ||
		len(copied.Files) != 1 || copied.Files[0].DeclaredSize != 100 {
		t.Errorf("copy = %+v, want the item's external ID, date and declared size", copied)
	}
}
