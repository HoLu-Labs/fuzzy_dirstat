package xlsx

import (
	"context"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

// A spreadsheet too large to render (Options.MaxRenderedSpreadsheetCells)
// is laid out as pages of text alone. The text is the grid's own shape, the
// one the render reads back through pdfium, so everything that reads a
// rendered sheet reads these pages unchanged: the sheet name heading the
// sheet's first page, the column letters and the sheet's first laid-out row
// (its header, typically) at the top of every page, then one line per
// laid-out row led by its real row number, an empty cell followed by a
// filled one drawn as the empty marker and trailing empties left out. What
// differs: every column is on one line (nothing has to fit a page width, so
// there are no column groups), a page holds textRowsPerPage rows, and there
// is no display document, no word geometry and no cell anchor.

// textRowsPerPage is how many laid-out rows one text page holds. A render
// holds about 38 dense rows a page per column group; 200 whole rows a page
// keeps the page count of a million-row export in the thousands while a
// page's text stays well under a megabyte for a wide sheet.
const textRowsPerPage = 200

// emptySheetText is what a sheet with no values reads, as the render says.
const emptySheetText = "(empty sheet)"

// textPages lays a read workbook out as text pages. Each sheet starts a new
// page, as it does in the render.
func textPages(ctx context.Context, wb *workbook) (*extraction.Result, error) {
	var pages []extraction.Page
	add := func(text string) {
		pages = append(pages, extraction.Page{Number: len(pages) + 1, Text: text, Method: extraction.MethodNative})
	}
	for _, sh := range wb.sheets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(sh.cells) == 0 {
			add(sh.name + "\n" + emptySheetText)
			continue
		}
		header, lines := sh.layout()
		sh.cells = nil
		letters := strings.Join(header[1:], " ") // header[0] is the row-number column, unnamed
		top := rowLine(lines[0])
		for start := 0; start < len(lines); start += textRowsPerPage {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			end := min(start+textRowsPerPage, len(lines))
			var b strings.Builder
			if start == 0 {
				b.WriteString(sh.name)
				b.WriteByte('\n')
			}
			b.WriteString(letters)
			b.WriteByte('\n')
			if start > 0 {
				b.WriteString(top)
				b.WriteByte('\n')
			}
			for i := start; i < end; i++ {
				if i > start {
					b.WriteByte('\n')
				}
				b.WriteString(rowLine(lines[i]))
			}
			if end == len(lines) && sh.summarized {
				b.WriteString("\n")
				b.WriteString(sh.summaryNote())
			}
			add(b.String())
		}
	}
	return &extraction.Result{
		Pages:           pages,
		Method:          extraction.MethodNative,
		Engine:          extraction.GridTextEngine,
		RenderEngine:    extraction.GridTextEngine,
		SourcePageCount: len(pages),
		Warnings:        summaryWarnings(wb),
	}, nil
}

// rowLine is one laid-out row as the render reads it back: its cells (the
// row number first) one space apart, an empty cell followed by a filled one
// drawn as the empty marker, trailing empties left out, and every cell's
// whitespace folded to single spaces so a cell holding a newline cannot
// break the one-line-per-row shape the readers rely on.
func rowLine(cells []string) string {
	last := -1
	for i := len(cells) - 1; i >= 0; i-- {
		if strings.TrimSpace(cells[i]) != "" {
			last = i
			break
		}
	}
	var b strings.Builder
	for i := 0; i <= last; i++ {
		if i > 0 {
			b.WriteByte(' ')
		}
		fields := strings.Fields(cells[i])
		if len(fields) == 0 {
			b.WriteString(emptyCell)
			continue
		}
		b.WriteString(strings.Join(fields, " "))
	}
	return b.String()
}
