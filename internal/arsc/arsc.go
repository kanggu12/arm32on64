// Package arsc reads the compiled resource table of an APK (resources.arsc) far enough
// to find an app's name and icon: the values a resource ID has in each configuration.
package arsc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"

	"github.com/kanggu12/arm32on64/internal/axml"
)

// Chunk types of a resource table.
const (
	typeStringPool = 0x0001
	typeTable      = 0x0002
	typePackage    = 0x0200
	typeType       = 0x0201
)

// The value types this package resolves.
const (
	TypeReference = 0x01
	TypeString    = 0x03
)

// Densities with a meaning of their own.
const (
	DensityAny  = 0xfffe // anydpi: adaptive icons and vector drawables
	DensityNone = 0xffff // nodpi: drawn as they are at every density
)

// Config is the part of a configuration this package looks at.
type Config struct {
	Language string // two letters, "" for no language
	Country  string // two letters, "" for no country
	Density  uint16 // dots per inch, 0 for the default
	SDK      uint16 // the minimum SDK of the configuration, 0 for none
}

// Value is one value of a resource in one configuration.
type Value struct {
	Config Config
	Type   uint8  // TypeString, TypeReference or another Res_value type
	Data   uint32 // the raw value
	String string // the text, for TypeString
}

// Table is a resource table, read as Android reads one: its types are found when it is
// parsed, and a resource's values are looked up when they are asked for. An app's table
// holds hundreds of thousands of values and strings, of which a name and an icon need a
// few: none of the rest is decoded, so a table made to fill memory fills none.
type Table struct {
	pool  *axml.Pool             // the table's strings, nil when it has none
	types map[uint32][]typeChunk // the configurations of each type, by package ID << 8 | type ID
}

// typeChunk is one type in one configuration: its entries' offsets and the entries.
type typeChunk struct {
	c       []byte // the chunk
	hsize   int    // where its offsets start
	flags   byte   // how they are written (sparse, offset16)
	count   int    // how many there are
	entries int    // where the entries start
	cfg     Config // its configuration
}

// How the offsets of a type chunk are written: since Android 13 as 16-bit ones in units of
// four bytes (offset16), or as sparse pairs of an index and such an offset (sparse).
const sparse, offset16 = 0x01, 0x02

// The most a lookup takes, which no app's icon or name comes near: the values of one
// resource (one per configuration), and the resources an icon's references lead to.
const mostValues, mostReferences = 1024, 64

// Parse reads a resource table.
func Parse(data []byte) (*Table, error) {
	if len(data) < 12 || binary.LittleEndian.Uint16(data) != typeTable {
		return nil, errors.New("not a resource table")
	}
	hsize := int(binary.LittleEndian.Uint16(data[2:]))
	size := int(binary.LittleEndian.Uint32(data[4:]))
	if size < 0 || size > len(data) {
		return nil, errors.New("damaged resource table: shorter than it says")
	}
	t := &Table{types: map[uint32][]typeChunk{}}
	err := chunks(data[:size], hsize, func(ctype uint16, chunk []byte) error {
		switch ctype {
		case typeStringPool:
			p, err := axml.NewPool(chunk)
			if err != nil {
				return fmt.Errorf("the table's strings: %w", err)
			}
			t.pool = p
		case typePackage:
			return t.parsePackage(chunk)
		}
		return nil
	})
	return t, err
}

// chunks calls fn for each chunk of data from start on.
func chunks(data []byte, start int, fn func(ctype uint16, chunk []byte) error) error {
	for at := start; at+8 <= len(data); {
		ctype := binary.LittleEndian.Uint16(data[at:])
		size := int(binary.LittleEndian.Uint32(data[at+4:]))
		if size < 8 || size > len(data)-at {
			return fmt.Errorf("damaged chunk at byte %d", at)
		}
		if err := fn(ctype, data[at:at+size]); err != nil {
			return err
		}
		at += size
	}
	return nil
}

// parsePackage finds the types of one package.
func (t *Table) parsePackage(chunk []byte) error {
	if len(chunk) < 12 {
		return errors.New("damaged package chunk")
	}
	hsize := int(binary.LittleEndian.Uint16(chunk[2:]))
	pkgID := binary.LittleEndian.Uint32(chunk[8:])
	return chunks(chunk, hsize, func(ctype uint16, c []byte) error {
		if ctype == typeType {
			return t.addType(c, pkgID)
		}
		return nil
	})
}

// addType keeps one type in one configuration, to look its entries up in later.
func (t *Table) addType(c []byte, pkgID uint32) error {
	if len(c) < 20 {
		return errors.New("damaged type chunk")
	}
	hsize := int(binary.LittleEndian.Uint16(c[2:]))
	// The configuration lies between the fixed fields and the header's end.
	if hsize < 20 || hsize > len(c) {
		return errors.New("damaged type chunk")
	}
	k := typeChunk{c: c, hsize: hsize, flags: c[9], count: int(binary.LittleEndian.Uint32(c[12:])),
		entries: int(binary.LittleEndian.Uint32(c[16:])), cfg: readConfig(c[20:hsize])}
	// Each offset is two or four bytes of the chunk: a count of more is damage.
	width := 4
	if k.flags&(sparse|offset16) == offset16 {
		width = 2
	}
	if k.count < 0 || k.count > (len(c)-hsize)/width {
		return errors.New("damaged type chunk")
	}
	key := pkgID<<8 | uint32(c[8])
	t.types[key] = append(t.types[key], k)
	return nil
}

