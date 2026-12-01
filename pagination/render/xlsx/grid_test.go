package xlsx

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"strconv"
	"testing"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/xuri/excelize/v2"
)

// Past the cap the budget keeps counting, exactly, but holds no values: a
// million cells cost the bits for their rows and columns, not the cells.
func TestBudgetPastTheCapCountsWithoutKeepingValues(t *testing.T) {
	const rows, cols = 2000, 500
	wb := newWorkbook(context.Background(), 100)
	if err := wb.Sheet("big"); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			if err := wb.Cell(r, c, "1"); err != nil {
				t.Fatal(err)
			}
		}
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 1<<20 {
		t.Errorf("counting %d cells allocated %d bytes; values past the cap must not be kept", rows*cols, got)
	}
	if len(wb.sheets[0].cells) != 0 {
		t.Errorf("%d values still held past the cap", len(wb.sheets[0].cells))
	}
	var e *extraction.DocumentTooLargeError
	if err := wb.finish(); !errors.As(err, &e) || e.Limit != extraction.LimitMaxCells || e.LimitValue != 100 || e.Observed != rows*cols {
		t.Errorf("finish = %v, want max_cells 100 observed %d", err, rows*cols)
	}
}

// Values dropped on one sheet are dropped on every sheet, and the count
// runs on across the sheets that follow.
func TestBudgetSpansSheets(t *testing.T) {
	wb := newWorkbook(context.Background(), 5)
	wb.Sheet("one")
	wb.Cell(0, 0, "a")
	wb.Cell(1, 1, "b") // 2 x 2 = 4
	wb.Sheet("two")
	wb.Cell(7, 3, "c") // 4 + 1 = 5, at the cap
	if wb.over || len(wb.sheets[0].cells) != 2 {
		t.Fatalf("at the cap the values must be kept: over=%v", wb.over)
	}
	wb.Cell(9, 3, "d") // 4 + 2 = 6
	if !wb.over || wb.sheets[0].cells != nil || wb.sheets[1].cells != nil {
		t.Fatalf("past the cap every sheet's values must go: over=%v", wb.over)
	}
	wb.Sheet("three")
	wb.Cell(0, 0, "e")
	var e *extraction.DocumentTooLargeError
	if err := wb.finish(); !errors.As(err, &e) || e.Observed != 7 {
		t.Errorf("finish = %v, want observed 7", err)
	}
}

func TestBlank(t *testing.T) {
	for _, s := range []string{"", " ", "\t\n", "\u00a0", "\u200b", "\ufeff", " \u200b\u2060 ", "\u3000"} {
		if !blank(s) {
			t.Errorf("%q should be blank", s)
		}
	}
	for _, s := range []string{"0", "-", "\u2013", " x ", "\u200bx", "\ufffd"} {
		if blank(s) {
			t.Errorf("%q is a value", s)
		}
	}
}

func TestColumnName(t *testing.T) {
	for col, want := range map[int]string{0: "A", 25: "Z", 26: "AA", 51: "AZ", 52: "BA", 701: "ZZ", 702: "AAA", 16383: "XFD", 16384: "XFE"} {
		if got := columnName(col); got != want {
			t.Errorf("columnName(%d) = %q, want %q", col, got, want)
		}
	}
}

// What a sheet's row and column sets hold follows the rows and columns in
// use, not how far out they lie: many sheets each holding one cell at the
// last address of a sheet read in a few MiB.
func TestFarCellsPerSheetStaySmall(t *testing.T) {
	const sheets = 300
	f := excelize.NewFile()
	row := make([]any, excelize.MaxColumns)
	for i := 1; i <= sheets; i++ {
		name := "S" + strconv.Itoa(i)
		if i == 1 {
			f.SetSheetName("Sheet1", name)
		} else if _, err := f.NewSheet(name); err != nil {
			t.Fatal(err)
		}
		sw, err := f.NewStreamWriter(name)
		if err != nil {
			t.Fatal(err)
		}
		row[excelize.MaxColumns-1] = i
		sw.SetRow("A1048576", row)
		sw.Flush()
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	wb := newWorkbook(context.Background(), 1_000_000)
	if err := readXLSX(buf.Bytes(), wb); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if len(wb.sheets) != sheets {
		t.Fatalf("read %d sheets", len(wb.sheets))
	}
	for _, sh := range wb.sheets {
		if len(sh.cells) != 1 || sh.cells[0].row != excelize.TotalRows-1 || sh.cells[0].col != excelize.MaxColumns-1 {
			t.Fatalf("%s: cells %v", sh.name, sh.cells)
		}
	}
	// A bit per row up to the last would hold 128 KiB a sheet, 37 MiB here.
	if held := int64(after.HeapAlloc) - int64(before.HeapAlloc); held > 4<<20 {
		t.Errorf("the read workbook holds %d KiB", held>>10)
	}
	runtime.KeepAlive(wb)
}
