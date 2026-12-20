package live

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb/adbtest"
)

// reportRules answer a report of org.example.app with no report folder.
func reportRules(t *testing.T) {
	adbtest.New(t, append(deviceRules(appSettingsOut),
		adbtest.Rule{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/report$`},
		adbtest.Rule{Match: `find \. -type f`, Code: 1},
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

// reportZip reads the entries of a report: name to contents.
func reportZip(t *testing.T, file string) map[string]string {
	t.Helper()
	z, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	out := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(data)
	}
	return out
}

// smallReports makes a report take at most 10 bytes of a file and 30 in all, for the rest of the test.
func smallReports(t *testing.T) {
	file, all := reportFileMost, reportMost
	reportFileMost, reportMost = 10, 30
	t.Cleanup(func() { reportFileMost, reportMost = file, all })
}

// TestReportTakesWhatFits takes from the app's report folder only the names the runtime makes, none that Windows keeps for
// its devices, no more of a file or of all of them than a report takes, and says what it cut.
func TestReportTakesWhatFits(t *testing.T) {
	smallReports(t)
	fixedClock(t)
	listing := "Row: 0 name=session-1.log, size=4\n" +
		"Row: 1 name=session-2.log, size=4\n" + // more comes than it says, and than a file may be
		"Row: 2 name=session-3.log, size=900\n" +
		"Row: 3 name=CON.log, size=3\n" +
		"Row: 4 name=logs/aux, size=3\n" +
		"Row: 5 name=../out, size=3\n" +
		"Row: 6 name=lpt1, size=3\n" +
		"Row: 7 name=hang-1.txt, size=8\n" // past what all of them may be
	read := `exec-out content read --user \$\(am get-current-user\) --uri '?content://org\.example\.app\.arm32on64/report/`
	adbtest.New(t, append(deviceRules(appSettingsOut),
		adbtest.Rule{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/report$`, Out: listing},
		adbtest.Rule{Match: read + `session-1\.log`, Out: "one\n"},
		adbtest.Rule{Match: read + `session-2\.log`, Out: "two\nand a lot more"},
		adbtest.Rule{Match: read + `session-3\.log`, Out: strings.Repeat("3", 900)},
		adbtest.Rule{Match: read + `hang-1\.txt`, Out: "12345678"},
		adbtest.Rule{Match: read, Out: "taken"},
		adbtest.Rule{Match: `shell logcat`, Out: "a line\n"},
	)...)
	got, err := New(Options{Version: "0.1.0"}).Report(context.Background(), "emulator-5554", "org.example.app", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	entries := reportZip(t, got)
	// The newest first, until the room is gone.
	want := map[string]string{"logs/session-3.log": "3333333333", "logs/session-2.log": "two\nand a ", "logs/session-1.log": "one\n",
		"logs/hang-1.txt": "123456"}
	for name, text := range want {
		if entries[name] != text {
			t.Errorf("%s: %q, want %q", name, entries[name], text)
		}
	}
	for name := range entries {
		if strings.HasPrefix(name, "logs/") && want[name] == "" {
			t.Errorf("%s was taken", name)
		}
	}
	if !strings.Contains(entries["summary.txt"], "report folder: 3 files cut short or left out, as a report takes at most 0 MB of a file and 0 MB in all") {
		t.Errorf("summary:\n%s", entries["summary.txt"])
	}
}

// TestReportReadsTheFolderOnOldAndroid reads the report folder with the shell where the app's provider has nothing to
// give, as on Android 10 and older, with the same names refused.
func TestReportReadsTheFolderOnOldAndroid(t *testing.T) {
	fixedClock(t)
	folder := `/sdcard/Android/data/org\.example\.app/files/arm32on64`
	adbtest.New(t, append(deviceRules(appSettingsOut),
		adbtest.Rule{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/report$`},
		adbtest.Rule{Match: `shell cd '?` + folder + `'? && find \. -type f$`, Out: "./session-1.log\n./NUL\n./a b\n./logs/stats.txt\n"},
		adbtest.Rule{Match: `exec-out cat '?` + folder + `/session-1\.log'?$`, Out: "one\n"},
		adbtest.Rule{Match: `exec-out cat '?` + folder + `/logs/stats\.txt'?$`, Out: "fps 60\n"},
		adbtest.Rule{Match: `exec-out cat`, Out: "taken"},
		adbtest.Rule{Match: `shell logcat`, Out: "a line\n"},
	)...)
	got, err := New(Options{Version: "0.1.0"}).Report(context.Background(), "emulator-5554", "org.example.app", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for name := range reportZip(t, got) {
		names = append(names, name)
	}
	slices.Sort(names)
	if want := []string{"logcat.txt", "logs/logs/stats.txt", "logs/session-1.log", "summary.txt"}; !slices.Equal(names, want) {
		t.Errorf("entries %v, want %v", names, want)
	}
}

// TestReportFileNames refuses the names Windows keeps for its devices, with or without an extension, in any case and in
// any folder, and names that lead out.
func TestReportFileNames(t *testing.T) {
	for name, want := range map[string]bool{
		"session-20261209.log": true, "logs/hang.txt": true, "console.log": true, "com10.log": true, "conx": true,
		"CON": false, "con.log": false, "Aux.txt.gz": false, "nul": false, "COM1": false, "lpt9.log": false,
		"logs/prn": false, "PRN/x.log": false, "../x": false, "a/../b": false, ".hidden": false, "a b": false, "": false,
	} {
		if got := reportFile(name); got != want {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
}
