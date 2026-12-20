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
	busyFile = func() (string, error) { return file, nil }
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
	busyFile = func() (string, error) { return file, nil }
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
	// Nobody else may hold it, nor take it away.
	if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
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
	busyFile = func() (string, error) { return filepath.Join(file, "no", "folder"), nil }
	if done, err = claim("A", "org.example.one"); err != nil {
		t.Errorf("without a place for it: %v", err)
	}
	done()
	// Nor is there one without a home folder.
	busyFile = func() (string, error) { return "", os.ErrNotExist }
	if done, err = claim("A", "org.example.one"); err != nil {
		t.Errorf("without a home folder: %v", err)
	}
	done()
}

// TestLockIsTheUsers holds that the lock is in this user's own cache folder, in a folder only this user can open.
func TestLockIsTheUsers(t *testing.T) {
	home := t.TempDir()
	// Where every system takes its cache folder from.
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("HOME", home)
	t.Setenv("LocalAppData", filepath.Join(home, "cache"))
	path, err := defaultBusyFile()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, home+string(filepath.Separator)) || filepath.Base(path) != "restore.lock" {
		t.Fatalf("the lock is at %s, outside %s", path, home)
	}
	f, err := openBusy(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if runtime.GOOS == "windows" {
		return
	}
	for p, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want %v", p, info, err, want)
		}
	}
}
