package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"go/build"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/tiff"

	"github.com/cacack/my-family/internal/testutil/exiftest"
	"github.com/cacack/my-family/internal/testutil/tifftest"
)

// The large pictures are 14000 x 10720 (150 megapixels), of four colors, one
// to a quarter: red, green, blue and white as they are stored, from the top left.
const largeWidth, largeHeight = 14000, 10720

var quarters = [2][2]color.RGBA{
	{{R: 255, A: 255}, {G: 255, A: 255}},
	{{B: 255, A: 255}, {R: 255, G: 255, B: 255, A: 255}},
}

// quarterSample is the sample of a picture of four colors.
func quarterSample(width, height int) func(x, y, s int) uint16 {
	return func(x, y, s int) uint16 {
		c := quarters[2*y/height][2*x/width]
		return uint16([]byte{c.R, c.G, c.B, c.A}[s]) * 0x101
	}
}

// largeJPEG returns a JPEG of four colors. It is stitched from rows of blocks,
// each a restart interval, so that no one encodes 150 megapixels.
func largeJPEG(t testing.TB, width, height, orientation int) []byte {
	t.Helper()
	const mcu = 16 // image/jpeg halves the chroma both ways
	split := func(top int) (header, scan []byte) {
		img := image.NewRGBA(image.Rect(0, 0, width, mcu))
		draw.Draw(img, image.Rect(0, 0, width/2, mcu), image.NewUniform(quarters[top][0]), image.Point{}, draw.Src)
		draw.Draw(img, image.Rect(width/2, 0, width, mcu), image.NewUniform(quarters[top][1]), image.Point{}, draw.Src)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, nil); err != nil {
			t.Fatal(err)
		}
		sos := bytes.Index(buf.Bytes(), []byte{0xFF, 0xDA})
		scanStart := sos + 2 + int(binary.BigEndian.Uint16(buf.Bytes()[sos+2:]))
		return buf.Bytes()[:scanStart], buf.Bytes()[scanStart : buf.Len()-2]
	}
	header, upper := split(0)
	_, lower := split(1)
	sof := bytes.Index(header, []byte{0xFF, 0xC0})
	binary.BigEndian.PutUint16(header[sof+5:], uint16(height))
	interval := []byte{0xFF, 0xDD, 0, 4, 0, 0}
	binary.BigEndian.PutUint16(interval[4:], uint16(ceilDiv(width, mcu)))
	data := slices.Concat(header[:sof], interval, header[sof:])
	rows := ceilDiv(height, mcu)
	for row := range rows {
		if row > 0 {
			data = append(data, 0xFF, 0xD0+byte((row-1)%8))
		}
		if row < rows/2 {
			data = append(data, upper...)
		} else {
			data = append(data, lower...)
		}
	}
	data = append(data, 0xFF, 0xD9)
	return exiftest.WithOrientation(data, orientation, binary.BigEndian)
}

// largeTIFF is an uncompressed RGB TIFF of four colors that takes no memory.
type largeTIFF struct {
	header []byte
	rows   [2][]byte
	height int
}

func newLargeTIFF(width, height, orientation int) *largeTIFF {
	f := tifftest.Format{Width: width, Height: height, Photometric: tifftest.RGB, Samples: 3, RowsPerStrip: 16, Orientation: orientation}
	sizes := make([]int, f.Pieces())
	for i := range sizes {
		sizes[i] = min(f.RowsPerStrip, height-i*f.RowsPerStrip) * width * 3
	}
	file := &largeTIFF{header: f.Header(sizes), height: height}
	for half := range file.rows {
		for x := range width {
			c := quarters[half][2*x/width]
			file.rows[half] = append(file.rows[half], c.R, c.G, c.B)
		}
	}
	return file
}

func (f *largeTIFF) size() int64 {
	return int64(len(f.header)) + int64(f.height)*int64(len(f.rows[0]))
}

func (f *largeTIFF) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		at := off + int64(n)
		if at < int64(len(f.header)) {
			n += copy(p[n:], f.header[at:])
			continue
		}
		at -= int64(len(f.header))
		y := int(at / int64(len(f.rows[0])))
		if y >= f.height {
			return n, io.EOF
		}
		n += copy(p[n:], f.rows[2*y/f.height][at%int64(len(f.rows[0])):])
	}
	return n, nil
}

