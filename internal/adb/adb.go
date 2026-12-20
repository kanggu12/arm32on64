// Package adb runs Android's adb to find devices, install apps, copy files and read and
// change the runtime's settings on a device. It runs the adb found on PATH or in the
// Android SDK, with the environment it was given (ANDROID_ADB_SERVER_PORT included).
package adb

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kanggu12/arm32on64/internal/core"
)

// ADBEnv names an adb binary to use instead of the one found.
const ADBEnv = "ARM32ON64_ADB"

// Client runs one adb binary.
type Client struct {
	Path string // the adb binary
}

// ErrNoADB says adb was not found; the error Find returns says how to install it here.
var ErrNoADB = errors.New("adb was not found")

// PlatformToolsPage is where Google publishes adb for every system.
const PlatformToolsPage = "https://developer.android.com/tools/releases/platform-tools"

// noADB is ErrNoADB with the one command that installs adb on the system goos, and the
// page for every other way.
func noADB(goos string) error {
	// Each system's own package manager, as its people install things.
	install := map[string]string{
		"linux":   "`sudo apt install adb` (Fedora: `sudo dnf install android-tools`)",
		"darwin":  "`brew install --cask android-platform-tools`",
		"windows": "`winget install Google.PlatformTools`",
	}[goos]
	if install == "" {
		return fmt.Errorf("%w: get platform-tools from %s and put adb on PATH, or set %s to it", ErrNoADB, PlatformToolsPage, ADBEnv)
	}
	return fmt.Errorf("%w: install it with %s, or get platform-tools from %s and put adb on PATH", ErrNoADB, install, PlatformToolsPage)
}

// Find returns a client for $ARM32ON64_ADB, adb on PATH, or the adb of an SDK in one of
// the places Android Studio and the package managers put it.
func Find() (*Client, error) {
	if p := os.Getenv(ADBEnv); p != "" {
		return &Client{Path: p}, nil
	}
	if p, err := exec.LookPath("adb"); err == nil {
		return &Client{Path: p}, nil
	}
	if p := findIn(sdkDirs(os.Getenv, runtime.GOOS)); p != "" {
		return &Client{Path: p}, nil
	}
	return nil, noADB(runtime.GOOS)
}

// sdkDirs lists the folders adb may be in, when it is not on PATH: the SDK the variables
// name, Android Studio's SDK on each system, and winget's folder of commands, which a
// shell opened before the install does not have on its PATH yet.
func sdkDirs(getenv func(string) string, goos string) []string {
	home := getenv("HOME")
	if goos == "windows" {
		home = getenv("USERPROFILE")
	}
	var dirs []string
	// The SDK the person named.
	for _, v := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if d := getenv(v); d != "" {
			dirs = append(dirs, filepath.Join(d, "platform-tools"))
		}
	}
	// Android Studio's SDK, where it puts it on Windows, and winget's links.
	if local := getenv("LOCALAPPDATA"); local != "" {
		dirs = append(dirs, filepath.Join(local, "Android", "Sdk", "platform-tools"),
			filepath.Join(local, "Microsoft", "WinGet", "Links"))
	}
	// Android Studio's SDK on Linux and macOS, and a hand-made one.
	if home != "" {
		dirs = append(dirs, filepath.Join(home, "Android", "Sdk", "platform-tools"),
			filepath.Join(home, "Library", "Android", "sdk", "platform-tools"),
			filepath.Join(home, "android-sdk", "platform-tools"))
	}
	return dirs
}

