// Package docx renders Word documents to a display PDF. A .docx is a zip of
// XML parts; word/document.xml carries the body. The renderer streams that
// part and lays out paragraphs (heading styles sized up), tab and line
// breaks, tables as grids, and honours explicit page breaks and Word's
// last-rendered page breaks so page numbers roughly follow Word's. Drawings
// become a placeholder. Fidelity to Word's layout is not the goal; what is
// shown and where the boxes are must agree, and that holds by construction.
package docx

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/pdfwriter"
)

const (
	MIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	// maxPartBytes caps the uncompressed body part (zip-bomb guard, same
	// figure the monitor's OOXML extractor used).
	maxPartBytes = 64 << 20
)

type Renderer struct{}

func New() *Renderer { return &Renderer{} }

func (r *Renderer) Name() string { return "fpdf-docx" }

func (r *Renderer) CanRender(mime string) bool { return mime == MIME }

// SupportedFormats implements extraction.FormatLister.
func (r *Renderer) SupportedFormats(opts extraction.Options) []extraction.Format {
	return []extraction.Format{{
		MIME:       MIME,
		Extensions: []string{".docx"},
		Category:   extraction.CategoryRendered,
		Pipeline: "word/document.xml is streamed and laid out as a Letter-size display PDF: paragraphs with heading styles sized up, " +
			"tabs and line breaks, tables as bordered grids, explicit page breaks and Word's last-rendered page breaks honoured, " +
			"images replaced by an [image omitted] placeholder. Text and word boxes are then read back from that PDF; it is never OCR'd. " +
			"The display PDF is what /content serves by default and what anchors point at; the original .docx is kept as variant=original. " +
			"A body part over limits.max_text_bytes, or a render over limits.max_pages, is refused with DOCUMENT_TOO_LARGE.",
		OCR:    extraction.OCRNever,
		Limits: extraction.Limits{MaxPages: int64(opts.RenderedPageCap()), MaxTextBytes: maxPartBytes},
	}}
}

func (r *Renderer) RenderPDF(ctx context.Context, doc extraction.Document) ([]byte, []string, error) {
	zr, err := zip.NewReader(bytes.NewReader(doc.Data), int64(len(doc.Data)))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: not a zip archive: %v", extraction.ErrMalformedDocument, err)
	}
	var body *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			body = f
			break
		}
	}
	if body == nil {
		return nil, nil, fmt.Errorf("%w: word/document.xml missing", extraction.ErrMalformedDocument)
	}
	if body.UncompressedSize64 > maxPartBytes {
		return nil, nil, &extraction.DocumentTooLargeError{
			Limit:      extraction.LimitMaxTextBytes,
			LimitValue: maxPartBytes,
			Observed:   int64(body.UncompressedSize64),
			Subject:    "word/document.xml",
		}
	}
	rc, err := body.Open()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: open document.xml: %v", extraction.ErrMalformedDocument, err)
	}
	defer rc.Close()

	w := pdfwriter.New(ctx, doc.Options.RenderedPageCap())
	st := &state{w: w}
	if err := st.walk(ctx, xml.NewDecoder(io.LimitReader(rc, maxPartBytes+1))); err != nil {
		return nil, nil, err
	}
	pdf, err := w.Bytes()
	if err != nil {
		return nil, nil, err
	}
	return pdf, st.warnings, nil
}

// state is the streaming layout state: the paragraph being built, the table
// (rows of cells) being collected, and the cell the paragraph belongs to.
type state struct {
	w        *pdfwriter.Writer
	warnings []string

	para      strings.Builder
	paraStyle pdfwriter.Style
	inPara    bool

	tableDepth int // nested tables flatten into the outer cell
	rows       [][]string
	row        []string
	cell       strings.Builder
	inCell     bool

	images int
}

func (st *state) walk(ctx context.Context, dec *xml.Decoder) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: document.xml: %v", extraction.ErrMalformedDocument, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			st.start(t, dec)
		case xml.EndElement:
			st.end(t)
		case xml.CharData:
			// Text only arrives inside w:t, handled in start.
		}
	}
	st.flushPara()
	return nil
}

func attr(el xml.StartElement, name string) string {
	for _, a := range el.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func (st *state) start(el xml.StartElement, dec *xml.Decoder) {
	switch el.Name.Local {
	case "p":
		st.inPara = true
		st.para.Reset()
		st.paraStyle = pdfwriter.Body
	case "pStyle":
		switch v := strings.ToLower(attr(el, "val")); {
		case strings.HasPrefix(v, "heading1"), v == "title":
			st.paraStyle = pdfwriter.Title
		case strings.HasPrefix(v, "heading"):
			st.paraStyle = pdfwriter.Heading
		}
	case "t":
		var text string
		if err := dec.DecodeElement(&text, &el); err == nil {
			st.para.WriteString(text)
		}
	case "tab":
		st.para.WriteString("    ")
	case "br":
		if attr(el, "type") == "page" {
			st.pageBreak()
		} else {
			st.para.WriteString("\n")
		}
	case "cr":
		st.para.WriteString("\n")
	case "lastRenderedPageBreak":
		st.pageBreak()
	case "tbl":
		st.tableDepth++
		if st.tableDepth == 1 {
			st.rows = nil
		}
	case "tr":
		if st.tableDepth == 1 {
			st.row = nil
		}
	case "tc":
		if st.tableDepth == 1 {
			st.inCell = true
			st.cell.Reset()
		}
	case "drawing", "pict", "object":
		st.images++
		st.flushPara()
		st.w.Placeholder("image omitted")
		st.inPara = true
	}
}

func (st *state) end(el xml.EndElement) {
	switch el.Name.Local {
	case "p":
		st.flushPara()
	case "tc":
		if st.tableDepth == 1 {
			st.inCell = false
			st.row = append(st.row, strings.TrimRight(st.cell.String(), "\n"))
		}
	case "tr":
		if st.tableDepth == 1 && st.row != nil {
			st.rows = append(st.rows, st.row)
		}
	case "tbl":
		st.tableDepth--
		if st.tableDepth == 0 && len(st.rows) > 0 {
			st.w.Grid(nil, st.rows, pdfwriter.Style{Size: 9}, pdfwriter.GridOptions{})
			st.rows = nil
		}
	}
}

// flushPara emits the paragraph collected so far: into the current table
// cell, or onto the page.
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
	st.w.Paragraph(text, st.paraStyle)
}

// pageBreak flushes what has been laid out so far and starts a page; inside
// a table cell it is recorded as a line break instead (a grid row cannot
// straddle a break the way Word lets it).
func (st *state) pageBreak() {
	if st.inCell {
		st.para.WriteString("\n")
		return
	}
	wasPara := st.inPara
	style := st.paraStyle
	if st.para.Len() > 0 {
		st.flushPara()
	}
	st.w.PageBreak()
	if wasPara {
		st.inPara = true
		st.paraStyle = style
	}
}
