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

func frameSlices(width, height int, xDPI, yDPI float64, opts extraction.Options) (float64, float64, extraction.Axis, []extraction.Slice) {
	if xDPI <= 0 || yDPI <= 0 {
		xDPI, yDPI = float64(opts.RenderDPI), float64(opts.RenderDPI)
	}
	wIn, hIn := float64(width)/xDPI, float64(height)/yDPI
	length, breadth := hIn, wIn
	axis := extraction.AxisVertical
	if wIn > hIn {
		axis, length, breadth = extraction.AxisHorizontal, wIn, hIn
	}
	slices := extraction.PlanSlices(length, breadth, float64(opts.MaxPageLengthInches))
	return xDPI, yDPI, axis, slices
}

// planPages turns frames into logical pages, cutting a frame along its
// longer axis when its physical length exceeds the maximum and its shorter
// side fits it. Physical size comes from the declared resolution; without
// one the frame is assumed to be at render_dpi, which makes the OCR image
// one pixel per source pixel.
func planPages(frames []frame, opts extraction.Options) (logical []Page, cut bool) {
	for fi, f := range frames {
		b := f.img.Bounds()
		xDPI, yDPI, axis, slices := frameSlices(b.Dx(), b.Dy(), f.xDPI, f.yDPI, opts)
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
	if err := checkLogicalPages(len(pages), maxPages); err != nil {
		return nil, 0, false, err
	}
	return pages, len(frames), cut, nil
}

func checkLogicalPages(n, limit int) error {
	if n > limit {
		return &extraction.DocumentTooLargeError{Limit: extraction.LimitMaxPages, LimitValue: int64(limit), Observed: int64(n), Subject: "the document after cutting long pages"}
	}
	return nil
}

// CountTIFF validates frames one at a time and applies ingest's slice plan.
// A quote needs the dimensions and a readable image, but never its cropped pixels.
func CountTIFF(data []byte, opts extraction.Options, maxPages int) (int, error) {
	total := 0
	err := visitTIFF(data, maxPages, func(p tiffPage) error {
		if !validFaxStrips(data, p) {
			if _, err := decodeTIFFPage(data, p); err != nil {
				return err
			}
		}
		_, _, _, slices := frameSlices(p.width, p.height, p.xDPI, p.yDPI, opts)
		total += max(1, len(slices))
		return nil
	})
	if err != nil {
		return 0, err
	}
	if err := checkLogicalPages(total, maxPages); err != nil {
		return 0, err
	}
	return total, nil
}
