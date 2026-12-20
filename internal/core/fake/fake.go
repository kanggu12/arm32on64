// Package fake is a core.Service with made-up devices and apps and no adb: the
// terminal interface's tests and demos run on it, so they look the same on every
// machine and never touch a real device.
package fake

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kanggu12/arm32on64/internal/bootstrap"
	"github.com/kanggu12/arm32on64/internal/core"
	"github.com/kanggu12/arm32on64/internal/pack"
)

// Service is the made-up service. Its zero value is not ready: use New.
type Service struct {
	// StepDelay is how long each progress step takes; 0 for tests, a little for demos
	// so that the progress can be watched.
	StepDelay time.Duration
	// Fail makes the named method return its error, for the interface's error states:
	// "Devices", "Inspect", "Pack", "Install", "List", "Set", "Report", "Start",
	// "KeyInfo", "ExportKey", "ImportKey", "Scan", "Backup", "Restore", "Refresh", "LatestRelease", "UpdateTool",
	// "Controls" or "SetControls".
	Fail map[string]string
	// Newest is the newest release of arm32on64; the zero one for none that is known.
	Newest core.Release

	// mu guards the apps, which Install and Set change, and the key, which ImportKey changes.
	mu sync.Mutex
	// apps are the packed apps on each device, by serial.
	apps map[string][]core.InstalledApp
	// packed are the values from packing that Set went over, by serial, package and key: "" brings them back.
	packed map[[3]string]string
	// key is the made-up signing key.
	key core.KeyInfo
	// controls are the controller's mappings of the packed apps, by serial and package, which SetControls changes.
	controls map[[2]string]core.Controls
}

// New returns a service with three devices: a phone that runs only 64-bit code, with
// three packed apps on it, an older phone that still runs 32-bit code, with none, and a
// phone that waits for the person holding it to allow USB debugging.
func New() *Service {
	return &Service{
		Fail:   map[string]string{},
		packed: map[[3]string]string{},
		// A game with a mapping made on the phone: its buttons and its left stick as a joystick, for a window held sideways.
		controls: map[[2]string]core.Controls{{"R5CX10ABCDE", "org.example.marblerun"}: {Landscape: []core.Place{
			{Control: "a", X: 0.88, Y: 0.78}, {Control: "b", X: 0.95, Y: 0.6}, {Control: "x", X: 0.8, Y: 0.6},
			{Control: "start", X: 0.95, Y: 0.08}, {Control: "lstick", X: 0.16, Y: 0.74, Radius: 0.14},
		}}},
		// A key made on a fixed day, so that screens show the same text every run.
		key: core.KeyInfo{
			Exists:      true,
			Fingerprint: "3f9a6c0e1b7d2a5948e0c3b6f1a7d9e2c4b8a0f6e3d1c7b5a9e2f4d6c8b0a1e3",
			Algorithm:   "RSA 3072",
			Created:     time.Date(2026, 3, 14, 9, 30, 0, 0, time.UTC),
			Path:        "/home/user/.config/arm32on64/signing-key.pem",
		},
		apps: map[string][]core.InstalledApp{
			// The phone that needs the runtime: a few apps it already has.
			"R5CX10ABCDE": {
				// Each source once: packed, set on the device, and a property.
				{Package: "org.example.marblerun", Label: "Marble Run", VersionName: "1.8.2", RuntimeVersion: "0.1.0", Engine: "unity-il2cpp",
					Settings: core.Settings{core.KeyFrameRate: "auto", core.KeyPacing: "on"},
					Sources:  map[string]string{core.KeyFrameRate: core.SourcePacked, core.KeyPacing: core.SourcePacked},
					Controls: 5},
				{Package: "net.example.pixelfarm", Label: "Pixel Farm", VersionName: "3.0.1", RuntimeVersion: "0.1.0", Engine: "cocos2d",
					Settings: core.Settings{core.KeyFrameRate: "60", core.KeyHUD: "on"},
					Sources:  map[string]string{core.KeyFrameRate: core.SourceDevice, core.KeyHUD: core.SourceProperty}},
				{Package: "com.example.fieldnotes", Label: "Field Notes", VersionName: "2.4", RuntimeVersion: "0.1.0", Engine: "native",
					Settings: core.Settings{core.KeyAccuracy: "exact"},
					Sources:  map[string]string{core.KeyAccuracy: core.SourcePacked}},
			},
			// The older phone runs 32-bit apps natively and has nothing packed.
			"emulator-5554": nil,
		},
	}
}

