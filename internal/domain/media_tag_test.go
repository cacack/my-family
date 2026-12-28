package domain

import (
	"math"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestMediaTag_Validate(t *testing.T) {
	media, person, empty := uuid.New(), uuid.New(), uuid.Nil
	zero, one, huge := 0, 1, MaxMediaTagPixel+1
	tests := []struct {
		name    string
		tag     *MediaTag
		wantErr string // "" for valid; else a substring of the error
	}{
		{"person and box", NewMediaTag(media, &person, 0, 0, &one, &one), ""},
		{"unknown face to the edges", NewMediaTag(media, nil, 10, 20, nil, nil), ""},
		{"only a width", NewMediaTag(media, nil, 0, 0, &one, nil), ""},
		{"no photo", NewMediaTag(uuid.Nil, nil, 0, 0, nil, nil), "media_id"},
		{"empty person", NewMediaTag(media, &empty, 0, 0, nil, nil), "person_id"},
		{"negative left", NewMediaTag(media, nil, -1, 0, nil, nil), "left"},
		{"negative top", NewMediaTag(media, nil, 0, -1, nil, nil), "top"},
		{"zero width", NewMediaTag(media, nil, 0, 0, &zero, nil), "width"},
		{"zero height", NewMediaTag(media, nil, 0, 0, nil, &zero), "height"},
		{"left too large", NewMediaTag(media, nil, MaxMediaTagPixel+1, 0, nil, nil), "left"},
		{"top too large", NewMediaTag(media, nil, 0, MaxMediaTagPixel+1, nil, nil), "top"},
		{"width too large", NewMediaTag(media, nil, 0, 0, &huge, nil), "width"},
		{"height too large", NewMediaTag(media, nil, 0, 0, nil, &huge), "height"},
		{"largest box", NewMediaTag(media, nil, MaxMediaTagPixel, MaxMediaTagPixel, nil, nil), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.tag.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Validate() = %v, want an error naming %s", err, tt.wantErr)
			}
		})
	}
}

func TestNewMediaTag(t *testing.T) {
	media := uuid.New()
	tag := NewMediaTag(media, nil, 1, 2, nil, nil)
	if tag.ID == uuid.Nil || tag.MediaID != media || tag.Left != 1 || tag.Top != 2 || tag.Version != 1 {
		t.Errorf("NewMediaTag = %+v", tag)
	}
}

func TestMediaTag_FitsImage(t *testing.T) {
	media := uuid.New()
	four, five, maxInt := 4, 5, math.MaxInt
	tests := []struct {
		name    string
		tag     *MediaTag
		wantErr string
	}{
		{"inside", NewMediaTag(media, nil, 4, 4, &four, &four), ""},
		{"to the edges", NewMediaTag(media, nil, 7, 7, nil, nil), ""},
		{"left past the width", NewMediaTag(media, nil, 8, 0, nil, nil), "left"},
		{"top past the height", NewMediaTag(media, nil, 0, 8, nil, nil), "top"},
		{"ends past the right edge", NewMediaTag(media, nil, 4, 0, &five, nil), "width"},
		{"ends past the bottom edge", NewMediaTag(media, nil, 0, 4, nil, &five), "height"},
		{"width that would overflow", NewMediaTag(media, nil, 1, 0, &maxInt, nil), "width"},
		{"height that would overflow", NewMediaTag(media, nil, 0, 1, nil, &maxInt), "height"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.tag.FitsImage(8, 8)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("FitsImage() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("FitsImage() = %v, want an error naming %s", err, tt.wantErr)
			}
		})
	}
}

