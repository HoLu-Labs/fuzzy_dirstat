// Command dirstat reports document, folder, page, and type statistics for a
// directory tree.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/HoLu-Labs/fuzzy_dirstat/internal/pages"
	"github.com/HoLu-Labs/fuzzy_dirstat/internal/scan"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination"
)

// version is overridden at release time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	pages.DispatchWorker()
	numWorkers := flag.Int("num-workers", scan.DefaultWorkers, "number of files to process in parallel")
	htmlOut := flag.Bool("html", false, "emit a self-contained HTML report")
	jsonOut := flag.Bool("json", false, "emit JSON instead of a table")
	byDir := flag.Bool("by-dir", false, "include folder totals (expandable subfolders in HTML)")
	hidden := flag.Bool("hidden", false, "include dotfiles and dot-directories")
	verbose := flag.Bool("v", false, "list files that failed page counting")
	profile := flag.String("fds-settings", "", "path to a local FDS settings JSON export")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: dirstat [flags] <path>\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *showVersion {
		fmt.Printf("dirstat %s (FDS %s)\n", version, pagination.ReferenceVersion)
		return
	}

	if *htmlOut && *jsonOut {
		fmt.Fprintln(os.Stderr, "dirstat: choose one output format (--html or --json)")
		os.Exit(2)
	}

	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if err := scan.ValidateWorkers(*numWorkers); err != nil {
		fmt.Fprintln(os.Stderr, "dirstat:", err)
		os.Exit(2)
	}
	root := flag.Arg(0)
	info, err := os.Stat(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dirstat: %v\n", err)
		os.Exit(1)
	}
	if !info.IsDir() {
		fmt.Fprintf(os.Stderr, "dirstat: %s is not a directory\n", root)
		os.Exit(1)
	}

	settings, err := pagination.LoadSettings(*profile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dirstat: %v\n", err)
		os.Exit(2)
	}
	sum, err := runScan(root, scan.Options{Workers: *numWorkers, Hidden: *hidden, ByDir: *byDir, NestedDirs: *htmlOut && *byDir, Settings: &settings})
	if err != nil {
		fmt.Fprintf(os.Stderr, "dirstat: %v\n", err)
		os.Exit(1)
	}

	if *htmlOut {
		if err := renderHTML(os.Stdout, sum, settings, *verbose, *hidden, time.Now()); err != nil {
			fmt.Fprintf(os.Stderr, "dirstat: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(sum); err != nil {
			fmt.Fprintf(os.Stderr, "dirstat: %v\n", err)
			os.Exit(1)
		}
		return
	}
	render(sum, *byDir, *verbose)
}

func render(sum *scan.Summary, byDir, verbose bool) {
	fmt.Printf("Directory: %s\n\n", sum.Root)
	fmt.Printf("  Documents: %s\n", group(sum.Documents))
	fmt.Printf("  Folders:   %s\n", group(sum.Folders))
	fmt.Printf("  Pages:     %s\n", group(sum.Pages))
	if sum.Sheets > 0 {
		fmt.Printf("  Sheets:    %s (Excel worksheets)\n", group(sum.Sheets))
	}
	fmt.Printf("  Size:      %s\n", humanBytes(sum.Bytes))
	if sum.UnknownPages > 0 {
		fmt.Printf("  Pages unknown for %s file(s) (not included in the pages total)\n", group(sum.UnknownPages))
	}

	fmt.Println()
	w := tabwriter.NewWriter(os.Stdout, 2, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  TYPE\tFILES\t%\tPAGES\tSHEETS\tSIZE")
	for _, t := range sum.Types {
		pct := 0.0
		if sum.Documents > 0 {
			pct = 100 * float64(t.Files) / float64(sum.Documents)
		}
		pagesCol := group(t.Pages)
		if t.UnknownPages == t.Files {
			pagesCol = "?"
		} else if t.UnknownPages > 0 {
			pagesCol += "+?"
		}
		sheetsCol := ""
		if t.Sheets > 0 {
			sheetsCol = group(t.Sheets)
		}
		fmt.Fprintf(w, "  %s\t%s\t%.1f%%\t%s\t%s\t%s\n",
			t.Label, group(t.Files), pct, pagesCol, sheetsCol, humanBytes(t.Bytes))
	}
	w.Flush()

	if byDir && len(sum.Dirs) > 0 {
		fmt.Println()
		fmt.Println("Per subdirectory:")
		w = tabwriter.NewWriter(os.Stdout, 2, 0, 2, ' ', 0)
		fmt.Fprintln(w, "  DIRECTORY\tFILES\tPAGES\tSIZE")
		for _, d := range sum.Dirs {
			pagesCol := group(d.Pages)
			if d.UnknownPages > 0 {
				pagesCol += "+?"
			}
			fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", d.Name, group(d.Files), pagesCol, humanBytes(d.Bytes))
		}
		w.Flush()
	}

	if len(sum.Errors) > 0 {
		fmt.Println()
		if verbose {
			fmt.Printf("Errors (%d):\n", len(sum.Errors))
			for _, e := range sum.Errors {
				fmt.Printf("  %s: %s\n", e.Path, e.Err)
			}
		} else {
			fmt.Printf("Errors: %d file(s) could not be processed (run with -v to list them)\n", len(sum.Errors))
		}
	}
}

// group formats n with thousands separators (e.g. 12,345).
func group(n int64) string {
	s := fmt.Sprintf("%d", n)
	if n < 0 {
		return s
	}
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	return string(out)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
