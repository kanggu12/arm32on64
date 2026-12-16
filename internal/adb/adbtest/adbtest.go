// Package adbtest stands in for adb in tests. The test binary itself plays adb: a test
// points ARM32ON64_ADB at it and gives the answers, and the binary, started again as
// adb, answers with them. It runs wherever the tests run, with no shell.
package adbtest

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// dirEnv tells a started test binary to play adb, with the answers in that folder.
const dirEnv = "ARM32ON64_FAKE_ADB_DIR"

// Rule is one answer: the first rule whose pattern matches the arguments is used.
type Rule struct {
	Match string // a regular expression for the arguments, joined by spaces
	Out   string // what adb prints on stdout
	Err   string // what it prints on stderr
	Code  int    // its exit status
	Wait  int    // milliseconds it takes before it answers, as a device that waits for its person does
	Stall int    // how many of its calls stand still first: they take no input and do not end by themselves
	// File is a file on this computer that stands for one on the device: its bytes follow Out, or the block of it that a
	// dd in the arguments asks for.
	File string
	// Gives is a file or a folder on this computer that pull and backup write to the path they were given.
	Gives string
	// Times is how many calls the rule answers before the rules after it take over; 0 for all of them.
	Times int
	// Caught is a regular expression: what its first group matched in the last call it fits takes the place of CAUGHT in Out.
	Caught string
}

// Main plays adb when a test started this binary for that, and returns otherwise. A
// package's TestMain calls it first.
func Main() {
	dir := os.Getenv(dirEnv)
	if dir == "" {
		return
	}
	os.Exit(serve(dir, os.Args[1:]))
}

// serve answers one adb command by the rules in dir, and records it.
func serve(dir string, args []string) int {
	joined := strings.Join(args, " ")
	// Every call, one per line, for the test to check.
	if f, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, joined)
		f.Close()
	}
	data, err := os.ReadFile(filepath.Join(dir, "rules.json"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake adb:", err)
		return 1
	}
	var rules []Rule
	if err := json.Unmarshal(data, &rules); err != nil {
		fmt.Fprintln(os.Stderr, "fake adb:", err)
		return 1
	}
	for _, r := range rules {
		if regexp.MustCompile(r.Match).MatchString(joined) && (r.Times == 0 || matching(dir, r.Match) <= r.Times) {
			// This call is in the record already.
			if r.Stall > 0 && matching(dir, r.Match) <= r.Stall {
				time.Sleep(time.Minute)
				return 1
			}
			// What the command was fed, for the test to check.
			if len(args) >= 4 && args[2] == "shell" && args[3] == "-T" {
				data, _ := io.ReadAll(os.Stdin)
				os.WriteFile(filepath.Join(dir, "stdin"), data, 0o600)
			}
			time.Sleep(time.Duration(r.Wait) * time.Millisecond)
			os.Stdout.WriteString(r.said(dir))
			if err := r.files(args, joined); err != nil {
				fmt.Fprintln(os.Stderr, "fake adb:", err)
				return 1
			}
			os.Stderr.WriteString(r.Err)
			return r.Code
		}
	}
	fmt.Fprintf(os.Stderr, "fake adb: no answer for %q\n", joined)
	return 1
}

// ddBlock is the part of a file that a dd copies.
var ddBlock = regexp.MustCompile(`bs=(\d+) skip=(\d+) count=1\b`)

// files prints File and writes Gives.
func (r Rule) files(args []string, joined string) error {
	if r.File != "" {
		f, err := os.Open(r.File)
		if err != nil {
			return err
		}
		defer f.Close()
		var from io.Reader = f
		if m := ddBlock.FindStringSubmatch(joined); m != nil {
			size, _ := strconv.ParseInt(m[1], 10, 64)
			skip, _ := strconv.ParseInt(m[2], 10, 64)
			from = io.NewSectionReader(f, skip*size, size)
		}
		if _, err := io.Copy(os.Stdout, from); err != nil {
			return err
		}
	}
	if r.Gives == "" {
		return nil
	}
	// pull has the path last, and backup after its -f.
	to := args[len(args)-1]
	if i := slices.Index(args, "-f"); i >= 0 {
		to = args[i+1]
	}
	if st, err := os.Stat(r.Gives); err != nil {
		return err
	} else if st.IsDir() {
		return os.CopyFS(to, os.DirFS(r.Gives))
	}
	data, err := os.ReadFile(r.Gives)
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, 0o600)
}

