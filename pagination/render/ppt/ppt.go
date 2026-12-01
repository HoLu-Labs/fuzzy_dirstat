// Package ppt renders PowerPoint 97-2003 binary decks (.ppt) to a display
// PDF. The deck's records are read through the compound file (see
// records.go) and each slide's shapes are laid out the way the .pptx
// renderer lays out a slide: the title, the text boxes in reading order,
// pictures as placeholders, and the speaker notes under their own heading,
// one slide per page. As with the other Office renderers, fidelity to
// PowerPoint's layout is not the goal; what is shown and where the boxes
// are must agree, and that holds by construction.
package ppt

import (
	"context"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/cfb"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/pdfwriter"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/slidelayout"
)

const (
	MIME = "application/vnd.ms-powerpoint"
	// maxStreamBytes caps the PowerPoint Document and Current User streams
	// this renderer will buffer, the same figure the .docx renderer allows
	// its body part.
	maxStreamBytes = 64 << 20

	documentStream    = "PowerPoint Document"
	currentUserStream = "Current User"
)

type Renderer struct{}

func New() *Renderer { return &Renderer{} }

func (r *Renderer) Name() string { return "fpdf-ppt" }

func (r *Renderer) CanRender(mime string) bool { return mime == MIME }

// SupportedFormats implements extraction.FormatLister.
func (r *Renderer) SupportedFormats(opts extraction.Options) []extraction.Format {
	return []extraction.Format{{
		MIME:       MIME,
		Extensions: []string{".ppt", ".pps", ".pot"},
		Category:   extraction.CategoryRendered,
		Pipeline: "The PowerPoint 97-2003 binary is read through its persist directory and laid out as a Letter-size display PDF, one slide per page: " +
			"the title first, then the slide's text boxes in reading order (top to bottom, left to right), pictures and embedded objects " +
			"replaced by an [image omitted] placeholder, and the speaker notes under a Notes heading on the slide's page; a table, " +
			"being a group of text boxes in this format, reads as its cells in that same order. Text and word boxes are then read back " +
			"from that PDF; it is never OCR'd. The display PDF is what /content serves by default and what anchors point at; the original " +
			".ppt is kept as variant=original. A password-protected file is refused with DOCUMENT_UNREADABLE; a document stream over " +
			"limits.max_text_bytes, a deck with more slides than limits.max_pages, or a render over limits.max_pages, with DOCUMENT_TOO_LARGE.",
		OCR:    extraction.OCRNever,
		Limits: extraction.Limits{MaxPages: int64(opts.RenderedPageCap()), MaxTextBytes: maxStreamBytes},
	}}
}

func (r *Renderer) RenderPDF(ctx context.Context, doc extraction.Document) ([]byte, []string, error) {
	c, err := cfb.Open(doc.Data)
	if err != nil {
		return nil, nil, err
	}
	d, err := open(c)
	if err != nil {
		return nil, nil, err
	}
	if len(d.slides) > doc.Options.RenderedPageCap() {
		return nil, nil, &extraction.DocumentTooLargeError{
			Limit:      extraction.LimitMaxPages,
			LimitValue: int64(doc.Options.RenderedPageCap()),
			Observed:   int64(len(d.slides)),
			Subject:    "the slides",
		}
	}
	w := pdfwriter.New(ctx, doc.Options.RenderedPageCap())
	var warnings []string
	for i, ref := range d.slides {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if i > 0 {
			w.PageBreak()
		}
		container, err := d.container(ref.persistID, rtSlide)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("slide %d: %v", i+1, err))
			continue
		}
		slide := toSlide(drawingShapes(container, ref.texts))
		if notes, ok := d.notes[ref.slideID]; ok {
			slide.Notes = notesText(notes)
		}
		slidelayout.Emit(w, slide)
	}
	pdf, err := w.Bytes()
	if err != nil {
		return nil, nil, err
	}
	return pdf, warnings, nil
}

// deck is the opened document: its stream, persist directory, slide list
// and the notes shapes keyed by the slide they belong to.
type deck struct {
	data   []byte
	dir    map[uint32]int
	slides []slideRef
	notes  map[uint32][]shape
}

