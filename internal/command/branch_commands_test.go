package command_test

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/query"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// branchFixture wires the in-memory backends the branch commands need.
type branchFixture struct {
	eventStore  *memory.EventStore
	readStore   *memory.ReadModelStore
	branchStore *memory.BranchStore
	handler     *command.Handler
}

func newBranchFixture() *branchFixture {
	return newBranchFixtureWith(branchFixtureDeps{})
}

// branchFixtureDeps lets a test interpose on the collaborators the merge path
// talks to, which is how the timing-window tests land a rival write at a precise
// point inside a merge. A nil wrapper means "use the plain in-memory backend",
// so newBranchFixture is just this with no wrappers — one authoritative wiring
// rather than a near-copy per race harness.
//
// branchFixture.eventStore (and readStore) stays the UNDERLYING store either way, so a test can
// seed and assert through it without going back through its own wrapper.
type branchFixtureDeps struct {
	wrapEvents    func(repository.EventStore) repository.EventStore
	wrapPositions func(repository.SnapshotStore) repository.SnapshotStore
	wrapReads     func(repository.ReadModelStore) repository.ReadModelStore
}

func newBranchFixtureWith(deps branchFixtureDeps) *branchFixture {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	branchStore := memory.NewBranchStore()

	var events repository.EventStore = eventStore
	if deps.wrapEvents != nil {
		events = deps.wrapEvents(eventStore)
	}
	var reads repository.ReadModelStore = readStore
	if deps.wrapReads != nil {
		reads = deps.wrapReads(readStore)
	}
	var positions repository.SnapshotStore = memory.NewSnapshotStore(eventStore)
	if deps.wrapPositions != nil {
		positions = deps.wrapPositions(positions)
	}

	return &branchFixture{
		eventStore:  eventStore,
		readStore:   readStore,
		branchStore: branchStore,
		handler:     command.NewHandlerWithBranches(events, reads, branchStore, positions),
	}
}

// failingPositions is a snapshot store whose position read always errors. The
// embedded nil interface supplies the rest of the surface: these tests only ever
// reach GetMaxPosition, and a nil-panic on any other method is the signal that
// assumption has broken.
type failingPositions struct {
	repository.SnapshotStore
	err error
}

func (f failingPositions) GetMaxPosition(context.Context) (int64, error) { return 0, f.err }

func TestCreateBranch(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	// Mainline events so the base position is non-zero and meaningful.
	person, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	branch, err := f.handler.CreateBranch(ctx, "maternal-line", "testing the Smith hypothesis")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}

	if branch.ID == uuid.Nil {
		t.Error("branch ID is nil")
	}
	if branch.Name != "maternal-line" {
		t.Errorf("Name = %q, want %q", branch.Name, "maternal-line")
	}
	if branch.Description != "testing the Smith hypothesis" {
		t.Errorf("Description = %q, want the supplied description", branch.Description)
	}
	if branch.Status != domain.BranchStatusActive {
		t.Errorf("Status = %q, want %q", branch.Status, domain.BranchStatusActive)
	}
	if branch.BasePosition != 2 {
		t.Errorf("BasePosition = %d, want 2 (the head after PersonCreated and NameAdded)", branch.BasePosition)
	}

	// The BranchCreated event is tagged with the new branch's own scope.
	events, err := f.eventStore.ReadBranch(ctx, domain.BranchID(branch.ID), 0, 100)
	if err != nil {
		t.Fatalf("ReadBranch failed: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("branch scope holds %d events, want 1", len(events))
	}
	if events[0].EventType != "BranchCreated" {
		t.Errorf("EventType = %q, want BranchCreated", events[0].EventType)
	}
	if events[0].StreamID != branch.ID {
		t.Errorf("StreamID = %s, want the branch ID %s", events[0].StreamID, branch.ID)
	}
	if events[0].Version != 1 {
		t.Errorf("Version = %d, want 1", events[0].Version)
	}

	// The registry row exists — written by the projection of that event, which is
	// why the event above must exist for the row to be reconstructible.
	stored, err := f.branchStore.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("branchStore.Get failed: %v", err)
	}
	if stored.Name != branch.Name || stored.BasePosition != branch.BasePosition {
		t.Errorf("registry row = %+v, want name/base position matching %+v", stored, branch)
	}
	if stored.Status != domain.BranchStatusActive {
		t.Errorf("registry status = %q, want %q", stored.Status, domain.BranchStatusActive)
	}

	// The mainline is untouched by branch creation.
	if p, err := f.readStore.GetPerson(ctx, domain.MainBranchID, person.ID); err != nil || p == nil {
		t.Fatalf("main person missing after CreateBranch: person=%v err=%v", p, err)
	}
}

func TestCreateBranch_ValidationErrors(t *testing.T) {
	tests := []struct {
		name        string
		branchName  string
		description string
		wantErr     error
	}{
		{"empty name", "", "", domain.ErrBranchNameRequired},
		{"name too long", strings.Repeat("a", 101), "", domain.ErrBranchNameTooLong},
		{"description too long", "ok", strings.Repeat("a", 501), domain.ErrBranchDescTooLong},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBranchFixture()

			_, err := f.handler.CreateBranch(context.Background(), tt.branchName, tt.description)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("CreateBranch error = %v, want %v", err, tt.wantErr)
			}
			branches, err := f.branchStore.List(context.Background())
			if err != nil {
				t.Fatalf("List failed: %v", err)
			}
			if len(branches) != 0 {
				t.Errorf("registry holds %d branches after a rejected create, want 0", len(branches))
			}
		})
	}
}

func TestCreateBranch_MissingCollaborators(t *testing.T) {
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	ctx := context.Background()

	// No branch store at all.
	noStore := command.NewHandler(eventStore, readStore)
	if _, err := noStore.CreateBranch(ctx, "x", ""); !errors.Is(err, command.ErrBranchStoreRequired) {
		t.Errorf("CreateBranch without a branch store = %v, want ErrBranchStoreRequired", err)
	}

	// Branch store but no position source.
	noPositions := command.NewHandlerWithBranchStore(eventStore, readStore, memory.NewBranchStore())
	if _, err := noPositions.CreateBranch(ctx, "x", ""); !errors.Is(err, command.ErrPositionSourceRequired) {
		t.Errorf("CreateBranch without a position source = %v, want ErrPositionSourceRequired", err)
	}
}

func TestCreateBranch_PositionSourceError(t *testing.T) {
	sentinel := errors.New("boom")
	handler := command.NewHandlerWithBranches(
		memory.NewEventStore(),
		memory.NewReadModelStore(),
		memory.NewBranchStore(),
		failingPositions{err: sentinel},
	)

	_, err := handler.CreateBranch(context.Background(), "x", "")
	if !errors.Is(err, sentinel) {
		t.Fatalf("CreateBranch error = %v, want it to wrap %v", err, sentinel)
	}
}

// TestBranchIsolation is the core promise of #670: an edit made on a branch is
// visible on the branch and invisible on main.
func TestBranchIsolation(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	person, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	branch, err := f.handler.CreateBranch(ctx, "surname-hypothesis", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}

	byron := "Byron"
	if _, err := f.handler.WithBranch(branch).UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      person.ID,
		Surname: command.Set(byron),
		Version: person.Version,
	}); err != nil {
		t.Fatalf("branch-scoped UpdatePerson failed: %v", err)
	}

	onBranch, err := f.readStore.GetPerson(ctx, domain.BranchID(branch.ID), person.ID)
	if err != nil {
		t.Fatalf("GetPerson on branch failed: %v", err)
	}
	if onBranch.Surname != "Byron" {
		t.Errorf("branch surname = %q, want %q", onBranch.Surname, "Byron")
	}

	onMain, err := f.readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
	if err != nil {
		t.Fatalf("GetPerson on main failed: %v", err)
	}
	if onMain.Surname != "Lovelace" {
		t.Errorf("main surname = %q, want it untouched (%q)", onMain.Surname, "Lovelace")
	}

	// The edit's event carries the branch scope, not main's.
	branchEvents, err := f.eventStore.ReadBranch(ctx, domain.BranchID(branch.ID), 0, 100)
	if err != nil {
		t.Fatalf("ReadBranch failed: %v", err)
	}
	var updates int
	for _, e := range branchEvents {
		if e.EventType == "PersonUpdated" {
			updates++
		}
	}
	if updates != 1 {
		t.Errorf("branch holds %d PersonUpdated events, want 1", updates)
	}

	mainEvents, err := f.eventStore.ReadBranch(ctx, domain.MainBranchID, 0, 100)
	if err != nil {
		t.Fatalf("ReadBranch(main) failed: %v", err)
	}
	for _, e := range mainEvents {
		if e.EventType == "PersonUpdated" {
			t.Fatal("branch edit leaked a PersonUpdated event onto main")
		}
	}
}

