package backup

import (
	"archive/zip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/cacack/my-family/internal/mediafiles"
)

// mediaPrefix starts the name of a media file's entry; the rest is its hash
// (ADR-020 §6).
const mediaPrefix = "media/"

// MediaManifest is the part of the manifest about the files in the media
// directory. The entries are not listed: each is named by its own checksum.
type MediaManifest struct {
	// Included is false for a backup that leaves the files out, as the owner
	// chose; Missing then counts every file the log refers to.
	Included bool `json:"included"`
	// Files is how many media entries the archive holds.
	Files int `json:"files"`
	// Missing is how many files the log refers to that the archive lacks.
	Missing int `json:"missing"`
}

// MissingMediaFiles is how many media files the log refers to that the
// archive lacks.
func (m *Manifest) MissingMediaFiles() int {
	if m.Media == nil {
		return 0
	}
	return m.Media.Missing
}

// ErrMediaUnavailable is returned where the log refers to files in the media
// directory and there is no such directory to use.
var ErrMediaUnavailable = errors.New("the event log refers to files in the media directory, which is not available")

// RequireMedia returns ErrMediaUnavailable, naming the setting at fault,
// unless dir is an initialized media directory. It is what a log that refers
// to files needs (ADR-020 §3). dir is nil when MEDIA_DIR names no directory.
func RequireMedia(dir *mediafiles.Dir) error {
	if dir == nil {
		return fmt.Errorf("%w: MEDIA_DIR is not set, or does not name a directory", ErrMediaUnavailable)
	}
	if err := dir.CheckInitialized(); err != nil {
		return fmt.Errorf("%w: MEDIA_DIR: %w", ErrMediaUnavailable, err)
	}
	return nil
}

// mediaHashColumns are the hashes an event's data holds, as SQL expressions
// that are NULL when it holds none. Their COALESCE is the condition of the
// index idx_events_media_file (store migration media_file_events), so a query
// that states it reads no other event (TestMediaQueriesUseTheIndex).
func mediaHashColumns(dialect Dialect) (content, thumbnail string) {
	if dialect == Postgres {
		return `NULLIF(data->>'content_hash', '')`, `NULLIF(data->>'thumbnail_hash', '')`
	}
	return `NULLIF(json_extract(data, '$.content_hash'), '')`, `NULLIF(json_extract(data, '$.thumbnail_hash'), '')`
}

func mediaHashesQuery(dialect Dialect) string {
	content, thumbnail := mediaHashColumns(dialect)
	return "SELECT " + content + ", " + thumbnail + " FROM events WHERE COALESCE(" + content + ", " + thumbnail + ") IS NOT NULL"
}

// querier is *sql.DB or *sql.Tx.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// LogRefersToMedia reports whether any event on any branch holds the hash of a
// file in the media directory (ADR-020 §3).
func LogRefersToMedia(ctx context.Context, q querier, dialect Dialect) (bool, error) {
	// #nosec G202 -- the query is built from package constants.
	// nosemgrep: go.lang.security.audit.database.string-formatted-query.string-formatted-query
	rows, err := q.QueryContext(ctx, mediaHashesQuery(dialect)+" LIMIT 1")
	if err != nil {
		return false, fmt.Errorf("find events that refer to media files: %w", err)
	}
	defer rows.Close()
	found := rows.Next()
	return found, rows.Err()
}

// mediaHashes returns the hash of every file the log refers to, once each, in
// order. They are as the log holds them, so one may be malformed.
func mediaHashes(ctx context.Context, q querier, dialect Dialect) ([]string, error) {
	rows, err := q.QueryContext(ctx, mediaHashesQuery(dialect))
	if err != nil {
		return nil, fmt.Errorf("find events that refer to media files: %w", err)
	}
	defer rows.Close()
	var hashes []string
	for rows.Next() {
		var content, thumbnail sql.NullString
		if err := rows.Scan(&content, &thumbnail); err != nil {
			return nil, fmt.Errorf("read an event's media files: %w", err)
		}
		for _, hash := range []string{content.String, thumbnail.String} {
			if hash != "" {
				hashes = append(hashes, hash)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find events that refer to media files: %w", err)
	}
	slices.Sort(hashes)
	return slices.Compact(hashes), nil
}

// CountMissingMedia returns how many files db's log refers to that are not in
// dir. It reads none, so a damaged file, which writeMedia also leaves out, is
// not counted. It returns ErrMediaUnavailable when the log refers to any and
// dir cannot be used.
func CountMissingMedia(ctx context.Context, db *sql.DB, dialect Dialect, dir *mediafiles.Dir) (int, error) {
	hashes, err := mediaHashes(ctx, db, dialect)
	if err != nil || len(hashes) == 0 {
		return 0, err
	}
	if err := RequireMedia(dir); err != nil {
		return 0, err
	}
	missing := 0
	for _, hash := range hashes {
		if !dir.Has(hash) {
			missing++
		}
	}
	return missing, nil
}

// writeMedia adds an entry for each of hashes to zw, stored and not deflated,
// as photos do not compress. A file that cannot be read whole and undamaged is
// logged and counted, and does not stop the backup, or one lost photo would
// end all backups.
func writeMedia(ctx context.Context, zw *zip.Writer, dir *mediafiles.Dir, hashes []string) (*MediaManifest, error) {
	m := &MediaManifest{Included: true}
	for _, hash := range hashes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := dir.GetVerified(hash)
		if err != nil {
			slog.Warn("backup: a media file is missing", "hash", hash, "error", err)
			m.Missing++
			continue
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: mediaPrefix + hash, Method: zip.Store, Modified: time.Now().UTC()})
		if err == nil {
			_, err = w.Write(data)
		}
		if err != nil {
			return nil, fmt.Errorf("write %s: %w", mediaPrefix+hash, err)
		}
		m.Files++
	}
	return m, nil
}

