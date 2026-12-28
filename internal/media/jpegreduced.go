package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"slices"
)

// A JPEG stores each 8 x 8 block of a component as frequencies, the first of
// which (the DC coefficient) is the block's average. Decoding only that one
// gives the picture at an eighth of its size, exactly averaged, for about 1/64
// of the memory image/jpeg needs, or 1/300 for a progressive file. The standard
// library has no such mode, so this file is a decoder for it. It reads the
// forms image/jpeg reads: 8-bit Huffman-coded sequential and progressive files.

const (
	jpegBlockSize = 8
	// jpegLookupBits is how many bits of a Huffman code are looked up at once.
	jpegLookupBits = 8
)

var (
	errJPEGData  = errors.New("jpeg: damaged image data")
	errJPEGShort = errors.New("jpeg: image data ends early")
)

// jpegHuffman is a Huffman table.
type jpegHuffman struct {
	lookup  [1 << jpegLookupBits]uint16 // length<<8 | value of a short code, or 0
	maxCode [17]int32                   // by length, the last code, or -1
	offset  [17]int32                   // by length, what to add to a code for its index in values
	values  []byte
}

// jpegComponent is one color component of the picture.
type jpegComponent struct {
	id     byte
	h, v   int // sampling factors
	quant  byte
	stride int     // blocks in a row
	dc     []int16 // each block's DC coefficient, still quantized
	seen   bool    // whether a scan held its DC coefficients
	scale  int32   // the DC value of its quantization table
}

// reducedJPEG decodes the DC coefficients of a JPEG.
type reducedJPEG struct {
	data []byte
	pos  int // of the next byte to read

	// The bits read ahead, as the low count bits. The last padding of them are
	// not in the data, which has a marker or its end there.
	bits    uint64
	count   int
	padding int

	width, height   int
	maxH, maxV      int
	mcusX, mcusY    int
	progressive     bool
	restartInterval int
	comps           []jpegComponent
	quantDC         [4]int32
	huff            [2][4]*jpegHuffman // by class (DC, AC) and number
	jfif, adobe     bool
	adobeTransform  byte
}

// decodeReducedJPEG decodes data at an eighth of its size, a started block
// counting as whole. The caller has checked the size its header declares.
func decodeReducedJPEG(data []byte) (image.Image, error) {
	d := &reducedJPEG{data: data}
	if err := d.decode(); err != nil {
		return nil, err
	}
	return d.image()
}

func (d *reducedJPEG) decode() error {
	for {
		marker, ok := d.nextMarker()
		if !ok || marker == 0xD9 { // The end, marked or not.
			break
		}
		if marker == 0xD8 || marker == 0x01 { // No length.
			continue
		}
		if d.pos+2 > len(d.data) {
			return errJPEGShort
		}
		length := int(binary.BigEndian.Uint16(d.data[d.pos:]))
		if length < 2 || d.pos+length > len(d.data) {
			return errJPEGShort
		}
		segment := d.data[d.pos+2 : d.pos+length]
		d.pos += length
		if err := d.segment(marker, segment); err != nil {
			return err
		}
	}
	if len(d.comps) == 0 {
		return errJPEGShort
	}
	for i := range d.comps {
		c := &d.comps[i]
		if !c.seen {
			return errJPEGShort
		}
		if d.progressive {
			c.scale = d.quantDC[c.quant]
		}
	}
	return nil
}

// nextMarker moves past the next marker and returns it. What comes before it,
// such as a scan that is not needed, is skipped.
func (d *reducedJPEG) nextMarker() (byte, bool) {
	for {
		i := bytes.IndexByte(d.data[d.pos:], 0xFF)
		if i < 0 || d.pos+i+1 >= len(d.data) {
			return 0, false
		}
		marker := d.data[d.pos+i+1]
		if marker == 0xFF { // A fill byte.
			d.pos += i + 1
			continue
		}
		d.pos += i + 2
		if marker != 0 && !isRestart(marker) { // 0 is an escaped 0xFF in a scan.
			return marker, true
		}
	}
}

func isRestart(marker byte) bool { return marker >= 0xD0 && marker <= 0xD7 }

