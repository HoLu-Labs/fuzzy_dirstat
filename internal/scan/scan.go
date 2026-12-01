// Package scan walks a directory tree and aggregates document statistics.
package scan

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/HoLu-Labs/fuzzy_dirstat/internal/pages"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination"
)

const DefaultWorkers = 2

// ValidateWorkers bounds the number of decoder processes started for one scan.
func ValidateWorkers(n int) error {
	limit := max(DefaultWorkers, runtime.NumCPU())
	if n < 1 || n > limit {
		return fmt.Errorf("--num-workers must be between 1 and %d", limit)
	}
	return nil
}

// Options controls a scan.
type Options struct {
	Workers    int // number of parallel file layouts; zero uses DefaultWorkers
	Settings   *pagination.Settings
	Progress   *Progress // optional counters for this run; supply a fresh value
	Hidden     bool      // include dotfiles and dot-directories
	ByDir      bool      // collect folder rollups
	NestedDirs bool      // include descendants and empty folders in ByDir rollups
}

// Progress tracks a single scan and may be sampled while Run is active.
type Progress struct {
	found     atomic.Int64
	processed atomic.Int64
	walked    atomic.Bool
}

func (p *Progress) Snapshot() (found, processed int64, discoveryComplete bool) {
	// The inventory total is an estimate if the directory changes during processing.
	discoveryComplete = p.walked.Load()
	processed = p.processed.Load()
	found = p.found.Load()
	return
}

// TypeStats aggregates one document type.
type TypeStats struct {
	Label        string `json:"type"`
	Files        int64  `json:"files"`
	Pages        int64  `json:"pages"`
	Sheets       int64  `json:"sheets,omitempty"`
	Bytes        int64  `json:"bytes"`
	UnknownPages int64  `json:"filesWithUnknownPages,omitempty"`
}

// DirStats aggregates a folder and its descendants. The root-files row counts only direct files.
type DirStats struct {
	Children     []*DirStats `json:"-"`
	Name         string      `json:"dir"`
	Files        int64       `json:"files"`
	Pages        int64       `json:"pages"`
	Bytes        int64       `json:"bytes"`
	UnknownPages int64       `json:"filesWithUnknownPages,omitempty"`
}

// FileError records a file that could not be processed.
type FileError struct {
	Path string `json:"path"`
	Err  string `json:"error"`
}

// Summary is the full result of a scan.
type Summary struct {
	Root         string      `json:"root"`
	Documents    int64       `json:"documents"`
	Folders      int64       `json:"folders"`
	Pages        int64       `json:"pages"`
	Sheets       int64       `json:"sheets,omitempty"`
	Bytes        int64       `json:"bytes"`
	UnknownPages int64       `json:"filesWithUnknownPages"`
	Types        []TypeStats `json:"types"`
	Dirs         []DirStats  `json:"dirs,omitempty"`
	Errors       []FileError `json:"errors,omitempty"`
}

type job struct {
	path string
	dir  string // relative rollup key, "." for files directly in root
	size int64
}

type outcome struct {
	job job
	res pages.Result
	err error
}

// walkEntries applies identical inclusion rules for inventory and processing.
func walkEntries(root string, hidden bool, visit fs.WalkDirFunc) {
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return visit(path, d, err)
		}
		if path == root {
			return nil
		}
		if !hidden && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || d.Type().IsRegular() {
			return visit(path, d, nil)
		}
		return nil
	})
}

