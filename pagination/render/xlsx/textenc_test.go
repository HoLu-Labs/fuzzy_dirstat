package xlsx

import (
	"strings"
	"testing"
)

func TestDecodeText(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"valid UTF-8 is returned as it is", "Pe\xC3\xB1a,Z\xC3\xBCrich", "Peña,Zürich"},
		{"a byte-order mark is dropped", "\xEF\xBB\xBFUWI,WELL", "UWI,WELL"},
		{"invalid UTF-8 is read as Windows-1252", "Pe\xF1a,Z\xFCrich,\x80 5", "Peña,Zürich,€ 5"},
		{"a Windows-1252 byte with no character is replaced", "a\x81b", "a�b"},
		{"a marked file keeps its UTF-8 and loses only its invalid bytes", "\xEF\xBB\xBFPe\xC3\xB1a\xFF", "Peña�"},
		{"empty", "", ""},
		{"only a byte-order mark", "\xEF\xBB\xBF", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := string(decodeText([]byte(c.in))); got != c.want {
				t.Errorf("decodeText(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestCSVDelimiter(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want rune
	}{
		{"commas", "a,b,c\n1,2,3\n4,5,6\n", ','},
		{"semicolons", "a;b;c\n1;2;3\n4;5;6\n", ';'},
		{"semicolons with decimal commas in the data lines", "name;height;weight\nPeña;1,80;75,5\nSmith;1,75;70,0\n", ';'},
		{"commas with a semicolon in some quoted values", "id,note,n\n1,\"a; b\",2\n2,plain,3\n3,\"c; d; e\",4\n", ','},
		{"commas with the same number of semicolons on every line", "id,note; text,n\n1,\"a; b\",2\n2,\"c; d\",3\n", ','},
		{"two lines are too few to leave the comma", "a;b\n1;2\n", ','},
		{"blank lines are not counted", "a;b\n\n1;2\n\n3;4\n\n", ';'},
		{"lines of whitespace are not counted", "a;b\n \t\n1;2\n3;4\n", ';'},
		{"no delimiter at all", "a\nb\nc\n", ','},
		{"a ragged semicolon file stays on the comma", "a;b;c\n1;2\n3;4;5\n", ','},
		{"CRLF line ends", "a;b\r\n1;2\r\n3;4\r\n", ';'},
		{"no line end after the last line", "a;b\n1;2\n3;4", ';'},
		{"empty", "", ','},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := csvDelimiter([]byte(c.in)); got != c.want {
				t.Errorf("csvDelimiter(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}

	// Only the first 64 KiB are read, and a line cut off at that mark is
	// not counted: 64 KiB is not a multiple of six, so the window ends in
	// a partial "a;b;c", which counted would break the evenness; and the
	// ragged tail past the window is never seen.
	long := strings.Repeat("a;b;c\n", 20_000) + "x\ny\n"
	if got := csvDelimiter([]byte(long)); got != ';' {
		t.Errorf("a long semicolon file reads as %q, want ';'", got)
	}
}
