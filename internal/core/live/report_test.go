package live

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
)

// reportRules answer a report of org.example.app with no report folder.
func reportRules(t *testing.T) {
	adbtest.New(t, append(deviceRules(appSettingsOut),
		adbtest.Rule{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/report$`},
		adbtest.Rule{Match: `pull`, Code: 1},
		adbtest.Rule{Match: `shell logcat`, Out: "a line\n"},
	)...)
}

// fixedClock sets the clock to one second for the rest of the test.
func fixedClock(t *testing.T) {
	old := now
	now = func() time.Time { return time.Date(2026, 12, 9, 22, 3, 51, 0, time.UTC) }
	t.Cleanup(func() { now = old })
}

// TestReportToZipFile writes the report to the file -o names when it ends in .zip, and into
// the folder otherwise.
func TestReportToZipFile(t *testing.T) {
	reportRules(t)
	fixedClock(t)
	dir := t.TempDir()
	want := filepath.Join(dir, "bug.zip")
	got, err := New(Options{Version: "0.1.0"}).Report(context.Background(), "emulator-5554", "org.example.app", want)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(want); got != want || err != nil || !st.Mode().IsRegular() {
		t.Fatalf("wrote %s, %s is %v", got, want, err)
	}
	// A name without .zip is a folder, as before.
	folder := filepath.Join(dir, "reports")
	got, err = New(Options{Version: "0.1.0"}).Report(context.Background(), "emulator-5554", "org.example.app", folder)
	if err != nil || filepath.Dir(got) != folder {
		t.Fatalf("wrote %s: %v", got, err)
	}
}

// TestReportNameTaken gives a second report of the same second a name of its own, and so
// does a zip file named twice.
func TestReportNameTaken(t *testing.T) {
	reportRules(t)
	fixedClock(t)
	dir := t.TempDir()
	s := New(Options{Version: "0.1.0"})
	seen := map[string]bool{}
	for _, out := range []string{dir, dir, filepath.Join(dir, "bug.zip"), filepath.Join(dir, "bug.zip")} {
		got, err := s.Report(context.Background(), "emulator-5554", "org.example.app", out)
		if err != nil {
			t.Fatal(err)
		}
		if seen[got] {
			t.Fatalf("%s written twice", got)
		}
		seen[got] = true
	}
	if !seen[filepath.Join(dir, "arm32on64-report-org.example.app-20261209-220351-2.zip")] || !seen[filepath.Join(dir, "bug-2.zip")] {
		t.Fatalf("names %v", seen)
	}
}

// brokenFile is a report file whose writes fail half way, as on a full disk.
type brokenFile struct{ *os.File }

func (f brokenFile) Write(b []byte) (int, error) {
	n, _ := f.File.Write(b[:len(b)/2])
	return n, errors.New("no space left on device")
}

// TestReportCutLeavesNothing leaves no file at all when the zip cannot be written whole:
// neither a cut zip under the report's name nor its part.
func TestReportCutLeavesNothing(t *testing.T) {
	reportRules(t)
	fixedClock(t)
	old := createReport
	defer func() { createReport = old }()
	createReport = func(path string) (io.WriteCloser, error) {
		f, err := old(path)
		if err != nil {
			return nil, err
		}
		return brokenFile{f.(*os.File)}, nil
	}
	dir := t.TempDir()
	if _, err := New(Options{Version: "0.1.0"}).Report(context.Background(), "emulator-5554", "org.example.app", dir); err == nil {
		t.Fatal("no failure reported")
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}
