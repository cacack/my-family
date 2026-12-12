package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"testing"
)

// withOrientation returns JPEG data with an EXIF segment naming orientation
// o, written in the given byte order, right after the start marker.
func withOrientation(jpegData []byte, o int, order binary.ByteOrder) []byte {
	tiff := make([]byte, 26)
	if order == binary.LittleEndian {
		copy(tiff, "II")
	} else {
		copy(tiff, "MM")
	}
	order.PutUint16(tiff[2:], 42)
	order.PutUint32(tiff[4:], 8)       // IFD0 right after the header.
	order.PutUint16(tiff[8:], 1)       // One entry.
	order.PutUint16(tiff[10:], 0x0112) // Orientation,
	order.PutUint16(tiff[12:], 3)      // a SHORT,
	order.PutUint32(tiff[14:], 1)      // one of them,
	order.PutUint16(tiff[18:], uint16(o))
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segment := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(segment[2:], uint16(len(payload)+2))
	segment = append(segment, payload...)
	out := append([]byte{}, jpegData[:2]...)
	out = append(out, segment...)
	return append(out, jpegData[2:]...)
}

func TestOrientation(t *testing.T) {
	plain := makeJPEG(4, 2)
	tests := []struct {
		name string
		data []byte
		want int
	}{
		{"no EXIF", plain, 1},
		{"PNG", makePNG(4, 2), 1},
		{"empty", nil, 1},
		{"big-endian 6", withOrientation(plain, 6, binary.BigEndian), 6},
		{"little-endian 8", withOrientation(plain, 8, binary.LittleEndian), 8},
		{"3", withOrientation(plain, 3, binary.BigEndian), 3},
		{"out of range", withOrientation(plain, 9, binary.BigEndian), 1},
		{"truncated segment", withOrientation(plain, 6, binary.BigEndian)[:20], 1},
		{"truncated header", []byte{0xFF, 0xD8, 0xFF}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := orientation(tt.data); got != tt.want {
				t.Errorf("orientation() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestTiffOrientation_Malformed(t *testing.T) {
	good := withOrientation(makeJPEG(1, 1), 6, binary.BigEndian)[4+6+2:][:26]
	if got := tiffOrientation(good); got != 6 {
		t.Fatalf("tiffOrientation(good) = %d, want 6", got)
	}
	wrongType := append([]byte{}, good...)
	binary.BigEndian.PutUint16(wrongType[12:], 4) // A LONG, not a SHORT.
	otherTag := append([]byte{}, good...)
	binary.BigEndian.PutUint16(otherTag[10:], 0x0100)
	badOrder := append([]byte{}, good...)
	copy(badOrder, "XX")
	badOffset := append([]byte{}, good...)
	binary.BigEndian.PutUint32(badOffset[4:], 1000)
	tooMany := append([]byte{}, otherTag...)
	binary.BigEndian.PutUint16(tooMany[8:], 5) // The orientation entry is not reached.
	for name, tiff := range map[string][]byte{
		"wrong type": wrongType, "other tag": otherTag, "bad byte order": badOrder,
		"bad IFD offset": badOffset, "entries past the end": tooMany, "short": good[:6],
	} {
		if got := tiffOrientation(tiff); got != 1 {
			t.Errorf("%s: tiffOrientation() = %d, want 1", name, got)
		}
	}
}

func TestImageSize_Orientation(t *testing.T) {
	stored := encodeTestImageJPEG(createTestImage(60, 40))
	for _, tt := range []struct {
		o            int
		wantW, wantH int
	}{{1, 60, 40}, {3, 60, 40}, {5, 40, 60}, {6, 40, 60}, {8, 40, 60}} {
		w, h, ok := ImageSize(withOrientation(stored, tt.o, binary.BigEndian))
		if !ok || w != tt.wantW || h != tt.wantH {
			t.Errorf("orientation %d: ImageSize() = %d, %d, %v; want %d, %d", tt.o, w, h, ok, tt.wantW, tt.wantH)
		}
	}
}

// TestOrient follows the stored top-left (red) and top-right (blue) pixels of
// a 3x2 image to where each orientation displays them.
func TestOrient(t *testing.T) {
	red := color.RGBA{255, 0, 0, 255}
	blue := color.RGBA{0, 0, 255, 255}
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	src.Set(0, 0, red)
	src.Set(2, 0, blue)
	tests := []struct {
		o             int
		w, h          int
		redAt, blueAt image.Point
	}{
		{1, 3, 2, image.Pt(0, 0), image.Pt(2, 0)},
		{2, 3, 2, image.Pt(2, 0), image.Pt(0, 0)},
		{3, 3, 2, image.Pt(2, 1), image.Pt(0, 1)},
		{4, 3, 2, image.Pt(0, 1), image.Pt(2, 1)},
		{5, 2, 3, image.Pt(0, 0), image.Pt(0, 2)},
		{6, 2, 3, image.Pt(1, 0), image.Pt(1, 2)},
		{7, 2, 3, image.Pt(1, 2), image.Pt(1, 0)},
		{8, 2, 3, image.Pt(0, 2), image.Pt(0, 0)},
	}
	for _, tt := range tests {
		got := orient(src, tt.o)
		if b := got.Bounds(); b.Dx() != tt.w || b.Dy() != tt.h {
			t.Errorf("orientation %d: size %dx%d, want %dx%d", tt.o, b.Dx(), b.Dy(), tt.w, tt.h)
			continue
		}
		if c := color.RGBAModel.Convert(got.At(tt.redAt.X, tt.redAt.Y)); c != red {
			t.Errorf("orientation %d: %v at %v, want red", tt.o, c, tt.redAt)
		}
		if c := color.RGBAModel.Convert(got.At(tt.blueAt.X, tt.blueAt.Y)); c != blue {
			t.Errorf("orientation %d: %v at %v, want blue", tt.o, c, tt.blueAt)
		}
	}
}

// TestGenerateThumbnail_Orientation turns a sideways-stored phone portrait
// upright: a red block at the stored right edge lands at the bottom.
func TestGenerateThumbnail_Orientation(t *testing.T) {
	for _, size := range []struct {
		name         string
		w, h         int
		wantW, wantH int
	}{{"resized", 600, 400, 200, 300}, {"already small", 60, 40, 40, 60}} {
		t.Run(size.name, func(t *testing.T) {
			stored := image.NewRGBA(image.Rect(0, 0, size.w, size.h))
			for y := 0; y < size.h; y++ {
				for x := 0; x < size.w; x++ {
					c := color.RGBA{0, 160, 0, 255}
					if x >= size.w*3/4 {
						c = color.RGBA{255, 0, 0, 255}
					}
					stored.Set(x, y, c)
				}
			}
			thumb, err := GenerateThumbnail(withOrientation(encodeTestImageJPEG(stored), 6, binary.BigEndian), DefaultThumbnailOptions())
			if err != nil || thumb == nil {
				t.Fatalf("GenerateThumbnail() = %v, %v", thumb, err)
			}
			img, _, err := image.Decode(bytes.NewReader(thumb))
			if err != nil {
				t.Fatal(err)
			}
			if b := img.Bounds(); b.Dx() != size.wantW || b.Dy() != size.wantH {
				t.Fatalf("thumbnail %dx%d, want %dx%d", b.Dx(), b.Dy(), size.wantW, size.wantH)
			}
			bottom := color.RGBAModel.Convert(img.At(size.wantW/2, size.wantH-2)).(color.RGBA)
			top := color.RGBAModel.Convert(img.At(size.wantW/2, 1)).(color.RGBA)
			if bottom.R < 200 || bottom.G > 80 {
				t.Errorf("bottom = %v, want red", bottom)
			}
			if top.G < 120 || top.R > 80 {
				t.Errorf("top = %v, want green", top)
			}
		})
	}
}
