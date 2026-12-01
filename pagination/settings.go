// Package pagination counts the logical pages produced by FDS document ingest.
package pagination

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/sheetlayout"
)

// ReferenceVersion identifies the FDS layout this release was verified against.
const ReferenceVersion = "5.0.0-dev.9"

type ExtractionSettings struct {
	RenderDPI                   int `json:"render_dpi"`
	MaxPageLengthInches         int `json:"max_page_length_inches"`
	MaxRenderedPages            int `json:"max_rendered_pages"`
	MaxSpreadsheetCells         int `json:"max_spreadsheet_cells"`
	MaxRenderedSpreadsheetCells int `json:"max_rendered_spreadsheet_cells"`
}

type GraphSettings struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"tabular_mode"`
	Policy  string `json:"tabular_series_policy"`
	MinRows int    `json:"tabular_min_rows"`
}

// Settings reads the page-related subset of the GET /v1/settings response.
type Settings struct {
	Ingest struct {
		Extraction ExtractionSettings `json:"extraction"`
	} `json:"ingest"`
	PostProcessing struct {
		GraphDB GraphSettings `json:"graphdb"`
	} `json:"post_processing"`
	PDFMaxPages int `json:"-"`
}

func Defaults() Settings {
	var s Settings
	s.Ingest.Extraction = ExtractionSettings{
		RenderDPI:                   200,
		MaxPageLengthInches:         20,
		MaxRenderedPages:            extraction.DefaultMaxRenderedPages,
		MaxSpreadsheetCells:         extraction.DefaultMaxSpreadsheetCells,
		MaxRenderedSpreadsheetCells: extraction.DefaultMaxRenderedSpreadsheetCells,
	}
	s.PostProcessing.GraphDB = GraphSettings{Mode: "on", Policy: "series", MinRows: 5}
	s.PDFMaxPages = extraction.DefaultMaxPages
	return s
}

func LoadSettings(path string) (Settings, error) {
	s := Defaults()
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return s, err
		}
		var shape map[string]json.RawMessage
		if err = json.Unmarshal(data, &shape); err != nil {
			return s, err
		}
		if shape["ingest"] == nil && shape["post_processing"] == nil {
			return s, fmt.Errorf("expected an FDS settings object with ingest or post_processing")
		}
		if err = json.Unmarshal(data, &s); err != nil {
			return s, err
		}
	}
	if v := os.Getenv("FUZZYDS_PDF_MAX_PAGES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return s, fmt.Errorf("FUZZYDS_PDF_MAX_PAGES must be a positive integer")
		}
		s.PDFMaxPages = n
	}
	return s, s.Validate()
}

func (s Settings) Validate() error {
	x := s.Ingest.Extraction
	for _, b := range []struct {
		name          string
		value, lo, hi int
	}{
		{"render_dpi", x.RenderDPI, 72, 600},
		{"max_rendered_pages", x.MaxRenderedPages, 1, extraction.MaxRenderedPagesCeiling},
		{"max_spreadsheet_cells", x.MaxSpreadsheetCells, 1, extraction.MaxSpreadsheetCellsCeiling},
		{"max_rendered_spreadsheet_cells", x.MaxRenderedSpreadsheetCells, 1, extraction.MaxSpreadsheetCellsCeiling},
		{"tabular_min_rows", s.PostProcessing.GraphDB.MinRows, 1, 100000},
	} {
		if b.value < b.lo || b.value > b.hi {
			return fmt.Errorf("%s must be in [%d, %d]", b.name, b.lo, b.hi)
		}
	}
	if v := x.MaxPageLengthInches; v != 0 && (v < 4 || v > 200) {
		return fmt.Errorf("max_page_length_inches must be zero or in [4, 200]")
	}
	g := s.PostProcessing.GraphDB
	if g.Mode != "on" && g.Mode != "off" {
		return fmt.Errorf("invalid tabular_mode %q", g.Mode)
	}
	if g.Policy != "series" && g.Policy != "llm" && g.Policy != "skip" {
		return fmt.Errorf("invalid tabular_series_policy %q", g.Policy)
	}
	if s.PDFMaxPages < 1 {
		return fmt.Errorf("PDF page limit must be positive")
	}
	return nil
}

func SeriesHeads(enabled bool, minRows int) func(extraction.Sheet) bool {
	if !enabled {
		return nil
	}
	return func(sh extraction.Sheet) bool { return sheetlayout.HeadOnly(sh, minRows) }
}

func (s Settings) options() extraction.Options {
	x := s.Ingest.Extraction
	g := s.PostProcessing.GraphDB
	return extraction.Options{
		RenderDPI:                   x.RenderDPI,
		MaxPageLengthInches:         x.MaxPageLengthInches,
		MaxRenderedPages:            x.MaxRenderedPages,
		MaxSpreadsheetCells:         x.MaxSpreadsheetCells,
		MaxRenderedSpreadsheetCells: x.MaxRenderedSpreadsheetCells,
		HeadOnly:                    SeriesHeads(g.Enabled && g.Mode == "on" && g.Policy == "series", g.MinRows),
	}
}
