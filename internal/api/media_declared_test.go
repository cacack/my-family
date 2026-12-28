package api_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
)

// GET /media/{id} returns what an Ancestry export says of a file it does not
// carry apart from file_size, and the item still reads as having no content (#1569).
func TestGetMedia_AncestryDeclaredDetails(t *testing.T) {
	server := setupTestServer()
	sample, err := os.ReadFile("../../testdata/gedcom-5.5/ancestry-media-sample.ged")
	if err != nil {
		t.Fatal(err)
	}
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, _ := writer.CreateFormFile("file", "ancestry.ged")
	_, _ = part.Write(sample)
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/gedcom/import", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	server.Echo().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d: %s", rec.Code, rec.Body.String())
	}

	people := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/search?q=Harriet", ""))["items"].([]any)
	if len(people) != 1 {
		t.Fatalf("search found %d people, want 1", len(people))
	}
	items := decodeJSON(t, do(t, server, http.MethodGet, "/api/v1/persons/"+people[0].(map[string]any)["id"].(string)+"/media", ""))["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("person has %d media items, want 1", len(items))
	}
	rec = do(t, server, http.MethodGet, "/api/v1/media/"+items[0].(map[string]any)["id"].(string), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET media status = %d: %s", rec.Code, rec.Body.String())
	}
	media := decodeJSON(t, rec)

	// The ID has no page of its own, so its link has no url.
	wantIDs := []any{map[string]any{
		"value": "11111111-2222-4333-8444-555555555501", "type": "https://www.ancestry.com/oid", "label": "Ancestry",
	}}
	if !reflect.DeepEqual(media["external_ids"], wantIDs) {
		t.Errorf("external_ids = %v, want %v", media["external_ids"], wantIDs)
	}
	files, _ := media["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("files = %v, want one", media["files"])
	}
	for field, want := range map[string]any{"declared_size": 423904.0, "declared_width": 1242.0, "declared_height": 2208.0} {
		if got := files[0].(map[string]any)[field]; got != want {
			t.Errorf("files[0].%s = %v, want %v", field, got, want)
		}
	}
	if date, _ := media["date"].(map[string]any); date["raw"] != "22 Jun 2018" || date["year"] != 2018.0 {
		t.Errorf("date = %v, want 22 Jun 2018", media["date"])
	}
	if media["file_size"] != 0.0 || media["has_content"] != false {
		t.Errorf("file_size = %v, has_content = %v, want no content", media["file_size"], media["has_content"])
	}
	if media["media_type"] != "photo" {
		t.Errorf("media_type = %v, want photo", media["media_type"])
	}
}
