// Package sheetlayout identifies the rows and columns used to lay out a worksheet.
package sheetlayout

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

// Kind is what a sheet is, as far as the graph is concerned.
type Kind string

const (
	// KindTable is a header over many rows that look alike: each row is one
	// thing, so each becomes one graph entry.
	KindTable Kind = "table"
	// KindDocument is anything else with text in it: a form typed into a
	// grid, notes, a letter. It is read by the model as before.
	KindDocument Kind = "document"
	// KindSeries is measurements over time or depth: a header of periods,
	// or a date (or depth) column with nothing but numbers beside it.
	KindSeries Kind = "series"
	// KindEmpty has no cells.
	KindEmpty Kind = "empty"
)

// Thresholds of the classifier. They are starting points, tuned on real
// workbooks; the rule they serve is that a sheet the classifier is unsure
// about is a document, because a document is what every sheet was before.
const (
	// headerSearchRows is how far down a sheet its header is looked for.
	headerSearchRows = 25
	// consistencyRows is how many rows under a candidate header are
	// checked for looking alike.
	consistencyRows = 50
	// minConsistentShare of those rows must sit under the header.
	minConsistentShare = 0.8
	// minLabelShare of a header row's cells must be labels.
	minLabelShare = 0.8
	// minFill is the least share of the table's grid (data rows times
	// header columns) that must hold a value.
	minFill = 0.35
	// maxOneCellRows is the most rows of a table that may hold one cell
	// each (a section title, a note).
	maxOneCellRows = 0.2
	// maxLongCells is the most cells of a table that may be prose.
	maxLongCells = 0.05
	// longCellRunes makes a cell prose.
	longCellRunes = 100
	// maxOutsideCells is the most data cells that may sit in columns the
	// header does not name; more means the header is not this data's.
	maxOutsideCells = 0.25
	// minFormLabelRows: a sheet with this share of rows led by a "Label:"
	// cell is a form.
	minFormLabelRows = 0.3
	// minPeriodHeader is the share of a header's cells that must be periods
	// for the sheet to be a series laid out one period per column.
	minPeriodHeader = 0.6
	// minTypedShare is the share of a column's values that must be one
	// type for the column to be that type.
	minTypedShare = 0.9
	// DefaultMinRows is the fewest data rows a table needs
	// (post_processing.graphdb.tabular_min_rows).
	DefaultMinRows = 5
)

// Row is one sheet row that holds a value, with its cells by column.
type Row struct {
	// Number is the zero-based sheet row; the display shows Number+1.
	Number int
	Cells  []extraction.Cell // ordered by column, none blank
	// Block is the block the row belongs to on a sheet whose header
	// repeats under each block (Table.Blocks[Block-1] is its label row);
	// 0 on any other sheet.
	Block int
}

// text is the row's cell at column col, or "".
func (r Row) Text(col int) string {
	for _, c := range r.Cells {
		if c.Col == col {
			return c.Text
		}
		if c.Col > col {
			break
		}
	}
	return ""
}

// RowsOf groups a sheet's cells by row. The cells arrive ordered by row and
// column (extraction.WorkbookReader).
func RowsOf(sh extraction.Sheet) []Row {
	var rows []Row
	for _, c := range sh.Cells {
		if strings.TrimSpace(c.Text) == "" {
			continue
		}
		if n := len(rows); n == 0 || rows[n-1].Number != c.Row {
			rows = append(rows, Row{Number: c.Row})
		}
		rows[len(rows)-1].Cells = append(rows[len(rows)-1].Cells, c)
	}
	return rows
}

// Layout is a table's header: which sheet columns it names and what it
// calls them. Two tables with the same layout are the same export and are
// mapped onto the ontology once.
type Layout struct {
	// HeaderRows is how many sheet rows the header takes: 1, or 2 when a
	// row of group names sits over the column names (ADDRESS over STREET,
	// CITY, ...), folded into "ADDRESS/CITY".
	HeaderRows int
	// HeaderRow is the zero-based sheet row of the header's first row.
	HeaderRow int
	// Names are the header's column names in column order, as shown.
	Names []string
	// Cols are the sheet columns the names head, parallel to Names.
	Cols []int
	// Blocks is true when the header repeats under each block of rows, a
	// label row above each block (a report of several groups): the sheet
	// is read as one table whose rows know their block.
	Blocks bool
}