// checkQuarters checks that a thumbnail is width x height pixels and shows the
// four colors, from the top left row by row.
func checkQuarters(t *testing.T, thumbnail []byte, width, height int, want ...color.RGBA) {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(thumbnail))
	if err != nil {
		t.Fatalf("decoding a thumbnail of %d bytes: %v", len(thumbnail), err)
	}
	if size := img.Bounds().Size(); size != image.Pt(width, height) {
		t.Fatalf("thumbnail = %v, want %dx%d", size, width, height)
	}
	for i, c := range want {
		x, y := width/4+i%2*width/2, height/4+i/2*height/2
		r, g, b, _ := img.At(x, y).RGBA()
		got := [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
		for j, v := range [3]byte{c.R, c.G, c.B} {
			if diff := got[j] - int(v); diff < -8 || diff > 8 {
				t.Errorf("pixel %d, %d = %v, want %v", x, y, got, c)
				break
			}
		}
	}
}

// allocated returns how many bytes fn allocates in all, which is at least the
// most memory it holds at once.
func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestGenerateThumbnail_Large (#2251): a scan of 150 megapixels gets a thumbnail,
// turned upright, in far less memory than its pixels would take.
func TestGenerateThumbnail_Large(t *testing.T) {
	red, green, blue, white := quarters[0][0], quarters[0][1], quarters[1][0], quarters[1][1]
	opts := DefaultThumbnailOptions()
	jpegData := largeJPEG(t, largeWidth, largeHeight, 6)
	tiffFile := newLargeTIFF(largeWidth, largeHeight, 6)
	deflated := tifftest.Format{Width: 3600, Height: 2400, Photometric: tifftest.RGB, Samples: 3, RowsPerStrip: 64,
		Compression: tifftest.Deflate, Orientation: 6}.Encode(t, quarterSample(3600, 2400))
	tests := []struct {
		name  string
		make  func() ([]byte, error)
		file  io.ReaderAt
		size  int64
		mime  string
		width int
	}{
		{"JPEG upload", func() ([]byte, error) { return GenerateThumbnail(jpegData, opts) },
			bytes.NewReader(jpegData), int64(len(jpegData)), "image/jpeg", 229},
		{"JPEG file", func() ([]byte, error) {
			return GenerateThumbnailFromFile(bytes.NewReader(jpegData), int64(len(jpegData)), opts)
		}, bytes.NewReader(jpegData), int64(len(jpegData)), "image/jpeg", 229},
		{"TIFF upload", func() ([]byte, error) { return GenerateThumbnail(deflated, opts) },
			bytes.NewReader(deflated), int64(len(deflated)), "image/tiff", 200},
		{"TIFF file", func() ([]byte, error) { return GenerateThumbnailFromFile(tiffFile, tiffFile.size(), opts) },
			tiffFile, tiffFile.size(), "image/tiff", 229},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !CanThumbnail(tt.file, tt.size, tt.mime) {
				t.Error("CanThumbnail = false")
			}
			var thumbnail []byte
			var err error
			used := allocated(func() { thumbnail, err = tt.make() })
			if err != nil {
				t.Fatal(err)
			}
			// Orientation 6 turns the stored picture a quarter clockwise.
			checkQuarters(t, thumbnail, tt.width, MaxThumbnailSize, blue, red, white, green)
			if used > 60_000_000 {
				t.Errorf("allocated %d bytes for a file of %d", used, tt.size)
			}
		})
	}
}

