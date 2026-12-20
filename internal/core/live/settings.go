package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/kanggu12/arm32on64/internal/adb"
	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
	"github.com/kanggu12/arm32on64/internal/version"
)

// propPrefix starts the system properties a developer may set to override a packed app's
// settings: debug.arm32on64.<package>.<key> for one app, debug.arm32on64.<key> for every
// app. The shell may set debug.* properties; they last until the device restarts. set
// does not write them: it keeps settings in the app's own data, which lasts.
const propPrefix = "debug.arm32on64."

// settingsURI is where an app's bootstrap provider answers for its settings.
func settingsURI(pkg string) string {
	return "content://" + pkg + bootstrap.AuthoritySuffix + "/settings"
}

// appState is what is read of one packed app on a device.
type appState struct {
	versionName string            // the app's version, from the package manager
	uid         int               // the user ID its processes run under, 0 when not found
	abi         string            // the ABI Android runs it with
	dir         string            // the folder it is installed in
	label       string            // its name, from the provider
	facts       pack.Facts        // what packed it, from the packed settings file's comments
	packed      core.Settings     // the settings packing baked in
	device      core.Settings     // the settings set on the device, kept in the app's data
	global      map[string]string // debug.arm32on64.<key> properties, for every app
	props       map[string]string // debug.arm32on64.<package>.<key> properties, for this app
}

// native reports whether Android runs the app's 32-bit code itself, as a device that can
// does with a packed app: the runtime is not loaded, and no setting is read.
func (st appState) native() bool {
	return st.abi == "armeabi-v7a" || st.abi == "armeabi"
}

// effective is what the runtime runs the app with, the last source winning: the packed
// settings, the ones set on the device, then the properties for every app and for this one.
func (st appState) effective() core.Settings {
	s, _ := st.withSources()
	return s
}

// withSources is effective with where each value comes from (core.SourcePacked, ...).
func (st appState) withSources() (core.Settings, map[string]string) {
	out, from := core.Settings{}, map[string]string{}
	// As the app's own runtime takes a value: one before 0.4.0 compares most words as they are written.
	take := core.TakenValue
	if runtime := cmp.Or(st.facts.Runtime, st.facts.Packer); runtime != "" && version.Newer(anyCase, runtime) {
		take = takenBefore
	}
	// The runtime's own read order, lowest first, so a later layer overwrites an earlier one.
	for _, layer := range []struct {
		values map[string]string
		source string
	}{{st.packed, core.SourcePacked}, {st.device, core.SourceDevice}, {st.global, core.SourceProperty}, {st.props, core.SourceProperty}} {
		for k, v := range layer.values {
			// As the runtime takes it, whatever case it was written or set in, and whatever bootstrap
			// read it: an app packed before reads its file without lowering the values.
			v = take(k, v)
			// Only the runtime's settings: a packing-only key in the packed file changes nothing.
			if info, ok := core.Setting(k); ok && !info.Packing && v != "" {
				out[k], from[k] = v, layer.source
			}
		}
	}
	return out, from
}

// anyCase is the first runtime that takes a setting's value in any case: what comes before it is older, its own builds
// on the way to it are not.
const anyCase = "0.4.0-0"

// takenBefore is a value as a runtime before 0.4.0 takes it (runtime/src/settings.cpp of those versions): without the white
// space at its ends, a setting of on and off in any case, as its setting_on lowered them, and a word of the others only as
// it is written. One it does not know in that case runs as the setting's default, but for unityfps and framerate, which
// take what is no number for auto.
func takenBefore(key, value string) string {
	v := core.TrimBlank(value)
	info, ok := core.Setting(key)
	switch {
	case !ok || v == "":
		return v
	case len(info.Values) == 2 && info.Values[0] == "on" && info.Values[1] == "off":
		return core.TakenValue(key, v)
	case slices.Contains(info.Values, v):
		return v
	}
	// A number is a number in any case.
	if _, err := strconv.Atoi(v); err == nil && (info.Rate || info.Max > 0) {
		return v
	}
	if key == core.KeyUnityFPS || key == core.KeyFrameRate {
		return "auto"
	}
	return info.Default
}

// silentApp is the error for a packed app whose provider Android cannot find: it starts the
// app for it, and the app's process ended before the provider was up.
type silentApp string

