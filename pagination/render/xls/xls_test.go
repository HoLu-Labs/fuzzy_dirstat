package xls

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/cfb/cfbtest"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

// A record writer for synthetic workbooks.
type biff struct{ b []byte }

func (w *biff) rec(id uint16, data ...[]byte) {
	var d []byte
	for _, x := range data {
		d = append(d, x...)
	}
	w.b = binary.LittleEndian.AppendUint16(w.b, id)
	w.b = binary.LittleEndian.AppendUint16(w.b, uint16(len(d)))
	w.b = append(w.b, d...)
}

func u16(v ...int) []byte {
	var b []byte
	for _, x := range v {
		b = binary.LittleEndian.AppendUint16(b, uint16(x))
	}
	return b
}

func u32(v ...int) []byte {
	var b []byte
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, uint32(x))
	}
	return b
}

func f64(v float64) []byte { return binary.LittleEndian.AppendUint64(nil, math.Float64bits(v)) }

// ustr encodes an XLUnicodeString with a 16-bit length.
func ustr(s string, lengthBytes int) []byte {
	var b []byte
	wide := false
	for _, r := range s {
		if r > 0xFF {
			wide = true
		}
	}
	if lengthBytes == 1 {
		b = append(b, byte(len([]rune(s))))
	} else {
		b = u16(len([]rune(s)))
	}
	if wide {
		b = append(b, 1)
		for _, u := range utf16.Encode([]rune(s)) {
			b = binary.LittleEndian.AppendUint16(b, u)
		}
	} else {
		b = append(b, 0)
		for _, r := range s {
			b = append(b, byte(r))
		}
	}
	return b
}

// cellHead is the rw/col/ixfe prefix of a cell record.
func cellHead(row, col, xf int) []byte { return u16(row, col, xf) }

// build8 assembles a BIFF8 workbook stream: globals with the given SST
// chunks (the first is the SST record, the rest CONTINUE records), then
// one worksheet from body.
func build8(t *testing.T, sst [][]byte, extraGlobals func(w *biff), body func(w *biff)) []byte {
	t.Helper()
	g := &biff{}
	g.rec(recBOF, u16(0x0600, bofWorkbookGlobals), make([]byte, 12))
	g.rec(recCodePage, u16(1200))
	// XF 0..15 are the built-in styles; cell XFs follow.
	for i := 0; i < 16; i++ {
		g.rec(recXF, u16(0, 0), make([]byte, 16))
	}
	if extraGlobals != nil {
		extraGlobals(g)
	}
	if sst != nil {
		g.rec(recSST, sst[0])
		for _, c := range sst[1:] {
			g.rec(recContinue, c)
		}
	}
	// BOUNDSHEET offsets are absolute; the sheet substream starts after
	// the globals, whose length depends on this record, so size it first.
	bsLen := 4 + 6 + len(ustr("Sheet1", 1))
	chartLen := 4 + 6 + len(ustr("Chart", 1))
	sheetStart := len(g.b) + bsLen + chartLen + 4
	g.rec(recBoundSheet, u32(sheetStart), []byte{0, 0}, ustr("Sheet1", 1))
	g.rec(recBoundSheet, u32(sheetStart), []byte{0, 2}, ustr("Chart", 1)) // a chart sheet, skipped
	g.rec(recEOF)
	if len(g.b) != sheetStart {
		t.Fatalf("globals are %d bytes, sheet offset says %d", len(g.b), sheetStart)
	}
	s := &biff{b: g.b}
	s.rec(recBOF, u16(0x0600, bofWorksheet), make([]byte, 12))
	body(s)
	s.rec(recEOF)
	return cfbtest.Build([]cfbtest.Entry{{Path: []string{"Workbook"}, Data: s.b}})
}

