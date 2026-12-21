package core

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestControlsCases reads the mapping files of the cases that the runtime and the bootstrap are checked against too
// (bootstrap/test/controller/mapping.txt): the three readers agree on what is right, what is wrong and how it is written.
func TestControlsCases(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "bootstrap", "test", "controller", "mapping.txt"))
	if err != nil {
		t.Fatal(err)
	}
	unescape := strings.NewReplacer("|", "\n", `\t`, "\t", `\r`, "\r")
	cases := 0
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		text, want, _ := strings.Cut(line, "=>")
		// The space before the arrow parts it from the file.
		text = strings.TrimSuffix(text, " ")
		want = strings.TrimSpace(want)
		var got string
		c, err := ParseControls(unescape.Replace(text))
		if err != nil {
			got = "error " + err.Error()
		} else {
			written := c.Text()
			// The file as written, after its first line.
			if written != "" {
				_, written, _ = strings.Cut(written, "\n")
				written = strings.TrimSuffix(written, "\n")
			}
			got = strings.TrimSpace("ok " + strings.ReplaceAll(written, "\n", "|"))
			again, err := ParseControls(c.Text())
			if err != nil || again.Text() != c.Text() {
				t.Errorf("%q: the written file does not read the same: %v", text, err)
			}
		}
		if got != want {
			t.Errorf("%q:\n  want %s\n  got  %s", text, want, got)
		}
		cases++
	}
	if cases < 30 {
		t.Errorf("only %d cases read", cases)
	}
}

// TestControlsLimits refuses a file past 16 KB and takes one of it.
func TestControlsLimits(t *testing.T) {
	if _, err := ParseControls(strings.Repeat(" ", ControlsMost+1)); err == nil || err.Error() != "the mapping is longer than 16 KB" {
		t.Errorf("a file over 16 KB: %v", err)
	}
	if c, err := ParseControls(strings.Repeat(" ", ControlsMost)); err != nil || c.Count() != 0 {
		t.Errorf("a file of 16 KB: %v", err)
	}
	// Its length goes by bytes: letters of three bytes each in a comment, fewer than 16384 of them, are too many.
	korean := "landscape\na 0.5 0.5 #" + strings.Repeat("가", ControlsMost/3)
	if _, err := ParseControls(korean); err == nil || err.Error() != "the mapping is longer than 16 KB" {
		t.Errorf("a file over 16 KB in bytes: %v", err)
	}
}

// TestControlsWords says what a mapping has, and where a place is, for people.
func TestControlsWords(t *testing.T) {
	c, err := ParseControls("portrait\na 0.5 0.25\nlandscape\nlstick 0.2 0.7 0.12\nb 0.9 0.8\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ got, want string }{
		{c.Words(), "2 places in landscape, 1 in portrait"},
		{Controls{}.Words(), "none"},
		{Controls{Portrait: c.Portrait}.Words(), "1 place in portrait"},
		{Controls{Landscape: c.Landscape}.Words(), "2 places in landscape"},
		{PlaceWords(c.Landscape[1]), "20 %, 70 %, radius 12 %"},
		{c.Landscape[0].Control + " " + c.Landscape[1].Control, "b lstick"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
	// Every control has words, and the names are those of the runtime's and the bootstrap's lists.
	for _, n := range ControlNames {
		if ControlWords[n] == "" {
			t.Errorf("%s has no words", n)
		}
	}
	if len(ControlWords) != len(ControlNames) {
		t.Errorf("%d words for %d controls", len(ControlWords), len(ControlNames))
	}
}

// TestControlsFiles writes a mapping and reads it back, through a file and through the standard streams, and names
// the file of a wrong one.
func TestControlsFiles(t *testing.T) {
	dir := t.TempDir()
	c, err := ParseControls("landscape\na 0.85 0.78\n")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "game.txt")
	// Written twice: the second replaces the first.
	for range 2 {
		if err := WriteControlsFile(path, c, nil); err != nil {
			t.Fatal(err)
		}
	}
	back, err := ReadControlsFile(path, nil)
	if err != nil || back.Text() != c.Text() {
		t.Errorf("read back %q, %v", back.Text(), err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("%d files in the folder, want the mapping alone", len(entries))
	}
	var out bytes.Buffer
	if err := WriteControlsFile("-", c, &out); err != nil || out.String() != c.Text() {
		t.Errorf("to standard output: %q, %v", out.String(), err)
	}
	if back, err := ReadControlsFile("-", strings.NewReader(out.String())); err != nil || back.Text() != c.Text() {
		t.Errorf("from standard input: %v", err)
	}
	bad := filepath.Join(dir, "bad.txt")
	if err := os.WriteFile(bad, []byte("landscape\nzz 1 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadControlsFile(bad, nil); err == nil || err.Error() != "bad.txt, line 2: zz is not a control of a controller" {
		t.Errorf("a wrong file: %v", err)
	}
	if _, err := ReadControlsFile(filepath.Join(dir, "none.txt"), nil); err == nil || !strings.HasPrefix(err.Error(), "cannot read the mapping: ") {
		t.Errorf("no file: %v", err)
	}
	// A file far over the most is not read whole.
	big := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(big, bytes.Repeat([]byte(" "), 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadControlsFile(big, nil); err == nil || !strings.HasSuffix(err.Error(), "the mapping is longer than 16 KB") {
		t.Errorf("a file of a megabyte: %v", err)
	}
}
