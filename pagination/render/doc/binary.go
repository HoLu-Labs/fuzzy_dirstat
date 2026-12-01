package doc

// The Word binary format (MS-DOC). A .doc is a compound file whose
// WordDocument stream starts with the File Information Block (FIB). The
// document's characters live in that stream too, but not contiguously and
// not in one encoding: the piece table (the Clx, in the 0Table or 1Table
// stream) maps character positions (CPs) to file offsets (FCs), each piece
// either 8-bit Windows-1252 or UTF-16LE. The main document is the first
// ccpText characters; footnotes, headers, comments, endnotes and text boxes
// follow it in that order.
//
// Word 6 and Word 95 (nFib 101-104) have a shorter FIB with the same first
// 32 bytes, keep the Clx inside WordDocument itself, and store every piece
// as 8-bit text. Their non-fast-saved files have the text contiguous at
// fcMin.
//
// Special characters in the text are Word's own: 0x0D ends a paragraph,
// 0x07 ends a table cell and, on its own paragraph, a table row, 0x0C is a
// page or section break, 0x0B a line break, 0x13/0x14/0x15 delimit a field's
// code and result, and 0x01 is an inline picture. Whether a 0x07 ends a
// cell or a row is a paragraph property (sprmPFTtp); rowEnd looks it up
// through the paragraph-property pages (PAPX FKPs) so tables come back as
// rows of cells rather than a guess from the marks alone.

import (
	"encoding/binary"
	"fmt"
	"sort"
	"unicode/utf16"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/cfb"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"golang.org/x/text/encoding/charmap"
)

const (
	wIdent       = 0xA5EC
	nFibWord6    = 101 // Word 6.0; Word 95 is 104
	nFibWord97   = 193
	fibFlags     = 0x0A
	flagComplex  = 1 << 2
	flagEncrypt  = 1 << 8
	flagWhichTbl = 1 << 9
	flagObfusc   = 1 << 15

	// Word 97+ FIB offsets (FibRgLw97 and FibRgFcLcb97).
	fib97CcpText   = 0x4C
	fib97CcpFtn    = 0x50
	fib97CcpHdd    = 0x54
	fib97CcpAtn    = 0x5C
	fib97CcpEdn    = 0x60
	fib97BtePapx   = 0x102
	fib97Clx       = 0x1A2
	fib97MinLength = 0x1AA

	// Word 6/95 FIB offsets.
	fib6FcMin     = 0x18
	fib6FcMac     = 0x1C
	fib6CcpText   = 0x34
	fib6CcpFtn    = 0x38
	fib6CcpHdd    = 0x3C
	fib6CcpAtn    = 0x44
	fib6Clx       = 0x160
	fib6MinLength = 0x168

	// Paragraph sprms (Word 97+) that place a paragraph in a table
	// (sprmPFInTable, sprmPFInnerTableCell for a nested one), that mark a
	// table row end (sprmPFTtp, sprmPFInnerTtp), and that start the
	// paragraph on a new page (sprmPPageBreakBefore).
	sprmPPageBreakBefore = 0x2407
	sprmPFInTable        = 0x2416
	sprmPFTtp            = 0x2417
	sprmPFInnerTableCell = 0x244B
	sprmPFInnerTtp       = 0x244C
	// Sprms whose variable-length operand starts with a 2-byte size.
	sprmTDefTable10 = 0xD606
	sprmTDefTable   = 0xD608

	fkpSize = 512
)

// piece is one entry of the piece table: characters [cpStart, cpEnd) are at
// fc in the WordDocument stream, one byte each when compressed
// (Windows-1252) and two (UTF-16LE) otherwise.
type piece struct {
	cpStart, cpEnd int
	fc             int
	compressed     bool
}

