// Package text renders plain text, Markdown, and HTML to a display PDF.
// Plain text and Markdown keep their line structure in a monospace face
// (Markdown is not parsed; the source is what the user wrote). HTML becomes
// proportional paragraphs from its text nodes, block elements separating
// paragraphs, scripts and styles dropped.
package text

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/pdfwriter"
	"golang.org/x/net/html"
)

// maxBytes caps the input this renderer will read, published as
// limits.max_text_bytes on every type it claims (HTML included).
const maxBytes = 64 << 20

type Renderer struct{}

func New() *Renderer { return &Renderer{} }

func (r *Renderer) Name() string { return "fpdf-text" }

func (r *Renderer) CanRender(mime string) bool {
	switch mime {
	case "text/plain", "text/markdown", "text/html":
		return true
	}
	return false
}

// SupportedFormats implements extraction.FormatLister.
func (r *Renderer) SupportedFormats(opts extraction.Options) []extraction.Format {
	mono := "Rendered line by line in a monospace face onto a display PDF (line structure kept, runs of whitespace collapsed, long lines wrapped), " +
		"then read back for text and word boxes; never OCR'd."
	// One byte cap and one page cap for every type this renderer claims,
	// HTML included - the prose used to say so only for plain text.
	caps := " An input over limits.max_text_bytes, or a render over limits.max_pages, is refused with DOCUMENT_TOO_LARGE."
	lim := extraction.Limits{MaxPages: int64(opts.RenderedPageCap()), MaxTextBytes: maxBytes}
	return []extraction.Format{
		{MIME: "text/plain", Extensions: []string{".txt", ".text", ".log"}, Category: extraction.CategoryRendered, Pipeline: mono + caps, OCR: extraction.OCRNever, Limits: lim},
		{MIME: "text/markdown", Extensions: []string{".md", ".markdown"}, Category: extraction.CategoryRendered, Pipeline: "Treated as plain text (Markdown is not parsed; the source is what the user wrote). " + mono + caps, OCR: extraction.OCRNever, Limits: lim},
		{MIME: "text/html", Extensions: []string{".html", ".htm"}, Category: extraction.CategoryRendered,
			Pipeline: "The visible text is extracted (scripts and styles dropped, block elements separate paragraphs) and rendered as proportional paragraphs onto a display PDF, then read back; never OCR'd." + caps,
			OCR:      extraction.OCRNever,
			Limits:   lim},
	}
}

func paragraphs(doc extraction.Document) ([]string, pdfwriter.Style, error) {
	if len(doc.Data) > maxBytes {
		return nil, pdfwriter.Style{}, &extraction.DocumentTooLargeError{
			Limit: extraction.LimitMaxTextBytes, LimitValue: maxBytes, Observed: int64(len(doc.Data)),
		}
	}
	if doc.MIME == "text/html" {
		body, err := HTMLParagraphs(doc.Data)
		return body, pdfwriter.Body, err
	}
	return strings.Split(sanitize(string(doc.Data)), "\n"), pdfwriter.MonoS, nil
}

func (r *Renderer) RenderPDF(ctx context.Context, doc extraction.Document) ([]byte, []string, error) {
	body, style, err := paragraphs(doc)
	if err != nil {
		return nil, nil, err
	}
	w := pdfwriter.New(ctx, doc.Options.RenderedPageCap())
	for _, p := range body {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		w.Paragraph(p, style)
	}
	pdf, err := w.Bytes()
	return pdf, nil, err
}

// CountPages lays out the same paragraphs without serializing a PDF. Keep
// the full render for supplementary characters (the PDF font subsetter
// uses a 16-bit CID map) and settings that could slice a rendered page.
func (r *Renderer) CountPages(ctx context.Context, doc extraction.Document) (pages int, handled bool, err error) {
	if limit := doc.Options.MaxPageLengthInches; limit > 0 && limit < pdfwriter.PageHeightInches {
		return 0, false, nil
	}
	body, style, err := paragraphs(doc)
	if err != nil {
		return 0, true, err
	}
	for _, p := range body {
		if strings.IndexFunc(p, func(r rune) bool { return r > 0xffff }) >= 0 {
			return 0, false, nil
		}
	}
	n, err := pdfwriter.CountParagraphPages(ctx, doc.Options.RenderedPageCap(), body, style)
	return n, true, err
}

func sanitize(s string) string {
	s = strings.ToValidUTF8(s, "�")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ReplaceAll(s, "\t", "    ")
	return strings.TrimRight(s, "\n")
}

var blockTags = map[string]bool{
	"p": true, "div": true, "br": true, "li": true, "tr": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "section": true, "article": true, "header": true, "footer": true,
	"blockquote": true, "pre": true, "table": true, "ul": true, "ol": true, "hr": true, "td": true, "th": true,
}

// HTMLParagraphs walks the document and returns its visible text as
// paragraphs split at block-level elements. The Outlook message renderer
// uses it for an HTML-only body.
func HTMLParagraphs(data []byte) ([]string, error) {
	root, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: html: %v", extraction.ErrMalformedDocument, err)
	}
	var paras []string
	var cur strings.Builder
	flush := func() {
		t := strings.Join(strings.Fields(cur.String()), " ")
		cur.Reset()
		if t != "" {
			paras = append(paras, t)
		}
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.ElementNode:
			if n.Data == "script" || n.Data == "style" || n.Data == "noscript" {
				return
			}
			if blockTags[n.Data] {
				flush()
			}
		case html.TextNode:
			// Written as-is: the source's own whitespace separates words,
			// and flush collapses runs. Adjacent inline elements with no
			// whitespace between them join, exactly as a browser renders.
			cur.WriteString(sanitize(n.Data))
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if n.Type == html.ElementNode && blockTags[n.Data] {
			flush()
		}
	}
	walk(root)
	flush()
	return paras, nil
}
