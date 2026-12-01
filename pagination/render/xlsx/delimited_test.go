package xlsx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

// Force text layout so we can compare the emitted page contents as well as counts.
func TestLayoutDelimitedMatchesWorkbook(t *testing.T) {
	for _, fixture := range []struct {
		name, mime string
		data       []byte
	}{
		{"quoted", MIMECSV, []byte("a;b;c\r\n1;2;3\r\n4;\"wrapped\nrow\";5\n6;7;8")},
		{"tab", MIMETSV, []byte("one\ttwo\r\n\nthree\t\"quoted\"\r\nfour\tfive\r")},
		{"windows-1252", MIMECSV, append([]byte(strings.Repeat("valid UTF-8 first,é\n", 4000)), []byte("last,Pe\xf1a")...)},
		{"marked-utf8", MIMECSV, append(bytes.Clone(utf8BOM), []byte("a,b\nc,é\nd,\xfe\xff\xffword\n")...)},
		{"invalid-at-chunk-edge", MIMETSV, append(bytes.Clone(utf8BOM), []byte("x\t"+strings.Repeat("a", 4093)+"\xff\xfe\xff\nq\tz")...)},
		{"summary", MIMECSV, []byte(strings.Repeat("one,two,three\n", 2200))},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			opts := extraction.Options{MaxRenderedSpreadsheetCells: 1, MaxSpreadsheetCells: 4000}
			d := extraction.Document{Data: fixture.data, MIME: fixture.mime, Options: opts}
			_, want, _, _, wantErr := New().LayoutWorkbook(context.Background(), d)
			_, got, err := LayoutDelimited(context.Background(), bytes.NewReader(d.Data), int64(len(d.Data)), d.MIME, opts)
			if want == nil || !reflect.DeepEqual(want, got) || fmt.Sprint(err) != fmt.Sprint(wantErr) {
				t.Fatalf("streamed layout differs from ingest: errors %v / %v", err, wantErr)
			}
		})
	}
}

func TestLayoutDelimitedRejectsIncompleteRead(t *testing.T) {
	data := []byte("a,b,c\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		want error
	}{{ctx, context.Canceled}, {context.Background(), io.ErrUnexpectedEOF}} {
		_, _, err := LayoutDelimited(tc.ctx, bytes.NewReader(data), int64(len(data)+8192), MIMECSV, extraction.Options{})
		if !errors.Is(err, tc.want) {
			t.Fatalf("read error %v, want %v", err, tc.want)
		}
	}
}
