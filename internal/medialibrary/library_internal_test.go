package medialibrary

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cacack/my-family/internal/media"
	"github.com/cacack/my-family/internal/testutil/tifftest"
)

func jpegFile(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// writeFile writes a file at the slash-separated name in dir.
func writeFile(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func newLibrary(t *testing.T, path string) *Library {
	t.Helper()
	l, err := New(path, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func find(l *Library, ref string) *File {
	files, _ := l.Find(context.Background(), []string{ref})
	return files[0]
}

func TestCandidates(t *testing.T) {
	tests := []struct {
		ref  string
		want []string
	}{
		{"photos/Smith, John.jpg", []string{"photos/Smith, John.jpg"}},
		{`photos\1900\a.jpg`, []string{"photos/1900/a.jpg"}},
		{"photos/a%20b.jpg", []string{"photos/a%20b.jpg", "photos/a b.jpg"}},
		{"100%.jpg", []string{"100%.jpg"}},
		{"%2Fetc/passwd", []string{"%2Fetc/passwd"}},
		{"%5Cetc", []string{"%5Cetc"}},
		{"Census: 1900.jpg", []string{"Census: 1900.jpg"}},
		{"", nil},
		{"/etc/passwd", nil},
		{`\\server\share\a.jpg`, nil},
		{`C:\photos\a.jpg`, nil},
		{"https://example.com/a.jpg", nil},
		{"FILE:photos/a.jpg", nil},
	}
	for _, tt := range tests {
		if got := candidates(tt.ref); !slices.Equal(got, tt.want) {
			t.Errorf("candidates(%q) = %q, want %q", tt.ref, got, tt.want)
		}
	}
}

func TestLibrary_Find(t *testing.T) {
	dir := t.TempDir()
	photo := jpegFile(t, 40, 30)
	writeFile(t, dir, "photos/1900/a b.jpg", photo)
	writeFile(t, dir, "literal%20name.jpg", photo)
	writeFile(t, dir, "literal name.jpg", []byte("the decoded name comes second"))
	writeFile(t, dir, "page.html", []byte("<html><script>alert(1)</script></html>"))
	writeFile(t, dir, "deed.pdf", []byte("%PDF-1.7\n"))
	writeFile(t, dir, "empty.jpg", nil)
	l := newLibrary(t, dir)

	jpegFacts := func(name string) *File {
		return &File{Name: name, Size: int64(len(photo)), MimeType: "image/jpeg", DetectedType: "image/jpeg", HasThumbnail: true}
	}
	tests := []struct {
		ref  string
		want *File
	}{
		{"photos/1900/a b.jpg", jpegFacts("a b.jpg")},
		{`photos\1900\a b.jpg`, jpegFacts("a b.jpg")},
		{"photos/1900/a%20b.jpg", jpegFacts("a b.jpg")},
		{"literal%20name.jpg", jpegFacts("literal%20name.jpg")},
		{"page.html", &File{Name: "page.html", Size: 38, MimeType: "application/octet-stream", DetectedType: "text/html; charset=utf-8"}},
		{"deed.pdf", &File{Name: "deed.pdf", Size: 9, MimeType: "application/pdf", DetectedType: "application/pdf"}},
		{"empty.jpg", nil},
		{"photos", nil},
		{"missing.jpg", nil},
		{"nul%00.jpg", nil},
	}
	refs := make([]string, len(tests))
	for i, tt := range tests {
		refs[i] = tt.ref
	}
	for range 2 { // again, from the remembered facts
		found, timedOut := l.Find(context.Background(), refs)
		if slices.Contains(timedOut, true) {
			t.Errorf("timedOut = %v, want none", timedOut)
		}
		for i, got := range found {
			want := tests[i].want
			if (got == nil) != (want == nil) {
				t.Errorf("Find(%q) = %+v, want %+v", refs[i], got, want)
				continue
			}
			if got != nil {
				got.version = version{}
				if *got != *want {
					t.Errorf("Find(%q) = %+v, want %+v", refs[i], *got, *want)
				}
			}
		}
	}
}

// TestLibrary_StaysInside: neither a path nor a symlink reaches a file outside
// the folder, and a symlink within it is followed.
func TestLibrary_StaysInside(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.jpg")
	writeFile(t, outside, "secret.jpg", jpegFile(t, 10, 10))
	dir := filepath.Join(outside, "library")
	writeFile(t, dir, "photos/a.jpg", jpegFile(t, 10, 10))
	refs := []string{"../secret.jpg", `..\secret.jpg`, "%2e%2e/secret.jpg", "photos/../../secret.jpg", secret}
	if runtime.GOOS != "windows" { // creating a symlink needs a privilege there
		for name, target := range map[string]string{"absolute.jpg": secret, "relative.jpg": "../secret.jpg", "up": "..", "inside.jpg": "photos/a.jpg"} {
			if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
		refs = append(refs, "absolute.jpg", "relative.jpg", "up/secret.jpg")
	}
	l := newLibrary(t, dir)
	for _, ref := range refs {
		if got := find(l, ref); got != nil {
			t.Errorf("Find(%q) = %+v, want none", ref, got)
		}
		if file, f := l.Open(context.Background(), ref); file != nil || f != nil {
			t.Errorf("Open(%q) opened a file outside the folder", ref)
		}
	}
	if find(l, "photos/a.jpg") == nil {
		t.Error("the file inside is not found")
	}
	if runtime.GOOS != "windows" && find(l, "inside.jpg") == nil {
		t.Error("a symlink that stays inside is not followed")
	}
}

// TestLibrary_Recovers: nothing missing is remembered, and a changed file is
// seen, so the folder can come, go and change under a running server.
func TestLibrary_Recovers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mount")
	l := newLibrary(t, dir)
	if available, err := l.Check(context.Background()); available || err != nil {
		t.Errorf("Check before the mount = %v, %v; want false, nil", available, err)
	}
	if find(l, "a.jpg") != nil || l.Thumbnail(context.Background(), "a.jpg") != nil {
		t.Fatal("found a file in no folder")
	}
	writeFile(t, dir, "a.jpg", []byte("not yet an image"))
	if available, err := l.Check(context.Background()); !available || err != nil {
		t.Errorf("Check after the mount = %v, %v; want true, nil", available, err)
	}
	if got := find(l, "a.jpg"); got == nil || got.HasThumbnail {
		t.Fatalf("after the mount: %+v, want a file without a thumbnail", got)
	}
	writeFile(t, dir, "a.jpg", jpegFile(t, 600, 400))
	if got := find(l, "a.jpg"); got == nil || !got.HasThumbnail {
		t.Fatalf("after the change: %+v, want an image", got)
	}
	first := l.Thumbnail(context.Background(), "a.jpg")
	writeFile(t, dir, "a.jpg", jpegFile(t, 400, 600))
	second := l.Thumbnail(context.Background(), "a.jpg")
	for i, want := range []image.Point{{300, 200}, {200, 300}} {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader([][]byte{first, second}[i]))
		if err != nil || (image.Point{X: cfg.Width, Y: cfg.Height}) != want {
			t.Errorf("thumbnail %d is %dx%d (%v), want %v", i, cfg.Width, cfg.Height, err, want)
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if find(l, "a.jpg") != nil {
		t.Error("found a file after the folder went away")
	}
}

func TestLibrary_Unreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions do not stop this user")
	}
	dir := t.TempDir()
	writeFile(t, dir, "a.jpg", jpegFile(t, 10, 10))
	if err := os.Chmod(filepath.Join(dir, "a.jpg"), 0); err != nil {
		t.Fatal(err)
	}
	if got := find(newLibrary(t, dir), "a.jpg"); got != nil {
		t.Errorf("Find = %+v, want none", got)
	}
}

// TestReadFacts_FailedReadIsAnError: a read that fails while the image header
// is read is not taken for an image without a thumbnail, which is remembered.
func TestReadFacts_FailedReadIsAnError(t *testing.T) {
	boom := errors.New("share gone")
	file := jpegFile(t, 2000, 10)
	calls := 0
	_, err := readFacts(readerAt(func(p []byte, off int64) (int, error) {
		calls++
		if calls > 1 {
			return 0, boom
		}
		return bytes.NewReader(file).ReadAt(p, off)
	}), int64(len(file)))
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want %v", err, boom)
	}
}

type readerAt func(p []byte, off int64) (int, error)

func (f readerAt) ReadAt(p []byte, off int64) (int, error) { return f(p, off) }

// TestLibrary_Stalled: lookups of a folder that does not answer end at the
// limit, a page of them together as one, no more than maxLookups are
// outstanding, and the folder is used again once it answers.
func TestLibrary_Stalled(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.jpg", jpegFile(t, 10, 10))
	synctest.Test(t, func(t *testing.T) {
		l := newLibrary(t, dir)
		var outstanding atomic.Int32
		answer := make(chan struct{})
		l.beforeLookup = func() {
			outstanding.Add(1)
			<-answer
			outstanding.Add(-1)
		}
		start := time.Now()
		refs := slices.Repeat([]string{"a.jpg"}, 3*maxLookups)
		found, timedOut := l.Find(context.Background(), refs)
		for i, file := range found {
			if file != nil || !timedOut[i] {
				t.Errorf("lookup %d = %v, timed out %v; want no file in a stalled folder, for want of time", i, file, timedOut[i])
			}
		}
		if file, _ := l.Open(context.Background(), "a.jpg"); file != nil {
			t.Error("Open opened a file in a stalled folder")
		}
		if available, err := l.Check(context.Background()); available || err != nil {
			t.Errorf("Check = %v, %v; want false, nil", available, err)
		}
		if took := time.Since(start); took != 3*lookupTimeout {
			t.Errorf("took %v, want %v for each of the three calls", took, lookupTimeout)
		}
		if got := outstanding.Load(); got != maxLookups {
			t.Errorf("%d lookups are outstanding, want %d", got, maxLookups)
		}
		close(answer)
		synctest.Wait()
		if find(l, "a.jpg") == nil {
			t.Error("the folder answers again, but its file is not found")
		}
	})
}

// TestLibrary_FindAll: a list that takes longer than one lookup may is still
// found whole, with no more than findAllLookups outstanding, and one the folder
// stops answering, or that takes longer than findAllTimeout, is incomplete.
func TestLibrary_FindAll(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.jpg", jpegFile(t, 10, 10))
	refs := slices.Repeat([]string{"a.jpg", "", "missing.jpg"}, 100)
	tests := []struct {
		name     string
		lookup   func(n int32) time.Duration // how long the nth lookup takes
		complete bool
		took     time.Duration
	}{
		{"slow", func(int32) time.Duration { return time.Second }, true, 25 * time.Second},
		{"stalls", func(n int32) time.Duration {
			if n > findAllLookups {
				return time.Hour
			}
			return time.Second
		}, false, time.Second + lookupTimeout},
		{"too slow", func(int32) time.Duration { return 2 * time.Second }, false, findAllTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLibrary(t, dir)
				var started, outstanding, most atomic.Int32
				l.beforeLookup = func() {
					if now := outstanding.Add(1); now > most.Load() {
						most.Store(now)
					}
					time.Sleep(tt.lookup(started.Add(1)))
					outstanding.Add(-1)
				}
				start := time.Now()
				found, complete := l.FindAll(context.Background(), refs)
				if took := time.Since(start); complete != tt.complete || took != tt.took {
					t.Errorf("complete = %v after %v, want %v after %v", complete, took, tt.complete, tt.took)
				}
				if got := most.Load(); got > findAllLookups {
					t.Errorf("%d lookups were outstanding, want at most %d", got, findAllLookups)
				}
				for i, file := range found {
					if (file != nil) != (refs[i] == "a.jpg") && (tt.complete || file != nil) {
						t.Errorf("ref %d, %q: found %v", i, refs[i], file)
					}
				}
				time.Sleep(time.Hour) // the stalled lookups end
			})
		})
	}
}

