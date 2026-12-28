package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"testing"

	"github.com/cacack/my-family/internal/testutil/exiftest"
)

// withOrientation is exiftest.WithOrientation.
var withOrientation = exiftest.WithOrientation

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

func TestStoredSideways(t *testing.T) {
	for o := 0; o <= 8; o++ {
		if got := StoredSideways(exiftest.JPEG(t, 4, 2, o)); got != (o >= 5) {
			t.Errorf("orientation %d: StoredSideways() = %v", o, got)
		}
	}
	if !StoredSideways(exiftest.PNG(t, 4, 2, 6)) || StoredSideways(makePNG(4, 2)) {
		t.Error("only a PNG with orientation 6 is stored sideways")
	}
}

// TestOrientation_PNG pins what Chromium, Firefox and WebKit do with a PNG's
// eXIf chunks, as measured in #2036.
func TestOrientation_PNG(t *testing.T) {
	plain := makePNG(4, 2)
	exif := func(o int) []byte { return exiftest.PNGChunk("eXIf", exiftest.TIFF(o, binary.BigEndian)) }
	badChecksum := exif(6)
	badChecksum[len(badChecksum)-1] ^= 0xFF
	const trailer = 12 // IEND
	afterImage := append(append([]byte{}, plain[:len(plain)-trailer]...), exif(6)...)
	afterImage = append(afterImage, plain[len(plain)-trailer:]...)
	hugeLength := exif(6)
	binary.BigEndian.PutUint32(hugeLength, 0xFFFFFFFF)

	type test struct {
		name string
		data []byte
		want int
	}
	tests := []test{
		{"little-endian 6", exiftest.InsertPNGChunks(plain, exiftest.PNGChunk("eXIf", exiftest.TIFF(6, binary.LittleEndian))), 6},
		{"out of range", exiftest.InsertPNGChunks(plain, exif(9)), 1},
		{"after another chunk", exiftest.InsertPNGChunks(plain, exiftest.PNGChunk("tEXt", []byte("Comment\x00hi")), exif(6)), 6},
		{"after the image data", afterImage, 1},
		{"wrong checksum", exiftest.InsertPNGChunks(plain, badChecksum), 1},
		{"wrong checksum, then a good one", exiftest.InsertPNGChunks(plain, badChecksum, exif(3)), 3},
		{"two: the first counts", exiftest.InsertPNGChunks(plain, exif(3), exif(6)), 3},
		{"JPEG-style Exif prefix", exiftest.InsertPNGChunks(plain, exiftest.PNGChunk("eXIf", append([]byte("Exif\x00\x00"), exiftest.TIFF(6, binary.BigEndian)...))), 1},
		{"empty chunk", exiftest.InsertPNGChunks(plain, exiftest.PNGChunk("eXIf", nil)), 1},
		{"length past the end", exiftest.InsertPNGChunks(plain, hugeLength), 1},
		{"truncated chunk", exiftest.InsertPNGChunks(plain, exif(6))[:50], 1},
		{"signature only", plain[:8], 1},
	}
	for o := 1; o <= 8; o++ {
		tests = append(tests, test{fmt.Sprintf("big-endian %d", o), exiftest.PNG(t, 4, 2, o), o})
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
		w, h, ok = ImageSize(exiftest.PNG(t, 60, 40, tt.o))
		if !ok || w != tt.wantW || h != tt.wantH {
			t.Errorf("PNG, orientation %d: ImageSize() = %d, %d, %v; want %d, %d", tt.o, w, h, ok, tt.wantW, tt.wantH)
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

// TestGenerateThumbnail_OrientationPNG turns a PNG as it turns a JPEG: under
// orientation 6 the light right half lands at the bottom.
func TestGenerateThumbnail_OrientationPNG(t *testing.T) {
	thumb, err := GenerateThumbnail(exiftest.PNG(t, 600, 400, 6), DefaultThumbnailOptions())
	if err != nil || thumb == nil {
		t.Fatalf("GenerateThumbnail() = %v, %v", thumb, err)
	}
	img, _, err := image.Decode(bytes.NewReader(thumb))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 200 || b.Dy() != 300 {
		t.Fatalf("thumbnail %dx%d, want 200x300", b.Dx(), b.Dy())
	}
	top := color.GrayModel.Convert(img.At(100, 1)).(color.Gray)
	bottom := color.GrayModel.Convert(img.At(100, 298)).(color.Gray)
	if top.Y > 60 || bottom.Y < 200 {
		t.Errorf("top = %v, bottom = %v, want dark over light", top, bottom)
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
