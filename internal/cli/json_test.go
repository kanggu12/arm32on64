package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
// for a program that reads only stdout.
func TestJSONFailure(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A wrong package name: refused before any device is looked for.
	cmd := exec.Command(exe, "start", "--json", "bad name")
	cmd.Env = append(os.Environ(), childEnv+"=1")
	out, _ := cmd.Output()
	var got struct {
		Error  string `json:"error"`
		Status int    `json:"status"`
	}
	if err := json.Unmarshal(out, &got); err != nil || got.Status != 2 || got.Error != `"bad name" is not a package name` {
		t.Fatalf("printed %q (%v)", out, err)
	}
	if cmd.ProcessState.ExitCode() != 2 {
		t.Fatalf("exit %d", cmd.ProcessState.ExitCode())
	}
}
