// Package cfbtest writes minimal OLE2 compound files for tests: enough of
// the format (version 3, 512-byte sectors, a FAT, a directory, a mini
// stream for streams under 4 KiB) for the readers this service uses to open
// what it writes. Nothing here is used outside tests; the renderers only
// ever read compound files.
package cfbtest

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

// Entry is one stream to write. Storages are implied by the path: a stream
// at ["__recip_version1.0_#00000000", "__substg1.0_3001001F"] creates the
// storage and puts the stream in it.
type Entry struct {
	Path []string
	Data []byte
}

const (
	sectorSize     = 512
	miniSectorSize = 64
	miniCutoff     = 4096
	endOfChain     = 0xFFFFFFFE
	freeSector     = 0xFFFFFFFF
	fatSector      = 0xFFFFFFFD
	noStream       = 0xFFFFFFFF
	dirEntrySize   = 128
)

type node struct {
	name     string
	storage  bool
	data     []byte
	children []*node
	// filled in by layout
	id          uint32
	right       uint32 // next sibling, or noStream
	startSector uint32
}

// Build returns the compound file holding entries. The root CLSID is left
// zero; readers that classify by stream names do not need it.
func Build(entries []Entry) []byte {
	root := &node{name: "Root Entry", storage: true}
	for _, e := range entries {
		cur := root
		for i, name := range e.Path {
			last := i == len(e.Path)-1
			var next *node
			for _, c := range cur.children {
				if c.name == name {
					next = c
					break
				}
			}
			if next == nil {
				next = &node{name: name, storage: !last}
				cur.children = append(cur.children, next)
			}
			if last {
				next.data = e.Data
			}
			cur = next
		}
	}

	// Directory order: root first, then depth-first. Each storage's
	// children are linked as a right-sibling chain from its first child,
	// which every reader accepts in place of a balanced tree.
	var nodes []*node
	var walk func(n *node)
	walk = func(n *node) {
		n.id = uint32(len(nodes))
		n.right = noStream
		nodes = append(nodes, n)
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(root)
	for _, n := range nodes {
		for i := 0; i+1 < len(n.children); i++ {
			n.children[i].right = n.children[i+1].id
		}
	}

	// The mini stream holds every small stream back to back in 64-byte
	// mini sectors; big streams get regular sectors.
	var mini []byte
	var miniFAT []uint32
	var big [][]byte // one regular stream per entry, padded to sectors
	for _, n := range nodes {
		if n.storage || len(n.data) == 0 {
			continue
		}
		if len(n.data) < miniCutoff {
			n.startSector = uint32(len(miniFAT))
			count := (len(n.data) + miniSectorSize - 1) / miniSectorSize
			for i := 0; i < count; i++ {
				if i == count-1 {
					miniFAT = append(miniFAT, endOfChain)
				} else {
					miniFAT = append(miniFAT, uint32(len(miniFAT)+1))
				}
			}
			mini = append(mini, pad(n.data, miniSectorSize)...)
		} else {
			big = append(big, pad(n.data, sectorSize))
		}
	}
	miniFATBytes := pad(uint32s(miniFAT), sectorSize)
	miniBytes := pad(mini, sectorSize)
	dirBytes := pad(make([]byte, dirEntrySize*len(nodes)), sectorSize)

	// Sector plan: FAT sectors, directory, mini FAT, mini stream, then the
	// big streams. The FAT must describe itself, so its size is found by
	// iteration.
	dirSectors := len(dirBytes) / sectorSize
	miniFATSectors := len(miniFATBytes) / sectorSize
	miniSectors := len(miniBytes) / sectorSize
	bigSectors := 0
	for _, b := range big {
		bigSectors += len(b) / sectorSize
	}
	dataSectors := dirSectors + miniFATSectors + miniSectors + bigSectors
	fatSectors := 1
	for (dataSectors+fatSectors)*4 > fatSectors*sectorSize {
		fatSectors++
	}
	total := fatSectors + dataSectors

	fat := make([]uint32, fatSectors*sectorSize/4)
	for i := range fat {
		fat[i] = freeSector
	}
	next := uint32(0)
	chain := func(n int) uint32 {
		start := next
		for i := 0; i < n; i++ {
			if i == n-1 {
				fat[next] = endOfChain
			} else {
				fat[next] = next + 1
			}
			next++
		}
		return start
	}
	for i := 0; i < fatSectors; i++ {
		fat[next] = fatSector
		next++
	}
	dirStart := chain(dirSectors)
	miniFATStart := uint32(endOfChain)
	if miniFATSectors > 0 {
		miniFATStart = chain(miniFATSectors)
	}
	miniStart := uint32(endOfChain)
	if miniSectors > 0 {
		miniStart = chain(miniSectors)
	}
	bigIdx := 0
	for _, n := range nodes {
		if n.storage || len(n.data) < miniCutoff {
			continue
		}
		n.startSector = chain(len(big[bigIdx]) / sectorSize)
		bigIdx++
	}

	// Directory entries.
	for _, n := range nodes {
		e := dirBytes[n.id*dirEntrySize : (n.id+1)*dirEntrySize]
		name := utf16.Encode([]rune(n.name))
		for i, u := range name {
			binary.LittleEndian.PutUint16(e[2*i:], u)
		}
		binary.LittleEndian.PutUint16(e[64:], uint16(2*(len(name)+1)))
		switch {
		case n == root:
			e[66] = 5
		case n.storage:
			e[66] = 1
		default:
			e[66] = 2
		}
		e[67] = 1 // black
		binary.LittleEndian.PutUint32(e[68:], noStream)
		binary.LittleEndian.PutUint32(e[72:], n.right)
		binary.LittleEndian.PutUint32(e[76:], noStream)
		if len(n.children) > 0 {
			binary.LittleEndian.PutUint32(e[76:], n.children[0].id)
		}
		switch {
		case n == root:
			binary.LittleEndian.PutUint32(e[116:], miniStart)
			binary.LittleEndian.PutUint32(e[120:], uint32(len(mini)))
		case !n.storage && len(n.data) > 0:
			binary.LittleEndian.PutUint32(e[116:], n.startSector)
			binary.LittleEndian.PutUint32(e[120:], uint32(len(n.data)))
		default:
			binary.LittleEndian.PutUint32(e[116:], endOfChain)
		}
	}

	// Header.
	h := make([]byte, sectorSize)
	copy(h, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	binary.LittleEndian.PutUint16(h[24:], 0x003E) // minor version
	binary.LittleEndian.PutUint16(h[26:], 0x0003) // major version
	binary.LittleEndian.PutUint16(h[28:], 0xFFFE) // byte order
	binary.LittleEndian.PutUint16(h[30:], 9)      // sector shift
	binary.LittleEndian.PutUint16(h[32:], 6)      // mini sector shift
	binary.LittleEndian.PutUint32(h[44:], uint32(fatSectors))
	binary.LittleEndian.PutUint32(h[48:], dirStart)
	binary.LittleEndian.PutUint32(h[56:], miniCutoff)
	binary.LittleEndian.PutUint32(h[60:], miniFATStart)
	binary.LittleEndian.PutUint32(h[64:], uint32(miniFATSectors))
	binary.LittleEndian.PutUint32(h[68:], endOfChain) // no DIFAT sectors
	for i := 0; i < 109; i++ {
		v := uint32(freeSector)
		if i < fatSectors {
			v = uint32(i)
		}
		binary.LittleEndian.PutUint32(h[76+4*i:], v)
	}

	out := make([]byte, 0, (total+1)*sectorSize)
	out = append(out, h...)
	out = append(out, uint32s(fat)...)
	out = append(out, dirBytes...)
	out = append(out, miniFATBytes...)
	out = append(out, miniBytes...)
	for _, b := range big {
		out = append(out, b...)
	}
	return out
}

func pad(b []byte, to int) []byte {
	rem := len(b) % to
	if rem == 0 {
		return b
	}
	return append(append([]byte{}, b...), make([]byte, to-rem)...)
}

func uint32s(v []uint32) []byte {
	out := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(out[4*i:], x)
	}
	return out
}

// Path is a convenience for spelling a stream path in one string.
func Path(p string) []string { return strings.Split(p, "/") }