// findIn returns the first adb in dirs, or "".
func findIn(dirs []string) string {
	for _, dir := range dirs {
		for _, name := range []string{"adb", "adb.exe"} {
			p := filepath.Join(dir, name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return ""
}

// MinVersion is the oldest adb arm32on64 works with: adb's own version, the last number
// of "Android Debug Bridge version 1.0.N".
const MinVersion = 39

// versionLine finds adb's version in what `adb version` prints.
var versionLine = regexp.MustCompile(`Android Debug Bridge version 1\.0\.(\d+)`)

// Check runs `adb version` and refuses an adb too old for what arm32on64 asks of it. It
// does not start adb's server: an adb that is too old would replace a newer one.
func (c *Client) Check(ctx context.Context) error {
	out, err := c.run(ctx, "", "version")
	if err != nil {
		// Not adb, or not one that runs here.
		return fmt.Errorf("%s does not run as adb (%v): install adb again, or point %s at a working one", c.Path, err, ADBEnv)
	}
	m := versionLine.FindStringSubmatch(out)
	// A build that words it differently is let through: the commands themselves will say.
	if m == nil {
		return nil
	}
	if n, _ := strconv.Atoi(m[1]); n < MinVersion {
		return fmt.Errorf("adb 1.0.%d at %s is too old (arm32on64 needs 1.0.%d or newer): install a newer one from %s, or set %s to it",
			n, c.Path, MinVersion, PlatformToolsPage, ADBEnv)
	}
	return nil
}

// run runs adb with args (after -s serial when serial is set) and returns its output.
// A failure's error carries what adb said.
func (c *Client) run(ctx context.Context, serial string, args ...string) (string, error) {
	out, _, err := c.runSplit(ctx, serial, args...)
	return out, err
}

// runSplit is run, with what adb printed on stderr kept apart: some device tools report
// failures there and still end with status 0.
func (c *Client) runSplit(ctx context.Context, serial string, args ...string) (string, string, error) {
	full := args
	if serial != "" {
		full = append([]string{"-s", serial}, args...)
	}
	cmd := exec.CommandContext(ctx, c.Path, full...)
	apart(cmd)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	// Stopped by the person: say that, not what the killed adb printed.
	if ctx.Err() != nil {
		return out.String(), errOut.String(), ctx.Err()
	}
	if err != nil {
		// adb's own words, from wherever it put them.
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		return out.String(), errOut.String(), &Error{Args: args, Msg: msg, Err: err}
	}
	return out.String(), errOut.String(), nil
}

// ErrNoProvider says an app has no provider at the address asked: it was not packed by
// arm32on64, or by one before the provider answered that question.
var ErrNoProvider = errors.New("the app's arm32on64 provider is not there")

// Content runs Android's content tool on the device (content query, insert, delete, ...)
// and returns what it printed. The tool reports a provider's failure on stderr and ends
// with status 0 all the same, so the failure is read from its words.
func (c *Client) Content(ctx context.Context, serial, args string) (string, error) {
	out, errOut, err := c.runSplit(ctx, serial, "shell", ContentCommand(args))
	if e := contentError(errOut + "\n" + out); e != nil {
		return out, e
	}
	return out, err
}

// ContentCommand is the device's command for the content tool with args (a verb such as
// query, then its options), run for the user who is at the device now, as Grant does: the
// tool takes the first user when it is not told, and the app of another user is another
// app with data of its own.
func ContentCommand(args string) string {
	verb, rest, _ := strings.Cut(args, " ")
	// --user goes right after the verb, where every verb of the tool takes it.
	return strings.TrimSpace("content " + verb + " --user $(am get-current-user) " + rest)
}

// contentError finds the failure in what the content tool printed, or nil.
func contentError(text string) error {
	if strings.Contains(text, "Could not find provider") || strings.Contains(text, "Unknown authority") {
		return ErrNoProvider
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		// "java.lang.IllegalArgumentException: framerate cannot be fast": the provider's own
		// sentence; the stack lines after it start with "at ".
		if _, msg, ok := strings.Cut(line, "Exception: "); ok && !strings.HasPrefix(line, "at ") {
			return errors.New(strings.TrimSpace(msg))
		}
	}
	if line, ok := firstWith(text, "Error while accessing provider"); ok {
		return errors.New(line)
	}
	return nil
}

// firstWith returns the first line of text that holds a phrase.
func firstWith(text, phrase string) (string, bool) {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, phrase) {
			return strings.TrimSpace(line), true
		}
	}
	return "", false
}

// Error is a failed adb command.
type Error struct {
	Args []string // what adb was asked
	Msg  string   // what it said
	Err  error    // how it ended
}

func (e *Error) Error() string {
	// adb's own words are the most useful part; the command says which step it was.
	what := strings.Join(e.Args, " ")
	if len(what) > 60 {
		what = what[:60] + "..."
	}
	if e.Msg != "" {
		return fmt.Sprintf("adb %s: %s", what, firstLines(e.Msg, 3))
	}
	return fmt.Sprintf("adb %s: %v", what, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

// firstLines keeps the first n lines of text that are not blank.
func firstLines(s string, n int) string {
	lines := strings.FieldsFunc(s, func(r rune) bool { return r == '\n' })
	lines = slices.DeleteFunc(lines, func(l string) bool { return strings.TrimSpace(l) == "" })
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, " / ")
}

// Shell runs a command in the device's shell and returns its output.
func (c *Client) Shell(ctx context.Context, serial, command string) (string, error) {
	return c.run(ctx, serial, "shell", command)
}

// answerWithin is how long a device has to say what it is. adb goes on listing one that left the Wi-Fi, or that hangs,
// as a device, and a question to it would wait for minutes. A device that is well answers within a second.
var answerWithin = 5 * time.Second

// Devices lists the devices adb sees; for those it may talk to, their model, Android and native code. All are asked at
// once, so that one that does not answer holds up none. got, when it is not nil, is given the whole list each time it
// grows: at once as adb has it, with the devices still being asked in the state core.Asking, then again after each
// answer. Each is a list of its own, and the last one is what Devices returns.
func (c *Client) Devices(ctx context.Context, got func([]core.Device)) ([]core.Device, error) {
	devices, err := c.list(ctx)
	if err != nil {
		return nil, err
	}
	type answer struct {
		i int // the device's place in the list
		d core.Device
	}
	answers := make(chan answer)
	asked := 0
	for i, d := range devices {
		// The others told adb nothing, and their state says why.
		if d.State != "device" {
			continue
		}
		asked++
		devices[i].State = core.Asking
		go func() { answers <- answer{i, c.ask(ctx, d)} }()
	}
	if got != nil {
		got(slices.Clone(devices))
	}
	// Every question ends, by its answer or its time, so none is left waiting here.
	for ; asked > 0; asked-- {
		a := <-answers
		devices[a.i] = a.d
		// Stopped by the person: a question cut off says nothing about its device.
		if got != nil && ctx.Err() == nil {
			got(slices.Clone(devices))
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return devices, nil
}

// Device is the device with that serial, with its details; false when adb sees none. No other device is asked anything.
func (c *Client) Device(ctx context.Context, serial string) (core.Device, bool, error) {
	devices, err := c.list(ctx)
	if err != nil {
		return core.Device{}, false, err
	}
	for _, d := range devices {
		if d.Serial != serial {
			continue
		}
		if d.State == "device" {
			d = c.ask(ctx, d)
		}
		return d, true, ctx.Err()
	}
	return core.Device{}, false, nil
}

// ask fills in a device's details, or says in its state why there are none.
func (c *Client) ask(ctx context.Context, d core.Device) core.Device {
	ctx, stop := context.WithTimeout(ctx, answerWithin)
	defer stop()
	switch err := c.describe(ctx, &d); {
	case errors.Is(err, context.DeadlineExceeded):
		d.State = core.NotAnswering
	case err != nil:
		// It went away in between, which adb's next list says too.
		d.State = "offline"
	}
	return d
}

// list is what adb devices says: the serials and their states.
func (c *Client) list(ctx context.Context) ([]core.Device, error) {
	out, err := c.run(ctx, "", "devices")
	if err != nil {
		return nil, err
	}
	var devices []core.Device
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		f := strings.Fields(line)
		// "<serial>\t<state>"; the header line and daemon messages are not devices.
		if len(f) < 2 || f[0] == "List" || f[0] == "*" {
			continue
		}
		// The serial is all that comes before the tab: one may have a space in it.
		serial, _, ok := strings.Cut(line, "\t")
		if !ok {
			// No tab at all: an adb that writes spaces, whose serials have none.
			serial = f[0]
		}
		devices = append(devices, core.Device{Serial: serial, State: deviceState(line, f)})
	}
	return devices, nil
}

// deviceState is the state in a line of `adb devices`: the text after the tab, which is
// two words for a device adb may not open ("no permissions", followed by advice in
// brackets that NotReady gives in its own words).
func deviceState(line string, fields []string) string {
	_, state, ok := strings.Cut(line, "\t")
	if !ok {
		return fields[1]
	}
	state = strings.TrimSpace(state)
	if strings.HasPrefix(state, "no permissions") {
		return "no permissions"
	}
	// One word otherwise; anything after it is adb's, not the state's.
	return strings.Fields(state)[0]
}

// props are the properties describe reads, in one shell command.
var props = []string{"ro.product.model", "ro.build.version.release", "ro.build.version.sdk",
	"ro.product.cpu.abilist", "ro.product.cpu.abilist32", "ro.product.cpu.abi", "ro.product.cpu.abi2"}

// describe fills in a device's model, Android and native code.
func (c *Client) describe(ctx context.Context, d *core.Device) error {
	var cmd strings.Builder
	for i, p := range props {
		if i > 0 {
			cmd.WriteString("; ")
		}
		// One line per property, empty for an unset one.
		fmt.Fprintf(&cmd, "echo \"$(getprop %s)\"", p)
	}
	out, err := c.Shell(ctx, d.Serial, cmd.String())
	if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(out, "\r", ""), "\n")
	for len(lines) < len(props) {
		lines = append(lines, "")
	}
	d.Model = strings.TrimSpace(lines[0])
	d.Android = strings.TrimSpace(lines[1])
	d.SDK, _ = strconv.Atoi(strings.TrimSpace(lines[2]))
	d.ABIs = splitList(lines[3])
	d.Supports32 = len(splitList(lines[4])) > 0
	// Android 4 has no such lists: it names one or two ABIs, and knows no 64-bit code.
	if len(d.ABIs) == 0 {
		d.ABIs = append(splitList(lines[5]), splitList(lines[6])...)
		d.Supports32 = len(d.ABIs) > 0
	}
	// What install packs for here, by the one rule every part of arm32on64 uses.
	d.PackABI = core.PackABIFor(d.ABIs)
	return nil
}

// splitList splits a comma list, dropping empty items.
func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(strings.TrimSpace(s), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// pkgPattern is what a package name may be: it goes into shell commands.
var pkgPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z0-9_]+)+$`)

// Quote makes one word of s in a command for the device's shell: adb hands the whole
// command to a shell there, whichever way it is sent.
func Quote(s string) string {
	// Nothing is special inside single quotes but the quote itself, which is closed,
	// escaped and opened again.
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// CheckPackage refuses a string that is not a package name.
func CheckPackage(pkg string) error {
	if !pkgPattern.MatchString(pkg) {
		return fmt.Errorf("%q is not a package name", pkg)
	}
	return nil
}

// Packages are the packages installed for the user who is at the device now, those with filter in their names ("" for
// all). An app that only another user of the device has is none of them: this one cannot start it, set it or read it.
func (c *Client) Packages(ctx context.Context, serial, filter string) (map[string]bool, error) {
	// Android 6 and older have no word for the user at the device: pm takes the first one then.
	out, err := c.Shell(ctx, serial, "u=$(am get-current-user 2>/dev/null); case \"$u\" in ''|*[!0-9]*) u= ;; *) u=\"--user $u\" ;; esac; "+
		"pm list packages $u "+filter)
	if err != nil {
		return nil, err
	}
	pkgs := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if pkg, ok := strings.CutPrefix(strings.TrimSpace(line), "package:"); ok {
			pkgs[pkg] = true
		}
	}
	return pkgs, nil
}

// Installed reports whether a package is installed for the user who is at the device now.
func (c *Client) Installed(ctx context.Context, serial, pkg string) (bool, error) {
	if err := CheckPackage(pkg); err != nil {
		return false, err
	}
	pkgs, err := c.Packages(ctx, serial, pkg)
	return pkgs[pkg], err
}

// Storage is the folder on the device with the shared storage of the user who is there now: /sdcard is the first
// user's, whoever is at the device.
func (c *Client) Storage(ctx context.Context, serial string) string {
	out, err := c.Shell(ctx, serial, "am get-current-user")
	user, notANumber := strconv.Atoi(strings.TrimSpace(out))
	// The first user, or an Android that does not say.
	if err != nil || notANumber != nil || user == 0 {
		return "/sdcard"
	}
	return fmt.Sprintf("/storage/emulated/%d", user)
}

// Install installs APKs: one with install, several (a bundle's splits) with
// install-multiple. An installed app of that package is updated and keeps its data.
// An app marked testOnly installs too: the person chose to install it.
func (c *Client) Install(ctx context.Context, serial string, apks []string) error {
	// -r updates an installed app; -t lets an app marked testOnly in.
	args := []string{"install", "-r", "-t"}
	if len(apks) > 1 {
		args = []string{"install-multiple", "-r", "-t"}
	}
	out, err := c.run(ctx, serial, append(args, apks...)...)
	if err != nil {
		// Android 7.0 says nothing to adb at the end of such an install, which adb takes for a
		// failure: its own commands tell how it went.
		if said := fmt.Sprint(err); len(apks) > 1 && strings.Contains(said, "failed to finalize session") && !strings.Contains(said, "Failure [") {
			return c.installSession(ctx, serial, apks)
		}
		return explainInstall(err)
	}
	// Old adb reported some failures on stdout with success.
	if strings.Contains(out, "Failure [") {
		return explainInstall(&Error{Args: args, Msg: out})
	}
	return nil
}

// sessionID is the number of a new install session in pm's answer:
// "Success: created install session [1262391184]".
var sessionID = regexp.MustCompile(`^Success.*\[(\d+)\]`)

// installSession installs an app's APKs together with the device's own commands, from
// copies in its folder for temporary files.
func (c *Client) installSession(ctx context.Context, serial string, apks []string) error {
	const dir = "/data/local/tmp/arm32on64-install"
	// Each command says Success or why not; old Android ends with 0 either way.
	shell := func(cmd string) (string, error) {
		out, err := c.Shell(ctx, serial, cmd)
		if err == nil && !strings.Contains(out, "Success") {
			err = &Error{Args: []string{"shell", cmd}, Msg: out}
		}
		return strings.TrimSpace(out), err
	}
	// An earlier one that was cut short may have left its copies.
	if _, err := c.Shell(ctx, serial, "rm -rf "+dir+" && mkdir "+dir); err != nil {
		return err
	}
	// The copies go also when the install was cancelled, which ends ctx.
	defer func() { _, _ = c.Shell(context.WithoutCancel(ctx), serial, "rm -rf "+dir) }()
	// The same flags as install: an update, and a testOnly app let in.
	out, err := shell("pm install-create -r -t")
	if err != nil {
		return explainInstall(err)
	}
	id := sessionID.FindStringSubmatch(out)
	if id == nil {
		return fmt.Errorf("%s gave no install session: %q", serial, out)
	}
	for i, file := range apks {
		// Names of their own: two files may have the same one in different folders.
		name := fmt.Sprintf("%d.apk", i)
		if err := c.Push(ctx, serial, file, dir+"/"+name); err != nil {
			return err
		}
		if _, err := shell("pm install-write " + id[1] + " " + name + " " + dir + "/" + name); err != nil {
			return explainInstall(err)
		}
	}
	if _, err := shell("pm install-commit " + id[1]); err != nil {
		return explainInstall(err)
	}
	return nil
}

// Grant gives an installed app one permission, and reports whether the device did. Some
// makers' Android keeps that from the shell, short of a setting of its own.
func (c *Client) Grant(ctx context.Context, serial, pkg, permission string) bool {
	// Both become part of a command line in the device's shell.
	if CheckPackage(pkg) != nil || CheckPackage(permission) != nil {
		return false
	}
	// To the user who is at the device now: pm takes the first one when it is not told.
	out, err := c.Shell(ctx, serial, "pm grant --user $(am get-current-user) "+pkg+" "+permission)
	// pm says nothing when it is done; old Android ends with 0 after an exception too.
	return err == nil && strings.TrimSpace(out) == ""
}

// installFailures are the install errors a person can act on, and what to do.
var installFailures = []struct{ code, say string }{
	// Whether a key import helps depends on what is installed, which the caller finds out.
	{OtherKey, "the app is installed already, signed with another key: uninstall it first (its data goes with it)"},
	{"INSTALL_FAILED_VERSION_DOWNGRADE", "a newer version of the app is installed: uninstall it first"},
	// Android says this one by number: -26 is INSTALL_FAILED_PERMISSION_MODEL_DOWNGRADE.
	{"doesn't support runtime permissions", "the installed app targets a newer Android than this one " +
		"(packing raised its target SDK): uninstall it first, or install the packed app instead"},
	{"INSTALL_FAILED_NO_MATCHING_ABIS", "the device runs none of the app's native code"},
	{"INSTALL_FAILED_DEPRECATED_SDK_VERSION", "the app's target SDK is too low for this Android: pack it with raisetarget=on"},
	{"INSTALL_FAILED_INSUFFICIENT_STORAGE", OutOfStorage},
	// Android 15 says it with an exception and no code: "Requested internal only, but not enough space".
	{"not enough space", OutOfStorage},
	{"INSTALL_FAILED_USER_RESTRICTED", "the device refused the install: allow installs over USB in its developer options"},
	{"INSTALL_FAILED_INVALID_APK", "the device found the APK broken"},
	// Google Play Protect's answer when the person chose OK at its question (an app built for an older Android): the
	// app goes in only through More details, Install anyway.
	{"INSTALL_FAILED_VERIFICATION_FAILURE", "the device's app check (Google Play Protect) did not let the app in: " +
		"install again, and on the device choose More details, then Install anyway"},
	{"INSTALL_PARSE_FAILED_NO_CERTIFICATES", "the app file is not signed, or its signature is broken, and Android installs no such app: get the app again from where it came from"},
	// Packing changes the key, so an app and its sister from the same publisher no longer match unless both are packed.
	{"INSTALL_FAILED_DUPLICATE_PERMISSION", otherApp + " on the device has a permission of the same name and another key: " +
		"uninstall it first (its data goes with it), then pack both apps with one key"},
	{"INSTALL_FAILED_SHARED_USER_INCOMPATIBLE", "the app shares its data with an app that is on the device with another key: " +
		"uninstall that one first (its data goes with it), then pack both apps with one key"},
	// No key helps here: Android gives a provider's name to one app only.
	{ConflictingProvider, otherApp + " on the device has a content provider of the same name: " +
		"uninstall it first (its data goes with it)"},
}

// OutOfStorage is what an install that found no room on the device says: the caller adds how much it lacks.
const OutOfStorage = "the device is out of storage"

// otherApp stands in installFailures for the app in the way, which Android names.
const otherApp = "OTHER-APP"

// ownedBy finds that app in Android's words.
var ownedBy = regexp.MustCompile(`already (?:owned|used) by ([A-Za-z0-9_.]+)`)

// OtherKey is Android's code for an update signed with another key than the installed app.
const OtherKey = "INSTALL_FAILED_UPDATE_INCOMPATIBLE"

// ConflictingProvider is Android's code for an app with a content provider whose name another app on the device has.
const ConflictingProvider = "INSTALL_FAILED_CONFLICTING_PROVIDER"

// InstallError is an install the device refused for a reason a person can act on.
type InstallError struct {
	Code string // Android's code, or the words it gave instead of one
	Say  string // what it means, and what to do
}

func (e *InstallError) Error() string { return fmt.Sprintf("install failed: %s (%s)", e.Say, e.Code) }

// lostWords are how adb words a device or a server that went away while it worked.
var lostWords = regexp.MustCompile(`error: closed|device offline|device '[^']*' not found|no devices/emulators found|protocol fault|` +
	`[Cc]onnection reset|Broken pipe|cannot connect to daemon|couldn't read from device|failed to read response`)

