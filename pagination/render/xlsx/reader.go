package xlsx

import (
	"context"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/xls"
)

// readWorkbook reads a spreadsheet of any supported type into a workbook
// and closes the read, so a workbook over the cell cap is refused with its
// exact size. It is the one reader: RenderPDF lays out what it returns and
// ReadWorkbook hands the same cells to the graph stage.
func readWorkbook(ctx context.Context, data []byte, mime string, maxCells int) (*workbook, error) {
	wb := newWorkbook(ctx, maxCells)
	err := readInto(data, mime, wb)
	if err == nil {
		err = wb.finish()
	}
	if err != nil {
		return nil, err
	}
	return wb, nil
}

// readInto streams a spreadsheet of any supported type into sink.
func readInto(data []byte, mime string, sink cellSink) error {
	switch mime {
	case MIMECSV:
		return readCSV(data, sink)
	case MIMETSV:
		return readTSV(data, sink)
	case MIMEXLS:
		return xls.Read(data, sink)
	default:
		return readXLSX(data, sink)
	}
}

// CanReadWorkbook implements extraction.WorkbookReader: every type the
// renderer lays out as a grid.
func (r *Renderer) CanReadWorkbook(mime string) bool { return r.CanRender(mime) }

// ReadWorkbook implements extraction.WorkbookReader. The cells are the ones
// RenderPDF would lay out, at the addresses it would print, under the same
// cap; a non-positive maxCells means the default cap.
func (r *Renderer) ReadWorkbook(ctx context.Context, data []byte, mime string, maxCells int) (extraction.Workbook, error) {
	if maxCells <= 0 {
		maxCells = extraction.DefaultMaxSpreadsheetCells
	}
	wb, err := readWorkbook(ctx, data, mime, maxCells)
	if err != nil {
		return extraction.Workbook{}, err
	}
	out := extraction.Workbook{Sheets: make([]extraction.Sheet, len(wb.sheets))}
	for i, sh := range wb.sheets {
		out.Sheets[i] = sh.extracted()
	}
	return out, nil
}
