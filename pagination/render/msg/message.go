package msg

// The Outlook message format (MS-OXMSG). A .msg is a compound file whose
// streams are MAPI properties: a stream named __substg1.0_XXXXYYYY holds
// the variable-length property with id XXXX and type YYYY (001F for a
// UTF-16LE string, 001E for an 8-bit string in the message's code page,
// 0102 for bytes), and the __properties_version1.0 stream holds the
// fixed-size ones (integers, times) as 16-byte entries. Recipients and
// attachments are storages of the same shape, named __recip_version1.0_#N
// and __attach_version1.0_#N.

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/cfb"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination/extraction"
)

// Property ids (PidTag*) and types this renderer reads.
const (
	pidSubject               = 0x0037
	pidClientSubmitTime      = 0x0039
	pidSentRepresentingSMTP  = 0x5D02
	pidSentRepresentingEmail = 0x0065
	pidSentRepresentingName  = 0x0042
	pidSenderName            = 0x0C1A
	pidSenderEmail           = 0x0C1F
	pidSenderSMTP            = 0x5D01
	pidDisplayBcc            = 0x0E02
	pidDisplayCc             = 0x0E03
	pidDisplayTo             = 0x0E04
	pidMessageDeliveryTime   = 0x0E06
	pidBody                  = 0x1000
	pidRTFCompressed         = 0x1009
	pidHTML                  = 0x1013
	pidRecipientType         = 0x0C15
	pidDisplayName           = 0x3001
	pidEmailAddress          = 0x3003
	pidSMTPAddress           = 0x39FE
	pidAttachMethod          = 0x3705
	pidAttachFilename        = 0x3704
	pidAttachLongFilename    = 0x3707
	pidMessageCodepage       = 0x3FFD
	pidInternetCodepage      = 0x3FDE

	ptLong    = 0x0003
	ptSystime = 0x0040
	ptString8 = 0x001E
	ptUnicode = 0x001F
	ptBinary  = 0x0102

	recipientTo  = 1
	recipientCc  = 2
	recipientBcc = 3

	attachEmbeddedMessage = 5

	recipPrefix  = "__recip_version1.0_#"
	attachPrefix = "__attach_version1.0_#"
	propsStream  = "__properties_version1.0"
)

// message is what the renderer lays out.
type message struct {
	subject  string
	from     string
	to       []string
	cc       []string
	bcc      []string
	date     time.Time
	attached []string
	// body is the plain-text body; html the HTML body when there is no
	// plain one. bodyKind names which was used ("text", "html", "rtf",
	// "none") for the warning the renderer adds.
	body     string
	html     []byte
	bodyKind string
}

// object is a message, recipient or attachment: the storage its
// properties live in.
type object struct {
	c        *cfb.Container
	path     []string // storage path; empty for the message itself
	codePage uint16
	limit    int64
}

// parse reads the message's headers, recipients, attachment names and
// body.
func parse(c *cfb.Container, limit int64) (*message, error) {
	if _, ok := c.Stream(propsStream); !ok {
		return nil, fmt.Errorf("%w: no MAPI property stream", extraction.ErrMalformedDocument)
	}
	top := &object{c: c, codePage: 1252, limit: limit}
	if cp, ok := top.long(pidInternetCodepage); ok && cp > 0 {
		top.codePage = uint16(cp)
	} else if cp, ok := top.long(pidMessageCodepage); ok && cp > 0 {
		top.codePage = uint16(cp)
	}
	m := &message{}
	var err error
	if m.subject, err = top.text(pidSubject); err != nil {
		return nil, err
	}
	if m.from, err = top.sender(); err != nil {
		return nil, err
	}
	if t, ok := top.systime(pidClientSubmitTime); ok {
		m.date = t
	} else if t, ok := top.systime(pidMessageDeliveryTime); ok {
		m.date = t
	}

	// Recipients from their storages, in number order; the display
	// strings the message carries are the fallback.
	recips, attaches := top.children()
	for _, r := range recips {
		name, err := r.text(pidDisplayName)
		if err != nil {
			return nil, err
		}
		addr, err := r.text(pidSMTPAddress)
		if err != nil {
			return nil, err
		}
		if addr == "" {
			if addr, err = r.text(pidEmailAddress); err != nil {
				return nil, err
			}
		}
		kind, _ := r.long(pidRecipientType)
		entry := mailbox(name, addr)
		switch kind {
		case recipientCc:
			m.cc = append(m.cc, entry)
		case recipientBcc:
			m.bcc = append(m.bcc, entry)
		default:
			m.to = append(m.to, entry)
		}
	}
	if len(recips) == 0 {
		for _, f := range []struct {
			pid  uint16
			dest *[]string
		}{{pidDisplayTo, &m.to}, {pidDisplayCc, &m.cc}, {pidDisplayBcc, &m.bcc}} {
			s, err := top.text(f.pid)
			if err != nil {
				return nil, err
			}
			if s != "" {
				*f.dest = []string{s}
			}
		}
	}
	for _, a := range attaches {
		name := ""
		for _, pid := range []uint16{pidAttachLongFilename, pidAttachFilename, pidDisplayName} {
			if name, err = a.text(pid); err != nil {
				return nil, err
			}
			if name != "" {
				break
			}
		}
		if method, _ := a.long(pidAttachMethod); method == attachEmbeddedMessage {
			if name == "" {
				name = "(attached message)"
			} else {
				name += " (attached message)"
			}
		}
		if name == "" {
			name = "(unnamed)"
		}
		m.attached = append(m.attached, name)
	}

	// The body: plain text when the message has it, else HTML, else the
	// compressed RTF that this renderer does not decode.
	if m.body, err = top.text(pidBody); err != nil {
		return nil, err
	}
	switch {
	case m.body != "":
		m.bodyKind = "text"
	default:
		html, err := top.bytes(pidHTML)
		if err != nil {
			return nil, err
		}
		switch {
		case len(html) > 0:
			m.html, m.bodyKind = html, "html"
		case top.has(pidRTFCompressed):
			m.bodyKind = "rtf"
		default:
			m.bodyKind = "none"
		}
	}
	return m, nil
}

