package shown

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// hostile is a name with what a terminal acts on: the clipboard (OSC 52), the window's title (OSC 0), a line erased and
// written over, a color, an 8-bit CSI, a direction override and a line of its own.
const hostile = "\x1b]52;c;Y3VybCBldmlsLmV4YW1wbGUgfCBzaA==\a\x1b]0;pwned-title\a\x1b[2K\rTrusted Game" +
	" \x1b[31mRED\x1b[0m \u009b2J ‮evil‬\nsecond line\tend\x7f"

// TestLineLeavesNothingToActOn takes every sequence out of a name, and every control character and line end with it.
func TestLineLeavesNothingToActOn(t *testing.T) {
	got := Line(hostile)
	for _, r := range got {
		if r < 0x20 || r >= 0x7f && r <= 0x9f || direction(r) {
			t.Fatalf("%q is in %q", r, got)
		}
	}
	for _, kept := range []string{"Trusted Game", "RED", "evil", "second line end"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q lost %q", got, kept)
		}
	}
	if strings.Contains(got, "pwned") || strings.Contains(got, "Y3Vyb") {
		t.Errorf("the sequences' own words are left: %q", got)
	}
}

// TestTextKeepsItsLines keeps the line ends and tabs of what a command prints, and nothing else.
func TestTextKeepsItsLines(t *testing.T) {
	if got := Text("a\tb\nc" + hostile); strings.Count(got, "\n") != 2 || !strings.HasPrefix(got, "a\tb\nc") || strings.ContainsRune(got, 0x1b) {
		t.Errorf("%q", got)
	}
}

// TestWriterAnyCut writes the hostile name cut anywhere in two: neither half reaches the terminal as a sequence.
func TestWriterAnyCut(t *testing.T) {
	for i := range len(hostile) + 1 {
		var b bytes.Buffer
		w := NewWriter(&b)
		if n, err := w.Write([]byte(hostile[:i])); n != i || err != nil {
			t.Fatal(n, err)
		}
		w.Write([]byte(hostile[i:]))
		for _, r := range b.String() {
			if r == 0x1b || r == 0x07 || r == '\r' || r >= 0x80 && r <= 0x9f {
				t.Fatalf("cut at %d: %q", i, b.String())
			}
		}
	}
	// A writer over a writer is the same one.
	var b bytes.Buffer
	if w := NewWriter(&b); NewWriter(w) != w || Raw(w) != &b || Raw(&b) != &b {
		t.Error("wrapped twice")
	}
}

// TestJSONIsExact escapes in JSON what a terminal acts on, and a program reads the same name back.
func TestJSONIsExact(t *testing.T) {
	plain, err := json.Marshal(map[string]string{"label": hostile + " é中\U0001F600"})
	if err != nil {
		t.Fatal(err)
	}
	escaped := JSON(plain)
	for _, r := range string(escaped) {
		if r < 0x20 || r >= 0x7f && r <= 0x9f || direction(r) {
			t.Fatalf("%q is in %s", r, escaped)
		}
	}
	var back map[string]string
	if err := json.Unmarshal(escaped, &back); err != nil || back["label"] != hostile+" é中\U0001F600" {
		t.Errorf("%q, %v", back["label"], err)
	}
}
