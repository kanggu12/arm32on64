// Package axml reads and edits Android binary XML, the compiled form of
// AndroidManifest.xml inside an APK, without decompiling the app.
//
// A document is a string pool, a resource map and a list of nodes. Android finds an
// android: attribute by the resource ID its name string maps to, so edits keep three
// rules: a new attribute name goes at the end of the string pool with its ID set in the
// resource map (no existing index moves), attributes stay sorted by resource ID, and an
// element's id, class and style positions follow its attributes.
package axml

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Chunk types of a binary XML document.
const (
	typeStringPool   = 0x0001
	typeXML          = 0x0003
	typeStartElement = 0x0102
	typeEndElement   = 0x0103
	typeResourceMap  = 0x0180
)

// NoIndex is the string index that means "none".
const NoIndex = 0xFFFFFFFF

// AndroidNS is the namespace of android: attributes.
const AndroidNS = "http://schemas.android.com/apk/res/android"

// The value types an attribute can carry (Res_value::dataType).
const (
	TypeReference = 0x01 // a resource ID, such as @string/app_name
	TypeString    = 0x03 // an index into the string pool
	TypeIntDec    = 0x10 // a decimal integer
	TypeIntHex    = 0x11 // a hexadecimal integer
	TypeBoolean   = 0x12 // 0 for false, any other value for true
)

// The resource IDs of the android: attributes this tool reads or writes.
const (
	AttrTheme             = 0x01010000
	AttrLabel             = 0x01010001
	AttrIcon              = 0x01010002
	AttrName              = 0x01010003
	AttrPermission        = 0x01010006
	AttrHasCode           = 0x0101000c
	AttrDebuggable        = 0x0101000f
	AttrExported          = 0x01010010
	AttrExcludeRecents    = 0x01010017
	AttrAuthorities       = 0x01010018
	AttrInitOrder         = 0x0101001a
	AttrOrientation       = 0x0101001e
	AttrConfigChanges     = 0x0101001f
	AttrValue             = 0x01010024
	AttrMinSdkVersion     = 0x0101020c
	AttrVersionCode       = 0x0101021b
	AttrVersionName       = 0x0101021c
	AttrTargetSdkVersion  = 0x01010270
	AttrNoHistory         = 0x0101022d
	AttrBackupAgent       = 0x0101027f
	AttrHardwareAccel     = 0x010102d3
	AttrFullBackupOnly    = 0x01010473
	AttrMultiArch         = 0x0101048e
	AttrExtractNativeLibs = 0x010104ea
	AttrFullBackupContent = 0x010104eb
	AttrUse32bitAbi       = 0x01010515
	AttrIsSplitRequired   = 0x01010591
	AttrRequiredSplits    = 0x0101064e
	AttrRoundIcon         = 0x0101052c
)

// attrNames are the names written for the attributes above when a document does not
// have them yet. Android goes by the ID; the name is for people and tools.
var attrNames = map[uint32]string{
	AttrLabel: "label", AttrIcon: "icon", AttrName: "name", AttrPermission: "permission", AttrHasCode: "hasCode",
	AttrDebuggable: "debuggable", AttrExported: "exported", AttrAuthorities: "authorities",
	AttrInitOrder: "initOrder", AttrValue: "value", AttrMinSdkVersion: "minSdkVersion",
	AttrVersionCode: "versionCode", AttrVersionName: "versionName",
	AttrTargetSdkVersion: "targetSdkVersion", AttrMultiArch: "multiArch",
	AttrExtractNativeLibs: "extractNativeLibs", AttrUse32bitAbi: "use32bitAbi",
	AttrRoundIcon: "roundIcon", AttrBackupAgent: "backupAgent", AttrFullBackupOnly: "fullBackupOnly",
	AttrTheme: "theme", AttrExcludeRecents: "excludeFromRecents", AttrOrientation: "screenOrientation",
	AttrConfigChanges: "configChanges", AttrNoHistory: "noHistory", AttrHardwareAccel: "hardwareAccelerated",
}

