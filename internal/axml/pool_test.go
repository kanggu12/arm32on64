package axml

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf16"
)

// poolChunk is a string pool of UTF-16 strings whose offsets are given: the strings are laid out one after another, and
// each offset is a byte offset into them.
func poolChunk(texts []string, offsets []uint32) []byte {
	var data bytes.Buffer
	for _, t := range texts {
		units := utf16.Encode([]rune(t))
		binary.Write(&data, binary.LittleEndian, uint16(len(units)))
		binary.Write(&data, binary.LittleEndian, units)
		data.Write([]byte{0, 0})
	}
	start := 28 + 4*len(offsets)
	var b bytes.Buffer
	for _, v := range []any{uint16(1), uint16(28), uint32(start + data.Len()), uint32(len(offsets)), uint32(0), uint32(0),
		uint32(start), uint32(0)} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	for _, o := range offsets {
		binary.Write(&b, binary.LittleEndian, o)
	}
	b.Write(data.Bytes())
	return b.Bytes()
}

// TestPoolReadsWhatItHolds reads each string of a pool, the same one twice, and characters past U+FFFF from their pairs.
func TestPoolReadsWhatItHolds(t *testing.T) {
	texts := []string{"label", "\U0001F600 and é", "x"}
	chunk := poolChunk([]string{"label", "😀 and é", "x"}, []uint32{0, 14, 0, 0})
	_ = texts
	p, err := NewPool(chunk)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := range p.Len() {
		s, err := p.Get(i)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if want := []string{"label", "\U0001F600 and é", "label", "label"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%q", got)
	}
}

// TestPoolThatFillsMemory refuses a pool whose offsets all lead to one long string, read as a manifest's whole pool and one
// string at a time, before more than a few times the pool's size is decoded.
func TestPoolThatFillsMemory(t *testing.T) {
	offsets := make([]uint32, 20000)
	chunk := poolChunk([]string{strings.Repeat("A", 30000)}, offsets)
	doc := append(binary.LittleEndian.AppendUint32([]byte{3, 0, 8, 0}, uint32(8+len(chunk))), chunk...)
	if _, err := Parse(doc); !errors.Is(err, ErrPoolTooLarge) {
		t.Errorf("parsed: %v", err)
	}
	p, err := NewPool(chunk)
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for i := range p.Len() {
		if _, err := p.Get(i); err != nil {
			if !errors.Is(err, ErrPoolTooLarge) {
				t.Fatal(err)
			}
			break
		}
		read++
	}
	// Each string is 60000 bytes of a pool of 140000: four times that, and the room to spare.
	if read != 10 {
		t.Errorf("read %d strings", read)
	}
}

// TestUTF16AsGoDecodesIt reads UTF-16 as utf16.Decode does, lone and reversed surrogates included.
func TestUTF16AsGoDecodesIt(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	for range 2000 {
		units := make([]uint16, rnd.IntN(12))
		for i := range units {
			// Mostly surrogates, where it goes wrong.
			units[i] = []uint16{0xd800, 0xdbff, 0xdc00, 0xdfff, 0x41, 0xffff, uint16(rnd.Uint32())}[rnd.IntN(7)]
		}
		b := binary.LittleEndian.AppendUint16(nil, 0)[:0]
		for _, u := range units {
			b = binary.LittleEndian.AppendUint16(b, u)
		}
		if got, want := decodeUTF16(b), string(utf16.Decode(units)); got != want {
			t.Fatalf("%04x: %q, want %q", units, got, want)
		}
	}
}
