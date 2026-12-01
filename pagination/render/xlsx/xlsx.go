// Package xlsx renders spreadsheets (.xlsx, the Excel 97-2003 .xls, and
// CSV) to a display PDF: every sheet becomes a titled grid with Excel's
// column letters as the header and the row number as the first column, so
// a cell reference on the page matches the one a user would read in Excel.
// Only the rows and columns that hold a value are laid out, leading,
// interior and trailing blank ones alike; the grid keeps each row's real
// number and each column's real letter, so a stray cell far from the data
// costs one row or column rather than a page-filling expanse of empty
// boxes, and every address still reads as it does in Excel. A cell of only
// whitespace or invisible format characters is blank.
// Sheets wider than the page continue in column groups on the following
// pages (print semantics), and the print titles keep every cell
// identifiable on the page it lands on: the row-number column leads every
// group, the sheet's first laid-out row repeats under the letters on every
// page, and an empty cell with a filled one after it is drawn as a dash so
// the row reads back with one word per column.
//
// Every reader streams: .xlsx through excelize's row iterator, .xls through
// the xls package's Sink, CSV record by record. The cell budget (grid.go)
// sees each cell once and keeps values only while the workbook fits.
package xlsx

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/pdfwriter"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/xls"
	"github.com/xuri/excelize/v2"
)

const (
	MIMEXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	MIMEXLS  = "application/vnd.ms-excel"
	// MIMECSV is comma-separated text: a .csv upload, or a .txt of
	// comma-separated records (extraction.LooksCommaSeparated).
	MIMECSV = "text/csv"
	// MIMETSV is tab-separated text: a .tsv upload, or a .txt whose lines
	// split into the same number of tab-separated fields (an export from a
	// geology package such as Petra), which MIME detection names TSV.
	MIMETSV = extraction.MIMETSV
	// emptyCell marks an empty cell that has a filled one after it in the
	// row: an en dash, which reads as "blank" and is not a value Excel
	// formats a number or date into.
	emptyCell = "\u2013"
	// maxUnzipBytes caps what an .xlsx package may inflate to, summed over
	// its parts as its zip directory declares them.
	maxUnzipBytes = 256 << 20
	// maxXMLPartBytes is the part size past which excelize spills a part to
	// a temporary file instead of holding it in memory.
	maxXMLPartBytes = 64 << 20
)

type Renderer struct{}

func New() *Renderer { return &Renderer{} }

func (r *Renderer) Name() string { return extraction.GridRenderEngine }

func (r *Renderer) CanRender(mime string) bool {
	return mime == MIMEXLSX || mime == MIMEXLS || mime == MIMECSV || mime == MIMETSV
}