// Attr is one attribute of an element.
type Attr struct {
	NS    uint32 // the namespace's string index, NoIndex for none
	Name  uint32 // the name's string index; its resource ID is in the resource map
	Raw   uint32 // the text as written, a string index, NoIndex when it was compiled to a value
	Type  uint8  // the value's type: one of the Type constants
	Data  uint32 // the value: a string index, a number, a boolean or a resource ID
	extra []byte // bytes past the standard 20 an attribute record had, kept as they were
}

// Node is one chunk of the document's tree. Start elements are parsed into fields;
// every other chunk is kept as its bytes.
type Node struct {
	Type    uint16 // the chunk type
	Line    uint32 // the line in the source file, for messages
	Comment uint32 // a comment's string index, NoIndex for none
	// The fields below are set for start and end elements.
	NS, Name uint32
	// The fields below are set for start elements.
	Attrs                           []Attr
	IDIndex, ClassIndex, StyleIndex uint16 // 1-based positions of special attributes, 0 for none
	raw                             []byte // the whole chunk, for chunks that are not start elements
}

// Document is a parsed binary XML file.
type Document struct {
	Strings      []string // the string pool
	ResIDs       []uint32 // the resource map: ResIDs[i] is the ID of the attribute named Strings[i]
	Nodes        []*Node  // the tree's chunks, in order
	utf8         bool     // whether the pool stores UTF-8 (else UTF-16)
	poolFlags    uint32   // the pool's flags as read
	styleOffsets []uint32 // the pool's style offsets, kept as they were
	styles       []byte   // the pool's style data, kept as it was
	headerSize   uint16   // the document header's size, normally 8
}

// Parse reads a binary XML document.
func Parse(data []byte) (*Document, error) {
	// The document header: type, header size and total size.
	if len(data) < 8 {
		return nil, errors.New("not a binary XML document: too short")
	}
	typ, hsize, size := binary.LittleEndian.Uint16(data), binary.LittleEndian.Uint16(data[2:]), binary.LittleEndian.Uint32(data[4:])
	if typ != typeXML || int(size) > len(data) || hsize < 8 {
		return nil, errors.New("not a binary XML document")
	}
	d := &Document{headerSize: hsize}
	at := int(hsize)
	// Chunks run to the size the header gives; trailing bytes past it are ignored.
	end := int(size)
	for at+8 <= end {
		ctype := binary.LittleEndian.Uint16(data[at:])
		chsize := int(binary.LittleEndian.Uint16(data[at+2:]))
		csize := int(binary.LittleEndian.Uint32(data[at+4:]))
		// A chunk that runs past the document, or claims less than its header, is damage.
		if csize < 8 || at+csize > end || chsize > csize {
			return nil, fmt.Errorf("damaged chunk at byte %d", at)
		}
		chunk := data[at : at+csize]
		switch ctype {
		case typeStringPool:
			if err := d.parsePool(chunk); err != nil {
				return nil, err
			}
		case typeResourceMap:
			// After its 8-byte header, one 32-bit ID per string.
			for i := chsize; i+4 <= csize; i += 4 {
				d.ResIDs = append(d.ResIDs, binary.LittleEndian.Uint32(chunk[i:]))
			}
		case typeStartElement:
			n, err := parseStart(chunk, chsize)
			if err != nil {
				return nil, fmt.Errorf("element at byte %d: %w", at, err)
			}
			d.Nodes = append(d.Nodes, n)
		default:
			// Namespaces, end elements and text are kept as they are.
			n := &Node{Type: ctype, raw: append([]byte(nil), chunk...)}
			// An end element's namespace and name, for matching it to its start.
			if ctype == typeEndElement && chsize >= 16 && csize >= chsize+8 {
				n.NS = binary.LittleEndian.Uint32(chunk[chsize:])
				n.Name = binary.LittleEndian.Uint32(chunk[chsize+4:])
			}
			d.Nodes = append(d.Nodes, n)
		}
		at += csize
	}
	if d.Strings == nil && len(d.Nodes) > 0 {
		return nil, errors.New("binary XML without a string pool")
	}
	return d, nil
}

