// Package medialibrary reads the user's own media folder, MEDIA_LIBRARY_DIR
// (ADR-020 §7). A GEDCOM names media files by path but does not contain them;
// this package finds the file a path names in that folder. It never writes
// there.
//
// The folder may be a network share, so nothing here takes its absence, or a
// file's, for an error: the file is just not found, and is looked for again the
// next time. A share can also stall, and a blocked file call cannot be
// canceled, so every one runs apart from the request that waits for it, for a
// limited time and in a limited number. Reading a found file to its end is not
// limited so: a stalled read holds the download, or the thumbnail's turn, that
// it is for.
package medialibrary

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cacack/my-family/internal/media"
)

const (
	// lookupTimeout is how long a lookup, or a page's worth of them, may take
	// before its files read as not found.
	lookupTimeout = 3 * time.Second
	// maxLookups is how many lookups may be outstanding, stalled ones
	// included.
	maxLookups = 16
	// findAllTimeout is how long FindAll may take.
	findAllTimeout = 30 * time.Second
	// findAllLookups is how many of the maxLookups one FindAll has outstanding,
	// so that a long list leaves some for the other requests.
	findAllLookups = maxLookups / 2
	// maxFacts is how many files' facts are remembered.
	maxFacts = 20_000
	// logInterval is how often at most a failure to read the folder is logged,
	// as one page of a gallery can meet a hundred of them.
	logInterval = time.Minute
	// unknownType is the type of content media.DetectMimeType does not know,
	// and the one every file an upload would refuse is served as.
	unknownType = "application/octet-stream"
)

// Library is a media folder. Its methods are safe for concurrent use.
type Library struct {
	path          string
	mediaDir      string // MEDIA_DIR, or ""
	database      string // the SQLite database's file, or ""
	lookupTimeout time.Duration
	lookups       chan struct{} // holds one element per outstanding lookup

	thumbnailTimeout time.Duration
	thumbnailing     chan struct{} // holds one element per thumbnail being made

	mu         sync.Mutex // guards what follows
	facts      *lru[version, facts]
	thumbnails *lru[version, []byte]
	making     map[version]*making
	logged     time.Time

	beforeLookup func() // for tests: called in each lookup, where a share stalls
	beforeRead   func() // for tests: called as a thumbnail's file is read
}

// version names a file as it was at one time, so that what is remembered of
// it is not used once it has changed.
type version struct {
	name    string // within the folder
	size    int64
	modTime int64 // Unix nanoseconds
}

// facts are what the content of a file says about it.
type facts struct {
	mimeType     string
	detectedType string
	hasThumbnail bool
}

// File describes a file found in the library.
type File struct {
	Name string // its base name
	Size int64  // in bytes, never 0
	// MimeType is a type an upload accepts, found from the content, or
	// "application/octet-stream" for every other file.
	MimeType string
	// DetectedType is the type found from the content whether or not an upload
	// accepts it, "" when the content is of no known type. It may have
	// parameters, as "text/plain; charset=utf-8" does. It says what the file is,
	// not what it may be served as: that is MimeType.
	DetectedType string
	// HasThumbnail reports whether Thumbnail makes one, as far as the file's
	// header tells.
	HasThumbnail bool

	version version
}

// New returns the library at dir, which need not exist. mediaDir is
// MEDIA_DIR and database the file of the SQLite database in use, each "" when
// there is none: the library refuses to be read while it overlaps them (Check).
func New(dir, mediaDir, database string) (*Library, error) {
	l := &Library{
		lookupTimeout:    lookupTimeout,
		lookups:          make(chan struct{}, maxLookups),
		thumbnailTimeout: thumbnailTimeout,
		thumbnailing:     make(chan struct{}, maxThumbnailing),
		facts:            newLRU[version, facts](maxFacts),
		thumbnails:       newLRU[version, []byte](maxThumbnailCache),
		making:           make(map[version]*making),
	}
	var err error
	if l.path, err = absolute(dir); err != nil {
		return nil, err
	}
	if l.mediaDir, err = absolute(mediaDir); err != nil {
		return nil, err
	}
	if l.database, err = absolute(database); err != nil {
		return nil, err
	}
	return l, nil
}

// Check returns an error wrapping ErrOverlap when the library must not be
// used, and otherwise reports whether the folder is there now. One that does
// not answer in time is not there; every lookup checks again for the overlap.
func (l *Library) Check(ctx context.Context) (available bool, err error) {
	type result struct {
		available bool
		err       error
	}
	r, _ := bounded(ctx, l, func() result {
		if err := l.checkOverlap(); err != nil {
			return result{err: err}
		}
		info, err := os.Stat(l.path)
		return result{available: err == nil && info.IsDir()}
	}, func(result) {})
	return r.available, r.err
}

