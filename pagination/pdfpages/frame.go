package pdfpages

import (
	"fmt"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
)

// Frame is what maps a page's user space onto the page as displayed: its
// bounding box (CropBox intersected with MediaBox) and its /Rotate. pdfium
// reports character boxes in raw user space, which only coincides with the
// displayed page when the box starts at the origin and the page is not
// rotated; every cut page has a box that is a window into its source page,
// and scanner software routinely writes /Rotate.
type Frame struct {
	Left, Bottom, Right, Top float64
	// Rotation is the number of clockwise quarter turns applied for display.
	Rotation int
}

func ReadFrame(inst pdfium.Pdfium, doc references.FPDF_DOCUMENT, index int) (Frame, error) {
	page := requests.Page{ByIndex: &requests.PageByIndex{Document: doc, Index: index}}
	box, err := inst.FPDF_GetPageBoundingBox(&requests.FPDF_GetPageBoundingBox{Page: page})
	if err != nil {
		return Frame{}, fmt.Errorf("%w: page %d bounding box: %v", extraction.ErrMalformedDocument, index+1, err)
	}
	rot, err := inst.FPDFPage_GetRotation(&requests.FPDFPage_GetRotation{Page: page})
	if err != nil {
		return Frame{}, fmt.Errorf("%w: page %d rotation: %v", extraction.ErrMalformedDocument, index+1, err)
	}
	f := Frame{
		Left:     float64(box.Rect.Left),
		Bottom:   float64(box.Rect.Bottom),
		Right:    float64(box.Rect.Right),
		Top:      float64(box.Rect.Top),
		Rotation: int(rot.PageRotation) & 3,
	}
	if f.Right < f.Left {
		f.Left, f.Right = f.Right, f.Left
	}
	if f.Top < f.Bottom {
		f.Bottom, f.Top = f.Top, f.Bottom
	}
	return f, nil
}

func (f Frame) width() float64  { return f.Right - f.Left }
func (f Frame) height() float64 { return f.Top - f.Bottom }

// DisplaySize is the page size as shown, in points: the box turned by /Rotate.
func (f Frame) DisplaySize() (w, h float64) {
	if f.Rotation%2 == 1 {
		return f.height(), f.width()
	}
	return f.width(), f.height()
}

// Slices returns the cut plan for the displayed page, measured in PDF points.
func (f Frame) Slices(maxInches int) (extraction.Axis, []extraction.Slice) {
	w, h := f.DisplaySize()
	if w > h {
		return extraction.AxisHorizontal, extraction.PlanSlices(w/72, h/72, float64(maxInches))
	}
	return extraction.AxisVertical, extraction.PlanSlices(h/72, w/72, float64(maxInches))
}
