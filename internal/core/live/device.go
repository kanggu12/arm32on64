package live

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
	"github.com/kanggu12/arm32on64/internal/version"
)

// reportDir is the folder the runtime writes an app's reports to, in a user's shared storage (adb's Storage).
func reportDir(storage, pkg string) string {
	return storage + "/Android/data/" + pkg + "/files/arm32on64"
}

// providerPattern finds packed apps in `dumpsys package providers`: every packed app has
// the bootstrap provider, listed as <package>/<class>.
var providerPattern = regexp.MustCompile(`([A-Za-z][A-Za-z0-9_]*(?:\.[A-Za-z0-9_]+)+)/` + regexp.QuoteMeta(bootstrap.Class) + `\b`)

// packedPackages returns the packages that have the bootstrap provider and that the user at the device has.
func packedPackages(ctx context.Context, c *adb.Client, serial string) ([]string, error) {
	// One call for the whole device, whatever the number of apps on it.
	out, err := c.Shell(ctx, serial, "dumpsys package providers")
	if err != nil {
		return nil, err
	}
	// It lists the apps of every user of the device.
	mine, err := c.Packages(ctx, serial, "")
	if err != nil {
		return nil, err
	}
	// Each provider shows up twice (by class and by authority): each package once.
	seen := map[string]bool{}
	var pkgs []string
	for _, m := range providerPattern.FindAllStringSubmatch(out, -1) {
		if mine[m[1]] && !seen[m[1]] {
			seen[m[1]] = true
			pkgs = append(pkgs, m[1])
		}
	}
	// Sorted, so that two lists of one device compare.
	sort.Strings(pkgs)
	return pkgs, nil
}

// readAtOnce is how many apps List reads at the same time: a phone has about eight cores, and each question starts a
// program there.
const readAtOnce = 8

// List finds the packed apps on a device and the settings each runs with.
func (s *Service) List(ctx context.Context, serial string) ([]core.InstalledApp, error) {
	c, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	// A device that is not ready says why, before anything is asked of it.
	if _, err := s.device(ctx, c, serial); err != nil {
		return nil, err
	}
	pkgs, err := packedPackages(ctx, c, serial)
	if err != nil {
		return nil, err
	}
	// The device's properties once: they are the same for every app.
	properties, err := c.Shell(ctx, serial, "getprop")
	if err != nil {
		return nil, err
	}
	// Each app's own state: its version, its name, and its settings from every source. Nearly all of the wait is for
	// Android to start a program for each question, so several apps are read at once.
	states, errs := make([]appState, len(pkgs)), make([]error, len(pkgs))
	next := make(chan int)
	var readers sync.WaitGroup
	for range min(readAtOnce, len(pkgs)) {
		readers.Go(func() {
			for i := range next {
				states[i], errs[i] = readState(ctx, c, serial, pkgs[i], properties)
			}
		})
	}
	for i := range pkgs {
		next <- i
	}
	close(next)
	readers.Wait()
	var apps []core.InstalledApp
	for i, pkg := range pkgs {
		st, err := states[i], errs[i]
		// The device gone, or the person stopped it: there is no list. One app that does not
		// answer is listed all the same, and hides no other.
		if err != nil && (adb.Lost(err) || ctx.Err() != nil) {
			return nil, err
		}
		problem := ""
		var silent silentApp
		if errors.As(err, &silent) {
			problem = silentProblem
		} else if err != nil {
			problem = err.Error()
		}
		settings, sources := st.withSources()
		// None is in effect where nothing reads them.
		if st.native() {
			settings, sources = core.Settings{}, map[string]string{}
		}
		app := core.InstalledApp{Package: pkg, Label: st.label, VersionName: st.versionName,
			RuntimeVersion: st.facts.Packer, Outdated: version.Newer(s.opts.Version, st.facts.Packer), Engine: st.facts.Engine, Vulkan: st.facts.Vulkan, Native: st.native(), Problem: problem, Settings: settings, Sources: sources,
			Controls: st.controls}
		// What its runtime does not read, and the values given to it, where it is the runtime that runs the app.
		if !st.native() && problem == "" {
			app.Unread, app.Waiting = st.unread()
		}
		// The name the packed file keeps, or the package, when the app had no name to give.
		if app.Label == "" {
			app.Label = st.facts.App
		}
		if app.Label == "" {
			app.Label = pkg
		}
		apps = append(apps, app)
	}
	// By name, as a person looks for an app, without upper case first.
	sort.Slice(apps, func(i, j int) bool { return strings.ToLower(apps[i].Label) < strings.ToLower(apps[j].Label) })
	return apps, nil
}

