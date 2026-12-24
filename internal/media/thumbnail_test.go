package media

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"golang.org/x/image/tiff"
)

// createTestImage creates a test image of specified dimensions.
func createTestImage(width, height int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	// Fill with a solid color
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{100, 150, 200, 255})
		}
	}
	return img
}

// encodeTestImageJPEG encodes a test image as JPEG.
func encodeTestImageJPEG(img image.Image) []byte {
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	return buf.Bytes()
}

// encodeTestImagePNG encodes a test image as PNG.
func encodeTestImagePNG(img image.Image) []byte {
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// encodeTestImageTIFF encodes a test image as TIFF.
func encodeTestImageTIFF(img image.Image) []byte {
	var buf bytes.Buffer
	_ = tiff.Encode(&buf, img, nil)
	return buf.Bytes()
}

// TestGenerateThumbnail_TIFF makes a JPEG thumbnail of a TIFF scan, which a
// browser cannot show itself (#2038).
// pngHeader returns a PNG signature and IHDR chunk declaring width × height
// 8-bit grayscale pixels, with no image data: enough for DecodeConfig, and
// a full decode would have to allocate the whole raster first.
func pngHeader(width, height uint32) []byte {
	ihdr := make([]byte, 0, 17)
	ihdr = append(ihdr, "IHDR"...)
	ihdr = binary.BigEndian.AppendUint32(ihdr, width)
	ihdr = binary.BigEndian.AppendUint32(ihdr, height)
	ihdr = append(ihdr, 8, 0, 0, 0, 0) // bit depth 8, grayscale, defaults
	out := []byte("\x89PNG\r\n\x1a\n")
	out = binary.BigEndian.AppendUint32(out, 13)
	out = append(out, ihdr...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(ihdr))
}

func TestGenerateThumbnail_OverDecodeLimit(t *testing.T) {
	data := pngHeader(30000, 30000) // 900 megapixels, a few dozen bytes
	if w, h, ok := ImageSize(data); !ok || w != 30000 || h != 30000 {
		t.Fatalf("ImageSize() = %d, %d, %v; want the header's 30000x30000", w, h, ok)
	}
	thumb, err := GenerateThumbnail(data, DefaultThumbnailOptions())
	if err != nil || thumb != nil {
		t.Errorf("GenerateThumbnail() = %d bytes, %v; want no thumbnail and no error", len(thumb), err)
	}
	if _, _, err := decodeImage(data); err == nil || !strings.Contains(err.Error(), "decode limit") {
		t.Errorf("decodeImage() error = %v, want the decode limit refusal", err)
	}
}

func TestGenerateThumbnail_TIFF(t *testing.T) {
	thumb, err := GenerateThumbnail(encodeTestImageTIFF(createTestImage(1200, 600)), DefaultThumbnailOptions())
	if err != nil {
		t.Fatalf("GenerateThumbnail() error = %v", err)
	}
	decoded, format, err := image.Decode(bytes.NewReader(thumb))
	if err != nil || format != "jpeg" {
		t.Fatalf("thumbnail decodes as %q (%v), want jpeg", format, err)
	}
	if b := decoded.Bounds(); b.Dx() != MaxThumbnailSize || b.Dy() != MaxThumbnailSize/2 {
		t.Errorf("thumbnail = %dx%d, want %dx%d", b.Dx(), b.Dy(), MaxThumbnailSize, MaxThumbnailSize/2)
	}
}

func TestDefaultThumbnailOptions(t *testing.T) {
	opts := DefaultThumbnailOptions()

	if opts.MaxWidth != MaxThumbnailSize {
		t.Errorf("MaxWidth = %d, want %d", opts.MaxWidth, MaxThumbnailSize)
	}
	if opts.MaxHeight != MaxThumbnailSize {
		t.Errorf("MaxHeight = %d, want %d", opts.MaxHeight, MaxThumbnailSize)
	}
	if opts.Format != ThumbnailJPEG {
		t.Errorf("Format = %v, want %v", opts.Format, ThumbnailJPEG)
	}
	if opts.Quality != 85 {
		t.Errorf("Quality = %d, want 85", opts.Quality)
	}
}

func TestGenerateThumbnail(t *testing.T) {
	tests := []struct {
		name        string
		imgWidth    int
		imgHeight   int
		opts        ThumbnailOptions
		wantNil     bool
		wantResized bool
	}{
		{
			name:        "large image gets resized",
			imgWidth:    1000,
			imgHeight:   800,
			opts:        DefaultThumbnailOptions(),
			wantNil:     false,
			wantResized: true,
		},
		{
			name:        "small image stays same size",
			imgWidth:    100,
			imgHeight:   100,
			opts:        DefaultThumbnailOptions(),
			wantNil:     false,
			wantResized: false,
		},
		{
			name:        "image at max size stays same",
			imgWidth:    MaxThumbnailSize,
			imgHeight:   MaxThumbnailSize,
			opts:        DefaultThumbnailOptions(),
			wantNil:     false,
			wantResized: false,
		},
		{
			name:        "tall image gets resized",
			imgWidth:    200,
			imgHeight:   1000,
			opts:        DefaultThumbnailOptions(),
			wantNil:     false,
			wantResized: true,
		},
		{
			name:        "wide image gets resized",
			imgWidth:    1000,
			imgHeight:   200,
			opts:        DefaultThumbnailOptions(),
			wantNil:     false,
			wantResized: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			img := createTestImage(tt.imgWidth, tt.imgHeight)
			data := encodeTestImageJPEG(img)

			result, err := GenerateThumbnail(data, tt.opts)
			if err != nil {
				t.Fatalf("GenerateThumbnail() error = %v", err)
			}

			if tt.wantNil && result != nil {
				t.Errorf("expected nil result, got %d bytes", len(result))
			}
			if !tt.wantNil && result == nil {
				t.Error("expected non-nil result, got nil")
			}

			if result != nil {
				// Decode result to check dimensions
				decoded, _, err := image.Decode(bytes.NewReader(result))
				if err != nil {
					t.Fatalf("failed to decode result: %v", err)
				}

				bounds := decoded.Bounds()
				if tt.wantResized {
					if bounds.Dx() > tt.opts.MaxWidth || bounds.Dy() > tt.opts.MaxHeight {
						t.Errorf("result too large: %dx%d (max %dx%d)",
							bounds.Dx(), bounds.Dy(), tt.opts.MaxWidth, tt.opts.MaxHeight)
					}
				}
			}
		})
	}
}

