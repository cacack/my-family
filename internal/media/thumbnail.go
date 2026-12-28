// Package media provides media processing utilities for the genealogy application.
package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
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

// generating holds one element per thumbnail GenerateThumbnail is making.
var generating = make(chan struct{}, MaxGenerating)

// GenerateThumbnail creates a thumbnail from image data, turned upright by its
// EXIF or TIFF Orientation as the photo is displayed. Returns nil if the input
// is not a supported image format, or is over a limit (see MaxImagePixels). It
// waits while MaxGenerating others are being made.
func GenerateThumbnail(data []byte, opts ThumbnailOptions) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}
	generating <- struct{}{}
	defer func() { <-generating }()

	if isTIFF(data) {
		return makeThumbnail(opts, func() (picture, error) {
			return decodeTIFF(bytes.NewReader(data), int64(len(data)), opts)
		})
	}
	return makeThumbnail(opts, func() (picture, error) { return decodeImage(data) })
}

// GenerateThumbnailFromFile is GenerateThumbnail for the file r of size bytes.
// It reads a large TIFF piece by piece and any other file whole. It does not
// wait for its turn: r may stall, which must not hold up uploads, so the caller
// limits how many it makes at once. An error of r gives no thumbnail and no
// error, so a caller that must know of it watches r.
func GenerateThumbnailFromFile(r io.ReaderAt, size int64, opts ThumbnailOptions) ([]byte, error) {
	return makeThumbnail(opts, func() (picture, error) {
		var head [4]byte
		if err := readFullAt(r, head[:], 0); err != nil {
			return picture{}, err
		}
		if isTIFF(head[:]) {
			return decodeTIFF(r, size, opts)
		}
		if size > MaxThumbnailFileSize {
			return picture{}, errFileTooLarge
		}
		data := make([]byte, size)
		if err := readFullAt(r, data, 0); err != nil {
			return picture{}, err
		}
		return decodeImage(data)
	})
}