// parseStart reads a start element chunk.
func parseStart(chunk []byte, hsize int) (*Node, error) {
	// The node header (line, comment) then the element's 20-byte extension.
	if hsize < 16 || len(chunk) < hsize+20 {
		return nil, errors.New("too short")
	}
	n := &Node{
		Type:    typeStartElement,
		Line:    binary.LittleEndian.Uint32(chunk[8:]),
		Comment: binary.LittleEndian.Uint32(chunk[12:]),
	}
	ext := chunk[hsize:]
	n.NS = binary.LittleEndian.Uint32(ext[0:])
	n.Name = binary.LittleEndian.Uint32(ext[4:])
	attrStart := int(binary.LittleEndian.Uint16(ext[8:]))
	attrSize := int(binary.LittleEndian.Uint16(ext[10:]))
	count := int(binary.LittleEndian.Uint16(ext[12:]))
	n.IDIndex = binary.LittleEndian.Uint16(ext[14:])
	n.ClassIndex = binary.LittleEndian.Uint16(ext[16:])
	n.StyleIndex = binary.LittleEndian.Uint16(ext[18:])
	// Every attribute record has at least the 20 standard bytes.
	if count > 0 && attrSize < 20 {
		return nil, fmt.Errorf("attribute records of %d bytes", attrSize)
	}
	for i := 0; i < count; i++ {
		a := attrStart + i*attrSize
		if a+attrSize > len(ext) {
			return nil, errors.New("attributes run past the element")
		}
		r := ext[a : a+attrSize]
		n.Attrs = append(n.Attrs, Attr{
			NS:    binary.LittleEndian.Uint32(r[0:]),
			Name:  binary.LittleEndian.Uint32(r[4:]),
			Raw:   binary.LittleEndian.Uint32(r[8:]),
			Type:  r[15],
			Data:  binary.LittleEndian.Uint32(r[16:]),
			extra: append([]byte(nil), r[20:]...),
		})
	}
	return n, nil
}

// ErrPoolTooLarge is a string pool whose strings would come to far more than the bytes it has: its offsets lead to the
// same text, or into one another's, over and over. Android reads such a pool one string at a time, and an app's own pools
// hold each string once, so only a file made to fill the memory of whoever reads it has one.
var ErrPoolTooLarge = errors.New("its strings would come to far more than the room they take, which no app's do: the file is damaged, or made to fill the memory")

// poolMost is how many bytes the strings of a pool of that size may be read from together: an app's pool holds each of
// its strings once, so that what it reads comes to its size at the most, and the rest is room to spare.
func poolMost(size int) int { return 4*size + 64<<10 }

// Pool is a string pool read one string at a time, as Android reads it: for a resource table, of which only a few strings
// are ever wanted. It is not for several goroutines at once.
type Pool struct {
	chunk  []byte // the pool's bytes
	starts []byte // the offsets of the strings, 4 bytes each
	base   int    // where the strings' offsets count from
	utf8   bool   // the strings are UTF-8, not UTF-16
	spent  int    // the bytes of text read so far, which poolMost bounds
}

// NewPool reads a string pool chunk's header, and none of its strings.
func NewPool(chunk []byte) (*Pool, error) {
	if len(chunk) < 28 {
		return nil, errors.New("damaged string pool")
	}
	hsize := int(binary.LittleEndian.Uint16(chunk[2:]))
	// Counted as 64-bit numbers: a count near 2^32 must not wrap round on a 32-bit computer.
	count := int64(binary.LittleEndian.Uint32(chunk[8:]))
	styleCount := int64(binary.LittleEndian.Uint32(chunk[12:]))
	// The offsets follow the header: strings first, then styles.
	if int64(hsize)+4*(count+styleCount) > int64(len(chunk)) {
		return nil, errors.New("damaged string pool: offsets past its end")
	}
	return &Pool{chunk: chunk, starts: chunk[hsize : hsize+4*int(count)], base: int(binary.LittleEndian.Uint32(chunk[20:])),
		utf8: binary.LittleEndian.Uint32(chunk[16:])&0x100 != 0}, nil
}

// Len is the number of strings.
func (p *Pool) Len() int { return len(p.starts) / 4 }

// Get reads string i. Strings read from far more bytes than the pool holds, one by one or
// the same ones many times over, end in ErrPoolTooLarge.
func (p *Pool) Get(i int) (string, error) {
	if i < 0 || i >= p.Len() {
		return "", errors.New("no such string")
	}
	off := p.base + int(binary.LittleEndian.Uint32(p.starts[4*i:]))
	start, size, err := stringAt(p.chunk, off, p.utf8)
	if err != nil {
		return "", err
	}
	// Counted before it is decoded: what a string takes as text goes with the bytes it has.
	if p.spent += size; p.spent > poolMost(len(p.chunk)) {
		return "", ErrPoolTooLarge
	}
	if p.utf8 {
		return decodeModified(p.chunk[start : start+size]), nil
	}
	return decodeUTF16(p.chunk[start : start+size]), nil
}

