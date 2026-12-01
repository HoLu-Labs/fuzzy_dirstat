package main

import (
	"testing"
	"time"
)

func TestProgressLine(t *testing.T) {
	for _, tc := range []struct {
		found, processed int64
		walked, finished bool
		want             string
	}{
		{10, 4, false, false, "Counting files... 10 found"},
		{10, 4, true, false, "[########------------] 40%  4/10 files  about 6s left"},
		{10, 10, true, false, "[###################-] 99%  10/10 files"},
		{0, 0, true, true, "[####################] 100%  0/0 files"},
	} {
		if got := progressLine(tc.found, tc.processed, tc.walked, tc.finished, 4*time.Second); got != tc.want {
			t.Errorf("progressLine = %q, want %q", got, tc.want)
		}
	}
}
