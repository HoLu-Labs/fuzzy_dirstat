package imagepages

import (
	"encoding/binary"
	"io"

	"golang.org/x/image/ccitt"
	"golang.org/x/image/tiff"
)

// validFaxStrips recognizes the one-bit grayscale, strip-based TIFFs common
// in faxed documents. The TIFF decoder first decodes the same CCITT stream,
// then expands each valid bit to a gray pixel. Counting can discard those
// bits. For any unrecognized layout or decode failure the caller runs the
// regular decoder, which also preserves its exact error reporting.
func validFaxStrips(data []byte, p tiffPage) bool {
	if p.compression != 3 && p.compression != 4 {
		return false
	}
	var order binary.ByteOrder = binary.LittleEndian
	if data[0] == 'M' {
		order = binary.BigEndian
	}
	view := newIFDView(data, order, p.ifdOffset)
	if _, err := tiff.DecodeConfig(view); err != nil {
		return false
	}

	// walkTIFF already checked the bounds of this directory.
	dir := data[p.ifdOffset:]
	var offsets, counts tiffValues
	fillOrder := ccitt.MSB
	rowsPerStrip := p.height
	for i := 0; i < int(order.Uint16(dir)); i++ {
		e := dir[2+12*i:][:12]
		tag := order.Uint16(e)
		switch tag {
		case 258, 262, 266, 278, 317: // bits, photometric, fill order, rows per strip, predictor
			v, ok := ifdUint(e, order, order.Uint16(e[2:]), order.Uint32(e[4:]))
			if !ok {
				return false
			}
			switch tag {
			case 258:
				if v != 1 {
					return false
				}
			case 262:
				if v > 1 { // only WhiteIsZero and BlackIsZero
					return false
				}
			case 266:
				if v == 2 {
					fillOrder = ccitt.LSB
				}
			case 278:
				if v > 0 {
					rowsPerStrip = int(min(v, uint32(p.height)))
				}
			case 317:
				if v != 1 {
					return false
				}
			}
		case 273: // StripOffsets
			offsets = stripValues(data, e, order)
		case 279: // StripByteCounts
			counts = stripValues(data, e, order)
		case 322: // TileWidth
			return false
		}
	}
	strips := (p.height-1)/rowsPerStrip + 1
	if offsets.len() < strips || counts.len() < strips {
		return false
	}
	format := ccitt.Group4
	if p.compression == 3 {
		format = ccitt.Group3
	}
	for i := 0; i < strips; i++ {
		rows := min(rowsPerStrip, p.height-i*rowsPerStrip)
		reader := io.NewSectionReader(view, offsets.at(i, order), counts.at(i, order))
		// Read through the end marker, including compressed data in the last row.
		// Inverting the decoded colors cannot change validity or output length.
		n, err := io.Copy(io.Discard, ccitt.NewReader(reader, fillOrder, format, p.width, rows, nil))
		if err != nil || n != (int64(p.width)+7)/8*int64(rows) {
			return false
		}
	}
	return true
}

// TIFF SHORT/LONG arrays occupy the entry itself up to four bytes, then
// move out of line. Keep a view so a strip table costs no extra allocation.
type tiffValues struct {
	data []byte
	size int
}

func stripValues(data, entry []byte, order binary.ByteOrder) tiffValues {
	size := 2
	switch order.Uint16(entry[2:]) {
	case 3: // SHORT
	case 4: // LONG
		size = 4
	default:
		return tiffValues{}
	}
	n := uint64(order.Uint32(entry[4:])) * uint64(size)
	values := entry[8:]
	if n > 4 {
		off := uint64(order.Uint32(values))
		if off+n > uint64(len(data)) {
			return tiffValues{}
		}
		values = data[off:]
	}
	return tiffValues{data: values[:n], size: size}
}

func (v tiffValues) len() int { return len(v.data) / max(v.size, 1) }

func (v tiffValues) at(i int, order binary.ByteOrder) int64 {
	b := v.data[i*v.size:]
	if v.size == 2 {
		return int64(order.Uint16(b))
	}
	return int64(order.Uint32(b))
}