// SupportedFormats implements extraction.FormatLister.
func (r *Renderer) SupportedFormats(opts extraction.Options) []extraction.Format {
	grid := "laid out as a display PDF: a titled grid per sheet with Excel's column letters as the header and the row number as the first column. " +
		"Only the rows and columns that hold a value are laid out (a cell of only whitespace or invisible format characters is blank; " +
		"leading, interior and trailing blank rows and columns are all left out), and each laid-out row and column keeps its real row number and column letter, " +
		"so every address on the page is the one Excel shows. Sheets wider than the page continue as column groups on their own pages (print semantics); " +
		"the row-number column leads every group, the sheet's first laid-out row repeats under the letters on every page, " +
		"and an empty cell followed by a filled one in its row is drawn as an en dash. A sheet with no values reads \"(empty sheet)\". " +
		"Text and word boxes are read back from that PDF; it is never OCR'd. Formatted cell values are used (what Excel shows, not raw formulas)."
	// The caps are the renderer's own, so CSV carries them too: it is parsed
	// into a sheet and laid out by exactly this grid code.
	caps := " A workbook whose laid-out grid (laid-out rows times laid-out columns, summed over its sheets) is over limits.max_cells is summarized: each sheet of more than 1,000 laid-out rows " +
		"is laid out by its first 1,000, with a note under it giving the sheet's full size, and the upload succeeds with a warning naming each such sheet; " +
		"the graph stage reads every row of those sheets from the original file. Only a workbook whose summary is still over limits.max_cells " +
		"(many short sheets, or very wide ones) is refused with DOCUMENT_TOO_LARGE, with the full grid's exact size as observed; so is a render over limits.max_pages. " +
		"A workbook whose grid is over the ingest.extraction.max_rendered_spreadsheet_cells setting is not rendered at all: its sheets are written as pages of text in the same shape " +
		"(the sheet name, the column letters, one line per row led by its row number, 200 rows a page, every column on one line) with no display document, no word geometry and no cell anchors " +
		"(render_engine grid-text), and the graph stage builds its tables from the cells as before."
	lim := extraction.Limits{MaxPages: int64(opts.RenderedPageCap()), MaxCells: int64(opts.SpreadsheetCellCap())}
	xlsxLim, xlsLim := lim, lim
	xlsxLim.MaxTextBytes = maxUnzipBytes
	xlsLim.MaxTextBytes = xls.MaxStreamBytes
	return []extraction.Format{
		{MIME: MIMEXLSX, Extensions: []string{".xlsx"}, Category: extraction.CategoryRendered,
			Pipeline: "Every sheet is " + grid + caps + " A package whose parts, as its zip directory declares them, inflate past limits.max_text_bytes is refused with DOCUMENT_TOO_LARGE before it is opened.",
			OCR:      extraction.OCRNever, Limits: xlsxLim},
		{MIME: MIMEXLS, Extensions: []string{".xls"}, Category: extraction.CategoryRendered,
			Pipeline: "The Excel 97-2003 binary workbook (Excel 5/95 too) is read record by record, cell values put through their number formats, and every sheet is " + grid +
				" Chart sheets are skipped. A password-protected workbook is refused with DOCUMENT_UNREADABLE." + caps + " A Workbook stream over limits.max_text_bytes is refused with DOCUMENT_TOO_LARGE.",
			OCR: extraction.OCRNever, Limits: xlsLim},
		{MIME: MIMECSV, Extensions: []string{".csv"}, Category: extraction.CategoryRendered,
			Pipeline: "A .csv upload, or a .txt that is not tab-separated and whose records, read with CSV quoting, hold the same number of comma-separated fields " +
				"(at least five records of at least three fields, the same count on at least four records in five of the first 64 KiB), such as BSEE's production files. " +
				"A leading UTF-8 byte-order mark is dropped, text that is not valid UTF-8 is read as Windows-1252, and the fields are split on the semicolon " +
				"when the non-blank lines of the first 64 KiB (at least three) all hold the same number of semicolons (at least one) but not the same number of commas, otherwise on the comma. " +
				"Parsed record by record with lax quoting as one sheet named CSV, the record number standing for the row number, and " + grid + caps,
			OCR: extraction.OCRNever, Limits: lim},
		{MIME: MIMETSV, Extensions: []string{".tsv"}, Category: extraction.CategoryRendered,
			Pipeline: "Tab-separated text: a .tsv upload, or a .txt whose lines split into the same number of tab-separated fields " +
				"(at least three lines of at least three fields each, the same count on at least four lines in five of the first 64 KiB). " +
				"A leading UTF-8 byte-order mark is dropped and text that is not valid UTF-8 is read as Windows-1252. " +
				"Each line is one row and each tab separates two fields, with no quoting, as one sheet named TSV, the line number standing for the row number, and " + grid + caps +
				" A .txt that is neither tab- nor comma-separated is plain text.",
			OCR: extraction.OCRNever, Limits: lim},
	}
}

// RenderPDF is the forced render: the display PDF whatever the grid's size.
// The composite goes through LayoutPages instead.
func (r *Renderer) RenderPDF(ctx context.Context, doc extraction.Document) ([]byte, []string, error) {
	// The whole workbook is read and measured before anything is laid out,
	// so a cells refusal is never masked by, or mistaken for, a pages one.
	wb, err := readWorkbook(ctx, doc.Data, doc.MIME, doc.Options.SpreadsheetCellCap())
	if err != nil {
		return nil, nil, err
	}
	wb.headOnly(doc.Options.HeadOnly)
	return renderWorkbook(ctx, wb, doc.Options)
}

