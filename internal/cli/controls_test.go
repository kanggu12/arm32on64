package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/core/fake"
)

// TestControls shows an app's mapping, writes it to a file and to standard output, puts a file's in its place and
// clears it, each with --json too.
func TestControls(t *testing.T) {
	s := fake.New()
	dir := t.TempDir()
	code, out, errOut := runWith(t, s, "controls", "-s", "R5CX10ABCDE", "org.example.marblerun")
	want := "controller mapping of org.example.marblerun on R5CX10ABCDE: 5 places in landscape\n  landscape\n" +
		"    a             A                  88 %, 78 %\n" +
		"    b             B                  95 %, 60 %\n" +
		"    x             X                  80 %, 60 %\n" +
		"    start         Start              95 %, 8 %\n" +
		"    lstick        Left stick         16 %, 74 %, radius 14 %\n"
	if code != 0 || out != want {
		t.Errorf("show: %d %q %q", code, out, errOut)
	}
	file := filepath.Join(dir, "marble.txt")
	code, out, _ = runWith(t, s, "controls", "-s", "R5CX10ABCDE", "org.example.marblerun", "--export", file)
	text, _ := os.ReadFile(file)
	if code != 0 || out != "wrote the controller mapping of org.example.marblerun on R5CX10ABCDE to "+file+": 5 places in landscape\n" ||
		!strings.HasPrefix(string(text), "# arm32on64 controller\nlandscape\na 0.880 0.780\n") {
		t.Errorf("export: %d %q %q", code, out, text)
	}
	// On standard output the file alone.
	if code, out, _ = runWith(t, s, "controls", "-s", "R5CX10ABCDE", "org.example.marblerun", "--export", "-"); code != 0 || out != string(text) {
		t.Errorf("export to standard output: %d %q", code, out)
	}
	// Into another app, then that app's as JSON.
	code, out, _ = runWith(t, s, "controls", "-s", "R5CX10ABCDE", "com.example.fieldnotes", "--import", file)
	if code != 0 || out != "set the controller mapping of com.example.fieldnotes on R5CX10ABCDE: 5 places in landscape; the app takes it as it comes to the front\n" {
		t.Errorf("import: %d %q", code, out)
	}
	code, out, _ = runWith(t, s, "controls", "-s", "R5CX10ABCDE", "com.example.fieldnotes", "--json")
	var res struct {
		Package  string `json:"package"`
		Controls struct {
			Landscape []map[string]any `json:"landscape"`
			Portrait  []map[string]any `json:"portrait"`
		} `json:"controls"`
		File string `json:"file"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &res) != nil || len(res.Controls.Landscape) != 5 || res.Controls.Portrait == nil ||
		res.Controls.Landscape[4]["radius"] != 0.14 || res.File != "" {
		t.Errorf("json: %d %s", code, out)
	}
	code, out, _ = runWith(t, s, "controls", "-s", "R5CX10ABCDE", "com.example.fieldnotes", "--import", file, "--json")
	if code != 0 || json.Unmarshal([]byte(out), &res) != nil || res.File != file {
		t.Errorf("import --json: %d %s", code, out)
	}
	// Cleared: none left, nothing to export.
	if code, out, _ = runWith(t, s, "controls", "-s", "R5CX10ABCDE", "com.example.fieldnotes", "--clear"); code != 0 ||
		out != "cleared the controller mapping of com.example.fieldnotes on R5CX10ABCDE\n" {
		t.Errorf("clear: %d %q", code, out)
	}
	if code, out, _ = runWith(t, s, "controls", "-s", "R5CX10ABCDE", "com.example.fieldnotes"); code != 0 ||
		out != "com.example.fieldnotes on R5CX10ABCDE has no controller mapping\n" {
		t.Errorf("none: %d %q", code, out)
	}
	if code, _, errOut = runWith(t, s, "controls", "-s", "R5CX10ABCDE", "com.example.fieldnotes", "--export", filepath.Join(dir, "none.txt")); code != 1 ||
		!strings.Contains(errOut, "has no controller mapping to export") {
		t.Errorf("export of none: %d %q", code, errOut)
	}
}

// TestControlsMistakes refuses a wrong command line, and a wrong file by its line, before any device is asked.
func TestControlsMistakes(t *testing.T) {
	dir := t.TempDir()
	wrong := filepath.Join(dir, "wrong.txt")
	if err := os.WriteFile(wrong, []byte("landscape\nturbo 0.5 0.5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(empty, []byte("# nothing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := fake.New()
	// A device that would answer is never asked: the made-up one fails if it is.
	s.Fail["Controls"], s.Fail["SetControls"], s.Fail["Devices"] = "asked", "asked", "asked"
	for _, c := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"controls"}, 2, "one package name"},
		{[]string{"controls", "not a package"}, 2, ""},
		{[]string{"controls", "org.example.marblerun", "--clear", "--export", "x.txt"}, 2, "one of --export, --import and --clear"},
		{[]string{"controls", "org.example.marblerun", "--import", wrong}, 1, "wrong.txt, line 2: turbo is not a control of a controller"},
		{[]string{"controls", "org.example.marblerun", "--import", empty}, 1, empty + " has no places: --clear removes a mapping"},
		{[]string{"controls", "org.example.marblerun", "--import", filepath.Join(dir, "none.txt")}, 1, "cannot read the mapping"},
	} {
		code, _, errOut := runWith(t, s, c.args...)
		if code != c.code || !strings.Contains(errOut, c.says) || strings.Contains(errOut, "asked") {
			t.Errorf("%v: exit %d, said %q", c.args, code, errOut)
		}
	}
	// A native app: nothing there reads it.
	s = fake.New()
	if code, _, errOut := runWith(t, s, "controls", "-s", "R5CX10ABCDE", "org.example.none"); code != 1 || !strings.Contains(errOut, "is not a packed app") {
		t.Errorf("not packed: %d %q", code, errOut)
	}
}
