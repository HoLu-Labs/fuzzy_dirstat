// Package pdfwriter is the shared layout layer under the renderers: a thin
// wrapper over go-pdf/fpdf that lays text out as paragraphs and grids on US
// Letter pages with the embedded Go fonts.
//
// The one property every renderer depends on: text is written line by line
// at explicit positions with real space characters between words, so pdfium
// reads the page back as the same words in the same order and each word gets
// a tight box. Nothing here overlaps or rotates text.
package pdfwriter

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/fonts"
	"github.com/go-pdf/fpdf"
)

const (
	pageW, pageH = 612.0, 792.0 // US Letter in points
	// PageHeightInches is the long side of each rendered Letter page.
	PageHeightInches = pageH / 72
	margin           = 54.0 // 0.75 in
	usableW          = pageW - 2*margin
	// maxColWidth keeps one wide cell from swallowing the row.
	maxColWidth = 180.0
	minColWidth = 36.0
	cellPad     = 3.0
)

// Style selects the face and size for a paragraph.
type Style struct {
	Mono bool
	// Size in points; 0 means the body default.
	Size float64
	// SpaceAfter in points; 0 means the body default.
	SpaceAfter float64
}

var (
	Body    = Style{Size: 10, SpaceAfter: 6}
	Heading = Style{Size: 14, SpaceAfter: 8}
	Title   = Style{Size: 16, SpaceAfter: 10}
	MonoS   = Style{Mono: true, Size: 9, SpaceAfter: 0}
)

// ctxEvery is how many rows or lines a long loop lays out between checks
// of the render's context.
const ctxEvery = 64

// Writer lays a document out page by page. Past the page cap it keeps
// laying out without drawing: every wrap, row height, column group and page
// break is still computed, and each page is counted, but nothing more is
// written into the PDF, so memory stays at the cap's while the count runs to
// the document's real length (a font switch still records its few bytes on
// the last drawn page). The refusal then names that exact length, and a
// limit raised to it admits the document. The extra work is bounded by the
// caps on the input the renderers enforce before layout (max_text_bytes on
// text, max_cells on a workbook's grid).
type Writer struct {
	pdf         *fpdf.Fpdf
	measureOnly bool
	ctx         context.Context
	// maxPages caps the render; beyond it the document is refused rather
	// than producing a multi-thousand-page PDF from a runaway spreadsheet.
	// Every renderer built on this writer publishes it as limits.max_pages.
	maxPages int
	// pages is how many pages the layout has started, drawn or not.
	pages int
	// ticks counts laid-out rows and lines toward the next context check.
	ticks int
	// err is the context's error once the render was cancelled; nothing is
	// laid out after it.
	err error
}

// New starts a document on its first page. maxPages is the render's page
// cap (extraction.Options.RenderedPageCap); ctx is checked as long loops
// run, and cancelling it stops the layout.
func New(ctx context.Context, maxPages int) *Writer {
	pdf := newPDF()
	pdf.AddPage()
	pdf.SetXY(margin, margin)
	return &Writer{pdf: pdf, ctx: ctx, maxPages: maxPages, pages: 1}
}

func newPDF() *fpdf.Fpdf {
	pdf := fpdf.New("P", "pt", "Letter", "")
	pdf.SetMargins(margin, margin, margin)
	pdf.SetAutoPageBreak(false, margin)
	// fpdf mutates font bytes while subsetting them in Output. Each
	// document needs its own backing arrays, including concurrent renders.
	pdf.AddUTF8FontFromBytes("sans", "", bytes.Clone(fonts.Sans))
	pdf.AddUTF8FontFromBytes("mono", "", bytes.Clone(fonts.Mono))
	pdf.SetCellMargin(0)
	return pdf
}

// A measuring PDF never opens a page or writes a glyph. Only its font
// selection and cursor change, so its parsed font metrics can be reused.
var measures = sync.Pool{New: func() any { return newPDF() }}

