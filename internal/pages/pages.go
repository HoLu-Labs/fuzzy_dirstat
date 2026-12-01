// Package pages adapts FDS page counts to directory inventory labels.
package pages

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/detect"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

type Result struct {
	Label         string
	Pages, Sheets int64
}

var labels = map[string]string{
	"application/pdf": "PDF",
	detect.MIMEDocx:   "Word", detect.MIMEDoc: "Word (legacy)",
	detect.MIMEXLSX: "Excel", detect.MIMEXLS: "Excel (legacy)",
	detect.MIMEPPTX: "PowerPoint", detect.MIMEPPT: "PowerPoint (legacy)",
	detect.MIMEMSG: "Outlook",
	"image/tiff":   "TIFF", "image/png": "Image", "image/jpeg": "Image",
	"text/markdown": "Markdown", "text/html": "HTML", "text/plain": "Text", "text/csv": "CSV", extraction.MIMETSV: "TSV",
}

func Count(counter *pagination.Counter, path string, size int64) (r Result, err error) {
	ext := strings.ToLower(filepath.Ext(path))
	label := "Other (no ext)"
	if ext != "" {
		label = "Other (" + ext + ")"
	}
	r = Result{Label: label}
	// A parser failure on one file must leave the rest of the scan usable.
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("page layout failed: %v", v)
		}
	}()
	// Tiny files are cheaper to read once. For large files the signature
	// often rules out document layout without reading the rest into memory.
	if size > 64<<10 {
		f, err := os.Open(path)
		if err != nil {
			return r, err
		}
		mime, err := detect.Probe(f, path)
		f.Close()
		if err != nil {
			return r, err
		}
		if _, supported := labels[mime]; mime != "" && !supported {
			return r, nil
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	n, err := counter.Count(context.Background(), filepath.Base(path), data)
	if v, ok := labels[n.MIME]; ok {
		r.Label = v
	}
	r.Pages, r.Sheets = int64(n.Pages), int64(n.Sheets)
	return r, err
}
