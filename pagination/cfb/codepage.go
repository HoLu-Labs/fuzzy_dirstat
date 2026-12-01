package cfb

import (
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

// CodePageDecoder maps a Windows code page number (an Excel CODEPAGE
// record, an Outlook message's PidTagInternetCodepage) to a decoder for
// the 8-bit strings the legacy Office formats store in it. Unknown pages
// read as Windows-1252, the page most of them were written in.
func CodePageDecoder(cp uint16) *encoding.Decoder {
	var enc encoding.Encoding
	switch cp {
	case 437:
		enc = charmap.CodePage437
	case 850:
		enc = charmap.CodePage850
	case 852:
		enc = charmap.CodePage852
	case 866:
		enc = charmap.CodePage866
	case 932:
		enc = japanese.ShiftJIS
	case 936:
		enc = simplifiedchinese.GBK
	case 949:
		enc = korean.EUCKR
	case 950:
		enc = traditionalchinese.Big5
	case 1250:
		enc = charmap.Windows1250
	case 1251:
		enc = charmap.Windows1251
	case 1253:
		enc = charmap.Windows1253
	case 1254:
		enc = charmap.Windows1254
	case 1255:
		enc = charmap.Windows1255
	case 1256:
		enc = charmap.Windows1256
	case 1257:
		enc = charmap.Windows1257
	case 1258:
		enc = charmap.Windows1258
	case 10000:
		enc = charmap.Macintosh
	default:
		enc = charmap.Windows1252
	}
	return enc.NewDecoder()
}
