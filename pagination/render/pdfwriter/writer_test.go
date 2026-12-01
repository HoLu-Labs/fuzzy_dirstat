package pdfwriter

import (
	"bytes"
	"context"
	"errors"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/fonts"
	"strconv"
	"strings"
	"testing"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

// The page cap's refusal has to name the document's real length: the 413
// promises that a document whose observed count is within a raised limit is
// admitted. These tests lay the same content out under a cap it fits and a
// cap it overflows and require the two counts to agree.

func tooLarge(t *testing.T, err error) *extraction.DocumentTooLargeError {
	t.Helper()
	var e *extraction.DocumentTooLargeError
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want a *DocumentTooLargeError", err)
	}
	if e.Limit != extraction.LimitMaxPages {
		t.Errorf("Limit = %q, want %q", e.Limit, extraction.LimitMaxPages)
	}
	return e
}

// pages writes n pages, one short paragraph each.
func pages(w *Writer, n int) {
	for i := range n {
		if i > 0 {
			w.PageBreak()
		}
		w.Paragraph("page "+strconv.Itoa(i+1), Body)
	}
}

// exactCount lays content out under a cap it cannot reach and returns the
// page count, then lays it out under limit and returns the refusal.
func exactCount(t *testing.T, limit int, content func(*Writer)) (int, *extraction.DocumentTooLargeError) {
	t.Helper()
	full := New(context.Background(), 1_000_000)
	content(full)
	if _, err := full.Bytes(); err != nil {
		t.Fatalf("uncapped render: %v", err)
	}
	w := New(context.Background(), limit)
	content(w)
	_, err := w.Bytes()
	e := tooLarge(t, err)
	if e.LimitValue != int64(limit) {
		t.Errorf("LimitValue = %d, want %d", e.LimitValue, limit)
	}
	if e.Observed != int64(full.PageCount()) {
		t.Errorf("Observed = %d, want the document's real length %d", e.Observed, full.PageCount())
	}
	if w.PageCount() != full.PageCount() {
		t.Errorf("PageCount = %d past the cap, want %d", w.PageCount(), full.PageCount())
	}
	// Nothing past the cap reaches the PDF.
	if got := w.pdf.PageNo(); got != limit {
		t.Errorf("the PDF holds %d pages, want the cap %d", got, limit)
	}
	return full.PageCount(), e
}

func TestPageCountAtTheCapRenders(t *testing.T) {
	w := New(context.Background(), 4)
	pages(w, 4)
	if _, err := w.Bytes(); err != nil {
		t.Fatalf("Bytes: %v", err)
	}
	if w.PageCount() != 4 {
		t.Errorf("PageCount = %d, want 4", w.PageCount())
	}
}

func TestOnePageOverTheCapIsRefused(t *testing.T) {
	w := New(context.Background(), 4)
	pages(w, 5)
	_, err := w.Bytes()
	e := tooLarge(t, err)
	if e.LimitValue != 4 || e.Observed != 5 {
		t.Errorf("LimitValue, Observed = %d, %d, want 4, 5", e.LimitValue, e.Observed)
	}
	if !errors.Is(w.Err(), extraction.ErrDocumentTooLarge) {
		t.Errorf("Err = %v, want the same refusal", w.Err())
	}
}

func TestFarOverTheCapReportsTheExactPageCount(t *testing.T) {
	para := strings.Repeat("a paragraph long enough to wrap over several lines ", 30)
	n, _ := exactCount(t, 3, func(w *Writer) {
		w.Paragraph("Title", Title)
		for range 200 {
			w.Paragraph(para, Body)
		}
	})
	if n < 30 {
		t.Fatalf("content is %d pages; the test needs it far over the cap", n)
	}
}

func TestPageCapOfOne(t *testing.T) {
	w := New(context.Background(), 1)
	pages(w, 1)
	if _, err := w.Bytes(); err != nil || w.PageCount() != 1 {
		t.Fatalf("one page under a cap of one: PageCount %d, err %v", w.PageCount(), err)
	}
	w = New(context.Background(), 1)
	pages(w, 2)
	if e := tooLarge(t, w.Err()); e.LimitValue != 1 || e.Observed != 2 {
		t.Errorf("LimitValue, Observed = %d, %d, want 1, 2", e.LimitValue, e.Observed)
	}
	exactCount(t, 1, func(w *Writer) { w.Grid(nil, gridRows(300, 3, ""), Body, GridOptions{}) })
}