// TestBranchIsolation_Family mirrors TestBranchIsolation for the family
// aggregate, which reaches execute only since the family commands were routed
// through it.
func TestBranchIsolation_Family(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	p1, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	p2, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "William", Surname: "King"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	family, err := f.handler.CreateFamily(ctx, command.CreateFamilyInput{
		Partner1ID:    &p1.ID,
		Partner2ID:    &p2.ID,
		MarriagePlace: "London",
	})
	if err != nil {
		t.Fatalf("CreateFamily failed: %v", err)
	}

	branch, err := f.handler.CreateBranch(ctx, "marriage-place-hypothesis", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}

	// Edit the family on the branch.
	bristol := "Bristol"
	updated, err := f.handler.WithBranch(branch).UpdateFamily(ctx, command.UpdateFamilyInput{
		ID:            family.ID,
		MarriagePlace: command.Set(bristol),
		Version:       family.Version,
	})
	if err != nil {
		t.Fatalf("branch-scoped UpdateFamily failed: %v", err)
	}
	if updated.Version != family.Version+1 {
		t.Errorf("branch update version = %d, want %d", updated.Version, family.Version+1)
	}

	onBranch, err := f.readStore.GetFamily(ctx, domain.BranchID(branch.ID), family.ID)
	if err != nil {
		t.Fatalf("GetFamily on branch failed: %v", err)
	}
	if onBranch.MarriagePlace != "Bristol" {
		t.Errorf("branch marriage place = %q, want %q", onBranch.MarriagePlace, "Bristol")
	}

	onMain, err := f.readStore.GetFamily(ctx, domain.MainBranchID, family.ID)
	if err != nil {
		t.Fatalf("GetFamily on main failed: %v", err)
	}
	if onMain.MarriagePlace != "London" {
		t.Errorf("main marriage place = %q, want it untouched (%q)", onMain.MarriagePlace, "London")
	}

	// A family created wholly on the branch is invisible on main.
	branchOnly, err := f.handler.WithBranch(branch).CreateFamily(ctx, command.CreateFamilyInput{
		Partner1ID:    &p1.ID,
		MarriagePlace: "Nowhere",
	})
	if err != nil {
		t.Fatalf("branch-scoped CreateFamily failed: %v", err)
	}
	if bf, err := f.readStore.GetFamily(ctx, domain.BranchID(branch.ID), branchOnly.ID); err != nil || bf == nil {
		t.Fatalf("branch-created family missing from the branch: family=%v err=%v", bf, err)
	}
	mf, err := f.readStore.GetFamily(ctx, domain.MainBranchID, branchOnly.ID)
	if err != nil {
		t.Fatalf("GetFamily on main failed: %v", err)
	}
	if mf != nil {
		t.Error("branch-created family leaked onto main")
	}

	// No family event carries the main scope beyond the original create.
	mainEvents, err := f.eventStore.ReadBranch(ctx, domain.MainBranchID, 0, 100)
	if err != nil {
		t.Fatalf("ReadBranch(main) failed: %v", err)
	}
	var mainFamilyEvents int
	for _, e := range mainEvents {
		if e.EventType == "FamilyCreated" || e.EventType == "FamilyUpdated" {
			mainFamilyEvents++
		}
	}
	if mainFamilyEvents != 1 {
		t.Errorf("main holds %d family events, want 1 (the original create)", mainFamilyEvents)
	}
}

// TestBranchAssociationLifecycle is the #757 round trip through the command
// layer: a branch-scoped handler creates, updates and deletes associations on the
// branch only (BR-006 admits the events), a branch-only person can be associated
// on its branch but not on main, and main's association is untouched throughout.
func TestBranchAssociationLifecycle(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	newPerson := func(h *command.Handler, given string) uuid.UUID {
		t.Helper()
		res, err := h.CreatePerson(ctx, command.CreatePersonInput{GivenName: given, Surname: "Tester"})
		if err != nil {
			t.Fatalf("CreatePerson(%s) failed: %v", given, err)
		}
		return res.ID
	}
	subject := newPerson(f.handler, "Alex")
	associate := newPerson(f.handler, "Sam")
	mainAssoc, err := f.handler.CreateAssociation(ctx, command.CreateAssociationInput{
		PersonID: subject, AssociateID: associate, Role: "witness",
	})
	if err != nil {
		t.Fatalf("main CreateAssociation failed: %v", err)
	}

	branch, err := f.handler.CreateBranch(ctx, "associations", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	scoped := f.handler.WithBranch(branch)
	branchID := domain.BranchID(branch.ID)

	// Update and delete the main association on the branch.
	role := "godparent"
	if _, err := scoped.UpdateAssociation(ctx, command.UpdateAssociationInput{ID: mainAssoc.ID, Role: &role, Version: mainAssoc.Version}); err != nil {
		t.Fatalf("branch UpdateAssociation failed: %v", err)
	}
	onBranch, err := f.readStore.GetAssociation(ctx, branchID, mainAssoc.ID)
	if err != nil || onBranch == nil || onBranch.Role != "godparent" {
		t.Fatalf("branch GetAssociation = %+v (err=%v), want role godparent", onBranch, err)
	}
	onMain, err := f.readStore.GetAssociation(ctx, domain.MainBranchID, mainAssoc.ID)
	if err != nil || onMain == nil || onMain.Role != "witness" {
		t.Fatalf("main GetAssociation after branch update = %+v (err=%v), want role witness", onMain, err)
	}
	if err := scoped.DeleteAssociation(ctx, mainAssoc.ID, onBranch.Version, "branch hypothesis"); err != nil {
		t.Fatalf("branch DeleteAssociation failed: %v", err)
	}
	if got, err := f.readStore.GetAssociation(ctx, branchID, mainAssoc.ID); err != nil || got != nil {
		t.Errorf("branch GetAssociation after delete = %+v (err=%v), want tombstoned", got, err)
	}
	if got, err := f.readStore.GetAssociation(ctx, domain.MainBranchID, mainAssoc.ID); err != nil || got == nil {
		t.Errorf("main GetAssociation after branch delete = %+v (err=%v), want it kept", got, err)
	}

	// A person created on the branch can be associated there, and only there.
	branchOnly := newPerson(scoped, "Robin")
	created, err := scoped.CreateAssociation(ctx, command.CreateAssociationInput{
		PersonID: branchOnly, AssociateID: subject, Role: "mentor",
	})
	if err != nil {
		t.Fatalf("branch CreateAssociation with a branch-only person failed: %v", err)
	}
	if got, err := f.readStore.GetAssociation(ctx, branchID, created.ID); err != nil || got == nil || got.PersonName != "Robin Tester" {
		t.Errorf("branch GetAssociation(created) = %+v (err=%v), want the branch person's name denormalized", got, err)
	}
	if got, err := f.readStore.GetAssociation(ctx, domain.MainBranchID, created.ID); err != nil || got != nil {
		t.Errorf("main GetAssociation(branch-created) = %+v (err=%v), want absent", got, err)
	}
	if _, err := f.handler.CreateAssociation(ctx, command.CreateAssociationInput{
		PersonID: branchOnly, AssociateID: subject, Role: "mentor",
	}); !errors.Is(err, command.ErrInvalidInput) {
		t.Errorf("main CreateAssociation with a branch-only person: err = %v, want ErrInvalidInput", err)
	}
}

// TestBranchMediaLifecycle is the #759 round trip through the command layer: a
// branch-scoped handler retitles, uploads and deletes media on the branch only
// (BR-006 admits the events), the branch reads main's shared bytes for the
// retitled item, and main's media is untouched throughout.
func TestBranchMediaLifecycle(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	person, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	upload := command.UploadMediaInput{
		EntityType: "person", EntityID: person.ID, Title: "Portrait",
		MediaType: "photo", Filename: "portrait.jpg", FileData: createTestJPEG(),
	}
	photo, err := f.handler.UploadMedia(ctx, upload)
	if err != nil {
		t.Fatalf("main UploadMedia failed: %v", err)
	}

	branch, err := f.handler.CreateBranch(ctx, "media", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	scoped := f.handler.WithBranch(branch)
	branchID := domain.BranchID(branch.ID)

	title := "Portrait (branch reading)"
	if _, err := scoped.UpdateMedia(ctx, command.UpdateMediaInput{ID: photo.ID, Title: &title, Version: photo.Version}); err != nil {
		t.Fatalf("branch UpdateMedia failed: %v", err)
	}
	onBranch, err := f.readStore.GetMediaWithData(ctx, branchID, photo.ID)
	if err != nil || onBranch == nil || onBranch.Title != title {
		t.Fatalf("branch GetMediaWithData = %+v (err=%v), want title %q", onBranch, err, title)
	}
	if !bytes.Equal(onBranch.FileData, upload.FileData) || len(onBranch.ThumbnailData) == 0 {
		t.Errorf("branch GetMediaWithData bytes = %d/%d, want main's shared file and thumbnail",
			len(onBranch.FileData), len(onBranch.ThumbnailData))
	}
	onMain, err := f.readStore.GetMedia(ctx, domain.MainBranchID, photo.ID)
	if err != nil || onMain == nil || onMain.Title != "Portrait" {
		t.Fatalf("main GetMedia after branch update = %+v (err=%v), want the main title", onMain, err)
	}

	// A branch upload is branch-only.
	branchScan, err := scoped.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: person.ID, Title: "Branch scan",
		MediaType: "document", Filename: "scan.jpg", FileData: createTestJPEG(),
	})
	if err != nil {
		t.Fatalf("branch UploadMedia failed: %v", err)
	}
	if got, err := f.readStore.GetMedia(ctx, domain.MainBranchID, branchScan.ID); err != nil || got != nil {
		t.Errorf("main GetMedia(branch upload) = %+v (err=%v), want absent", got, err)
	}
	if got, _, err := f.readStore.ListMediaForEntity(ctx, "person", person.ID,
		repository.ListOptions{Limit: 10, BranchID: branchID}); err != nil || len(got) != 2 {
		t.Errorf("branch ListMediaForEntity = %d items (err=%v), want 2", len(got), err)
	}

	// A branch delete hides the item on the branch only.
	onBranchMeta, err := f.readStore.GetMedia(ctx, branchID, photo.ID)
	if err != nil || onBranchMeta == nil {
		t.Fatalf("branch GetMedia failed: %+v (err=%v)", onBranchMeta, err)
	}
	if err := scoped.DeleteMedia(ctx, photo.ID, onBranchMeta.Version, "branch hypothesis"); err != nil {
		t.Fatalf("branch DeleteMedia failed: %v", err)
	}
	if got, err := f.readStore.GetMediaWithData(ctx, branchID, photo.ID); err != nil || got != nil {
		t.Errorf("branch GetMediaWithData after delete = %+v (err=%v), want tombstoned", got, err)
	}
	if err := scoped.DeleteMedia(ctx, photo.ID, onBranchMeta.Version, ""); !errors.Is(err, command.ErrMediaNotFound) {
		t.Errorf("branch DeleteMedia of a branch-deleted item: err = %v, want ErrMediaNotFound", err)
	}
	mainFull, err := f.readStore.GetMediaWithData(ctx, domain.MainBranchID, photo.ID)
	if err != nil || mainFull == nil || !bytes.Equal(mainFull.FileData, upload.FileData) {
		t.Errorf("main GetMediaWithData after branch delete = %+v (err=%v), want it and its bytes kept", mainFull, err)
	}
}