// Error says what is wrong and where to look next.
func (pkg silentApp) Error() string {
	return fmt.Sprintf("%s does not answer: %s, and `arm32on64 report %s` collects what its log says", string(pkg), silentProblem, string(pkg))
}

// silentProblem is the same beside the app's name, in a list.
const silentProblem = "it stops when it starts"

// readState reads one packed app's version, its settings from every source, and its name.
// properties is what getprop prints, the same for every app. With a silentApp error, what the
// device knows of the app is still filled in.
func readState(ctx context.Context, c *adb.Client, serial, pkg, properties string) (appState, error) {
	// Empty maps, not nil: callers write into them and read them without checks.
	st := appState{packed: core.Settings{}, device: core.Settings{}, global: map[string]string{}, props: map[string]string{}}
	if err := st.readPackage(ctx, c, serial, pkg); err != nil {
		return st, err
	}
	// Lines of "[name]: [value]"; a property set to '' is no property.
	for _, line := range strings.Split(strings.ReplaceAll(properties, "\r", ""), "\n") {
		name, value, ok := strings.Cut(strings.TrimSpace(line), "]: [")
		name, isOurs := strings.CutPrefix(name, "["+propPrefix)
		value = strings.TrimSuffix(value, "]")
		// Other properties, and ours set to nothing, say nothing about this app.
		if !ok || !isOurs || value == "" {
			continue
		}
		// debug.arm32on64.<this package>.<key>: for this app alone.
		if key, ok := strings.CutPrefix(name, pkg+"."); ok {
			st.props[key] = value
		} else if _, known := core.Setting(name); known {
			// debug.arm32on64.<key>, not another app's debug.arm32on64.<package>.<key>.
			st.global[name] = value
		}
	}
	// The provider reads both settings files, which the shell may not read itself. It comes
	// last: what was read before it still stands when the app does not answer.
	rows, err := providerRows(ctx, c, serial, settingsURI(pkg), "name", "value", "source")
	if errors.Is(err, adb.ErrNoProvider) {
		// What it is and what packed it is in its library folder too, which the shell can
		// read. One that was not packed has no such file: nothing more is known then.
		if file, err := c.Shell(ctx, serial, "cat "+adb.Quote(st.dir)+"/lib/*/"+pack.SettingsLib); err == nil {
			st.facts, _ = pack.ParseSettingsFile([]byte(file))
		}
		return st, silentApp(pkg)
	} else if err != nil {
		return st, fmt.Errorf("reading the settings of %s: %w", pkg, err)
	}
	// Each row names where it comes from; a source this version does not know is skipped.
	for _, r := range rows {
		switch r["source"] {
		// What the app is and what packed it, from its manifest and the packed file's comments.
		case "about":
			switch r["name"] {
			case "label":
				st.label = r["value"]
			case "app":
				st.facts.App = r["value"]
			case "packer":
				st.facts.Packer = r["value"]
			case "runtime":
				st.facts.Runtime = r["value"]
			case "engine":
				st.facts.Engine = r["value"]
			}
		case "packed":
			st.packed[r["name"]] = r["value"]
		case "device":
			st.device[r["name"]] = r["value"]
		}
	}
	return st, nil
}

// readPackage reads an app's version and ABI, which only the package manager knows.
func (st *appState) readPackage(ctx context.Context, c *adb.Client, serial, pkg string) error {
	// The name goes into shell commands: only a package name is let through.
	if err := adb.CheckPackage(pkg); err != nil {
		return err
	}
	out, err := c.Shell(ctx, serial, "dumpsys package "+pkg)
	if err != nil {
		return err
	}
	// Older adb gives \r\n line ends through shell.
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		// The first of each: a package can list an older, hidden version after.
		if v, ok := strings.CutPrefix(line, "versionName="); ok && st.versionName == "" {
			st.versionName = v
		}
		if v, ok := strings.CutPrefix(line, "primaryCpuAbi="); ok && st.abi == "" {
			st.abi = v
		}
		if v, ok := strings.CutPrefix(line, "codePath="); ok && st.dir == "" {
			st.dir = v
		}
		// The user ID its processes run under: userId, or appId since Android 13.
		if m := uidPattern.FindStringSubmatch(line); m != nil && st.uid == 0 {
			st.uid, _ = strconv.Atoi(m[1])
		}
	}
	return nil
}

