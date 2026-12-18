package domain

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestNewMedia(t *testing.T) {
	entityID := uuid.New()
	m := NewMedia("Test Photo", "person", entityID)

	if m.ID == uuid.Nil {
		t.Error("Expected non-nil UUID")
	}
	if m.Title != "Test Photo" {
		t.Errorf("Title = %v, want Test Photo", m.Title)
	}
	if m.EntityType != "person" {
		t.Errorf("EntityType = %v, want person", m.EntityType)
	}
	if m.EntityID != entityID {
		t.Errorf("EntityID = %v, want %v", m.EntityID, entityID)
	}
	if m.Version != 1 {
		t.Errorf("Version = %v, want 1", m.Version)
	}
}

func TestMedia_Validate(t *testing.T) {
	entityID := uuid.New()

	tests := []struct {
		name    string
		media   *Media
		wantErr bool
		errMsg  string
	}{
		{
			name:    "valid media",
			media:   NewMedia("Test Photo", "person", entityID),
			wantErr: false,
		},
		{
			name:    "valid media with family entity type",
			media:   NewMedia("Family Photo", "family", entityID),
			wantErr: false,
		},
		{
			name:    "valid media with source entity type",
			media:   NewMedia("Document", "source", entityID),
			wantErr: false,
		},
		{
			name:    "valid media under an event",
			media:   &Media{ID: uuid.New(), Title: "T", EntityType: "person", EntityID: entityID, FactType: FactPersonBirth, FactID: &entityID},
			wantErr: false,
		},
		{
			name: "valid more places",
			media: &Media{ID: uuid.New(), Title: "T", EntityType: "person", EntityID: entityID,
				MorePlaces: []MediaPlace{{FactType: FactPersonBirth, FactID: &entityID}, {CitationID: &entityID}}},
			wantErr: false,
		},
		{
			name: "more place with fact id but no fact type",
			media: &Media{ID: uuid.New(), Title: "T", EntityType: "person", EntityID: entityID,
				MorePlaces: []MediaPlace{{FactID: &entityID}}},
			wantErr: true,
			errMsg:  "fact_type and fact_id must be set together",
		},
		{
			name: "more place under an event and a citation",
			media: &Media{ID: uuid.New(), Title: "T", EntityType: "person", EntityID: entityID,
				MorePlaces: []MediaPlace{{FactType: FactPersonBirth, FactID: &entityID, CitationID: &entityID}}},
			wantErr: true,
			errMsg:  "cannot be set with fact_id",
		},
		{
			name:    "valid media under a citation",
			media:   &Media{ID: uuid.New(), Title: "T", EntityType: "person", EntityID: entityID, CitationID: &entityID},
			wantErr: false,
		},
		{
			name:    "fact id without fact type",
			media:   &Media{ID: uuid.New(), Title: "T", EntityType: "person", EntityID: entityID, FactID: &entityID},
			wantErr: true,
			errMsg:  "fact_id",
		},
		{
			name:    "under an event and a citation",
			media:   &Media{ID: uuid.New(), Title: "T", EntityType: "person", EntityID: entityID, FactType: FactPersonBirth, FactID: &entityID, CitationID: &entityID},
			wantErr: true,
			errMsg:  "citation_id",
		},
		{
			// An imported OBJE may have no title (#1975)
			name:    "empty title",
			media:   &Media{ID: uuid.New(), EntityType: "person", EntityID: entityID},
			wantErr: false,
		},
		{
			name: "title too long",
			media: &Media{
				ID:         uuid.New(),
				Title:      strings.Repeat("a", 501),
				EntityType: "person",
				EntityID:   entityID,
			},
			wantErr: true,
			errMsg:  "title",
		},
		{
			name:    "title of 500 multi-byte characters",
			media:   NewMedia(strings.Repeat("é", 500), "person", entityID),
			wantErr: false,
		},
		{
			name:    "title of 501 multi-byte characters",
			media:   NewMedia(strings.Repeat("é", 501), "person", entityID),
			wantErr: true,
			errMsg:  "title",
		},
		{
			// Each is two UTF-16 code units, so a browser's maxlength would
			// count 1000; the web form counts code points, as here (#1905).
			name:    "title of 500 emoji",
			media:   NewMedia(strings.Repeat("😀", 500), "person", entityID),
			wantErr: false,
		},
		{
			name:    "title of 501 emoji",
			media:   NewMedia(strings.Repeat("😀", 501), "person", entityID),
			wantErr: true,
			errMsg:  "title",
		},
		{
			name: "invalid entity type",
			media: &Media{
				ID:         uuid.New(),
				Title:      "Test",
				EntityType: "invalid",
				EntityID:   entityID,
			},
			wantErr: true,
			errMsg:  "entity_type",
		},
		{
			name: "empty entity ID",
			media: &Media{
				ID:         uuid.New(),
				Title:      "Test",
				EntityType: "person",
				EntityID:   uuid.Nil,
			},
			wantErr: true,
			errMsg:  "entity_id",
		},
		{
			name: "invalid media type",
			media: &Media{
				ID:         uuid.New(),
				Title:      "Test",
				EntityType: "person",
				EntityID:   entityID,
				MediaType:  MediaType("invalid"),
			},
			wantErr: true,
			errMsg:  "media_type",
		},
		{
			name: "file data without file size",
			media: &Media{
				ID:         uuid.New(),
				Title:      "Test",
				EntityType: "person",
				EntityID:   entityID,
				FileData:   []byte{1, 2, 3},
				MimeType:   "image/jpeg",
			},
			wantErr: true,
			errMsg:  "file_size",
		},
		{
			name: "file data without mime type",
			media: &Media{
				ID:         uuid.New(),
				Title:      "Test",
				EntityType: "person",
				EntityID:   entityID,
				FileData:   []byte{1, 2, 3},
				FileSize:   3,
			},
			wantErr: true,
			errMsg:  "mime_type",
		},
		{
			// The size limit is the server's upload setting (#1866): an item
			// stored under a higher limit stays editable.
			name: "file size over the default upload limit",
			media: &Media{
				ID:         uuid.New(),
				Title:      "Test",
				EntityType: "person",
				EntityID:   entityID,
				FileSize:   50 << 20,
			},
		},
		{
			name: "valid with all fields",
			media: func() *Media {
				m := NewMedia("Family Portrait", "person", entityID)
				m.Description = "A family portrait from 1920"
				m.MimeType = "image/jpeg"
				m.MediaType = MediaPhoto
				m.Filename = "portrait.jpg"
				m.FileSize = 1024
				m.FileData = make([]byte, 1024)
				m.GedcomXref = "@M1@"
				return m
			}(),
			wantErr: false,
		},
		{
			name: "valid with crop region",
			media: func() *Media {
				m := NewMedia("Cropped Photo", "person", entityID)
				m.MimeType = "image/jpeg"
				m.FileSize = 100
				m.FileData = make([]byte, 100)
				cropLeft := 10
				cropTop := 20
				cropWidth := 100
				cropHeight := 150
				m.CropLeft = &cropLeft
				m.CropTop = &cropTop
				m.CropWidth = &cropWidth
				m.CropHeight = &cropHeight
				return m
			}(),
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.media.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
				t.Errorf("Validate() error = %v, want error containing %q", err, tt.errMsg)
			}
		})
	}
}