// TestGenerateThumbnail_ClaimedSize (#2251): a small file that claims a huge
// picture, over the limits or within them, gets no thumbnail and no memory.
func TestGenerateThumbnail_ClaimedSize(t *testing.T) {
	claimJPEG := func(width, height int) []byte {
		data := makeJPEG(16, 16)
		sof := bytes.Index(data, []byte{0xFF, 0xC0})
		binary.BigEndian.PutUint16(data[sof+5:], uint16(height))
		binary.BigEndian.PutUint16(data[sof+7:], uint16(width))
		return data
	}
	claimTIFF := func(f tifftest.Format) []byte {
		f.Photometric, f.Samples = tifftest.RGB, 3
		return f.Header(make([]int, min(f.Pieces(), 4)))
	}
	tests := []struct {
		name string
		data []byte
		mime string
		can  bool // what CanThumbnail, which reads only the header, reports
	}{
		{"JPEG over the limit", claimJPEG(16000, 15626), "image/jpeg", false},
		{"JPEG within it", claimJPEG(15000, 15000), "image/jpeg", true},
		{"PNG", pngHeader(10_000, 5_001), "image/png", false},
		{"interlaced 16-bit PNG", func() []byte {
			data := pngHeader(5_000, 5_001)
			data[24], data[28] = 16, 1
			binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
			return data
		}(), "image/png", false},
		{"TIFF over the limit", claimTIFF(tifftest.Format{Width: 50_000, Height: 5_001}), "image/tiff", false},
		{"TIFF without its strips", claimTIFF(tifftest.Format{Width: 15_000, Height: 15_000, RowsPerStrip: 8}), "image/tiff", true},
		{"TIFF of one empty strip", claimTIFF(tifftest.Format{Width: 15_000, Height: 15_000}), "image/tiff", true},
		{"TIFF of a huge row", claimTIFF(tifftest.Format{Width: 200_000_000, Height: 1}), "image/tiff", false},
		{"TIFF of tiny tiles", claimTIFF(tifftest.Format{Width: 15_000, Height: 15_000, TileWidth: 8, TileHeight: 8}), "image/tiff", true},
		{"TIFF of a tile far wider than it", claimTIFF(tifftest.Format{Width: 16_000, Height: 512, TileWidth: 4 << 20, TileHeight: 512}), "image/tiff", false},
		{"planar TIFF", claimTIFF(tifftest.Format{Width: 5_000, Height: 5_000, Planar: 2}), "image/tiff", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CanThumbnail(bytes.NewReader(tt.data), int64(len(tt.data)), tt.mime); got != tt.can {
				t.Errorf("CanThumbnail = %v, want %v", got, tt.can)
			}
			used := allocated(func() {
				if got, err := GenerateThumbnail(tt.data, DefaultThumbnailOptions()); got != nil || err != nil {
					t.Errorf("thumbnail = %d bytes, %v; want none", len(got), err)
				}
			})
			if used > 20<<20 {
				t.Errorf("allocated %d bytes for a file of %d", used, len(tt.data))
			}
		})
	}
}

// TestGenerateThumbnail_Turns: no more than MaxGenerating uploads have their
// thumbnail made at once, and the others wait.
func TestGenerateThumbnail_Turns(t *testing.T) {
	for range MaxGenerating {
		generating <- struct{}{}
	}
	done := make(chan []byte)
	go func() {
		thumbnail, _ := GenerateThumbnail(makePNG(400, 400), DefaultThumbnailOptions())
		done <- thumbnail
	}()
	select {
	case <-done:
		t.Fatal("made a thumbnail out of turn")
	case <-time.After(50 * time.Millisecond):
	}
	<-generating
	if len(<-done) == 0 {
		t.Error("no thumbnail once it was its turn")
	}
	for range MaxGenerating - 1 {
		<-generating
	}
	if n := len(generating); n != 0 {
		t.Errorf("%d turns are still taken", n)
	}
}

func TestGenerateThumbnailFromFile(t *testing.T) {
	opts := DefaultThumbnailOptions()
	photo := makePNG(600, 300)
	got, err := GenerateThumbnailFromFile(bytes.NewReader(photo), int64(len(photo)), opts)
	if want, _ := GenerateThumbnail(photo, opts); err != nil || len(got) == 0 || !bytes.Equal(got, want) {
		t.Errorf("thumbnail = %d bytes, %v; want that of the upload", len(got), err)
	}
	for name, size := range map[string]int64{
		"over the byte limit": MaxThumbnailFileSize + 1,
		"cut short":           int64(len(photo)) + 1,
		"empty":               0,
	} {
		file := io.NewSectionReader(bytes.NewReader(photo), 0, min(size, int64(len(photo))))
		if got, err := GenerateThumbnailFromFile(file, size, opts); got != nil || err != nil {
			t.Errorf("%s: thumbnail = %d bytes, %v; want none", name, len(got), err)
		}
	}
}

