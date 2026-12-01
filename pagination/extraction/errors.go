package extraction

import (
	"errors"
	"fmt"
)

var (
	// ErrUnsupportedMIME: no renderer or extractor claims the media type.
	// The HTTP layer maps it to 415 UNSUPPORTED_MEDIA_TYPE.
	ErrUnsupportedMIME = errors.New("unsupported media type")
	// ErrOCRUnavailable: the configured OCR engine cannot run at all (binary
	// missing, credentials gone). Aborts the document; not page-local.
	ErrOCRUnavailable = errors.New("ocr engine unavailable")
	// ErrOCRThrottled: the OCR provider rate-limited the request after the
	// engine's own bounded retries. Mapped to 429 like an embedding throttle.
	ErrOCRThrottled = errors.New("ocr provider rate limit exceeded")
	// ErrDocumentTooLarge: the document exceeds a renderer's or extractor's
	// page or byte caps (a zip bomb, a 3000-page spreadsheet).
	ErrDocumentTooLarge = errors.New("document too large to extract")
	// ErrEncrypted: a password-protected PDF that cannot be opened.
	ErrEncrypted = errors.New("document is encrypted")
	// ErrRenderFailed: a renderer could not lay the document out (corrupt
	// archive, malformed XML).
	ErrRenderFailed = errors.New("document could not be rendered")
)

// DocumentTooLargeError says which interior cap refused a document and by how
// much. It wraps ErrDocumentTooLarge, so every errors.Is(err,
// ErrDocumentTooLarge) call site keeps working; errors.As recovers the figures
// the HTTP layer needs to name the limit in a 413 body.
type DocumentTooLargeError struct {
	// Limit is LimitMaxPages, LimitMaxCells, LimitMaxTextBytes or
	// LimitMaxPixels - the same key the cap is published under in
	// Format.Limits - or LimitReaderPages, the reader's own bound, which
	// no format publishes.
	Limit string
	// LimitValue is the cap, Observed the figure that exceeded it, both in
	// the limit's own unit (pages, cells, bytes).
	LimitValue int64
	Observed   int64
	// Subject names what was measured when "the document" would be
	// imprecise ("document.xml", "the render"). Optional.
	Subject string
	// Detail is appended to the message when the refusal has a cause worth
	// keeping in the log beside the figures (the reader's trap, for
	// LimitReaderPages). Optional.
	Detail string
}

func (e *DocumentTooLargeError) Error() string {
	subject := e.Subject
	if subject == "" {
		subject = "the document"
	}
	msg := fmt.Sprintf("%s: %s is %d %s, over the limit of %d (%s)",
		ErrDocumentTooLarge, subject, e.Observed, limitUnit(e.Limit), e.LimitValue, e.Limit)
	if e.Detail != "" {
		msg += "; " + e.Detail
	}
	return msg
}

// Unwrap is what makes errors.Is(err, ErrDocumentTooLarge) true.
func (e *DocumentTooLargeError) Unwrap() error { return ErrDocumentTooLarge }

func limitUnit(limit string) string {
	switch limit {
	case LimitMaxPages, LimitReaderPages:
		return "pages"
	case LimitMaxCells:
		return "cells"
	case LimitMaxTextBytes:
		return "bytes"
	case LimitMaxPixels:
		return "pixels"
	}
	return "units"
}

// ErrPageOutOfRange: a page number past the document's last page.
var ErrPageOutOfRange = errors.New("page out of range")

// ErrMalformedDocument: the bytes do not parse as the detected type (a
// truncated PDF, a corrupt image). The HTTP layer maps it to 400.
var ErrMalformedDocument = errors.New("document is malformed")