func TestMediaValidationError_Error(t *testing.T) {
	err := MediaValidationError{Field: "title", Message: "cannot be empty"}
	want := "title: cannot be empty"
	if err.Error() != want {
		t.Errorf("Error() = %v, want %v", err.Error(), want)
	}
}

func TestIsValidEntityType(t *testing.T) {
	tests := []struct {
		entityType string
		want       bool
	}{
		{"person", true},
		{"family", true},
		{"source", true},
		{"invalid", false},
		{"", false},
		{"Person", false}, // Case sensitive
	}

	for _, tt := range tests {
		t.Run(tt.entityType, func(t *testing.T) {
			got := isValidEntityType(tt.entityType)
			if got != tt.want {
				t.Errorf("isValidEntityType(%q) = %v, want %v", tt.entityType, got, tt.want)
			}
		})
	}
}

func TestMediaTypeValidation(t *testing.T) {
	entityID := uuid.New()

	// Test all valid media types
	validTypes := []MediaType{MediaPhoto, MediaDocument, MediaAudio, MediaVideo, MediaCertificate}
	for _, mt := range validTypes {
		m := NewMedia("Test", "person", entityID)
		m.MediaType = mt
		if err := m.Validate(); err != nil {
			t.Errorf("MediaType %q should be valid, got error: %v", mt, err)
		}
	}

	// Test empty media type (should be valid as default)
	m := NewMedia("Test", "person", entityID)
	m.MediaType = ""
	if err := m.Validate(); err != nil {
		t.Errorf("Empty MediaType should be valid, got error: %v", err)
	}
}

