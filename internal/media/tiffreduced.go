package media

import (
	"bufio"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"

	"golang.org/x/image/tiff/lzw"
)

// A TIFF stores its picture in strips or tiles. golang.org/x/image/tiff builds
// the whole picture from them in memory; this file reads them a row of pixels
// at a time and averages those down as they come. It reads the forms large
// scans have, and x/image/tiff the others.

// The tags of a TIFF directory that say how its picture is stored.
const (
	tiffImageWidth      = 256
	tiffImageLength     = 257
	tiffBitsPerSample   = 258
	tiffCompression     = 259
	tiffPhotometric     = 262
	tiffStripOffsets    = 273
	tiffRowsPerStrip    = 278
	tiffStripByteCounts = 279
	tiffPlanarConfig    = 284
	tiffPredictor       = 317
	tiffTileWidth       = 322
	tiffTileLength      = 323
	tiffTileOffsets     = 324
	tiffTileByteCounts  = 325
	tiffExtraSamples    = 338
)

const (
	tiffEntryLen = 12
	// maxTIFFRow is the longest row of a strip or tile read, in bytes.
	maxTIFFRow = 16 << 20
	// maxTIFFPieces is the most strips or tiles read. Beginning each takes
	// time, whatever it holds.
	maxTIFFPieces = 1 << 18
	// maxTIFFStored is the most pixels read, with the padding that tiles have
	// past the picture's edge. Tiles no wider than the picture stay under it.
	maxTIFFStored = 2 * MaxImagePixels
	// tiffReadAhead is how much is read of a file at once.
	tiffReadAhead = 256 << 10
)

var errTIFFForm = errors.New("tiff: not a form read in pieces")

// tiffEntry is an entry of a TIFF directory.
type tiffEntry struct {
	typ   uint16
	count uint32
	value [4]byte // the values, or where in the file they are
}

// tiffDirectory is the first directory of a TIFF.
type tiffDirectory struct {
	r       io.ReaderAt
	size    int64
	order   binary.ByteOrder
	raw     []byte // its entries, after their number
	entries map[uint16]tiffEntry
}

func readTIFFDirectory(r io.ReaderAt, size int64) (*tiffDirectory, error) {
	d := &tiffDirectory{r: r, size: size, entries: make(map[uint16]tiffEntry)}
	var head [8]byte
	if err := readFullAt(r, head[:], 0); err != nil {
		return nil, err
	}
	switch string(head[:4]) {
	case "II*\x00":
		d.order = binary.LittleEndian
	case "MM\x00*":
		d.order = binary.BigEndian
	default:
		return nil, errors.New("tiff: malformed header")
	}
	at := int64(d.order.Uint32(head[4:]))
	var count [2]byte
	if err := readFullAt(r, count[:], at); err != nil {
		return nil, err
	}
	d.raw = make([]byte, tiffEntryLen*int(d.order.Uint16(count[:])))
	if err := readFullAt(r, d.raw, at+2); err != nil {
		return nil, err
	}
	for e := d.raw; len(e) > 0; e = e[tiffEntryLen:] {
		d.entries[d.order.Uint16(e)] = tiffEntry{typ: d.order.Uint16(e[2:]), count: d.order.Uint32(e[4:]), value: [4]byte(e[8:12])}
	}
	return d, nil
}

