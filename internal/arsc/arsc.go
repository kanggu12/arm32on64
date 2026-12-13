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

// Table is a parsed resource table, its values by resource ID.
type Table struct {
	values map[uint32][]Value
}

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
	t := &Table{values: map[uint32][]Value{}}
	var globals []string
	err := chunks(data[:size], hsize, func(ctype uint16, chunk []byte) error {
		switch ctype {
		case typeStringPool:
			s, err := axml.ParseStringPool(chunk)
			if err != nil {
				return fmt.Errorf("the table's strings: %w", err)
			}
			globals = s
		case typePackage:
			return t.parsePackage(chunk, globals)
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

// parsePackage reads the types of one package.
func (t *Table) parsePackage(chunk []byte, globals []string) error {
	if len(chunk) < 12 {
		return errors.New("damaged package chunk")
	}
	hsize := int(binary.LittleEndian.Uint16(chunk[2:]))
	pkgID := binary.LittleEndian.Uint32(chunk[8:])
	return chunks(chunk, hsize, func(ctype uint16, c []byte) error {
		if ctype == typeType {
			return t.parseType(c, pkgID, globals)
		}
		return nil
	})
}

// parseType reads the entries of one type in one configuration.
func (t *Table) parseType(c []byte, pkgID uint32, globals []string) error {
	if len(c) < 20 {
		return errors.New("damaged type chunk")
	}
	hsize := int(binary.LittleEndian.Uint16(c[2:]))
	// The configuration lies between the fixed fields and the header's end.
	if hsize < 20 || hsize > len(c) {
		return errors.New("damaged type chunk")
	}
	typeID := uint32(c[8])
	flags := c[9]
	count := int(binary.LittleEndian.Uint32(c[12:]))
	entriesStart := int(binary.LittleEndian.Uint32(c[16:]))
	cfg := readConfig(c[20:hsize])
	// The offsets table: 32-bit offsets, or since Android 13 16-bit ones in units of
	// four bytes (flag 0x02), or (flag 0x01) sparse pairs of index and offset.
	const sparse, offset16 = 0x01, 0x02
	type slot struct {
		index  int
		offset int
	}
	var slots []slot
	switch {
	case flags&sparse != 0:
		for i := 0; i < count; i++ {
			p := hsize + 4*i
			if p+4 > len(c) {
				return errors.New("damaged sparse type")
			}
			slots = append(slots, slot{int(binary.LittleEndian.Uint16(c[p:])), 4 * int(binary.LittleEndian.Uint16(c[p+2:]))})
		}
	case flags&offset16 != 0:
		for i := 0; i < count; i++ {
			p := hsize + 2*i
			if p+2 > len(c) {
				return errors.New("damaged type")
			}
			// 0xffff marks no entry.
			if o := binary.LittleEndian.Uint16(c[p:]); o != 0xffff {
				slots = append(slots, slot{i, 4 * int(o)})
			}
		}
	default:
		for i := 0; i < count; i++ {
			p := hsize + 4*i
			if p+4 > len(c) {
				return errors.New("damaged type")
			}
			// 0xffffffff marks no entry.
			if o := binary.LittleEndian.Uint32(c[p:]); o != 0xffffffff {
				slots = append(slots, slot{i, int(o)})
			}
		}
	}
	for _, s := range slots {
		at := entriesStart + s.offset
		// Offsets past the chunk, or wrapped below it on a 32-bit computer.
		if at < 0 || at+8 > len(c) {
			continue
		}
		size := int(binary.LittleEndian.Uint16(c[at:]))
		eflags := binary.LittleEndian.Uint16(c[at+2:])
		id := pkgID<<24 | typeID<<16 | uint32(s.index)
		const complexEntry, compactEntry = 0x0001, 0x0008
		var v Value
		switch {
		case eflags&compactEntry != 0:
			// A compact entry: the key in the size field, the type in the high byte of
			// the flags, the data after them.
			v = Value{Config: cfg, Type: uint8(eflags >> 8), Data: binary.LittleEndian.Uint32(c[at+4:])}
		case eflags&complexEntry != 0:
			// Styles and arrays: not something a name or an icon is.
			continue
		default:
			// A plain entry: its header, then a Res_value (size, zero, type, data).
			vat := at + size
			if vat+8 > len(c) {
				continue
			}
			v = Value{Config: cfg, Type: c[vat+3], Data: binary.LittleEndian.Uint32(c[vat+4:])}
		}
		if v.Type == TypeString && int(v.Data) < len(globals) {
			v.String = globals[v.Data]
		}
		t.values[id] = append(t.values[id], v)
	}
	return nil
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

// Values returns every value resource id has.
func (t *Table) Values(id uint32) []Value { return t.values[id] }

// String returns the text of a string resource in the default language (or English,
// or the first there is), following references up to a few steps.
func (t *Table) String(id uint32) (string, bool) {
	for depth := 0; depth < 8; depth++ {
		vals := t.values[id]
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
		if depth > 8 || seen[id] {
			return
		}
		seen[id] = true
		for _, v := range t.values[id] {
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
