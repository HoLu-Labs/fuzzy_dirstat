package main

import (
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/HoLu-Labs/fuzzy_dirstat/internal/scan"
	"golang.org/x/term"
)

func runScan(root string, opts scan.Options) (*scan.Summary, error) {
	fd := int(os.Stderr.Fd())
	if !term.IsTerminal(fd) {
		return scan.Run(root, opts)
	}
	opts.Progress = new(scan.Progress)
	stop := make(chan struct{})
	stopped := make(chan struct{})
	started := time.Now()
	previousWidth := 0
	draw := func(found, processed int64, walked, finished bool, elapsed time.Duration) {
		width, _, err := term.GetSize(fd)
		if err != nil || width <= 0 {
			width = 80
		}
		// Leave the final column free so the terminal never auto-wraps a frame.
		room := width - 1
		line := progressLine(found, processed, walked, finished, elapsed, room)
		fmt.Fprintf(os.Stderr, "\r%-*s", min(previousWidth, room), line)
		previousWidth = utf8.RuneCountInString(line)
	}
	draw(0, 0, false, false, 0)
	go func() {
		defer close(stopped)
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		var scanStarted time.Time
		for {
			select {
			case <-stop:
				return
			case now := <-tick.C:
				found, processed, walked := opts.Progress.Snapshot()
				elapsed := now.Sub(started)
				if walked {
					if scanStarted.IsZero() {
						scanStarted = now
					}
					elapsed = now.Sub(scanStarted)
				}
				draw(found, processed, walked, false, elapsed)
			}
		}
	}()
	sum, err := scan.Run(root, opts)
	close(stop)
	<-stopped
	if err == nil {
		draw(sum.Documents, sum.Documents, true, true, time.Since(started))
	}
	fmt.Fprintln(os.Stderr)
	return sum, err
}

func progressLine(found, processed int64, walked, finished bool, elapsed time.Duration, room int) string {
	if !walked {
		const frames = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"
		spinner := []rune(frames)
		frame := spinner[int64(elapsed/(200*time.Millisecond))%int64(len(spinner))]
		label := fmt.Sprintf("%c  Finding files", frame)
		if found > 0 {
			return firstFit(room, label+"  ·  "+group(found)+" found", label)
		}
		return firstFit(room, label)
	}

	found = max(found, processed)
	pct := int64(100)
	if !finished {
		pct = 0
		if found > 0 {
			pct = min(processed*100/found, 99)
		}
	}
	percent := fmt.Sprintf("%d%%", pct)
	if pct == 0 && processed > 0 {
		percent = "<1%"
	}
	filled := int(pct / 5)
	bar := fmt.Sprintf("[%s%s]  %4s", strings.Repeat("#", filled), strings.Repeat("-", 20-filled), percent)

	files := " files"
	if found == 1 {
		files = " file"
	}
	if finished {
		done := "Scanned " + group(found) + files
		return firstFit(room, bar+"  ·  "+done, done, percent)
	}
	count := group(processed) + " of " + group(found) + files
	status := bar + "  ·  " + count
	if processed > 0 && processed < found && elapsed >= 5*time.Second {
		remaining := time.Duration(float64(elapsed) * float64(found-processed) / float64(processed))
		eta := "~" + progressDuration(remaining) + " left"
		return firstFit(room, status+"  ·  "+eta, status, bar+"  ·  "+eta, bar, percent)
	}
	return firstFit(room, status, bar, percent)
}

// All frame characters occupy one terminal cell. Prefer complete fields to a wrapped line.
func firstFit(room int, lines ...string) string {
	for _, line := range lines {
		if utf8.RuneCountInString(line) <= room {
			return line
		}
	}
	last := []rune(lines[len(lines)-1])
	return string(last[:room])
}

func progressDuration(d time.Duration) string {
	if seconds := d.Round(time.Second); seconds < time.Minute {
		return fmt.Sprintf("%ds", max(1, int64(seconds/time.Second)))
	}
	minutes := int64(d.Round(time.Minute) / time.Minute)
	if minutes%60 == 0 {
		return fmt.Sprintf("%dh", minutes/60)
	}
	if minutes >= 60 {
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	return fmt.Sprintf("%dm", minutes)
}