// failed returns the planned error of a method, if any.
func (s *Service) failed(method string) error {
	// A missing map entry means no failure is planned for the method.
	if msg, ok := s.Fail[method]; ok {
		return fmt.Errorf("%s", msg)
	}
	return nil
}

// Devices returns the three made-up devices, the 64-bit-only phone first.
func (s *Service) Devices(ctx context.Context, got func([]core.Device)) ([]core.Device, error) {
	// A planned failure stands for adb missing or refusing.
	if err := s.failed("Devices"); err != nil {
		return nil, err
	}
	devices := []core.Device{
		// A recent phone, under a made-up name: its chip has no 32-bit mode, so abilist32 is empty.
		{Serial: "R5CX10ABCDE", State: "device", Model: "Example Phone X9", Android: "17", SDK: 37,
			ABIs: []string{"arm64-v8a"}, Supports32: false, PackABI: "arm64-v8a"},
		// An emulator of an older phone that still lists 32-bit ABIs.
		{Serial: "emulator-5554", State: "device", Model: "sdk_gphone64_arm64", Android: "13", SDK: 33,
			ABIs: []string{"arm64-v8a", "armeabi-v7a", "armeabi"}, Supports32: true, PackABI: "arm64-v8a"},
		// A phone on which USB debugging has not been allowed yet: adb knows nothing more of it.
		{Serial: "0B3F2C7A19DE", State: "unauthorized"},
	}
	// As the real service tells it: adb's list first, then each device's answer.
	if got != nil {
		seen := slices.Clone(devices)
		for i, d := range seen {
			if d.State == "device" {
				seen[i] = core.Device{Serial: d.Serial, State: core.Asking}
			}
		}
		got(slices.Clone(seen))
		for i, d := range devices {
			if d.State == "device" {
				seen[i] = d
				got(slices.Clone(seen))
			}
		}
	}
	return devices, nil
}

// Inspect describes a made-up app named after the file, whatever the file holds: a
// name with "64" in it stands for an app that needs no packing, ".apks" for a bundle.
func (s *Service) Inspect(ctx context.Context, path string) (core.ApkInfo, error) {
	// A planned failure stands for a file that is not an app.
	if err := s.failed("Inspect"); err != nil {
		return core.ApkInfo{}, err
	}
	base := filepath.Base(path)
	// The made-up label is the file name without its extension, words capitalised.
	label := titleWords(strings.TrimSuffix(base, filepath.Ext(base)))
	info := core.ApkInfo{
		Path:        path,
		Package:     "org.example." + strings.ToLower(strings.ReplaceAll(label, " ", "")),
		Label:       label,
		VersionName: "1.0.4",
		VersionCode: 104,
		MinSDK:      15,
		TargetSDK:   22,
		ABIs:        []string{"armeabi-v7a"},
		Engine:      "unity-il2cpp",
		Splits:      []string{base},
		SizeBytes:   87_412_736,
		IconPNG:     icon(label),
	}
	// A bundle file has splits and an expansion file.
	if strings.HasSuffix(strings.ToLower(base), ".apks") || strings.HasSuffix(strings.ToLower(base), ".xapk") {
		info.Splits = []string{"base.apk", "split_config.armeabi_v7a.apk", "split_config.xxhdpi.apk"}
		info.OBBs = []string{"main.104." + info.Package + ".obb"}
		info.SizeBytes = 412_091_392
	}
	// Named as backups are: one of the older phone's first app.
	if strings.HasSuffix(strings.ToLower(base), ".backup.zip") {
		app := oldApps()[0].App
		app.Path = path
		app.Backup = &core.Saved{Package: app.Package, Label: app.Label, VersionName: app.VersionName, VersionCode: app.VersionCode,
			Created: time.Date(2026, 12, 8, 19, 5, 0, 0, time.Local), MadeWith: "0.3.0", App: true, Settings: core.Settings{}, Files: 214, Bytes: 3_481_600}
		return app, nil
	}
	// "64" in the name: an app that already has 64-bit code.
	if strings.Contains(base, "64") {
		info.ABIs = []string{"arm64-v8a", "armeabi-v7a"}
		info.Has64 = true
		info.TargetSDK = 33
	}
	return info, nil
}