// copyCut is how adb ends a copy that push or pull had begun when the device stopped answering it. The device also stops
// answering after it said why a file failed, as "remote couldn't create file: ...": that one was there.
const copyCut, remoteFailed = "failed to read copy response", ": remote "

// lostStatus is the exit status adb gives a shell whose device went away before the command on it ended: it has no
// status of the command to give.
const lostStatus = 255

// Lost reports whether err is adb losing the device, or its own server, part way.
func Lost(err error) bool {
	var ae *Error
	if !errors.As(err, &ae) {
		return false
	}
	// An install cut off ends in the middle of adb's sentence: "adb: failed to install FILE:".
	if msg := strings.TrimSpace(ae.Msg); strings.Contains(msg, "failed to install") && strings.HasSuffix(msg, ":") {
		return true
	}
	// A shell that ended without a word and without its command's status.
	if ee := (*exec.ExitError)(nil); ae.Msg == "" && len(ae.Args) > 0 && ae.Args[0] == "shell" && errors.As(ae.Err, &ee) && ee.ExitCode() == lostStatus {
		return true
	}
	if strings.Contains(ae.Msg, copyCut) && !strings.Contains(ae.Msg, remoteFailed) {
		return true
	}
	return lostWords.MatchString(ae.Msg)
}

// installFile is how adb starts an install's error: with the file, which for a packed app
// is a temporary one.
var installFile = regexp.MustCompile(`^adb: failed to install .*?\.apk: `)

