package live

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// holdClaim is this program run once more as another arm32on64, which claims an app until its input ends.
func holdClaim(file string) {
	busyFile = func() string { return file }
	if _, err := claim("A", "org.example.one"); err != nil {
		os.Stdout.WriteString(err.Error() + "\n")
		return
	}
	os.Stdout.WriteString("claimed\n")
	bufio.NewReader(os.Stdin).ReadString('\n')
}

// TestOneRestoreAtATime holds that an app on a device takes data from one arm32on64 at a time, that another app and another
// device are free, and that one that was killed holds nothing.
func TestOneRestoreAtATime(t *testing.T) {
	file := filepath.Join(t.TempDir(), "lock")
	was := busyFile
	busyFile = func() string { return file }
	t.Cleanup(func() { busyFile = was })
	other := exec.Command(os.Args[0])
	other.Env = append(os.Environ(), "ARM32ON64_TEST_CLAIM="+file)
	in, err := other.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := other.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "claimed\n" {
		t.Fatalf("the other one says %q, %v", line, err)
	}
	// Another user of this computer has to open it too.
	if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o666 {
		t.Errorf("the file of the lock: %v, %v", info, err)
	}
	if _, err := claim("A", "org.example.one"); err == nil || !strings.Contains(err.Error(), "another arm32on64 is putting data into org.example.one on A") {
		t.Errorf("while the other one is at it: %v", err)
	}
	for _, free := range [][2]string{{"A", "org.example.two"}, {"B", "org.example.one"}} {
		done, err := claim(free[0], free[1])
		if err != nil {
			t.Fatalf("%s on %s: %v", free[1], free[0], err)
		}
		done()
	}
	// Ended without a chance to clean up.
	other.Process.Kill()
	other.Wait()
	done, err := claim("A", "org.example.one")
	if err != nil {
		t.Fatalf("after its end: %v", err)
	}
	done()
	// Where no such file can be, there is no lock, and a restore goes on.
	busyFile = func() string { return filepath.Join(file, "no", "folder") }
	if done, err = claim("A", "org.example.one"); err != nil {
		t.Errorf("without a place for it: %v", err)
	}
	done()
}