// shades is a picture that differs from pixel to pixel, slowly enough to
// compare averages of it.
func shades(x, y, s int) uint16 {
	return uint16((x*(s+2)*97 + y*(5-s)*61 + x*y%7*300) % 0xC000)
}

// TestTIFFPieces reads every form of TIFF read in pieces as x/image/tiff does.
func TestTIFFPieces(t *testing.T) {
	const width, height = 101, 67
	base := tifftest.Format{Width: width, Height: height, Photometric: tifftest.RGB, Samples: 3, RowsPerStrip: 10}
	tests := map[string]func(f *tifftest.Format){
		"plain":             func(*tifftest.Format) {},
		"one strip":         func(f *tifftest.Format) { f.RowsPerStrip = 0 },
		"tiles":             func(f *tifftest.Format) { f.TileWidth, f.TileHeight = 32, 16 },
		"wide tile":         func(f *tifftest.Format) { f.TileWidth, f.TileHeight = 112, 80 },
		"16 bits":           func(f *tifftest.Format) { f.Bits = 16 },
		"gray":              func(f *tifftest.Format) { f.Photometric, f.Samples = tifftest.BlackIsZero, 1 },
		"inverted gray":     func(f *tifftest.Format) { f.Photometric, f.Samples = tifftest.WhiteIsZero, 1 },
		"16-bit gray":       func(f *tifftest.Format) { f.Photometric, f.Samples, f.Bits = tifftest.WhiteIsZero, 1, 16 },
		"premultiplied":     func(f *tifftest.Format) { f.Samples, f.Alpha = 4, 1 },
		"alpha":             func(f *tifftest.Format) { f.Samples, f.Alpha = 4, 2 },
		"16-bit alpha":      func(f *tifftest.Format) { f.Samples, f.Alpha, f.Bits = 4, 2, 16 },
		"differences":       func(f *tifftest.Format) { f.Differenced = true },
		"16-bit difference": func(f *tifftest.Format) { f.Differenced, f.Bits = true, 16 },
	}
	for name, change := range tests {
		for _, order := range []binary.ByteOrder{binary.BigEndian, binary.LittleEndian} {
			for _, compression := range []int{tifftest.Uncompressed, tifftest.LZW, tifftest.Deflate, tifftest.PackBits} {
				t.Run(fmt.Sprintf("%s/%v/%d", name, order, compression), func(t *testing.T) {
					f := base
					f.Order, f.Compression = order, compression
					change(&f)
					data := f.Encode(t, shades)
					whole, err := tiff.Decode(bytes.NewReader(data))
					if err != nil {
						t.Fatalf("x/image/tiff: %v", err)
					}
					want := image.NewRGBA(whole.Bounds())
					draw.Draw(want, want.Rect, whole, image.Point{}, draw.Src)

					dir, err := readTIFFDirectory(bytes.NewReader(data), int64(len(data)))
					if err != nil {
						t.Fatal(err)
					}
					pieces, err := openTIFFPieces(dir)
					if err != nil {
						t.Fatal(err)
					}
					// Three pixels to one, so the last of each row and column is
					// of fewer.
					got, err := pieces.reduce(30)
					if err != nil {
						t.Fatal(err)
					}
					if size := got.Bounds().Size(); size != image.Pt(34, 23) {
						t.Fatalf("size = %v, want 34x23", size)
					}
					compareReduced(t, got, want, 3, 2)
				})
			}
		}
	}
}

// compareReduced checks that each pixel of got is the average of side x side
// pixels of want, to within tolerance.
func compareReduced(t *testing.T, got, want image.Image, side, tolerance int) {
	t.Helper()
	bounds := want.Bounds()
	for y := range got.Bounds().Dy() {
		for x := range got.Bounds().Dx() {
			square := image.Rect(x*side, y*side, (x+1)*side, (y+1)*side).Intersect(bounds)
			var sum [3]int
			for sy := square.Min.Y; sy < square.Max.Y; sy++ {
				for sx := square.Min.X; sx < square.Max.X; sx++ {
					r, g, b, _ := want.At(sx, sy).RGBA()
					sum[0], sum[1], sum[2] = sum[0]+int(r>>8), sum[1]+int(g>>8), sum[2]+int(b>>8)
				}
			}
			r, g, b, _ := got.At(x, y).RGBA()
			for c, v := range [3]uint32{r, g, b} {
				average := sum[c] / (square.Dx() * square.Dy())
				if diff := int(v>>8) - average; diff < -tolerance || diff > tolerance {
					t.Fatalf("pixel %d, %d, color %d = %d, want %d", x, y, c, v>>8, average)
				}
			}
		}
	}
}