// readFullAt is ReadAt, with nothing amiss when it reads all of p up to the
// end of the file.
func readFullAt(r io.ReaderAt, p []byte, off int64) error {
	n, err := r.ReadAt(p, off)
	if n == len(p) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// orientation returns the directory's Orientation, or 1.
func (d *tiffDirectory) orientation() int {
	// As a TIFF of the directory alone.
	head := []byte("MM\x00*\x00\x00\x00\x08\x00\x00")
	if d.order == binary.LittleEndian {
		head = []byte("II*\x00\x08\x00\x00\x00\x00\x00")
	}
	d.order.PutUint16(head[8:], uint16(len(d.raw)/tiffEntryLen)) // #nosec G115 -- the number it was read by
	return tiffOrientation(append(head, d.raw...))
}

// values returns the first n values of an entry, or nil when it has fewer. It
// allocates no more than the file holds.
func (d *tiffDirectory) values(tag uint16, n int) ([]int64, error) {
	e, ok := d.entries[tag]
	if !ok || n < 0 || int64(e.count) < int64(n) {
		return nil, nil
	}
	size := 0
	switch e.typ {
	case 1: // BYTE
		size = 1
	case 3: // SHORT
		size = 2
	case 4: // LONG
		size = 4
	default:
		return nil, errTIFFForm
	}
	raw := e.value[:]
	if int64(e.count)*int64(size) > 4 {
		if int64(n)*int64(size) > d.size {
			return nil, io.ErrUnexpectedEOF
		}
		raw = make([]byte, n*size)
		if err := readFullAt(d.r, raw, int64(d.order.Uint32(e.value[:]))); err != nil {
			return nil, err
		}
	}
	values := make([]int64, n)
	for i := range values {
		switch size {
		case 1:
			values[i] = int64(raw[i])
		case 2:
			values[i] = int64(d.order.Uint16(raw[2*i:]))
		default:
			values[i] = int64(d.order.Uint32(raw[4*i:]))
		}
	}
	return values, nil
}

// value returns the first value of an entry, or missing when there is none.
func (d *tiffDirectory) value(tag uint16, missing int64) (int64, error) {
	values, err := d.values(tag, 1)
	if err != nil || len(values) == 0 {
		return missing, err
	}
	return values[0], nil
}

// tiffPieces is a TIFF whose picture can be read a row of a strip or tile at a
// time.
type tiffPieces struct {
	dir                     *tiffDirectory
	width, height           int
	pieceWidth, pieceHeight int
	offsets, byteCounts     uint16 // the tags that say where the pieces are
	compression             int64
	differenced             bool // each sample is stored as its difference to the one before
	samples                 int  // of a pixel
	sampleSize              int  // in bytes
	inverted                bool // 0 is white
	alpha                   bool // colors are to be multiplied by the 4th sample
}

// openTIFFPieces reads how the picture of dir is stored. The error is
// errTIFFForm when that is not a form that is read in pieces.
func openTIFFPieces(dir *tiffDirectory) (*tiffPieces, error) {
	var failed error
	value := func(tag uint16, missing int64) int64 {
		v, err := dir.value(tag, missing)
		if err != nil && failed == nil {
			failed = err
		}
		return v
	}
	t := &tiffPieces{
		dir:         dir,
		width:       int(value(tiffImageWidth, 0)),
		height:      int(value(tiffImageLength, 0)),
		compression: value(tiffCompression, 1),
		differenced: value(tiffPredictor, 1) == 2,
		samples:     1,
		sampleSize:  int(value(tiffBitsPerSample, 1)) / 8,
		offsets:     tiffStripOffsets,
		byteCounts:  tiffStripByteCounts,
	}
	photometric, planar, predictor := value(tiffPhotometric, -1), value(tiffPlanarConfig, 1), value(tiffPredictor, 1)
	bits, extra := value(tiffBitsPerSample, 1), value(tiffExtraSamples, 0)
	if _, tiled := dir.entries[tiffTileWidth]; tiled {
		t.pieceWidth, t.pieceHeight = int(value(tiffTileWidth, 0)), int(value(tiffTileLength, 0))
		t.offsets, t.byteCounts = tiffTileOffsets, tiffTileByteCounts
	} else {
		t.pieceWidth, t.pieceHeight = t.width, t.height
		if rows := value(tiffRowsPerStrip, 0); rows > 0 && rows < int64(t.height) {
			t.pieceHeight = int(rows)
		}
	}
	if failed != nil {
		return nil, failed
	}
	switch photometric {
	case 0, 1:
		t.inverted = photometric == 0
	case 2:
		t.samples = int(dir.entries[tiffBitsPerSample].count)
		t.alpha = t.samples == 4 && extra == 2
	default:
		return nil, errTIFFForm
	}
	switch t.compression {
	case 1, 5, 8, 32773, 32946:
	default:
		return nil, errTIFFForm
	}
	switch {
	case bits != 8 && bits != 16,
		t.samples != 1 && t.samples != 3 && t.samples != 4,
		planar != 1 && t.samples > 1,
		predictor != 1 && predictor != 2,
		t.width <= 0, t.height <= 0, t.pieceWidth <= 0, t.pieceHeight <= 0,
		int64(t.pieceWidth) > maxTIFFRow, t.rowSize() > maxTIFFRow:
		return nil, errTIFFForm
	}
	// Tiles far wider than the picture could make a small file take minutes.
	if stored := int64(ceilDiv(t.width, t.pieceWidth)) * int64(t.pieceWidth); stored > maxTIFFStored/int64(t.height) {
		return nil, errors.New("tiff: tiles are too wide for the picture")
	}
	return t, nil
}

// rowSize is the size of a row of a piece, in bytes.
func (t *tiffPieces) rowSize() int { return t.pieceWidth * t.samples * t.sampleSize }

// reduce returns the picture averaged down so that its longer side is at least
// longest pixels and less than twice that, or its own size when it is smaller.
func (t *tiffPieces) reduce(longest int) (image.Image, error) {
	across, down := ceilDiv(t.width, t.pieceWidth), ceilDiv(t.height, t.pieceHeight)
	if int64(across)*int64(down) > maxTIFFPieces {
		return nil, errors.New("tiff: too many strips or tiles")
	}
	offsets, err := t.dir.values(t.offsets, across*down)
	if err != nil {
		return nil, err
	}
	counts, err := t.dir.values(t.byteCounts, across*down)
	if err != nil {
		return nil, err
	}
	if offsets == nil || counts == nil {
		return nil, errors.New("tiff: missing strips or tiles")
	}
	// Pieces that share their data could make a small file take hours.
	total := int64(0)
	for _, n := range counts {
		total += n
	}
	if total > 2*t.dir.size {
		return nil, errors.New("tiff: strips or tiles overlap")
	}

	out := newReducer(t.width, t.height, longest)
	pieces := pieceReader{file: bufio.NewReaderSize(nil, tiffReadAhead)}
	row := make([]byte, t.rowSize())
	rgb := make([]byte, 3*t.pieceWidth)
	for i := range offsets {
		left, top := i%across*t.pieceWidth, i/across*t.pieceHeight
		piece, err := pieces.open(io.NewSectionReader(t.dir.r, offsets[i], counts[i]), t.compression)
		if err != nil {
			return nil, err
		}
		for y := top; y < min(top+t.pieceHeight, t.height); y++ {
			if _, err := io.ReadFull(piece, row); err != nil {
				return nil, fmt.Errorf("tiff: reading row %d: %w", y, err)
			}
			t.convert(rgb, row)
			out.add(left, y, rgb)
		}
	}
	return out.image(), nil
}

// convert makes a stored row 8-bit RGB. It changes row.
func (t *tiffPieces) convert(rgb, row []byte) {
	if t.differenced {
		if t.sampleSize == 1 {
			for i := t.samples; i < len(row); i++ {
				row[i] += row[i-t.samples]
			}
		} else {
			for i := 2 * t.samples; i < len(row); i += 2 {
				t.dir.order.PutUint16(row[i:], t.dir.order.Uint16(row[i:])+t.dir.order.Uint16(row[i-2*t.samples:]))
			}
		}
	}
	// Of 16 bits, the high 8 do.
	high := 0
	if t.sampleSize == 2 && t.dir.order == binary.LittleEndian {
		high = 1
	}
	pixel := t.samples * t.sampleSize
	for x := range len(rgb) / 3 {
		in, out := row[x*pixel+high:], rgb[3*x:3*x+3]
		if t.samples == 1 {
			v := in[0]
			if t.inverted {
				v = 255 - v
			}
			out[0], out[1], out[2] = v, v, v
			continue
		}
		out[0], out[1], out[2] = in[0], in[t.sampleSize], in[2*t.sampleSize]
		if t.alpha {
			a := uint16(in[3*t.sampleSize])
			for i := range out {
				out[i] = byte(uint16(out[i]) * a / 255) // #nosec G115 -- at most 255
			}
		}
	}
}

// pieceReader reads one strip or tile after another, keeping its buffers.
type pieceReader struct {
	file *bufio.Reader
	zlib io.ReadCloser
}

// open returns what the strip or tile r holds, decompressed.
func (p *pieceReader) open(r io.Reader, compression int64) (io.Reader, error) {
	p.file.Reset(r)
	switch compression {
	case 5:
		return lzw.NewReader(p.file, lzw.MSB, 8), nil
	case 8, 32946:
		if p.zlib == nil {
			var err error
			p.zlib, err = zlib.NewReader(p.file)
			return p.zlib, err
		}
		return p.zlib, p.zlib.(zlib.Resetter).Reset(p.file, nil)
	case 32773:
		return &packBits{r: p.file}, nil
	default:
		return p.file, nil
	}
}

// packBits decompresses PackBits: runs of bytes as they are, and bytes to be
// repeated.
type packBits struct {
	r       *bufio.Reader
	literal int // bytes left to copy
	repeat  int // times left to repeat value
	value   byte
}

func (p *packBits) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	for p.literal == 0 && p.repeat == 0 {
		n, err := p.r.ReadByte()
		if err != nil {
			return 0, err
		}
		switch {
		case n < 128:
			p.literal = int(n) + 1
		case n > 128: // 128 does nothing.
			p.repeat = 257 - int(n)
			if p.value, err = p.r.ReadByte(); err != nil {
				return 0, err
			}
		}
	}
	if p.literal > 0 {
		n, err := p.r.Read(b[:min(len(b), p.literal)])
		p.literal -= n
		return n, err
	}
	n := min(len(b), p.repeat)
	for i := range n {
		b[i] = p.value
	}
	p.repeat -= n
	return n, nil
}

