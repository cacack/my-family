package command

import (
	"context"
	"encoding/binary"
	"fmt"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/repository"
	"github.com/cacack/my-family/internal/repository/memory"
)

// restorePageSize is the page size a restore or a merge revert reads the log
// in.
const restorePageSize = 500

// replayFilePageSize is how many events that may carry a file mainReplay reads
// at a time, so it never holds more than that many files.
const replayFilePageSize = 8

// fileEventTypes are the events that may carry a media item's file.
var fileEventTypes = []string{"MediaCreated", "MediaContentAttached", "MediaRestored", "MediaThumbnailRegenerated"}

// mainReplay replays main's log, once, through the real projector into a
// memory store (ADR-019 §2): the projector is the one authority on what a
// delete cascades, and person merges move owners in ways no single stream
// shows. When it is done the store is main as the log has it, which the live
// read model may lag (#845).
//
// The store holds no file. An item that stores one holds a reference to the
// event that carries it (fileRef), which the projections move as they would
// the file, so readFile can fetch it afterwards.
type mainReplay struct {
	*memory.ReadModelStore

	// head is where main stood when the replay ended.
	head repository.MainHead
	// streams is where each of main's streams ends.
	streams map[uuid.UUID]streamEnd
	// merges maps each person main merged away to the person they were merged
	// into.
	merges map[uuid.UUID]uuid.UUID
	// fileRefs is, by media item, the reference to the last event that carried
	// its file.
	fileRefs map[uuid.UUID][]byte
	// thumbnailRefs is, by the reference to a file, the reference to the last
	// event that made its thumbnail again (#2029), if any did.
	thumbnailRefs map[string][]byte
}

// streamEnd is the last event main has on a stream.
type streamEnd struct {
	streamType string
	version    int64
	eventType  string
}

// replayMain replays main's whole log. At the event at position at, it calls
// around in place of projecting it, with the function that does.
func (h *Handler) replayMain(ctx context.Context, at int64, around func(r *mainReplay, project func() error) error) (*mainReplay, error) {
	return h.replayMainThrough(ctx, func(r *mainReplay, evt *repository.StoredEvent, _ domain.Event, project func() error) error {
		if evt.Position == at {
			return around(r, project)
		}
		return project()
	})
}

// replayHook is called at each event of main's log in place of projecting it,
// with the event as stored and decoded and the function that projects it.
type replayHook func(r *mainReplay, evt *repository.StoredEvent, event domain.Event, project func() error) error

// replayMainThrough replays main's whole log through hook.
func (h *Handler) replayMainThrough(ctx context.Context, hook replayHook) (*mainReplay, error) {
	r := &mainReplay{
		ReadModelStore: memory.NewReadModelStore(),
		streams:        make(map[uuid.UUID]streamEnd),
		merges:         make(map[uuid.UUID]uuid.UUID),
		fileRefs:       make(map[uuid.UUID][]byte),
		thumbnailRefs:  make(map[string][]byte),
	}
	projector := repository.NewProjector(r.ReadModelStore, nil)
	log := newMainLogReader(h.eventStore)
	for {
		evt, err := log.next(ctx)
		if err != nil {
			return nil, err
		}
		if evt == nil {
			return r, nil
		}
		if evt.Position < r.head.Position {
			// Another write committed while the two kinds of page were read.
			return nil, fmt.Errorf("%w: read position %d after %d", repository.ErrMainMoved, evt.Position, r.head.Position)
		}
		r.head.Position = evt.Position
		r.head.Events++
		r.streams[evt.StreamID] = streamEnd{streamType: evt.StreamType, version: evt.Version, eventType: evt.EventType}

		decoded, err := evt.DecodeEvent()
		if err != nil {
			return nil, fmt.Errorf("decoding %s at position %d: %w", evt.EventType, evt.Position, err)
		}
		if merged, ok := decoded.(domain.PersonMerged); ok {
			r.merges[merged.MergedID] = merged.SurvivorID
		}
		decoded = withFileRef(decoded, evt.Position)
		if file, _ := domain.EventFileOf(decoded); len(file.Data) > 0 {
			r.fileRefs[evt.StreamID] = file.Data
		} else if _, ok := decoded.(domain.MediaThumbnailRegenerated); ok {
			r.thumbnailRefs[string(r.fileRefs[evt.StreamID])] = file.Thumbnail
		}
		version := evt.Version
		project := func() error { return projector.Project(ctx, decoded, version, domain.MainBranchID) }
		if err := hook(r, evt, decoded, project); err != nil {
			return nil, fmt.Errorf("replaying %s at position %d: %w", evt.EventType, evt.Position, err)
		}
	}
}

// mainLogReader reads main's events in position order, those that may carry a
// file a few at a time and the rest in larger pages.
type mainLogReader struct {
	events repository.EventStore
	files  mainLogPages
	rest   mainLogPages
}

