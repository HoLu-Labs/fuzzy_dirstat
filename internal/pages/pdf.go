package pages

import (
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
func pdfPageCount(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	ctx, err := api.ReadContext(f, pdfConf)
	if err != nil {
		return 0, err
	}
	if err := ctx.EnsurePageCount(); err != nil {
		return 0, err
	}
	return int64(ctx.PageCount), nil
}
