package command_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/command"
	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// fakeMediaFiles keeps files in memory and records, in steps, how it is used
// together with the log it stores files for.
type fakeMediaFiles struct {
	repository.EventStore
	files                   map[string][]byte
	holdErr, putErr, getErr error
	appendErr               error
	steps                   []string
}

func (f *fakeMediaFiles) Hold(context.Context) (func(), error) {
	if f.holdErr != nil {
		return nil, f.holdErr
	}
	f.steps = append(f.steps, "hold")
	return func() { f.steps = append(f.steps, "release") }, nil
}

func (f *fakeMediaFiles) Put(data []byte) (string, error) {
	f.steps = append(f.steps, "put")
	if f.putErr != nil {
		return "", f.putErr
	}
	hash := mediafiles.Hash(data)
	f.files[hash] = data
	return hash, nil
}

func (f *fakeMediaFiles) Get(hash string) ([]byte, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if data, ok := f.files[hash]; ok {
		return data, nil
	}
	return nil, fmt.Errorf("%w: fake", mediafiles.ErrMissing)
}

func (f *fakeMediaFiles) AppendStreams(ctx context.Context, appends []repository.StreamAppend, opts ...repository.AppendOption) error {
	f.steps = append(f.steps, "append")
	if f.appendErr != nil {
		return f.appendErr
	}
	return f.EventStore.AppendStreams(ctx, appends, opts...)
}

// fileStorage is where the files of a test's events are: in the events, in the
// media directory, or in the events of a server that has a media directory now.
type fileStorage struct {
	name string
	// files is the media directory, or nil.
	files *fakeMediaFiles
	// logged is set when the log holds hashes.
	logged bool
}

func fileStorages() []fileStorage {
	directory := func() *fakeMediaFiles { return &fakeMediaFiles{files: map[string][]byte{}} }
	return []fileStorage{
		{name: "in the database"},
		{name: "in the media directory", files: directory(), logged: true},
		{name: "in the database, with a media directory set since", files: directory()},
	}
}

func (s fileStorage) handler(h *command.Handler) *command.Handler {
	if s.files == nil {
		return h
	}
	return h.WithMediaFiles(s.files)
}

// event returns event as the log holds it.
func (s fileStorage) event(t *testing.T, event domain.Event) domain.Event {
	t.Helper()
	file, ok := domain.EventFileOf(event)
	if !ok || !s.logged {
		return event
	}
	put := func(data []byte) string {
		if len(data) == 0 {
			return ""
		}
		hash, err := s.files.Put(data)
		if err != nil {
			t.Fatal(err)
		}
		return hash
	}
	return domain.WithEventFile(event, domain.EventFile{ContentHash: put(file.Data), ThumbnailHash: put(file.Thumbnail), Size: int64(len(file.Data))})
}

// check checks that item shows file and thumbnail, from the read model and
// from the event that carries them, which hold hashes when there is a media
// directory.
func (s fileStorage) check(t *testing.T, events repository.EventStore, read repository.ReadModelStore, item uuid.UUID, file, thumbnail string) {
	t.Helper()
	ctx := context.Background()
	row, err := read.GetMediaWithData(ctx, domain.MainBranchID, item)
	if err != nil || row == nil {
		t.Fatalf("item = %v, %v, want it there", row, err)
	}
	thumb, err := read.GetMediaThumbnail(ctx, domain.MainBranchID, item)
	if err != nil {
		t.Fatal(err)
	}
	if file != "" && row.FileSize != int64(len(file)) {
		t.Errorf("%s: file size %d, want %d", row.Title, row.FileSize, len(file))
	}
	stored, err := events.ReadStream(ctx, item)
	if err != nil || len(stored) == 0 {
		t.Fatalf("events of %s: %d, %v", row.Title, len(stored), err)
	}
	var logged domain.EventFile
	for i := range stored {
		event, err := stored[i].DecodeEvent()
		if err != nil {
			t.Fatal(err)
		}
		if carried, ok := domain.EventFileOf(event); ok {
			logged = carried
		}
	}
	for what, got := range map[string]domain.EventFile{
		"read model": {Data: row.FileData, ContentHash: row.ContentHash, Thumbnail: thumb.Data, ThumbnailHash: thumb.Hash},
		"last event": logged,
	} {
		for _, held := range []struct {
			part, want string
			data       []byte
			hash       string
		}{{"file", file, got.Data, got.ContentHash}, {"thumbnail", thumbnail, got.Thumbnail, got.ThumbnailHash}} {
			data := held.data
			if s.files != nil {
				if len(held.data) > 0 {
					t.Errorf("%s: the %s holds the %s's bytes, want a hash", row.Title, what, held.part)
				}
				data = s.files.files[held.hash]
			}
			if string(data) != held.want || (held.want == "" && held.hash != "") {
				t.Errorf("%s: the %s has %s %q (hash %q), want %q", row.Title, what, held.part, data, held.hash, held.want)
			}
		}
	}
}

