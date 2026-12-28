package command_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/media"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/testutil/exiftest"
	"github.com/cacack/my-family/internal/testutil/tifftest"
)

// thumbnailOf returns the thumbnail an upload of file gets.
func thumbnailOf(t *testing.T, file []byte) []byte {
	t.Helper()
	thumbnail, err := media.GenerateThumbnail(file, media.DefaultThumbnailOptions())
	if err != nil || len(thumbnail) == 0 {
		t.Fatalf("thumbnail = %d bytes, %v", len(thumbnail), err)
	}
	return thumbnail
}

// earlierUpload returns the upload of a w x h photo with orientation o as a
// release before #2024 recorded it: its thumbnail ignores the orientation.
func earlierUpload(t *testing.T, owner uuid.UUID, w, h, o int) domain.MediaCreated {
	t.Helper()
	m := domain.NewMedia("Porch", "person", owner)
	m.MimeType, m.MediaType, m.Filename = "image/jpeg", domain.MediaPhoto, "porch.jpg"
	m.FileData, m.ThumbnailData = exiftest.JPEG(t, w, h, o), thumbnailOf(t, exiftest.JPEG(t, w, h, 0))
	m.FileSize = int64(len(m.FileData))
	return domain.NewMediaCreated(m)
}

// earlierPNGUpload is earlierUpload for a PNG, as a release before #2036
// recorded it.
func earlierPNGUpload(t *testing.T, owner uuid.UUID, w, h, o int) domain.MediaCreated {
	t.Helper()
	m := earlierUpload(t, owner, w, h, o)
	m.MimeType, m.Filename = "image/png", "porch.png"
	m.FileData, m.ThumbnailData = exiftest.PNG(t, w, h, o), thumbnailOf(t, exiftest.PNG(t, w, h, 0))
	m.FileSize = int64(len(m.FileData))
	return m
}

// earlierTIFFUpload is earlierUpload for a TIFF, as a release before #2251
// recorded it.
func earlierTIFFUpload(t *testing.T, owner uuid.UUID, w, h, o int) domain.MediaCreated {
	t.Helper()
	file := func(o int) []byte {
		return tifftest.Format{Width: w, Height: h, Photometric: tifftest.BlackIsZero, Samples: 1, Orientation: o}.
			Encode(t, func(x, _, _ int) uint16 { return uint16(x * 0xFFFF / w) }) // #nosec G115 -- at most 65535
	}
	m := earlierUpload(t, owner, w, h, o)
	m.MimeType, m.Filename = "image/tiff", "porch.tif"
	m.FileData, m.ThumbnailData = file(o), thumbnailOf(t, file(0))
	m.FileSize = int64(len(m.FileData))
	return m
}