func TestGenerateThumbnail_EmptyData(t *testing.T) {
	result, err := GenerateThumbnail([]byte{}, DefaultThumbnailOptions())
	if err != nil {
		t.Errorf("GenerateThumbnail() error = %v", err)
	}
	if result != nil {
		t.Errorf("expected nil for empty data, got %d bytes", len(result))
	}
}

func TestGenerateThumbnail_InvalidData(t *testing.T) {
	result, err := GenerateThumbnail([]byte("not an image"), DefaultThumbnailOptions())
	if err != nil {
		t.Errorf("GenerateThumbnail() error = %v", err)
	}
	if result != nil {
		t.Errorf("expected nil for invalid data, got %d bytes", len(result))
	}
}

func TestGenerateThumbnail_PNGFormat(t *testing.T) {
	img := createTestImage(500, 500)
	data := encodeTestImagePNG(img)

	opts := ThumbnailOptions{
		MaxWidth:  200,
		MaxHeight: 200,
		Format:    ThumbnailPNG,
	}

	result, err := GenerateThumbnail(data, opts)
	if err != nil {
		t.Fatalf("GenerateThumbnail() error = %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	// Verify it's a PNG by checking magic bytes
	if !bytes.HasPrefix(result, []byte{0x89, 0x50, 0x4E, 0x47}) {
		t.Error("result does not have PNG magic bytes")
	}
}

func TestGenerateThumbnail_JPEGFormat(t *testing.T) {
	img := createTestImage(500, 500)
	data := encodeTestImageJPEG(img)

	opts := ThumbnailOptions{
		MaxWidth:  200,
		MaxHeight: 200,
		Format:    ThumbnailJPEG,
		Quality:   90,
	}

	result, err := GenerateThumbnail(data, opts)
	if err != nil {
		t.Fatalf("GenerateThumbnail() error = %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	// Verify it's a JPEG by checking magic bytes
	if !bytes.HasPrefix(result, []byte{0xFF, 0xD8, 0xFF}) {
		t.Error("result does not have JPEG magic bytes")
	}
}

func TestGenerateThumbnail_InvalidQuality(t *testing.T) {
	img := createTestImage(500, 500)
	data := encodeTestImageJPEG(img)

	// Quality <= 0 should default to 85
	opts := ThumbnailOptions{
		MaxWidth:  200,
		MaxHeight: 200,
		Format:    ThumbnailJPEG,
		Quality:   0,
	}

	result, err := GenerateThumbnail(data, opts)
	if err != nil {
		t.Fatalf("GenerateThumbnail() error = %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	// Quality > 100 should also default to 85
	opts.Quality = 150
	result, err = GenerateThumbnail(data, opts)
	if err != nil {
		t.Fatalf("GenerateThumbnail() error = %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
}

func TestGenerateThumbnailFromReader(t *testing.T) {
	img := createTestImage(500, 500)
	data := encodeTestImageJPEG(img)
	reader := bytes.NewReader(data)

	result, err := GenerateThumbnailFromReader(reader, DefaultThumbnailOptions())
	if err != nil {
		t.Fatalf("GenerateThumbnailFromReader() error = %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}

	// Verify the thumbnail was generated
	decoded, _, err := image.Decode(bytes.NewReader(result))
	if err != nil {
		t.Fatalf("failed to decode result: %v", err)
	}
	bounds := decoded.Bounds()
	if bounds.Dx() > MaxThumbnailSize || bounds.Dy() > MaxThumbnailSize {
		t.Errorf("result too large: %dx%d", bounds.Dx(), bounds.Dy())
	}
}

func TestIsImageMimeType(t *testing.T) {
	tests := []struct {
		mimeType string
		want     bool
	}{
		{"image/jpeg", true},
		{"image/png", true},
		{"image/gif", true},
		{"image/tiff", true},
		{"IMAGE/JPEG", true}, // Case insensitive
		{"Image/PNG", true},
		{"image/webp", false},
		{"image/svg+xml", false},
		{"application/pdf", false},
		{"text/plain", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.mimeType, func(t *testing.T) {
			got := IsImageMimeType(tt.mimeType)
			if got != tt.want {
				t.Errorf("IsImageMimeType(%q) = %v, want %v", tt.mimeType, got, tt.want)
			}
		})
	}
}

func TestGenerateThumbnail_AspectRatioPreserved(t *testing.T) {
	// Create a wide image (2:1 aspect ratio)
	img := createTestImage(600, 300)
	data := encodeTestImageJPEG(img)

	opts := ThumbnailOptions{
		MaxWidth:  200,
		MaxHeight: 200,
		Format:    ThumbnailJPEG,
		Quality:   85,
	}

	result, err := GenerateThumbnail(data, opts)
	if err != nil {
		t.Fatalf("GenerateThumbnail() error = %v", err)
	}

	decoded, _, err := image.Decode(bytes.NewReader(result))
	if err != nil {
		t.Fatalf("failed to decode result: %v", err)
	}

	bounds := decoded.Bounds()
	// Should fit within bounds with aspect ratio preserved
	if bounds.Dx() > opts.MaxWidth || bounds.Dy() > opts.MaxHeight {
		t.Errorf("result exceeds bounds: %dx%d", bounds.Dx(), bounds.Dy())
	}

	// Aspect ratio should be approximately 2:1
	aspectRatio := float64(bounds.Dx()) / float64(bounds.Dy())
	if aspectRatio < 1.9 || aspectRatio > 2.1 {
		t.Errorf("aspect ratio not preserved: %f (expected ~2.0)", aspectRatio)
	}
}

func TestGenerateThumbnailFromReader_ErrorReading(t *testing.T) {
	// Use a reader that will fail
	reader := &errorReader{}
	_, err := GenerateThumbnailFromReader(reader, DefaultThumbnailOptions())
	if err == nil {
		t.Error("expected error from failing reader")
	}
	if !strings.Contains(err.Error(), "read image data") {
		t.Errorf("error should mention 'read image data', got: %v", err)
	}
}

// errorReader is a Reader that always returns an error.
type errorReader struct{}

func (e *errorReader) Read(p []byte) (n int, err error) {
	return 0, &testError{msg: "simulated read error"}
}

type testError struct {
	msg string
}

func (e *testError) Error() string {
	return e.msg
}

func TestImageSize(t *testing.T) {
	tests := []struct {
		name         string
		data         []byte
		wantW, wantH int
		wantOK       bool
	}{
		{"jpeg", encodeTestImageJPEG(createTestImage(40, 30)), 40, 30, true},
		{"png", encodeTestImagePNG(createTestImage(7, 9)), 7, 9, true},
		{"tiff", encodeTestImageTIFF(createTestImage(11, 5)), 11, 5, true},
		{"not an image", []byte("%PDF-1.4"), 0, 0, false},
		{"empty", nil, 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, h, ok := ImageSize(tt.data)
			if w != tt.wantW || h != tt.wantH || ok != tt.wantOK {
				t.Errorf("ImageSize() = %d, %d, %v; want %d, %d, %v", w, h, ok, tt.wantW, tt.wantH, tt.wantOK)
			}
		})
	}
}

// countingReader counts the bytes read of a file.
type countingReader struct {
	*bytes.Reader
	read int
}

func (r *countingReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.Reader.ReadAt(p, off)
	r.read += n
	return n, err
}

func TestCanThumbnail(t *testing.T) {
	img := createTestImage(1200, 900)
	tiffFile := encodeTestImageTIFF(img) // its directory is at the end
	tests := []struct {
		name     string
		data     []byte
		size     int64 // 0 for that of data
		mimeType string
		want     bool
	}{
		{"JPEG", encodeTestImageJPEG(img), 0, "image/jpeg", true},
		{"PNG", encodeTestImagePNG(img), 0, "image/png", true},
		{"TIFF", tiffFile, 0, "image/tiff", true},
		{"file at the byte limit", encodeTestImageJPEG(img), MaxThumbnailFileSize, "image/jpeg", true},
		{"file over the byte limit", encodeTestImageJPEG(img), MaxThumbnailFileSize + 1, "image/jpeg", false},
		{"over the pixel limit", pngHeader(10_000, 5_001), 0, "image/png", false},
		{"no pixels", []byte("\x89PNG\r\n\x1a\n"), 0, "image/png", false},
		{"not an image", []byte("%PDF-1.7\n"), 0, "application/pdf", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			size := tt.size
			if size == 0 {
				size = int64(len(tt.data))
			}
			r := &countingReader{Reader: bytes.NewReader(tt.data)}
			if got := CanThumbnail(r, size, tt.mimeType); got != tt.want {
				t.Errorf("CanThumbnail = %v, want %v", got, tt.want)
			}
			if r.read > 64<<10 {
				t.Errorf("read %d of %d bytes, want the header only", r.read, len(tt.data))
			}
		})
	}
}