// mediaFilesFixture is a handler storing files in a fake, and a person.
func mediaFilesFixture(t *testing.T) (*command.Handler, *fakeMediaFiles, repository.ReadModelStore, uuid.UUID) {
	t.Helper()
	files := &fakeMediaFiles{EventStore: memory.NewEventStore(), files: map[string][]byte{}}
	read := memory.NewReadModelStore()
	h := command.NewHandler(files, read).WithMediaFiles(files)
	person, err := h.CreatePerson(context.Background(), command.CreatePersonInput{GivenName: "Ada", Surname: "Media"})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(files.steps, "hold") {
		t.Errorf("a change without a file took the media lock: %v", files.steps)
	}
	files.steps = nil
	return h, files, read, person.ID
}

func uploadInput(person uuid.UUID) command.UploadMediaInput {
	return command.UploadMediaInput{EntityType: "person", EntityID: person, Title: "Photo", Filename: "photo.jpg", FileData: createTestJPEG()}
}

// TestUploadMedia_StoresFilesBeforeTheEvent: the file and its thumbnail are
// stored, under the lock, before the event that names them is appended, and
// the lock is released only after (ADR-020 §1).
func TestUploadMedia_StoresFilesBeforeTheEvent(t *testing.T) {
	h, files, read, person := mediaFilesFixture(t)
	ctx := context.Background()
	result, err := h.UploadMedia(ctx, uploadInput(person))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"hold", "put", "put", "append", "release"}; !slices.Equal(files.steps, want) {
		t.Errorf("steps = %v, want %v", files.steps, want)
	}
	m, err := read.GetMediaWithData(ctx, domain.MainBranchID, result.ID)
	if err != nil || m.FileData != nil || m.ThumbnailData != nil || m.ContentHash != mediafiles.Hash(createTestJPEG()) || m.ThumbnailHash == "" {
		t.Errorf("row = %+v, %v; want hashes and no bytes", m, err)
	}

	// The box is checked against the photo's size, read from the file.
	box := func(left int) error {
		_, err := h.CreateMediaTag(ctx, command.CreateMediaTagInput{MediaID: result.ID, Left: left, Width: new(5), Height: new(5)})
		return err
	}
	if err := box(1); err != nil {
		t.Errorf("tag in the photo: %v", err)
	}
	if err := box(1_000_000); err == nil {
		t.Error("tag outside the photo: want an error")
	}
	files.getErr = errors.New("disk fault")
	if err := box(2); !errors.Is(err, files.getErr) {
		t.Errorf("tag with an unreadable photo = %v, want the fault", err)
	}
	files.getErr = mediafiles.ErrMissing
	if err := box(1_000_000); err != nil {
		t.Errorf("tag on a photo whose file is missing = %v, want it taken unchecked", err)
	}
}

// TestUploadMedia_FailedFile: a file that cannot be stored fails the upload
// with nothing appended, and a failure either way gives the lock back.
func TestUploadMedia_FailedFile(t *testing.T) {
	boom := errors.New("boom")
	for _, tt := range []struct {
		name string
		fail func(*fakeMediaFiles)
		want []string
	}{
		{"lock", func(f *fakeMediaFiles) { f.holdErr = boom }, nil},
		{"write", func(f *fakeMediaFiles) { f.putErr = boom }, []string{"hold", "put", "put", "release"}},
		{"append", func(f *fakeMediaFiles) { f.appendErr = boom }, []string{"hold", "put", "put", "append", "release"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, files, read, person := mediaFilesFixture(t)
			tt.fail(files)
			if _, err := h.UploadMedia(context.Background(), uploadInput(person)); !errors.Is(err, boom) {
				t.Errorf("UploadMedia = %v, want boom", err)
			}
			if !slices.Equal(files.steps, tt.want) {
				t.Errorf("steps = %v, want %v", files.steps, tt.want)
			}
			if _, total, err := read.ListMediaForEntity(context.Background(), "person", person, repository.DefaultListOptions()); err != nil || total != 0 {
				t.Errorf("%d items, %v; want none", total, err)
			}
		})
	}
}
