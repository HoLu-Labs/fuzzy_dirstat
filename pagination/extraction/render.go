package extraction

import "context"

// Renderer lays a born-digital document out as a PDF with a text layer.
// The PDF is the display document for that file: consumers see it, and
// anchors are expressed against it. Implementations must write text so that
// reading the PDF back yields the same words in the same order, because the
// PDF extractor derives page text and word boxes from that text layer.
type Renderer interface {
	// Name identifies the adapter, recorded on the file as render_engine
	// ("fpdf-docx", "fpdf-xlsx", "fpdf-text").
	Name() string
	// CanRender reports whether this renderer handles the MIME type.
	CanRender(mime string) bool
	// RenderPDF returns the rendered PDF bytes plus page-local warnings (an
	// omitted image, a truncated cell). A *DocumentTooLargeError (which is
	// an ErrDocumentTooLarge) is returned when the input exceeds one of the
	// size or page caps the renderer publishes in Format.Limits.
	RenderPDF(ctx context.Context, doc Document) (pdf []byte, warnings []string, err error)
}

// GridRenderEngine is the Name of the renderer that lays a spreadsheet out
// as a grid (XLSX, XLS, CSV, TSV): one section per sheet headed by its name,
// a line of column letters, one line per laid-out row led by its row
// number. It is recorded on the file as render_engine. Ingest reads it to
// decide whether a revision's chunks wait for the graphdb stage to index
// them, and that stage reads it to decide whether a file's cells can be
// located on its pages.
const GridRenderEngine = "fpdf-xlsx"

// GridTextEngine names the layout of a spreadsheet too large to render
// (Options.MaxRenderedSpreadsheetCells): its sheets written as pages of
// text in the grid's own shape (the sheet name heading a sheet's first
// page, the column letters and the sheet's first laid-out row at the top of
// every page, one line per row led by its real row number) with no display
// PDF, no word geometry and so no cell anchors. It is recorded on the file
// as render_engine although nothing was rendered, because it says what the
// pages are, and every reader of a rendered sheet reads these too.
const GridTextEngine = "grid-text"

// IsGridLayout reports whether a render engine lays sheets out as a grid of
// rows led by their numbers: the display render (GridRenderEngine) or the
// text-only layout (GridTextEngine). Both are spreadsheets the graph stage
// reads in tabular mode and indexes after it has sorted the sheets.
func IsGridLayout(engine string) bool {
	return engine == GridRenderEngine || engine == GridTextEngine
}

// PageLayouter is a Renderer that chooses how a document is laid out: as a
// display PDF read back by the PDF extractor, or, when a render would cost
// far more than it is worth, as finished pages of text with no display.
// Exactly one of pdf and text is returned; a text result carries its own
// Engine and RenderEngine and no Display. The composite prefers it to
// RenderPDF, which stays the forced render for callers that want the PDF.
type PageLayouter interface {
	Renderer
	LayoutPages(ctx context.Context, doc Document) (pdf []byte, text *Result, warnings []string, err error)
}
