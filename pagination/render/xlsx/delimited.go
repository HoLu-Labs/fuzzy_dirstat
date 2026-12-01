package xlsx

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"
)

// LayoutDelimited reads a file in bounded chunks into the same workbook
// collector as ingest. The first pass settles its encoding, which can depend
// on an invalid UTF-8 byte at the very end of a Windows-1252 export.
func LayoutDelimited(ctx context.Context, file io.ReaderAt, size int64, mime string, opts extraction.Options) ([]byte, *extraction.Result, error) {
	file = checkedFile{ctx, file, size}
	reader := io.NewSectionReader(file, 0, size)
	var bom [3]byte
	_, err := io.ReadFull(reader, bom[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, nil, err
	}
	marked := bytes.Equal(bom[:], utf8BOM)
	start := int64(0)
	if marked {
		start = 3
	}
	input := func() io.Reader { return bufio.NewReaderSize(io.NewSectionReader(file, start, size-start), 128<<10) }
	var decoded io.Reader = input()
	if marked {
		decoded = transform.NewReader(decoded, new(replaceInvalidRuns))
	} else {
		_, err := io.Copy(io.Discard, transform.NewReader(input(), encoding.UTF8Validator))
		if errors.Is(err, encoding.ErrInvalidUTF8) {
			decoded = charmap.Windows1252.NewDecoder().Reader(decoded)
		} else if err != nil {
			return nil, nil, err
		}
	}
	wb := newWorkbook(ctx, opts.SpreadsheetCellCap())
	switch mime {
	case MIMECSV:
		rd := bufio.NewReaderSize(decoded, csvSniffBytes+1)
		prefix, err := rd.Peek(csvSniffBytes + 1)
		if err != nil && err != io.EOF {
			return nil, nil, err
		}
		err = readCSVRows(rd, csvDelimiter(prefix), wb)
		if err != nil {
			return nil, nil, err
		}
	case MIMETSV:
		if err := readTSVRows(decoded, wb); err != nil {
			return nil, nil, err
		}
	default:
		return nil, nil, errors.New("expected a delimited spreadsheet")
	}
	if err := wb.finish(); err != nil {
		return nil, nil, err
	}
	pdf, pages, _, _, err := layoutWorkbook(ctx, wb, opts)
	return pdf, pages, err
}

// Each pass must read the complete snapshot length. A file can be
// truncated while scanning, and an ordinary EOF would accept a partial grid.
type checkedFile struct {
	ctx  context.Context
	file io.ReaderAt
	size int64
}

func (f checkedFile) ReadAt(p []byte, off int64) (int, error) {
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := f.file.ReadAt(p, off)
	if err == io.EOF && off+int64(n) < f.size {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// replaceInvalidRuns is the streaming equivalent of bytes.ToValidUTF8 used
// by decodeText for BOM-marked files, including runs across chunk boundaries.
type replaceInvalidRuns struct{ invalid bool }

func (r *replaceInvalidRuns) Reset() { r.invalid = false }

func (r *replaceInvalidRuns) Transform(dst, src []byte, atEOF bool) (written, read int, err error) {
	for read < len(src) {
		if !atEOF && !utf8.FullRune(src[read:]) {
			return written, read, transform.ErrShortSrc
		}
		ch, n := utf8.DecodeRune(src[read:])
		invalid := ch == utf8.RuneError && n == 1
		out := src[read : read+n]
		if invalid {
			if r.invalid {
				read++
				continue
			}
			out = []byte("�")
		}
		if len(dst)-written < len(out) {
			return written, read, transform.ErrShortDst
		}
		written += copy(dst[written:], out)
		read += n
		r.invalid = invalid
	}
	return written, read, nil
}
