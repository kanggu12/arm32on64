package axml

import (
	"bytes"
	"testing"
)

// TestModifiedUTF8 reads and writes strings as a pool holds them: Java's UTF-8, in which
// an emoji is two surrogates.
func TestModifiedUTF8(t *testing.T) {
	for _, c := range []struct {
		name, text string
		bytes      []byte
	}{
		{"an emoji", "A\U0001F3AE!", []byte("A\xed\xa0\xbc\xed\xbe\xae!")},
		{"Korean", "게임", []byte("게임")},
		{"NUL", "a\x00b", []byte("a\xc0\x80b")},
		{"the last character", "\U0010FFFF", []byte("\xed\xaf\xbf\xed\xbf\xbf")},
	} {
		if got := encodeModified(c.text); !bytes.Equal(got, c.bytes) {
			t.Errorf("%s is written as %x, want %x", c.name, got, c.bytes)
		}
		if got := decodeModified(c.bytes); got != c.text {
			t.Errorf("%s reads as %q", c.name, got)
		}
	}
	// Plain UTF-8, as older tools write an emoji, and damage: half a pair, a cut character.
	for in, want := range map[string]string{
		"\U0001F3AE": "\U0001F3AE", "a\xed\xa0\xbcb": "a�b", "a\xe3\x81": "a��", "\xff": "�",
	} {
		if got := decodeModified([]byte(in)); got != want {
			t.Errorf("%x reads as %q, want %q", in, got, want)
		}
	}
}

// TestEmojiLabelKept edits a manifest with an emoji in it: the text is the same after.
func TestEmojiLabelKept(t *testing.T) {
	d, err := Parse(sample(t))
	if err != nil {
		t.Fatal(err)
	}
	d.utf8 = true
	app := d.First("application")
	d.SetString(app, AttrLabel, "\U0001F3AE Game")
	// Written, read, edited and written again, as packing does.
	for range 2 {
		data, err := d.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		if d, err = Parse(data); err != nil {
			t.Fatal(err)
		}
		d.SetBool(d.First("application"), AttrMultiArch, true)
	}
	if info, err := d.Info(); err != nil || info.Label != "\U0001F3AE Game" {
		t.Errorf("the label is %q, %v", info.Label, err)
	}
}
