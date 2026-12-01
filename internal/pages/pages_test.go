package pages

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination"
	"github.com/xuri/excelize/v2"
	"os"
	"path/filepath"
	"strings"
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

func counter(t *testing.T) *pagination.Counter {
	t.Helper()
	c, err := pagination.NewCounter(pagination.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func TestPDF(t *testing.T) {
	c := counter(t)
	for _, n := range []int{1, 3} {
		r, err := Count(c, writePDF(t, t.TempDir(), n))
		if err != nil || r.Pages != int64(n) || r.Label != "PDF" {
			t.Fatalf("%+v %v", r, err)
		}
	}
}
func TestWordIgnoresStaleSavedPages(t *testing.T) {
	path := writeZip(t, t.TempDir(), "wrong.zip", map[string]string{"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Hello</w:t></w:r></w:p></w:body></w:document>`, "docProps/app.xml": `<Properties><Pages>99</Pages></Properties>`})
	r, err := Count(counter(t), path)
	if err != nil || r.Pages != 1 || r.Label != "Word" {
		t.Fatalf("%+v %v", r, err)
	}
}
func TestExcelPagesAndSheets(t *testing.T) {
	w := excelize.NewFile()
	defer w.Close()
	for i := 1; i <= 90; i++ {
		if err := w.SetCellStr("Sheet1", fmt.Sprintf("A%d", i), strings.Repeat("wrapped cell ", 15)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.NewSheet("Empty"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sample.xlsx")
	if err := w.SaveAs(path); err != nil {
		t.Fatal(err)
	}
	r, err := Count(counter(t), path)
	if err != nil || r.Pages <= 2 || r.Sheets != 2 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestLargeFileProbePreservesCounting(t *testing.T) {
	dir := t.TempDir()
	c := counter(t)
	var paths []string
	// A generic ZIP must be refined from its central directory even if
	// the Office part is well beyond the signature window.
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	padding, err := z.CreateHeader(&zip.FileHeader{Name: "padding", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := padding.Write(make([]byte, 96<<10)); err != nil {
		t.Fatal(err)
	}
	body, err := z.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := body.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p/></w:body></w:document>`)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"office.bin": archive.Bytes(),
		"table.txt":  bytes.Repeat([]byte("first,second,third\n"), 6000),
		"binary.txt": append([]byte("GIF89a"), make([]byte, 96<<10)...),
		"broken.pdf": append([]byte("%PDF-1.4\n"), make([]byte, 96<<10)...),
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		n, fullErr := c.Count(context.Background(), filepath.Base(path), data)
		full := unclassified(path)
		if l, ok := labels[n.MIME]; ok {
			full.Label = l
		}
		full.Pages = int64(n.Pages)
		full.Sheets = int64(n.Sheets)
		probed, probeErr := Count(c, path)
		if full != probed || fmt.Sprint(fullErr) != fmt.Sprint(probeErr) {
			t.Errorf("%s: full (%+v, %v), probed (%+v, %v)", path, full, fullErr, probed, probeErr)
		}
	}
}