// TestLibrary_ThumbnailsShareWork: requests for one thumbnail share the work,
// and only maxThumbnailing files are worked on at once.
func TestLibrary_ThumbnailsShareWork(t *testing.T) {
	dir := t.TempDir()
	names := []string{"a.jpg", "b.jpg", "c.jpg", "d.jpg"}
	for i, name := range names {
		writeFile(t, dir, name, jpegFile(t, 310+i, 20))
	}
	synctest.Test(t, func(t *testing.T) {
		l := newLibrary(t, dir)
		var working, most, made atomic.Int32
		l.beforeRead = func() {
			most.Store(max(most.Load(), working.Add(1)))
			made.Add(1)
			time.Sleep(time.Second)
			working.Add(-1)
		}
		var wg sync.WaitGroup
		for range 5 {
			for _, name := range names {
				wg.Go(func() {
					if l.Thumbnail(context.Background(), name) == nil {
						t.Errorf("no thumbnail of %s", name)
					}
				})
			}
		}
		wg.Wait()
		if l.Thumbnail(context.Background(), names[0]) == nil {
			t.Error("no thumbnail from the cache")
		}
		if made.Load() != int32(len(names)) || most.Load() != maxThumbnailing {
			t.Errorf("made %d thumbnails, %d at once; want %d, %d at once", made.Load(), most.Load(), len(names), maxThumbnailing)
		}
	})
}