// TestExecute_RejectsNonBranchAwareEvent guards the silent-write-to-main hazard:
// a Repository is deliberately main-only (ADR-005, "Entities that stay
// main-only"), so a branch-scoped repository command must fail rather than land
// on main.
func TestExecute_RejectsNonBranchAwareEvent(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	branch, err := f.handler.CreateBranch(ctx, "repositories", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}

	_, err = f.handler.WithBranch(branch).CreateRepository(ctx, command.CreateRepositoryInput{
		Name: "National Archives",
	})
	if !errors.Is(err, command.ErrEventTypeNotBranchAware) {
		t.Fatalf("branch-scoped CreateRepository error = %v, want ErrEventTypeNotBranchAware", err)
	}
	if !strings.Contains(err.Error(), "RepositoryCreated") {
		t.Errorf("error %v should name the offending event type RepositoryCreated", err)
	}

	// Nothing landed anywhere: no repository on main, no event in the log.
	repos, _, err := f.readStore.ListRepositories(ctx, repository.ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("ListRepositories failed: %v", err)
	}
	if len(repos) != 0 {
		t.Errorf("main holds %d repositories after a rejected branch write, want 0", len(repos))
	}
	all, err := f.eventStore.ReadAll(ctx, 0, 100)
	if err != nil {
		t.Fatalf("ReadAll failed: %v", err)
	}
	for _, e := range all {
		if e.EventType == "RepositoryCreated" {
			t.Fatal("rejected branch write still appended a RepositoryCreated event")
		}
	}

	// The same command on the unscoped handler still works.
	if _, err := f.handler.CreateRepository(ctx, command.CreateRepositoryInput{
		Name: "National Archives",
	}); err != nil {
		t.Fatalf("mainline CreateRepository failed: %v", err)
	}
}

// TestBranchEvidenceLifecycle is the #758 round trip through the command layer:
// a branch-scoped handler creates, updates and deletes sources, citations and
// notes on the branch only (BR-006 admits the events), a citation's
// denormalized source title follows the branch's retitle, and main's evidence is
// untouched throughout.
func TestBranchEvidenceLifecycle(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	person, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	src, err := f.handler.CreateSource(ctx, command.CreateSourceInput{Title: "1880 Census", SourceType: "census"})
	if err != nil {
		t.Fatalf("main CreateSource failed: %v", err)
	}
	note, err := f.handler.CreateNote(ctx, command.CreateNoteInput{Text: "main text"})
	if err != nil {
		t.Fatalf("main CreateNote failed: %v", err)
	}

	branch, err := f.handler.CreateBranch(ctx, "evidence", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	scoped := f.handler.WithBranch(branch)
	branchID := domain.BranchID(branch.ID)

	// Retitle the main source on the branch, then cite it there: the citation
	// denormalizes the BRANCH title and bumps the branch's citation count only.
	title := "1880 Census (Branch Reading)"
	if _, err := scoped.UpdateSource(ctx, command.UpdateSourceInput{ID: src.ID, Title: &title, Version: src.Version}); err != nil {
		t.Fatalf("branch UpdateSource failed: %v", err)
	}
	cit, err := scoped.CreateCitation(ctx, command.CreateCitationInput{
		SourceID: src.ID, FactType: string(domain.FactPersonBirth), FactOwnerID: person.ID, Page: "12",
	})
	if err != nil {
		t.Fatalf("branch CreateCitation failed: %v", err)
	}
	onBranch, err := f.readStore.GetCitation(ctx, branchID, cit.ID)
	if err != nil || onBranch == nil || onBranch.SourceTitle != title {
		t.Fatalf("branch GetCitation = %+v (err=%v), want source title %q", onBranch, err, title)
	}
	if got, err := f.readStore.GetCitation(ctx, domain.MainBranchID, cit.ID); err != nil || got != nil {
		t.Errorf("main GetCitation(branch-created) = %+v (err=%v), want absent", got, err)
	}
	branchSrc, err := f.readStore.GetSource(ctx, branchID, src.ID)
	if err != nil || branchSrc == nil || branchSrc.CitationCount != 1 || branchSrc.Title != title {
		t.Fatalf("branch GetSource = %+v (err=%v), want the branch title and 1 citation", branchSrc, err)
	}
	mainSrc, err := f.readStore.GetSource(ctx, domain.MainBranchID, src.ID)
	if err != nil || mainSrc == nil || mainSrc.CitationCount != 0 || mainSrc.Title != "1880 Census" {
		t.Fatalf("main GetSource = %+v (err=%v), want the main title and 0 citations", mainSrc, err)
	}

	// A source with branch citations cannot be deleted on the branch, but main
	// (which sees none) still can judge its own view.
	if err := scoped.DeleteSource(ctx, src.ID, branchSrc.Version, ""); !errors.Is(err, command.ErrSourceHasCitations) {
		t.Errorf("branch DeleteSource with a branch citation: err = %v, want ErrSourceHasCitations", err)
	}
	if err := scoped.DeleteCitation(ctx, cit.ID, onBranch.Version, ""); err != nil {
		t.Fatalf("branch DeleteCitation failed: %v", err)
	}
	if got, err := f.readStore.GetCitation(ctx, branchID, cit.ID); err != nil || got != nil {
		t.Errorf("branch GetCitation after delete = %+v (err=%v), want gone", got, err)
	}
	branchSrc, err = f.readStore.GetSource(ctx, branchID, src.ID)
	if err != nil || branchSrc == nil || branchSrc.CitationCount != 0 {
		t.Fatalf("branch GetSource after citation delete = %+v (err=%v), want 0 citations", branchSrc, err)
	}
	if err := scoped.DeleteSource(ctx, src.ID, branchSrc.Version, "branch hypothesis"); err != nil {
		t.Fatalf("branch DeleteSource failed: %v", err)
	}
	if got, err := f.readStore.GetSource(ctx, branchID, src.ID); err != nil || got != nil {
		t.Errorf("branch GetSource after delete = %+v (err=%v), want tombstoned", got, err)
	}
	if got, err := f.readStore.GetSource(ctx, domain.MainBranchID, src.ID); err != nil || got == nil {
		t.Errorf("main GetSource after branch delete = %+v (err=%v), want it kept", got, err)
	}
	// Citing the branch-deleted source on the branch is refused.
	if _, err := scoped.CreateCitation(ctx, command.CreateCitationInput{
		SourceID: src.ID, FactType: string(domain.FactPersonBirth), FactOwnerID: person.ID,
	}); !errors.Is(err, command.ErrInvalidInput) {
		t.Errorf("branch CreateCitation of a branch-deleted source: err = %v, want ErrInvalidInput", err)
	}

	// Notes: update and delete main's note on the branch; create a branch-only one.
	text := "branch text"
	if _, err := scoped.UpdateNote(ctx, command.UpdateNoteInput{ID: note.ID, Text: &text, Version: note.Version}); err != nil {
		t.Fatalf("branch UpdateNote failed: %v", err)
	}
	if got, err := f.readStore.GetNote(ctx, branchID, note.ID); err != nil || got == nil || got.Text != text {
		t.Fatalf("branch GetNote = %+v (err=%v), want branch text", got, err)
	}
	if got, err := f.readStore.GetNote(ctx, domain.MainBranchID, note.ID); err != nil || got == nil || got.Text != "main text" {
		t.Fatalf("main GetNote after branch update = %+v (err=%v), want main text", got, err)
	}
	branchNote, err := scoped.CreateNote(ctx, command.CreateNoteInput{Text: "branch only"})
	if err != nil {
		t.Fatalf("branch CreateNote failed: %v", err)
	}
	if got, err := f.readStore.GetNote(ctx, domain.MainBranchID, branchNote.ID); err != nil || got != nil {
		t.Errorf("main GetNote(branch-created) = %+v (err=%v), want absent", got, err)
	}
	onBranchNote, err := f.readStore.GetNote(ctx, branchID, note.ID)
	if err != nil || onBranchNote == nil {
		t.Fatalf("branch GetNote failed: %+v (err=%v)", onBranchNote, err)
	}
	if err := scoped.DeleteNote(ctx, note.ID, onBranchNote.Version, ""); err != nil {
		t.Fatalf("branch DeleteNote failed: %v", err)
	}
	if got, err := f.readStore.GetNote(ctx, branchID, note.ID); err != nil || got != nil {
		t.Errorf("branch GetNote after delete = %+v (err=%v), want tombstoned", got, err)
	}
	if got, err := f.readStore.GetNote(ctx, domain.MainBranchID, note.ID); err != nil || got == nil {
		t.Errorf("main GetNote after branch delete = %+v (err=%v), want it kept", got, err)
	}
}

func TestDeleteBranch(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	person, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	branch, err := f.handler.CreateBranch(ctx, "discard-me", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}

	byron := "Byron"
	if _, err := f.handler.WithBranch(branch).UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      person.ID,
		Surname: command.Set(byron),
		Version: person.Version,
	}); err != nil {
		t.Fatalf("branch-scoped UpdatePerson failed: %v", err)
	}

	if err := f.handler.DeleteBranch(ctx, branch.ID); err != nil {
		t.Fatalf("DeleteBranch failed: %v", err)
	}

	stored, err := f.branchStore.Get(ctx, branch.ID)
	if err != nil {
		t.Fatalf("branchStore.Get failed: %v", err)
	}
	if stored.Status != domain.BranchStatusArchived {
		t.Errorf("Status = %q, want %q", stored.Status, domain.BranchStatusArchived)
	}

	// The overlay row is purged, so a branch read falls back to main again.
	onBranch, err := f.readStore.GetPerson(ctx, domain.BranchID(branch.ID), person.ID)
	if err != nil {
		t.Fatalf("GetPerson on branch failed: %v", err)
	}
	if onBranch.Surname != "Lovelace" {
		t.Errorf("branch surname after delete = %q, want the main row %q", onBranch.Surname, "Lovelace")
	}

	// History is append-only: the branch's events remain in the log.
	branchEvents, err := f.eventStore.ReadBranch(ctx, domain.BranchID(branch.ID), 0, 100)
	if err != nil {
		t.Fatalf("ReadBranch failed: %v", err)
	}
	if len(branchEvents) != 3 { // BranchCreated, PersonUpdated, BranchDeleted
		t.Errorf("branch holds %d events after delete, want 3", len(branchEvents))
	}
	last := branchEvents[len(branchEvents)-1]
	if last.EventType != "BranchDeleted" {
		t.Errorf("last branch event = %q, want BranchDeleted", last.EventType)
	}
	// Versions are per (stream, branch): the branch's own stream holds
	// BranchCreated at 1, so BranchDeleted lands at 2 regardless of the
	// PersonUpdated event on the person's stream.
	if last.Version != 2 {
		t.Errorf("BranchDeleted version = %d, want 2", last.Version)
	}
}

