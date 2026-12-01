package sheetlayout

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

var (
	numberRE = regexp.MustCompile(`^[-+]?(\d{1,3}(,\d{3})+|\d+)?(\.\d+)?([eE][-+]?\d+)?$`)
	// unitRE matches a unit written after a number: a short word of
	// letters, a percent sign or a prime mark, whatever the unit means.
	unitRE = regexp.MustCompile(`^(.*\d)\s*([A-Za-z]{1,6}|%|')$`)
)

// parseNumber reads a number as a spreadsheet shows one: thousands
// separators, a currency sign, accounting parentheses for a negative, and
// a trailing unit ("1,850 ft", "12%", "3.5 kg", "1850'"), which is dropped
// whatever it is.
func parseNumber(text string) (float64, bool) {
	s := strings.TrimSpace(text)
	if s == "" {
		return 0, false
	}
	neg := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		neg, s = true, strings.TrimSpace(s[1:len(s)-1])
	}
	s = strings.TrimPrefix(s, "$")
	if m := unitRE.FindStringSubmatch(s); m != nil {
		s = strings.TrimSpace(m[1])
	}
	if s == "" || s == "-" || s == "+" || s == "." || !numberRE.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	if neg {
		f = -f
	}
	return f, true
}

func parseBoolean(text string) (any, bool) {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "true", "yes", "y", "x", "1", "t":
		return true, true
	case "false", "no", "n", "0", "f":
		return false, true
	}
	return nil, false
}

// Excel day numbers: 1900-01-01 is day 1 with the leap-year bug, so day 60
// does not exist and the epoch that makes every later day right is
// 1899-12-30. Only days from 1910 to 2099 are read as dates: below that a
// bare number in a date column is far likelier a year (1990) than a day in
// 1905, and is left unread rather than turned into the wrong date.
var excelEpoch = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)

const (
	minExcelDay = 3_654  // 1910-01-01
	maxExcelDay = 73_050 // 2099-12-31
)

var monthByName = map[string]time.Month{
	"jan": 1, "january": 1, "feb": 2, "february": 2, "mar": 3, "march": 3, "apr": 4, "april": 4,
	"may": 5, "jun": 6, "june": 6, "jul": 7, "july": 7, "aug": 8, "august": 8, "sep": 9, "sept": 9,
	"september": 9, "oct": 10, "october": 10, "nov": 11, "november": 11, "dec": 12, "december": 12,
}

var (
	isoDateRE   = regexp.MustCompile(`^(\d{4})-(\d{1,2})-(\d{1,2})(?:[T ].*)?$`)
	slashDateRE = regexp.MustCompile(`^(\d{1,2})[/.-](\d{1,2})[/.-](\d{2}|\d{4})(?:\s+\d{1,2}:\d{2}(?::\d{2})?(?:\s*[AaPp][Mm])?)?$`)
	compactRE   = regexp.MustCompile(`^(19|20)\d{6}$`)
	dayMonRE    = regexp.MustCompile(`^(\d{1,2})[- ]([A-Za-z]{3,9})[- ,]+(\d{2}|\d{4})$`)
	monDayRE    = regexp.MustCompile(`^([A-Za-z]{3,9})\.? (\d{1,2}),? (\d{4})$`)
	yearMonthRE = regexp.MustCompile(`^(\d{4})[-/](\d{1,2})$`)
)

