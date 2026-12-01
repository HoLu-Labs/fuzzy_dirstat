package imagepages

import (
	"bytes"
	"fmt"
	"image"

	_ "image/jpeg" // register the JPEG decoder
	_ "image/png"  // register the PNG decoder

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

// MaxFramePixels caps one frame's decoded size. A CCITT-compressed scan is
// tiny on disk and decodes to one byte per pixel (four for color), so the
// cap, not the upload size limit, is what keeps a hostile or absurd file
// from decoding into gigabytes. 200 megapixels is a 10 ft strip at 300 DPI
// on 8.5 in paper with room to spare.
const MaxFramePixels = 200_000_000

// frame is one decoded image of the upload: the whole of a PNG or JPEG, one
// directory of a TIFF.
type frame struct {
	img image.Image
	// xDPI and yDPI are the resolution the file declares (TIFF resolution
	// tags, PNG pHYs, JPEG EXIF or JFIF), 0 when it declares none.
	xDPI, yDPI float64
}

// decodeFrames decodes every page of the upload, checking each frame's
// pixel count before decoding it.
func decodeFrames(data []byte, mime string, maxPages int) ([]frame, error) {
	if mime != "image/tiff" {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("%w: decode image: %v", extraction.ErrMalformedDocument, err)
		}
		if err := checkPixels(cfg.Width, cfg.Height, ""); err != nil {
			return nil, err
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("%w: decode image: %v", extraction.ErrMalformedDocument, err)
		}
		xDPI, yDPI := declaredDPI(data, mime)
		return []frame{{img: img, xDPI: xDPI, yDPI: yDPI}}, nil
	}

	var frames []frame
	err := visitTIFF(data, maxPages, func(p tiffPage) error {
		img, err := decodeTIFFPage(data, p)
		if err == nil {
			frames = append(frames, frame{img: img, xDPI: p.xDPI, yDPI: p.yDPI})
		}
		return err
	})
	return frames, err
}

func visitTIFF(data []byte, maxPages int, visit func(tiffPage) error) error {
	pages, err := walkTIFF(data)
	if err != nil {
		return err
	}
	if len(pages) > maxPages {
		return &extraction.DocumentTooLargeError{
			Limit:      extraction.LimitMaxPages,
			LimitValue: int64(maxPages),
			Observed:   int64(len(pages)),
		}
	}
	for i, p := range pages {
		if err := checkPixels(p.width, p.height, fmt.Sprintf("page %d", i+1)); err != nil {
			return err
		}
		if err := visit(p); err != nil {
			return fmt.Errorf("page %d: %w", i+1, err)
		}
	}
	return nil
}

func checkPixels(w, h int, subject string) error {
	if n := int64(w) * int64(h); n > MaxFramePixels {
		return &extraction.DocumentTooLargeError{
			Limit:      extraction.LimitMaxPixels,
			LimitValue: MaxFramePixels,
			Observed:   n,
			Subject:    subject,
		}
	}
	return nil
}

// crop returns the part of img inside r without copying pixels when the
// decoder's type allows it (every standard image type does).
func crop(img image.Image, r image.Rectangle) image.Image {
	if s, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	}); ok {
		return s.SubImage(r)
	}
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			out.Set(x-r.Min.X, y-r.Min.Y, img.At(x, y))
		}
	}
	return out
}