func (d *reducedJPEG) segment(marker byte, s []byte) error {
	switch marker {
	case 0xC0, 0xC1, 0xC2:
		d.progressive = marker == 0xC2
		return d.startOfFrame(s)
	case 0xC4:
		return d.huffmanTables(s)
	case 0xDB:
		return d.quantTables(s)
	case 0xDD:
		if len(s) != 2 {
			return errJPEGData
		}
		d.restartInterval = int(binary.BigEndian.Uint16(s))
	case 0xDA:
		return d.scan(s)
	case 0xE0:
		d.jfif = d.jfif || bytes.HasPrefix(s, []byte("JFIF\x00"))
	case 0xEE:
		if len(s) >= 12 && bytes.HasPrefix(s, []byte("Adobe")) {
			d.adobe, d.adobeTransform = true, s[11]
		}
	case 0xC3, 0xC5, 0xC6, 0xC7, 0xC9, 0xCA, 0xCB, 0xCD, 0xCE, 0xCF:
		return fmt.Errorf("jpeg: unsupported coding %#x", marker)
	}
	return nil
}

func (d *reducedJPEG) startOfFrame(s []byte) error {
	if len(d.comps) > 0 || len(s) < 6 || len(s) != 6+3*int(s[5]) {
		return errJPEGData
	}
	n := int(s[5])
	if s[0] != 8 || (n != 1 && n != 3 && n != 4) {
		return errors.New("jpeg: unsupported precision or number of components")
	}
	d.height, d.width = int(binary.BigEndian.Uint16(s[1:])), int(binary.BigEndian.Uint16(s[3:]))
	if d.width == 0 || d.height == 0 {
		return errJPEGData
	}
	comps := new([4]jpegComponent)[:n]
	for i := range comps {
		c := &comps[i]
		c.id, c.h, c.v, c.quant = s[6+3*i], int(s[7+3*i]>>4), int(s[7+3*i]&15), s[8+3*i]
		if n == 1 { // Its one component is never interleaved, so its factors mean nothing.
			c.h, c.v = 1, 1
		}
		if c.h < 1 || c.h > 4 || c.v < 1 || c.v > 4 || c.quant > 3 {
			return errJPEGData
		}
		d.maxH, d.maxV = max(d.maxH, c.h), max(d.maxV, c.v)
	}
	d.mcusX = ceilDiv(d.width, jpegBlockSize*d.maxH)
	d.mcusY = ceilDiv(d.height, jpegBlockSize*d.maxV)
	blocks := 0
	for _, c := range comps {
		blocks += d.mcusX * c.h * d.mcusY * c.v
	}
	// Every block takes a bit at least, so a small file cannot make this
	// allocate for a large picture it does not hold.
	if blocks/8 > len(d.data) {
		return errJPEGShort
	}
	for i := range comps {
		c := &comps[i]
		c.stride = d.mcusX * c.h
		c.dc = make([]int16, c.stride*d.mcusY*c.v)
	}
	d.comps = comps
	return nil
}

func (d *reducedJPEG) quantTables(s []byte) error {
	const narrow, wide = 1 + 64, 1 + 128 // One byte to a value, or two.
	for len(s) >= narrow {
		id, size, dc := s[0]&15, narrow, int32(s[1])
		if s[0]>>4 != 0 {
			if len(s) < wide {
				return errJPEGData
			}
			size, dc = wide, int32(binary.BigEndian.Uint16(s[1:]))
		}
		if id > 3 {
			return errJPEGData
		}
		d.quantDC[id] = dc
		s = s[size:]
	}
	if len(s) > 0 {
		return errJPEGData
	}
	return nil
}

func (d *reducedJPEG) huffmanTables(s []byte) error {
	for len(s) > 0 {
		if len(s) < 17 || s[0]>>4 > 1 || s[0]&15 > 3 {
			return errJPEGData
		}
		total := 0
		for _, n := range s[1:17] {
			total += int(n)
		}
		if total > 256 || len(s) < 17+total {
			return errJPEGData
		}
		h := &jpegHuffman{values: s[17 : 17+total]}
		code, index := int32(0), int32(0)
		for length := 1; length <= 16; length++ {
			n := int32(s[length])
			h.offset[length] = index - code
			h.maxCode[length] = -1
			if n > 0 {
				if code+n > 1<<length {
					return errJPEGData
				}
				h.maxCode[length] = code + n - 1
			}
			for range n {
				if spare := jpegLookupBits - length; spare >= 0 {
					for low := range 1 << spare {
						h.lookup[int(code)<<spare|low] = uint16(length)<<8 | uint16(h.values[index]) // #nosec G115 -- length is at most 16
					}
				}
				code++
				index++
			}
			code <<= 1
		}
		d.huff[s[0]>>4][s[0]&15] = h
		s = s[17+total:]
	}
	return nil
}