func TestDeleteBranch_NotActive(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	branch, err := f.handler.CreateBranch(ctx, "already-gone", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	if err := f.handler.DeleteBranch(ctx, branch.ID); err != nil {
		t.Fatalf("first DeleteBranch failed: %v", err)
	}

	err = f.handler.DeleteBranch(ctx, branch.ID)
	if !errors.Is(err, command.ErrBranchNotActive) {
		t.Fatalf("second DeleteBranch error = %v, want ErrBranchNotActive", err)
	}

	// A merged branch is equally terminal.
	merged, err := f.handler.CreateBranch(ctx, "merged", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	if err := f.branchStore.UpdateStatus(ctx, merged.ID, domain.BranchStatusMerged); err != nil {
		t.Fatalf("UpdateStatus failed: %v", err)
	}
	if err := f.handler.DeleteBranch(ctx, merged.ID); !errors.Is(err, command.ErrBranchNotActive) {
		t.Fatalf("DeleteBranch on a merged branch = %v, want ErrBranchNotActive", err)
	}
}

func TestDeleteBranch_NotFound(t *testing.T) {
	f := newBranchFixture()

	err := f.handler.DeleteBranch(context.Background(), uuid.New())
	if !errors.Is(err, repository.ErrBranchNotFound) {
		t.Fatalf("DeleteBranch error = %v, want repository.ErrBranchNotFound", err)
	}
}

func TestDeleteBranch_NoBranchStore(t *testing.T) {
	handler := command.NewHandler(memory.NewEventStore(), memory.NewReadModelStore())

	err := handler.DeleteBranch(context.Background(), uuid.New())
	if !errors.Is(err, command.ErrBranchStoreRequired) {
		t.Fatalf("DeleteBranch without a branch store = %v, want ErrBranchStoreRequired", err)
	}
}

func TestWithBranch_NilIsMainline(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	res, err := f.handler.WithBranch(nil).CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada"})
	if err != nil {
		t.Fatalf("CreatePerson on WithBranch(nil) failed: %v", err)
	}

	p, err := f.readStore.GetPerson(ctx, domain.MainBranchID, res.ID)
	if err != nil {
		t.Fatalf("GetPerson failed: %v", err)
	}
	if p == nil {
		t.Fatal("WithBranch(nil) did not write to main")
	}
}

// TestWithBranch_DoesNotMutateReceiver proves the scope is a copy: the original
// handler keeps writing to main after a scoped copy is taken.
func TestWithBranch_DoesNotMutateReceiver(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	branch, err := f.handler.CreateBranch(ctx, "scratch", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	scoped := f.handler.WithBranch(branch)
	if scoped == f.handler {
		t.Fatal("WithBranch returned the receiver, want a copy")
	}

	res, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	mainEvents, err := f.eventStore.ReadBranch(ctx, domain.MainBranchID, 0, 100)
	if err != nil {
		t.Fatalf("ReadBranch(main) failed: %v", err)
	}
	var found bool
	for _, e := range mainEvents {
		if e.StreamID == res.ID {
			found = true
		}
	}
	if !found {
		t.Error("the original handler stopped writing to main after WithBranch")
	}
}

// TestBranchIsolation_LinkChild covers the child-link path, which reaches
// execute only since the family commands were routed through it.
func TestBranchIsolation_LinkChild(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	parent, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	child, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Byron", Surname: "King"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	family, err := f.handler.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &parent.ID})
	if err != nil {
		t.Fatalf("CreateFamily failed: %v", err)
	}

	branch, err := f.handler.CreateBranch(ctx, "child-hypothesis", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}

	if _, err := f.handler.WithBranch(branch).LinkChild(ctx, command.LinkChildInput{
		FamilyID: family.ID,
		ChildID:  child.ID,
	}); err != nil {
		t.Fatalf("branch-scoped LinkChild failed: %v", err)
	}

	onBranch, err := f.readStore.GetFamilyChildren(ctx, domain.BranchID(branch.ID), family.ID)
	if err != nil {
		t.Fatalf("GetFamilyChildren on branch failed: %v", err)
	}
	if len(onBranch) != 1 || onBranch[0].PersonID != child.ID {
		t.Errorf("branch children = %+v, want the linked child", onBranch)
	}

	onMain, err := f.readStore.GetFamilyChildren(ctx, domain.MainBranchID, family.ID)
	if err != nil {
		t.Fatalf("GetFamilyChildren on main failed: %v", err)
	}
	if len(onMain) != 0 {
		t.Errorf("main children = %+v, want none", onMain)
	}
}

// TestBranchIsolation_FamilyDeleteAndUnlink pins down the remaining two family
// mutations on a branch, so the HTTP layer knows which operations are safe to
// expose with a branch parameter.
func TestBranchIsolation_FamilyDeleteAndUnlink(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	parent, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	child, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Byron", Surname: "King"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	withChild, err := f.handler.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &parent.ID})
	if err != nil {
		t.Fatalf("CreateFamily failed: %v", err)
	}
	if _, err := f.handler.LinkChild(ctx, command.LinkChildInput{FamilyID: withChild.ID, ChildID: child.ID}); err != nil {
		t.Fatalf("LinkChild failed: %v", err)
	}
	childless, err := f.handler.CreateFamily(ctx, command.CreateFamilyInput{Partner1ID: &parent.ID})
	if err != nil {
		t.Fatalf("CreateFamily failed: %v", err)
	}

	branch, err := f.handler.CreateBranch(ctx, "prune", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	scoped := f.handler.WithBranch(branch)

	// Unlink on the branch: gone from the branch, still linked on main.
	if err := scoped.UnlinkChild(ctx, command.UnlinkChildInput{FamilyID: withChild.ID, ChildID: child.ID}); err != nil {
		t.Fatalf("branch-scoped UnlinkChild failed: %v", err)
	}
	onBranch, err := f.readStore.GetFamilyChildren(ctx, domain.BranchID(branch.ID), withChild.ID)
	if err != nil {
		t.Fatalf("GetFamilyChildren on branch failed: %v", err)
	}
	if len(onBranch) != 0 {
		t.Errorf("branch children = %+v, want none after unlink", onBranch)
	}
	onMain, err := f.readStore.GetFamilyChildren(ctx, domain.MainBranchID, withChild.ID)
	if err != nil {
		t.Fatalf("GetFamilyChildren on main failed: %v", err)
	}
	if len(onMain) != 1 {
		t.Errorf("main children = %+v, want the link untouched", onMain)
	}

	// Delete on the branch: tombstoned on the branch, alive on main.
	if err := scoped.DeleteFamily(ctx, command.DeleteFamilyInput{ID: childless.ID, Version: childless.Version}); err != nil {
		t.Fatalf("branch-scoped DeleteFamily failed: %v", err)
	}
	bf, err := f.readStore.GetFamily(ctx, domain.BranchID(branch.ID), childless.ID)
	if err != nil {
		t.Fatalf("GetFamily on branch failed: %v", err)
	}
	if bf != nil {
		t.Error("family still visible on the branch after a branch-scoped delete (missing tombstone)")
	}
	mf, err := f.readStore.GetFamily(ctx, domain.MainBranchID, childless.ID)
	if err != nil {
		t.Fatalf("GetFamily on main failed: %v", err)
	}
	if mf == nil {
		t.Error("branch-scoped delete removed the family from main")
	}
}

// ============================================================================
// Branch-scoped command reads (the fix that makes a branch usable past its
// first write). Every one of these fails when the command layer resolves
// entities on main: the version check compares main's version against the
// branch's stream, and a branch-only entity has no main row at all.
// ============================================================================

// TestBranchSequentialPersonUpdates is the headline case: before command reads
// were branch-scoped, the second update on a branch was an unsatisfiable
// version check — main's version and the branch's stream version diverge after
// the first write.
func TestBranchSequentialPersonUpdates(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	person, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	branch, err := f.handler.CreateBranch(ctx, "surnames", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	scoped := f.handler.WithBranch(branch)

	version := person.Version
	for _, surname := range []string{"Byron", "King", "Noel"} {
		s := surname
		res, err := scoped.UpdatePerson(ctx, command.UpdatePersonInput{
			ID:      person.ID,
			Surname: command.Set(s),
			Version: version,
		})
		if err != nil {
			t.Fatalf("branch UpdatePerson to %q failed: %v", surname, err)
		}
		version = res.Version

		onBranch, err := f.readStore.GetPerson(ctx, domain.BranchID(branch.ID), person.ID)
		if err != nil {
			t.Fatalf("GetPerson on branch failed: %v", err)
		}
		if onBranch.Surname != surname {
			t.Errorf("branch surname = %q, want %q", onBranch.Surname, surname)
		}
		if onBranch.Version != version {
			t.Errorf("branch read-model version = %d, want %d", onBranch.Version, version)
		}
	}
	if version != person.Version+3 {
		t.Errorf("final version = %d, want %d", version, person.Version+3)
	}

	// Main is untouched by all three.
	onMain, err := f.readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
	if err != nil {
		t.Fatalf("GetPerson on main failed: %v", err)
	}
	if onMain.Surname != "Lovelace" {
		t.Errorf("main surname = %q, want it untouched", onMain.Surname)
	}
	if onMain.Version != person.Version {
		t.Errorf("main version = %d, want %d", onMain.Version, person.Version)
	}
}

// TestBranchOnlyPersonIsEditable covers the 404 dead end: a person created on a
// branch has no mainline row, so a main-scoped read resolved to nil and every
// subsequent command reported ErrPersonNotFound.
func TestBranchOnlyPersonIsEditable(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	branch, err := f.handler.CreateBranch(ctx, "new-person", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	scoped := f.handler.WithBranch(branch)

	person, err := scoped.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ghost", Surname: "Ancestor"})
	if err != nil {
		t.Fatalf("branch CreatePerson failed: %v", err)
	}

	place := "Bristol"
	updated, err := scoped.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:         person.ID,
		BirthPlace: command.Set(place),
		Version:    person.Version,
	})
	if err != nil {
		t.Fatalf("branch UpdatePerson on a branch-only person failed: %v", err)
	}

	onBranch, err := f.readStore.GetPerson(ctx, domain.BranchID(branch.ID), person.ID)
	if err != nil {
		t.Fatalf("GetPerson on branch failed: %v", err)
	}
	if onBranch.BirthPlace != "Bristol" {
		t.Errorf("branch birth place = %q, want Bristol", onBranch.BirthPlace)
	}

	// Still invisible on main, and deletable on the branch.
	if onMain, err := f.readStore.GetPerson(ctx, domain.MainBranchID, person.ID); err != nil || onMain != nil {
		t.Fatalf("branch-only person leaked onto main: person=%v err=%v", onMain, err)
	}
	if err := scoped.DeletePerson(ctx, command.DeletePersonInput{ID: person.ID, Version: updated.Version}); err != nil {
		t.Fatalf("branch DeletePerson on a branch-only person failed: %v", err)
	}
}

// TestBranchNameLifecycle exercises add/update/remove as a sequence on one
// branch — each step depends on the previous step's branch state.
func TestBranchNameLifecycle(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	person, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	// CreatePerson records the primary name on main, so the branch's alias is an
	// addition to an existing bucket rather than the first name.

	branch, err := f.handler.CreateBranch(ctx, "aliases", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	scoped := f.handler.WithBranch(branch)

	added, err := scoped.AddName(ctx, command.AddNameInput{
		PersonID:  person.ID,
		GivenName: "Augusta",
		Surname:   "Byron",
	})
	if err != nil {
		t.Fatalf("branch AddName failed: %v", err)
	}

	nickname := "Ada"
	if _, err := scoped.UpdateName(ctx, command.UpdateNameInput{
		PersonID: person.ID,
		NameID:   added.ID,
		Nickname: command.Set(nickname),
	}); err != nil {
		t.Fatalf("branch UpdateName failed: %v", err)
	}

	branchNames, err := f.readStore.GetPersonNames(ctx, domain.BranchID(branch.ID), person.ID)
	if err != nil {
		t.Fatalf("GetPersonNames on branch failed: %v", err)
	}
	if len(branchNames) != 2 {
		t.Fatalf("branch names = %d, want 2 (the primary plus the alias)", len(branchNames))
	}

	if err := scoped.DeleteName(ctx, command.DeleteNameInput{PersonID: person.ID, NameID: added.ID}); err != nil {
		t.Fatalf("branch DeleteName failed: %v", err)
	}
	branchNames, err = f.readStore.GetPersonNames(ctx, domain.BranchID(branch.ID), person.ID)
	if err != nil {
		t.Fatalf("GetPersonNames on branch failed: %v", err)
	}
	if len(branchNames) != 1 {
		t.Errorf("branch names after delete = %d, want 1", len(branchNames))
	}

	// Main still has only the name CreatePerson generated.
	mainNames, err := f.readStore.GetPersonNames(ctx, domain.MainBranchID, person.ID)
	if err != nil {
		t.Fatalf("GetPersonNames on main failed: %v", err)
	}
	if len(mainNames) != 1 {
		t.Errorf("main names = %d, want 1 - the branch alias leaked", len(mainNames))
	}
}

// TestBranchDeletePersonAfterEdit deletes on a branch after a prior branch write
// (so the branch's version is ahead of main's) and checks the tombstone.
func TestBranchDeletePersonAfterEdit(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	person, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	branch, err := f.handler.CreateBranch(ctx, "prune-person", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	scoped := f.handler.WithBranch(branch)

	note := "duplicate of another record"
	edited, err := scoped.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      person.ID,
		Notes:   command.Set(note),
		Version: person.Version,
	})
	if err != nil {
		t.Fatalf("branch UpdatePerson failed: %v", err)
	}

	if err := scoped.DeletePerson(ctx, command.DeletePersonInput{
		ID:      person.ID,
		Version: edited.Version,
		Reason:  "hypothesis rejected",
	}); err != nil {
		t.Fatalf("branch DeletePerson after a branch edit failed: %v", err)
	}

	// Tombstoned on the branch: the main fallback must not resurrect them.
	onBranch, err := f.readStore.GetPerson(ctx, domain.BranchID(branch.ID), person.ID)
	if err != nil {
		t.Fatalf("GetPerson on branch failed: %v", err)
	}
	if onBranch != nil {
		t.Errorf("person still visible on the branch after delete: %+v", onBranch)
	}

	onMain, err := f.readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
	if err != nil {
		t.Fatalf("GetPerson on main failed: %v", err)
	}
	if onMain == nil {
		t.Fatal("branch delete removed the person from main")
	}
	if onMain.Notes != "" {
		t.Errorf("main notes = %q, want empty - the branch edit leaked", onMain.Notes)
	}
}

// TestUnscopedHandler_ReadsResolveMain is the regression guard for the read
// change: with no branch scope every command read resolves on main exactly as
// before, including the not-found and version-conflict paths.
func TestUnscopedHandler_ReadsResolveMain(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	person, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}

	// A person that exists only on a branch is invisible to the unscoped handler.
	branch, err := f.handler.CreateBranch(ctx, "hidden", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	branchOnly, err := f.handler.WithBranch(branch).CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ghost"})
	if err != nil {
		t.Fatalf("branch CreatePerson failed: %v", err)
	}
	surname := "Nobody"
	if _, err := f.handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      branchOnly.ID,
		Surname: command.Set(surname),
		Version: branchOnly.Version,
	}); !errors.Is(err, command.ErrPersonNotFound) {
		t.Errorf("unscoped UpdatePerson of a branch-only person = %v, want ErrPersonNotFound", err)
	}

	// A branch edit to a main person does not disturb the unscoped version check.
	byron := "Byron"
	if _, err := f.handler.WithBranch(branch).UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      person.ID,
		Surname: command.Set(byron),
		Version: person.Version,
	}); err != nil {
		t.Fatalf("branch UpdatePerson failed: %v", err)
	}
	if _, err := f.handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      person.ID,
		Surname: command.Set(byron),
		Version: person.Version + 1,
	}); !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Errorf("unscoped UpdatePerson with a branch-derived version = %v, want ErrConcurrencyConflict", err)
	}
	res, err := f.handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      person.ID,
		Surname: command.Set(byron),
		Version: person.Version,
	})
	if err != nil {
		t.Fatalf("unscoped UpdatePerson with main's version failed: %v", err)
	}
	if res.Version != person.Version+1 {
		t.Errorf("main version = %d, want %d", res.Version, person.Version+1)
	}
}

