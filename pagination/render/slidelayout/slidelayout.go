// Package slidelayout lays a slide out on a display PDF page. The two
// PowerPoint readers (.pptx over XML parts, .ppt over the binary records)
// only build the Slide model here; this package decides the reading order,
// the styles and the notes heading once, so a deck reads back the same
// whichever container it arrived in.
//
// Reading order is a person's: the title first, then the shapes top to
// bottom and, within a band a quarter inch tall, left to right; shapes with
// no position of their own (placeholders that inherit their frame from the
// layout) follow in document order. That is a heuristic, not PowerPoint's
// layout, and it is what the search index and the anchors describe.
package slidelayout

import (
	"sort"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/pdfwriter"
)

// EMUPerInch is the English Metric Unit PowerPoint positions are kept in;
// every reader converts its positions to EMU before building an Item.
const EMUPerInch = 914400

// band is the height of a reading row: shapes whose tops fall within the
// same quarter inch are read left to right.
const band = EMUPerInch / 4

// Kind says what an Item holds.
type Kind int

const (
	// Text is a text box or placeholder: its paragraphs are laid out in
	// order.
	Text Kind = iota
	// Table is rows of cells laid out as a bordered grid.
	Table
	// Placeholder stands for content that is not rendered (a picture, a
	// chart); Label names it.
	Placeholder
)

// Placeholder roles that decide rank and style. Readers map their format's
// placeholder types onto these; anything else is Other.
type Role int

const (
	Other Role = iota
	Title
	Subtitle
	Body
)

// Item is one shape on a slide.
type Item struct {
	Kind Kind
	Role Role
	// Paragraphs of a Text item; a Placeholder's Label; a Table's Rows.
	Paragraphs []string
	Label      string
	Rows       [][]string
	// X and Y are the shape's top-left corner in EMU when HasPos is set.
	X, Y   int64
	HasPos bool
}

// Slide is one slide's content in document order, plus its speaker notes.
type Slide struct {
	Items []Item
	Notes []string
}

// Empty reports whether a Text item has no visible text at all; such items
// are dropped rather than laid out as blank lines.
func (it Item) Empty() bool {
	switch it.Kind {
	case Text:
		for _, p := range it.Paragraphs {
			if strings.TrimSpace(p) != "" {
				return false
			}
		}
		return true
	case Table:
		return len(it.Rows) == 0
	}
	return false
}

// Emit lays the slide out on the writer's current page: items in reading
// order, then the notes under their own heading.
func Emit(w *pdfwriter.Writer, s Slide) {
	items := make([]Item, 0, len(s.Items))
	for _, it := range s.Items {
		if !it.Empty() {
			items = append(items, it)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		if !a.HasPos {
			return false // positionless items keep document order
		}
		if ya, yb := a.Y/band, b.Y/band; ya != yb {
			return ya < yb
		}
		return a.X < b.X
	})
	for _, it := range items {
		switch it.Kind {
		case Text:
			style := pdfwriter.Body
			switch it.Role {
			case Title:
				style = pdfwriter.Title
			case Subtitle:
				style = pdfwriter.Heading
			}
			for _, p := range trimParagraphs(it.Paragraphs) {
				w.Paragraph(p, style)
			}
		case Table:
			w.Grid(nil, it.Rows, pdfwriter.Style{Size: 9}, pdfwriter.GridOptions{})
		case Placeholder:
			w.Placeholder(it.Label)
		}
	}
	notes := trimParagraphs(s.Notes)
	if len(notes) == 0 {
		return
	}
	w.Paragraph("Notes", pdfwriter.Heading)
	for _, p := range notes {
		w.Paragraph(p, pdfwriter.Body)
	}
}

func rank(it Item) int {
	switch {
	case it.Role == Title:
		return 0
	case it.HasPos:
		return 1
	}
	return 2
}

// trimParagraphs drops the blank paragraphs at either end of a shape, which
// are spacing in the deck and would be blank lines here. Interior blanks
// stay: they separate what the author separated.
func trimParagraphs(ps []string) []string {
	start, end := 0, len(ps)
	for start < end && strings.TrimSpace(ps[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(ps[end-1]) == "" {
		end--
	}
	return ps[start:end]
}