// reducer averages a picture down as its pixels come, in any order: each pixel
// it returns is the average of a square of the picture's.
type reducer struct {
	width, height int // of the picture
	side          int // of the square
	across, down  int // squares
	sums          []uint64
}

func newReducer(width, height, longest int) *reducer {
	side := max(1, max(width, height)/longest)
	r := &reducer{width: width, height: height, side: side, across: ceilDiv(width, side), down: ceilDiv(height, side)}
	r.sums = make([]uint64, 3*r.across*r.down)
	return r
}

// add adds a row of RGB pixels that begins at x, y. What is past the
// picture's right edge is padding.
func (r *reducer) add(x, y int, rgb []byte) {
	rgb = rgb[:3*min(len(rgb)/3, r.width-x)]
	sums := r.sums[3*(y/r.side)*r.across:]
	for len(rgb) > 0 {
		square := x / r.side
		n := min(len(rgb)/3, (square+1)*r.side-x)
		var red, green, blue uint64
		for i := 0; i < 3*n; i += 3 {
			red += uint64(rgb[i])
			green += uint64(rgb[i+1])
			blue += uint64(rgb[i+2])
		}
		sums[3*square] += red
		sums[3*square+1] += green
		sums[3*square+2] += blue
		rgb = rgb[3*n:]
		x += n
	}
}

func (r *reducer) image() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, r.across, r.down))
	for y := range r.down {
		rows := min(r.side, r.height-y*r.side)
		for x := range r.across {
			pixels := uint64(rows * min(r.side, r.width-x*r.side)) // #nosec G115 -- positive
			i := y*r.across + x
			for c := range 3 {
				img.Pix[4*i+c] = byte(r.sums[3*i+c] / pixels) // #nosec G115 -- an average of bytes
			}
			img.Pix[4*i+3] = 0xFF
		}
	}
	return img
}