// TestRollback_RefusedOnBranchScopedHandler covers the mixed-scope trap: the
// Rollback* commands read the current version and the deleted flag from main but
// append through execute on the handler's scope, so on a branch they would check
// a main-derived expected version against the branch's independent counter.
// They must refuse up front instead.
func TestRollback_RefusedOnBranchScopedHandler(t *testing.T) {
	f := newBranchFixture()
	ctx := context.Background()

	person, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: "Ada", Surname: "Lovelace"})
	if err != nil {
		t.Fatalf("CreatePerson failed: %v", err)
	}
	byron := "Byron"
	updated, err := f.handler.UpdatePerson(ctx, command.UpdatePersonInput{
		ID:      person.ID,
		Surname: command.Set(byron),
		Version: person.Version,
	})
	if err != nil {
		t.Fatalf("UpdatePerson failed: %v", err)
	}

	branch, err := f.handler.CreateBranch(ctx, "rollback-attempt", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	scoped := f.handler.WithBranch(branch)

	// The guard runs before any store access, so an arbitrary ID is enough for
	// the entity types with no fixture.
	rollbacks := []struct {
		name string
		call func() error
	}{
		{"Person", func() error { _, err := scoped.RollbackPerson(ctx, person.ID, 1); return err }},
		{"Family", func() error { _, err := scoped.RollbackFamily(ctx, uuid.New(), 1); return err }},
		{"Source", func() error { _, err := scoped.RollbackSource(ctx, uuid.New(), 1); return err }},
		{"Citation", func() error { _, err := scoped.RollbackCitation(ctx, uuid.New(), 1); return err }},
		{"Media", func() error { _, err := scoped.RollbackMedia(ctx, uuid.New(), 1); return err }},
	}
	for _, rb := range rollbacks {
		if err := rb.call(); !errors.Is(err, command.ErrRollbackNotBranchScoped) {
			t.Errorf("Rollback%s on a branch-scoped handler = %v, want ErrRollbackNotBranchScoped", rb.name, err)
		}
	}

	// Nothing was appended: the branch holds only its BranchCreated event.
	branchEvents, err := f.eventStore.ReadBranch(ctx, domain.BranchID(branch.ID), 0, 100)
	if err != nil {
		t.Fatalf("ReadBranch failed: %v", err)
	}
	if len(branchEvents) != 1 {
		t.Errorf("branch holds %d events after refused rollbacks, want 1 (BranchCreated)", len(branchEvents))
	}

	// The unscoped handler still rolls back normally.
	res, err := f.handler.RollbackPerson(ctx, person.ID, 1)
	if err != nil {
		t.Fatalf("mainline RollbackPerson failed: %v", err)
	}
	if res.NewVersion != updated.Version+1 {
		t.Errorf("NewVersion = %d, want %d", res.NewVersion, updated.Version+1)
	}
	onMain, err := f.readStore.GetPerson(ctx, domain.MainBranchID, person.ID)
	if err != nil {
		t.Fatalf("GetPerson failed: %v", err)
	}
	if onMain.Surname != "Lovelace" {
		t.Errorf("main surname after rollback = %q, want %q", onMain.Surname, "Lovelace")
	}
}

// driftSeed is the mainline fixture the branch-aware projection probes run
// against: two partners, a family, a linked child, an extra name, and one of
// each person/family fact (#757).
type driftSeed struct {
	f           *branchFixture
	branch      *domain.Branch
	person      uuid.UUID
	partner     uuid.UUID
	child       uuid.UUID
	family      uuid.UUID
	name        uuid.UUID
	lifeEvent   uuid.UUID
	attribute   uuid.UUID
	association uuid.UUID
	source      uuid.UUID
	citation    uuid.UUID
	note        uuid.UUID
	media       uuid.UUID
	mediaTag    uuid.UUID
	// GPS artifacts (#760), all about seed.person.
	analysis     uuid.UUID
	conflict     uuid.UUID
	researchLog  uuid.UUID
	proofSummary uuid.UUID
}

