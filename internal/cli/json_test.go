package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanggu12/arm32on64/internal/version"
)

// TestJSONOnEveryCommand gives the commands that act a JSON result too: set, start,
// report, key export and key import.
func TestJSONOnEveryCommand(t *testing.T) {
	dir := t.TempDir()
	pw := filepath.Join(dir, "password")
	if err := os.WriteFile(pw, []byte("correct horse battery\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	export := filepath.Join(dir, "key.export")
	for _, c := range []struct {
		args []string
		has  []string // the fields the result must have
	}{
		{[]string{"set", "-s", "R5CX10ABCDE", "org.example.marblerun", "framerate=60"}, []string{"package", "serial", "settings"}},
		{[]string{"start", "-s", "R5CX10ABCDE", "org.example.marblerun"}, []string{"package", "serial"}},
		{[]string{"report", "-s", "R5CX10ABCDE", "org.example.marblerun", "-o", dir}, []string{"path"}},
		{[]string{"key", "export", export, "--password-file", pw}, []string{"path"}},
		{[]string{"key", "import", export, "--password-file", pw}, []string{"fingerprint", "replaced"}},
	} {
		code, out, errOut := run(t, append(c.args, "--json")...)
		var got map[string]any
		if code != 0 || json.Unmarshal([]byte(out), &got) != nil {
			t.Errorf("%v: exit %d, printed %q, said %q", c.args, code, out, errOut)
			continue
		}
		for _, f := range c.has {
			if _, ok := got[f]; !ok {
				t.Errorf("%v: no %q in %s", c.args, f, out)
			}
		}
	}
}

// TestJSONFailure prints a failure as JSON on stdout under --json, with the exit status,
// for a program that reads only stdout: a wrong command line too, wherever its --json is.
func TestJSONFailure(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		says string // "" when the arguments ask for no JSON
	}{
		// A wrong package name: refused before any device is looked for.
		{[]string{"start", "--json", "bad name"}, `"bad name" is not a package name`},
		{[]string{"list", "--bad", "--json"}, "unknown flag: --bad"},
		{[]string{"list", "--json=true", "--bad"}, "unknown flag: --bad"},
		{[]string{"key", "exprot", "--json", "key.export"}, `unknown command "exprot" for "arm32on64 key"`},
		{[]string{"key", "--json"}, "unknown flag: --json"},
		{[]string{"nosuch", "--json"}, `unknown command "nosuch" for "arm32on64"`},
		{[]string{"--json"}, "unknown flag: --json"},
		// After --, it is the name of something.
		{[]string{"list", "--bad", "--", "--json"}, ""},
		{[]string{"list", "--bad", "--json=false"}, ""},
		{[]string{"list", "--bad"}, ""},
	} {
		cmd := exec.Command(exe, c.args...)
		cmd.Env = append(os.Environ(), childEnv+"=1")
		out, _ := cmd.Output()
		if cmd.ProcessState.ExitCode() != 2 {
			t.Errorf("%v: exit %d", c.args, cmd.ProcessState.ExitCode())
		}
		if c.says == "" {
			if len(out) > 0 {
				t.Errorf("%v: printed %q", c.args, out)
			}
			continue
		}
		var got struct {
			Error  string `json:"error"`
			Status int    `json:"status"`
		}
		if err := json.Unmarshal(out, &got); err != nil || got.Status != 2 || got.Error != c.says {
			t.Errorf("%v: printed %q (%v)", c.args, out, err)
		}
	}
}

// TestVersionJSON gives the version to a program as every other result.
func TestVersionJSON(t *testing.T) {
	code, out, errOut := run(t, "version", "--json")
	var got struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(out), &got); code != 0 || err != nil || got.Version != version.String() {
		t.Errorf("exit %d, printed %q, said %q", code, out, errOut)
	}
	// And to a person in the one line of --version.
	_, plain, _ := run(t, "version")
	if _, flag, _ := run(t, "--version"); plain != flag || plain != "arm32on64 "+version.String()+"\n" {
		t.Errorf("version prints %q, --version %q", plain, flag)
	}
}

// TestSteps gives a program that shows the progress each step as a line of JSON on stderr, while the result comes on
// stdout as with --json alone, which keeps stderr quiet.
func TestSteps(t *testing.T) {
	code, out, errOut := run(t, "pack", "game.apk", "--json", "--steps")
	var res struct {
		Output string `json:"output"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &res) != nil || res.Output == "" {
		t.Fatalf("exit %d, printed %q, said %q", code, out, errOut)
	}
	// Every line on stderr is a step, with a name: nothing else is mixed in.
	var names []string
	for _, line := range strings.Split(strings.TrimSuffix(errOut, "\n"), "\n") {
		var s struct {
			Name  string `json:"name"`
			Done  int64  `json:"done"`
			Total int64  `json:"total"`
		}
		if err := json.Unmarshal([]byte(line), &s); err != nil || s.Name == "" {
			t.Fatalf("stderr has %q, which is no step (%v)", line, err)
		}
		names = append(names, s.Name)
	}
	if len(names) < 2 || names[0] != "Reading" {
		t.Errorf("the steps are %q", names)
	}
	// Without it, a program that asked for JSON hears nothing on stderr.
	if code, _, errOut := run(t, "pack", "game.apk", "--json"); code != 0 || errOut != "" {
		t.Errorf("--json alone: exit %d, said %q", code, errOut)
	}
}
