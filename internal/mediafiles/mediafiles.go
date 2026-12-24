// Package mediafiles keeps uploaded files in the media directory, MEDIA_DIR
// (ADR-020 §1). A file is immutable and named by the SHA-256 of its content:
//
//	MEDIA_DIR/
//	  files/ab/ab34...ef    every stored file and every stored thumbnail
//	  tmp/                  files being written
//
// files/ marks an initialized directory. Only Init creates it: storing a file
// fails without it, since an unmounted volume leaves an empty mount point where
// a stored file would later be hidden or lost.
package mediafiles

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/cacack/my-family/internal/config"
)

const (
	filesDir = "files"
	tmpDir   = "tmp"
	dirMode  = 0o700

	tempPrefix  = "upload-" // of a file being written, in tmp/
	probePrefix = ".probe-" // of CheckWritable's file, in files/
)

// MaxFileSize is the largest file Get reads: no upload may be larger.
const MaxFileSize = config.MaxMediaMaxFileSizeMB << 20

var (
	// ErrMissing is returned by Get for a hash the directory holds no file of,
	// a malformed one included.
	ErrMissing = errors.New("the media file is not there")
	// ErrNoFilesDir is returned when the directory holds no files/: nothing
	// was ever stored in it, or its volume is not mounted.
	ErrNoFilesDir = errors.New("it has no files/ directory, as when its volume is not mounted")
)

// Dir is an opened media directory.
type Dir struct {
	path string
}

// Open returns the media directory at path, which must exist. It creates
// nothing.
func Open(path string) (*Dir, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", path)
	}
	// A path that stays the same if the working directory changes.
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return &Dir{path: abs}, nil
}

// CheckInitialized returns ErrNoFilesDir unless the directory holds files/.
func (d *Dir) CheckInitialized() error {
	info, err := os.Stat(d.files())
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
		return ErrNoFilesDir
	}
	return err
}

// Init creates files/ if the directory has none.
func (d *Dir) Init() error {
	if err := os.Mkdir(d.files(), dirMode); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return d.CheckInitialized()
}

// CheckWritable stores and removes a probe the way Put stores a file, so a
// directory that would refuse an upload is found before one is made.
func (d *Dir) CheckWritable() error {
	f, err := d.createTemp()
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	probe := filepath.Join(d.files(), probePrefix+filepath.Base(f.Name()))
	if err := os.Rename(f.Name(), probe); err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	return os.Remove(probe)
}

