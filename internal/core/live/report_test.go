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

// noteRules answer a report of org.example.app whose report folder lists the given files, the bootstrap's note among
// them, which says it is about the process 4321; every other file is a line of a log.
func noteRules(t *testing.T, listing string) {
	read := `exec-out content read --user \$\(am get-current-user\) --uri '?content://org\.example\.app\.arm32on64/report/`
	adbtest.New(t, append(deviceRules(appSettingsOut),
		adbtest.Rule{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/report$`, Out: listing},
		adbtest.Rule{Match: read + `no-runtime\.txt`, Out: "arm32on64 0.7.1 packed this app with runtime 0.7.1, and no library of the app went through the runtime.\n" +
			"process: 4321\ntime: 2026-12-09 22:03:40\n"},
		adbtest.Rule{Match: read, Out: "a line\n"},
		adbtest.Rule{Match: `shell logcat`, Out: ""},
	)...)
}

// TestReportSaysTheRuntimeDidNotStart says in the summary that the runtime did not start where the bootstrap's note is
// there and no session log of the process it names, whatever logs of other starts there are; and not where there is
// such a log, nor where there is no note.
func TestReportSaysTheRuntimeDidNotStart(t *testing.T) {
	fixedClock(t)
	const said = "runtime: it did not start in this app: no library of the app went through it (logs/no-runtime.txt)\n"
	for _, c := range []struct {
		name, listing string
		says          bool
	}{
		{"the note alone", "Row: 0 name=no-runtime.txt, size=120\n", true},
		{"the note and logs of other starts", "Row: 0 name=session-20261209-215000-1111.log, size=7\nRow: 1 name=session-20261209-215500-14321.log, size=7\n" +
			"Row: 2 name=no-runtime.txt, size=120\n", true},
		{"a log of that process", "Row: 0 name=session-20261209-220340-4321.log, size=7\nRow: 1 name=no-runtime.txt, size=120\n", false},
		{"the older part of a log of that process", "Row: 0 name=session-20261209-220340-4321.log.1, size=7\nRow: 1 name=no-runtime.txt, size=120\n", false},
		{"no note", "Row: 0 name=session-20261209-215000-1111.log, size=7\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			noteRules(t, c.listing)
			got, err := New(Options{Version: "0.7.1"}).Report(context.Background(), "emulator-5554", "org.example.app", t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			entries := reportZip(t, got)
			if strings.Contains(entries["summary.txt"], said) != c.says {
				t.Errorf("summary, which should say it %v:\n%s", c.says, entries["summary.txt"])
			}
			// The note goes into the zip as the runtime's logs do.
			if strings.Contains(c.listing, "no-runtime.txt") && !strings.Contains(entries["logs/no-runtime.txt"], "\nprocess: 4321\n") {
				t.Errorf("the note in the zip: %q", entries["logs/no-runtime.txt"])
			}
		})
	}
}

// TestRuntimeMissedReadsTheNote takes the process from the note's line alone, and goes by any session log where the note
// names none.
func TestRuntimeMissedReadsTheNote(t *testing.T) {
	for _, c := range []struct {
		note, session string
		missed        bool
	}{
		{"process: 77\n", "session-20261209-215000-7.log", true},
		{"process: 77\n", "session-20261209-215000-77.log", false},
		{"the app's own words\n", "", true},
		{"the app's own words\n", "session-20261209-215000-7.log", false},
		{"process: 7x\n", "session-20261209-215000-7.log", false},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "no-runtime.txt"), []byte("first line\n"+c.note), 0o600); err != nil {
			t.Fatal(err)
		}
		if c.session != "" {
			if err := os.WriteFile(filepath.Join(dir, c.session), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := runtimeMissed(dir); got != c.missed {
			t.Errorf("note %q, log %q: %v", c.note, c.session, got)
		}
	}
	if runtimeMissed("") || runtimeMissed(t.TempDir()) {
		t.Error("no folder, or no note, is taken for a runtime that did not start")
	}
}

// TestReportKeepsTheAppsOwnLines keeps in logcat.txt the lines of the runtime, of the bootstrap and of a crash, and the
// app's own warnings and errors of any tag, always; where the runtime wrote none, the app's other lines too, the last of
// them; and never another app's.
func TestReportKeepsTheAppsOwnLines(t *testing.T) {
	fixedClock(t)
	old := appLinesMost
	appLinesMost = 2
	t.Cleanup(func() { appLinesMost = old })
	// A process ID of five digits follows the user ID's colon at once, as Android writes it.
	log := "--------- beginning of main\n" +
		"12-09 22:03:40.100 10168: 4321  4321 I arm32on64: packed by arm32on64 0.7.1, runtime 0.7.1: 25 libraries of 32-bit ARM code, which the runtime runs\n" +
		"12-09 22:03:40.200 10168:14321 14321 I GameLoader: loading libgame.so from /data/user/0/org.example.app/app_lib\n" +
		"12-09 22:03:40.300 10168: 4321  4321 D GameLoader: copying libsound.so\n" +
		"12-09 22:03:40.400  1000:   600   700 I ActivityManager: Start proc 4321:org.example.app/u0a168\n" +
		"12-09 22:03:40.500 10207  5555  5555 E Other   : another app's error\n" +
		"12-09 22:03:40.600 10207  5555  5555 W arm32on64: another packed app's line\n" +
		"12-09 22:03:40.700 10168:14321 14321 I GameMain: starting\n" +
		"12-09 22:03:40.900 10168: 4321  4321 W arm32on64: the runtime did not start: no library of the app went through arm32on64\n" +
		"--------- beginning of crash\n" +
		"12-09 22:03:41.000 10168: 4321  4321 E GameMain: the main thread is running already: a library failed to load?\n" +
		"12-09 22:03:41.100 1010168  4321  4321 W GameMain: in a work profile\n"
	rules := func(log string) []adbtest.Rule {
		return append(deviceRules(appSettingsOut),
			adbtest.Rule{Match: `shell content query --user \$\(am get-current-user\) --uri content://org\.example\.app\.arm32on64/report$`},
			adbtest.Rule{Match: `find \. -type f`, Code: 1},
			adbtest.Rule{Match: `shell logcat -d -v threadtime -v uid$`, Out: log})
	}
	adbtest.New(t, rules(log)...)
	got, err := New(Options{Version: "0.7.1"}).Report(context.Background(), "emulator-5554", "org.example.app", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Ours, the errors and warnings, and the last two of the app's other lines: the first of those is left out.
	want := []string{"packed by arm32on64", "copying libsound.so", "GameMain: starting", "the runtime did not start", "a library failed to load?",
		"in a work profile"}
	logcat := reportZip(t, got)["logcat.txt"]
	lines := strings.Split(strings.TrimSuffix(logcat, "\n"), "\n")
	if len(lines) != len(want) {
		t.Fatalf("logcat.txt:\n%s", logcat)
	}
	for i, w := range want {
		if !strings.Contains(lines[i], w) {
			t.Errorf("line %d: %q, want %q", i, lines[i], w)
		}
	}

	// The runtime wrote: its lines, ours, and the app's warnings and errors, which say why a game stops.
	adbtest.New(t, rules(log+"12-09 22:03:41.200 10168: 4321  4321 I arm32   : arm32: settings: all defaults\n"+
		"12-09 22:03:41.300 10168: 4321  4321 E GameMain: The vulkan hardware level does not meet the minimum requirement\n")...)
	got, err = New(Options{Version: "0.7.1"}).Report(context.Background(), "emulator-5554", "org.example.app", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	logcat = reportZip(t, got)["logcat.txt"]
	for _, w := range []string{"packed by arm32on64", "the runtime did not start", "a library failed to load?", "all defaults", "minimum requirement"} {
		if !strings.Contains(logcat, w) {
			t.Errorf("logcat.txt with the runtime's lines has no %q:\n%s", w, logcat)
		}
	}
	for _, w := range []string{"GameLoader", "GameMain: starting", "another", "ActivityManager"} {
		if strings.Contains(logcat, w) {
			t.Errorf("logcat.txt with the runtime's lines has %q:\n%s", w, logcat)
		}
	}
}

// TestParseLogLine reads the user ID, the priority and the tag in each way Android writes them.
func TestParseLogLine(t *testing.T) {
	for line, want := range map[string]logLine{
		"12-13 14:56:47.955 10168  5641  5641 I arm32   : arm32: x":   {uid: 10168, priority: "I", tag: "arm32"},
		"12-13 14:56:53.054 10168: 5641  5641 E AndroidRuntime: x":    {uid: 10168, priority: "E", tag: "AndroidRuntime"},
		"12-13 14:56:53.054 10168:15641 15641 W arm32on64: x":         {uid: 10168, priority: "W", tag: "arm32on64"},
		"12-13 14:56:53.054 1010168  5641  5641 F libc    : Fatal":    {uid: 1010168, priority: "F", tag: "libc"},
		"12-13 14:56:53.054 10168: 5641  5641 I chromium: [INFO:x] y": {uid: 10168, priority: "I", tag: "chromium"},
	} {
		got, ok := parseLogLine(line)
		want.text = line
		if !ok || got != want {
			t.Errorf("%q: %+v, want %+v", line, got, want)
		}
	}
	for _, line := range []string{"", "--------- beginning of main", "12-13 14:56:53.054  root:   600   700 I init: x"} {
		if _, ok := parseLogLine(line); ok {
			t.Errorf("%q is taken for a line of an app", line)
		}
	}
}