// makeThumbnail makes the thumbnail of the picture decode returns, or none when
// that fails.
func makeThumbnail(opts ThumbnailOptions, decode func() (picture, error)) ([]byte, error) {
	p, err := decode()
	if err != nil {
		// Not a valid image - return nil without error
		return nil, nil
	}

	// Fit the stored image to the limits as they fall on it before it is
	// turned upright, so the turn copies only the thumbnail's pixels.
	maxW, maxH := opts.MaxWidth, opts.MaxHeight
	if swapsSides(p.orientation) {
		maxW, maxH = maxH, maxW
	}
	img := p.img
	if p.width > maxW || p.height > maxH {
		// Resize with aspect ratio preserved using CatmullRom resampling
		img = fitImage(img, p.width, p.height, maxW, maxH)
	}
	result, err := encodeImage(orient(img, p.orientation), opts)
	if err != nil {
		return nil, fmt.Errorf("encode thumbnail: %w", err)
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

// fitImage resizes img, the picture of width x height pixels or a reduced copy
// of it, to fit within maxWidth x maxHeight while preserving the picture's aspect ratio.
// Uses CatmullRom interpolation for high-quality results. That takes memory for
// each row and column of img, so a sliver longer than maxScaledSide, whose
// thumbnail is a line, is first thinned out to that.
func fitImage(img image.Image, width, height, maxWidth, maxHeight int) *image.RGBA {
	// Calculate scale factor to fit within maxWidth × maxHeight
	scale := min(float64(maxWidth)/float64(width), float64(maxHeight)/float64(height))
	newW := max(1, int(float64(width)*scale))
	newH := max(1, int(float64(height)*scale))

	if size := img.Bounds().Size(); max(size.X, size.Y) > maxScaledSide {
		thin := image.NewRGBA(image.Rect(0, 0, min(size.X, thinnedSide), min(size.Y, thinnedSide)))
		draw.NearestNeighbor.Scale(thin, thin.Rect, img, img.Bounds(), draw.Src, nil)
		img = thin
	}
	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
	return dst
}

// The limits below keep making one thumbnail under MaxThumbnailMemory, whatever
// a file's header declares (#2251). The most is taken by a 50-megapixel PNG of
// 16 bits a sample: its pixels take 400 MB, the file up to 105 MB and scaling
// it 70 MB. A JPEG or TIFF large enough to need that is read reduced, in a
// fraction of it. ADR-020 §7 has the measurements.
const (
	// MaxThumbnailMemory is the most memory, in bytes, making one thumbnail
	// takes, the file included.
	MaxThumbnailMemory = 600_000_000
	// MaxGenerating is how many thumbnails GenerateThumbnail makes at once.
	MaxGenerating = 2

	// MaxImagePixels caps the width × height of an image a thumbnail is made
	// of. A larger image is still stored and downloadable, just without a
	// thumbnail.
	MaxImagePixels = 250_000_000
	// MaxDecodePixels is the lower cap of an image that is decoded whole: a
	// PNG, a GIF, or a TIFF of one byte a pixel, such as a palette's, in a form
	// tiffPieces does not read. Decoders
	// allocate the whole raster from the header before reading pixels, so a
	// small, highly compressed file could otherwise demand gigabytes.
	MaxDecodePixels = 50_000_000
	// maxWholeJPEG is the most pixels a JPEG is decoded whole at. image/jpeg
	// takes up to 24 bytes a pixel, for a progressive CMYK file.
	maxWholeJPEG = 16_000_000
	// maxWholeTIFF is the most pixels a TIFF that can be read in pieces is
	// decoded whole at. x/image/tiff takes 8 bytes a pixel, and several times
	// that for a compressed strip. It is also the cap of a TIFF of more than
	// one byte a pixel that cannot be read in pieces: a larger one gets no
	// thumbnail.
	maxWholeTIFF = 8_000_000
	// maxScaledSide is the longest side scaled as it is; the longest a JPEG
	// can have. A longer one is thinned out to thinnedSide.
	maxScaledSide = 1<<16 - 1
	thinnedSide   = 1 << 12

	// MaxThumbnailFileSize is the largest file, in bytes, a thumbnail is made
	// from when that holds the whole file in memory. A TIFF read in pieces may
	// be larger.
	MaxThumbnailFileSize = 100 << 20
)

var errFileTooLarge = fmt.Errorf("file is over the %d-byte limit", MaxThumbnailFileSize)

// picture is a decoded image, or a reduced copy of it.
type picture struct {
	img           image.Image
	width, height int // of the image as stored, not of a reduced copy
	orientation   int
}

// decodeImage decodes image data other than a TIFF, a large JPEG at an eighth
// of its size. It refuses an image whose header declares more pixels than the
// limit for its format before any raster is allocated.
func decodeImage(data []byte) (picture, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return picture{}, fmt.Errorf("decode image config: %w", err)
	}
	if limit := pixelLimit(format, data); pixels(cfg) > limit {
		return picture{}, fmt.Errorf("image is %dx%d, over the %d-pixel decode limit", cfg.Width, cfg.Height, limit)
	}
	p := picture{width: cfg.Width, height: cfg.Height, orientation: orientation(data)}
	if format == "jpeg" && pixels(cfg) > maxWholeJPEG {
		p.img, err = decodeReducedJPEG(data)
	} else {
		p.img, _, err = image.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return picture{}, fmt.Errorf("decode image: %w", err)
	}
	if format == "gif" { // Its first frame, which may not fill the screen the header gives.
		p.width, p.height = p.img.Bounds().Dx(), p.img.Bounds().Dy()
	}
	return p, nil
}

// pixels returns the width × height of cfg, or more than any limit when a
// side is not positive.
func pixels(cfg image.Config) int64 {
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return math.MaxInt64
	}
	if int64(cfg.Width) > math.MaxInt64/int64(cfg.Height) {
		return math.MaxInt64
	}
	return int64(cfg.Width) * int64(cfg.Height)
}

// pngHeaderLen is the length of a PNG up to the end of its header's fields.
const pngHeaderLen = 29

// pixelLimit returns the most pixels an image other than a TIFF may have, by
// its format and the first pngHeaderLen bytes of the file.
func pixelLimit(format string, head []byte) int64 {
	switch {
	case format == "jpeg":
		return MaxImagePixels
	case format == "png" && len(head) >= pngHeaderLen && head[24] == 16 && head[28] != 0:
		// 16 bits a sample and interlaced: image/png holds each pass beside
		// the whole.
		return MaxDecodePixels / 2
	default:
		return MaxDecodePixels
	}
}