func gridRows(rows, cols int, long string) [][]string {
	out := make([][]string, rows)
	for r := range out {
		out[r] = make([]string, cols)
		for c := range out[r] {
			out[r][c] = "r" + strconv.Itoa(r) + "c" + strconv.Itoa(c)
			if long != "" && c == 1 {
				out[r][c] += " " + long
			}
		}
	}
	return out
}

func TestWideGridOverflowCountsEveryColumnGroup(t *testing.T) {
	header := make([]string, 30)
	for c := range header {
		header[c] = "column heading " + strconv.Itoa(c)
	}
	grid := func(cols int) func(*Writer) {
		return func(w *Writer) {
			w.Grid(header[:cols], gridRows(400, cols, ""), Style{Size: 8}, GridOptions{RepeatCols: 1, RepeatRows: 1})
		}
	}
	narrow, _ := exactCount(t, 2, grid(3))
	wide, _ := exactCount(t, 2, grid(30))
	// Thirty columns do not fit one page's width: every group repeats all
	// the rows, and the count has to include each group's pages.
	if wide < 3*narrow {
		t.Errorf("wide grid is %d pages against %d for one group; the column groups were not counted", wide, narrow)
	}
}

func TestWrappedCellsOverflowCountsExactly(t *testing.T) {
	long := strings.Repeat("wrapped cell words ", 25)
	plain, _ := exactCount(t, 2, func(w *Writer) { w.Grid(nil, gridRows(200, 3, ""), Body, GridOptions{}) })
	wrapped, _ := exactCount(t, 2, func(w *Writer) { w.Grid(nil, gridRows(200, 3, long), Body, GridOptions{}) })
	if wrapped < 3*plain {
		t.Errorf("multi-line rows took %d pages against %d single-line; their height was not counted", wrapped, plain)
	}
}

// cancelAfter is a context that reports cancellation from its n-th check
// on, so a test can cancel in the middle of a single Grid call.
type cancelAfter struct {
	context.Context
	n int
}

func (c *cancelAfter) Err() error {
	c.n--
	if c.n < 0 {
		return context.Canceled
	}
	return nil
}

func TestCancellationMidGridWinsOverTheCap(t *testing.T) {
	rows := gridRows(20_000, 3, "")
	// Count the checks a whole render makes, then cancel three quarters of
	// the way through: past the measuring pass, among the body rows.
	count := &cancelAfter{Context: context.Background(), n: 1 << 30}
	New(count, 1).Grid(nil, rows, Body, GridOptions{})
	checks := 1<<30 - count.n
	ctx := &cancelAfter{Context: context.Background(), n: checks * 3 / 4}
	w := New(ctx, 1)
	w.Grid(nil, rows, Body, GridOptions{})
	_, err := w.Bytes()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if errors.Is(err, extraction.ErrDocumentTooLarge) {
		t.Fatalf("err = %v: a cancelled render must not be reported as too large", err)
	}
	// The layout stopped where it was cancelled instead of running on.
	full := New(context.Background(), 1)
	full.Grid(nil, rows, Body, GridOptions{})
	if w.PageCount() >= full.PageCount() {
		t.Errorf("cancelled render laid out %d pages, the whole grid is %d", w.PageCount(), full.PageCount())
	}
	if w.PageCount() <= 1 {
		t.Errorf("cancelled render laid out %d pages; it should have been cancelled past the cap", w.PageCount())
	}
	// Nothing is laid out after the cancellation.
	before := w.PageCount()
	pages(w, 10)
	if w.PageCount() != before {
		t.Errorf("PageCount moved from %d to %d after cancellation", before, w.PageCount())
	}
}

func TestCancellationAfterTheLayoutIsReported(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w := New(ctx, 2)
	pages(w, 5)
	cancel()
	if _, err := w.Bytes(); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestConcurrentRendersPreserveFontData(t *testing.T) {
	sans, mono := bytes.Clone(fonts.Sans), bytes.Clone(fonts.Mono)
	start := make(chan struct{})
	done := make(chan error, 4)
	for range 4 {
		go func() {
			w := New(context.Background(), 10)
			w.Paragraph("hello world", Body)
			w.Paragraph("monospace 123", MonoS)
			<-start
			_, err := w.Bytes()
			done <- err
		}()
	}
	close(start)
	for range 4 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(sans, fonts.Sans) || !bytes.Equal(mono, fonts.Mono) {
		t.Fatal("PDF output modified a shared font")
	}
}
