package imagepages

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"golang.org/x/image/tiff"
)

// A TIFF is a chain of image file directories (IFDs), one per page, each a
// table of tagged values with absolute offsets into the file. The standard
// decoder reads only the first IFD and offers no way to pick another, so
// this file walks the chain itself and decodes page k by handing the decoder
// a view of the untouched upload whose header points at IFD k. Nothing is
// copied and the stored original stays byte-exact.

// TIFF tags read here (TIFF 6.0, section 8).
const (
	tagNewSubfileType = 254
	tagImageWidth     = 256
	tagImageLength    = 257
	tagCompression    = 259
	tagXResolution    = 282
	tagYResolution    = 283
	tagResolutionUnit = 296

	// NewSubfileType bits: a reduced-resolution copy (a thumbnail) and a
	// transparency mask are not pages.
	subfileReduced = 1 << 0
	subfileMask    = 1 << 2

	resolutionUnitInch = 2
	resolutionUnitCm   = 3

	// maxIFDs bounds the chain walk on a malformed or hostile file.
	maxIFDs = 100_000
)

// tiffCompressionNames covers the schemes the decoder refuses, so the 400
// names the cause instead of a number.
var tiffCompressionNames = map[uint32]string{
	2:     "CCITT modified Huffman",
	6:     "old-style JPEG",
	7:     "JPEG",
	34712: "JPEG 2000",
}

// tiffDecoderSupports lists the compression values golang.org/x/image/tiff
// decodes: none, CCITT Group 3 and 4, LZW, Deflate (both registrations)
// and PackBits.
func tiffDecoderSupports(compression uint32) bool {
	switch compression {
	case 0, 1, 3, 4, 5, 8, 32946, 32773:
		return true
	}
	return false
}

// tiffPage is what the walk learns about one page before decoding it.
type tiffPage struct {
	ifdOffset   uint32
	width       int
	height      int
	compression uint32
	subfileType uint32
	// xDPI and yDPI are the declared resolution in dots per inch, 0 when
	// the file declares none (or declares it unitless).
	xDPI, yDPI float64
}

