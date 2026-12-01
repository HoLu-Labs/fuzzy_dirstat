package xlsx

// How delimited text arrives. A CSV or TSV is bytes with no declared
// encoding and, for CSV, no declared delimiter. Both are settled here,
// once over the whole input, before a reader parses anything.

import (
	"bytes"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// utf8BOM is the UTF-8 byte-order mark: Excel's "CSV UTF-8" save begins
// with it, and some editors keep it.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// decodeText returns data as UTF-8 text with no leading byte-order mark.
// Valid UTF-8 is returned as it is. Anything else is read as Windows-1252,
// the code page of Excel's plain "CSV" save and of most legacy exports, in
// which every byte decodes: "Pe\xF1a" reads "Peña", where reading the bytes
// as UTF-8 leaves "Pe�a". A file whose byte-order mark declares UTF-8
// is held to it: a stray invalid byte in such a file is replaced by U+FFFD
// rather than the whole file being re-read as Windows-1252, which would
// turn every multibyte character into two or three wrong ones. That
// replacement is the last resort, and is also what a Windows-1252 decode
// error would fall back to, though Windows-1252 has no unreadable byte.
func decodeText(data []byte) []byte {
	marked := bytes.HasPrefix(data, utf8BOM)
	data = bytes.TrimPrefix(data, utf8BOM)
	if utf8.Valid(data) {
		return data
	}
	if !marked {
		if out, err := charmap.Windows1252.NewDecoder().Bytes(data); err == nil {
			return out
		}
	}
	return bytes.ToValidUTF8(data, []byte("�"))
}

// Thresholds of csvDelimiter.
const (
	// csvSniffBytes is how much of a CSV is looked at.
	csvSniffBytes = 64 << 10
	// csvSniffMinLines is the fewest non-blank lines the semicolon needs.
	csvSniffMinLines = 3
)

// csvDelimiter chooses the comma or the semicolon for a CSV. Excel on a
// locale whose decimal mark is the comma (most of Europe) saves "CSV" with
// semicolons between the fields, and read on the comma such a file is one
// column per line.
//
// The rule, over the non-blank lines of the first 64 KiB (a line cut off
// at that mark is not counted): the semicolon when there are at least
// three lines, every line holds the same number of semicolons (at least
// one, so two fields), and the lines do not also all hold the same number
// of commas (at least one); otherwise the comma, encoding/csv's default.
// Bytes are counted as they lie, quoting ignored: a quoted value that
// holds the other delimiter usually shifts the count on its line alone and
// so breaks that delimiter's evenness, and a file even on both is left on
// the comma, since a comma-separated file whose every line holds the same
// number of semicolons (a notes column of "a; b") is far likelier than a
// semicolon-separated file whose every line holds the same number of
// commas. A ragged semicolon file, or one whose first lines disagree, reads
// on the comma: the rule only moves a file off the default when the file
// is plainly semicolon-separated.
func csvDelimiter(data []byte) rune {
	if len(data) > csvSniffBytes {
		data = data[:csvSniffBytes]
		if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
			data = data[:i]
		}
	}
	var lines [][]byte
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) > 0 {
			lines = append(lines, line)
		}
	}
	if len(lines) < csvSniffMinLines {
		return ','
	}
	if n, even := sharedCount(lines, ';'); even && n >= 1 {
		if m, even := sharedCount(lines, ','); !even || m == 0 {
			return ';'
		}
	}
	return ','
}

// sharedCount is the number of sep bytes every one of lines holds, and
// whether they all hold the same number.
func sharedCount(lines [][]byte, sep byte) (int, bool) {
	n := bytes.Count(lines[0], []byte{sep})
	for _, line := range lines[1:] {
		if bytes.Count(line, []byte{sep}) != n {
			return 0, false
		}
	}
	return n, true
}
