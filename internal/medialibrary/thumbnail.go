package medialibrary

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/cacack/my-family/internal/media"
)

const (
	// maxThumbnailing is how many thumbnails are made at once: a scan can take
	// hundreds of megabytes decoded.
	maxThumbnailing = 2
	// thumbnailTimeout is how long a request waits for a thumbnail, and how
	// long making one waits for its turn.
	thumbnailTimeout = 30 * time.Second
	// maxThumbnailCache is how many bytes of thumbnails are kept, a few
	// thousand of them.
	maxThumbnailCache = 64 << 20
)

// making is a thumbnail being made, for every request that wants it.
type making struct {
	done chan struct{} // closed once data is set
	data []byte        // nil when none could be made
}

// Thumbnail returns the thumbnail of the image ref names, or nil when there is
// none or it cannot be made in time. It is made once per version of the file
// and kept in memory.
func (l *Library) Thumbnail(ctx context.Context, ref string) []byte {
	file := l.Find(ctx, []string{ref})[0]
	if file == nil || !file.HasThumbnail {
		return nil
	}
	v := file.version

	l.mu.Lock()
	if data, ok := l.thumbnails.get(v); ok {
		l.mu.Unlock()
		return data
	}
	m, shared := l.making[v]
	if !shared {
		m = &making{done: make(chan struct{})}
		l.making[v] = m
		// Apart from the request, which may end first: what it began is kept
		// for the next one.
		go l.make(context.WithoutCancel(ctx), ref, v, m)
	}
	l.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, l.thumbnailTimeout)
	defer cancel()
	select {
	case <-m.done:
		return m.data
	case <-ctx.Done():
		return nil
	}
}

// make makes the thumbnail m of version v of the file ref names.
func (l *Library) make(ctx context.Context, ref string, v version, m *making) {
	data, final := l.makeInTurn(ctx, ref, v)
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case len(data) > 0:
		l.thumbnails.add(v, data, int64(len(data)))
	case final:
		// The header promised an image the rest does not hold.
		if known, ok := l.facts.get(v); ok {
			known.hasThumbnail = false
			l.facts.add(v, known, 1)
		}
	}
	m.data = data
	delete(l.making, v)
	close(m.done)
}

// makeInTurn waits for its turn and makes the thumbnail. When it returns
// none, final tells whether this version of the file has none, rather than that
// it could not be read this time.
func (l *Library) makeInTurn(ctx context.Context, ref string, v version) (data []byte, final bool) {
	turn, cancel := context.WithTimeout(ctx, l.thumbnailTimeout)
	defer cancel()
	select {
	case l.thumbnailing <- struct{}{}:
		defer func() { <-l.thumbnailing }()
	case <-turn.Done():
		return nil, false
	}
	file, f := l.Open(ctx, ref)
	if file == nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	if file.version != v {
		return nil, false
	}
	if l.beforeRead != nil {
		l.beforeRead()
	}
	content := make([]byte, v.size) // at most media.MaxThumbnailFileSize
	if _, err := io.ReadFull(f, content); err != nil {
		l.logUnreadable(&os.PathError{Op: "read", Path: v.name, Err: err})
		return nil, false
	}
	thumbnail, err := generate(content)
	if err != nil {
		l.logUnreadable(fmt.Errorf("thumbnail of %s: %w", v.name, err))
	}
	return thumbnail, true
}

// generate is media.GenerateThumbnail, with a panic of an image decoder as an
// error, since this does not run in a request's goroutine.
func generate(content []byte) (thumbnail []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			thumbnail, err = nil, fmt.Errorf("decoding the image: %v", r)
		}
	}()
	return media.GenerateThumbnail(content, media.DefaultThumbnailOptions())
}