// parseDate reads a calendar date as spreadsheets show them. serials says
// whether a bare number is an Excel day number: true where the column is
// known to hold dates, false where a classifier only asks whether a cell
// looks like one (a quantity of 5,000 is not a day in 1913).
func parseDate(text string, serials bool) (time.Time, bool) {
	s := strings.TrimSpace(text)
	if s == "" {
		return time.Time{}, false
	}
	if m := isoDateRE.FindStringSubmatch(s); m != nil {
		return makeDate(atoi(m[1]), atoi(m[2]), atoi(m[3]))
	}
	if m := slashDateRE.FindStringSubmatch(s); m != nil {
		return makeDate(fullYear(m[3]), atoi(m[1]), atoi(m[2]))
	}
	if compactRE.MatchString(s) {
		return makeDate(atoi(s[:4]), atoi(s[4:6]), atoi(s[6:8]))
	}
	if m := dayMonRE.FindStringSubmatch(s); m != nil {
		if mon, ok := monthByName[strings.ToLower(m[2])]; ok {
			return makeDate(fullYear(m[3]), int(mon), atoi(m[1]))
		}
	}
	if m := monDayRE.FindStringSubmatch(s); m != nil {
		if mon, ok := monthByName[strings.ToLower(m[1])]; ok {
			return makeDate(atoi(m[3]), int(mon), atoi(m[2]))
		}
	}
	if serials {
		if f, ok := parseNumber(s); ok && f == math.Trunc(f) && f >= minExcelDay && f <= maxExcelDay && !strings.Contains(s, ",") {
			return excelEpoch.AddDate(0, 0, int(f)), true
		}
	}
	return time.Time{}, false
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// fullYear reads a two-digit year the way spreadsheets of dated records
// mean it: 30-99 are the 1900s, 00-29 the 2000s.
func fullYear(s string) int {
	y := atoi(s)
	if len(s) == 2 {
		if y >= 30 {
			return 1900 + y
		}
		return 2000 + y
	}
	return y
}

func makeDate(y, m, d int) (time.Time, bool) {
	if y < 1800 || y > 2200 || m < 1 || m > 12 || d < 1 || d > 31 {
		return time.Time{}, false
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if t.Day() != d { // 31 February
		return time.Time{}, false
	}
	return t, true
}

// ── What a cell is, for the classifier ─────────────────────────────────────

type cellType int

const (
	cellText cellType = iota
	cellNumber
	cellDate
)

// typeOf says whether a cell reads as a number, a date or text. A date
// needs a date's shape: a bare number is a number here even if a date
// column would read it as an Excel day.
func typeOf(text string) cellType {
	s := strings.TrimSpace(text)
	if _, ok := parseDate(s, false); ok && !compactRE.MatchString(s) {
		return cellDate
	}
	if _, ok := parseNumber(s); ok {
		return cellNumber
	}
	return cellText
}

// numericShareCells bounds the cells NumericShare reads: a share is settled
// long before a hundred thousand cells, and a sheet can hold millions.
const numericShareCells = 20000

// NumericShare is the share of a sheet's non-blank cells, its first
// twenty thousand, that read as a number or a date: what tells a sheet of
// figures the rules could not lay out as a table from a sheet of words.
// 0 for a sheet with no cells.
func NumericShare(sh extraction.Sheet) float64 {
	cells, figures := 0, 0
	for _, c := range sh.Cells {
		if strings.TrimSpace(c.Text) == "" {
			continue
		}
		cells++
		if typeOf(c.Text) != cellText {
			figures++
		}
		if cells == numericShareCells {
			break
		}
	}
	if cells == 0 {
		return 0
	}
	return float64(figures) / float64(cells)
}

// maxLabelRunes bounds a header label; a longer cell is a sentence.
const maxLabelRunes = 64

// isLabel reports whether a cell could be a column header: short text with
// a letter in it that is neither a number nor a date, and not a form's
// "Label:" prompt.
func isLabel(text string) bool {
	s := strings.TrimSpace(text)
	if s == "" || utf8.RuneCountInString(s) > maxLabelRunes || strings.HasSuffix(s, ":") {
		return false
	}
	if typeOf(s) != cellText {
		return false
	}
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// isPeriod reports whether a header cell names a period: a year, a month
// with or without its year ("Jan-20", "January 2020", "2020-01"), or a
// date. A row of them heads a time series, one column per period.
func isPeriod(text string) bool {
	s := strings.TrimSpace(text)
	if s == "" {
		return false
	}
	if yyyymmRE.MatchString(s) {
		return true
	}
	if _, ok := quarterStart(s); ok {
		return true
	}
	if y, err := strconv.Atoi(s); err == nil {
		return y >= 1900 && y <= 2100
	}
	if _, ok := parseDate(s, false); ok {
		return true
	}
	if m := yearMonthRE.FindStringSubmatch(s); m != nil {
		return atoi(m[2]) >= 1 && atoi(m[2]) <= 12
	}
	lower := strings.ToLower(s)
	for _, sep := range []string{"-", " ", "/", "'"} {
		if i := strings.Index(lower, sep); i > 0 {
			if _, ok := monthByName[strings.TrimSuffix(lower[:i], ".")]; ok {
				rest := strings.TrimSpace(strings.Trim(lower[i:], "-/' "))
				if _, err := strconv.Atoi(rest); err == nil && (len(rest) == 2 || len(rest) == 4) {
					return true
				}
			}
		}
	}
	_, ok := monthByName[strings.TrimSuffix(lower, ".")]
	return ok
}
