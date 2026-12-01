package xlsx

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"unicode"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

// A workbook's grid is what gets laid out: the rows and columns of each
// sheet that hold a value, and nothing between them. Every reader (.xlsx,
// .xls and CSV) streams its cells into one workbook, so the cell budget
// lives here and nowhere else.
//
// The budget is the laid-out grid, rows times columns per sheet summed over
// the workbook. Values are kept while the whole running grid is within the
// cap. The first cell past it does not refuse the workbook: it summarizes
// it. Every sheet is cut to its first extraction.SpreadsheetSummaryRows
// rows, and from then on a sheet keeps cells only while it is within that
// head, while the read goes on counting every row and column in sets that
// grow with the runs in use, not with how far out they lie. A summarized
// sheet's other rows are read from the original bytes, one at a time, by
// StreamSheet.
//
// A workbook whose summary is itself over the cap (sheets too wide for even
// their heads to fit) cannot be helped by summarizing: the moment the kept
// cells pass the cap every value is dropped, the read only counts, and the
// workbook is refused with its full grid, exactly, so a caller that raises
// the cap to the observed figure gets the workbook in.

// cellSink is what a reader streams a workbook into: the workbook that
// collects its cells, or a sheetStream that hands one sheet's rows on.
type cellSink interface {
	Sheet(name string) error
	Cell(row, col int, text string) error
	step(n int) error
	context() context.Context
}

// workbook collects a workbook's visible cells, sheet by sheet.
type workbook struct {
	ctx      context.Context
	maxCells int64
	headRows int // rows a sheet keeps once the workbook is over maxCells
	sheets   []*sheet
	done     int64 // the full grid of every sheet before the current one
	keptDone int64 // the kept grid of every sheet before the current one
	over     bool  // the running grid passed maxCells: sheets cut to their heads
	hopeless bool  // even the heads passed maxCells: values dropped, counting only
	steps    int
}

// sheet is one sheet's visible cells and the rows and columns they use.
// Coordinates are zero-based sheet (or CSV record and field) positions.
// rows and cols are the whole sheet's; keptRows and keptCols are those of
// the cells kept, which are all of them unless the sheet is summarized.
type sheet struct {
	name               string
	cells              []cell
	rows, cols         indexSet
	keptRows, keptCols indexSet
	summarized         bool
	// seriesHead marks a sheet summarized because Options.HeadOnly said its
	// rows are kept in a series table, not because the workbook was over
	// the cell cap.
	seriesHead bool
}

type cell struct {
	row, col int
	text     string
}

func newWorkbook(ctx context.Context, maxCells int) *workbook {
	return &workbook{ctx: ctx, maxCells: int64(maxCells), headRows: extraction.SpreadsheetSummaryRows}
}

func (wb *workbook) context() context.Context { return wb.ctx }

// step records n units of reading work (rows, records, cells, padding a
// reader had to walk) and checks for cancellation once per 1024 of them.
func (wb *workbook) step(n int) error {
	before := wb.steps
	wb.steps += n
	if wb.steps>>10 != before>>10 {
		return wb.ctx.Err()
	}
	return nil
}

// Sheet starts the next sheet; it implements xls.Sink.
func (wb *workbook) Sheet(name string) error {
	if n := len(wb.sheets); n > 0 {
		wb.done += wb.sheets[n-1].fullGrid()
		wb.keptDone += wb.sheets[n-1].grid()
	}
	wb.sheets = append(wb.sheets, &sheet{name: name})
	return wb.ctx.Err()
}

// Cell adds one cell to the current sheet; it implements xls.Sink. A blank
// cell is not a value and takes no room in the grid.
func (wb *workbook) Cell(row, col int, text string) error {
	if err := wb.step(1); err != nil {
		return err
	}
	if blank(text) {
		return nil
	}
	sh := wb.sheets[len(wb.sheets)-1]
	sh.rows.add(row)
	sh.cols.add(col)
	if wb.hopeless {
		return nil
	}
	if !wb.over && wb.done+sh.fullGrid() > wb.maxCells {
		wb.over = true
		wb.keptDone = 0
		for _, s := range wb.sheets {
			s.cutToHead(wb.headRows)
			if s != sh {
				wb.keptDone += s.grid()
			}
		}
	}
	if wb.over && sh.keptRows.n >= wb.headRows && !sh.keptRows.contains(row) {
		sh.summarized = true
		return nil
	}
	sh.cells = append(sh.cells, cell{row: row, col: col, text: text})
	sh.keptRows.add(row)
	sh.keptCols.add(col)
	if wb.over && wb.keptDone+sh.grid() > wb.maxCells {
		wb.hopeless = true
		for _, s := range wb.sheets {
			s.cells = nil
		}
	}
	return nil
}

