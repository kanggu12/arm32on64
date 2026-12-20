package fake

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kanggu12/arm32on64/internal/core"
)

// oldApps are the made-up apps on the older phone that need packing for a newer one.
func oldApps() []core.PhoneApp {
	app := func(pkg, label, version string, code, bytes int64, data core.DataAccess, folders ...string) core.PhoneApp {
		return core.PhoneApp{App: core.ApkInfo{Package: pkg, Label: label, VersionName: version, VersionCode: code, MinSDK: 14, TargetSDK: 19,
			ABIs: []string{"armeabi-v7a"}, Engine: "native", SizeBytes: bytes, IconPNG: icon(label)}, Data: data, Folders: folders}
	}
	return []core.PhoneApp{
		app("com.example.lanternquest", "Lantern Quest", "2.3.1", 231, 64_812_004, core.DataAll),
		// One of the first years, with a folder of its own in the shared storage.
		app("org.example.slopes", "Slopes", "1.0.9", 11, 7_056_412, core.DataAll, "org.example.slopes"),
		// One that keeps its data out of backups.
		app("net.example.wordgarden", "Word Garden", "4.0", 40, 22_410_118, core.DataShared),
	}
}

// Scan returns the made-up apps of the older phone, and the packed ones of the other.
func (s *Service) Scan(ctx context.Context, serial string, progress func(core.Step)) ([]core.PhoneApp, error) {
	if err := s.walk(ctx, []string{"Reading the apps"}, progress); err != nil {
		return nil, err
	}
	if err := s.failed("Scan"); err != nil {
		return nil, err
	}
	if serial == "emulator-5554" {
		return oldApps(), nil
	}
	installed, err := s.List(ctx, serial)
	if err != nil {
		return nil, err
	}
	out := []core.PhoneApp{}
	for _, a := range installed {
		out = append(out, core.PhoneApp{App: core.ApkInfo{Package: a.Package, Label: a.Label, VersionName: a.VersionName, ABIs: []string{"arm64-v8a", "armeabi-v7a"},
			Packed: true, PackedBy: a.RuntimeVersion, Engine: a.Engine, SizeBytes: 71_220_480, IconPNG: icon(a.Label)}, Data: core.DataAll})
	}
	return out, nil
}

// askOnPhone is what the real service says while Android asks on the phone.
const askOnPhone = "Android asks on the phone whether to back the app up: leave the password empty and tap BACK UP MY DATA; a phone that wants a password gets 1234"

// Backup goes through the steps of a backup, and writes a small file that stands for one.
func (s *Service) Backup(ctx context.Context, serial, pkg string, opts core.BackupOptions, progress func(core.Step)) (core.BackupResult, error) {
	apps, err := s.Scan(ctx, serial, nil)
	if err != nil {
		return core.BackupResult{}, err
	}
	i := slices.IndexFunc(apps, func(a core.PhoneApp) bool { return a.App.Package == pkg })
	if i < 0 {
		return core.BackupResult{}, fmt.Errorf("%s is not installed on %s", pkg, serial)
	}
	a := apps[i]
	// Asked first, as the person at the phone answers before anything goes over.
	if a.Data == core.DataAll && !a.App.Packed && progress != nil {
		progress(core.Step{Name: "Taking the data", Asks: askOnPhone})
	}
	if err := s.walk(ctx, []string{"Taking the data", "Copying the app"}, progress); err != nil {
		return core.BackupResult{}, err
	}
	if err := s.failed("Backup"); err != nil {
		return core.BackupResult{}, err
	}
	saved := core.Saved{Package: pkg, Label: a.App.Label, VersionName: a.App.VersionName, VersionCode: a.App.VersionCode,
		Created: time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC), MadeWith: "0.3.0", App: !opts.NoApp, Settings: core.Settings{},
		Files: 214, Bytes: 3_481_600, Folders: append(slices.Clone(a.Folders), opts.Folders...)}
	if a.Data != core.DataAll {
		saved.Missing = []string{"the data inside the app, which it keeps out of Android's backups"}
		saved.Files, saved.Bytes = 12, 40_960
	}
	path := opts.Output
	if path == "" {
		path = pkg + "-2026-12-17.backup.zip"
	} else if st, err := os.Stat(path); err == nil && st.IsDir() {
		path = filepath.Join(path, pkg+"-2026-12-17.backup.zip")
	}
	return core.BackupResult{Path: path, Size: a.App.SizeBytes + saved.Bytes, Serial: serial, Saved: saved}, nil
}

// Restore goes through the steps of a restore, and adds the app to the device. The file's name says which app it holds.
func (s *Service) Restore(ctx context.Context, serial, file string, opts core.RestoreOptions, progress func(core.Step)) (core.RestoreResult, error) {
	pkg := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	if i := strings.Index(pkg, "-20"); i > 0 {
		pkg = pkg[:i]
	}
	app := core.PhoneApp{App: core.ApkInfo{Package: pkg, Label: titleWords(pkg[strings.LastIndex(pkg, ".")+1:]), VersionName: "1.0.4", VersionCode: 104}}
	for _, a := range oldApps() {
		if a.App.Package == pkg {
			app = a
		}
	}
	saved := core.Saved{Package: pkg, Label: app.App.Label, VersionName: app.App.VersionName, VersionCode: app.App.VersionCode,
		Created: time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC), MadeWith: "0.3.0", App: true, Settings: core.Settings{},
		Files: 214, Bytes: 3_481_600, Folders: app.Folders}
	return s.restore(ctx, serial, saved, app, opts, progress)
}

