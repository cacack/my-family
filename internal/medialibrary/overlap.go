package medialibrary

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrOverlap is why a library must not be used: a GEDCOM path could name an
// upload in it, or the database with its password hashes, and show it to
// someone who may not see it.
var ErrOverlap = errors.New("the media library must not hold My Family's own files")

// checkOverlap returns an error wrapping ErrOverlap when the library and the
// media directory are the same or one contains the other, or when the library
// contains the database. It compares them as they are now, symlinks resolved.
func (l *Library) checkOverlap() error {
	library := resolve(l.path, maxLinks)
	if l.mediaDir != "" {
		mediaDir := resolve(l.mediaDir, maxLinks)
		if contains(library, mediaDir) || contains(mediaDir, library) {
			return fmt.Errorf("%w: MEDIA_LIBRARY_DIR (%s) and MEDIA_DIR (%s) are the same directory, or one is inside the other",
				ErrOverlap, l.path, l.mediaDir)
		}
	}
	if l.database != "" && contains(library, resolve(l.database, maxLinks)) {
		return fmt.Errorf("%w: the database (%s) is inside MEDIA_LIBRARY_DIR (%s)", ErrOverlap, l.database, l.path)
	}
	return nil
}

// absolute is filepath.Abs, but keeps "", which names nothing.
func absolute(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	return filepath.Abs(path)
}

// maxLinks bounds the dangling symlinks resolve follows, as they may loop.
const maxLinks = 40

// resolve returns the absolute path with its symlinks resolved, as far as it
// exists: a folder that is not mounted yet is still compared by where it will
// be, also when a symlink leads there.
func resolve(path string, links int) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	if target, err := os.Readlink(path); err == nil && links > 0 {
		if !filepath.IsAbs(target) {
			target = filepath.Join(resolve(parent, links-1), target)
		}
		return resolve(target, links-1)
	}
	return filepath.Join(resolve(parent, links), filepath.Base(path))
}

// contains reports whether path is dir or inside it. Beside the names it
// compares the directories themselves, which a file system that ignores case,
// or a bind mount, gives several names.
func contains(dir, path string) bool {
	dirInfo, err := os.Stat(dir)
	for {
		if path == dir {
			return true
		}
		if err == nil {
			if info, err := os.Stat(path); err == nil && os.SameFile(dirInfo, info) {
				return true
			}
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}
