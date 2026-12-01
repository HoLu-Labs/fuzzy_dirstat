package pages

import (
	"fmt"
	"os"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

var pdfConf = func() *model.Configuration {
	c := model.NewDefaultConfiguration()
	c.ValidationMode = model.ValidationRelaxed
	return c
}()

// pdfPageCount reads the xref table and derives the page count from the page
// tree directly. It deliberately skips full ISO-32000 validation: real-world
// corpora contain PDFs with spec violations (e.g. bad catalog entries) that
// don't affect the page tree.
func pdfPageCount(path string) (count int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	// pdfcpu may panic while parsing an individual file. Report that file
	// through the same error path as other unreadable PDFs.
	defer func() {
		if failure := recover(); failure != nil {
			count, err = 0, fmt.Errorf("PDF parser failed: %v", failure)
		}
	}()
	conf := *pdfConf
	ctx, err := api.ReadContext(f, &conf)
	if err != nil {
		return 0, err
	}
	if ctx.PageCount == 0 {
		root, err := ctx.Pages()
		if err != nil {
			return 0, err
		}
		if root == nil {
			return 0, fmt.Errorf("PDF catalog has no page tree")
		}
	}
	if err := ctx.EnsurePageCount(); err != nil {
		return 0, err
	}
	return int64(ctx.PageCount), nil
}
