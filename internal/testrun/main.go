// Command testrun runs go test and says which tests did not run, and why: go test itself keeps quiet about a test that
// was skipped, and a check that has not run for months looks like one that passes.
//
//	go run ./internal/testrun [flags and packages of go test]
//
// On CI, where everything a test needs is there or can be put there, a skipped test fails the run unless it is listed in
// allowed below. CI is set there, by GitHub as by others.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"
)

// skip is a test that may be left out on CI, and why.
type skip struct {
	system string // the system it is left out on, in Go's words; "" for every one
	test   string // its package's folder and its name, * for any part of it
	why    string
}

// allowed is every test that CI may leave out. A test that needs something a runner can be given is none of them.
var allowed = []skip{
	{"", "tui.TestWriteFrames", "checks nothing: it draws the interface's frames for a person who asks for them (A64_FRAMES)"},
	{"darwin", "release.TestWindowsInstaller*", "the script runs on Windows; on a Mac, a job of CI's installs with the other one"},
	{"darwin", "pack.TestPackWritesTheAppOnce", "only Linux counts what a process writes"},
	{"windows", "pack.TestPackWritesTheAppOnce", "only Linux counts what a process writes"},
	{"darwin", "live.TestBundleUnpackedOnce", "only Linux counts what a process writes"},
	{"windows", "live.TestBundleUnpackedOnce", "only Linux counts what a process writes"},
	{"windows", "pack.TestPacksOfOneBundleAtOnce", "Windows replaces no file that another pack is reading back"},
	{"darwin", "pack.TestNativeStarts", "takes the test's own program for a library, and only Linux's is of the same format (ELF)"},
	{"darwin", "release.TestAppKeyCheck", "checks the script with which a release's first job, on Linux, opens the phone app's key"},
	{"windows", "pack.TestNativeStarts", "takes the test's own program for a library, and only Linux's is of the same format (ELF)"},
	{"windows", "release.*", "the scripts that make a release, and make, run on Linux and macOS; CI installs with install.ps1 in jobs of its own"},
	{"windows", "cli.TestClosedPipeStops", "Windows has no signal for a closed pipe"},
	{"windows", "adb.TestQuote", "reads a device's command line back with sh, which Windows lacks"},
	{"windows", "live.TestFoldersAreMerged", "runs a device's command line with sh, which Windows lacks"},
	{"windows", "live.TestPlaceFolders*", "runs a device's command line with sh, which Windows lacks"},
	{"windows", "live.TestClashes", "runs a device's command line with sh, which Windows lacks"},
	{"windows", "live.TestACutCopyIsClearedOnceItSettles", "runs a device's command line with sh, which Windows lacks"},
	{"windows", "live.TestARestoreClearsWhatAnEarlierOneLeft", "runs a device's command line with sh, which Windows lacks"},
	{"windows", "live.TestRenamesGiveNamesBack", "runs a device's command line with sh, which Windows lacks"},
	{"windows", "update.TestInstallWhereNothingMayBeWritten", "a folder's permissions are no such bits there"},
}

// mayBeSkipped reports whether the list has this test of this system.
func mayBeSkipped(system, test string) bool {
	// A part of a test goes by the test's name.
	test, _, _ = strings.Cut(test, "/")
	for _, a := range allowed {
		if ok, _ := path.Match(a.test, test); ok && (a.system == "" || a.system == system) {
			return true
		}
	}
	return false
}

// event is a line of go test -json.
type event struct {
	Action  string
	Package string
	Test    string
	Output  string
}

// report reads what go test -json gives and writes what go test alone prints: a line for each package, and what a failed
// test said. Then the tests that were skipped, with their words. It returns how many of them CI may not leave out.
func report(events io.Reader, out io.Writer, system string) (int, error) {
	// What each test has said and not been printed yet, by package and test.
	said := map[[2]string][]string{}
	// The order the tests came in, for the ones a package leaves without a result when it ends in a panic.
	order := map[string][]string{}
	type skipped struct{ test, why string }
	var left []skipped
	lines := bufio.NewScanner(events)
	// A line can be a whole frame of the interface.
	lines.Buffer(nil, 64<<20)
	for lines.Scan() {
		var e event
		if err := json.Unmarshal(lines.Bytes(), &e); err != nil {
			// Not go test's: a message of the go command's own.
			fmt.Fprintln(out, lines.Text())
			continue
		}
		key := [2]string{e.Package, e.Test}
		switch e.Action {
		case "build-output":
			// The compiler's messages, of a package that does not build.
			fmt.Fprint(out, e.Output)
		case "output":
			// Which test runs is not news.
			if strings.HasPrefix(e.Output, "=== ") {
				continue
			}
			if _, ok := said[key]; !ok {
				order[e.Package] = append(order[e.Package], e.Test)
			}
			said[key] = append(said[key], e.Output)
		case "fail", "pass", "skip":
			if e.Test != "" {
				if e.Action == "fail" {
					fmt.Fprint(out, strings.Join(said[key], ""))
				}
				if e.Action == "skip" {
					// The last line but the result's own is the reason, after the file and line it was given at.
					why := ""
					for _, l := range said[key] {
						if l = strings.TrimSpace(l); !strings.HasPrefix(l, "--- ") {
							why = l
						}
					}
					left = append(left, skipped{path.Base(e.Package) + "." + e.Test, why})
				}
				delete(said, key)
				continue
			}
			// The package's end: what it said outside its tests, and, where it failed, what tests without a result did.
			for _, test := range order[e.Package] {
				for _, l := range said[[2]string{e.Package, test}] {
					if e.Action == "fail" || (test == "" && strings.TrimSpace(l) != "PASS") {
						fmt.Fprint(out, l)
					}
				}
			}
		}
	}
	if err := lines.Err(); err != nil {
		return 0, err
	}
	refused := 0
	for _, s := range left {
		note := ""
		if !mayBeSkipped(system, s.test) {
			refused++
			note = "  (CI has to run it)"
		}
		fmt.Fprintf(out, "skipped  %s: %s%s\n", s.test, s.why, note)
	}
	return refused, nil
}

func main() {
	cmd := exec.Command("go", append([]string{"test", "-json"}, os.Args[1:]...)...)
	cmd.Stderr = os.Stderr
	events, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "testrun:", err)
		os.Exit(1)
	}
	refused, err := report(events, os.Stdout, runtime.GOOS)
	// A failed test is in the report already.
	failed := cmd.Wait() != nil
	if err != nil {
		fmt.Fprintln(os.Stderr, "testrun:", err)
		failed = true
	}
	// On a computer without the Android SDK, say, its tests are left out, and that is fine: the list above says so.
	if refused > 0 && os.Getenv("CI") != "" {
		fmt.Fprintf(os.Stderr, "testrun: %d tests did not run: give the runner what they need, or list them in internal/testrun with why they cannot\n", refused)
		failed = true
	}
	if failed {
		os.Exit(1)
	}
}
