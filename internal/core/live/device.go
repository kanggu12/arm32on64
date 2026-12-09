package live

import (
	"archive/zip"
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
)

// propPrefix starts the system properties that override a packed app's settings:
// debug.arm32on64.<package>.<key>. The shell may set debug.* properties; they last until
// the device restarts.
const propPrefix = "debug.arm32on64."

// reportDir is the folder on the device the runtime writes an app's reports to.
func reportDir(pkg string) string { return "/sdcard/Android/data/" + pkg + "/files/arm32on64" }

// providerPattern finds packed apps in `dumpsys package providers`: every packed app has
// the bootstrap provider, listed as <package>/<class>.
var providerPattern = regexp.MustCompile(`([A-Za-z][A-Za-z0-9_]*(?:\.[A-Za-z0-9_]+)+)/` + regexp.QuoteMeta(bootstrap.Class) + `\b`)

// packedPackages returns the packages on the device that have the bootstrap provider.
func packedPackages(ctx context.Context, c *adb.Client, serial string) ([]string, error) {
	out, err := c.Shell(ctx, serial, "dumpsys package providers")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var pkgs []string
	for _, m := range providerPattern.FindAllStringSubmatch(out, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			pkgs = append(pkgs, m[1])
		}
	}
	sort.Strings(pkgs)
	return pkgs, nil
}

// appState is what List reads of one packed app on a device.
type appState struct {
	versionName string            // the app's version
	codePath    string            // the folder its APKs are in
	abi         string            // the ABI Android runs it with
	file        []byte            // its settings file, nil when the runtime does not run it
	props       map[string]string // the device's settings for it, by key
}

// libFolder is the library folder name Android uses for an ABI under the code path.
var libFolder = map[string]string{"arm64-v8a": "arm64", "x86_64": "x86_64", "armeabi-v7a": "arm", "armeabi": "arm", "x86": "x86"}

// readState reads one packed app's version, settings file and device settings.
func readState(ctx context.Context, c *adb.Client, serial, pkg string) (appState, error) {
	st := appState{props: map[string]string{}}
	if err := adb.CheckPackage(pkg); err != nil {
		return st, err
	}
	out, err := c.Shell(ctx, serial, "dumpsys package "+pkg)
	if err != nil {
		return st, err
	}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		// The first of each: a package can list an older, hidden version after.
		if v, ok := strings.CutPrefix(line, "versionName="); ok && st.versionName == "" {
			st.versionName = v
		}
		if v, ok := strings.CutPrefix(line, "codePath="); ok && st.codePath == "" {
			st.codePath = v
		}
		if v, ok := strings.CutPrefix(line, "primaryCpuAbi="); ok && st.abi == "" {
			st.abi = v
		}
	}
	// The settings file is only where the runtime runs: in a 64-bit library folder.
	if dir, ok := libFolder[st.abi]; ok && (st.abi == "arm64-v8a" || st.abi == "x86_64") && st.codePath != "" {
		data, err := c.Shell(ctx, serial, "cat '"+st.codePath+"/lib/"+dir+"/"+pack.SettingsLib+"' 2>/dev/null")
		if err == nil {
			st.file = []byte(data)
		}
	}
	props, err := c.Shell(ctx, serial, "getprop")
	if err != nil {
		return st, err
	}
	// Lines of "[name]: [value]".
	prefix := "[" + propPrefix + pkg + "."
	for _, line := range strings.Split(props, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), prefix)
		if !ok {
			continue
		}
		key, value, ok := strings.Cut(rest, "]: [")
		if !ok {
			continue
		}
		if v := strings.TrimSuffix(strings.TrimSpace(value), "]"); v != "" {
			st.props[key] = v
		}
	}
	return st, nil
}

// List finds the packed apps on a device and the settings each runs with.
func (s *Service) List(ctx context.Context, serial string) ([]core.InstalledApp, error) {
	c, err := s.client()
	if err != nil {
		return nil, err
	}
	if _, err := s.device(ctx, c, serial); err != nil {
		return nil, err
	}
	pkgs, err := packedPackages(ctx, c, serial)
	if err != nil {
		return nil, err
	}
	var apps []core.InstalledApp
	for _, pkg := range pkgs {
		st, err := readState(ctx, c, serial, pkg)
		if err != nil {
			return nil, err
		}
		facts, settings := pack.ParseSettingsFile(st.file)
		// The device's settings over the packed ones.
		for k, v := range st.props {
			settings[k] = v
		}
		app := core.InstalledApp{Package: pkg, Label: facts.App, VersionName: st.versionName,
			RuntimeVersion: facts.Packer, Settings: settings}
		// Without the settings file the app runs its own 32-bit code natively: no label is
		// known, and no runtime runs.
		if app.Label == "" {
			app.Label = pkg
		}
		apps = append(apps, app)
	}
	sort.Slice(apps, func(i, j int) bool { return strings.ToLower(apps[i].Label) < strings.ToLower(apps[j].Label) })
	return apps, nil
}

