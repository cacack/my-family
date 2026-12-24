package media

import (
	"bytes"
	"net/http"
)

// UploadMimeTypes are the file types an upload accepts. Each is served as the
// type it is; none is one a browser runs.
var UploadMimeTypes = map[string]bool{
	"image/jpeg":      true,
	"image/png":       true,
	"image/gif":       true,
	"image/webp":      true,
	"application/pdf": true,
	"image/tiff":      true,
}

// SniffLen is how much of the start of a file DetectMimeType looks at.
const SniffLen = 512

// DetectMimeType sniffs data's MIME type. http.DetectContentType has no TIFF
// signature, so TIFF's little-endian (II*\0) and big-endian (MM\0*) headers
// are matched here first (#1867).
func DetectMimeType(data []byte) string {
	if bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*")) {
		return "image/tiff"
	}
	return http.DetectContentType(data)
}
