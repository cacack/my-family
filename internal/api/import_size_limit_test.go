package api_test

import (
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository/memory"
)

// importEndpoints are the two GEDCOM import endpoints the size limit covers.
var importEndpoints = []string{"/api/v1/gedcom/import", "/api/v1/gedcom/import/stream"}

// setupTestServerWithImportLimit is setupTestServer with GEDCOM_MAX_IMPORT_MB
// set to mb ("" for the default).
func setupTestServerWithImportLimit(mb string) *api.Server {
	cfg := &config.Config{AuthMode: config.AuthModeOpen, Port: 8080, LogFormat: "text", GedcomMaxImportMB: mb}
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	return api.NewServer(cfg, eventStore, readStore, memory.NewSnapshotStore(eventStore), nil)
}

// gedcomOfSize returns a GEDCOM file of one person whose note pads it to
// exactly size bytes.
func gedcomOfSize(t *testing.T, size int) []byte {
	t.Helper()
	head := "0 HEAD\n1 GEDC\n2 VERS 5.5\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME John /Smith/\n1 NOTE Padding\n"
	tail := "0 TRLR\n"
	var b strings.Builder
	b.WriteString(head)
	line := "2 CONT " + strings.Repeat("x", 192) + "\n"
	for b.Len()+len(line)+len(tail) <= size {
		b.WriteString(line)
	}
	if rest := size - b.Len() - len(tail); rest > 0 {
		if rest < len("2 CONT \n") {
			t.Fatalf("cannot pad to %d bytes", size)
		}
		b.WriteString("2 CONT " + strings.Repeat("x", rest-len("2 CONT \n")) + "\n")
	}
	b.WriteString(tail)
	if b.Len() != size {
		t.Fatalf("gedcomOfSize built %d bytes, want %d", b.Len(), size)
	}
	return []byte(b.String())
}

// postImport posts file to the import endpoint at path.
func postImport(t *testing.T, server *api.Server, path string, file []byte) *httptest.ResponseRecorder {
	t.Helper()
	req, err := createMultipartRequest(path, "file", "tree.ged", file, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	return rec
}

// TestGedcomImportSizeLimit: a file over GEDCOM_MAX_IMPORT_MB is refused by
// both import endpoints with 413 naming the limit, and one under it imports
// (#2116).
func TestGedcomImportSizeLimit(t *testing.T) {
	tests := []struct {
		name    string
		size    int
		wantErr bool
	}{
		{name: "under the limit imports", size: 1<<20 - 1024},
		{name: "exactly the limit imports", size: 1 << 20},
		{name: "one byte over is refused", size: 1<<20 + 1, wantErr: true},
		{name: "well over, inside the form allowance, is refused", size: 1<<20 + 32<<10, wantErr: true},
	}
	for _, path := range importEndpoints {
		for _, tt := range tests {
			t.Run(path+"/"+tt.name, func(t *testing.T) {
				server := setupTestServerWithImportLimit("1")
				rec := postImport(t, server, path, gedcomOfSize(t, tt.size))
				if tt.wantErr {
					assertTooLarge(t, rec, 1)
					if persons := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/persons", ""))["total"]; persons != float64(0) {
						t.Errorf("persons total = %v after a refused import, want 0", persons)
					}
					return
				}
				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d: %s; want 200", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), `"persons_imported":1`) {
					t.Errorf("body = %s; want one person imported", rec.Body.String())
				}
			})
		}
	}
}

// countingReader counts the bytes read through it.
type countingReader struct {
	r    io.Reader
	read atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read.Add(int64(n))
	return n, err
}

// zeroReader yields zero bytes forever.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// streamedUpload returns a multipart body whose file part is size bytes of
// zeros, written as it is read, its content type, and a stop that ends the
// writer once the request is done.
func streamedUpload(t *testing.T, size int64) (*countingReader, string, func()) {
	t.Helper()
	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)
	go func() {
		part, err := writer.CreateFormFile("file", "huge.ged")
		if err == nil {
			_, err = io.Copy(part, io.LimitReader(zeroReader{}, size))
		}
		if err == nil {
			err = writer.Close()
		}
		_ = pw.CloseWithError(err)
	}()
	return &countingReader{r: pr}, writer.FormDataContentType(), func() { _ = pr.Close() }
}

// TestGedcomImportSizeLimit_BodyBounded: an upload far over the limit is
// refused with 413 without being read to the end. With no Content-Length the
// body is read no further than the limit plus the form allowance; with a
// Content-Length over the bound it is not read at all (#2116).
func TestGedcomImportSizeLimit_BodyBounded(t *testing.T) {
	const allowance = 128 << 10 // the form's headers plus one multipart buffer
	tests := []struct {
		name          string
		mb            string
		limitMB       int
		declareLength bool
		maxRead       int64
	}{
		{name: "streamed body is cut off", mb: "1", limitMB: 1, maxRead: 1<<20 + allowance},
		{name: "declared length over the default is refused unread", limitMB: 50, declareLength: true, maxRead: 0},
	}
	for _, path := range importEndpoints {
		for _, tt := range tests {
			t.Run(path+"/"+tt.name, func(t *testing.T) {
				server := setupTestServerWithImportLimit(tt.mb)
				size := int64(tt.limitMB) << 20 * 8
				body, contentType, stop := streamedUpload(t, size)
				defer stop()
				req := httptest.NewRequest(http.MethodPost, path, body)
				req.Header.Set("Content-Type", contentType)
				req.ContentLength = -1
				if tt.declareLength {
					req.ContentLength = size + 1024
				}
				rec := httptest.NewRecorder()
				server.Echo().ServeHTTP(rec, req)

				assertTooLarge(t, rec, tt.limitMB)
				if got := body.read.Load(); got > tt.maxRead {
					t.Errorf("read %d bytes of a %d-byte upload, want at most %d", got, size, tt.maxRead)
				}
			})
		}
	}
}

// TestGedcomImportSizeLimit_LongLine: an oversize file whose first line the
// decoder refuses for its length is still refused with 413, not imported in
// part (#2116).
func TestGedcomImportSizeLimit_LongLine(t *testing.T) {
	file := []byte("0 HEAD\n1 GEDC\n2 VERS 5.5\n0 @I1@ INDI\n1 NAME John /Smith/\n1 NOTE " +
		strings.Repeat("x", 1<<20+32<<10) + "\n0 TRLR\n")
	server := setupTestServerWithImportLimit("1")
	rec := postImport(t, server, "/api/v1/gedcom/import", file)
	assertTooLarge(t, rec, 1)
	if persons := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/persons", ""))["total"]; persons != float64(0) {
		t.Errorf("persons total = %v after a refused import, want 0", persons)
	}
}

// TestGedcomImportSizeLimit_NamedFile: the standard endpoint sizes the part
// named "file", not whichever part comes first (#2116).
func TestGedcomImportSizeLimit_NamedFile(t *testing.T) {
	var buf strings.Builder
	w := multipart.NewWriter(&buf)
	small, _ := w.CreateFormFile("other", "other.ged")
	_, _ = small.Write(gedcomOfSize(t, 1024))
	big, _ := w.CreateFormFile("file", "tree.ged")
	_, _ = big.Write(gedcomOfSize(t, 1<<20+1024))
	_ = w.Close()

	server := setupTestServerWithImportLimit("1")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", strings.NewReader(buf.String()))
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	assertTooLarge(t, rec, 1)
	if persons := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/persons", ""))["total"]; persons != float64(0) {
		t.Errorf("persons total = %v after a refused import, want 0", persons)
	}
}
