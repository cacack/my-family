// Package exiftest builds JPEGs with an EXIF Orientation for tests.
package exiftest

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// JPEG returns a JPEG of w x h stored pixels, its left half dark and its right
// half light, with the EXIF Orientation o, or with no EXIF when o is 0.
func JPEG(t testing.TB, w, h, o int) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := w / 2; x < w; x++ {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	if o == 0 {
		return buf.Bytes()
	}
	return WithOrientation(buf.Bytes(), o, binary.BigEndian)
}

// WithOrientation returns JPEG data with an EXIF segment naming orientation
// o, written in the given byte order, right after the start marker.
func WithOrientation(jpegData []byte, o int, order binary.ByteOrder) []byte {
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
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segment := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(segment[2:], uint16(len(payload)+2)) // #nosec G115 -- 34 bytes
	segment = append(segment, payload...)
	out := append([]byte{}, jpegData[:2]...)
	out = append(out, segment...)
	return append(out, jpegData[2:]...)
}