// walkTIFF parses the header and every IFD, returning the pages in file
// order with thumbnails and masks left out.
func walkTIFF(data []byte) ([]tiffPage, error) {
	if len(data) < 8 {
		return nil, fmt.Errorf("%w: tiff header truncated", extraction.ErrMalformedDocument)
	}
	var order binary.ByteOrder
	switch string(data[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return nil, fmt.Errorf("%w: not a tiff byte-order mark", extraction.ErrMalformedDocument)
	}
	switch magic := order.Uint16(data[2:4]); magic {
	case 42:
	case 43:
		return nil, fmt.Errorf("%w: BigTIFF is not supported", extraction.ErrMalformedDocument)
	default:
		return nil, fmt.Errorf("%w: tiff magic %d", extraction.ErrMalformedDocument, magic)
	}

	var pages []tiffPage
	seen := map[uint32]bool{}
	next := order.Uint32(data[4:8])
	for next != 0 {
		if seen[next] || len(seen) >= maxIFDs {
			return nil, fmt.Errorf("%w: tiff directory chain loops", extraction.ErrMalformedDocument)
		}
		seen[next] = true
		p, following, err := readIFD(data, order, next)
		if err != nil {
			return nil, err
		}
		if p.subfileType&(subfileReduced|subfileMask) == 0 {
			pages = append(pages, p)
		}
		next = following
	}
	if len(pages) == 0 {
		return nil, fmt.Errorf("%w: tiff has no image directories", extraction.ErrMalformedDocument)
	}
	return pages, nil
}

// readIFD parses the directory at off and returns it with the offset of
// the next one (0 at the end of the chain).
func readIFD(data []byte, order binary.ByteOrder, off uint32) (tiffPage, uint32, error) {
	malformed := func(what string) (tiffPage, uint32, error) {
		return tiffPage{}, 0, fmt.Errorf("%w: tiff directory at %d: %s", extraction.ErrMalformedDocument, off, what)
	}
	if uint64(off)+2 > uint64(len(data)) {
		return malformed("offset past end of file")
	}
	n := uint64(order.Uint16(data[off : off+2]))
	entries := uint64(off) + 2
	end := entries + n*12 + 4
	if end > uint64(len(data)) {
		return malformed("truncated")
	}
	p := tiffPage{ifdOffset: off}
	var xRes, yRes float64
	var unit uint32 = resolutionUnitInch // the TIFF default when the tag is absent
	for i := uint64(0); i < n; i++ {
		e := data[entries+i*12 : entries+i*12+12]
		tag := order.Uint16(e[0:2])
		typ := order.Uint16(e[2:4])
		count := order.Uint32(e[4:8])
		switch tag {
		case tagNewSubfileType, tagImageWidth, tagImageLength, tagCompression, tagResolutionUnit:
			v, ok := ifdUint(e, order, typ, count)
			if !ok {
				return malformed(fmt.Sprintf("tag %d has an unexpected type %d", tag, typ))
			}
			switch tag {
			case tagNewSubfileType:
				p.subfileType = v
			case tagImageWidth:
				p.width = int(v)
			case tagImageLength:
				p.height = int(v)
			case tagCompression:
				p.compression = v
			case tagResolutionUnit:
				unit = v
			}
		case tagXResolution, tagYResolution:
			v, ok := ifdRational(data, e, order, typ, count)
			if !ok {
				return malformed(fmt.Sprintf("tag %d is not a rational", tag))
			}
			if tag == tagXResolution {
				xRes = v
			} else {
				yRes = v
			}
		}
	}
	if p.width <= 0 || p.height <= 0 {
		return malformed("image has no size")
	}
	p.xDPI, p.yDPI = resolutionDPI(xRes, yRes, unit)
	return p, order.Uint32(data[end-4 : end]), nil
}

// resolutionDPI converts a declared XResolution/YResolution pair to dots
// per inch by its ResolutionUnit, or to (0, 0) when the pair is unitless,
// absent or not positive on both axes.
func resolutionDPI(xRes, yRes float64, unit uint32) (float64, float64) {
	switch unit {
	case resolutionUnitInch:
	case resolutionUnitCm:
		xRes, yRes = xRes*2.54, yRes*2.54
	default:
		return 0, 0
	}
	if xRes <= 0 || yRes <= 0 {
		return 0, 0
	}
	return xRes, yRes
}

// ifdUint reads a single SHORT or LONG value, which the entry holds inline.
func ifdUint(e []byte, order binary.ByteOrder, typ uint16, count uint32) (uint32, bool) {
	if count != 1 {
		return 0, false
	}
	switch typ {
	case 3: // SHORT, left-justified in the 4-byte value field
		return uint32(order.Uint16(e[8:10])), true
	case 4: // LONG
		return order.Uint32(e[8:12]), true
	}
	return 0, false
}

// ifdRational reads a RATIONAL (two LONGs, numerator then denominator),
// which never fits inline and so lives at the offset the entry holds.
func ifdRational(data, e []byte, order binary.ByteOrder, typ uint16, count uint32) (float64, bool) {
	if typ != 5 || count != 1 {
		return 0, false
	}
	off := uint64(order.Uint32(e[8:12]))
	if off+8 > uint64(len(data)) {
		return 0, false
	}
	num := order.Uint32(data[off : off+4])
	den := order.Uint32(data[off+4 : off+8])
	if den == 0 {
		return 0, true
	}
	return float64(num) / float64(den), true
}

// ifdView presents a TIFF whose header points at one chosen directory,
// without copying the file: reads come from the original bytes except for
// the four bytes of the first-IFD offset. The decoder uses it as an
// io.ReaderAt, so absolute strip and tile offsets keep resolving.
type ifdView struct {
	data   []byte
	header [8]byte
	pos    int64
}

func newIFDView(data []byte, order binary.ByteOrder, ifdOffset uint32) *ifdView {
	v := &ifdView{data: data}
	copy(v.header[:], data[:8])
	order.PutUint32(v.header[4:8], ifdOffset)
	return v
}

func (v *ifdView) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(v.data)) {
		return 0, io.EOF
	}
	n := copy(p, v.data[off:])
	for i := int64(4); i < 8; i++ {
		if i >= off && i < off+int64(n) {
			p[i-off] = v.header[i]
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (v *ifdView) Read(p []byte) (int, error) {
	n, err := v.ReadAt(p, v.pos)
	v.pos += int64(n)
	return n, err
}

// decodeTIFFPage decodes one page listed by walkTIFF.
func decodeTIFFPage(data []byte, p tiffPage) (image.Image, error) {
	if !tiffDecoderSupports(p.compression) {
		name := tiffCompressionNames[p.compression]
		if name == "" {
			name = fmt.Sprintf("scheme %d", p.compression)
		}
		return nil, fmt.Errorf("%w: unsupported tiff compression: %s", extraction.ErrMalformedDocument, name)
	}
	var order binary.ByteOrder = binary.LittleEndian
	if data[0] == 'M' {
		order = binary.BigEndian
	}
	img, err := tiff.Decode(newIFDView(data, order, p.ifdOffset))
	if err != nil {
		var unsupported tiff.UnsupportedError
		if errors.As(err, &unsupported) {
			return nil, fmt.Errorf("%w: unsupported tiff feature: %v", extraction.ErrMalformedDocument, err)
		}
		return nil, fmt.Errorf("%w: decode tiff: %v", extraction.ErrMalformedDocument, err)
	}
	return img, nil
}
