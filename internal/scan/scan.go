// Package scan walks a directory tree and aggregates document statistics.
package scan

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/HoLu-Labs/fuzzy_dirstat/internal/pages"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination"
)

// Options controls a scan.
type Options struct {
	Settings *pagination.Settings
	Hidden   bool // include dotfiles and dot-directories
	ByDir    bool // collect per-immediate-subdirectory rollups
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

// DirStats aggregates one immediate subdirectory of the root.
type DirStats struct {
	Name         string `json:"dir"`
	Files        int64  `json:"files"`
	Pages        int64  `json:"pages"`
	Bytes        int64  `json:"bytes"`
	UnknownPages int64  `json:"filesWithUnknownPages,omitempty"`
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
	path   string
	topDir string // immediate subdirectory of root ("" for files directly in root)
	size   int64
}

type outcome struct {
	job job
	res pages.Result
	err error
}

func isHidden(name string) bool {
	return strings.HasPrefix(name, ".")
}

// Run scans root recursively and returns aggregated statistics.
// Walk errors and unparsable files are recorded in Summary.Errors; they never
// abort the scan.
func Run(root string, opts Options) (*Summary, error) {
	settings := pagination.Defaults()
	if opts.Settings != nil {
		settings = *opts.Settings
	}
	counter, err := pagination.NewCounter(settings)
	if err != nil {
		return nil, err
	}
	defer counter.Close()
	sum := &Summary{Root: root}
	byType := map[string]*TypeStats{}
	byDir := map[string]*DirStats{}

	jobs := make(chan job, 256)
	outcomes := make(chan outcome, 256)

	var workers sync.WaitGroup
	// Each layout can hold a decoded workbook or scan in memory.
	for range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for j := range jobs {
				res, err := pages.Count(counter, j.path)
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
				name := j.topDir
				if name == "" {
					name = "(root)"
				}
				ds = byDir[name]
				if ds == nil {
					ds = &DirStats{Name: name}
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
		}
	}()

	walkErrs := []FileError{}
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			walkErrs = append(walkErrs, FileError{Path: path, Err: err.Error()})
			return nil
		}
		if path == root {
			return nil
		}
		if !opts.Hidden && isHidden(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			sum.Folders++
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			walkErrs = append(walkErrs, FileError{Path: path, Err: err.Error()})
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		topDir := ""
		if i := strings.IndexByte(rel, filepath.Separator); i >= 0 {
			topDir = rel[:i]
		}

		jobs <- job{path: path, topDir: topDir, size: info.Size()}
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
	for _, ds := range byDir {
		sum.Dirs = append(sum.Dirs, *ds)
	}
	sort.Slice(sum.Dirs, func(i, j int) bool { return sum.Dirs[i].Name < sum.Dirs[j].Name })
	sort.Slice(sum.Errors, func(i, j int) bool { return sum.Errors[i].Path < sum.Errors[j].Path })
	return sum, nil
}
