package imagepages

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// withPHYs inserts a pHYs chunk declaring dpi after the IHDR of an encoded
// PNG, as an image editor or scanner would have written it.
func withPHYs(t *testing.T, png []byte, dpi float64, unit byte) []byte {
	t.Helper()
	ihdrEnd := pngSignatureLen + 8 + 13 + 4
	ppm := uint32(dpi/0.0254 + 0.5)
	body := make([]byte, 9)
	binary.BigEndian.PutUint32(body[0:4], ppm)
	binary.BigEndian.PutUint32(body[4:8], ppm)
	body[8] = unit
	chunk := make([]byte, 0, 8+9+4)
	chunk = binary.BigEndian.AppendUint32(chunk, 9)
	chunk = append(chunk, pngChunkPHYs...)
	chunk = append(chunk, body...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	out := append([]byte{}, png[:ihdrEnd]...)
	out = append(out, chunk...)
	return append(out, png[ihdrEnd:]...)
}

// plainJPEG encodes a w x h image; Go's encoder writes no JFIF or EXIF.
func plainJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// withSegment splices an APPn segment right after the SOI marker.
func withSegment(jpg []byte, marker byte, body []byte) []byte {
	seg := []byte{0xFF, marker}
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(body)+2))
	seg = append(seg, body...)
	out := append([]byte{}, jpg[:2]...)
	out = append(out, seg...)
	return append(out, jpg[2:]...)
}

func jfifSegment(unit byte, x, y uint16) []byte {
	b := []byte("JFIF\x00\x01\x01")
	b = append(b, unit)
	b = binary.BigEndian.AppendUint16(b, x)
	b = binary.BigEndian.AppendUint16(b, y)
	return append(b, 0, 0) // no thumbnail
}

// exifSegment builds an EXIF block whose IFD0 carries the resolution tags,
// in either byte order, with the rationals stored after the directory.
func exifSegment(order binary.AppendByteOrder, dpi uint32, unit uint16) []byte {
	var tiff []byte
	if order == binary.AppendByteOrder(binary.LittleEndian) {
		tiff = append(tiff, "II"...)
	} else {
		tiff = append(tiff, "MM"...)
	}
	tiff = order.AppendUint16(tiff, 42)
	tiff = order.AppendUint32(tiff, 8)
	tiff = order.AppendUint16(tiff, 3)
	rationals := uint32(8 + 2 + 3*12 + 4)
	entry := func(tag, typ uint16, count, value uint32) {
		tiff = order.AppendUint16(tiff, tag)
		tiff = order.AppendUint16(tiff, typ)
		tiff = order.AppendUint32(tiff, count)
		if typ == 3 {
			tiff = order.AppendUint16(tiff, uint16(value))
			tiff = order.AppendUint16(tiff, 0)
		} else {
			tiff = order.AppendUint32(tiff, value)
		}
	}
	entry(tagXResolution, 5, 1, rationals)
	entry(tagYResolution, 5, 1, rationals+8)
	entry(tagResolutionUnit, 3, 1, uint32(unit))
	tiff = order.AppendUint32(tiff, 0) // next IFD
	for range 2 {
		tiff = order.AppendUint32(tiff, dpi)
		tiff = order.AppendUint32(tiff, 1)
	}
	return append([]byte("Exif\x00\x00"), tiff...)
}

func TestPNGResolutionComesFromPHYs(t *testing.T) {
	plain := grayishPNG(t, 40, 30)
	if x, y := declaredDPI(plain, "image/png"); x != 0 || y != 0 {
		t.Errorf("plain PNG declares %v x %v, want none", x, y)
	}
	x, y := declaredDPI(withPHYs(t, plain, 300, pngUnitMetre), "image/png")
	if x < 299.9 || x > 300.1 || y < 299.9 || y > 300.1 {
		t.Errorf("pHYs 300 DPI read as %v x %v", x, y)
	}
	if x, y := declaredDPI(withPHYs(t, plain, 300, 0), "image/png"); x != 0 || y != 0 {
		t.Errorf("unitless pHYs read as %v x %v, want none", x, y)
	}
	if x, y := declaredDPI(plain[:20], "image/png"); x != 0 || y != 0 {
		t.Errorf("truncated PNG read as %v x %v, want none", x, y)
	}
}

func TestJPEGResolutionComesFromEXIFThenJFIF(t *testing.T) {
	plain := plainJPEG(t, 40, 30)
	if x, y := declaredDPI(plain, "image/jpeg"); x != 0 || y != 0 {
		t.Errorf("plain JPEG declares %v x %v, want none", x, y)
	}
	jfif := withSegment(plain, jpegMarkerAPP0, jfifSegment(jfifUnitInch, 200, 200))
	if x, y := declaredDPI(jfif, "image/jpeg"); x != 200 || y != 200 {
		t.Errorf("JFIF 200 DPI read as %v x %v", x, y)
	}
	cm := withSegment(plain, jpegMarkerAPP0, jfifSegment(jfifUnitCm, 100, 100))
	if x, y := declaredDPI(cm, "image/jpeg"); x != 254 || y != 254 {
		t.Errorf("JFIF 100 dots/cm read as %v x %v, want 254", x, y)
	}
	aspect := withSegment(plain, jpegMarkerAPP0, jfifSegment(0, 1, 1))
	if x, y := declaredDPI(aspect, "image/jpeg"); x != 0 || y != 0 {
		t.Errorf("aspect-only JFIF read as %v x %v, want none", x, y)
	}
	for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		exif := withSegment(jfif, jpegMarkerAPP1, exifSegment(order, 300, resolutionUnitInch))
		if x, y := declaredDPI(exif, "image/jpeg"); x != 300 || y != 300 {
			t.Errorf("%v EXIF 300 DPI over JFIF 200 read as %v x %v", order, x, y)
		}
	}
	exifCm := withSegment(plain, jpegMarkerAPP1, exifSegment(binary.LittleEndian, 100, resolutionUnitCm))
	if x, y := declaredDPI(exifCm, "image/jpeg"); x != 254 || y != 254 {
		t.Errorf("EXIF 100 dots/cm read as %v x %v, want 254", x, y)
	}
	if x, y := declaredDPI(exifCm[:30], "image/jpeg"); x != 0 || y != 0 {
		t.Errorf("truncated JPEG read as %v x %v, want none", x, y)
	}
}

func samplePNG(t *testing.T) []byte {
	t.Helper()
	return grayishPNG(t, 320, 200)
}

func grayishPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	img.Set(10, 10, color.Black)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
