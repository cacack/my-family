package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cacack/my-family/internal/api"
	"github.com/cacack/my-family/internal/config"
	"github.com/cacack/my-family/internal/repository/memory"
)

// setupTestServerWithMediaLimit is setupTestServer with MEDIA_MAX_FILE_SIZE_MB
// set to mb ("" for the default).
func setupTestServerWithMediaLimit(mb string) *api.Server {
	cfg := &config.Config{AuthMode: config.AuthModeOpen, Port: 8080, LogFormat: "text", MediaMaxFileSizeMB: mb}
	eventStore := memory.NewEventStore()
	readStore := memory.NewReadModelStore()
	return api.NewServer(cfg, eventStore, readStore, memory.NewSnapshotStore(eventStore), nil)
}

// tiffOfSize returns a little-endian TIFF-shaped file of exactly size bytes.
func tiffOfSize(size int) []byte {
	file := make([]byte, size)
	copy(file, "II*\x00\x08\x00\x00\x00")
	for i := 8; i < size; i++ {
		file[i] = byte(i)
	}
	return file
}

// uploadTo posts file as a new media item of the owner at path (such as
// /api/v1/persons/{id}).
func uploadTo(t *testing.T, server *api.Server, path string, file []byte) *httptest.ResponseRecorder {
	t.Helper()
	req, err := createMultipartRequest(path+"/media", "file", "smith-john_letter_1925_001.tiff", file,
		map[string]string{"title": "Letter, 1925"})
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	return rec
}

// assertTooLarge checks rec is a 413 file_too_large whose message names the
// limit in megabytes.
func assertTooLarge(t *testing.T, rec *httptest.ResponseRecorder, mb int) {
	t.Helper()
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d: %s; want 413", rec.Code, rec.Body.String())
	}
	body := decodeJSON(t, rec)
	if want := fmt.Sprintf("max %d MB", mb); body["code"] != "file_too_large" || !strings.Contains(body["message"].(string), want) {
		t.Errorf("body = %v; want code file_too_large and a message naming %q", body, want)
	}
}

// TestMediaSizeLimit_Default: with MEDIA_MAX_FILE_SIZE_MB unset an 11 MB
// upload or attach is refused with 413 naming 10 MB, and GET /config reports
// the 10 MB limit (#1866).
func TestMediaSizeLimit_Default(t *testing.T) {
	server := setupTestServerWithMediaLimit("")
	personID := createPerson(t, server, "John", "Smith")
	file := tiffOfSize(11 << 20)

	assertTooLarge(t, uploadTo(t, server, "/api/v1/persons/"+personID, file), 10)
	assertTooLarge(t, attachFile(t, server, importReference(t, server)["id"].(string), "letter.tiff", file), 10)

	if got := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/config", ""))["media_max_file_size"]; got != float64(10<<20) {
		t.Errorf("media_max_file_size = %v, want %d", got, 10<<20)
	}
}

// TestMediaSizeLimit_Raised: with MEDIA_MAX_FILE_SIZE_MB=50 a 14 MB TIFF
// uploads and downloads byte for byte, stays editable, and attaches to an
// imported reference; a 51 MB upload is refused with 413 naming 50 MB.
func TestMediaSizeLimit_Raised(t *testing.T) {
	if testing.Short() {
		t.Skip("uploads files of tens of megabytes")
	}
	server := setupTestServerWithMediaLimit("50")
	personID := createPerson(t, server, "John", "Smith")
	file := tiffOfSize(14 << 20)

	rec := uploadTo(t, server, "/api/v1/persons/"+personID, file)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d: %s", rec.Code, rec.Body.String())
	}
	created := decodeJSON(t, rec)
	id := created["id"].(string)
	assertContent(t, server, id, file)

	// An item over the default limit is still valid to edit.
	edit := do(t, server, http.MethodPut, "/api/v1/media/"+id, fmt.Sprintf(`{"title":"Letter to Mary","version":%v}`, created["version"]))
	if edit.Code != http.StatusOK {
		t.Errorf("edit status = %d: %s", edit.Code, edit.Body.String())
	}

	refID := importReference(t, server)["id"].(string)
	if attach := attachFile(t, server, refID, "letter.tiff", file); attach.Code != http.StatusOK {
		t.Fatalf("attach status = %d: %s", attach.Code, attach.Body.String())
	}
	assertContent(t, server, refID, file)

	assertTooLarge(t, uploadTo(t, server, "/api/v1/persons/"+personID, tiffOfSize(51<<20)), 50)

	if got := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/config", ""))["media_max_file_size"]; got != float64(50<<20) {
		t.Errorf("media_max_file_size = %v, want %d", got, 50<<20)
	}
}

// TestMediaSizeLimit_EveryOwner: the limit holds for family and source
// uploads too, and a file exactly at the limit is accepted.
func TestMediaSizeLimit_EveryOwner(t *testing.T) {
	server := setupTestServerWithMediaLimit("1")
	p1 := createPerson(t, server, "John", "Smith")
	p2 := createPerson(t, server, "Mary", "Jones")
	owners := map[string]string{
		"person": "/api/v1/persons/" + p1,
		"family": "/api/v1/families/" + createFamily(t, server, p1, p2),
		"source": "/api/v1/sources/" + createSource(t, server, "Smith letters"),
	}
	for name, path := range owners {
		t.Run(name, func(t *testing.T) {
			assertTooLarge(t, uploadTo(t, server, path, tiffOfSize(1<<20+1)), 1)
			if rec := uploadTo(t, server, path, tiffOfSize(1<<20)); rec.Code != http.StatusCreated {
				t.Errorf("upload at the limit = %d: %s; want 201", rec.Code, rec.Body.String())
			}
		})
	}
	// Nothing over the limit was stored.
	items := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/persons/"+p1+"/media", ""))["items"].([]any)
	for _, item := range items {
		if size := item.(map[string]any)["file_size"].(float64); size > 1<<20 {
			t.Errorf("stored a %v-byte file over the 1 MB limit", size)
		}
	}
}