// Position returns the header position of sheet column col, or -1.
func (l Layout) Position(col int) int {
	for i, c := range l.Cols {
		if c == col {
			return i
		}
	}
	return -1
}

// NormalizeHeader is how a header name is compared: case-folded, trimmed,
// inner whitespace collapsed.
func NormalizeHeader(name string) string {
	return strings.ToLower(collapseSpace(name))
}

// Fingerprint identifies the layout: its normalized names in order and how
// many rows the header takes. It ignores where on the sheet the table sits,
// so the same export pasted one column to the right is the same layout.
func (l Layout) Fingerprint() string {
	h := sha256.New()
	fmt.Fprintf(h, "tabular-layout-v1\n%d\n", l.HeaderRows)
	for _, n := range l.Names {
		h.Write([]byte(NormalizeHeader(n)))
		h.Write([]byte{0x1f})
	}
	if l.Blocks {
		// Only a block layout adds this line, so the fingerprint of every
		// layout met before it existed is unchanged.
		h.Write([]byte("blocks\x1f"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ShortFingerprint is the first twelve characters of a fingerprint, for
// messages a person reads.
func ShortFingerprint(fp string) string {
	if len(fp) > 12 {
		return fp[:12]
	}
	return fp
}

// Classification is what Classify decided about a sheet and why.
type Classification struct {
	Kind Kind
	// Reason says, in plain words, why the sheet is that kind.
	Reason string
	// Layout is the header of a table (and of a series found under a
	// header); nil otherwise.
	Layout *Layout
	// DataRows are the rows under the header of a table or series.
	DataRows []Row
	// Title are the rows above the header: a title line, a note. A mapping
	// may take a value every row shares from one of their cells.
	Title []Row
	// Blocks are the label rows of a block layout (Layout.Blocks), one per
	// block in order; a block with no label row has an empty Row here.
	Blocks []Row
}

// HeaderOnly reports whether the sheet holds a header row and nothing
// under it: an empty export, with nothing to ask about.
func HeaderOnly(sh extraction.Sheet) bool {
	rows := RowsOf(sh)
	return len(rows) == 1 && LabelRow(rows[0])
}

// TitleRows are the rows of a sheet above the layout's header.
func TitleRows(rows []Row, l Layout) []Row {
	var out []Row
	for _, r := range rows {
		if r.Number < l.HeaderRow {
			out = append(out, r)
		}
	}
	return out
}

// Classify decides what a sheet is. It never calls a model: a table is a
// header row over at least minRows rows that sit under it, mostly filled,
// with short values; a series is periods across the top or dates and
// numbers down the columns; anything else that holds text is a document.
func Classify(sh extraction.Sheet, minRows int) Classification {
	if minRows < 1 {
		minRows = DefaultMinRows
	}
	rows := RowsOf(sh)
	if len(rows) == 0 {
		return Classification{Kind: KindEmpty, Reason: "no cells"}
	}
	if len(rows) == 1 && LabelRow(rows[0]) {
		return Classification{Kind: KindEmpty, Reason: "a header row with nothing under it"}
	}
	if share := formLabelShare(rows); share >= minFormLabelRows {
		return Classification{Kind: KindDocument, Reason: fmt.Sprintf("%.0f%% of its rows are led by a \"Label:\" cell, so it is a form", share*100)}
	}
	for i := 0; i < len(rows) && i < headerSearchRows; i++ {
		if periodRow(rows[i]) && len(rows)-i-1 >= minRows && headsValues(rows, i) {
			// The period row is the layout: the importer unpivots the
			// columns it names, and a saved decision is keyed by it.
			l := Layout{HeaderRows: 1, HeaderRow: rows[i].Number}
			for _, c := range rows[i].Cells {
				l.Names = append(l.Names, collapseSpace(c.Text))
				l.Cols = append(l.Cols, c.Col)
			}
			return Classification{Kind: KindSeries, Reason: fmt.Sprintf("row %d is a header of periods, one column per period", rows[i].Number+1), Layout: &l, DataRows: rows[i+1:], Title: rows[:i]}
		}
	}
	layout, dataStart, ok := FindHeader(rows)
	if !ok {
		return Classification{Kind: KindDocument, Reason: "no header row over rows that look alike"}
	}
	if t, blocks, ok := blockTable(rows, layout, dataStart); ok {
		c := Classification{Layout: &t.Layout, DataRows: t.Rows, Title: t.Title, Blocks: t.Blocks}
		if len(t.Rows) < minRows {
			c.Kind, c.Reason = KindDocument, fmt.Sprintf("%d row(s) under a header repeated %d times, fewer than the %d a table needs", len(t.Rows), blocks, minRows)
			c.Layout, c.DataRows, c.Title, c.Blocks = nil, nil, nil, nil
			return c
		}
		// A report of blocks is measured like any table: a block of
		// periods with numbers beside them (a monthly history per site)
		// is a series, its block label naming the thing measured.
		if st := statsOf(t.Layout, t.Rows); st.series {
			c.Kind = KindSeries
			c.Reason = fmt.Sprintf("a %d-column header repeated under %d blocks, %d rows in all: %s", len(t.Layout.Names), blocks, len(t.Rows), st.seriesReason)
			return c
		}
		c.Kind = KindTable
		c.Reason = fmt.Sprintf("a %d-column header repeated under %d blocks, %d rows in all", len(t.Layout.Names), blocks, len(t.Rows))
		return c
	}
	data := rows[dataStart:]
	c := Classification{Layout: &layout, DataRows: data, Title: TitleRows(rows, layout)}
	if len(data) < minRows {
		c.Kind, c.Reason = KindDocument, fmt.Sprintf("%d row(s) under the header, fewer than the %d a table needs", len(data), minRows)
		c.Layout, c.DataRows = nil, nil
		return c
	}
	st := statsOf(layout, data)
	if st.series {
		c.Kind, c.Reason = KindSeries, st.seriesReason
		return c
	}
	reject := func(reason string) Classification {
		return Classification{Kind: KindDocument, Reason: reason}
	}
	switch {
	case st.fill < minFill:
		return reject(fmt.Sprintf("only %.0f%% of the grid under the header holds a value", st.fill*100))
	case st.oneCellRows >= maxOneCellRows:
		return reject(fmt.Sprintf("%.0f%% of the rows under the header hold one cell", st.oneCellRows*100))
	case st.longCells >= maxLongCells:
		return reject(fmt.Sprintf("%.0f%% of its cells are longer than %d characters", st.longCells*100, longCellRunes))
	case st.outside > maxOutsideCells:
		return reject(fmt.Sprintf("%.0f%% of the values sit in columns the header does not name", st.outside*100))
	}
	if form, why := keyValueForm(layout, data); form {
		return reject(why)
	}
	c.Kind = KindTable
	c.Reason = fmt.Sprintf("a %d-column header over %d rows, %.0f%% filled", len(layout.Names), len(data), st.fill*100)
	return c
}

// maxFormValueTypeShare: a two-column sheet of distinct labels is a form
// when no one kind (text, number, date) covers this share of its values.
// maxShortFormRows: one that short is a form whatever its values. A short
// two-column table read by the model loses nothing; a contract form whose
// values are all names, read as a table, loses its facts.
const (
	maxFormValueTypeShare = 0.8
	maxShortFormRows      = 60
)

// keyValueForm reports whether a two-column sheet is one record laid out as
// label and value pairs with no colon after the labels ("Customer" beside
// "Jane Doe"): the first column, the header's first cell included, is all
// distinct labels, and either the sheet is short or the second column
// mixes names, numbers and dates as the fields of one record do and the
// values of one column do not. Such a sheet read as a table has a header
// made of its first pair.
func keyValueForm(l Layout, data []Row) (bool, string) {
	if len(l.Cols) != 2 {
		return false, ""
	}
	seen := map[string]bool{NormalizeHeader(l.Names[0]): true}
	var kinds [3]int
	values := 0
	for _, r := range data {
		key := r.Text(l.Cols[0])
		if !isLabel(key) || seen[NormalizeHeader(key)] {
			return false, ""
		}
		seen[NormalizeHeader(key)] = true
		if v := strings.TrimSpace(r.Text(l.Cols[1])); v != "" {
			kinds[typeOf(v)]++
			values++
		}
	}
	if values == 0 {
		return false, ""
	}
	rows := len(data) + 1
	top := max(kinds[cellText], kinds[cellNumber], kinds[cellDate])
	if float64(top) < maxFormValueTypeShare*float64(values) {
		return true, fmt.Sprintf("its %d rows each pair a distinct label with a value, and the values are of mixed kinds (%d text, %d numbers, %d dates), so it is one record laid out as a form",
			rows, kinds[cellText], kinds[cellNumber], kinds[cellDate])
	}
	if rows <= maxShortFormRows {
		return true, fmt.Sprintf("its %d rows each pair a distinct label with a value, and a two-column sheet that short is read as a form", rows)
	}
	return false, ""
}

// formLabelShare is the share of rows whose first cell is a "Label:" prompt.
func formLabelShare(rows []Row) float64 {
	n := 0
	for _, r := range rows {
		if strings.HasSuffix(strings.TrimSpace(r.Cells[0].Text), ":") {
			n++
		}
	}
	return float64(n) / float64(len(rows))
}

// labelRow reports whether a row could be a header: at least two cells,
// nearly all of them labels.
func LabelRow(r Row) bool {
	if len(r.Cells) < 2 {
		return false
	}
	labels := 0
	for _, c := range r.Cells {
		if strings.HasSuffix(strings.TrimSpace(c.Text), ":") {
			return false
		}
		if isLabel(c.Text) {
			labels++
		}
	}
	return float64(labels) >= minLabelShare*float64(len(r.Cells))
}

// periodRow reports whether a row is a header of periods.
func periodRow(r Row) bool {
	if len(r.Cells) < 3 {
		return false
	}
	periods := 0
	for _, c := range r.Cells {
		if isPeriod(c.Text) {
			periods++
		}
	}
	return float64(periods) >= minPeriodHeader*float64(len(r.Cells))
}

// headsValues reports whether the row of periods at i heads columns of
// values: its periods are each named once, and the cells under them are
// mostly not periods themselves. A data row holding several dates (a start,
// an end, the month it is for) reads as a row of periods too, but the rows
// under it hold dates in the same columns.
func headsValues(rows []Row, i int) bool {
	seen := map[string]bool{}
	cols := map[int]bool{}
	for _, c := range rows[i].Cells {
		if !isPeriod(c.Text) {
			continue
		}
		k := strings.ToLower(collapseSpace(c.Text))
		if seen[k] {
			return false
		}
		seen[k], cols[c.Col] = true, true
	}
	values, periods := 0, 0
	for _, r := range rows[i+1 : min(len(rows), i+1+headerSearchRows)] {
		for _, c := range r.Cells {
			if cols[c.Col] {
				values++
				if isPeriod(c.Text) {
					periods++
				}
			}
		}
	}
	return values > 0 && 2*periods < values
}

// groupRow reports whether a row is a row of group names over column names
// in the next row: it repeats a name across columns or leaves blank a
// column the next row names, and the next row names every column once.
func groupRow(top, next Row) bool {
	if !LabelRow(next) {
		return false
	}
	seen := map[string]bool{}
	for _, c := range next.Cells {
		k := NormalizeHeader(c.Text)
		if seen[k] {
			return false
		}
		seen[k] = true
	}
	topNames := map[string]int{}
	for _, c := range top.Cells {
		topNames[NormalizeHeader(c.Text)]++
	}
	for _, n := range topNames {
		if n > 1 {
			return true
		}
	}
	for _, c := range next.Cells {
		if top.Text(c.Col) == "" {
			return true
		}
	}
	return false
}

// findHeader looks for the first row near the top of the sheet that reads
// as a header and has rows under it that sit in its columns. It returns
// the layout and the index in rows of the first data row.
func FindHeader(rows []Row) (Layout, int, bool) {
	for i := 0; i < len(rows) && i < headerSearchRows; i++ {
		if !LabelRow(rows[i]) {
			continue
		}
		l := Layout{HeaderRows: 1, HeaderRow: rows[i].Number}
		dataStart := i + 1
		if i+1 < len(rows) && rows[i+1].Number == rows[i].Number+1 && groupRow(rows[i], rows[i+1]) {
			l.HeaderRows = 2
			dataStart = i + 2
			l.Names, l.Cols = FoldHeader(rows[i], rows[i+1])
		} else {
			for _, c := range rows[i].Cells {
				l.Names = append(l.Names, collapseSpace(c.Text))
				l.Cols = append(l.Cols, c.Col)
			}
		}
		if dataStart >= len(rows) {
			continue
		}
		if consistentShare(l, rows[dataStart:]) >= minConsistentShare {
			return l, dataStart, true
		}
	}
	return Layout{}, 0, false
}

// foldHeader merges a group row over a name row: every column the name
// row names, called "GROUP/NAME" when the group row has a name over it.
func FoldHeader(top, next Row) ([]string, []int) {
	var names []string
	var cols []int
	for _, c := range next.Cells {
		name := collapseSpace(c.Text)
		if g := collapseSpace(top.Text(c.Col)); g != "" {
			name = g + "/" + name
		}
		names = append(names, name)
		cols = append(cols, c.Col)
	}
	return names, cols
}

// consistentShare is the share of the first rows under a header that sit
// in its columns: at least two values (one for a one-column header), and
// at least three in four of the row's values under a named column.
func consistentShare(l Layout, rows []Row) float64 {
	n := min(len(rows), consistencyRows)
	if n == 0 {
		return 0
	}
	ok := 0
	for _, r := range rows[:n] {
		if underHeader(l, r) {
			ok++
		}
	}
	return float64(ok) / float64(n)
}

// underHeader reports whether a row sits in the header's columns: at least
// two of its values under a named column (one for a one-column header),
// and at least three in four of them.
func underHeader(l Layout, r Row) bool {
	need := min(2, len(l.Cols))
	under := 0
	for _, c := range r.Cells {
		if l.Position(c.Col) >= 0 {
			under++
		}
	}
	return under >= need && under*4 >= len(r.Cells)*3
}

// BlockTable reads a sheet whose header repeats under each block of rows,
// a label row above each block (a report of several groups, each with its
// own total), as one table: the header found once, every row that sits
// under any of its repeats a row of the block it is in, the label rows
// kept beside the table so a mapping may take each block's value from its
// label, and the rows that sit under no header (a total line's notes, the
// remarks at the end) left out. It reports false for a sheet whose header
// does not repeat.
func BlockTable(sh extraction.Sheet) (Table, bool) {
	rows := RowsOf(sh)
	l, dataStart, ok := FindHeader(rows)
	if !ok {
		return Table{}, false
	}
	t, _, ok := blockTable(rows, l, dataStart)
	return t, ok
}

// blockTable is BlockTable over a header already found; it also returns
// how many blocks there are.
func blockTable(rows []Row, l Layout, dataStart int) (Table, int, bool) {
	first := dataStart - l.HeaderRows
	var heads []int
	for i := dataStart; i+l.HeaderRows <= len(rows); i++ {
		if sameHeader(rows[first:first+l.HeaderRows], rows[i:i+l.HeaderRows]) {
			heads = append(heads, i)
			i += l.HeaderRows - 1
		}
	}
	if len(heads) == 0 {
		return Table{}, 0, false
	}
	heads = append([]int{first}, heads...)
	l.Blocks = true
	t := Table{Layout: l}
	// A block's label is the row of one or two cells just above its
	// header that is not a row of the table.
	labelOf := func(k int) int {
		h := heads[k]
		if h == 0 {
			return -1
		}
		if k > 0 && h-1 < heads[k-1]+l.HeaderRows {
			return -1
		}
		r := rows[h-1]
		if len(r.Cells) <= 2 && !underHeader(l, r) {
			return h - 1
		}
		return -1
	}
	titleEnd := first
	if lab := labelOf(0); lab >= 0 {
		titleEnd = lab
	}
	t.Title = rows[:titleEnd]
	for k, h := range heads {
		if lab := labelOf(k); lab >= 0 {
			t.Blocks = append(t.Blocks, rows[lab])
		} else {
			t.Blocks = append(t.Blocks, Row{Number: -1})
		}
		end := len(rows)
		if k+1 < len(heads) {
			end = heads[k+1]
			if lab := labelOf(k + 1); lab >= 0 {
				end = lab
			}
		}
		for _, r := range rows[h+l.HeaderRows : end] {
			if underHeader(l, r) {
				r.Block = k + 1
				t.Rows = append(t.Rows, r)
			}
		}
	}
	return t, len(heads), true
}

// sameHeader reports whether two runs of rows are the same header: the
// same columns with the same names.
func sameHeader(a, b []Row) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if len(a[i].Cells) != len(b[i].Cells) {
			return false
		}
		for j := range a[i].Cells {
			if a[i].Cells[j].Col != b[i].Cells[j].Col || NormalizeHeader(a[i].Cells[j].Text) != NormalizeHeader(b[i].Cells[j].Text) {
				return false
			}
		}
	}
	return true
}

type tableStats struct {
	fill, oneCellRows, longCells, outside float64
	series                                bool
	seriesReason                          string
}

// statsOf measures the data under a header.
func statsOf(l Layout, data []Row) tableStats {
	pos := map[int]int{}
	for i, c := range l.Cols {
		pos[c] = i
	}
	var st tableStats
	filled, cells, oneCell, long, outside := 0, 0, 0, 0, 0
	types := make([][3]int, len(l.Cols)) // per column: text, number, date
	// periods counts, per column, the values that read as a period of
	// their own ("2024-01", "Jan 2024", "2024 Q1") though not as a date:
	// a column of months is a column of dates for the series test.
	periods := make([]int, len(l.Cols))
	for _, r := range data {
		if len(r.Cells) == 1 {
			oneCell++
		}
		for _, c := range r.Cells {
			cells++
			if utf8.RuneCountInString(c.Text) > longCellRunes {
				long++
			}
			p, named := pos[c.Col]
			if !named {
				outside++
				continue
			}
			filled++
			ty := typeOf(c.Text)
			types[p][ty]++
			if ty == cellText {
				if _, ok := ParsePeriod(c.Text); ok && !AmbiguousPeriod(c.Text) {
					periods[p]++
				}
			}
		}
	}
	st.fill = float64(filled) / float64(len(data)*len(l.Cols))
	st.oneCellRows = float64(oneCell) / float64(len(data))
	if cells > 0 {
		st.longCells = float64(long) / float64(cells)
		st.outside = float64(outside) / float64(cells)
	}
	// A series: every column that holds values is numbers or dates, and
	// they are not all of one kind of identifier. A table of customers has
	// names in it; a history of monthly totals has none.
	dates, numbers, texts := 0, 0, 0
	for i, t := range types {
		total := t[cellText] + t[cellNumber] + t[cellDate]
		if total == 0 {
			continue
		}
		switch {
		case float64(t[cellDate]+periods[i]) >= minTypedShare*float64(total):
			dates++
		case float64(t[cellNumber]) >= minTypedShare*float64(total):
			numbers++
		default:
			texts++
		}
	}
	if texts == 0 && numbers > 0 {
		st.series = true
		if dates > 0 {
			st.seriesReason = fmt.Sprintf("%d date column(s) with only numbers beside them: measurements over time", dates)
		} else {
			st.seriesReason = "only numbers in every column: measurements, not things"
		}
		return st
	}
	// A series with the things named beside the numbers: a period column, a
	// numeric measure, and identifier or name columns whose values come
	// back period after period (a monthly export lists each meter every
	// month). A schedule of contracts has dates and amounts too, but each
	// party appears on one date, so it stays a table.
	if numbers > 0 && texts > 0 {
		// A sheet can hold several date columns; the period is the one the
		// things come back under. A date that is a fact about each thing (a
		// discovery or a filing date) holds one value per thing, so nothing
		// recurs across it, and the next candidate is tried.
		for _, p := range periodColumns(l, data) {
			if keys, periods, ok := recurringKeys(l, data, p); ok {
				st.series = true
				st.seriesReason = fmt.Sprintf("a period column (%s) with numbers beside it, and %s recurring across %d periods: measurements about the same things over time", l.Names[p], keys, periods)
				break
			}
		}
	}
	return st
}

// minPeriodShare of a column's values must read as periods for it to be
// the period column; minRecurringKeys of a text column's distinct values
// must appear in at least minPeriodsPerKey periods for it to be a key that
// recurs.
const (
	minPeriodShare   = 0.9
	minRecurringKeys = 0.5
	minPeriodsPerKey = 3
)

// periodColumns are the header positions whose values are periods, in the
// order they are tried as the period: those whose header reads as a
// period's, then those whose values are unambiguous, each in column order.
// A bare year or a six-digit month is also a plain number (a depth of
// 1,995, a six-digit identifier), so a column of those is taken only on its
// header's say-so.
func periodColumns(l Layout, data []Row) []int {
	var named, plain []int
	for i, col := range l.Cols {
		if NotPeriodHeader(l.Names[i]) {
			continue // a date that is a fact about the row, not its period
		}
		values, periods, ambiguous := 0, 0, 0
		for _, r := range data {
			v := strings.TrimSpace(r.Text(col))
			if v == "" {
				continue
			}
			values++
			if _, ok := ParsePeriod(v); ok {
				periods++
				if AmbiguousPeriod(v) {
					ambiguous++
				}
			}
		}
		if values == 0 || float64(periods) < minPeriodShare*float64(values) {
			continue
		}
		switch {
		case PeriodHeader(l.Names[i]):
			named = append(named, i)
		case ambiguous == 0:
			plain = append(plain, i)
		}
	}
	return append(named, plain...)
}

// recurringKeys reports whether the things named under the header come
// back across periods. The things are named by the text column with the
// most distinct values (an identifier or a name); a list of things with a
// date on each row has that column distinct per row, so it never recurs,
// however often its low-cardinality columns (a status, a region) repeat.
// A column recurs when its distinct values mostly appear in minPeriodsPerKey
// or more distinct periods. It returns the names of the recurring columns
// and the number of distinct periods, for the reason.
func recurringKeys(l Layout, data []Row, period int) (string, int, bool) {
	allPeriods := map[string]bool{}
	type seen struct{ periods map[string]bool }
	byCol := make([]map[string]*seen, len(l.Cols))
	for _, r := range data {
		p := strings.TrimSpace(r.Text(l.Cols[period]))
		if p == "" {
			continue
		}
		allPeriods[p] = true
		for i, col := range l.Cols {
			if i == period {
				continue
			}
			v := strings.TrimSpace(r.Text(col))
			if v == "" || typeOf(v) != cellText {
				continue
			}
			if byCol[i] == nil {
				byCol[i] = map[string]*seen{}
			}
			s := byCol[i][v]
			if s == nil {
				s = &seen{periods: map[string]bool{}}
				byCol[i][v] = s
			}
			s.periods[p] = true
		}
	}
	if len(allPeriods) < minPeriodsPerKey {
		return "", 0, false
	}
	// The column that names the things: the most distinct values. Columns
	// with fewer distinct values recur trivially and vouch for nothing.
	most := 0
	for _, values := range byCol {
		if len(values) > most {
			most = len(values)
		}
	}
	var names []string
	for i, values := range byCol {
		if len(values) == 0 || len(values) < most {
			continue
		}
		recurring := 0
		for _, s := range values {
			if len(s.periods) >= minPeriodsPerKey {
				recurring++
			}
		}
		if float64(recurring) >= minRecurringKeys*float64(len(values)) {
			names = append(names, l.Names[i])
		}
	}
	if len(names) == 0 {
		return "", 0, false
	}
	return strings.Join(names, ", "), len(allPeriods), true
}

// HeaderLabel renders the header for messages: "ID | NAME | DATE".
func (l Layout) HeaderLabel() string {
	return strings.Join(l.Names, " | ")
}

// ColumnLetter is Excel's letter name of a zero-based column.
func ColumnLetter(col int) string {
	var b []byte
	for n := col + 1; n > 0; n = (n - 1) / 26 {
		b = append([]byte{byte('A' + (n-1)%26)}, b...)
	}
	return string(b)
}

// CellAddress is the Excel address of a zero-based cell: "C14".
func CellAddress(row, col int) string {
	return ColumnLetter(col) + strconv.Itoa(row+1)
}

// ParseCellAddress reads an Excel address ("C14", "b2") into a zero-based
// row and column.
func ParseCellAddress(addr string) (row, col int, ok bool) {
	s := strings.ToUpper(strings.TrimSpace(addr))
	i := 0
	for i < len(s) && s[i] >= 'A' && s[i] <= 'Z' {
		col = col*26 + int(s[i]-'A') + 1
		i++
	}
	if i == 0 || i == len(s) || i > 3 {
		return 0, 0, false
	}
	n, err := strconv.Atoi(s[i:])
	if err != nil || n < 1 || s[i] == '0' || s[i] == '+' || s[i] == '-' {
		return 0, 0, false
	}
	return n - 1, col - 1, true
}