// mainLogPages pages through main's events of some types.
type mainLogPages struct {
	filter repository.EventTypeFilter
	size   int
	page   []repository.StoredEvent
	after  int64
	// done is set when the last read found nothing after what was read before.
	done bool
}

// read reads the next page.
func (p *mainLogPages) read(ctx context.Context, events repository.EventStore) error {
	page, err := events.ReadBranchTypes(ctx, domain.MainBranchID, p.filter, p.after, p.size)
	if err != nil {
		return fmt.Errorf("reading main's events: %w", err)
	}
	p.page, p.done = page, len(page) == 0
	if !p.done {
		p.after = page[len(page)-1].Position
	}
	return nil
}

func newMainLogReader(events repository.EventStore) *mainLogReader {
	return &mainLogReader{
		events: events,
		files:  mainLogPages{filter: repository.EventTypeFilter{Types: fileEventTypes}, size: replayFilePageSize},
		rest:   mainLogPages{filter: repository.EventTypeFilter{Types: fileEventTypes, Except: true}, size: restorePageSize},
	}
}

// next returns main's next event, or nil at the end of the log.
func (l *mainLogReader) next(ctx context.Context) (*repository.StoredEvent, error) {
	for _, pages := range []*mainLogPages{&l.files, &l.rest} {
		if len(pages.page) == 0 && !pages.done {
			if err := pages.read(ctx, l.events); err != nil {
				return nil, err
			}
		}
	}
	if len(l.files.page) == 0 && len(l.rest.page) == 0 {
		// One kind ended before the other: read both once more, so an event
		// committed meanwhile is not missed.
		for _, pages := range []*mainLogPages{&l.files, &l.rest} {
			if err := pages.read(ctx, l.events); err != nil {
				return nil, err
			}
		}
	}
	from := &l.files
	if len(from.page) == 0 || (len(l.rest.page) > 0 && l.rest.page[0].Position < from.page[0].Position) {
		from = &l.rest
	}
	if len(from.page) == 0 {
		return nil, nil
	}
	evt := from.page[0]
	from.page[0] = repository.StoredEvent{} // let its payload go
	from.page = from.page[1:]
	return &evt, nil
}

// withFileRef replaces the file and thumbnail event carries, as bytes or as
// hashes, by a reference to the event at position.
func withFileRef(event domain.Event, position int64) domain.Event {
	file, ok := domain.EventFileOf(event)
	if !ok {
		return event
	}
	ref := func(data []byte, hash string) []byte {
		if len(data) == 0 && hash == "" {
			return nil
		}
		return binary.BigEndian.AppendUint64(nil, uint64(position)) // #nosec G115 -- a log position is never negative
	}
	return domain.WithEventFile(event, domain.EventFile{
		Data: ref(file.Data, file.ContentHash), Thumbnail: ref(file.Thumbnail, file.ThumbnailHash), Size: file.Size,
	})
}

// readFile returns the file ref names and its thumbnail, as main had them when
// the replay ended, or none for no ref. A file in the media directory comes
// back as its hash.
func (r *mainReplay) readFile(ctx context.Context, h *Handler, ref []byte) (domain.EventFile, error) {
	if len(ref) == 0 {
		return domain.EventFile{}, nil
	}
	file, err := h.readEventFile(ctx, ref)
	if err != nil {
		return domain.EventFile{}, err
	}
	if newer := r.thumbnailRefs[string(ref)]; len(newer) > 0 {
		regenerated, err := h.readEventFile(ctx, newer)
		if err != nil {
			return domain.EventFile{}, err
		}
		file.Thumbnail, file.ThumbnailHash = regenerated.Thumbnail, regenerated.ThumbnailHash
	}
	return file, nil
}

// readEventFile returns what the event ref names carries.
func (h *Handler) readEventFile(ctx context.Context, ref []byte) (domain.EventFile, error) {
	none := domain.EventFile{}
	position := int64(binary.BigEndian.Uint64(ref)) // #nosec G115 -- withFileRef wrote it from an int64
	events, err := h.eventStore.ReadBranch(ctx, domain.MainBranchID, position-1, 1)
	if err != nil {
		return none, fmt.Errorf("reading file event at position %d: %w", position, err)
	}
	if len(events) == 0 || events[0].Position != position {
		return none, fmt.Errorf("reading file event at position %d: %w", position, repository.ErrEventNotFound)
	}
	decoded, err := events[0].DecodeEvent()
	if err != nil {
		return none, fmt.Errorf("decoding file event at position %d: %w", position, err)
	}
	file, ok := domain.EventFileOf(decoded)
	if !ok {
		return none, fmt.Errorf("event at position %d is a %s, which carries no file", position, events[0].EventType)
	}
	if len(file.Data) > 0 {
		file.Size = int64(len(file.Data))
	}
	return file, nil
}
