package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/cacack/my-family/internal/domain"
	"github.com/cacack/my-family/internal/mediafiles"
	"github.com/cacack/my-family/internal/repository"
)

// mediaDir returns an initialized media directory and its path.
func mediaDir(t *testing.T) (*mediafiles.Dir, string) {
	t.Helper()
	path := t.TempDir()
	dir, err := mediafiles.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	must(t, dir.Init)
	return dir, path
}

func hashPath(dir, hash string) string { return filepath.Join(dir, "files", hash[:2], hash) }

// logUpload appends an upload of file and thumb as a server with MEDIA_DIR set
// does, and returns their hashes. Empty hashes in place of dir's files leave
// the event as it would be without MEDIA_DIR.
func logUpload(t *testing.T, f fixture, dir *mediafiles.Dir, file, thumb string) (content, thumbnail string) {
	t.Helper()
	m := domain.NewMedia("Photo", "person", uuid.New())
	m.MimeType, m.Filename, m.FileSize = "image/jpeg", "photo.jpg", int64(len(file))
	created := domain.NewMediaCreated(m)
	if dir == nil {
		created.FileData, created.ThumbnailData = []byte(file), []byte(thumb)
	} else {
		must(t, func() (err error) { content, err = dir.Put([]byte(file)); return })
		must(t, func() (err error) { thumbnail, err = dir.Put([]byte(thumb)); return })
		created.ContentHash, created.ThumbnailHash = content, thumbnail
	}
	must(t, func() error {
		return f.events.Append(context.Background(), m.ID, "Media", []domain.Event{created}, -1, repository.MainScope)
	})
	return content, thumbnail
}

func write(f fixture, dir *mediafiles.Dir) ([]byte, *Manifest, error) {
	var buf bytes.Buffer
	m, err := Write(context.Background(), f.db, f.dialect, dir, true, &buf, "test-version")
	return buf.Bytes(), m, err
}

// TestMedia_RoundTrip: an archive of a log that refers to files is format 2
// and carries each once, undeflated; it verifies, and its files are restored
// byte for byte beside the log (ADR-020 §6).
func TestMedia_RoundTrip(t *testing.T) {
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			ctx := context.Background()
			f := b.open(t)
			seed(t, f)
			dir, _ := mediaDir(t)
			logUpload(t, f, nil, "IN-DATABASE", "IN-DATABASE-THUMB")
			content, thumb := logUpload(t, f, dir, "FILE", "THUMB")
			logUpload(t, f, dir, "FILE", "THUMB") // the same file again

			archive, m, err := write(f, dir)
			if err != nil {
				t.Fatalf("Write: %v", err)
			}
			if m.FormatVersion != 2 || m.Media == nil || *m.Media != (MediaManifest{Included: true, Files: 2}) || m.MissingMediaFiles() != 0 {
				t.Errorf("manifest: format %d, media %+v; want format 2 and 2 files", m.FormatVersion, m.Media)
			}
			zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
			if err != nil {
				t.Fatal(err)
			}
			for _, hash := range []string{content, thumb} {
				if got := readEntry(t, archive, "media/"+hash); mediafiles.Hash(got) != hash {
					t.Errorf("entry media/%s holds %q", hash, got)
				}
				if i := slices.IndexFunc(zr.File, func(f *zip.File) bool { return f.Name == "media/"+hash }); zr.File[i].Method != zip.Store {
					t.Errorf("entry media/%s is compressed", hash)
				}
			}
			if _, err := Verify(bytes.NewReader(archive), int64(len(archive))); err != nil {
				t.Fatalf("Verify: %v", err)
			}

			a := openArchive(t, archive)
			if !a.RefersToMedia() {
				t.Error("RefersToMedia = false")
			}
			target := b.open(t)
			into, _ := mediaDir(t)
			must(t, func() error { return CheckEmpty(ctx, target.db) })
			must(t, func() error { return a.StoreMedia(ctx, into) })
			must(t, func() error { return a.Load(ctx, target.db, target.dialect) })
			for hash, want := range map[string]string{content: "FILE", thumb: "THUMB"} {
				if got, err := into.Get(hash); err != nil || string(got) != want {
					t.Errorf("restored %s = %q, %v; want %q", hash, got, err, want)
				}
			}
			if missing, err := CountMissingMedia(ctx, target.db, target.dialect, into); err != nil || missing != 0 {
				t.Errorf("CountMissingMedia = %d, %v; want 0", missing, err)
			}
			if err := CheckEmpty(ctx, target.db); !errors.Is(err, ErrNotEmpty) {
				t.Errorf("CheckEmpty of the restored database = %v, want ErrNotEmpty", err)
			}
		})
	}
}