func seedDriftFixture(t *testing.T) driftSeed {
	t.Helper()
	f := newBranchFixture()
	ctx := context.Background()

	newPerson := func(given, surname string) uuid.UUID {
		res, err := f.handler.CreatePerson(ctx, command.CreatePersonInput{GivenName: given, Surname: surname})
		if err != nil {
			t.Fatalf("CreatePerson(%s) failed: %v", given, err)
		}
		return res.ID
	}
	seed := driftSeed{f: f}
	seed.person = newPerson("Ada", "Lovelace")
	seed.partner = newPerson("William", "King")
	seed.child = newPerson("Byron", "King")

	family, err := f.handler.CreateFamily(ctx, command.CreateFamilyInput{
		Partner1ID:    &seed.person,
		Partner2ID:    &seed.partner,
		MarriagePlace: "London",
	})
	if err != nil {
		t.Fatalf("CreateFamily failed: %v", err)
	}
	seed.family = family.ID

	if _, err := f.handler.LinkChild(ctx, command.LinkChildInput{
		FamilyID:     seed.family,
		ChildID:      seed.child,
		RelationType: "biological",
	}); err != nil {
		t.Fatalf("LinkChild failed: %v", err)
	}

	name, err := f.handler.AddName(ctx, command.AddNameInput{
		PersonID:  seed.person,
		GivenName: "Augusta",
		Surname:   "Byron",
		NameType:  "birth",
	})
	if err != nil {
		t.Fatalf("AddName failed: %v", err)
	}
	seed.name = name.ID

	// Life events and attributes have no command of their own (GEDCOM import
	// writes them), so seed them through the projector on main.
	mainProjector := repository.NewProjector(f.readStore, f.branchStore)
	burial := domain.NewLifeEvent(seed.person, domain.FactPersonBurial)
	burial.Place = "Oak Grove"
	if err := mainProjector.Project(ctx, domain.NewLifeEventCreatedFromModel(burial), 1, domain.MainBranchID); err != nil {
		t.Fatalf("seed life event failed: %v", err)
	}
	seed.lifeEvent = burial.ID
	occupation := domain.NewAttribute(seed.person, domain.FactPersonOccupation, "Mathematician")
	if err := mainProjector.Project(ctx, domain.NewAttributeCreatedFromModel(occupation), 1, domain.MainBranchID); err != nil {
		t.Fatalf("seed attribute failed: %v", err)
	}
	seed.attribute = occupation.ID
	assoc, err := f.handler.CreateAssociation(ctx, command.CreateAssociationInput{
		PersonID: seed.person, AssociateID: seed.partner, Role: "witness",
	})
	if err != nil {
		t.Fatalf("CreateAssociation failed: %v", err)
	}
	seed.association = assoc.ID

	// Evidence (#758): a source cited once, and a shared note.
	src, err := f.handler.CreateSource(ctx, command.CreateSourceInput{Title: "1880 Census", SourceType: "census"})
	if err != nil {
		t.Fatalf("CreateSource failed: %v", err)
	}
	seed.source = src.ID
	cit, err := f.handler.CreateCitation(ctx, command.CreateCitationInput{
		SourceID: src.ID, FactType: string(domain.FactPersonBirth), FactOwnerID: seed.person, Page: "12",
	})
	if err != nil {
		t.Fatalf("CreateCitation failed: %v", err)
	}
	seed.citation = cit.ID
	note, err := f.handler.CreateNote(ctx, command.CreateNoteInput{Text: "Seen in the parish register"})
	if err != nil {
		t.Fatalf("CreateNote failed: %v", err)
	}
	seed.note = note.ID

	// Media (#759): one photo of the person, with its bytes on main.
	photo, err := f.handler.UploadMedia(ctx, command.UploadMediaInput{
		EntityType: "person", EntityID: seed.person, Title: "Portrait",
		MediaType: "photo", Filename: "portrait.jpg", FileData: createTestJPEG(),
	})
	if err != nil {
		t.Fatalf("UploadMedia failed: %v", err)
	}
	seed.media = photo.ID
	// A tag of the person on that photo (ADR-015).
	tag, err := f.handler.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: photo.ID, PersonID: &seed.person, Left: 1, Top: 1})
	if err != nil {
		t.Fatalf("CreateMediaTag failed: %v", err)
	}
	seed.mediaTag = tag.ID

	// GPS artifacts (#760): two disagreeing analyses of the person's birth (the
	// second records an open evidence conflict), a research log and a proof.
	analysis, err := f.handler.CreateEvidenceAnalysis(ctx, command.CreateEvidenceAnalysisInput{
		FactType: string(domain.FactPersonBirth), SubjectID: seed.person, Conclusion: "Born 1815",
	})
	if err != nil {
		t.Fatalf("CreateEvidenceAnalysis failed: %v", err)
	}
	seed.analysis = analysis.ID
	rival, err := f.handler.CreateEvidenceAnalysis(ctx, command.CreateEvidenceAnalysisInput{
		FactType: string(domain.FactPersonBirth), SubjectID: seed.person, Conclusion: "Born 1816",
	})
	if err != nil {
		t.Fatalf("CreateEvidenceAnalysis (rival) failed: %v", err)
	}
	if rival.ConflictID == nil {
		t.Fatal("rival analysis recorded no evidence conflict")
	}
	seed.conflict = *rival.ConflictID
	researchLog, err := f.handler.CreateResearchLog(ctx, command.CreateResearchLogInput{
		SubjectID: seed.person, SubjectType: "person", Repository: "County Archive",
		SearchDescription: "Baptisms 1810-1820", Outcome: string(domain.ResearchOutcomeNotFound),
		SearchDate: time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("CreateResearchLog failed: %v", err)
	}
	seed.researchLog = researchLog.ID
	proof, err := f.handler.CreateProofSummary(ctx, command.CreateProofSummaryInput{
		FactType: string(domain.FactPersonBirth), SubjectID: seed.person,
		Conclusion: "Born 1815", Argument: "The census and the register agree",
	})
	if err != nil {
		t.Fatalf("CreateProofSummary failed: %v", err)
	}
	seed.proofSummary = proof.ID

	// A mainline dismissal (#1036) for the DuplicateRestored probe to restore.
	if err := f.handler.DismissDuplicate(ctx, command.DismissDuplicateInput{Person1ID: seed.person, Person2ID: seed.child}); err != nil {
		t.Fatalf("DismissDuplicate failed: %v", err)
	}

	branch, err := f.handler.CreateBranch(ctx, "drift-probe", "")
	if err != nil {
		t.Fatalf("CreateBranch failed: %v", err)
	}
	seed.branch = branch

	return seed
}

