package sheetlayout

import (
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

// Thresholds of inference.
const (
	// inferSampleRows bounds the rows statistics are gathered over.
	inferSampleRows = 5000
	// minInferenceShare of a column's values must be of a kind for the column
	// to be that kind.
	minInferenceShare = 0.9
	// minRecurringShare of a text column's distinct values must appear in
	// at least two periods for the column to be a key that recurs.
	minRecurringShare = 0.5
	// maxDistinctTracked bounds the distinct values kept per column.
	maxDistinctTracked = 20000
)

// columnStats are what inference knows about one header position.
type columnStats struct {
	values, numbers, integers, dates, periods, ambiguous int
	// zeroLed counts numbers written with a leading zero ("000123"): an
	// identifier kept as text, never a quantity.
	zeroLed int
	// width is the digit count every integer value shares (no separators,
	// no sign), or -1 once two values differ: a column of 14-digit or
	// 10-digit numbers is an identifier, not a quantity.
	width int
	// distinct holds each text value's distinct periods (bounded).
	distinct map[string]map[string]bool
	overflow bool
}

func (c *columnStats) share(n int) float64 {
	if c.values == 0 {
		return 0
	}
	return float64(n) / float64(c.values)
}

func (c *columnStats) isNumeric() bool {
	return c.values > 0 && c.zeroLed == 0 && c.share(c.numbers) >= minInferenceShare
}
func (c *columnStats) isDate() bool   { return c.values > 0 && c.share(c.dates) >= minInferenceShare }
func (c *columnStats) isPeriod() bool { return c.values > 0 && c.share(c.periods) >= minInferenceShare }
func (c *columnStats) isText() bool   { return c.values > 0 && !c.isNumeric() && !c.isDate() }

// minIdentifierWidth is the fewest digits a column of same-width integers
// needs to be read as identifiers rather than quantities.
const minIdentifierWidth = 6

// looksLikeIdentifier reports whether a numeric column is a code rather
// than a quantity: every value an integer of one width of at least
// minIdentifierWidth digits.
func (c *columnStats) looksLikeIdentifier() bool {
	return c.values > 0 && c.numbers == c.values && c.integers == c.numbers && c.width >= minIdentifierWidth
}

// recurs reports whether the column's distinct values mostly appear in two
// or more periods.
func (c *columnStats) recurs() bool {
	if len(c.distinct) == 0 || c.overflow {
		return false
	}
	n := 0
	for _, periods := range c.distinct {
		if len(periods) >= 2 {
			n++
		}
	}
	return float64(n) >= minRecurringShare*float64(len(c.distinct))
}

func digitWidth(v string) int {
	if v == "" {
		return -1
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return -1
		}
	}
	return len(v)
}

func cellAt(r Row, col int) string {
	for _, c := range r.Cells {
		if c.Col == col {
			return c.Text
		}
		if c.Col > col {
			break
		}
	}
	return ""
}

func namesRecur(st []columnStats, period int) bool {
	most := 0
	for i := range st {
		s := &st[i]
		if i != period && s.values > 0 && (s.isText() || s.looksLikeIdentifier()) && len(s.distinct) > most {
			most = len(s.distinct)
		}
	}
	for i := range st {
		s := &st[i]
		if i != period && s.values > 0 && (s.isText() || s.looksLikeIdentifier()) && len(s.distinct) == most && s.recurs() {
			return true
		}
	}
	return false
}

// gather reads the table's first rows into per-column statistics. period
// is the header position whose value groups a text value's periods, or -1.
func gather(t Table, period int) []columnStats {
	st := make([]columnStats, len(t.Layout.Names))
	for i := range st {
		st[i].distinct = map[string]map[string]bool{}

	}
	rows := t.Rows
	if len(rows) > inferSampleRows {
		rows = rows[:inferSampleRows]
	}
	for _, r := range rows {
		p := ""
		if period >= 0 {
			p = strings.TrimSpace(cellAt(r, t.Layout.Cols[period]))
		}
		for _, c := range r.Cells {
			pos := t.Layout.Position(c.Col)
			if pos < 0 {
				continue
			}
			v := strings.TrimSpace(c.Text)
			if v == "" {
				continue
			}
			s := &st[pos]
			s.values++
			if f, ok := ParseNumber(v); ok {
				s.numbers++
				if f == float64(int64(f)) && !strings.ContainsAny(v, ".") {
					s.integers++
				}
				if len(v) > 1 && v[0] == '0' && v[1] != '.' {
					s.zeroLed++
				}
				switch w := digitWidth(v); {
				case w < 0, s.width == -1:
					s.width = -1
				case s.width == 0:
					s.width = w
				case s.width != w:
					s.width = -1
				}
			}
			if _, ok := ParseDate(v, false); ok {
				s.dates++
			}
			if _, ok := ParsePeriod(v); ok {
				s.periods++
				if AmbiguousPeriod(v) {
					s.ambiguous++
				}
			}
			if len(s.distinct) < maxDistinctTracked {
				set := s.distinct[v]
				if set == nil {
					set = map[string]bool{}
					s.distinct[v] = set
				}
				if p != "" {
					set[p] = true
				}
			} else if _, seen := s.distinct[v]; !seen {
				s.overflow = true
			}

		}
	}
	return st
}

// HeadOnly identifies series that FDS can map without a schema or model call.
func HeadOnly(sheet extraction.Sheet, minRows int) bool {
	c := Classify(sheet, minRows)
	if c.Kind != KindSeries || c.Layout == nil || len(c.DataRows) == 0 {
		return false
	}
	t := Table{Layout: *c.Layout, Rows: c.DataRows}
	header := t.Layout.Names
	stats := gather(t, -1)
	periods := 0
	for _, h := range header {
		if IsPeriod(h) {
			periods++
		}
	}
	if periods > 0 && periods*5 >= len(header)*3 {
		for i, s := range stats {
			if !IsPeriod(header[i]) && (s.isText() || s.isNumeric()) {
				return true
			}
		}
		return false
	}
	var named, plain []int
	for i, s := range stats {
		if !s.isPeriod() || NotPeriodHeader(header[i]) {
			continue
		}
		if PeriodHeader(header[i]) {
			named = append(named, i)
		} else if s.ambiguous == 0 {
			plain = append(plain, i)
		}
	}
	candidates := append(named, plain...)
	if len(candidates) == 0 {
		return false
	}
	period := candidates[0]
	for k, candidate := range candidates {
		columns := gather(t, candidate)
		if k == 0 {
			stats = columns
		}
		if namesRecur(columns, candidate) {
			period = candidate
			stats = columns
			break
		}
	}
	measure, key := false, t.Layout.Blocks
	for i, s := range stats {
		if i == period || s.values == 0 {
			continue
		}
		if s.isNumeric() && !(s.looksLikeIdentifier() && s.recurs()) {
			measure = true
		} else if (s.isText() || s.isNumeric()) && s.recurs() {
			key = true
		}
	}
	return measure && key
}
