// Package extraction holds the infrastructure side of the extraction port:
// MIME detection, the composite dispatcher that runs renderers and extractors,
// and the per-format extractors in its subpackages.
package detect

import (
	"archive/zip"
	"bytes"
	"io"
	"path/filepath"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/cfb"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/gabriel-vasile/mimetype"
)

// Canonical media types of the legacy Office formats, which share one
// container (an OLE2 compound file) and are told apart by the streams
// inside it.
const (
	MIMEOLEStorage = "application/x-ole-storage"
	MIMEDoc        = "application/msword"
	MIMEXLS        = "application/vnd.ms-excel"
	MIMEPPT        = "application/vnd.ms-powerpoint"
	MIMEMSG        = "application/vnd.ms-outlook"
)

// Canonical media types of the modern Office formats, which likewise share
// one container (an OPC zip) and are told apart by the parts inside it.
const (
	MIMEZip  = "application/zip"
	MIMEDocx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	MIMEXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	MIMEPPTX = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
)

// Detect sniffs the media type of data from its bytes and returns the
// canonical type without parameters ("text/plain", never
// "text/plain; charset=utf-8"). It never overrides a confident binary
// sniff - a ".pdf" that is really a zip is a zip.
//
// Among text types the extension decides. The sniffer tells some two dozen
// dialects of text apart (HTML, CSV, JSON lines, a shell script, an email's
// header block, ...) from a few lines at the top of the file, and that guess
// is a weak one: two "Date:" and "Subject:" lines make a meeting note an
// email, an opening "<p>" makes a README HTML. A name the user gave the file
// is a stronger signal, and it is also the only thing that says which
// renderer should lay out bytes that sniff as bare text (Markdown and CSV
// both do). So when the bytes are text and the extension names a text
// format the service renders, that format is the type; the sniffed dialect
// stands only for an extension the service does not know, where it is the
// reason the upload is refused.
//
// A compound file (the .doc/.xls/.msg container) is refined by the streams
// it holds: the sniffer only looks at the first few kilobytes, and the
// directory that names the streams usually sits past them. A plain zip is
// refined by its parts for a like reason - the sniffer can miss the ppt/,
// word/ or xl/ part that makes an OPC package a deck, a document or a
// workbook, and then it is a bare zip that no renderer claims.
func Detect(data []byte, filename string) string {
	m := mimetype.Detect(data)
	ext := strings.ToLower(filepath.Ext(filename))
	switch baseType(m) {
	case MIMEOLEStorage:
		return refineOLE(data, ext)
	case MIMEZip:
		return refineZip(bytes.NewReader(data), int64(len(data)), ext)
	}
	return classify(m, data, ext)
}

// FileType classifies a seekable file without loading it. An unresolved OLE
// container needs the full stream directory and is handled by Detect later.
func FileType(file io.ReaderAt, size int64, filename string) (string, error) {
	reader := io.NewSectionReader(file, 0, size)
	m, err := mimetype.DetectReader(reader)
	if err != nil {
		return "", err
	}
	ext := strings.ToLower(filepath.Ext(filename))
	switch baseType(m) {
	case MIMEZip:
		return refineZip(file, size, ext), nil
	case MIMEOLEStorage:
		return "", nil
	}
	var sample []byte
	if (isText(m) || baseType(m) == "application/octet-stream") && textTypeByExtension(ext) == "text/plain" {
		// Include one byte beyond the sniff window so the same incomplete
		// last line is discarded as when Detect sees the entire file.
		sample, err = io.ReadAll(io.NewSectionReader(file, 0, min(size, extraction.DelimitedSniffBytes+1)))
		if err != nil {
			return "", err
		}
	}
	return classify(m, sample, ext), nil
}

func classify(m *mimetype.MIME, data []byte, ext string) string {
	base := baseType(m)
	if isText(m) || base == "application/octet-stream" || base == "" {
		if t := textTypeByExtension(ext); t != "" {
			// A .txt of tab-separated rows is a table, not prose: laid out
			// as a grid it keeps every value under its column, and the
			// graph stage can read its rows as rows.
			if t == "text/plain" && extraction.LooksTabSeparated(data) {
				return extraction.MIMETSV
			}
			// A .txt of comma-separated records is a CSV for the same reason.
			if t == "text/plain" && extraction.LooksCommaSeparated(data) {
				return "text/csv"
			}
			return t
		}
	}
	return base
}

