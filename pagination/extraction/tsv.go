package extraction

import "bytes"

// MIMETSV is tab-separated text. A .tsv upload is TSV by its name; a .txt
// upload is TSV when its lines say so (LooksTabSeparated), which is how the
// row exports of geology packages such as Petra arrive.
const MIMETSV = "text/tab-separated-values"

// Thresholds of LooksTabSeparated.
const (
	// DelimitedSniffBytes is how much of the text is looked at.
	DelimitedSniffBytes = 64 << 10
	// tsvMinTabs is the fewest tabs a line needs to count: three fields. A
	// single tab is how prose indents a line, two are not.
	tsvMinTabs = 2
	// tsvMinLines is the fewest lines that must share the tab count.
	tsvMinLines = 3
	// tsvShareNum/tsvShareDen is the share of non-blank lines that must
	// share it: a title line or a trailing note above or below the rows is
	// tolerated, prose with the odd tab-aligned line is not.
	tsvShareNum, tsvShareDen = 4, 5
)

// LooksTabSeparated reports whether text is rows of tab-separated fields:
// within its first 64 KiB, at least three non-blank lines carry the same
// number of tabs (at least two, so three fields), and at least four
// non-blank lines in five carry that number. A line cut off at the 64 KiB
// mark is not counted.
func LooksTabSeparated(data []byte) bool {
	if len(data) > DelimitedSniffBytes {
		data = data[:DelimitedSniffBytes]
		if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
			data = data[:i]
		}
	}
	counts := map[int]int{}
	nonBlank := 0
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		nonBlank++
		counts[bytes.Count(line, []byte("\t"))]++
	}
	best, bestN := 0, 0
	for tabs, n := range counts {
		if n > bestN || (n == bestN && tabs > best) {
			best, bestN = tabs, n
		}
	}
	return best >= tsvMinTabs && bestN >= tsvMinLines && bestN*tsvShareDen >= nonBlank*tsvShareNum
}
