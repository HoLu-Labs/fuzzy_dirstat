// Package doc renders Word 97-2003 binary documents (.doc) to a display PDF.
// The file's characters are read through its piece table (see binary.go)
// and laid out the way the .docx renderer lays out WordprocessingML:
// paragraphs, tabs and line breaks, tables as bordered grids, page breaks
// honoured, pictures replaced by a placeholder, and field codes (the
// HYPERLINK or PAGE behind a field) dropped in favour of the field's result.
// Footnotes and endnotes follow the body under their own headings. Styles
// are not read, so headings render as body text. As with .docx, fidelity to
// Word's layout is not the goal; what is shown and where the boxes are must
// agree, and that holds by construction.
package doc

import (
	"context"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/cfb"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/pdfwriter"
)

const (
	MIME = "application/msword"
	// maxStreamBytes caps the WordDocument and Table streams this renderer
	// will buffer, the same figure the .docx renderer allows its body part.
	maxStreamBytes = 64 << 20
)

type Renderer struct{}

func New() *Renderer { return &Renderer{} }

func (r *Renderer) Name() string { return "fpdf-doc" }

func (r *Renderer) CanRender(mime string) bool { return mime == MIME }

// SupportedFormats implements extraction.FormatLister.
func (r *Renderer) SupportedFormats(opts extraction.Options) []extraction.Format {
	return []extraction.Format{{
		MIME:       MIME,
		Extensions: []string{".doc"},
		Category:   extraction.CategoryRendered,
		Pipeline: "The Word 97-2003 binary is read through its piece table (Word 6 and 95 files too) and laid out as a Letter-size display PDF: " +
			"paragraphs, tabs and line breaks, tables as bordered grids (row ends taken from the paragraph properties), page breaks honoured, " +
			"field codes dropped in favour of their results, pictures replaced by an [image omitted] placeholder, " +
			"footnotes and endnotes appended under their own headings; headers, footers and comments are left out, and styles are not read, so headings render as body text. " +
			"Text and word boxes are then read back from that PDF; it is never OCR'd. " +
			"The display PDF is what /content serves by default and what anchors point at; the original .doc is kept as variant=original. " +
			"A password-protected file is refused with DOCUMENT_UNREADABLE; a WordDocument or Table stream over limits.max_text_bytes, or a render over limits.max_pages, with DOCUMENT_TOO_LARGE.",
		OCR:    extraction.OCRNever,
		Limits: extraction.Limits{MaxPages: int64(opts.RenderedPageCap()), MaxTextBytes: maxStreamBytes},
	}}
}

func (r *Renderer) RenderPDF(ctx context.Context, doc extraction.Document) ([]byte, []string, error) {
	c, err := cfb.Open(doc.Data)
	if err != nil {
		return nil, nil, err
	}
	d, err := parse(c, maxStreamBytes)
	if err != nil {
		return nil, nil, err
	}
	w := pdfwriter.New(ctx, doc.Options.RenderedPageCap())
	st := &state{w: w, doc: d}
	regions := []struct {
		heading    string
		start, end int
	}{
		{"", 0, d.ccpText},
		{"Footnotes", d.ccpText, d.ccpText + d.ccpFtn},
		{"Endnotes", d.ccpText + d.ccpFtn, d.ccpText + d.ccpFtn + d.ccpEdn},
	}
	for _, reg := range regions {
		if reg.end <= reg.start || regionEmpty(d.text[reg.start:reg.end]) {
			continue
		}
		if reg.heading != "" {
			st.flushTable()
			w.Paragraph(reg.heading, pdfwriter.Heading)
		}
		if err := st.walk(ctx, reg.start, reg.end); err != nil {
			return nil, nil, err
		}
	}
	st.flushPara()
	st.flushTable()
	pdf, err := w.Bytes()
	if err != nil {
		return nil, nil, err
	}
	return pdf, st.warnings, nil
}

// regionEmpty is true when a region carries no printable text: a footnote
// region that holds only Word's separator paragraphs, for instance.
func regionEmpty(text []rune) bool {
	for _, c := range text {
		if c > 0x20 {
			return false
		}
	}
	return true
}

// state is the layout state: the paragraph being built, the table row being
// collected, and the field nesting that decides whether a character is a
// field's code (dropped) or its result (kept).
type state struct {
	w        *pdfwriter.Writer
	doc      *document
	warnings []string

	para   strings.Builder
	inPara bool

	rows   [][]string // table rows collected, laid out when the table ends
	row    []string
	cell   strings.Builder
	inCell bool

	// fields is a stack, one entry per open field, true while the field's
	// code (before the separator) is being read.
	fields []bool
	// paraStart is true at the first character of a paragraph, where the
	// paragraph's properties are looked up once: propsOK says whether the
	// file had any, and rowEndPara whether this paragraph is a row mark.
	paraStart  bool
	propsOK    bool
	rowEndPara bool
	// prevMark is true when the previous character was a cell mark, for
	// the fallback that has no paragraph properties to ask.
	prevMark bool
}