func open(c *cfb.Container) (*deck, error) {
	data, err := readStream(c, documentStream)
	if err != nil {
		return nil, err
	}
	cu, err := readStream(c, currentUserStream)
	if err != nil {
		return nil, err
	}
	user, err := parseCurrentUser(cu)
	if err != nil {
		return nil, err
	}
	if user.encrypted {
		return nil, fmt.Errorf("%w: password-protected presentation", extraction.ErrEncrypted)
	}
	dir, docID, err := persistDirectory(data, user.offsetToCurrentEdit)
	if err != nil {
		return nil, err
	}
	d := &deck{data: data, dir: dir, notes: map[uint32][]shape{}}
	document, err := d.container(docID, rtDocument)
	if err != nil {
		return nil, err
	}
	var notesRefs []slideRef
	for _, c := range children(document) {
		switch {
		case c.typ == rtCryptSession10:
			return nil, fmt.Errorf("%w: password-protected presentation", extraction.ErrEncrypted)
		case c.typ == rtSlideListWithText && c.instance == listSlides:
			d.slides = append(d.slides, slideList(c)...)
		case c.typ == rtSlideListWithText && c.instance == listNotes:
			notesRefs = append(notesRefs, slideList(c)...)
		}
	}
	for _, ref := range notesRefs {
		container, err := d.container(ref.persistID, rtNotes)
		if err != nil {
			continue // notes the deck cannot find are not worth refusing it for
		}
		atom, ok := find(container, rtNotesAtom)
		if !ok || len(atom.body) < 4 {
			continue
		}
		d.notes[binary.LittleEndian.Uint32(atom.body)] = drawingShapes(container, ref.texts)
	}
	return d, nil
}

func readStream(c *cfb.Container, name string) ([]byte, error) {
	entry, ok := c.Stream(name)
	if !ok {
		return nil, malformed("no %s stream", name)
	}
	return entry.Read(maxStreamBytes, name)
}

// container reads the persisted container with the given id, checking its
// type.
func (d *deck) container(id uint32, typ uint16) (record, error) {
	off, ok := d.dir[id]
	if !ok {
		return record{}, malformed("persist id %d is not in the directory", id)
	}
	r, err := readRecord(d.data, off)
	if err != nil {
		return record{}, err
	}
	if r.typ != typ {
		return record{}, malformed("persist id %d is record 0x%04X, not 0x%04X", id, r.typ, typ)
	}
	return r, nil
}

// toSlide turns a slide's shapes into the layout model. The date and
// slide-number boxes are left out: they are page furniture, not content.
func toSlide(shapes []shape) slidelayout.Slide {
	var s slidelayout.Slide
	for _, sh := range shapes {
		if sh.placement == phMasterDate || sh.placement == phMasterSlideNumber {
			continue
		}
		item := slidelayout.Item{Kind: slidelayout.Placeholder, Label: "image omitted"}
		if sh.text != nil {
			item = slidelayout.Item{Kind: slidelayout.Text, Role: role(sh.text.kind), Paragraphs: paragraphs(sh.text.chars)}
		}
		if sh.anchor != nil {
			item.X = int64(sh.anchor.left) * slidelayout.EMUPerInch / masterUnitsPerInch
			item.Y = int64(sh.anchor.top) * slidelayout.EMUPerInch / masterUnitsPerInch
			item.HasPos = true
		}
		s.Items = append(s.Items, item)
	}
	return s
}

// notesText is the speaker text on a notes page: every text box except
// the slide image, header, footer, date and number placeholders. PowerPoint
// types the notes body as notes text; other writers save it as a plain
// text box, so the placement, not the text type, decides.
func notesText(shapes []shape) []string {
	var out []string
	for _, sh := range shapes {
		if sh.text == nil || sh.placement >= phMasterNotesSlideImage && sh.placement <= phNotesSlideImage {
			continue
		}
		out = append(out, paragraphs(sh.text.chars)...)
	}
	return out
}

// role maps a TextHeaderAtom type onto the layout's roles.
func role(kind uint32) slidelayout.Role {
	switch kind {
	case txTitle, txCenterTitle:
		return slidelayout.Title
	case txCenterBody:
		return slidelayout.Subtitle
	case txBody, txHalfBody, txQuarterBody, txNotes:
		return slidelayout.Body
	}
	return slidelayout.Other
}

// paragraphs splits stored text at its paragraph marks (CR) and turns the
// vertical tab that PowerPoint uses for a line break into a newline. A
// trailing mark ends the last paragraph rather than starting an empty one.
func paragraphs(chars string) []string {
	chars = strings.ReplaceAll(chars, "\r\n", "\r")
	chars = strings.TrimSuffix(chars, "\r")
	chars = strings.ReplaceAll(chars, "\v", "\n")
	chars = strings.ReplaceAll(chars, "\n\r", "\n")
	return strings.Split(chars, "\r")
}
