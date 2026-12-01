// Package extraction is the domain port for turning an uploaded document into
// page text with word geometry. It is deliberately free of any parsing or OCR
// library: the adapters under internal/infrastructure/extraction,
// internal/infrastructure/render and internal/infrastructure/ocr implement
// these interfaces, and the ingest use case only ever sees the types here.
//
// Three cooperating ports:
//
//   - Renderer turns a born-digital format (Word, PowerPoint, Excel, CSV,
//     Outlook messages, text, HTML) into
//     a PDF the service laid out itself. That render is the "display
//     document": it is what the content route serves and what anchors point
//     at, so its word boxes are exact by construction and never need OCR.
//   - Extractor turns a displayable document (an uploaded PDF or image, or a
//     render) into pages of text plus word boxes.
//   - OCREngine recognises text on a page image, for uploaded images and for
//     pages of uploaded PDFs that carry no text layer. A rendered display PDF
//     is never OCR'd (see the PDF extractor).
package extraction

import "time"

// Method values recorded on a Result.
const (
	MethodNative = "native" // every page read from a text layer
	MethodOCR    = "ocr"    // every page recognised by an OCR engine
	MethodMixed  = "mixed"  // some pages native, some OCR'd
)

// BBox is a bounding box in normalized page coordinates: 0..1 on both axes,
// origin at the page's top-left corner, X1 >= X0 and Y1 >= Y0. Normalizing
// makes a box independent of the DPI a page was rendered at, so the same box
// overlays a 400 px thumbnail and a 4000 px print render.
type BBox struct {
	X0, Y0, X1, Y1 float64
}

// Union returns the smallest box containing both boxes.
func (b BBox) Union(o BBox) BBox {
	return BBox{
		X0: min(b.X0, o.X0),
		Y0: min(b.Y0, o.Y0),
		X1: max(b.X1, o.X1),
		Y1: max(b.Y1, o.Y1),
	}
}

// Word is one whitespace-delimited token on a page with its geometry and its
// byte span in the owning Page.Text. Invariant: Page.Text[CharStart:CharEnd]
// == Text, and both offsets sit on UTF-8 rune boundaries.
type Word struct {
	Text      string
	CharStart int
	CharEnd   int
	Box       BBox
}

// Page is one page of extracted content.
type Page struct {
	// Number is 1-based.
	Number int
	// Text is the page's text exactly as chunking will cut it; word spans
	// index into this string.
	Text string
	// Confidence is the engine's mean word confidence in 0..1, nil for native
	// text layers and for engines that report none.
	Confidence *float64
	// Width and Height are the page size in the source's own units (PDF
	// points, image pixels). Only their ratio matters to consumers.
	Width, Height float64
	// Words carries geometry; nil when the source has none (an image page
	// under FUZZYDS_OCR_ENGINE=none).
	Words []Word
	// Method is MethodNative or MethodOCR for this page.
	Method string
	// Source says which uploaded page this page shows and which region of
	// it, when a long page was cut into slices (see PlanSlices). Nil when
	// the page is the whole uploaded page of the same number.
	Source *SourceRegion
}

// SourceRegion locates a page on the document as uploaded: the 1-based page
// there and the normalized box of it this page shows.
type SourceRegion struct {
	Page int
	Box  BBox
}

// Result is the outcome of extracting one document.
type Result struct {
	Pages []Page
	// Method is MethodNative, MethodOCR or MethodMixed across all pages.
	Method string
	// Engine names what produced the text, e.g. "pdfium", "pdfium+tesseract-5.3.4".
	Engine string
	// Warnings are page-local problems that did not fail the document (an OCR
	// timeout on one page, an omitted image). Surfaced to the caller verbatim.
	Warnings []string
	Duration time.Duration
	// OCRPageCount is how many pages went through an OCR engine.
	OCRPageCount int
	// SourcePageCount is how many pages the document had before long pages
	// were cut into slices; it equals len(Pages) when nothing was cut.
	SourcePageCount int
	// Display is the service-produced display PDF: a Renderer's layout of a
	// born-digital format, an image upload laid into PDF pages, or a PDF
	// rewritten so its long pages are cut into slices. Nil when the upload
	// is served as-is. RenderEngine names what produced it. Extract receives
	// the document by value, so the display travels back to the caller here.
	Display      []byte
	RenderEngine string
}