// checkMedia checks the archive's media entries (ADR-020 §6): each is named by
// the hash of its content, no larger than an upload may be, and referred to by
// the log, whose hashes are refs; and the counts agree.
func checkMedia(entries []*zip.File, m *Manifest, refs map[string]bool) error {
	if m.FormatVersion < mediaFormatVersion {
		if m.Media != nil || len(refs) > 0 {
			return fmt.Errorf("entry %s is damaged: format_version %d carries no media files, and the log refers to %d",
				ManifestName, m.FormatVersion, len(refs))
		}
		return nil
	}
	if m.Media == nil {
		return fmt.Errorf("entry %s is damaged: it does not count the media files", ManifestName)
	}
	for _, f := range entries {
		hash := strings.TrimPrefix(f.Name, mediaPrefix)
		if !mediafiles.ValidHash(hash) {
			return fmt.Errorf("entry %s is not named by a SHA-256", f.Name)
		}
		if !refs[hash] {
			return fmt.Errorf("entry %s is not a file the log refers to", f.Name)
		}
		if _, err := readMediaEntry(f, hash); err != nil {
			return err
		}
	}
	if len(entries) != m.Media.Files {
		return fmt.Errorf("the archive holds %d media files, the manifest says %d", len(entries), m.Media.Files)
	}
	if !m.Media.Included && m.Media.Files > 0 {
		return fmt.Errorf("entry %s is damaged: it says the media files are not included, and counts %d", ManifestName, m.Media.Files)
	}
	if m.Media.Files+m.Media.Missing != len(refs) {
		return fmt.Errorf("the log refers to %d media files, the manifest counts %d and %d missing",
			len(refs), m.Media.Files, m.Media.Missing)
	}
	return nil
}

// readMediaEntry returns f's content, which must hash to hash.
func readMediaEntry(f *zip.File, hash string) ([]byte, error) {
	if f.UncompressedSize64 > mediafiles.MaxFileSize {
		return nil, fmt.Errorf("entry %s is damaged: it is %d bytes, over the %d-byte limit of an upload",
			f.Name, f.UncompressedSize64, mediafiles.MaxFileSize)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("entry %s is damaged: %w", f.Name, err)
	}
	defer rc.Close()
	// archive/zip fails a read past the declared size checked above.
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, fmt.Errorf("entry %s is damaged: %w", f.Name, err)
	}
	if mediafiles.Hash(data) != hash {
		return nil, fmt.Errorf("entry %s is damaged: its content does not match its name", f.Name)
	}
	return data, nil
}

// RefersToMedia reports whether the archive's log refers to files in the media
// directory, whether or not the archive carries them.
func (a *Archive) RefersToMedia() bool {
	return a.Manifest.Media != nil && a.Manifest.Media.Files+a.Manifest.Media.Missing > 0
}

// StoreMedia writes the archive's media files into dir. A failure leaves the
// files already written, which the next attempt writes again.
func (a *Archive) StoreMedia(ctx context.Context, dir *mediafiles.Dir) error {
	for name, f := range a.entries {
		hash, ok := strings.CutPrefix(name, mediaPrefix)
		if !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := readMediaEntry(f, hash)
		if err != nil {
			return err
		}
		// Put names the file by its content, never by the entry.
		if _, err := dir.Put(data); err != nil {
			return fmt.Errorf("restore %s: %w", name, err)
		}
	}
	return nil
}