func TestIsImage(t *testing.T) {
	tests := []struct {
		mimeType, path string
		want           bool
	}{
		{"image/jpeg", "", true},
		{"IMAGE/PNG", "scan.pdf", true},
		{"jpg", "", true},
		{"TIFF", "", true},
		{"application/pdf", "photo.jpg", false},
		{"pdf", "", false},
		{"", "photos/Reunion.JPG", true},
		{"", `C:\photos\scan.webp`, true},
		{"", "letter.pdf", false},
		{"", "", false},
	}
	for _, tt := range tests {
		if got := IsImage(tt.mimeType, tt.path); got != tt.want {
			t.Errorf("IsImage(%q, %q) = %v, want %v", tt.mimeType, tt.path, got, tt.want)
		}
	}
}

func TestMayBeImage(t *testing.T) {
	tests := []struct {
		mimeType, path string
		want           bool
	}{
		{"image/jpeg", "", true},
		{"jpg", "", true},
		{"", "photos/reunion.jpg", true},
		{"photo", "photos/reunion.jpg", true},
		{"Photo", "photos/reunion", true},
		{"jfif", "photos/reunion.jfif", true},
		{"", "photos/reunion.jfif", true},
		{"application/octet-stream", "photos/reunion.jfif", true},
		{"photo", "", false},
		{"", "", false},
		{"pdf", "photos/reunion.jpg", false},
		{".PDF", "photos/reunion", false},
		{"application/pdf", "photos/reunion.jpg", false},
		{"audio/mpeg", "photos/reunion.jfif", false},
		{"mp3", "reunion", false},
		{"ole", "scans/will", false},
		{"photo", "scans/letter.pdf", false},
		{"", `C:\scans\letter.PDF`, false},
		{"application/octet-stream", "clips/reunion.mp4", false},
	}
	for _, tt := range tests {
		if got := MayBeImage(tt.mimeType, tt.path); got != tt.want {
			t.Errorf("MayBeImage(%q, %q) = %v, want %v", tt.mimeType, tt.path, got, tt.want)
		}
	}
}

func TestMediaTagEvents(t *testing.T) {
	person, width := uuid.New(), 3
	tag := NewMediaTag(uuid.New(), &person, 1, 2, &width, nil)

	created := NewMediaTagCreated(tag)
	if created.EventType() != "MediaTagCreated" || created.AggregateID() != tag.ID || created.MediaID != tag.MediaID ||
		created.PersonID != &person || created.Left != 1 || created.Top != 2 || created.Width != &width || created.Height != nil {
		t.Errorf("NewMediaTagCreated = %+v", created)
	}
	updated := NewMediaTagUpdated(tag.ID, map[string]any{"left": 4})
	if updated.EventType() != "MediaTagUpdated" || updated.AggregateID() != tag.ID || updated.Changes["left"] != 4 {
		t.Errorf("NewMediaTagUpdated = %+v", updated)
	}
	deleted := NewMediaTagDeleted(tag.ID, "wrong face")
	if deleted.EventType() != "MediaTagDeleted" || deleted.AggregateID() != tag.ID || deleted.Reason != "wrong face" {
		t.Errorf("NewMediaTagDeleted = %+v", deleted)
	}
}

func TestMediaTag_SameAs(t *testing.T) {
	ann, bob := uuid.New(), uuid.New()
	w := 10
	tests := []struct {
		name string
		a, b MediaTag
		want bool
	}{
		{"same person, other box", MediaTag{PersonID: &ann, Left: 1}, MediaTag{PersonID: &ann, Left: 9}, true},
		{"other person", MediaTag{PersonID: &ann}, MediaTag{PersonID: &bob}, false},
		{"person and unknown face", MediaTag{PersonID: &ann}, MediaTag{}, false},
		{"unknown faces, same box", MediaTag{Left: 1, Top: 2, Width: &w}, MediaTag{Left: 1, Top: 2, Width: &w}, true},
		{"unknown faces, other box", MediaTag{Left: 1, Top: 2, Width: &w}, MediaTag{Left: 1, Top: 2}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.a.SameAs(tt.b); got != tt.want {
				t.Errorf("SameAs = %v, want %v", got, tt.want)
			}
		})
	}
}
