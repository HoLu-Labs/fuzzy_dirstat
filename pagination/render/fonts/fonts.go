// Package fonts provides the TrueType faces the renderers write with. They
// come from the Go font family shipped inside golang.org/x/image (already a
// dependency), so the repository carries no font binaries and a rendered
// display PDF still embeds real Unicode glyphs (Latin, Greek, Cyrillic)
// without any font on the host.
package fonts

import (
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
)

// Sans is the proportional face (Go Regular).
var Sans = goregular.TTF

// Mono is the fixed-pitch face (Go Mono).
var Mono = gomono.TTF
