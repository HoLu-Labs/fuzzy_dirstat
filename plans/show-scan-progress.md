## TL;DR

Show live file counts during discovery and a percentage and estimated time remaining once the total is known. For interactive scans, count directory entries before processing files so the percentage covers the processing phase.

## Changes

### Track file progress

**TL;DR** Count each eligible file as discovered and each processed outcome once.

Use the same inclusion rules on both walks and retain only a count from the first walk. Finish the display when the scan returns its summary.

### Display progress in the terminal

**TL;DR** Refresh a single status line on interactive stderr.

Use completed files and elapsed time to estimate the remaining duration. Keep redirected reports machine-readable.

### Continue after PDF errors

**TL;DR** Record an unreadable PDF in the scan summary and continue processing other files.

Check for a missing page tree and contain parser panics at the PDF call boundary.

## Technical details

### Files

- Modify `internal/scan/scan.go` to expose optional progress counters.
- Update `internal/pages/pdf.go` to handle page-tree and parser errors.
- Update `cmd/dirstat` to render progress and `README.md` to explain it.

### Verification

Run formatting, vet and race-enabled tests. Check interactive output, an empty directory and redirected JSON.
