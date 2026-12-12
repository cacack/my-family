package command

import "testing"

// TestInspectMediaContent_DetectsEveryAllowedType feeds a header of each type
// on the allow list through inspectMediaContent, so none is unreachable by
// detection (#1867).
func TestInspectMediaContent_DetectsEveryAllowedType(t *testing.T) {
	headers := map[string][]byte{
		"image/jpeg":      {0xFF, 0xD8, 0xFF, 0xE0},
		"image/png":       []byte("\x89PNG\r\n\x1a\n"),
		"image/gif":       []byte("GIF89a"),
		"image/webp":      []byte("RIFF\x00\x00\x00\x00WEBPVP"),
		"application/pdf": []byte("%PDF-1.7\n"),
		"image/tiff":      []byte("II*\x00\x08\x00\x00\x00"),
	}
	for mimeType := range allowedMimeTypes {
		header, ok := headers[mimeType]
		if !ok {
			t.Errorf("allowed type %s has no header in this test", mimeType)
			continue
		}
		got, _, err := inspectMediaContent(header)
		if err != nil || got != mimeType {
			t.Errorf("inspectMediaContent(%s header) = %q, %v; want %q", mimeType, got, err, mimeType)
		}
	}
}

func TestDetectMimeType_TIFF(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want string
	}{
		{"little-endian", []byte("II*\x00\x08\x00\x00\x00"), "image/tiff"},
		{"big-endian", []byte("MM\x00*\x00\x00\x00\x08"), "image/tiff"},
		{"wrong byte order marker", []byte("IM*\x00\x08\x00\x00\x00"), "application/octet-stream"},
		{"wrong magic number", []byte("II\x00*\x08\x00\x00\x00"), "application/octet-stream"},
		{"text", []byte("not a tiff"), "text/plain; charset=utf-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := detectMimeType(tt.data); got != tt.want {
				t.Errorf("detectMimeType = %q, want %q", got, tt.want)
			}
		})
	}
}