// Options are the per-request tunables, loaded from Settings by the use case.
type Options struct {
	// RenderDPI is the rasterization resolution for pages sent to OCR.
	RenderDPI int
	// MinTextCharsPerPage is the number of non-whitespace characters below
	// which a PDF page's text layer is considered absent and OCR is tried.
	MinTextCharsPerPage int
	// OCRPageConcurrency bounds concurrent per-page OCR calls for one document.
	OCRPageConcurrency int
	// OCRPageTimeout bounds one per-page OCR call.
	OCRPageTimeout time.Duration
	// MaxPageLengthInches: a page whose longer side exceeds this is cut into
	// equal slices no longer than it (PlanSlices). Zero disables cutting.
	MaxPageLengthInches int
	// MaxRenderedPages caps the pages a Renderer lays out for one document,
	// and the pages its display PDF may become once long pages are cut.
	// Zero means DefaultMaxRenderedPages.
	MaxRenderedPages int
	// MaxSpreadsheetCells caps a workbook's grid (laid-out rows times
	// laid-out columns, summed across sheets): a workbook over it is
	// summarized (Sheet.Summarized), and refused only when the summary is
	// over it too. Zero means DefaultMaxSpreadsheetCells.
	MaxSpreadsheetCells int
	// MaxRenderedSpreadsheetCells is the largest grid a spreadsheet may have
	// and still be laid out as a display PDF. A workbook over it is laid
	// out as pages of text alone (GridTextEngine): no display, no word
	// geometry, no cell anchors, and none of the render's cost. Zero means
	// DefaultMaxRenderedSpreadsheetCells.
	MaxRenderedSpreadsheetCells int
	// HeadOnly, when set, is asked about each sheet of more than
	// SpreadsheetSummaryRows rows that would be laid out whole, with the
	// whole sheet. True lays it out by its first SpreadsheetSummaryRows
	// rows, as a summarized sheet is, because its rows are kept elsewhere:
	// the ingest use case sets it to the rules' series verdict when the
	// graph stage will load series sheets into series tables, and every
	// cell of a series is then cited from its table, never from a page.
	// WorkbookReader.ReadWorkbook still reads such a sheet whole.
	HeadOnly func(Sheet) bool
}

// RenderedPageCap is the effective MaxRenderedPages.
func (o Options) RenderedPageCap() int {
	if o.MaxRenderedPages > 0 {
		return o.MaxRenderedPages
	}
	return DefaultMaxRenderedPages
}

// SpreadsheetCellCap is the effective MaxSpreadsheetCells.
func (o Options) SpreadsheetCellCap() int {
	if o.MaxSpreadsheetCells > 0 {
		return o.MaxSpreadsheetCells
	}
	return DefaultMaxSpreadsheetCells
}

// SpreadsheetRenderCap is the effective MaxRenderedSpreadsheetCells.
func (o Options) SpreadsheetRenderCap() int {
	if o.MaxRenderedSpreadsheetCells > 0 {
		return o.MaxRenderedSpreadsheetCells
	}
	return DefaultMaxRenderedSpreadsheetCells
}

// Document is the input to a Renderer or an Extractor.
type Document struct {
	// Data is the uploaded bytes, exactly as received.
	Data []byte
	// MIME is the detected media type of Data, without parameters.
	MIME string
	// Filename is informational (the upload's name); never used to locate data.
	Filename string
	// Display is the service-rendered PDF when a Renderer handled the MIME,
	// nil when Data is already displayable (PDF, image). When non-nil the
	// PDF extractor reads Display, never Data, and never OCRs it.
	Display []byte
	// RenderEngine names the Renderer that produced Display, empty otherwise.
	RenderEngine string
	Options      Options
}

// Displayable returns the bytes and MIME of the display document: the render
// when one exists, otherwise the original.
func (d Document) Displayable() ([]byte, string) {
	if d.Display != nil {
		return d.Display, "application/pdf"
	}
	return d.Data, d.MIME
}