// contains reports whether list has s.
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// emailPattern finds e-mail addresses, which a report leaves out.
var emailPattern = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

// scrub takes personal details out of report text: e-mail addresses and the device's
// serial number.
func scrub(text, serial string) string {
	// Marked, not deleted: the reader still sees that something stood there.
	text = emailPattern.ReplaceAllString(text, "<e-mail>")
	// The serial is the device's own number, which can be traced to a person.
	if serial != "" {
		text = strings.ReplaceAll(text, serial, "<device>")
	}
	return text
}

// reportName is what a file in the report folder is called: words of letters, digits, "-",
// "_" and inner dots, in folders named the same way.
var reportName = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*(/[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*)*$`)

// windowsDevice finds the names Windows keeps for its devices in every folder, with or without an extension: a file of
// such a name is the console, a printer or a port.
var windowsDevice = regexp.MustCompile(`(?i)^(CON|PRN|AUX|NUL|COM[0-9]|LPT[0-9])(\.|$)`)

// reportFile reports whether a name in the app's report folder is one a report takes: a name the runtime makes, which
// leads out of no folder and means nothing to a shell or to the file system of any computer.
func reportFile(name string) bool {
	if !reportName.MatchString(name) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if windowsDevice.MatchString(part) {
			return false
		}
	}
	return true
}

// The most a report takes from the app's report folder, of one file and of all of them: the runtime's logs are a few MB,
// and the app's own code may put anything there. Variables, so that a test need not send that much.
var reportFileMost, reportMost int64 = 64 << 20, 256 << 20

// capped writes on to w up to a number of bytes, and refuses what comes after them: the command that writes ends there.
type capped struct {
	w    io.Writer
	left int64 // what may still be written
	cut  bool  // more came than that
}

// errCapped is what capped says of the bytes past its end.
var errCapped = errors.New("more than a report takes")

// Write writes what fits, and fails for the rest.
func (c *capped) Write(p []byte) (int, error) {
	if int64(len(p)) <= c.left {
		n, err := c.w.Write(p)
		c.left -= int64(n)
		return n, err
	}
	n, err := c.w.Write(p[:c.left])
	c.left -= int64(n)
	c.cut = true
	if err == nil {
		err = errCapped
	}
	return n, err
}

// pullReports copies the app's report folder into work and returns where it is, "" when there are no reports, and how
// many of its files were cut short or left out for their size. Android 11 and later keep the folder from the shell, so the
// files come through the app's bootstrap provider; older Android lets the shell read them.
func pullReports(ctx context.Context, c *adb.Client, serial, pkg, work string) (string, int, error) {
	// The folder the files land in, named as on the device.
	dir := filepath.Join(work, "arm32on64")
	base := "content://" + pkg + bootstrap.AuthoritySuffix + "/report"
	// The files by name. The size the provider gives is not what counts: a log of the app that runs grows while it is read,
	// and an app could say any size.
	var names []string
	var read func(name string) string
	// The provider first: it works on every Android the app runs on.
	if listed, err := providerFiles(ctx, c, serial, base); err == nil && len(listed) > 0 {
		for name := range listed {
			names = append(names, name)
		}
		read = func(name string) string { return adb.ContentCommand("read --uri " + adb.Quote(base+"/"+name)) }
	} else {
		// Android 10 and older let the shell read the folder itself: its plain files, by name.
		folder := reportDir(c.Storage(ctx, serial), pkg)
		out, err := c.Shell(ctx, serial, "cd "+adb.Quote(folder)+" && find . -type f")
		if err != nil {
			// No reports yet is not a failure: the summary says so.
			return "", 0, nil
		}
		for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
			if name, ok := strings.CutPrefix(line, "./"); ok {
				names = append(names, name)
			}
		}
		read = func(name string) string { return "cat " + adb.Quote(folder+"/"+name) }
	}
	// By name, the newest sessions first: what fits in a report is the same each time, and the latest of it.
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	left, room, got := 0, reportMost, 0
	for _, name := range names {
		// The folder is the app's, which may put any file there: only names the runtime makes are taken, so none leads
		// out of the folder or means something to a shell or to this computer's file system.
		if !reportFile(name) {
			continue
		}
		// No more than a report takes.
		most := min(reportFileMost, room)
		if most <= 0 {
			left++
			continue
		}
		local := filepath.Join(dir, filepath.FromSlash(name))
		// Private to this user until they choose to share the zip.
		if err := os.MkdirAll(filepath.Dir(local), 0o700); err != nil {
			return "", 0, err
		}
		f, err := os.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return "", 0, err
		}
		// exec-out: the bytes as they are, with no terminal to change line ends.
		w := &capped{w: f, left: most}
		err = c.ExecOut(ctx, serial, read(name), w)
		f.Close()
		room -= most - w.left
		if w.cut {
			// What fits is kept, and the report says that something did not.
			left++
		} else if err != nil {
			return "", 0, fmt.Errorf("reading the report %s: %w", name, err)
		}
		got++
	}
	if got == 0 {
		return "", left, nil
	}
	return dir, left, nil
}

// appLinesMost is how many of the app's other lines in the device's log a report keeps where the runtime wrote none: the
// last ones, enough for the start of an app that logs a lot. A variable, so that a test need not send that many.
var appLinesMost = 1000

// appLog is what the device's log has from an app's own processes: the runtime's and the
// bootstrap's lines, Android's words when the app crashes, and the app's own warnings and
// errors under any tag, where it may say why it stops. Where the runtime wrote no line at all,
// the app's other lines too, the last appLinesMost of them: what the app did as it loaded its
// libraries is there. Other apps' lines are not ours to send, and a second packed app writes
// under the same tags: the user ID tells them apart. A log that cannot be read is empty; the
// rest of the report still helps.
func appLog(ctx context.Context, c *adb.Client, serial string, uid int) string {
	// Android 6 and older do not write user IDs: the two tags of ours alone, as where the log cannot be read whole.
	ours := "logcat -d -v threadtime -s arm32:V arm32on64:V"
	if uid == 0 {
		out, _ := c.Shell(ctx, serial, ours)
		return out
	}
	out, err := c.Shell(ctx, serial, "logcat -d -v threadtime -v uid")
	if err != nil {
		out, _ = c.Shell(ctx, serial, ours)
		return out
	}
	var own []logLine
	wrote := false
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		l, ok := parseLogLine(line)
		// In a work profile the user ID is the app's own with the profile's number before it.
		if !ok || l.uid%100000 != uid {
			continue
		}
		own = append(own, l)
		wrote = wrote || l.tag == runtimeTag
	}
	// The app's other lines past the last appLinesMost are left out, and all of them where the runtime wrote.
	skip := 0
	for _, l := range own {
		if !l.always() {
			skip++
		}
	}
	if !wrote {
		skip -= appLinesMost
	}
	var kept strings.Builder
	for _, l := range own {
		if !l.always() && skip > 0 {
			skip--
			continue
		}
		kept.WriteString(l.text + "\n")
	}
	return kept.String()
}

// runtimeTag is the tag of the runtime's own lines in the device's log (runtime/src/log.cpp).
const runtimeTag = "arm32"

// logLine is a line of the device's log written with -v threadtime -v uid: the user ID, the priority's letter and the
// tag, and the line itself.
type logLine struct {
	uid       int
	priority  string
	tag, text string
}

// always reports whether a report keeps a line of the app's whatever else it has: the runtime's and the bootstrap's, a
// crash's (a native one under DEBUG), and every warning, error and fatal line, of any tag.
func (l logLine) always() bool {
	switch {
	case l.tag == runtimeTag || l.tag == "arm32on64" || l.tag == "DEBUG":
		return true
	case l.priority == "W" || l.priority == "E" || l.priority == "F" || l.priority == "A":
		return true
	}
	return false
}

// parseLogLine reads "12-13 14:56:47.955 10187  5641  5641 I arm32   : ...". The user ID is the third word, with a colon
// after it on some Android versions, and a process ID of five digits then follows the colon at once.
func parseLogLine(line string) (logLine, bool) {
	f := strings.Fields(line)
	if len(f) < 3 {
		return logLine{}, false
	}
	id, rest, _ := strings.Cut(f[2], ":")
	uid, err := strconv.Atoi(id)
	if err != nil {
		return logLine{}, false
	}
	// Date, time, user ID, process and thread: the priority comes next, or a word sooner where the process is in the third.
	at := 5
	if rest != "" {
		at = 4
	}
	l := logLine{uid: uid, text: line}
	if len(f) > at+1 {
		l.priority, l.tag = f[at], strings.TrimSuffix(f[at+1], ":")
	}
	return l, true
}

// runtimeMissed reports whether the report folder pulled to dir has the bootstrap's note that no library of the app went
// through the runtime, and no session log of the runtime from the process the note is about: the runtime did not start
// there. A note that names no process goes by whether there is any session log at all.
func runtimeMissed(dir string) bool {
	if dir == "" {
		return false
	}
	// The note's first lines are enough: the process is named at its top.
	f, err := os.Open(filepath.Join(dir, bootstrap.NoRuntimeNote))
	if err != nil {
		return false
	}
	head := make([]byte, 4096)
	n, _ := io.ReadFull(f, head)
	f.Close()
	pid := ""
	for _, line := range strings.Split(string(head[:n]), "\n") {
		if id, ok := strings.CutPrefix(strings.TrimSpace(line), bootstrap.NoteProcess); ok {
			if _, err := strconv.Atoi(id); err == nil {
				pid = id
			}
			break
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		// session-<date>-<time>-<pid>.log and its older part, .log.1 (runtime/src/report_sessions.h).
		if !strings.HasPrefix(name, "session-") {
			continue
		}
		if pid == "" || strings.HasSuffix(name, "-"+pid+".log") || strings.HasSuffix(name, "-"+pid+".log.1") {
			return false
		}
	}
	return true
}

// Report collects an app's report folder, its runtime log lines and a summary into a zip:
// out itself when it names a zip file, else a new file in the folder out.
func (s *Service) Report(ctx context.Context, serial, pkg, out string) (string, error) {
	c, err := s.client(ctx)
	if err != nil {
		return "", err
	}
	d, err := s.device(ctx, c, serial)
	if err != nil {
		return "", err
	}
	// The name goes into shell commands: only a package name is let through.
	if err := adb.CheckPackage(pkg); err != nil {
		return "", err
	}
	// A typo in the name says so, rather than giving an empty report.
	if ok, err := c.Installed(ctx, serial, pkg); err != nil {
		return "", err
	} else if !ok {
		return "", fmt.Errorf("%s is not installed on %s", pkg, serial)
	}
	// The pulled files only live until they are in the zip.
	work, err := os.MkdirTemp("", "arm32on64-report-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	// The report folder: missing until the app has run once with the runtime.
	pulled, left, err := pullReports(ctx, c, serial, pkg, work)
	if err != nil {
		return "", err
	}
	var st appState
	properties, err := c.Shell(ctx, serial, "getprop")
	if err == nil {
		st, err = readState(ctx, c, serial, pkg, properties)
	}
	// An app that stops when it starts is what a report is most needed for: it goes on with
	// what the device knows, if the app was packed at all.
	var silent silentApp
	if errors.As(err, &silent) {
		pkgs, err := packedPackages(ctx, c, serial)
		if err != nil {
			return "", err
		}
		if !contains(pkgs, pkg) {
			return "", fmt.Errorf("%s was not packed by arm32on64: pack it and install it again", pkg)
		}
	} else if err != nil {
		return "", err
	}
	logcat := appLog(ctx, c, serial, st.uid)
	facts := st.facts
	// Neither the app nor its library folder said what packed it.
	if silent != "" && facts.Packer == "" {
		facts = pack.Facts{Packer: "unknown", Runtime: "unknown", Engine: "unknown"}
	}
	// The time in this computer's zone, as the person making the report reads their
	// clock: the file name and the summary agree with it, and the summary adds the offset.
	made := now()

	// The summary: what someone reading a bug report asks first.
	var sum strings.Builder
	fmt.Fprintf(&sum, "arm32on64 report\n")
	fmt.Fprintf(&sum, "made: %s by arm32on64 %s\n", made.Format(time.RFC3339), s.opts.Version)
	fmt.Fprintf(&sum, "app: %s %s, packed by %s, runtime %s\n", pkg, st.versionName, orNone(facts.Packer), orNone(facts.Runtime))
	fmt.Fprintf(&sum, "engine: %s\n", orNone(facts.Engine))
	// Whether the runtime gives the app Vulkan by itself, and why.
	if facts.Vulkan != "" {
		fmt.Fprintf(&sum, "needs Vulkan: %s\n", facts.Vulkan)
	}
	how := ""
	if st.native() {
		how = ", by the device itself, without the runtime"
	}
	fmt.Fprintf(&sum, "runs as: %s%s\n", orNone(st.abi), how)
	// The bootstrap's note, and no session log from the start it is about: the runtime never ran there, which is what to
	// look at first in an app that closes at once.
	if runtimeMissed(pulled) {
		fmt.Fprintf(&sum, "runtime: it did not start in this app: no library of the app went through it (logs/%s)\n", bootstrap.NoRuntimeNote)
	}
	fmt.Fprintf(&sum, "device: %s, Android %s (SDK %d), ABIs %s\n", d.Model, d.Android, d.SDK, strings.Join(d.ABIs, ","))
	if silent != "" {
		fmt.Fprintf(&sum, "settings: not read, as the app does not answer: it stops when it starts (logcat.txt)\n")
		fmt.Fprintf(&sum, "device properties: %s\n", settingsLine(props(pkg, st)))
	} else {
		fmt.Fprintf(&sum, "settings packed: %s\n", settingsLine(st.packed))
		fmt.Fprintf(&sum, "settings set on the device: %s\n", settingsLine(st.device))
		fmt.Fprintf(&sum, "device properties: %s\n", settingsLine(props(pkg, st)))
		fmt.Fprintf(&sum, "settings it runs with: %s\n", settingsLine(st.effective()))
	}
	// The app hands the folder out itself, so one that does not answer may well have one. Nor
	// can an app read what an earlier install of it left there, should Android not remove it.
	if pulled == "" && silent == "" && left == 0 {
		fmt.Fprintf(&sum, "report folder: no logs that the app can read (it may not have run with the runtime yet)\n")
	}
	if left > 0 {
		files := "files"
		// One is one file.
		if left == 1 {
			files = "file"
		}
		fmt.Fprintf(&sum, "report folder: %d %s cut short or left out, as a report takes at most %d MB of a file and %d MB in all\n",
			left, files, reportFileMost>>20, reportMost>>20)
	}

	// The package and the local time in the name: several reports sit side by side and sort.
	dir, name := reportPath(out, fmt.Sprintf("arm32on64-report-%s-%s.zip", pkg, made.Format("20060102-150405")))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// A name taken already, by an earlier report of the same second or a file of that name,
	// gets a number: a report never replaces a file.
	final := freeName(filepath.Join(dir, name))
	// Written under a name of its own until it is whole: a cut zip never has the report's name.
	part := final + ".part"
	f, err := createReport(part)
	if err != nil {
		return "", err
	}
	// Whatever fails from here, the part goes; Close runs twice at most, which a file allows.
	done := false
	defer func() {
		if !done {
			f.Close()
			os.Remove(part)
		}
	}()
	zw := zip.NewWriter(f)
	add := func(name, text string) error {
		// Dated, compressed entries: a zip tool shows when the report was made.
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: made})
		if err != nil {
			return err
		}
		// Every file goes through scrub, the runtime's logs included.
		_, err = w.Write([]byte(scrub(text, serial)))
		return err
	}
	if err := add("summary.txt", sum.String()); err != nil {
		return "", err
	}
	if err := add("logcat.txt", logcat); err != nil {
		return "", err
	}
	// The runtime's own files under logs/, with the folders they were in.
	if pulled != "" {
		err := filepath.WalkDir(pulled, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(pulled, p)
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return add("logs/"+filepath.ToSlash(rel), string(data))
		})
		if err != nil {
			return "", err
		}
	}
	// Closing writes the zip's directory: without it the file cannot be opened.
	if err := zw.Close(); err != nil {
		return "", err
	}
	// Close's error is a write error too.
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(part, final); err != nil {
		return "", err
	}
	done = true
	return final, nil
}

// reportPath is the folder and the file name a report goes to: out itself when it names a
// zip file (and is no folder), else a file of the given name in the folder out.
func reportPath(out, name string) (string, string) {
	if st, err := os.Stat(out); err == nil && st.IsDir() {
		return out, name
	}
	if strings.EqualFold(filepath.Ext(out), ".zip") {
		return filepath.Dir(out), filepath.Base(out)
	}
	return out, name
}

// freeName is path, or path with -2, -3 and so on before its extension, whichever is not
// there yet, nor its part.
func freeName(path string) string {
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	p := path
	for n := 2; taken(p) || taken(p+".part"); n++ {
		p = fmt.Sprintf("%s-%d%s", stem, n, ext)
	}
	return p
}

// taken reports whether anything is at path, a broken link included.
func taken(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// createReport makes a new file for a report, readable by this user only, and never one
// that is there already. A variable, so that tests can make it fail.
var createReport = func(path string) (io.WriteCloser, error) {
	// A report is shared on purpose, not by default.
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

// props lists the device properties that touch an app, by their names.
func props(pkg string, st appState) map[string]string {
	// Full names, as a developer typed them in setprop.
	out := map[string]string{}
	for k, v := range st.global {
		out[propPrefix+k] = v
	}
	for k, v := range st.props {
		out[propPrefix+pkg+"."+k] = v
	}
	return out
}

// orNone says "none" for an empty string.
func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// settingsLine writes settings as "k=v, k=v", or "none".
func settingsLine(s map[string]string) string {
	// Sorted keys: two reports compare line by line.
	keys := make([]string, 0, len(s))
	for k := range s {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, k+"="+s[k])
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}
