package pages

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// writeZip writes a zip file containing the given entries to dir/name and
// returns its path.
func writeZip(t *testing.T, dir, name string, entries map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for entry, content := range entries {
		f, err := w.Create(entry)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// writePDF writes a minimal valid PDF with n empty pages and returns its path.
func writePDF(t *testing.T, dir string, n int) string {
	t.Helper()
	var body bytes.Buffer
	var offsets []int

	addObj := func(s string) {
		offsets = append(offsets, body.Len())
		body.WriteString(s)
	}

	body.WriteString("%PDF-1.4\n")
	kids := ""
	for i := 0; i < n; i++ {
		if i > 0 {
			kids += " "
		}
		kids += fmt.Sprintf("%d 0 R", 3+i)
	}
	addObj("1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n")
	addObj(fmt.Sprintf("2 0 obj<</Type/Pages/Kids[%s]/Count %d>>endobj\n", kids, n))
	for i := 0; i < n; i++ {
		addObj(fmt.Sprintf("%d 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]>>endobj\n", 3+i))
	}

	xrefOff := body.Len()
	fmt.Fprintf(&body, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&body, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&body, "trailer<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xrefOff)

	path := filepath.Join(dir, fmt.Sprintf("test_%dp.pdf", n))
	if err := os.WriteFile(path, body.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeTIFF writes a little-endian TIFF with n zero-entry IFDs.
func writeTIFF(t *testing.T, dir string, n int) string {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("II")
	binary.Write(&buf, binary.LittleEndian, uint16(42))
	binary.Write(&buf, binary.LittleEndian, uint32(8)) // first IFD right after header
	for i := 0; i < n; i++ {
		binary.Write(&buf, binary.LittleEndian, uint16(0)) // no entries
		next := uint32(0)
		if i < n-1 {
			next = uint32(8 + (i+1)*6) // each zero-entry IFD is 6 bytes
		}
		binary.Write(&buf, binary.LittleEndian, next)
	}
	path := filepath.Join(dir, fmt.Sprintf("test_%dp.tif", n))
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPDFPageCount(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []int{1, 3} {
		path := writePDF(t, dir, n)
		res, err := Count(path, KindPDF)
		if err != nil {
			t.Fatalf("pdf %d pages: %v", n, err)
		}
		if !res.Known || res.Pages != int64(n) {
			t.Errorf("pdf: got %+v, want %d known pages", res, n)
		}
	}
}

func TestDocxPageCount(t *testing.T) {
	dir := t.TempDir()
	path := writeZip(t, dir, "test.docx", map[string]string{
		"docProps/app.xml": `<?xml version="1.0"?><Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Pages>7</Pages></Properties>`,
	})
	res, err := Count(path, KindWord)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Known || res.Pages != 7 {
		t.Errorf("docx: got %+v, want 7 known pages", res)
	}
}

func TestPptxSlideCount(t *testing.T) {
	dir := t.TempDir()
	path := writeZip(t, dir, "test.pptx", map[string]string{
		"docProps/app.xml": `<?xml version="1.0"?><Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"><Slides>12</Slides></Properties>`,
	})
	res, err := Count(path, KindPowerPoint)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Known || res.Pages != 12 {
		t.Errorf("pptx: got %+v, want 12 known pages", res)
	}
}

func TestXlsxSheetCount(t *testing.T) {
	dir := t.TempDir()
	path := writeZip(t, dir, "test.xlsx", map[string]string{
		"xl/workbook.xml": `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheets><sheet name="A"/><sheet name="B"/><sheet name="C"/></sheets></workbook>`,
	})
	res, err := Count(path, KindExcel)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Known || res.Pages != 3 || res.Sheets != 3 {
		t.Errorf("xlsx: got %+v, want 3 pages / 3 sheets", res)
	}
}

func TestTIFFFrameCount(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []int{1, 5} {
		path := writeTIFF(t, dir, n)
		res, err := Count(path, KindTIFF)
		if err != nil {
			t.Fatalf("tiff %d frames: %v", n, err)
		}
		if !res.Known || res.Pages != int64(n) {
			t.Errorf("tiff: got %+v, want %d known pages", res, n)
		}
	}
}

func TestImageAndOther(t *testing.T) {
	res, err := Count("whatever.png", KindImage)
	if err != nil || res.Pages != 1 || !res.Known {
		t.Errorf("image: got %+v, %v; want 1 known page", res, err)
	}
	res, err = Count("whatever.zip", KindOther)
	if err != nil || res.Pages != 0 || !res.Known {
		t.Errorf("other: got %+v, %v; want 0 known pages", res, err)
	}
	res, err = Count("whatever.doc", KindLegacyOffice)
	if err != nil || res.Known {
		t.Errorf("legacy: got %+v, %v; want unknown pages, no error", res, err)
	}
}

func TestCorruptFiles(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.pdf")
	if err := os.WriteFile(bad, []byte("not a pdf"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Count(bad, KindPDF); err == nil {
		t.Error("corrupt pdf: expected an error")
	}
	badTiff := filepath.Join(dir, "bad.tif")
	if err := os.WriteFile(badTiff, []byte("XX"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Count(badTiff, KindTIFF); err == nil {
		t.Error("corrupt tiff: expected an error")
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		path  string
		label string
		kind  Kind
	}{
		{"a/b/Deed.PDF", "PDF", KindPDF},
		{"lease.docx", "Word", KindWord},
		{"old.doc", "Word (legacy)", KindLegacyOffice},
		{"book.xlsx", "Excel", KindExcel},
		{"scan.TIF", "TIFF", KindTIFF},
		{"photo.jpeg", "Image", KindImage},
		{"notes.txt", "Text", KindText},
		{"archive.zip", "Other (.zip)", KindOther},
		{"README", "Other (no ext)", KindOther},
	}
	for _, c := range cases {
		label, kind := Classify(c.path)
		if label != c.label || kind != c.kind {
			t.Errorf("Classify(%q) = %q, %v; want %q, %v", c.path, label, kind, c.label, c.kind)
		}
	}
}