// Find describes the file each of refs, the FILE values of a GEDCOM, names in
// the library: element i is that of refs[i], nil when there is none. All of
// them together take no longer than one lookup may; timedOut[i] reports that
// the folder did not answer for refs[i] by then, so that its file may be there.
func (l *Library) Find(ctx context.Context, refs []string) (found []*File, timedOut []bool) {
	ctx, cancel := context.WithTimeout(ctx, l.lookupTimeout)
	defer cancel()
	found, timedOut = make([]*File, len(refs)), make([]bool, len(refs))
	// Once for them all: it takes many file calls.
	checkOverlap := sync.OnceValue(l.checkOverlap)
	var wg sync.WaitGroup
	for i, ref := range refs {
		if len(candidates(ref)) == 0 {
			continue
		}
		wg.Go(func() {
			file, answered := l.find(ctx, ref, checkOverlap)
			found[i], timedOut[i] = file, !answered
		})
	}
	wg.Wait()
	return found, timedOut
}

// FindAll is Find for any number of refs, such as those of a whole tree: each
// lookup has its own time limit. The first that exceeds it ends them all, as
// the folder does not answer, and so does findAllTimeout; complete is then
// false, and the files not reached are nil.
func (l *Library) FindAll(ctx context.Context, refs []string) (found []*File, complete bool) {
	ctx, cancel := context.WithTimeout(ctx, findAllTimeout)
	defer cancel()
	found = make([]*File, len(refs))
	checkOverlap := sync.OnceValue(l.checkOverlap)
	var next atomic.Int64
	var stopped atomic.Bool
	var wg sync.WaitGroup
	for range min(findAllLookups, len(refs)) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(refs) && !stopped.Load(); i = int(next.Add(1)) - 1 {
				if len(candidates(refs[i])) == 0 {
					continue
				}
				file, ok := l.find(ctx, refs[i], checkOverlap)
				if !ok {
					stopped.Store(true)
					cancel()
					return
				}
				found[i] = file
			}
		})
	}
	wg.Wait()
	return found, !stopped.Load()
}

// find describes the file ref names, nil when there is none. ok is false when
// the folder did not answer in time. checkOverlap is as for lookup.
func (l *Library) find(ctx context.Context, ref string, checkOverlap func() error) (file *File, ok bool) {
	return bounded(ctx, l, func() *File {
		file, f := l.lookup(ref, checkOverlap)
		if f != nil {
			_ = f.Close()
		}
		return file
	}, func(*File) {})
}

// Open returns the file ref names, for the caller to read and close, or nil
// when there is none. Its size does not matter: nothing is read here but its
// first bytes.
func (l *Library) Open(ctx context.Context, ref string) (*File, io.ReadCloser) {
	file, f := l.openFile(ctx, ref)
	if file == nil {
		return nil, nil
	}
	return file, f
}

// openFile is Open, for a caller that needs more of the file than to read it
// through.
func (l *Library) openFile(ctx context.Context, ref string) (*File, *os.File) {
	type opened struct {
		file *File
		f    *os.File
	}
	o, _ := bounded(ctx, l, func() opened {
		file, f := l.lookup(ref, l.checkOverlap)
		return opened{file, f}
	}, func(o opened) {
		if o.f != nil {
			_ = o.f.Close()
		}
	})
	return o.file, o.f
}

// bounded returns what fn, which reads the folder, returns. When a slot or fn
// itself takes longer than a lookup may, or ctx ends, it returns the zero value
// and false; fn then keeps its slot until it returns, and discard gets what it
// returned.
func bounded[T any](ctx context.Context, l *Library, fn func() T, discard func(T)) (T, bool) {
	var zero T
	ctx, cancel := context.WithTimeout(ctx, l.lookupTimeout)
	defer cancel()
	select {
	case l.lookups <- struct{}{}:
	case <-ctx.Done():
		l.logTimeout(ctx)
		return zero, false
	}
	result := make(chan T)
	go func() {
		defer func() { <-l.lookups }()
		if ctx.Err() != nil {
			return
		}
		if l.beforeLookup != nil {
			l.beforeLookup()
		}
		r := fn()
		select {
		case result <- r:
		case <-ctx.Done():
			discard(r)
		}
	}()
	select {
	case r := <-result:
		return r, true
	case <-ctx.Done():
		l.logTimeout(ctx)
		return zero, false
	}
}

// lookup finds the file ref names and describes it. Both results are nil when
// there is none, whatever the reason. checkOverlap is the method of that name,
// or its result for a lookup that shares it.
func (l *Library) lookup(ref string, checkOverlap func() error) (*File, *os.File) {
	if err := checkOverlap(); err != nil {
		l.logFailure("the media library is not used", err)
		return nil, nil
	}
	// Opened each time: a root held open would miss a folder mounted later.
	root, err := os.OpenRoot(l.path)
	if err != nil {
		l.logUnreadable(err)
		return nil, nil
	}
	defer func() { _ = root.Close() }()
	for _, name := range candidates(ref) {
		file, f, err := l.open(root, name)
		if err == nil {
			return file, f
		}
		l.logUnreadable(err)
	}
	return nil, nil
}