// said is Out with what Caught stands for.
func (r Rule) said(dir string) string {
	if r.Caught == "" {
		return r.Out
	}
	data, _ := os.ReadFile(filepath.Join(dir, "calls"))
	caught := ""
	for _, m := range regexp.MustCompile(r.Caught).FindAllStringSubmatch(string(data), -1) {
		caught = m[1]
	}
	return strings.ReplaceAll(r.Out, "CAUGHT", caught)
}

// matching counts the recorded calls that a pattern matches.
func matching(dir, pattern string) int {
	data, _ := os.ReadFile(filepath.Join(dir, "calls"))
	n := 0
	for _, call := range strings.Split(string(data), "\n") {
		if call != "" && regexp.MustCompile(pattern).MatchString(call) {
			n++
		}
	}
	return n
}

// Fake is the adb a test set up.
type Fake struct {
	dir  string // the rules, the calls and the last stdin
	Path string // the binary to run as adb
}

// New makes this test binary the adb that adb.Find returns, for the rest of the test,
// answering by the rules.
func New(t *testing.T, rules ...Rule) *Fake {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := &Fake{dir: t.TempDir(), Path: exe}
	// The version arm32on64 checks first, after the test's own rules so that a test can
	// give another.
	rules = append(rules, Rule{Match: `^version$`, Out: "Android Debug Bridge version 1.0.41\nVersion 35.0.2-12147458\n"})
	data, err := json.Marshal(rules)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "rules.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(dirEnv, f.dir)
	t.Setenv("ARM32ON64_ADB", exe)
	// A server named here is adb's to reach: the tests look for none on this computer.
	t.Setenv("ADB_SERVER_SOCKET", "tcp:localhost:1")
	// Under go test -race the stand-in is a race build too, which waits a second at its end for other threads' reports.
	// It has no other threads, and a test makes dozens of calls.
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	return f
}

// Calls lists the commands adb was given, in order, each as its arguments joined by spaces.
func (f *Fake) Calls() []string {
	data, _ := os.ReadFile(filepath.Join(f.dir, "calls"))
	text := strings.TrimRight(string(data), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// Stdin is what the last shell -T command was fed.
func (f *Fake) Stdin() []byte {
	data, _ := os.ReadFile(filepath.Join(f.dir, "stdin"))
	return data
}

// Called reports whether some call matches a regular expression.
func (f *Fake) Called(pattern string) bool {
	re := regexp.MustCompile(pattern)
	for _, c := range f.Calls() {
		if re.MatchString(c) {
			return true
		}
	}
	return false
}

// The answers of a device for the commands every action starts with, in the formats
// Android 11 prints: adb devices, and the properties that describe a device.
var (
	// DevicesOut lists one ready device and one waiting for USB debugging to be allowed.
	DevicesOut = "List of devices attached\nemulator-5554\tdevice\n0123456789ABCDEF\tunauthorized\n\n"
	// DescribeOut is the model, Android, SDK, ABIs and 32-bit ABIs of emulator-5554.
	DescribeOut = "Example Phone\n11\n30\nx86_64,x86,arm64-v8a,armeabi-v7a,armeabi\nx86,armeabi-v7a,armeabi\n"
)

// DeviceRules answer adb devices and the description of emulator-5554.
func DeviceRules() []Rule {
	return []Rule{
		{Match: `^devices$`, Out: DevicesOut},
		{Match: `^-s emulator-5554 shell echo "\$\(getprop ro\.product\.model\)"`, Out: DescribeOut},
	}
}