// fill reads ahead until it holds more than 48 bits, enough for a code and the
// bits after it.
func (d *reducedJPEG) fill() {
	for d.count <= 48 {
		b := byte(0)
		switch {
		case d.pos >= len(d.data):
			d.padding += 8
		case d.data[d.pos] != 0xFF:
			b = d.data[d.pos]
			d.pos++
		case d.pos+1 < len(d.data) && d.data[d.pos+1] == 0: // An escaped 0xFF.
			b = 0xFF
			d.pos += 2
		default: // A marker: the data ends here.
			d.padding += 8
		}
		d.bits = d.bits<<8 | uint64(b)
		d.count += 8
	}
}

// take returns the next n bits, at most 16, which fill has read.
func (d *reducedJPEG) take(n int) int32 {
	d.count -= n
	return int32(d.bits>>d.count) & (1<<n - 1) // #nosec G115 -- masked to 16 bits
}

// symbol decodes the next Huffman code. At least 32 bits are left for take.
func (d *reducedJPEG) symbol(h *jpegHuffman) (byte, error) {
	if d.count < 48 {
		d.fill()
	}
	if entry := h.lookup[byte(d.bits>>(d.count-jpegLookupBits))]; entry != 0 { // #nosec G115 -- the low 8 bits are meant
		d.count -= int(entry >> 8)
		return byte(entry), nil // #nosec G115 -- the low 8 bits are meant
	}
	next := int32(d.bits>>(d.count-16)) & 0xFFFF // #nosec G115 -- masked to 16 bits
	for length := jpegLookupBits + 1; length <= 16; length++ {
		if code := next >> (16 - length); code <= h.maxCode[length] {
			d.count -= length
			return h.values[code+h.offset[length]], nil
		}
	}
	return 0, errJPEGData
}

// scanComponent is a component as a scan names it.
type scanComponent struct {
	*jpegComponent
	dcTable, acTable *jpegHuffman
	previous         int32 // the DC coefficient of the block before
}

// scan decodes the DC coefficients of a scan, or leaves one that holds none.
func (d *reducedJPEG) scan(s []byte) error {
	// A scan of no components would pass over the whole picture without using
	// up any data, so a small file could repeat it for hours.
	if len(s) < 4 || s[0] < 1 || len(s) != 4+2*int(s[0]) || int(s[0]) > len(d.comps) {
		return errJPEGData
	}
	low, refine := 0, false
	if d.progressive {
		selection := s[len(s)-3:]
		if selection[0] != 0 { // No DC coefficients; nextMarker skips it.
			return nil
		}
		low, refine = int(selection[2]&15), selection[2]>>4 != 0
	}
	comps, err := d.scanComponents(s[1:len(s)-3], refine)
	if err != nil {
		return err
	}

	d.bits, d.count, d.padding = 0, 0, 0
	mcusX, mcusY := d.mcusX, d.mcusY
	single := len(comps) == 1
	if single { // Not interleaved: only the blocks that hold pixels are there.
		mcusX = ceilDiv(ceilDiv(d.width*comps[0].h, d.maxH), jpegBlockSize)
		mcusY = ceilDiv(ceilDiv(d.height*comps[0].v, d.maxV), jpegBlockSize)
	}
	for mcu := range mcusX * mcusY {
		if d.restartInterval > 0 && mcu > 0 && mcu%d.restartInterval == 0 {
			if err := d.restart(comps); err != nil {
				return err
			}
		}
		for i := range comps {
			c := &comps[i]
			h, v := c.h, c.v
			if single {
				h, v = 1, 1
			}
			x, y := mcu%mcusX*h, mcu/mcusX*v
			for block := range h * v {
				if err := d.block(c, &c.dc[(y+block/h)*c.stride+x+block%h], low, refine); err != nil {
					return err
				}
			}
		}
		if d.count < d.padding {
			return errJPEGShort
		}
	}
	for i := range comps {
		comps[i].seen = true
		// A file may replace the table for a later scan. As in image/jpeg, a
		// sequential scan takes the table it finds, and a progressive picture
		// the last one, since its scans refine each other.
		comps[i].scale = d.quantDC[comps[i].quant]
	}
	return nil
}

