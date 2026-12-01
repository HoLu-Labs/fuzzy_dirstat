package pagination

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsExport(t *testing.T) {
	t.Setenv("FUZZYDS_PDF_MAX_PAGES", "17")
	path := filepath.Join(t.TempDir(), "settings.json")
	data := `{"ingest":{"extraction":{"max_page_length_inches":0,"max_rendered_spreadsheet_cells":20,"ocr_page_concurrency":5}},"post_processing":{"graphdb":{"enabled":true}}}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	opts := s.options()
	if opts.MaxPageLengthInches != 0 || opts.MaxRenderedSpreadsheetCells != 20 || opts.RenderDPI != 200 || s.PDFMaxPages != 17 || opts.HeadOnly == nil {
		t.Fatalf("unexpected settings: %+v", s)
	}
	for _, invalid := range []string{`{}`, `{"ingest":{"extraction":{"max_rendered_pages":0}}}`, `{"post_processing":{"graphdb":{"tabular_mode":"auto"}}}`} {
		if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSettings(path); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
	t.Setenv("FUZZYDS_PDF_MAX_PAGES", "abc")
	if _, err := LoadSettings(""); err == nil {
		t.Fatal("accepted invalid PDF page limit")
	}
}

func TestWorkbookLayoutThresholds(t *testing.T) {
	var b strings.Builder
	b.WriteString("Name,Month,Volume\n")
	for i := 0; i < 1499; i++ {
		fmt.Fprintf(&b, "station%d,%04d-%02d,%d\n", i/24, 2024+i%24/12, 1+i%12, 100+i%30)
	}
	data := []byte(b.String())
	for _, tc := range []struct {
		name     string
		cells    int
		series   bool
		want     int
		rejected bool
	}{
		{"text pages", 4500, false, 8, false},
		{"cell cap summarizes first 1000", 3000, false, 5, false},
		{"summary still over cap", 2999, false, 0, true},
		{"series stored separately", 4500, true, 5, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Defaults()
			s.Ingest.Extraction.MaxRenderedSpreadsheetCells = 1
			s.Ingest.Extraction.MaxSpreadsheetCells = tc.cells
			s.PostProcessing.GraphDB.Enabled = tc.series
			counter, err := NewCounter(s)
			if err != nil {
				t.Fatal(err)
			}
			defer counter.Close()
			res, err := counter.Count(context.Background(), "series.txt", data)
			if (err != nil) != tc.rejected || res.Pages != tc.want || res.MIME != "text/csv" {
				t.Fatalf("result %+v, error %v", res, err)
			}
		})
	}
}
