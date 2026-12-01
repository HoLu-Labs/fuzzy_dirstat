package extraction

// OCR modes reported per format: whether an OCR engine ever touches it.
const (
	OCRNever         = "never"              // text is read from the file or the service's own render
	OCRWhenNoText    = "when_no_text_layer" // only pages whose text layer is missing or too thin
	OCRAlways        = "always"             // the whole document is an image; OCR is the only source of text
	CategoryPDF      = "pdf"
	CategoryImage    = "image"
	CategoryRendered = "rendered" // born-digital, laid out to a display PDF by the service
)

// Limit names, published as the keys of Format.Limits and carried by
// DocumentTooLargeError.Limit so a 413 body names the same cap the formats
// route advertises.
const (
	LimitMaxPages     = "max_pages"
	LimitMaxCells     = "max_cells"
	LimitMaxTextBytes = "max_text_bytes"
	LimitMaxPixels    = "max_pixels"
)

// LimitReaderPages is the one limit no format publishes, because it is not a
// configured cap: the pages the embedded PDF reader could hold for THIS
// document before its sandbox gave out. pdfium runs in WebAssembly with a
// 32-bit address space, so reading a very large document back (a render of
// hundreds of thousands of grid pages) can fail however much memory the
// host has. A 413 with this limit carries the pages the reader managed as
// limit_value and the pages the document has as observed; no setting admits
// the document, it has to be split.
const LimitReaderPages = "reader_pages"

// DefaultMaxPages is the page ceiling applied when a deployment sets none
// (FUZZYDS_PDF_MAX_PAGES). It bounds an uploaded PDF's pages, a TIFF's
// directories, and the pages either becomes once long pages are cut. It used
// to be a hardcoded 3000, Textract's async job limit; it is operator-set now
// and defaults higher, because most uploads are born-digital and never reach
// an OCR engine.
const DefaultMaxPages = 10000

// Render caps, set per request from ingest.extraction settings. The defaults
// apply when the setting is absent; the ceilings are the most Validate
// accepts. The two are independent: a page holds at most about 500
// one-line grid cells and usually far fewer (narrow sheets leave columns
// unused, wrapped cells take several lines), so a workbook within the cell
// ceiling can still need more pages than the page ceiling allows; 100,000
// rows of 50 one-word columns is about 10,500 pages. Near both ceilings
// the page cap can bind first.
//
// The page figures come from a measurement of rendering plus reading the
// pages back through pdfium (2026-10-10, a 12-core box): a dense sheet of
// eight short columns lays out about 38 rows to a page and costs about 32
// ms and 41 KB of page text and word geometry per page, so 10,000 such
// pages take about 6 minutes and 1.5 GB of memory to extract and 400 MB of
// page rows to store, and 25,000 about 15 minutes and 3.5 GB. The cost
// follows the words, not the pages: a one-column sheet of 100,000 pages
// took 11 minutes and 3.8 GB, a sheet of long wrapped cells four times a
// dense one per row. A 50,000-row export of eight columns is 1,316 pages.
const (
	DefaultMaxRenderedPages    = 10_000
	MaxRenderedPagesCeiling    = 25_000
	DefaultMaxSpreadsheetCells = 2_000_000
	MaxSpreadsheetCellsCeiling = 5_000_000
)

// DefaultMaxRenderedSpreadsheetCells is the grid size past which a
// spreadsheet is laid out as text pages instead of a display PDF
// (ingest.extraction.max_rendered_spreadsheet_cells). A million cells is
// about five thousand dense pages, three minutes of render and 200 MB of
// page rows: past that a picture of the sheet costs more than it is worth,
// and the cells are read by the graph stage from the original anyway. The
// setting ranges up to MaxSpreadsheetCellsCeiling; set it equal to
// max_spreadsheet_cells to render everything the service admits.
const DefaultMaxRenderedSpreadsheetCells = 1_000_000

// Limits are the interior caps an adapter enforces on one format: the point
// past which it refuses the document with DocumentTooLargeError rather than
// working for minutes or holding an unbounded amount of memory. Each field is
// zero when that cap does not apply to the format.
//
// These are the authoritative figures. Format.Pipeline is prose and says only
// which cap exists, never its value, so the two cannot disagree.
type Limits struct {
	// MaxPages is the page ceiling: for an uploaded PDF the pages it holds,
	// for a rendered format the pages the service will lay out.
	MaxPages int64
	// MaxCells is the spreadsheet grid ceiling (rows x columns, summed
	// across sheets).
	MaxCells int64
	// MaxTextBytes is the ceiling on the input text the adapter will read.
	MaxTextBytes int64
	// MaxPixels is the ceiling on one image frame's decoded size (width
	// times height), the point past which a small compressed scan would
	// decode into an unreasonable amount of memory.
	MaxPixels int64
}

// Format describes one media type an adapter accepts. The list a running
// service reports is assembled from the adapters actually registered, so it
// cannot drift from what ingest will accept.
type Format struct {
	// MIME is the canonical media type the sniffer produces.
	MIME string
	// Extensions are the filename extensions the type is usually seen with;
	// informational, since detection is by content (extensions only break
	// ties between text types).
	Extensions []string
	// Category groups formats by pipeline: pdf, image, rendered.
	Category string
	// Pipeline is the one-paragraph description of what happens to this
	// format on ingest.
	Pipeline string
	// OCR is one of OCRNever, OCRWhenNoText, OCRAlways.
	OCR string
	// Limits are the caps the reporting adapter actually enforces on this
	// format. Reported by the adapter that enforces them, so raising a cap
	// changes what the service advertises in the same edit.
	Limits Limits
}

// FormatLister is implemented by adapters (and the composite) that can
// describe the formats they accept. Caps that follow per-request settings
// are reported as opts sets them, so the formats route and ingest agree.
type FormatLister interface {
	SupportedFormats(opts Options) []Format
}
