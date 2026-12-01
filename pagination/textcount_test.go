package pagination

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/detect"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/render/text"
)

func TestCountTextMatchesRenderedPDF(t *testing.T) {
	ctx := context.Background()
	for _, config := range []struct{ inches, cap int }{{20, 100}, {9, 100}, {0, 1}} {
		s := Defaults()
		s.Ingest.Extraction.MaxRenderedPages = config.cap
		s.Ingest.Extraction.MaxPageLengthInches = config.inches
		c, err := NewCounter(s)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		for _, tc := range []struct{ name, body string }{
			{"memo.txt", strings.Repeat("Measured words with spaces\tand tabs.\r\n", 240)},
			{"wide.md", strings.Repeat("語", 2100)},
			{"blank.txt", " \n\n"},
			{"report.html", strings.Repeat("<p>Größenmaß &amp; 日本語</p>", 160)},
		} {
			data := []byte(tc.body)
			doc := extraction.Document{Data: data, Filename: tc.name, MIME: detect.Detect(data, tc.name), Options: s.options()}
			pdf, _, wantErr := text.New().RenderPDF(ctx, doc)
			want := 0
			if wantErr == nil {
				actual, err := c.Count(ctx, "display.pdf", pdf)
				want, wantErr = actual.Pages, err
			}
			got, err := c.Count(ctx, tc.name, data)
			if got.Pages != want || fmt.Sprint(err) != fmt.Sprint(wantErr) {
				t.Errorf("%s %+v: count (%d, %v), full render (%d, %v)", tc.name, config, got.Pages, err, want, wantErr)
			}
		}
	}
}

func TestSupplementaryHTMLUsesFullRenderer(t *testing.T) {
	doc := extraction.Document{Data: []byte("<div>&#x1f600;</div>"), MIME: "text/html", Options: Defaults().options()}
	if _, handled, err := text.New().CountPages(context.Background(), doc); handled || err != nil {
		t.Fatalf("supplementary character handled by layout-only path: %t, %v", handled, err)
	}
}
