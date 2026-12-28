// Package media provides media processing utilities for the genealogy application.
package media

import (
	"bytes"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"strings"

	"golang.org/x/image/draw"
	// TIFF scans get thumbnails too (#2038): browsers cannot show the file
	// itself, so the thumbnail is the only picture of it they can show.
	"golang.org/x/image/tiff"
)

// MaxThumbnailSize is the maximum dimension (width or height) for thumbnails.
const MaxThumbnailSize = 300

// ThumbnailFormat is the output format for thumbnails.
type ThumbnailFormat string

const (
	ThumbnailJPEG ThumbnailFormat = "jpeg"
	ThumbnailPNG  ThumbnailFormat = "png"
)

// ThumbnailOptions configures thumbnail generation.
type ThumbnailOptions struct {
	MaxWidth  int
	MaxHeight int
	Format    ThumbnailFormat
	Quality   int // JPEG quality (1-100), ignored for PNG
}

// DefaultThumbnailOptions returns sensible defaults for thumbnail generation.
func DefaultThumbnailOptions() ThumbnailOptions {
	return ThumbnailOptions{
		MaxWidth:  MaxThumbnailSize,
		MaxHeight: MaxThumbnailSize,
		Format:    ThumbnailJPEG,
		Quality:   85,
	}
}

// GenerateThumbnail creates a thumbnail from image data, turned upright by a
// JPEG's or PNG's EXIF Orientation as the photo is displayed. Returns nil if the input
// is not a supported image format.
func GenerateThumbnail(data []byte, opts ThumbnailOptions) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}

	// Decode image
	img, format, err := decodeImage(data)
	if err != nil {
		// Not a valid image - return nil without error
		return nil, nil
	}

	// Fit the stored image to the limits as they fall on it before it is
	// turned upright, so the turn copies only the thumbnail's pixels.
	o := orientation(data)
	maxW, maxH := opts.MaxWidth, opts.MaxHeight
	if swapsSides(o) {
		maxW, maxH = maxH, maxW
	}

	// Skip if already smaller than thumbnail size
	bounds := img.Bounds()
	if bounds.Dx() <= maxW && bounds.Dy() <= maxH {
		// Already small enough - return original in thumbnail format
		return encodeImage(orient(img, o), opts)
	}

	// Resize with aspect ratio preserved using CatmullRom resampling
	thumbnail := orient(fitImage(img, maxW, maxH), o)

	// Encode thumbnail
	result, err := encodeImage(thumbnail, opts)
	if err != nil {
		return nil, fmt.Errorf("encode thumbnail: %w (original format: %s)", err, format)
	}

	return result, nil
}

// GenerateThumbnailFromReader creates a thumbnail from an io.Reader.
func GenerateThumbnailFromReader(r io.Reader, opts ThumbnailOptions) ([]byte, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read image data: %w", err)
	}
	return GenerateThumbnail(data, opts)
}

// IsImageMimeType checks if the MIME type represents an image we can process.
func IsImageMimeType(mimeType string) bool {
	mimeType = strings.ToLower(mimeType)
	switch mimeType {
	case "image/jpeg", "image/png", "image/gif", "image/tiff":
		return true
	default:
		return false
	}
}

// fitImage resizes an image to fit within maxWidth x maxHeight while preserving aspect ratio.
// Uses CatmullRom interpolation for high-quality results.
func fitImage(img image.Image, maxWidth, maxHeight int) *image.RGBA {
	bounds := img.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()

	// Calculate scale factor to fit within maxWidth × maxHeight
	scaleW := float64(maxWidth) / float64(srcW)
	scaleH := float64(maxHeight) / float64(srcH)
	scale := scaleW
	if scaleH < scaleW {
		scale = scaleH
	}

	newW := int(float64(srcW) * scale)
	newH := int(float64(srcH) * scale)

	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, bounds, draw.Src, nil)
	return dst
}

// MaxDecodePixels caps the width × height of an image decoded for a
// thumbnail. Decoders allocate the whole raster from the header before reading
// pixels, so a small, highly compressed file could otherwise demand gigabytes.
// 50 megapixels covers phone photos and most archival scans; a larger image
// is still stored and downloadable, just without a thumbnail.
const MaxDecodePixels = 50_000_000

// decodeImage decodes image data to an image.Image, refusing images whose
// header declares more than MaxDecodePixels before any raster is allocated.
func decodeImage(data []byte) (image.Image, string, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("decode image config: %w", err)
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxDecodePixels {
		return nil, "", fmt.Errorf("image is %dx%d, over the %d-pixel decode limit", cfg.Width, cfg.Height, MaxDecodePixels)
	}
	r := bytes.NewReader(data)
	img, format, err := image.Decode(r)
	if err != nil {
		return nil, "", fmt.Errorf("decode image: %w", err)
	}
	return img, format, nil
}

// MaxThumbnailFileSize is the largest file, in bytes, a thumbnail is made
// from, as making one holds the whole file in memory.
const MaxThumbnailFileSize = 100 << 20

// CanThumbnail reports whether GenerateThumbnail is to be tried on the file r
// of size bytes and type mimeType: an image it reads, within
// MaxThumbnailFileSize and MaxDecodePixels. It reads only the header, never
// the whole file, so the image data may still turn out to be damaged.
func CanThumbnail(r io.ReaderAt, size int64, mimeType string) bool {
	if !IsImageMimeType(mimeType) || size > MaxThumbnailFileSize {
		return false
	}
	file := io.NewSectionReader(r, 0, size)
	var cfg image.Config
	var err error
	if mimeType == "image/tiff" {
		// A TIFF's directory may be at its end. image.DecodeConfig hides that
		// file can seek, and so would read all of it into memory.
		cfg, err = tiff.DecodeConfig(file)
	} else {
		cfg, _, err = image.DecodeConfig(file)
	}
	return err == nil && cfg.Width > 0 && cfg.Height > 0 && int64(cfg.Width)*int64(cfg.Height) <= MaxDecodePixels
}

// ImageSize returns the pixel width and height of image data in a format
// this package decodes (JPEG, PNG, GIF, TIFF), reading only its header, as the
// photo is displayed: sides swapped when a JPEG's or PNG's EXIF Orientation
// turns it a quarter (ADR-015 §1). ok is false for anything else.
func ImageSize(data []byte) (width, height int, ok bool) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, false
	}
	if swapsSides(orientation(data)) {
		return cfg.Height, cfg.Width, true
	}
	return cfg.Width, cfg.Height, true
}

// encodeImage encodes an image.Image to bytes in the specified format.
func encodeImage(img image.Image, opts ThumbnailOptions) ([]byte, error) {
	var buf bytes.Buffer

	switch opts.Format {
	case ThumbnailPNG:
		if err := png.Encode(&buf, img); err != nil {
			return nil, err
		}
	default: // ThumbnailJPEG or any unknown format defaults to JPEG
		quality := opts.Quality
		if quality <= 0 || quality > 100 {
			quality = 85
		}
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
			return nil, err
		}
	}

	return buf.Bytes(), nil
}

// init registers image decoders
func init() {
	// Standard library decoders are auto-registered via blank imports
	// but we need to ensure gif is registered for reading
	_ = gif.Decode
}