// parsePool reads the string pool, every string of it: a manifest's are all needed to write it again.
func (d *Document) parsePool(chunk []byte) error {
	pool, err := NewPool(chunk)
	if err != nil {
		return err
	}
	hsize := int(binary.LittleEndian.Uint16(chunk[2:]))
	count := pool.Len()
	styleCount := int(binary.LittleEndian.Uint32(chunk[12:]))
	d.poolFlags = binary.LittleEndian.Uint32(chunk[16:])
	stylesStart := int(binary.LittleEndian.Uint32(chunk[24:]))
	d.utf8 = pool.utf8
	d.Strings = make([]string, count)
	for i := 0; i < count; i++ {
		// Together they stay near what the pool holds, or the pool is refused.
		s, err := pool.Get(i)
		if errors.Is(err, ErrPoolTooLarge) {
			return err
		}
		if err != nil {
			return fmt.Errorf("string %d: %w", i, err)
		}
		d.Strings[i] = s
	}
	for i := 0; i < styleCount; i++ {
		d.styleOffsets = append(d.styleOffsets, binary.LittleEndian.Uint32(chunk[hsize+4*(count+i):]))
	}
	// Style data runs from its start to the end of the chunk.
	if styleCount > 0 && stylesStart > 0 && stylesStart <= len(chunk) {
		d.styles = append([]byte(nil), chunk[stylesStart:]...)
	}
	return nil
}

// readString reads one pool string at off.
func readString(chunk []byte, off int, isUTF8 bool) (string, error) {
	start, size, err := stringAt(chunk, off, isUTF8)
	if err != nil {
		return "", err
	}
	if isUTF8 {
		return decodeModified(chunk[start : start+size]), nil
	}
	return decodeUTF16(chunk[start : start+size]), nil
}

// stringAt finds the bytes of the pool string at off, after its length: where they start, and how many there are.
func stringAt(chunk []byte, off int, isUTF8 bool) (int, int, error) {
	if off < 0 || off >= len(chunk) {
		return 0, 0, errors.New("offset past the pool")
	}
	if isUTF8 {
		// The length in UTF-16 units, then in bytes, each one or two bytes long.
		_, n1 := utf8Len(chunk, off)
		blen, n2 := utf8Len(chunk, off+n1)
		start := off + n1 + n2
		if n1 == 0 || n2 == 0 || start+blen > len(chunk) {
			return 0, 0, errors.New("string runs past the pool")
		}
		return start, blen, nil
	}
	// UTF-16: the length in units, one or two 16-bit words, then the units.
	if off+2 > len(chunk) {
		return 0, 0, errors.New("string runs past the pool")
	}
	n := int(binary.LittleEndian.Uint16(chunk[off:]))
	start := off + 2
	if n&0x8000 != 0 {
		if off+4 > len(chunk) {
			return 0, 0, errors.New("string runs past the pool")
		}
		n = (n&0x7FFF)<<16 | int(binary.LittleEndian.Uint16(chunk[off+2:]))
		start = off + 4
	}
	if start+2*n > len(chunk) {
		return 0, 0, errors.New("string runs past the pool")
	}
	return start, 2 * n, nil
}

// decodeUTF16 reads little-endian UTF-16 as utf16.Decode does, a surrogate without its pair becoming U+FFFD, straight
// into the string: no copy of the units, and no slice of runes four times their size.
func decodeUTF16(b []byte) string {
	var out strings.Builder
	// Each unit is a byte of UTF-8 at least: room for all of them at once, in the common case.
	out.Grow(len(b) / 2)
	for i := 0; i+1 < len(b); i += 2 {
		u := rune(binary.LittleEndian.Uint16(b[i:]))
		if utf16.IsSurrogate(u) {
			// A pair is one character; anything else in its place is none.
			if i+3 < len(b) {
				if r := utf16.DecodeRune(u, rune(binary.LittleEndian.Uint16(b[i+2:]))); r != utf8.RuneError {
					out.WriteRune(r)
					i += 2
					continue
				}
			}
			u = utf8.RuneError
		}
		out.WriteRune(u)
	}
	return out.String()
}

