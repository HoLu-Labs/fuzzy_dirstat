package pdfpages

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/klippa-app/go-pdfium"
	pdfiumerrors "github.com/klippa-app/go-pdfium/errors"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
)

func OpenDocument(inst pdfium.Pdfium, data []byte) (references.FPDF_DOCUMENT, int, error) {
	od, err := inst.OpenDocument(&requests.OpenDocument{File: &data})
	if err != nil {
		if errors.Is(err, pdfiumerrors.ErrPassword) {
			return "", 0, extraction.ErrEncrypted
		}
		return "", 0, fmt.Errorf("%w: open pdf: %v", extraction.ErrMalformedDocument, err)
	}
	countResp, err := inst.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: od.Document})
	if err != nil {
		inst.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: od.Document})
		return "", 0, fmt.Errorf("%w: page count: %v", extraction.ErrMalformedDocument, err)
	}
	return od.Document, countResp.PageCount, nil
}

// Count inspects the same displayed frames and cut plans used during ingest.
func Count(ctx context.Context, pool pdfium.Pool, data []byte, maxInches, cap int) (int, error) {
	inst, err := pool.GetInstance(30 * time.Second)
	if err != nil {
		return 0, err
	}
	defer inst.Close()
	doc, n, err := OpenDocument(inst, data)
	if err != nil {
		return 0, err
	}
	defer inst.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: doc})
	if n > cap {
		return 0, &extraction.DocumentTooLargeError{Limit: extraction.LimitMaxPages, LimitValue: int64(cap), Observed: int64(n)}
	}
	var pages int
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		f, err := ReadFrame(inst, doc, i)
		if err != nil {
			return 0, err
		}
		_, slices := f.Slices(maxInches)
		pages += max(1, len(slices))
	}
	if pages > cap {
		return 0, &extraction.DocumentTooLargeError{Limit: extraction.LimitMaxPages, LimitValue: int64(cap), Observed: int64(pages), Subject: "the document after cutting long pages"}
	}
	return pages, nil
}
