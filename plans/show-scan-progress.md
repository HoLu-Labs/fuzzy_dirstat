## TL;DR

Show live file counts during discovery and a percentage and estimated time remaining once the total is known. Keep the existing single directory walk.

## Changes

### Track file progress

**TL;DR** Count each eligible file as discovered and each processed outcome once.

Mark discovery complete after the walk. Finish the display when the scan returns its summary.

### Display progress in the terminal

**TL;DR** Refresh a single status line on interactive stderr.

Use completed files and elapsed time to estimate the remaining duration. Keep redirected reports machine-readable.

## Technical details

### Files

- Modify `internal/scan/scan.go` to expose optional progress counters.
- Update `cmd/dirstat` to render progress and `README.md` to explain it.

### Verification

Run formatting, vet and race-enabled tests. Check interactive output, an empty directory and redirected JSON.
