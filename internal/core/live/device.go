package live

import (
	"archive/zip"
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
)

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
		app := core.InstalledApp{Package: pkg, Label: st.label, VersionName: st.versionName,
			RuntimeVersion: st.facts.Packer, Settings: st.effective()}
		// The name the packed file keeps, or the package, when the app had no name to give.
		if app.Label == "" {
			app.Label = st.facts.App
		}
		if app.Label == "" {
			app.Label = pkg
		}
		apps = append(apps, app)
	}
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
	facts := st.facts

	var sum strings.Builder
	fmt.Fprintf(&sum, "arm32on64 report\n")
	fmt.Fprintf(&sum, "made: %s by arm32on64 %s\n", time.Now().UTC().Format(time.RFC3339), s.opts.Version)
	fmt.Fprintf(&sum, "app: %s %s, packed by %s, runtime %s\n", pkg, st.versionName, orNone(facts.Packer), orNone(facts.Runtime))
	fmt.Fprintf(&sum, "runs as: %s\n", orNone(st.abi))
	fmt.Fprintf(&sum, "device: %s, Android %s (SDK %d), ABIs %s\n", d.Model, d.Android, d.SDK, strings.Join(d.ABIs, ","))
	fmt.Fprintf(&sum, "settings packed: %s\n", settingsLine(st.packed))
	fmt.Fprintf(&sum, "settings set on the device: %s\n", settingsLine(st.device))
	fmt.Fprintf(&sum, "device properties: %s\n", settingsLine(props(pkg, st)))
	fmt.Fprintf(&sum, "settings it runs with: %s\n", settingsLine(st.effective()))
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

// props lists the device properties that touch an app, by their names.
func props(pkg string, st appState) map[string]string {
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
