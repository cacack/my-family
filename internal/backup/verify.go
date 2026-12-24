package backup

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// maxManifestSize bounds the manifest a reader decodes; a real one is a few
// hundred bytes.
const maxManifestSize = 1 << 20

// maxEntrySize bounds an entry's decompressed size (#1823), so a crafted
// archive cannot make a reader work without end. Media uploads live in the
// event log as base64, so a media-heavy tree's log can pass tens of GiB; the
// cap sits far above that. It is a variable so tests can lower it.
var maxEntrySize uint64 = 1 << 40

// maxEventLine bounds one line of events.ndjson in Verify and one row of any
// entry in restore (#1823), so neither holds much more than this of one. The largest event is a media upload: its file and
// thumbnail, base64-encoded, each at most config.MaxMediaMaxFileSizeMB
// (TestMaxEventLineFitsTheLargestMedia). It is a variable so tests can lower
// it.
var maxEventLine = 512 << 20

// VerifyFile verifies the archive at path; see Verify.
func VerifyFile(path string) (*Manifest, error) {
	// #nosec G304 -- path is the archive the operator named.
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return Verify(f, info.Size())
}

// Verify checks an archive without a database (ADR-010 §5): every entry's
// SHA-256 matches the manifest, the manifest lists every entry and the zip
// holds every listed one, every entry of the format (EntryNames) is there, and
// events.ndjson holds event_count events ending at
// last_position. The media files are checked by checkMedia. An error names the
// entry at fault. The zip's own CRC-32 is not relied on.
func Verify(r io.ReaderAt, size int64) (*Manifest, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("not a readable zip archive: %w", err)
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		if _, dup := files[f.Name]; dup {
			return nil, fmt.Errorf("entry %s appears twice", f.Name)
		}
		files[f.Name] = f
	}

	manifest, err := readManifest(files[ManifestName])
	if err != nil {
		return nil, err
	}
	refs := map[string]bool{}
	listed := map[string]bool{ManifestName: true}
	for _, e := range manifest.Entries {
		listed[e.Name] = true
		f, ok := files[e.Name]
		if !ok {
			return nil, fmt.Errorf("entry %s is listed in the manifest but missing", e.Name)
		}
		sum, err := entrySum(f, e.Name == EventsEntry, manifest, refs)
		if err != nil {
			return nil, fmt.Errorf("entry %s is damaged: %w", e.Name, err)
		}
		if sum != e.SHA256 {
			return nil, fmt.Errorf("entry %s is damaged: its SHA-256 does not match the manifest", e.Name)
		}
	}
	var media []*zip.File
	for _, f := range zr.File {
		if !listed[f.Name] && manifest.Media != nil && strings.HasPrefix(f.Name, mediaPrefix) {
			media = append(media, f)
			continue
		}
		if !listed[f.Name] {
			return nil, fmt.Errorf("entry %s is not listed in the manifest", f.Name)
		}
	}
	// Every entry this format holds must be there, or a restore would load
	// an instance without, say, its accounts.
	for _, name := range EntryNames() {
		if !listed[name] {
			return nil, fmt.Errorf("entry %s is missing from the manifest", name)
		}
	}
	if err := checkMedia(media, manifest, refs); err != nil {
		return nil, err
	}
	return manifest, nil
}

func readManifest(f *zip.File) (*Manifest, error) {
	if f == nil {
		return nil, fmt.Errorf("entry %s is missing", ManifestName)
	}
	rc, err := openEntry(f)
	if err != nil {
		return nil, fmt.Errorf("entry %s is damaged: %w", ManifestName, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxManifestSize))
	if err != nil {
		return nil, fmt.Errorf("entry %s is damaged: %w", ManifestName, err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("entry %s is damaged: %w", ManifestName, err)
	}
	if m.FormatVersion < 1 {
		return nil, fmt.Errorf("entry %s is damaged: format_version %d", ManifestName, m.FormatVersion)
	}
	if m.FormatVersion > FormatVersion {
		return nil, fmt.Errorf("the archive's format_version %d is newer than this release reads (%d); use a newer my-family", m.FormatVersion, FormatVersion)
	}
	return &m, nil
}

// entrySum returns the SHA-256 of f's content. For the event log it also
// checks the lines against the manifest's event_count and last_position, and
// adds the hash of every media file they refer to to refs.
func entrySum(f *zip.File, events bool, m *Manifest, refs map[string]bool) (string, error) {
	rc, err := openEntry(f)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	h := sha256.New()
	if !events {
		// #nosec G110 -- verifying means reading every byte; they are hashed, not held.
		if _, err := io.Copy(h, rc); err != nil {
			return "", err
		}
		return hexSum(h), nil
	}

	lines := bufio.NewReader(io.TeeReader(rc, h))
	var count, last int64
	for {
		line, err := readLine(lines, maxEventLine)
		if errors.Is(err, errLineTooLong) {
			return "", fmt.Errorf("line %d is longer than the %d-byte limit", count+1, maxEventLine)
		}
		if len(bytes.TrimSpace(line)) > 0 {
			var event struct {
				Position *int64 `json:"position"`
				Data     struct {
					ContentHash   string `json:"content_hash"`
					ThumbnailHash string `json:"thumbnail_hash"`
				} `json:"data"`
			}
			if jerr := json.Unmarshal(line, &event); jerr != nil || event.Position == nil {
				return "", fmt.Errorf("line %d is not an event", count+1)
			}
			if *event.Position <= last {
				return "", fmt.Errorf("line %d is out of position order", count+1)
			}
			count, last = count+1, *event.Position
			for _, hash := range []string{event.Data.ContentHash, event.Data.ThumbnailHash} {
				if hash != "" {
					refs[hash] = true
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if count != m.EventCount {
		return "", fmt.Errorf("it holds %d events, the manifest says %d", count, m.EventCount)
	}
	if last != m.LastPosition {
		return "", fmt.Errorf("it ends at position %d, the manifest says %d", last, m.LastPosition)
	}
	return hexSum(h), nil
}

// openEntry opens f, refusing it when its decompressed size passes
// maxEntrySize. The size is the zip's declared one, which archive/zip holds
// the content to: it fails a read past it, so no entry yields more than the
// cap however it is compressed.
func openEntry(f *zip.File) (io.ReadCloser, error) {
	if f.UncompressedSize64 > maxEntrySize {
		return nil, fmt.Errorf("it is %d bytes uncompressed, over the %d-byte limit", f.UncompressedSize64, maxEntrySize)
	}
	return f.Open()
}

// errLineTooLong is readLine's refusal of a line longer than its limit.
var errLineTooLong = errors.New("line too long")

// readLine reads up to and including the next newline, as ReadBytes does, but
// fails with errLineTooLong once the line passes limit bytes, holding no more
// than that of it.
func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(line)+len(chunk) > limit {
			return nil, errLineTooLong
		}
		line = append(line, chunk...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}