// cutToHead keeps the cells of the sheet's first n rows that hold a value,
// marking the sheet summarized when that drops any.
func (sh *sheet) cutToHead(n int) {
	if sh.keptRows.n <= n {
		return
	}
	cutoff := sh.keptRows.list()[n-1]
	kept := sh.cells[:0]
	var rows, cols indexSet
	for _, c := range sh.cells {
		if c.row <= cutoff {
			kept = append(kept, c)
			rows.add(c.row)
			cols.add(c.col)
		}
	}
	// Release text from the discarded rows before reading the rest of a large file.
	clear(sh.cells[len(kept):])
	sh.cells, sh.keptRows, sh.keptCols, sh.summarized = slices.Clone(kept), rows, cols, true
}

// headOnly lays out by its head (cutToHead) every sheet that would be laid
// out whole past its first headRows rows and that keep says is kept
// elsewhere (Options.HeadOnly). keep is asked with the whole sheet, the
// cells the graph stage reads it by, so the two reach one verdict.
func (wb *workbook) headOnly(keep func(extraction.Sheet) bool) {
	if keep == nil {
		return
	}
	for _, sh := range wb.sheets {
		if sh.summarized || sh.keptRows.n <= wb.headRows {
			continue
		}
		if keep(sh.extracted()) {
			sh.cutToHead(wb.headRows)
			sh.seriesHead = true
		}
	}
}

// extracted is the sheet as extraction.Sheet: its kept cells in row and
// then column order (streaming readers deliver row by row; the .xls reader
// may not), and its full size.
func (sh *sheet) extracted() extraction.Sheet {
	cells := make([]extraction.Cell, len(sh.cells))
	for k, c := range sh.cells {
		cells[k] = extraction.Cell{Row: c.row, Col: c.col, Text: c.text}
	}
	slices.SortStableFunc(cells, func(a, b extraction.Cell) int {
		if a.Row != b.Row {
			return cmp.Compare(a.Row, b.Row)
		}
		return cmp.Compare(a.Col, b.Col)
	})
	return extraction.Sheet{Name: sh.name, Cells: cells, Summarized: sh.summarized, TotalRows: sh.rows.n, TotalCols: sh.cols.n}
}

// finish closes the read. A workbook over the cap has been summarized, and
// is refused, with its full grid exactly, only when even its summary was
// over the cap.
func (wb *workbook) finish() error {
	if !wb.hopeless {
		return nil
	}
	return &extraction.DocumentTooLargeError{
		Limit:      extraction.LimitMaxCells,
		LimitValue: wb.maxCells,
		Observed:   wb.fullGrid(),
		Subject:    "the workbook",
	}
}

// fullGrid is the workbook's grid laid out in full, every row of every
// sheet: what a refusal reports.
func (wb *workbook) fullGrid() int64 {
	total := wb.done
	if n := len(wb.sheets); n > 0 {
		total += wb.sheets[n-1].fullGrid()
	}
	return total
}

// grid is the sheet's laid-out cell count, the row-number column excluded:
// its kept rows times its kept columns.
func (sh *sheet) grid() int64 { return int64(sh.keptRows.n) * int64(sh.keptCols.n) }

// fullGrid is what the sheet's grid would be laid out in full.
func (sh *sheet) fullGrid() int64 { return int64(sh.rows.n) * int64(sh.cols.n) }

// grid is the workbook's laid-out cell count, summarized sheets at their
// heads: what decides between a display render and text pages.
func (wb *workbook) grid() int64 {
	var total int64
	for _, sh := range wb.sheets {
		total += sh.grid()
	}
	return total
}

// summaryNote is the line a summarized sheet's pages end with, and the
// extraction warning that goes with it. Its counts are of the sheet's rows
// that hold a value, header and title rows among them, so a table read from
// the sheet holds fewer rows than it says.
func (sh *sheet) summaryNote() string {
	why := "The workbook is over the spreadsheet cell limit, so the rest is not laid out; the graph stage reads every row from the original file."
	if sh.seriesHead {
		why = "The sheet reads as a series, so the rest is not laid out: the graph stage loads every row from the original file into a series table, where its rows are queried and cited."
	}
	return fmt.Sprintf("Only the first %s of this sheet's %s rows (header and title rows included) are laid out here (%s columns). %s",
		count(sh.keptRows.n), count(sh.rows.n), count(sh.cols.n), why)
}

