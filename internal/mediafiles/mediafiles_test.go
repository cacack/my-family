package mediafiles

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func openInitialized(t *testing.T) *Dir {
	t.Helper()
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Init(); err != nil {
		t.Fatal(err)
	}
	return d
}

func skipWithoutPermissions(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions do not bind this user")
	}
}

func TestPutGet(t *testing.T) {
	d := openInitialized(t)
	data := []byte("a photo")
	hash, err := d.Put(data)
	if err != nil {
		t.Fatal(err)
	}
	if hash != Hash(data) || !ValidHash(hash) {
		t.Errorf("Put = %q, want the content's SHA-256", hash)
	}
	path := filepath.Join(d.path, "files", hash[:2], hash)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the file is not at files/<two digits>/<hash>: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, want 0600", info.Mode().Perm())
	}
	if left, err := os.ReadDir(filepath.Join(d.path, "tmp")); err != nil || len(left) != 0 {
		t.Errorf("tmp holds %d files, %v; want none", len(left), err)
	}
	if got, err := d.GetVerified(hash); err != nil || !bytes.Equal(got, data) || !d.Has(hash) {
		t.Errorf("GetVerified = %q, %v; Has = %v", got, err, d.Has(hash))
	}

	// Storing it again repairs a damaged copy.
	if err := os.WriteFile(path, []byte("dama ge"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetVerified(hash); !errors.Is(err, ErrMissing) {
		t.Errorf("GetVerified of a damaged file = %v, want ErrMissing", err)
	}
	if _, err := d.Put(data); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetVerified(hash); err != nil {
		t.Errorf("GetVerified after storing it again: %v", err)
	}
}

// TestGet_MalformedHash: a hash from someone else's log never leads to a path
// outside files/, even where a file is there to be read.
func TestGet_MalformedHash(t *testing.T) {
	d := openInitialized(t)
	if err := os.WriteFile(filepath.Join(d.path, "secret"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	valid := Hash([]byte("x"))
	for _, hash := range []string{
		"", "..", "../secret", "../../secret", "/etc/hosts", "aa/../../secret",
		strings.Repeat("../", 21) + "a", strings.ToUpper(valid), valid + "0", valid[:63], valid[:63] + "/", valid[:63] + "\x00",
	} {
		if ValidHash(hash) || d.Has(hash) {
			t.Errorf("%q is taken for a hash", hash)
		}
		if data, err := d.Get(hash); !errors.Is(err, ErrMissing) {
			t.Errorf("Get(%q) = %q, %v; want ErrMissing", hash, data, err)
		}
	}
	if _, err := d.Get(valid); !errors.Is(err, ErrMissing) {
		t.Errorf("Get of an unknown hash = %v, want ErrMissing", err)
	}
}

// TestGet_OtherFailure: a file that is there and cannot be read is a fault, not
// a missing file.
func TestGet_OtherFailure(t *testing.T) {
	skipWithoutPermissions(t)
	d := openInitialized(t)
	hash, err := d.Put([]byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(d.files(), hash[:2], hash), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Get(hash); err == nil || errors.Is(err, ErrMissing) {
		t.Errorf("Get of an unreadable file = %v, want an error that is not ErrMissing", err)
	}
	// Nor is a directory in its place a file.
	other := Hash([]byte("y"))
	if err := os.MkdirAll(filepath.Join(d.files(), other[:2], other), 0o700); err != nil {
		t.Fatal(err)
	}
	if d.Has(other) {
		t.Error("Has takes a directory for a file")
	}
	if _, err := d.Get(other); err == nil {
		t.Error("Get of a directory: want an error")
	}
}

func TestGet_TooLarge(t *testing.T) {
	d := openInitialized(t)
	hash, err := d.Put([]byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(filepath.Join(d.files(), hash[:2], hash), MaxFileSize+1); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Get(hash); !errors.Is(err, ErrMissing) {
		t.Errorf("Get of a file over the upload limit = %v, want ErrMissing", err)
	}
}

func TestOpen(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(root, "nothing"), file} {
		if _, err := Open(path); err == nil {
			t.Errorf("Open(%s): want an error", path)
		}
	}
	d, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CheckInitialized(); !errors.Is(err, ErrNoFilesDir) {
		t.Errorf("CheckInitialized of a new directory = %v, want ErrNoFilesDir", err)
	}
	// Storing never creates files/, so an unmounted volume is not written over.
	if _, err := d.Put([]byte("x")); !errors.Is(err, ErrNoFilesDir) {
		t.Errorf("Put without files/ = %v, want ErrNoFilesDir", err)
	}
	if _, err := os.Stat(filepath.Join(root, "files")); err == nil {
		t.Error("Put created files/")
	}
	for range 2 { // a second Init changes nothing
		if err := d.Init(); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.CheckWritable(); err != nil {
		t.Errorf("CheckWritable: %v", err)
	}
	if left, err := os.ReadDir(d.files()); err != nil || len(left) != 0 {
		t.Errorf("CheckWritable left %d entries in files/, %v", len(left), err)
	}
}

func TestInit_FileInPlace(t *testing.T) {
	root := t.TempDir()
	d, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "files"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.Init(); !errors.Is(err, ErrNoFilesDir) {
		t.Errorf("Init over a file = %v, want ErrNoFilesDir", err)
	}
}

func TestNotWritable(t *testing.T) {
	skipWithoutPermissions(t)
	for _, name := range []string{"files", "tmp"} {
		t.Run(name, func(t *testing.T) {
			d := openInitialized(t)
			if err := d.CheckWritable(); err != nil { // creates tmp/
				t.Fatal(err)
			}
			dir := filepath.Join(d.path, name)
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			if err := d.CheckWritable(); err == nil {
				t.Error("CheckWritable: want an error")
			}
			if _, err := d.Put([]byte("x")); err == nil {
				t.Error("Put: want an error")
			}
			if left, err := os.ReadDir(filepath.Join(d.path, "tmp")); err != nil || len(left) != 0 {
				t.Errorf("tmp holds %d files, %v; want none", len(left), err)
			}
		})
	}
	t.Run("the directory itself", func(t *testing.T) {
		root := t.TempDir()
		d, err := Open(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(root, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
		if err := d.Init(); err == nil {
			t.Error("Init: want an error")
		}
		if err := d.CheckWritable(); err == nil {
			t.Error("CheckWritable: want an error")
		}
	})
}

func TestClear(t *testing.T) {
	d := openInitialized(t)
	for _, data := range []string{"one", "two", "three"} {
		if _, err := d.Put([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(d.path, "tmp", "upload-crashed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(d.path, "keep")
	if err := os.WriteFile(keep, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.files(), ".probe-upload-crashed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if left, err := d.Clear(); err != nil || left != 0 {
		t.Fatalf("Clear = %d left, %v", left, err)
	}
	for _, name := range []string{"files", "tmp"} {
		if entries, err := os.ReadDir(filepath.Join(d.path, name)); err != nil || len(entries) != 0 {
			t.Errorf("%s holds %d entries, %v; want it kept, empty", name, len(entries), err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("Clear removed a file that is not its own: %v", err)
	}
}

// TestClear_LeavesFiles: a file that cannot be deleted is counted, and does not
// keep the others.
func TestClear_LeavesFiles(t *testing.T) {
	skipWithoutPermissions(t)
	d := openInitialized(t)
	stuck, err := d.Put([]byte("stuck"))
	if err != nil {
		t.Fatal(err)
	}
	gone, err := d.Put([]byte("gone"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(d.files(), stuck[:2])
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if left, err := d.Clear(); err == nil || left != 1 {
		t.Errorf("Clear = %d left, %v; want 1 and the reason", left, err)
	}
	if !d.Has(stuck) || d.Has(gone) {
		t.Errorf("after Clear: stuck there = %v, gone there = %v", d.Has(stuck), d.Has(gone))
	}
	if err := os.Chmod(d.files(), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d.files(), 0o700) })
	if left, err := d.Clear(); err == nil || left == 0 {
		t.Errorf("Clear of an unreadable files/ = %d left, %v; want some and the reason", left, err)
	}
}

// TestClear_KeepsWhatItDidNotWrite: files/ and tmp/ may have been there before
// MEDIA_DIR was set, with someone's own files in them.
func TestClear_KeepsWhatItDidNotWrite(t *testing.T) {
	d := openInitialized(t)
	hash, err := d.Put([]byte("stored"))
	if err != nil {
		t.Fatal(err)
	}
	misplaced := "00"
	if hash[:2] == misplaced {
		misplaced = "01"
	}
	var foreign []string
	for _, name := range []string{"files/scan.jpg", "files/1912/wedding.jpg", "files/" + hash[:2] + "/notes.txt",
		"files/" + misplaced + "/" + hash, "tmp/draft.txt", "tmp/work/draft.txt"} {
		path := filepath.Join(d.path, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
		foreign = append(foreign, path)
	}
	if left, err := d.Clear(); err != nil || left != 0 {
		t.Errorf("Clear = %d left, %v; want 0", left, err)
	}
	if d.Has(hash) {
		t.Error("Clear left the stored file")
	}
	for _, path := range foreign {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("Clear removed a file it did not write: %v", err)
		}
	}
}

// TestClear_VolumeGone: a directory without files/ has lost its volume, which
// still holds the files, so Clear does not claim to have deleted them.
func TestClear_VolumeGone(t *testing.T) {
	d := openInitialized(t)
	if err := os.Remove(d.files()); err != nil {
		t.Fatal(err)
	}
	if left, err := d.Clear(); err == nil || left != 1 {
		t.Errorf("Clear = %d left, %v; want 1 and the reason", left, err)
	}
}

// TestOpenFile: Open returns a file with its size, and only a regular one.
func TestOpenFile(t *testing.T) {
	d := openInitialized(t)
	hash, err := d.Put([]byte("content"))
	if err != nil {
		t.Fatal(err)
	}
	f, size, err := d.Open(hash)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(f); err != nil || string(got) != "content" || size != int64(len(got)) {
		t.Errorf("Open = %q of size %d, %v", got, size, err)
	}
	if err := f.Close(); err != nil {
		t.Error(err)
	}
	dir := Hash([]byte("a directory"))
	path, _ := d.filePath(dir)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, missing := range []string{dir, Hash([]byte("absent")), "../etc/passwd"} {
		if _, _, err := d.Open(missing); !errors.Is(err, ErrMissing) {
			t.Errorf("Open(%q) = %v, want ErrMissing", missing, err)
		}
	}
}
