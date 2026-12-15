package cli

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"testing"
)

// childEnv makes the test binary run the command line in its arguments, as arm32on64 would.
const childEnv = "ARM32ON64_CLI_TEST_CHILD"

// TestMain runs the command line when a test started this binary for that, and the tests
// otherwise.
func TestMain(m *testing.M) {
	if os.Getenv(childEnv) != "" {
		os.Exit(Execute())
	}
	os.Exit(m.Run())
}

// TestClosedPipeStops ends the command as ctrl+c does when its output goes to a pipe that
// was closed (`| head` that has read enough): with status 130 after its own clean-up, not
// killed on the spot by the signal, which leaves its work files behind.
func TestClosedPipeStops(t *testing.T) {
	// Windows has no such signal.
	if runtime.GOOS == "windows" {
		t.Skip("no SIGPIPE on Windows")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	// Nobody reads: the first write fails.
	r.Close()
	defer w.Close()
	cmd := exec.Command(exe, "settings")
	cmd.Env = append(os.Environ(), childEnv+"=1")
	cmd.Stdout, cmd.Stderr = w, w
	err = cmd.Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 130 {
		t.Fatalf("ended with %v, want status 130", err)
	}
}
