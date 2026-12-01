package imagepages

import (
	"encoding/binary"
)

// A PNG or JPEG declares its physical resolution, when it declares one, in
// a small header the standard decoders do not surface: PNG in the pHYs
// chunk (pixels per metre), JPEG in an EXIF block (a TIFF directory with
// the same resolution tags a TIFF page carries) or a JFIF APP0 segment.
// This file reads those headers and nothing else of the file, so a
// malformed one yields "no resolution" rather than an error: the image is
// decoded separately, and a page without a declared size is a normal case.

const (
	pngSignatureLen = 8
	pngChunkPHYs    = "pHYs"
	pngChunkIDAT    = "IDAT"
	pngUnitMetre    = 1

	jpegMarkerSOI  = 0xD8
	jpegMarkerEOI  = 0xD9
	jpegMarkerSOS  = 0xDA
	jpegMarkerAPP0 = 0xE0
	jpegMarkerAPP1 = 0xE1
	jfifUnitInch   = 1
	jfifUnitCm     = 2

	// resolutionScanLimit bounds how far into a file the JPEG walk goes
	// looking for headers, which always precede the image data.
	resolutionScanLimit = 1 << 20
)

// declaredDPI returns the resolution a PNG or JPEG declares in dots per
// inch, (0, 0) when it declares none or the declaration is unitless.
func declaredDPI(data []byte, mime string) (float64, float64) {
	switch mime {
	case "image/png":
		return pngDPI(data)
	case "image/jpeg":
		return jpegDPI(data)
	}
	return 0, 0
}

// pngDPI reads the pHYs chunk, which must precede the first IDAT.
func pngDPI(data []byte) (float64, float64) {
	pos := pngSignatureLen
	for pos+8 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		typ := string(data[pos+4 : pos+8])
		body := pos + 8
		if length < 0 || body+length+4 > len(data) {
			return 0, 0
		}
		switch typ {
		case pngChunkPHYs:
			if length != 9 || data[body+8] != pngUnitMetre {
				return 0, 0
			}
			x := float64(binary.BigEndian.Uint32(data[body:body+4])) * 0.0254
			y := float64(binary.BigEndian.Uint32(data[body+4:body+8])) * 0.0254
			if x <= 0 || y <= 0 {
				return 0, 0
			}
			return x, y
		case pngChunkIDAT:
			return 0, 0
		}
		pos = body + length + 4 // skip the CRC
	}
	return 0, 0
}

// jpegDPI walks the segments before the scan. An EXIF resolution wins over
// a JFIF one because JFIF density is often the placeholder 1x1 "aspect
// ratio only" or a fixed 72, while EXIF is what the scanner or camera
// actually recorded; both are honoured when present, EXIF first.
func jpegDPI(data []byte) (float64, float64) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != jpegMarkerSOI {
		return 0, 0
	}
	var jfifX, jfifY float64
	pos := 2
	limit := min(len(data), resolutionScanLimit)
	for pos+4 <= limit {
		if data[pos] != 0xFF {
			return jfifX, jfifY
		}
		marker := data[pos+1]
		if marker == 0xFF { // fill byte
			pos++
			continue
		}
		if marker == jpegMarkerSOS || marker == jpegMarkerEOI {
			return jfifX, jfifY
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) { // standalone
			pos += 2
			continue
		}
		length := int(binary.BigEndian.Uint16(data[pos+2 : pos+4]))
		if length < 2 || pos+2+length > len(data) {
			return jfifX, jfifY
		}
		body := data[pos+4 : pos+2+length]
		switch marker {
		case jpegMarkerAPP1:
			if len(body) > 6 && string(body[:6]) == "Exif\x00\x00" {
				if x, y := exifDPI(body[6:]); x > 0 && y > 0 {
					return x, y
				}
			}
		case jpegMarkerAPP0:
			if len(body) >= 14 && string(body[:5]) == "JFIF\x00" {
				x := float64(binary.BigEndian.Uint16(body[8:10]))
				y := float64(binary.BigEndian.Uint16(body[10:12]))
				switch body[7] {
				case jfifUnitInch:
					jfifX, jfifY = x, y
				case jfifUnitCm:
					jfifX, jfifY = x*2.54, y*2.54
				}
				if jfifX <= 0 || jfifY <= 0 {
					jfifX, jfifY = 0, 0
				}
			}
		}
		pos += 2 + length
	}
	return jfifX, jfifY
}

// exifDPI reads the resolution tags of the first directory of the TIFF
// structure an EXIF block embeds. Offsets in it are relative to its own
// start, so it is walked as a file of its own.
func exifDPI(tiff []byte) (float64, float64) {
	if len(tiff) < 8 {
		return 0, 0
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0, 0
	}
	if order.Uint16(tiff[2:4]) != 42 {
		return 0, 0
	}
	off := uint64(order.Uint32(tiff[4:8]))
	if off+2 > uint64(len(tiff)) {
		return 0, 0
	}
	n := uint64(order.Uint16(tiff[off : off+2]))
	entries := off + 2
	if entries+n*12 > uint64(len(tiff)) {
		return 0, 0
	}
	var xRes, yRes float64
	var unit uint32 = resolutionUnitInch // the TIFF default when the tag is absent
	for i := uint64(0); i < n; i++ {
		e := tiff[entries+i*12 : entries+i*12+12]
		tag := order.Uint16(e[0:2])
		typ := order.Uint16(e[2:4])
		count := order.Uint32(e[4:8])
		switch tag {
		case tagResolutionUnit:
			if v, ok := ifdUint(e, order, typ, count); ok {
				unit = v
			}
		case tagXResolution, tagYResolution:
			v, ok := ifdRational(tiff, e, order, typ, count)
			if !ok {
				continue
			}
			if tag == tagXResolution {
				xRes = v
			} else {
				yRes = v
			}
		}
	}
	return resolutionDPI(xRes, yRes, unit)
}