// open opens and describes the file name, which root keeps within the folder
// even where a symlink would leave it.
func (l *Library) open(root *os.Root, name string) (*File, *os.File, error) {
	// Before opening, as opening a named pipe waits for its other end.
	info, err := root.Stat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fs.ErrNotExist
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	file, err := l.describe(f, name)
	if err != nil {
		return nil, nil, errors.Join(err, f.Close())
	}
	return file, f, nil
}

// describe returns what is known of the open file f, reading its header only
// when this version of it has not been seen.
func (l *Library) describe(f *os.File, name string) (*File, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	// An empty file is no content, as for a stored one.
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, fs.ErrNotExist
	}
	if err := l.checkOwn(name, info); err != nil {
		return nil, err
	}
	v := version{name: name, size: info.Size(), modTime: info.ModTime().UnixNano()}
	l.mu.Lock()
	known, ok := l.facts.get(v)
	l.mu.Unlock()
	if !ok {
		if known, err = readFacts(f, v.size); err != nil {
			return nil, err
		}
		l.remember(v, known)
	}
	return &File{Name: path.Base(name), Size: v.size, MimeType: known.mimeType, DetectedType: known.detectedType, HasThumbnail: known.hasThumbnail, version: v}, nil
}

func (l *Library) remember(v version, known facts) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.facts.add(v, known, 1)
}

// readFacts reads the facts of the file f of size bytes from its header. It
// does not move f's offset.
func readFacts(f io.ReaderAt, size int64) (known facts, err error) {
	// An image decoder that panics on a damaged header must not take the
	// server down with it, as this does not run in a request's goroutine.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("reading the header: %v", r)
		}
	}()
	reads := &readErrors{r: f, size: size}
	head := make([]byte, min(size, media.SniffLen))
	if _, _ = reads.ReadAt(head, 0); reads.err != nil {
		return facts{}, reads.err
	}
	known.mimeType = media.DetectMimeType(head)
	if known.mimeType != unknownType {
		known.detectedType = known.mimeType
	}
	if !media.UploadMimeTypes[known.mimeType] {
		known.mimeType = unknownType
		return known, nil
	}
	known.hasThumbnail = media.CanThumbnail(reads, size, known.mimeType)
	return known, reads.err
}

// readErrors keeps the last failure to read r, a file of size bytes, so that a
// share failing for a moment is not remembered as an image without a thumbnail.
// A file that ends before size is one too: it is being written, or cut short.
type readErrors struct {
	r    io.ReaderAt
	size int64
	err  error
}

func (e *readErrors) ReadAt(p []byte, off int64) (int, error) {
	n, err := e.r.ReadAt(p, off)
	switch {
	case err == nil:
	case !errors.Is(err, io.EOF):
		e.err = err
	case off+int64(n) < e.size:
		e.err = io.ErrUnexpectedEOF
	}
	return n, err
}

// candidates returns the names within the folder ref may mean, in the order
// to try them: ref with `\` read as `/`, then that percent-decoded, as GEDCOM
// 7.0 writes FILE as a URI. An absolute path or a URL means none.
func candidates(ref string) []string {
	name := strings.ReplaceAll(ref, `\`, "/")
	if !isRelative(name) {
		return nil
	}
	names := []string{name}
	if decoded, err := url.PathUnescape(name); err == nil && decoded != name {
		if decoded = strings.ReplaceAll(decoded, `\`, "/"); isRelative(decoded) {
			names = append(names, decoded)
		}
	}
	return names
}

// isRelative reports whether name, with forward slashes, is a relative path:
// not empty, absolute on any system, nor a URL.
func isRelative(name string) bool {
	switch {
	case name == "", name[0] == '/':
		return false
	case len(name) >= 2 && name[1] == ':': // C:/photos
		return false
	case strings.Contains(name, "://"), len(name) >= 5 && strings.EqualFold(name[:5], "file:"):
		return false
	}
	return true
}

// logUnreadable logs err unless it says only that a file or the folder is not
// there, which is a normal state.
func (l *Library) logUnreadable(err error) {
	if !errors.Is(err, fs.ErrNotExist) {
		l.logFailure("a file in the media library cannot be read", err)
	}
}

// logTimeout logs that the folder did not answer, unless ctx ended because
// the client went away.
func (l *Library) logTimeout(ctx context.Context) {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		l.logFailure("the media library does not answer", ctx.Err())
	}
}

func (l *Library) logFailure(msg string, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); now.Sub(l.logged) >= logInterval {
		l.logged = now
		slog.Warn(msg, "library", l.path, "error", err)
	}
}