// explainInstall turns an install error into a sentence with what to do.
func explainInstall(err error) error {
	var ae *Error
	if !errors.As(err, &ae) {
		return err
	}
	for _, f := range installFailures {
		if strings.Contains(ae.Msg, f.code) {
			other := "another app"
			if m := ownedBy.FindStringSubmatch(ae.Msg); m != nil {
				other = m[1]
			}
			// Typed, so that the caller can say more of what it knows about the installed app.
			return &InstallError{Code: f.code, Say: strings.ReplaceAll(f.say, otherApp, other)}
		}
	}
	if Lost(err) {
		return errors.New("install failed: the connection to the device was lost: connect it again, then install again")
	}
	return fmt.Errorf("install failed: %s", firstLines(installFile.ReplaceAllString(ae.Msg, ""), 3))
}

// ExecIn runs a command on the device with stdin fed from r, raw: no terminal, no line
// ends changed, so a binary file arrives as it is.
func (c *Client) ExecIn(ctx context.Context, serial, command string, r io.Reader) (string, error) {
	// Not adb exec-in, which hangs up after the last byte it sent: Android 9 then drops what the command has not read
	// yet. The shell tells the command that its input is over, waits for its end and has its exit status.
	return c.runIO(ctx, serial, r, nil, "shell", "-T", command)
}

