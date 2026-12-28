// Package tifftest builds TIFFs for tests, in the forms scans have that
// golang.org/x/image/tiff does not write.
package tifftest

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"slices"
	"testing"
)

// Compressions, by their number in a TIFF.
const (
	Uncompressed = 1
	LZW          = 5
	Deflate      = 8
	PackBits     = 32773
)

// Photometric interpretations.
const (
	WhiteIsZero = 0
	BlackIsZero = 1
	RGB         = 2
)

// Format is how a TIFF stores its picture.
type Format struct {
	Width, Height int
	Order         binary.ByteOrder // big-endian when nil
	Photometric   int
	Samples       int // of a pixel
	Bits          int // of a sample, 8 or 16; 0 for 8
	Alpha         int // the ExtraSamples value of a 4th sample
	Compression   int // 0 for Uncompressed
	Differenced   bool
	Planar        int // the PlanarConfiguration, or 0 for none
	Orientation   int // or 0 for none
	// RowsPerStrip is the height of a strip, or 0 for one strip.
	RowsPerStrip int
	// TileWidth and TileHeight make tiles instead of strips.
	TileWidth, TileHeight int
}

func (f Format) order() binary.ByteOrder {
	if f.Order == nil {
		return binary.BigEndian
	}
	return f.Order
}

func (f Format) bits() int { return max(f.Bits, 8) }

func (f Format) piece() (width, height int) {
	switch {
	case f.TileWidth > 0:
		return f.TileWidth, f.TileHeight
	case f.RowsPerStrip > 0:
		return f.Width, f.RowsPerStrip
	default:
		return f.Width, f.Height
	}
}

// Pieces returns how many strips or tiles the picture has.
func (f Format) Pieces() int {
	w, h := f.piece()
	return (f.Width + w - 1) / w * ((f.Height + h - 1) / h)
}

// Header returns the TIFF up to its first strip or tile, for strips or tiles
// of the given sizes that follow one another right after it.
func (f Format) Header(sizes []int) []byte {
	order := f.order()
	type entry struct {
		tag    uint16
		long   bool
		values []int
	}
	bits := slices.Repeat([]int{f.bits()}, f.Samples)
	compression := max(f.Compression, Uncompressed)
	entries := []entry{
		{256, true, []int{f.Width}}, {257, true, []int{f.Height}}, {258, false, bits},
		{259, false, []int{compression}}, {262, false, []int{f.Photometric}},
	}
	pieceWidth, pieceHeight := f.piece()
	offsets, counts := entry{273, true, make([]int, len(sizes))}, entry{279, true, sizes}
	if f.TileWidth > 0 {
		offsets.tag, counts.tag = 324, 325
		entries = append(entries, entry{322, true, []int{pieceWidth}}, entry{323, true, []int{pieceHeight}})
	} else {
		entries = append(entries, entry{278, true, []int{pieceHeight}})
	}
	entries = append(entries, offsets, counts)
	if f.Orientation > 0 {
		entries = append(entries, entry{274, false, []int{f.Orientation}})
	}
	if f.Planar > 0 {
		entries = append(entries, entry{284, false, []int{f.Planar}})
	}
	if f.Differenced {
		entries = append(entries, entry{317, false, []int{2}})
	}
	if f.Samples == 4 {
		entries = append(entries, entry{338, false, []int{f.Alpha}})
	}
	slices.SortFunc(entries, func(a, b entry) int { return int(a.tag) - int(b.tag) })

	size := func(e entry) int {
		if e.long {
			return 4 * len(e.values)
		}
		return 2 * len(e.values)
	}
	end := 8 + 2 + 12*len(entries) + 4
	length := end
	for _, e := range entries {
		if size(e) > 4 {
			length += size(e)
		}
	}
	at := length
	for i, n := range sizes {
		offsets.values[i] = at
		at += n
	}

	out := make([]byte, length)
	copy(out, "MM\x00*")
	if order == binary.LittleEndian {
		copy(out, "II*\x00")
	}
	order.PutUint32(out[4:], 8)
	order.PutUint16(out[8:], uint16(len(entries))) // #nosec G115 -- a dozen
	for i, e := range entries {
		at := out[10+12*i:]
		order.PutUint16(at, e.tag)
		order.PutUint16(at[2:], 3)
		if e.long {
			order.PutUint16(at[2:], 4)
		}
		order.PutUint32(at[4:], uint32(len(e.values))) // #nosec G115 -- a test's picture
		to := at[8:]
		if size(e) > 4 {
			order.PutUint32(to, uint32(end)) // #nosec G115 -- a test's picture
			to = out[end:]
			end += size(e)
		}
		for j, v := range e.values {
			if e.long {
				order.PutUint32(to[4*j:], uint32(v)) // #nosec G115 -- a test's picture
			} else {
				order.PutUint16(to[2*j:], uint16(v)) // #nosec G115 -- a test's picture
			}
		}
	}
	return out
}

