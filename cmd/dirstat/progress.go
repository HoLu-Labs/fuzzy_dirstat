package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/HoLu-Labs/fuzzy_dirstat/internal/scan"
	"golang.org/x/term"
)

func runScan(root string, opts scan.Options) (*scan.Summary, error) {
	if !term.IsTerminal(int(os.Stderr.Fd())) {
		return scan.Run(root, opts)
	}
	opts.Progress = new(scan.Progress)
	stop := make(chan struct{})
	stopped := make(chan struct{})
	width := 0
	draw := func(line string) {
		fmt.Fprintf(os.Stderr, "\r%-*s", width, line)
		width = len(line)
	}
	draw("Counting files...")
	go func() {
		defer close(stopped)
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		var start time.Time
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				found, processed, walked := opts.Progress.Snapshot()
				if walked && start.IsZero() {
					start = time.Now()
				}
				draw(progressLine(found, processed, walked, false, time.Since(start)))
			}
		}
	}()
	sum, err := scan.Run(root, opts)
	close(stop)
	<-stopped
	if err == nil {
		draw(progressLine(sum.Documents, sum.Documents, true, true, 0))
	}
	fmt.Fprintln(os.Stderr)
	return sum, err
}

func progressLine(found, processed int64, walked, finished bool, elapsed time.Duration) string {
	if !walked {
		return fmt.Sprintf("Counting files... %s found", group(found))
	}
	found = max(found, processed)
	pct := int64(100)
	if found > 0 {
		pct = processed * 100 / found
	}
	if !finished {
		pct = min(pct, 99)
	}
	filled := int(pct / 5)
	line := fmt.Sprintf("[%s%s] %d%%  %s/%s files", strings.Repeat("#", filled), strings.Repeat("-", 20-filled), pct, group(processed), group(found))
	if processed > 0 && processed < found && elapsed >= time.Second {
		remaining := time.Duration(float64(elapsed) * float64(found-processed) / float64(processed)).Round(time.Second)
		if remaining < time.Second {
			remaining = time.Second
		}
		line += fmt.Sprintf("  about %s left", remaining)
	}
	return line
}
