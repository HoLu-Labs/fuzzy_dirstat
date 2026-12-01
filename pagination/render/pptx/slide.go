package pptx

// The slide part's shape tree (p:cSld/p:spTree) is read with a streaming
// decoder, dispatching on local element names only, as the .docx renderer
// does: p:sp is a text box or placeholder, p:graphicFrame a table, chart,
// diagram or embedded object, p:pic a picture, p:grpSp a group whose
// children are flattened at the group's position. Everything else (connectors,
// the non-visual property blocks) is skipped. mc:AlternateContent is taken
// from its Choice branch; the Fallback would repeat the same content.

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/slidelayout"
)

// readSlide reads a slide or notes part into the layout model. Each shape
// keeps the placeholder type PowerPoint gave it and the position it
// declares; a placeholder that inherits its frame from the layout has none.
func (p *pkg) readSlide(ctx context.Context, name string) (slidelayout.Slide, error) {
	rc, err := p.open(name)
	if err != nil {
		return slidelayout.Slide{}, err
	}
	defer rc.Close()
	r := &slideReader{ctx: ctx, part: name, dec: xml.NewDecoder(rc)}
	if err := r.walk(); err != nil {
		return slidelayout.Slide{}, err
	}
	return r.slide, nil
}

type slideReader struct {
	ctx   context.Context
	part  string
	dec   *xml.Decoder
	slide slidelayout.Slide
}

// pos is a shape's declared top-left corner, in EMU.
type pos struct {
	x, y int64
}

func (r *slideReader) malformed(err error) error {
	return fmt.Errorf("%w: %s: %v", extraction.ErrMalformedDocument, r.part, err)
}

// walk reads the whole part and collects every shape it meets.
func (r *slideReader) walk() error {
	for {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		tok, err := r.dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return r.malformed(err)
		}
		t, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch t.Name.Local {
		case "sp", "pic", "graphicFrame":
			if err := r.readShape(t, nil); err != nil {
				return err
			}
		case "grpSp":
			if err := r.readGroup(nil); err != nil {
				return err
			}
		case "Fallback":
			if err := r.dec.Skip(); err != nil {
				return r.malformed(err)
			}
		}
	}
}

// readGroup reads a p:grpSp: its own position from grpSpPr/xfrm/off, then
// its children as if they sat on the slide at that position. Nested
// groups keep the outermost position, which is what reading order needs.
func (r *slideReader) readGroup(parent *pos) error {
	gp := parent
	depth := 1
	for depth > 0 {
		tok, err := r.dec.Token()
		if err != nil {
			return r.malformed(err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "off":
				if gp == nil {
					if p, ok := offset(t); ok {
						gp = &p
					}
				}
				depth++
			case "sp", "pic", "graphicFrame":
				if err := r.readShape(t, gp); err != nil {
					return err
				}
			case "grpSp":
				if err := r.readGroup(gp); err != nil {
					return err
				}
			case "Fallback":
				if err := r.dec.Skip(); err != nil {
					return r.malformed(err)
				}
			default:
				depth++
			}
		case xml.EndElement:
			depth--
		}
	}
	return nil
}

// readShape consumes one p:sp, p:pic or p:graphicFrame element and appends
// the item it stands for.
func (r *slideReader) readShape(start xml.StartElement, group *pos) error {
	item := slidelayout.Item{Kind: slidelayout.Text}
	if group != nil {
		item.X, item.Y, item.HasPos = group.x, group.y, true
	}
	switch start.Name.Local {
	case "pic":
		item.Kind, item.Label = slidelayout.Placeholder, "image omitted"
	case "graphicFrame":
		item.Kind, item.Label = slidelayout.Placeholder, "object omitted"
	}
	var (
		para     strings.Builder
		inPara   bool
		rows     [][]string
		row      []string
		cell     []string
		inCell   bool
		tblDepth int
	)
	flushPara := func() {
		if !inPara {
			return
		}
		inPara = false
		text := para.String()
		para.Reset()
		if inCell {
			cell = append(cell, text)
			return
		}
		item.Paragraphs = append(item.Paragraphs, text)
	}
	depth := 1
	for depth > 0 {
		tok, err := r.dec.Token()
		if err != nil {
			return r.malformed(err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "ph":
				item.Role = role(attr(t, "type"))
				depth++
			case "off":
				if group == nil && !item.HasPos {
					if p, ok := offset(t); ok {
						item.X, item.Y, item.HasPos = p.x, p.y, true
					}
				}
				depth++
			case "graphicData":
				switch uri := attr(t, "uri"); {
				case strings.HasSuffix(uri, "/table"):
					// The a:tbl that follows turns the frame into a table.
				case strings.HasSuffix(uri, "/chart"):
					item.Label = "chart omitted"
				case strings.HasSuffix(uri, "/diagram"):
					item.Label = "diagram omitted"
				case strings.HasSuffix(uri, "/picture"):
					item.Label = "image omitted"
				}
				depth++
			case "tbl":
				tblDepth++
				if tblDepth == 1 {
					item.Kind = slidelayout.Table
					rows = nil
				}
				depth++
			case "tr":
				if tblDepth == 1 {
					row = nil
				}
				depth++
			case "tc":
				if tblDepth == 1 {
					inCell = true
					cell = nil
				}
				depth++
			case "p":
				inPara = true
				para.Reset()
				depth++
			case "t":
				var text string
				if err := r.dec.DecodeElement(&text, &t); err != nil {
					return r.malformed(err)
				}
				if inPara {
					para.WriteString(text)
				}
			case "br":
				if inPara {
					para.WriteString("\n")
				}
				depth++
			case "Fallback":
				if err := r.dec.Skip(); err != nil {
					return r.malformed(err)
				}
			default:
				depth++
			}
		case xml.EndElement:
			depth--
			switch t.Name.Local {
			case "p":
				flushPara()
			case "tc":
				if tblDepth == 1 {
					inCell = false
					row = append(row, strings.Join(cell, "\n"))
				}
			case "tr":
				if tblDepth == 1 && row != nil {
					rows = append(rows, row)
				}
			case "tbl":
				tblDepth--
				if tblDepth == 0 {
					item.Rows = rows
				}
			}
		}
	}
	r.slide.Items = append(r.slide.Items, item)
	return nil
}

// role maps a p:ph type onto the layout's roles. A ph element with no type
// is a body placeholder ("obj" in the schema's terms).
func role(t string) slidelayout.Role {
	switch t {
	case "title", "ctrTitle":
		return slidelayout.Title
	case "subTitle":
		return slidelayout.Subtitle
	case "", "body", "obj":
		return slidelayout.Body
	}
	return slidelayout.Other
}

func offset(el xml.StartElement) (pos, bool) {
	x, errX := strconv.ParseInt(attr(el, "x"), 10, 64)
	y, errY := strconv.ParseInt(attr(el, "y"), 10, 64)
	if errX != nil || errY != nil {
		return pos{}, false
	}
	return pos{x, y}, true
}

func attr(el xml.StartElement, name string) string {
	for _, a := range el.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}