// TestTIFFPieces_Damaged: data that ends early is an error, not a picture.
func TestTIFFPieces_Damaged(t *testing.T) {
	for _, compression := range []int{tifftest.Uncompressed, tifftest.LZW, tifftest.Deflate, tifftest.PackBits} {
		data := tifftest.Format{Width: 40, Height: 40, Photometric: tifftest.RGB, Samples: 3, Compression: compression}.Encode(t, shades)
		for _, keep := range []int{len(data) / 2, len(data) - 100} {
			cut := data[:keep]
			dir, err := readTIFFDirectory(bytes.NewReader(cut), int64(len(cut)))
			if err != nil {
				t.Fatal(err)
			}
			pieces, err := openTIFFPieces(dir)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := pieces.reduce(10); err == nil {
				t.Errorf("compression %d: read %d of %d bytes without an error", compression, keep, len(data))
			}
		}
	}
	// Strips that share one long piece of data.
	f := tifftest.Format{Width: 40, Height: 40, Photometric: tifftest.RGB, Samples: 3, RowsPerStrip: 1}
	data := f.Header(slices.Repeat([]int{1000}, 40))
	dir, err := readTIFFDirectory(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	pieces, err := openTIFFPieces(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pieces.reduce(10); err == nil {
		t.Error("read strips that hold more than the file")
	}
}

// TestDecodeReducedJPEG compares with image/jpeg on pictures it encodes. The
// chroma is compared on gray alone, as it is stored at half the size.
func TestDecodeReducedJPEG(t *testing.T) {
	for _, size := range []image.Point{{1, 1}, {8, 8}, {17, 9}, {200, 120}, {333, 250}} {
		img := image.NewGray(image.Rect(0, 0, size.X, size.Y))
		for i := range img.Pix {
			img.Pix[i] = byte(shades(i%size.X, i/size.X, 0) >> 8)
		}
		rgba := image.NewRGBA(img.Rect)
		draw.Draw(rgba, rgba.Rect, img, image.Point{}, draw.Src)
		for _, source := range []image.Image{img, rgba} {
			data := encodeTestImageJPEG(source)
			want, err := jpeg.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			got, err := decodeReducedJPEG(data)
			if err != nil {
				t.Fatalf("%v: %v", size, err)
			}
			if b := got.Bounds().Size(); b != image.Pt(ceilDiv(size.X, 8), ceilDiv(size.Y, 8)) {
				t.Errorf("%v: reduced to %v", size, b)
			}
			// The last blocks average what is past the edges too.
			full := image.Rect(0, 0, size.X/8, size.Y/8)
			compareReduced(t, got.(*image.RGBA).SubImage(full), want, 8, 3)
			for n := range data[:len(data)-2] {
				if _, err := decodeReducedJPEG(data[:n]); err == nil {
					t.Fatalf("%v: decoded %d of %d bytes", size, n, len(data))
				}
				if n > 700 { // Past the headers, a few cuts do.
					break
				}
			}
			if _, err := decodeReducedJPEG(data[:len(data)-4]); err == nil && len(data) > 1000 {
				t.Errorf("%v: decoded a picture cut short", size)
			}
		}
	}
}

// jpegBits packs a string of 0s and 1s as the data of a scan. Spaces are left out.
func jpegBits(bits string) []byte {
	bits = strings.ReplaceAll(bits, " ", "")
	var out []byte
	for len(bits)%8 != 0 {
		bits += "1"
	}
	for i := 0; i < len(bits); i += 8 {
		b := byte(0)
		for _, bit := range bits[i : i+8] {
			b = b<<1 | byte(bit-'0')
		}
		if out = append(out, b); b == 0xFF {
			out = append(out, 0)
		}
	}
	return out
}

// jpegOf returns a JPEG of width x 8 pixels with the components 1 to n, up to
// its first scan, and then rest. Each DC coefficient counts for one shade. The
// DC codes 00, 01 and 10 are for 0, 3 and 7 bits; the AC code 0 ends a block.
func jpegOf(frame byte, width, n int, rest ...[]byte) []byte {
	quant := append([]byte{0xFF, 0xDB, 0, 67, 0}, bytes.Repeat([]byte{8}, 64)...)
	sof := []byte{0xFF, frame, 0, byte(8 + 3*n), 8, 0, 8, byte(width >> 8), byte(width), byte(n)}
	for i := range n {
		sof = append(sof, byte(i+1), 0x11, 0)
	}
	dc := append([]byte{0xFF, 0xC4, 0, 22, 0x00, 0, 3}, append(make([]byte, 14), 0, 3, 7)...)
	ac := append([]byte{0xFF, 0xC4, 0, 20, 0x10, 1}, make([]byte, 16)...)
	return slices.Concat(append([][]byte{{0xFF, 0xD8}, quant, sof, dc, ac}, rest...)...)
}

// TestDecodeReducedJPEG_Exact checks flat blocks of known values against what
// they stand for and image/jpeg, where the pictures below are too lenient: the
// bit a progressive scan adds, and black.
func TestDecodeReducedJPEG_Exact(t *testing.T) {
	end := []byte{0xFF, 0xD9}
	adobe := func(transform byte) []byte {
		return append([]byte("\xFF\xEE\x00\x0EAdobe\x00\x64\x00\x00\x00\x00"), transform)
	}
	// 200, 128, 192 and 200, each with an empty rest of its block.
	four := slices.Concat([]byte{0xFF, 0xDA, 0, 14, 4, 1, 0, 2, 0, 3, 0, 4, 0, 0, 63, 0},
		jpegBits("10 1001000 0  00 0  10 1000000 0  10 1001000 0"))
	tests := []struct {
		name string
		data []byte
		want []color.RGBA // of each block
	}{
		{"refined", jpegOf(0xC2, 16, 1,
			// 6<<4 in both blocks, then 1<<3 in the first alone.
			[]byte{0xFF, 0xDA, 0, 8, 1, 1, 0, 0, 0, 0x04}, jpegBits("01 110  00"),
			[]byte{0xFF, 0xDA, 0, 8, 1, 1, 0, 0, 0, 0x43}, jpegBits("1 0"), end),
			[]color.RGBA{{R: 232, G: 232, B: 232}, {R: 224, G: 224, B: 224}}},
		{"YCbCrK", jpegOf(0xC0, 8, 4, adobe(2), four, end), []color.RGBA{{R: 0, G: 79, B: 43}}},
		{"CMYK", jpegOf(0xC0, 8, 4, adobe(0), four, end), []color.RGBA{{R: 156, G: 100, B: 150}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			whole, err := jpeg.Decode(bytes.NewReader(tt.data))
			if err != nil {
				t.Fatalf("image/jpeg: %v", err)
			}
			got, err := decodeReducedJPEG(tt.data)
			if err != nil {
				t.Fatal(err)
			}
			compareReduced(t, got, whole, 8, 1)
			want := image.NewRGBA(got.Bounds())
			for x, c := range tt.want {
				want.SetRGBA(x, 0, c)
			}
			compareReduced(t, got, want, 1, 1)
		})
	}
}

// TestDecodeReducedJPEG_TableReplaced: a sequential scan is read by the
// quantization table it finds, also when a later scan has another.
func TestDecodeReducedJPEG_TableReplaced(t *testing.T) {
	scan := func(component byte, bits string) []byte {
		return append([]byte{0xFF, 0xDA, 0, 8, 1, component, 0, 0, 63, 0}, jpegBits(bits)...)
	}
	coarse := append([]byte{0xFF, 0xDB, 0, 67, 0}, bytes.Repeat([]byte{128}, 64)...)
	data := jpegOf(0xC0, 8, 3, scan(1, "01 110 0"), coarse, scan(2, "00 0"), scan(3, "00 0"), []byte{0xFF, 0xD9})
	whole, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("image/jpeg: %v", err)
	}
	got, err := decodeReducedJPEG(data)
	if err != nil {
		t.Fatal(err)
	}
	compareReduced(t, got, whole, 8, 1)
	want := image.NewRGBA(got.Bounds())
	want.SetRGBA(0, 0, color.RGBA{R: 134, G: 134, B: 134})
	compareReduced(t, got, want, 1, 1)
}

// TestDecodeReducedJPEG_ScanComponents: a scan of no components, which would
// cost time without using up data, or of one twice is refused.
func TestDecodeReducedJPEG_ScanComponents(t *testing.T) {
	good := slices.Concat([]byte{0xFF, 0xDA, 0, 12, 3, 1, 0, 2, 0, 3, 0, 0, 63, 0}, jpegBits("00 0 00 0 00 0"))
	if _, err := decodeReducedJPEG(jpegOf(0xC0, 8, 3, good)); err != nil {
		t.Fatal(err)
	}
	for name, scan := range map[string][]byte{
		"none":  {0xFF, 0xDA, 0, 6, 0, 0, 63, 0},
		"twice": append([]byte{0xFF, 0xDA, 0, 10, 2, 1, 0, 1, 0, 0, 63, 0}, jpegBits("00 0 00 0")...),
	} {
		if _, err := decodeReducedJPEG(jpegOf(0xC0, 8, 3, scan, good)); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
}

// TestGenerateThumbnail_WholeTIFF: a form not read in pieces is decoded whole,
// up to the limit for its bytes a pixel.
func TestGenerateThumbnail_WholeTIFF(t *testing.T) {
	var buf bytes.Buffer
	img := image.NewPaletted(image.Rect(0, 0, 3000, 2700), color.Palette{color.White, color.Black})
	if err := tiff.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	if n := img.Rect.Dx() * img.Rect.Dy(); n <= maxWholeTIFF {
		t.Fatalf("%d pixels are too few to tell the limits apart", n)
	}
	if !CanThumbnail(bytes.NewReader(buf.Bytes()), int64(buf.Len()), "image/tiff") {
		t.Error("CanThumbnail = false")
	}
	if got, err := GenerateThumbnail(buf.Bytes(), DefaultThumbnailOptions()); err != nil || len(got) == 0 {
		t.Errorf("thumbnail = %d bytes, %v", len(got), err)
	}
}

// TestDecodeReducedJPEG_Forms compares with image/jpeg on the files Go tests it
// with: progressive, restarted, CMYK, RGB and every sampling.
func TestDecodeReducedJPEG_Forms(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(build.Default.GOROOT, "src/image/testdata/*.jpeg"))
	if len(files) == 0 {
		t.Skip("this Go installation has no test images")
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			want, err := jpeg.Decode(bytes.NewReader(data))
			if err != nil {
				t.Skip(err)
			}
			got, err := decodeReducedJPEG(data)
			if err != nil {
				t.Fatal(err)
			}
			// Colors stored at a lower resolution bleed at this size, so the
			// average over the picture is compared: near each other everywhere.
			var sum, n int
			for y := range want.Bounds().Dy() / 8 {
				for x := range want.Bounds().Dx() / 8 {
					var average [3]int
					for i := range 64 {
						r, g, b, _ := want.At(8*x+i%8, 8*y+i/8).RGBA()
						average[0], average[1], average[2] = average[0]+int(r>>8), average[1]+int(g>>8), average[2]+int(b>>8)
					}
					r, g, b, _ := got.At(x, y).RGBA()
					for c, v := range [3]uint32{r, g, b} {
						sum += max(average[c]/64-int(v>>8), int(v>>8)-average[c]/64)
						n++
					}
				}
			}
			if sum/n >= 20 {
				t.Errorf("colors are off by %d on average", sum/n)
			}
		})
	}
}