// ExecOut runs a command on the device and writes its raw output to w.
func (c *Client) ExecOut(ctx context.Context, serial, command string, w io.Writer) error {
	_, err := c.runIO(ctx, serial, nil, w, "exec-out", command)
	return err
}

// runIO is run with stdin from r and stdout to w when they are given.
func (c *Client) runIO(ctx context.Context, serial string, r io.Reader, w io.Writer, args ...string) (string, error) {
	full := append([]string{"-s", serial}, args...)
	cmd := exec.CommandContext(ctx, c.Path, full...)
	apart(cmd)
	var out, errOut bytes.Buffer
	cmd.Stdin = r
	cmd.Stdout = &out
	if w != nil {
		cmd.Stdout = w
	}
	cmd.Stderr = &errOut
	err := cmd.Run()
	if ctx.Err() != nil {
		return out.String(), ctx.Err()
	}
	if err != nil {
		msg := strings.TrimSpace(errOut.String() + " " + out.String())
		return out.String(), &Error{Args: args, Msg: msg, Err: err}
	}
	if r != nil {
		// The content tool says on stderr what went wrong, and ends with status 0.
		return out.String() + errOut.String(), nil
	}
	return out.String(), nil
}

// Push copies a local file to the device.
func (c *Client) Push(ctx context.Context, serial, local, remote string) error {
	_, err := c.run(ctx, serial, "push", local, remote)
	return err
}