// count writes n with its thousands grouped by commas, as a note is read.
func count(n int) string {
	digits := strconv.Itoa(n)
	var b []byte
	for i := range len(digits) {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b = append(b, ',')
		}
		b = append(b, digits[i])
	}
	return string(b)
}

// layout is the sheet as the grid writer takes it: the header of column
// letters and one line per laid-out row, each led by its real row number,
// so every cell sits under its own address however many blank rows and
// columns were skipped. Blank cells inside the grid are empty strings.
func (sh *sheet) layout() (header []string, lines [][]string) {
	rows, cols := sh.keptRows.list(), sh.keptCols.list()
	header = make([]string, len(cols)+1)
	for i, c := range cols {
		header[i+1] = columnName(c)
	}
	lines = make([][]string, len(rows))
	for i, r := range rows {
		lines[i] = make([]string, len(cols)+1)
		lines[i][0] = strconv.Itoa(r + 1)
	}
	for _, c := range sh.cells {
		ri, _ := slices.BinarySearch(rows, c.row)
		ci, _ := slices.BinarySearch(cols, c.col)
		lines[ri][ci+1] = c.text
	}
	return header, lines
}

// blank reports whether a cell shows nothing: only whitespace and
// invisible format characters (zero-width space, byte-order mark, ...).
func blank(s string) bool {
	for _, r := range s {
		if !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

// columnName is Excel's letter name for a zero-based column: A, ..., Z,
// AA, .... It does not stop at XFD, since a CSV record can be wider.
func columnName(col int) string {
	var b []byte
	for n := col + 1; n > 0; n = (n - 1) / 26 {
		b = append(b, byte('A'+(n-1)%26))
	}
	slices.Reverse(b)
	return string(b)
}

// indexSet is a set of non-negative ints held as sorted, disjoint runs of
// consecutive members, so its size follows how the members are spread and
// not how large they are: a dense column is one run, a far row is one run,
// and nothing is held for the gap before it. Members arriving in ascending
// order, as rows do, extend or append to the last run; one already present
// is found by binary search; a new member below the last run, which only an
// out-of-order source (.xls) produces, goes to a map.
type indexSet struct {
	runs  []run
	extra map[int]struct{}
	n     int
}

type run struct{ lo, hi int } // inclusive

func (s *indexSet) add(i int) {
	if k := len(s.runs); k == 0 || i > s.runs[k-1].hi {
		if k > 0 && i == s.runs[k-1].hi+1 {
			s.runs[k-1].hi = i
		} else {
			s.runs = append(s.runs, run{i, i})
		}
		s.n++
		return
	}
	k, _ := slices.BinarySearchFunc(s.runs, i, func(r run, i int) int {
		switch {
		case r.hi < i:
			return -1
		case r.lo > i:
			return 1
		}
		return 0
	})
	if k < len(s.runs) && s.runs[k].lo <= i {
		return
	}
	if _, ok := s.extra[i]; ok {
		return
	}
	if s.extra == nil {
		s.extra = map[int]struct{}{}
	}
	s.extra[i] = struct{}{}
	s.n++
}

// contains reports whether i is a member.
func (s *indexSet) contains(i int) bool {
	if k := len(s.runs); k > 0 && s.runs[k-1].lo <= i && i <= s.runs[k-1].hi {
		return true // the common case: the row being read
	}
	k, _ := slices.BinarySearchFunc(s.runs, i, func(r run, i int) int {
		switch {
		case r.hi < i:
			return -1
		case r.lo > i:
			return 1
		}
		return 0
	})
	if k < len(s.runs) && s.runs[k].lo <= i {
		return true
	}
	_, ok := s.extra[i]
	return ok
}

// list is the members in ascending order.
func (s *indexSet) list() []int {
	out := make([]int, 0, s.n)
	for _, r := range s.runs {
		for i := r.lo; i <= r.hi; i++ {
			out = append(out, i)
		}
	}
	if len(s.extra) > 0 {
		for i := range s.extra {
			out = append(out, i)
		}
		slices.Sort(out)
	}
	return out
}
