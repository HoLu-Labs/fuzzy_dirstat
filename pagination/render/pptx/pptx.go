// Package pptx renders PowerPoint decks to a display PDF. A .pptx is a zip
// of XML parts: ppt/presentation.xml lists the slides in show order, each
// slide is its own part under ppt/slides/, and a slide's relationships name
// its notes part. The renderer reads each slide's shapes into the
// slidelayout model and lays out one slide per page: the title, the text
// boxes in reading order, tables as grids, pictures, charts and diagrams as
// placeholders, and the speaker notes under their own heading. As with
// .docx, fidelity to PowerPoint's layout is not the goal; what is shown and
// where the boxes are must agree, and that holds by construction.
package pptx

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/pdfwriter"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/slidelayout"
)

const (
	MIME = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	// maxPartBytes caps each uncompressed XML part this renderer reads (a
	// slide, its notes, the presentation and the relationship files), the
	// same figure the .docx renderer allows its body part.
	maxPartBytes = 64 << 20

	presentationPart = "ppt/presentation.xml"
	relNS            = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	relTypeSlide     = relNS + "/slide"
	relTypeNotes     = relNS + "/notesSlide"
)

type Renderer struct{}

func New() *Renderer { return &Renderer{} }

func (r *Renderer) Name() string { return "fpdf-pptx" }

func (r *Renderer) CanRender(mime string) bool { return mime == MIME }

// SupportedFormats implements extraction.FormatLister.
func (r *Renderer) SupportedFormats(opts extraction.Options) []extraction.Format {
	return []extraction.Format{{
		MIME:       MIME,
		Extensions: []string{".pptx", ".ppsx", ".pptm"},
		Category:   extraction.CategoryRendered,
		Pipeline: "The slides are read in show order from ppt/presentation.xml and laid out as a Letter-size display PDF, one slide per page: " +
			"the title first, then the slide's text boxes in reading order (top to bottom, left to right), tables as bordered grids, " +
			"pictures, charts, diagrams and embedded objects replaced by an [image omitted]-style placeholder, and the speaker notes " +
			"under a Notes heading on the slide's page. Text and word boxes are then read back from that PDF; it is never OCR'd. " +
			"The display PDF is what /content serves by default and what anchors point at; the original .pptx is kept as variant=original. " +
			"A deck with more slides than limits.max_pages, a part over limits.max_text_bytes, or a render over limits.max_pages, is refused with DOCUMENT_TOO_LARGE.",
		OCR:    extraction.OCRNever,
		Limits: extraction.Limits{MaxPages: int64(opts.RenderedPageCap()), MaxTextBytes: maxPartBytes},
	}}
}

func (r *Renderer) RenderPDF(ctx context.Context, doc extraction.Document) ([]byte, []string, error) {
	zr, err := zip.NewReader(bytes.NewReader(doc.Data), int64(len(doc.Data)))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: not a zip archive: %v", extraction.ErrMalformedDocument, err)
	}
	pkg := newPackage(zr)
	if pkg.parts[presentationPart] == nil {
		return nil, nil, fmt.Errorf("%w: %s missing", extraction.ErrMalformedDocument, presentationPart)
	}
	slides, err := pkg.slideOrder()
	if err != nil {
		return nil, nil, err
	}
	if len(slides) > doc.Options.RenderedPageCap() {
		return nil, nil, &extraction.DocumentTooLargeError{
			Limit:      extraction.LimitMaxPages,
			LimitValue: int64(doc.Options.RenderedPageCap()),
			Observed:   int64(len(slides)),
			Subject:    "the slides",
		}
	}

	w := pdfwriter.New(ctx, doc.Options.RenderedPageCap())
	var warnings []string
	for i, name := range slides {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if i > 0 {
			w.PageBreak()
		}
		if pkg.parts[name] == nil {
			warnings = append(warnings, fmt.Sprintf("slide %d: part %s is missing from the package", i+1, name))
			continue
		}
		slide, err := pkg.readSlide(ctx, name)
		if err != nil {
			return nil, nil, err
		}
		if notes := pkg.related(name, relTypeNotes); notes != "" && pkg.parts[notes] != nil {
			n, err := pkg.readSlide(ctx, notes)
			if err != nil {
				return nil, nil, err
			}
			slide.Notes = notesText(n)
		}
		slidelayout.Emit(w, slide)
	}
	pdf, err := w.Bytes()
	if err != nil {
		return nil, nil, err
	}
	return pdf, warnings, nil
}

// notesText is the speaker text of a notes slide: its body placeholder,
// leaving out the slide image, slide number, header, footer and date
// placeholders the notes page also carries.
func notesText(n slidelayout.Slide) []string {
	var out []string
	for _, it := range n.Items {
		if it.Kind != slidelayout.Text || it.Role != slidelayout.Body {
			continue
		}
		out = append(out, it.Paragraphs...)
	}
	return out
}

