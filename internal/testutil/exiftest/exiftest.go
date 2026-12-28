// Package exiftest builds JPEGs and PNGs with an EXIF Orientation for tests.
package exiftest

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// JPEG returns a JPEG of w x h stored pixels, its left half dark and its right
// half light, with the EXIF Orientation o, or with no EXIF when o is 0.
func JPEG(t testing.TB, w, h, o int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, halves(w, h), nil); err != nil {
		t.Fatal(err)
	}
	if o == 0 {
		return buf.Bytes()
	}
	return WithOrientation(buf.Bytes(), o, binary.BigEndian)
}

// PNG is JPEG for a PNG, its orientation in an eXIf chunk before the image data.
func PNG(t testing.TB, w, h, o int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, halves(w, h)); err != nil {
		t.Fatal(err)
	}
	if o == 0 {
		return buf.Bytes()
	}
	return InsertPNGChunks(buf.Bytes(), PNGChunk("eXIf", TIFF(o, binary.BigEndian)))
}

// halves returns a w x h image, its left half dark and its right half light.
func halves(w, h int) image.Image {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := w / 2; x < w; x++ {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	return img
}

// PNGChunk returns a PNG chunk of the 4-letter type typ.
func PNGChunk(typ string, data []byte) []byte {
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(data))) // #nosec G115 -- a few bytes a test names
	chunk = append(append(chunk, typ...), data...)
	return binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
}

// InsertPNGChunks returns PNG data with chunks right after its header chunk.
func InsertPNGChunks(pngData []byte, chunks ...[]byte) []byte {
	const headerEnd = 8 + 25 // The signature and IHDR.
	out := append([]byte{}, pngData[:headerEnd]...)
	for _, chunk := range chunks {
		out = append(out, chunk...)
	}
	return append(out, pngData[headerEnd:]...)
}

// WithOrientation returns JPEG data with an EXIF segment naming orientation
// o, written in the given byte order, right after the start marker.
func WithOrientation(jpegData []byte, o int, order binary.ByteOrder) []byte {
	payload := append([]byte("Exif\x00\x00"), TIFF(o, order)...)
	segment := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(segment[2:], uint16(len(payload)+2)) // #nosec G115 -- 34 bytes
	segment = append(segment, payload...)
	out := append([]byte{}, jpegData[:2]...)
	out = append(out, segment...)
	return append(out, jpegData[2:]...)
}

// TIFF returns the TIFF structure EXIF data holds, naming only orientation o,
// written in the given byte order.
func TIFF(o int, order binary.ByteOrder) []byte {
	tiff := make([]byte, 26)
	if order == binary.LittleEndian {
		copy(tiff, "II")
	} else {
		copy(tiff, "MM")
	}
	order.PutUint16(tiff[2:], 42)
	order.PutUint32(tiff[4:], 8)          // IFD0 right after the header.
	order.PutUint16(tiff[8:], 1)          // One entry.
	order.PutUint16(tiff[10:], 0x0112)    // Orientation,
	order.PutUint16(tiff[12:], 3)         // a SHORT,
	order.PutUint32(tiff[14:], 1)         // one of them,
	order.PutUint16(tiff[18:], uint16(o)) // #nosec G115 -- an orientation a test names
	return tiff
}