// TestLibrary_ThumbnailTimeout: a request gives up on a thumbnail that takes
// too long, and so does the work still waiting for its turn, which is not
// remembered as a file without a thumbnail.
func TestLibrary_ThumbnailTimeout(t *testing.T) {
	dir := t.TempDir()
	names := []string{"a.jpg", "b.jpg", "c.jpg"}
	for _, name := range names {
		writeFile(t, dir, name, jpegFile(t, 40, 30))
	}
	synctest.Test(t, func(t *testing.T) {
		l := newLibrary(t, dir)
		answer := make(chan struct{})
		l.beforeRead = func() { <-answer }
		var wg sync.WaitGroup
		for _, name := range names {
			wg.Go(func() {
				if l.Thumbnail(context.Background(), name) != nil {
					t.Errorf("got a thumbnail of %s from a stalled folder", name)
				}
			})
		}
		wg.Wait()
		synctest.Wait()
		l.mu.Lock()
		if len(l.making) != maxThumbnailing {
			t.Errorf("%d thumbnails are still being made, want only the %d that had their turn", len(l.making), maxThumbnailing)
		}
		l.mu.Unlock()
		close(answer)
		synctest.Wait()
		for _, name := range names {
			if l.Thumbnail(context.Background(), name) == nil {
				t.Errorf("no thumbnail of %s once the folder answers", name)
			}
		}
	})
}