// scanComponents returns the components a scan names, two bytes to each.
func (d *reducedJPEG) scanComponents(s []byte, refine bool) ([]scanComponent, error) {
	var comps []scanComponent
	for ; len(s) >= 2; s = s[2:] {
		i := slices.IndexFunc(d.comps, func(c jpegComponent) bool { return c.id == s[0] })
		dc, ac := s[1]>>4, s[1]&15
		if i < 0 || dc > 3 || ac > 3 {
			return nil, errJPEGData
		}
		if slices.ContainsFunc(comps, func(c scanComponent) bool { return c.jpegComponent == &d.comps[i] }) {
			return nil, errJPEGData
		}
		c := scanComponent{jpegComponent: &d.comps[i], dcTable: d.huff[0][dc], acTable: d.huff[1][ac]}
		if (!refine && c.dcTable == nil) || (!d.progressive && c.acTable == nil) {
			return nil, errJPEGData
		}
		comps = append(comps, c)
	}
	return comps, nil
}

// block decodes the DC coefficient of the next block into dc, or refines it by
// one bit, and passes over the rest of the block that a sequential file has there.
func (d *reducedJPEG) block(c *scanComponent, dc *int16, low int, refine bool) error {
	if refine {
		if d.count < 1 {
			d.fill()
		}
		*dc |= int16(d.take(1) << low) // #nosec G115 -- overflow only shows a wrong color
		return nil
	}
	size, err := d.symbol(c.dcTable)
	if err != nil {
		return err
	}
	if size > 15 {
		return errJPEGData
	}
	if size > 0 {
		value := d.take(int(size))
		if value < 1<<(size-1) {
			value += -1<<size + 1
		}
		c.previous += value
	}
	*dc = int16(c.previous << low) // #nosec G115 -- a damaged file's overflow only shows a wrong color
	if d.progressive {
		return nil
	}
	for i := 1; i < 64; i++ {
		symbol, err := d.symbol(c.acTable)
		if err != nil {
			return err
		}
		run, size := int(symbol>>4), int(symbol&15)
		if size == 0 && run != 15 { // No more in this block.
			break
		}
		i += run
		d.count -= size
	}
	return nil
}

// restart moves past the restart marker that is due.
func (d *reducedJPEG) restart(comps []scanComponent) error {
	i := bytes.IndexByte(d.data[d.pos:], 0xFF)
	for i >= 0 && d.pos+i+1 < len(d.data) && d.data[d.pos+i+1] == 0xFF {
		i++
	}
	if i < 0 || d.pos+i+1 >= len(d.data) || !isRestart(d.data[d.pos+i+1]) {
		return errJPEGData
	}
	d.pos += i + 2
	d.bits, d.count, d.padding = 0, 0, 0
	for i := range comps {
		comps[i].previous = 0
	}
	return nil
}

// image returns the picture the DC coefficients make, a pixel for each 8 x 8.
func (d *reducedJPEG) image() (image.Image, error) {
	if len(d.comps) == 4 && !d.adobe {
		return nil, errors.New("jpeg: four components of unknown colors")
	}
	img := image.NewRGBA(image.Rect(0, 0, ceilDiv(d.width, jpegBlockSize), ceilDiv(d.height, jpegBlockSize)))
	var s [4]byte
	for y := range img.Rect.Dy() {
		row := img.Pix[y*img.Stride:]
		for x := range img.Rect.Dx() {
			for i := range d.comps {
				c := &d.comps[i]
				dc := int32(c.dc[y*c.v/d.maxV*c.stride+x*c.h/d.maxH])
				// The DC coefficient is 8 times the average, which is stored less 128.
				s[i] = byte(min(max(dc*c.scale/8+128, 0), 255)) // #nosec G115 -- clamped
			}
			r, g, b := d.rgb(s)
			copy(row[4*x:], []byte{r, g, b, 0xFF})
		}
	}
	return img, nil
}

// rgb converts a pixel's components to RGB, by the rules image/jpeg follows.
func (d *reducedJPEG) rgb(s [4]byte) (r, g, b byte) {
	switch len(d.comps) {
	case 1:
		return s[0], s[0], s[0]
	case 3:
		named := d.comps[0].id == 'R' && d.comps[1].id == 'G' && d.comps[2].id == 'B'
		if !d.jfif && (named || (d.adobe && d.adobeTransform == 0)) {
			return s[0], s[1], s[2]
		}
		return color.YCbCrToRGB(s[0], s[1], s[2])
	default: // CMYK, or YCbCrK, which Adobe stores inverted.
		if d.adobeTransform != 0 {
			r, g, b = color.YCbCrToRGB(s[0], s[1], s[2])
			return color.CMYKToRGB(r, g, b, 255-s[3])
		}
		return color.CMYKToRGB(255-s[0], 255-s[1], 255-s[2], 255-s[3])
	}
}

func ceilDiv(a, b int) int { return (a + b - 1) / b }