func openArchive(t *testing.T, archive []byte) *Archive {
	t.Helper()
	path := filepath.Join(t.TempDir(), "backup.zip")
	if err := os.WriteFile(path, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := OpenArchive(path)
	if err != nil {
		t.Fatalf("OpenArchive: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a
}

// TestMedia_NoFiles: a log that refers to none is backed up as format 1, which
// an older release restores, whatever MEDIA_DIR names.
func TestMedia_NoFiles(t *testing.T) {
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			f := b.open(t)
			logUpload(t, f, nil, "IN-DATABASE", "THUMB")
			dir, _ := mediaDir(t)
			for _, media := range []*mediafiles.Dir{nil, dir} {
				archive, m, err := write(f, media)
				if err != nil {
					t.Fatalf("Write: %v", err)
				}
				if m.FormatVersion != 1 || m.Media != nil || bytes.Contains(readEntry(t, archive, ManifestName), []byte(`"media"`)) {
					t.Errorf("manifest: format %d, media %+v; want format 1 and none", m.FormatVersion, m.Media)
				}
				if openArchive(t, archive).RefersToMedia() {
					t.Error("RefersToMedia = true")
				}
			}
			if found, err := LogRefersToMedia(t.Context(), f.db, f.dialect); err != nil || found {
				t.Errorf("LogRefersToMedia = %v, %v; want false", found, err)
			}
		})
	}
}

// TestMedia_MissingFiles: missing, damaged and malformed files are counted and
// do not stop the backup; no directory at all does.
func TestMedia_MissingFiles(t *testing.T) {
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			ctx := context.Background()
			f := b.open(t)
			dir, path := mediaDir(t)
			gone, damaged := logUpload(t, f, dir, "GONE", "DAMAGED")
			kept, _ := logUpload(t, f, dir, "KEPT", "DAMAGED")
			must(t, func() error { return os.Remove(hashPath(path, gone)) })
			must(t, func() error { return os.WriteFile(hashPath(path, damaged), []byte("damaged"), 0o600) })
			outside := filepath.Join(path, "outside")
			must(t, func() error { return os.WriteFile(outside, []byte("OUTSIDE"), 0o600) })
			m := domain.NewMedia("Forged", "person", uuid.New())
			forged := domain.NewMediaCreated(m)
			forged.ContentHash = "../outside"
			must(t, func() error {
				return f.events.Append(ctx, m.ID, "Media", []domain.Event{forged}, -1, repository.MainScope)
			})

			archive, manifest, err := write(f, dir)
			if err != nil {
				t.Fatalf("Write: %v", err)
			}
			if *manifest.Media != (MediaManifest{Included: true, Files: 1, Missing: 3}) {
				t.Errorf("media = %+v, want 1 file and 3 missing", *manifest.Media)
			}
			if bytes.Contains(archive, []byte("OUTSIDE")) {
				t.Error("the archive holds a file from outside files/")
			}
			if _, err := Verify(bytes.NewReader(archive), int64(len(archive))); err != nil {
				t.Errorf("Verify: %v", err)
			}
			// Counting does not read the files, so it takes the damaged one as there.
			if missing, err := CountMissingMedia(ctx, f.db, f.dialect, dir); err != nil || missing != 2 {
				t.Errorf("CountMissingMedia = %d, %v; want 2", missing, err)
			}

			into, _ := mediaDir(t)
			must(t, func() error { return openArchive(t, archive).StoreMedia(ctx, into) })
			if !into.Has(kept) {
				t.Error("the file the archive holds is not restored")
			}

			uninitialized, err := mediafiles.Open(t.TempDir())
			must(t, func() error { return err })
			for name, media := range map[string]*mediafiles.Dir{"no directory": nil, "no files/": uninitialized} {
				if _, _, err := write(f, media); !errors.Is(err, ErrMediaUnavailable) || !strings.Contains(err.Error(), "MEDIA_DIR") {
					t.Errorf("%s: Write = %v, want ErrMediaUnavailable naming MEDIA_DIR", name, err)
				}
				if _, err := CountMissingMedia(ctx, f.db, f.dialect, media); !errors.Is(err, ErrMediaUnavailable) {
					t.Errorf("%s: CountMissingMedia = %v, want ErrMediaUnavailable", name, err)
				}
			}
		})
	}
}

