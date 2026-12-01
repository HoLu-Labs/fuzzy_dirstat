package extraction

import "context"

// Workbook is a spreadsheet as its cells: what the grid renderer lays out,
// read from the original upload before anything is laid out. The graph
// stage reads it again to build graph rows straight from the cells instead
// of asking a model to read the rendered text back (tabular mode).
type Workbook struct {
	Sheets []Sheet
}

// Sheet is one sheet's non-blank cells, ordered by row and then column.
// Coordinates are the zero-based positions the renderer uses: row r is
// printed as row number r+1 and column c under its Excel letter, so a cell
// here names exactly one cell of the display document.
//
// A workbook over the cell cap is summarized rather than refused: every
// sheet of more than SpreadsheetSummaryRows rows keeps only its first
// SpreadsheetSummaryRows rows here and in the display document, and is
// marked Summarized with its full size in TotalRows and TotalCols. Its other
// rows are read from the original bytes with a WorkbookStreamer.
type Sheet struct {
	Name  string
	Cells []Cell
	// Summarized marks a sheet whose rows past the first
	// SpreadsheetSummaryRows were neither laid out nor read into Cells.
	Summarized bool
	// TotalRows and TotalCols are how many rows and columns of the whole
	// sheet hold a value, summarized or not.
	TotalRows, TotalCols int
}

// SpreadsheetSummaryRows is how many rows of a sheet a workbook over the
// cell cap keeps, in the display document and in what the graph stage
// reads: the same number for both, so every cell the graph stage reads is
// a cell the display shows. Long enough for a person to see the sheet's
// shape, and for the classifier, which reads the first 25 rows.
const SpreadsheetSummaryRows = 1000

// Cell is one non-blank cell: the text the display document shows for it.
type Cell struct {
	Row, Col int
	Text     string
}

// WorkbookReader reads a spreadsheet's cells without laying them out. The
// grid renderer implements it with the same readers and the same cell cap
// it renders with, so the graph stage sees exactly the cells the display
// document shows, at the same addresses.
type WorkbookReader interface {
	// CanReadWorkbook reports whether the reader handles the MIME type.
	CanReadWorkbook(mime string) bool
	// ReadWorkbook reads every sheet. maxCells caps the laid-out grid as
	// Options.MaxSpreadsheetCells does for a render: a workbook over it has
	// its long sheets summarized (Sheet.Summarized), and only a workbook
	// whose summary is still over it is refused with a
	// *DocumentTooLargeError.
	ReadWorkbook(ctx context.Context, data []byte, mime string, maxCells int) (Workbook, error)
}

// WorkbookStreamer reads one sheet of a spreadsheet row by row from the
// original bytes, holding one row at a time: how a summarized sheet's rows
// are read in full. fn gets each row that holds a value, in row order, with
// its non-blank cells in column order; an error from fn stops the read and
// is returned.
type WorkbookStreamer interface {
	StreamSheet(ctx context.Context, data []byte, mime string, sheet int, fn func(row int, cells []Cell) error) error
}