func CountParagraphPages(ctx context.Context, maxPages int, body []string, style Style) (int, error) {
	pdf := measures.Get().(*fpdf.Fpdf)
	pdf.SetXY(margin, margin)
	w := Writer{pdf: pdf, ctx: ctx, maxPages: maxPages, pages: 1, measureOnly: true}
	for _, p := range body {
		if err := ctx.Err(); err != nil {
			measures.Put(pdf)
			return 0, err
		}
		w.Paragraph(p, style)
	}
	if err := pdf.Error(); err != nil {
		return 0, fmt.Errorf("%w: %v", extraction.ErrRenderFailed, err)
	}
	measures.Put(pdf)
	if err := w.Err(); err != nil {
		return 0, err
	}
	return w.pages, nil
}

// Err reports why the document cannot be produced: the context's error if
// the render was cancelled (that wins over the cap), else a
// DocumentTooLargeError once the layout has run past the page cap. Its
// Observed is the pages laid out so far, which is the document's exact
// length once everything has been written, so a renderer that wants the
// exact figure keeps writing past the cap and reads the error from Bytes.
func (w *Writer) Err() error {
	if w.checkCtx() {
		return w.err
	}
	if w.overflowed() {
		return &extraction.DocumentTooLargeError{
			Limit:      extraction.LimitMaxPages,
			LimitValue: int64(w.maxPages),
			Observed:   int64(w.pages),
			Subject:    "the rendered document",
		}
	}
	return nil
}

// PageCount is how many pages the layout has produced so far, counting the
// ones past the cap that are laid out but not drawn; it exceeds the cap
// exactly when Err reports it.
func (w *Writer) PageCount() int { return w.pages }

// overflowed is true once the layout has started a page past the cap; from
// then on nothing is drawn.
func (w *Writer) overflowed() bool { return w.pages > w.maxPages }

// cancelled checks the context on every ctxEvery-th call and records its
// error; it is true once the render was cancelled.
func (w *Writer) cancelled() bool {
	if w.err != nil {
		return true
	}
	w.ticks++
	if w.ticks%ctxEvery != 0 {
		return false
	}
	return w.checkCtx()
}

// checkCtx records the context's error, if any, and reports it.
func (w *Writer) checkCtx() bool {
	if w.err != nil {
		return true
	}
	if err := w.ctx.Err(); err != nil {
		w.err = err
		return true
	}
	return false
}

func (w *Writer) font(s Style) (family string, size float64) {
	family = "sans"
	if s.Mono {
		family = "mono"
	}
	size = s.Size
	if size <= 0 {
		size = Body.Size
	}
	return family, size
}

func lineHeight(size float64) float64 { return size * 1.35 }

// newPage starts a page. Past the cap the page is only counted: the layout
// moves back to the top margin but no page is added to the PDF.
func (w *Writer) newPage() {
	if w.err != nil {
		return
	}
	w.pages++
	if !w.measureOnly && !w.overflowed() {
		w.pdf.AddPage()
	}
	w.pdf.SetXY(margin, margin)
}

// PageBreak starts a new page unless the current one is still empty.
func (w *Writer) PageBreak() {
	if w.pdf.GetY() <= margin+0.5 {
		return
	}
	w.newPage()
}

func (w *Writer) ensureRoom(h float64) {
	if w.pdf.GetY()+h > pageH-margin {
		w.newPage()
	}
}

// Paragraph writes text with greedy word wrap. Explicit newlines in text
// start new lines; a word wider than the column is split by rune.
func (w *Writer) Paragraph(text string, s Style) {
	if w.checkCtx() {
		return
	}
	family, size := w.font(s)
	w.pdf.SetFont(family, "", size)
	lh := lineHeight(size)
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		lines := w.wrap(raw, usableW)
		if len(lines) == 0 {
			lines = []string{""}
		}
		for _, line := range lines {
			if w.cancelled() {
				return
			}
			w.ensureRoom(lh)
			w.writeLine(margin, line, lh)
		}
	}
	after := s.SpaceAfter
	if after == 0 && !s.Mono {
		after = Body.SpaceAfter
	}
	w.pdf.SetY(w.pdf.GetY() + after)
}

// Placeholder marks omitted content (an image) so the reader knows something
// was there.
func (w *Writer) Placeholder(label string) {
	w.Paragraph("["+label+"]", Style{Size: 9, SpaceAfter: 4})
}