// decodeModified reads the UTF-8 of a string pool, which is Java's: a character past
// U+FFFF, an emoji above all, is two surrogates of three bytes each, and NUL is two bytes.
// Plain UTF-8, as older tools write it, reads the same. What is neither becomes U+FFFD.
func decodeModified(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var units []uint16
	for len(b) > 0 {
		// A surrogate: 1110 1101, 101x xxxx, 10xx xxxx. Pairs are joined below.
		if len(b) >= 3 && b[0] == 0xED && b[1]&0xE0 == 0xA0 && b[2]&0xC0 == 0x80 {
			units = append(units, 0xD000|uint16(b[1]&0x3F)<<6|uint16(b[2]&0x3F))
			b = b[3:]
			continue
		}
		if len(b) >= 2 && b[0] == 0xC0 && b[1] == 0x80 {
			units = append(units, 0)
			b = b[2:]
			continue
		}
		r, n := utf8.DecodeRune(b)
		units = utf16.AppendRune(units, r)
		b = b[n:]
	}
	return string(utf16.Decode(units))
}

// encodeModified writes the UTF-8 decodeModified reads, as Android's own tools do.
func encodeModified(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		switch {
		case u == 0:
			b = append(b, 0xC0, 0x80)
		case u >= 0xD800 && u < 0xE000:
			b = append(b, 0xED, 0x80|byte(u>>6)&0x3F, 0x80|byte(u)&0x3F)
		default:
			b = utf8.AppendRune(b, rune(u))
		}
	}
	return b
}

// utf8Len reads a UTF-8 pool length: one byte, or two with the top bit set on the first.
// It returns the length and how many bytes it took (0 when out of range).
func utf8Len(chunk []byte, at int) (int, int) {
	if at >= len(chunk) {
		return 0, 0
	}
	n := int(chunk[at])
	if n&0x80 == 0 {
		return n, 1
	}
	if at+1 >= len(chunk) {
		return 0, 0
	}
	return (n&0x7F)<<8 | int(chunk[at+1]), 2
}

// Bytes writes the document back to binary XML.
func (d *Document) Bytes() ([]byte, error) {
	var body bytes.Buffer
	pool, err := d.poolBytes()
	if err != nil {
		return nil, err
	}
	body.Write(pool)
	// The resource map: its header, then one ID per string it covers.
	if len(d.ResIDs) > 0 {
		var h [8]byte
		binary.LittleEndian.PutUint16(h[0:], typeResourceMap)
		binary.LittleEndian.PutUint16(h[2:], 8)
		binary.LittleEndian.PutUint32(h[4:], uint32(8+4*len(d.ResIDs)))
		body.Write(h[:])
		for _, id := range d.ResIDs {
			binary.Write(&body, binary.LittleEndian, id)
		}
	}
	for _, n := range d.Nodes {
		if n.Type != typeStartElement {
			body.Write(n.raw)
			continue
		}
		body.Write(n.startBytes())
	}
	// The document header, with the header size it was read with.
	head := make([]byte, d.headerSize)
	binary.LittleEndian.PutUint16(head[0:], typeXML)
	binary.LittleEndian.PutUint16(head[2:], d.headerSize)
	binary.LittleEndian.PutUint32(head[4:], uint32(int(d.headerSize)+body.Len()))
	return append(head, body.Bytes()...), nil
}

