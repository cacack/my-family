package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
)

// Photos are measured and drawn in their displayed frame: the stored pixels
// turned by the JPEG's EXIF Orientation, as a browser shows them and reports
// in naturalWidth and naturalHeight (ADR-015 §1). These helpers read the
// orientation and apply it.

// orientationTag is the EXIF Orientation tag in a JPEG's TIFF IFD0.
const orientationTag = 0x0112

// orientation returns the EXIF Orientation (1 to 8) of JPEG data, or 1 (as
// stored) when it has none or is not a JPEG. It reads the markers before the
// image data and nothing else.
func orientation(data []byte) int {
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		switch {
		case marker == 0xFF: // Fill byte before a marker.
			i++
			continue
		case marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7): // No length.
			i += 2
			continue
		case marker == 0xDA || marker == 0xD9: // Image data or end: no EXIF past here.
			return 1
		}
		length := int(binary.BigEndian.Uint16(data[i+2:]))
		end := i + 2 + length
		if length < 2 || end > len(data) {
			return 1
		}
		if segment := data[i+4 : end]; marker == 0xE1 && bytes.HasPrefix(segment, []byte("Exif\x00\x00")) {
			return tiffOrientation(segment[6:])
		}
		i = end
	}
	return 1
}

// tiffOrientation reads the Orientation from a TIFF header's first IFD, or 1.
func tiffOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	ifd := int(order.Uint32(tiff[4:]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return 1
	}
	count := int(order.Uint16(tiff[ifd:]))
	for n := 0; n < count; n++ {
		entry := ifd + 2 + n*12
		if entry+12 > len(tiff) {
			return 1
		}
		if order.Uint16(tiff[entry:]) != orientationTag {
			continue
		}
		const typeShort = 3
		if order.Uint16(tiff[entry+2:]) != typeShort {
			return 1
		}
		if value := int(order.Uint16(tiff[entry+8:])); value >= 1 && value <= 8 {
			return value
		}
		return 1
	}
	return 1
}

// swapsSides reports whether an orientation turns the photo a quarter, so
// its displayed width is its stored height.
func swapsSides(o int) bool {
	return o >= 5 && o <= 8
}

// StoredSideways reports whether data is a JPEG whose EXIF Orientation turns it
// a quarter to display (5 to 8).
func StoredSideways(data []byte) bool {
	return swapsSides(orientation(data))
}

// orient returns img as displayed under EXIF orientation o.
func orient(img image.Image, o int) image.Image {
	if o <= 1 || o > 8 {
		return img
	}
	b := img.Bounds()
	src := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if swapsSides(o) {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for dy := 0; dy < dh; dy++ {
		for dx := 0; dx < dw; dx++ {
			sx, sy := sourcePixel(o, dx, dy, w, h)
			copy(dst.Pix[dst.PixOffset(dx, dy):][:4], src.Pix[src.PixOffset(sx, sy):][:4])
		}
	}
	return dst
}

// sourcePixel maps a displayed pixel to the stored pixel it shows, for a
// stored image of w x h under orientation o (2 to 8).
func sourcePixel(o, dx, dy, w, h int) (sx, sy int) {
	switch o {
	case 2: // Mirrored left to right.
		return w - 1 - dx, dy
	case 3: // Turned half way.
		return w - 1 - dx, h - 1 - dy
	case 4: // Mirrored top to bottom.
		return dx, h - 1 - dy
	case 5: // Transposed.
		return dy, dx
	case 6: // Turned a quarter clockwise to display.
		return dy, h - 1 - dx
	case 7: // Transversed.
		return w - 1 - dy, h - 1 - dx
	default: // 8: turned a quarter counterclockwise to display.
		return w - 1 - dy, dx
	}
}
