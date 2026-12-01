package main

import (
	"testing"
	"time"
)

func TestProgressLine(t *testing.T) {
	for _, tc := range []struct {
		found, processed int64
		walked, finished bool
		elapsed          time.Duration
		room             int
		want             string
	}{
		{0, 0, false, false, 0, 79, "⠋  Finding files"},
		{12345, 0, false, false, 200 * time.Millisecond, 79, "⠙  Finding files  ·  12,345 found"},
		{12345, 0, false, false, 0, 20, "⠋  Finding files"},
		{1790162, 1570, true, false, 13 * time.Second, 79, "[--------------------]   <1%  ·  1,570 of 1,790,162 files  ·  ~4h 7m left"},
		{10, 4, true, false, time.Second, 79, "[########------------]   40%  ·  4 of 10 files"},
		{10, 4, true, false, 6 * time.Second, 44, "[########------------]   40%  ·  ~9s left"},
		{10, 4, true, false, time.Minute, 10, "40%"},
		{10, 10, true, false, 0, 79, "[###################-]   99%  ·  10 of 10 files"},
		{0, 0, true, true, 0, 79, "[####################]  100%  ·  Scanned 0 files"},
		{1, 1, true, true, 0, 20, "Scanned 1 file"},
	} {
		if got := progressLine(tc.found, tc.processed, tc.walked, tc.finished, tc.elapsed, tc.room); got != tc.want {
			t.Errorf("progressLine(%+v) = %q", tc, got)
		}
	}
}

func TestProgressDuration(t *testing.T) {
	for input, want := range map[time.Duration]string{
		59900 * time.Millisecond:                     "1m",
		time.Millisecond:                             "1s",
		37 * time.Second:                             "37s",
		85 * time.Second:                             "1m",
		59*time.Minute + 40*time.Second:              "1h",
		4*time.Hour + 6*time.Minute + 50*time.Second: "4h 7m",
	} {
		if got := progressDuration(input); got != want {
			t.Errorf("progressDuration(%s) = %q, want %q", input, got, want)
		}
	}
}
