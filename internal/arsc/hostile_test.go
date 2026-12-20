package arsc

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"testing"
)

// table writes a resource table of package 0x7f with one type (0x01) in each of configs configurations, all alike: count
// entries, whose 16-bit offsets all lead to one entry, a reference to resource 0x7f010001.
func table(configs, count int) []byte {
	var types bytes.Buffer
	for range configs {
		hsize := 20 + 28
		entriesStart := hsize + 2*count
		entriesStart += (4 - entriesStart%4) % 4
		var c bytes.Buffer
		for _, v := range []any{uint16(typeType), uint16(hsize), uint32(entriesStart + 16), uint8(1), uint8(0x02), uint16(0),
			uint32(count), uint32(entriesStart), uint32(28)} {
			binary.Write(&c, binary.LittleEndian, v)
		}
		c.Write(make([]byte, 24))
		// Every offset is the first entry's.
		c.Write(make([]byte, entriesStart-c.Len()))
		// The entry: its size, flags and key, then a reference.
		for _, v := range []any{uint16(8), uint16(0), uint32(0), uint16(8), uint8(0), uint8(TypeReference), uint32(0x7f010001)} {
			binary.Write(&c, binary.LittleEndian, v)
		}
		types.Write(c.Bytes())
	}
	var pkg bytes.Buffer
	for _, v := range []any{uint16(typePackage), uint16(288), uint32(288 + types.Len()), uint32(0x7f)} {
		binary.Write(&pkg, binary.LittleEndian, v)
	}
	pkg.Write(make([]byte, 288-pkg.Len()))
	pkg.Write(types.Bytes())
	var t bytes.Buffer
	for _, v := range []any{uint16(typeTable), uint16(12), uint32(12 + pkg.Len()), uint32(1)} {
		binary.Write(&t, binary.LittleEndian, v)
	}
	t.Write(pkg.Bytes())
	return t.Bytes()
}

// TestTableOfOneEntryManyTimes reads a table whose type has a million entries that are all one entry, in thousands of
// configurations, without a value for each in memory, and follows its references no further than an icon's go.
func TestTableOfOneEntryManyTimes(t *testing.T) {
	data := table(2, 1<<20)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	tab, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if vals := tab.Values(0x7f01abcd); len(vals) != 2 || vals[0].Type != TypeReference || vals[0].Data != 0x7f010001 {
		t.Fatalf("values %+v", vals)
	}
	runtime.ReadMemStats(&after)
	// The table is 4 MB, and two million values would be a hundred.
	if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
		t.Errorf("%d KB taken", used>>10)
	}
	// Thousands of configurations of one resource: as many values as there is any use for, and a walk that ends.
	tab, err = Parse(table(5000, 4))
	if err != nil {
		t.Fatal(err)
	}
	if vals := tab.Values(0x7f010002); len(vals) != mostValues {
		t.Errorf("%d values", len(vals))
	}
	if files := tab.Files(0x7f010002); len(files) != 0 {
		t.Errorf("files %v", files)
	}
	if s, ok := tab.String(0x7f010002); ok {
		t.Errorf("string %q", s)
	}
}
