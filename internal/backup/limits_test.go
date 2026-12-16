package backup

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/config"
)

// lower sets *limit to value for the rest of the test.
func lower[T any](t *testing.T, limit *T, value T) {
	t.Helper()
	old := *limit
	*limit = value
	t.Cleanup(func() { *limit = old })
}

// TestMaxEventLineFitsTheLargestMedia ties maxEventLine to the media upload
// limit: an upload event holds the file and its thumbnail, each base64 in the
// event's JSON, plus the event's other fields.
func TestMaxEventLineFitsTheLargestMedia(t *testing.T) {
	file := base64.StdEncoding.EncodedLen(config.MaxMediaMaxFileSizeMB << 20)
	const otherFields = 1 << 20
	if need := 2*file + otherFields; need > maxEventLine {
		t.Errorf("maxEventLine = %d, but the largest media event needs %d", maxEventLine, need)
	}
}

func TestReadLine(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		limit   int
		want    []string
		wantErr error
	}{
		{"lines", "a\nbb\n", 3, []string{"a\n", "bb\n"}, io.EOF},
		{"last line without newline", "a\nbb", 3, []string{"a\n", "bb"}, io.EOF},
		{"line at the limit", "abc\n", 4, []string{"abc\n"}, io.EOF},
		{"line past the limit", "a\nabcd\n", 4, []string{"a\n"}, errLineTooLong},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := bufio.NewReaderSize(strings.NewReader(tt.input), 16)
			var got []string
			for {
				line, err := readLine(r, tt.limit)
				if len(line) > 0 {
					got = append(got, string(line))
				}
				if err != nil {
					if !errors.Is(err, tt.wantErr) {
						t.Errorf("err = %v, want %v", err, tt.wantErr)
					}
					break
				}
			}
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("lines = %q, want %q", got, tt.want)
			}
		})
	}
}

// endless is a reader of one line that never ends.
type endless struct{ read int }

func (e *endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	e.read += len(p)
	return len(p), nil
}

// TestReadLine_StopsAtTheLimit: a line with no end is refused once it passes
// the limit, not read (and held) whole.
func TestReadLine_StopsAtTheLimit(t *testing.T) {
	src := &endless{}
	const limit = 1 << 16
	if _, err := readLine(bufio.NewReader(src), limit); !errors.Is(err, errLineTooLong) {
		t.Fatalf("readLine = %v, want errLineTooLong", err)
	}
	if src.read > 2*limit {
		t.Errorf("read %d bytes of a line limited to %d", src.read, limit)
	}
}

func TestVerify_EventLineTooLong(t *testing.T) {
	f := openSQLite(t)
	seed(t, f)
	archive, _ := writeBackup(t, f)
	lower(t, &maxEventLine, 4096)
	long := rezip(t, archive, func(name string, data []byte) ([]byte, bool) {
		if name == EventsEntry {
			return append(data, []byte(`{"position":99,"pad":"`+strings.Repeat("x", maxEventLine)+"\"}\n")...), true
		}
		return data, true
	})
	_, err := Verify(bytes.NewReader(long), int64(len(long)))
	if err == nil || !strings.Contains(err.Error(), EventsEntry+" is damaged: line 3 is longer than the 4096-byte limit") {
		t.Errorf("Verify = %v, want a refusal naming %s and the limit", err, EventsEntry)
	}
}

// bomb is 2 MiB of one byte, which deflates to a few kilobytes.
var bomb = bytes.Repeat([]byte{' '}, 2<<20)

func TestVerify_EntryTooLarge(t *testing.T) {
	f := openSQLite(t)
	seed(t, f)
	archive, _ := writeBackup(t, f)
	lower(t, &maxEntrySize, 1<<20)
	users := TableEntry("users")

	for _, entry := range []string{ManifestName, EventsEntry, users} {
		t.Run(entry, func(t *testing.T) {
			big := rezip(t, archive, func(name string, data []byte) ([]byte, bool) {
				if name == entry {
					return bomb, true
				}
				return data, true
			})
			if len(big) > len(archive)+64<<10 {
				t.Fatalf("the oversized entry is not small compressed: archive grew to %d bytes", len(big))
			}
			_, err := Verify(bytes.NewReader(big), int64(len(big)))
			if err == nil || !strings.Contains(err.Error(), "entry "+entry+" is damaged: it is 2097152 bytes uncompressed, over the 1048576-byte limit") {
				t.Errorf("Verify = %v, want a refusal naming %s and the limit", err, entry)
			}
		})
	}

	// An entry that declares a size under the cap is held to it: archive/zip
	// fails a read past the declared size, so the entry is refused, not read
	// on.
	t.Run("declared size understated", func(t *testing.T) {
		lying := rezipRaw(t, archive, users, bomb, 10)
		_, err := Verify(bytes.NewReader(lying), int64(len(lying)))
		if err == nil || !strings.Contains(err.Error(), "entry "+users+" is damaged") || !errors.Is(err, zip.ErrFormat) {
			t.Errorf("Verify = %v, want a refusal naming %s caused by archive/zip's overread check", err, users)
		}
	})
}