func TestMarshalFilesToJSON(t *testing.T) {
	tests := []struct {
		name    string
		files   []MediaFile
		wantNil bool
	}{
		{
			name:    "empty files",
			files:   nil,
			wantNil: true,
		},
		{
			name:    "empty slice",
			files:   []MediaFile{},
			wantNil: true,
		},
		{
			name: "single file",
			files: []MediaFile{
				{
					Path:      "/photos/test.jpg",
					Format:    "image/jpeg",
					MediaType: "PHOTO",
					Title:     "Test Photo",
				},
			},
			wantNil: false,
		},
		{
			name: "multiple files with translations",
			files: []MediaFile{
				{
					Path:      "/photos/highres.jpg",
					Format:    "image/jpeg",
					MediaType: "PHOTO",
					Title:     "High Resolution",
					Translations: []MediaTranslation{
						{Path: "/photos/thumbnail.jpg", Format: "image/jpeg"},
					},
				},
				{
					Path:   "/docs/transcript.pdf",
					Format: "application/pdf",
					Title:  "Document",
				},
			},
			wantNil: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := MarshalFilesToJSON(tt.files)
			if err != nil {
				t.Fatalf("MarshalFilesToJSON() error = %v", err)
			}
			if tt.wantNil && data != nil {
				t.Errorf("MarshalFilesToJSON() = %v, want nil", data)
			}
			if !tt.wantNil && data == nil {
				t.Errorf("MarshalFilesToJSON() = nil, want non-nil")
			}
		})
	}
}

func TestUnmarshalFilesFromJSON(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		want    int // number of files expected
		wantErr bool
	}{
		{
			name:    "nil data",
			data:    nil,
			want:    0,
			wantErr: false,
		},
		{
			name:    "empty data",
			data:    []byte{},
			want:    0,
			wantErr: false,
		},
		{
			name:    "valid JSON",
			data:    []byte(`[{"path":"/test.jpg","format":"image/jpeg"}]`),
			want:    1,
			wantErr: false,
		},
		{
			name:    "invalid JSON",
			data:    []byte(`{invalid`),
			want:    0,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files, err := UnmarshalFilesFromJSON(tt.data)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalFilesFromJSON() error = %v, wantErr %v", err, tt.wantErr)
			}
			if len(files) != tt.want {
				t.Errorf("UnmarshalFilesFromJSON() = %d files, want %d", len(files), tt.want)
			}
		})
	}
}

func TestMarshalTranslationsToJSON(t *testing.T) {
	tests := []struct {
		name         string
		translations []string
		wantNil      bool
	}{
		{
			name:         "nil translations",
			translations: nil,
			wantNil:      true,
		},
		{
			name:         "empty slice",
			translations: []string{},
			wantNil:      true,
		},
		{
			name:         "single translation",
			translations: []string{"Translated Title"},
			wantNil:      false,
		},
		{
			name:         "multiple translations",
			translations: []string{"English Title", "German Title", "French Title"},
			wantNil:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := MarshalTranslationsToJSON(tt.translations)
			if err != nil {
				t.Fatalf("MarshalTranslationsToJSON() error = %v", err)
			}
			if tt.wantNil && data != nil {
				t.Errorf("MarshalTranslationsToJSON() = %v, want nil", data)
			}
			if !tt.wantNil && data == nil {
				t.Errorf("MarshalTranslationsToJSON() = nil, want non-nil")
			}
		})
	}
}

func TestUnmarshalTranslationsFromJSON(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		want    int // number of translations expected
		wantErr bool
	}{
		{
			name:    "nil data",
			data:    nil,
			want:    0,
			wantErr: false,
		},
		{
			name:    "empty data",
			data:    []byte{},
			want:    0,
			wantErr: false,
		},
		{
			name:    "valid JSON",
			data:    []byte(`["Title 1","Title 2"]`),
			want:    2,
			wantErr: false,
		},
		{
			name:    "invalid JSON",
			data:    []byte(`{invalid`),
			want:    0,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			translations, err := UnmarshalTranslationsFromJSON(tt.data)
			if (err != nil) != tt.wantErr {
				t.Errorf("UnmarshalTranslationsFromJSON() error = %v, wantErr %v", err, tt.wantErr)
			}
			if len(translations) != tt.want {
				t.Errorf("UnmarshalTranslationsFromJSON() = %d translations, want %d", len(translations), tt.want)
			}
		})
	}
}