// Hash returns the name data is stored under.
func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ValidHash reports whether hash is one Hash could return: 64 lowercase hex
// digits. A log can come from someone else's archive, so its hashes are not
// trusted to be hashes.
func ValidHash(hash string) bool {
	if len(hash) != 2*sha256.Size {
		return false
	}
	for _, c := range hash {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (d *Dir) files() string { return filepath.Join(d.path, filesDir) }

func (d *Dir) filePath(hash string) (path string, ok bool) { return FilePath(d.path, hash) }

// FilePath returns where the media directory dir keeps the file named hash. It
// is the one place a hash becomes a path. ok is false for anything but a valid
// hash.
func FilePath(dir, hash string) (path string, ok bool) {
	if !ValidHash(hash) {
		return "", false
	}
	return filepath.Join(dir, filesDir, hash[:2], hash), true
}

// Put stores data and returns its hash. When it returns, the file is flushed
// to disk under its name. A hash already stored is written again, which
// repairs a missing or damaged file.
func (d *Dir) Put(data []byte) (string, error) {
	hash := Hash(data)
	path, _ := d.filePath(hash)
	if err := d.put(path, data); err != nil {
		return "", fmt.Errorf("store media file: %w", err)
	}
	return hash, nil
}

func (d *Dir) put(path string, data []byte) error {
	if err := d.CheckInitialized(); err != nil {
		return err
	}
	f, err := d.createTemp()
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	// Mkdir, not MkdirAll: files/ is never created here.
	dir := filepath.Dir(path)
	if err := os.Mkdir(dir, dirMode); err == nil {
		err = syncDir(d.files())
		if err != nil {
			return errors.Join(err, os.Remove(f.Name()))
		}
	} else if !errors.Is(err, fs.ErrExist) {
		return errors.Join(err, os.Remove(f.Name()))
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return errors.Join(err, os.Remove(f.Name()))
	}
	return syncDir(dir)
}

// createTemp creates a file in tmp/, creating tmp/ if needed.
func (d *Dir) createTemp() (*os.File, error) {
	tmp := filepath.Join(d.path, tmpDir)
	if err := os.Mkdir(tmp, dirMode); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	return os.CreateTemp(tmp, tempPrefix+"*") // mode 0600
}

// syncDir flushes a directory, so a file renamed into it survives a power
// loss. Windows cannot flush a directory.
func syncDir(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	// #nosec G304 -- path is within the operator's MEDIA_DIR, built from a checked hash.
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// Open returns the file stored under hash, for the caller to read and close,
// and its size, or an error wrapping ErrMissing when it is not there. It does
// not check the content against the hash.
func (d *Dir) Open(hash string) (file io.ReadCloser, size int64, err error) {
	path, ok := d.filePath(hash)
	if !ok {
		return nil, 0, fmt.Errorf("%w: malformed hash", ErrMissing)
	}
	// #nosec G304 -- path is within the operator's MEDIA_DIR, built from a checked hash.
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, ErrMissing
	}
	if err != nil {
		return nil, 0, fmt.Errorf("read media file: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		return nil, 0, fmt.Errorf("read media file: %w", errors.Join(err, f.Close()))
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, 0, fmt.Errorf("%w: what is in its place is not a file", ErrMissing)
	}
	return f, info.Size(), nil
}

// Get returns the content of the file Open opens.
func (d *Dir) Get(hash string) ([]byte, error) {
	f, _, err := d.Open(hash)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("read media file: %w", err)
	}
	if len(data) > MaxFileSize {
		return nil, fmt.Errorf("%w: a larger file than an upload may be is in its place", ErrMissing)
	}
	return data, nil
}

// GetVerified returns the file stored under hash as Get does, or an error
// wrapping ErrMissing when its content is not what the hash names.
func (d *Dir) GetVerified(hash string) ([]byte, error) {
	data, err := d.Get(hash)
	if err != nil {
		return nil, err
	}
	if Hash(data) != hash {
		return nil, fmt.Errorf("%w: the file in its place is damaged", ErrMissing)
	}
	return data, nil
}

// Has reports whether a file is stored under hash, without reading it.
func (d *Dir) Has(hash string) bool {
	path, ok := d.filePath(hash)
	if !ok {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Clear deletes the files Put, CheckWritable and a crash left under files/ and
// tmp/, and returns how many it could not delete, with the reasons. Anything
// else there is not this package's and stays, uncounted: MEDIA_DIR may name a
// directory that already held folders of those names. Without files/ it cannot
// see what is left, as when the volume is gone, and counts that as one.
func (d *Dir) Clear() (left int, err error) {
	var errs []error
	failed := func(err error) {
		errs = append(errs, err)
		left++
	}
	remove := func(path string) {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed(err)
		}
	}
	entries, err := os.ReadDir(d.files())
	if err != nil {
		failed(err)
	}
	for _, entry := range entries {
		path := filepath.Join(d.files(), entry.Name())
		if strings.HasPrefix(entry.Name(), probePrefix) {
			remove(path)
			continue
		}
		if len(entry.Name()) != 2 || !entry.IsDir() {
			continue
		}
		stored, err := os.ReadDir(path)
		if err != nil {
			failed(err)
			continue
		}
		for _, file := range stored {
			if own, ok := d.filePath(file.Name()); ok && own == filepath.Join(path, file.Name()) {
				remove(own)
			}
		}
		_ = os.Remove(path) // fails while it holds something, which is left
	}
	tmp := filepath.Join(d.path, tmpDir)
	entries, err = os.ReadDir(tmp)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		failed(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), tempPrefix) {
			remove(filepath.Join(tmp, entry.Name()))
		}
	}
	return left, errors.Join(errs...)
}
