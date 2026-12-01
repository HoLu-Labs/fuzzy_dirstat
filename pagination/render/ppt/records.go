package ppt

// The PowerPoint 97-2003 binary format (MS-PPT). The "PowerPoint Document"
// stream is a sequence of records, each an 8-byte header (version and
// instance, type, length) and a body; a container record's body is more
// records. The top-level containers are reached through a persist
// directory: the "Current User" stream points at the newest UserEditAtom,
// each UserEditAtom points at its PersistDirectoryAtom and at the previous
// edit, and the directories map persist ids to stream offsets. The
// DocumentContainer lists the slides and notes in order (SlidePersistAtom
// records naming persist ids), and each SlideContainer or NotesContainer
// holds its shapes as an OfficeArt drawing.
//
// Text lives in two places. PowerPoint keeps placeholder text (titles,
// bodies) in the document's SlideListWithText, where each slide's
// SlidePersistAtom is followed by its TextHeaderAtom/TextCharsAtom pairs,
// and the shape on the slide refers to it with an OutlineTextRefAtom;
// other text boxes carry their text inline in an OfficeArtClientTextbox.
// Other writers (LibreOffice) put every text inline. Both are read.

import (
	"encoding/binary"
	"fmt"
	"unicode/utf16"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

// Record types this reader looks at.
const (
	rtDocument           = 0x03E8
	rtSlide              = 0x03EE
	rtNotes              = 0x03F0
	rtNotesAtom          = 0x03F1
	rtSlidePersistAtom   = 0x03F3
	rtPPDrawing          = 0x040C
	rtOutlineTextRefAtom = 0x0F9E
	rtTextHeaderAtom     = 0x0F9F
	rtTextCharsAtom      = 0x0FA0
	rtTextBytesAtom      = 0x0FA8
	rtSlideListWithText  = 0x0FF0
	rtUserEditAtom       = 0x0FF5
	rtCurrentUserAtom    = 0x0FF6
	rtPersistDirectory   = 0x1772
	rtCryptSession10     = 0x2F14

	rtPlaceholderAtom = 0x0BC3

	rtArtDgContainer   = 0xF002
	rtArtSpgrContainer = 0xF003
	rtArtSpContainer   = 0xF004
	rtArtFSP           = 0xF00A
	rtArtClientData    = 0xF011
	rtArtClientTextbox = 0xF00D
	rtArtClientAnchor  = 0xF010

	// PlaceholderAtom placements (PlaceholderEnum) that are page
	// furniture rather than content: the notes page's slide image and
	// the date, slide number, footer and header boxes.
	phMasterNotesSlideImage = 0x05
	phMasterNotesBody       = 0x06
	phMasterDate            = 0x07
	phMasterSlideNumber     = 0x08
	phMasterFooter          = 0x09
	phMasterHeader          = 0x0A
	phNotesSlideImage       = 0x0B

	// TextHeaderAtom text types.
	txTitle       = 0
	txBody        = 1
	txNotes       = 2
	txOther       = 4
	txCenterBody  = 5
	txCenterTitle = 6
	txHalfBody    = 7
	txQuarterBody = 8

	// The OfficeArtFSP shape type (the record instance) of a picture.
	shapePictureFrame = 75

	// CurrentUserAtom header tokens.
	tokenPlain     = 0xE391C05F
	tokenEncrypted = 0xF3D1C4DF

	// Slide list instances.
	listSlides = 0
	listNotes  = 2

	// masterUnitsPerInch is the unit of OfficeArtClientAnchor in a deck.
	masterUnitsPerInch = 576
)

// record is one parsed record header with its body.
type record struct {
	typ      uint16
	version  uint8
	instance uint16
	body     []byte
	// offset of the header in the stream, for error messages.
	offset int
}

func (r record) isContainer() bool { return r.version == 0xF }

func malformed(format string, args ...any) error {
	return fmt.Errorf("%w: ppt: "+format, append([]any{extraction.ErrMalformedDocument}, args...)...)
}

// readRecord parses the record starting at off. A header that runs past
// the data, or a body that does, is a malformed stream.
func readRecord(data []byte, off int) (record, error) {
	if off < 0 || off+8 > len(data) {
		return record{}, malformed("record header at %d runs past the stream", off)
	}
	verInst := binary.LittleEndian.Uint16(data[off:])
	typ := binary.LittleEndian.Uint16(data[off+2:])
	n := int(binary.LittleEndian.Uint32(data[off+4:]))
	if n < 0 || off+8+n > len(data) {
		return record{}, malformed("record 0x%04X at %d claims %d bytes past the stream", typ, off, n)
	}
	return record{
		typ:      typ,
		version:  uint8(verInst & 0xF),
		instance: verInst >> 4,
		body:     data[off+8 : off+8+n],
		offset:   off,
	}, nil
}

// children parses a container's body into its records. A trailing partial
// record is dropped rather than refused: writers pad containers.
func children(r record) []record {
	var out []record
	for off := 0; off+8 <= len(r.body); {
		c, err := readRecord(r.body, off)
		if err != nil {
			break
		}
		c.offset += r.offset + 8
		out = append(out, c)
		off += 8 + len(c.body)
	}
	return out
}

// find returns the first child of the given type, or false.
func find(r record, typ uint16) (record, bool) {
	for _, c := range children(r) {
		if c.typ == typ {
			return c, true
		}
	}
	return record{}, false
}

// currentUser is the "Current User" stream's atom.
type currentUser struct {
	offsetToCurrentEdit int
	encrypted           bool
}

func parseCurrentUser(data []byte) (currentUser, error) {
	r, err := readRecord(data, 0)
	if err != nil {
		return currentUser{}, err
	}
	if r.typ != rtCurrentUserAtom || len(r.body) < 12 {
		return currentUser{}, malformed("Current User stream does not start with a CurrentUserAtom")
	}
	token := binary.LittleEndian.Uint32(r.body[4:])
	return currentUser{
		offsetToCurrentEdit: int(binary.LittleEndian.Uint32(r.body[8:])),
		encrypted:           token == tokenEncrypted,
	}, nil
}

// persistDirectory follows the user-edit chain from the current edit back
// to the first, reading each edit's persist directory. Later edits win, so
// the walk records an id only the first time it sees it.
func persistDirectory(data []byte, offsetToCurrentEdit int) (map[uint32]int, uint32, error) {
	dir := map[uint32]int{}
	var docPersistID uint32
	seen := map[int]bool{}
	for off := offsetToCurrentEdit; off != 0; {
		if seen[off] {
			return nil, 0, malformed("user edit chain loops at %d", off)
		}
		seen[off] = true
		r, err := readRecord(data, off)
		if err != nil {
			return nil, 0, err
		}
		if r.typ != rtUserEditAtom || len(r.body) < 24 {
			return nil, 0, malformed("no UserEditAtom at %d", off)
		}
		if docPersistID == 0 {
			docPersistID = binary.LittleEndian.Uint32(r.body[16:])
		}
		dirOff := int(binary.LittleEndian.Uint32(r.body[12:]))
		d, err := readRecord(data, dirOff)
		if err != nil {
			return nil, 0, err
		}
		if d.typ != rtPersistDirectory {
			return nil, 0, malformed("no PersistDirectoryAtom at %d", dirOff)
		}
		for i := 0; i+4 <= len(d.body); {
			head := binary.LittleEndian.Uint32(d.body[i:])
			id, count := head&0xFFFFF, int(head>>20)
			i += 4
			for j := 0; j < count && i+4 <= len(d.body); j++ {
				if _, ok := dir[id+uint32(j)]; !ok {
					dir[id+uint32(j)] = int(binary.LittleEndian.Uint32(d.body[i:]))
				}
				i += 4
			}
		}
		off = int(binary.LittleEndian.Uint32(r.body[8:]))
	}
	return dir, docPersistID, nil
}

// text is one text run as stored: its TextHeaderAtom type and characters.
type text struct {
	kind  uint32
	chars string
}

// slideRef is one entry of a slide list: which persisted container holds
// the slide, the slide's id, and the placeholder texts stored beside it.
type slideRef struct {
	persistID uint32
	slideID   uint32
	texts     []text
}

// slideList reads a SlideListWithText container into its entries.
func slideList(r record) []slideRef {
	var refs []slideRef
	var cur *slideRef
	var pending *text
	for _, c := range children(r) {
		switch c.typ {
		case rtSlidePersistAtom:
			if len(c.body) < 16 {
				continue
			}
			refs = append(refs, slideRef{
				persistID: binary.LittleEndian.Uint32(c.body[0:]),
				slideID:   binary.LittleEndian.Uint32(c.body[12:]),
			})
			cur = &refs[len(refs)-1]
			pending = nil
		case rtTextHeaderAtom:
			if cur == nil || len(c.body) < 4 {
				continue
			}
			cur.texts = append(cur.texts, text{kind: binary.LittleEndian.Uint32(c.body)})
			pending = &cur.texts[len(cur.texts)-1]
		case rtTextCharsAtom, rtTextBytesAtom:
			if pending != nil {
				pending.chars = decodeText(c)
			}
		}
	}
	return refs
}

// decodeText decodes a TextCharsAtom (UTF-16LE) or TextBytesAtom (each
// byte the low half of a UTF-16 unit, so Latin-1).
func decodeText(r record) string {
	if r.typ == rtTextCharsAtom {
		u := make([]uint16, len(r.body)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(r.body[2*i:])
		}
		return string(utf16.Decode(u))
	}
	runes := make([]rune, len(r.body))
	for i, b := range r.body {
		runes[i] = rune(b)
	}
	return string(runes)
}

// shape is one OfficeArt shape with what the renderer needs from it.
type shape struct {
	picture bool
	text    *text
	// placement is the PlaceholderAtom's placement id, zero for a shape
	// that is not a placeholder.
	placement uint8
	// anchor is the shape's top-left corner in master units, when it has
	// one; a member of a group carries the group's.
	anchor *anchor
}

type anchor struct {
	top, left int32
}

// drawingShapes walks a slide's or notes' drawing and lists its shapes in
// document order. outline resolves an OutlineTextRefAtom.
func drawingShapes(container record, outline []text) []shape {
	drawing, ok := find(container, rtPPDrawing)
	if !ok {
		return nil
	}
	dg, ok := find(drawing, rtArtDgContainer)
	if !ok {
		return nil
	}
	root, ok := find(dg, rtArtSpgrContainer)
	if !ok {
		return nil
	}
	var shapes []shape
	for i, c := range children(root) {
		if i == 0 {
			continue // the drawing's own frame
		}
		shapes = append(shapes, memberShapes(c, outline)...)
	}
	return shapes
}

// memberShapes lists the shapes a member of a group stands for: one for a
// shape container, and for a group container its members, each carrying
// the group's anchor so the group reads as one block wherever its members
// sit inside it. The outermost group's anchor wins.
func memberShapes(c record, outline []text) []shape {
	switch c.typ {
	case rtArtSpContainer:
		if s, ok := parseShape(c, outline); ok {
			return []shape{s}
		}
	case rtArtSpgrContainer:
		var out []shape
		var groupAnchor *anchor
		for i, m := range children(c) {
			if i == 0 {
				if s, _ := parseShape(m, outline); s.anchor != nil {
					groupAnchor = s.anchor
				}
				continue
			}
			for _, s := range memberShapes(m, outline) {
				if groupAnchor != nil {
					s.anchor = groupAnchor
				}
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// parseShape reads one OfficeArtSpContainer. ok is false for a shape with
// nothing to show (a background rectangle, a connector, a group's frame).
func parseShape(c record, outline []text) (shape, bool) {
	var s shape
	for _, r := range children(c) {
		switch r.typ {
		case rtArtFSP:
			if r.instance == shapePictureFrame {
				s.picture = true
			}
		case rtArtClientAnchor:
			// Eight bytes of int16 (top, left, right, bottom) in a
			// PowerPoint drawing; sixteen of int32 in some writers' files.
			switch {
			case len(r.body) >= 16:
				s.anchor = &anchor{top: int32(binary.LittleEndian.Uint32(r.body[0:])), left: int32(binary.LittleEndian.Uint32(r.body[4:]))}
			case len(r.body) >= 8:
				s.anchor = &anchor{top: int32(int16(binary.LittleEndian.Uint16(r.body[0:]))), left: int32(int16(binary.LittleEndian.Uint16(r.body[2:])))}
			}
		case rtArtClientData:
			if ph, ok := find(r, rtPlaceholderAtom); ok && len(ph.body) >= 5 {
				s.placement = ph.body[4]
			}
		case rtArtClientTextbox:
			s.text = textboxText(r, outline)
		}
	}
	return s, s.picture || s.text != nil
}

// textboxText reads an OfficeArtClientTextbox: a TextHeaderAtom followed
// by the characters inline, or an OutlineTextRefAtom naming one of the
// slide's stored texts.
func textboxText(tb record, outline []text) *text {
	var t *text
	for _, r := range children(tb) {
		switch r.typ {
		case rtTextHeaderAtom:
			if len(r.body) >= 4 {
				t = &text{kind: binary.LittleEndian.Uint32(r.body)}
			}
		case rtTextCharsAtom, rtTextBytesAtom:
			if t == nil {
				t = &text{kind: txOther}
			}
			t.chars = decodeText(r)
		case rtOutlineTextRefAtom:
			if len(r.body) >= 4 {
				i := int(binary.LittleEndian.Uint32(r.body))
				if i >= 0 && i < len(outline) {
					kind := outline[i].kind
					if t != nil {
						kind = t.kind
					}
					t = &text{kind: kind, chars: outline[i].chars}
				}
			}
		}
	}
	return t
}
