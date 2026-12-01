package sheetlayout

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Periods, as series tables read them. A period is a point on a calendar a
// measurement belongs to: a month ("2024-01", "202401", "Jan-24", "January
// 2024"), a year ("2024") or a date. Every form reads as a date, the first
// day of the month or year, so a series table stores one typed column
// whatever the source wrote.

// yyyymmRE is a month written as six digits, 1900-2099 and 01-12.
var yyyymmRE = regexp.MustCompile(`^(19|20)\d{2}(0[1-9]|1[0-2])$`)

// quarterRE is a quarter written with its year: "2024 Q1", "2024-Q1",
// "2024Q1", "Q1 2024", "Q1-2024". A quarter is its first month.
var quarterRE = regexp.MustCompile(`(?i)^(?:(\d{4})\s*[-/ ]?\s*q([1-4])|q([1-4])\s*[-/ ]?\s*(\d{4}))$`)

// quarterStart reads a quarter as the first day of its first month.
func quarterStart(s string) (time.Time, bool) {
	m := quarterRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return time.Time{}, false
	}
	year, q := m[1], m[2]
	if year == "" {
		year, q = m[4], m[3]
	}
	return makeDate(atoi(year), (atoi(q)-1)*3+1, 1)
}

// ParseDate reads a calendar date as spreadsheets show them; serials says
// whether a bare number is an Excel day number. The exported form of the
// classifier's own parser, for the series importer.
func ParseDate(text string, serials bool) (time.Time, bool) {
	return parseDate(text, serials)
}

// ParseNumber reads a number as spreadsheets show them: thousands
// separators, a currency sign, parentheses for a negative, a unit suffix.
func ParseNumber(text string) (float64, bool) {
	return parseNumber(text)
}

// ParsePeriod reads a period as a date: the first day of a month or year,
// or the date itself.
func ParsePeriod(text string) (time.Time, bool) {
	s := strings.TrimSpace(text)
	if s == "" {
		return time.Time{}, false
	}
	if yyyymmRE.MatchString(s) {
		return makeDate(atoi(s[:4]), atoi(s[4:6]), 1)
	}
	if t, ok := quarterStart(s); ok {
		return t, true
	}
	if m := yearMonthRE.FindStringSubmatch(s); m != nil {
		return makeDate(atoi(m[1]), atoi(m[2]), 1)
	}
	if y, err := strconv.Atoi(s); err == nil {
		if y >= 1900 && y <= 2100 {
			return makeDate(y, 1, 1)
		}
		return time.Time{}, false
	}
	if t, ok := parseDate(s, false); ok {
		return t, true
	}
	lower := strings.ToLower(s)
	for _, sep := range []string{"-", " ", "/", "'"} {
		i := strings.Index(lower, sep)
		if i <= 0 {
			continue
		}
		mon, ok := monthByName[strings.TrimSuffix(lower[:i], ".")]
		if !ok {
			continue
		}
		rest := strings.TrimSpace(strings.Trim(lower[i:], "-/' "))
		if _, err := strconv.Atoi(rest); err == nil && (len(rest) == 2 || len(rest) == 4) {
			return makeDate(fullYear(rest), int(mon), 1)
		}
	}
	return time.Time{}, false
}

// IsPeriod reports whether a cell names a period (see isPeriod).
func IsPeriod(text string) bool {
	return isPeriod(text)
}

// AmbiguousPeriod reports whether a value reads as a period only because
// of its digits: a bare year ("1995") or a month written as six digits
// ("202401"). Each is also a plain number (a depth, a six-digit record
// number), so a column of them is a period only when its header says so;
// see PeriodHeader.
func AmbiguousPeriod(text string) bool {
	s := strings.TrimSpace(text)
	if yyyymmRE.MatchString(s) {
		return true
	}
	_, err := strconv.Atoi(s)
	return err == nil
}

// periodWords are what a header of periods tends to be called.
var periodWords = []string{"month", "period", "date", "yyyymm", "year", "yr", "mo", "time", "day", "week", "quarter", "as of", "asof"}

// notPeriodWords mark a date that is a fact about a thing, not the period
// a measurement belongs to: an inventory's expiration date, a record's
// filing date. A header carrying one is never the period column, however
// its values read.
var notPeriodWords = []string{"expiration", "expiry", "expires", "effective", "signed", "recorded", "filed", "birth", "born", "due", "created", "modified", "updated", "issued", "approved", "received", "executed", "paid", "invoice", "deadline"}

// PeriodHeader reports whether a header name reads as a period's.
func PeriodHeader(name string) bool {
	n := headerWords(name)
	for _, w := range notPeriodWords {
		if strings.Contains(n, " "+w+" ") {
			return false
		}
	}
	for _, w := range periodWords {
		if strings.Contains(n, " "+w+" ") {
			return true
		}
	}
	return false
}

// NotPeriodHeader reports whether a header names a date that is a fact
// about a thing rather than a period (see notPeriodWords).
func NotPeriodHeader(name string) bool {
	n := headerWords(name)
	for _, w := range notPeriodWords {
		if strings.Contains(n, " "+w+" ") {
			return true
		}
	}
	return false
}

// headerWords lower-cases a header into space-padded words.
func headerWords(name string) string {
	return " " + strings.ToLower(strings.Join(strings.FieldsFunc(name, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	}), " ")) + " "
}