// PullAll copies a folder on the device to a local path where there is nothing yet, with the files' times.
func (c *Client) PullAll(ctx context.Context, serial, remote, local string) error {
	_, err := c.run(ctx, serial, "pull", "-a", remote, local)
	return err
}

// Backup has Android back an app's data up into w, once the person at the device allows it there. With obb its expansion
// files come along.
func (c *Client) Backup(ctx context.Context, serial string, sdk int, pkg string, obb bool, w io.Writer) error {
	if err := CheckPackage(pkg); err != nil {
		return err
	}
	// The program on the device that adb's own backup command runs. What that command hands it Android 4 reads as the
	// name of one app, and newer adb says that it will go.
	what := "-noapk " + pkg
	if obb {
		what = "-obb " + what
	}
	// A question that nobody answered stays there, and Android 4 shows it again in place of the new one: whoever taps it
	// then allows nothing.
	if _, err := c.Shell(ctx, serial, "am force-stop com.android.backupconfirm"); err != nil {
		return err
	}
	if sdk < 21 {
		t := &terminal{w: w}
		if _, err := c.runIO(ctx, serial, nil, t, "shell", "bu 1 backup "+what+" 2>/dev/null"); err != nil {
			return err
		}
		return t.end()
	}
	return c.ExecOut(ctx, serial, "bu backup "+what+" 2>/dev/null", w)
}