// uidPattern finds an app's user ID in what dumpsys says about its package.
var uidPattern = regexp.MustCompile(`^(?:userId|appId)=([0-9]+)`)

// providerRows runs a content query and returns its rows by column. Rows print as
// "Row: 0 a=x, b=y, c=z": every column but the first is found from the end, so the first
// column's value may hold ", " and so may the others but the last.
func providerRows(ctx context.Context, c *adb.Client, serial, uri string, columns ...string) ([]map[string]string, error) {
	out, err := c.Content(ctx, serial, "query --uri "+uri)
	if err != nil {
		return nil, err
	}
	var rows []map[string]string
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		// "No result found." and blank lines are no rows.
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "Row: ")
		if !ok {
			continue
		}
		// After the row number.
		_, rest, _ = strings.Cut(rest, " ")
		row := map[string]string{}
		// The last column first: its name is the last ", name=" in the line.
		for i := len(columns) - 1; i >= 1; i-- {
			j := strings.LastIndex(rest, ", "+columns[i]+"=")
			// A column missing: the row is not the shape asked for.
			if j < 0 {
				break
			}
			// After ", " and "=", around the name.
			row[columns[i]] = rest[j+len(columns[i])+3:]
			rest = rest[:j]
		}
		// What is left is the first column; a row missing any column is not used.
		v, ok := strings.CutPrefix(rest, columns[0]+"=")
		if !ok || len(row) != len(columns)-1 {
			continue
		}
		row[columns[0]] = v
		rows = append(rows, row)
	}
	return rows, nil
}

// unknownSetting is how the app's provider ends its refusal of a key it does not have (Bootstrap.java).
const unknownSetting = " is not a setting a device can change"

// providerFailed puts a provider's failure in words a person can act on, for an app known to
// be packed.
func providerFailed(pkg string, err error) error {
	if errors.Is(err, adb.ErrNoProvider) {
		return silentApp(pkg)
	}
	// Every key is checked before the app is asked, so one it does not know came after the version that packed it.
	if said, ok := strings.CutSuffix(err.Error(), unknownSetting); ok {
		key := said[strings.LastIndexByte(said, ' ')+1:]
		return &core.RefreshError{Package: pkg, Why: fmt.Sprintf("%s was packed by an older arm32on64, which has no setting %s", pkg, key)}
	}
	return fmt.Errorf("%s did not take the settings: %w", pkg, err)
}

