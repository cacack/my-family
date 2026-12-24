package medialibrary

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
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