// mailbox spells a recipient as "Name <address>", or whichever part exists.
func mailbox(name, addr string) string {
	name, addr = strings.TrimSpace(name), strings.TrimSpace(addr)
	switch {
	case name == "":
		return addr
	case addr == "" || strings.EqualFold(name, addr):
		return name
	}
	return name + " <" + addr + ">"
}

// sender spells the From line: the sender's name with the SMTP address
// when the message carries one (an Exchange address is not shown).
func (o *object) sender() (string, error) {
	name, err := o.text(pidSenderName)
	if err != nil {
		return "", err
	}
	if name == "" {
		if name, err = o.text(pidSentRepresentingName); err != nil {
			return "", err
		}
	}
	addr := ""
	for _, pid := range []uint16{pidSenderSMTP, pidSentRepresentingSMTP, pidSenderEmail, pidSentRepresentingEmail} {
		s, err := o.text(pid)
		if err != nil {
			return "", err
		}
		if strings.Contains(s, "@") {
			addr = s
			break
		}
	}
	return mailbox(name, addr), nil
}

// children lists the recipient and attachment storages directly under
// this object, each in its numbered order.
func (o *object) children() (recips, attaches []*object) {
	seen := map[string]bool{}
	for _, e := range o.c.Entries() {
		if !e.IsStorage || len(e.Path) != len(o.path)+1 || !hasPrefix(e.Path, o.path) {
			continue
		}
		name := e.Name()
		if seen[name] {
			continue
		}
		seen[name] = true
		child := &object{c: o.c, path: e.Path, codePage: o.codePage, limit: o.limit}
		switch {
		case strings.HasPrefix(name, recipPrefix):
			recips = append(recips, child)
		case strings.HasPrefix(name, attachPrefix):
			attaches = append(attaches, child)
		}
	}
	byNumber := func(objs []*object) {
		sort.SliceStable(objs, func(i, j int) bool {
			return objs[i].path[len(objs[i].path)-1] < objs[j].path[len(objs[j].path)-1]
		})
	}
	byNumber(recips)
	byNumber(attaches)
	return recips, attaches
}

func hasPrefix(path, prefix []string) bool {
	if len(path) < len(prefix) {
		return false
	}
	for i := range prefix {
		if path[i] != prefix[i] {
			return false
		}
	}
	return true
}

func (o *object) stream(pid, typ uint16) (cfb.Entry, bool) {
	path := append(append([]string{}, o.path...), fmt.Sprintf("__substg1.0_%04X%04X", pid, typ))
	return o.c.Stream(path...)
}

func (o *object) has(pid uint16) bool {
	for _, typ := range []uint16{ptUnicode, ptString8, ptBinary} {
		if _, ok := o.stream(pid, typ); ok {
			return true
		}
	}
	return false
}

// text returns a string property, from its UTF-16 stream or its 8-bit one.
func (o *object) text(pid uint16) (string, error) {
	if e, ok := o.stream(pid, ptUnicode); ok {
		b, err := e.Read(o.limit, e.Name())
		if err != nil {
			return "", err
		}
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		}
		return strings.TrimRight(string(utf16.Decode(u)), "\x00"), nil
	}
	if e, ok := o.stream(pid, ptString8); ok {
		b, err := e.Read(o.limit, e.Name())
		if err != nil {
			return "", err
		}
		s, err := cfb.CodePageDecoder(o.codePage).Bytes(b)
		if err != nil {
			s = b
		}
		return strings.TrimRight(string(s), "\x00"), nil
	}
	return "", nil
}

// bytes returns a binary property.
func (o *object) bytes(pid uint16) ([]byte, error) {
	e, ok := o.stream(pid, ptBinary)
	if !ok {
		return nil, nil
	}
	return e.Read(o.limit, e.Name())
}

// fixed returns the 8-byte value of a fixed-size property from the
// properties stream, whose header is 32 bytes on the message and 8 on a
// recipient or attachment.
func (o *object) fixed(pid, typ uint16) ([]byte, bool) {
	path := append(append([]string{}, o.path...), propsStream)
	e, ok := o.c.Stream(path...)
	if !ok {
		return nil, false
	}
	b, err := e.Read(o.limit, propsStream)
	if err != nil {
		return nil, false
	}
	header := 8
	if len(o.path) == 0 {
		header = 32
	}
	for p := header; p+16 <= len(b); p += 16 {
		if binary.LittleEndian.Uint16(b[p:]) == typ && binary.LittleEndian.Uint16(b[p+2:]) == pid {
			return b[p+8 : p+16], true
		}
	}
	return nil, false
}

func (o *object) long(pid uint16) (int32, bool) {
	v, ok := o.fixed(pid, ptLong)
	if !ok {
		return 0, false
	}
	return int32(binary.LittleEndian.Uint32(v)), true
}

// systime returns a FILETIME property (100 ns ticks since 1601) as a time.
func (o *object) systime(pid uint16) (time.Time, bool) {
	v, ok := o.fixed(pid, ptSystime)
	if !ok {
		return time.Time{}, false
	}
	ticks := int64(binary.LittleEndian.Uint64(v))
	if ticks <= 0 {
		return time.Time{}, false
	}
	const epochDiff = 116444736000000000 // ticks between 1601-01-01 and 1970-01-01
	return time.Unix(0, (ticks-epochDiff)*100).UTC(), true
}