// Set changes a packed app's settings on a device. They are kept in the app's own data,
// through its provider, so they last across restarts and go when the app is uninstalled;
// the runtime reads them at the app's next start. "" puts a setting back to the packed value.
// A property that would go over one of them is removed.
func (s *Service) Set(ctx context.Context, serial, pkg string, settings core.Settings) (core.SetResult, error) {
	// Checked here too: a program calling the service has no command line to check them.
	settings, err := settings.Validate()
	if err != nil {
		return core.SetResult{}, err
	}
	// Nothing to set is a mistake in the call, not a success.
	if len(settings) == 0 {
		return core.SetResult{}, errors.New("no settings given: give key=value, such as framerate=60")
	}
	keys := make([]string, 0, len(settings))
	for k := range settings {
		// raisetarget changes the packed file itself; the runtime never reads it.
		if info, _ := core.Setting(k); info.Packing {
			return core.SetResult{}, fmt.Errorf("%s only applies when packing: pack and install the app again to change it", k)
		}
		keys = append(keys, k)
	}
	// One order, so the commands are the same every time.
	sort.Strings(keys)
	c, err := s.client(ctx)
	if err != nil {
		return core.SetResult{}, err
	}
	// A device that is not ready says why, before anything is asked of it.
	if _, err := s.device(ctx, c, serial); err != nil {
		return core.SetResult{}, err
	}
	// The name goes into shell commands: only a package name is let through.
	if err := adb.CheckPackage(pkg); err != nil {
		return core.SetResult{}, err
	}
	// Only a packed app has the provider that keeps settings.
	pkgs, err := packedPackages(ctx, c, serial)
	if err != nil {
		return core.SetResult{}, err
	}
	if !contains(pkgs, pkg) {
		// Two different fixes: pack the installed app, or check the name.
		if ok, _ := c.Installed(ctx, serial, pkg); ok {
			return core.SetResult{}, fmt.Errorf("%s on %s was not packed by arm32on64: pack it and install it again", pkg, serial)
		}
		return core.SetResult{}, fmt.Errorf("%s is not installed on %s", pkg, serial)
	}
	// Where the runtime is not loaded nothing reads the settings: saying they were set
	// would have the person look for a change that cannot come.
	var app appState
	if err := app.readPackage(ctx, c, serial, pkg); err != nil {
		return core.SetResult{}, err
	}
	if app.native() {
		return core.SetResult{}, fmt.Errorf("%s runs %s's 32-bit code itself, without the runtime: settings change nothing there", serial, pkg)
	}
	uri := settingsURI(pkg)
	var binds []string
	for _, k := range keys {
		if v := settings[k]; v != "" {
			// Keys and values are checked words and numbers: nothing for the shell to read into.
			binds = append(binds, "--bind "+k+":s:"+v)
			continue
		}
		// Back to the packed value: the line goes from the app's file.
		if _, err := c.Content(ctx, serial, "delete --uri "+uri+"/"+k); err != nil {
			return core.SetResult{}, providerFailed(pkg, err)
		}
	}
	if len(binds) > 0 {
		// All in one insert: the provider checks them all before it writes any.
		if _, err := c.Content(ctx, serial, "insert --uri "+uri+" "+strings.Join(binds, " ")); err != nil {
			return core.SetResult{}, providerFailed(pkg, err)
		}
	}
	// Read back: the app's own word on what it keeps.
	properties, err := c.Shell(ctx, serial, "getprop")
	if err != nil {
		return core.SetResult{}, err
	}
	st, err := readState(ctx, c, serial, pkg, properties)
	if err != nil {
		return core.SetResult{}, err
	}
	for _, k := range keys {
		if st.device[k] != settings[k] {
			return core.SetResult{}, &core.RefreshError{Package: pkg, Why: fmt.Sprintf("%s did not keep %s", pkg, k)}
		}
	}
	out := core.SetResult{Package: pkg, Serial: serial, Settings: settings}
	// A property for a key just set would hide it, whether it is for this app or for every one. It is left from a try
	// over adb, and gone at the device's next restart anyway: set is the newer choice, and the result names what went.
	for _, k := range keys {
		if v, ok := st.props[k]; ok {
			out.Removed = append(out.Removed, core.Property{Name: propPrefix + pkg + "." + k, Value: v})
		}
		if v, ok := st.global[k]; ok {
			out.Removed = append(out.Removed, core.Property{Name: propPrefix + k, Value: v, EveryApp: true})
		}
	}
	if len(out.Removed) == 0 {
		return out, nil
	}
	// One shell call for all of them. An empty value is how a property is removed.
	var unset []string
	for _, p := range out.Removed {
		unset = append(unset, "setprop "+p.Name+" ''")
	}
	if _, err := c.Shell(ctx, serial, strings.Join(unset, " && ")); err != nil {
		return core.SetResult{}, fmt.Errorf("the settings are saved, but a device property goes over them and stays until the device restarts: %w", err)
	}
	return out, nil
}

// shadowed are the settings given for an app's packed file that a value on the device goes over, as Install and Refresh
// report them. installed says that the app was there before, and may have values of its own; any app may have properties.
// Where they cannot be read, none is reported: the install itself went well.
func shadowed(ctx context.Context, c *adb.Client, serial, pkg string, given core.Settings, installed bool) []core.Shadowed {
	var keys []string
	for k, v := range given {
		// A setting given empty goes back to its default, and one that packing alone reads has no value on the device.
		if info, ok := core.Setting(k); ok && !info.Packing && v != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
	properties, err := c.Shell(ctx, serial, "getprop")
	if err != nil {
		return nil
	}
	// A new app has no values of its own yet: the properties, which the shell reads, are all that may go over them. Asking
	// the app would start it.
	if !installed && !strings.Contains(properties, "["+propPrefix) {
		return nil
	}
	st, err := readState(ctx, c, serial, pkg, properties)
	if err != nil || st.native() {
		return nil
	}
	runs, from := st.withSources()
	var out []core.Shadowed
	for _, k := range keys {
		if src := from[k]; (src == core.SourceDevice || src == core.SourceProperty) && runs[k] != given[k] {
			out = append(out, core.Shadowed{Key: k, Packed: given[k], Runs: runs[k], Source: src})
		}
	}
	return out
}