// offset finds where entry index lies in the chunk, and false when this configuration has
// none.
func (k typeChunk) offset(index int) (int, bool) {
	switch {
	case k.flags&sparse != 0:
		// Pairs of 16-bit numbers, sorted by index: found by halving, as Android does.
		i := sort.Search(k.count, func(i int) bool {
			return int(binary.LittleEndian.Uint16(k.c[k.hsize+4*i:])) >= index
		})
		if i == k.count || int(binary.LittleEndian.Uint16(k.c[k.hsize+4*i:])) != index {
			return 0, false
		}
		return k.entries + 4*int(binary.LittleEndian.Uint16(k.c[k.hsize+4*i+2:])), true
	case k.flags&offset16 != 0:
		if index >= k.count {
			return 0, false
		}
		// 0xffff marks no entry.
		o := binary.LittleEndian.Uint16(k.c[k.hsize+2*index:])
		return k.entries + 4*int(o), o != 0xffff
	}
	if index >= k.count {
		return 0, false
	}
	// 0xffffffff marks no entry.
	o := binary.LittleEndian.Uint32(k.c[k.hsize+4*index:])
	return k.entries + int(o), o != 0xffffffff
}

// value reads entry index of the chunk, and false for none, or for one of styles and
// arrays, which no name or icon is.
func (k typeChunk) value(index int) (Value, bool) {
	at, ok := k.offset(index)
	// Offsets past the chunk, or wrapped below it on a 32-bit computer.
	if !ok || at < 0 || at+8 > len(k.c) || at+8 < at {
		return Value{}, false
	}
	size := int(binary.LittleEndian.Uint16(k.c[at:]))
	eflags := binary.LittleEndian.Uint16(k.c[at+2:])
	const complexEntry, compactEntry = 0x0001, 0x0008
	switch {
	case eflags&compactEntry != 0:
		// A compact entry: the key in the size field, the type in the high byte of the
		// flags, the data after them.
		return Value{Config: k.cfg, Type: uint8(eflags >> 8), Data: binary.LittleEndian.Uint32(k.c[at+4:])}, true
	case eflags&complexEntry != 0:
		return Value{}, false
	}
	// A plain entry: its header, then a Res_value (size, zero, type, data).
	vat := at + size
	if vat+8 > len(k.c) {
		return Value{}, false
	}
	return Value{Config: k.cfg, Type: k.c[vat+3], Data: binary.LittleEndian.Uint32(k.c[vat+4:])}, true
}

// readConfig reads the fields of ResTable_config this package uses.
func readConfig(b []byte) Config {
	var cfg Config
	// size(4) mcc(2) mnc(2) language(2) country(2) orientation touchscreen density(2) ...
	if len(b) >= 12 {
		if b[8] != 0 {
			cfg.Language = string(b[8:10])
		}
		if b[10] != 0 {
			cfg.Country = string(b[10:12])
		}
	}
	if len(b) >= 16 {
		cfg.Density = binary.LittleEndian.Uint16(b[14:])
	}
	// ... keyboard navigation inputFlags pad0 screenWidth(2) screenHeight(2) sdkVersion(2)
	if len(b) >= 26 {
		cfg.SDK = binary.LittleEndian.Uint16(b[24:])
	}
	return cfg
}

// Values returns every value resource id has, one for each configuration that has it, up
// to mostValues of them.
func (t *Table) Values(id uint32) []Value {
	var out []Value
	for _, k := range t.types[id>>16] {
		v, ok := k.value(int(id & 0xffff))
		if !ok {
			continue
		}
		// The text of a string, read now: the rest of the table's strings never are.
		if v.Type == TypeString && t.pool != nil {
			v.String, _ = t.pool.Get(int(v.Data))
		}
		if out = append(out, v); len(out) == mostValues {
			break
		}
	}
	return out
}

// String returns the text of a string resource in the default language (or English,
// or the first there is), following references up to a few steps.
func (t *Table) String(id uint32) (string, bool) {
	for depth := 0; depth < 8; depth++ {
		vals := t.Values(id)
		if len(vals) == 0 {
			return "", false
		}
		best := pickLanguage(vals)
		switch best.Type {
		case TypeString:
			return best.String, true
		case TypeReference:
			id = best.Data
		default:
			return "", false
		}
	}
	return "", false
}

// pickLanguage prefers no language, then English, then the first value.
func pickLanguage(vals []Value) Value {
	for _, v := range vals {
		if v.Config.Language == "" {
			return v
		}
	}
	for _, v := range vals {
		if v.Config.Language == "en" {
			return v
		}
	}
	return vals[0]
}

// Files returns the file paths a drawable or mipmap resource has, the densest first;
// references are followed. anydpi files (adaptive icons) come last.
func (t *Table) Files(id uint32) []Value {
	var out []Value
	seen := map[uint32]bool{}
	var walk func(id uint32, depth int)
	walk = func(id uint32, depth int) {
		// So many references are no icon's: what was found by then is all there is.
		if depth > 8 || seen[id] || len(seen) == mostReferences {
			return
		}
		seen[id] = true
		for _, v := range t.Values(id) {
			switch v.Type {
			case TypeString:
				out = append(out, v)
			case TypeReference:
				walk(v.Data, depth+1)
			}
		}
	}
	walk(id, 0)
	rank := func(d uint16) int {
		switch d {
		case DensityAny:
			return -2
		case DensityNone:
			return -1
		}
		return int(d)
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i].Config.Density) > rank(out[j].Config.Density) })
	return out
}
