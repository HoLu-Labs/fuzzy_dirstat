// Package pages adapts FDS page counts to directory inventory labels.
package pages

import (
	"context"
	"fmt"
	"io"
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

func unclassified(path string) Result {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		return Result{Label: "Other (no ext)"}
	}
	return Result{Label: "Other (" + ext + ")"}
}

// Formats whose layout requires a byte slice must fit in the offline worker.
// CSV and TSV are streamed and are exempt from this input buffer limit.
const maxBufferedInput = 512 << 20

func Count(counter *pagination.Counter, path string) (r Result, err error) {
	r = unclassified(path)
	// A parser failure on one file must leave the rest of the scan usable.
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("page layout failed: %v", v)
		}
	}()
	f, err := os.Open(path)
	if err != nil {
		return r, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return r, err
	}
	size := info.Size()
	ctx := context.Background()
	if size > 64<<10 {
		mime, err := detect.FileType(f, size, path)
		if err != nil {
			return r, err
		}
		if mime != "" {
			label, supported := labels[mime]
			if !supported {
				return r, nil
			}
			r.Label = label
		}
		if mime == "text/csv" || mime == extraction.MIMETSV {
			n, err := counter.CountDelimited(ctx, f, size, mime)
			r.Pages = int64(n.Pages)
			return r, err
		}
	}
	if size > maxBufferedInput {
		return r, fmt.Errorf("input needs %d bytes, exceeds dirstat's %d MiB buffer limit", size, maxBufferedInput>>20)
	}
	// Read the statted length from this handle. A growing file cannot
	// defeat the preflight by making a whole-file read grow with it.
	var data []byte
	if size > 0 {
		data = make([]byte, int(size))
		_, err = io.ReadFull(f, data)
	} else {
		// Some virtual files report zero bytes but return content on read.
		data, err = io.ReadAll(io.LimitReader(f, maxBufferedInput+1))
		if len(data) > maxBufferedInput {
			return r, fmt.Errorf("input exceeds dirstat's %d MiB buffer limit", maxBufferedInput>>20)
		}
	}
	if err != nil {
		return r, err
	}
	n, err := counter.Count(ctx, filepath.Base(path), data)
	if v, ok := labels[n.MIME]; ok {
		r.Label = v
	}
	r.Pages, r.Sheets = int64(n.Pages), int64(n.Sheets)
	return r, err
}