// terminal takes out what a terminal on the way put before each line's end: Android 4 has no raw stream. How many
// returns that is, its first line says, which has none of its own.
type terminal struct {
	w       io.Writer
	extra   int  // the returns before a line's end that are not the device's
	known   bool // whether the first line's end has come
	returns int  // the returns that came last, and may belong to a line's end
}

func (t *terminal) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p)+t.returns)
	for _, b := range p {
		if b == '\r' {
			t.returns++
			continue
		}
		if b == '\n' {
			if !t.known {
				t.extra, t.known = t.returns, true
			}
			t.returns -= min(t.extra, t.returns)
		}
		for ; t.returns > 0; t.returns-- {
			out = append(out, '\r')
		}
		out = append(out, b)
	}
	if _, err := t.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

// end writes the returns that nothing came after.
func (t *terminal) end() error {
	_, err := io.WriteString(t.w, strings.Repeat("\r", t.returns))
	return err
}

// Stop ends an app, for the user who is at the device now.
func (c *Client) Stop(ctx context.Context, serial, pkg string) error {
	if err := CheckPackage(pkg); err != nil {
		return err
	}
	_, err := c.Shell(ctx, serial, "am force-stop --user current "+pkg)
	return err
}

// Pull copies a device file or folder to a local path.
func (c *Client) Pull(ctx context.Context, serial, remote, local string) error {
	_, err := c.run(ctx, serial, "pull", remote, local)
	return err
}

