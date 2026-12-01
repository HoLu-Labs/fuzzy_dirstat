package extraction

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
)

// Thresholds of LooksCommaSeparated.
const (
	// csvMinFields is the fewest fields a record needs to count. Prose has
	// a comma or two in a sentence; a row of data has three fields and more.
	csvMinFields = 3
	// csvMinRecords is the fewest records that must share the field count:
	// more than LooksTabSeparated asks, because commas are common in prose
	// where tabs are not.
	csvMinRecords = 5
)

// LooksCommaSeparated reports whether text is rows of comma-separated
// fields, read with CSV quoting so a comma inside quotes is not a separator:
// within its first 64 KiB, at least five non-blank records hold the same
// number of fields (at least three), and at least four non-blank records in
// five hold that number. A record cut off at the 64 KiB mark is not counted.
//
// Exports published as .txt are tables: BSEE's offshore production files
// are 13 MB of quoted, comma-separated records with a .txt name, and read as
// prose their numbers went to the model window by window.
func LooksCommaSeparated(data []byte) bool {
	if len(data) > DelimitedSniffBytes {
		data = data[:DelimitedSniffBytes]
		if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
			data = data[:i]
		}
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.ReuseRecord = true
	counts := map[int]int{}
	nonBlank := 0
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return false
		}
		if len(rec) == 1 && len(bytes.TrimSpace([]byte(rec[0]))) == 0 {
			continue
		}
		nonBlank++
		counts[len(rec)]++
	}
	best, bestN := 0, 0
	for fields, n := range counts {
		if n > bestN || (n == bestN && fields > best) {
			best, bestN = fields, n
		}
	}
	return best >= csvMinFields && bestN >= csvMinRecords && bestN*tsvShareDen >= nonBlank*tsvShareNum
}