// steps are the progress phrases of a pack, in order; the last is the packed file's.
var steps = []string{"Reading", "Adding the runtime", "Signing", "Writing"}

// Pack goes through the steps of a pack without writing anything.
func (s *Service) Pack(ctx context.Context, opts core.PackOptions, progress func(core.Step)) (core.PackResult, error) {
	// Next to the input, as the real packer puts it by default.
	if opts.Output == "" {
		opts.Output = strings.TrimSuffix(opts.Input, filepath.Ext(opts.Input)) + "-arm32on64" + filepath.Ext(opts.Input)
	}
	return s.pack(ctx, opts, steps, progress)
}

// pack is Pack for the output opts names, or for none, as an install packs.
func (s *Service) pack(ctx context.Context, opts core.PackOptions, steps []string, progress func(core.Step)) (core.PackResult, error) {
	// The made-up app is the one Inspect would describe.
	info, err := s.Inspect(ctx, opts.Input)
	if err != nil {
		return core.PackResult{}, err
	}
	// Each step reports its start and its end, with a pause for demos.
	if err := s.walk(ctx, steps, progress); err != nil {
		return core.PackResult{}, err
	}
	// A planned failure comes after the steps, as a real signing failure would.
	if err := s.failed("Pack"); err != nil {
		return core.PackResult{}, err
	}
	// The changes Plan showed before, now made, as the real packer prints them.
	plan, err := planFor(info, opts)
	if err != nil {
		return core.PackResult{}, err
	}
	info.Path, info.Packed, info.MinSDK, info.TargetSDK = opts.Output, true, plan.MinSDK, plan.TargetSDK
	return core.PackResult{Output: opts.Output, Files: info.Splits, Info: info, Changes: plan.Changes}, nil
}

// Plan says what packing the made-up app would do, in the real packer's words and with its
// limits: an app with 64-bit code is refused, the minimum SDK goes up to the bootstrap's,
// and a target below the lowest every Android installs is raised unless raisetarget=off.
func (s *Service) Plan(ctx context.Context, opts core.PackOptions) (core.PackPlan, error) {
	info, err := s.Inspect(ctx, opts.Input)
	if err != nil {
		return core.PackPlan{}, err
	}
	if err := s.failed("Plan"); err != nil {
		return core.PackPlan{}, err
	}
	plan, err := planFor(info, opts)
	plan.Changes = core.Planned(plan.Changes)
	return plan, err
}