// startBytes writes a start element chunk.
func (n *Node) startBytes() []byte {
	// Every attribute is written with the same record size, the largest one read.
	attrSize := 20
	for _, a := range n.Attrs {
		if 20+len(a.extra) > attrSize {
			attrSize = 20 + len(a.extra)
		}
	}
	size := 16 + 20 + attrSize*len(n.Attrs)
	b := make([]byte, size)
	binary.LittleEndian.PutUint16(b[0:], typeStartElement)
	binary.LittleEndian.PutUint16(b[2:], 16)
	binary.LittleEndian.PutUint32(b[4:], uint32(size))
	binary.LittleEndian.PutUint32(b[8:], n.Line)
	binary.LittleEndian.PutUint32(b[12:], n.Comment)
	ext := b[16:]
	binary.LittleEndian.PutUint32(ext[0:], n.NS)
	binary.LittleEndian.PutUint32(ext[4:], n.Name)
	binary.LittleEndian.PutUint16(ext[8:], 20)
	binary.LittleEndian.PutUint16(ext[10:], uint16(attrSize))
	binary.LittleEndian.PutUint16(ext[12:], uint16(len(n.Attrs)))
	binary.LittleEndian.PutUint16(ext[14:], n.IDIndex)
	binary.LittleEndian.PutUint16(ext[16:], n.ClassIndex)
	binary.LittleEndian.PutUint16(ext[18:], n.StyleIndex)
	for i, a := range n.Attrs {
		r := ext[20+i*attrSize:]
		binary.LittleEndian.PutUint32(r[0:], a.NS)
		binary.LittleEndian.PutUint32(r[4:], a.Name)
		binary.LittleEndian.PutUint32(r[8:], a.Raw)
		// The typed value: its size (8), a zero, its type and its data.
		binary.LittleEndian.PutUint16(r[12:], 8)
		r[14] = 0
		r[15] = a.Type
		binary.LittleEndian.PutUint32(r[16:], a.Data)
		copy(r[20:], a.extra)
	}
	return b
}

// poolBytes writes the string pool. New strings break any sort order the pool had, so
// the sorted flag is cleared.
func (d *Document) poolBytes() ([]byte, error) {
	var data bytes.Buffer
	offsets := make([]uint32, len(d.Strings))
	for i, s := range d.Strings {
		offsets[i] = uint32(data.Len())
		if err := encodeString(&data, s, d.utf8); err != nil {
			return nil, err
		}
	}
	// String data is padded to four bytes.
	for data.Len()%4 != 0 {
		data.WriteByte(0)
	}
	const hsize = 28
	stringsStart := hsize + 4*len(d.Strings) + 4*len(d.styleOffsets)
	stylesStart := 0
	if len(d.styleOffsets) > 0 {
		stylesStart = stringsStart + data.Len()
	}
	size := stringsStart + data.Len() + len(d.styles)
	// The flags say the encoding the strings were just written in.
	flags := d.poolFlags &^ 0x1
	if d.utf8 {
		flags |= 0x100
	} else {
		flags &^= 0x100
	}
	var b bytes.Buffer
	for _, v := range []any{
		uint16(typeStringPool), uint16(hsize), uint32(size), uint32(len(d.Strings)),
		uint32(len(d.styleOffsets)), flags, uint32(stringsStart), uint32(stylesStart),
	} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	binary.Write(&b, binary.LittleEndian, offsets)
	binary.Write(&b, binary.LittleEndian, d.styleOffsets)
	b.Write(data.Bytes())
	b.Write(d.styles)
	return b.Bytes(), nil
}

// encodeString writes one pool string with its lengths and terminator.
func encodeString(w *bytes.Buffer, s string, isUTF8 bool) error {
	units := utf16.Encode([]rune(s))
	if isUTF8 {
		b := encodeModified(s)
		// Each length fits in 15 bits.
		if len(units) > 0x7FFF || len(b) > 0x7FFF {
			return fmt.Errorf("string of %d bytes is too long for the pool", len(b))
		}
		writeLen8 := func(n int) {
			if n < 0x80 {
				w.WriteByte(byte(n))
				return
			}
			w.WriteByte(byte(0x80 | n>>8))
			w.WriteByte(byte(n))
		}
		writeLen8(len(units))
		writeLen8(len(b))
		w.Write(b)
		w.WriteByte(0)
		return nil
	}
	n := len(units)
	if n >= 0x8000 {
		binary.Write(w, binary.LittleEndian, uint16(0x8000|n>>16))
		binary.Write(w, binary.LittleEndian, uint16(n))
	} else {
		binary.Write(w, binary.LittleEndian, uint16(n))
	}
	binary.Write(w, binary.LittleEndian, units)
	w.Write([]byte{0, 0})
	return nil
}

// Str returns the pool string at i, or "" for NoIndex or an index out of range.
func (d *Document) Str(i uint32) string {
	if int64(i) >= int64(len(d.Strings)) {
		return ""
	}
	return d.Strings[i]
}