// TestLibrary_DamagedImage: an image whose header is all that is whole is
// served, and reports no thumbnail once making one has failed.
func TestLibrary_DamagedImage(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.jpg", jpegFile(t, 600, 400)[:700])
	l := newLibrary(t, dir)
	if got := find(l, "a.jpg"); got == nil || !got.HasThumbnail {
		t.Fatalf("Find = %+v, want an image by its header", got)
	}
	if got := l.Thumbnail(context.Background(), "a.jpg"); got != nil {
		t.Fatalf("made a thumbnail of %d bytes from a damaged image", len(got))
	}
	if got := find(l, "a.jpg"); got == nil || got.HasThumbnail {
		t.Errorf("Find = %+v, want the file, now without a thumbnail", got)
	}
}

// TestLibrary_CutShort: a file that ends early while its thumbnail is made, as
// on a share that is being written, is tried again rather than remembered as
// one without a thumbnail.
func TestLibrary_CutShort(t *testing.T) {
	dir := t.TempDir()
	whole := jpegFile(t, 600, 400)
	writeFile(t, dir, "a.jpg", whole)
	name := filepath.Join(dir, "a.jpg")
	was, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	l := newLibrary(t, dir)
	l.beforeRead = func() {
		if err := os.Truncate(name, 700); err != nil {
			t.Error(err)
		}
	}
	if got := l.Thumbnail(context.Background(), "a.jpg"); got != nil {
		t.Fatalf("made a thumbnail of %d bytes from a file cut short", len(got))
	}
	l.beforeRead = nil
	writeFile(t, dir, "a.jpg", whole)
	if err := os.Chtimes(name, was.ModTime(), was.ModTime()); err != nil {
		t.Fatal(err)
	}
	if l.Thumbnail(context.Background(), "a.jpg") == nil {
		t.Error("no thumbnail once the file is whole again")
	}
}