// branchAwareProbes builds one representative event per entry in
// command.BranchAwareEventTypes. The key set is asserted to equal that allowlist,
// so an event type added to the allowlist without a probe here fails the test.
var branchAwareProbes = map[string]func(s driftSeed) domain.Event{
	"PersonCreated": func(driftSeed) domain.Event {
		return domain.NewPersonCreated(domain.NewPerson("Grace", "Hopper"))
	},
	"PersonUpdated": func(s driftSeed) domain.Event {
		return domain.NewPersonUpdated(s.person, map[string]any{"surname": "Byron"})
	},
	"PersonDeleted": func(s driftSeed) domain.Event {
		return domain.NewPersonDeleted(s.person, "branch hypothesis")
	},
	"FamilyCreated": func(s driftSeed) domain.Event {
		return domain.NewFamilyCreated(domain.NewFamilyWithPartners(&s.person, &s.partner))
	},
	"FamilyUpdated": func(s driftSeed) domain.Event {
		return domain.NewFamilyUpdated(s.family, map[string]any{"marriage_place": "Kent"})
	},
	"FamilyDeleted": func(s driftSeed) domain.Event {
		return domain.NewFamilyDeleted(s.family, "branch hypothesis")
	},
	"ChildLinkedToFamily": func(s driftSeed) domain.Event {
		return domain.NewChildLinkedToFamily(domain.NewFamilyChild(s.family, s.partner, domain.ChildBiological))
	},
	"ChildUnlinkedFromFamily": func(s driftSeed) domain.Event {
		return domain.NewChildUnlinkedFromFamily(s.family, s.child)
	},
	"NameAdded": func(s driftSeed) domain.Event {
		return domain.NewNameAdded(domain.NewPersonName(s.person, "Annabella", "Milbanke"))
	},
	"NameUpdated": func(s driftSeed) domain.Event {
		pn := domain.NewPersonName(s.person, "Annabella", "Milbanke")
		pn.ID = s.name
		return domain.NewNameUpdated(pn)
	},
	"NameRemoved": func(s driftSeed) domain.Event {
		return domain.NewNameRemoved(s.person, s.name)
	},
	"LifeEventCreated": func(s driftSeed) domain.Event {
		return domain.NewLifeEventCreatedFromModel(domain.NewLifeEvent(s.child, domain.FactPersonBurial))
	},
	"LifeEventUpdated": func(s driftSeed) domain.Event {
		return domain.NewLifeEventUpdated(s.lifeEvent, map[string]any{"place": "Kensal Green"})
	},
	"LifeEventDeleted": func(s driftSeed) domain.Event {
		return domain.NewLifeEventDeleted(s.lifeEvent, "branch hypothesis")
	},
	"AttributeCreated": func(s driftSeed) domain.Event {
		return domain.NewAttributeCreatedFromModel(domain.NewAttribute(s.child, domain.FactPersonOccupation, "Poet"))
	},
	"AttributeUpdated": func(s driftSeed) domain.Event {
		return domain.NewAttributeUpdated(s.attribute, map[string]any{"value": "Analyst"})
	},
	"AttributeDeleted": func(s driftSeed) domain.Event {
		return domain.NewAttributeDeleted(s.attribute, "branch hypothesis")
	},
	"AssociationCreated": func(s driftSeed) domain.Event {
		return domain.NewAssociationCreated(domain.NewAssociation(s.child, s.partner, "godparent"))
	},
	"AssociationUpdated": func(s driftSeed) domain.Event {
		return domain.NewAssociationUpdated(s.association, map[string]any{"role": "godparent"})
	},
	"AssociationDeleted": func(s driftSeed) domain.Event {
		return domain.NewAssociationDeleted(s.association, "branch hypothesis")
	},
	"SourceCreated": func(s driftSeed) domain.Event {
		return domain.NewSourceCreated(domain.NewSource("Parish Register", domain.SourceChurch))
	},
	"SourceUpdated": func(s driftSeed) domain.Event {
		return domain.NewSourceUpdated(s.source, map[string]any{"title": "1880 Census (retitled)"})
	},
	"SourceDeleted": func(s driftSeed) domain.Event {
		return domain.NewSourceDeleted(s.source, "branch hypothesis")
	},
	"CitationCreated": func(s driftSeed) domain.Event {
		return domain.NewCitationCreated(domain.NewCitation(s.source, domain.FactPersonDeath, s.person))
	},
	"CitationUpdated": func(s driftSeed) domain.Event {
		return domain.NewCitationUpdated(s.citation, map[string]any{"page": "13"})
	},
	"CitationDeleted": func(s driftSeed) domain.Event {
		return domain.NewCitationDeleted(s.citation, "branch hypothesis")
	},
	"NoteCreated": func(s driftSeed) domain.Event {
		return domain.NewNoteCreated(domain.NewNote("Branch-only note"))
	},
	"NoteUpdated": func(s driftSeed) domain.Event {
		return domain.NewNoteUpdated(s.note, map[string]any{"text": "Revised on the branch"})
	},
	"NoteDeleted": func(s driftSeed) domain.Event {
		return domain.NewNoteDeleted(s.note, "branch hypothesis")
	},
	"MediaCreated": func(s driftSeed) domain.Event {
		m := domain.NewMedia("Branch scan", "person", s.child)
		m.MimeType = "image/jpeg"
		m.MediaType = domain.MediaPhoto
		m.Filename = "scan.jpg"
		m.FileData = createTestJPEG()
		m.FileSize = int64(len(m.FileData))
		return domain.NewMediaCreated(m)
	},
	"MediaUpdated": func(s driftSeed) domain.Event {
		return domain.NewMediaUpdated(s.media, map[string]any{"title": "Portrait (branch reading)"})
	},
	"MediaDeleted": func(s driftSeed) domain.Event {
		return domain.NewMediaDeleted(s.media, "branch hypothesis")
	},
	// Photo tags (ADR-015).
	"MediaTagCreated": func(s driftSeed) domain.Event {
		return domain.NewMediaTagCreated(domain.NewMediaTag(s.media, &s.child, 2, 2, nil, nil))
	},
	"MediaTagUpdated": func(s driftSeed) domain.Event {
		return domain.NewMediaTagUpdated(s.mediaTag, map[string]any{"person_id": nil})
	},
	"MediaTagDeleted": func(s driftSeed) domain.Event {
		return domain.NewMediaTagDeleted(s.mediaTag, "branch hypothesis")
	},
	// GPS artifacts (#760).
	"EvidenceAnalysisCreated": func(s driftSeed) domain.Event {
		return domain.NewEvidenceAnalysisCreated(domain.NewEvidenceAnalysis(domain.FactPersonDeath, s.person, "Died 1852"))
	},
	"EvidenceAnalysisUpdated": func(s driftSeed) domain.Event {
		return domain.NewEvidenceAnalysisUpdated(s.analysis, map[string]any{"conclusion": "Born 1814"})
	},
	"EvidenceAnalysisDeleted": func(s driftSeed) domain.Event {
		return domain.NewEvidenceAnalysisDeleted(s.analysis, "branch hypothesis")
	},
	"EvidenceConflictDetected": func(s driftSeed) domain.Event {
		return domain.NewEvidenceConflictDetected(domain.NewEvidenceConflict(
			domain.FactPersonDeath, s.person, []uuid.UUID{s.analysis}, "branch-only disagreement"))
	},
	"EvidenceConflictResolved": func(s driftSeed) domain.Event {
		return domain.NewEvidenceConflictResolved(s.conflict, "The register wins", domain.ConflictStatusResolved)
	},
	"ResearchLogCreated": func(s driftSeed) domain.Event {
		return domain.NewResearchLogCreated(domain.NewResearchLog(s.person, "person", "Parish Chest",
			"Burials 1850-1855", domain.ResearchOutcomeFound, time.Date(2024, 4, 1, 0, 0, 0, 0, time.UTC)))
	},
	"ResearchLogUpdated": func(s driftSeed) domain.Event {
		return domain.NewResearchLogUpdated(s.researchLog, map[string]any{"outcome": string(domain.ResearchOutcomeFound)})
	},
	"ResearchLogDeleted": func(s driftSeed) domain.Event {
		return domain.NewResearchLogDeleted(s.researchLog, "branch hypothesis")
	},
	"ProofSummaryCreated": func(s driftSeed) domain.Event {
		return domain.NewProofSummaryCreated(domain.NewProofSummary(domain.FactPersonDeath, s.person, "Died 1852", "The burial register"))
	},
	"ProofSummaryUpdated": func(s driftSeed) domain.Event {
		return domain.NewProofSummaryUpdated(s.proofSummary, map[string]any{"argument": "Revised on the branch"})
	},
	"ProofSummaryDeleted": func(s driftSeed) domain.Event {
		return domain.NewProofSummaryDeleted(s.proofSummary, "branch hypothesis")
	},
	// Person merge (#834): the seeded person owns a name, a life event, an
	// attribute, an association, a citation, a photo and every GPS artifact,
	// is a partner of the family whose child's pedigree names them, so merging
	// them away exercises every step of the projection at once.
	"PersonMerged": func(s driftSeed) domain.Event {
		return domain.NewPersonMerged(s.partner, s.person,
			map[string]any{"id": s.person.String()},
			map[string]any{"birth_place": "London"},
			[]uuid.UUID{s.family}, []uuid.UUID{s.citation}, []uuid.UUID{s.name},
			[]uuid.UUID{s.lifeEvent}, []uuid.UUID{s.media})
	},
	// Duplicate dismissals (#1036): the pair is its own aggregate.
	"DuplicateDismissed": func(s driftSeed) domain.Event {
		pair, _ := domain.NewDuplicatePair(s.person, s.partner)
		return domain.NewDuplicateDismissed(pair, "not the same person")
	},
	"DuplicateRestored": func(s driftSeed) domain.Event {
		pair, _ := domain.NewDuplicatePair(s.person, s.child)
		return domain.NewDuplicateRestored(pair)
	},
}

// mainRows is the mainline read-model state a branch-scoped projection must
// leave byte-identical.
type mainRows struct {
	Persons      []*repository.PersonReadModel
	Names        [][]repository.PersonNameReadModel
	Edges        []*repository.PedigreeEdge
	Family       *repository.FamilyReadModel
	Children     []repository.FamilyChildReadModel
	Events       [][]repository.EventReadModel
	Attributes   [][]repository.AttributeReadModel
	Associations [][]repository.AssociationReadModel
	Citations    [][]repository.CitationReadModel
	Source       *repository.SourceReadModel
	SourceCites  []repository.CitationReadModel
	Note         *repository.NoteReadModel
	Media        *repository.MediaReadModel
	MediaTags    []repository.MediaTagReadModel
	// GPS artifacts (#760).
	Analysis      *repository.EvidenceAnalysisReadModel
	Conflict      *repository.EvidenceConflictReadModel
	ResearchLog   *repository.ResearchLogReadModel
	ProofSummary  *repository.ProofSummaryReadModel
	OpenConflicts []repository.EvidenceConflictReadModel
	Analyses      []repository.EvidenceAnalysisReadModel
}

func readMainRows(t *testing.T, s driftSeed) mainRows {
	t.Helper()
	ctx := context.Background()
	rs := s.f.readStore

	var rows mainRows
	for _, id := range []uuid.UUID{s.person, s.partner, s.child} {
		person, err := rs.GetPerson(ctx, domain.MainBranchID, id)
		if err != nil {
			t.Fatalf("GetPerson(main, %s) failed: %v", id, err)
		}
		names, err := rs.GetPersonNames(ctx, domain.MainBranchID, id)
		if err != nil {
			t.Fatalf("GetPersonNames(main, %s) failed: %v", id, err)
		}
		edge, err := rs.GetPedigreeEdge(ctx, domain.MainBranchID, id)
		if err != nil {
			t.Fatalf("GetPedigreeEdge(main, %s) failed: %v", id, err)
		}
		events, err := rs.ListEventsForPerson(ctx, domain.MainBranchID, id)
		if err != nil {
			t.Fatalf("ListEventsForPerson(main, %s) failed: %v", id, err)
		}
		attributes, err := rs.ListAttributesForPerson(ctx, domain.MainBranchID, id)
		if err != nil {
			t.Fatalf("ListAttributesForPerson(main, %s) failed: %v", id, err)
		}
		associations, err := rs.ListAssociationsForPerson(ctx, domain.MainBranchID, id)
		if err != nil {
			t.Fatalf("ListAssociationsForPerson(main, %s) failed: %v", id, err)
		}
		rows.Persons = append(rows.Persons, person)
		rows.Names = append(rows.Names, names)
		rows.Edges = append(rows.Edges, edge)
		rows.Events = append(rows.Events, events)
		rows.Attributes = append(rows.Attributes, attributes)
		rows.Associations = append(rows.Associations, associations)
		citations, err := rs.GetCitationsForPerson(ctx, domain.MainBranchID, id)
		if err != nil {
			t.Fatalf("GetCitationsForPerson(main, %s) failed: %v", id, err)
		}
		rows.Citations = append(rows.Citations, citations)
	}

	source, err := rs.GetSource(ctx, domain.MainBranchID, s.source)
	if err != nil {
		t.Fatalf("GetSource(main) failed: %v", err)
	}
	rows.Source = source
	sourceCites, err := rs.GetCitationsForSource(ctx, domain.MainBranchID, s.source)
	if err != nil {
		t.Fatalf("GetCitationsForSource(main) failed: %v", err)
	}
	rows.SourceCites = sourceCites
	note, err := rs.GetNote(ctx, domain.MainBranchID, s.note)
	if err != nil {
		t.Fatalf("GetNote(main) failed: %v", err)
	}
	rows.Note = note
	// GetMediaWithData, so main's bytes are compared too (#759).
	media, err := rs.GetMediaWithData(ctx, domain.MainBranchID, s.media)
	if err != nil {
		t.Fatalf("GetMediaWithData(main) failed: %v", err)
	}
	rows.Media = media
	if rows.MediaTags, err = rs.ListMediaTagsForMedia(ctx, domain.MainBranchID, s.media); err != nil {
		t.Fatalf("ListMediaTagsForMedia(main) failed: %v", err)
	}

	// GPS artifacts (#760).
	if rows.Analysis, err = rs.GetEvidenceAnalysis(ctx, domain.MainBranchID, s.analysis); err != nil {
		t.Fatalf("GetEvidenceAnalysis(main) failed: %v", err)
	}
	if rows.Conflict, err = rs.GetEvidenceConflict(ctx, domain.MainBranchID, s.conflict); err != nil {
		t.Fatalf("GetEvidenceConflict(main) failed: %v", err)
	}
	if rows.ResearchLog, err = rs.GetResearchLog(ctx, domain.MainBranchID, s.researchLog); err != nil {
		t.Fatalf("GetResearchLog(main) failed: %v", err)
	}
	if rows.ProofSummary, err = rs.GetProofSummary(ctx, domain.MainBranchID, s.proofSummary); err != nil {
		t.Fatalf("GetProofSummary(main) failed: %v", err)
	}
	if rows.OpenConflicts, err = rs.ListUnresolvedConflicts(ctx, domain.MainBranchID); err != nil {
		t.Fatalf("ListUnresolvedConflicts(main) failed: %v", err)
	}
	if rows.Analyses, err = rs.GetAnalysesBySubject(ctx, domain.MainBranchID, s.person); err != nil {
		t.Fatalf("GetAnalysesBySubject(main) failed: %v", err)
	}

	family, err := rs.GetFamily(ctx, domain.MainBranchID, s.family)
	if err != nil {
		t.Fatalf("GetFamily(main) failed: %v", err)
	}
	children, err := rs.GetFamilyChildren(ctx, domain.MainBranchID, s.family)
	if err != nil {
		t.Fatalf("GetFamilyChildren(main) failed: %v", err)
	}
	rows.Family = family
	rows.Children = children

	return rows
}

