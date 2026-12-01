package xlsx

import (
	"context"
	"errors"
	"fmt"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

// A summarized sheet's rows are read again from the original bytes, one
// row at a time: the same readers, a sink that keeps only the current row
// of one sheet and hands each finished row on.

// sheetSkipper is a sink that wants only some sheets; a reader that can
// skip a sheet without reading it (the .xlsx reader) asks it.
type sheetSkipper interface {
	skips(sheet int) bool
}

// errStreamDone stops a read once the streamed sheet is behind it.
var errStreamDone = errors.New("the streamed sheet is read")

// sheetStream is a cellSink that passes one sheet's rows to fn.
type sheetStream struct {
	ctx    context.Context
	target int
	index  int // the sheet being read, -1 before the first
	fn     func(row int, cells []extraction.Cell) error
	row    int // the row being collected
	cur    []extraction.Cell
	last   int // the last row handed on, -1 before any
	steps  int
}

func (s *sheetStream) context() context.Context { return s.ctx }

func (s *sheetStream) skips(sheet int) bool { return sheet != s.target }

func (s *sheetStream) step(n int) error {
	before := s.steps
	s.steps += n
	if s.steps>>10 != before>>10 {
		return s.ctx.Err()
	}
	return nil
}

func (s *sheetStream) Sheet(string) error {
	s.index++
	if s.index > s.target {
		return errStreamDone
	}
	return s.ctx.Err()
}

func (s *sheetStream) Cell(row, col int, text string) error {
	if err := s.step(1); err != nil {
		return err
	}
	if s.index != s.target || blank(text) {
		return nil
	}
	if len(s.cur) > 0 && row != s.row {
		if err := s.flush(); err != nil {
			return err
		}
	}
	if row <= s.last {
		// The .xls format does not promise row order; a workbook whose
		// records go back a row cannot be streamed one row at a time.
		return fmt.Errorf("%w: sheet %d returns to row %d after row %d; save it as .xlsx or CSV to load it", extraction.ErrMalformedDocument, s.target+1, row+1, s.last+1)
	}
	s.row = row
	s.cur = append(s.cur, extraction.Cell{Row: row, Col: col, Text: text})
	return nil
}

func (s *sheetStream) flush() error {
	if len(s.cur) == 0 {
		return nil
	}
	// A fresh slice per row: fn may keep the cells it is handed.
	row := s.cur
	s.last, s.cur = s.row, nil
	return s.fn(s.last, row)
}

// StreamSheet implements extraction.WorkbookStreamer.
func (r *Renderer) StreamSheet(ctx context.Context, data []byte, mime string, sheet int, fn func(row int, cells []extraction.Cell) error) error {
	if sheet < 0 {
		return fmt.Errorf("stream sheet: no sheet %d", sheet)
	}
	s := &sheetStream{ctx: ctx, target: sheet, index: -1, fn: fn, last: -1}
	err := readInto(data, mime, s)
	if err != nil && !errors.Is(err, errStreamDone) {
		return err
	}
	if s.index < sheet {
		return fmt.Errorf("stream sheet: the workbook has %d sheet(s), not %d", s.index+1, sheet+1)
	}
	return s.flush()
}
