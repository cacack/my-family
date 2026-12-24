package medialibrary

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/mediafiles"
)

func TestCheck_Overlap(t *testing.T) {
	base := t.TempDir()
	at := func(name string) string { return filepath.Join(base, filepath.FromSlash(name)) }
	for _, dir := range []string{"photos/uploads", "media/photos", "data"} {
		if err := os.MkdirAll(at(dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	links := runtime.GOOS != "windows" // creating a symlink needs a privilege there
	if links {
		for name, target := range map[string]string{
			"to-photos": at("photos"), "to-data": "data", "to-uploads": "to-photos/uploads", "later": at("not-mounted"), "loop": "loop",
		} {
			if err := os.Symlink(target, at(name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	tests := []struct {
		name                        string
		library, mediaDir, database string
		needsLinks, overlaps        bool
	}{
		{"apart", "photos", "media", "data/f.db", false, false},
		{"neither set", "photos", "", "", false, false},
		{"a name that only begins alike", "photos", "photos-uploads", "", false, false},
		{"same", "photos", "photos", "", false, true},
		{"uploads inside the library", "photos", "photos/uploads", "", false, true},
		{"library inside the uploads", "media/photos", "media", "", false, true},
		{"database in the library", "data", "", "data/f.db", false, true},
		{"library beside the database", "data/photos", "", "data/f.db", false, false},
		{"neither exists", "new/photos", "new", "", false, true},
		{"library through a symlink", "to-photos", "photos", "", true, true},
		{"uploads through two symlinks", "photos", "to-uploads", "", true, true},
		{"database through a symlink", "data", "", "to-data/f.db", true, true},
		{"library through a symlink to what is not there", "later", "not-mounted/uploads", "", true, true},
		{"a symlink loop", "loop", "media", "data/f.db", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.needsLinks && !links {
				t.Skip("no symlinks")
			}
			path := func(name string) string {
				if name == "" {
					return ""
				}
				return at(name)
			}
			l, err := New(path(tt.library), path(tt.mediaDir), path(tt.database))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := l.Check(context.Background()); errors.Is(err, ErrOverlap) != tt.overlaps {
				t.Errorf("Check = %v, want an overlap: %v", err, tt.overlaps)
			}
		})
	}
}

// TestLookup_OverlapSinceStart: a mount or a symlink that makes the library
// hold the uploads after the server started serves nothing.
func TestLookup_OverlapSinceStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating a symlink needs a privilege")
	}
	base := t.TempDir()
	mediaDir, library := filepath.Join(base, "media"), filepath.Join(base, "library")
	writeFile(t, mediaDir, "files/ab/abc", jpegFile(t, 10, 10))
	l, err := New(library, mediaDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Check(context.Background()); err != nil {
		t.Fatalf("Check before = %v", err)
	}
	if err := os.Symlink(mediaDir, library); err != nil {
		t.Fatal(err)
	}
	if got := find(l, "files/ab/abc"); got != nil {
		t.Errorf("Find = %+v, want none of the uploads", got)
	}
}

// TestCheck_OverlapByAnotherName: a directory is recognized by more than its
// path, as a file system that ignores case gives it several.
func TestCheck_OverlapByAnotherName(t *testing.T) {
	base := t.TempDir()
	writeFile(t, base, "photos/uploads/a", nil)
	if _, err := os.Stat(filepath.Join(base, "PHOTOS")); err != nil {
		t.Skip("the file system tells case apart")
	}
	l, err := New(filepath.Join(base, "photos"), filepath.Join(base, "PHOTOS", "uploads"), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Check(context.Background()); !errors.Is(err, ErrOverlap) {
		t.Errorf("Check = %v, want an overlap", err)
	}
}

// TestLookup_OwnFiles: the database and the uploads are not served when only
// they, and no directory above them, show that they are in the library, as with
// a folder in it mounted a second time. Hard links stand in for that mount.
func TestLookup_OwnFiles(t *testing.T) {
	base := t.TempDir()
	library, data := filepath.Join(base, "library"), filepath.Join(base, "data")
	mediaDir := filepath.Join(data, "media")
	photo := jpegFile(t, 10, 10)
	hash := mediafiles.Hash(photo)
	upload := "media/files/" + hash[:2] + "/" + hash
	own := []string{"f.db", "f.db-wal", "f.db-shm", "f.db-journal", upload}
	writeFile(t, library, "appdata/a.jpg", photo)
	for _, name := range own {
		writeFile(t, data, name, photo)
		link := filepath.Join(library, "appdata", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(filepath.Join(data, filepath.FromSlash(name)), link); err != nil {
			t.Skipf("no hard links: %v", err)
		}
	}
	// A file named like an upload that is not one is the user's own.
	other := strings.Repeat("0", len(hash))
	writeFile(t, library, other, photo)

	l, err := New(library, mediaDir, filepath.Join(data, "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Check(context.Background()); err != nil {
		t.Fatalf("Check = %v, want none, or this test shows nothing", err)
	}
	for _, name := range own {
		if file, f := l.Open(context.Background(), "appdata/"+name); file != nil {
			_ = f.Close()
			t.Errorf("Open(%q) opened My Family's own file", name)
		}
		if find(l, "appdata/"+name) != nil {
			t.Errorf("Find(%q) found My Family's own file", name)
		}
	}
	for _, name := range []string{"appdata/a.jpg", other} {
		if find(l, name) == nil {
			t.Errorf("Find(%q) = nil, want the user's file", name)
		}
	}
}
