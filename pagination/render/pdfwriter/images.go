package pdfwriter

import (
	"bytes"
	"fmt"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/go-pdf/fpdf"
)

// ImageDocument lays raster pages into a PDF, one image per page, each page
// sized to the image's physical dimensions: the display document for an
// image upload (a TIFF, or an image that was cut into slices), which a
// browser cannot show as uploaded but can show as a PDF. The images are
// embedded as they are given - fpdf passes a PNG's compressed data through
// untouched - so the display is lossless and no bigger than the PNGs.
type ImageDocument struct {
	pdf   *fpdf.Fpdf
	pages int
}

func NewImageDocument() *ImageDocument {
	pdf := fpdf.New("P", "pt", "Letter", "")
	pdf.SetAutoPageBreak(false, 0)
	pdf.SetMargins(0, 0, 0)
	return &ImageDocument{pdf: pdf}
}

// AddPNGPage appends a page of widthPt x heightPt filled by the PNG. The PNG
// must not be interlaced and should be opaque: an alpha channel makes fpdf
// decompress it to split off a soft mask, and page images have no use for
// transparency.
func (d *ImageDocument) AddPNGPage(png []byte, widthPt, heightPt float64) {
	d.pages++
	name := fmt.Sprintf("page-%d", d.pages)
	opts := fpdf.ImageOptions{ImageType: "png"}
	// "P" with the real dimensions: fpdf would swap them for "L".
	d.pdf.AddPageFormat("P", fpdf.SizeType{Wd: widthPt, Ht: heightPt})
	d.pdf.RegisterImageOptionsReader(name, opts, bytes.NewReader(png))
	d.pdf.ImageOptions(name, 0, 0, widthPt, heightPt, false, opts, 0, "")
}

func (d *ImageDocument) PageCount() int { return d.pages }

// Bytes finalizes the document.
func (d *ImageDocument) Bytes() ([]byte, error) {
	if err := d.pdf.Error(); err != nil {
		return nil, fmt.Errorf("%w: %v", extraction.ErrRenderFailed, err)
	}
	var buf bytes.Buffer
	if err := d.pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("%w: %v", extraction.ErrRenderFailed, err)
	}
	return buf.Bytes(), nil
}