// readMainOnlyCounts totals every read-model table as main sees it — the
// still-main-only tables and, for good measure, main's view of the branch-keyed
// fact tables. A branch-scoped projection must not add a row to any of them —
// that is precisely what disqualifies an event type from the allowlist.
func readMainOnlyCounts(t *testing.T, s driftSeed) map[string]int {
	t.Helper()
	ctx := context.Background()
	rs := s.f.readStore
	opts := repository.ListOptions{Limit: 100}

	tables := []struct {
		name  string
		count func() (int, error)
	}{
		{"sources", func() (int, error) { _, n, err := rs.ListSources(ctx, opts); return n, err }},
		{"citations", func() (int, error) { _, n, err := rs.ListCitations(ctx, opts); return n, err }},
		{"life_events", func() (int, error) { _, n, err := rs.ListEvents(ctx, opts); return n, err }},
		{"attributes", func() (int, error) { _, n, err := rs.ListAttributes(ctx, opts); return n, err }},
		{"notes", func() (int, error) { _, n, err := rs.ListNotes(ctx, opts); return n, err }},
		{"submitters", func() (int, error) { _, n, err := rs.ListSubmitters(ctx, opts); return n, err }},
		{"repositories", func() (int, error) { _, n, err := rs.ListRepositories(ctx, opts); return n, err }},
		{"associations", func() (int, error) { _, n, err := rs.ListAssociations(ctx, opts); return n, err }},
		{"lds_ordinances", func() (int, error) { _, n, err := rs.ListLDSOrdinances(ctx, opts); return n, err }},
		{"evidence_analyses", func() (int, error) { _, n, err := rs.ListEvidenceAnalyses(ctx, opts); return n, err }},
		{"evidence_conflicts", func() (int, error) { _, n, err := rs.ListEvidenceConflicts(ctx, opts); return n, err }},
		{"research_logs", func() (int, error) { _, n, err := rs.ListResearchLogs(ctx, opts); return n, err }},
		{"proof_summaries", func() (int, error) { _, n, err := rs.ListProofSummaries(ctx, opts); return n, err }},
		{"duplicate_dismissals", func() (int, error) { _, n, err := rs.ListDuplicateDismissals(ctx, opts); return n, err }},
		{"media_for_person", func() (int, error) {
			_, n, err := rs.ListMediaForEntity(ctx, "person", s.person, opts)
			return n, err
		}},
	}

	counts := make(map[string]int, len(tables))
	for _, table := range tables {
		n, err := table.count()
		if err != nil {
			t.Fatalf("counting %s failed: %v", table.name, err)
		}
		counts[table.name] = n
	}
	return counts
}

// TestBranchAwareEventTypes_LeaveMainUntouched is the drift guard between
// command.BranchAwareEventTypes and the projection handlers in
// internal/repository/projection.go (the third hand-maintained sync point
// alongside ES-007 and PR-004). For every allowlisted event type it projects a
// representative event on a branch and asserts the mainline read model — both
// the branch-keyed rows and every still-main-only table — is unchanged.
//
// It catches the dangerous direction: an event type that is on the allowlist
// while its handler writes main, so a branch edit would silently land there. It
// does NOT catch the reverse (a projection handler that became branch-aware but
// was never added to the allowlist — that only over-restricts branches, and
// issue #676 is the tracked path for adding them), and it does not verify that
// the branch overlay itself is written correctly; the TestBranchIsolation* and
// TestBranch* lifecycle tests cover that half.
func TestBranchAwareEventTypes_LeaveMainUntouched(t *testing.T) {
	allowed := command.BranchAwareEventTypes()
	if len(allowed) != len(branchAwareProbes) {
		t.Fatalf("BranchAwareEventTypes has %d entries but %d probes are defined; keep branchAwareProbes in sync",
			len(allowed), len(branchAwareProbes))
	}
	for _, eventType := range allowed {
		if _, ok := branchAwareProbes[eventType]; !ok {
			t.Fatalf("no probe for allowlisted event type %q; add one so its main-safety is proven", eventType)
		}
	}

	ctx := context.Background()
	for _, eventType := range allowed {
		t.Run(eventType, func(t *testing.T) {
			s := seedDriftFixture(t)

			event := branchAwareProbes[eventType](s)
			if event.EventType() != eventType {
				t.Fatalf("probe for %q builds a %q event", eventType, event.EventType())
			}

			beforeRows := readMainRows(t, s)
			beforeCounts := readMainOnlyCounts(t, s)

			projector := repository.NewProjector(s.f.readStore, s.f.branchStore)
			if err := projector.Project(ctx, event, 2, domain.BranchID(s.branch.ID)); err != nil {
				t.Fatalf("projecting %s on the branch failed: %v", eventType, err)
			}

			if afterRows := readMainRows(t, s); !reflect.DeepEqual(beforeRows, afterRows) {
				t.Errorf("%s projected on a branch changed main's read model:\nbefore %+v\nafter  %+v",
					eventType, beforeRows, afterRows)
			}
			for table, before := range beforeCounts {
				if after := readMainOnlyCounts(t, s)[table]; after != before {
					t.Errorf("%s projected on a branch changed the main-only %s table: %d rows, want %d",
						eventType, table, after, before)
				}
			}
		})
	}
}

// conflictBlindEventTypes are the branch-writable event types that summarizeStreams
// deliberately extracts nothing from, with the reason each is safe.
//
// A *Created event opens a stream the branch alone owns, so there is no main-side
// counterpart to disagree with; two independent creates of the same identity are
// caught separately, by the GEDCOM-xref create-vs-create scan, not by field
// comparison. Everything else must be comparable.
var conflictBlindEventTypes = map[string]string{
	"PersonCreated": "opens a branch-only stream; identity collisions are the create_create scan's job",
	"FamilyCreated": "opens a branch-only stream; identity collisions are the create_create scan's job",
	// Person/family facts (#757): each fact is its own aggregate (the stream id is
	// the fact's id, not its owner's), so a *Created opens a stream nothing on main
	// can have touched.
	"LifeEventCreated":   "opens a branch-only stream; identity collisions are the create_create scan's job",
	"AttributeCreated":   "opens a branch-only stream; identity collisions are the create_create scan's job",
	"AssociationCreated": "opens a branch-only stream; identity collisions are the create_create scan's job",
	// Evidence (#758): each source, citation and note is its own aggregate, so a
	// *Created opens a stream nothing on main can have touched. (CitationCreated
	// also bumps its source's citation count, but that is a projection-side
	// derivation re-computed when the event replays on merge, not a field edit.)
	"SourceCreated":   "opens a branch-only stream; identity collisions are the create_create scan's job",
	"CitationCreated": "opens a branch-only stream; identity collisions are the create_create scan's job",
	"NoteCreated":     "opens a branch-only stream; identity collisions are the create_create scan's job",
	// Media (#759): each media item is its own aggregate, so MediaCreated opens a
	// stream nothing on main can have touched.
	"MediaCreated": "opens a branch-only stream; identity collisions are the create_create scan's job",
	// Photo tags (ADR-015): each tag is its own aggregate.
	"MediaTagCreated": "opens a branch-only stream; identity collisions are the create_create scan's job",
	// GPS artifacts (#760): each analysis, evidence conflict, research log and
	// proof summary is its own aggregate, so its create opens a stream nothing on
	// main can have touched. (EvidenceConflictDetected is the evidence conflict's
	// create; EvidenceConflictResolved is compared, see applyEvidenceConflictResolved.)
	"EvidenceAnalysisCreated":  "opens a branch-only stream; identity collisions are the create_create scan's job",
	"EvidenceConflictDetected": "opens a branch-only stream; identity collisions are the create_create scan's job",
	"ResearchLogCreated":       "opens a branch-only stream; identity collisions are the create_create scan's job",
	"ProofSummaryCreated":      "opens a branch-only stream; identity collisions are the create_create scan's job",
}

// TestBranchAwareEventTypes_AreConflictComparable is the drift guard between the
// two hand-maintained lists that together decide whether a branch edit gets
// reviewed: command.BranchAwareEventTypes (what a branch may write) and
// query.ConflictComparable (what the merge conflict scan can see).
//
// An event type on the first list but not the second is silent data loss, not a
// missing feature: the branch may make the edit, the classifier reports no
// conflict, and the merge promotes it over main's concurrent change with no
// review. That is exactly how NameAdded/NameUpdated/NameRemoved slipped through
// — NameUpdated ends in "Updated" but carries no Changes map, so the scan read
// nothing from it.
//
// Adding a branch-writable event type therefore forces a conscious choice here:
// teach the classifier to compare it, or record why it needs no comparison.
func TestBranchAwareEventTypes_AreConflictComparable(t *testing.T) {
	for _, eventType := range command.BranchAwareEventTypes() {
		t.Run(eventType, func(t *testing.T) {
			reason, blind := conflictBlindEventTypes[eventType]
			seenByScan := query.ConflictComparable(eventType)

			switch {
			case seenByScan && blind:
				t.Errorf("%s is comparable but is still listed as conflict-blind (%q); drop it from conflictBlindEventTypes",
					eventType, reason)
			case !seenByScan && !blind:
				t.Errorf("%s is branch-writable but the merge conflict scan extracts nothing from it, "+
					"so a branch edit would be promoted over a concurrent main change without review. "+
					"Teach summarizeStreams to fold it, or add it to conflictBlindEventTypes with a reason.",
					eventType)
			}
		})
	}
}