// LayoutPages implements extraction.PageLayouter: a workbook whose grid is
// within Options.MaxRenderedSpreadsheetCells is rendered to the display PDF,
// a larger one is laid out as pages of text with no display (textPages).
// The workbook is read once either way, under the cell cap.
func (r *Renderer) LayoutPages(ctx context.Context, doc extraction.Document) ([]byte, *extraction.Result, []string, error) {
	pdf, text, warnings, _, err := r.LayoutWorkbook(ctx, doc)
	return pdf, text, warnings, err
}

// LayoutWorkbook also returns the number of worksheets read during layout.
func (r *Renderer) LayoutWorkbook(ctx context.Context, doc extraction.Document) ([]byte, *extraction.Result, []string, int, error) {
	wb, err := readWorkbook(ctx, doc.Data, doc.MIME, doc.Options.SpreadsheetCellCap())
	if err != nil {
		return nil, nil, nil, 0, err
	}
	return layoutWorkbook(ctx, wb, doc.Options)
}

func layoutWorkbook(ctx context.Context, wb *workbook, opts extraction.Options) ([]byte, *extraction.Result, []string, int, error) {
	wb.headOnly(opts.HeadOnly)
	if wb.grid() > int64(opts.SpreadsheetRenderCap()) {
		res, err := textPages(ctx, wb)
		if err != nil {
			return nil, nil, nil, 0, err
		}
		return nil, res, nil, len(wb.sheets), nil
	}
	pdf, warnings, err := renderWorkbook(ctx, wb, opts)
	return pdf, nil, warnings, len(wb.sheets), err
}

// renderWorkbook lays a read workbook out as the display PDF.
func renderWorkbook(ctx context.Context, wb *workbook, opts extraction.Options) ([]byte, []string, error) {
	w := pdfwriter.New(ctx, opts.RenderedPageCap())
	for i, sh := range wb.sheets {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if i > 0 {
			w.PageBreak()
		}
		w.Paragraph(sh.name, pdfwriter.Heading)
		if len(sh.cells) == 0 {
			w.Paragraph("(empty sheet)", pdfwriter.Body)
			continue
		}
		header, lines := sh.layout()
		sh.cells = nil
		w.Grid(header, lines, pdfwriter.Style{Size: 8}, pdfwriter.GridOptions{RepeatCols: 1, RepeatRows: 1, EmptyCell: emptyCell})
		if sh.summarized {
			w.Paragraph(sh.summaryNote(), pdfwriter.Body)
		}
	}
	pdf, err := w.Bytes()
	if err != nil {
		return nil, nil, err
	}
	return pdf, summaryWarnings(wb), nil
}

// summaryWarnings names each sheet the cell cap summarized, so an upload
// says which sheets were not laid out in full. A series laid out by its
// head (Options.HeadOnly) is not warned about: its rows are all in its
// series table, and its pages' note says so.
func summaryWarnings(wb *workbook) []string {
	var out []string
	for _, sh := range wb.sheets {
		if sh.summarized && !sh.seriesHead {
			out = append(out, fmt.Sprintf("sheet %q: %s", sh.name, sh.summaryNote()))
		}
	}
	return out
}

// readXLSX streams every sheet of an .xlsx package into wb. The package's
// declared inflated size is checked before excelize opens it, which would
// otherwise report the same overflow as an unreadable file.
func readXLSX(data []byte, wb cellSink) error {
	if err := checkUnzipSize(data); err != nil {
		return err
	}
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{
		UnzipSizeLimit:    maxUnzipBytes,
		UnzipXMLSizeLimit: maxXMLPartBytes,
	})
	if err != nil {
		return fmt.Errorf("%w: open workbook: %v", extraction.ErrMalformedDocument, err)
	}
	defer f.Close()
	names := f.GetSheetList()
	if len(names) == 0 {
		return fmt.Errorf("%w: workbook has no sheets", extraction.ErrMalformedDocument)
	}
	skip, _ := wb.(sheetSkipper)
	for i, name := range names {
		if err := wb.Sheet(name); err != nil {
			return err
		}
		if skip != nil && skip.skips(i) {
			continue
		}
		if err := readXLSXSheet(f, name, wb); err != nil {
			return err
		}
	}
	return nil
}

