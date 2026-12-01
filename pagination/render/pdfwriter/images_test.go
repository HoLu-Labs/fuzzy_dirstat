package pdfwriter

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func grayPNG(t *testing.T, w, h int, fill uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = fill
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImageDocumentLaysOnePNGPerPageAtTheGivenSize(t *testing.T) {
	d := NewImageDocument()
	d.AddPNGPage(grayPNG(t, 200, 300, 0x80), 612, 918)
	d.AddPNGPage(grayPNG(t, 400, 100, 0x40), 1440, 360) // a landscape page keeps its dimensions
	if d.PageCount() != 2 {
		t.Fatalf("page count %d", d.PageCount())
	}
	out, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out, []byte("%PDF")) {
		t.Fatal("not a PDF")
	}
	for _, want := range []string{"/MediaBox [0 0 612.00 918.00]", "/MediaBox [0 0 1440.00 360.00]", "/Subtype /Image", "/Width 200", "/Height 300", "/Width 400"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("output lacks %q", want)
		}
	}
	if n := bytes.Count(out, []byte("/Subtype /Image")); n != 2 {
		t.Errorf("%d image objects, want 2", n)
	}
}
