package main

import (
	"bytes"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/medialibrary"
	"github.com/cacack/my-family/internal/storage"
)

// TestServe_RefusesOverlappingMediaLibrary: `serve` does not start with a
// media library that holds its own files, and has written nothing in it by
// then (ADR-020 §7).
func TestServe_RefusesOverlappingMediaLibrary(t *testing.T) {
	library := t.TempDir()
	if err := os.Mkdir(filepath.Join(library, "uploads"), 0o700); err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	tests := map[string]struct{ library, mediaDir, database string }{
		"same directory":          {library, library, filepath.Join(elsewhere, "f.db")},
		"uploads in the library":  {library, filepath.Join(library, "uploads"), filepath.Join(elsewhere, "f.db")},
		"library in the uploads":  {filepath.Join(library, "uploads"), library, filepath.Join(elsewhere, "f.db")},
		"database in the library": {library, "", filepath.Join(library, "f.db")},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "")
			t.Setenv("DEMO_MODE", "")
			t.Setenv("AUTH_MODE", "open")
			t.Setenv("SQLITE_PATH", tt.database)
			t.Setenv("MEDIA_DIR", tt.mediaDir)
			t.Setenv("MEDIA_LIBRARY_DIR", tt.library)
			if err := runServer(); !errors.Is(err, medialibrary.ErrOverlap) || !strings.Contains(err.Error(), "MEDIA_LIBRARY_DIR") {
				t.Errorf("serve = %v, want a refusal naming MEDIA_LIBRARY_DIR", err)
			}
			err := filepath.WalkDir(library, func(path string, entry fs.DirEntry, err error) error {
				if err == nil && path != library && entry.Name() != "uploads" {
					t.Errorf("serve wrote %s", path)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestNewAPIServer_MediaLibrary: the server starts with a library that is not
// mounted, saying so, and ignores the setting in demo mode.
func TestNewAPIServer_MediaLibrary(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "not-mounted")
	for name, tt := range map[string]struct {
		cfg    config.Config
		logged []string
	}{
		"mounted":     {config.Config{MediaLibraryDir: t.TempDir()}, []string{"Media library:"}},
		"not mounted": {config.Config{MediaLibraryDir: missing}, []string{"Media library:", "not there now"}},
		"demo mode":   {config.Config{MediaLibraryDir: missing, DemoMode: true}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := tt.cfg
			cfg.AuthMode, cfg.SQLitePath = config.AuthModeOpen, filepath.Join(t.TempDir(), "f.db")
			stores, err := storage.Open(&cfg, storage.AccessServe)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = stores.Close() }()
			var logged bytes.Buffer
			if _, err := newAPIServer(&cfg, stores, nil, log.New(&logged, "", 0)); err != nil {
				t.Fatal(err)
			}
			for _, text := range []string{"Media library:", "not there now"} {
				want := false
				for _, l := range tt.logged {
					want = want || l == text
				}
				if strings.Contains(logged.String(), text) != want {
					t.Errorf("log %q has %q = %v, want %v", logged.String(), text, !want, want)
				}
			}
		})
	}
}