// AttrID returns the resource ID of an attribute's name, 0 for a plain attribute.
func (d *Document) AttrID(a Attr) uint32 {
	if int(a.Name) < len(d.ResIDs) {
		return d.ResIDs[a.Name]
	}
	return 0
}

// stringIndex returns the index of s, adding it at the end of the pool when missing.
// Only for strings that are not attribute names: those need nameIndex.
func (d *Document) stringIndex(s string) uint32 {
	for i, have := range d.Strings {
		// A string the resource map gives an ID to is an attribute name: never reused
		// for anything else, so that its meaning does not change.
		if have == s && (i >= len(d.ResIDs) || d.ResIDs[i] == 0) {
			return uint32(i)
		}
	}
	d.Strings = append(d.Strings, s)
	return uint32(len(d.Strings) - 1)
}

// nameIndex returns the string index of the attribute name with resource ID id: the one
// the resource map already gives it, or a new string at the end mapped to it.
func (d *Document) nameIndex(id uint32) uint32 {
	for i, have := range d.ResIDs {
		if have == id {
			return uint32(i)
		}
	}
	name, ok := attrNames[id]
	// Every ID this tool writes has a name above.
	if !ok {
		name = fmt.Sprintf("attr_%08x", id)
	}
	d.Strings = append(d.Strings, name)
	idx := len(d.Strings) - 1
	// The strings between the map's end and this one have no ID.
	for len(d.ResIDs) < idx {
		d.ResIDs = append(d.ResIDs, 0)
	}
	d.ResIDs = append(d.ResIDs, id)
	return uint32(idx)
}

// Elements returns the start nodes of every element with that name (no namespace), or with "" of every element there is.
func (d *Document) Elements(name string) []*Node {
	var out []*Node
	for _, n := range d.Nodes {
		if n.Type == typeStartElement && (name == "" || n.NS == NoIndex && d.Str(n.Name) == name) {
			out = append(out, n)
		}
	}
	return out
}

// First returns the first element with that name, or nil.
func (d *Document) First(name string) *Node {
	if e := d.Elements(name); len(e) > 0 {
		return e[0]
	}
	return nil
}

// Get returns the attribute with resource ID id on element e, or nil.
func (d *Document) Get(e *Node, id uint32) *Attr {
	for i := range e.Attrs {
		if d.AttrID(e.Attrs[i]) == id {
			return &e.Attrs[i]
		}
	}
	return nil
}

// Plain returns the text of a plain (no namespace, no ID) attribute, such as package.
func (d *Document) Plain(e *Node, name string) (string, bool) {
	for _, a := range e.Attrs {
		if d.AttrID(a) == 0 && d.Str(a.Name) == name {
			// Text is in Raw, or, when compiled as a string value, in Data.
			if a.Raw != NoIndex {
				return d.Str(a.Raw), true
			}
			if a.Type == TypeString {
				return d.Str(a.Data), true
			}
		}
	}
	return "", false
}

// String returns the text of attribute id on e: its raw text, or a string value.
func (d *Document) String(e *Node, id uint32) (string, bool) {
	a := d.Get(e, id)
	if a == nil {
		return "", false
	}
	if a.Type == TypeString {
		return d.Str(a.Data), true
	}
	if a.Raw != NoIndex {
		return d.Str(a.Raw), true
	}
	return "", false
}

// Int returns attribute id on e as a number, when it is one (decimal, hex or boolean).
func (d *Document) Int(e *Node, id uint32) (int64, bool) {
	a := d.Get(e, id)
	if a == nil {
		return 0, false
	}
	switch a.Type {
	case TypeIntDec, TypeIntHex, TypeBoolean:
		return int64(int32(a.Data)), true
	}
	return 0, false
}

// Ref returns attribute id on e as a resource ID, when it is a reference.
func (d *Document) Ref(e *Node, id uint32) (uint32, bool) {
	a := d.Get(e, id)
	if a == nil || a.Type != TypeReference {
		return 0, false
	}
	return a.Data, true
}