// restore is the end of Restore and Move.
func (s *Service) restore(ctx context.Context, serial string, saved core.Saved, app core.PhoneApp, opts core.RestoreOptions, progress func(core.Step)) (core.RestoreResult, error) {
	out := core.RestoreResult{Serial: serial, Saved: saved}
	if err := s.hasData(serial, saved.Package, opts.Replace); err != nil {
		return out, err
	}
	if err := s.walk(ctx, []string{"Reading", "Adding the runtime", "Signing", "Installing", "Putting the data in"}, progress); err != nil {
		return out, err
	}
	if progress != nil {
		progress(core.Step{Name: "Putting it in place", Ends: true})
	}
	if err := s.failed("Restore"); err != nil {
		return out, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	there := slices.IndexFunc(s.apps[serial], func(a core.InstalledApp) bool { return a.Package == saved.Package })
	settings, sources := core.Settings{}, map[string]string{}
	for k, v := range opts.Settings {
		settings[k], sources[k] = v, core.SourceDevice
	}
	if there < 0 {
		s.apps[serial] = append(s.apps[serial], core.InstalledApp{Package: saved.Package, Label: saved.Label, VersionName: saved.VersionName,
			RuntimeVersion: "0.1.0", Engine: app.App.Engine, Settings: settings, Sources: sources})
	}
	info := app.App
	info.Packed, info.PackedBy = true, "0.1.0"
	out.Install = &core.InstallResult{Serial: serial, Updated: there >= 0, Pack: core.PackResult{Info: info,
		Changes: []string{"added the runtime 0.1.0 for arm64-v8a, to run 2 libraries of 32-bit code", "signed with the key 1f3a5c7e9b2d4f60, in a certificate for this app alone"}}}
	out.Data, out.Files, out.Bytes, out.Folders = true, saved.Files, saved.Bytes, saved.Folders
	return out, nil
}

// hasData is the error for an app that is on the device already, and has data there.
func (s *Service) hasData(serial, pkg string, replace bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if replace || !slices.ContainsFunc(s.apps[serial], func(a core.InstalledApp) bool { return a.Package == pkg }) {
		return nil
	}
	return &core.HasDataError{Package: pkg, Serial: serial, Files: 87, Bytes: 1_204_224}
}

// Move is a made-up backup and its restore.
func (s *Service) Move(ctx context.Context, from, to, pkg string, opts core.MoveOptions, progress func(core.Step)) (core.MoveResult, error) {
	out := core.MoveResult{From: from}
	if from == to {
		return out, fmt.Errorf("%s is both the old and the new device", from)
	}
	if err := s.hasData(to, pkg, opts.Replace); err != nil {
		return out, err
	}
	made, err := s.Backup(ctx, from, pkg, core.BackupOptions{Output: opts.Keep, Folders: opts.Folders}, progress)
	if err != nil {
		return out, err
	}
	apps, err := s.Scan(ctx, from, nil)
	if err != nil {
		return out, err
	}
	app := apps[slices.IndexFunc(apps, func(a core.PhoneApp) bool { return a.App.Package == pkg })]
	out.RestoreResult, err = s.restore(ctx, to, made.Saved, app, core.RestoreOptions{Settings: opts.Settings, Replace: opts.Replace}, progress)
	if err != nil {
		out.Kept = made.Path
		return out, &core.KeptError{Err: err, Path: made.Path}
	}
	out.Kept = opts.Keep
	return out, nil
}

// Refresh goes through the steps of one, and marks the app as packed by this version.
func (s *Service) Refresh(ctx context.Context, serial, pkg string, settings core.Settings, progress func(core.Step)) (core.InstallResult, error) {
	s.mu.Lock()
	i := slices.IndexFunc(s.apps[serial], func(a core.InstalledApp) bool { return a.Package == pkg })
	s.mu.Unlock()
	if i < 0 {
		return core.InstallResult{}, fmt.Errorf("%s is not installed on %s", pkg, serial)
	}
	if err := s.walk(ctx, []string{"Reading", "Adding the runtime", "Signing", "Installing"}, progress); err != nil {
		return core.InstallResult{}, err
	}
	if err := s.failed("Refresh"); err != nil {
		return core.InstallResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := &s.apps[serial][i]
	before := a.RuntimeVersion
	a.RuntimeVersion, a.Outdated = "0.1.0", false
	return core.InstallResult{Serial: serial, Updated: true, Pack: core.PackResult{
		Info:    core.ApkInfo{Package: a.Package, Label: a.Label, VersionName: a.VersionName, Engine: a.Engine, Packed: true, PackedBy: a.RuntimeVersion},
		Changes: []string{"replaced the runtime " + before + " with 0.1.0 for arm64-v8a", "signed with the key 1f3a5c7e9b2d4f60, in a certificate for this app alone"}}}, nil
}