// Run scans root recursively and returns aggregated statistics.
// Walk errors and unparsable files are recorded in Summary.Errors; they never
// abort the scan.
func Run(root string, opts Options) (*Summary, error) {
	settings := pagination.Defaults()
	if opts.Settings != nil {
		settings = *opts.Settings
	}
	if err := settings.Validate(); err != nil {
		return nil, err
	}
	n := opts.Workers
	if n == 0 {
		n = DefaultWorkers
	}
	if err := ValidateWorkers(n); err != nil {
		return nil, err
	}
	counters := make([]*pages.Worker, n)
	for i := range counters {
		counter, err := pages.NewWorker(settings)
		if err != nil {
			return nil, err
		}
		defer counter.Close()
		counters[i] = counter
	}
	sum := &Summary{Root: root}
	byType := map[string]*TypeStats{}
	byDir := map[string]*DirStats{}

	// Count directory entries without opening files or retaining their paths.
	if p := opts.Progress; p != nil {
		walkEntries(root, opts.Hidden, func(_ string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				p.found.Add(1)
			}
			return nil
		})
		p.walked.Store(true)
	}

	jobs := make(chan job, 256)
	outcomes := make(chan outcome, 256)

	var workers sync.WaitGroup
	// Each layout can hold a decoded workbook or scan in memory.
	for _, counter := range counters {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for j := range jobs {
				res, err := counter.Count(j.path)
				outcomes <- outcome{job: j, res: res, err: err}
			}
		}()
	}

	collectorDone := make(chan struct{})
	go func() {
		defer close(collectorDone)
		for o := range outcomes {
			j := o.job
			ts := byType[o.res.Label]
			if ts == nil {
				ts = &TypeStats{Label: o.res.Label}
				byType[o.res.Label] = ts
			}
			ts.Files++
			ts.Bytes += j.size
			sum.Documents++
			sum.Bytes += j.size

			var ds *DirStats
			if opts.ByDir {
				name := j.dir
				ds = byDir[name]
				if ds == nil {
					ds = &DirStats{Name: filepath.Base(name)}
					byDir[name] = ds
				}
				ds.Files++
				ds.Bytes += j.size
			}

			if o.err != nil {
				sum.Errors = append(sum.Errors, FileError{Path: j.path, Err: o.err.Error()})
			}
			if o.err != nil {
				ts.UnknownPages++
				sum.UnknownPages++
				if ds != nil {
					ds.UnknownPages++
				}
			} else {
				ts.Pages += o.res.Pages
				ts.Sheets += o.res.Sheets
				sum.Pages += o.res.Pages
				sum.Sheets += o.res.Sheets
				if ds != nil {
					ds.Pages += o.res.Pages
				}
			}
			if opts.Progress != nil {
				opts.Progress.processed.Add(1)
			}
		}
	}()

	var folders []string // parent precedes children in walk order
	walkErrs := []FileError{}
	walkEntries(root, opts.Hidden, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			walkErrs = append(walkErrs, FileError{Path: path, Err: err.Error()})
			return nil
		}
		if d.IsDir() {
			sum.Folders++
			if opts.ByDir && opts.NestedDirs {
				rel, _ := filepath.Rel(root, path)
				folders = append(folders, rel)
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			walkErrs = append(walkErrs, FileError{Path: path, Err: err.Error()})
			return nil
		}
		var dir string
		if opts.ByDir {
			rel, _ := filepath.Rel(root, path)
			dir = filepath.Dir(rel)
			if !opts.NestedDirs {
				dir, _, _ = strings.Cut(dir, string(filepath.Separator))
			}
		}
		jobs <- job{path: path, dir: dir, size: info.Size()}
		return nil
	})
	close(jobs)
	workers.Wait()
	close(outcomes)
	<-collectorDone

	sum.Errors = append(sum.Errors, walkErrs...)

	for _, ts := range byType {
		sum.Types = append(sum.Types, *ts)
	}
	sort.Slice(sum.Types, func(i, j int) bool {
		if sum.Types[i].Files != sum.Types[j].Files {
			return sum.Types[i].Files > sum.Types[j].Files
		}
		return sum.Types[i].Label < sum.Types[j].Label
	})
	sum.Dirs = folderRows(byDir, folders)
	sort.Slice(sum.Errors, func(i, j int) bool { return sum.Errors[i].Path < sum.Errors[j].Path })
	return sum, nil
}

// folderRows links direct counts into the HTML folder tree, then adds each
// completed subtree to its parent once. An empty folders slice gives the
// existing one-level CLI and JSON breakdown.
func folderRows(byDir map[string]*DirStats, folders []string) []DirStats {
	for _, path := range folders {
		d := byDir[path]
		if d == nil {
			d = &DirStats{Name: filepath.Base(path)}
			byDir[path] = d
		}
		if parent := filepath.Dir(path); parent != "." {
			p := byDir[parent]
			p.Children = append(p.Children, d)
		}
	}
	for i := len(folders) - 1; i >= 0; i-- {
		path := folders[i]
		if parent := filepath.Dir(path); parent != "." {
			p, d := byDir[parent], byDir[path]
			p.Files += d.Files
			p.Pages += d.Pages
			p.Bytes += d.Bytes
			p.UnknownPages += d.UnknownPages
		}
	}

	var rows []DirStats
	for path, d := range byDir {
		if filepath.Dir(path) == "." && path != "." {
			rows = append(rows, *d)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	if direct := byDir["."]; direct != nil {
		direct.Name = "(root)"
		rows = append([]DirStats{*direct}, rows...)
	}
	return rows
}