func TestFilesRoundTrip(t *testing.T) {
	original := []MediaFile{
		{
			Path:      "/photos/family.jpg",
			Format:    "image/jpeg",
			MediaType: "PHOTO",
			Title:     "Family Photo 1920",
			Translations: []MediaTranslation{
				{Path: "/photos/family_thumb.jpg", Format: "image/jpeg"},
			},
		},
	}

	data, err := MarshalFilesToJSON(original)
	if err != nil {
		t.Fatalf("MarshalFilesToJSON() error = %v", err)
	}

	restored, err := UnmarshalFilesFromJSON(data)
	if err != nil {
		t.Fatalf("UnmarshalFilesFromJSON() error = %v", err)
	}

	if len(restored) != len(original) {
		t.Fatalf("len(restored) = %d, want %d", len(restored), len(original))
	}

	if restored[0].Path != original[0].Path {
		t.Errorf("Path = %q, want %q", restored[0].Path, original[0].Path)
	}
	if restored[0].Format != original[0].Format {
		t.Errorf("Format = %q, want %q", restored[0].Format, original[0].Format)
	}
	if len(restored[0].Translations) != len(original[0].Translations) {
		t.Errorf("Translations count = %d, want %d", len(restored[0].Translations), len(original[0].Translations))
	}
}

func TestMediaWithGedcom7Fields(t *testing.T) {
	entityID := uuid.New()
	m := NewMedia("Test Media", "person", entityID)

	// Set GEDCOM 7.0 enhanced fields
	m.Files = []MediaFile{
		{
			Path:      "/photos/portrait.jpg",
			Format:    "image/jpeg",
			MediaType: "PHOTO",
			Title:     "Portrait",
		},
	}
	m.Format = "image/jpeg"
	m.Translations = []string{"Portrait in German", "Portrait in French"}

	// Validate should pass with the new fields
	if err := m.Validate(); err != nil {
		t.Errorf("Validate() with GEDCOM 7.0 fields failed: %v", err)
	}

	// Check values
	if len(m.Files) != 1 {
		t.Errorf("Files count = %d, want 1", len(m.Files))
	}
	if m.Format != "image/jpeg" {
		t.Errorf("Format = %q, want %q", m.Format, "image/jpeg")
	}
	if len(m.Translations) != 2 {
		t.Errorf("Translations count = %d, want 2", len(m.Translations))
	}
}

func TestMediaPlacesJSON(t *testing.T) {
	if data, err := MarshalPlacesToJSON(nil); data != nil || err != nil {
		t.Errorf("MarshalPlacesToJSON(nil) = %s, %v; want nil", data, err)
	}
	if places, err := UnmarshalPlacesFromJSON(nil); places != nil || err != nil {
		t.Errorf("UnmarshalPlacesFromJSON(nil) = %+v, %v; want nil", places, err)
	}
	if _, err := UnmarshalPlacesFromJSON([]byte("{")); err == nil {
		t.Error("UnmarshalPlacesFromJSON(invalid) returned no error")
	}

	id := uuid.New()
	places := []MediaPlace{{FactType: FactPersonBirth, FactID: &id}, {CitationID: &id}}
	data, err := MarshalPlacesToJSON(places)
	if err != nil {
		t.Fatalf("MarshalPlacesToJSON: %v", err)
	}
	got, err := UnmarshalPlacesFromJSON(data)
	if err != nil || len(got) != 2 || !got[0].Equal(places[0]) || !got[1].Equal(places[1]) || got[0].Equal(got[1]) {
		t.Errorf("round trip = %+v, %v; want %+v", got, err, places)
	}
}

func TestWithPlaces(t *testing.T) {
	birth, census := uuid.New(), uuid.New()
	places := []MediaPlace{{FactType: FactPersonBirth, FactID: &birth}}
	got, added := WithPlaces(places, []MediaPlace{{FactType: FactPersonBirth, FactID: &birth}})
	if added || len(got) != 1 {
		t.Errorf("WithPlaces of a place it has = %+v, %v; want unchanged", got, added)
	}
	got, added = WithPlaces(places, []MediaPlace{{}, {FactType: FactPersonCensus, FactID: &census}, {}})
	if !added || len(got) != 3 || !got[1].Equal(MediaPlace{}) || !got[2].Equal(MediaPlace{FactType: FactPersonCensus, FactID: &census}) {
		t.Errorf("WithPlaces = %+v, %v; want the record and the census added once each", got, added)
	}
}