// document is the parsed file: the text regions the renderer lays out, and
// what is needed to classify a cell mark.
type document struct {
	// text is main document, footnotes and endnotes concatenated, in Word's
	// CP order for those regions (headers and comments, which sit between
	// them in the file, are left out).
	text []rune
	// ccpText, ccpFtn, ccpEdn are the lengths of the three regions in text.
	ccpText, ccpFtn, ccpEdn int

	stream []byte  // WordDocument
	pieces []piece // sorted by cpStart
	// btePapx is the PlcfBtePapx: fcs (n+1) and page numbers (n) of the
	// paragraph-property FKPs. Nil when unavailable (Word 6/95, or a file
	// without one), in which case rowEnd reports !ok.
	bteFc []uint32
	btePn []uint32
	// ftnCP and ednCP are the CPs where the footnote and endnote regions
	// start in the file; the main document starts at 0. An index into text
	// maps to a CP through them, past the regions this document skips.
	ftnCP, ednCP int
}

// parse reads the FIB, the piece table and the text regions.
func parse(c *cfb.Container, limit int64) (*document, error) {
	entry, ok := c.Stream("WordDocument")
	if !ok {
		return nil, fmt.Errorf("%w: no WordDocument stream", extraction.ErrMalformedDocument)
	}
	stream, err := entry.Read(limit, "WordDocument")
	if err != nil {
		return nil, err
	}
	if len(stream) < 0x20 || binary.LittleEndian.Uint16(stream) != wIdent {
		return nil, fmt.Errorf("%w: WordDocument stream has no FIB", extraction.ErrMalformedDocument)
	}
	nFib := int(binary.LittleEndian.Uint16(stream[2:]))
	flags := binary.LittleEndian.Uint16(stream[fibFlags:])
	if flags&(flagEncrypt|flagObfusc) != 0 {
		return nil, fmt.Errorf("%w: password-protected Word document", extraction.ErrEncrypted)
	}
	d := &document{stream: stream}
	switch {
	case nFib >= nFibWord97:
		err = d.parseWord97(c, flags, limit)
	case nFib >= nFibWord6:
		err = d.parseWord6(flags)
	default:
		return nil, fmt.Errorf("%w: Word document version nFib=%d predates Word 6 and is not supported", extraction.ErrRenderFailed, nFib)
	}
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (d *document) parseWord97(c *cfb.Container, flags uint16, limit int64) error {
	s := d.stream
	if len(s) < fib97MinLength {
		return fmt.Errorf("%w: FIB truncated", extraction.ErrMalformedDocument)
	}
	name := "0Table"
	if flags&flagWhichTbl != 0 {
		name = "1Table"
	}
	entry, ok := c.Stream(name)
	if !ok {
		return fmt.Errorf("%w: no %s stream", extraction.ErrMalformedDocument, name)
	}
	table, err := entry.Read(limit, name)
	if err != nil {
		return err
	}

	fcClx := int(binary.LittleEndian.Uint32(s[fib97Clx:]))
	lcbClx := int(binary.LittleEndian.Uint32(s[fib97Clx+4:]))
	clx, err := slice(table, fcClx, lcbClx, "Clx")
	if err != nil {
		return err
	}
	if d.pieces, err = parseClx(clx, false); err != nil {
		return err
	}

	fcBte := int(binary.LittleEndian.Uint32(s[fib97BtePapx:]))
	lcbBte := int(binary.LittleEndian.Uint32(s[fib97BtePapx+4:]))
	if bte, err := slice(table, fcBte, lcbBte, "PlcfBtePapx"); err == nil && lcbBte >= 12 {
		n := (lcbBte - 4) / 8
		d.bteFc = make([]uint32, n+1)
		d.btePn = make([]uint32, n)
		for i := range d.bteFc {
			d.bteFc[i] = binary.LittleEndian.Uint32(bte[4*i:])
		}
		for i := range d.btePn {
			d.btePn[i] = binary.LittleEndian.Uint32(bte[4*(n+1)+4*i:]) & 0x3FFFFF
		}
	}

	ccpText := int(int32(binary.LittleEndian.Uint32(s[fib97CcpText:])))
	ccpFtn := int(int32(binary.LittleEndian.Uint32(s[fib97CcpFtn:])))
	ccpHdd := int(int32(binary.LittleEndian.Uint32(s[fib97CcpHdd:])))
	ccpAtn := int(int32(binary.LittleEndian.Uint32(s[fib97CcpAtn:])))
	ccpEdn := int(int32(binary.LittleEndian.Uint32(s[fib97CcpEdn:])))
	return d.readRegions(ccpText, ccpFtn, ccpHdd, ccpAtn, ccpEdn)
}

func (d *document) parseWord6(flags uint16) error {
	s := d.stream
	if len(s) < fib6MinLength {
		return fmt.Errorf("%w: FIB truncated", extraction.ErrMalformedDocument)
	}
	ccpText := int(int32(binary.LittleEndian.Uint32(s[fib6CcpText:])))
	ccpFtn := int(int32(binary.LittleEndian.Uint32(s[fib6CcpFtn:])))
	ccpHdd := int(int32(binary.LittleEndian.Uint32(s[fib6CcpHdd:])))
	ccpAtn := int(int32(binary.LittleEndian.Uint32(s[fib6CcpAtn:])))
	if flags&flagComplex == 0 {
		// Not fast-saved: the text is one 8-bit run from fcMin to fcMac.
		fcMin := int(binary.LittleEndian.Uint32(s[fib6FcMin:]))
		fcMac := int(binary.LittleEndian.Uint32(s[fib6FcMac:]))
		if fcMin < 0 || fcMac < fcMin || fcMac > len(s) {
			return fmt.Errorf("%w: text run outside the WordDocument stream", extraction.ErrMalformedDocument)
		}
		d.pieces = []piece{{cpStart: 0, cpEnd: fcMac - fcMin, fc: fcMin, compressed: true}}
	} else {
		fcClx := int(binary.LittleEndian.Uint32(s[fib6Clx:]))
		lcbClx := int(binary.LittleEndian.Uint32(s[fib6Clx+4:]))
		clx, err := slice(s, fcClx, lcbClx, "Clx")
		if err != nil {
			return err
		}
		if d.pieces, err = parseClx(clx, true); err != nil {
			return err
		}
	}
	// Word 6/95 has no endnotes region.
	return d.readRegions(ccpText, ccpFtn, ccpHdd, ccpAtn, 0)
}

// readRegions decodes the main document, footnotes and endnotes into
// d.text. Headers and comments sit between them in CP order and are skipped:
// headers are page furniture and comments are not the document.
func (d *document) readRegions(ccpText, ccpFtn, ccpHdd, ccpAtn, ccpEdn int) error {
	if ccpText < 0 || ccpFtn < 0 || ccpHdd < 0 || ccpAtn < 0 || ccpEdn < 0 {
		return fmt.Errorf("%w: negative region length in the FIB", extraction.ErrMalformedDocument)
	}
	d.ccpText, d.ccpFtn, d.ccpEdn = ccpText, ccpFtn, ccpEdn
	d.ftnCP = ccpText
	d.ednCP = ccpText + ccpFtn + ccpHdd + ccpAtn
	d.text = make([]rune, 0, ccpText+ccpFtn+ccpEdn)
	for _, r := range []struct{ cp, n int }{{0, ccpText}, {d.ftnCP, ccpFtn}, {d.ednCP, ccpEdn}} {
		if err := d.decode(r.cp, r.n); err != nil {
			return err
		}
	}
	return nil
}

// decode appends the n characters starting at CP cp to d.text.
func (d *document) decode(cp, n int) error {
	end := cp + n
	for cp < end {
		p, ok := d.pieceAt(cp)
		if !ok {
			return fmt.Errorf("%w: CP %d is outside the piece table", extraction.ErrMalformedDocument, cp)
		}
		count := min(end, p.cpEnd) - cp
		fc, _ := d.fcOf(cp)
		if p.compressed {
			b, err := slice(d.stream, fc, count, "text piece")
			if err != nil {
				return err
			}
			for _, c := range b {
				d.text = append(d.text, charmap.Windows1252.DecodeByte(c))
			}
		} else {
			b, err := slice(d.stream, fc, 2*count, "text piece")
			if err != nil {
				return err
			}
			u := make([]uint16, count)
			for i := range u {
				u[i] = binary.LittleEndian.Uint16(b[2*i:])
			}
			d.text = append(d.text, utf16.Decode(u)...)
		}
		cp += count
	}
	return nil
}

func (d *document) pieceAt(cp int) (piece, bool) {
	// Pieces are in CP order: the first whose end is past cp is the
	// candidate.
	k := sort.Search(len(d.pieces), func(k int) bool { return d.pieces[k].cpEnd > cp })
	if k < len(d.pieces) && cp >= d.pieces[k].cpStart {
		return d.pieces[k], true
	}
	return piece{}, false
}

// fcOf maps a CP to its file offset in the WordDocument stream.
func (d *document) fcOf(cp int) (int, bool) {
	p, ok := d.pieceAt(cp)
	if !ok {
		return 0, false
	}
	if p.compressed {
		return p.fc + (cp - p.cpStart), true
	}
	return p.fc + 2*(cp-p.cpStart), true
}

// parseClx walks the Clx (a run of Prc property blocks followed by the
// Pcdt) and returns the pieces. word6 pieces are always 8-bit and their fc
// carries no compression flag.
func parseClx(clx []byte, word6 bool) ([]piece, error) {
	i := 0
	for i < len(clx) {
		switch clx[i] {
		case 1: // Prc: 1 byte clxt, 2 bytes cb, cb bytes grpprl
			if i+3 > len(clx) {
				return nil, fmt.Errorf("%w: Clx truncated", extraction.ErrMalformedDocument)
			}
			i += 3 + int(binary.LittleEndian.Uint16(clx[i+1:]))
		case 2: // Pcdt: 1 byte clxt, 4 bytes lcb, then the PlcPcd
			if i+5 > len(clx) {
				return nil, fmt.Errorf("%w: Clx truncated", extraction.ErrMalformedDocument)
			}
			lcb := int(binary.LittleEndian.Uint32(clx[i+1:]))
			plc, err := slice(clx, i+5, lcb, "PlcPcd")
			if err != nil {
				return nil, err
			}
			return parsePlcPcd(plc, word6)
		default:
			return nil, fmt.Errorf("%w: unexpected Clx block type %d", extraction.ErrMalformedDocument, clx[i])
		}
	}
	return nil, fmt.Errorf("%w: Clx has no piece table", extraction.ErrMalformedDocument)
}

// parsePlcPcd reads a PlcPcd: n+1 CPs then n 8-byte Pcds, whose bytes 2-5
// hold the fc with bit 30 set when the piece is 8-bit text, in which case
// the text starts at half the fc. A Word 6/95 Pcd holds a plain offset to
// 8-bit text.
func parsePlcPcd(plc []byte, word6 bool) ([]piece, error) {
	if len(plc) < 4+4+8 || (len(plc)-4)%12 != 0 {
		return nil, fmt.Errorf("%w: PlcPcd has an impossible length %d", extraction.ErrMalformedDocument, len(plc))
	}
	n := (len(plc) - 4) / 12
	pieces := make([]piece, n)
	for k := range pieces {
		cpStart := int(binary.LittleEndian.Uint32(plc[4*k:]))
		cpEnd := int(binary.LittleEndian.Uint32(plc[4*(k+1):]))
		pcd := plc[4*(n+1)+8*k:]
		fc := binary.LittleEndian.Uint32(pcd[2:])
		if cpEnd < cpStart {
			return nil, fmt.Errorf("%w: piece table CPs are not increasing", extraction.ErrMalformedDocument)
		}
		p := piece{cpStart: cpStart, cpEnd: cpEnd, fc: int(fc), compressed: true}
		if !word6 {
			p.compressed = fc&0x40000000 != 0
			p.fc = int(fc & 0x3FFFFFFF)
			if p.compressed {
				p.fc /= 2
			}
		}
		pieces[k] = p
	}
	return pieces, nil
}

// paraProps are the paragraph properties the layout acts on.
type paraProps struct {
	// inTable: the paragraph is in a table cell (or is a row mark).
	inTable bool
	// rowEnd: the paragraph holds only a table row mark.
	rowEnd bool
	// pageBreakBefore: the paragraph starts a new page.
	pageBreakBefore bool
}

// paraPropsAt returns the properties of the paragraph containing index i
// of d.text. ok is false when the file offers no paragraph properties for
// it (Word 6/95, or an FKP the file does not contain), and the caller falls
// back to the marks alone.
func (d *document) paraPropsAt(i int) (props paraProps, ok bool) {
	if d.bteFc == nil {
		return paraProps{}, false
	}
	cp := i
	switch {
	case i >= d.ccpText+d.ccpFtn:
		cp = d.ednCP + (i - d.ccpText - d.ccpFtn)
	case i >= d.ccpText:
		cp = d.ftnCP + (i - d.ccpText)
	}
	fc, ok := d.fcOf(cp)
	if !ok {
		return paraProps{}, false
	}
	grpprl, ok := d.papx(uint32(fc))
	if !ok {
		return paraProps{}, false
	}
	return scanParaSprms(grpprl), true
}

// papx returns the paragraph property sprms (istd stripped) of the
// paragraph containing file offset fc.
func (d *document) papx(fc uint32) ([]byte, bool) {
	// bteFc is ascending; the page is the last entry at or below fc.
	page := sort.Search(len(d.bteFc), func(j int) bool { return d.bteFc[j] > fc }) - 1
	if page < 0 || page >= len(d.btePn) {
		return nil, false
	}
	off := int(d.btePn[page]) * fkpSize
	if off < 0 || off+fkpSize > len(d.stream) {
		return nil, false
	}
	fkp := d.stream[off : off+fkpSize]
	crun := int(fkp[fkpSize-1])
	if crun == 0 || 4*(crun+1)+13*crun > fkpSize-1 {
		return nil, false
	}
	for r := 0; r < crun; r++ {
		lo := binary.LittleEndian.Uint32(fkp[4*r:])
		hi := binary.LittleEndian.Uint32(fkp[4*(r+1):])
		if fc < lo || fc >= hi {
			continue
		}
		bOffset := int(fkp[4*(crun+1)+13*r])
		if bOffset == 0 {
			return nil, true // no properties beyond the style: not in a table
		}
		p := 2 * bOffset
		if p >= fkpSize {
			return nil, false
		}
		cb := int(fkp[p])
		var grpprl []byte
		if cb == 0 {
			if p+2 > fkpSize {
				return nil, false
			}
			cb = int(fkp[p+1])
			grpprl = fkp[min(p+2, fkpSize):min(p+2+2*cb, fkpSize)]
		} else {
			grpprl = fkp[min(p+1, fkpSize):min(p+1+2*cb-1, fkpSize)]
		}
		if len(grpprl) < 2 {
			return nil, true
		}
		return grpprl[2:], true // skip istd
	}
	return nil, false
}

// scanParaSprms walks a Word 97+ grpprl for the paragraph sprms the layout
// acts on, each set by a non-zero operand. Operand sizes follow the sprm's
// spra bits; it stops at the first sprm it cannot size.
func scanParaSprms(grpprl []byte) (props paraProps) {
	i := 0
	for i+2 <= len(grpprl) {
		sprm := binary.LittleEndian.Uint16(grpprl[i:])
		i += 2
		var size int
		switch sprm >> 13 {
		case 0, 1:
			size = 1
		case 2, 4, 5:
			size = 2
		case 3:
			size = 4
		case 7:
			size = 3
		case 6:
			if i >= len(grpprl) {
				return props
			}
			if sprm == sprmTDefTable || sprm == sprmTDefTable10 {
				if i+2 > len(grpprl) {
					return props
				}
				size = int(binary.LittleEndian.Uint16(grpprl[i:])) + 3
			} else {
				size = int(grpprl[i]) + 1
			}
		}
		if i+size > len(grpprl) {
			return props
		}
		set := grpprl[i] != 0
		switch sprm {
		case sprmPFInTable, sprmPFInnerTableCell:
			props.inTable = props.inTable || set
		case sprmPFTtp, sprmPFInnerTtp:
			props.rowEnd = props.rowEnd || set
		case sprmPPageBreakBefore:
			props.pageBreakBefore = props.pageBreakBefore || set
		}
		i += size
	}
	return props
}

// slice bounds-checks b[off:off+n].
func slice(b []byte, off, n int, what string) ([]byte, error) {
	if off < 0 || n < 0 || off > len(b) || n > len(b)-off {
		return nil, fmt.Errorf("%w: %s at %d+%d lies outside its stream of %d bytes", extraction.ErrMalformedDocument, what, off, n, len(b))
	}
	return b[off : off+n], nil
}
