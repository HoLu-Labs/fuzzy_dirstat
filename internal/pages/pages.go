// Package pages classifies files by type and counts their pages.
package pages

import (
	"path/filepath"
	"strings"
)

// Kind describes how a file's pages are counted.
type Kind int

const (
	KindPDF Kind = iota
	KindWord
	KindExcel
	KindPowerPoint
	KindTIFF
	KindImage
	KindLegacyOffice // doc/xls/ppt: counted as documents, pages unknown
	KindText
	KindOther
)

// Result is the outcome of counting one file.
type Result struct {
	Pages  int64
	Sheets int64 // spreadsheet sheets (also counted as pages)
	Known  bool  // false when the page count could not be determined
}

var extLabels = map[string]struct {
	label string
	kind  Kind
}{
	".pdf":  {"PDF", KindPDF},
	".docx": {"Word", KindWord},
	".docm": {"Word", KindWord},
	".doc":  {"Word (legacy)", KindLegacyOffice},
	".xlsx": {"Excel", KindExcel},
	".xlsm": {"Excel", KindExcel},
	".xls":  {"Excel (legacy)", KindLegacyOffice},
	".pptx": {"PowerPoint", KindPowerPoint},
	".pptm": {"PowerPoint", KindPowerPoint},
	".ppt":  {"PowerPoint (legacy)", KindLegacyOffice},
	".tif":  {"TIFF", KindTIFF},
	".tiff": {"TIFF", KindTIFF},
	".jpg":  {"Image", KindImage},
	".jpeg": {"Image", KindImage},
	".png":  {"Image", KindImage},
	".gif":  {"Image", KindImage},
	".bmp":  {"Image", KindImage},
	".heic": {"Image", KindImage},
	".webp": {"Image", KindImage},
	".txt":  {"Text", KindText},
	".md":   {"Text", KindText},
	".csv":  {"Text", KindText},
	".log":  {"Text", KindText},
	".rtf":  {"Text", KindText},
	".xml":  {"Text", KindText},
	".json": {"Text", KindText},
	".html": {"Text", KindText},
	".htm":  {"Text", KindText},
	".eml":  {"Text", KindText},
}

// Classify returns a friendly type label and counting kind for a file path.
func Classify(path string) (label string, kind Kind) {
	ext := strings.ToLower(filepath.Ext(path))
	if e, ok := extLabels[ext]; ok {
		return e.label, e.kind
	}
	if ext == "" {
		return "Other (no ext)", KindOther
	}
	return "Other (" + ext + ")", KindOther
}

// Count determines the page count for the file at path according to its kind.
// A nil error with Known=false means the format carries no page information
// (e.g. legacy Office). A non-nil error means the file could not be parsed.
func Count(path string, kind Kind) (Result, error) {
	switch kind {
	case KindPDF:
		n, err := pdfPageCount(path)
		if err != nil {
			return Result{}, err
		}
		return Result{Pages: n, Known: true}, nil
	case KindWord:
		n, err := docxPageCount(path)
		if err != nil {
			return Result{}, err
		}
		return Result{Pages: n, Known: true}, nil
	case KindPowerPoint:
		n, err := pptxSlideCount(path)
		if err != nil {
			return Result{}, err
		}
		return Result{Pages: n, Known: true}, nil
	case KindExcel:
		n, err := xlsxSheetCount(path)
		if err != nil {
			return Result{}, err
		}
		return Result{Pages: n, Sheets: n, Known: true}, nil
	case KindTIFF:
		n, err := tiffFrameCount(path)
		if err != nil {
			return Result{}, err
		}
		return Result{Pages: n, Known: true}, nil
	case KindImage:
		return Result{Pages: 1, Known: true}, nil
	case KindLegacyOffice:
		return Result{Known: false}, nil
	default:
		return Result{Pages: 0, Known: true}, nil
	}
}