func (st *state) walk(ctx context.Context, start, end int) error {
	st.paraStart = true
	for i := start; i < end; i++ {
		if i&0xFFF == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if st.paraStart {
			st.paraStart = false
			props, ok := st.doc.paraPropsAt(i)
			st.propsOK, st.rowEndPara = ok, ok && props.rowEnd
			if ok {
				st.inCell = props.inTable
				if props.pageBreakBefore {
					st.pageBreak()
				}
			}
		}
		c := st.doc.text[i]
		switch c {
		case 0x13: // field begin: what follows is the code
			st.fields = append(st.fields, true)
			continue
		case 0x14: // field separator: the result follows
			if n := len(st.fields); n > 0 {
				st.fields[n-1] = false
			}
			continue
		case 0x15: // field end
			if n := len(st.fields); n > 0 {
				st.fields = st.fields[:n-1]
			}
			continue
		}
		if st.inFieldCode() {
			continue
		}
		mark := c == 0x07
		switch c {
		case '\r':
			st.endParagraph()
			st.paraStart = true
		case 0x07:
			isRow := st.rowEndPara
			if !st.propsOK {
				// Word 6/95, or no paragraph properties: a mark right
				// after a mark can only be a row end.
				isRow = st.prevMark
			}
			if isRow {
				st.endRow()
			} else {
				st.endCell()
			}
			st.paraStart = true
		case 0x0B:
			st.para.WriteString("\n")
			st.inPara = true
		case 0x0C:
			st.pageBreak()
		case 0x0E: // column break: a line break in a single-column layout
			st.para.WriteString("\n")
			st.inPara = true
		case '\t':
			st.para.WriteString("    ")
			st.inPara = true
		case 0x01: // inline picture or OLE object
			st.flushPara()
			if st.inCell {
				st.cell.WriteString("[image omitted]")
			} else {
				st.flushTable()
				st.w.Placeholder("image omitted")
			}
			st.inPara = true
		case 0x1E: // non-breaking hyphen
			st.para.WriteRune('-')
			st.inPara = true
		case 0x1F: // optional hyphen: invisible unless Word breaks the line there
		case 0x02, 0x03, 0x04, 0x05, 0x06, 0x08: // note references, separators, drawn-object anchors
		default:
			if c < 0x20 {
				continue
			}
			st.para.WriteRune(c)
			st.inPara = true
		}
		st.prevMark = mark
	}
	return nil
}

func (st *state) inFieldCode() bool {
	for _, code := range st.fields {
		if code {
			return true
		}
	}
	return false
}

// endParagraph closes the paragraph: into the current cell, or onto the
// page. A paragraph mark outside a table also ends any table being
// collected.
func (st *state) endParagraph() {
	if st.inCell {
		st.flushPara()
		return
	}
	st.flushTable()
	st.inPara = true
	st.flushPara()
}

// endCell closes the cell the paragraph belongs to. The first cell mark
// after ordinary paragraphs opens a table.
func (st *state) endCell() {
	st.inCell = true
	st.flushPara()
	st.row = append(st.row, strings.TrimRight(st.cell.String(), "\n"))
	st.cell.Reset()
}

// endRow closes the row. A row mark with no cell before it (a nested row
// end flattened into its outer cell) is ignored.
func (st *state) endRow() {
	if st.inCell {
		st.flushPara()
		if st.cell.Len() > 0 {
			st.row = append(st.row, strings.TrimRight(st.cell.String(), "\n"))
			st.cell.Reset()
		}
	}
	st.inCell = false
	if len(st.row) > 0 {
		st.rows = append(st.rows, st.row)
	}
	st.row = nil
}

func (st *state) flushPara() {
	if !st.inPara {
		return
	}
	text := st.para.String()
	st.para.Reset()
	st.inPara = false
	if st.inCell {
		if st.cell.Len() > 0 {
			st.cell.WriteString("\n")
		}
		st.cell.WriteString(text)
		return
	}
	st.w.Paragraph(text, pdfwriter.Body)
}

// flushTable lays out the rows collected so far as one grid.
func (st *state) flushTable() {
	if st.inCell {
		st.endRow()
	}
	if len(st.rows) > 0 {
		st.w.Grid(nil, st.rows, pdfwriter.Style{Size: 9}, pdfwriter.GridOptions{})
		st.rows = nil
	}
}

// pageBreak flushes what has been laid out and starts a page; inside a
// table cell it is recorded as a line break instead.
func (st *state) pageBreak() {
	if st.inCell {
		st.para.WriteString("\n")
		st.inPara = true
		return
	}
	st.flushTable()
	if st.para.Len() > 0 {
		st.flushPara()
	}
	st.inPara = false
	st.w.PageBreak()
}