// writeLine draws one line at the current Y and advances. Text baseline sits
// inside the line box so pdfium's char boxes fall within [y, y+lh]. Past the
// cap it only advances.
func (w *Writer) writeLine(x float64, line string, lh float64) {
	y := w.pdf.GetY()
	_, size := w.pdf.GetFontSize()
	if line != "" && !w.measureOnly && !w.overflowed() {
		w.pdf.Text(x, y+size, line)
	}
	w.pdf.SetXY(margin, y+lh)
}

// wrap splits text into lines no wider than width using the current font.
func (w *Writer) wrap(text string, width float64) []string {
	text = strings.TrimRight(text, " \t")
	if text == "" {
		return []string{""}
	}
	var lines []string
	var line strings.Builder
	lineW := 0.0
	spaceW := w.pdf.GetStringWidth(" ")
	for _, word := range strings.Fields(text) {
		ww := w.pdf.GetStringWidth(word)
		if ww > width+0.01 {
			// Split an oversized token by rune so nothing runs off the page.
			for _, piece := range w.splitRunes(word, width) {
				if line.Len() > 0 {
					lines = append(lines, line.String())
					line.Reset()
					lineW = 0
				}
				lines = append(lines, piece)
			}
			continue
		}
		if line.Len() > 0 && lineW+spaceW+ww > width+0.01 {
			lines = append(lines, line.String())
			line.Reset()
			lineW = 0
		}
		if line.Len() > 0 {
			line.WriteByte(' ')
			lineW += spaceW
		}
		line.WriteString(word)
		lineW += ww
	}
	if line.Len() > 0 {
		lines = append(lines, line.String())
	}
	return lines
}

