package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestEndToEndStopsWhenStopped runs the part of tests/e2e.sh that makes its work folder,
// then stops it as ctrl+c or kill would: it ends there, with status 130, and the folder is
// gone. A trap that only removes the folder would let the test go on without it.
func TestEndToEndStopsWhenStopped(t *testing.T) {
	// The end-to-end test is a bash script for Linux and macOS.
	if runtime.GOOS == "windows" {
		t.Skip("tests/e2e.sh runs on Linux and macOS")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash to run the script with")
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "tests", "e2e.sh"))
	if err != nil {
		t.Fatal(err)
	}
	// From the line that makes the folder to the one after the traps.
	text := string(data)
	start := strings.Index(text, "work=$(mktemp -d)")
	end := strings.Index(text, "export ARM32ON64_KEY")
	if start < 0 || end < start {
		t.Fatal("tests/e2e.sh no longer makes its work folder as this test expects")
	}
	for _, sig := range []string{"INT", "TERM"} {
		t.Run(sig, func(t *testing.T) {
			// The folder's name goes to a file, then the script stops itself; a line after
			// that must never run.
			mark := filepath.Join(t.TempDir(), "work")
			part := text[start:end] + "echo \"$work\" > \"$MARK\"\nkill -" + sig + " $$\necho went on\n"
			cmd := exec.Command(bash, "-c", part)
			// By a variable, not inside the script: the folder's name may have a space.
			cmd.Env = append(os.Environ(), "MARK="+mark)
			out, err := cmd.CombinedOutput()
			code := 0
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			}
			if strings.Contains(string(out), "went on") || code != 130 {
				t.Fatalf("exit %d, printed %q", code, out)
			}
			work, err := os.ReadFile(mark)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(strings.TrimSpace(string(work))); !os.IsNotExist(err) {
				t.Fatalf("the work folder stays: %v", err)
			}
		})
	}
}
