package media

import "testing"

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
			if got := DetectMimeType(tt.data); got != tt.want {
				t.Errorf("DetectMimeType = %q, want %q", got, tt.want)
			}
		})
	}
}