func baseType(m *mimetype.MIME) string {
	return strings.TrimSpace(strings.SplitN(m.String(), ";", 2)[0])
}

// Probe uses the same sniffer as Detect, reading only its signature window.
// An empty result means the container directory or text body can refine the
// classification, so callers must use Detect on the whole file.
func Probe(r io.Reader, filename string) (string, error) {
	m, err := mimetype.DetectReader(r)
	if err != nil {
		return "", err
	}
	base := baseType(m)
	if base == MIMEZip || base == MIMEOLEStorage {
		return "", nil
	}
	if isText(m) || base == "application/octet-stream" || base == "" {
		if textTypeByExtension(strings.ToLower(filepath.Ext(filename))) != "" {
			return "", nil
		}
	}
	return base, nil
}

// isText reports whether the sniffed type is text/plain or one of its
// refinements. The sniffer's hierarchy makes text/plain the parent of every
// textual dialect it recognizes, so walking up to it is the one test that
// says "these bytes are text" whatever the dialect guess was.
func isText(m *mimetype.MIME) bool {
	for ; m != nil; m = m.Parent() {
		if m.Is("text/plain") {
			return true
		}
	}
	return false
}

// textTypeByExtension names the text format an extension stands for, or ""
// for an extension no text renderer claims.
func textTypeByExtension(ext string) string {
	switch ext {
	case ".md", ".markdown":
		return "text/markdown"
	case ".csv":
		return "text/csv"
	case ".tsv", ".tab":
		return extraction.MIMETSV
	case ".txt", ".text", ".log":
		return "text/plain"
	case ".html", ".htm":
		return "text/html"
	}
	return ""
}

// refineOLE names the Office format inside a compound file from its
// streams: WordDocument for Word, Workbook (Book for Excel 5/95) for Excel,
// PowerPoint Document for PowerPoint, the MAPI property stream for an
// Outlook message. A container with none of them keeps the generic type
// unless its extension says which one it meant to be, which is the same
// tie-break the text types get.
func refineOLE(data []byte, ext string) string {
	if c, err := cfb.Open(data); err == nil {
		for _, e := range c.Entries() {
			if e.IsStorage || len(e.Path) != 1 {
				continue
			}
			switch e.Name() {
			case "WordDocument":
				return MIMEDoc
			case "Workbook", "Book":
				return MIMEXLS
			case "PowerPoint Document":
				return MIMEPPT
			case "__properties_version1.0":
				return MIMEMSG
			}
		}
	}
	switch ext {
	case ".doc", ".dot":
		return MIMEDoc
	case ".xls", ".xlt":
		return MIMEXLS
	case ".ppt", ".pps", ".pot":
		return MIMEPPT
	case ".msg":
		return MIMEMSG
	}
	return MIMEOLEStorage
}

// refineZip names the Office format inside an OPC package from its parts:
// word/ for Word, xl/ for Excel, ppt/ for PowerPoint. The sniffer reaches
// the same conclusion from the local headers in the archive's first 4 KB,
// and it gives up at once when the first entry is not one of the few it
// expects ([Content_Types].xml, _rels/, docProps/, ...). So it misses a
// package with anything bulky ahead of those parts, such as a large
// thumbnail, and one that opens with any other entry, such as the
// docMetadata/LabelInfo.xml a sensitivity label adds. Reading the zip's
// central directory sees every entry whatever its offset or order.
//
// A package that reads cleanly and holds none of them is only a zip, and the
// extension does not promote it: the entry list is the whole truth about what
// is inside, so a ".pptx" holding no ppt/ part is not a deck. The extension
// is the tie-break only for bytes that cannot be read as a zip at all - a
// truncated or corrupt package - which is the same tie-break refineOLE and
// the text types get.
func refineZip(file io.ReaderAt, size int64, ext string) string {
	if r, err := zip.NewReader(file, size); err == nil {
		for _, f := range r.File {
			switch {
			case strings.HasPrefix(f.Name, "word/"):
				return MIMEDocx
			case strings.HasPrefix(f.Name, "xl/"):
				return MIMEXLSX
			case strings.HasPrefix(f.Name, "ppt/"):
				return MIMEPPTX
			}
		}
		return MIMEZip
	}
	switch ext {
	case ".docx":
		return MIMEDocx
	case ".xlsx":
		return MIMEXLSX
	case ".pptx", ".ppsx", ".pptm":
		return MIMEPPTX
	}
	return MIMEZip
}