// TestLibrary_LargeFile: a file too large for a thumbnail is opened whole, and
// describing it reads none of it into memory.
func TestLibrary_LargeFile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "scan.jpg", jpegFile(t, 40, 30))
	const size = media.MaxThumbnailFileSize + 1
	if err := os.Truncate(filepath.Join(dir, "scan.jpg"), size); err != nil { // sparse
		t.Fatal(err)
	}
	l := newLibrary(t, dir)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	file, f := l.Open(context.Background(), "scan.jpg")
	if file == nil {
		t.Fatal("not found")
	}
	defer func() { _ = f.Close() }()
	if file.Size != size || file.HasThumbnail {
		t.Errorf("file = %+v, want %d bytes and no thumbnail", *file, size)
	}
	if n, err := io.Copy(io.Discard, f); n != size || err != nil {
		t.Errorf("read %d bytes, %v; want %d", n, err, size)
	}
	if l.Thumbnail(context.Background(), "scan.jpg") != nil {
		t.Error("made a thumbnail")
	}
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 10<<20 {
		t.Errorf("allocated %d bytes, want the file streamed", used)
	}
}

// TestLibrary_LargeTIFF (#2251): a TIFF of more bytes and pixels than are held
// in memory gets a thumbnail, read piece by piece.
func TestLibrary_LargeTIFF(t *testing.T) {
	dir := t.TempDir()
	const width, height = 7000, 7200
	format := tifftest.Format{Width: width, Height: height, Photometric: tifftest.RGB, Samples: 3}
	size := width * height * 3
	header := format.Header([]int{size})
	writeFile(t, dir, "scan.tif", header)
	if err := os.Truncate(filepath.Join(dir, "scan.tif"), int64(len(header)+size)); err != nil { // sparse
		t.Fatal(err)
	}
	l := newLibrary(t, dir)
	if file := find(l, "scan.tif"); file == nil || !file.HasThumbnail || file.Size <= media.MaxThumbnailFileSize {
		t.Fatalf("Find = %+v, want a large file with a thumbnail", file)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	thumbnail := l.Thumbnail(context.Background(), "scan.tif")
	runtime.ReadMemStats(&after)
	if w, h, ok := media.ImageSize(thumbnail); !ok || w != 291 || h != 300 {
		t.Errorf("thumbnail = %dx%d, %v; want 291x300", w, h, ok)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 40<<20 {
		t.Errorf("allocated %d bytes, want the file read in pieces", used)
	}
}

func TestLRU(t *testing.T) {
	c := newLRU[string, int](10)
	c.add("a", 1, 9)
	c.add("a", 1, 4) // replaced, its cost too
	c.add("b", 2, 4)
	c.get("a")
	c.add("c", 3, 4) // b was used longest ago
	for key, want := range map[string]bool{"a": true, "b": false, "c": true} {
		if _, ok := c.get(key); ok != want {
			t.Errorf("%s kept = %v, want %v", key, ok, want)
		}
	}
	if c.used != 8 || len(c.entries) != 2 || c.order.Len() != 2 {
		t.Errorf("used %d by %d entries, want 8 by 2", c.used, len(c.entries))
	}
}
