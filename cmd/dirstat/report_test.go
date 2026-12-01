package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/HoLu-Labs/fuzzy_dirstat/internal/scan"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination"
)

func TestHTMLReportSharing(t *testing.T) {
	sum := &scan.Summary{Root: "/private/customer", Documents: 1, UnknownPages: 1,
		Dirs:   []scan.DirStats{{Name: "Records", Children: []*scan.DirStats{{Name: "<archive>"}}}},
		Types:  []scan.TypeStats{{Label: "Other (<tag>)", Files: 1, UnknownPages: 1}},
		Errors: []scan.FileError{{Path: "/private/customer/secret", Err: "<bad markup>"}, {Path: "/private/unreadable", Err: "permission denied"}},
	}
	settings := pagination.Defaults()
	settings.PDFMaxPages = 23
	settings.Ingest.Extraction.MaxPageLengthInches = 0
	for _, verbose := range []bool{false, true} {
		var b bytes.Buffer
		if err := renderHTML(&b, sum, settings, verbose, false, time.Unix(0, 0).UTC()); err != nil {
			t.Fatal(err)
		}
		s := b.String()
		for _, part := range []string{"<details class=\"folder\"><summary", "&lt;archive&gt;", "<dt>Counted pages</dt>", "Other (&lt;tag&gt;)", "1970-01-01T00:00:00Z", "max_page_length_inches&#34;: 0", "PDF page limit: 23", "listing entries: 1", pagination.ReferenceVersion} {
			if !strings.Contains(s, part) {
				t.Errorf("missing %q", part)
			}
		}
		if strings.Contains(s, "/private/") != verbose || strings.Contains(s, "&lt;bad markup&gt;") != verbose || strings.Contains(s, "<bad markup>") {
			t.Fatalf("incorrect path disclosure or escaping with verbose=%v", verbose)
		}
	}
}
