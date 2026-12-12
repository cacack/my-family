package api_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cacack/my-family/internal/api"
)

// tiffFile returns a TIFF-shaped file: the given header then a body, so a
// byte-for-byte download check covers more than the header.
func tiffFile(header string) []byte {
	return append([]byte(header), bytes.Repeat([]byte{0x00, 0x7F, 0xFF}, 2048)...)
}

// TestUploadTIFF uploads little- and big-endian TIFFs, which
// http.DetectContentType cannot sniff (#1867), to a person and to an imported
// reference, and refuses a non-TIFF file named .tif.
func TestUploadTIFF(t *testing.T) {
	server := setupTestServer()
	personID := createPerson(t, server, "John", "Smith")

	tiffs := map[string][]byte{
		"little-endian": tiffFile("II*\x00\x08\x00\x00\x00"),
		"big-endian":    tiffFile("MM\x00*\x00\x00\x00\x08"),
	}
	for name, file := range tiffs {
		t.Run("upload "+name, func(t *testing.T) {
			req, err := createMultipartRequest("/api/v1/persons/"+personID+"/media", "file",
				"smith-john_birth-certificate.tif", file, map[string]string{"title": "Birth certificate"})
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			rec := httptest.NewRecorder()
			server.Echo().ServeHTTP(rec, req)
			if rec.Code != http.StatusCreated {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			created := decodeJSON(t, rec)
			if created["mime_type"] != "image/tiff" {
				t.Errorf("mime_type = %v, want image/tiff", created["mime_type"])
			}
			assertContent(t, server, created["id"].(string), file)
		})
	}

	t.Run("attach to an imported reference", func(t *testing.T) {
		id := importReference(t, server)["id"].(string)
		file := tiffs["big-endian"]
		rec := attachFile(t, server, id, "wedding.tif", file)
		if rec.Code != http.StatusOK {
			t.Fatalf("attach status = %d: %s", rec.Code, rec.Body.String())
		}
		if got := decodeJSON(t, rec)["mime_type"]; got != "image/tiff" {
			t.Errorf("mime_type = %v, want image/tiff", got)
		}
		assertContent(t, server, id, file)
	})

	t.Run("non-TIFF named .tif is refused", func(t *testing.T) {
		notTIFF := []byte("this is not a tiff at all")
		req, err := createMultipartRequest("/api/v1/persons/"+personID+"/media", "file",
			"fake.tif", notTIFF, map[string]string{"title": "Fake"})
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		rec := httptest.NewRecorder()
		server.Echo().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("upload status = %d (%s), want 400", rec.Code, rec.Body.String())
		}

		// A fresh server: importReference expects to import its person once.
		refServer := setupTestServer()
		id := importReference(t, refServer)["id"].(string)
		if rec := attachFile(t, refServer, id, "fake.tif", notTIFF); rec.Code != http.StatusBadRequest {
			t.Errorf("attach status = %d (%s), want 400", rec.Code, rec.Body.String())
		}
	})
}

// assertContent checks media id downloads exactly want.
func assertContent(t *testing.T, server *api.Server, id string, want []byte) {
	t.Helper()
	rec := do(t, server, http.MethodGet, "/api/v1/media/"+id+"/content", "")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), want) {
		t.Errorf("content = %d with %d bytes, want 200 with the %d uploaded bytes", rec.Code, rec.Body.Len(), len(want))
	}
}