// Set changes a packed app's settings on a device through system properties. "" puts a
// setting back to the packed value.
func (s *Service) Set(ctx context.Context, serial, pkg string, settings core.Settings) error {
	settings, err := settings.Validate()
	if err != nil {
		return err
	}
	for k := range settings {
		if info, _ := core.Setting(k); info.Packing {
			return fmt.Errorf("%s only applies when packing: pack and install the app again to change it", k)
		}
	}
	if len(settings) == 0 {
		return fmt.Errorf("no settings given: give key=value, such as framerate=60")
	}
	c, err := s.client()
	if err != nil {
		return err
	}
	if _, err := s.device(ctx, c, serial); err != nil {
		return err
	}
	if err := adb.CheckPackage(pkg); err != nil {
		return err
	}
	pkgs, err := packedPackages(ctx, c, serial)
	if err != nil {
		return err
	}
	if !contains(pkgs, pkg) {
		if ok, _ := c.Installed(ctx, serial, pkg); ok {
			return fmt.Errorf("%s on %s was not packed by arm32on64", pkg, serial)
		}
		return fmt.Errorf("%s is not installed on %s", pkg, serial)
	}
	keys := make([]string, 0, len(settings))
	for k := range settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var cmd strings.Builder
	for i, k := range keys {
		if i > 0 {
			cmd.WriteString(" && ")
		}
		// Keys and values were checked to be plain words and numbers; quoted all the same.
		fmt.Fprintf(&cmd, "setprop %s%s.%s '%s'", propPrefix, pkg, k, settings[k])
	}
	if _, err := c.Shell(ctx, serial, cmd.String()); err != nil {
		return fmt.Errorf("setting the properties: %w", err)
	}
	return nil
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
	text = emailPattern.ReplaceAllString(text, "<e-mail>")
	if serial != "" {
		text = strings.ReplaceAll(text, serial, "<device>")
	}
	return text
}

// pullReports copies the app's report folder into work and returns where it is, "" when
// there are no reports. Android 11 and later keep the folder from the shell, so the files
// come through the app's bootstrap provider; older Android takes a plain copy.
func pullReports(ctx context.Context, c *adb.Client, serial, pkg, work string) (string, error) {
	dir := filepath.Join(work, "arm32on64")
	base := "content://" + pkg + bootstrap.AuthoritySuffix + "/report"
	files, err := providerFiles(ctx, c, serial, base)
	if err == nil && len(files) > 0 {
		for name := range files {
			// Names come from the device: no way out of the folder.
			local := filepath.Join(dir, filepath.FromSlash(name))
			if rel, err := filepath.Rel(dir, local); err != nil || strings.HasPrefix(rel, "..") {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(local), 0o700); err != nil {
				return "", err
			}
			f, err := os.Create(local)
			if err != nil {
				return "", err
			}
			err = c.ExecOut(ctx, serial, "content read --uri "+base+"/"+name, f)
			f.Close()
			if err != nil {
				return "", fmt.Errorf("reading the report %s: %w", name, err)
			}
		}
		return dir, nil
	}
	if err := c.Pull(ctx, serial, reportDir(pkg), work); err == nil {
		return dir, nil
	}
	return "", nil
}

// Report collects an app's report folder, its runtime log lines and a summary into a zip.
func (s *Service) Report(ctx context.Context, serial, pkg, outDir string) (string, error) {
	c, err := s.client()
	if err != nil {
		return "", err
	}
	d, err := s.device(ctx, c, serial)
	if err != nil {
		return "", err
	}
	if err := adb.CheckPackage(pkg); err != nil {
		return "", err
	}
	if ok, err := c.Installed(ctx, serial, pkg); err != nil {
		return "", err
	} else if !ok {
		return "", fmt.Errorf("%s is not installed on %s", pkg, serial)
	}
	work, err := os.MkdirTemp("", "arm32on64-report-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	// The report folder: missing until the app has run once with the runtime.
	pulled, err := pullReports(ctx, c, serial, pkg, work)
	if err != nil {
		return "", err
	}
	st, err := readState(ctx, c, serial, pkg)
	if err != nil {
		return "", err
	}
	logcat, _ := c.Shell(ctx, serial, "logcat -d -v threadtime -s arm32:V arm32on64:V")
	facts, settings := pack.ParseSettingsFile(st.file)

	var sum strings.Builder
	fmt.Fprintf(&sum, "arm32on64 report\n")
	fmt.Fprintf(&sum, "made: %s by arm32on64 %s\n", time.Now().UTC().Format(time.RFC3339), s.opts.Version)
	fmt.Fprintf(&sum, "app: %s %s, packed by %s, runtime %s\n", pkg, st.versionName, orNone(facts.Packer), orNone(facts.Runtime))
	fmt.Fprintf(&sum, "runs as: %s\n", orNone(st.abi))
	fmt.Fprintf(&sum, "device: %s, Android %s (SDK %d), ABIs %s\n", d.Model, d.Android, d.SDK, strings.Join(d.ABIs, ","))
	fmt.Fprintf(&sum, "settings packed: %s\n", settingsLine(settings))
	fmt.Fprintf(&sum, "settings on the device: %s\n", settingsLine(st.props))
	if pulled == "" {
		fmt.Fprintf(&sum, "report folder: none on the device (the app has not run with the runtime yet)\n")
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("arm32on64-report-%s-%s.zip", pkg, time.Now().UTC().Format("20060102-150405"))
	out := filepath.Join(outDir, name)
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	made := time.Now()
	add := func(name, text string) error {
		// Dated, compressed entries: a zip tool shows when the report was made.
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: made})
		if err != nil {
			return err
		}
		_, err = w.Write([]byte(scrub(text, serial)))
		return err
	}
	if err := add("summary.txt", sum.String()); err != nil {
		return "", err
	}
	if err := add("logcat.txt", logcat); err != nil {
		return "", err
	}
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
	if err := zw.Close(); err != nil {
		return "", err
	}
	return out, f.Close()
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
