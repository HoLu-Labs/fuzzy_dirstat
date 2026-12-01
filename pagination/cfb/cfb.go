// Package cfb opens the OLE2 compound file container that the legacy Office
// formats share (.doc, .xls, .msg): a small filesystem of storages and
// streams inside one file. The renderers for those formats only ever need to
// find a stream by path and read it whole, so that is all this package
// offers, on top of github.com/richardlehane/mscfb, with the container's
// own failures reported as ErrMalformedDocument.
package cfb

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
	"github.com/richardlehane/mscfb"
)

// Container is an opened compound file.
type Container struct {
	files []*mscfb.File
}

// Open parses the container's header, allocation tables and directory. It
// does not read any stream.
func Open(data []byte) (*Container, error) {
	r, err := mscfb.New(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: compound file: %v", extraction.ErrMalformedDocument, err)
	}
	return &Container{files: r.File}, nil
}

// Entry is one directory entry: a stream or a storage.
type Entry struct {
	// Path is the entry's storage path from the root, ending in its own
	// name. The root storage itself is not listed.
	Path []string
	// Size is the stream's length; zero for a storage.
	Size int64
	// IsStorage is true for a storage (a directory), false for a stream.
	IsStorage bool

	file *mscfb.File
}

// Name is the entry's own name, the last element of Path.
func (e Entry) Name() string { return e.Path[len(e.Path)-1] }

// Entries lists every stream and storage in directory order.
func (c *Container) Entries() []Entry {
	out := make([]Entry, 0, len(c.files))
	for _, f := range c.files {
		out = append(out, c.entry(f))
	}
	return out
}

// Stream returns the stream at path (storage names first, the stream's own
// name last) or false when there is none. Names are compared exactly; the
// formats fix the case of every name this package is asked for.
func (c *Container) Stream(path ...string) (Entry, bool) {
	if len(path) == 0 {
		return Entry{}, false
	}
	for _, f := range c.files {
		if f.FileInfo().IsDir() || len(f.Path) != len(path)-1 || f.Name != path[len(path)-1] {
			continue
		}
		match := true
		for i := range f.Path {
			if f.Path[i] != path[i] {
				match = false
				break
			}
		}
		if match {
			return c.entry(f), true
		}
	}
	return Entry{}, false
}

func (c *Container) entry(f *mscfb.File) Entry {
	path := make([]string, 0, len(f.Path)+1)
	path = append(path, f.Path...)
	path = append(path, f.Name)
	return Entry{Path: path, Size: f.Size, IsStorage: f.FileInfo().IsDir(), file: f}
}

// Read returns the whole stream. A stream longer than limit is refused with
// a DocumentTooLargeError naming subject, so a container that claims a
// gigabyte stream is never buffered.
func (e Entry) Read(limit int64, subject string) ([]byte, error) {
	if e.IsStorage {
		return nil, fmt.Errorf("%w: %s is a storage, not a stream", extraction.ErrMalformedDocument, strings.Join(e.Path, "/"))
	}
	if e.Size > limit {
		return nil, &extraction.DocumentTooLargeError{
			Limit:      extraction.LimitMaxTextBytes,
			LimitValue: limit,
			Observed:   e.Size,
			Subject:    subject,
		}
	}
	if e.Size == 0 {
		return nil, nil
	}
	if _, err := e.file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", extraction.ErrMalformedDocument, strings.Join(e.Path, "/"), err)
	}
	buf := make([]byte, e.Size)
	if _, err := io.ReadFull(e.file, buf); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", extraction.ErrMalformedDocument, strings.Join(e.Path, "/"), err)
	}
	return buf, nil
}