// FuzzReduced: the reduced decoders must not panic on any input.
func FuzzReduced(f *testing.F) {
	f.Add(makeJPEG(40, 30))
	f.Add(largeJPEG(f, 64, 64, 6))
	for _, compression := range []int{tifftest.Uncompressed, tifftest.LZW, tifftest.Deflate, tifftest.PackBits} {
		f.Add(tifftest.Format{Width: 20, Height: 20, Photometric: tifftest.RGB, Samples: 3, Compression: compression, RowsPerStrip: 7}.Encode(f, shades))
	}
	f.Add(tifftest.Format{Width: 20, Height: 20, Photometric: tifftest.BlackIsZero, Samples: 1, Bits: 16, TileWidth: 16, TileHeight: 16}.Encode(f, shades))
	if files, _ := filepath.Glob(filepath.Join(build.Default.GOROOT, "src/image/testdata/*.jpeg")); len(files) > 0 {
		for _, name := range files {
			if data, err := os.ReadFile(name); err == nil {
				f.Add(data)
			}
		}
	}
	f.Fuzz(func(_ *testing.T, data []byte) {
		if cfg, err := jpeg.DecodeConfig(bytes.NewReader(data)); err == nil && pixels(cfg) < 1<<20 {
			_, _ = decodeReducedJPEG(data)
		}
		dir, err := readTIFFDirectory(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return
		}
		if pieces, err := openTIFFPieces(dir); err == nil && int64(pieces.width)*int64(pieces.height) < 1<<20 {
			_, _ = pieces.reduce(8)
		}
	})
}