// readXLSXSheet streams one sheet. The iterator steps through every row
// number, including the ones the sheet has no element for (those read as no
// cells), so the count of steps is the row's real number. A row comes back
// padded with empty strings out to its last cell; the padding is skipped
// before it reaches the budget, and the context is checked on every row,
// since one padded row can be sixteen thousand entries.
func readXLSXSheet(f *excelize.File, name string, wb cellSink) error {
	rows, err := f.Rows(name)
	if err != nil {
		return fmt.Errorf("%w: sheet %q: %v", extraction.ErrMalformedDocument, name, err)
	}
	defer rows.Close()
	for row := 0; rows.Next(); row++ {
		if row >= excelize.TotalRows {
			return fmt.Errorf("%w: sheet %q has a row past Excel's last row", extraction.ErrMalformedDocument, name)
		}
		cols, err := rows.Columns()
		if err != nil {
			return fmt.Errorf("%w: sheet %q: %v", extraction.ErrMalformedDocument, name, err)
		}
		if err := wb.context().Err(); err != nil {
			return err
		}
		for col, text := range cols {
			if text == "" {
				continue
			}
			if err := wb.Cell(row, col, text); err != nil {
				return err
			}
		}
	}
	if err := rows.Error(); err != nil {
		return fmt.Errorf("%w: sheet %q: %v", extraction.ErrMalformedDocument, name, err)
	}
	return nil
}

// checkUnzipSize refuses a package whose parts declare more inflated bytes
// than maxUnzipBytes, the sum excelize itself checks. Only the zip
// directory is read; excelize's own limits, which see the real sizes,
// remain the backstop for a directory that understates them.
func checkUnzipSize(data []byte) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if zr == nil {
		return fmt.Errorf("%w: open workbook: %v", extraction.ErrMalformedDocument, err)
	}
	var total uint64
	for _, f := range zr.File {
		total += f.UncompressedSize64
		if total < f.UncompressedSize64 { // wrapped
			total = math.MaxUint64
			break
		}
	}
	if total <= maxUnzipBytes {
		return nil
	}
	return &extraction.DocumentTooLargeError{
		Limit:      extraction.LimitMaxTextBytes,
		LimitValue: maxUnzipBytes,
		Observed:   int64(min(total, math.MaxInt64)),
		Subject:    "the workbook",
	}
}

// readTSV reads tab-separated text into wb as one sheet named TSV; a line's
// number stands for its row number. The text is decoded first (decodeText).
// A tab always separates two fields and a quote is an ordinary character:
// the exports this serves never quote, and reading their quotes as CSV
// quoting runs a stray one over every line after it.
func readTSV(data []byte, wb cellSink) error {
	return readTSVRows(bytes.NewReader(decodeText(data)), wb)
}

func readTSVRows(src io.Reader, wb cellSink) error {
	if err := wb.Sheet("TSV"); err != nil {
		return err
	}
	rd := bufio.NewReader(src)
	for row := 0; ; row++ {
		line, err := rd.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if len(line) == 0 {
			return nil
		}
		line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
		if err := wb.step(1); err != nil {
			return err
		}
		for col, field := range bytes.Split(line, []byte("\t")) {
			if err := wb.Cell(row, col, string(field)); err != nil {
				return err
			}
		}
	}
}

// readCSV streams a CSV file into wb as one sheet named CSV; a record's
// number stands for its row number. The text is decoded first (decodeText)
// and its delimiter read off its first lines (csvDelimiter).
func readCSV(data []byte, wb cellSink) error {
	data = decodeText(data)
	return readCSVRows(bytes.NewReader(data), csvDelimiter(data), wb)
}

func readCSVRows(src io.Reader, delimiter rune, wb cellSink) error {
	rd := csv.NewReader(src)
	rd.Comma = delimiter
	rd.FieldsPerRecord = -1
	rd.LazyQuotes = true
	rd.TrimLeadingSpace = false
	rd.ReuseRecord = true
	if err := wb.Sheet("CSV"); err != nil {
		return err
	}
	for row := 0; ; row++ {
		rec, err := rd.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: csv: %v", extraction.ErrMalformedDocument, err)
		}
		if err := wb.step(1); err != nil {
			return err
		}
		for col, text := range rec {
			if err := wb.Cell(row, col, text); err != nil {
				return err
			}
		}
	}
}