func (f *restoreFixture) regenerate() command.RegenerateThumbnailsResult {
	f.t.Helper()
	result, err := f.h.RegenerateSidewaysThumbnails(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return result
}

// TestRegenerateSidewaysThumbnails (#2029): every JPEG, PNG and TIFF stored sideways gets
// an upright thumbnail, once, wherever its files are; nothing else changes.
func TestRegenerateSidewaysThumbnails(t *testing.T) {
	for _, storage := range fileStorages() {
		t.Run(storage.name, func(t *testing.T) {
			ctx := context.Background()
			f := newRestoreFixture(t)
			f.h = storage.handler(f.h)
			person := f.person("Avery")

			sideways := map[uuid.UUID]domain.MediaCreated{}
			for o := 5; o <= 8; o++ {
				e := earlierUpload(t, person, 640, 480, o)
				sideways[f.write("Media", storage.event(t, e))] = e
			}
			scan := earlierPNGUpload(t, person, 640, 480, 6)
			sideways[f.write("Media", storage.event(t, scan))] = scan
			tiff := earlierTIFFUpload(t, person, 640, 480, 8)
			sideways[f.write("Media", storage.event(t, tiff))] = tiff
			// Its sides do not tell a square photo's thumbnail is sideways.
			square := earlierUpload(t, person, 400, 400, 6)
			sideways[f.write("Media", storage.event(t, square))] = square

			for _, o := range []int{0, 1, 3} {
				f.write("Media", storage.event(t, earlierUpload(t, person, 640, 480, o)))
			}
			f.write("Media", storage.event(t, earlierPNGUpload(t, person, 640, 480, 0)))
			f.write("Media", storage.event(t, earlierTIFFUpload(t, person, 640, 480, 0)))
			current := earlierUpload(t, person, 640, 480, 6)
			current.ThumbnailData = thumbnailOf(t, current.FileData)
			f.write("Media", storage.event(t, current))
			f.write("Media", storage.event(t, domain.MediaCreated{BaseEvent: domain.NewBaseEvent(), MediaID: uuid.New(),
				EntityType: "person", EntityID: person, Title: "Deed", MimeType: "application/pdf", FileData: []byte("%PDF"), FileSize: 4}))
			f.write("Media", domain.MediaCreated{BaseEvent: domain.NewBaseEvent(), MediaID: uuid.New(),
				EntityType: "person", EntityID: person, Title: "Reference", MimeType: "image/jpeg"})

			before := f.head()
			result := f.regenerate()
			if result.Regenerated != len(sideways) || len(result.MissingFiles)+len(result.Failed)+result.OnBranches != 0 {
				t.Errorf("result = %+v, want %d regenerated and nothing else", result, len(sideways))
			}
			log, err := f.events.ReadAll(ctx, int64(before), 100)
			if err != nil || len(log) != len(sideways) {
				t.Fatalf("%d events appended, %v, want %d", len(log), err, len(sideways))
			}
			for _, evt := range log {
				if _, ok := sideways[evt.StreamID]; !ok || evt.EventType != "MediaThumbnailRegenerated" {
					t.Errorf("appended a %s to %s", evt.EventType, evt.StreamID)
				}
			}

			check := func(when string) {
				t.Helper()
				for id, uploaded := range sideways {
					row, err := f.read.GetMediaWithData(ctx, domain.MainBranchID, id)
					if err != nil || row == nil {
						t.Fatalf("%s: item = %v, %v", when, row, err)
					}
					file, thumbnail := row.FileData, row.ThumbnailData
					if storage.files != nil {
						if storage.logged {
							file = storage.files.files[row.ContentHash]
						}
						if len(thumbnail) > 0 {
							t.Errorf("%s: the row holds the thumbnail's bytes, want a hash", when)
						}
						thumbnail = storage.files.files[row.ThumbnailHash]
					}
					if when == "after the run" && !bytes.Equal(file, uploaded.FileData) {
						t.Errorf("%s: the original changed", when)
					}
					if !bytes.Equal(thumbnail, thumbnailOf(t, uploaded.FileData)) {
						t.Errorf("%s: the thumbnail is not the upright one", when)
					}
					w, h, _ := media.ImageSize(uploaded.FileData)
					if tw, th, ok := media.ImageSize(thumbnail); !ok || (tw < th) != (w < h) || (tw == th) != (w == h) {
						t.Errorf("%s: thumbnail is %dx%d, the photo shows as %dx%d", when, tw, th, w, h)
					}
				}
			}
			check("after the run")

			before = f.head()
			if again := f.regenerate(); again.Regenerated != 0 || f.head() != before {
				t.Errorf("a second run = %+v and appended %d events, want none", again, f.head()-before)
			}

			// A restore of the owner brings back the upright thumbnail, and
			// what brought it back is the one a later restore uses.
			for range 2 {
				f.deleteAndRestore(t, person)
				check("after a delete and restore")
			}
		})
	}
}

// TestRegenerateSidewaysThumbnails_HandedOn: a file that moves to a linked copy
// takes the new thumbnail with it.
func TestRegenerateSidewaysThumbnails_HandedOn(t *testing.T) {
	ctx := context.Background()
	f := newRestoreFixture(t)
	ada, bea := f.person("Ada"), f.person("Bea")
	uploaded := earlierUpload(t, ada, 640, 480, 6)
	photo := f.write("Media", uploaded)
	link, err := f.h.LinkMedia(ctx, command.LinkMediaInput{ID: photo, EntityType: "person", EntityID: bea})
	if err != nil {
		t.Fatal(err)
	}
	if result := f.regenerate(); result.Regenerated != 1 {
		t.Fatalf("result = %+v, want the item that stores the file", result)
	}
	if err := f.h.DeletePerson(ctx, command.DeletePersonInput{ID: ada, Version: f.version(ada)}); err != nil {
		t.Fatal(err)
	}
	thumbnail, err := f.read.GetMediaThumbnail(ctx, domain.MainBranchID, link.ID)
	if err != nil || !bytes.Equal(thumbnail.Data, thumbnailOf(t, uploaded.FileData)) {
		t.Errorf("the copy's thumbnail is not the upright one (%v)", err)
	}
	if result := f.regenerate(); result.Regenerated != 0 {
		t.Errorf("result = %+v, want nothing left", result)
	}
}

// TestRegenerateSidewaysThumbnails_LeftAlone: a photo whose file is missing or
// damaged, one no thumbnail can be made of and one only a branch shows are
// reported, and stay as they were.
func TestRegenerateSidewaysThumbnails_LeftAlone(t *testing.T) {
	ctx := context.Background()
	f := newRevertFixture(t)
	storage := fileStorages()[1]
	f.h = storage.handler(f.h)
	person := f.person("Avery")

	missing, damaged := earlierUpload(t, person, 640, 480, 6), earlierUpload(t, person, 640, 482, 6)
	for _, e := range []domain.MediaCreated{missing, damaged} {
		f.write("Media", storage.event(t, e))
	}
	row, err := f.read.GetMediaWithData(ctx, domain.MainBranchID, missing.MediaID)
	if err != nil {
		t.Fatal(err)
	}
	delete(storage.files.files, row.ContentHash)
	if row, err = f.read.GetMediaWithData(ctx, domain.MainBranchID, damaged.MediaID); err != nil {
		t.Fatal(err)
	}
	storage.files.files[row.ContentHash] = exiftest.JPEG(t, 8, 4, 6)

	broken := earlierUpload(t, person, 640, 480, 6)
	broken.FileData = broken.FileData[:len(broken.FileData)/2]
	broken.FileSize = int64(len(broken.FileData))
	f.write("Media", storage.event(t, broken))

	f.fork()
	f.change("Media", storage.event(t, earlierUpload(t, person, 640, 484, 6)))
	f.change("Media", storage.event(t, earlierUpload(t, person, 640, 480, 1)))
	f.change("Media", domain.NewMediaUpdated(missing.MediaID, map[string]any{"title": "On the branch"}))

	before := f.head()
	result := f.regenerate()
	slices.SortFunc(result.MissingFiles, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	wantMissing := []uuid.UUID{missing.MediaID, damaged.MediaID}
	slices.SortFunc(wantMissing, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	if result.Regenerated != 0 || !slices.Equal(result.MissingFiles, wantMissing) ||
		!slices.Equal(result.Failed, []uuid.UUID{broken.MediaID}) || result.OnBranches != 1 {
		t.Errorf("result = %+v", result)
	}
	if f.head() != before {
		t.Errorf("%d events appended, want none", f.head()-before)
	}

	// Once merged, the branch's photo is main's.
	f.mergeBranch()
	if result := f.regenerate(); result.Regenerated != 1 || result.OnBranches != 0 {
		t.Errorf("after the merge = %+v, want the branch's photo regenerated", result)
	}
}

// TestRegenerateSidewaysThumbnails_OtherEncoder: an upright thumbnail another
// build encoded differently is left as it is.
func TestRegenerateSidewaysThumbnails_OtherEncoder(t *testing.T) {
	for _, storage := range fileStorages() {
		t.Run(storage.name, func(t *testing.T) {
			f := newRestoreFixture(t)
			f.h = storage.handler(f.h)
			e := earlierUpload(t, f.person("Avery"), 640, 480, 6)
			opts := media.DefaultThumbnailOptions()
			opts.Quality = 40
			var err error
			if e.ThumbnailData, err = media.GenerateThumbnail(e.FileData, opts); err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(e.ThumbnailData, thumbnailOf(t, e.FileData)) {
				t.Fatal("the encodings are the same, want them to differ")
			}
			f.write("Media", storage.event(t, e))
			if result := f.regenerate(); result.Regenerated != 0 {
				t.Errorf("result = %+v, want the upright thumbnail left", result)
			}
		})
	}
}

// TestRegenerateSidewaysThumbnails_OwnerDeletedOnBranch: a new thumbnail on
// main is not a change the branch missed, so its delete of the owner still
// merges, and a revert brings the photo back upright. A real change after it
// still refuses the merge.
func TestRegenerateSidewaysThumbnails_OwnerDeletedOnBranch(t *testing.T) {
	ctx := context.Background()
	setUp := func() (f *revertFixture, uploaded domain.MediaCreated) {
		f = newRevertFixture(t)
		person := f.person("Avery")
		uploaded = earlierUpload(t, person, 640, 480, 6)
		f.write("Media", uploaded)
		f.fork()
		f.change("Person", domain.NewPersonDeleted(person, ""))
		if result := f.regenerate(); result.Regenerated != 1 {
			t.Fatalf("result = %+v, want the photo regenerated", result)
		}
		return f, uploaded
	}

	f, uploaded := setUp()
	f.mergeBranch()
	if row, err := f.read.GetMedia(ctx, domain.MainBranchID, uploaded.MediaID); err != nil || row != nil {
		t.Fatalf("after the merge the photo is %v, %v, want it gone with its owner", row, err)
	}
	f.revert(nil)
	thumbnail, err := f.read.GetMediaThumbnail(ctx, domain.MainBranchID, uploaded.MediaID)
	if err != nil || !bytes.Equal(thumbnail.Data, thumbnailOf(t, uploaded.FileData)) {
		t.Errorf("after the revert the thumbnail is not the upright one (%v)", err)
	}

	f, uploaded = setUp()
	f.write("Media", domain.NewMediaUpdated(uploaded.MediaID, map[string]any{"title": "Renamed on main"}))
	blockers, err := f.h.PrecheckMerge(ctx, command.PrecheckMergeInput{BranchID: f.branch.ID})
	if err != nil || len(blockers) != 1 || blockers[0].Kind != command.BlockerOwnerDeleteOrphansMedia {
		t.Errorf("with a change after the new thumbnail: blockers = %+v, %v, want the photo's", blockers, err)
	}
}

// failingMediaReads fails the read named fail.
type failingMediaReads struct {
	repository.ReadModelStore
	fail string
}

var errMediaRead = errors.New("read failed")

func (s failingMediaReads) ListAllMedia(ctx context.Context, branchID domain.BranchID) ([]repository.MediaReadModel, error) {
	if s.fail == "list" || (s.fail == "branch list" && !branchID.IsMain()) {
		return nil, errMediaRead
	}
	return s.ReadModelStore.ListAllMedia(ctx, branchID)
}

func (s failingMediaReads) GetMediaWithData(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (*repository.MediaReadModel, error) {
	if s.fail == "file" {
		return nil, errMediaRead
	}
	return s.ReadModelStore.GetMediaWithData(ctx, branchID, id)
}

func (s failingMediaReads) GetMediaThumbnail(ctx context.Context, branchID domain.BranchID, id uuid.UUID) (repository.MediaContent, error) {
	if s.fail == "thumbnail" {
		return repository.MediaContent{}, errMediaRead
	}
	return s.ReadModelStore.GetMediaThumbnail(ctx, branchID, id)
}

// TestRegenerateSidewaysThumbnails_Errors: a failed read or a refused write
// stops the run with its cause.
func TestRegenerateSidewaysThumbnails_Errors(t *testing.T) {
	ctx := context.Background()
	f := newRevertFixture(t)
	f.write("Media", earlierUpload(t, f.person("Avery"), 640, 480, 6))
	f.fork()

	if _, err := f.h.WithBranch(f.branch).RegenerateSidewaysThumbnails(ctx); !errors.Is(err, command.ErrEventTypeNotBranchAware) {
		t.Errorf("on a branch: err = %v, want ErrEventTypeNotBranchAware", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.h.RegenerateSidewaysThumbnails(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: err = %v, want context.Canceled", err)
	}
	for _, fail := range []string{"list", "file", "thumbnail", "branch list"} {
		h := command.NewHandlerWithBranches(f.events, failingMediaReads{f.read, fail}, f.branches, nil)
		if _, err := h.RegenerateSidewaysThumbnails(ctx); !errors.Is(err, errMediaRead) {
			t.Errorf("%s: err = %v, want the read's", fail, err)
		}
	}

	// A read model behind the log appends nothing: the version it expects is
	// taken.
	f = newRevertFixture(t)
	photo := f.write("Media", earlierUpload(t, f.person("Avery"), 640, 480, 6))
	ahead := domain.NewMediaUpdated(photo, map[string]any{"title": "Not projected"})
	if err := f.events.Append(ctx, photo, "Media", []domain.Event{ahead}, 1, repository.MainScope); err != nil {
		t.Fatal(err)
	}
	if _, err := f.h.RegenerateSidewaysThumbnails(ctx); !errors.Is(err, repository.ErrConcurrencyConflict) {
		t.Errorf("behind the log: err = %v, want ErrConcurrencyConflict", err)
	}
}