func isTIFF(data []byte) bool {
	return bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*"))
}

// decodeTIFF decodes the TIFF r of size bytes, a large one reduced.
func decodeTIFF(r io.ReaderAt, size int64, opts ThumbnailOptions) (picture, error) {
	pieces, cfg, err := planTIFF(r, size)
	if err != nil {
		return picture{}, err
	}
	dir, err := readTIFFDirectory(r, size)
	if err != nil {
		return picture{}, err
	}
	p := picture{width: cfg.Width, height: cfg.Height, orientation: dir.orientation()}
	if pieces != nil {
		// Twice the thumbnail's size leaves the scaling enough to work with.
		p.img, err = pieces.reduce(2 * max(opts.MaxWidth, opts.MaxHeight, 1))
	} else {
		p.img, err = tiff.Decode(io.NewSectionReader(r, 0, size))
	}
	if err != nil {
		return picture{}, fmt.Errorf("decode image: %w", err)
	}
	return p, nil
}

// planTIFF reads the header of a TIFF and decides how it is decoded: in the
// pieces returned, or whole when that is nil. It returns an error when it is
// over the limits for that.
func planTIFF(r io.ReaderAt, size int64) (*tiffPieces, image.Config, error) {
	// A TIFF's directory may be at its end. image.DecodeConfig hides that a
	// file can seek, and so would read all of it into memory.
	cfg, err := tiff.DecodeConfig(io.NewSectionReader(r, 0, size))
	if err != nil {
		return nil, cfg, fmt.Errorf("decode image config: %w", err)
	}
	n := pixels(cfg)
	if n > MaxImagePixels {
		return nil, cfg, fmt.Errorf("image is %dx%d, over the %d-pixel limit", cfg.Width, cfg.Height, MaxImagePixels)
	}
	limit := int64(MaxDecodePixels)
	if dir, err := readTIFFDirectory(r, size); err != nil {
		return nil, cfg, err
	} else if pieces, err := openTIFFPieces(dir); err == nil {
		if n > maxWholeTIFF || size > MaxThumbnailFileSize {
			return pieces, cfg, nil
		}
	} else if !errors.Is(err, errTIFFForm) {
		return nil, cfg, err
	} else if !oneByteAPixel(cfg.ColorModel) {
		limit = maxWholeTIFF
	}
	if n > limit {
		return nil, cfg, fmt.Errorf("image is %dx%d, over the %d-pixel decode limit", cfg.Width, cfg.Height, limit)
	}
	if size > MaxThumbnailFileSize {
		return nil, cfg, errFileTooLarge
	}
	return nil, cfg, nil
}

// oneByteAPixel reports whether an image of the color model m is decoded to one
// byte a pixel.
func oneByteAPixel(m color.Model) bool {
	_, palette := m.(color.Palette)
	return palette || m == color.GrayModel
}

// CanThumbnail reports whether a thumbnail is to be tried of the file r of size
// bytes and type mimeType: an image GenerateThumbnailFromFile reads, within its
// limits. It reads only the header, never the whole file, so the image data may
// still turn out to be damaged.
func CanThumbnail(r io.ReaderAt, size int64, mimeType string) bool {
	if !IsImageMimeType(mimeType) {
		return false
	}
	if mimeType == "image/tiff" {
		_, _, err := planTIFF(r, size)
		return err == nil
	}
	if size > MaxThumbnailFileSize {
		return false
	}
	cfg, format, err := image.DecodeConfig(io.NewSectionReader(r, 0, size))
	if err != nil {
		return false
	}
	head := make([]byte, min(size, pngHeaderLen))
	if err := readFullAt(r, head, 0); err != nil {
		return false
	}
	return pixels(cfg) <= pixelLimit(format, head)
}

// ImageSize returns the pixel width and height of image data in a format
// this package decodes (JPEG, PNG, GIF, TIFF), reading only its header, as the
// photo is displayed: sides swapped when its EXIF or TIFF Orientation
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
