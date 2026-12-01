// Package msg renders Outlook messages (.msg) to a display PDF: the
// headers a mail client shows (subject, from, to, cc, bcc, date, the names
// of the attachments) followed by the body. A plain-text body is laid out
// line by line in a monospace face like the text renderer's plain text; a
// message with only an HTML body gets that body's visible text as
// paragraphs. Attachments are listed by name, not extracted: each is its
// own document, to be ingested on its own.
package msg

import (
	"context"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/cfb"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/pdfwriter"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/text"
)

const (
	MIME = "application/vnd.ms-outlook"
	// maxPropertyBytes caps any one property stream this renderer reads
	// (a body, a subject), the same figure the text renderer allows.
	maxPropertyBytes = 64 << 20
)

type Renderer struct{}

func New() *Renderer { return &Renderer{} }

func (r *Renderer) Name() string { return "fpdf-msg" }

func (r *Renderer) CanRender(mime string) bool { return mime == MIME }

// SupportedFormats implements extraction.FormatLister.
func (r *Renderer) SupportedFormats(opts extraction.Options) []extraction.Format {
	return []extraction.Format{{
		MIME:       MIME,
		Extensions: []string{".msg"},
		Category:   extraction.CategoryRendered,
		Pipeline: "The MAPI properties are read from the compound file and laid out as a Letter-size display PDF: " +
			"the subject as the title, then From, To, Cc, Bcc, Date and the attachment names as header lines, then the body. " +
			"A plain-text body is rendered line by line in a monospace face; a message with only an HTML body gets that body's visible text as paragraphs; " +
			"a body that exists only as compressed RTF is not rendered and adds a warning. " +
			"Attachments are listed by name, never extracted or ingested. " +
			"Text and word boxes are then read back from that PDF; it is never OCR'd. " +
			"The display PDF is what /content serves by default and what anchors point at; the original .msg is kept as variant=original. " +
			"A property stream over limits.max_text_bytes, or a render over limits.max_pages, is refused with DOCUMENT_TOO_LARGE.",
		OCR:    extraction.OCRNever,
		Limits: extraction.Limits{MaxPages: int64(opts.RenderedPageCap()), MaxTextBytes: maxPropertyBytes},
	}}
}

func (r *Renderer) RenderPDF(ctx context.Context, doc extraction.Document) ([]byte, []string, error) {
	c, err := cfb.Open(doc.Data)
	if err != nil {
		return nil, nil, err
	}
	m, err := parse(c, maxPropertyBytes)
	if err != nil {
		return nil, nil, err
	}
	var warnings []string
	w := pdfwriter.New(ctx, doc.Options.RenderedPageCap())
	subject := strings.TrimSpace(m.subject)
	if subject == "" {
		subject = "(no subject)"
	}
	w.Paragraph(subject, pdfwriter.Title)
	header := func(label string, values ...string) {
		joined := strings.TrimSpace(strings.Join(values, ", "))
		if joined != "" {
			w.Paragraph(label+": "+joined, pdfwriter.Body)
		}
	}
	header("From", m.from)
	header("To", m.to...)
	header("Cc", m.cc...)
	header("Bcc", m.bcc...)
	if !m.date.IsZero() {
		header("Date", m.date.Format("2006-01-02 15:04 MST"))
	}
	header("Attachments", m.attached...)

	switch m.bodyKind {
	case "text":
		for _, line := range strings.Split(sanitize(m.body), "\n") {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			w.Paragraph(line, pdfwriter.MonoS)
		}
	case "html":
		paras, err := text.HTMLParagraphs(m.html)
		if err != nil {
			return nil, nil, err
		}
		for _, p := range paras {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			w.Paragraph(p, pdfwriter.Body)
		}
	case "rtf":
		warnings = append(warnings, "message body is stored only as compressed RTF, which is not rendered; headers only")
	default:
		warnings = append(warnings, "message has no body; headers only")
	}
	if err := w.Err(); err != nil {
		return nil, nil, err
	}
	pdf, err := w.Bytes()
	if err != nil {
		return nil, nil, err
	}
	return pdf, warnings, nil
}

func sanitize(s string) string {
	s = strings.ToValidUTF8(s, "�")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ReplaceAll(s, "\t", "    ")
	return strings.TrimRight(s, "\n")
}