// planFor is what packing the app with these options does, its changes as made.
func planFor(info core.ApkInfo, opts core.PackOptions) (core.PackPlan, error) {
	abi := opts.HostABI
	if abi == "" {
		abi = "arm64-v8a"
	}
	if info.Has64 {
		return core.PackPlan{}, fmt.Errorf("%s already has %s code and needs no packing: install it as it is with `arm32on64 install --as-is %s`",
			filepath.Base(opts.Input), abi, opts.Input)
	}
	plan := core.PackPlan{HostABI: abi, MinSDK: info.MinSDK, TargetSDK: info.TargetSDK,
		Changes: []string{"added the runtime 0.1.0 for " + abi + ", to run 2 libraries of 32-bit code"}}
	if plan.MinSDK < bootstrap.MinSDK {
		plan.Changes = append(plan.Changes, fmt.Sprintf("minimum SDK %d raised to %d (older phones run the original app)", plan.MinSDK, bootstrap.MinSDK))
		plan.MinSDK = bootstrap.MinSDK
		plan.TargetSDK = max(plan.TargetSDK, plan.MinSDK)
	}
	if info.TargetSDK < pack.MinTargetSDK && opts.Settings[core.KeyRaiseTarget] != "off" {
		plan.Changes = append(plan.Changes, fmt.Sprintf("target SDK %d raised to %d, so that new Android installs it", info.TargetSDK, pack.MinTargetSDK))
		plan.TargetSDK = pack.MinTargetSDK
	}
	if abi != "arm64-v8a" {
		plan.Changes = append(plan.Changes, "left the 32-bit library folders out (a test build for "+abi+")")
	}
	plan.Changes = append(plan.Changes, "signed with the key 1f3a5c7e9b2d4f60, in a certificate for this app alone")
	return plan, nil
}

// Install packs, then goes through the install steps, and adds the app to the device.
func (s *Service) Install(ctx context.Context, serial string, opts core.PackOptions, progress func(core.Step)) (core.InstallResult, error) {
	// Unchanged: installed, but not one of the packed apps List shows.
	if opts.AsIs {
		info, err := s.Inspect(ctx, opts.Input)
		if err != nil {
			return core.InstallResult{}, err
		}
		if err := s.walk(ctx, []string{"Installing"}, progress); err != nil {
			return core.InstallResult{}, err
		}
		if err := s.failed("Install"); err != nil {
			return core.InstallResult{}, err
		}
		return core.InstallResult{Pack: core.PackResult{Info: info, Changes: []string{"installed as it is, without packing"}},
			Serial: serial, OBBs: info.OBBs}, nil
	}
	// The pack comes first, with its own steps: without an output asked for, no file is written.
	packing := steps
	if opts.Output == "" {
		packing = steps[:len(steps)-1]
	}
	pack, err := s.pack(ctx, opts, packing, progress)
	if err != nil {
		return core.InstallResult{}, err
	}
	// The install's own steps follow the pack's. A planned failure stands for the device
	// refusing the install, so the expansion files never follow.
	if err := s.walk(ctx, []string{"Installing"}, progress); err != nil {
		return core.InstallResult{}, err
	}
	if err := s.failed("Install"); err != nil {
		return core.InstallResult{}, err
	}
	// An app already there goes on with the expansion files it had until the new ones are there.
	s.mu.Lock()
	updated := slices.ContainsFunc(s.apps[serial], func(a core.InstalledApp) bool { return a.Package == pack.Info.Package })
	s.mu.Unlock()
	// Only an app with expansion files has any to copy.
	if len(pack.Info.OBBs) > 0 {
		keeps := func(st core.Step) {
			if st.Keeps = updated; progress != nil {
				progress(st)
			}
		}
		if err := s.walk(ctx, []string{"Copying expansion files"}, keeps); err != nil {
			return core.InstallResult{}, err
		}
	}
	// A device that runs 32-bit code itself does so with a packed app too.
	native := false
	devices, _ := s.Devices(ctx, nil)
	for _, d := range devices {
		native = native || (d.Serial == serial && d.Supports32)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// An app already there is updated in place and keeps its settings.
	for i, a := range s.apps[serial] {
		if a.Package == pack.Info.Package {
			s.apps[serial][i].VersionName = pack.Info.VersionName
		}
	}
	if !updated {
		s.apps[serial] = append(s.apps[serial], core.InstalledApp{
			Package: pack.Info.Package, Label: pack.Info.Label, VersionName: pack.Info.VersionName, Native: native,
			RuntimeVersion: "0.1.0", Engine: pack.Info.Engine, Settings: core.Settings{}, Sources: map[string]string{},
		})
	}
	// The sample apps that get packed are from before Android 6.
	return core.InstallResult{Pack: pack, Serial: serial, Updated: updated, OBBs: pack.Info.OBBs, Storage: !updated && !opts.AsIs}, nil
}

// List returns the packed apps on a device, by label.
func (s *Service) List(ctx context.Context, serial string) ([]core.InstalledApp, error) {
	// A planned failure stands for a device that went away.
	if err := s.failed("List"); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// A copy, so the caller cannot change the made-up state behind the service's back.
	apps := append([]core.InstalledApp(nil), s.apps[serial]...)
	for i := range apps {
		apps[i].Settings, apps[i].Sources = maps.Clone(apps[i].Settings), maps.Clone(apps[i].Sources)
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].Label < apps[j].Label })
	return apps, nil
}

