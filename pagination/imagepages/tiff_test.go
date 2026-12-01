package imagepages

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"os"
	"strings"
	"testing"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"golang.org/x/image/tiff"
)

// testPage describes one directory of a hand-built TIFF: uncompressed 8-bit
// gray, one strip, filled with a single value so a decode can be checked.
type testPage struct {
	w, h        int
	fill        uint8
	xRes, yRes  uint32 // per unit; 0 omits the resolution tags
	unit        uint16 // 0 omits the tag (the TIFF default is inches)
	subfile     uint32
	compression uint16 // 0 means uncompressed (1)
}

// buildTIFF writes the pages as a little-endian multi-page TIFF: pixel data
// then its directory, page after page, each directory pointing at the next.
func buildTIFF(t *testing.T, pages ...testPage) []byte {
	t.Helper()
	le := binary.LittleEndian
	var buf bytes.Buffer
	buf.Write([]byte("II"))
	binary.Write(&buf, le, uint16(42))
	binary.Write(&buf, le, uint32(0)) // first IFD offset, patched below
	prevNext := int64(4)
	for _, p := range pages {
		stripOff := uint32(buf.Len())
		buf.Write(bytes.Repeat([]byte{p.fill}, p.w*p.h))
		var resOff uint32
		if p.xRes > 0 {
			resOff = uint32(buf.Len())
			binary.Write(&buf, le, []uint32{p.xRes, 1, p.yRes, 1})
		}
		type entry struct {
			tag, typ uint16
			count    uint32
			value    uint32
		}
		short := func(tag uint16, v uint16) entry { return entry{tag, 3, 1, uint32(v)} }
		long := func(tag uint16, v uint32) entry { return entry{tag, 4, 1, v} }
		compression := p.compression
		if compression == 0 {
			compression = 1
		}
		entries := []entry{
			long(254, p.subfile), long(256, uint32(p.w)), long(257, uint32(p.h)), short(258, 8), short(259, compression),
			short(262, 1), long(273, stripOff), short(277, 1), long(278, uint32(p.h)), long(279, uint32(p.w*p.h)),
		}
		if p.xRes > 0 {
			entries = append(entries, entry{282, 5, 1, resOff}, entry{283, 5, 1, resOff + 8})
		}
		if p.unit != 0 {
			entries = append(entries, short(296, p.unit))
		}
		ifdOff := uint32(buf.Len())
		le.PutUint32(buf.Bytes()[prevNext:prevNext+4], ifdOff)
		binary.Write(&buf, le, uint16(len(entries)))
		for _, e := range entries {
			binary.Write(&buf, le, e.tag)
			binary.Write(&buf, le, e.typ)
			binary.Write(&buf, le, e.count)
			binary.Write(&buf, le, e.value)
		}
		prevNext = int64(buf.Len())
		binary.Write(&buf, le, uint32(0))
	}
	return buf.Bytes()
}