// launchIntent is what a launcher opens an app with, as am takes it: an app may read the
// action, and the flags (a task of its own, brought back as it was when it runs already).
const launchIntent = "-a android.intent.action.MAIN -c android.intent.category.LAUNCHER -f 0x10200000"

// Start opens an app's launcher activity, as the device's launcher would.
func (c *Client) Start(ctx context.Context, serial, pkg string) error {
	if err := CheckPackage(pkg); err != nil {
		return err
	}
	// The launcher activity as the package manager resolves it, for the user am start opens it for.
	out, err := c.Shell(ctx, serial, "cmd package resolve-activity --brief --user $(am get-current-user) -c android.intent.category.LAUNCHER "+pkg)
	// Older Android has no such command, and no other that names the activity.
	if said := out + fmt.Sprint(err); strings.Contains(said, "cmd: not found") {
		return fmt.Errorf("starting an app from here needs Android 7 or later: open %s on the device", pkg)
	}
	activity := ""
	if err == nil {
		for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), pkg+"/") {
				activity = strings.TrimSpace(line)
			}
		}
	}
	if activity == "" {
		ok, err := c.Installed(ctx, serial, pkg)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%s is not installed on %s", pkg, serial)
		}
		return fmt.Errorf("%s has no launcher activity to start", pkg)
	}
	// Quoted: the name of a class within a class has a $, which the device's shell would read.
	out, err = c.Shell(ctx, serial, "am start "+launchIntent+" -n "+Quote(activity))
	if err != nil {
		return err
	}
	if strings.Contains(out, "Error") {
		return fmt.Errorf("starting %s: %s", pkg, firstLines(strings.TrimSpace(out), 2))
	}
	return nil
}

// Now is the device's own time, as its log writes it: what EndedAtOnce counts from.
func (c *Client) Now(ctx context.Context, serial string) (string, error) {
	out, err := c.Shell(ctx, serial, "date '+%m-%d %H:%M:%S.000'")
	if err != nil {
		return "", err
	}
	now := strings.TrimSpace(out)
	// It goes into a command again: only a time is let through.
	if !logTime.MatchString(now) {
		return "", fmt.Errorf("%s gave no time: %q", serial, now)
	}
	return now, nil
}

// logTime is a time as Android's log writes it.
var logTime = regexp.MustCompile(`^[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{3}$`)

// EndedAtOnce reports whether an app started since a time of the device (Now) crashed or
// ended in its first two and a half seconds: am start says that Android began to start the
// app, not that it runs. Android's own list of events tells, where a look at the app's
// process would not: one that crashed stays while Android shows that it did.
func (c *Client) EndedAtOnce(ctx context.Context, serial, pkg, since string) (bool, error) {
	if err := CheckPackage(pkg); err != nil {
		return false, err
	}
	// The device waits, half a second at a time, and answers as soon as the app crashed.
	out, err := c.Shell(ctx, serial, "events() { logcat -b events -d -T '"+since+"' -s am_crash:I am_proc_start:I am_proc_died:I | grep -F ',"+pkg+",'; }; "+
		"i=0; while [ $i -lt 5 ]; do sleep 0.5; events | grep -q am_crash && break; i=$((i+1)); done; events")
	var ae *Error
	// grep's way to say that there was no event, as on an Android that names them differently.
	if errors.As(err, &ae) && ae.Msg == "" && out == "" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Ended, unless Android started it again since, as it does for an app that restarts itself.
	ended := false
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.Contains(line, " am_crash: "):
			return true, nil
		case strings.Contains(line, " am_proc_died: "):
			ended = true
		case strings.Contains(line, " am_proc_start: "):
			ended = false
		}
	}
	return ended, nil
}