// BenchmarkGenerateThumbnail measures the largest images (-benchmem: B/op is
// at least the most memory held at once). ADR-020 §7 records it.
func BenchmarkGenerateThumbnail(b *testing.B) {
	opts := DefaultThumbnailOptions()
	run := func(name string, size int64, thumbnail func() ([]byte, error)) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(size)
			for b.Loop() {
				if data, err := thumbnail(); err != nil || len(data) == 0 {
					b.Fatal("no thumbnail", err)
				}
			}
		})
	}
	scan := newLargeTIFF(largeWidth, largeHeight, 0)
	run("TIFF_150MP", scan.size(), func() ([]byte, error) { return GenerateThumbnailFromFile(scan, scan.size(), opts) })
	photo := largeJPEG(b, largeWidth, largeHeight, 1)
	run("JPEG_150MP", int64(len(photo)), func() ([]byte, error) { return GenerateThumbnail(photo, opts) })
	deep := encodeTestImagePNG(image.NewNRGBA64(image.Rect(0, 0, 7071, 7071)))
	run("PNG_50MP_16bit", int64(len(deep)), func() ([]byte, error) { return GenerateThumbnail(deep, opts) })
}

// TestGenerateThumbnail_Sliver: a picture one pixel wide and millions long,
// a small file, gets a thumbnail without the memory scaling every row takes.
func TestGenerateThumbnail_Sliver(t *testing.T) {
	for _, size := range []image.Point{{X: 1, Y: 6_500_000}, {X: 6_500_000, Y: 1}} {
		var file bytes.Buffer
		if err := png.Encode(&file, image.NewGray(image.Rect(0, 0, size.X, size.Y))); err != nil {
			t.Fatal(err)
		}
		var thumbnail []byte
		used := allocated(func() {
			var err error
			if thumbnail, err = GenerateThumbnail(file.Bytes(), DefaultThumbnailOptions()); err != nil {
				t.Error(err)
			}
		})
		cfg, _, err := image.DecodeConfig(bytes.NewReader(thumbnail))
		if err != nil || max(cfg.Width, cfg.Height) != 300 || min(cfg.Width, cfg.Height) != 1 {
			t.Errorf("%v: thumbnail is %dx%d, %v; want a line of 300", size, cfg.Width, cfg.Height, err)
		}
		if used > 60_000_000 {
			t.Errorf("%v: allocated %d bytes", size, used)
		}
	}
}

// TestGenerateThumbnail_GIFFrame: the thumbnail of a GIF has the shape of its
// first frame, not of a larger screen.
func TestGenerateThumbnail_GIFFrame(t *testing.T) {
	frame := image.NewPaletted(image.Rect(0, 0, 100, 100), color.Palette{color.Black, color.White})
	var file bytes.Buffer
	err := gif.EncodeAll(&file, &gif.GIF{
		Image: []*image.Paletted{frame}, Delay: []int{0},
		Config: image.Config{ColorModel: frame.Palette, Width: 600, Height: 400},
	})
	if err != nil {
		t.Fatal(err)
	}
	thumbnail, err := GenerateThumbnail(file.Bytes(), DefaultThumbnailOptions())
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(thumbnail))
	if err != nil || cfg.Width != 100 || cfg.Height != 100 {
		t.Errorf("thumbnail is %dx%d, %v; want 100x100", cfg.Width, cfg.Height, err)
	}
}