// set puts an attribute with resource ID id on e, replacing one that is there or
// inserting it in resource ID order.
func (d *Document) set(e *Node, id uint32, typ uint8, data, raw uint32) {
	if a := d.Get(e, id); a != nil {
		a.Type, a.Data, a.Raw = typ, data, raw
		return
	}
	attr := Attr{NS: d.stringIndex(AndroidNS), Name: d.nameIndex(id), Raw: raw, Type: typ, Data: data}
	// Before the first attribute with a larger ID; attributes without an ID come last.
	pos := sort.Search(len(e.Attrs), func(i int) bool {
		other := d.AttrID(e.Attrs[i])
		return other == 0 || other > id
	})
	e.Attrs = append(e.Attrs, Attr{})
	copy(e.Attrs[pos+1:], e.Attrs[pos:])
	e.Attrs[pos] = attr
	// The id, class and style positions are 1-based: those after the new one move by one.
	shift := func(p *uint16) {
		if *p != 0 && int(*p) > pos {
			*p++
		}
	}
	shift(&e.IDIndex)
	shift(&e.ClassIndex)
	shift(&e.StyleIndex)
}

// SetBool sets a boolean android: attribute (true is all bits set, as aapt writes it).
func (d *Document) SetBool(e *Node, id uint32, v bool) {
	var data uint32
	if v {
		data = 0xFFFFFFFF
	}
	d.set(e, id, TypeBoolean, data, NoIndex)
}

// SetInt sets a decimal android: attribute.
func (d *Document) SetInt(e *Node, id uint32, v int32) {
	d.set(e, id, TypeIntDec, uint32(v), NoIndex)
}

// SetFlags sets an android: attribute of flags, as aapt writes those: in hexadecimal.
func (d *Document) SetFlags(e *Node, id, v uint32) {
	d.set(e, id, TypeIntHex, v, NoIndex)
}

// SetRef sets an android: attribute to a resource, such as a theme of Android's own.
func (d *Document) SetRef(e *Node, id, ref uint32) {
	d.set(e, id, TypeReference, ref, NoIndex)
}

// SetString sets a text android: attribute.
func (d *Document) SetString(e *Node, id uint32, s string) {
	idx := d.stringIndex(s)
	d.set(e, id, TypeString, idx, idx)
}

// NewElement returns a start node for a new element with no attributes yet.
func (d *Document) NewElement(name string) *Node {
	return &Node{Type: typeStartElement, Comment: NoIndex, NS: NoIndex, Name: d.stringIndex(name)}
}

// AddChild puts child, with no children of its own yet, as the first child of parent:
// its start and end chunks go right after parent's start. Call it again with child as
// the parent to nest further.
func (d *Document) AddChild(parent, child *Node) error {
	for i, n := range d.Nodes {
		if n != parent {
			continue
		}
		child.Line = parent.Line
		// The end chunk: node header (line, no comment), then namespace and name.
		end := make([]byte, 24)
		binary.LittleEndian.PutUint16(end[0:], typeEndElement)
		binary.LittleEndian.PutUint16(end[2:], 16)
		binary.LittleEndian.PutUint32(end[4:], 24)
		binary.LittleEndian.PutUint32(end[8:], parent.Line)
		binary.LittleEndian.PutUint32(end[12:], NoIndex)
		binary.LittleEndian.PutUint32(end[16:], child.NS)
		binary.LittleEndian.PutUint32(end[20:], child.Name)
		endNode := &Node{Type: typeEndElement, NS: child.NS, Name: child.Name, raw: end}
		d.Nodes = append(d.Nodes[:i+1], append([]*Node{child, endNode}, d.Nodes[i+1:]...)...)
		return nil
	}
	return errors.New("the parent element is not in the document")
}

// Children returns the start nodes of parent's direct children named name.
func (d *Document) Children(parent *Node, name string) []*Node {
	var out []*Node
	depth := -1
	for _, n := range d.Nodes {
		if depth < 0 {
			// Until the parent is reached, nothing counts.
			if n == parent {
				depth = 0
			}
			continue
		}
		switch n.Type {
		case typeStartElement:
			depth++
			if depth == 1 && n.NS == NoIndex && d.Str(n.Name) == name {
				out = append(out, n)
			}
		case typeEndElement:
			depth--
			// The parent's own end: no more children.
			if depth < 0 {
				return out
			}
		}
	}
	return out
}
