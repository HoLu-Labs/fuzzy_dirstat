package pagination

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/detect"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/imagepages"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/pdfpages"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/doc"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/docx"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/msg"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/ppt"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/pptx"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/text"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/xlsx"
	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/webassembly"
)

// Renderers returns the ordered document layouts used by ingest and offline counting.
func Renderers() []extraction.Renderer {
	return []extraction.Renderer{docx.New(), doc.New(), pptx.New(), ppt.New(), xlsx.New(), msg.New(), text.New()}
}

type Result struct {
	MIME          string
	Pages, Sheets int
	Supported     bool
}

// Counter belongs to one scan. Call Close after its workers finish.
type Counter struct {
	settings  Settings
	renderers []extraction.Renderer
	readerMu  sync.Mutex
	pool      pdfium.Pool
}

func NewCounter(s Settings) (*Counter, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &Counter{settings: s, renderers: Renderers()}, nil
}

func (c *Counter) Close() error {
	if c.pool != nil {
		return c.pool.Close()
	}
	return nil
}

func (c *Counter) Count(ctx context.Context, name string, data []byte) (Result, error) {
	res := Result{MIME: detect.Detect(data, name), Supported: true}
	if len(data) == 0 {
		return res, fmt.Errorf("empty upload")
	}
	d := extraction.Document{Data: data, Filename: name, MIME: res.MIME, Options: c.settings.options()}
	pageLimit := c.settings.PDFMaxPages
	var err error
	switch d.MIME {
	case "image/tiff":
		res.Pages, err = imagepages.CountTIFF(data, d.Options, pageLimit)
		return res, err
	case "image/png", "image/jpeg":
		pages, _, _, err := imagepages.Layout(data, d.MIME, d.Options, pageLimit)
		res.Pages = len(pages)
		return res, err
	case "application/pdf":
	default:
		var renderer extraction.Renderer
		for _, r := range c.renderers {
			if r.CanRender(d.MIME) {
				renderer = r
				break
			}
		}
		if renderer == nil {
			res.Supported = false
			return res, nil
		}
		pageLimit = d.Options.RenderedPageCap()
		if prose, ok := renderer.(*text.Renderer); ok {
			if pages, handled, err := prose.CountPages(ctx, d); handled {
				res.Pages = pages
				return res, err
			}
		}
		if grid, ok := renderer.(*xlsx.Renderer); ok {
			var laidOut *extraction.Result
			data, laidOut, _, res.Sheets, err = grid.LayoutWorkbook(ctx, d)
			if d.MIME != xlsx.MIMEXLSX && d.MIME != xlsx.MIMEXLS {
				res.Sheets = 0
			}
			if laidOut != nil {
				res.Pages = len(laidOut.Pages)
				return res, err
			}
		} else {
			data, _, err = renderer.RenderPDF(ctx, d)
		}
		if err != nil {
			return res, err
		}
	}
	res.Pages, err = c.countPDF(ctx, data, d.Options, pageLimit)
	return res, err
}

// CountDelimited reads a classified CSV or TSV without buffering the upload.
func (c *Counter) CountDelimited(ctx context.Context, file io.ReaderAt, size int64, mime string) (Result, error) {
	opts := c.settings.options()
	res := Result{MIME: mime, Supported: true}
	if size <= 0 {
		return res, fmt.Errorf("empty upload")
	}
	pdf, text, err := xlsx.LayoutDelimited(ctx, file, size, mime, opts)
	if err != nil {
		return res, err
	}
	if text != nil {
		res.Pages = len(text.Pages)
		return res, nil
	}
	res.Pages, err = c.countPDF(ctx, pdf, opts, opts.RenderedPageCap())
	return res, err
}

func (c *Counter) countPDF(ctx context.Context, data []byte, opts extraction.Options, pageLimit int) (int, error) {
	// PDFium uses a single WebAssembly runtime per pool. Serializing access
	// keeps its lazy function type cache local and avoids concurrent writes.
	c.readerMu.Lock()
	defer c.readerMu.Unlock()
	if c.pool == nil {
		var err error
		c.pool, err = webassembly.Init(webassembly.Config{MaxTotal: 1, MaxIdle: 1})
		if err != nil {
			return 0, err
		}
	}
	return pdfpages.Count(ctx, c.pool, data, opts.MaxPageLengthInches, pageLimit)
}
