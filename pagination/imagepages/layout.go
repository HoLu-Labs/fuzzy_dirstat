package imagepages

import (
	"image"
	"math"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

type Page struct {
	Image      image.Image
	XDPI, YDPI float64 // effective resolution: declared, or the assumed one
	Source     *extraction.SourceRegion
	Slice      *extraction.Slice
	Axis       extraction.Axis
}

// planPages turns frames into logical pages, cutting a frame along its
// longer axis when its physical length exceeds the maximum and its shorter
// side fits it. Physical size comes from the declared resolution; without
// one the frame is assumed to be at render_dpi, which makes the OCR image
// one pixel per source pixel.
func planPages(frames []frame, opts extraction.Options) (logical []Page, cut bool) {
	for fi, f := range frames {
		xDPI, yDPI := f.xDPI, f.yDPI
		if xDPI <= 0 || yDPI <= 0 {
			xDPI, yDPI = float64(opts.RenderDPI), float64(opts.RenderDPI)
		}
		b := f.img.Bounds()
		wIn, hIn := float64(b.Dx())/xDPI, float64(b.Dy())/yDPI
		axis, length, breadth := extraction.AxisVertical, hIn, wIn
		if wIn > hIn {
			axis, length, breadth = extraction.AxisHorizontal, wIn, hIn
		}
		slices := extraction.PlanSlices(length, breadth, float64(opts.MaxPageLengthInches))
		if slices == nil {
			lp := Page{Image: f.img, XDPI: xDPI, YDPI: yDPI}
			// Once an earlier frame was cut, page numbers and frame
			// numbers part ways, and the mapping has to be explicit.
			if fi != len(logical) {
				lp.Source = &extraction.SourceRegion{Page: fi + 1, Box: extraction.BBox{X0: 0, Y0: 0, X1: 1, Y1: 1}}
			}
			logical = append(logical, lp)
			continue
		}
		cut = true
		for k := range slices {
			s := &slices[k]
			r := b
			var box extraction.BBox
			if axis == extraction.AxisVertical {
				r.Min.Y = b.Min.Y + int(math.Round(s.Start*float64(b.Dy())))
				r.Max.Y = b.Min.Y + int(math.Round(s.End*float64(b.Dy())))
				box = extraction.BBox{X0: 0, Y0: s.Start, X1: 1, Y1: s.End}
			} else {
				r.Min.X = b.Min.X + int(math.Round(s.Start*float64(b.Dx())))
				r.Max.X = b.Min.X + int(math.Round(s.End*float64(b.Dx())))
				box = extraction.BBox{X0: s.Start, Y0: 0, X1: s.End, Y1: 1}
			}
			logical = append(logical, Page{
				Image: crop(f.img, r), XDPI: xDPI, YDPI: yDPI,
				Source: &extraction.SourceRegion{Page: fi + 1, Box: box},
				Slice:  s, Axis: axis,
			})
		}
	}
	return logical, cut
}

// Layout decodes and splits the image as ingest does, before OCR or encoding.
func Layout(data []byte, mime string, opts extraction.Options, maxPages int) ([]Page, int, bool, error) {
	frames, err := decodeFrames(data, mime, maxPages)
	if err != nil {
		return nil, 0, false, err
	}
	pages, cut := planPages(frames, opts)
	if len(pages) > maxPages {
		return nil, 0, false, &extraction.DocumentTooLargeError{Limit: extraction.LimitMaxPages, LimitValue: int64(maxPages), Observed: int64(len(pages)), Subject: "the document after cutting long pages"}
	}
	return pages, len(frames), cut, nil
}