// TestMedia_LeftOut: an archive made without the media files holds none, says
// so and how many the log refers to, needs no media directory, and still holds
// the bytes the log does (ADR-020 §6).
func TestMedia_LeftOut(t *testing.T) {
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			ctx := context.Background()
			f := b.open(t)
			dir, _ := mediaDir(t)
			logUpload(t, f, dir, "FILE", "THUMB")
			logUpload(t, f, nil, "IN-DATABASE", "IN-DATABASE-THUMB")
			for name, media := range map[string]*mediafiles.Dir{"with a directory": dir, "without": nil} {
				var buf bytes.Buffer
				m, err := Write(ctx, f.db, f.dialect, media, false, &buf, "test-version")
				if err != nil {
					t.Fatalf("%s: Write: %v", name, err)
				}
				if m.FormatVersion != 2 || m.Media == nil || *m.Media != (MediaManifest{Missing: 2}) {
					t.Errorf("%s: format %d, media %+v; want format 2, not included, 2 missing", name, m.FormatVersion, m.Media)
				}
				if !bytes.Contains(readEntry(t, buf.Bytes(), ManifestName), []byte(`"included": false`)) {
					t.Errorf("%s: the manifest does not say included: false", name)
				}
				zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range zr.File {
					if strings.HasPrefix(entry.Name, mediaPrefix) {
						t.Errorf("%s: the archive holds %s", name, entry.Name)
					}
				}
				inLog := base64.StdEncoding.EncodeToString([]byte("IN-DATABASE"))
				if !bytes.Contains(readEntry(t, buf.Bytes(), EventsEntry), []byte(inLog)) {
					t.Errorf("%s: the archive lacks the bytes held in the log", name)
				}
				if a := openArchive(t, buf.Bytes()); !a.RefersToMedia() {
					t.Errorf("%s: RefersToMedia = false", name)
				}
			}
		})
	}
}

// rewrite returns archive with its manifest changed by edit, the entries drop
// names left out and add's entries added.
func rewrite(t *testing.T, archive []byte, edit func(*Manifest), drop string, add map[string]string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	put := func(name string, data []byte) {
		w, err := zw.Create(name)
		must(t, func() error { return err })
		_, err = w.Write(data)
		must(t, func() error { return err })
	}
	for _, f := range zr.File {
		data := readEntry(t, archive, f.Name)
		switch f.Name {
		case drop:
			continue
		case ManifestName:
			var m Manifest
			must(t, func() error { return json.Unmarshal(data, &m) })
			edit(&m)
			data, err = json.Marshal(m)
			must(t, func() error { return err })
		}
		put(f.Name, data)
	}
	for name, data := range add {
		put(name, []byte(data))
	}
	must(t, zw.Close)
	return out.Bytes()
}