func (w *Writer) splitRunes(word string, width float64) []string {
	var out []string
	var cur strings.Builder
	for len(word) > 0 {
		r, n := utf8.DecodeRuneInString(word)
		word = word[n:]
		if cur.Len() > 0 && w.pdf.GetStringWidth(cur.String()+string(r)) > width {
			out = append(out, cur.String())
			cur.Reset()
		}
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// GridOptions are a grid's print titles: what is repeated so that a cell
// keeps its row and column identity on every page it lands on. The zero
// value repeats nothing and leaves empty cells blank.
type GridOptions struct {
	// RepeatCols is how many leading columns are drawn in every column
	// group (Excel's "columns to repeat at left"), so a row split across
	// pages carries its key onto each of them.
	RepeatCols int
	// RepeatRows is how many leading rows are drawn under the header on
	// every page (Excel's "rows to repeat at top"), so a sheet's own header
	// row stays above its columns.
	RepeatRows int
	// EmptyCell is drawn in an empty cell that has a filled cell after it
	// in the same row and column group. Read back as text the row then
	// keeps one word per column, so a value stays under its header instead
	// of sliding left; trailing empties are left blank.
	EmptyCell string
}

// Grid lays rows out as a bordered table. Column widths fit content up to a
// cap; when the columns are wider than the page they are split into groups,
// each starting on a new page (Excel's print semantics). Every page repeats
// the header row and the print titles in opts. Cell text wraps inside the
// cell.
func (w *Writer) Grid(header []string, rows [][]string, s Style, opts GridOptions) {
	if w.checkCtx() {
		return
	}
	family, size := w.font(s)
	w.pdf.SetFont(family, "", size)
	ncols := len(header)
	for _, r := range rows {
		if len(r) > ncols {
			ncols = len(r)
		}
	}
	if ncols == 0 {
		return
	}
	widths := make([]float64, ncols)
	measure := func(cells []string) {
		for i, c := range cells {
			if i >= ncols {
				break
			}
			// One point of slack: a per-word sum in wrap can come out a hair
			// wider than the whole-string measurement, and a cell sized to
			// the exact width would then spill its last word onto a new line.
			cw := w.pdf.GetStringWidth(c) + 2*cellPad + 1
			if cw > widths[i] {
				widths[i] = cw
			}
		}
	}
	measure(header)
	for _, r := range rows {
		if w.cancelled() {
			return
		}
		measure(r)
	}
	for i := range widths {
		widths[i] = max(minColWidth, min(maxColWidth, widths[i]))
	}

	// Column groups that fit the usable width, each led by the repeated
	// columns; a group always holds at least one column of its own.
	repeatCols := min(max(opts.RepeatCols, 0), ncols)
	lead := make([]int, repeatCols)
	leadW := 0.0
	for i := range lead {
		lead[i] = i
		leadW += widths[i]
	}
	var groups [][]int
	cur := slices.Clone(lead)
	curW := leadW
	for i := repeatCols; i < ncols; i++ {
		if len(cur) > len(lead) && curW+widths[i] > usableW {
			groups = append(groups, cur)
			cur, curW = slices.Clone(lead), leadW
		}
		cur = append(cur, i)
		curW += widths[i]
	}
	if len(cur) > len(lead) || len(groups) == 0 {
		groups = append(groups, cur)
	}

	repeatRows := min(max(opts.RepeatRows, 0), len(rows))
	top, body := rows[:repeatRows], rows[repeatRows:]

	lh := lineHeight(size)
	cell := func(cells []string, i int) string {
		if i < len(cells) {
			return cells[i]
		}
		return ""
	}
	_, fsize := w.pdf.GetFontSize()
	type laidRow struct {
		wrapped [][]string
		h       float64
	}
	for gi, group := range groups {
		if gi > 0 {
			w.PageBreak()
		}
		// shown is what column group[k] of a row displays: the cell, or
		// the empty marker when a filled cell follows it in this group.
		shown := func(cells []string, k int) string {
			c := cell(cells, group[k])
			if opts.EmptyCell == "" || strings.TrimSpace(c) != "" {
				return c
			}
			for _, col := range group[k+1:] {
				if strings.TrimSpace(cell(cells, col)) != "" {
					return opts.EmptyCell
				}
			}
			return c
		}
		// layout wraps every cell of a row so its height is known before
		// anything is drawn; draw paints it at the current Y.
		layout := func(cells []string, mark bool) laidRow {
			wrapped := make([][]string, len(group))
			maxLines := 1
			for k, col := range group {
				text := cell(cells, col)
				if mark {
					text = shown(cells, k)
				}
				wrapped[k] = w.wrap(text, widths[col]-2*cellPad)
				if len(wrapped[k]) > maxLines {
					maxLines = len(wrapped[k])
				}
			}
			return laidRow{wrapped, float64(maxLines)*lh + 2*cellPad}
		}
		// Past the cap a row only advances the layout.
		draw := func(r laidRow) {
			x := margin
			y := w.pdf.GetY()
			if w.overflowed() {
				w.pdf.SetXY(margin, y+r.h)
				return
			}
			for k, col := range group {
				w.pdf.Rect(x, y, widths[col], r.h, "D")
				for li, line := range r.wrapped[k] {
					if line != "" {
						w.pdf.Text(x+cellPad, y+cellPad+float64(li)*lh+fsize, line)
					}
				}
				x += widths[col]
			}
			w.pdf.SetXY(margin, y+r.h)
		}
		// The page top, the header row and the repeated rows, is laid out
		// once per group and drawn at the top of each of its pages.
		var pageTop []laidRow
		topH := 0.0
		if len(header) > 0 {
			pageTop = append(pageTop, layout(header, false))
		}
		for _, r := range top {
			pageTop = append(pageTop, layout(r, true))
		}
		for _, r := range pageTop {
			topH += r.h
		}
		drawTop := func() {
			for _, r := range pageTop {
				draw(r)
			}
		}
		w.ensureRoom(topH)
		drawTop()
		for _, r := range body {
			if w.cancelled() {
				return
			}
			laid := layout(r, true)
			if w.pdf.GetY()+laid.h > pageH-margin {
				w.newPage()
				drawTop()
			}
			draw(laid)
		}
	}
	w.pdf.SetY(w.pdf.GetY() + Body.SpaceAfter)
}

// Bytes finalizes the document, or returns Err: the cancellation, or the
// page cap with the document's exact length.
func (w *Writer) Bytes() ([]byte, error) {
	if err := w.Err(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := w.pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("%w: %v", extraction.ErrRenderFailed, err)
	}
	return buf.Bytes(), nil
}