// TestLoad_EntryTooLarge: restore refuses an oversized entry even after
// OpenArchive verified it, as when the file changed in between.
func TestLoad_EntryTooLarge(t *testing.T) {
	source := openSQLite(t)
	seed(t, source)
	archive, _ := writeBackup(t, source)
	a := saveArchive(t, archive)
	lower(t, &maxEntrySize, 8)
	target := openSQLite(t)
	err := a.Load(context.Background(), target.db, target.dialect)
	if err == nil || !strings.Contains(err.Error(), "read "+StreamsEntry+": it is") || !strings.Contains(err.Error(), "over the 8-byte limit") {
		t.Fatalf("Load = %v, want a refusal naming %s and the limit", err, StreamsEntry)
	}
	assertEmpty(t, target)
}

// TestLoad_RowTooLong: restore holds no more than maxEventLine of one row of
// any entry, not only of the event log Verify checks line by line.
func TestLoad_RowTooLong(t *testing.T) {
	source := openSQLite(t)
	seed(t, source)
	archive, _ := writeBackup(t, source)
	a := saveArchive(t, archive)
	lower(t, &maxEventLine, 16)
	target := openSQLite(t)
	err := a.Load(context.Background(), target.db, target.dialect)
	if err == nil || !strings.Contains(err.Error(), "read "+StreamsEntry+": row 1: a row is longer than the 16-byte limit") {
		t.Fatalf("Load = %v, want a refusal naming %s and the limit", err, StreamsEntry)
	}
	assertEmpty(t, target)
}

// rezipRaw rewrites archive with entry's content replaced by data, deflated,
// under a header that declares it size bytes long.
func rezipRaw(t *testing.T, archive []byte, entry string, data []byte, size uint64) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, file := range zr.File {
		if file.Name != entry {
			if err := zw.Copy(file); err != nil {
				t.Fatal(err)
			}
			continue
		}
		var deflated bytes.Buffer
		fw, err := flate.NewWriter(&deflated, flate.BestCompression)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := fw.Close(); err != nil {
			t.Fatal(err)
		}
		w, err := zw.CreateRaw(&zip.FileHeader{
			Name:               entry,
			Method:             zip.Deflate,
			CompressedSize64:   uint64(deflated.Len()),
			UncompressedSize64: size,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(deflated.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// eachRow holds each row to maxEventLine exactly: rows of the limit pass
// however many follow, in either format, and a row one byte over is refused.
// A row that never ends is cut off near the limit, not read whole.
func TestEachRow_LimitIsPerRow(t *testing.T) {
	lower(t, &maxEventLine, 16)
	row := `{"a":"0123456"}`    // 15 bytes
	full := `{"a":"01234567"}`  // 16 bytes, the limit
	over := `{"a":"012345678"}` // 17 bytes
	count := func(format rowFormat, data string) (int, error) {
		n := 0
		err := eachRow(strings.NewReader(data), format, func(int, map[string]json.RawMessage) error {
			n++
			return nil
		})
		return n, err
	}
	tests := []struct {
		name    string
		format  rowFormat
		data    string
		want    int
		wantErr string
	}{
		{"ndjson rows at the limit", ndjson, full + "\n" + full + "\n" + full + "\n", 3, ""},
		{"array rows at the limit", jsonArray, "[" + full + "," + full + "," + row + "]", 3, ""},
		{"ndjson row over the limit", ndjson, row + "\n" + over + "\n", 1, "row 2: a row is longer than the 16-byte limit"},
		{"array row over the limit", jsonArray, "[" + row + "," + over + "]", 1, "row 2: a row is longer than the 16-byte limit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := count(tt.format, tt.data)
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("rows = %d, want %d", got, tt.want)
			}
		})
	}

	t.Run("a row that never ends", func(t *testing.T) {
		endless := io.MultiReader(strings.NewReader(`{"a":"`), &endlessReader{})
		rows := &rowLimiter{r: endless, limit: maxEventLine}
		err := json.NewDecoder(rows).Decode(new(json.RawMessage))
		if err == nil || !strings.Contains(err.Error(), "a row is longer than the 16-byte limit") {
			t.Errorf("err = %v, want the row limit", err)
		}
		if rows.total > int64(maxEventLine)+rowSlack {
			t.Errorf("read %d bytes, want at most %d", rows.total, int64(maxEventLine)+rowSlack)
		}
	})
}

// endlessReader yields 'x' forever.
type endlessReader struct{}

func (endlessReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}