func TestBIFF8CellRecords(t *testing.T) {
	// One SST holding: a plain 8-bit string, a rich string with two runs,
	// a string cut by a CONTINUE that switches to UTF-16, and a string
	// with a phonetic block.
	first := u32(4, 4)
	first = append(first, ustr("plain", 2)...)
	rich := u16(4)
	rich = append(rich, 0x08)
	rich = append(rich, u16(2)...) // two runs
	rich = append(rich, []byte("rich")...)
	rich = append(rich, make([]byte, 8)...)
	first = append(first, rich...)
	// "split→end": 5 8-bit chars in this record, then the continuation
	// carries the arrow and "end" as UTF-16 (its own flags byte first).
	split := u16(9)
	split = append(split, 0)
	split = append(split, []byte("split")...)
	first = append(first, split...)
	cont := []byte{1}
	for _, u := range utf16.Encode([]rune("→end")) {
		cont = binary.LittleEndian.AppendUint16(cont, u)
	}
	ext := u16(3)
	ext = append(ext, 0x04)
	ext = append(ext, u32(6)...) // phonetic block of 6 bytes
	ext = append(ext, []byte("ext")...)
	ext = append(ext, make([]byte, 6)...)
	cont = append(cont, ext...)

	data := build8(t, [][]byte{first, cont}, func(w *biff) {
		w.rec(recFormat8, u16(200), ustr("0.0%", 2))
		w.rec(recXF, u16(0, 200), make([]byte, 16)) // XF 16: custom percent
		w.rec(recXF, u16(0, 14), make([]byte, 16))  // XF 17: built-in date
	}, func(w *biff) {
		w.rec(recLabelSST, cellHead(0, 0, 15), u32(0))
		w.rec(recLabelSST, cellHead(0, 1, 15), u32(1))
		w.rec(recLabelSST, cellHead(0, 2, 15), u32(2))
		w.rec(recLabelSST, cellHead(0, 3, 15), u32(3))
		w.rec(recLabel, cellHead(1, 0, 15), ustr("inline label", 2))
		w.rec(recNumber, cellHead(1, 1, 15), f64(2.5))
		w.rec(recRK, cellHead(1, 2, 15), u32(int(uint32(7)<<2|2)))            // integer 7
		w.rec(recRK, cellHead(1, 3, 15), u32(int(uint32(1234)<<2|3)))         // 1234/100
		w.rec(recRK, cellHead(1, 4, 15), u32(int(math.Float64bits(0.5)>>32))) // top bits of 0.5
		w.rec(recMulRK, u16(2, 0), u16(16), u32(int(uint32(20)<<2|2)), u16(17), u32(int(uint32(43539)<<2|2)), u16(2))
		w.rec(recBoolErr, cellHead(3, 0, 15), []byte{1, 0})
		w.rec(recBoolErr, cellHead(3, 1, 15), []byte{0x07, 1})
		// A formula whose string result follows, with the shared-formula
		// record Excel puts between them.
		w.rec(recFormula, cellHead(4, 0, 15), []byte{0, 0, 0, 0, 0, 0, 0xFF, 0xFF}, u16(0), u32(0), u16(0))
		w.rec(recShrFmla, make([]byte, 10))
		w.rec(recString, ustr("formula text", 2))
		w.rec(recFormula, cellHead(4, 1, 15), f64(6), u16(0), u32(0), u16(0))
		w.rec(recFormula, cellHead(4, 2, 15), []byte{1, 0, 1, 0, 0, 0, 0xFF, 0xFF}, u16(0), u32(0), u16(0))
		w.rec(recFormula, cellHead(4, 3, 15), []byte{2, 0, 0x2A, 0, 0, 0, 0xFF, 0xFF}, u16(0), u32(0), u16(0))
		// An embedded chart substream in the sheet: skipped whole.
		w.rec(recBOF, u16(0x0600, 0x0020), make([]byte, 12))
		w.rec(recNumber, cellHead(9, 9, 15), f64(999))
		w.rec(recEOF)
		w.rec(recLabel, cellHead(5, 0, 15), ustr("after chart", 2))
	})
	sheets, err := readSheets(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(sheets) != 1 || sheets[0].Name != "Sheet1" {
		t.Fatalf("sheets = %+v", sheets)
	}
	want := [][]string{
		{"plain", "rich", "split→end", "ext"},
		{"inline label", "2.5", "7", "12.34", "0.5"},
		{"2000.0%", "3/15/2019"},
		{"TRUE", "#DIV/0!"},
		{"formula text", "6", "TRUE", "#N/A"},
		{"after chart"},
	}
	rows := sheets[0].Rows
	if len(rows) != len(want) {
		t.Fatalf("rows = %q", rows)
	}
	for r, row := range want {
		if strings.Join(rows[r], "|") != strings.Join(row, "|") {
			t.Errorf("row %d = %q, want %q", r+1, rows[r], row)
		}
	}
}

func TestSSTCountAboveItsStrings(t *testing.T) {
	// Some writers put the number of string cells (cstTotal) in the
	// unique-string count too, so the SST says it holds more strings than
	// it does; a real lease purchase report says 193 and holds 158. The
	// strings that are there are read, and every cell points at one.
	for name, head := range map[string][]byte{
		"cell count as unique count": u32(5, 5),
		"count above the bytes left": u32(100000, 100000),
	} {
		t.Run(name, func(t *testing.T) {
			sst := append(head, ustr("one", 2)...)
			sst = append(sst, ustr("two", 2)...)
			data := build8(t, [][]byte{sst}, nil, func(w *biff) {
				w.rec(recLabelSST, cellHead(0, 0, 15), u32(0))
				w.rec(recLabelSST, cellHead(0, 1, 15), u32(1))
				w.rec(recLabelSST, cellHead(0, 2, 15), u32(0))
			})
			sheets, err := readSheets(data)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(sheets[0].Rows[0], "|"); got != "one|two|one" {
				t.Errorf("row 1 = %q, want one|two|one", got)
			}
		})
	}
}

func TestBIFF5Workbook(t *testing.T) {
	// Excel 5/95: byte strings in the workbook's code page, the Book
	// stream, LABEL cells with a 16-bit length, FORMAT with a 1-byte one.
	name := []byte{5, 0xCB, 0xE8, 0xF1, 0xF2, 0x20} // "Лист " in windows-1251, sized as a 1-byte-length string
	name[0] = 5
	g := &biff{}
	g.rec(recBOF, u16(0x0500, bofWorkbookGlobals), make([]byte, 4))
	g.rec(recCodePage, u16(1251))
	g.rec(recFormat5, u16(200), append([]byte{4}, []byte("0.00")...))
	for i := 0; i < 16; i++ {
		g.rec(recXF, u16(0, 0), make([]byte, 12))
	}
	g.rec(recXF, u16(0, 200), make([]byte, 12))
	sheetStart := len(g.b) + 4 + 6 + len(name) + 4
	g.rec(recBoundSheet, u32(sheetStart), []byte{0, 0}, name)
	g.rec(recEOF)
	s := &biff{b: g.b}
	s.rec(recBOF, u16(0x0500, bofWorksheet), make([]byte, 4))
	s.rec(recLabel, cellHead(0, 0, 15), u16(6), []byte{0xCF, 0xF0, 0xE8, 0xE2, 0xE5, 0xF2}) // "Привет"
	s.rec(recNumber, cellHead(0, 1, 16), f64(1.005))
	s.rec(recEOF)
	data := cfbtest.Build([]cfbtest.Entry{{Path: []string{"Book"}, Data: s.b}})
	sheets, err := readSheets(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(sheets) != 1 || sheets[0].Name != "Лист " {
		t.Fatalf("sheets = %+v", sheets)
	}
	if got := strings.Join(sheets[0].Rows[0], "|"); got != "Привет|1.00" {
		t.Errorf("row = %q", got)
	}
}

// The reader no longer sizes a sheet: the cell budget is the renderer's,
// over the rows and columns that hold a value. A far cell is one Sink call
// at its own address, not a rectangle of empty ones.
func TestSparseCellIsOneCallAtItsAddress(t *testing.T) {
	data := build8(t, nil, nil, func(w *biff) {
		w.rec(recNumber, cellHead(0, 0, 15), f64(1))
		w.rec(recNumber, cellHead(65535, 255, 15), f64(2))
	})
	var calls []string
	sink := &funcSink{cell: func(row, col int, text string) error {
		calls = append(calls, fmt.Sprintf("%d,%d=%s", row, col, text))
		return nil
	}}
	if err := Read(data, sink); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(calls, " "); got != "0,0=1 65535,255=2" {
		t.Errorf("cells = %s", got)
	}
	// A sink error stops the read and comes back.
	stop := errors.New("stop")
	if err := Read(data, &funcSink{cell: func(int, int, string) error { return stop }}); !errors.Is(err, stop) {
		t.Errorf("err = %v, want the sink's", err)
	}
}

type funcSink struct {
	cell func(row, col int, text string) error
}

func (s *funcSink) Sheet(string) error                   { return nil }
func (s *funcSink) Cell(row, col int, text string) error { return s.cell(row, col, text) }

func TestRefusals(t *testing.T) {
	encrypted := build8(t, nil, func(w *biff) { w.rec(recFilePass, make([]byte, 6)) }, func(w *biff) {})
	if _, err := readSheets(encrypted); !errors.Is(err, extraction.ErrEncrypted) {
		t.Errorf("encrypted: err = %v", err)
	}
	for name, data := range map[string][]byte{
		"not a container": []byte("nope"),
		"no workbook":     cfbtest.Build([]cfbtest.Entry{{Path: []string{"WordDocument"}, Data: make([]byte, 600)}}),
		"no BOF":          cfbtest.Build([]cfbtest.Entry{{Path: []string{"Workbook"}, Data: make([]byte, 600)}}),
		"truncated":       cfbtest.Build([]cfbtest.Entry{{Path: []string{"Workbook"}, Data: append(u16(recBOF, 16, 0x0600, 5), make([]byte, 12)...)}}),
		"bad sst index": build8(t, [][]byte{append(u32(1, 1), ustr("one", 2)...)}, nil, func(w *biff) {
			w.rec(recLabelSST, cellHead(0, 0, 15), u32(5))
		}),
		// An overstated count does not stretch the table: a cell pointing
		// past the strings that are there is still refused.
		"sst index past the strings there": build8(t, [][]byte{append(u32(5, 5), ustr("one", 2)...)}, nil, func(w *biff) {
			w.rec(recLabelSST, cellHead(0, 0, 15), u32(3))
		}),
		"sst cut mid-string": build8(t, [][]byte{append(u32(1, 1), append(u16(10), append([]byte{0}, "abc"...)...)...)}, nil, func(w *biff) {
			w.rec(recLabelSST, cellHead(0, 0, 15), u32(0))
		}),
	} {
		if _, err := readSheets(data); !errors.Is(err, extraction.ErrMalformedDocument) {
			t.Errorf("%s: err = %v, want ErrMalformedDocument", name, err)
		}
	}
}