// Encode returns the TIFF whose sample s of pixel x, y is sample(x, y, s), of
// which an 8-bit picture keeps the high byte.
func (f Format) Encode(t testing.TB, sample func(x, y, s int) uint16) []byte {
	t.Helper()
	pieceWidth, pieceHeight := f.piece()
	var data []byte
	var sizes []int
	for top := 0; top < f.Height; top += pieceHeight {
		for left := 0; left < f.Width; left += pieceWidth {
			rows := pieceHeight
			if f.TileWidth == 0 {
				rows = min(rows, f.Height-top)
			}
			var raw []byte
			for y := top; y < top+rows; y++ {
				for x := left; x < left+pieceWidth; x++ {
					for s := range f.Samples {
						v := f.stored(sample, x, y, s)
						if f.Differenced && x > left {
							v -= f.stored(sample, x-1, y, s)
						}
						if f.bits() == 16 {
							raw = append(raw, 0, 0)
							f.order().PutUint16(raw[len(raw)-2:], v)
						} else {
							raw = append(raw, byte(v)) // #nosec G115 -- the low byte is meant
						}
					}
				}
			}
			piece := f.compress(t, raw)
			data = append(data, piece...)
			sizes = append(sizes, len(piece))
		}
	}
	return append(f.Header(sizes), data...)
}

// stored returns a sample as stored, before differencing. Past the picture's
// edges a tile holds padding.
func (f Format) stored(sample func(x, y, s int) uint16, x, y, s int) uint16 {
	v := uint16(0xAAAA)
	if x < f.Width && y < f.Height {
		v = sample(x, y, s)
	}
	if f.bits() == 8 {
		v >>= 8
	}
	return v
}

func (f Format) compress(t testing.TB, raw []byte) []byte {
	t.Helper()
	switch f.Compression {
	case Deflate:
		var buf bytes.Buffer
		w := zlib.NewWriter(&buf)
		if _, err := w.Write(raw); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	case LZW:
		return lzw(raw)
	case PackBits:
		return packBits(raw)
	default:
		return raw
	}
}

// lzw writes every byte as itself, and clears the table before codes would
// grow past 9 bits. It compresses nothing, but any reader takes it.
func lzw(raw []byte) []byte {
	const clearCode, endCode, codeBits = 256, 257, 9
	var out []byte
	bits, count := uint32(0), 0
	put := func(code uint32) {
		bits, count = bits<<codeBits|code, count+codeBits
		for count >= 8 {
			count -= 8
			out = append(out, byte(bits>>count)) // #nosec G115 -- the low byte is meant
		}
	}
	for i, b := range raw {
		if i%200 == 0 {
			put(clearCode)
		}
		put(uint32(b))
	}
	put(endCode)
	return append(out, byte(bits<<(8-count))) // #nosec G115 -- the low byte is meant
}

// packBits writes runs of a byte as a repeat, any other byte as a literal, and
// begins with the code that does nothing.
func packBits(raw []byte) []byte {
	out := []byte{128}
	for i := 0; i < len(raw); {
		run := 1
		for run < 128 && i+run < len(raw) && raw[i+run] == raw[i] {
			run++
		}
		if run > 1 {
			out = append(out, byte(257-run), raw[i]) // #nosec G115 -- 129 to 255
		} else {
			out = append(out, 0, raw[i])
		}
		i += run
	}
	return out
}