// pkg is the opened deck: its parts by name, with relationship files
// parsed on demand.
type pkg struct {
	parts map[string]*zip.File
	rels  map[string][]relationship
}

type relationship struct {
	id, typ, target string
}

func newPackage(zr *zip.Reader) *pkg {
	p := &pkg{parts: make(map[string]*zip.File, len(zr.File)), rels: map[string][]relationship{}}
	for _, f := range zr.File {
		p.parts[strings.TrimPrefix(f.Name, "/")] = f
	}
	return p
}

// open returns a reader over the part's uncompressed bytes, refusing one
// over the cap before reading it (the zip-bomb guard the .docx renderer
// has) and cutting off a part that lies about its size.
func (p *pkg) open(name string) (io.ReadCloser, error) {
	f := p.parts[name]
	if f == nil {
		return nil, fmt.Errorf("%w: %s missing", extraction.ErrMalformedDocument, name)
	}
	if f.UncompressedSize64 > maxPartBytes {
		return nil, &extraction.DocumentTooLargeError{
			Limit:      extraction.LimitMaxTextBytes,
			LimitValue: maxPartBytes,
			Observed:   int64(f.UncompressedSize64),
			Subject:    name,
		}
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: open %s: %v", extraction.ErrMalformedDocument, name, err)
	}
	return &limitedPart{Closer: rc, Reader: io.LimitReader(rc, maxPartBytes+1)}, nil
}

type limitedPart struct {
	io.Reader
	io.Closer
}

// relationships parses the part's .rels file once. A part with no rels
// file has no relationships, which is not an error. Targets come back as
// package part names.
func (p *pkg) relationships(part string) ([]relationship, error) {
	if rels, ok := p.rels[part]; ok {
		return rels, nil
	}
	name := path.Join(path.Dir(part), "_rels", path.Base(part)+".rels")
	if p.parts[name] == nil {
		p.rels[part] = nil
		return nil, nil
	}
	rc, err := p.open(name)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var doc struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Type   string `xml:"Type,attr"`
			Target string `xml:"Target,attr"`
			Mode   string `xml:"TargetMode,attr"`
		} `xml:"Relationship"`
	}
	if err := xml.NewDecoder(rc).Decode(&doc); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", extraction.ErrMalformedDocument, name, err)
	}
	rels := make([]relationship, 0, len(doc.Rels))
	for _, r := range doc.Rels {
		if strings.EqualFold(r.Mode, "External") {
			continue
		}
		target := r.Target
		if strings.HasPrefix(target, "/") {
			target = strings.TrimPrefix(target, "/")
		} else {
			target = path.Join(path.Dir(part), target)
		}
		rels = append(rels, relationship{id: r.ID, typ: r.Type, target: path.Clean(target)})
	}
	p.rels[part] = rels
	return rels, nil
}

// related returns the target of the part's first relationship of the
// given type, or "" when there is none.
func (p *pkg) related(part, typ string) string {
	rels, err := p.relationships(part)
	if err != nil {
		return ""
	}
	for _, r := range rels {
		if r.typ == typ {
			return r.target
		}
	}
	return ""
}

var slidePartName = regexp.MustCompile(`^ppt/slides/slide(\d+)\.xml$`)

// slideOrder lists the slide parts in show order: presentation.xml's
// sldIdLst resolved through its relationships. A deck whose list is empty
// or unresolvable falls back to the slide parts in numeric order, so a
// deck with a damaged presentation part still renders.
func (p *pkg) slideOrder() ([]string, error) {
	rels, err := p.relationships(presentationPart)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]string, len(rels))
	for _, r := range rels {
		if r.typ == relTypeSlide {
			byID[r.id] = r.target
		}
	}
	rc, err := p.open(presentationPart)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var order []string
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %v", extraction.ErrMalformedDocument, presentationPart, err)
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "sldId" {
			continue
		}
		// sldId carries two "id" attributes: its own, and r:id naming the
		// relationship. Only the namespace tells them apart.
		for _, a := range el.Attr {
			if a.Name.Local == "id" && a.Name.Space == relNS {
				if target, ok := byID[a.Value]; ok {
					order = append(order, target)
				}
			}
		}
	}
	if len(order) > 0 {
		return order, nil
	}
	type numbered struct {
		n    int
		name string
	}
	var found []numbered
	for name := range p.parts {
		if m := slidePartName.FindStringSubmatch(name); m != nil {
			n, _ := strconv.Atoi(m[1])
			found = append(found, numbered{n, name})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].n < found[j].n })
	for _, f := range found {
		order = append(order, f.name)
	}
	return order, nil
}