// Set changes the settings of a packed app; an empty value goes back to the packed one, as on a real device.
func (s *Service) Set(ctx context.Context, serial, pkg string, settings core.Settings) (core.SetResult, error) {
	// A planned failure stands for an app that refused the settings.
	if err := s.failed("Set"); err != nil {
		return core.SetResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, a := range s.apps[serial] {
		if a.Package != pkg {
			continue
		}
		// As the real service refuses: nothing there reads a setting.
		if a.Native {
			return core.SetResult{}, fmt.Errorf("%s runs %s's 32-bit code itself, without the runtime: settings change nothing there", serial, pkg)
		}
		// The app's maps may be nil for one installed with no settings.
		if a.Settings == nil {
			s.apps[serial][i].Settings = core.Settings{}
		}
		if a.Sources == nil {
			s.apps[serial][i].Sources = map[string]string{}
		}
		out := core.SetResult{Package: pkg, Serial: serial, Settings: settings}
		for k, v := range settings {
			// A value that came from a property stands for one set for every app: it goes, as on a real device.
			if a.Sources[k] == core.SourceProperty {
				out.Removed = append(out.Removed, core.Property{Name: "debug.arm32on64." + k, Value: a.Settings[k], EveryApp: true})
			}
			at := [3]string{serial, pkg, k}
			if a.Sources[k] == core.SourcePacked {
				// Kept for the day this one is taken back.
				s.packed[at] = a.Settings[k]
			}
			if v == "" {
				// The packed value again, or none at all: the default.
				if was, ok := s.packed[at]; ok {
					s.apps[serial][i].Settings[k], s.apps[serial][i].Sources[k] = was, core.SourcePacked
				} else {
					delete(s.apps[serial][i].Settings, k)
					delete(s.apps[serial][i].Sources, k)
				}
				continue
			}
			// Set keeps a value in the app's data on the device.
			s.apps[serial][i].Settings[k] = v
			s.apps[serial][i].Sources[k] = core.SourceDevice
		}
		return out, nil
	}
	return core.SetResult{}, fmt.Errorf("%s is not a packed app on %s", pkg, serial)
}

// Report writes a small zip with a made-up log into outDir and returns its path.
func (s *Service) Report(ctx context.Context, serial, pkg, outDir string) (string, error) {
	// A planned failure stands for an app that never ran.
	if err := s.failed("Report"); err != nil {
		return "", err
	}
	path := filepath.Join(outDir, "arm32on64-report-"+pkg+".zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// One file is enough to stand for a report: the summary every real one has.
	w, err := zw.Create("summary.txt")
	if err != nil {
		return "", err
	}
	fmt.Fprintf(w, "app %s on %s\nruntime 0.1.0\nframes 7,204, late 0\n", pkg, serial)
	if err := zw.Close(); err != nil {
		return "", err
	}
	// Readable by this user alone, as the real reports are.
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// Start pretends to open an app: it must be a packed app on the device.
func (s *Service) Start(ctx context.Context, serial, pkg string) error {
	// A planned failure stands for an app without a launcher activity.
	if err := s.failed("Start"); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.apps[serial] {
		if a.Package == pkg {
			return nil
		}
	}
	return fmt.Errorf("%s is not installed on %s", pkg, serial)
}

// KeyInfo describes the made-up key.
func (s *Service) KeyInfo(ctx context.Context) (core.KeyInfo, error) {
	// A planned failure stands for an unreadable key file.
	if err := s.failed("KeyInfo"); err != nil {
		return core.KeyInfo{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.key, nil
}

// ExportKey writes a made-up export file, with the real one's rules: a password of at
// least 8 characters, and never over an existing file.
func (s *Service) ExportKey(ctx context.Context, path, password string) error {
	// A planned failure stands for a folder that cannot be written.
	if err := s.failed("ExportKey"); err != nil {
		return err
	}
	if len(password) < 8 {
		return fmt.Errorf("the password needs at least 8 characters")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s exists already, and an export never replaces a file: give another name", path)
	}
	if err != nil {
		return fmt.Errorf("writing the export: %w", err)
	}
	// Not a key: only something to show that a file was written.
	if _, err := fmt.Fprintf(f, "{\"format\": \"arm32on64-signing-key\", \"made-up\": true}\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ImportKey takes any existing file with a long enough password as a new key: the
// fingerprint changes and the date becomes today.
func (s *Service) ImportKey(ctx context.Context, path, password string) (string, error) {
	// A planned failure stands for a wrong password.
	if err := s.failed("ImportKey"); err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	if len(password) < 8 {
		return "", fmt.Errorf("the password is wrong, or the file was changed")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := ""
	if s.key.Exists {
		old = s.key.Path + ".old"
	}
	// A fingerprint of its own, from the path, so the screen shows a change.
	sum := 0
	for i := 0; i < len(path); i++ {
		sum = sum*31 + int(path[i])
	}
	s.key.Fingerprint = fmt.Sprintf("%016x%048x", uint64(sum), 0)
	s.key.Created = time.Now().UTC().Truncate(time.Second)
	return old, nil
}

// walk reports each step done, pausing StepDelay on each; it stops when ctx ends.
func (s *Service) walk(ctx context.Context, names []string, progress func(core.Step)) error {
	for _, name := range names {
		// Ten ticks a step, so that a progress bar moves.
		for done := int64(0); done <= 10; done++ {
			if progress != nil {
				progress(core.Step{Name: name, Done: done, Total: 10})
			}
			// A cancelled context stops the work as the real service does.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(s.StepDelay / 10):
			}
		}
	}
	return nil
}

// titleWords turns "marble-run_hd" into "Marble Run Hd".
func titleWords(s string) string {
	// Dashes, underscores and dots all part words in file names.
	words := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ' ' })
	for i, w := range words {
		// The first letter capitalised; the rest as it is.
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// icon draws a 48-pixel square in a colour taken from the label, so that each made-up
// app has an icon of its own and the same one every run.
func icon(label string) []byte {
	// A small sum of the label's bytes picks the colour.
	var sum byte
	for i := 0; i < len(label); i++ {
		sum += label[i] * 31
	}
	img := image.NewRGBA(image.Rect(0, 0, 48, 48))
	fill := color.RGBA{R: 60 + sum%120, G: 90 + (sum/3)%100, B: 140 + (sum/7)%100, A: 255}
	for y := 0; y < 48; y++ {
		for x := 0; x < 48; x++ {
			img.Set(x, y, fill)
		}
	}
	var buf bytes.Buffer
	// Encoding an in-memory image cannot fail.
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// The made-up service is a core.Service: the build fails if it drifts from the interface.
var _ core.Service = (*Service)(nil)