func TestWalkTIFFListsPagesWithResolutionAndSkipsThumbnails(t *testing.T) {
	data := buildTIFF(t,
		testPage{w: 40, h: 30, fill: 10, xRes: 200, yRes: 200, unit: 2},
		testPage{w: 4, h: 3, fill: 99, subfile: subfileReduced},
		testPage{w: 20, h: 60, fill: 20, xRes: 100, yRes: 100, unit: 3},
		testPage{w: 8, h: 8, fill: 30},
	)
	pages, err := walkTIFF(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 3 {
		t.Fatalf("got %d pages, want 3 (the thumbnail skipped): %+v", len(pages), pages)
	}
	if p := pages[0]; p.width != 40 || p.height != 30 || p.xDPI != 200 || p.yDPI != 200 || p.compression != 1 {
		t.Errorf("page 1 = %+v", p)
	}
	if p := pages[1]; p.width != 20 || p.height != 60 || p.xDPI != 254 || p.yDPI != 254 {
		t.Errorf("page 2 (100 per cm) = %+v, want 254 dpi", p)
	}
	if p := pages[2]; p.width != 8 || p.xDPI != 0 || p.yDPI != 0 {
		t.Errorf("page 3 (no resolution) = %+v", p)
	}
}

func TestDecodeTIFFPageDecodesTheChosenDirectory(t *testing.T) {
	data := buildTIFF(t,
		testPage{w: 40, h: 30, fill: 10},
		testPage{w: 20, h: 60, fill: 20},
		testPage{w: 8, h: 8, fill: 30},
	)
	orig := append([]byte{}, data...)
	pages, err := walkTIFF(data)
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range pages {
		img, err := decodeTIFFPage(data, p)
		if err != nil {
			t.Fatalf("page %d: %v", i+1, err)
		}
		b := img.Bounds()
		if b.Dx() != p.width || b.Dy() != p.height {
			t.Errorf("page %d decoded %dx%d, want %dx%d", i+1, b.Dx(), b.Dy(), p.width, p.height)
		}
		gray, ok := img.(*image.Gray)
		if !ok {
			t.Fatalf("page %d decoded as %T", i+1, img)
		}
		want := uint8(10 * (i + 1))
		if gray.Pix[0] != want || gray.Pix[len(gray.Pix)-1] != want {
			t.Errorf("page %d pixels %d..%d, want %d: the view decoded another directory", i+1, gray.Pix[0], gray.Pix[len(gray.Pix)-1], want)
		}
	}
	// The upload is untouched by the view.
	if !bytes.Equal(data, orig) {
		t.Error("decoding through the view modified the upload")
	}
}

func TestDecodeTIFFPageAgreesWithTheStandardDecoder(t *testing.T) {
	// A file written by the standard encoder (Deflate, RGBA) walks to one
	// page and decodes through the view exactly as it does directly.
	src := image.NewRGBA(image.Rect(0, 0, 33, 17))
	for i := range src.Pix {
		src.Pix[i] = uint8(i * 7)
	}
	var buf bytes.Buffer
	if err := tiff.Encode(&buf, src, &tiff.Options{Compression: tiff.Deflate}); err != nil {
		t.Fatal(err)
	}
	pages, err := walkTIFF(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].width != 33 || pages[0].height != 17 || pages[0].compression != 8 {
		t.Fatalf("pages = %+v", pages)
	}
	viaView, err := decodeTIFFPage(buf.Bytes(), pages[0])
	if err != nil {
		t.Fatal(err)
	}
	direct, err := tiff.Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for y := 0; y < 17; y++ {
		for x := 0; x < 33; x++ {
			if viaView.At(x, y) != direct.At(x, y) {
				t.Fatalf("pixel (%d,%d) differs: %v vs %v", x, y, viaView.At(x, y), direct.At(x, y))
			}
		}
	}
}

func TestWalkTIFFRefusesMalformedFiles(t *testing.T) {
	good := buildTIFF(t, testPage{w: 4, h: 4, fill: 1}, testPage{w: 4, h: 4, fill: 2})
	cases := map[string][]byte{
		"empty":     {},
		"not tiff":  []byte("%PDF-1.4 not a tiff at all"),
		"truncated": good[:len(good)-20],
	}
	big := append([]byte{}, good...)
	binary.LittleEndian.PutUint16(big[2:4], 43)
	cases["bigtiff"] = big
	loop := append([]byte{}, good...)
	// Point the last directory's next-IFD field back at the first directory.
	binary.LittleEndian.PutUint32(loop[len(loop)-4:], binary.LittleEndian.Uint32(loop[4:8]))
	cases["loop"] = loop
	for name, data := range cases {
		if _, err := walkTIFF(data); !errors.Is(err, extraction.ErrMalformedDocument) {
			t.Errorf("%s: err = %v, want ErrMalformedDocument", name, err)
		}
	}
	if _, err := walkTIFF(big); err == nil || !strings.Contains(err.Error(), "BigTIFF") {
		t.Errorf("bigtiff error should say so: %v", err)
	}
}

func TestDecodeTIFFPageNamesUnsupportedCompression(t *testing.T) {
	data := buildTIFF(t, testPage{w: 4, h: 4, fill: 1, compression: 7})
	pages, err := walkTIFF(data)
	if err != nil {
		t.Fatal(err)
	}
	_, err = decodeTIFFPage(data, pages[0])
	if !errors.Is(err, extraction.ErrMalformedDocument) || !strings.Contains(err.Error(), "JPEG") {
		t.Fatalf("err = %v, want a malformed-document error naming JPEG", err)
	}
}

func TestCountTIFFMatchesDecodedLayout(t *testing.T) {
	for _, codec := range []string{"group3", "group4"} {
		data, err := os.ReadFile("testdata/" + codec + ".tif")
		if err != nil {
			t.Fatal(err)
		}
		pages, err := walkTIFF(data)
		if err != nil || len(pages) != 1 || !validFaxStrips(data, pages[0]) {
			t.Fatalf("%s: fixture did not exercise strip validation: %v", codec, err)
		}
		// Both fixtures put the first compressed strip directly after the header.
		broken := bytes.Clone(data)
		clear(broken[8:32])
		if validFaxStrips(broken, pages[0]) {
			t.Fatal("accepted broken " + codec + " stream")
		}
		for _, b := range [][]byte{data, broken} {
			for _, limit := range []int{1, 100} {
				opts := extraction.Options{MaxPageLengthInches: 10, RenderDPI: 200}
				full, _, _, wantErr := Layout(b, "image/tiff", opts, limit)
				n, err := CountTIFF(b, opts, limit)
				if n != len(full) || fmt.Sprint(err) != fmt.Sprint(wantErr) {
					t.Fatalf("%s: count (%d, %v), full layout (%d, %v)", codec, n, err, len(full), wantErr)
				}
			}
		}
	}

	multi := buildTIFF(t, testPage{w: 20, h: 30}, testPage{w: 10, h: 5, subfile: subfileReduced}, testPage{w: 20, h: 70})
	if n, err := CountTIFF(multi, extraction.Options{RenderDPI: 200}, 2); n != 2 || err != nil {
		t.Fatalf("multi-frame fallback: %d pages, %v", n, err)
	}
}