func TestVerify_Media(t *testing.T) {
	f := openSQLite(t)
	dir, _ := mediaDir(t)
	content, _ := logUpload(t, f, dir, "FILE", "THUMB")
	archive, _, err := write(f, dir)
	if err != nil {
		t.Fatal(err)
	}
	stray := mediafiles.Hash([]byte("STRAY"))
	entry := "media/" + content
	same := func(*Manifest) {}
	for _, tt := range []struct {
		name string
		edit func(*Manifest)
		drop string
		add  map[string]string
		want string
	}{
		{"content does not match its name", same, entry, map[string]string{entry: "OTHER"}, "does not match its name"},
		{"over the upload limit", same, entry, map[string]string{entry: strings.Repeat("0", mediafiles.MaxFileSize+1)}, "over the"},
		{"not named by a hash", same, "", map[string]string{"media/../../evil": "x"}, "not named by a SHA-256"},
		{"not referred to", same, "", map[string]string{"media/" + stray: "STRAY"}, "not a file the log refers to"},
		{"a file dropped", same, entry, nil, "holds 1 media files, the manifest says 2"},
		{"missing files not counted", func(m *Manifest) { m.Media.Files = 1 }, entry, nil, "the log refers to 2 media files"},
		{"no counts", func(m *Manifest) { m.Media = nil }, "", nil, "media"},
		{"no counts or files", func(m *Manifest) { m.Media = nil }, entry, nil, "media"},
		{"said not to be included", func(m *Manifest) { m.Media.Included = false }, "", nil, "not included"},
		{"format 1", func(m *Manifest) { m.FormatVersion, m.Media = 1, nil }, "", nil, "media"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changed := rewrite(t, archive, tt.edit, tt.drop, tt.add)
			if _, err := Verify(bytes.NewReader(changed), int64(len(changed))); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Verify = %v, want an error saying %q", err, tt.want)
			}
		})
	}

	t.Run("format 1 with a log that refers to files", func(t *testing.T) {
		if err := checkMedia(nil, &Manifest{FormatVersion: 1}, map[string]bool{content: true}); err == nil {
			t.Error("checkMedia: want an error")
		}
	})
	t.Run("format 2 without counts", func(t *testing.T) {
		if err := checkMedia(nil, &Manifest{FormatVersion: 2}, nil); err == nil {
			t.Error("checkMedia: want an error")
		}
	})
	t.Run("files left out", func(t *testing.T) {
		// A backup that leaves the uploads out (#2249) verifies.
		left := rewrite(t, rewrite(t, archive, same, entry, nil),
			func(m *Manifest) { *m.Media = MediaManifest{Missing: 2} }, "media/"+mediafiles.Hash([]byte("THUMB")), nil)
		if _, err := Verify(bytes.NewReader(left), int64(len(left))); err != nil {
			t.Errorf("Verify: %v", err)
		}
		if !openArchive(t, left).RefersToMedia() {
			t.Error("RefersToMedia = false, want true for files the archive does not carry")
		}
	})
}

func TestStoreMedia_Fails(t *testing.T) {
	f := openSQLite(t)
	dir, _ := mediaDir(t)
	logUpload(t, f, dir, "FILE", "THUMB")
	archive, _, err := write(f, dir)
	if err != nil {
		t.Fatal(err)
	}
	a := openArchive(t, archive)
	uninitialized, err := mediafiles.Open(t.TempDir())
	must(t, func() error { return err })
	if err := a.StoreMedia(t.Context(), uninitialized); !errors.Is(err, mediafiles.ErrNoFilesDir) {
		t.Errorf("StoreMedia without files/ = %v, want ErrNoFilesDir", err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := a.StoreMedia(canceled, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("StoreMedia canceled = %v", err)
	}
	if _, err := writeMedia(canceled, zip.NewWriter(io.Discard), dir, []string{"x"}); !errors.Is(err, context.Canceled) {
		t.Errorf("writeMedia canceled = %v", err)
	}
}

// TestMediaQueriesUseTheIndex: finding the events that refer to files reads the
// index and not every stored photo.
func TestMediaQueriesUseTheIndex(t *testing.T) {
	const index = "idx_events_media_file"
	t.Run("sqlite", func(t *testing.T) {
		f := openSQLite(t)
		rows, err := f.db.Query("EXPLAIN QUERY PLAN " + mediaHashesQuery(SQLite))
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var plan strings.Builder
		for rows.Next() {
			var id, parent, unused int
			var detail string
			must(t, func() error { return rows.Scan(&id, &parent, &unused, &detail) })
			plan.WriteString(detail + "\n")
		}
		if !strings.Contains(plan.String(), index) {
			t.Errorf("plan = %q, want %s", plan.String(), index)
		}
	})
	t.Run("postgres", func(t *testing.T) {
		f := openPostgres(t)
		tx, err := f.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		// An empty table is always scanned otherwise.
		if _, err := tx.Exec("SET LOCAL enable_seqscan = off"); err != nil {
			t.Fatal(err)
		}
		rows, err := tx.Query("EXPLAIN " + mediaHashesQuery(Postgres))
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var plan strings.Builder
		for rows.Next() {
			var line string
			must(t, func() error { return rows.Scan(&line) })
			plan.WriteString(line + "\n")
		}
		if !strings.Contains(plan.String(), index) {
			t.Errorf("plan = %q, want %s", plan.String(), index)
		}
	})
}
