package pages

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
)

// tiffFrameCount counts frames (IFDs) in a TIFF by walking the IFD chain.
func tiffFrameCount(path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	var header [8]byte
	if _, err := io.ReadFull(f, header[:]); err != nil {
		return 0, fmt.Errorf("%s: short TIFF header: %w", path, err)
	}

	var order binary.ByteOrder
	switch {
	case header[0] == 'I' && header[1] == 'I':
		order = binary.LittleEndian
	case header[0] == 'M' && header[1] == 'M':
		order = binary.BigEndian
	default:
		return 0, fmt.Errorf("%s: not a TIFF (bad byte-order mark)", path)
	}
	if order.Uint16(header[2:4]) != 42 {
		return 0, fmt.Errorf("%s: not a TIFF (bad magic)", path)
	}

	offset := int64(order.Uint32(header[4:8]))
	seen := map[int64]bool{}
	var frames int64
	for offset != 0 {
		if seen[offset] {
			return 0, fmt.Errorf("%s: IFD offset loop", path)
		}
		seen[offset] = true

		var countBuf [2]byte
		if _, err := f.ReadAt(countBuf[:], offset); err != nil {
			return 0, fmt.Errorf("%s: bad IFD at %d: %w", path, offset, err)
		}
		entries := int64(order.Uint16(countBuf[:]))

		var nextBuf [4]byte
		if _, err := f.ReadAt(nextBuf[:], offset+2+entries*12); err != nil {
			return 0, fmt.Errorf("%s: bad IFD chain at %d: %w", path, offset, err)
		}
		frames++
		offset = int64(order.Uint32(nextBuf[:]))
	}
	if frames == 0 {
		return 0, fmt.Errorf("%s: TIFF has no IFDs", path)
	}
	return frames, nil
}
